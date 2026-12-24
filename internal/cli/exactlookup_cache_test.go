package cli

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

func TestExactLookupScanCacheScansOnceAcrossMultipleMissesAndHits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: t.TempDir()}
	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	builtA := fbdAdmit(t, store, "builtA", "", forkBuildMarkSource, "c1", "rcp1", "linux/amd64", t0)
	builtB := fbdAdmit(t, store, "builtB", "", "git+https://example.invalid/b?ref=main", "c2", "rcp2", "linux/amd64", t0)
	// Swap toolB's bin name in its record? Wait: fbdAdmit uses bin="tool".
	// Use distinct sources so both entries are distinct programs.
	if builtA.Key == builtB.Key {
		t.Fatal("expected distinct entry keys")
	}

	scans := 0
	origScan := forkBuildScanFunc
	forkBuildScanFunc = func(s *capture.Store, read capture.Records) ([]capture.Scanned, error) {
		scans++
		return origScan(s, read)
	}
	t.Cleanup(func() { forkBuildScanFunc = origScan })

	var cache forkBuildScanCache

	// 1. Missing program -> triggers the single store scan.
	_, _, cached, err := resolveForkBuildMarkedWithCache(store, &cache, "tool", "linux/amd64", "git+https://example.invalid/missing?ref=main", "c1", "rcp1")
	var missErr *forkBuildMissError
	if !errors.As(err, &missErr) || missErr.kind != forkBuildMissNoPrior || cached {
		t.Fatalf("missing program: got cached=%v err=%v", cached, err)
	}
	if scans != 1 {
		t.Fatalf("after first miss: scans=%d, want 1", scans)
	}

	// 2. Wrong revision -> reuses the cached scan.
	_, _, cached, err = resolveForkBuildMarkedWithCache(store, &cache, "tool", "linux/amd64", forkBuildMarkSource, "c99", "rcp1")
	if !errors.As(err, &missErr) || missErr.kind != forkBuildMissRevision || cached {
		t.Fatalf("wrong revision: got cached=%v err=%v", cached, err)
	}
	if scans != 1 {
		t.Fatalf("after revision miss: scans=%d, want 1", scans)
	}

	// 3. Wrong recipe -> reuses the cached scan.
	_, _, cached, err = resolveForkBuildMarkedWithCache(store, &cache, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp99")
	if !errors.As(err, &missErr) || missErr.kind != forkBuildMissRecipe || cached {
		t.Fatalf("wrong recipe: got cached=%v err=%v", cached, err)
	}
	if scans != 1 {
		t.Fatalf("after recipe miss: scans=%d, want 1", scans)
	}

	// 4. Exact hit on builtB -> reuses the cached scan.
	entry, _, cached, err := resolveForkBuildMarkedWithCache(store, &cache, "tool", "linux/amd64", "git+https://example.invalid/b?ref=main", "c2", "rcp2")
	if err != nil || cached || entry.Key != builtB.Key {
		t.Fatalf("exact hit: got entry=%v cached=%v err=%v", entry, cached, err)
	}
	if scans != 1 {
		t.Fatalf("after exact hit: scans=%d, want 1", scans)
	}
}

func TestExactLookupScanCacheSkipsScanWhenAllMarksHit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: t.TempDir()}
	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	built := fbdAdmit(t, store, "built", "", forkBuildMarkSource, "c1", "rcp", "linux/amd64", t0)

	if _, _, _, err := resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp"); err != nil {
		t.Fatal(err)
	}

	scans := 0
	origScan := forkBuildScanFunc
	forkBuildScanFunc = func(s *capture.Store, read capture.Records) ([]capture.Scanned, error) {
		scans++
		return origScan(s, read)
	}
	t.Cleanup(func() { forkBuildScanFunc = origScan })

	var cache forkBuildScanCache
	entry, _, cached, err := resolveForkBuildMarkedWithCache(store, &cache, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp")
	if err != nil || !cached || entry.Key != built.Key {
		t.Fatalf("marked hit: got entry=%v cached=%v err=%v", entry, cached, err)
	}
	if scans != 0 {
		t.Fatalf("marked hit must not scan store: scans=%d", scans)
	}
}

func TestAddForkKeysSharesScanCacheAcrossMultipleMisses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	scans := 0
	origScan := forkBuildScanFunc
	forkBuildScanFunc = func(s *capture.Store, read capture.Records) ([]capture.Scanned, error) {
		scans++
		return origScan(s, read)
	}
	t.Cleanup(func() { forkBuildScanFunc = origScan })

	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 3, 1, nil)
	req := run.ForkBuildRequest{
		Platform: "linux/amd64",
		Runtime:  "podman",
		Pins: []packload.ForkPin{
			{Fork: packload.Fork{Pack: "p1", Bin: "b1", Source: "git+https://example.invalid/1?ref=main", Build: "echo 1"}, Commit: "c1"},
			{Fork: packload.Fork{Pack: "p2", Bin: "b2", Source: "git+https://example.invalid/2?ref=main", Build: "echo 2"}, Commit: "c2"},
			{Fork: packload.Fork{Pack: "p3", Bin: "b3", Source: "git+https://example.invalid/3?ref=main", Build: "echo 3"}, Commit: "c3"},
		},
	}
	addForkKeys(pool, req, false, func(string, entrypoint.ForkDelivery) {})
	if scans != 1 {
		t.Fatalf("addForkKeys with 3 missing plain forks ran %d store scans, want 1", scans)
	}
}
