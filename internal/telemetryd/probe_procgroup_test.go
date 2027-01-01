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

// TestTheContextEndOfDeepProbeEndsItsGrandchild: the probe's own context ends yeet and its grandchild
// with no signal sent. The test cancels the caller's context once the grandchild runs, which is the
// end a probe's deadline gives it.
func TestTheContextEndOfDeepProbeEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	yeet := filepath.Join(dir, "yeet")
	procgrouptest.WriteProgram(t, yeet, h, "")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = defaultProbeRunner(yeet)(ctx, "probe.js", ProbeRequest{})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, cancel, done)
}
