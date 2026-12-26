package run

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// TestCapturesAuthorityDrainsBacklogAcrossPasses pins the call site of the captures family: a
// retirement-start budget that runs out with reclaimable work left must report backlog (so the
// one-minute continuation fires) and must not stamp the 24h debounce; a pass that drains the store
// stamps it and reports Done.
func TestCapturesAuthorityDrainsBacklogAcrossPasses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_VERSION", "")
	t.Setenv(autoReapOptOutEnv, "")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store := &capture.Store{Dir: paths.CapturesDir()}

	// seed admits one managed capture whose receipt is at when; an old one is superseded by the
	// recent entry under the GC-D3 7-day window.
	var keys []string
	seed := func(content string, when time.Time) {
		t.Helper()
		staged, err := store.Stage(content)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(staged, "out")
		if err := os.MkdirAll(filepath.Join(out, "tree", "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "tree", "bin", "claude"), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := fmt.Sprintf(`{"schema":1,"home":"/home/agent","platform":"linux/amd64","refScan":"full","relocatable":true,"entries":[{"path":"bin","kind":"dir"},{"path":"bin/claude","kind":"file","size":%d}]}`, len(content))
		if err := os.WriteFile(capture.ManifestPath(out), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		entry, pub, err := store.AdmitEntryWithPublication(context.Background(), out, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		receipt := fmt.Sprintf(`{"schema":1,"kind":"capture","bin":"claude","resolved":%q,"platform":"linux/amd64","act":"record","time":%q}`+"\n",
			entry.Key, when.UTC().Format("2006-01-02T15:04:05Z"))
		if err := os.WriteFile(capture.ReceiptsPath(entry.Root), []byte(receipt), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := pub.Release(); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, entry.Key)
		if when.Before(now.Add(-7 * 24 * time.Hour)) {
			// Verified use falls back to the marker mtime once the use record is gone.
			if err := os.Remove(filepath.Join(store.AutoDir(), "gc", "use", entry.Key+".json")); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(store.AutoEntryDir(entry.Key), ".yolo-capture-complete"), when, when); err != nil {
				t.Fatal(err)
			}
		}
	}
	const superseded = 18 // one more than the 16-start budget
	for i := 0; i < superseded; i++ {
		seed(fmt.Sprintf("old-%02d", i), now.Add(-30*24*time.Hour))
	}
	seed("current", now.Add(-time.Hour))

	o := &Options{
		Workspace:        t.TempDir(),
		Now:              func() time.Time { return now },
		Getenv:           func(string) string { return "" },
		captureFreeSpace: ampleFreeSpace,
	}
	fillDefaults(o)
	stamp := HousekeepingStampPath("captures")
	treesLeft := func() int {
		n := 0
		for _, k := range keys {
			if _, err := os.Stat(capture.TreeDir(store.AutoEntryDir(k))); err == nil {
				n++
			}
		}
		return n
	}

	// First pass: the budget stops at 16 retirements with backlog left.
	first := runStoreGCFamilyIsolated(o.capturesAuthority(), storegc.New(o.Now).NewPass())
	if first.Verdict != storegc.VerdictSkipped || first.Reason != "pass budget spent" {
		t.Fatalf("first pass = %+v, want Skipped \"pass budget spent\" (backlog continuation)", first)
	}
	if _, err := os.Stat(stamp); !os.IsNotExist(err) {
		t.Fatalf("backlog pass stamped the 24h debounce (stat err=%v)", err)
	}
	if left := treesLeft(); left != 3 { // 2 superseded entries plus the current one
		t.Fatalf("after the first pass %d trees remain, want 3", left)
	}

	// Second pass (the continuation): drains the rest and completes the debounce.
	second := runStoreGCFamilyIsolated(o.capturesAuthority(), storegc.New(o.Now).NewPass())
	if second.Verdict != storegc.VerdictDone {
		t.Fatalf("second pass = %+v, want VerdictDone once the backlog is drained", second)
	}
	if _, err := os.Stat(stamp); err != nil {
		t.Fatalf("drained pass did not stamp the 24h debounce: %v", err)
	}
	if left := treesLeft(); left != 1 { // only the current entry
		t.Fatalf("after the second pass %d trees remain, want 1", left)
	}
}
