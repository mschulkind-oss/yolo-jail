//go:build linux || darwin

package ttyproxy

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenPtyRoundTrip(t *testing.T) {
	master, slave, err := openPty()
	if err != nil {
		t.Skipf("openPty unavailable in this environment: %v", err)
	}
	defer unix.Close(master)
	defer unix.Close(slave)

	cooked, err := unix.IoctlGetTermios(slave, ioctlGetTermios)
	if err != nil {
		t.Fatalf("IoctlGetTermios on pty slave: %v", err)
	}
	setRaw(slave, cooked)
	restoreTerminal(slave, cooked)
}

func TestPasteWakeSignalsAndDrains(t *testing.T) {
	w, err := newPasteWake()
	if err != nil {
		t.Fatalf("newPasteWake: %v", err)
	}
	defer w.close()

	if w.fd() < 0 {
		t.Fatalf("pasteWake fd = %d, want >= 0", w.fd())
	}
	w.signal()
	fds := []unix.PollFd{{Fd: int32(w.fd()), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, 100)
	if err != nil {
		t.Fatalf("poll after signal: %v", err)
	}
	if n == 0 || fds[0].Revents&unix.POLLIN == 0 {
		t.Fatalf("pasteWake fd not readable after signal: n=%d revents=%#x", n, fds[0].Revents)
	}
	w.drain()
	fds[0].Revents = 0
	n, err = unix.Poll(fds, 0)
	if err != nil {
		t.Fatalf("poll after drain: %v", err)
	}
	if n != 0 && fds[0].Revents&unix.POLLIN != 0 {
		t.Fatalf("pasteWake fd still readable after drain: revents=%#x", fds[0].Revents)
	}
}
