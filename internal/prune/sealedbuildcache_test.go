package prune

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func seedAgedFile(t *testing.T, path string, size int, mode os.FileMode, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), size), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestPurgeSealedBuildCacheAbsentDir(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	for _, root := range []string{"", missing} {
		for _, apply := range []bool{false, true} {
			res := PurgeSealedBuildCache(root, 30, apply, now, nil, time.Time{})
			if res.Bytes != 0 || res.Files != 0 || res.Partial || len(res.Failed) != 0 {
				t.Fatalf("root=%q apply=%v: got %+v, want quiet zero result", root, apply, res)
			}
		}
	}
}

func TestPurgeSealedBuildCacheGoBuildAndNpm(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)
	freshTime := now.Add(-5 * 24 * time.Hour)

	root := t.TempDir()
	outside := t.TempDir()
	outsideTarget := filepath.Join(outside, "host-secret.txt")
	seedAgedFile(t, outsideTarget, 128, 0o644, oldTime)

	oldGoBuild := filepath.Join(root, "go-build", "00", "deadbeef-a")
	freshGoBuild := filepath.Join(root, "go-build", "01", "cafebabe-a")
	lockGoBuild := filepath.Join(root, "go-build", "trim.lock")
	oldNpm := filepath.Join(root, "npm", "_cacache", "content-v2", "sha512", "ab")
	freshNpm := filepath.Join(root, "npm", "_cacache", "index-v5", "cd")
	npxStaleDir := filepath.Join(root, "npm", "_npx", "stalehash")
	npxStaleFile := filepath.Join(npxStaleDir, "package.json")
	npxMixedDir := filepath.Join(root, "npm", "_npx", "mixedhash")
	npxMixedOld := filepath.Join(npxMixedDir, "old.js")
	npxMixedFresh := filepath.Join(npxMixedDir, "fresh.js")

	seedAgedFile(t, oldGoBuild, 100, 0o644, oldTime)
	seedAgedFile(t, freshGoBuild, 200, 0o644, freshTime)
	seedAgedFile(t, lockGoBuild, 50, 0o644, oldTime)
	seedAgedFile(t, oldNpm, 300, 0o644, oldTime)
	seedAgedFile(t, freshNpm, 400, 0o644, freshTime)
	seedAgedFile(t, npxStaleFile, 150, 0o644, oldTime)
	if err := os.Chtimes(npxStaleDir, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	seedAgedFile(t, npxMixedOld, 175, 0o644, oldTime)
	seedAgedFile(t, npxMixedFresh, 225, 0o644, freshTime)
	if err := os.Chtimes(npxMixedDir, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// Symlink inside go-build pointing outside root must never be followed or deleted.
	symlinkPath := filepath.Join(root, "go-build", "escape-link")
	if err := os.Symlink(outsideTarget, symlinkPath); err != nil {
		t.Fatal(err)
	}

	// Dry-run reports exact reclaimable bytes/files without mutating.
	dry := PurgeSealedBuildCache(root, 30, false, now, nil, time.Time{})
	wantBytes := int64(100 + 300 + 150)
	wantFiles := 3
	if dry.Bytes != wantBytes || dry.Files != wantFiles {
		t.Fatalf("dry-run = %d B / %d files, want %d B / %d files", dry.Bytes, dry.Files, wantBytes, wantFiles)
	}
	if _, err := os.Stat(oldGoBuild); err != nil {
		t.Errorf("dry-run deleted %s", oldGoBuild)
	}

	// Guard veto keeps everything when guard returns false.
	veto := Guard(func(recheck func() bool, del func()) bool { return false })
	vetoed := PurgeSealedBuildCache(root, 30, true, now, veto, time.Time{})
	if vetoed.Bytes != 0 || vetoed.Files != 0 {
		t.Fatalf("vetoed = %+v, want 0", vetoed)
	}
	if _, err := os.Stat(oldGoBuild); err != nil {
		t.Errorf("vetoed purge deleted %s", oldGoBuild)
	}

	// Apply removes stale entries and keeps fresh, locked, mixed-unit, and symlinked targets.
	applied := PurgeSealedBuildCache(root, 30, true, now, nil, time.Time{})
	if applied.Bytes != wantBytes || applied.Files != wantFiles {
		t.Fatalf("apply = %d B / %d files, want %d B / %d files", applied.Bytes, applied.Files, wantBytes, wantFiles)
	}
	for _, gone := range []string{oldGoBuild, oldNpm, npxStaleDir} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{freshGoBuild, lockGoBuild, freshNpm, npxMixedOld, npxMixedFresh, outsideTarget} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s should be kept, stat err=%v", kept, err)
		}
	}
}

