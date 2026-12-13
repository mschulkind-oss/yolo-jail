package run

// keeperstartingtab_test.go pins JL-D90 (settling OQ-JL10's starting-tab case): when the launch
// that is starting a container jail is interrupted after the keeper has released the launch lock
// at awaitRunning (so a second tab could join), the keeper checks the session lock before ending
// the jail. If no other session holds it, the keeper takes LOCK_EX|LOCK_NB and unwinds immediately.
// If another session holds it (or the lock cannot be read, JL-P3), the keeper finishes booting for
// the waiting session(s), watches the session lock during beforeReady so an early drain ends the
// jail without waiting for boot, and runs `yolo-entrypoint --yolo-abandon-provisioning` at ready
// so the waiting tab takes over provisioning at once instead of waiting claimWaitLimit.

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// gatedBootArgv returns a main-process shell command that prints a boot line, waits until either
// readyGate or stop exists, prints BootReadyLine when readyGate exists, and then holds until stop.
func gatedBootArgv(dir, readyGate string) []string {
	stopFile := filepath.Join(dir, "stop")
	script := recordPID(dir) +
		`echo "a boot line" >&2; ` +
		holdUntilAny(readyGate, stopFile) + `; ` +
		`if [ -e ` + shquote.Quote(readyGate) + ` ]; then echo "` + entrypoint.BootReadyLine + `" >&2; fi; ` +
		holdUntil(stopFile) + `; exit 143`
	return []string{"sh", "-c", script}
}

// holdLaunchLockForTest opens and exclusively locks cname's launch lock file for handing to a
// keeper under test, matching how a fresh launch transfers its launch lock.
func holdLaunchLockForTest(t *testing.T, cname string) *os.File {
	t.Helper()
	o := goldenOptions(t.TempDir(), t.TempDir())
	o.holdLaunchLock(cname)
	if o.launchLock == nil {
		t.Fatalf("could not hold launch lock for %s", cname)
	}
	f := o.launchLock.f
	o.launchLock.handOff()
	o.launchLock = nil
	t.Cleanup(func() { releaseLock(f) })
	return f
}

// awaitLogContains waits until the keeper log for cname contains needle, or fails the test after a
// generous timeout.
func awaitLogContains(t *testing.T, cname, needle string) string {
	t.Helper()
	path := keeperLogPath(cname)
	deadline := time.Now().Add(15 * time.Second)
	for {
		raw, _ := os.ReadFile(path)
		if strings.Contains(string(raw), needle) {
			return string(raw)
		}
		if time.Now().After(deadline) {
			t.Fatalf("keeper log never contained %q:\n%s", needle, raw)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// startGatedKeeper runs a keeper in-process with a real launch lock and a boot gated on readyGate.
func startGatedKeeper(t *testing.T, cname string, customExec func(base func([]string, string, []string, time.Duration) ExecResult) func([]string, string, []string, time.Duration) ExecResult) (
	jail *fakeJail, readyGate string, progR, lifeW *os.File, done chan int,
) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	emptyLoopholeDirs(t)
	jail = newFakeJail(t, cname)
	readyGate = filepath.Join(jail.dir, "ready-gate")
	launchLock := holdLaunchLockForTest(t, cname)

	cfg, err := encodeConfig(jsonx.NewOrderedMap())
	if err != nil {
		t.Fatal(err)
	}
	plan := &keeperPlan{
		Build:      keeperBuildStamp(),
		Workspace:  t.TempDir(),
		Cname:      cname,
		Runtime:    "podman",
		Config:     cfg,
		SocketsDir: hostServiceSocketsDir(cname, false),
		RunCmd:     gatedBootArgv(jail.dir, readyGate),
		ImageRef:   "the-image",
	}
	progR, progW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	lifeR, lifeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = progR.Close(); _ = lifeW.Close() })
	done = make(chan int, 1)
	execFn := jail.exec
	if customExec != nil {
		execFn = customExec(jail.exec)
	}
	go func() {
		rc := runKeeper(plan, KeeperSeams{}, progW, lifeR, launchLock, nil, make(chan os.Signal, 2), func(o *Options) {
			o.Exec = execFn
			o.PIDAlive = func(int) bool { return false }
			o.LookPath = func(string) (string, bool) { return "", false }
			o.PathExists = func(string) bool { return false }
			o.StartDetached = func([]string, *os.File) error { return nil }
		})
		_ = progW.Close()
		done <- rc
	}()
	return jail, readyGate, progR, lifeW, done
}

