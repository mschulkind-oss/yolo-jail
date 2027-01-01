package entrypoint

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestMiseUninstallTimeoutEndsTheGrandchild: a timed-out mise uninstall ends the group it leads, so
// the grandchild it forked ends with it rather than outliving the timeout.
func TestMiseUninstallTimeoutEndsTheGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	origPath := os.Getenv("PATH")
	dir := fakeBin(t, "mise", "sleep 600 3>'"+h.Path+"' & wait")
	// fakeBin sets PATH to its own directory alone: keep sleep reachable for the grandchild.
	t.Setenv("PATH", dir+string(os.PathListSeparator)+origPath)
	e, _, _ := loudEnv(t)
	if err := os.MkdirAll(filepath.Join(e.MiseData, "installs", "retired-tool", "1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := miseUninstallToolTimeout
	miseUninstallToolTimeout = time.Second
	t.Cleanup(func() { miseUninstallToolTimeout = old })
	done := make(chan struct{})
	go func() {
		defer close(done)
		miseUninstallTools(e, []string{"retired-tool"})
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() {}, done)
}
