package tapprograms

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestCancelledBrewEndsItsGrandchild: Fetcher.runCmd runs brew with procgroup.Command. Cancelling its
// context must end the grandchild that brew started.
func TestCancelledBrewEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	brew := filepath.Join(dir, "brew")
	procgrouptest.WriteProgram(t, brew, h, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = (&Fetcher{}).runCmd(ctx, brew, []string{"info"}, nil)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, cancel, done)
}
