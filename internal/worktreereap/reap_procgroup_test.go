package worktreereap

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfRunGitEndsItsGrandchild: runGit runs git with procgroup.Command under a context an
// interrupt ends. A real SIGINT, sent once the grandchild runs, must end it.
func TestInterruptOfRunGitEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	procgrouptest.WriteProgram(t, filepath.Join(dir, "git"), h, "")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runGit(dir, "status")
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
