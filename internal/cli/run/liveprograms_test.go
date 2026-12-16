package run

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestLiveProgramsSkeletonMountAndDiscard(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)

	const cname = "yolo-live-programs"
	const launchID = "L-20261216T000000Z-abc123"

	liveDir := paths.LiveProgramsDir(cname, launchID)
	if err := os.MkdirAll(liveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(liveDir) })

	o := goldenOptions("/ws", home)
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.homeSkeleton = buildSkeletonForTest(t, cname, in.packs, in.cfg, nil)
	in.liveProgramsDir = liveDir

	if info, err := os.Lstat(filepath.Join(in.homeSkeleton, ".yolo", "bin", "live")); err != nil || !info.IsDir() {
		t.Fatalf("buildHomeSkeleton did not create .yolo/bin/live directory: %v", err)
	}

	argv := o.assembleRunCmd(in)
	wantMount := liveDir + ":/home/agent/.yolo/bin/live:ro"
	if !slices.Contains(argv, wantMount) {
		t.Errorf("podmanBaseMounts did not emit %q in argv: %v", wantMount, argv)
	}

	tree, err := newPackTree(cname)
	if err != nil {
		t.Fatal(err)
	}
	writePackTreeLivePrograms(tree, launchID)
	discardPackTree(cname, tree)

	if _, err := os.Stat(liveDir); !os.IsNotExist(err) {
		t.Errorf("discardPackTree did not remove live-programs dir %s: err=%v", liveDir, err)
	}
	if _, err := os.Stat(packTreeLiveProgramsPath(tree)); !os.IsNotExist(err) {
		t.Errorf("discardPackTree did not remove live-programs sidecar %s: err=%v", packTreeLiveProgramsPath(tree), err)
	}
}

func TestLoopbackDoorwayPackUpgradeEndpointEnv(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)

	const cname = "yolo-live-doorway"
	const launchID = "L-20261216T000001Z-def456"
	liveDir := paths.LiveProgramsDir(cname, launchID)
	if err := os.MkdirAll(liveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(liveDir) })

	o := goldenOptions("/ws", home)
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.homeSkeleton = buildSkeletonForTest(t, cname, in.packs, in.cfg, nil)
	in.liveProgramsDir = liveDir

	wantEnv := paths.PackUpgradeEndpointEnv + "=" + hostServiceEndpointPath("pack-upgrade")
	argv := o.assembleRunCmd(in)
	if !slices.Contains(argv, wantEnv) {
		t.Errorf("podman assembleRunCmd did not emit %q", wantEnv)
	}

	// Sealed builds must withhold the pack-upgrade doorway endpoint.
	in.sealed = true
	sealedArgv := o.assembleRunCmd(in)
	if slices.Contains(sealedArgv, wantEnv) {
		t.Errorf("sealed assembleRunCmd must not emit %q", wantEnv)
	}
}
