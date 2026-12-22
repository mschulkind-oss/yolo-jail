package cli

import (
	"bytes"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func stubAtLaunchTiming(t *testing.T) {
	t.Helper()
	prevTree, prevFork := treeUpdatesAllowed, forkUpdatesAllowed
	treeUpdatesAllowed = func(packload.Fork) bool { return true }
	forkUpdatesAllowed = func(packload.Fork) bool { return true }
	t.Cleanup(func() {
		treeUpdatesAllowed = prevTree
		forkUpdatesAllowed = prevFork
	})
}

// TestDefaultLaunchWithNoLastGoodBuildBuildsInFrontAndFailsCleanly verifies that when no
// last-good build exists yet, a default launch builds in front and reports failures cleanly
// without delivering an unbuilt or unverified artifact.
func TestDefaultLaunchWithNoLastGoodBuildBuildsInFrontAndFailsCleanly(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	fx.rc = 2
	req := forkRequest(t, fx, "podman")
	var out bytes.Buffer
	got, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req, MaxBuilds: 1}, &out, false)
	if got["tool"].Key != "" {
		t.Fatalf("failed cold build delivered a key: %+v\n%s", got["tool"], out.String())
	}
	if got["tool"].Reason == "" && got["tool"].PatchFailure == nil {
		t.Fatalf("failed cold build did not report failure reason: %+v\n%s", got["tool"], out.String())
	}
}
