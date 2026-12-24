package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

const forkBuildMarkSource = "git+https://example.invalid/r?ref=main"

// The first exact lookup scans and marks its answer; the next one with the same inputs is cached.
func TestResolveForkBuildMarkedAnswersTheSecondLookupFromTheMark(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: t.TempDir()}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	built := fbdAdmit(t, store, "built", "", forkBuildMarkSource, "c1", "rcp", "linux/amd64", t0)

	e, _, cached, err := resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp")
	if err != nil || cached || e.Key != built.Key {
		t.Fatalf("first lookup must scan: key=%v cached=%v err=%v", e, cached, err)
	}
	e, _, cached, err = resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp")
	if err != nil || !cached || e.Key != built.Key {
		t.Fatalf("second lookup must be cached: key=%v cached=%v err=%v", e, cached, err)
	}
}

// FBD-D1 under a mark: an admit of a newer build with the same inputs clears the mark, so the
// next lookup scans and answers with the newer entry, never the marked older one.
func TestResolveForkBuildMarkedAdmitClearsTheMarkForTheNewestExactMatch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: t.TempDir()}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	older := fbdAdmit(t, store, "older", "", forkBuildMarkSource, "c1", "rcp", "linux/amd64", t0)
	if _, _, _, err := resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp"); err != nil {
		t.Fatal(err)
	}
	newer := fbdAdmit(t, store, "newer", "", forkBuildMarkSource, "c1", "rcp", "linux/amd64", t0.Add(time.Minute))

	e, _, cached, err := resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp")
	if err != nil || cached {
		t.Fatalf("after an admit the lookup must scan: cached=%v err=%v", cached, err)
	}
	if e.Key != newer.Key || e.Key == older.Key {
		t.Fatalf("newest exact match: got %s, want newer %s (older %s)", e.Key, newer.Key, older.Key)
	}
}

// A marked entry whose root is gone fails open to the full scan, which finds nothing here and says so.
func TestResolveForkBuildMarkedFallsBackWhenTheMarkedRootIsMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: t.TempDir()}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	built := fbdAdmit(t, store, "built", "", forkBuildMarkSource, "c1", "rcp", "linux/amd64", t0)
	if _, _, _, err := resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(built.Root); err != nil {
		t.Fatal(err)
	}

	_, _, cached, err := resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp")
	if cached || err == nil {
		t.Fatalf("a marked entry with no root must not be cached: cached=%v err=%v", cached, err)
	}
}

// A mark file that does not decode is no mark: the lookup scans and answers from the store.
func TestResolveForkBuildMarkedIgnoresACorruptMark(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: t.TempDir()}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	built := fbdAdmit(t, store, "built", "", forkBuildMarkSource, "c1", "rcp", "linux/amd64", t0)
	id := capture.ExactMarkID("tool", "linux/amd64", packsrc.BuildSource(forkBuildMarkSource), "c1", "rcp")
	dir := filepath.Join(store.Dir, "exact-marks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	e, _, cached, err := resolveForkBuildMarked(store, "tool", "linux/amd64", forkBuildMarkSource, "c1", "rcp")
	if err != nil || cached || e.Key != built.Key {
		t.Fatalf("a corrupt mark must scan: key=%v cached=%v err=%v", e, cached, err)
	}
}
