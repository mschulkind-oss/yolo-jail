// Package procgrouptest gives tests an event for "a grandchild has ended" without sleeping.
//
// A grandchild opens a FIFO for writing as its stdout-like descriptor 3. The reader the test holds
// sees EOF only when every writer has exited, so EOF is the event. Started is closed once a writer
// has opened the FIFO, which proves the grandchild is running before the test cancels anything.
package procgrouptest

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Holder is a FIFO that a grandchild holds open.
type Holder struct {
	Path    string
	Started <-chan struct{}
	Ended   <-chan struct{}
}

// NewHolder creates the FIFO and a reader goroutine on it. The reader must open before any writer can
// open, so the goroutine blocks in os.Open until the grandchild redirects descriptor 3 to Path.
func NewHolder(t *testing.T) Holder {
	t.Helper()
	path := filepath.Join(t.TempDir(), "held")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r, err := os.Open(path)
		if err != nil {
			return
		}
		defer r.Close()
		close(started)
		_, _ = io.Copy(io.Discard, r)
	}()
	return Holder{Path: path, Started: started, Ended: ended}
}

// Script is the shell fragment for a background grandchild that holds the FIFO named by $1 open.
const Script = `sleep 600 3>"$1" & wait`
