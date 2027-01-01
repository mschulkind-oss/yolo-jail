package tapprograms

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfBrewEndsItsGrandchild: Fetcher.runCmd runs brew outside the terminal's group under a
// context nothing cancels. A real SIGINT, sent once the grandchild runs, must end it.
func TestInterruptOfBrewEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	brew := filepath.Join(t.TempDir(), "brew")
	procgrouptest.WriteProgram(t, brew, h, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = (&Fetcher{}).runCmd(context.Background(), brew, []string{"info"}, nil)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
