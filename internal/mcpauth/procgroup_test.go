package mcpauth

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCancelledClientSecretCommandEndsItsGrandchild: the command starts a grandchild that inherits its
// stdout, then creates a file to show it is running. Cancelling must end the grandchild as well; the
// stdout copy finishes only when every holder of the pipe has exited.
func TestCancelledClientSecretCommandEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runClientSecretCommand(ctx, []string{"/bin/sh", "-c", `sleep 600 & touch "$1"; wait`, "sh", ready})
		done <- err
	}()
	for deadline := time.Now().Add(30 * time.Second); ; {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the command never started its grandchild")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled client_secret_command returned no error")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the command did not end: its grandchild still holds the output pipe")
	}
}
