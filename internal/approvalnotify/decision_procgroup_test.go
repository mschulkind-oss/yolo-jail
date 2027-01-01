package approvalnotify

import (
	"context"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestDecisionEndsTheCLIsChildrenWhenCancelled: a cancelled decision interrupts the CLI's group and
// ends the children the CLI left running. The grandchild's FIFO reaches EOF only once it has ended.
func TestDecisionEndsTheCLIsChildrenWhenCancelled(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = Decision(ctx, "/bin/sh", []string{"-c", procgrouptest.Script, "sh", h.Path})
	}()
	<-h.Started
	cancel()
	<-done
	select {
	case <-h.Ended:
	case <-t.Context().Done():
		t.Fatal("grandchild still holds the FIFO after the decision was cancelled")
	}
}
