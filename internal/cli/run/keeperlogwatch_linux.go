//go:build linux

package run

import (
	"sync"

	"golang.org/x/sys/unix"
)

// watchLogWrites watches path with inotify for writes (IN_MODIFY). Its goroutine owns the inotify
// descriptor and the cancel pipe's read end, and closes them when cancel wakes it.
func watchLogWrites(path string) (<-chan struct{}, func()) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		return nil, func() {}
	}
	if _, err := unix.InotifyAddWatch(fd, path, unix.IN_MODIFY); err != nil {
		_ = unix.Close(fd)
		return nil, func() {}
	}
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		_ = unix.Close(fd)
		return nil, func() {}
	}
	wrote := make(chan struct{}, 1)
	go func() {
		defer func() {
			_ = unix.Close(fd)
			_ = unix.Close(p[0])
		}()
		buf := make([]byte, 4096)
		for {
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: int32(p[0]), Events: unix.POLLIN}}
			if _, err := unix.Poll(fds, -1); err == unix.EINTR {
				continue
			} else if err != nil || fds[1].Revents != 0 {
				return
			}
			if _, err := unix.Read(fd, buf); err != nil && err != unix.EINTR {
				return
			}
			select {
			case wrote <- struct{}{}:
			default: // one pending event already says the log grew
			}
		}
	}()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			_ = unix.Close(p[1]) // EOF wakes the poll; the goroutine owns the other fds
		})
	}
	return wrote, cancel
}
