//go:build linux

package run

import (
	"sync"

	"golang.org/x/sys/unix"
)

// watchProcessExit watches pid through a pidfd: it turns readable once the process has ended, which
// is after the kernel closed its descriptors, the liveness lock among them. A pid already gone, or a
// kernel without pidfd_open, yields (nil, no-op) when unwatchable and an already-closed channel when
// gone.
func watchProcessExit(pid int) (<-chan struct{}, func()) {
	pfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		if err == unix.ESRCH {
			ch := make(chan struct{})
			close(ch)
			return ch, func() {}
		}
		return nil, func() {}
	}
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		_ = unix.Close(pfd)
		return nil, func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fds := []unix.PollFd{{Fd: int32(pfd), Events: unix.POLLIN}, {Fd: int32(p[0]), Events: unix.POLLIN}}
		for {
			_, err := unix.Poll(fds, -1)
			if err == unix.EINTR {
				continue
			}
			break
		}
		_ = unix.Close(pfd)
		_ = unix.Close(p[0])
	}()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			_ = unix.Close(p[1]) // EOF wakes the poll; the goroutine owns the other three fds
		})
	}
	return done, cancel
}
