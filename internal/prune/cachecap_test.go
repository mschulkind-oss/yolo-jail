package prune

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sizedTree writes each rel as size bytes, dated ageDays back, under root.
func sizedTree(t *testing.T, root string, size int, ageDays int, rels ...string) {
	t.Helper()
	when := time.Now().Add(-time.Duration(ageDays) * 24 * time.Hour)
	for _, rel := range rels {
		p := filepath.Join(root, filepath.FromSlash(rel))
		must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		must(t, os.WriteFile(p, make([]byte, size), 0o600))
		must(t, os.Chtimes(p, when, when))
	}
}

// TestTheSizeCapEvictsOldestFirstDownToTheTarget: over the high-water mark, the pass removes the
// least recently modified files until the allowlisted total is at or under the target, and it
// keeps the newest files. Ages here are all under the 30-day cutoff, so this is the cap alone.
func TestTheSizeCapEvictsOldestFirstDownToTheTarget(t *testing.T) {
	root := t.TempDir()
	// 4 files of 100 bytes = 400 bytes; high 300, target 150: remove the 3 oldest (300 bytes) to reach 100.
	sizedTree(t, root, 100, 5, "uv/a/oldest")
	sizedTree(t, root, 100, 4, "uv/a/older")
	sizedTree(t, root, 100, 3, "uv/a/old")
	sizedTree(t, root, 100, 1, "uv/a/newest")

	res := PurgeCacheToSize(root, []string{"uv"}, nil, 300, 150, true, nil, time.Time{})
	if !res.Evicted || res.Total != 400 || res.Files != 3 || res.Bytes != 300 {
		t.Fatalf("evicted=%v total=%d files=%d bytes=%d, want evicted total=400 files=3 bytes=300", res.Evicted, res.Total, res.Files, res.Bytes)
	}
	for _, gone := range []string{"uv/a/oldest", "uv/a/older", "uv/a/old"} {
		if present(root, gone) {
			t.Errorf("%s should have been evicted (oldest first)", gone)
		}
	}
	if !present(root, "uv/a/newest") {
		t.Error("the newest file must survive once the target is met")
	}
}

// TestTheSizeCapDoesNothingUnderTheHighWaterMark: a cache at or under the high-water mark is left
// alone whatever its contents; the cap only acts once the total crosses it.
func TestTheSizeCapDoesNothingUnderTheHighWaterMark(t *testing.T) {
	root := t.TempDir()
	sizedTree(t, root, 100, 1, "uv/a/x", "uv/a/y")
	res := PurgeCacheToSize(root, []string{"uv"}, nil, 200, 100, true, nil, time.Time{})
	if res.Evicted || res.Files != 0 {
		t.Fatalf("evicted=%v files=%d at total=%d under high=200; want nothing", res.Evicted, res.Files, res.Total)
	}
	if !present(root, "uv/a/x") || !present(root, "uv/a/y") {
		t.Error("a cache under the cap lost a file")
	}
}

// TestTheSizeCapHoldsCredentialsAndLocks: a held file counts toward the total but is never the
// thing removed, however old it is. The aged plain file beside it is the one that goes.
func TestTheSizeCapHoldsCredentialsAndLocks(t *testing.T) {
	root := t.TempDir()
	// npm/_authToken.json is held (name contains "auth"/"token"); it is the oldest file of all.
	sizedTree(t, root, 100, 40, "npm/_authToken.json")
	sizedTree(t, root, 100, 1, "npm/pkg/plain")
	res := PurgeCacheToSize(root, []string{"npm"}, nil, 150, 50, true, nil, time.Time{})
	if !present(root, "npm/_authToken.json") {
		t.Fatal("a held credential was evicted by the size cap")
	}
	if present(root, "npm/pkg/plain") {
		t.Error("the plain file should have been evicted to reach the target")
	}
	if res.Files != 1 {
		t.Errorf("files=%d, want 1 (the held file is never a candidate)", res.Files)
	}
}

// TestTheSizeCapNeverSweepsAdHocTopLevelDirs is the pin for "arbitrary top-level dirs under cache/
// outside the allowlist are never swept": with the cache over the cap, an unlisted dir full of old
// files is untouched, because the pass reads only the subdirs it is given.
func TestTheSizeCapNeverSweepsAdHocTopLevelDirs(t *testing.T) {
	root := t.TempDir()
	sizedTree(t, root, 100, 40, "adhoc-tool/big", "adhoc-tool/bigger")
	sizedTree(t, root, 100, 1, "uv/a/x")
	res := PurgeCacheToSize(root, []string{"uv"}, nil, 50, 0, true, nil, time.Time{})
	if !present(root, "adhoc-tool/big") || !present(root, "adhoc-tool/bigger") {
		t.Fatal("an unlisted top-level cache dir was swept by the size cap")
	}
	if res.Total != 100 {
		t.Errorf("total=%d, want 100: only the allowlisted subdir is measured", res.Total)
	}
}

