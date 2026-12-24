package capture

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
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
	writeTestManifest(t, legacyDir)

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

	// Admission records verified use for both entries.
	if u := s.ReadVerifiedUse(oldEntry.Key); !u.Known {
		t.Fatalf("admission must record verified use, got %+v", u)
	}
	if u := s.ReadVerifiedUse(newEntry.Key); !u.Known {
		t.Fatalf("admission must record verified use for new entry, got %+v", u)
	}

	// Missing use is unknown, never ancient or receipt time.
	must(t, os.Remove(filepath.Join(s.useDir(), oldEntry.Key+".json")))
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

func TestCommitAdmissionRecordsVerifiedUse(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	staged, err := s.Stage("fresh-admit")
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(TreeDir(staged), "bin"), 0o755))
	must(t, os.WriteFile(filepath.Join(TreeDir(staged), "bin", "tool"), []byte("v1"), 0o755))
	writeTestManifest(t, staged)

	entry, err := s.AdmitEntry(staged)
	must(t, err)
	u := s.ReadVerifiedUse(entry.Key)
	if !u.Known || u.Time.IsZero() {
		t.Fatalf("fresh Admit must record verified use, got %+v", u)
	}

	// Remove gc/use/<key>.json and re-admit identical bytes (duplicate path):
	// verified use must be recorded again.
	must(t, os.Remove(filepath.Join(s.useDir(), entry.Key+".json")))
	staged2, err := s.Stage("dup-admit")
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(TreeDir(staged2), "bin"), 0o755))
	must(t, os.WriteFile(filepath.Join(TreeDir(staged2), "bin", "tool"), []byte("v1"), 0o755))
	writeTestManifest(t, staged2)
	entry2, err := s.AdmitEntry(staged2)
	must(t, err)
	if entry2.Key != entry.Key {
		t.Fatalf("duplicate key mismatch: %s vs %s", entry2.Key, entry.Key)
	}
	u2 := s.ReadVerifiedUse(entry.Key)
	if !u2.Known || u2.Time.IsZero() {
		t.Fatalf("duplicate Admit must record verified use, got %+v", u2)
	}
}

func TestFallbackAndBackfillVerifiedUse(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	receiptTime := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	markerTime := time.Date(2026, 11, 15, 12, 30, 0, 0, time.UTC)

	entry, _, _ := admitAutoFixture(t, s, "managed-1", "tool", "managed-bytes", receiptTime)
	// Simulate an existing managed entry admitted before RecordVerifiedUse was wired.
	must(t, os.Remove(filepath.Join(s.useDir(), entry.Key+".json")))
	markerPath := filepath.Join(entry.Root, completeMarker)
	must(t, os.Chtimes(markerPath, markerTime, markerTime))

	read := func(dir string) ([]Record, error) {
		k := filepath.Base(dir)
		if _, err := os.Stat(ReceiptsPath(dir)); err != nil {
			return nil, err
		}
		return []Record{{Key: k, Bin: "tool", Platform: "linux/amd64", Time: receiptTime}}, nil
	}

	// Fallback returns marker mtime, never historical receipt time.
	fb := s.FallbackVerifiedUse(entry.Key, read)
	if !fb.Known || !fb.Time.Equal(markerTime) {
		t.Fatalf("FallbackVerifiedUse = %+v, want %v (receiptTime was %v)", fb, markerTime, receiptTime)
	}

	// Legacy entries must remain conservative (unknown, never backfilled or mutated).
	legacyKey := legacyFixture(t, s, "legacy-1", "legacy-bytes")
	must(t, os.Remove(filepath.Join(s.useDir(), legacyKey+".json")))
	if lfb := s.FallbackVerifiedUse(legacyKey, read); lfb.Known {
		t.Fatalf("legacy FallbackVerifiedUse must be unknown, got %+v", lfb)
	}
	must(t, s.BackfillVerifiedUse(context.Background(), legacyKey, read))
	if exists(filepath.Join(s.useDir(), legacyKey+".json")) || !s.IsLegacyEntry(legacyKey) {
		t.Fatalf("legacy entry must not be backfilled or mutated")
	}

	// Maintenance Pass with Records backfills gc/use/<key>.json for managed entry.
	_, err := s.Pass(context.Background(), PassOptions{Records: read})
	must(t, err)
	got := s.ReadVerifiedUse(entry.Key)
	if !got.Known || !got.Time.Equal(markerTime) {
		t.Fatalf("after Pass backfill ReadVerifiedUse = %+v, want %v", got, markerTime)
	}

	// Malformed gc/use/<key>.json must remain unknown and must not be overwritten.
	malformedEntry, _, _ := admitAutoFixture(t, s, "managed-bad-use", "tool", "bad-use-bytes", receiptTime)
	must(t, os.WriteFile(filepath.Join(s.useDir(), malformedEntry.Key+".json"), []byte("{corrupt"), 0o644))
	if mfb := s.FallbackVerifiedUse(malformedEntry.Key, read); mfb.Known {
		t.Fatalf("malformed use must not fall back, got %+v", mfb)
	}
	must(t, s.BackfillVerifiedUse(context.Background(), malformedEntry.Key, read))
	raw, err := os.ReadFile(filepath.Join(s.useDir(), malformedEntry.Key+".json"))
	must(t, err)
	if string(raw) != "{corrupt" {
		t.Fatalf("malformed use file was overwritten: %q", string(raw))
	}

	// Missing manifest or missing receipt stays unknown.
	noManifest, _, _ := admitAutoFixture(t, s, "managed-no-man", "tool", "no-man-bytes", receiptTime)
	must(t, os.Remove(filepath.Join(s.useDir(), noManifest.Key+".json")))
	must(t, os.Remove(ManifestPath(noManifest.Root)))
	if nm := s.FallbackVerifiedUse(noManifest.Key, read); nm.Known {
		t.Fatalf("missing manifest must stay unknown, got %+v", nm)
	}
	noReceipt, _, _ := admitAutoFixture(t, s, "managed-no-rec", "tool", "no-rec-bytes", receiptTime)
	must(t, os.Remove(filepath.Join(s.useDir(), noReceipt.Key+".json")))
	must(t, os.Remove(ReceiptsPath(noReceipt.Root)))
	if nr := s.FallbackVerifiedUse(noReceipt.Key, read); nr.Known {
		t.Fatalf("missing receipt must stay unknown, got %+v", nr)
	}
}

