package darwinpkg

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// stubNix stands in for nix: like `nix build --out-link L`, it makes L a symlink to a store path
// named for the packages list.
func stubNix(t *testing.T) {
	t.Helper()
	old := materializeBuild
	t.Cleanup(func() { materializeBuild = old })
	materializeBuild = func(_ string, packages []any, _ string, argv []string, _ io.Writer, _ *perf.Log, _ *MaterializeObserver) (*DarwinPackages, error) {
		var link string
		for i, a := range argv {
			if a == "--out-link" {
				link = argv[i+1]
			}
		}
		if link == "" {
			t.Fatalf("build was not rooted: %v", argv)
		}
		store := filepath.Join(t.TempDir(), "profile-"+packages[0].(string))
		_ = os.RemoveAll(link)
		if err := os.Symlink(store, link); err != nil {
			t.Fatal(err)
		}
		return &DarwinPackages{ProfilePath: store, Skipped: []string{}}, nil
	}
}

// Two launches in one home with different `packages:` lists must leave BOTH profiles rooted
// (the lab report's defect: the second launch unrooted the first). Fails if materializeHome goes
// back to a fixed out-link.
func TestTwoLaunchesWithDifferentPackagesBothStayRooted(t *testing.T) {
	stubNix(t)
	home := t.TempDir()
	repo := t.TempDir()
	for _, f := range []string{"flake.nix", "flake.lock"} {
		if err := os.WriteFile(filepath.Join(repo, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, err := materializeHome(home, repo, []any{"a"}, "aarch64-darwin", io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := materializeHome(home, repo, []any{"b"}, "aarch64-darwin", io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(ProfileRootLink(home))
	roots, _ := filepath.Glob(filepath.Join(dir, contentRootPrefix+"*"))
	held := map[string]bool{}
	for _, r := range roots {
		if tgt, err := os.Readlink(r); err == nil {
			held[tgt] = true
		}
	}
	if !held[a.ProfilePath] || !held[b.ProfilePath] {
		t.Fatalf("both profiles must stay rooted; roots hold %v, want %q and %q", held, a.ProfilePath, b.ProfilePath)
	}
	if tgt, _ := os.Readlink(ProfileRootLink(home)); tgt != b.ProfilePath {
		t.Errorf("current pointer = %q, want the latest profile %q", tgt, b.ProfilePath)
	}
}

func TestReapContentRootsByAgeKeepsCurrentAndRecent(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Dir(ProfileRootLink(home))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mk := func(name string) string {
		l := filepath.Join(dir, name)
		if err := os.Symlink("/nix/store/x-"+name, l); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(floorRecordPath(l), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		return l
	}
	old, keep, recent := mk("floor-old"), mk("floor-keep"), mk("floor-recent")
	past := time.Now().Add(-30 * 24 * time.Hour)
	for _, l := range []string{old, keep} {
		_ = os.Chtimes(floorRecordPath(l), past, past)
	}
	got := ReapContentRoots(home, keep, time.Now(), ContentRootMaxAge)
	if len(got) != 1 || got[0] != old {
		t.Fatalf("reaped %v, want only %s", got, old)
	}
	for _, l := range []string{keep, recent} {
		if _, err := os.Lstat(l); err != nil {
			t.Errorf("%s must survive: %v", l, err)
		}
	}
	// An unreadable roots directory removes nothing.
	if r := ReapContentRoots(filepath.Join(home, "missing"), "", time.Now(), 0); len(r) != 0 {
		t.Errorf("declined reap removed %v", r)
	}
}

// A launch holds its root's liveness lock for the process's life, and a later launch reaps an
// aged root only when nobody holds that lock. Fails if materializeHome stops calling holdRoot
// (the held root is reaped) or stops reaping (the unheld one survives).
func TestMaterializeHoldsItsRootAndReapsOnlyUnheldAgedRoots(t *testing.T) {
	stubNix(t)
	home := t.TempDir()
	repo := t.TempDir()
	for _, f := range []string{"flake.nix", "flake.lock"} {
		if err := os.WriteFile(filepath.Join(repo, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Dir(ProfileRootLink(home))
	rootsNow := func() []string {
		all, _ := filepath.Glob(filepath.Join(dir, contentRootPrefix+"*"))
		var roots []string
		for _, r := range all {
			if !strings.HasSuffix(r, ".floor.json") && !strings.HasSuffix(r, ".lock") {
				roots = append(roots, r)
			}
		}
		return roots
	}
	age := func(r string) {
		past := time.Now().Add(-2 * ContentRootMaxAge)
		if err := os.Chtimes(floorRecordPath(r), past, past); err != nil {
			t.Fatalf("the launch wrote no use record to age: %v", err)
		}
	}
	if _, err := materializeHome(home, repo, []any{"a"}, "aarch64-darwin", io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	first := rootsNow()
	if len(first) != 1 {
		t.Fatalf("want one keyed root, have %v", first)
	}
	age(first[0])
	// This process holds the root (as a running session would): a later launch must keep it.
	if _, err := materializeHome(home, repo, []any{"b"}, "aarch64-darwin", io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(first[0]); err != nil {
		t.Fatalf("a held aged root must survive: %v", err)
	}
	// Release the holds (the holder exited): now the aged root goes.
	heldMu.Lock()
	for _, f := range heldRoots {
		_ = f.Close()
	}
	heldRoots = nil
	heldMu.Unlock()
	if _, err := materializeHome(home, repo, []any{"c"}, "aarch64-darwin", io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(first[0]); err == nil {
		t.Fatalf("an unheld aged root %s should be reaped", first[0])
	}
}

// Materialize, the production entry the macos-user launch calls, roots at a content-keyed link
// under the process home, not the fixed leaf. Fails if Materialize stops going through
// materializeHome.
func TestMaterializeRootsAtAKeyedLinkUnderHome(t *testing.T) {
	stubNix(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	pkgs, err := Materialize("", []any{"a"}, "aarch64-darwin", io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	keyed := ContentRootLink(paths.Home(), "", []any{"a"}, "aarch64-darwin")
	if tgt, err := os.Readlink(keyed); err != nil || tgt != pkgs.ProfilePath {
		t.Fatalf("keyed root %s = %q (err %v), want %q", keyed, tgt, err, pkgs.ProfilePath)
	}
}

// A fixed `packages` link left by pre-keyed-root code is the ONLY root of that session's
// profile; a new-version launch with different packages must adopt it under a floor-* root
// before retargeting. Fails if pointCurrent stops calling adoptLegacyTarget.
func TestPointCurrentAdoptsLegacyFixedLinkTarget(t *testing.T) {
	old := addRoot
	t.Cleanup(func() { addRoot = old })
	addRoot = func(link, store string) error { return os.Symlink(store, link) }

	home := t.TempDir()
	legacy := t.TempDir()
	next := t.TempDir()
	fixed := ProfileRootLink(home)
	if err := os.MkdirAll(filepath.Dir(fixed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(legacy, fixed); err != nil {
		t.Fatal(err)
	}
	pointCurrent(home, next)
	count := func() int {
		n := 0
		roots, _ := filepath.Glob(filepath.Join(filepath.Dir(fixed), contentRootPrefix+"*"))
		for _, r := range roots {
			if tgt, _ := os.Readlink(r); tgt == legacy {
				n++
			}
		}
		return n
	}
	if count() != 1 {
		t.Fatalf("legacy target %q must be adopted by exactly one floor-* root", legacy)
	}
	if tgt, _ := os.Readlink(fixed); tgt != next {
		t.Errorf("fixed link = %q, want %q", tgt, next)
	}
	// Already rooted: a further retarget adds no second root.
	pointCurrent(home, legacy)
	pointCurrent(home, next)
	if count() != 1 {
		t.Errorf("an already-rooted target must not gain another root")
	}
}
