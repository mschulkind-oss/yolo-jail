//go:build linux

package integration

// backgroundadvance_linux_test.go is the real Podman caller cell for XB-D19/XB-D20. The
// declared program/profile are local fakes, the upstream is git+file, and the only build is a
// bounded shell command in the ordinary sealed build jail. No Pi, agent, model or registry runs.
// Unlike the unit SIGTERM fixture, container removal and admission here use the actual CLI.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

const (
	xbAgent   = "xb-agent"
	xbBin     = "xbfixture"
	xbExt     = "xb-ext"
	xbKey     = xbExt + "/tree"
	xbInto    = ".xbfixture/tree"
	xbProfile = "xb-offline"
	xbBuild   = `printf 'ready\n' > /workspace/build-ready.tmp; mv /workspace/build-ready.tmp /workspace/build-ready; for i in $(seq 1 3000); do [ -f /workspace/build-release ] && break; sleep 0.1; done; [ -f /workspace/build-release ] || exit 70; printf 'XB_LOCAL_BUILD\n' > built.txt`
)

// Retain birth identity as well as PID: cleanup must never signal a recycled process.
type xbProcess struct {
	pid   int
	birth string
}

func xbWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func xbFixtureFiles(source string) (map[string]string, map[string]string) {
	// This is the fake declared client, read through bash, not an installed agent launcher.
	client := `#!/bin/sh
if [ -f "$HOME/` + xbInto + `/built.txt" ]; then cat "$HOME/` + xbInto + `/built.txt"; else echo XB_NO_TREE; fi
printf 'XB_SETTINGS_BEGIN\n'
cat "$HOME/.xbfixture/settings.json"
printf '\nXB_SETTINGS_END\n'
printf '\nXB_PROFILES=%s\n' "$YOLO_PROFILES"
`
	agentManifest := `{"name":"` + xbAgent + `","contributes":[
{"kind":"program","bin":"` + xbBin + `","via":"installer","url":"file:///ctx/packs/` + xbAgent + `/install.sh","protocols":["openai"]},
{"kind":"state","at":".xbfixture","scope":"workspace"},
{"kind":"files","from":"client","into":".xbfixture/client"},
{"kind":"config","config":[{"agent":"` + xbBin + `","name":"settings","codec":"json","path":"~/.xbfixture/settings.json"}]},
{"kind":"provider","name":"` + xbProfile + `","endpoints":{"openai":{"base_url":"http://127.0.0.1:1","wire_api":"openai-chat-completions"}}},
{"kind":"profile","name":"` + xbProfile + `","provider":"` + xbProfile + `"}]}`
	build, _ := json.Marshal(xbBuild)
	extManifest := `{"name":"` + xbExt + `","contributes":[
{"kind":"files","into":"` + xbInto + `","source":"` + source + `","build":` + string(build) + `,"produces":["built.txt"],"fallback":"xb-local-unbuilt"},
{"kind":"config-list","surface":"` + xbBin + `/settings","path":"/packages","add":["~/` + xbInto + `"]}]}`
	return map[string]string{"install.sh": "#!/bin/sh\nexit 1\n", "client": client, "pack.json": agentManifest}, map[string]string{"pack.json": extManifest}
}

func xbManifests(t *testing.T, agent, ext, source string) {
	t.Helper()
	agentFiles, extFiles := xbFixtureFiles(source)
	for name, body := range agentFiles {
		xbWrite(t, filepath.Join(agent, name), body)
	}
	for name, body := range extFiles {
		xbWrite(t, filepath.Join(ext, name), body)
	}
}

// Cheap declaration/ownership check; -short never enters requireJail or starts TestMain warmup.
func TestBackgroundAdvanceFixtureDeclaresItsClientProfileAndTreeOwner(t *testing.T) {
	agent, ext := resolvedTempDir(t), resolvedTempDir(t)
	xbManifests(t, agent, ext, "git+file:///tmp/xb-local-upstream?ref=main")
	var packs []*packload.Pack
	for i, dir := range []string{agent, ext} {
		p, problems := packload.LoadDir(dir, []string{xbAgent, xbExt}[i])
		if len(problems) != 0 {
			t.Fatalf("fixture manifest: %v", problems)
		}
		packs = append(packs, p)
	}
	trees := packload.PatchedTrees(packs)
	if len(trees) != 1 || trees[0].Key() != xbKey || trees[0].Owner != xbAgent || !trees[0].ListedInJail {
		t.Fatalf("fixture tree has no declared in-jail owner: %+v", trees)
	}
	if len(packs[0].Decl.Profiles()) != 1 || packs[0].Decl.Profiles()[0].Name != xbProfile {
		t.Fatal("fixture does not declare its selected profile")
	}
}

