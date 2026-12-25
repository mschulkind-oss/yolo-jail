package prune

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPruneKeepsActiveLiveTreeSidecars pins OQ-LPU1 c4: the .live-programs and .live-files
// sidecars of the active .live tree keep their teardown association, while a stale tree's
// sidecars are swept with it.
func TestPruneKeepsActiveLiveTreeSidecars(t *testing.T) {
	agents := t.TempDir()
	now := time.Now()
	old := 3 * time.Hour
	c := filepath.Join(agents, "jail-a")
	pt := filepath.Join(c, "pack-trees")
	staged(t, filepath.Join(pt, "20260101-live"), old, now)
	stagedFile(t, filepath.Join(pt, ".live"), old, now)
	must(t, os.WriteFile(filepath.Join(pt, ".live"), []byte("20260101-live\n"), 0o644))
	liveSide := []string{
		filepath.Join(pt, "20260101-live.live-programs"),
		filepath.Join(pt, "20260101-live.live-files"),
	}
	for _, p := range liveSide {
		stagedFile(t, p, old, now)
	}
	staleSide := filepath.Join(pt, "20250101-stale.live-files")
	stagedFile(t, staleSide, old, now)
	known := map[string]struct{}{"jail-a": {}}

	_, n, names := PruneStaleAgentSubdirsGuarded(agents, known, map[string]bool{}, true, true, true, time.Hour, true, now, nil)
	if n != 1 {
		t.Fatalf("apply removed %d %v; want only the stale sidecar", n, names)
	}
	if exists(staleSide) {
		t.Errorf("stale .live-files sidecar survived")
	}
	for _, p := range liveSide {
		if !exists(p) {
			t.Errorf("active tree sidecar %s was removed", p)
		}
	}
}
