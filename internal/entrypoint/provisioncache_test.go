package entrypoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/provision"
)

// TestProvisionRecordRoundTripsOnSuccess: a successful stage records its digests and tool dirs;
// a failed stage clears the record so nothing is proven from it.
func TestProvisionRecordRoundTripsOnSuccess(t *testing.T) {
	withJailMainDir(t)
	e := &Env{Home: t.TempDir()}
	s := provisionSkips{miseDigest: "d1", miseDirs: []string{"/x/node/20"}}
	recordProvisionCache(e, s, 0)
	rec := readProvisionCache()
	if rec.MiseDigest != "d1" || len(rec.MiseDirs) != 1 || rec.MiseDirs[0] != "/x/node/20" {
		t.Fatalf("record after success = %+v", rec)
	}
	recordProvisionCache(e, s, 1)
	if _, err := os.Stat(mainStatePath(provisionCacheFile)); !os.IsNotExist(err) {
		t.Fatalf("a failed stage left the record in place (stat err %v)", err)
	}
}

// TestRecordedToolDirMustStillExist: a recorded tool directory that has gone makes the mise
// answer unprovable, so the mise step runs.
func TestRecordedToolDirMustStillExist(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if recordedDirsExist([]string{gone}) {
		t.Fatal("a missing tool dir was treated as proven")
	}
	if !recordedDirsExist(nil) {
		t.Fatal("no recorded dirs should prove nothing missing")
	}
}

// TestApplySkipsReplacesOnlyProvenSteps: a proven step is replaced by its no-op form, an
// unproven one keeps its exact text, and the replacement is not the original step.
func TestApplySkipsReplacesOnlyProvenSteps(t *testing.T) {
	stage := "a; " + provision.StepMiseInstall + "; " + provision.StepRunBootstrap
	if got := applySkips(stage, provisionSkips{}); got != stage {
		t.Fatalf("no proof changed the stage")
	}
	got := applySkips(stage, provisionSkips{mise: true})
	if strings.Contains(got, provision.StepMiseInstall) || !strings.Contains(got, provision.StepRunBootstrap) {
		t.Fatalf("mise-only proof replaced the wrong step")
	}
}
