package prune

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/flakebundle"
)

func TestPruneFlakeBundlesKeep3AndFailClosed(t *testing.T) {
	storage := t.TempDir()
	stable := FlakeBundleDirUnder(storage)
	gensDir := flakebundle.GenerationsDir(stable)
	now := time.Now()

	stage := func(age time.Duration, pid int) string {
		g, err := flakebundle.StageDir(stable, now.Add(-age), pid)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(g, "bin", "linux-amd64"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(g, "bin", "linux-amd64", "yolo"), []byte("12345"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := flakebundle.Activate(stable, g); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		if err := os.Chtimes(g, mt, mt); err != nil {
			t.Fatal(err)
		}
		return g
	}

	oldest := stage(48*time.Hour, 1)
	older := stage(24*time.Hour, 2)
	newer := stage(12*time.Hour, 3)
	current := stage(6*time.Hour, 4)
	_ = gensDir

	noProcs := func() ([]string, bool) { return nil, true }

	// Fail closed when liveKnown is false.
	declined := PruneFlakeBundles(stable, nil, false, true, now, noProcs, nil)
	if declined.Declined == "" || len(declined.Removed) != 0 {
		t.Fatalf("expected declined when liveKnown=false, got %+v", declined)
	}

	// Fail closed when procExes fails.
	declinedProcs := PruneFlakeBundles(stable, map[string]bool{}, true, true, now, func() ([]string, bool) { return nil, false }, nil)
	if declinedProcs.Declined == "" || len(declinedProcs.Removed) != 0 {
		t.Fatalf("expected declined when procExes fails, got %+v", declinedProcs)
	}

	// Dry-run reports oldest without deleting it.
	dry := PruneFlakeBundles(stable, map[string]bool{}, true, false, now, noProcs, nil)
	if len(dry.Removed) != 1 || dry.Removed[0] != oldest || dry.Bytes != 5 {
		t.Fatalf("dry-run = %+v, want [%s] 5 bytes", dry, oldest)
	}
	if _, err := os.Stat(oldest); err != nil {
		t.Fatalf("dry-run deleted %s: %v", oldest, err)
	}

	// Apply deletes oldest and keeps current + 2 newest.
	applied := PruneFlakeBundles(stable, map[string]bool{}, true, true, now, noProcs, nil)
	if len(applied.Removed) != 1 || applied.Removed[0] != oldest || applied.Bytes != 5 {
		t.Fatalf("apply = %+v, want [%s] 5 bytes", applied, oldest)
	}
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Fatalf("oldest should be removed, stat err = %v", err)
	}
	for _, keep := range []string{older, newer, current} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("kept generation %s missing: %v", keep, err)
		}
	}
}
