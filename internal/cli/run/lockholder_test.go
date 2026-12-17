package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readRecord reads the holder record the lock file holds right now.
func readRecord(t *testing.T, path string) holderRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var h holderRecord
	if err := json.Unmarshal(data, &h); err != nil {
		t.Fatalf("lock file is not a holder record: %v\n%q", err, data)
	}
	return h
}

// TestHolderRecordIsWrittenAfterAcquireAndNeverTruncatedWhileHeld pins both halves of the lock
// file's contract: the record names the holder (pid, command, phase, tty, started_at), and a second
// launch that finds the lock taken must not blank that record by opening the file. An O_TRUNC open
// before the flock erased the live holder's details; the contended waiter below would then read "".
func TestHolderRecordIsWrittenAfterAcquireAndNeverTruncatedWhileHeld(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "yolo-hold.lock")

	held, err := acquireWorkspaceLock(path, dir, lockNotices{})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	h := readRecord(t, path)
	if h.PID != os.Getpid() {
		t.Errorf("pid = %d, want this process %d", h.PID, os.Getpid())
	}
	if h.Command == "" || h.Phase != defaultLockPhase || h.StartedAt.IsZero() {
		t.Errorf("record %+v lacks command, phase or started_at", h)
	}

	c := newCollector()
	acquired := make(chan *workspaceLock, 1)
	go func() {
		l, err := acquireWorkspaceLock(path, dir, c.notices)
		if err == nil {
			acquired <- l
		}
	}()
	select {
	case <-c.waits:
	case <-time.After(10 * time.Second):
		t.Fatal("no waiting notice while the lock was held")
	}

	// The waiter is blocked now; the holder's record must still be intact.
	if after := readRecord(t, path); after.PID != h.PID || after.Phase != h.Phase {
		t.Fatalf("record changed while held: before %+v, after %+v", h, after)
	}
	held.Close()
	select {
	case l := <-acquired:
		l.Close()
	case <-time.After(30 * time.Second):
		t.Fatal("waiter did not acquire after release")
	}
}

// TestSetPhaseUpdatesTheRecordWhileHeld: SetPhase rewrites the phase of the held record, and a
// SetPhase after Close writes nothing, because the lock is no longer this holder's to describe.
func TestSetPhaseUpdatesTheRecordWhileHeld(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "yolo-phase.lock")
	l, err := acquireWorkspaceLock(path, dir, lockNotices{})
	if err != nil {
		t.Fatal(err)
	}

	l.SetPhase("waiting for approval prompt")
	h := readRecord(t, path)
	if h.Phase != "waiting for approval prompt" {
		t.Errorf("phase = %q after SetPhase, want the new phase", h.Phase)
	}
	if h.PID != os.Getpid() || h.StartedAt.IsZero() {
		t.Errorf("SetPhase lost the other fields: %+v", h)
	}

	l.Close()
	l.SetPhase("after close")
	if after := readRecord(t, path); after.Phase != "waiting for approval prompt" {
		t.Errorf("SetPhase after Close rewrote the record: phase %q", after.Phase)
	}
	var nilLock *workspaceLock
	nilLock.SetPhase("nil is a no-op") // must not panic
}

// TestContentionNoticeNamesHolderAgeAndNextStep: the waiting notice names the holder's PID, command,
// phase, TTY and elapsed age, and gives the Happy-Path next step (the terminal, or kill <pid>).
func TestContentionNoticeNamesHolderAgeAndNextStep(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	h := holderRecord{
		PID:       4242,
		Command:   "yolo config apply",
		Phase:     "waiting for approval prompt",
		TTY:       "/dev/pts/7",
		StartedAt: now.Add(-(3*time.Minute + 5*time.Second)),
	}
	msg := contentionNotice("/home/me/ws", "/g/locks/yolo-ws-abc.lock", h, true, now)
	for _, want := range []string{
		"Waiting for concurrent jail launch in workspace /home/me/ws",
		"yolo-ws-abc.lock",
		"pid 4242",
		"yolo config apply",
		"waiting for approval prompt",
		"/dev/pts/7",
		"3m5s",
		"switch to that terminal",
		"kill 4242",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("contention notice lacks %q:\n%s", want, msg)
		}
	}
}

// TestContentionNoticeEscapesMarkupInTheHolderCommand: the notice is printed through rich markup,
// so a command carrying a bracket must not be read as a tag.
func TestContentionNoticeEscapesMarkupInTheHolderCommand(t *testing.T) {
	now := time.Now()
	h := holderRecord{PID: 1, Command: "yolo [bold]x", Phase: "p", TTY: "none", StartedAt: now}
	msg := contentionNotice("/ws", "/x/y.lock", h, true, now)
	if strings.Contains(msg, "yolo [bold]x") {
		t.Errorf("command reached the markup unescaped:\n%s", msg)
	}
}

// TestContentionNoticeWithoutARecordStillSaysWhatToDo: a holder that has not written its record yet
// is named as such, and the notice still gives a next step rather than an empty wait.
func TestContentionNoticeWithoutARecordStillSaysWhatToDo(t *testing.T) {
	msg := contentionNotice("/ws", "/x/y.lock", holderRecord{}, false, time.Now())
	if !strings.Contains(msg, "Waiting for concurrent jail launch") {
		t.Errorf("notice lost its first line:\n%s", msg)
	}
	if !strings.Contains(msg, "has not recorded its details yet") || !strings.Contains(msg, "yolo stop") {
		t.Errorf("a holder with no record must say so and name the next step:\n%s", msg)
	}
}

// TestProbeWorkspaceLockHolderIsNonBlockingAndReportsTheHolder: no file and an unheld file both
// report no holder (and the probe leaves an unheld lock free); a held file reports its holder
// without blocking, and does not create the file when it is missing.
func TestProbeWorkspaceLockHolderIsNonBlockingAndReportsTheHolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "yolo-probe.lock")

	if _, held, _ := probeWorkspaceLockHolder(path); held {
		t.Fatal("a missing lock file reported a holder")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("probe created the lock file: %v", err)
	}

	unheld, err := acquireWorkspaceLock(path, dir, lockNotices{})
	if err != nil {
		t.Fatal(err)
	}
	unheld.SetPhase("probing")
	unheld.Close()
	if _, held, _ := probeWorkspaceLockHolder(path); held {
		t.Fatal("an unheld lock reported a holder")
	}
	// The probe released what it took: a blocking-free take must now succeed.
	relock, err := acquireWorkspaceLock(path, dir, lockNotices{})
	if err != nil {
		t.Fatal(err)
	}
	defer relock.Close()
	relock.SetPhase("parked")

	h, held, ok := probeWorkspaceLockHolder(path)
	if !held || !ok {
		t.Fatalf("a held lock must report its holder: held=%v ok=%v", held, ok)
	}
	if h.PID != os.Getpid() || h.Phase != "parked" {
		t.Errorf("holder %+v, want this pid in phase parked", h)
	}
}