// TestKeeperLifelineBeforeLaunchLockReleaseUnwindsImmediately pins JL-D90 test 1: a lifeline EOF
// before releaseLaunchLockAtRunning unwinds immediately with launchGoneReason even if another
// process happens to touch the session lock, because the launch lock prevented any real attach.
func TestKeeperLifelineBeforeLaunchLockReleaseUnwindsImmediately(t *testing.T) {
	cname := "yolo-jld90-before-release"
	var mu sync.Mutex
	allowRunning := false
	jail, _, progR, lifeW, done := startGatedKeeper(t, cname, func(base func([]string, string, []string, time.Duration) ExecResult) func([]string, string, []string, time.Duration) ExecResult {
		return func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
			joined := strings.Join(argv, " ")
			if strings.Contains(joined, "ps -q") {
				mu.Lock()
				ok := allowRunning
				mu.Unlock()
				if !ok {
					// Container not seen running yet, so awaitRunning has not released the launch lock.
					return ExecResult{Ran: true}
				}
			}
			return base(argv, dir, env, timeout)
		}
	})
	var out, errOut, jailOut, jailErr lockedBuffer
	ready := relayKeeper(progR, &out, &errOut, &jailOut, &jailErr, keeperEvents{
		spawned: func() {
			// Close lifeline before awaitRunning can see the container running or release the launch lock.
			_ = lifeW.Close()
			// Unblock ps -q so awaitStartSettled observes the container and stops it cleanly.
			mu.Lock()
			allowRunning = true
			mu.Unlock()
		},
	})
	if ready {
		t.Fatal("relay saw ready when lifeline closed before launch-lock release")
	}
	select {
	case rc := <-done:
		if rc != 1 {
			t.Errorf("keeper exited %d, want 1", rc)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("keeper did not unwind after lifeline closed before launch-lock release")
	}
	if jail.stopCount() != 1 {
		t.Errorf("stopCount = %d, want 1", jail.stopCount())
	}
	if rec, _ := readJailStop(cname); rec.Reason != launchGoneReason(os.Getpid()) {
		t.Errorf("stop reason = %q, want %q", rec.Reason, launchGoneReason(os.Getpid()))
	}
}

// TestKeeperLifelineAfterLaunchLockReleaseWithNoOtherSessionUnwinds pins JL-D90 test 2: after
// releaseLaunchLockAtRunning, a lifeline EOF with no other session acquires LOCK_EX|LOCK_NB on the
// session lock (so a concurrent arrival sees errKeeperDraining) and unwinds immediately.
func TestKeeperLifelineAfterLaunchLockReleaseWithNoOtherSessionUnwinds(t *testing.T) {
	cname := "yolo-jld90-after-release-alone"
	stopSawDrain := make(chan bool, 1)
	jail, _, progR, lifeW, done := startGatedKeeper(t, cname, func(base func([]string, string, []string, time.Duration) ExecResult) func([]string, string, []string, time.Duration) ExecResult {
		return func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
			if len(argv) > 1 && argv[1] == "stop" {
				// While the keeper stops the jail, it must hold the exclusive session lock so a
				// concurrent arrival sees errKeeperDraining instead of attaching.
				_, _, err := takeSessionLock(cname)
				select {
				case stopSawDrain <- (err == errKeeperDraining):
				default:
				}
			}
			return base(argv, dir, env, timeout)
		}
	})
	var out, errOut, jailOut, jailErr lockedBuffer
	ready := relayKeeper(progR, &out, &errOut, &jailOut, &jailErr, keeperEvents{
		running: func() { _ = lifeW.Close() },
	})
	if ready {
		t.Fatal("relay saw ready when lone starting tab closed lifeline after launch-lock release")
	}
	select {
	case rc := <-done:
		if rc != 1 {
			t.Errorf("keeper exited %d, want 1", rc)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("keeper did not unwind when lone starting tab closed lifeline after launch-lock release")
	}
	select {
	case drained := <-stopSawDrain:
		if !drained {
			t.Error("during stop, a concurrent arrival did not see errKeeperDraining (keeper did not hold LOCK_EX|LOCK_NB)")
		}
	default:
		t.Error("stop was never called")
	}
	if jail.stopCount() != 1 {
		t.Errorf("stopCount = %d, want 1", jail.stopCount())
	}
	if rec, _ := readJailStop(cname); rec.Reason != launchGoneReason(os.Getpid()) {
		t.Errorf("stop reason = %q, want %q", rec.Reason, launchGoneReason(os.Getpid()))
	}
}