// TestTheSizeCapNeverSweepsForbiddenSubdirs: a cachePurgeForbidden subdir is refused even when it is
// named in subdirs, the same as the age purge refuses it.
func TestTheSizeCapNeverSweepsForbiddenSubdirs(t *testing.T) {
	root := t.TempDir()
	sizedTree(t, root, 100, 40, "copilot/pkg/x", "copilot/pkg/y")
	res := PurgeCacheToSize(root, []string{"copilot"}, nil, 10, 0, true, nil, time.Time{})
	if !present(root, "copilot/pkg/x") || !present(root, "copilot/pkg/y") {
		t.Fatal("a forbidden subdir was swept")
	}
	if res.Files != 0 {
		t.Errorf("files=%d, want 0", res.Files)
	}
}

// TestTheSizeCapLeavesUnitsWhole: a file inside a cachePurgeUnits unit is counted, but never removed
// one by one; a tool trusts that directory's existence, so the unit goes only by the age cutoff.
func TestTheSizeCapLeavesUnitsWhole(t *testing.T) {
	root := t.TempDir()
	sizedTree(t, root, 100, 1, "uv/archive-v0/pkg/member")
	res := PurgeCacheToSize(root, []string{"uv"}, nil, 50, 0, true, nil, time.Time{})
	if !present(root, "uv/archive-v0/pkg/member") {
		t.Fatal("a file inside a unit was removed one by one by the size cap")
	}
	if res.Files != 0 || res.Total != 100 {
		t.Errorf("files=%d total=%d, want 0 and 100", res.Files, res.Total)
	}
}

// TestTheSizeCapDryRunMovesNothing: a dry run reports what it would evict and removes none of it.
func TestTheSizeCapDryRunMovesNothing(t *testing.T) {
	root := t.TempDir()
	sizedTree(t, root, 100, 1, "uv/a/x", "uv/a/y")
	res := PurgeCacheToSize(root, []string{"uv"}, nil, 100, 50, false, nil, time.Time{})
	if !res.Evicted || res.Files != 2 {
		t.Fatalf("dry run evicted=%v files=%d, want the plan of 2 files (200 bytes to a 50-byte target)", res.Evicted, res.Files)
	}
	if !present(root, "uv/a/x") || !present(root, "uv/a/y") {
		t.Error("a dry run removed a file")
	}
}

// TestTheSizeCapStopsAtItsDeadlineAndRemovesNothingPast: a pass whose deadline has passed reports
// itself partial and removes nothing, since it cannot know which files are oldest across a partial census.
func TestTheSizeCapStopsAtItsDeadlineAndRemovesNothingPast(t *testing.T) {
	root := t.TempDir()
	sizedTree(t, root, 100, 1, "uv/a/x", "uv/a/y")
	res := PurgeCacheToSize(root, []string{"uv"}, nil, 50, 0, true, nil, time.Now().Add(-time.Hour))
	if !res.Partial {
		t.Fatal("a pass past its deadline must report partial")
	}
	if res.Files != 0 || !present(root, "uv/a/x") || !present(root, "uv/a/y") {
		t.Error("a partial pass removed a file")
	}
}

// TestYoloPruneApplyCapsTheSharedCacheBySize pins the `yolo prune --apply` wiring of the cap: the
// same allowlisted walk the launch slot and store-gc run, reached through the command itself.
// The cap is lowered so one aged-but-under-cutoff file tips the total over it.
func TestYoloPruneApplyCapsTheSharedCacheBySize(t *testing.T) {
	o, gs := baseOpts(t)
	o.Apply = true
	o.CacheAge = 30
	origHigh, origTarget := CacheSizeHighBytes, CacheSizeTargetBytes
	CacheSizeHighBytes, CacheSizeTargetBytes = 150, 100
	t.Cleanup(func() { CacheSizeHighBytes, CacheSizeTargetBytes = origHigh, origTarget })

	sizedTree(t, gs, 100, 5, "cache/uv/a/oldest")
	sizedTree(t, gs, 100, 1, "cache/uv/a/newest")
	sizedTree(t, gs, 100, 40, "cache/adhoc-tool/big")

	var buf bytes.Buffer
	o.Out = &buf
	Run(o)

	if present(gs, "cache/uv/a/oldest") {
		t.Errorf("the oldest allowlisted file over the cap should be removed:\n%s", buf.String())
	}
	if !present(gs, "cache/uv/a/newest") {
		t.Errorf("the newest file should survive once the target is met:\n%s", buf.String())
	}
	if !present(gs, "cache/adhoc-tool/big") {
		t.Errorf("an ad-hoc top-level dir under cache/ was swept by prune --apply:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "over the 150 B cap") {
		t.Errorf("missing the size-cap report line:\n%s", buf.String())
	}
}
