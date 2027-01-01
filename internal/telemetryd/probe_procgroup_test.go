package telemetryd

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfDeepProbeEndsItsGrandchild: defaultProbeRunner runs yeet with procgroup.Command under a
// context an interrupt ends. A real SIGINT, sent once the grandchild runs, must end it.
func TestInterruptOfDeepProbeEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	yeet := filepath.Join(dir, "yeet")
	procgrouptest.WriteProgram(t, yeet, h, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = defaultProbeRunner(yeet)(context.Background(), "probe.js", ProbeRequest{})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
