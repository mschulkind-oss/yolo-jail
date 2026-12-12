package prune

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostlease"
)

// floorVersion makes one complete host-floor install dir for bin, marker stamped at age before
// base, with a lease file when leased.
func floorVersion(t *testing.T, floor, bin, name string, leased bool, base time.Time, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(floor, "programs", bin, name)
	must(t, os.MkdirAll(dir, 0o700))
	marker := filepath.Join(dir, ".yolo-floor-complete")
	must(t, os.WriteFile(marker, nil, 0o600))
	stamp := base.Add(-age)
	must(t, os.Chtimes(marker, stamp, stamp))
	if leased {
		must(t, hostlease.Create(dir))
	}
	return dir
}

func serve(t *testing.T, floor, bin, dir string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Join(floor, "records"), 0o700))
	b, _ := json.Marshal(map[string]any{"dir": dir})
	must(t, os.WriteFile(filepath.Join(floor, "records", bin+".json"), b, 0o600))
}

// TestPruneHostFloorLeasedKeepsServedTwoPriorLeasedAndLegacy pins BGC-D2's retention: the served
// version, the 2 newest superseded, an inherited-lease (EWOULDBLOCK) version and every pre-lease
// directory survive; only an old, leased, unheld version goes.
func TestPruneHostFloorLeasedKeepsServedTwoPriorLeasedAndLegacy(t *testing.T) {
	floor := t.TempDir()
	now := time.Now()
	served := floorVersion(t, floor, "pi", "v6", true, now, 0)
	serve(t, floor, "pi", served)
	p1 := floorVersion(t, floor, "pi", "v5", true, now, time.Hour)
	p2 := floorVersion(t, floor, "pi", "v4", true, now, 2*time.Hour)
	held := floorVersion(t, floor, "pi", "v3", true, now, 3*time.Hour)
	old := floorVersion(t, floor, "pi", "v2", true, now, 4*time.Hour)
	legacy := floorVersion(t, floor, "pi", "v1", false, now, 5*time.Hour)

	l, err := hostlease.Acquire(held) // a live host session on v3
	must(t, err)
	defer l.Close()

	_, n, names, err := PruneHostFloorLeased(floor, false)
	if err != nil || n != 1 || len(names) != 1 || names[0] != "pi/v2" {
		t.Fatalf("dry run = %d %v %v; want only pi/v2", n, names, err)
	}
	if !exists(old) {
		t.Fatal("the dry run removed a version")
	}
	if _, n, _, err = PruneHostFloorLeased(floor, true); err != nil || n != 1 {
		t.Fatalf("apply = %d, %v", n, err)
	}
	for name, dir := range map[string]string{"served": served, "prior1": p1, "prior2": p2, "held": held, "legacy": legacy} {
		if !exists(dir) {
			t.Errorf("%s version was removed", name)
		}
	}
	if exists(old) {
		t.Error("the old leased, unheld version survived")
	}
	// Releasing the session makes v3 eligible next pass.
	_ = l.Close()
	if _, n, _, _ = PruneHostFloorLeased(floor, true); n != 1 || exists(held) {
		t.Errorf("after the session ended: removed %d, held exists=%v; want v3 gone", n, exists(held))
	}
}

// TestPruneHostFloorLeasedDeclinesOnAnUnreadableRecord pins fail-closed: a record that exists and
// does not parse removes nothing, for any program.
func TestPruneHostFloorLeasedDeclinesOnAnUnreadableRecord(t *testing.T) {
	floor := t.TempDir()
	now := time.Now()
	serve(t, floor, "pi", floorVersion(t, floor, "pi", "v9", true, now, 0))
	for i, name := range []string{"v1", "v2", "v3", "v4"} {
		floorVersion(t, floor, "pi", name, true, now, time.Duration(i+1)*time.Hour)
	}
	other := floorVersion(t, floor, "claude", "c1", true, now, 0)
	must(t, os.WriteFile(filepath.Join(floor, "records", "claude.json"), []byte("{not json"), 0o600))
	_, n, _, err := PruneHostFloorLeased(floor, true)
	if err == nil || n != 0 {
		t.Fatalf("= %d, %v; want a decline", n, err)
	}
	if !exists(filepath.Join(floor, "programs", "pi", "v4")) || !exists(other) {
		t.Fatal("a decline removed something")
	}
}

