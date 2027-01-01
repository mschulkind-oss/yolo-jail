package modelmenu

import (
	"os"
	"os/signal"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfRunCatalogEndsItsGrandchild: runCatalog installs its own interrupt handler and runs the
// catalog program under it. A real SIGINT, sent once the grandchild runs, must end it. Ignoring SIGINT in
// the test makes a removed handler fail by timeout rather than by killing the test binary.
func TestInterruptOfRunCatalogEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	signal.Ignore(os.Interrupt)
	t.Cleanup(func() { signal.Reset(os.Interrupt) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runCatalog([]string{"/bin/sh", "-c", procgrouptest.Script, "sh", h.Path}, nil, nil)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}
