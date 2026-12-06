package capturegc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

func admitSnapshotEntry(t *testing.T, s *capture.Store, id, bin, content string, receiptTime time.Time) *capture.Entry {
	t.Helper()
	staged, err := s.Stage(id)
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
	manifestBytes := []byte(fmt.Sprintf(
		`{"schema":1,"home":"/home/agent","platform":"linux/amd64","refScan":"full","relocatable":true,"entries":[{"path":"bin","kind":"dir"},{"path":"bin/%s","kind":"file","size":%d}]}`,
		bin, len(content),
	))
	if err := os.WriteFile(capture.ManifestPath(out), manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	entry, pub, err := s.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	receiptLine := fmt.Sprintf(
		`{"schema":1,"kind":"capture","bin":%q,"declared":"https://example.com","resolved":%q,"sha256":%q,"bytes":%d,"path":%q,"platform":"linux/amd64","act":"record","time":%q}`+"\n",
		bin, entry.Key, capture.DigestHash(entry.Digest), len(content), entry.Root, receiptTime.UTC().Format("2006-01-02T15:04:05Z"),
	)
	if err := os.WriteFile(capture.ReceiptsPath(entry.Root), []byte(receiptLine), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestMeasureBackfillsMissingUseFromMarkerMtimeForManagedEntriesOnly(t *testing.T) {
	s := &capture.Store{Dir: t.TempDir()}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	receiptTime := now.Add(-60 * 24 * time.Hour)
	markerTime := now.Add(-10 * 24 * time.Hour) // older than 7d superseded comfort window, distinct from receiptTime

	// Superseded managed entry with missing gc/use/<key>.json.
	oldEntry := admitSnapshotEntry(t, s, "old", "tool", "old-payload", receiptTime)
	useFile := filepath.Join(s.AutoDir(), "gc", "use", oldEntry.Key+".json")
	if err := os.Remove(useFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(oldEntry.Root, ".yolo-capture-complete"), markerTime, markerTime); err != nil {
		t.Fatal(err)
	}

	// Current winner for the same (bin, platform).
	newEntry := admitSnapshotEntry(t, s, "new", "tool", "new-payload", now.Add(-time.Hour))

	// Legacy entry with missing gc/use/<key>.json must remain conservative.
	legacyEntry := admitSnapshotEntry(t, s, "legacy", "other", "legacy-payload", receiptTime)
	if err := os.Remove(filepath.Join(s.AutoDir(), "gc", "use", legacyEntry.Key+".json")); err != nil {
		t.Fatal(err)
	}
	legacyDest := s.LegacyEntryDir(legacyEntry.Key)
	if err := os.MkdirAll(filepath.Dir(legacyDest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(legacyEntry.Root, legacyDest); err != nil {
		t.Fatal(err)
	}

	snap, err := Measure(s)
	if err != nil {
		t.Fatal(err)
	}
	// Measure must remain read-only: gc/use/<oldEntry.Key>.json must still not exist.
	if _, err := os.Stat(useFile); !os.IsNotExist(err) {
		t.Fatalf("Measure must not write %s, got err=%v", useFile, err)
	}

	byKey := map[string]storegc.Entry{}
	for _, e := range snap.Entries {
		byKey[e.Key] = e
	}
	gotOld, ok := byKey[oldEntry.Key]
	if !ok {
		t.Fatalf("missing oldEntry %s from snapshot", oldEntry.Key)
	}
	if !gotOld.LastUseKnown || !gotOld.LastUse.Equal(markerTime) {
		t.Fatalf("oldEntry LastUse = (%v, %v), want (%v, true)", gotOld.LastUseKnown, gotOld.LastUse, markerTime)
	}
	if !gotOld.Superseded || !gotOld.Reconstructible || gotOld.Kind != storegc.KindComplete {
		t.Fatalf("unexpected oldEntry classification: %+v", gotOld)
	}
	if _, ok := byKey[newEntry.Key]; !ok {
		t.Fatalf("missing newEntry %s from snapshot", newEntry.Key)
	}
	gotLegacy, ok := byKey[legacyEntry.Key]
	if !ok {
		t.Fatalf("missing legacyEntry %s from snapshot", legacyEntry.Key)
	}
	if gotLegacy.Kind != storegc.KindLegacy || gotLegacy.LastUseKnown || gotLegacy.Reconstructible {
		t.Fatalf("legacy entry must remain conservative: %+v", gotLegacy)
	}

	// Superseded managed entry is eligible for normal LRU eviction, not stuck in ProtectedBytes
	// (only the legacy entry contributes to ProtectedBytes).
	plan := storegc.PlanPass(snap, storegc.DefaultPolicy(), now)
	if plan.Accounting.ProtectedBytes != gotLegacy.Size.Bytes {
		t.Fatalf("expected ProtectedBytes == legacy (%d), got %d", gotLegacy.Size.Bytes, plan.Accounting.ProtectedBytes)
	}
	var retiredOld bool
	for _, a := range plan.Actions {
		if a.Kind == storegc.ActionRetire && a.Key == oldEntry.Key {
			retiredOld = true
		}
		if a.Key == legacyEntry.Key {
			t.Fatalf("legacy entry must never be planned for retirement: %+v", a)
		}
	}
	if !retiredOld {
		t.Fatalf("expected superseded managed entry %s to be planned for LRU eviction, got actions=%+v", oldEntry.Key, plan.Actions)
	}
}
