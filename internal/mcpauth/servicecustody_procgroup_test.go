package mcpauth

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestTheCancelOfClientSecretCommandEndsItsGrandchild verifies that cancelling the caller's
// context ends the command's grandchild without sending an interrupt.
func TestTheCancelOfClientSecretCommandEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	program := filepath.Join(t.TempDir(), "client-secret")
	procgrouptest.WriteProgram(t, program, h, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, err = runClientSecretCommand(ctx, []string{program})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, cancel, done)
	if err == nil || err.Error() != "mcp-auth: client_secret_command failed" {
		t.Fatalf("a cancelled client_secret_command returned %v, want cancellation failure", err)
	}
}
