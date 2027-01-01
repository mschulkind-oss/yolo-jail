package gitbroker

import (
	"context"
	"os"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfImportGitEndsItsGrandchild: runImportGit runs git under a context nothing cancels.
// A real SIGINT, sent once the grandchild runs, must end it.
func TestInterruptOfImportGitEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runImportGit(context.Background(), "/bin/sh", nil, "-c", procgrouptest.Script, "sh", h.Path)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
