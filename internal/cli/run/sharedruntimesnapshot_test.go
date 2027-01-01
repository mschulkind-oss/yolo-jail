package run

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

// TestReapSnapshotLiveNamesNetsOutTheStoppedJails pins what store_prune and mise resolve read from the
// launch's one listing: the running jails the orphan sweep left standing. A jail the runtime confirmed
// stopped is gone, so it is not live for them; a jail the sweep only attempted is still live.
func TestReapSnapshotLiveNamesNetsOutTheStoppedJails(t *testing.T) {
	snap := yoloContainerSnapshot{
		live:    map[string]struct{}{"yolo-a": {}, "yolo-b": {}},
		known:   true,
		reaped:  map[string]bool{"yolo-a": true, "yolo-b": true},
		stopped: map[string]bool{"yolo-a": true},
	}
	live, known := snap.liveNames()
	if !known {
		t.Fatal("liveNames known = false for an answered listing, want true")
	}
	if _, ok := live["yolo-a"]; ok {
		t.Errorf("stopped jail yolo-a still live: %v", live)
	}
	if _, ok := live["yolo-b"]; !ok || len(live) != 1 {
		t.Errorf("liveNames = %v, want only yolo-b (attempted but not stopped)", live)
	}
}

// TestReapSnapshotUnknownIsNeverNothingLive pins the fail-closed half: a sweep whose runtime query
// failed yields an unknown listing, which the store probes must not read as "no jail running".
func TestReapSnapshotUnknownIsNeverNothingLive(t *testing.T) {
	var asks int
	o := &Options{Exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		asks++
		return ExecResult{Ran: true, RC: 125, Stderr: "cannot connect"}
	}}
	snap := o.reapOrphanedJailsSnapshot("podman")
	if snap.known {
		t.Fatal("reap snapshot known after a failed runtime query, want unknown")
	}
	if live, known := snap.liveNames(); known || live != nil {
		t.Errorf("liveNames = (%v, %v) for an unknown listing, want (nil, false)", live, known)
	}
	if asks != 1 {
		t.Errorf("runtime asked %d times by the sweep, want 1", asks)
	}
}

// TestReapSnapshotDeclinesSweepWhenListingFails pins the reaper's own fail-closed rule: an unanswered
// listing reaps nothing and names no jail as reaped, so no orphan is stopped on a guess.
func TestReapSnapshotDeclinesSweepWhenListingFails(t *testing.T) {
	o := &Options{Exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 125}
	}}
	snap := o.reapOrphanedJailsSnapshot("podman")
	if len(snap.reaped) != 0 {
		t.Errorf("sweep reaped %v on an unknown listing, want none", snap.reaped)
	}
}

// reapedOrphanThroughStoreProbes runs the orphan sweep over one dead-owner jail whose stop answers stopRC,
// then runs PRUNE (startStoreProbes) on that sweep's listing and returns what PRUNE read as live.
func reapedOrphanThroughStoreProbes(t *testing.T, stopRC int) (live map[string]struct{}, known bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(ownerPIDDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(ownerPIDFile("yolo-orphan"), []byte(strconv.Itoa(999999)+"\n"), 0o644)

	o := &Options{
		Getenv: func(string) string { return "" },
		Now:    time.Now,
		Stdout: discardBuf(),
		Stderr: io.Discard,
	}
	fillDefaults(o)
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		key := strings.Join(argv, " ")
		if strings.Contains(key, "ps -a --format") {
			return ExecResult{Ran: true, RC: 0, Stdout: "yolo-orphan running\n"}
		}
		if strings.Contains(key, " stop ") {
			return ExecResult{Ran: true, RC: stopRC}
		}
		return ExecResult{Ran: false}
	}

	snap := o.reapOrphanedJailsSnapshot("podman")
	if !snap.reaped["yolo-orphan"] {
		t.Fatal("the sweep did not attempt to stop the dead-owner jail")
	}
	p := o.startStoreProbes("podman", newProgressCoordinator(io.Discard, progress.Config{}), snap)
	p.join()
	if !p.pruneRan {
		t.Fatal("PRUNE did not run")
	}
	return p.live, p.liveKnown
}

