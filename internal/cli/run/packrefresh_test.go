package run

import (
	"bytes"
	"context"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// packrefresh_test.go pins the launch-time pack refresh at the RUN PIPELINE: that a launch
// really calls it (the call site, not just the callee — delete `o.refreshPacks()` from Run and
// TestLaunchFetchesANeverInstalledGitPack goes red), that it is a no-op in a jail, and that it
// never reaches the network for an embedded or local pack. The policy itself is pinned in
// internal/packsrc/refresh_test.go.

// refreshGitRepo builds a real git repo holding a minimal pack named gp, on `main`.
func refreshGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	files := map[string]string{
		"pack.json":               `{"name":"gp"}`,
		"skills/gpskill/SKILL.md": "---\nname: gpskill\ndescription: from git\n---\nbody\n",
	}
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-qm", "gp"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ())), "GIT_AUTHOR_NAME=t",
			"GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// hostRefreshEnv states the delivery situation: a host (no YOLO_VERSION) with no staged tree.
func hostRefreshEnv(t *testing.T) string {
	t.Helper()
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	return home
}

// THE CALL SITE. A launch whose config names a git pack nobody ever installed comes up with
// that pack staged — the refresh fetched it before staging resolved it — and says so.
// Without the refresh, stagePacks' PackRoot fails "never been fetched" and Run returns 1.
func TestLaunchFetchesANeverInstalledGitPack(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	ws := t.TempDir()

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
	o.Timing = true
	// Read inside the backend call: the launch's pack tree is its own and goes when Run returns.
	var staged string
	var stagedErr error
	o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, packRoot string, _ macosuser.HomeOverlay, _ macosuser.HostContext, _ bool, _ *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		staged = packRoot
		_, stagedErr = os.Stat(filepath.Join(staged, "gp", "skills", "gpskill", "SKILL.md"))
		return 0
	}
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}
	if staged == "" || stagedErr != nil {
		t.Errorf("the never-installed git pack was not staged under %q: %v\nstderr:\n%s", staged, stagedErr, stderr.String())
	}
	if !strings.Contains(stderr.String(), "Fetched pack gp: main → ") {
		t.Errorf("the launch did not disclose the fetch:\n%s", stderr.String())
	}
	data, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"start  ", "end    "} {
		if n := strings.Count(string(data), kind+"launch.refresh_configured_packs"); n != 1 {
			t.Fatalf("refresh phase %s: count=%d, want one", kind, n)
		}
	}
	l, err := packsrc.LoadLock(packsrc.LockPath(paths.UserConfigPath()))
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := l.Get("gp"); !ok || len(e.Commit) != 40 || e.Ref != "main" {
		t.Errorf("the launch did not record the pack in the lockfile: %+v (present %v)", e, ok)
	}
}

// IN-JAIL THE REFRESH DOES NOTHING: the jail has no pack store and no git credentials. The
// control half proves the same config does fetch on a host, so the first half is not passing
// for an unrelated reason.
func TestRefreshConfiguredPacksIsANoOpInAJail(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	mirrors := filepath.Join(paths.PacksDir(), "mirrors")

	var said []string
	say := func(s string) { said = append(said, s) }
	t.Setenv("YOLO_VERSION", "0.0.0-test")
	RefreshConfiguredPacks(say, say)
	if _, err := os.Stat(mirrors); err == nil {
		t.Fatalf("an in-jail refresh fetched into %s", mirrors)
	}
	if len(said) != 0 {
		t.Errorf("an in-jail refresh printed %q", said)
	}

	t.Setenv("YOLO_VERSION", "")
	RefreshConfiguredPacks(say, say)
	if entries, err := os.ReadDir(mirrors); err != nil || len(entries) != 1 {
		t.Errorf("control: a host refresh did not fetch (%v, %v)", entries, err)
	}
}

