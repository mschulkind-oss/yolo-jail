package tty

import (
	"io"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestIsTerminalFileNil confirms a nil *os.File is not a terminal (the guard
// that keeps callers from panicking on an unset stream).
func TestIsTerminalFileNil(t *testing.T) {
	if IsTerminalFile(nil) {
		t.Error("IsTerminalFile(nil) = true, want false")
	}
}

// TestIsTerminalOnPipe verifies a pipe (not a tty) reads as false — the ioctl
// fails on it. This is the redirected-output case that must stay color-free.
func TestIsTerminalOnPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	if IsTerminalFile(r) {
		t.Error("IsTerminalFile(pipe read end) = true, want false")
	}
	if IsTerminal(w.Fd()) {
		t.Error("IsTerminal(pipe write fd) = true, want false")
	}
}

// TestIsTerminalOnDevNull is the reason this probe exists: /dev/null is a
// character device, so an os.ModeCharDevice stat check false-positives on it,
// but it is NOT a terminal. The ioctl probe must report false.
func TestIsTerminalOnDevNull(t *testing.T) {
	f, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer f.Close()
	if IsTerminalFile(f) {
		t.Errorf("IsTerminalFile(%s) = true, want false (char device, not a tty)", os.DevNull)
	}
}

func TestSuppressEchoDisablesEchoAndRestores(t *testing.T) {
	master, slave := openPty(t)
	orig := getLflag(t, slave) | unix.ECHO | unix.ECHONL | unix.ISIG
	setLflag(t, slave, orig)

	restore, err := SuppressEcho(slave.Fd())
	if err != nil {
		t.Fatalf("SuppressEcho: %v", err)
	}
	t.Cleanup(restore)

	during := getLflag(t, slave)
	if during&unix.ECHO != 0 {
		t.Errorf("ECHO still set while suppressed: %#x", during)
	}
	if during&unix.ECHONL != 0 {
		t.Errorf("ECHONL still set while suppressed: %#x", during)
	}
	if during&unix.ISIG == 0 {
		t.Errorf("ISIG cleared while suppressed: %#x (Ctrl-C must still interrupt)", during)
	}

	// Simulate pressing Enter on the master side; nothing should be echoed back.
	if _, err := master.Write([]byte("\n")); err != nil {
		t.Fatalf("write Enter to master: %v", err)
	}
	// Write a sentinel to slave so we have an event-driven boundary on master.
	if _, err := io.WriteString(slave, "SENTINEL"); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	buf := make([]byte, 64)
	n, err := master.Read(buf)
	if err != nil {
		t.Fatalf("read master: %v", err)
	}
	if got := string(buf[:n]); got != "SENTINEL" {
		t.Errorf("master read %q, want %q (Enter should not have echoed)", got, "SENTINEL")
	}

	restore()
	restore() // idempotent
	after := getLflag(t, slave)
	if after != orig {
		t.Errorf("Lflag after restore = %#x, want %#x", after, orig)
	}
}

func TestSuppressEchoRestoresBeforeConfirmAndMakeRaw(t *testing.T) {
	_, slave := openPty(t)
	orig := getLflag(t, slave) | unix.ECHO | unix.ECHONL | unix.ISIG
	setLflag(t, slave, orig)

	restore, err := SuppressEcho(slave.Fd())
	if err != nil {
		t.Fatalf("SuppressEcho: %v", err)
	}
	t.Cleanup(restore)

	// Confirm must restore echo before prompting.
	if !Confirm(slave, strings.NewReader("y\n"), "Continue? [y/N] ", false) {
		t.Fatal("Confirm returned false for y")
	}
	if got := getLflag(t, slave); got&(unix.ECHO|unix.ECHONL) != unix.ECHO|unix.ECHONL {
		t.Errorf("Lflag after Confirm = %#x, want ECHO|ECHONL restored", got)
	}

	// MakeRaw must restore suppressed echo before snapshotting orig termios, so
	// unraw returns ECHO to its true original state.
	restore2, err := SuppressEcho(slave.Fd())
	if err != nil {
		t.Fatalf("SuppressEcho 2: %v", err)
	}
	t.Cleanup(restore2)
	unraw, err := MakeRaw(slave.Fd())
	if err != nil {
		t.Fatalf("MakeRaw: %v", err)
	}
	unraw()
	if got := getLflag(t, slave); got&(unix.ECHO|unix.ECHONL) != unix.ECHO|unix.ECHONL {
		t.Errorf("Lflag after MakeRaw+unraw = %#x, want ECHO|ECHONL restored", got)
	}
}

func TestSuppressEchoOnPipeFailsCleanly(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	if _, err := SuppressEcho(w.Fd()); err == nil {
		t.Error("SuppressEcho on pipe succeeded, want error")
	}
}

func TestHeightOnNonTTY(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	if got := Height(r.Fd()); got != 0 {
		t.Errorf("Height(pipe) = %d, want 0", got)
	}
	f, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer f.Close()
	if got := Height(f.Fd()); got != 0 {
		t.Errorf("Height(%s) = %d, want 0", os.DevNull, got)
	}
	if got := Height(^uintptr(0)); got != 0 {
		t.Errorf("Height(invalid fd) = %d, want 0", got)
	}
}
