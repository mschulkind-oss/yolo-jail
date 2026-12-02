package cli

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func admitBuildFixture(t *testing.T, store *capture.Store, id, bin, source, fork, rev, recipe, content string, when time.Time) *capture.Entry {
	t.Helper()
	staged, err := store.Stage(id)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(staged, "out")
	if err := os.MkdirAll(filepath.Join(out, "tree", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "tree", "bin", bin), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &capture.Manifest{
		Schema:   1,
		Home:     "/home/agent",
		Platform: "linux/amd64",
		RefScan:  capture.RefScanFull,
		Entries:  []capture.ManifestEntry{{Path: "bin/" + bin, Kind: capture.KindFile, Size: int64(len(content))}},
	}
	if err := capture.WriteManifest(out, m); err != nil {
		t.Fatal(err)
	}
	entry, pub, err := store.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := entrypoint.BuildReceipt{
		Bin: bin, Source: source, Key: entry.Key, Digest: capture.DigestHash(entry.Digest),
		Bytes: int64(len(content)), Path: entry.Root, Platform: "linux/amd64",
		Revision: rev, Recipe: recipe, Fork: fork, Series: "series1", Tree: "tree1",
		Tag: "v1.0.0", Version: "1.0.0", Act: entrypoint.ReceiptActRecord, Time: when,
	}.Line()
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), line); err != nil {
		t.Fatal(err)
	}
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestCLIPausedProgramAdmissionBeforeAttributionSurvivesRetirement(t *testing.T) {
	store, inputs, artifacts, produce := programAdmissionFixture(t)
	paused := make(chan struct{})
	resume := make(chan struct{})
	var pauseOnce sync.Once
	done := make(chan error, 1)

	go func() {
		_, err := prepareProgramCapture(context.Background(), store, inputs, artifacts, produce, func(commit func() error) error {
			if err := commit(); err != nil {
				return err
			}
			// Pause AFTER commit (completion marker is on disk) and BEFORE AppendReceiptLine!
			pauseOnce.Do(func() {
				close(paused)
				<-resume
			})
			return nil
		})
		done <- err
	}()

	<-paused
	reap, err := capture.PruneSupersededCaptures(store.Dir, capturerecords.Read, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("paused admission before attribution was reaped: %+v", reap.Entries)
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatalf("prepareProgramCapture failed: %v", err)
	}
	selected, err := capture.Select(store, capturerecords.Read)
	if err != nil || len(selected) != 1 {
		t.Fatalf("expected admitted program to be selectable, got (%v, %v)", selected, err)
	}
}

func TestCLIGoodBuildRecoverySurvivesConcurrentRetirement(t *testing.T) {
	store := &capture.Store{Dir: t.TempDir()}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)

	// Older good build under recipe-old, superseded by a newer build under recipe-new.
	oldGood := admitBuildFixture(t, store, "good-old", "pi", "git+https://example.com/pi", "f/pi", "rev1", "recipe-old", "old-bin", t1)
	_ = admitBuildFixture(t, store, "good-new", "pi", "git+https://example.com/pi", "f/pi", "rev2", "recipe-new", "new-bin", t2)

	// Recover the good build under recipe-old; hold the cooperative reader obligation while
	// concurrent retirement runs (simulating recovery before good-build persistence).
	good, ob := recoverGoodBuildGuarded(store, "f/pi", "linux/amd64", "recipe-old", 1)
	if good == nil || good.Entry != oldGood.Key || ob == nil {
		t.Fatalf("recoverGoodBuildGuarded = (%+v, %v), want entry %s", good, ob, oldGood.Key)
	}

	reap, err := capture.PruneSupersededCaptures(store.Dir, capturerecords.Read, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("recovered good build was reaped while obligation held: %+v", reap.Entries)
	}
	if _, err := store.Resolve(oldGood.Key); err != nil {
		t.Fatalf("good build entry missing: %v", err)
	}
	if err := ob.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestCLILazyHandedReadersSurviveConcurrentRetirement(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	store := &capture.Store{Dir: paths.CapturesDirUnder(home)}

	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	handedEntry := admitBuildFixture(t, store, "fork-old", "pi", "git+https://example.com/pi", "", "rev-old", "recipe1", "old-fork", t1)

	// Phase 1: Resolve exact key with reader obligation held BEFORE handed-fork record is written,
	// then a newer build supersedes it.
	entry, _, ob, err := resolveForkBuildGuarded(store, "pi", "linux/amd64", "git+https://example.com/pi", "rev-old", "recipe1")
	if err != nil {
		t.Fatalf("resolveForkBuildGuarded: %v", err)
	}
	if entry.Key != handedEntry.Key {
		t.Fatalf("resolved %s, want %s", entry.Key, handedEntry.Key)
	}
	_ = admitBuildFixture(t, store, "fork-new", "pi", "git+https://example.com/pi", "", "rev-new", "recipe1", "new-fork", t2)

	reap, err := capture.PruneSupersededCapturesWithOptions(context.Background(), store.Dir, capturerecords.Read, true, capture.RetireOptions{
		ProtectedKeys: run.HandedForkKeys,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("exact-resolved entry reaped before handoff: %+v", reap.Entries)
	}

	// Phase 2: Establish lazy handed-fork record on disk, then release the resolution obligation.
	if err := os.MkdirAll(filepath.Join(paths.AgentsDir(), "jail-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	packTree := paths.PackTreeRoot("jail-1")
	if err := os.MkdirAll(packTree, 0o755); err != nil {
		t.Fatal(err)
	}
	handedJSON := `{"schema":1,"forks":{"pi":{"key":"` + handedEntry.Key + `","reason":"pinned"}}}`
	if err := os.WriteFile(filepath.Join(packTree, "pi.forks.json"), []byte(handedJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ob.Release(); err != nil {
		t.Fatal(err)
	}

	// Concurrent retirement with HandedForkKeys must still retain handedEntry!
	reap, err = capture.PruneSupersededCapturesWithOptions(context.Background(), store.Dir, capturerecords.Read, true, capture.RetireOptions{
		ProtectedKeys: run.HandedForkKeys,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("lazy handed entry reaped while jail still handed it: %+v", reap.Entries)
	}
	if _, err := store.Resolve(handedEntry.Key); err != nil {
		t.Fatalf("handed entry missing: %v", err)
	}
}
