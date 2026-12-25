package paths

import (
	"path/filepath"
	"testing"
)

// TestLiveFilesDirLayout pins the per-launch companion-files anchor layout (OQ-LPU1): the root is
// AGENTS_DIR/<cname>/live-files and each launch owns AGENTS_DIR/<cname>/live-files/<launchID>.
func TestLiveFilesDirLayout(t *testing.T) {
	t.Setenv("YOLO_AGENTS_DIR", "")
	const cname, launchID = "yolo-live-files", "L-20261225T000000Z-abc123"
	root := LiveFilesRoot(cname)
	if want := filepath.Join(AgentsDir(), cname, "live-files"); root != want {
		t.Errorf("LiveFilesRoot = %q, want %q", root, want)
	}
	if got, want := LiveFilesDir(cname, launchID), filepath.Join(root, launchID); got != want {
		t.Errorf("LiveFilesDir = %q, want %q", got, want)
	}
}
