package stores

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWriteSnapshotIsAtomicAndReadsBack pins the write shape: the file reads back whole, and no
// temp file is left beside it.
func TestWriteSnapshotIsAtomicAndReadsBack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stores")
	path := SnapshotPath(dir)
	snap := Snapshot{
		Schema:     SnapshotSchema,
		MeasuredAt: time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC),
		Entries: []SnapshotEntry{{Key: "state.cache", Name: "cache", Aggregate: true,
			Sizing: SizingMeasured, Bytes: 9, DeviceID: 3, MeasuredAt: time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)}},
	}
	if err := WriteSnapshot(path, snap); err != nil {
		t.Fatalf("WriteSnapshot: %v", err)
	}
	got, err := ReadSnapshot(path)
	if err != nil {
		t.Fatalf("ReadSnapshot: %v", err)
	}
	if got.Schema != SnapshotSchema || len(got.Entries) != 1 || got.Entries[0].Key != "state.cache" ||
		!got.Entries[0].Aggregate || got.Entries[0].Bytes != 9 {
		t.Errorf("read back %+v", got)
	}
	names, _ := os.ReadDir(dir)
	if len(names) != 1 || names[0].Name() != "latest.json" {
		var left []string
		for _, n := range names {
			left = append(left, n.Name())
		}
		t.Errorf("atomic write left files beside latest.json: %s", strings.Join(left, ", "))
	}
}

// TestRunWritesLatestJSONAndKeepsAggregateRows pins the snapshot's contract when yolo stores
// records: the schema is stamped, state.cache keeps aggregate true so the planner never counts it
// twice, and a leaf row stays false.
//
// MUTATION: drop the Aggregate copy in BuildSnapshot and the aggregate assertion fails.
func TestRunWritesLatestJSONAndKeepsAggregateRows(t *testing.T) {
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, "cache", "npm", "f"), 100)

	if rc := Run(o); rc != 0 {
		t.Fatalf("Run = %d, want 0", rc)
	}
	snap, err := ReadSnapshot(SnapshotPath(o.SamplesDir()))
	if err != nil {
		t.Fatalf("latest.json was not written by a recording run: %v", err)
	}
	if snap.Schema != SnapshotSchema {
		t.Errorf("schema = %q, want %q", snap.Schema, SnapshotSchema)
	}
	byKey := map[string]SnapshotEntry{}
	for _, e := range snap.Entries {
		byKey[e.Key] = e
	}
	if e, ok := byKey["state.cache"]; !ok || !e.Aggregate {
		t.Errorf("state.cache entry = %+v (present %v), want aggregate true", e, ok)
	}
	if e, ok := byKey["cache.npm"]; !ok || e.Aggregate || e.Bytes != 100 {
		t.Errorf("cache.npm entry = %+v (present %v), want a leaf row of 100 bytes", e, ok)
	}
}

// TestSnapshotIsNotWrittenWithNoRecord pins the !NoRecord gate on the snapshot: --no-record must
// leave no latest.json, the same as no sample line.
func TestSnapshotIsNotWrittenWithNoRecord(t *testing.T) {
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, "cache", "npm", "f"), 100)
	o.NoRecord = true

	Run(o)
	if _, err := os.Stat(SnapshotPath(o.SamplesDir())); !os.IsNotExist(err) {
		t.Fatalf("--no-record wrote latest.json (stat err %v)", err)
	}
}

// TestSnapshotLeavesSampleLedgerAlone pins SB-D4: the snapshot is a companion file. The per-store
// sample ledger keeps its own one-line-per-run shape and gains no latest entry.
func TestSnapshotLeavesSampleLedgerAlone(t *testing.T) {
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, "cache", "npm", "f"), 100)

	Run(o)
	samples := ReadSamples(o.SamplesDir(), "cache.npm")
	if len(samples) != 1 {
		t.Fatalf("cache.npm recorded %d samples, want exactly 1", len(samples))
	}
	if _, err := os.Stat(filepath.Join(o.SamplesDir(), "latest.samples")); !os.IsNotExist(err) {
		t.Errorf("the snapshot must not masquerade as a sample ledger: %v", err)
	}
}

// TestWriteSnapshotReplacesTheFileInsteadOfWritingIntoIt pins the atomic part of the write. A
// reader holding the old file open must keep seeing the old snapshot after a second write, which
// only a temp-file-and-rename gives. An in-place write (os.WriteFile) changes what the open
// handle reads, so this fails for that shape.
func TestWriteSnapshotReplacesTheFileInsteadOfWritingIntoIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stores")
	path := SnapshotPath(dir)
	at := time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)
	snapOf := func(bytes int64) Snapshot {
		return Snapshot{Schema: SnapshotSchema, MeasuredAt: at,
			Entries: []SnapshotEntry{{Key: "state.cache", Name: "cache", Sizing: SizingMeasured, Bytes: bytes, MeasuredAt: at}}}
	}
	if err := WriteSnapshot(path, snapOf(9)); err != nil {
		t.Fatalf("first WriteSnapshot: %v", err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	if err := WriteSnapshot(path, snapOf(42)); err != nil {
		t.Fatalf("second WriteSnapshot: %v", err)
	}

	var old Snapshot
	if err := json.NewDecoder(held).Decode(&old); err != nil {
		t.Fatalf("decode held handle: %v", err)
	}
	if got := old.Entries[0].Bytes; got != 9 {
		t.Errorf("the file held open now reads %d bytes; a write in place changed it, want the old 9", got)
	}
	cur, err := ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cur.Entries[0].Bytes; got != 42 {
		t.Errorf("path reads %d bytes, want the new 42", got)
	}
}

// TestBuildSnapshotDoesNotRecordADeviceForAPlaceholderPath pins that a row whose Path is not a
// directory (an unresolved host cache alias) gets no device number, since walking up from
// placeholder text would name the current directory's device.
func TestBuildSnapshotDoesNotRecordADeviceForAPlaceholderPath(t *testing.T) {
	rep := Report{Stores: []Store{{Key: "alias.unresolved", Name: "unresolved", Section: SectionAlias,
		Path: "(no host cache directory resolved)"}}}
	probed := false
	snap := BuildSnapshot(rep, func(string) uint64 { probed = true; return 77 })
	if probed || snap.Entries[0].DeviceID != 0 {
		t.Errorf("device = %d (probed %v) for a placeholder path; want none", snap.Entries[0].DeviceID, probed)
	}
}
