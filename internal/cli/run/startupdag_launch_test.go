package run

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestStartupDAGLaunchStreamLock pins the launch log's lock: concurrent startup nodes write one
// launch's log from many goroutines at once, and every line must reach launch.log whole. Delete the
// mutex from teeLog and -race reports the concurrent writes to the log file, and lines can
// interleave mid-write. The writes take the log-only path nodes use (LaunchLogOnly), since the
// terminal half is never written concurrently: nodes route terminal output through nodeBuffer.
func TestStartupDAGLaunchStreamLock(t *testing.T) {
	ws := t.TempDir()
	var stdout, stderr bytes.Buffer
	o := &Options{Workspace: ws, Stdout: &stdout, Stderr: &stderr, Getenv: func(string) string { return "" }}

	l := attachLaunchLog(o)
	if l == nil {
		t.Fatal("attachLaunchLog returned nil for a writable workspace")
	}

	const writers, linesEach = 8, 50
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := LaunchLogOnly(o.Stderr)
			for j := range linesEach {
				fmt.Fprintf(w, "node-%d line-%d\n", i, j)
			}
		}()
	}
	wg.Wait()
	l.finish(0)

	raw, err := os.ReadFile(filepath.Join(ws, ".yolo", "logs", LaunchLogName))
	if err != nil {
		t.Fatalf("reading launch.log: %v", err)
	}
	for i := range writers {
		for j := range linesEach {
			want := fmt.Sprintf("node-%d line-%d\n", i, j)
			if !strings.Contains(string(raw), want) {
				t.Errorf("launch.log lost or split line %q", want)
			}
		}
	}
}
