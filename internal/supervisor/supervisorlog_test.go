package supervisor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/logcap"
)

func TestSupervisorLogRecordsStartAndCleanShutdown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(nil, stop)
	}()
	close(stop)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after stop closed")
	}

	raw, err := os.ReadFile(SupervisorLogPath())
	if err != nil {
		t.Fatalf("read %s: %v", SupervisorLogPath(), err)
	}
	got := string(raw)
	for _, want := range []string{
		"supervisor starting",
		"daemons=none",
		"supervisor shutdown complete",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("yolo-jaild.log missing %q:\n%s", want, got)
		}
	}
}

// TestSupervisorWaitTimeoutReportsUnsettledDaemonsToSupervisorLog pins DB-D4 and DB-D5 at
// Run's production call site: when a daemon's goroutine does not settle within waitTimeout,
// Run records the deadline and the exact unsettled daemon name in yolo-jaild.log (a sink the
// wedged daemon does not own). Deleting the !waitTimeout report in Run fails this test.
func TestSupervisorWaitTimeoutReportsUnsettledDaemonsToSupervisorLog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	origWait := supervisorWaitTimeout
	origGrace := childTerminateGrace
	supervisorWaitTimeout = 50 * time.Millisecond
	childTerminateGrace = 20 * time.Millisecond
	t.Cleanup(func() {
		supervisorWaitTimeout = origWait
		childTerminateGrace = origGrace
	})

	// Event-driven wedge: the daemon writes a ready FIFO, then a grandchild holds the
	// inherited stdout pipe open until the test unblocks the release FIFO in t.Cleanup.
	// When Run SIGKILLs the direct child after childTerminateGrace, awaitCopy still waits on
	// the grandchild's pipe end, forcing Run's waitTimeout deadline to fire deterministically.
	dir := t.TempDir()
	readyFIFO := filepath.Join(dir, "ready.fifo")
	releaseFIFO := filepath.Join(dir, "release.fifo")
	if err := syscall.Mkfifo(readyFIFO, 0o600); err != nil {
		t.Fatalf("mkfifo ready: %v", err)
	}
	if err := syscall.Mkfifo(releaseFIFO, 0o600); err != nil {
		t.Fatalf("mkfifo release: %v", err)
	}

	// Open releaseFIFO read-write in the test so t.Cleanup can unblock the grandchild without
	// blocking if the grandchild already exited.
	relRW, err := os.OpenFile(releaseFIFO, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open release fifo: %v", err)
	}
	t.Cleanup(func() {
		_, _ = relRW.WriteString("go\n")
		_ = relRW.Close()
	})

	script := `sh -c 'read _ < "$1"' _ "$2" & echo ok > "$1"; wait`
	specs := []Spec{{
		Name:    "wedged-daemon",
		Cmd:     []string{"sh", "-c", script, "_", readyFIFO, releaseFIFO},
		Restart: "no",
	}}

	stop := make(chan struct{})
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		Run(specs, stop)
	}()

	// Wait for the daemon to start and spawn its grandchild.
	readyData, err := os.ReadFile(readyFIFO)
	if err != nil || !strings.Contains(string(readyData), "ok") {
		t.Fatalf("ready fifo: data=%q err=%v", string(readyData), err)
	}

	close(stop)
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after waitTimeout")
	}

	raw, err := os.ReadFile(SupervisorLogPath())
	if err != nil {
		t.Fatalf("read %s: %v", SupervisorLogPath(), err)
	}
	got := string(raw)
	for _, want := range []string{
		"teardown deadline",
		"unsettled daemons: wedged-daemon",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("yolo-jaild.log missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "supervisor shutdown complete") {
		t.Errorf("yolo-jaild.log claimed clean shutdown despite expired deadline:\n%s", got)
	}
}

