package awsebs

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfAWSEndsItsGrandchild: runAWS runs aws under a context nothing cancels. A real SIGINT,
// sent once the grandchild runs, must end it. Ignoring SIGINT in the test makes a removed handler fail
// by timeout rather than by killing the test binary.
func TestInterruptOfAWSEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	procgrouptest.WriteProgram(t, filepath.Join(dir, "aws"), h, "")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	signal.Ignore(os.Interrupt)
	t.Cleanup(func() { signal.Reset(os.Interrupt) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runAWS(context.Background(), nil, "configure", "export-credentials", "--format", "process")
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
