package run

// keeperquit_test.go drives a session's quit (endSession) into each of its branches, and the fresh
// launch's keeper spawn (startKeeper), so each of their call sites fails a test when deleted.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// TestTheLastSessionsQuitStreamsItsKeepersTeardown: a quit whose shared lock was the last one finds
// the keeper holding the session lock, and waits for it, streaming its log, before it returns
// (JL-D11), through endSession itself.
func TestTheLastSessionsQuitStreamsItsKeepersTeardown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const cname = "yolo-last-quit"
	live, err := holdLivenessLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := takeSessionLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	logF, err := openKeeperLog(cname)
	if err != nil {
		t.Fatal(err)
	}
	// The keeper: blocked on the exclusive lock, which it gets once the session's goes, and then its
	// teardown, its log's last line, and its end.
	go func() {
		f, _ := openSessionLock(cname)
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		time.Sleep(100 * time.Millisecond)
		_, _ = logF.WriteString("12:00:00.000 The background yolo process is done.\n")
		_ = logF.Close()
		_ = f.Close()
		releaseLock(live)
	}()
	o := goldenOptions("/ws", t.TempDir())
	var errBuf bytes.Buffer
	o.Stderr = &errBuf
	o.sessionLock = session
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		return ExecResult{Ran: true, Stdout: "abc123\n"}
	}
	if rc := o.endSession(cname, "podman", 0, time.Now(), 0, true); rc != 0 {
		t.Errorf("rc %d", rc)
	}
	if !strings.Contains(errBuf.String(), "The background yolo process is done.") {
		t.Errorf("the last quit did not stream the teardown:\n%s", errBuf.String())
	}
	if probeKeeper(cname) != keeperGone {
		t.Error("the last quit returned before its keeper was gone")
	}
}

// TestALastQuitTheKeeperOvertakesStillStreamsItsTeardown: the keeper, blocked on the exclusive
// session lock, can take it between the quitting session's shared take and its exclusive one. The
// exclusive take then fails with no other session in the jail, and read as another session's hold,
// the quit said the jail stays up for its other sessions while the keeper was tearing it down: a
// flake of TestTheLastSessionsQuitStreamsItsKeepersTeardown under load, and a wrong line for a user.
// The seam makes that interleaving certain: the probe's exclusive take waits until the keeper holds
// the lock.
func TestALastQuitTheKeeperOvertakesStillStreamsItsTeardown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const cname = "yolo-overtaken-quit"
	live, err := holdLivenessLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := takeSessionLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	logF, err := openKeeperLog(cname)
	if err != nil {
		t.Fatal(err)
	}
	start, held := make(chan struct{}), make(chan struct{})
	go func() {
		f, _ := openSessionLock(cname)
		<-start
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		close(held)
		time.Sleep(100 * time.Millisecond)
		_, _ = logF.WriteString("12:00:00.000 The background yolo process is done.\n")
		_ = logF.Close()
		_ = f.Close()
		releaseLock(live)
	}()
	orig := flockSyscall
	t.Cleanup(func() { flockSyscall = orig })
	var sawShared, overtaken bool
	flockSyscall = func(fd, how int) error {
		switch {
		case how == syscall.LOCK_SH|syscall.LOCK_NB:
			sawShared = true
		case how == syscall.LOCK_EX|syscall.LOCK_NB && sawShared && !overtaken:
			// The session lock's exclusive take, after its shared one: the keeper goes first.
			overtaken = true
			close(start)
			<-held
		}
		return orig(fd, how)
	}
	o := goldenOptions("/ws", t.TempDir())
	var errBuf bytes.Buffer
	o.Stderr = &errBuf
	o.sessionLock = session
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		return ExecResult{Ran: true, Stdout: "abc123\n"}
	}
	if rc := o.endSession(cname, "podman", 0, time.Now(), 0, true); rc != 0 {
		t.Errorf("rc %d", rc)
	}
	if !overtaken {
		t.Fatal("the probe never made its exclusive take, so the keeper never overtook it")
	}
	if strings.Contains(errBuf.String(), "stays up for") || !strings.Contains(errBuf.String(), "The background yolo process is done.") {
		t.Errorf("a last quit the keeper overtook must stream the teardown, not say others remain:\n%s",
			errBuf.String())
	}
}

