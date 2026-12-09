//go:build darwin

package progress

import (
	"bytes"
	"os"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func openPty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	fd := int(m.Fd())
	for _, req := range []struct {
		name string
		op   uint
	}{{"grantpt", unix.TIOCPTYGRANT}, {"unlockpt", unix.TIOCPTYUNLK}} {
		if err := unix.IoctlSetInt(fd, req.op, 0); err != nil {
			m.Close()
			t.Skipf("%s: %v", req.name, err)
		}
	}
	var name [128]byte
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCPTYGNAME),
		uintptr(unsafe.Pointer(&name[0]))); e != 0 {
		m.Close()
		t.Skipf("ptsname: %v", e)
	}
	path := string(name[:])
	if i := bytes.IndexByte(name[:], 0); i >= 0 {
		path = string(name[:i])
	}
	s, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		t.Skipf("open %s: %v", path, err)
	}
	t.Cleanup(func() { s.Close(); m.Close() })
	return m, s
}

func getLflag(t *testing.T, f *os.File) uint32 {
	t.Helper()
	termios, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	if err != nil {
		t.Fatalf("TIOCGETA: %v", err)
	}
	return uint32(termios.Lflag)
}

func setLflag(t *testing.T, f *os.File, lflag uint32) {
	t.Helper()
	termios, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	if err != nil {
		t.Fatalf("TIOCGETA: %v", err)
	}
	termios.Lflag = uint64(lflag)
	if err := unix.IoctlSetTermios(int(f.Fd()), unix.TIOCSETA, termios); err != nil {
		t.Fatalf("TIOCSETA: %v", err)
	}
}
