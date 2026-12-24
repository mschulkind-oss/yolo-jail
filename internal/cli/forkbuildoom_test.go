package cli

// forkbuildoom_test.go pins a build jail killed for running out of memory (YOLO-JAIL-85): a build
// line whose jail exits 137, or whose output says it was SIGKILLed, is refused naming the memory
// the Podman machine has and the one command that gives it more, while a build that fails without
// a kill keeps the refusal it always had.

import (
	"context"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// buildLineJailFailing stands in for a build jail whose build line ran and failed: its status file
// records line, the jail exits rc, and output, when set, is what the jail printed on its own stderr.
func buildLineJailFailing(t *testing.T, runs *int, rc, line int, output string) func(run.Options) int {
	t.Helper()
	return func(o run.Options) int {
		*runs++
		writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image-identity-abc\n")
		writeFile(t, filepath.Join(o.Workspace, capture.InstallerStatusLeaf), strconv.Itoa(line)+"\n")
		writeFile(t, filepath.Join(o.Workspace, capture.BuildStartedLeaf), "")
		if output != "" && o.JailStderr != nil {
			_, _ = io.WriteString(o.JailStderr, output+"\n")
		}
		return rc
	}
}

// failedBuildReason is the reason a launch's slot gives for a pack-tree build whose jail fails as
// buildLineJailFailing says, on a Podman launch.
func failedBuildReason(t *testing.T, rc, line int, output string) string {
	t.Helper()
	f, digest := packTreeBuildFixture(t, "exit 1")
	runs := 0
	withFakeCaptureJail(t, buildLineJailFailing(t, &runs, rc, line, output))
	prev := forkBuildChild
	forkBuildChild = func(_ context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams,
		color bool) (int, bool) {
		return forkBuildRunJail(staging, b, s, color), false
	}
	t.Cleanup(func() { forkBuildChild = prev })
	ws := floortest.ResolvedTemp(t)
	var stream syncBuffer
	req := run.ForkBuildRequest{Pins: []packload.ForkPin{{Fork: f, Commit: digest}}, Platform: "linux/amd64",
		Runtime: "podman", Workspace: ws, Interrupt: &run.ActInterrupt{}}
	forks, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req, MaxChecks: 1, MaxBuilds: 1}, &stream, false)
	if runs != 1 {
		t.Fatalf("%d build jail runs, want 1\n%s", runs, stream.String())
	}
	if forks["x"].Key != "" {
		t.Fatalf("a failed build answered a key: %+v\n%s", forks["x"], stream.String())
	}
	return forks["x"].Reason
}

// THE CALL SITE: a pack-tree build whose jail exits 137 (SIGKILL) is refused as out of memory, naming
// the Podman machine's memory and the command that raises it. Red if the build's failure stops
// classifying a kill as out of memory.
func TestABuildJailExitedWith137NamesOutOfMemory(t *testing.T) {
	reason := failedBuildReason(t, 137, 137, "")
	for _, want := range []string{"out of memory", "podman machine set --memory"} {
		if !strings.Contains(reason, want) {
			t.Errorf("the reason does not name %q:\n%s", want, reason)
		}
	}
}

// THE CALL SITE: a build line that exits 1 but whose jail printed SIGKILL, as a shell reports a
// killed process, is refused as out of memory too.
func TestABuildJailSigkilledMidBuildNamesOutOfMemory(t *testing.T) {
	reason := failedBuildReason(t, 1, 1, "make: *** signal: killed")
	for _, want := range []string{"out of memory", "podman machine set --memory"} {
		if !strings.Contains(reason, want) {
			t.Errorf("the reason does not name %q:\n%s", want, reason)
		}
	}
}

// A build that fails without a kill keeps its refusal, and never claims memory ran out.
func TestAFailedBuildWithoutAKillKeepsItsRefusal(t *testing.T) {
	reason := failedBuildReason(t, 1, 1, "error: undefined reference to main")
	if !strings.Contains(reason, "the build line ran and failed with exit status 1") {
		t.Errorf("the reason lost the build line's refusal:\n%s", reason)
	}
	for _, not := range []string{"out of memory", "OOM", "podman machine set"} {
		if strings.Contains(reason, not) {
			t.Errorf("a build that was not killed reads as out of memory (%q):\n%s", not, reason)
		}
	}
}
