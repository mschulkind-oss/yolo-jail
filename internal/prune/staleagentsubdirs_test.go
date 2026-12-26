package prune

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func staged(t *testing.T, p string, age time.Duration, now time.Time) string {
	t.Helper()
	must(t, os.MkdirAll(p, 0o700))
	must(t, os.WriteFile(filepath.Join(p, "f"), []byte("x"), 0o600))
	stamp := now.Add(-age)
	must(t, os.Chtimes(p, stamp, stamp))
	return p
}

func stagedFile(t *testing.T, p string, age time.Duration, now time.Time) {
	t.Helper()
	must(t, os.WriteFile(p, []byte("{}"), 0o600))
	stamp := now.Add(-age)
	must(t, os.Chtimes(p, stamp, stamp))
}

// TestPruneStaleAgentSubdirsKeepsLiveMountedAndRecentAndSweepsTheRest pins BGC-D3 inside one active
// <cname>/: .live and its tree (and sidecars), a mounted tree or skeleton, and anything inside the
// grace floor stay; stale unmounted trees, skeletons and discard batches go.
func TestPruneStaleAgentSubdirsKeepsLiveMountedAndRecentAndSweepsTheRest(t *testing.T) {
	agents := t.TempDir()
	now := time.Now()
	old := 3 * time.Hour
	c := filepath.Join(agents, "jail-a")
	pt := filepath.Join(c, "pack-trees")
	liveTree := staged(t, filepath.Join(pt, "20260101-live"), old, now)
	stagedFile(t, filepath.Join(pt, "20260101-live.forks.json"), old, now)
	stagedFile(t, filepath.Join(pt, ".live"), old, now)
	must(t, os.WriteFile(filepath.Join(pt, ".live"), []byte("20260101-live\n"), 0o644))
	stagedFile(t, filepath.Join(pt, ".live-launch"), old, now)
	mounted := staged(t, filepath.Join(pt, "20260101-mounted"), old, now)
	recent := staged(t, filepath.Join(pt, "20260101-recent"), time.Minute, now)
	stale := staged(t, filepath.Join(pt, "20250101-stale"), old, now)
	staleSide := filepath.Join(pt, "20250101-stale.digests.json")
	stagedFile(t, staleSide, old, now)
	home := filepath.Join(c, "home")
	mountedHome := staged(t, filepath.Join(home, "skel-mounted"), old, now)
	staleHome := staged(t, filepath.Join(home, "skel-stale"), old, now)
	recentHome := staged(t, filepath.Join(home, "skel-recent"), time.Minute, now)
	disc := filepath.Join(c, ".discard")
	staleDisc := staged(t, filepath.Join(disc, "batch-old"), old, now)
	recentDisc := staged(t, filepath.Join(disc, "batch-new"), time.Minute, now)
	known := map[string]struct{}{"jail-a": {}}
	mounts := map[string]bool{
		filepath.Join(mounted, "sub"): true, // inside the tree: still the tree's
		mountedHome:                   true,
	}

	_, n, names := PruneStaleAgentSubdirsGuarded(agents, known, mounts, true, true, true, time.Hour, false, now, nil)
	if n != 4 {
		t.Fatalf("dry run lists %d %v; want the stale tree, its sidecar, the stale skeleton and the stale batch", n, names)
	}
	if !exists(stale) {
		t.Fatal("the dry run removed something")
	}
	_, n, _ = PruneStaleAgentSubdirsGuarded(agents, known, mounts, true, true, true, time.Hour, true, now, nil)
	if n != 4 {
		t.Fatalf("apply removed %d; want 4", n)
	}
	for _, gone := range []string{stale, staleSide, staleHome, staleDisc} {
		if exists(gone) {
			t.Errorf("%s survived", gone)
		}
	}
	for _, kept := range []string{liveTree, filepath.Join(pt, "20260101-live.forks.json"), filepath.Join(pt, ".live"),
		filepath.Join(pt, ".live-launch"), mounted, recent, mountedHome, recentHome, recentDisc} {
		if !exists(kept) {
			t.Errorf("%s was removed", kept)
		}
	}
}

