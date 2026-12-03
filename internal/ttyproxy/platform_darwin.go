//go:build darwin

package ttyproxy

import (
	"bytes"
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	ioctlGetTermios = unix.TIOCGETA
	ioctlSetTermios = unix.TIOCSETA
)

// raiseStop sends SIGTSTP to this process (targeted at our pid, never pgroup-wide).
func raiseStop() error {
	return unix.Kill(unix.Getpid(), unix.SIGTSTP)
}

// pasteWake wakes proxyLoop's unix.Poll when an off-loop OnImagePaste finishes.
type pasteWake struct {
	rfd int
	wfd int
}

func newPasteWake() (*pasteWake, error) {
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		return nil, err
	}
	unix.CloseOnExec(p[0])
	unix.CloseOnExec(p[1])
	if err := unix.SetNonblock(p[0], true); err != nil {
		_ = unix.Close(p[0])
		_ = unix.Close(p[1])
		return nil, err
	}
	if err := unix.SetNonblock(p[1], true); err != nil {
		_ = unix.Close(p[0])
		_ = unix.Close(p[1])
		return nil, err
	}
	return &pasteWake{rfd: p[0], wfd: p[1]}, nil
}

func (w *pasteWake) fd() int {
	if w == nil {
		return -1
	}
	return w.rfd
}

func (w *pasteWake) signal() {
	if w == nil {
		return
	}
	var one [1]byte
	one[0] = 1
	_, _ = unix.Write(w.wfd, one[:])
}

func (w *pasteWake) drain() {
	if w == nil {
		return
	}
	var buf [64]byte
	for {
		n, err := unix.Read(w.rfd, buf[:])
		if n <= 0 || err != nil {
			return
		}
	}
}

func (w *pasteWake) close() {
	if w == nil {
		return
	}
	_ = unix.Close(w.rfd)
	_ = unix.Close(w.wfd)
}

// openPty opens a new pty master/slave pair on macOS using /dev/ptmx and the
// BSD TIOCPTYGRANT / TIOCPTYUNLK / TIOCPTYGNAME ioctls.
func openPty() (master, slave int, err error) {
	master, err = unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, -1, err
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(master), unix.TIOCPTYGRANT, 0); e != 0 {
		_ = unix.Close(master)
		return -1, -1, e
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(master), unix.TIOCPTYUNLK, 0); e != 0 {
		_ = unix.Close(master)
		return -1, -1, e
	}
	// TIOCPTYGNAME expects a 128-byte buffer (_IOC_SIZE(TIOCPTYGNAME) == 128).
	var name [128]byte
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(master), unix.TIOCPTYGNAME,
		uintptr(unsafe.Pointer(&name[0]))); e != 0 {
		_ = unix.Close(master)
		return -1, -1, e
	}
	nul := bytes.IndexByte(name[:], 0)
	if nul <= 0 {
		_ = unix.Close(master)
		return -1, -1, errors.New("ttyproxy: TIOCPTYGNAME returned empty slave path")
	}
	slavePath := string(name[:nul])
	slave, err = unix.Open(slavePath, unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = unix.Close(master)
		return -1, -1, err
	}
	return master, slave, nil
}
