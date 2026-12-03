//go:build linux

package ttyproxy

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	ioctlGetTermios = unix.TCGETS
	ioctlSetTermios = unix.TCSETS
)

// raiseStop sends SIGTSTP to this process — TARGETED, never pgroup-wide — aimed at the
// calling THREAD, so control returns past it only once the process was stopped and
// continued, or the signal was ignored. Every ^Z stop goes through it.
//
// ⚠ NOT kill(getpid(), SIGTSTP). A process-directed signal is taken by the thread-group
// leader whenever the leader does not block it, and the Go thread that raised it returns
// from kill() and runs on until the leader's group stop reaches it. suspendAfterReset reads
// "the syscall returned" as "ignored or continued" and re-raws the terminal, so the proxy
// stopped with the shell's terminal left raw (CI run 41138698250). The kernel acts on a
// signal pending on the current thread before that thread returns to user code.
func raiseStop() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return unix.Tgkill(unix.Getpid(), unix.Gettid(), unix.SIGTSTP)
}

// pasteWake wakes proxyLoop's unix.Poll when an off-loop OnImagePaste finishes.
type pasteWake struct {
	evfd int
}

func newPasteWake() (*pasteWake, error) {
	fd, err := unix.Eventfd(0, unix.EFD_NONBLOCK|unix.EFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	return &pasteWake{evfd: fd}, nil
}

func (w *pasteWake) fd() int {
	if w == nil {
		return -1
	}
	return w.evfd
}

func (w *pasteWake) signal() {
	if w == nil {
		return
	}
	var one [8]byte
	one[0] = 1
	_, _ = unix.Write(w.evfd, one[:])
}

func (w *pasteWake) drain() {
	if w == nil {
		return
	}
	var buf [8]byte
	_, _ = unix.Read(w.evfd, buf[:])
}

func (w *pasteWake) close() {
	if w == nil {
		return
	}
	_ = unix.Close(w.evfd)
}

// openPty opens a new pty master/slave pair (no setsid — setsid broke
// `podman -it`).
func openPty() (master, slave int, err error) {
	master, err = unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return -1, -1, err
	}
	// grantpt + unlockpt: unlock the slave.
	var unlock int
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(master), unix.TIOCSPTLCK,
		uintptr(unsafe.Pointer(&unlock))); e != 0 {
		unix.Close(master)
		return -1, -1, e
	}
	// TIOCGPTN: get the pty number.
	var ptn uint32
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(master), unix.TIOCGPTN,
		uintptr(unsafe.Pointer(&ptn))); e != 0 {
		unix.Close(master)
		return -1, -1, e
	}
	slavePath := ptsPath(ptn)
	slave, err = unix.Open(slavePath, unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		unix.Close(master)
		return -1, -1, err
	}
	return master, slave, nil
}

func ptsPath(n uint32) string {
	return "/dev/pts/" + uitoa(uint64(n))
}

func uitoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// selfSuspend restores cooked termios and resets the terminal, then raises
// SIGTSTP on OUR pid only — TARGETED, never pgroup-wide (that would stop podman).
func selfSuspend(inFd int, cooked *unix.Termios) {
	restoreTerminal(inFd, cooked)
	// SIGTSTP with the DEFAULT disposition stops us; the shell prints
	// "[1]+ Stopped" and `fg` later sends SIGCONT (handled -> re-raw).
	_ = raiseStop()
	// Control returns here after SIGCONT.
}