// TestPruneStaleAgentSubdirsFailsClosedWhenLivenessIsUnknown pins P1: any unknown input removes
// nothing, and a .live that cannot be read protects that <cname>'s pack trees.
func TestPruneStaleAgentSubdirsFailsClosedWhenLivenessIsUnknown(t *testing.T) {
	agents := t.TempDir()
	now := time.Now()
	stale := staged(t, filepath.Join(agents, "jail-a", "pack-trees", "20250101-stale"), 3*time.Hour, now)
	known := map[string]struct{}{"jail-a": {}}
	for name, flags := range map[string][3]bool{
		"runtime unknown": {false, true, true}, "sessions unknown": {true, false, true}, "mounts unknown": {true, true, false},
	} {
		if _, n, _ := PruneStaleAgentSubdirsGuarded(agents, known, nil, flags[0], flags[1], flags[2],
			time.Hour, true, now, nil); n != 0 || !exists(stale) {
			t.Errorf("%s: removed %d, stale exists=%v; want a decline", name, n, exists(stale))
		}
	}
	// A directory where .live belongs makes it unreadable (not absent).
	must(t, os.Mkdir(filepath.Join(agents, "jail-a", "pack-trees", ".live"), 0o700))
	if _, n, _ := PruneStaleAgentSubdirsGuarded(agents, known, nil, true, true, true, time.Hour, true, now, nil); n != 0 || !exists(stale) {
		t.Errorf("unreadable .live: removed %d, stale exists=%v", n, exists(stale))
	}
}

// TestPruneStaleAgentSubdirsLeavesAnInactiveCnameToTheOrphanSweep pins that the sweep only enters
// a <cname>/ that is live, tracked or a session's.
func TestPruneStaleAgentSubdirsLeavesAnInactiveCnameToTheOrphanSweep(t *testing.T) {
	agents := t.TempDir()
	now := time.Now()
	stale := staged(t, filepath.Join(agents, "gone", "home", "skel"), 3*time.Hour, now)
	if _, n, _ := PruneStaleAgentSubdirsGuarded(agents, map[string]struct{}{}, nil, true, true, true, time.Hour, true, now, nil); n != 0 || !exists(stale) {
		t.Fatalf("removed %d inside an inactive <cname>", n)
	}
}

// TestYoloPruneSweepsStaleStagingInsideActiveAgentDirs pins the `yolo prune` call site: delete the
// PruneStaleAgentSubdirsGuarded call in Run and this fails.
func TestYoloPruneSweepsStaleStagingInsideActiveAgentDirs(t *testing.T) {
	o, gs := baseOpts(t)
	now := o.Now()
	c := filepath.Join(gs, "agents", "jail-a")
	stale := staged(t, filepath.Join(c, "home", "skel-stale"), 3*time.Hour, now)
	// A tracking file makes the name known without a live container.
	must(t, os.MkdirAll(filepath.Join(gs, "containers"), 0o700))
	must(t, os.WriteFile(filepath.Join(gs, "containers", "jail-a"), []byte("{}"), 0o600))
	o.Apply = true
	var out bytes.Buffer
	o.Out = &out
	Run(o)
	if exists(stale) {
		t.Errorf("--apply left the stale skeleton:\n%s", out.String())
	}
}

// TestPruneStaleAgentSubdirsSweepsTreeCopiesPastGraceAndKeepsMountedAndRecent pins STC-D5's
// per-jail tree-copies/ subdirectory: an old unmounted entry goes, a mounted one and a recent one stay.
func TestPruneStaleAgentSubdirsSweepsTreeCopiesPastGraceAndKeepsMountedAndRecent(t *testing.T) {
	agents := t.TempDir()
	now := time.Now()
	c := filepath.Join(agents, "jail-a", "tree-copies")
	stale := staged(t, filepath.Join(c, "20250101-stale"), 3*time.Hour, now)
	mounted := staged(t, filepath.Join(c, "20250101-mounted"), 3*time.Hour, now)
	recent := staged(t, filepath.Join(c, "20260101-recent"), time.Minute, now)
	known := map[string]struct{}{"jail-a": {}}
	mounts := map[string]bool{filepath.Join(mounted, "tree"): true}

	_, n, names := PruneStaleAgentSubdirsGuarded(agents, known, mounts, true, true, true, time.Hour, true, now, nil)
	if n != 1 || len(names) != 1 || names[0] != "jail-a/tree-copies/20250101-stale" {
		t.Fatalf("removed %d %v; want only the stale tree-copies entry", n, names)
	}
	if exists(stale) {
		t.Error("stale tree-copies entry survived")
	}
	if !exists(mounted) || !exists(recent) {
		t.Error("a mounted or recent tree-copies entry was removed")
	}
}
