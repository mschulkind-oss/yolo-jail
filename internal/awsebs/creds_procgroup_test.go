package awsebs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestCancelledAWSEndsItsGrandchild: runAWS runs aws with procgroup.Command. Cancelling its context
// must end the grandchild that aws started.
func TestCancelledAWSEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	procgrouptest.WriteProgram(t, filepath.Join(dir, "aws"), h, "")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runAWS(ctx, nil, "configure", "export-credentials", "--format", "process")
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, cancel, done)
}