// EMBEDDED AND LOCAL PACKS NEVER REACH THE STORE: nothing is fetched, locked or stamped for
// them, and nothing is said. A git binary that does not exist would make any attempt fail
// loudly, but the assertion is on the store, which is where any attempt would leave a trace.
func TestRefreshConfiguredPacksLeavesEmbeddedAndLocalPacksAlone(t *testing.T) {
	home := hostRefreshEnv(t)
	local := t.TempDir()
	writeUserPacks(t, home, `["claude", {"name": "mine", "source": "file://`+local+`"}]`)

	var said []string
	say := func(s string) { said = append(said, s) }
	RefreshConfiguredPacks(say, say)
	if _, err := os.Stat(paths.PacksDir()); err == nil {
		entries, _ := os.ReadDir(paths.PacksDir())
		t.Errorf("a refresh of embedded and local packs wrote into the pack store: %v", entries)
	}
	if len(said) != 0 {
		t.Errorf("nothing was fetched, but the refresh printed %q", said)
	}
	if _, err := os.Stat(packsrc.LockPath(paths.UserConfigPath())); err == nil {
		t.Error("a refresh of embedded and local packs wrote the lockfile")
	}
}

// A --DRY-RUN LAUNCH FETCHES NOTHING: it materializes nothing, and a fetch, a checkout and a
// lockfile rewrite would all be materializing. TestLaunchFetchesANeverInstalledGitPack is the
// control — the same config, without --dry-run, fetches.
func TestDryRunLaunchDoesNotRefreshPacks(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, t.TempDir(), "macos-user", &stdout, &stderr, nil)
	o.DryRun = true
	o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, _ string, _ macosuser.HomeOverlay, _ macosuser.HostContext, _ bool, _ *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		return 0
	}
	_ = Run(*o)
	if _, err := os.Stat(filepath.Join(paths.PacksDir(), "mirrors")); err == nil {
		t.Errorf("a --dry-run launch fetched a pack\nstderr:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), "Fetched pack") {
		t.Errorf("a --dry-run launch disclosed a fetch:\n%s", stderr.String())
	}
}

// (e) AT THE CALL SITE: a failed fetch with a cached copy reaches the WARN callback as the one
// "could not refresh" line. Deleting the warn(o.Warning()) loop from RefreshConfiguredPacks
// fails here; the packsrc tests pin only the line's text.
func TestRefreshConfiguredPacksWarnsWhenAFetchFailsOverACachedCopy(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	RefreshConfiguredPacks(func(string) {}, func(string) {})
	// Stale the branch's stamp and take the remote away, so the next refresh fetches and fails.
	if err := os.RemoveAll(filepath.Join(paths.PacksDir(), "stamps")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo, repo+".gone"); err != nil {
		t.Fatal(err)
	}
	var said, warned []string
	RefreshConfiguredPacks(func(s string) { said = append(said, s) }, func(s string) { warned = append(warned, s) })
	if len(warned) != 1 || !strings.Contains(warned[0], "pack gp: could not check origin main") ||
		!strings.Contains(warned[0], "running the held") || !strings.Contains(warned[0], "`yolo pack update`") {
		t.Errorf("warn got %q (say got %q), want the one held-copy warning", warned, said)
	}
}

// THE DEADLINE AT THE CALL SITE (LPC-D3/D4): the phase's context comes from packCheckStart, so a
// launch whose phase has already run out runs the held copy with the one warning, says nothing else,
// and never refuses. Deleting the Check from refreshConfiguredPacks' Refresh call fails here: the
// remote is reachable and unmoved, so only the deadline can produce the warning.
func TestLaunchPackCheckDeadlineRunsTheHeldCopyAndWarns(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	RefreshConfiguredPacks(func(string) {}, func(string) {})
	// Clear the throttle stamp from the initial seed so the launch check actually runs.
	if err := os.RemoveAll(filepath.Join(paths.PacksDir(), "stamps")); err != nil {
		t.Fatal(err)
	}

	prev := packCheckStart
	t.Cleanup(func() { packCheckStart = prev })
	packCheckStart = func() (*packsrc.PackCheck, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // the phase's deadline has fired
		return &packsrc.PackCheck{Ctx: ctx, Limit: packsrc.PackCheckDeadline}, cancel
	}
	var said, warned []string
	RefreshConfiguredPacks(func(s string) { said = append(said, s) }, func(s string) { warned = append(warned, s) })
	if len(warned) != 1 || !strings.Contains(warned[0], "pack gp: could not check origin main (") ||
		!strings.Contains(warned[0], "timed out after 5s) — running the held ") || len(said) != 0 {
		t.Errorf("warn got %q, say got %q, want the one timed-out warning and nothing said", warned, said)
	}
}

