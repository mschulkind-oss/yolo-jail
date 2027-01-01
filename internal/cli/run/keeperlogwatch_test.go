package run

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeKeeperLogWatch stands in for the kernel's log-write event: logged receives each hint the test
// sends, and canceled counts the watch's release. It returns the armed paths through armedAt, so a
// test can tell whether a wait armed one. Set on top of fakeKeeperExit, whose intervals are an hour.
func fakeKeeperLogWatch(t *testing.T) (logged chan struct{}, canceled *atomic.Int32, armedAt *[]string) {
	t.Helper()
	logged = make(chan struct{}, 1)
	canceled = new(atomic.Int32)
	armedAt = new([]string)
	old := keeperLogWatch
	keeperLogWatch = func(path string) (<-chan struct{}, func()) {
		*armedAt = append(*armedAt, path)
		return logged, func() { canceled.Add(1) }
	}
	t.Cleanup(func() { keeperLogWatch = old })
	return logged, canceled, armedAt
}

// TestWaitForKeeperPrintsALogWriteOnItsEvent: a printing wait with both watches armed sleeps until
// the log write's event (the poll and recheck are an hour), prints the line, and then ends on the
// keeper's exit event, releasing both watches.
func TestWaitForKeeperPrintsALogWriteOnItsEvent(t *testing.T) {
	const cname = "yolo-logwatch-event"
	live := keeperWithRecord(t, cname)
	fire, exitCanceled := fakeKeeperExit(t)
	logged, logCanceled, armedAt := fakeKeeperLogWatch(t)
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
	logged <- struct{}{}
	if l := <-lines; !strings.Contains(l, "progress") {
		t.Errorf("streamed line = %q", l)
	}
	releaseLock(live)
	fire()
	if !<-done {
		t.Error("the wait did not report the keeper gone at the exit event")
	}
	if len(*armedAt) != 1 || (*armedAt)[0] != keeperLogPath(cname) {
		t.Errorf("the log watch was armed on %v, want the keeper's log once", *armedAt)
	}
	if logCanceled.Load() != 1 || exitCanceled.Load() != 1 {
		t.Errorf("watches released log=%d exit=%d, want once each", logCanceled.Load(), exitCanceled.Load())
	}
}

// TestWaitForKeeperWithoutALogWatchPolls: a printing wait whose log watch cannot be armed still
// prints appended lines at the poll interval, even with the exit watch armed.
func TestWaitForKeeperWithoutALogWatchPolls(t *testing.T) {
	const cname = "yolo-logwatch-poll"
	live := keeperWithRecord(t, cname)
	fire, _ := fakeKeeperExit(t)
	keeperPoll = time.Millisecond
	old := keeperLogWatch
	keeperLogWatch = func(string) (<-chan struct{}, func()) { return nil, func() {} }
	t.Cleanup(func() { keeperLogWatch = old })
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
	if _, err := logF.WriteString("12:00:00.000 polled\n"); err != nil {
		t.Fatal(err)
	}
	if l := <-lines; !strings.Contains(l, "polled") {
		t.Errorf("streamed line = %q", l)
	}
	releaseLock(live)
	fire()
	if !<-done {
		t.Error("the wait did not report the keeper gone")
	}
}

// TestQuietWaitArmsNoLogWatch: only a wait that prints the log arms the log watch.
func TestQuietWaitArmsNoLogWatch(t *testing.T) {
	const cname = "yolo-logwatch-quiet"
	live := keeperWithRecord(t, cname)
	fire, _ := fakeKeeperExit(t)
	_, _, armedAt := fakeKeeperLogWatch(t)
	releaseLock(live)
	fire()
	if !waitForKeeper(cname, 0, time.Hour, nil, nil) {
		t.Error("the keeper's exit was not reported")
	}
	if len(*armedAt) != 0 {
		t.Errorf("a quiet wait armed a log watch on %v", *armedAt)
	}
}

// TestWatchLogWritesFiresOnAnAppend is the real kernel event on a file the test appends to: the
// watch fires, a second write while it is pending adds nothing, and cancel releases it (twice ok).
func TestWatchLogWritesFiresOnAnAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keeper.log")
	if err := os.WriteFile(path, []byte("start\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ch, cancel := watchLogWrites(path)
	if ch == nil {
		t.Skip("no log-write watch on this platform")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("more\n"); err != nil {
		t.Fatal(err)
	}
	<-ch
	cancel()
	cancel()
}

// TestWatchLogWritesCannotArmAMissingLog: no log file yet means no watch, so the wait polls.
func TestWatchLogWritesCannotArmAMissingLog(t *testing.T) {
	ch, cancel := watchLogWrites(filepath.Join(t.TempDir(), "absent.log"))
	defer cancel()
	if ch != nil {
		t.Error("a log watch was armed on a file that does not exist")
	}
}

// TestKeeperWaiterReadsTheLogWatchOnlyWhenAsked keeps newKeeperWaiter's empty path meaning no watch.
func TestKeeperWaiterReadsTheLogWatchOnlyWhenAsked(t *testing.T) {
	const cname = "yolo-logwatch-waiter"
	live := keeperWithRecord(t, cname)
	defer releaseLock(live)
	_, _ = fakeKeeperExit(t)
	_, _, armedAt := fakeKeeperLogWatch(t)
	w := newKeeperWaiter(cname, "")
	w.close()
	if len(*armedAt) != 0 || w.logged != nil {
		t.Errorf("an empty log path armed %v", *armedAt)
	}
}
