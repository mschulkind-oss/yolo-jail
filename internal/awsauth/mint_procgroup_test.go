package awsauth

import (
	"context"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestExecRunnerEndsTheCommandsChildrenWhenCancelled: cancelling the aws command ends the processes it started.
func TestExecRunnerEndsTheCommandsChildrenWhenCancelled(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ExecRunner()(ctx, []string{"/bin/sh", "-c", procgrouptest.Script, "sh", h.Path})
	}()
	<-h.Started
	cancel()
	<-done
	select {
	case <-h.Ended:
	case <-t.Context().Done():
		t.Fatal("grandchild still holds the FIFO after the command was cancelled")
	}
}