// AN UNMOVED PACK PRINTS NOTHING (LPC-D5): a second launch against an unchanged remote says and warns
// nothing at all.
func TestLaunchPackCheckOfAnUnmovedPackIsSilent(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	RefreshConfiguredPacks(func(string) {}, func(string) {})
	var said, warned []string
	RefreshConfiguredPacks(func(s string) { said = append(said, s) }, func(s string) { warned = append(warned, s) })
	if len(said) != 0 || len(warned) != 0 {
		t.Errorf("an unmoved pack printed: said %q, warned %q", said, warned)
	}
}

// THE LAUNCH'S STORE is bounded by LaunchFetchTimeout and Detached. The struct half pins the
// constructor; the behavioral half pins that RefreshConfiguredPacks fetches THROUGH it: a git
// on PATH records whether it ran as the leader of its own session, which only Detached does.
func TestLaunchRefreshRunsGitDetachedWithTheLaunchBudget(t *testing.T) {
	if s := launchStore(); s.Timeout != packsrc.LaunchFetchTimeout || !s.Detached {
		t.Errorf("launchStore() = %+v, want Timeout %v and Detached", s, packsrc.LaunchFetchTimeout)
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc: the session check below reads /proc/<pid>/stat")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "sessions")
	script := "#!/bin/sh\nread -r _ _ _ _ _ sid _ < /proc/$$/stat\necho \"$$ $sid\" >> '" + log +
		"'\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	RefreshConfiguredPacks(func(string) {}, func(string) {})
	data, err := os.ReadFile(log)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		t.Fatalf("the refresh ran no git through PATH: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if f := strings.Fields(line); len(f) != 2 || f[0] != f[1] {
			t.Errorf("git ran inside the caller's session (pid sid = %q): not Detached", line)
		}
	}
}

// A launch's pack refresh can be a network fetch (bounded at LaunchFetchTimeout per
// mirror), so it runs under a progress line on the launch stream. Through Run, so the
// call site in refreshPacks is what is pinned.
func TestTheLaunchPackRefreshIsNarrated(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	ws := t.TempDir()

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
	o.Timing = true
	o.Progress = immediate
	o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, _ string, _ macosuser.HomeOverlay, _ macosuser.HostContext, _ bool, _ *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		return 0
	}
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}
	data, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName))
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"start  launch.refresh_configured_packs", "end    launch.refresh_configured_packs  dur="} {
		if strings.Count(string(data), phase) != 1 {
			t.Fatalf("production launch must record one %s: %s", phase, data)
		}
	}
	if !strings.Contains(stderr.String(), "Checking fetched packs for updates: done (") {
		t.Errorf("the pack refresh was not narrated on the launch stream:\n%s", stderr.String())
	}
}

func TestRefreshPacksReportsNoPhaseForSkippedWork(t *testing.T) {
	for _, mode := range []string{"dry run", "in jail", "local only"} {
		t.Run(mode, func(t *testing.T) {
			home := hostRefreshEnv(t)
			selection := `[ {"name":"mine", "source":"file://` + t.TempDir() + `"} ]`
			if mode != "local only" {
				selection = `[{"name":"gp", "source":"git+file://` + refreshGitRepo(t) + `?ref=main"}]`
			}
			writeUserPacks(t, home, selection)
			var stdout, stderr bytes.Buffer
			o := dispatchOptions(t, t.TempDir(), "macos-user", &stdout, &stderr, nil)
			if mode == "dry run" {
				o.DryRun = true
			}
			if mode == "in jail" {
				t.Setenv("YOLO_VERSION", "test")
			}
			var events []perf.Event
			o.Perf = perf.New(nil, func(e perf.Event) { events = append(events, e) })
			o.refreshPacks()
			assertPhaseEvents(t, events, "launch.refresh_configured_packs", false)
		})
	}
}