func xbAwait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(jailTimeout())
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s: %s", jailTimeout(), what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func xbRemember(t *testing.T, pid int) xbProcess {
	t.Helper()
	_, stat, ok := readStat(pid)
	if !ok || len(stat) < 20 {
		t.Fatalf("cannot read owned process %d", pid)
	}
	return xbProcess{pid, stat[19]}
}

func (p xbProcess) alive() bool {
	alive, _ := xbOwnedThreadGroup(p, xbReadLeaderStat, xbReadTaskGroup)
	return alive
}

func (p xbProcess) ended() bool {
	_, ended := xbOwnedThreadGroup(p, xbReadLeaderStat, xbReadTaskGroup)
	return ended
}

type xbProcStat struct {
	state string
	birth string
}

type xbTaskState struct {
	tid   int
	state string
	birth string
}

// xbOwnedThreadGroup returns an answer only for p's matching birth identity. A dead leader
// alone does not end its process: any live task keeps the owned thread group alive. Unknown or
// changing proc snapshots are neither alive proof (cleanup must not signal uncertain identities)
// nor death proof (the wait must keep polling).
func xbOwnedThreadGroup(
	p xbProcess,
	readLeader func(int) (xbProcStat, bool, error),
	readTasks func(int) ([]xbTaskState, bool, error),
) (alive, ended bool) {
	leader, absent, err := readLeader(p.pid)
	if absent {
		return false, true
	}
	if err != nil {
		return false, false
	}
	if leader.birth != p.birth {
		return false, true
	}
	if !xbTerminalTaskState(leader.state) {
		return true, false
	}

	tasks, stable, err := readTasks(p.pid)
	if err != nil || !stable {
		return false, false
	}
	liveTask := false
	for _, task := range tasks {
		if task.tid <= 0 || task.birth == "" {
			return false, false
		}
		if !xbTerminalTaskState(task.state) {
			liveTask = true
		}
	}
	current, absent, err := readLeader(p.pid)
	if absent || (err == nil && current.birth != p.birth) {
		return false, true
	}
	if err != nil || current.state != leader.state {
		return false, false
	}
	if liveTask {
		return true, false
	}
	return false, true
}

func xbTerminalTaskState(state string) bool {
	return state == "Z" || state == "X" || state == "x"
}

func xbReadLeaderStat(pid int) (xbProcStat, bool, error) {
	return xbReadProcStat(fmt.Sprintf("/proc/%d/stat", pid))
}

func xbReadProcStat(path string) (xbProcStat, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return xbProcStat{}, true, nil
	}
	if err != nil {
		return xbProcStat{}, false, err
	}
	stat, err := xbParseProcStat(b)
	return stat, false, err
}

func xbParseProcStat(b []byte) (xbProcStat, error) {
	s := string(b)
	end := strings.LastIndexByte(s, ')')
	if end < 0 {
		return xbProcStat{}, fmt.Errorf("malformed proc stat: missing command terminator")
	}
	fields := strings.Fields(s[end+1:])
	if len(fields) < 20 || len(fields[0]) != 1 || fields[19] == "" {
		return xbProcStat{}, fmt.Errorf("malformed proc stat: missing task state or birth")
	}
	return xbProcStat{state: fields[0], birth: fields[19]}, nil
}

func xbReadTaskGroup(pid int) ([]xbTaskState, bool, error) {
	dir := fmt.Sprintf("/proc/%d/task", pid)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, err
	}
	tasks := make([]xbTaskState, 0, len(entries))
	for _, entry := range entries {
		tid, err := strconv.Atoi(entry.Name())
		if err != nil || tid <= 0 {
			return nil, false, fmt.Errorf("invalid task id %q in %s", entry.Name(), dir)
		}
		stat, _, err := xbReadProcStat(fmt.Sprintf("%s/%s/stat", dir, entry.Name()))
		if err != nil {
			return nil, false, err
		}
		// A task disappearing between ReadDir and stat is a transient snapshot, not proof
		// that all owned tasks are terminal. The next bounded xbAwait poll retries it.
		if stat.birth == "" {
			return nil, false, fmt.Errorf("task %d disappeared while reading %s", tid, dir)
		}
		tasks = append(tasks, xbTaskState{tid: tid, state: stat.state, birth: stat.birth})
	}
	again, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, err
	}
	if len(entries) != len(again) {
		return tasks, false, nil
	}
	for i := range entries {
		if entries[i].Name() != again[i].Name() {
			return tasks, false, nil
		}
		current, absent, err := xbReadProcStat(fmt.Sprintf("%s/%s/stat", dir, again[i].Name()))
		if absent || err != nil || current.birth != tasks[i].birth {
			return tasks, false, nil
		}
	}
	return tasks, true, nil
}

