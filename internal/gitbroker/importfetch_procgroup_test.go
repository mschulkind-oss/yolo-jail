package gitbroker

import (
	"context"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestRunImportGitEndsTheGitChildrenWhenCancelled: cancelling a fetch ends the processes git started.
func TestRunImportGitEndsTheGitChildrenWhenCancelled(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runImportGit(ctx, "/bin/sh", nil, "-c", procgrouptest.Script, "sh", h.Path)
	}()
	<-h.Started
	cancel()
	<-done
	select {
	case <-h.Ended:
	case <-t.Context().Done():
		t.Fatal("grandchild still holds the FIFO after the fetch was cancelled")
	}
}