func TestRefreshPacksSkipsNarrowedSealedBuildJails(t *testing.T) {
	cases := []struct {
		name        string
		sealed      bool
		onlyPacks   []string
		wantRefresh bool
	}{
		{name: "sealed narrowed to target", sealed: true, onlyPacks: []string{"target"}, wantRefresh: false},
		{name: "sealed narrowed to empty", sealed: true, onlyPacks: []string{}, wantRefresh: false},
		{name: "unsealed", sealed: false, onlyPacks: nil, wantRefresh: true},
		{name: "unsealed with OnlyPacks", sealed: false, onlyPacks: []string{"target"}, wantRefresh: true},
		{name: "sealed un-narrowed", sealed: true, onlyPacks: nil, wantRefresh: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := hostRefreshEnv(t)
			repo := refreshGitRepo(t)
			writeUserPacks(t, home, `[{"name":"gp","source":"git+file://`+repo+`?ref=main"}]`)

			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Skip("git not available")
			}
			bin := t.TempDir()
			gitLog := filepath.Join(t.TempDir(), "git-calls")
			script := "#!/bin/sh\necho \"$@\" >> '" + gitLog + "'\nexec '" + realGit + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			var checkCalls int
			prev := packCheckStart
			t.Cleanup(func() { packCheckStart = prev })
			packCheckStart = func() (*packsrc.PackCheck, context.CancelFunc) {
				checkCalls++
				return prev()
			}

			var stdout, stderr bytes.Buffer
			o := dispatchOptions(t, t.TempDir(), "macos-user", &stdout, &stderr, nil)
			o.Sealed = tc.sealed
			o.OnlyPacks = tc.onlyPacks
			var events []perf.Event
			o.Perf = perf.New(nil, func(e perf.Event) { events = append(events, e) })

			o.refreshPacks()

			assertPhaseEvents(t, events, "launch.refresh_configured_packs", tc.wantRefresh)

			gitData, _ := os.ReadFile(gitLog)
			gitInvocations := len(strings.FieldsFunc(string(gitData), func(r rune) bool { return r == '\n' }))
			if tc.wantRefresh {
				if checkCalls != 1 {
					t.Errorf("packCheckStart calls = %d, want 1", checkCalls)
				}
				if gitInvocations == 0 {
					t.Errorf("git invocations = 0, want > 0")
				}
			} else {
				if checkCalls != 0 {
					t.Errorf("packCheckStart calls = %d, want 0", checkCalls)
				}
				if gitInvocations != 0 {
					t.Errorf("git invocations = %d, want 0:\n%s", gitInvocations, string(gitData))
				}
			}
		})
	}
}

// A pack with a `local` clone ALWAYS says which copy runs (docs/reference/local-pack-clones.md#which-lines-a-launch-prints): its bytes may
// be uncommitted work, which is a disclosure. A line that is a warning goes to warn, the rest to say; a pack with
// no decision prints nothing of this kind. The decision itself is pinned in internal/packsrc/localcopy_test.go.
func TestRefreshOutcomesSayWhichCopyOfALocalPackRuns(t *testing.T) {
	var said, warned []string
	sayOutcomes([]packsrc.Outcome{
		{Name: "plain"},
		{Name: "tillr", Local: &packsrc.LocalCopyDecision{Line: "local ~/src/tillr (working tree, equal to origin)"}},
		{Name: "loud", Local: &packsrc.LocalCopyDecision{Line: "local ~/src/loud (working tree) is behind origin by 3 and has uncommitted changes", Warn: true}},
	}, func(s string) { said = append(said, s) }, func(s string) { warned = append(warned, s) })
	if len(said) != 1 || said[0] != "tillr  local ~/src/tillr (working tree, equal to origin)" {
		t.Errorf("said = %q, want the one disclosure line for tillr", said)
	}
	if len(warned) != 1 || !strings.HasPrefix(warned[0], "loud  local ~/src/loud") {
		t.Errorf("warned = %q, want the one warning line for loud", warned)
	}
}

func TestRefreshPacksWiresPerfToPacksrc(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, t.TempDir(), "macos-user", &stdout, &stderr, nil)
	var events []perf.Event
	o.Perf = perf.New(nil, func(e perf.Event) { events = append(events, e) })

	o.refreshPacks()

	for _, name := range []string{
		"launch.refresh_configured_packs",
		"refresh.load_lock",
		"refresh.mirror_lock",
		"refresh.fetch_step",
		"refresh.materialize",
		"refresh.lockfile_write",
	} {
		assertPhaseEvents(t, events, name, true)
	}
}