// TestWaitForKeeperWaitsOutADrainThatOvertakesItsProbe: the integration suite's wait on a keeper
// (WaitForKeeper) ends at once when a session is still in the jail. The same overtaking made it read
// the keeper's fresh exclusive hold as a session's and return while the keeper was still tearing the
// jail down, so a test could delete a workspace the keeper was still writing into.
func TestWaitForKeeperWaitsOutADrainThatOvertakesItsProbe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	cname := yoloruntime.FromWorkspace(ws)
	live, err := holdLivenessLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	start, held, gone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		f, _ := openSessionLock(cname)
		<-start
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		close(held)
		time.Sleep(200 * time.Millisecond)
		close(gone)
		releaseLock(live)
		_ = f.Close()
	}()
	orig := flockSyscall
	t.Cleanup(func() { flockSyscall = orig })
	var sawShared, overtaken bool
	flockSyscall = func(fd, how int) error {
		switch {
		case how == syscall.LOCK_SH|syscall.LOCK_NB:
			sawShared = true
		case how == syscall.LOCK_EX|syscall.LOCK_NB && sawShared && !overtaken:
			overtaken = true
			close(start)
			<-held
		}
		return orig(fd, how)
	}
	if err := WaitForKeeper(cname, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if !overtaken {
		t.Fatal("the wait never probed the session lock, so the keeper never overtook it")
	}
	select {
	case <-gone:
	default:
		t.Error("WaitForKeeper returned while the keeper still held the jail, reading its drain as a session")
	}
}

// TestTheLastSessionOfAnUnkeptJailReapsIt is JL-D30 through endSession: the keeper is gone (its
// start record beside a free liveness lock), no other session holds the jail, so the quitting
// session stops the jail and removes what the keeper left, and says so.
func TestTheLastSessionOfAnUnkeptJailReapsIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	emptyLoopholeDirs(t)
	const cname = "yolo-unkept-quit"
	if err := writeKeeperRecord(cname, keeperRecord{PID: 999999}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ownerPIDDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ownerPIDFile(cname), []byte("999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	session, _, err := takeSessionLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	o := goldenOptions("/ws", t.TempDir())
	var errBuf bytes.Buffer
	o.Stderr = &errBuf
	o.sessionLock = session
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) > 1 && argv[1] == "stop" {
			stopped = true
		}
		if !stopped && len(argv) > 1 && argv[1] == "ps" {
			return ExecResult{Ran: true, Stdout: "abc123\n"}
		}
		return ExecResult{Ran: true}
	}
	if rc := o.endSession(cname, "podman", 0, time.Now(), 0, false); rc != 0 {
		t.Errorf("rc %d", rc)
	}
	if !stopped {
		t.Error("the unkept jail's last session did not stop it")
	}
	if !strings.Contains(errBuf.String(), "The yolo process that kept this jail running has exited, and this was its last session") {
		t.Errorf("the reap did not say so:\n%s", errBuf.String())
	}
	if _, ok := readKeeperRecord(cname); ok {
		t.Error("the reap left the dead keeper's start record")
	}
	if rec, _ := readJailStop(cname); !strings.Contains(rec.Reason, "(pid 999999) had exited") {
		t.Errorf("the reap recorded %q", rec.Reason)
	}
	if probeKeeper(cname) != keeperGone || sessionLockHeld(t, cname) {
		t.Error("the reap left a lock held")
	}
}

