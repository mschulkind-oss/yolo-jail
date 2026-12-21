package prune

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

func makePackTreeFixture(t *testing.T, packsDir, name, repoSlug, subdirKey string, lastUsed, modTime time.Time, complete, withMeta bool) string {
	t.Helper()
	dir := filepath.Join(packsDir, "trees", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "payload.txt"), []byte("pack-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if complete {
		if err := os.WriteFile(filepath.Join(dir, packsrc.TreeCompleteMarker), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if withMeta {
		data, err := json.Marshal(packsrc.TreeMeta{
			RepoSlug:  repoSlug,
			SubdirKey: subdirKey,
			LastUsed:  lastUsed.UTC(),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, packsrc.TreeMetaFile), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(dir, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	return dir
}

func removedPackTreeNames(r PackTreesReap) []string {
	var names []string
	for _, e := range r.Removed {
		if e.Err == nil {
			names = append(names, e.Name)
		}
	}
	slices.Sort(names)
	return names
}

func TestPrunePackTreesKeep3And14DayAge(t *testing.T) {
	packsDir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	// Group A: 5 trees all > 14 days old. Keep newest 3, evict oldest 2.
	for i := 1; i <= 5; i++ {
		age := time.Duration(15+i) * 24 * time.Hour
		makePackTreeFixture(t, packsDir, fmt.Sprintf("commit-a%d", i), "repo-a", "", now.Add(-age), now.Add(-age), true, true)
	}
	// Group B (different subdir_key): 2 trees > 14 days old. Both kept under keep-3.
	for i := 1; i <= 2; i++ {
		age := 20 * 24 * time.Hour
		makePackTreeFixture(t, packsDir, fmt.Sprintf("commit-b%d", i), "repo-a", "sub1", now.Add(-age), now.Add(-age), true, true)
	}
	// Legacy trees (no .yolo-tree-meta.json): 1 recent (10d), 1 old (15d).
	makePackTreeFixture(t, packsDir, "legacy-recent", "", "", time.Time{}, now.Add(-10*24*time.Hour), true, false)
	makePackTreeFixture(t, packsDir, "legacy-old", "", "", time.Time{}, now.Add(-15*24*time.Hour), true, false)

	dry := PrunePackTrees(packsDir, "", now, false, nil)
	if dry.Declined != "" {
		t.Fatalf("dry Declined = %q", dry.Declined)
	}
	want := []string{"commit-a4", "commit-a5", "legacy-old"}
	if got := removedPackTreeNames(dry); !slices.Equal(got, want) {
		t.Fatalf("dry removed = %v, want %v", got, want)
	}
	if dry.Bytes == 0 {
		t.Fatal("dry Bytes = 0, want > 0")
	}

	applied := PrunePackTrees(packsDir, "", now, true, nil)
	if applied.Declined != "" {
		t.Fatalf("apply Declined = %q", applied.Declined)
	}
	if got := removedPackTreeNames(applied); !slices.Equal(got, want) {
		t.Fatalf("apply removed = %v, want %v", got, want)
	}

	for _, gone := range want {
		if _, err := os.Stat(filepath.Join(packsDir, "trees", gone)); !os.IsNotExist(err) {
			t.Errorf("%s still exists after apply", gone)
		}
	}
	for _, kept := range []string{"commit-a1", "commit-a2", "commit-a3", "commit-b1", "commit-b2", "legacy-recent"} {
		if _, err := os.Stat(filepath.Join(packsDir, "trees", kept)); err != nil {
			t.Errorf("%s missing after apply: %v", kept, err)
		}
	}
}

func TestPrunePackTreesCeiling10AndPinnedAndGrace(t *testing.T) {
	packsDir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	// 12 trees all within 14 days (2d..13d old). Ceiling is 10, so oldest 2 (11, 12) go.
	for i := 1; i <= 12; i++ {
		age := time.Duration(i+1) * 24 * time.Hour
		makePackTreeFixture(t, packsDir, fmt.Sprintf("c%02d", i), "repo-c", "", now.Add(-age), now.Add(-age), true, true)
	}
	// Pin c12 in packs.lock.json: must be spared despite ceiling.
	lockPath := filepath.Join(t.TempDir(), "packs.lock.json")
	lock := &packsrc.Lock{
		Schema: packsrc.LockSchema,
		Packs: map[string]packsrc.LockEntry{
			"pinned": {Name: "pinned", Source: "git+https://example.test/r.git?ref=main", Commit: "c12"},
		},
	}
	if err := lock.Save(lockPath); err != nil {
		t.Fatal(err)
	}

	// Incomplete tree within 1h grace must be kept; incomplete tree past 1h grace must be evicted.
	makePackTreeFixture(t, packsDir, "inc-fresh", "", "", time.Time{}, now.Add(-30*time.Minute), false, false)
	makePackTreeFixture(t, packsDir, "inc-stale", "", "", time.Time{}, now.Add(-2*time.Hour), false, false)

	// Tracked tree within 1h staging grace (beyond keep-3 and ceiling-10 if sorted, here >1h vs <1h).
	// Specifically: even if mtime is old, last_used within 1h protects it.
	makePackTreeFixture(t, packsDir, "grace-tree", "repo-d", "", now.Add(-20*time.Minute), now.Add(-20*24*time.Hour), true, true)
	for i := 1; i <= 10; i++ {
		age := time.Duration(i+1) * 24 * time.Hour
		makePackTreeFixture(t, packsDir, fmt.Sprintf("d%02d", i), "repo-d", "", now.Add(-age), now.Add(-age), true, true)
	}

	res := PrunePackTrees(packsDir, lockPath, now, true, nil)
	if res.Declined != "" {
		t.Fatalf("Declined = %q", res.Declined)
	}
	want := []string{"c11", "d10", "inc-stale"}
	if got := removedPackTreeNames(res); !slices.Equal(got, want) {
		t.Fatalf("removed = %v, want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(packsDir, "trees", "c12")); err != nil {
		t.Errorf("pinned c12 was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(packsDir, "trees", "grace-tree")); err != nil {
		t.Errorf("1h-grace tree was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(packsDir, "trees", "inc-fresh")); err != nil {
		t.Errorf("1h-grace incomplete tree was removed: %v", err)
	}
}

func TestPrunePackTreesHeldMirrorLockSkips(t *testing.T) {
	packsDir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	for i := 1; i <= 4; i++ {
		age := 20 * 24 * time.Hour
		makePackTreeFixture(t, packsDir, fmt.Sprintf("t%d", i), "locked-repo", "", now.Add(-age), now.Add(-age), true, true)
	}
	makePackTreeFixture(t, packsDir, "inc-old", "", "", time.Time{}, now.Add(-2*time.Hour), false, false)

	unlock, err := packsrc.TryLockMirrorBySlug(packsDir, "locked-repo")
	if err != nil {
		t.Fatalf("TryLockMirrorBySlug: %v", err)
	}
	defer unlock()

	res := PrunePackTrees(packsDir, "", now, true, nil)
	if res.Declined != "" {
		t.Fatalf("Declined = %q", res.Declined)
	}
	if got := removedPackTreeNames(res); len(got) != 0 {
		t.Fatalf("removed = %v while mirror lock was held, want none", got)
	}
	if _, err := os.Stat(filepath.Join(packsDir, "trees", "t4")); err != nil {
		t.Errorf("t4 removed despite held mirror lock: %v", err)
	}
	if _, err := os.Stat(filepath.Join(packsDir, "trees", "inc-old")); err != nil {
		t.Errorf("inc-old removed despite held mirror lock: %v", err)
	}
}

func TestPrunePackTreesUnreadableDirDeclinesFailClosed(t *testing.T) {
	packsDir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	// Non-directory trees path causes os.ReadDir to fail deterministically even as root.
	if err := os.WriteFile(filepath.Join(packsDir, "trees"), []byte("not-a-dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := PrunePackTrees(packsDir, "", now, true, nil)
	if res.Declined == "" || len(res.Removed) != 0 {
		t.Fatalf("non-dir trees: Declined=%q Removed=%v, want declined and 0 removed", res.Declined, res.Removed)
	}

	if os.Geteuid() != 0 {
		packsDir2 := t.TempDir()
		treesDir := filepath.Join(packsDir2, "trees")
		if err := os.MkdirAll(treesDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(treesDir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(treesDir, 0o755) })
		res2 := PrunePackTrees(packsDir2, "", now, true, nil)
		if res2.Declined == "" || len(res2.Removed) != 0 {
			t.Fatalf("chmod 000 trees: Declined=%q Removed=%v, want declined and 0 removed", res2.Declined, res2.Removed)
		}
	}
}

// A corrupt packs.lock.json names nothing as pinned, so the planner declines before it removes
// anything: an eligible old tree survives (fail-closed, automatic-store-gc.md P1).
func TestPrunePackTreesCorruptLockDeclinesFailClosed(t *testing.T) {
	packsDir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	for i := range 4 {
		makePackTreeFixture(t, packsDir, fmt.Sprintf("aaa%d-sub", i), "org-repo", "sub", old.Add(time.Duration(i)*time.Minute), old, true, true)
	}
	lockPath := filepath.Join(t.TempDir(), "packs.lock.json")
	if err := os.WriteFile(lockPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := PrunePackTrees(packsDir, lockPath, now, true, nil)
	if res.Declined == "" || len(res.Removed) != 0 {
		t.Fatalf("corrupt lock: Declined=%q Removed=%v, want declined and 0 removed", res.Declined, removedPackTreeNames(res))
	}
	if _, err := os.Stat(filepath.Join(packsDir, "trees", "aaa0-sub")); err != nil {
		t.Fatalf("eligible tree was removed despite declined sweep: %v", err)
	}
}

// An unreadable packs/locks (a file where the directory belongs) makes the mirror-lock probe fail,
// so a stale incomplete tree is kept and the whole sweep declines (fail-closed).
func TestPrunePackTreesUnreadableLocksDeclinesFailClosed(t *testing.T) {
	packsDir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	stale := now.Add(-3 * time.Hour)
	makePackTreeFixture(t, packsDir, "stale-incomplete", "org-repo", "", stale, stale, false, false)
	if err := os.WriteFile(filepath.Join(packsDir, "locks"), []byte("not-a-dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := PrunePackTrees(packsDir, "", now, true, nil)
	if res.Declined == "" || len(res.Removed) != 0 {
		t.Fatalf("unreadable locks: Declined=%q Removed=%v, want declined and 0 removed", res.Declined, removedPackTreeNames(res))
	}
	if _, err := os.Stat(filepath.Join(packsDir, "trees", "stale-incomplete")); err != nil {
		t.Fatalf("stale incomplete tree removed despite unreadable locks: %v", err)
	}
}
