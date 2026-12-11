package run

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// TestHousekeepingSlotBudgetDeferralDoesNotStampDeferredClasses verifies that when the
// housekeeping slot's wall-clock budget is exhausted, remaining expensive store classes
// are deferred and do not stamp their debounce files, leaving them due for a later launch.
func TestHousekeepingSlotBudgetDeferralDoesNotStampDeferredClasses(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()

	baseTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var now atomic.Int64
	now.Store(baseTime.UnixNano())

	o := &Options{
		Workspace:          ws,
		HousekeepingBudget: 1 * time.Second,
	}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) > 2 && argv[1] == "ps" && argv[2] == "-a" {
			return ExecResult{Ran: true, RC: 0}
		}
		return ExecResult{Ran: false}
	}

	// Advance clock past budget once store-outputs completes:
	// an event-driven trigger based on store-outputs writing its debounce stamp.
	o.Now = func() time.Time {
		if _, err := os.Stat(filepath.Join(paths.BuildDir(), "last-store-outputs-reap")); err == nil {
			return time.Unix(0, now.Load()).UTC().Add(10 * time.Second)
		}
		return time.Unix(0, now.Load()).UTC()
	}

	o.runHousekeeping("podman", reclaimConsent{}, "yolo-test")

	// Store-outputs was before budget exhaustion, so its debounce must be stamped.
	if _, err := os.Stat(filepath.Join(paths.BuildDir(), "last-store-outputs-reap")); err != nil {
		t.Fatalf("expected store-outputs to complete and stamp debounce, got %v", err)
	}

	// Deferred classes must NOT have their debounce stamped.
	for _, deferred := range []string{
		"cache",
		"copilot-pkg-versions",
		"mise-versions",
		"small-classes",
		"image-tars",
		"bundle-generations",
		"dev-bundles",
	} {
		stamp := filepath.Join(paths.BuildDir(), "last-"+deferred+"-reap")
		if _, err := os.Stat(stamp); !os.IsNotExist(err) {
			t.Errorf("deferred class %q stamped its debounce file at %s", deferred, stamp)
		}
		if due, _ := o.classDebounce(deferred); !due {
			t.Errorf("deferred class %q should still be due for the next launch", deferred)
		}
	}

	// Now run a second pass with fresh budget (and no clock advancement).
	now.Store(baseTime.Add(time.Minute).UnixNano())
	o.Now = func() time.Time { return time.Unix(0, now.Load()).UTC() }
	o.HousekeepingBudget = 10 * time.Second

	o.runHousekeeping("podman", reclaimConsent{}, "yolo-test")

	// Deferred classes should now have completed and stamped their debounce.
	for _, class := range []string{"small-classes", "image-tars"} {
		if due, _ := o.classDebounce(class); due {
			t.Errorf("class %q should now be debounced after successful pass", class)
		}
	}
}

// readyPodmanLaunch runs a podman launch whose keeper reports started, running, and ready,
// so tests can exercise post-ready housekeeping without starting a real container.
func readyPodmanLaunch(t *testing.T, mutate func(*Options)) {
	t.Helper()
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(yoloruntime.FromWorkspace(ws), false)) })
	saved := defaultKeeperSpawner
	t.Cleanup(func() { defaultKeeperSpawner = saved })
	defaultKeeperSpawner = func(_ *Options, planPath string, progress, lifeline, _ *os.File, _ []*os.File) (func() int, error) {
		removeKeeperPlan(planPath)
		prog, err := dupCloseOnExec(progress)
		if err != nil {
			return nil, err
		}
		life, err := dupCloseOnExec(lifeline)
		if err != nil {
			_ = prog.Close()
			return nil, err
		}
		for _, f := range []struct {
			tag     byte
			payload string
		}{
			{frameStarted, "4242"},
			{frameRunning, ""},
			{frameReady, ""},
		} {
			if err := writeFrame(prog, f.tag, []byte(f.payload)); err != nil {
				_ = prog.Close()
				_ = life.Close()
				return nil, err
			}
		}
		_ = prog.Close()
		return func() int {
			_, _ = io.Copy(io.Discard, life)
			_ = life.Close()
			return 0
		}, nil
	}

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: true, Ref: goldenImageRef} }
	o.RestoreTerminal = func() {}
	if mutate != nil {
		mutate(o)
	}
	Run(*o)
}

// TestHousekeepingSlotDoesNotBlockLaunchReadiness verifies that the housekeeping slot
// does not start before OnJailReady fires and that a paused slot after ready does not block
// runArmedSession or launch return.
func TestHousekeepingSlotDoesNotBlockLaunchReadiness(t *testing.T) {
	slotEntered := make(chan struct{})
	slotRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseSlot := func() { releaseOnce.Do(func() { close(slotRelease) }) }
	var readyFired, slotStartedBeforeReady atomic.Bool

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer releaseSlot()
		readyPodmanLaunch(t, func(o *Options) {
			o.HousekeepingSlotHook = func() {
				close(slotEntered)
				<-slotRelease
			}
			o.OnJailReady = func() {
				select {
				case <-slotEntered:
					slotStartedBeforeReady.Store(true)
				default:
				}
				readyFired.Store(true)
			}
		})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		releaseSlot()
		t.Fatal("launch did not return while housekeeping slot was paused")
	}
	select {
	case <-slotEntered:
	case <-time.After(10 * time.Second):
		releaseSlot()
		t.Fatal("housekeeping slot did not start after jail readiness")
	}
	releaseSlot()

	if slotStartedBeforeReady.Load() {
		t.Fatal("housekeeping slot started before OnJailReady fired")
	}
	if !readyFired.Load() {
		t.Fatal("OnJailReady did not fire")
	}
}

// TestNoLaunchTestOutlivesItsHousekeepingSlot: the housekeeping slot runs on its own goroutine
// (started after run.go's `ready` handoff) and reads HOME as it goes, so a test whose launch reaches
// the jail's start and returns while the slot still runs leaves it writing its debounce stamps under
// the NEXT test's HOME. That surfaced as "TempDir RemoveAll cleanup: directory not empty" in
// TestAssembleRunCmdForwardsTheHoldOptIn, which launches nothing: a `last-cache-reap` stamp landed
// in its HOME while its TempDir was being removed. dispatchOptions waits for the slot at cleanup,
// so a slot slowed past its launch's return has ended by the time its test has.
func TestNoLaunchTestOutlivesItsHousekeepingSlot(t *testing.T) {
	var reached, ended atomic.Bool
	t.Run("launch", func(t *testing.T) {
		readyPodmanLaunch(t, func(o *Options) {
			exec := o.Exec
			o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
				if inHousekeepingSlot() && !reached.Swap(true) {
					time.Sleep(300 * time.Millisecond)
					ended.Store(true)
				}
				return exec(argv, dir, env, timeout)
			}
		})
	})
	switch {
	case !reached.Load():
		t.Error("the launch's test returned before its housekeeping slot made its first runtime call " +
			"(or the slot makes none, and this test needs another way to slow it)")
	case !ended.Load():
		t.Error("the launch's test returned while its housekeeping slot still ran: the slot writes " +
			"under whatever HOME the next test sets")
	}
}

// inHousekeepingSlot reports whether the calling goroutine is running the housekeeping slot.
func inHousekeepingSlot() bool {
	buf := make([]byte, 64<<10)
	return strings.Contains(string(buf[:goruntime.Stack(buf, false)]), ".runHousekeeping(")
}
