package mcpauth

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfClientSecretCommandEndsItsGrandchild: runClientSecretCommand runs the command under a
// context nothing cancels. A real SIGINT, sent once the grandchild runs, must end it. The command also has
// a 10-second timeout, so the error is checked too: only the interrupt ends it with "failed", not "timed out".
// Ignoring SIGINT in the test makes a removed handler fail by timeout rather than by killing the test binary.
func TestInterruptOfClientSecretCommandEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	signal.Ignore(os.Interrupt)
	t.Cleanup(func() { signal.Reset(os.Interrupt) })
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, err = runClientSecretCommand(context.Background(), []string{"/bin/sh", "-c", procgrouptest.Script, "sh", h.Path})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
	if err == nil || err.Error() != "mcp-auth: client_secret_command failed" {
		t.Fatalf("an interrupted client_secret_command returned %v, want the failure an interrupt gives", err)
	}
}
