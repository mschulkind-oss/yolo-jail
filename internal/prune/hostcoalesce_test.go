package prune

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweepHostCoalesceStampsKeepsActiveLocks(t *testing.T) {
	dir := t.TempDir()
	checks := filepath.Join(dir, "checks")
	locks := filepath.Join(dir, "locks")
	for _, d := range []string{checks, locks} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stale := filepath.Join(checks, "coalesce-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.json")
	fresh := filepath.Join(checks, "coalesce-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.json")
	notes := filepath.Join(checks, "coalesce-notes.txt")
	lock := filepath.Join(locks, "check-coalesce-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.lock")
	for _, p := range []string{stale, fresh, lock, notes} {
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-48 * time.Hour)
	for _, p := range []string{stale, lock, notes} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	removed := SweepHostCoalesceStamps(dir, time.Now(), true)
	if len(removed) != 1 || removed[0] != stale {
		t.Fatalf("removed = %v; want only the stale stamp", removed)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("lock file was touched: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh stamp was removed: %v", err)
	}
	if _, err := os.Stat(notes); err != nil {
		t.Fatalf("old non-stamp file was removed: %v", err)
	}
}
