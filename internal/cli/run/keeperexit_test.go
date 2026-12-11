package run

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeKeeperExit stands in for the kernel's exit event: fire closes the channel the production wait
// sleeps on, and canceled counts the watch's release. The poll and recheck intervals and the bound
// are set to an hour, so a wait that ends can only have ended on the event; a wait without the
// wiring hangs until the test's own timeout, which is a red test, never a slow green one.
func fakeKeeperExit(t *testing.T) (fire func(), canceled *atomic.Int32) {
	t.Helper()
	ch := make(chan struct{})
	canceled = new(atomic.Int32)
	oldW, oldP, oldR, oldB := keeperExitWatch, keeperPoll, keeperRecheck, keeperTeardownWait
	keeperExitWatch = func(int) (<-chan struct{}, func()) {
		return ch, func() { canceled.Add(1) }
	}
	keeperPoll, keeperRecheck, keeperTeardownWait = time.Hour, time.Hour, time.Hour
	t.Cleanup(func() {
		keeperExitWatch, keeperPoll, keeperRecheck, keeperTeardownWait = oldW, oldP, oldR, oldB
	})
	return func() { close(ch) }, canceled
}

func keeperWithRecord(t *testing.T, cname string) *os.File {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if err := writeKeeperRecord(cname, keeperRecord{PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	live, err := holdLivenessLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	return live
}

// TestStreamKeeperTeardownEndsOnTheKeeperExit drives the last session's wait (streamKeeperTeardown):
// the keeper logs its harvest failure, lets its lock go and exits; the stream prints the line, sees
// the failure and returns at the event, and the watch is released.
func TestStreamKeeperTeardownEndsOnTheKeeperExit(t *testing.T) {
	const cname = "yolo-exit-stream"
	live := keeperWithRecord(t, cname)
	fire, canceled := fakeKeeperExit(t)
	logF, err := openKeeperLog(cname)
	if err != nil {
		t.Fatal(err)
	}
	from := keeperLogSize(cname)
	go func() {
		_, _ = logF.WriteString("12:00:00.000 FINAL_HOST_SERVICE_HARVEST_FAILED nope\n")
		_ = logF.Close()
		releaseLock(live)
		fire()
	}()
	o := goldenOptions("/ws", t.TempDir())
	var errBuf bytes.Buffer
	o.Stderr = &errBuf
	if !o.streamKeeperTeardown(cname, from) {
		t.Error("the harvest failure the keeper logged was not reported")
	}
	if !strings.Contains(errBuf.String(), "FINAL_HOST_SERVICE_HARVEST_FAILED") {
		t.Errorf("the keeper's last line was not streamed:\n%s", errBuf.String())
	}
	if probeKeeper(cname) != keeperGone {
		t.Error("the stream returned before the keeper was gone")
	}
	if canceled.Load() != 1 {
		t.Errorf("the exit watch was released %d times, want once", canceled.Load())
	}
}

// TestWaitForKeeperGoneEndsOnTheKeeperExit is the same event on the stop path's wait.
func TestWaitForKeeperGoneEndsOnTheKeeperExit(t *testing.T) {
	const cname = "yolo-exit-gone"
	live := keeperWithRecord(t, cname)
	fire, _ := fakeKeeperExit(t)
	go func() {
		releaseLock(live)
		fire()
	}()
	if !waitForKeeperGone(cname, time.Hour) {
		t.Error("waitForKeeperGone did not report the keeper gone")
	}
}

// TestWaitForKeeperStopEndsAWatchedWait: Ctrl-C ends a watched wait with the keeper still running,
// and releases the watch.
func TestWaitForKeeperStopEndsAWatchedWait(t *testing.T) {
	const cname = "yolo-exit-stop"
	live := keeperWithRecord(t, cname)
	defer releaseLock(live)
	_, canceled := fakeKeeperExit(t)
	stop := make(chan struct{})
	close(stop)
	if waitForKeeper(cname, 0, time.Hour, nil, stop) {
		t.Error("a stopped wait reported the keeper gone")
	}
	if canceled.Load() != 1 {
		t.Errorf("the exit watch was released %d times, want once", canceled.Load())
	}
}

// TestWaitForKeeperStreamsLinesWhileTheExitWatchIsArmed: with a line callback, an armed and unfired
// watch does not hold appended log lines back for keeperRecheck (an hour here); the exit event still
// ends the wait at once.
func TestWaitForKeeperStreamsLinesWhileTheExitWatchIsArmed(t *testing.T) {
	const cname = "yolo-exit-streams"
	live := keeperWithRecord(t, cname)
	fire, _ := fakeKeeperExit(t)
	keeperPoll = time.Millisecond
	logF, err := openKeeperLog(cname)
	if err != nil {
		t.Fatal(err)
	}
	defer logF.Close()
	from := keeperLogSize(cname)
	lines := make(chan string, 8)
	done := make(chan bool, 1)
	go func() {
		done <- waitForKeeper(cname, from, time.Hour, func(l string) { lines <- l }, nil)
	}()
	if _, err := logF.WriteString("12:00:00.000 progress\n"); err != nil {
		t.Fatal(err)
	}
	if l := <-lines; !strings.Contains(l, "progress") {
		t.Errorf("streamed line = %q", l)
	}
	releaseLock(live)
	fire()
	if !<-done {
		t.Error("the wait did not report the keeper gone at the exit event")
	}
}

// TestAnExitEventWithTheLockStillHeldDoesNotSpin: an event the probe does not confirm falls back to
// the poll interval and the bound still ends the wait.
func TestAnExitEventWithTheLockStillHeldDoesNotSpin(t *testing.T) {
	const cname = "yolo-exit-held"
	live := keeperWithRecord(t, cname)
	defer releaseLock(live)
	fire, _ := fakeKeeperExit(t)
	fire()
	keeperPoll = time.Millisecond
	if waitForKeeper(cname, 0, 30*time.Millisecond, nil, nil) {
		t.Error("a held lock was reported gone")
	}
}

// TestWatchProcessExitFiresWhenTheProcessEnds is the real kernel event, on a child the test ends.
func TestWatchProcessExitFiresWhenTheProcessEnds(t *testing.T) {
	cmd := helperSleeper(t)
	exited, cancel := watchProcessExit(cmd.Process.Pid)
	if exited == nil {
		t.Skip("no process-exit watch on this kernel")
	}
	defer cancel()
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	<-exited
	cancel()
	cancel()
}

func helperSleeper(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", "3600")
	if err := cmd.Start(); err != nil {
		t.Skip("no sleep binary")
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd
}
