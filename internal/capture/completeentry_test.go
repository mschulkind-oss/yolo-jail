package capture

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// An entry is reusable only when its completion marker AND a non-empty, well-formed manifest are
// both present. A marker alone is what a crash or a second writer could leave behind; the manifest
// is what every copy and materialize reads, so an entry without a usable one is a cache miss that
// rebuilds cleanly, not a launch that aborts mid-copy.
func TestEntryWithUnusableManifestIsNotReusable(t *testing.T) {
	cases := []struct {
		name          string
		breakManifest func(t *testing.T, manifest string)
	}{
		{"empty manifest", func(t *testing.T, m string) { must(t, os.WriteFile(m, nil, 0o644)) }},
		{"truncated manifest", func(t *testing.T, m string) { must(t, os.WriteFile(m, []byte(`{"schema":`), 0o644)) }},
		{"non-object manifest", func(t *testing.T, m string) { must(t, os.WriteFile(m, []byte(`[]`), 0o644)) }},
		{"missing manifest", func(t *testing.T, m string) { must(t, os.Remove(m)) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Store{Dir: t.TempDir()}
			entry := admitFixture(t, s, "run-1", "BODY\n")
			key := entry.Key
			tc.breakManifest(t, ManifestPath(entry.Root))

			// The marker is still there: that is the state a crash after a torn manifest leaves.
			if _, err := os.Stat(filepath.Join(entry.Root, completeMarker)); err != nil {
				t.Fatalf("fixture must keep its marker: %v", err)
			}
			if _, err := s.Resolve(key); !errors.Is(err, ErrNotCaptured) {
				t.Errorf("Resolve must treat the entry as absent, got %v", err)
			}
			if keys, err := s.EntryKeys(); err != nil || slices.Contains(keys, key) {
				t.Errorf("EntryKeys must not list the unusable entry: keys=%v err=%v", keys, err)
			}
			if (&Entry{Root: entry.Root}).Complete() {
				t.Error("Complete must be false for an entry without a usable manifest")
			}

			// The rebuild: the same bytes admitted again replace the broken entry rather than
			// being treated as a duplicate of it.
			again := admitFixture(t, s, "run-2", "BODY\n")
			if again.Key != key {
				t.Fatalf("identical bytes must land on the same key: %q vs %q", again.Key, key)
			}
			if _, err := s.Resolve(key); err != nil {
				t.Fatalf("the rebuilt entry must resolve: %v", err)
			}
			b, err := os.ReadFile(ManifestPath(again.Root))
			must(t, err)
			if len(b) == 0 {
				t.Error("the rebuilt entry must carry a non-empty manifest")
			}
		})
	}
}

// The manifest is durable BEFORE the marker is written: when the marker write happens, the manifest
// beside it is already a complete, readable document. A crash between the two then leaves an entry
// that reads as absent, never one that reads as complete over a torn manifest.
func TestAdmissionWritesTheManifestBeforeTheMarker(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	var markerWrites int
	var manifestAtMarker error
	s.faults = &storeFaults{writeMeta: func(path string) error {
		if filepath.Base(path) != completeMarker {
			return nil
		}
		markerWrites++
		manifestAtMarker = manifestUsable(filepath.Dir(path))
		return nil
	}}
	entry := admitFixture(t, s, "run-1", "BODY\n")
	if markerWrites != 1 {
		t.Fatalf("the marker must be written exactly once through the metadata seam, got %d", markerWrites)
	}
	if manifestAtMarker != nil {
		t.Errorf("the manifest must be complete before the marker is written: %v", manifestAtMarker)
	}
	must(t, manifestUsable(entry.Root))
}

// A failed marker write leaves the entry absent, with its manifest intact for the redo to replace.
func TestFailedMarkerWriteLeavesTheEntryAbsent(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	s.faults = &storeFaults{writeMeta: func(path string) error {
		if filepath.Base(path) == completeMarker {
			return errors.New("simulated crash before the marker")
		}
		return nil
	}}
	staged, err := s.Stage("run-1")
	must(t, err)
	tree := TreeDir(staged)
	must(t, os.MkdirAll(filepath.Join(tree, "bin"), 0o755))
	must(t, os.WriteFile(filepath.Join(tree, "bin", "tool"), []byte("BODY\n"), 0o755))
	must(t, WriteManifest(staged, &Manifest{Schema: ManifestSchema, Entries: []ManifestEntry{}, AbsoluteRefs: []AbsoluteRef{}}))
	key, err := KeyForTree(tree)
	must(t, err)
	if _, err := s.AdmitEntry(staged); err == nil {
		t.Fatal("the admit must fail when the marker write fails")
	}
	if _, rerr := s.Resolve(key); rerr == nil {
		t.Error("an entry whose marker never landed must not resolve")
	}
}

// writeTestManifest writes the smallest manifest an entry needs to be complete: one that decodes.
// Entries staged by a test have no manifest otherwise, and an entry without one reads as absent.
func writeTestManifest(t *testing.T, root string) {
	t.Helper()
	must(t, WriteManifest(root, &Manifest{Schema: ManifestSchema, Entries: []ManifestEntry{}, AbsoluteRefs: []AbsoluteRef{}}))
}