func TestSupervisorLogRecordsPerDaemonOpenLogFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(LogDir(), 0o755); err != nil {
		t.Fatalf("mkdir logdir: %v", err)
	}
	// Make the per-daemon log path a directory so openLog fails with EISDIR.
	if err := os.Mkdir(logPath("broken-log"), 0o755); err != nil {
		t.Fatalf("mkdir broken-log.log: %v", err)
	}

	c := &child{
		spec: Spec{Name: "broken-log", Cmd: []string{"true"}, Restart: "no"},
		slog: newSupervisorLogger(),
	}
	if err := c.start(); err == nil {
		t.Fatal("expected start to fail when per-daemon log path is a directory")
	}
	c.logf("cannot reach daemon log")

	raw, err := os.ReadFile(SupervisorLogPath())
	if err != nil {
		t.Fatalf("read %s: %v", SupervisorLogPath(), err)
	}
	got := string(raw)
	for _, want := range []string{
		"daemon broken-log: openLog failed",
		"while recording: cannot reach daemon log",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("yolo-jaild.log missing %q:\n%s", want, got)
		}
	}
}

func TestSupervisorLogRecordsPostBootDaemonGiveUp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	doneFile := filepath.Join(t.TempDir(), "done.fifo")
	if err := syscall.Mkfifo(doneFile, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	specs := []Spec{{
		Name:    "one-shot",
		Cmd:     []string{"sh", "-c", `echo bye > "$1"; exit 7`, "_", doneFile},
		Restart: "no",
	}}
	stop := make(chan struct{})
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		Run(specs, stop)
	}()

	if _, err := os.ReadFile(doneFile); err != nil {
		t.Fatalf("read done fifo: %v", err)
	}
	// Poll yolo-jaild.log until the give-up line appears (bounded guard).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(SupervisorLogPath()); err == nil &&
			strings.Contains(string(b), `daemon one-shot: exited with status 7`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(stop)
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after stop")
	}

	raw, err := os.ReadFile(SupervisorLogPath())
	if err != nil {
		t.Fatalf("read %s: %v", SupervisorLogPath(), err)
	}
	if !strings.Contains(string(raw), `daemon one-shot: exited with status 7 — restart policy "no": not restarting`) {
		t.Errorf("yolo-jaild.log missing give-up line:\n%s", string(raw))
	}
}

func TestSupervisorLogBoundsViaLogcap(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(LogDir(), 0o755); err != nil {
		t.Fatalf("mkdir logdir: %v", err)
	}
	// Pre-populate yolo-jaild.log just past logcap.MaxBytes so the next write trims it to .1.
	line := bytes.Repeat([]byte("a"), 1023)
	line = append(line, '\n')
	oversize := bytes.Repeat(line, (logcap.MaxBytes/len(line))+2)
	if err := os.WriteFile(SupervisorLogPath(), oversize, 0o644); err != nil {
		t.Fatalf("seed oversize supervisor log: %v", err)
	}

	l := newSupervisorLogger()
	l.logf("after trim")

	active, err := os.ReadFile(SupervisorLogPath())
	if err != nil {
		t.Fatalf("read active log: %v", err)
	}
	if !strings.Contains(string(active), "after trim") {
		t.Errorf("active log missing new line after trim: %q", string(active))
	}
	if len(active) >= logcap.MaxBytes {
		t.Errorf("active log was not trimmed: %d bytes", len(active))
	}
	archInfo, err := os.Stat(SupervisorLogPath() + logcap.ArchiveSuffix)
	if err != nil {
		t.Fatalf("expected archive %s: %v", SupervisorLogPath()+logcap.ArchiveSuffix, err)
	}
	if archInfo.Size() > logcap.MaxBytes {
		t.Errorf("archive size %d exceeds logcap.MaxBytes (%d)", archInfo.Size(), logcap.MaxBytes)
	}
}

func TestSupervisorLogDegradesSilentlyWhenUnwritable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(SupervisorLogPath(), 0o755); err != nil {
		t.Fatalf("mkdir yolo-jaild.log as dir: %v", err)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(nil, stop)
	}()
	close(stop)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run blocked when yolo-jaild.log was unwritable")
	}
}