// TestFailedOrphanStopKeepsJailLiveForStoreProbes pins the fail-closed half of the shared listing: when
// the sweep's stop fails, PRUNE (and so mise) still reads the orphan as running. Treating it as gone would
// let prune and mise proceed as though a live jail had been removed.
func TestFailedOrphanStopKeepsJailLiveForStoreProbes(t *testing.T) {
	live, known := reapedOrphanThroughStoreProbes(t, 125)
	if !known {
		t.Fatal("PRUNE liveKnown = false after an answered listing, want true")
	}
	if _, ok := live["yolo-orphan"]; !ok {
		t.Errorf("PRUNE live = %v after a failed stop, want yolo-orphan still live", live)
	}
}

// TestConfirmedOrphanStopLeavesJailOutOfStoreProbes is the positive half: a stop the runtime answers
// successfully takes the jail out of PRUNE's live set.
func TestConfirmedOrphanStopLeavesJailOutOfStoreProbes(t *testing.T) {
	live, known := reapedOrphanThroughStoreProbes(t, 0)
	if !known {
		t.Fatal("PRUNE liveKnown = false after an answered listing, want true")
	}
	if _, ok := live["yolo-orphan"]; ok {
		t.Errorf("PRUNE live = %v after a confirmed stop, want yolo-orphan gone", live)
	}
}

// TestAPromptedLaunchListsTheRuntimeAgainForTheStoreProbes pins that a launch whose config question came
// after the orphan sweep does not hand the store probes that sweep's listing. Another workspace's jail
// starts while the question is up, with the launch lock released: PRUNE must see it and grant no prune.
func TestAPromptedLaunchListsTheRuntimeAgainForTheStoreProbes(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	t.Setenv("PATH", t.TempDir())
	ws := t.TempDir()
	cfgPath := filepath.Join(ws, "yolo-jail.toml")
	writeCfg := func(body string) {
		t.Helper()
		if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const changed = "[install]\nnix = [\"jq\"]\n"
	writeCfg(changed)

	// The early gate reads the config as it was approved, so the question is left to the launch's own
	// gate, which comes after the sweep.
	read := readWorkspaceForGateSeam
	early := true
	swapSeam(t, &readWorkspaceForGateSeam, func(dir string) (*config.WorkspaceRead, error) {
		if !early {
			return read(dir)
		}
		early = false
		writeCfg("")
		defer writeCfg(changed)
		return read(dir)
	})

	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		return image.LoadResult{OK: true, Ref: "localhost/yolo-jail:test"}
	}
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	asked, listedBefore, listedAfter := false, 0, 0
	o.Stdin = &promptReader{answer: "y", onPrompt: func() { asked = true }}
	assembled := false
	o.Perf = perf.New(o.Now, func(ev perf.Event) {
		if ev.Kind == perf.KindEnd && ev.Name == "launch.assemble_argv" {
			assembled = true
		}
	})
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if !assembled && strings.Contains(strings.Join(argv, " "), "ps -a --format") {
			if !asked {
				listedBefore++
				return ExecResult{Ran: true}
			}
			listedAfter++
			return ExecResult{Ran: true, Stdout: "yolo-started-meanwhile running\n"}
		}
		return ExecResult{Ran: true}
	}
	_ = Run(*o)

	if !asked || listedBefore == 0 || !assembled {
		t.Fatalf("fixture wrong: asked=%v, listings before the question=%d, assembled=%v\n%s",
			asked, listedBefore, assembled, errOut.String())
	}
	if listedAfter != 1 {
		t.Errorf("the runtime was listed %d times after the question, want 1 for the store probes", listedAfter)
	}
}
