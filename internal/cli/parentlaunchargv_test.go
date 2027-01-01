package cli

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// What the launch proved reaches the child's own launch options through the real spawn and argv.
func TestForkBuildChildReceivesTheParentLaunch(t *testing.T) {
	_, argvs := childArgvOf(t)
	want := &run.ParentLaunch{Storage: "/store", Runtime: "podman", PodmanInfo: `{"host":{}}`,
		Image: &run.ParentImage{Inputs: "in", Ref: "ref", StorePath: "/nix/store/x"}}
	b := forkBuild{Fork: packload.Fork{Pack: "forkpack", Base: "basepack", Bin: "tool", Build: "make"},
		parentLaunch: func(context.Context) *run.ParentLaunch { return want }}
	forkBuildChild(context.Background(), time.Minute, t.TempDir(), b, captureStreams{out: io.Discard, errw: io.Discard}, false)
	if len(*argvs) != 1 {
		t.Fatalf("children started = %d, want 1", len(*argvs))
	}
	var seen run.Options
	withFakeCaptureJail(t, func(o run.Options) int { seen = o; return 1 })
	runForkBuildJail((*argvs)[0][2:], io.Discard, io.Discard)
	if !seen.Sealed || !reflect.DeepEqual(seen.ParentLaunch, want) {
		t.Fatalf("child's ParentLaunch = %+v (sealed %v), want %+v", seen.ParentLaunch, seen.Sealed, want)
	}

	plain := forkBuildChildArgv("/staging", forkBuild{Fork: b.Fork}, false, "")
	big := forkBuildChildArgv("/staging", forkBuild{Fork: b.Fork,
		parentProof: &run.ParentLaunch{PodmanInfo: strings.Repeat("x", forkBuildParentLaunchMax)}}, false, "")
	if !slices.Equal(plain, big) {
		t.Errorf("a proof too long for one argument was sent")
	}
}

// A launch interrupted while its build waits for the image starts no child.
func TestForkBuildInterruptedBeforeItsImageStartsNoChild(t *testing.T) {
	_, argvs := childArgvOf(t)
	ctx, cancel := context.WithCancel(context.Background())
	b := forkBuild{Fork: packload.Fork{Bin: "tool", Build: "make"},
		parentLaunch: func(ctx context.Context) *run.ParentLaunch { cancel(); <-ctx.Done(); return nil }}
	code, _ := forkBuildChild(ctx, time.Minute, t.TempDir(), b, captureStreams{out: io.Discard, errw: io.Discard}, false)
	if code != 130 || len(*argvs) != 0 {
		t.Fatalf("code = %d with %d children, want 130 and none", code, len(*argvs))
	}
}

func TestForkBuildChildRefusesAParentLaunchThatIsNotJSON(t *testing.T) {
	var errw bytes.Buffer
	code := runForkBuildJail([]string{"--workspace=/nope", "--bin=tool", "--build-id=x", "--parent-launch={", "--", "make"}, io.Discard, &errw)
	if code != 2 || !strings.Contains(errw.String(), forkBuildParentLaunchFlag) {
		t.Fatalf("exit = %d, stderr %q; want 2 naming %s", code, errw.String(), forkBuildParentLaunchFlag)
	}
}

// The request's proof reaches the child of every build it makes: a plain fork's, a patched fork's, a
// patched extension's and a batch's.
func TestBuildsCarryTheRequestsParentLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	proof := &run.ParentLaunch{Runtime: "podman"}
	ask := func(context.Context) *run.ParentLaunch { return proof }
	check := func(t *testing.T, argvs [][]string, want int) {
		t.Helper()
		if len(argvs) != want {
			t.Fatalf("children started = %d, want %d", len(argvs), want)
		}
		for _, argv := range argvs {
			if !slices.Contains(argv, forkBuildParentLaunchFlag+`={"runtime":"podman"}`) {
				t.Errorf("child argv %q lacks the launch's proof", argv)
			}
		}
	}
	slotOf := func(t *testing.T, pin packload.ForkPin) [][]string {
		_, argvs := childArgvOf(t)
		runBuildSlot(run.BuildSlotRequest{Forks: &run.ForkBuildRequest{Pins: []packload.ForkPin{pin},
			Platform: patchedTestPlatform, Runtime: "podman", Workspace: t.TempDir(), Interrupt: &run.ActInterrupt{},
			Hand: func(string, run.HandedFork) error { return nil }, ParentLaunch: ask}}, io.Discard, false)
		return *argvs
	}
	t.Run("batch", func(t *testing.T) {
		fx := newBatchPackFixture(t)
		for i := range fx.members {
			fx.members[i].Build.parentLaunch = ask
			fx.members[i].Build.parentImagePackages = []any{"fzf"}
		}
		var calls, batches atomic.Int32
		jail := fx.successfulJail(map[string]string{"alpha": "a", "tool": "t"}, &calls)
		buildGoBatch(fx.members, fx.mode(func(staging string, b forkBuild, streams captureStreams) int {
			if b.batchID != "" && b.parentLaunch != nil && len(b.parentImagePackages) == 1 {
				batches.Add(1)
			}
			return jail(staging, b, streams)
		}), fx.store, richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
		if batches.Load() != 1 {
			t.Errorf("batch builds carrying the launch's proof = %d, want 1", batches.Load())
		}
	})
	t.Run("plain fork", func(t *testing.T) {
		f := forkBuildHome(t)
		check(t, slotOf(t, packload.ForkPin{Fork: f, Commit: forkTestCommit}), 1)
	})
	t.Run("patched fork", func(t *testing.T) {
		fx := newPatchedAdvanceFixture(t, "")
		check(t, slotOf(t, packload.ForkPin{Fork: fx.fork(t)}), 1)
	})
	t.Run("patched extension", func(t *testing.T) {
		fx := newSharedPatchTrees(t)
		_, argvs := childArgvOf(t)
		runBuildSlot(run.BuildSlotRequest{Trees: &run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform,
			Runtime: "podman", Workspace: t.TempDir(), Build: true, CopyRoot: filepath.Join(t.TempDir(), "trees.patched"),
			Interrupt: &run.ActInterrupt{}, ParentLaunch: ask}}, io.Discard, false)
		check(t, *argvs, len(fx.trees))
	})
}