// TestKeeperLifelineAfterLaunchLockReleaseContinuesForWaitingSessionAndAbandonsProvisioning pins
// JL-D90 test 3: after releaseLaunchLockAtRunning, a lifeline EOF while another session holds the
// shared session lock logs continuation, finishes boot on jm.ready, invokes the abandon-provisioning
// hook (`--yolo-abandon-provisioning`), and stays up until the other session drops its lock.
func TestKeeperLifelineAfterLaunchLockReleaseContinuesForWaitingSessionAndAbandonsProvisioning(t *testing.T) {
	cname := "yolo-jld90-continue-for-other"
	jail, readyGate, progR, lifeW, done := startGatedKeeper(t, cname, nil)

	other := holdAnotherSession(t, cname)
	var out, errOut, jailOut, jailErr lockedBuffer
	runningSeen := make(chan struct{})
	go func() {
		relayKeeper(progR, &out, &errOut, &jailOut, &jailErr, keeperEvents{
			running: func() { close(runningSeen) },
		})
	}()

	select {
	case <-runningSeen:
	case <-time.After(15 * time.Second):
		t.Fatal("keeper never reported container running")
	}
	// Starting tab dies after launch-lock release while other session holds the session lock.
	_ = lifeW.Close()

	awaitLogContains(t, cname, "Continuing for its other sessions")
	select {
	case rc := <-done:
		t.Fatalf("keeper exited %d while waiting session still held the lock", rc)
	default:
	}
	if jail.stopCount() != 0 {
		t.Fatalf("keeper stopped the jail %d times while waiting session held the lock", jail.stopCount())
	}

	// Let pid 1 finish booting; keeper should reach ready and invoke --yolo-abandon-provisioning.
	if err := os.WriteFile(readyGate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	awaitLogContains(t, cname, "keeps "+cname+" running until its last session quits")

	jail.mu.Lock()
	var sawAbandon bool
	for _, call := range jail.calls {
		if strings.Contains(call, entrypoint.AbandonProvisioningArg) {
			sawAbandon = true
			break
		}
	}
	jail.mu.Unlock()
	if !sawAbandon {
		t.Errorf("keeper did not invoke %s at ready; calls: %v", entrypoint.AbandonProvisioningArg, jail.calls)
	}
	select {
	case rc := <-done:
		t.Fatalf("keeper exited %d after ready while waiting session still held the lock", rc)
	default:
	}

	// Waiting session leaves -> keeper drains and tears down cleanly.
	other.release()
	select {
	case rc := <-done:
		if rc != 0 {
			t.Errorf("keeper exited %d after last session left, want 0", rc)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("keeper did not drain after waiting session released its lock")
	}
	if jail.stopCount() != 1 {
		t.Errorf("stopCount = %d, want 1", jail.stopCount())
	}
	if rec, _ := readJailStop(cname); rec.Reason != lastSessionLeftReason {
		t.Errorf("stop reason = %q, want %q", rec.Reason, lastSessionLeftReason)
	}
}

// TestKeeperLifelineAfterLaunchLockReleaseDrainsBeforeReadyWhenWaitingSessionLeaves pins JL-D90
// test 4: after releaseLaunchLockAtRunning, the starting tab leaves while another session holds
// the session lock, and then that waiting session also leaves before jm.ready — `<-drained` ends
// the jail immediately during beforeReady without waiting for boot to finish.
func TestKeeperLifelineAfterLaunchLockReleaseDrainsBeforeReadyWhenWaitingSessionLeaves(t *testing.T) {
	cname := "yolo-jld90-early-drain"
	jail, _, progR, lifeW, done := startGatedKeeper(t, cname, nil)

	other := holdAnotherSession(t, cname)
	var out, errOut, jailOut, jailErr lockedBuffer
	runningSeen := make(chan struct{})
	go func() {
		relayKeeper(progR, &out, &errOut, &jailOut, &jailErr, keeperEvents{
			running: func() { close(runningSeen) },
		})
	}()

	select {
	case <-runningSeen:
	case <-time.After(15 * time.Second):
		t.Fatal("keeper never reported container running")
	}
	_ = lifeW.Close()
	awaitLogContains(t, cname, "Continuing for its other sessions")

	// Waiting session drops its lock BEFORE readyGate is ever created.
	other.release()
	select {
	case rc := <-done:
		if rc != 0 {
			t.Errorf("keeper exited %d on early drain, want 0", rc)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("keeper did not drain during beforeReady after waiting session left")
	}
	if jail.stopCount() != 1 {
		t.Errorf("stopCount = %d, want 1", jail.stopCount())
	}
	if rec, _ := readJailStop(cname); rec.Reason != lastSessionLeftReason {
		t.Errorf("stop reason = %q, want %q", rec.Reason, lastSessionLeftReason)
	}
	jail.mu.Lock()
	for _, call := range jail.calls {
		if strings.Contains(call, entrypoint.AbandonProvisioningArg) {
			t.Errorf("keeper invoked %s even though jail drained before ready", entrypoint.AbandonProvisioningArg)
		}
	}
	jail.mu.Unlock()
}

// TestKeeperPreReadyTeardownReleasesSessionLockBeforeLifelineAndReturnsPromptlyForOthers pins
// JL-D90 test 5: keeperPreReadyTeardown releases the starting tab's own session lock BEFORE
// closing the lifeline, and awaitKeeperUnwind returns promptly with the stays-up line (and silent
// on SIGHUP, JL-D76) when another session holds the lock before kp.ready.
func TestKeeperPreReadyTeardownReleasesSessionLockBeforeLifelineAndReturnsPromptlyForOthers(t *testing.T) {
	t.Run("releases session lock before closing lifeline", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		cname := "yolo-jld90-order"
		o := goldenOptions(t.TempDir(), t.TempDir())
		o.RestoreTerminal = func() {}
		o.holdSessionLock(cname)
		t.Cleanup(o.releaseSessionLock)
		if o.sessionLock == nil {
			t.Fatal("could not hold session lock")
		}
		lifeR, lifeW, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		exited := make(chan struct{})
		kp := &keeperProcess{
			lifeline: lifeW,
			ready:    make(chan struct{}),
			exited:   exited,
		}
		lockFreeAtEOF := make(chan bool, 1)
		go func() {
			_, _ = io.Copy(io.Discard, lifeR)
			_ = lifeR.Close()
			lock, ok := tryExclusiveSessionLock(cname)
			if lock != nil {
				lock.release()
			}
			lockFreeAtEOF <- ok
			close(exited)
		}()

		o.keeperPreReadyTeardown(kp, cname, "podman")()
		if !<-lockFreeAtEOF {
			t.Error("session lock was still held when lifeline reached EOF: releaseSessionLock must run before closeLifeline")
		}
	})

	for _, tc := range []struct {
		name      string
		sig       syscall.Signal
		wantStays bool
	}{
		{"SIGINT before ready with other session prints stays-up", syscall.SIGINT, true},
		{"SIGHUP before ready with other session stays silent", syscall.SIGHUP, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := keeperUnwindWait
			keeperUnwindWait = 8 * time.Second
			t.Cleanup(func() { keeperUnwindWait = saved })
			t.Setenv("HOME", t.TempDir())
			cname := "yolo-jld90-unwind-" + strings.ToLower(tc.sig.String())
			jail := newFakeJail(t, cname)
			// Simulate the waiting tab holding the session lock before its `podman exec` has
			// registered an ExecID (jailSessionCount == 0): awaitKeeperUnwind before ready must
			// still print the stays-up line rather than suppressing it.
			jail.reportExecs(0)
			o := goldenOptions(t.TempDir(), t.TempDir())
			o.Exec = jail.exec
			o.RestoreTerminal = func() {}
			var stderr lockedBuffer
			o.Stderr = &stderr
			o.holdSessionLock(cname)
			t.Cleanup(o.releaseSessionLock)
			other := holdAnotherSession(t, cname)
			t.Cleanup(other.release)

			_, lifeW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = lifeW.Close() })
			// Neither ready nor exited ever closes: awaitKeeperUnwind must return because
			// othersInJail(cname) is true before kp.ready.
			kp := &keeperProcess{
				lifeline: lifeW,
				ready:    make(chan struct{}),
				exited:   make(chan struct{}),
			}
			codes := make(chan int, 1)
			isolateNixSet(t)
			arm := armLaunchSignalsWith(o.keeperPreReadyTeardown(kp, cname, "podman"), func(code int) { codes <- code })
			t.Cleanup(func() {
				popLaunchArm(arm)
				<-arm.exited
			})

			if err := syscall.Kill(os.Getpid(), tc.sig); err != nil {
				t.Fatal(err)
			}
			select {
			case code := <-codes:
				if code != 128+int(tc.sig) {
					t.Errorf("exit code = %d, want %d", code, 128+int(tc.sig))
				}
			case <-time.After(keeperUnwindWait / 2):
				t.Fatalf("awaitKeeperUnwind did not return promptly before kp.ready when another session held the lock")
			}
			got := stderr.String()
			if tc.wantStays && !strings.Contains(got, "stays up") {
				t.Errorf("expected stays-up line on stderr, got:\n%s", got)
			}
			if !tc.wantStays && strings.Contains(got, "stays up") {
				t.Errorf("expected silent teardown on SIGHUP, got:\n%s", got)
			}
			jail.mu.Lock()
			var sawAbandon bool
			for _, call := range jail.calls {
				if strings.Contains(call, entrypoint.AbandonProvisioningArg) {
					sawAbandon = true
					break
				}
			}
			jail.mu.Unlock()
			if !sawAbandon {
				t.Errorf("awaitKeeperUnwind did not invoke %s when leaving for a waiting session; calls: %v",
					entrypoint.AbandonProvisioningArg, jail.calls)
			}
		})
	}
}
