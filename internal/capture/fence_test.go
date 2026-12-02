package capture

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func admitAutoFixture(t *testing.T, s *Store, id, bin, content string, when time.Time) (*Entry, []byte, []byte) {
	t.Helper()
	staged, err := s.Stage(id)
	must(t, err)
	out := filepath.Join(staged, "out")
	must(t, os.MkdirAll(filepath.Join(out, "tree", "bin"), 0o755))
	must(t, os.WriteFile(filepath.Join(out, "tree", "bin", bin), []byte(content), 0o755))
	manifestBytes := []byte(fmt.Sprintf(`{"schema":1,"home":"/home/agent","platform":"linux/amd64","refScan":"symlink-targets+file-content","relocatable":true,"entries":[{"path":"bin","kind":"dir"},{"path":"bin/%s","kind":"file","size":%d}]}`, bin, len(content)))
	must(t, os.WriteFile(ManifestPath(out), manifestBytes, 0o644))

	entry, pub, err := s.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	must(t, err)
	receiptLine := fmt.Sprintf(`{"schema":1,"kind":"capture","bin":%q,"declared":"https://example.com","resolved":%q,"sha256":"%s","bytes":%d,"path":%q,"platform":"linux/amd64","act":"record","time":%q}`+"\n",
		bin, entry.Key, DigestHash(entry.Digest), len(content), entry.Root, when.UTC().Format("2006-01-02T15:04:05Z"))
	must(t, os.WriteFile(ReceiptsPath(entry.Root), []byte(receiptLine), 0o644))
	must(t, pub.Release())
	return entry, []byte(receiptLine), manifestBytes
}

func TestNamespaceIsolationAndLegacyConservativeRetention(t *testing.T) {
	s := &Store{Dir: t.TempDir()}

	// Plant a legacy entry directly under <root>/entries/<key> (as an older non-cooperating binary would).
	legacyKey := "legacy0000000001"
	legacyDir := s.LegacyEntryDir(legacyKey)
	must(t, os.MkdirAll(TreeDir(legacyDir), 0o755))
	must(t, os.WriteFile(filepath.Join(TreeDir(legacyDir), "bin"), []byte("legacy"), 0o755))
	must(t, os.WriteFile(filepath.Join(legacyDir, completeMarker), []byte(legacyKey+"\n"), 0o644))

	// Admit an automatic entry into the isolated namespace.
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	autoEntry, _, _ := admitAutoFixture(t, s, "auto-1", "tool", "v1", t1)

	if autoEntry.Root != s.AutoEntryDir(autoEntry.Key) {
		t.Fatalf("auto entry landed at %q, want isolated %q", autoEntry.Root, s.AutoEntryDir(autoEntry.Key))
	}
	if !s.IsLegacyEntry(legacyKey) {
		t.Fatalf("expected %s to be classified as legacy", legacyKey)
	}
	if s.IsLegacyEntry(autoEntry.Key) {
		t.Fatalf("auto entry %s must not be classified as legacy", autoEntry.Key)
	}

	// Both are readable via Resolve and EntryKeys.
	if _, err := s.Resolve(legacyKey); err != nil {
		t.Fatalf("legacy entry not readable: %v", err)
	}
	if _, err := s.Resolve(autoEntry.Key); err != nil {
		t.Fatalf("auto entry not readable: %v", err)
	}
	keys, err := s.EntryKeys()
	must(t, err)
	if len(keys) != 2 {
		t.Fatalf("EntryKeys = %v, want 2 entries", keys)
	}

	// PruneSupersededCaptures must conservatively retain the legacy entry (even unattributed),
	// while never mutating it, and ReapEntry must also retain legacy entries (P6).
	read := func(entryDir string) ([]Record, error) {
		if filepath.Base(entryDir) == autoEntry.Key {
			return []Record{{Key: autoEntry.Key, Bin: "tool", Platform: "linux/amd64", Time: t1}}, nil
		}
		return nil, nil
	}
	reap, err := PruneSupersededCaptures(s.Dir, read, true)
	must(t, err)
	if len(reap.Entries) != 0 {
		t.Fatalf("legacy entry was reaped: %+v", reap.Entries)
	}
	if err := s.ReapEntry(legacyKey); err != nil {
		t.Fatalf("ReapEntry(legacy): %v", err)
	}
	if _, err := s.Resolve(legacyKey); err != nil {
		t.Fatalf("legacy entry was removed by ReapEntry: %v", err)
	}
}

