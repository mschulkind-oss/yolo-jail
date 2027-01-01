package approvalnotify

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfDecisionEndsItsGrandchild: Decision runs its CLI under a context nothing cancels. A real
// SIGINT, sent once the grandchild runs, must end it. The grandchild runs in the foreground of the sh
// stand-in, because a non-interactive sh ignores SIGINT for background jobs. Ignoring SIGINT in the test
// makes a removed handler fail by timeout rather than by killing the test binary.
func TestInterruptOfDecisionEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	signal.Ignore(os.Interrupt)
	t.Cleanup(func() { signal.Reset(os.Interrupt) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = Decision(context.Background(), "/bin/sh", []string{"-c", `sleep 600 3>"$1"`, "sh", h.Path})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
