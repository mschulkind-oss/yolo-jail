package run

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

func fastPathSource(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(src, "pack.json"), []byte(`{"name":"fp"}`), 0o644))
	must(os.WriteFile(filepath.Join(src, "sub", "a.txt"), []byte("a\n"), 0o644))
	must(os.WriteFile(filepath.Join(src, "sub", "run.sh"), []byte("#!/bin/sh\n"), 0o755))
	return src
}

func gitStageRequest(t *testing.T, src, dest string) config.StageRequest {
	t.Helper()
	req := config.StageRequest{Entry: config.PackEntry{Name: "fp", Source: "git+https://example.test/fp.git"},
		Commit: "c0ffee", Cacheable: true}
	req.Spec.Root, req.Spec.Dest = src, dest
	return req
}

func TestSnapshotMissThenHitHardlinksAndReusesTheDigest(t *testing.T) {
	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	src := fastPathSource(t)

	d1 := filepath.Join(t.TempDir(), "t1", "fp")
	if _, err := o.snapshotStage(gitStageRequest(t, src, d1)); err != nil {
		t.Fatal(err)
	}
	if o.fastPath.misses() != 1 || o.fastPath.hit != 0 {
		t.Fatalf("first stage: hit=%d miss=%d, want a miss", o.fastPath.hit, o.fastPath.miss)
	}
	snaps, _ := os.ReadDir(o.snapshotDir)
	if len(snaps) != 1 {
		t.Fatalf("want one snapshot, got %v", snaps)
	}
	snap := filepath.Join(o.snapshotDir, snaps[0].Name())
	if st, _ := os.Stat(filepath.Join(snap, snapshotTreeDir, "sub", "a.txt")); st.Mode().Perm() != 0o444 {
		t.Errorf("snapshot file mode %v, want 0444", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Join(snap, snapshotTreeDir, "sub", "run.sh")); st.Mode().Perm() != 0o555 {
		t.Errorf("snapshot exec file mode %v, want 0555", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Join(snap, snapshotTreeDir, "sub")); st.Mode().Perm() != 0o555 {
		t.Errorf("snapshot dir mode %v, want 0555", st.Mode().Perm())
	}
	t.Cleanup(func() { removeReadOnlyTree(o.snapshotDir) })

	// The source changes after the snapshot; the hit must serve the snapshot (same commit).
	d2 := filepath.Join(t.TempDir(), "t2", "fp")
	res, err := o.snapshotStage(gitStageRequest(t, src, d2))
	if err != nil {
		t.Fatal(err)
	}
	if o.fastPath.hit != 1 {
		t.Fatalf("second stage: hit=%d, want a hit", o.fastPath.hit)
	}
	if len(res.Staged) == 0 {
		t.Errorf("a hit lost the Stage result: %+v", res)
	}
	a1, _ := os.Stat(filepath.Join(snap, snapshotTreeDir, "sub", "a.txt"))
	a2, _ := os.Stat(filepath.Join(d2, "sub", "a.txt"))
	if !os.SameFile(a1, a2) {
		t.Errorf("hit copied instead of hardlinking")
	}
	want, err := packload.ContentDigest(d2)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := snapshotDigests.Load(d2)
	if !ok || got.(packTreeDigestEntry).ContentDigest != want {
		t.Errorf("recorded digest %v, want %s", got, want)
	}
	// The per-launch tree stays removable although its files are read-only.
	if err := os.RemoveAll(d2); err != nil {
		t.Errorf("per-launch tree not removable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(snap, snapshotTreeDir, "sub", "a.txt")); err != nil {
		t.Errorf("removing a launch tree damaged the snapshot: %v", err)
	}
}

func TestSnapshotKeyInvalidatesOnCommitAndFilters(t *testing.T) {
	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	t.Cleanup(func() { removeReadOnlyTree(o.snapshotDir) })
	src := fastPathSource(t)
	req := gitStageRequest(t, src, filepath.Join(t.TempDir(), "a"))
	if _, err := o.snapshotStage(req); err != nil {
		t.Fatal(err)
	}
	req2 := gitStageRequest(t, src, filepath.Join(t.TempDir(), "b"))
	req2.Commit = "deadbeef"
	req3 := gitStageRequest(t, src, filepath.Join(t.TempDir(), "c"))
	req3.Entry.Exclude = []string{"sub/*.txt"}
	for _, r := range []config.StageRequest{req2, req3} {
		if _, err := o.snapshotStage(r); err != nil {
			t.Fatal(err)
		}
	}
	if o.fastPath.hit != 0 || o.fastPath.miss != 3 {
		t.Errorf("hit=%d miss=%d, want three misses (new commit, new filter)", o.fastPath.hit, o.fastPath.miss)
	}
}

func TestLocalPacksAreNeverSnapshottedOrLinked(t *testing.T) {
	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	src := fastPathSource(t)
	dest := filepath.Join(t.TempDir(), "t", "fp")
	req := gitStageRequest(t, src, dest)
	req.Cacheable = false
	if _, err := o.snapshotStage(req); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(o.snapshotDir); !os.IsNotExist(err) {
		t.Errorf("a local pack wrote a snapshot dir: %v", err)
	}
	s1, _ := os.Stat(filepath.Join(src, "sub", "a.txt"))
	s2, _ := os.Stat(filepath.Join(dest, "sub", "a.txt"))
	if os.SameFile(s1, s2) {
		t.Errorf("a local working-tree pack was hardlinked from the user's tree")
	}
}

func TestResolvedLocalPackKeepsRootAndSourceRoot(t *testing.T) {
	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	src := localPackDir(t, "lp")
	dest := filepath.Join(t.TempDir(), "tree", "lp")
	entry := config.PackEntry{Name: "lp", Source: "file://" + src, LocalPath: src}
	res, err := config.ResolvePack(entry, config.ResolvePackSpec{Dest: dest, Stage: o.snapshotStage})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pack == nil || res.Pack.Root != dest || res.Pack.SourceRoot != src {
		t.Fatalf("Root/SourceRoot = %v, want %s / %s", res.Pack, dest, src)
	}
	if _, err := os.Stat(o.snapshotDir); !os.IsNotExist(err) {
		t.Errorf("a local pack was snapshotted")
	}
}

func TestSnapshotDegradesWhenLinkOrStoreFails(t *testing.T) {
	src := fastPathSource(t)
	// An unwritable snapshot base (a file where the dir should be) still stages in full.
	blocker := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	o := &Options{snapshotDir: blocker}
	d := filepath.Join(t.TempDir(), "x")
	if _, err := o.snapshotStage(gitStageRequest(t, src, d)); err != nil {
		t.Fatalf("an unwritable snapshot dir failed the stage: %v", err)
	}
	if _, err := os.Stat(filepath.Join(d, "sub", "a.txt")); err != nil {
		t.Fatal(err)
	}

	// A corrupt sidecar is a miss, restaged in full.
	corruptSnaps := filepath.Join(t.TempDir(), "snaps")
	o = &Options{snapshotDir: corruptSnaps}
	t.Cleanup(func() { removeReadOnlyTree(corruptSnaps) })
	if _, err := o.snapshotStage(gitStageRequest(t, src, filepath.Join(t.TempDir(), "a"))); err != nil {
		t.Fatal(err)
	}
	snaps, _ := os.ReadDir(o.snapshotDir)
	meta := filepath.Join(o.snapshotDir, snaps[0].Name(), snapshotMetaFile)
	_ = os.Chmod(filepath.Join(o.snapshotDir, snaps[0].Name()), 0o755)
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(meta, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	d2 := filepath.Join(t.TempDir(), "b")
	if _, err := o.snapshotStage(gitStageRequest(t, src, d2)); err != nil {
		t.Fatal(err)
	}
	if o.fastPath.hit != 0 {
		t.Errorf("a corrupt sidecar produced a hit")
	}
	if _, err := os.Stat(filepath.Join(d2, "sub", "a.txt")); err != nil {
		t.Errorf("fallback stage missing files: %v", err)
	}

	// A failing hardlink falls back to a copy.
	linkSnaps := filepath.Join(t.TempDir(), "snaps")
	o = &Options{snapshotDir: linkSnaps}
	t.Cleanup(func() { removeReadOnlyTree(linkSnaps) })
	if _, err := o.snapshotStage(gitStageRequest(t, src, filepath.Join(t.TempDir(), "a"))); err != nil {
		t.Fatal(err)
	}
	prev := linkFile
	linkFile = func(string, string) error { return os.ErrPermission }
	t.Cleanup(func() { linkFile = prev })
	d3 := filepath.Join(t.TempDir(), "c")
	if _, err := o.snapshotStage(gitStageRequest(t, src, d3)); err != nil {
		t.Fatal(err)
	}
	if o.fastPath.hit != 1 {
		t.Errorf("copy fallback should still be a hit")
	}
	a1, _ := os.Stat(filepath.Join(o.snapshotDir, mustOnly(t, o.snapshotDir), snapshotTreeDir, "sub", "a.txt"))
	a3, _ := os.Stat(filepath.Join(d3, "sub", "a.txt"))
	if os.SameFile(a1, a3) {
		t.Errorf("link failure should have copied")
	}
	if st, _ := os.Stat(filepath.Join(d3, "sub", "run.sh")); st.Mode().Perm()&0o111 == 0 {
		t.Errorf("copy fallback lost the exec bit")
	}
}

func mustOnly(t *testing.T, dir string) string {
	t.Helper()
	es, _ := os.ReadDir(dir)
	if len(es) != 1 {
		t.Fatalf("want one entry in %s, got %v", dir, es)
	}
	return es[0].Name()
}

func TestSnapshotDirsAreOutsideTheJailWritableCache(t *testing.T) {
	cache := paths.GlobalCache() + string(filepath.Separator)
	for _, d := range []string{paths.PackSnapshotsDir(), paths.LaunchCacheDir()} {
		if strings.HasPrefix(d+string(filepath.Separator), cache) {
			t.Errorf("%s is under the jail-writable GlobalCache %s", d, cache)
		}
		if !strings.HasPrefix(d, paths.GlobalStorage()) {
			t.Errorf("%s is not under the state dir", d)
		}
	}
}

func TestPruneAgesOutSnapshotsEvenWhenReadOnly(t *testing.T) {
	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	src := fastPathSource(t)
	if _, err := o.snapshotStage(gitStageRequest(t, src, filepath.Join(t.TempDir(), "a"))); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(o.snapshotDir, mustOnly(t, o.snapshotDir))
	now := time.Now()
	if got := prune.PruneAgedEntries(o.snapshotDir, prune.LaunchFastPathRetention, true, now, nil); len(got) != 0 {
		t.Fatalf("a fresh snapshot was pruned: %v", got)
	}
	old := now.Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(snap, old, old); err != nil {
		t.Fatal(err)
	}
	if got := prune.PruneAgedEntries(o.snapshotDir, prune.LaunchFastPathRetention, false, now, nil); len(got) != 1 {
		t.Fatalf("dry run should name the aged snapshot, got %v", got)
	}
	if _, err := os.Stat(snap); err != nil {
		t.Fatalf("dry run removed it")
	}
	if got := prune.PruneAgedEntries(o.snapshotDir, prune.LaunchFastPathRetention, true, now, nil); len(got) != 1 {
		t.Fatalf("aged snapshot not pruned: %v", got)
	}
	if _, err := os.Stat(snap); !os.IsNotExist(err) {
		t.Errorf("aged read-only snapshot survived: %v", err)
	}
}

func TestConfigValidationCacheHitsReplaysWarningsAndInvalidates(t *testing.T) {
	if _, ok := packload.EmbeddedHash(); !ok {
		t.Skip("no embedded packs registered")
	}
	_, ws := setupRunImportedEnv(t)
	cacheDir := filepath.Join(t.TempDir(), "launch-cache")
	if err := os.WriteFile(config.ImportedFilePath(ws), []byte("workspace = \""+ws+"\"\npacks = [\"codex\"]\n\n[imported]\ntool = \"safehouse\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func() (Options, string, bool) {
		var stderr bytes.Buffer
		o := hostRunOptions(ws, &stderr)
		o.launchCacheDir = cacheDir
		_, ok := o.loadAndValidateConfig()
		return o, stderr.String(), ok
	}
	o1, _, ok := run()
	if !ok || o1.configFastPathOutcome() != "miss" {
		t.Fatalf("first run ok=%v outcome=%s, want a clean miss", ok, o1.configFastPathOutcome())
	}
	files, _ := filepath.Glob(filepath.Join(cacheDir, "config-*.json"))
	if len(files) != 1 {
		t.Fatalf("want one cache file, got %v", files)
	}
	if err := os.WriteFile(files[0], []byte(`{"warnings":["replayed sentinel"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	o2, out, ok := run()
	if !ok || o2.configFastPathOutcome() != "hit" {
		t.Fatalf("second run ok=%v outcome=%s, want a hit", ok, o2.configFastPathOutcome())
	}
	if !strings.Contains(out, "replayed sentinel") {
		t.Errorf("a hit did not replay the recorded warnings:\n%s", out)
	}
	// A corrupt record degrades to full validation.
	if err := os.WriteFile(files[0], []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o3, _, ok := run(); !ok || o3.configFastPathOutcome() != "miss" {
		t.Errorf("corrupt cache: ok=%v outcome=%s, want a miss", ok, o3.configFastPathOutcome())
	}
	// A changed config is a different key.
	if err := os.WriteFile(config.ImportedFilePath(ws), []byte("workspace = \""+ws+"\"\npacks = [\"claude\"]\n\n[imported]\ntool = \"safehouse\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if o4, _, ok := run(); !ok || o4.configFastPathOutcome() != "miss" {
		t.Errorf("changed config: ok=%v outcome=%s, want a miss", ok, o4.configFastPathOutcome())
	}
	if files, _ := filepath.Glob(filepath.Join(cacheDir, "config-*.json")); len(files) < 2 {
		t.Errorf("changed config reused the old key: %v", files)
	}
}

func TestConfigCacheIsSkippedForTrialAndNarrowedLaunches(t *testing.T) {
	_, ws := setupRunImportedEnv(t)
	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	o.OnlyPacks = []string{"x"}
	if _, ok := o.configCacheKey(nil, "m"); ok {
		t.Errorf("a narrowed launch got a cache key")
	}
	if o.shared != nil || o.loadSharedPacks() != nil {
		t.Errorf("a narrowed launch shared resolved packs")
	}
}

func TestStagePacksReusesTheConfigGatesResolvedEntries(t *testing.T) {
	if _, ok := packload.EmbeddedHash(); !ok {
		t.Skip("no embedded packs registered")
	}
	_, ws := setupRunImportedEnv(t)
	if err := os.WriteFile(config.ImportedFilePath(ws), []byte("workspace = \""+ws+"\"\npacks = [\"codex\"]\n\n[imported]\ntool = \"safehouse\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	o.launchCacheDir = filepath.Join(t.TempDir(), "lc")
	o.snapshotDir = filepath.Join(t.TempDir(), "snaps")
	t.Cleanup(func() { removeReadOnlyTree(o.snapshotDir) })
	if _, ok := o.loadAndValidateConfig(); !ok {
		t.Fatal(stderr.String())
	}
	if o.shared == nil {
		t.Fatal("the config gate shared no resolved packs")
	}
	o.fastPath.reset()
	cname := "fastpath-share"
	tree, packs, _, err := o.stagePacks(cname)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { discardPackTree(cname, tree) })
	if !o.sharedUsed {
		t.Errorf("staging re-resolved the entries")
	}
	if o.fastPath.misses() == 0 {
		t.Errorf("first stage should miss and write snapshots")
	}
	for _, p := range packs {
		if p.Root == "" || !strings.HasPrefix(p.Root, tree) {
			t.Errorf("pack %s Root %q is not under the per-launch tree %s", p.Name, p.Root, tree)
		}
	}
	// A second launch tree populates from the snapshots.
	o.fastPath.reset()
	tree2, _, _, err := o.stagePacks(cname)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { discardPackTree(cname, tree2) })
	if o.fastPath.misses() != 0 || o.fastPath.hit == 0 {
		t.Errorf("second stage hit=%d miss=%d, want all hits", o.fastPath.hit, o.fastPath.miss)
	}
	if o.stageFastPathOutcome() != "hit" {
		t.Errorf("stage outcome %s, want hit", o.stageFastPathOutcome())
	}
	if tree == tree2 {
		t.Errorf("two launches shared one tree (OQ-PK2)")
	}
	if _, err := os.Stat(packTreeDigestsPath(tree2)); err != nil {
		t.Errorf("digest sidecar missing: %v", err)
	}
}

// TestWritePackTreeDigestsReusesSnapshotDigest pins P2: a staged pack with a recorded snapshot
// digest takes that digest and never hashes its root, while a pack without one falls back to
// hashing the root. The snapshot case uses a root that cannot be read, so a hash would fail and
// leave the entry empty.
func TestWritePackTreeDigestsReusesSnapshotDigest(t *testing.T) {
	tree := t.TempDir()
	snapped := filepath.Join(t.TempDir(), "snapped")
	snapshotDigests.Store(snapped, packTreeDigestEntry{ContentDigest: "sha256:snapshot"})
	t.Cleanup(func() { snapshotDigests.Delete(snapped) })

	plain := t.TempDir()
	if err := os.WriteFile(filepath.Join(plain, "f.txt"), []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := packload.ContentDigest(plain)
	if err != nil {
		t.Fatal(err)
	}
	packs := []*packload.Pack{
		{Name: "snapped", Root: snapped},
		{Name: "plain", Root: plain},
	}
	writePackTreeDigests(tree, packs, map[string]packStageMeta{})

	got := readPackTreeDigests(tree)
	if e := got["snapped"]; e.ContentDigest != "sha256:snapshot" {
		t.Errorf("snapshot pack digest = %q, want the recorded snapshot digest", e.ContentDigest)
	}
	if e := got["plain"]; e.ContentDigest != want {
		t.Errorf("pack without a snapshot digest = %q, want the hashed root %q", e.ContentDigest, want)
	}
}

// TestSnapshotKeyOfImmutableTreeNeverReadsTheTree pins P3: a fetched git pack's snapshot key is its
// commit, subdir and filter identity, so computing it needs no stat or walk of the pack tree. The
// key must not change when the tree is gone, and a relaunch hits the snapshot with the tree removed.
func TestSnapshotKeyOfImmutableTreeNeverReadsTheTree(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "never-created")
	withRoot := gitStageRequest(t, gone, filepath.Join(t.TempDir(), "d"))
	k1, ok := snapshotKey(withRoot)
	if !ok {
		t.Fatal("a fetched pack with a pinned commit must have a snapshot key")
	}
	if k2, _ := snapshotKey(gitStageRequest(t, fastPathSource(t), filepath.Join(t.TempDir(), "e"))); k2 != k1 {
		t.Fatal("the key depends on the tree's location, so it must read the tree")
	}

	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	t.Cleanup(func() { removeReadOnlyTree(o.snapshotDir) })
	src := fastPathSource(t)
	if _, err := o.snapshotStage(gitStageRequest(t, src, filepath.Join(t.TempDir(), "first"))); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	if _, err := o.snapshotStage(gitStageRequest(t, src, filepath.Join(t.TempDir(), "second"))); err != nil {
		t.Fatalf("a relaunch of an unchanged immutable pack must hit without its tree: %v", err)
	}
	if o.fastPath.hit != 1 || o.fastPath.miss != 1 {
		t.Errorf("hit=%d miss=%d, want one hit after one miss", o.fastPath.hit, o.fastPath.miss)
	}
}

// TestLocalTreeFingerprintInvalidatesOnAddAndDelete pins fail-closed local packs: a file added to or
// removed from the pack's subdir forces a new fingerprint, as an in-place edit does.
func TestLocalTreeFingerprintInvalidatesOnAddAndDelete(t *testing.T) {
	root := fastPathSource(t)
	base, ok := localTreeFingerprint(root, "file://"+root, "")
	if !ok {
		t.Fatal("a plain local pack must fingerprint")
	}
	added := filepath.Join(root, "sub", "new.txt")
	if err := os.WriteFile(added, []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	afterAdd, ok := localTreeFingerprint(root, "file://"+root, "")
	if !ok || afterAdd == base {
		t.Fatal("a file added under the pack did not force a new fingerprint")
	}
	if err := os.Remove(added); err != nil {
		t.Fatal(err)
	}
	if afterDel, ok := localTreeFingerprint(root, "file://"+root, ""); !ok || afterDel == afterAdd {
		t.Fatal("a file deleted from the pack did not force a new fingerprint")
	}
	if err := os.Remove(filepath.Join(root, "sub", "a.txt")); err != nil {
		t.Fatal(err)
	}
	if after, ok := localTreeFingerprint(root, "file://"+root, ""); !ok || after == base {
		t.Fatal("deleting an original pack file did not force a new fingerprint")
	}
}

// rewriteSnapshotMeta opens a stored snapshot (read-only on disk) and replaces its sidecar with edit
// applied, so a test can hand a hit a missing or corrupt manifest.
func rewriteSnapshotMeta(t *testing.T, snap string, edit func(*snapshotMeta)) {
	t.Helper()
	_ = filepath.WalkDir(snap, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
	metaPath := filepath.Join(snap, snapshotMetaFile)
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta snapshotMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	edit(&meta)
	out, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// storeFastPathSnapshot stages a fixture through a miss and returns the snapshot's path.
func storeFastPathSnapshot(t *testing.T, o *Options, src string) string {
	t.Helper()
	if _, err := o.snapshotStage(gitStageRequest(t, src, filepath.Join(t.TempDir(), "miss", "fp"))); err != nil {
		t.Fatal(err)
	}
	snaps, _ := os.ReadDir(o.snapshotDir)
	if len(snaps) != 1 {
		t.Fatalf("want one snapshot, got %v", snaps)
	}
	snap := filepath.Join(o.snapshotDir, snaps[0].Name())
	t.Cleanup(func() { removeReadOnlyTree(o.snapshotDir) })
	return snap
}

func TestPackFastPathManifestHitRecreatesTheTreeFromTheManifest(t *testing.T) {
	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	src := fastPathSource(t)
	// packstage stages a followed link as the file it points at, so the manifest records a file.
	if err := os.Symlink("a.txt", filepath.Join(src, "sub", "alias")); err != nil {
		t.Fatal(err)
	}
	snap := storeFastPathSnapshot(t, o, src)

	raw, err := os.ReadFile(filepath.Join(snap, snapshotMetaFile))
	if err != nil {
		t.Fatal(err)
	}
	var meta snapshotMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, e := range meta.Manifest {
		kinds[e.Path] = e.Kind
	}
	if kinds["sub"] != snapshotKindDir || kinds["sub/a.txt"] != snapshotKindFile || kinds["sub/alias"] != snapshotKindFile {
		t.Fatalf("manifest kinds %v, want sub dir and a.txt and alias files", kinds)
	}

	dest := filepath.Join(t.TempDir(), "hit", "fp")
	if _, err := o.snapshotStage(gitStageRequest(t, src, dest)); err != nil {
		t.Fatal(err)
	}
	if o.fastPath.hit != 1 {
		t.Fatalf("hit=%d, want the manifest hit", o.fastPath.hit)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "sub", "alias")); err != nil || string(got) != "a\n" {
		t.Errorf("alias = %q, %v; want the staged a.txt bytes", got, err)
	}
	a1, _ := os.Stat(filepath.Join(snap, snapshotTreeDir, "sub", "a.txt"))
	a2, _ := os.Stat(filepath.Join(dest, "sub", "a.txt"))
	if !os.SameFile(a1, a2) {
		t.Errorf("manifest hit copied a.txt instead of hardlinking it")
	}
	stored, ok := snapshotDigests.Load(dest)
	if !ok || stored.(packTreeDigestEntry).ContentDigest != meta.Digest.ContentDigest {
		t.Errorf("hit recorded digest %v, want the snapshot's %s", stored, meta.Digest.ContentDigest)
	}
}

func TestPackFastPathManifestMissingOrCorruptFallsBackToTheWalk(t *testing.T) {
	cases := map[string]func(*snapshotMeta){
		"missing": func(m *snapshotMeta) { m.Manifest = nil },
		"escaping path": func(m *snapshotMeta) {
			m.Manifest = []snapshotEntry{{Path: "../escape", Kind: snapshotKindFile}}
		},
		"entry beneath a link": func(m *snapshotMeta) {
			m.Manifest = []snapshotEntry{
				{Path: "sub", Kind: snapshotKindLink, Target: "/"},
				{Path: "sub/a.txt", Kind: snapshotKindFile},
			}
		},
		"unknown kind": func(m *snapshotMeta) {
			m.Manifest = []snapshotEntry{{Path: "sub", Kind: "socket"}}
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
			src := fastPathSource(t)
			snap := storeFastPathSnapshot(t, o, src)
			rewriteSnapshotMeta(t, snap, edit)

			dest := filepath.Join(t.TempDir(), "hit", "fp")
			if _, err := o.snapshotStage(gitStageRequest(t, src, dest)); err != nil {
				t.Fatal(err)
			}
			if o.fastPath.hit != 1 {
				t.Fatalf("hit=%d, want the walk to serve the hit", o.fastPath.hit)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "escape")); err == nil {
				t.Errorf("a corrupt manifest wrote outside the launch tree")
			}
			a1, _ := os.Stat(filepath.Join(snap, snapshotTreeDir, "sub", "a.txt"))
			a2, err := os.Stat(filepath.Join(dest, "sub", "a.txt"))
			if err != nil || !os.SameFile(a1, a2) {
				t.Errorf("walk fallback did not hardlink sub/a.txt: %v", err)
			}
		})
	}
}

// v1SnapshotKey is the launch-snapshot key as it was BEFORE packSnapshotFormat existed: the same
// parts snapshotKey hashes, without the leading format. A snapshot stored under it predates
// repo-relative sources, so it never staged a .yolo-repo-sources/ tree.
func v1SnapshotKey(req config.StageRequest) string {
	parts := []string{"git", req.Entry.Source, req.Commit, req.Entry.Subdir,
		"only", strings.Join(req.Entry.Only, "\x01"),
		"exclude", strings.Join(req.Entry.Exclude, "\x01"), fmt.Sprint(req.Spec.FollowSymlinks)}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// A launch snapshot written before the v2 upgrade is never served for a fetched pack that reads a
// repo-relative source: the lookup misses it and the staged pack carries .yolo-repo-sources/.
func TestSnapshotUpgradeMissesAPreUpgradeRepoSourceEntry(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	src := filepath.Join(base, "src")
	for path, body := range map[string]string{
		filepath.Join(repo, "shared", "rules", "a.md"): "rules\n",
		filepath.Join(src, "pack.toml"): `name = "fp"
description = "fp"

[[files]]
from = "//shared/rules"
to = "pi/rules"
`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sources := packload.PlanRepoSourcesFromRoot(src)
	o := &Options{snapshotDir: filepath.Join(base, "snaps")}
	req := gitStageRequest(t, src, filepath.Join(base, "dest", "fp"))
	req.Spec.RepoRoot = repo
	req.Spec.RepoSources = sources

	// The pre-upgrade entry: the tree holds the pack's own files and no .yolo-repo-sources/.
	old := filepath.Join(o.snapshotDir, v1SnapshotKey(req))
	if err := os.MkdirAll(filepath.Join(old, snapshotTreeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, snapshotTreeDir, "pack.toml"), []byte("name = \"fp\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(snapshotMeta{})
	if err := os.WriteFile(filepath.Join(old, snapshotMetaFile), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeReadOnlyTree(o.snapshotDir) })

	if _, err := o.snapshotStage(req); err != nil {
		t.Fatal(err)
	}
	if o.fastPath.hit != 0 || o.fastPath.miss != 1 {
		t.Fatalf("upgrade: hit=%d miss=%d, want the v1 entry missed", o.fastPath.hit, o.fastPath.miss)
	}
	if _, err := os.Stat(filepath.Join(req.Spec.Dest, ".yolo-repo-sources", "shared", "rules", "a.md")); err != nil {
		t.Errorf("staged pack lacks its repo-relative source after the upgrade: %v", err)
	}
	// The fresh stage is stored under the versioned key, which is the entry a later launch reuses.
	versioned := strings.Join([]string{packSnapshotFormat, "git", req.Entry.Source, req.Commit, req.Entry.Subdir,
		"only", "", "exclude", "", "false", snapshotDigestFormat}, "\x00")
	sum := sha256.Sum256([]byte(versioned))
	if _, err := os.Stat(filepath.Join(o.snapshotDir, hex.EncodeToString(sum[:]), snapshotMetaFile)); err != nil {
		t.Errorf("fresh stage not stored under %s: %v", packSnapshotFormat, err)
	}
}
