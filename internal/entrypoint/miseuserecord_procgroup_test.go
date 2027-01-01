package entrypoint

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfMiseUseLsEndsItsGrandchild: the recorder's mise runs with procgroup.Command under a
// context that an interrupt ends. A real SIGINT, sent once the grandchild runs, must end it.
func TestInterruptOfMiseUseLsEndsItsGrandchild(t *testing.T) {
	e := NewEnv(map[string]string{"HOME": t.TempDir(), "MISE_DATA_DIR": t.TempDir(), "YOLO_WORKSPACE": t.TempDir()})
	if err := os.MkdirAll(e.LocalBin(), 0o755); err != nil {
		t.Fatal(err)
	}
	h := procgrouptest.NewHolder(t)
	procgrouptest.WriteProgram(t, filepath.Join(e.LocalBin(), "mise"), h, "")
	r := newMiseUseRecorder(e)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r.mise("ls", "--prunable", "--json")
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
