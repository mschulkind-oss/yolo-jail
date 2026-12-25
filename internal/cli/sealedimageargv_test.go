package cli

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// A sealed build's child is told the parent launch's packages, as JSON, so an explicitly empty
// list (the parent has none) is distinguishable from a build that was never told (nil).
func TestSealedBuildChildArgvCarriesTheParentsImagePackages(t *testing.T) {
	f := packload.Fork{Pack: "forkpack", Base: "basepack", Bin: "tool", Build: "make"}

	populated := forkBuildChildArgv("/staging", forkBuild{Fork: f, parentImagePackages: []any{"fzf", "just"}}, false, "")
	if !slices.Contains(populated, `--parent-image-packages=["fzf","just"]`) {
		t.Fatalf("argv = %v, want the parent's packages as JSON", populated)
	}

	empty := forkBuildChildArgv("/staging", forkBuild{Fork: f, parentImagePackages: []any{}}, false, "")
	if !slices.Contains(empty, "--parent-image-packages=[]") {
		t.Fatalf("argv = %v, want an explicitly empty list", empty)
	}

	unset := forkBuildChildArgv("/staging", forkBuild{Fork: f}, false, "")
	for _, a := range unset {
		if len(a) >= len("--parent-image-packages") && a[:len("--parent-image-packages")] == "--parent-image-packages" {
			t.Fatalf("argv = %v, want no parent packages flag when none were carried", unset)
		}
	}
}

// The child refuses a packages flag that is not JSON, naming the flag, before it starts a jail.
func TestSealedBuildChildRefusesAPackagesFlagThatIsNotJSON(t *testing.T) {
	var errw bytes.Buffer
	if code := runForkBuildJail([]string{"--workspace=/nope", "--bin=tool", "--build-id=x", "--parent-image-packages=[fzf", "--", "make"}, io.Discard, &errw); code != 2 {
		t.Fatalf("exit = %d, want 2 for a packages flag that is not JSON", code)
	}
	if !strings.Contains(errw.String(), forkBuildParentImagePackagesFlag) {
		t.Fatalf("stderr = %q, want it to name %s", errw.String(), forkBuildParentImagePackagesFlag)
	}
}