// xbWaitOwnedProcessEnd is the owned-thread-group death test's bounded wait caller; keep xbAwait's
// jailTimeout/poll budget and the separate post-wait pidlock.Held assertion unchanged.
func xbWaitOwnedProcessEnd(t *testing.T, what string, p xbProcess) {
	t.Helper()
	xbAwait(t, what, p.ended)
}

// The sole independent worker can own a build through its authorized request helper.
// Follow observed ancestry rather than assuming the sealed build is a direct child.
func xbProcessDescendants(root int) []int {
	pending := []int{root}
	seen := map[int]bool{root: true}
	var descendants []int
	for len(pending) > 0 {
		pid := pending[0]
		pending = pending[1:]
		for _, child := range processChildren(pid) {
			if seen[child] {
				continue
			}
			seen[child] = true
			descendants = append(descendants, child)
			pending = append(pending, child)
		}
	}
	return descendants
}

// Read only the settings the fake client actually consumed, not launch disclosures
// that describe its declared fallback even when a built tree was handed.
func xbClientDeliveryProblem(r result, want string) error {
	_, settings, ok := strings.Cut(r.stdout, "XB_SETTINGS_BEGIN\n")
	if !ok {
		return fmt.Errorf("client did not print its settings")
	}
	settings, _, ok = strings.Cut(settings, "\nXB_SETTINGS_END\n")
	if !ok {
		return fmt.Errorf("client did not finish printing its settings")
	}
	var cfg struct {
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal([]byte(settings), &cfg); err != nil {
		return fmt.Errorf("client settings are not readable JSON: %w", err)
	}
	if len(cfg.Packages) != 1 || cfg.Packages[0] != want {
		return fmt.Errorf("client packages = %v, want only %q", cfg.Packages, want)
	}
	return nil
}

// Exercise the fake client's actual script and the same delivery assertion finish uses,
// with a real pack disclosure but without a jail, installer, agent or network.
func TestBackgroundAdvanceClientDeliveryUsesRenderedSettingsNotDisclosure(t *testing.T) {
	agent, ext, home := resolvedTempDir(t), resolvedTempDir(t), resolvedTempDir(t)
	xbManifests(t, agent, ext, "git+file:///tmp/xb-local-upstream?ref=main")
	p, problems := packload.LoadDir(ext, xbExt)
	if len(problems) != 0 {
		t.Fatalf("fixture manifest: %v", problems)
	}
	var disclosure string
	for _, claim := range packload.FootprintOf(p).Claims {
		disclosure += claim.LaunchDisclosureSentence() + "\n"
	}
	if !strings.Contains(disclosure, "falling back to xb-local-unbuilt where no tree is handed") {
		t.Fatal("fixture no longer reproduces the unconditional fallback disclosure")
	}
	if err := os.MkdirAll(filepath.Join(home, xbInto), 0o755); err != nil {
		t.Fatal(err)
	}
	xbWrite(t, filepath.Join(home, xbInto, "built.txt"), "XB_LOCAL_BUILD\n")
	for _, tc := range []struct {
		name, settings, want string
		bad                  bool
	}{
		{"built tree", `{"packages":["~/` + xbInto + `"]}`, "~/" + xbInto, false},
		{"fallback before admission", `{"packages":["xb-local-unbuilt"]}`, "xb-local-unbuilt", false},
		{"fallback after admission", `{"packages":["xb-local-unbuilt"]}`, "~/" + xbInto, true},
		{"tree before admission", `{"packages":["~/` + xbInto + `"]}`, "xb-local-unbuilt", true},
		{"tree and fallback together", `{"packages":["~/` + xbInto + `","xb-local-unbuilt"]}`, "~/" + xbInto, true},
		{"wrong entry despite disclosure naming the tree", `{"packages":["elsewhere"]}`, "~/" + xbInto, true},
		{"malformed settings", `{"packages":`, "~/" + xbInto, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xbWrite(t, filepath.Join(home, ".xbfixture", "settings.json"), tc.settings)
			cmd := exec.Command("bash", filepath.Join(agent, "client"))
			cmd.Env = append(os.Environ(), "HOME="+home, `YOLO_PROFILES={"xb-offline":{"provider":"xb-offline"}}`)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("local fake client: %v", err)
			}
			r := result{stdout: string(out), stderr: disclosure}
			if err := xbClientDeliveryProblem(r, tc.want); (err != nil) != tc.bad {
				t.Fatalf("client delivery error=%v, want error=%v\n%s", err, tc.bad, r.combined())
			}
		})
	}
	if err := xbClientDeliveryProblem(result{stderr: disclosure}, "~/"+xbInto); err == nil {
		t.Error("a declaration without client output passed as delivery")
	}
}
