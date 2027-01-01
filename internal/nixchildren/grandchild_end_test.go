package nixchildren

import (
	"os/exec"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestAStopEndsTheNixsGrandchild: a tracked nix leads its own group, so a stop's interrupt reaches the
// children it forked, which end with it. The grandchild runs in the foreground: a background job of a
// non-interactive shell ignores SIGINT, so it would outlive the interrupt.
func TestAStopEndsTheNixsGrandchild(t *testing.T) {
	s := Isolate(t)
	h := procgrouptest.NewHolder(t)
	cmd := exec.Command("sh", "-c", "sleep 600 3>'"+h.Path+"'")
	release, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
		release()
	}()
	// A long grace: only the interrupt reaching the group can end the grandchild in time, since a
	// kill after the grace would end it too late for AwaitGrandchildEnd.
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		go s.stop(time.Minute, nil)
	}, done)
}