func TestDurablePinsAndCoalescedVerifiedUsePreserveCanonicalMetadata(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	oldEntry, oldReceipts, oldManifest := admitAutoFixture(t, s, "run-old", "tool", "old-bytes", t1)
	newEntry, _, _ := admitAutoFixture(t, s, "run-new", "tool", "new-bytes", t2)

	read := func(entryDir string) ([]Record, error) {
		switch filepath.Base(entryDir) {
		case oldEntry.Key:
			return []Record{{Key: oldEntry.Key, Bin: "tool", Platform: "linux/amd64", Time: t1}}, nil
		case newEntry.Key:
			return []Record{{Key: newEntry.Key, Bin: "tool", Platform: "linux/amd64", Time: t2}}, nil
		}
		return nil, nil
	}

	// Missing use is unknown, never ancient or receipt time.
	if u := s.ReadVerifiedUse(oldEntry.Key); u.Known {
		t.Fatalf("missing use must be unknown, got %+v", u)
	}

	// Malformed use is unknown, never ancient.
	must(t, os.MkdirAll(s.useDir(), 0o755))
	must(t, os.WriteFile(filepath.Join(s.useDir(), oldEntry.Key+".json"), []byte("{bad-json"), 0o644))
	if u := s.ReadVerifiedUse(oldEntry.Key); u.Known {
		t.Fatalf("malformed use must be unknown, got %+v", u)
	}

	// Record verified use with coalescing: second write within window does not overwrite.
	use1 := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	must(t, s.RecordVerifiedUseAt(context.Background(), oldEntry.Key, use1, time.Hour))
	must(t, s.RecordVerifiedUseAt(context.Background(), oldEntry.Key, use1.Add(10*time.Minute), time.Hour))
	gotUse := s.ReadVerifiedUse(oldEntry.Key)
	if !gotUse.Known || !gotUse.Time.Equal(use1) {
		t.Fatalf("coalesced use = %+v, want %v", gotUse, use1)
	}
	// After window elapses, timestamp advances.
	use2 := use1.Add(2 * time.Hour)
	must(t, s.RecordVerifiedUseAt(context.Background(), oldEntry.Key, use2, time.Hour))
	gotUse = s.ReadVerifiedUse(oldEntry.Key)
	if !gotUse.Known || !gotUse.Time.Equal(use2) {
		t.Fatalf("updated use = %+v, want %v", gotUse, use2)
	}

	// Durable pin protects superseded entry from retirement.
	must(t, s.Pin(context.Background(), oldEntry.Key, "gc-d4-test"))
	reap, err := PruneSupersededCaptures(s.Dir, read, true)
	must(t, err)
	if len(reap.Entries) != 0 {
		t.Fatalf("pinned entry was reaped: %+v", reap.Entries)
	}
	if _, err := s.Resolve(oldEntry.Key); err != nil {
		t.Fatalf("pinned entry missing after prune: %v", err)
	}

	// Canonical receipts and manifest must remain byte-identical.
	gotReceipts, err := os.ReadFile(ReceiptsPath(oldEntry.Root))
	must(t, err)
	if !bytes.Equal(gotReceipts, oldReceipts) {
		t.Fatalf("canonical receipts modified")
	}
	gotManifest, err := os.ReadFile(ManifestPath(oldEntry.Root))
	must(t, err)
	if !bytes.Equal(gotManifest, oldManifest) {
		t.Fatalf("canonical manifest modified")
	}

	// Unpinning allows retirement.
	must(t, s.Unpin(context.Background(), oldEntry.Key))
	reap, err = PruneSupersededCaptures(s.Dir, read, true)
	must(t, err)
	if len(reap.Entries) != 1 || reap.Entries[0].Key != oldEntry.Key {
		t.Fatalf("expected unpinned superseded entry %s to be reaped, got %+v", oldEntry.Key, reap.Entries)
	}
	if _, err := os.Stat(s.fenceLockPath()); err != nil {
		t.Fatalf("fence lock file must never be unlinked: %v", err)
	}
}

