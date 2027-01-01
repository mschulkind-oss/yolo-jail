package ghbroker

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfGHCaptureEndsItsGrandchild: capture runs gh with procgroup.Command under a context
// an interrupt ends. A real SIGINT, sent once the grandchild runs, must end it.
func TestInterruptOfGHCaptureEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cwd"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := procgrouptest.NewHolder(t)
	gh := filepath.Join(dir, "gh")
	procgrouptest.WriteProgram(t, gh, h, "")
	r := &Runner{GhPath: gh, runDir: dir, env: os.Environ()}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = r.capture([]string{"--version"})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
