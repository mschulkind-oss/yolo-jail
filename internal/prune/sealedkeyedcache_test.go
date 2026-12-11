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
)

func TestPurgeSealedKeyedCacheAbsentDir(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	for _, root := range []string{"", missing} {
		for _, apply := range []bool{false, true} {
			res := PurgeSealedKeyedCache(root, 30, apply, now, nil, time.Time{})
			if res.Bytes != 0 || res.Files != 0 || res.Partial || len(res.Failed) != 0 {
				t.Fatalf("root=%q apply=%v: got %+v, want quiet zero result", root, apply, res)
			}
		}
	}
}

func TestPurgeSealedKeyedCacheUnitsAndSymlinks(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)
	freshTime := now.Add(-5 * 24 * time.Hour)

	root := t.TempDir()
	outside := t.TempDir()
	outsideTarget := filepath.Join(outside, "host-secret.txt")
	seedAgedFile(t, outsideTarget, 64, 0o644, oldTime)

	// Scope A: one stale snapshot unit + one LRU-refreshed snapshot unit (tar.gz fresh, meta.json old).
	scopeA := filepath.Join(root, "scope-aaaa")
	staleTar := filepath.Join(scopeA, "deadbeef.tar.gz")
	staleMeta := filepath.Join(scopeA, "deadbeef.meta.json")
	lruTar := filepath.Join(scopeA, "cafebabe.tar.gz")
	lruMeta := filepath.Join(scopeA, "cafebabe.meta.json")

	seedAgedFile(t, staleTar, 1000, 0o644, oldTime)
	seedAgedFile(t, staleMeta, 250, 0o644, oldTime)
	seedAgedFile(t, lruTar, 800, 0o644, freshTime)
	seedAgedFile(t, lruMeta, 200, 0o644, oldTime) // meta is old, but tar.gz mtime governs

	// Symlink inside scopeA pointing outside root must never be followed or deleted.
	escapeLink := filepath.Join(scopeA, "escape.tar.gz")
	if err := os.Symlink(outsideTarget, escapeLink); err != nil {
		t.Fatal(err)
	}

	// Scope B: only a stale unit -> scopeB becomes empty and should be removed on apply.
	scopeB := filepath.Join(root, "scope-bbbb")
	staleBTar := filepath.Join(scopeB, "11112222.tar.gz")
	staleBMeta := filepath.Join(scopeB, "11112222.meta.json")
	seedAgedFile(t, staleBTar, 500, 0o644, oldTime)
	seedAgedFile(t, staleBMeta, 100, 0o644, oldTime)

	wantBytes := int64(1000 + 250 + 500 + 100)
	wantFiles := 4

	// Dry-run reports exact bytes/files and leaves everything intact.
	dry := PurgeSealedKeyedCache(root, 30, false, now, nil, time.Time{})
	if dry.Bytes != wantBytes || dry.Files != wantFiles || dry.Partial {
		t.Fatalf("dry-run = %+v, want %d B / %d files", dry, wantBytes, wantFiles)
	}
	for _, p := range []string{staleTar, staleMeta, staleBTar, staleBMeta, scopeB} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("dry-run mutated %s: %v", p, err)
		}
	}

	// Guard veto keeps everything when guard returns false.
	veto := Guard(func(recheck func() bool, del func()) bool { return false })
	vetoed := PurgeSealedKeyedCache(root, 30, true, now, veto, time.Time{})
	if vetoed.Bytes != 0 || vetoed.Files != 0 {
		t.Fatalf("vetoed = %+v, want 0", vetoed)
	}
	if _, err := os.Stat(staleTar); err != nil {
		t.Errorf("vetoed purge deleted %s", staleTar)
	}

	// Guard recheck returning false after initial check also keeps the unit.
	recheckFalse := Guard(func(recheck func() bool, del func()) bool {
		_ = recheck()
		return false
	})
	if r := PurgeSealedKeyedCache(root, 30, true, now, recheckFalse, time.Time{}); r.Bytes != 0 || r.Files != 0 {
		t.Fatalf("recheck-false = %+v, want 0", r)
	}

	// Apply removes stale units, removes empty scopeB, and keeps LRU-refreshed unit, scopeA, and symlink target.
	applied := PurgeSealedKeyedCache(root, 30, true, now, nil, time.Time{})
	if applied.Bytes != wantBytes || applied.Files != wantFiles || applied.Partial {
		t.Fatalf("apply = %+v, want %d B / %d files", applied, wantBytes, wantFiles)
	}
	for _, gone := range []string{staleTar, staleMeta, staleBTar, staleBMeta, scopeB} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{lruTar, lruMeta, scopeA, outsideTarget} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s should be kept, stat err=%v", kept, err)
		}
	}
	if _, err := os.Lstat(escapeLink); err != nil {
		t.Errorf("symlink %s should be kept: %v", escapeLink, err)
	}
}

