package run

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// TestAJailExitReleasesItsArtifactPins pins a digest as a jail, runs the exit release the teardown
// chain runs, and checks the store no longer holds that jail's pin.
func TestAJailExitReleasesItsArtifactPins(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := paths.SharedArtifactsDir()
	if strings.TrimSpace(root) == "" {
		t.Fatal("SharedArtifactsDir is empty under a set HOME")
	}
	digest := strings.Repeat("a", 64)
	st := sharedartifacts.NewStore(sharedartifacts.TierConfig{DefaultRoot: root})
	if err := st.Pin("yolo-jail-x", digest); err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if err := releaseSharedArtifactPins("yolo-jail-x"); err != nil {
		t.Fatalf("releaseSharedArtifactPins: %v", err)
	}
	pinned, err := st.PinnedDigests()
	if err != nil {
		t.Fatalf("PinnedDigests: %v", err)
	}
	if jails := pinned[digest]; len(jails) != 0 {
		t.Fatalf("pin survived the jail's exit: %v", jails)
	}
}

// TestNoArtifactsPlansNoMount is the other half: a launch that configures no artifacts plans no
// mount, tier roots, or endpoint, and so offers the macOS session no read path.
func TestNoArtifactsPlansNoMount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if p := planSharedArtifacts(nil, ""); p.Active || p.EndpointFile != "" || len(SharedArtifactReadPaths(nil)) != 0 {
		t.Fatalf("plan for no artifacts = %+v", p)
	}
}
