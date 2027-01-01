package hostservice

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// A daemon's bind signals the launch that waits on that path, once, and neither the descriptor nor
// its variables are left for a child of the daemon.
func TestTheBindSignalsTheLaunchWaitingOnItsPath(t *testing.T) {
	dir := shortDir(t)
	awaited, other := filepath.Join(dir, "a.sock"), filepath.Join(dir, "b.sock")
	r := testsupport.InheritReadyPipe(t, ReadyFDEnv, ReadyPathEnv, awaited)
	fd, err := strconv.Atoi(os.Getenv(ReadyFDEnv))
	if err != nil {
		t.Fatal(err)
	}
	AdoptReadyPipe()
	for _, name := range []string{ReadyFDEnv, ReadyPathEnv} {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s=%q is left for the daemon's children", name, v)
		}
	}
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 || flags&syscall.FD_CLOEXEC == 0 {
		t.Errorf("the adopted descriptor is not close-on-exec (flags %#x, %v)", flags, errno)
	}

	// Another socket of the same daemon says nothing: the pipe is still held.
	ln, err := bindUnixSocket(other)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if readyPipe == nil {
		t.Fatal("a bind at another path used the signal up")
	}

	ready := WatchReadyPipe(r)
	ln, err = bindUnixSocket(awaited)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, ok := <-ready; !ok {
		t.Fatal("the pipe ended without the daemon's signal")
	}
	NotifyReady(awaited) // A second bind of the same path writes to nothing.
	if readyPipe != nil {
		t.Error("the pipe is still held after its one signal")
	}
}

// Publishing an endpoint file is a bind too.
func TestAnEndpointServerSignalsTheLaunch(t *testing.T) {
	endpoint := filepath.Join(shortDir(t), "svc.endpoint")
	r := testsupport.InheritReadyPipe(t, ReadyFDEnv, ReadyPathEnv, endpoint)
	AdoptReadyPipe()
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- ServeLocalEndpoint(func(*Session) {}, endpoint, stop) }()
	if _, ok := <-WatchReadyPipe(r); !ok {
		t.Error("the pipe ended without the server's signal")
	}
	close(stop)
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// A daemon that exits before it binds closes the pipe, which the launch reads as an end, not as a
// signal.
func TestAnUnsignalledReadyPipeEndsClosed(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_ = w.Close()
	if _, ok := <-WatchReadyPipe(r); ok {
		t.Error("a pipe that ended with no byte was reported as a signal")
	}
}

// What the variables name is taken only when it is a pipe this process was handed.
func TestOnlyAnInheritedPipeIsAdopted(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for name, fd := range map[string]string{"a regular file": strconv.Itoa(int(f.Fd())), "stderr": "2", "no number": "x", "nothing open": "9999"} {
		t.Setenv(ReadyFDEnv, fd)
		t.Setenv(ReadyPathEnv, "/some.sock")
		AdoptReadyPipe()
		if readyPipe != nil {
			t.Errorf("%s was adopted as the readiness pipe", name)
			readyPipe = nil
		}
	}
	if _, err := f.WriteString("still open"); err != nil {
		t.Errorf("a descriptor that is not a pipe was closed: %v", err)
	}
}