func TestPurgeSealedBuildCacheGoModDownload(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)
	freshTime := now.Add(-5 * 24 * time.Hour)

	root := t.TempDir()
	dlDir := filepath.Join(root, "go-mod", "cache", "download", "golang.org", "x", "oauth2", "@v")
	oldZip := filepath.Join(dlDir, "v0.20.0.zip")
	oldMod := filepath.Join(dlDir, "v0.20.0.mod")
	freshZip := filepath.Join(dlDir, "v0.21.0.zip")
	lockFile := filepath.Join(dlDir, "v0.20.0.zip.lock")

	seedAgedFile(t, oldZip, 500, 0o444, oldTime)
	seedAgedFile(t, oldMod, 100, 0o444, oldTime)
	seedAgedFile(t, freshZip, 600, 0o444, freshTime)
	seedAgedFile(t, lockFile, 20, 0o644, oldTime)

	// Make parent directory read-only (0555) like Go does, and restore in cleanup so TempDir removes cleanly.
	if err := os.Chmod(dlDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dlDir, 0o755) })

	dry := PurgeSealedBuildCache(root, 30, false, now, nil, time.Time{})
	if dry.Bytes != 600 || dry.Files != 2 {
		t.Fatalf("dry-run = %d B / %d files, want 600 B / 2 files", dry.Bytes, dry.Files)
	}
	st, err := os.Stat(dlDir)
	if err != nil || st.Mode().Perm() != 0o555 {
		t.Fatalf("dry-run mutated permissions on %s: perm=%o err=%v", dlDir, st.Mode().Perm(), err)
	}

	applied := PurgeSealedBuildCache(root, 30, true, now, nil, time.Time{})
	if applied.Bytes != 600 || applied.Files != 2 {
		t.Fatalf("apply = %d B / %d files, want 600 B / 2 files", applied.Bytes, applied.Files)
	}
	for _, gone := range []string{oldZip, oldMod} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{freshZip, lockFile} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s should be kept, stat err=%v", kept, err)
		}
	}
}

func TestPurgeSealedBuildCacheGoModUnits(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)
	freshTime := now.Add(-5 * 24 * time.Hour)

	root := t.TempDir()

	// 1. Stale read-only unpacked module unit (0555 dirs, 0444 files) -> removed whole.
	staleUnit := filepath.Join(root, "go-mod", "github.com", "foo", "bar@v1.2.3")
	staleSub := filepath.Join(staleUnit, "pkg")
	staleFile1 := filepath.Join(staleUnit, "go.mod")
	staleFile2 := filepath.Join(staleSub, "bar.go")
	seedAgedFile(t, staleFile1, 120, 0o444, oldTime)
	seedAgedFile(t, staleFile2, 280, 0o444, oldTime)
	if err := os.Chmod(staleSub, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(staleUnit, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(staleSub, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(staleUnit, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(staleUnit, 0o755)
		_ = os.Chmod(staleSub, 0o755)
	})

	// 2. Mixed unit (old dir, one old file, one fresh file) -> kept WHOLE (even the old file stays).
	mixedUnit := filepath.Join(root, "go-mod", "golang.org", "x", "oauth2@v0.20.0")
	mixedOld := filepath.Join(mixedUnit, "old.go")
	mixedFresh := filepath.Join(mixedUnit, "fresh.go")
	seedAgedFile(t, mixedOld, 150, 0o444, oldTime)
	seedAgedFile(t, mixedFresh, 250, 0o444, freshTime)
	if err := os.Chmod(mixedUnit, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(mixedUnit, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(mixedUnit, 0o755) })

	// 3. Unit with fresh dir mtime and old files -> kept WHOLE.
	freshDirUnit := filepath.Join(root, "go-mod", "gopkg.in", "yaml.v3@v3.0.1")
	freshDirFile := filepath.Join(freshDirUnit, "yaml.go")
	seedAgedFile(t, freshDirFile, 300, 0o444, oldTime)
	if err := os.Chmod(freshDirUnit, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(freshDirUnit, freshTime, freshTime); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(freshDirUnit, 0o755) })

	// 4. Interrupted tombstone from an earlier pass -> removed even with fresh mtime.
	tombUnit := filepath.Join(root, "go-mod", "github.com", "foo", purgeTombstonePrefix+"old@v0.0.1")
	tombFile := filepath.Join(tombUnit, "a.go")
	seedAgedFile(t, tombFile, 80, 0o444, freshTime)
	if err := os.Chmod(tombUnit, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tombUnit, 0o755) })

	// Dry-run: counts staleUnit (400 B, 2 files) + tombUnit (80 B, 1 file), mutates nothing.
	dry := PurgeSealedBuildCache(root, 30, false, now, nil, time.Time{})
	if dry.Bytes != 480 || dry.Files != 3 {
		t.Fatalf("dry-run = %d B / %d files, want 480 B / 3 files", dry.Bytes, dry.Files)
	}
	if _, err := os.Stat(staleFile1); err != nil {
		t.Errorf("dry-run deleted %s", staleFile1)
	}

	// Guard veto keeps staleUnit intact.
	veto := Guard(func(recheck func() bool, del func()) bool { return false })
	if v := PurgeSealedBuildCache(root, 30, true, now, veto, time.Time{}); v.Bytes != 0 || v.Files != 0 {
		t.Fatalf("vetoed = %+v, want 0", v)
	}
	if _, err := os.Stat(staleFile1); err != nil {
		t.Errorf("vetoed deleted %s", staleFile1)
	}

	// Apply removes staleUnit and tombUnit whole, and keeps mixedUnit and freshDirUnit untouched.
	applied := PurgeSealedBuildCache(root, 30, true, now, nil, time.Time{})
	if applied.Bytes != 480 || applied.Files != 3 || len(applied.Failed) != 0 {
		t.Fatalf("apply = %+v, want 480 B / 3 files / 0 failed", applied)
	}
	for _, gone := range []string{staleUnit, tombUnit} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{mixedOld, mixedFresh, freshDirFile} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s should be kept, stat err=%v", kept, err)
		}
	}
}

