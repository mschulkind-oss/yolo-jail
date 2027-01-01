package procgroup

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestOwnEndsTheGrandchildWhenTheContextEnds starts a grandchild that holds the write end of a pipe
// the test reads. The pipe reaches EOF only when every holder has exited, so EOF is the event that
// the grandchild has ended. No timing is asserted; the test fails only if EOF never comes.
func TestOwnEndsTheGrandchildWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 600 & echo $!; wait")
	cmd.Stdout = w
	Own(cmd, 0)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	pidLine := make([]byte, 32)
	n, err := r.Read(pidLine)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if _, err := strconv.Atoi(strings.TrimSpace(string(pidLine[:n]))); err != nil {
		t.Fatalf("grandchild pid line %q: %v", pidLine[:n], err)
	}
	cancel()
	_ = cmd.Wait()
	done := make(chan struct{})
	go func() { _, _ = io.ReadAll(r); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("grandchild still holds the pipe after the command was cancelled")
	}
}
