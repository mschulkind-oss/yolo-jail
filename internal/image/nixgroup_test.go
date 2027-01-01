package image

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// writeHoldingNix writes an executable that ignores its arguments and leaves a grandchild holding the FIFO at
// holder open. Started on the holder proves the grandchild ran before the test cancels anything.
func writeHoldingNix(t *testing.T, dir, holder string) string {
	t.Helper()
	path := filepath.Join(dir, "nix")
	script := "#!/bin/sh\nsleep 600 3>'" + holder + "' & wait\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestCancelledNixBuildEndsItsGrandchild: runNixBuildContext must end nix's grandchild when its context
// is cancelled. The holder's EOF is the event that every process holding the FIFO has exited.
func TestCancelledNixBuildEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	nix := writeHoldingNix(t, dir, h.Path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runNixBuildContext(ctx, []string{nix}, dir, os.Environ(), filepath.Join(dir, "out"), os.Stderr)
	}()
	awaitNixGrandchild(t, h, cancel, done)
}

// TestCancelledNixEvalEndsItsGrandchild: EvalImageIdentityContext runs `nix` from PATH; cancelling its
// context must end the grandchild of that eval.
func TestCancelledNixEvalEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	writeHoldingNix(t, dir, h.Path)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		EvalImageIdentityContext(ctx, dir)
	}()
	awaitNixGrandchild(t, h, cancel, done)
}

func awaitNixGrandchild(t *testing.T, h procgrouptest.Holder, cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	select {
	case <-h.Started:
	case <-time.After(30 * time.Second):
		t.Fatal("the fake nix never started its grandchild")
	}
	cancel()
	select {
	case <-h.Ended:
	case <-time.After(60 * time.Second):
		t.Fatal("cancelling nix left its grandchild running")
	}
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("the nix call did not return after cancel")
	}
}
