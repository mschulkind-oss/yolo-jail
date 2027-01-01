package darwinpkg

import (
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestSkippedNamesTimeoutEndsTheGrandchild: a timed-out skip-list eval ends the group it leads, so
// the nix grandchild it forked ends with it.
func TestSkippedNamesTimeoutEndsTheGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	standInNix(t, "sleep 600 3>'"+h.Path+"' & wait", "exit 0")
	fired := make(chan time.Time)
	old := skipEvalAfter
	skipEvalAfter = func(time.Duration) <-chan time.Time { return fired }
	t.Cleanup(func() { skipEvalAfter = old })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, timedOut := skippedNames(t.TempDir(), nil, "aarch64-darwin")
		if !timedOut {
			t.Errorf("skippedNames did not report the timeout")
		}
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		close(fired)
	}, done)
}
