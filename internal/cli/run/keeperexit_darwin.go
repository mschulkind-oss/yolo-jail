//go:build darwin

package run

import (
	"sync"
	"syscall"
)

// watchProcessExit watches pid with a kqueue NOTE_EXIT. A pid already gone yields a closed
// channel. cancel wakes the watcher through EVFILT_USER, serialized with the watcher's own close
// of the kqueue by mu, so it never writes to a descriptor that was closed (and maybe reused).
func watchProcessExit(pid int) (<-chan struct{}, func()) {
	kq, err := syscall.Kqueue()
	if err != nil {
		return nil, func() {}
	}
	syscall.CloseOnExec(kq)
	changes := []syscall.Kevent_t{
		{Ident: uint64(pid), Filter: syscall.EVFILT_PROC, Flags: syscall.EV_ADD | syscall.EV_ONESHOT, Fflags: syscall.NOTE_EXIT},
		{Ident: 1, Filter: syscall.EVFILT_USER, Flags: syscall.EV_ADD | syscall.EV_CLEAR},
	}
	if _, err := syscall.Kevent(kq, changes, nil, nil); err != nil {
		_ = syscall.Close(kq)
		if err == syscall.ESRCH {
			ch := make(chan struct{})
			close(ch)
			return ch, func() {}
		}
		return nil, func() {}
	}
	var mu sync.Mutex
	closed := false
	closeKq := func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			closed = true
			_ = syscall.Close(kq)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer closeKq()
		var ev [1]syscall.Kevent_t
		for {
			_, err := syscall.Kevent(kq, nil, ev[:], nil)
			if err == syscall.EINTR {
				continue
			}
			return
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
	return done, cancel
}
