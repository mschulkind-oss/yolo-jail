package macosuser

import (
	"strings"
	"testing"
)

// TestLiveAnchorsAreOutsideTheAgentsWritableSet pins the Seatbelt write-deny for the live anchors
// (LPU-D4): the profile denies writes everywhere and re-allows only the profile writable roots,
// the workspace and the sandbox home. A live-programs or live-files dir under the host staging
// root is none of these, so a write through a routed link stays denied. The rule is by
// construction; a Darwin run measures it (docs/reference/program-delivery/live-pack-program-upgrade.md).
func TestLiveAnchorsAreOutsideTheAgentsWritableSet(t *testing.T) {
	for _, dir := range []string{
		StagedLiveProgramsDir("yolo-proj-1234", "L-test", ""),
		StagedLiveFilesDir("yolo-proj-1234", "L-test", ""),
	} {
		for _, w := range profileWritableRoots {
			if dir == w || strings.HasPrefix(dir, w+"/") {
				t.Fatalf("live anchor %s is under the writable root %s", dir, w)
			}
		}
	}
}