func TestPurgeSealedKeyedCacheOrphanTmpAndEmptyScopes(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	oldTmpTime := now.Add(-2 * time.Hour)
	freshTmpTime := now.Add(-30 * time.Minute)

	root := t.TempDir()
	scopeTmpOnly := filepath.Join(root, "scope-tmponly")
	oldTmpTar := filepath.Join(scopeTmpOnly, ".tmp.abc.123.456.tar.gz")
	oldTmpMeta := filepath.Join(scopeTmpOnly, ".tmp.abc.123.456.meta.json")
	seedAgedFile(t, oldTmpTar, 300, 0o644, oldTmpTime)
	seedAgedFile(t, oldTmpMeta, 50, 0o644, oldTmpTime)

	scopeFreshTmp := filepath.Join(root, "scope-freshtmp")
	freshTmp := filepath.Join(scopeFreshTmp, ".tmp.def.789.012.tar.gz")
	seedAgedFile(t, freshTmp, 400, 0o644, freshTmpTime)

	scopeAlreadyEmpty := filepath.Join(root, "scope-empty")
	if err := os.MkdirAll(scopeAlreadyEmpty, 0o755); err != nil {
		t.Fatal(err)
	}

	dry := PurgeSealedKeyedCache(root, 30, false, now, nil, time.Time{})
	if dry.Bytes != 350 || dry.Files != 2 {
		t.Fatalf("dry-run = %+v, want 350 B / 2 files", dry)
	}
	if _, err := os.Stat(scopeAlreadyEmpty); err != nil {
		t.Errorf("dry-run removed empty scope dir: %v", err)
	}

	applied := PurgeSealedKeyedCache(root, 30, true, now, nil, time.Time{})
	if applied.Bytes != 350 || applied.Files != 2 {
		t.Fatalf("apply = %+v, want 350 B / 2 files", applied)
	}
	for _, gone := range []string{oldTmpTar, oldTmpMeta, scopeTmpOnly, scopeAlreadyEmpty} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{freshTmp, scopeFreshTmp} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s should be kept: %v", kept, err)
		}
	}
}

func TestPurgeSealedKeyedCacheDeadline(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)

	root := t.TempDir()
	f := filepath.Join(root, "scope-aaaa", "deadbeef.tar.gz")
	seedAgedFile(t, f, 256, 0o644, oldTime)

	// Deadline already in the past: stops immediately and reports Partial=true.
	res := PurgeSealedKeyedCache(root, 30, true, now, nil, now.Add(-time.Second))
	if !res.Partial || res.Bytes != 0 || res.Files != 0 {
		t.Fatalf("expired deadline result = %+v, want Partial=true and 0/0", res)
	}
	if _, err := os.Stat(f); err != nil {
		t.Errorf("partial pass deleted %s", f)
	}
}

func TestPruneRunPurgesSealedKeyedCache(t *testing.T) {
	o, gs := baseOpts(t)
	oldTime := o.Now().Add(-60 * 24 * time.Hour)
	freshTime := o.Now().Add(-5 * 24 * time.Hour)
	oldTmpTime := o.Now().Add(-2 * time.Hour)

	keyedRoot := filepath.Join(gs, "build-cache-keyed")
	scopeA := filepath.Join(keyedRoot, "scope-1111")
	staleTar := filepath.Join(scopeA, "aaaa.tar.gz")
	staleMeta := filepath.Join(scopeA, "aaaa.meta.json")
	freshTar := filepath.Join(scopeA, "bbbb.tar.gz")
	freshMeta := filepath.Join(scopeA, "bbbb.meta.json")
	oldTmp := filepath.Join(scopeA, ".tmp.cccc.1.2.tar.gz")

	seedAgedFile(t, staleTar, 1024, 0o644, oldTime)
	seedAgedFile(t, staleMeta, 512, 0o644, oldTime)
	seedAgedFile(t, freshTar, 256, 0o644, freshTime)
	seedAgedFile(t, freshMeta, 128, 0o644, freshTime)
	seedAgedFile(t, oldTmp, 512, 0o644, oldTmpTime)

	// 1. --cache-age 0 skips sealed keyed build cache purge.
	var skipBuf bytes.Buffer
	skipOpts := o
	skipOpts.CacheAge = 0
	skipOpts.Out = &skipBuf
	if code := Run(skipOpts); code != 0 {
		t.Fatalf("Run(CacheAge=0) = %d", code)
	}
	if strings.Contains(skipBuf.String(), "Sealed keyed build cache purge") {
		t.Errorf("CacheAge=0 unexpectedly ran Sealed keyed build cache purge:\n%s", skipBuf.String())
	}

	// 2. Dry-run reports bytes and files without deleting.
	var dryBuf bytes.Buffer
	dryOpts := o
	dryOpts.Out = &dryBuf
	if code := Run(dryOpts); code != 0 {
		t.Fatalf("Run(dry-run) = %d", code)
	}
	if !hasLine(&dryBuf, "Sealed keyed build cache purge  (age > 30d)") {
		t.Errorf("missing Sealed keyed build cache purge header in dry-run:\n%s", dryBuf.String())
	}
	if !hasLine(&dryBuf, "  would remove: 2.0 KiB across 3 file(s)") {
		t.Errorf("missing dry-run count line:\n%s", dryBuf.String())
	}
	if _, err := os.Stat(staleTar); err != nil {
		t.Errorf("dry-run deleted %s", staleTar)
	}

	// 3. JSON report includes sealed_keyed_cache category.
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
		if rep.Categories[i].Name == "sealed_keyed_cache" {
			found = &rep.Categories[i]
			break
		}
	}
	if found == nil || found.Bytes != 2048 || found.Count != 3 {
		t.Errorf("sealed_keyed_cache category = %+v, want 2048 bytes / 3 files", found)
	}

	// 4. --apply deletes stale unit + old tmp file and keeps fresh unit.
	var applyBuf bytes.Buffer
	applyOpts := o
	applyOpts.Apply = true
	applyOpts.Out = &applyBuf
	if code := Run(applyOpts); code != 0 {
		t.Fatalf("Run(apply) = %d", code)
	}
	if !hasLine(&applyBuf, "  removed: 2.0 KiB across 3 file(s)") {
		t.Errorf("missing apply count line:\n%s", applyBuf.String())
	}
	for _, gone := range []string{staleTar, staleMeta, oldTmp} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{freshTar, freshMeta} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("fresh file %s should be kept: %v", kept, err)
		}
	}
}
