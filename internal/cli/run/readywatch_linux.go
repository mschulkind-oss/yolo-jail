//go:build linux

package run

import (
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

type dirWatcher struct {
	f          *os.File
	targetBase string
	ch         chan struct{}
	done       chan struct{}
	once       sync.Once
}

func watchTargetPath(targetPath string) pathWatcher {
	if targetPath == "" {
		return nil
	}
	dir := filepath.Dir(targetPath)
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil
	}
	const mask = unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_CLOSE_WRITE | unix.IN_ATTRIB
	if _, err := unix.InotifyAddWatch(fd, dir, mask); err != nil {
		_ = unix.Close(fd)
		return nil
	}
	w := &dirWatcher{
		f:          os.NewFile(uintptr(fd), "inotify:"+dir),
		targetBase: filepath.Base(targetPath),
		ch:         make(chan struct{}, 1),
		done:       make(chan struct{}),
	}
	go w.loop()
	return w
}

func (w *dirWatcher) events() <-chan struct{} { return w.ch }

func (w *dirWatcher) close() {
	w.once.Do(func() {
		_ = w.f.Close()
		<-w.done
	})
}

func (w *dirWatcher) signal() {
	select {
	case w.ch <- struct{}{}:
	default:
	}
}

func (w *dirWatcher) loop() {
	defer close(w.done)
	buf := make([]byte, 64*(unix.SizeofInotifyEvent+unix.NAME_MAX+1))
	for {
		n, err := w.f.Read(buf)
		if err != nil {
			return
		}
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			nameStart := off + unix.SizeofInotifyEvent
			nameEnd := nameStart + int(ev.Len)
			if nameEnd > n {
				break
			}
			name := string(buf[nameStart:nameEnd])
			for len(name) > 0 && name[len(name)-1] == 0 {
				name = name[:len(name)-1]
			}
			if name == w.targetBase || ev.Mask&unix.IN_Q_OVERFLOW != 0 {
				w.signal()
			}
			off = nameEnd
		}
	}
}
