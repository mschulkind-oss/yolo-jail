package awsauth

import (
	"context"
	"os"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfAWSModelListEndsItsGrandchild: ExecRunner runs the aws model-list command under a
// context nothing cancels. A real SIGINT, sent once the grandchild runs, must end it.
func TestInterruptOfAWSModelListEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ExecRunner()(context.Background(), []string{"/bin/sh", "-c", procgrouptest.Script, "sh", h.Path})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
