package capture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// legacyFixture admits an entry, then moves it to where an older binary would have put it.
func legacyFixture(t *testing.T, s *Store, id, content string) string {
	t.Helper()
	e, _, _ := admitAutoFixture(t, s, id, "tool", content, t0)
	legacy := s.LegacyEntryDir(e.Key)
	must(t, os.MkdirAll(filepath.Dir(legacy), 0o755))
	must(t, os.Rename(e.Root, legacy))
	return e.Key
}

func readerFor(s *Store) Records {
	return func(dir string) ([]Record, error) {
		key := filepath.Base(dir)
		if _, err := os.Stat(ReceiptsPath(dir)); err != nil {
			return nil, err
		}
		return []Record{{Key: key, Bin: "tool", Platform: "linux/amd64"}}, nil
	}
}

func TestBackfillMigratesProvedSafeAndLabelsTheRestUnknown(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	safe := legacyFixture(t, s, "l1", "safe")
	busy := legacyFixture(t, s, "l2", "busy")
	unknown := legacyFixture(t, s, "l3", "unknownev")
	noReceipt := legacyFixture(t, s, "l4", "norec")
	must(t, os.Remove(ReceiptsPath(s.LegacyEntryDir(noReceipt))))
	tampered := legacyFixture(t, s, "l5", "tampered")
	must(t, os.WriteFile(filepath.Join(TreeDir(s.LegacyEntryDir(tampered)), "bin", "extra"), []byte("x"), 0o644))

	rep, err := s.BackfillLegacy(context.Background(), BackfillOptions{
		Records: readerFor(s),
		Evidence: func(key string) (LegacyEvidence, error) {
			switch key {
			case busy:
				return LegacyEvidence{Known: true, Busy: true}, nil
			case unknown:
				return LegacyEvidence{}, errors.New("delivery record unreadable")
			}
			return LegacyEvidence{Known: true}, nil
		},
	})
	must(t, err)
	if len(rep.Migrated) != 1 || rep.Migrated[0] != safe {
		t.Fatalf("migrated = %v, want only %s (unknown: %v)", rep.Migrated, safe, rep.Unknown)
	}
	if exists(s.LegacyEntryDir(safe)) || !exists(filepath.Join(s.AutoEntryDir(safe), completeMarker)) {
		t.Fatal("safe entry not moved into the managed namespace")
	}
	for _, k := range []string{busy, unknown, noReceipt, tampered} {
		if rep.Unknown[k] == "" {
			t.Fatalf("%s must be labeled unknown", k)
		}
		if !exists(filepath.Join(s.LegacyEntryDir(k), completeMarker)) {
			t.Fatalf("%s must be retained in place", k)
		}
	}
	if !s.IsLegacyEntry(busy) || s.IsLegacyEntry(safe) {
		t.Fatal("namespace classification wrong after backfill")
	}
}

func TestBackfillWithoutEvidenceMigratesNothing(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	k := legacyFixture(t, s, "l1", "x")
	if _, err := s.BackfillLegacy(context.Background(), BackfillOptions{Records: readerFor(s)}); err == nil {
		t.Fatal("want refusal without an evidence source")
	}
	if !s.IsLegacyEntry(k) {
		t.Fatal("entry moved without evidence")
	}
}

func TestBackfillRetainsPinnedAndObligatedEntries(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	pinned := legacyFixture(t, s, "l1", "pin")
	must(t, s.Pin(context.Background(), pinned, "keep"))
	rep, err := s.BackfillLegacy(context.Background(), BackfillOptions{
		Records:  readerFor(s),
		Evidence: func(string) (LegacyEvidence, error) { return LegacyEvidence{Known: true}, nil },
	})
	must(t, err)
	if len(rep.Migrated) != 0 || rep.Unknown[pinned] == "" {
		t.Fatalf("pinned legacy entry migrated: %+v", rep)
	}
}