func TestPausedAdmissionBeforeAttributionSurvivesRetirement(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	staged, err := s.Stage("paused-admit")
	must(t, err)
	out := filepath.Join(staged, "out")
	must(t, os.MkdirAll(filepath.Join(out, "tree", "bin"), 0o755))
	must(t, os.WriteFile(filepath.Join(out, "tree", "bin", "tool"), []byte("bytes"), 0o755))
	must(t, os.WriteFile(ManifestPath(out), []byte(`{"schema":1,"home":"/home/agent","platform":"linux/amd64","refScan":"full","entries":[{"path":"bin/tool","kind":"file","size":5}]}`), 0o644))

	// Admit with publication obligation held, BEFORE any receipt is written.
	entry, pub, err := s.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	must(t, err)

	// Concurrent retirement sees no receipt yet, but must retain because publication obligation is held!
	read := func(entryDir string) ([]Record, error) {
		// Still unattributed!
		return nil, nil
	}
	reap, err := PruneSupersededCaptures(s.Dir, read, true)
	must(t, err)
	if len(reap.Entries) != 0 {
		t.Fatalf("paused admission before attribution was reaped: %+v", reap.Entries)
	}
	if _, err := s.Resolve(entry.Key); err != nil {
		t.Fatalf("admitted entry missing while publication held: %v", err)
	}
	must(t, pub.Release())
}

func TestConcurrentMaterializationSurvivesRetirement(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	oldEntry, _, _ := admitAutoFixture(t, s, "run-old", "tool", "old-bytes", t1)
	newEntry, _, _ := admitAutoFixture(t, s, "run-new", "tool", "new-bytes", t2)

	read := func(entryDir string) ([]Record, error) {
		switch filepath.Base(entryDir) {
		case oldEntry.Key:
			return []Record{{Key: oldEntry.Key, Bin: "tool", Platform: "linux/amd64", Time: t1}}, nil
		case newEntry.Key:
			return []Record{{Key: newEntry.Key, Bin: "tool", Platform: "linux/amd64", Time: t2}}, nil
		}
		return nil, nil
	}

	// Reader acquires cooperative obligation on superseded oldEntry and pauses before materializing.
	ob, err := s.BeginRead(context.Background(), oldEntry.Key, "materialize")
	must(t, err)

	// Concurrent retirement runs while reader is paused.
	reap, err := PruneSupersededCaptures(s.Dir, read, true)
	must(t, err)
	if len(reap.Entries) != 0 {
		t.Fatalf("entry under active reader obligation was reaped: %+v", reap.Entries)
	}
	if _, err := s.Resolve(oldEntry.Key); err != nil {
		t.Fatalf("oldEntry disappeared under reader obligation: %v", err)
	}

	// Reader resumes and materializes, then releases.
	home := t.TempDir()
	_, err = Materialize(MaterializeOptions{Entry: oldEntry, Home: home, Platform: "linux/amd64", PlatformRecords: read})
	must(t, err)
	must(t, ob.Release())

	// Once released, retirement can proceed.
	reap, err = PruneSupersededCaptures(s.Dir, read, true)
	must(t, err)
	if len(reap.Entries) != 1 || reap.Entries[0].Key != oldEntry.Key {
		t.Fatalf("expected oldEntry %s to be retired after reader release, got %+v", oldEntry.Key, reap.Entries)
	}
}