func TestPurgeSealedBuildCacheDeadline(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)

	root := t.TempDir()
	f := filepath.Join(root, "go-build", "00", "deadbeef")
	seedAgedFile(t, f, 100, 0o644, oldTime)

	origClock := purgeClock
	purgeClock = func() time.Time { return now }
	t.Cleanup(func() { purgeClock = origClock })

	// Deadline already reached -> partial, nothing deleted.
	res := PurgeSealedBuildCache(root, 30, true, now, nil, now.Add(-time.Second))
	if !res.Partial {
		t.Fatalf("expected Partial=true when deadline already passed, got %+v", res)
	}
	if _, err := os.Stat(f); err != nil {
		t.Errorf("partial pass deleted %s", f)
	}
}

func TestPruneRunPurgesSealedBuildCache(t *testing.T) {
	o, gs := baseOpts(t)
	oldTime := o.Now().Add(-60 * 24 * time.Hour)
	freshTime := o.Now().Add(-5 * 24 * time.Hour)

	bcRoot := filepath.Join(gs, paths.SealedBuildCacheLeaf)
	oldGoBuild := filepath.Join(bcRoot, "go-build", "00", "old-artifact")
	freshGoBuild := filepath.Join(bcRoot, "go-build", "01", "fresh-artifact")
	oldModUnit := filepath.Join(bcRoot, "go-mod", "example.com", "mod@v1.0.0")
	oldModFile := filepath.Join(oldModUnit, "mod.go")
	oldNpm := filepath.Join(bcRoot, "npm", "_cacache", "content-v2", "old-npm")

	seedAgedFile(t, oldGoBuild, 1024, 0o644, oldTime)
	seedAgedFile(t, freshGoBuild, 512, 0o644, freshTime)
	seedAgedFile(t, oldModFile, 2048, 0o444, oldTime)
	if err := os.Chmod(oldModUnit, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldModUnit, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(oldModUnit, 0o755) })
	seedAgedFile(t, oldNpm, 1024, 0o644, oldTime)

	// 1. --cache-age 0 skips sealed build cache purge.
	var skipBuf bytes.Buffer
	skipOpts := o
	skipOpts.CacheAge = 0
	skipOpts.Out = &skipBuf
	if code := Run(skipOpts); code != 0 {
		t.Fatalf("Run(CacheAge=0) = %d", code)
	}
	if strings.Contains(skipBuf.String(), "Sealed build cache purge") {
		t.Errorf("CacheAge=0 unexpectedly ran Sealed build cache purge:\n%s", skipBuf.String())
	}

	// 2. Dry-run reports bytes and files without deleting.
	var dryBuf bytes.Buffer
	dryOpts := o
	dryOpts.Out = &dryBuf
	if code := Run(dryOpts); code != 0 {
		t.Fatalf("Run(dry-run) = %d", code)
	}
	if !hasLine(&dryBuf, "Sealed build cache purge  (subdirs=go-build,go-mod,npm,pnpm-store,uv,cargo-registry,cargo-git, age > 30d)") {
		t.Errorf("missing Sealed build cache purge header in dry-run:\n%s", dryBuf.String())
	}
	if !hasLine(&dryBuf, "  would remove: 4.0 KiB across 3 file(s)") {
		t.Errorf("missing dry-run count line:\n%s", dryBuf.String())
	}
	if _, err := os.Stat(oldModFile); err != nil {
		t.Errorf("dry-run deleted %s", oldModFile)
	}

	// 3. JSON report includes sealed_build_cache category.
	var jsonBuf bytes.Buffer
	jsonOpts := o
	jsonOpts.Format = outfmt.JSON
	jsonOpts.Out = &jsonBuf
	if code := Run(jsonOpts); code != 0 {
		t.Fatalf("Run(json) = %d", code)
	}
	var rep Report
	if err := json.Unmarshal(jsonBuf.Bytes(), &rep); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}
	var found *ReportCategory
	for i := range rep.Categories {
		if rep.Categories[i].Name == "sealed_build_cache" {
			found = &rep.Categories[i]
			break
		}
	}
	if found == nil || found.Bytes != 4096 || found.Count != 3 {
		t.Errorf("sealed_build_cache category = %+v, want 4096 bytes / 3 files", found)
	}

	// 4. --apply deletes stale files (including 0555 go-mod unit) and keeps fresh ones.
	var applyBuf bytes.Buffer
	applyOpts := o
	applyOpts.Apply = true
	applyOpts.Out = &applyBuf
	if code := Run(applyOpts); code != 0 {
		t.Fatalf("Run(apply) = %d", code)
	}
	if !hasLine(&applyBuf, "  removed: 4.0 KiB across 3 file(s)") {
		t.Errorf("missing apply count line:\n%s", applyBuf.String())
	}
	for _, gone := range []string{oldGoBuild, oldModUnit, oldNpm} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	if _, err := os.Stat(freshGoBuild); err != nil {
		t.Errorf("fresh file %s should be kept: %v", freshGoBuild, err)
	}
}

