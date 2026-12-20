package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalwait"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
)

const historyTestID = "r-0123456789abcdef0123456789abcdef"

// `yolo history r-<id>` in a jail prints how the request was answered, before the front door:
// no banner in what the agent reads.
func TestYoloHistoryOfARequestPrintsItsAnswerInAJail(t *testing.T) {
	now := time.Now()
	ws := waitWorkspace(t, approvalwait.Record{ID: historyTestID, Source: "github", State: approvalwait.StateAllowed,
		Filed: now.Add(-time.Minute), Decided: now.Add(-30 * time.Second), Answer: approvalwait.AnswerOnce,
		Via: approvalwait.ViaOnRequest, Hook: approvalwait.HookRan, Used: true, SpentAt: now, Command: "gh workflow run x.yml"})
	t.Setenv("YOLO_VERSION", "test")
	rc, out, errOut := runMainCaptured(t, "history", "-C", ws, historyTestID)
	if rc != 0 || !strings.Contains(out, "allowed once, by `yolo approve` from the on_request hook") || !strings.Contains(out, "Next: nothing to do: it ran.") {
		t.Fatalf("rc %d out %q err %q", rc, out, errOut)
	}
	if strings.Contains(errOut, "yolo-jail ") {
		t.Fatalf("the banner reached the agent's output:\n%s", errOut)
	}
}

// `yolo history requests` lists the workspace's requests, through the registry too.
func TestYoloHistoryRequestsLists(t *testing.T) {
	now := time.Now()
	ws := waitWorkspace(t, approvalwait.Record{ID: historyTestID, Source: "git", State: approvalwait.StatePending,
		Filed: now, Expires: now.Add(time.Hour), Command: "git push main"})
	t.Setenv("YOLO_VERSION", "test")
	rc, out, errOut := runMainCaptured(t, "history", "-C", ws, "requests")
	if rc != 0 || !strings.Contains(out, historyTestID) || !strings.Contains(out, "yolo wait "+historyTestID) {
		t.Fatalf("rc %d out %q err %q", rc, out, errOut)
	}
	rc, out, errOut = captureStd(t, func() int { return registry["history"]([]string{"history", "-C", ws, "--since", "1h", "requests"}) })
	if rc != 0 || !strings.Contains(out, historyTestID) {
		t.Fatalf("through the registry: rc %d out %q err %q", rc, out, errOut)
	}
}

func historyTestWorkspace(t *testing.T) string {
	t.Helper()
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return ws
}

