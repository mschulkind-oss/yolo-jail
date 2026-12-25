package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestLiveFilesSidecarTeardown pins OQ-LPU1 c4: the <tree>.live-files sidecar records the launch
// ID, and both teardown paths (discardPackTree for a tree no container holds, discardGoneTrees for
// a container the runtime says is gone) remove the per-launch live-files dir and the sidecar.
func TestLiveFilesSidecarTeardown(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)

	const launchID = "L-20261225T000000Z-livefl"

	t.Run("discardPackTree", func(t *testing.T) {
		const cname = "yolo-live-files-discard"
		liveDir := paths.LiveFilesDir(cname, launchID)
		if err := os.MkdirAll(liveDir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(liveDir) })
		tree, err := newPackTree(cname)
		if err != nil {
			t.Fatal(err)
		}
		writeLiveFilesSidecar(t, tree, launchID)
		if got := readPackTreeLiveFiles(tree); got != launchID {
			t.Fatalf("sidecar read %q, want %q", got, launchID)
		}
		discardPackTree(cname, tree)
		if _, err := os.Stat(liveDir); !os.IsNotExist(err) {
			t.Errorf("discardPackTree left live-files dir %s: err=%v", liveDir, err)
		}
		if _, err := os.Stat(packTreeLiveFilesPath(tree)); !os.IsNotExist(err) {
			t.Errorf("discardPackTree left live-files sidecar %s: err=%v", packTreeLiveFilesPath(tree), err)
		}
	})

	t.Run("discardGoneTrees", func(t *testing.T) {
		const cname = "yolo-live-files-gone"
		liveDir := paths.LiveFilesDir(cname, launchID)
		if err := os.MkdirAll(liveDir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(liveDir) })
		tree, err := newPackTree(cname)
		if err != nil {
			t.Fatal(err)
		}
		writeLiveFilesSidecar(t, tree, launchID)
		o := goldenOptions("/ws", home)
		// The detached remover is not under test here: stub its start so no child outlives the test.
		o.StartDetached = func([]string, *os.File) error { return nil }
		o.discardGoneTrees(cname, "", tree)
		if _, err := os.Lstat(liveDir); !os.IsNotExist(err) {
			t.Errorf("discardGoneTrees left live-files dir %s in place: err=%v", liveDir, err)
		}
		if _, err := os.Lstat(packTreeLiveFilesPath(tree)); !os.IsNotExist(err) {
			t.Errorf("discardGoneTrees left live-files sidecar %s: err=%v", packTreeLiveFilesPath(tree), err)
		}
	})
}

// TestLiveFilesSidecarRefusesNonLocalLaunchID pins the path guard: a launch ID that is not a
// single local path element never names a directory to remove.
func TestLiveFilesSidecarRefusesNonLocalLaunchID(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	const cname = "yolo-live-files-guard"
	tree, err := newPackTree(cname)
	if err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(paths.AgentsDir(), cname, "live-files", "victim")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	writeLiveFilesSidecar(t, tree, "../../live-files/victim")
	discardPackTree(cname, tree)
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("a non-local launch ID removed %s: %v", victim, err)
	}
}

// writeLiveFilesSidecar writes tree's <tree>.live-files sidecar naming launchID, the record
// the podman boot anchor writes beside <tree>.live-programs.
func writeLiveFilesSidecar(t *testing.T, tree, launchID string) {
	t.Helper()
	if err := os.WriteFile(packTreeLiveFilesPath(tree), []byte(launchID+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
