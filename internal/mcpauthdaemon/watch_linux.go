//go:build linux

package mcpauthdaemon

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

type inotifyWatcher struct {
	fd    int
	wakeR int
	wakeW int
	ch    chan struct{}
	done  chan struct{}
	once  sync.Once
	names map[int32]map[string]bool
}

func newReplicaWatcher(targets []watchTarget) (replicaWatcher, error) {
	if len(targets) == 0 {
		return noopWatcher{}, nil
	}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("inotify: %w", err)
	}
	var wake [2]int
	if err := unix.Pipe2(wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("inotify wake pipe: %w", err)
	}
	names := make(map[int32]map[string]bool)
	mask := uint32(unix.IN_CLOSE_WRITE | unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_DELETE | unix.IN_MOVED_FROM)
	for _, target := range targets {
		wd, err := unix.InotifyAddWatch(fd, target.dir, mask)
		if err != nil {
			_ = unix.Close(fd)
			_ = unix.Close(wake[0])
			_ = unix.Close(wake[1])
			return nil, fmt.Errorf("watch %s: %w", target.dir, err)
		}
		set := names[int32(wd)]
		if set == nil {
			set = make(map[string]bool)
			names[int32(wd)] = set
		}
		set[filepath.Base(target.file)] = true
	}
	w := &inotifyWatcher{
		fd:    fd,
		wakeR: wake[0],
		wakeW: wake[1],
		ch:    make(chan struct{}, 1),
		done:  make(chan struct{}),
		names: names,
	}
	go w.loop()
	return w, nil
}

func (w *inotifyWatcher) events() <-chan struct{} { return w.ch }

func (w *inotifyWatcher) close() error {
	w.once.Do(func() {
		_, _ = unix.Write(w.wakeW, []byte{1})
		<-w.done
		_ = unix.Close(w.fd)
		_ = unix.Close(w.wakeR)
		_ = unix.Close(w.wakeW)
	})
	return nil
}

func (w *inotifyWatcher) loop() {
	defer close(w.done)
	buf := make([]byte, 64*1024)
	for {
		fds := []unix.PollFd{
			{Fd: int32(w.fd), Events: unix.POLLIN},
			{Fd: int32(w.wakeR), Events: unix.POLLIN},
		}
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || fds[1].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR) != 0 {
			return
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			continue
		}
		notify := false
		for {
			n, readErr := unix.Read(w.fd, buf)
			if errors.Is(readErr, unix.EINTR) {
				continue
			}
			if errors.Is(readErr, unix.EAGAIN) || n <= 0 {
				break
			}
			for off := 0; off+unix.SizeofInotifyEvent <= n; {
				ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
				nameLen := int(ev.Len)
				name := ""
				if nameLen > 0 && off+unix.SizeofInotifyEvent+nameLen <= n {
					name = strings.TrimRight(string(buf[off+unix.SizeofInotifyEvent:off+unix.SizeofInotifyEvent+nameLen]), "\x00")
				}
				off += unix.SizeofInotifyEvent + nameLen
				if ev.Mask&unix.IN_Q_OVERFLOW != 0 || ev.Mask&unix.IN_IGNORED != 0 {
					notify = true
					continue
				}
				if set := w.names[ev.Wd]; set == nil || name == "" || set[name] {
					notify = true
				}
			}
		}
		if notify {
			select {
			case w.ch <- struct{}{}:
			default:
			}
		}
	}
}
