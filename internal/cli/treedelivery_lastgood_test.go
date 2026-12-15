package cli

import (
	"bytes"
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func stubAtLaunchTiming(t *testing.T) {
	t.Helper()
	prevTree, prevFork := treeUpdateTiming, forkUpdateTiming
	treeUpdateTiming = func(packload.Fork) updateTiming { return timingAtLaunch }
	forkUpdateTiming = func(packload.Fork) updateTiming { return timingAtLaunch }
	t.Cleanup(func() {
		treeUpdateTiming = prevTree
		forkUpdateTiming = prevFork
	})
}

// TestDefaultLaunchWithLastGoodExtensionBuildDoesNotBlockOnRebuild verifies that when a valid
// last-good cached build exists for a patched/unmodified extension and upstream has moved, a default
// launch (with agent_updates unset) delivers the last-good build immediately without blocking on a
// foreground rebuild, discloses the background update, and schedules background preparation.
func TestDefaultLaunchWithLastGoodExtensionBuildDoesNotBlockOnRebuild(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	first, out := pf.launch(t, "podman", &run.ActInterrupt{})
	if first[poolKeyA].Dir == "" || first[poolKeyB].Dir == "" {
		t.Fatalf("first launch did not deliver both extensions: %+v\n%s", first, out)
	}

	pf.commit(t, "", map[int]string{5: "five"})
	pf.setNow(pf.now.Add(2 * time.Hour))

	var foregroundBuilds atomic.Int32
	pf.child = func(_ context.Context, _ forkBuild) int {
		foregroundBuilds.Add(1)
		return 0
	}
	stubPreparationWorkerStart(t)

	got, out := pf.launch(t, "podman", &run.ActInterrupt{})
	if n := foregroundBuilds.Load(); n != 0 {
		t.Fatalf("default launch blocked on %d foreground extension rebuild(s) when last-good existed:\n%s", n, out)
	}
	if got[poolKeyA].Entry != first[poolKeyA].Entry || got[poolKeyB].Entry != first[poolKeyB].Entry {
		t.Fatalf("launch did not deliver last-good builds: got=%+v want=%+v\n%s", got, first, out)
	}
	if !strings.Contains(out, "next-launch update is recorded") {
		t.Errorf("launch did not disclose background preparation:\n%s", out)
	}
	subs, err := preparationSubscriptions()
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 2 || !subs[0].Active || !subs[1].Active {
		t.Errorf("expected both extensions active in preparation subscriptions, got %+v", subs)
	}
}

// TestDefaultLaunchWithLastGoodPatchedForkBuildDoesNotBlockOnRebuild verifies that when a valid
// last-good cached build exists for a patched fork and upstream has moved, a default launch (with
// agent_updates unset) delivers the last-good build immediately without blocking on a foreground
// rebuild, discloses the background update, and schedules background preparation.
func TestDefaultLaunchWithLastGoodPatchedForkBuildDoesNotBlockOnRebuild(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	req := forkRequest(t, fx, "podman")
	var firstOut bytes.Buffer
	first, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req, MaxBuilds: 1}, &firstOut, false)
	if first["tool"].Key == "" {
		t.Fatalf("first launch did not deliver fork build: %+v\n%s", first, firstOut.String())
	}

	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen"})
	fx.later(2 * time.Hour)
	buildsBefore := len(fx.builds)
	stubPreparationWorkerStart(t)

	var out bytes.Buffer
	got, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req, MaxBuilds: 1}, &out, false)
	if len(fx.builds) != buildsBefore {
		t.Fatalf("default launch blocked on foreground fork rebuild (builds %d -> %d) when last-good existed:\n%s",
			buildsBefore, len(fx.builds), out.String())
	}
	if got["tool"].Key != first["tool"].Key {
		t.Fatalf("launch did not deliver last-good fork build: got=%+v want=%+v\n%s",
			got["tool"], first["tool"], out.String())
	}
	if !strings.Contains(out.String(), "next-launch update is recorded") {
		t.Errorf("launch did not disclose background preparation:\n%s", out.String())
	}
	subs, err := preparationSubscriptions()
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || !subs[0].Active || subs[0].Key != "forkpack/tool" {
		t.Errorf("expected patched fork active in preparation subscriptions, got %+v", subs)
	}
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