// TestExplicitFloorCleanupStillRemovesLegacyButNotALeasedOne pins that `yolo prune --apply` keeps
// clearing pre-lease versions, and never one a session holds.
func TestExplicitFloorCleanupStillRemovesLegacyButNotALeasedOne(t *testing.T) {
	floor := t.TempDir()
	now := time.Now()
	serve(t, floor, "pi", floorVersion(t, floor, "pi", "v9", true, now, 0))
	legacy := floorVersion(t, floor, "pi", "v1", false, now, time.Hour)
	held := floorVersion(t, floor, "pi", "v2", true, now, 2*time.Hour)
	l, err := hostlease.Acquire(held)
	must(t, err)
	defer l.Close()
	_, n, _, err := PruneHostFloorRetained(floor, true)
	if err != nil || n != 1 || exists(legacy) || !exists(held) {
		t.Fatalf("explicit cleanup removed %d (%v); legacy exists=%v held exists=%v", n, err, exists(legacy), exists(held))
	}
}

func treeVersion(t *testing.T, slugDir, name string, leased bool, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(slugDir, name)
	must(t, os.MkdirAll(dir, 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "ext.js"), []byte("x"), 0o600))
	if leased {
		must(t, hostlease.Create(dir))
	}
	stamp := time.Now().Add(-age)
	must(t, os.Chtimes(dir, stamp, stamp))
	return dir
}

func writeManifest(t *testing.T, path, link, target string) {
	t.Helper()
	must(t, os.Symlink(target, link))
	b, _ := json.Marshal(map[string]any{"entries": map[string]string{link: "pi"}})
	must(t, os.WriteFile(path, b, 0o600))
}

// TestPruneHostTreesLeasedKeepsLinkedTwoPriorLeasedAndLegacy is the host-trees counterpart.
func TestPruneHostTreesLeasedKeepsLinkedTwoPriorLeasedAndLegacy(t *testing.T) {
	trees := t.TempDir()
	slug := filepath.Join(trees, "ext")
	linked := treeVersion(t, slug, "v6", true, 0)
	p1 := treeVersion(t, slug, "v5", true, time.Hour)
	p2 := treeVersion(t, slug, "v4", true, 2*time.Hour)
	held := treeVersion(t, slug, "v3", true, 3*time.Hour)
	old := treeVersion(t, slug, "v2", true, 4*time.Hour)
	legacy := treeVersion(t, slug, "v1", false, 5*time.Hour)
	man := filepath.Join(t.TempDir(), "man.json")
	writeManifest(t, man, filepath.Join(t.TempDir(), "ext"), linked)
	l, err := hostlease.Acquire(held)
	must(t, err)
	defer l.Close()

	if _, n, names, err := PruneHostTreesLeased(trees, man, true); err != nil || n != 1 || names[0] != "ext/v2" {
		t.Fatalf("= %d %v %v; want only ext/v2", n, names, err)
	}
	for name, dir := range map[string]string{"linked": linked, "prior1": p1, "prior2": p2, "held": held, "legacy": legacy} {
		if !exists(dir) {
			t.Errorf("%s version was removed", name)
		}
	}
	if exists(old) {
		t.Error("old leased unheld version survived")
	}
}

// TestPruneHostTreesLeasedDeclinesOnAnUnreadableManifest pins fail-closed.
func TestPruneHostTreesLeasedDeclinesOnAnUnreadableManifest(t *testing.T) {
	trees := t.TempDir()
	slug := filepath.Join(trees, "ext")
	for i, n := range []string{"v1", "v2", "v3", "v4"} {
		treeVersion(t, slug, n, true, time.Duration(i+1)*time.Hour)
	}
	man := filepath.Join(t.TempDir(), "man.json")
	must(t, os.WriteFile(man, []byte("{nope"), 0o600))
	if _, n, _, err := PruneHostTreesLeased(trees, man, true); err == nil || n != 0 {
		t.Fatalf("= %d, %v; want a decline", n, err)
	}
	if !exists(filepath.Join(slug, "v4")) {
		t.Fatal("a decline removed a version")
	}
}

// TestExplicitHostTreesCleanupSkipsALeasedVersion pins that the explicit cleanup honors a lease.
func TestExplicitHostTreesCleanupSkipsALeasedVersion(t *testing.T) {
	trees := t.TempDir()
	slug := filepath.Join(trees, "ext")
	linked := treeVersion(t, slug, "v3", true, 0)
	legacy := treeVersion(t, slug, "v1", false, time.Hour)
	held := treeVersion(t, slug, "v2", true, 2*time.Hour)
	man := filepath.Join(t.TempDir(), "man.json")
	writeManifest(t, man, filepath.Join(t.TempDir(), "ext"), linked)
	l, err := hostlease.Acquire(held)
	must(t, err)
	defer l.Close()
	if _, n, _, err := PruneHostTrees(trees, man, true); err != nil || n != 1 || exists(legacy) || !exists(held) {
		t.Fatalf("= %d %v; legacy exists=%v held exists=%v", n, err, exists(legacy), exists(held))
	}
}