// A workspace with no event record yet (pre-feature) says so and names launch.log and boot.log.
func TestYoloHistoryWithoutTheRecordNamesWhatAnswers(t *testing.T) {
	ws := historyTestWorkspace(t)
	if err := os.MkdirAll(filepath.Join(ws, ".yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLO_VERSION", "test")
	for _, args := range [][]string{{"history", "-C", ws}, {"history", "-C", ws, "launches"}} {
		rc, out, errOut := runMainCaptured(t, args...)
		if rc != 0 || !strings.Contains(out, "launch.log") || !strings.Contains(out, "boot.log") || !strings.Contains(out, "`yolo history requests`") {
			t.Fatalf("%v: rc %d out %q err %q", args, rc, out, errOut)
		}
	}
	rc, _, errOut := runMainCaptured(t, "history", "--since", "soon", "requests")
	if rc != approvalwait.ExitUsage || !strings.Contains(errOut, "yolo history --help") {
		t.Fatalf("bad --since: rc %d err %q", rc, errOut)
	}
}

func TestYoloHistoryDefaultLaunchWindowAndSubjects(t *testing.T) {
	ws := historyTestWorkspace(t)
	logsDir := filepath.Join(ws, ".yolo", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	launchLogText := "=== yolo launch 2026-11-03T03:00:00Z launch=L-20261103T030000Z-ae3a2fd4 ===\nline2\n=== launch done, rc=0 ===\n" +
		"=== yolo launch 2026-11-03T03:38:19Z launch=L-20261103T033819Z-ae3a2fd4 ===\nline5\n=== launch done, rc=0 ===\n"
	if err := os.WriteFile(filepath.Join(logsDir, "launch.log"), []byte(launchLogText), 0o644); err != nil {
		t.Fatal(err)
	}
	events := []jailhistory.Event{
		{T: "2026-11-03T03:00:00.000Z", Launch: "L-20261103T030000Z-ae3a2fd4", By: jailhistory.SideHost, Kind: jailhistory.KindLaunchStarted, Invocation: "yolo -- claude"},
		{T: "2026-11-03T03:38:12.000Z", Launch: "L-20261103T030000Z-ae3a2fd4", By: jailhistory.SideHost, Kind: jailhistory.KindJailEnded, EndedBy: "keeper", Reason: "the last session left"},
		{T: "2026-11-03T03:38:19.000Z", Launch: "L-20261103T033819Z-ae3a2fd4", By: jailhistory.SideHost, Kind: jailhistory.KindLaunchStarted, Invocation: "yolo -- claude --continue"},
		{T: "2026-11-03T03:38:20.000Z", Launch: "L-20261103T033819Z-ae3a2fd4", By: jailhistory.SideHost, Kind: jailhistory.KindConfigRequestSkipped, Source: "github", Capability: "dispatch_workflows", Values: []string{"release.yml"}, Next: "yolo allow github on_request dispatch_workflows"},
		{T: "2026-11-03T03:38:48.000Z", Launch: "L-20261103T033819Z-ae3a2fd4", By: jailhistory.SideJail, Kind: jailhistory.KindBootReady},
		{T: "2026-11-03T03:40:30.000Z", Launch: "L-20261103T033819Z-ae3a2fd4", By: jailhistory.SideHost, Kind: jailhistory.KindCallRan, ID: historyTestID, Source: "github", Command: "workflow run release.yml", Authority: "approval " + historyTestID, RC: jailhistory.IntPtr(0), ElapsedMS: jailhistory.Int64Ptr(1420)},
		{T: "2026-11-03T03:41:00.000Z", Launch: "L-20261103T033819Z-ae3a2fd4", By: jailhistory.SideHost, Kind: jailhistory.KindHostRunDone, ID: "hr-1", Label: "deploy-check", Exit: jailhistory.IntPtr(0)},
	}
	for _, ev := range events {
		if err := jailhistory.Append(ws, ev); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("YOLO_VERSION", "test")

	// Default window: current launch only, with launch.log line range and Next: yolo allow.
	rc, out, errOut := runMainCaptured(t, "history", "-C", ws)
	if rc != 0 {
		t.Fatalf("bare history rc %d err %q", rc, errOut)
	}
	if !strings.Contains(out, "L-20261103T033819Z-ae3a2fd4") || !strings.Contains(out, "launch.log:4-6") {
		t.Fatalf("missing current launch header or log range:\n%s", out)
	}
	if strings.Contains(out, "L-20261103T030000Z-ae3a2fd4") {
		t.Fatalf("default window should exclude prior launch:\n%s", out)
	}
	if !strings.Contains(out, "yolo allow github on_request dispatch_workflows") {
		t.Fatalf("missing Next allow command:\n%s", out)
	}

	// `launches` shows both launches.
	rc, out, errOut = runMainCaptured(t, "history", "-C", ws, "launches")
	if rc != 0 || !strings.Contains(out, "L-20261103T030000Z-ae3a2fd4") || !strings.Contains(out, "L-20261103T033819Z-ae3a2fd4") {
		t.Fatalf("launches: rc %d out %q err %q", rc, out, errOut)
	}

	// `config` shows the skipped request.
	rc, out, errOut = runMainCaptured(t, "history", "-C", ws, "config")
	if rc != 0 || !strings.Contains(out, "dispatch_workflows") {
		t.Fatalf("config: rc %d out %q err %q", rc, out, errOut)
	}

	// `<label>` shows host-run events.
	rc, out, errOut = runMainCaptured(t, "history", "-C", ws, "deploy-check")
	if rc != 0 || !strings.Contains(out, "deploy-check") || !strings.Contains(out, "exit 0") {
		t.Fatalf("host-run label: rc %d out %q err %q", rc, out, errOut)
	}

	// `--json` outputs valid JSONL.
	rc, out, errOut = runMainCaptured(t, "history", "-C", ws, "--json")
	if rc != 0 {
		t.Fatalf("--json rc %d err %q", rc, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 5 {
		t.Fatalf("--json got %d lines, want 5:\n%s", len(lines), out)
	}
	var parsed jailhistory.Event
	if err := json.Unmarshal([]byte(lines[0]), &parsed); err != nil || parsed.Kind != jailhistory.KindLaunchStarted {
		t.Fatalf("first json line invalid: %q err=%v", lines[0], err)
	}
}

func TestYoloHistoryHostStoreContradictionMarked(t *testing.T) {
	ws := historyTestWorkspace(t)
	if err := jailhistory.Append(ws, jailhistory.Event{
		T:      "2026-11-03T03:40:00.000Z",
		Launch: "L-20261103T033819Z-ae3a2fd4",
		By:     jailhistory.SideJail,
		Kind:   jailhistory.KindRequestAnswered,
		ID:     historyTestID,
		Source: "github",
		Answer: "once",
	}); err != nil {
		t.Fatal(err)
	}
	// Run on the host (not in jail) with isolated XDG_DATA_HOME so host store has no such request.
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	rc, out, errOut := runMainCaptured(t, "history", "-C", ws)
	if rc != 0 {
		t.Fatalf("host history rc %d err %q", rc, errOut)
	}
	if !strings.Contains(out, "[contradicts host store:") {
		t.Fatalf("forged jail request.answered was not marked as contradicting host store:\n%s", out)
	}
}

// `yolo history --last 5` names the flags history has, rather than only refusing it.
func TestYoloHistoryCountFlagRefusalNamesTheRealFlags(t *testing.T) {
	ws := historyTestWorkspace(t)
	for _, argv := range [][]string{
		{"history", "-C", ws, "--last", "5"},
		{"history", "-C", ws, "requests", "--last", "5"},
		{"history", "-C", ws, "-n", "5"},
	} {
		rc, _, errOut := runMainCaptured(t, argv...)
		if rc != approvalwait.ExitUsage || !strings.Contains(errOut, "no count flag") ||
			!strings.Contains(errOut, "--since 2h") || !strings.Contains(errOut, "older refusal") ||
			!strings.Contains(errOut, "only changes the output format") {
			t.Fatalf("%v: rc %d err %q", argv, rc, errOut)
		}
		if n := strings.Count(errOut, "yolo history --help"); n != 1 {
			t.Fatalf("%v: help pointer appears %d times in %q", argv, n, errOut)
		}
	}
}
