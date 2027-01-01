package testsupport

import (
	"os"
	"strconv"
	"syscall"
	"testing"
)

// InheritReadyPipe sets this process up as a spawned daemon whose launch waits on path: it puts the
// write end of a pipe in the environment under the two names and returns the read end. The caller
// then adopts it (hostservice.AdoptReadyPipe), which takes the descriptor over. The names are
// parameters because hostservice's own tests use this package.
func InheritReadyPipe(t *testing.T, fdEnv, pathEnv, path string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	// A duplicate, so that closing w here leaves the adopted descriptor the only write end.
	fd, err := syscall.Dup(int(w.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	t.Setenv(fdEnv, strconv.Itoa(fd))
	t.Setenv(pathEnv, path)
	return r
}
