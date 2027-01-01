//go:build darwin

package run

import (
	"sync"
	"syscall"
)

// watchLogWrites watches path with a kqueue EVFILT_VNODE NOTE_WRITE on an open descriptor of it. A
// cancel wakes the watcher through EVFILT_USER, serialized with the watcher's own close of the
// kqueue and the file by mu, as watchProcessExit does.
func watchLogWrites(path string) (<-chan struct{}, func()) {
	f, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, func() {}
	}
	kq, err := syscall.Kqueue()
	if err != nil {
		_ = syscall.Close(f)
		return nil, func() {}
	}
	syscall.CloseOnExec(kq)
	changes := []syscall.Kevent_t{
		{Ident: uint64(f), Filter: syscall.EVFILT_VNODE, Flags: syscall.EV_ADD | syscall.EV_CLEAR, Fflags: syscall.NOTE_WRITE | syscall.NOTE_EXTEND},
		{Ident: 1, Filter: syscall.EVFILT_USER, Flags: syscall.EV_ADD | syscall.EV_CLEAR},
	}
	if _, err := syscall.Kevent(kq, changes, nil, nil); err != nil {
		_ = syscall.Close(kq)
		_ = syscall.Close(f)
		return nil, func() {}
	}
	var mu sync.Mutex
	closed := false
	closeAll := func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			closed = true
			_ = syscall.Close(kq)
			_ = syscall.Close(f)
		}
	}
	wrote := make(chan struct{}, 1)
	go func() {
		defer closeAll()
		var ev [1]syscall.Kevent_t
		for {
			n, err := syscall.Kevent(kq, nil, ev[:], nil)
			if err == syscall.EINTR {
				continue
			}
			if err != nil || n != 1 || ev[0].Filter != syscall.EVFILT_VNODE {
				return // the cancel's user event, or a failure: stop watching
			}
			select {
			case wrote <- struct{}{}:
			default:
			}
		}
	}()
	cancel := func() {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return
		}
		_, _ = syscall.Kevent(kq, []syscall.Kevent_t{{Ident: 1, Filter: syscall.EVFILT_USER, Fflags: syscall.NOTE_TRIGGER}}, nil, nil)
	}
	return wrote, cancel
}
