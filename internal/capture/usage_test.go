package capture

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUsageMeasuresEntriesStagingAndMetadataSeparately(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	auto := s.AutoEntryDir("aaaa")
	writeFile(t, filepath.Join(auto, "tree", "f"), 100)
	writeFile(t, filepath.Join(auto, completeMarker), 1)
	legacy := s.LegacyEntryDir("bbbb")
	writeFile(t, filepath.Join(legacy, "tree", "f"), 200)
	writeFile(t, filepath.Join(legacy, completeMarker), 1)
	writeFile(t, filepath.Join(s.StagingDir("job"), "x"), 40)
	writeFile(t, filepath.Join(s.gcDir(), "use", "aaaa.json"), 7)
	// A symlink to a big file is measured as the link, never its target.
	writeFile(t, filepath.Join(t.TempDir(), "big"), 10)
	if err := os.Symlink("/nonexistent/big", filepath.Join(auto, "tree", "link")); err != nil {
		t.Fatal(err)
	}
	u, err := s.Usage()
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Entries) != 2 || len(u.Staging) != 1 {
		t.Fatalf("%+v", u)
	}
	byName := map[string]EntryUsage{}
	for _, e := range u.Entries {
		byName[e.Name] = e
	}
	if byName["aaaa"].Bytes != 101 || byName["aaaa"].Legacy || byName["bbbb"].Bytes != 201 || !byName["bbbb"].Legacy {
		t.Fatalf("%+v", byName)
	}
	if u.Staging[0].Bytes != 40 || u.Metadata.Bytes != 7 || u.Metadata.Unknown {
		t.Fatalf("%+v", u)
	}
	if byName["aaaa"].Use.Known {
		t.Fatal("missing use evidence must be unknown, not a time")
	}
}

func TestUsageOfAMissingStoreIsEmptyAndProtectionFollowsRecords(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "absent")}
	u, err := s.Usage()
	if err != nil || len(u.Entries) != 0 || len(u.Staging) != 0 || u.Metadata.Unknown {
		t.Fatalf("%+v %v", u, err)
	}
	s = &Store{Dir: t.TempDir()}
	writeFile(t, filepath.Join(s.AutoEntryDir("kkkk"), completeMarker), 1)
	writeFile(t, filepath.Join(s.obligationsDir(), "o1.json"), 0) // malformed record
	u, _ = s.Usage()
	if len(u.Entries) != 1 || !u.Entries[0].Protected {
		t.Fatalf("an unreadable obligation record must protect: %+v", u.Entries)
	}
}