func TestPurgeSealedBuildCacheExtraTools(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)
	freshTime := now.Add(-5 * 24 * time.Hour)

	root := t.TempDir()
	oldPnpm := filepath.Join(root, "pnpm-store", "v3", "files", "00", "old-pkg")
	freshPnpm := filepath.Join(root, "pnpm-store", "v3", "files", "01", "fresh-pkg")
	oldUv := filepath.Join(root, "uv", "archive-v0", "old-wheel")
	freshUv := filepath.Join(root, "uv", "archive-v0", "fresh-wheel")
	oldCargoReg := filepath.Join(root, "cargo-registry", "cache", "index.crates.io-abc", "serde-1.0.crate")
	freshCargoReg := filepath.Join(root, "cargo-registry", "cache", "index.crates.io-abc", "tokio-1.0.crate")
	heldPkgCache := filepath.Join(root, "cargo-registry", ".package-cache")
	oldCargoGit := filepath.Join(root, "cargo-git", "db", "my-repo-123", "pack.idx")
	freshCargoGit := filepath.Join(root, "cargo-git", "db", "my-repo-456", "pack.idx")

	seedAgedFile(t, oldPnpm, 100, 0o644, oldTime)
	seedAgedFile(t, freshPnpm, 110, 0o644, freshTime)
	seedAgedFile(t, oldUv, 200, 0o644, oldTime)
	seedAgedFile(t, freshUv, 210, 0o644, freshTime)
	seedAgedFile(t, oldCargoReg, 300, 0o644, oldTime)
	seedAgedFile(t, freshCargoReg, 310, 0o644, freshTime)
	seedAgedFile(t, heldPkgCache, 0, 0o644, oldTime)
	seedAgedFile(t, oldCargoGit, 400, 0o644, oldTime)
	seedAgedFile(t, freshCargoGit, 410, 0o644, freshTime)

	wantBytes := int64(100 + 200 + 300 + 400)
	wantFiles := 4

	dry := PurgeSealedBuildCache(root, 30, false, now, nil, time.Time{})
	if dry.Bytes != wantBytes || dry.Files != wantFiles {
		t.Fatalf("dry-run = %d B / %d files, want %d B / %d files", dry.Bytes, dry.Files, wantBytes, wantFiles)
	}

	applied := PurgeSealedBuildCache(root, 30, true, now, nil, time.Time{})
	if applied.Bytes != wantBytes || applied.Files != wantFiles {
		t.Fatalf("apply = %d B / %d files, want %d B / %d files", applied.Bytes, applied.Files, wantBytes, wantFiles)
	}
	for _, gone := range []string{oldPnpm, oldUv, oldCargoReg, oldCargoGit} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{freshPnpm, freshUv, freshCargoReg, heldPkgCache, freshCargoGit} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s should be kept, stat err=%v", kept, err)
		}
	}
}