// TestTheFreshLaunchHandsItsLaunchLockToItsKeeper is JL-D31 through startKeeper: the keeper is
// handed the launch lock as a descriptor, and the launch's own copy is closed without releasing it,
// so the lock stays held until the keeper lets it go, and Run's deferred release is a no-op.
func TestTheFreshLaunchHandsItsLaunchLockToItsKeeper(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	saved := defaultKeeperSpawner
	t.Cleanup(func() { defaultKeeperSpawner = saved })
	var handed *os.File
	defaultKeeperSpawner = func(_ *Options, planPath string, _, _, lock *os.File, _ []*os.File) (func() int, error) {
		removeKeeperPlan(planPath)
		fd, err := syscall.Dup(int(lock.Fd()))
		if err != nil {
			return nil, err
		}
		handed = os.NewFile(uintptr(fd), "keeper-launch-lock")
		return func() int { return 0 }, nil
	}
	o := goldenOptions("/ws", t.TempDir())
	o.holdLaunchLock("yolo-handoff")
	if o.launchLock == nil {
		t.Fatal("no launch lock to hand over")
	}
	kp, err := o.startKeeper(&keeperPlan{Workspace: "/ws", Cname: "yolo-handoff", Runtime: "podman", RunCmd: []string{"x"}})
	if err != nil {
		t.Fatal(err)
	}
	kp.closeLifeline()
	_ = kp.progress.Close()
	if handed == nil {
		t.Fatal("the keeper was handed no launch lock")
	}
	if !o.launchLock.isClosed() {
		t.Error("the launch still holds its copy of the lock it handed over")
	}
	o.releaseLaunchLock() // Run's deferred release, which must not release the keeper's
	probe, err := os.OpenFile(filepath.Join(filepath.Dir(sessionLockPath("yolo-handoff")), "yolo-handoff.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Fatal("the launch lock was released at the hand-off, not by the keeper")
	}
	releaseLock(handed)
	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("the keeper's release did not free the lock: %v", err)
	}
}

// The selected keeper's best-effort log cannot attest its final harvest: this
// exercises the actual ending session even when its log is missing.
func TestSelectedMCPFinalHarvestUnknownFailsEndingSessionWithoutKeeperLog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const cname = "yolo-mcp-unreadable-keeper"
	live, err := holdLivenessLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := takeSessionLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		f, _ := openSessionLock(cname)
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		_ = f.Close()
		releaseLock(live)
	}()
	o := goldenOptions("/ws", t.TempDir())
	o.mcpTeardownID = strings.Repeat("a", 32)
	o.sessionLock = session
	o.Exec = func([]string, string, []string, time.Duration) ExecResult {
		return ExecResult{Ran: true, Stdout: "abc123\n"}
	}
	if rc := o.endSession(cname, "podman", 0, time.Now(), 0, true); rc == 0 {
		t.Fatal("missing selected keeper teardown outcome returned success")
	}
}

func TestSelectedMCPFinalHarvestOutcomeOverridesBestEffortLogAtEndingSession(t *testing.T) {
	for _, tc := range []struct {
		name, outcome string
		wantFailure   bool
	}{
		{"confirmed-clean-with-old-failure-marker", "ok", false},
		{"confirmed-failure-without-log", "failed", true},
		{"unconfirmed-with-late-marker", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			cname := "yolo-mcp-" + tc.name
			id := strings.Repeat("b", 32)
			live, err := holdLivenessLock(cname)
			if err != nil {
				t.Fatal(err)
			}
			session, _, err := takeSessionLock(cname)
			if err != nil {
				t.Fatal(err)
			}
			logF, err := openKeeperLog(cname)
			if err != nil {
				t.Fatal(err)
			}
			if tc.outcome == "ok" {
				_, _ = logF.WriteString("keeper: FINAL_HOST_SERVICE_HARVEST_FAILED old marker\n")
			}
			if tc.outcome == "" {
				_, _ = logF.WriteString("keeper: FINAL_HOST_SERVICE_HARVEST_FAILED late marker\n")
			}
			_ = logF.Close()
			go func() {
				f, _ := openSessionLock(cname)
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
				if tc.outcome != "" {
					_ = writeMCPTeardownOutcomeFor(cname, id, tc.outcome, "/ws", "podman")
				}
				_ = f.Close()
				releaseLock(live)
			}()
			o := goldenOptions("/ws", t.TempDir())
			if err := createMCPOutcomeGeneration(cname, id, o.Workspace, "podman"); err != nil {
				t.Fatal(err)
			}
			o.mcpTeardownID = id
			o.sessionLock = session
			o.Exec = func([]string, string, []string, time.Duration) ExecResult {
				return ExecResult{Ran: true, Stdout: "abc123\n"}
			}
			rc := o.endSession(cname, "podman", 0, time.Now(), 0, true)
			if (rc != 0) != tc.wantFailure {
				t.Fatalf("outcome %q, rc=%d, wantFailure=%v", tc.outcome, rc, tc.wantFailure)
			}
		})
	}
}
