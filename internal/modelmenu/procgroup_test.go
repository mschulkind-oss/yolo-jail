package modelmenu

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCancelledCatalogEndsItsGrandchild: the catalog program starts a grandchild that inherits its
// stdout and then signals readiness by creating a file. Cancelling the context must end the grandchild
// too; the stdout copy only finishes once every holder of the pipe has exited, so runCatalogCtx
// returning is the event that the grandchild has ended.
func TestCancelledCatalogEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runCatalogCtx(ctx, []string{"/bin/sh", "-c", `sleep 600 & touch "$1"; wait`, "sh"}, []string{ready}, nil)
		done <- err
	}()
	for deadline := time.Now().Add(30 * time.Second); ; {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the catalog program never started its grandchild")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled catalog run returned no error")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the catalog run did not end: its grandchild still holds the output pipe")
	}
}