func TestIsReadOnlyFS(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "EROFS", err: syscall.EROFS, want: true},
		{name: "EPERM", err: syscall.EPERM, want: true},
		{name: "EACCES", err: syscall.EACCES, want: true},
		{name: "fs.ErrPermission", err: fs.ErrPermission, want: true},
		{name: "wrapped PathError EPERM", err: &os.PathError{Op: "mkdir", Path: "/x", Err: syscall.EPERM}, want: true},
		{name: "wrapped EACCES", err: fmt.Errorf("fence: %w", syscall.EACCES), want: true},
		{name: "nil", err: nil, want: false},
		{name: "ENOENT", err: os.ErrNotExist, want: false},
		{name: "ENOSPC", err: syscall.ENOSPC, want: false},
	} {
		if got := isReadOnlyFS(tc.err); got != tc.want {
			t.Errorf("isReadOnlyFS(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func sealDirsReadOnly0555(t *testing.T, root string) {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	must(t, err)
	t.Cleanup(func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0o755)
		}
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		must(t, os.Chmod(dirs[i], 0o555))
	}
}

func TestBeginReadOnReadOnly0555Store(t *testing.T) {
	if base := os.Getenv("YOLO_TEST_READONLY_STORE_BASE"); base != "" {
		key := os.Getenv("YOLO_TEST_READONLY_STORE_KEY")
		must(t, os.Chdir(base))
		if os.Geteuid() == 0 {
			must(t, syscall.Setgid(65534))
			must(t, syscall.Setuid(65534))
		}
		s := &Store{Dir: "store"}
		ob, err := s.BeginRead(context.Background(), key, "materialize")
		if err != nil {
			t.Fatalf("BeginRead on 0555 store failed: %v", err)
		}
		if ob == nil || !ob.noop || ob.ID() != "" || ob.Key() != key {
			t.Fatalf("BeginRead on 0555 store = %+v, want noop obligation for %s", ob, key)
		}
		if err := ob.Release(); err != nil {
			t.Fatalf("Release on noop obligation: %v", err)
		}
		if err := s.RecordVerifiedUse(context.Background(), key); err != nil {
			t.Fatalf("RecordVerifiedUse on 0555 store failed: %v", err)
		}
		if _, err := s.BeginRead(context.Background(), "0000000000000000", "materialize"); err == nil {
			t.Fatalf("BeginRead for missing key on 0555 store must still fail")
		}
		return
	}

	if os.Geteuid() == 0 {
		base := t.TempDir()
		must(t, os.Chmod(base, 0o755))
		storeDir := filepath.Join(base, "store")
		s := &Store{Dir: storeDir}
		entry, _, _ := admitAutoFixture(t, s, "ro-0555", "tool", "v1", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
		must(t, os.RemoveAll(s.locksDir()))
		sealDirsReadOnly0555(t, storeDir)

		cmd := exec.Command(os.Args[0], "-test.run=^TestBeginReadOnReadOnly0555Store$", "-test.v")
		cmd.Env = append(os.Environ(),
			"YOLO_TEST_READONLY_STORE_BASE="+base,
			"YOLO_TEST_READONLY_STORE_KEY="+entry.Key,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("non-root 0555 store check failed: %v\n%s", err, out)
		}
		return
	}

	s := &Store{Dir: t.TempDir()}
	entry, _, _ := admitAutoFixture(t, s, "ro-0555", "tool", "v1", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	must(t, os.RemoveAll(s.locksDir()))
	sealDirsReadOnly0555(t, s.Dir)

	ob, err := s.BeginRead(context.Background(), entry.Key, "materialize")
	if err != nil {
		t.Fatalf("BeginRead on 0555 store failed: %v", err)
	}
	if ob == nil || !ob.noop || ob.ID() != "" || ob.Key() != entry.Key {
		t.Fatalf("BeginRead on 0555 store = %+v, want noop obligation for %s", ob, entry.Key)
	}
	if err := ob.Release(); err != nil {
		t.Fatalf("Release on noop obligation: %v", err)
	}
	if err := s.RecordVerifiedUse(context.Background(), entry.Key); err != nil {
		t.Fatalf("RecordVerifiedUse on 0555 store failed: %v", err)
	}
	if _, err := s.BeginRead(context.Background(), "0000000000000000", "materialize"); err == nil {
		t.Fatalf("BeginRead for missing key on 0555 store must still fail")
	}
}
