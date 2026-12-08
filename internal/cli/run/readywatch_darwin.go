//go:build darwin

package run

import (
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

type dirWatcher struct {
	kq    int
	dirFD int
	pipeR int
	pipeW int
	ch    chan struct{}
	done  chan struct{}
	once  sync.Once
}

func watchTargetPath(targetPath string) pathWatcher {
	if targetPath == "" {
		return nil
	}
	dir := filepath.Dir(targetPath)
	dirFD, err := unix.Open(dir, unix.O_RDONLY|unix.O_EVTONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	kq, err := unix.Kqueue()
	if err != nil {
		_ = unix.Close(dirFD)
		return nil
	}
	var pipeFDs [2]int
	if err := unix.Pipe(pipeFDs[:]); err != nil {
		_ = unix.Close(kq)
		_ = unix.Close(dirFD)
		return nil
	}
	unix.CloseOnExec(pipeFDs[0])
	unix.CloseOnExec(pipeFDs[1])
	changes := []unix.Kevent_t{
		{
			Ident:  uint64(dirFD),
			Filter: unix.EVFILT_VNODE,
			Flags:  unix.EV_ADD | unix.EV_CLEAR,
			Fflags: unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_ATTRIB | unix.NOTE_RENAME | unix.NOTE_DELETE,
		},
		{
			Ident:  uint64(pipeFDs[0]),
			Filter: unix.EVFILT_READ,
			Flags:  unix.EV_ADD | unix.EV_CLEAR,
		},
	}
	if _, err := unix.Kevent(kq, changes, nil, nil); err != nil {
		_ = unix.Close(pipeFDs[0])
		_ = unix.Close(pipeFDs[1])
		_ = unix.Close(kq)
		_ = unix.Close(dirFD)
		return nil
	}
	w := &dirWatcher{
		kq:    kq,
		dirFD: dirFD,
		pipeR: pipeFDs[0],
		pipeW: pipeFDs[1],
		ch:    make(chan struct{}, 1),
		done:  make(chan struct{}),
	}
	go w.loop()
	return w
}

func (w *dirWatcher) events() <-chan struct{} { return w.ch }

func (w *dirWatcher) close() {
	w.once.Do(func() {
		_, _ = unix.Write(w.pipeW, []byte{0})
		<-w.done
		_ = unix.Close(w.kq)
		_ = unix.Close(w.dirFD)
		_ = unix.Close(w.pipeR)
		_ = unix.Close(w.pipeW)
	})
}

func (w *dirWatcher) loop() {
	defer close(w.done)
	var evs [4]unix.Kevent_t
	for {
		n, err := unix.Kevent(w.kq, nil, evs[:], nil)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		for i := 0; i < n; i++ {
			if int(evs[i].Ident) == w.pipeR {
				return
			}
		}
		if n > 0 {
			select {
			case w.ch <- struct{}{}:
			default:
			}
		}
	}
}
