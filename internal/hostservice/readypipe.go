package hostservice

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
)

// The readiness pipe: a launch that spawns one of yolo's own daemons (`yolo internal daemon
// <name>`) hands it the write end of a pipe and the path it waits on, and the daemon writes one
// byte the moment that path's listener is bound. It only WAKES the launch, which still decides by
// connecting: a byte is never evidence that the socket is healthy
// (docs/reference/host-service-startup-diagnostics.md#invariants).

const (
	// ReadyFDEnv names the inherited write end.
	ReadyFDEnv = "YOLO_HOST_SERVICE_READY_FD"
	// ReadyPathEnv is the socket or endpoint path the launch waits on. A daemon that binds
	// several (aws-auth's fronted and host sockets) signals only for this one.
	ReadyPathEnv = "YOLO_HOST_SERVICE_READY_PATH"
)

var (
	readyPipeMu   sync.Mutex
	readyPipe     *os.File
	readyPipePath string
)

// AdoptReadyPipe takes the inherited readiness pipe, if the environment names one: it marks the
// descriptor close-on-exec and unsets the variables, so nothing the daemon starts inherits either.
// internaldaemon.Run calls it before the daemon runs. A descriptor that is not a pipe is left alone.
func AdoptReadyPipe() {
	fd, err := strconv.Atoi(os.Getenv(ReadyFDEnv))
	path := os.Getenv(ReadyPathEnv)
	_ = os.Unsetenv(ReadyFDEnv)
	_ = os.Unsetenv(ReadyPathEnv)
	if err != nil || fd < 3 || path == "" {
		return
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO {
		return
	}
	syscall.CloseOnExec(fd)
	readyPipeMu.Lock()
	defer readyPipeMu.Unlock()
	readyPipe, readyPipePath = os.NewFile(uintptr(fd), "host-service-ready"), filepath.Clean(path)
}

// NotifyReady tells the launch that path now accepts connections. Every daemon's bind calls it,
// after the listener is in LISTEN at path. It writes once, for the path the launch waits on, and
// does nothing for any other path or with no pipe.
func NotifyReady(path string) {
	readyPipeMu.Lock()
	defer readyPipeMu.Unlock()
	if readyPipe == nil || filepath.Clean(path) != readyPipePath {
		return
	}
	_, _ = readyPipe.Write([]byte{1})
	_ = readyPipe.Close()
	readyPipe = nil
}

// WatchReadyPipe returns a channel that receives once when the daemon holding r's write end calls
// NotifyReady, and is closed instead when every write end closed without a byte. Closing r ends the
// watch.
func WatchReadyPipe(r *os.File) <-chan struct{} {
	ready := make(chan struct{}, 1)
	go func() {
		var b [1]byte
		if n, _ := r.Read(b[:]); n == 1 {
			ready <- struct{}{}
			return
		}
		close(ready)
	}()
	return ready
}
