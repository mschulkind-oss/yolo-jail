package capturegc

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

func TestExecuteRetiresSupersededOldCapturesUnderDefaultPolicy(t *testing.T) {
	s := &capture.Store{Dir: t.TempDir()}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	oldKey := admitSnapshotEntry(t, s, "old", "tool", "old-payload", now.Add(-60*24*time.Hour)).Key
	handedKey := admitSnapshotEntry(t, s, "handed", "tool", "handed-payload", now.Add(-60*24*time.Hour)).Key
	newKey := admitSnapshotEntry(t, s, "new", "tool", "new-payload", now.Add(-time.Hour)).Key
	// Verified use falls back to the marker mtime: age the superseded entries past the 7d window.
	for _, k := range []string{oldKey, handedKey} {
		if err := os.Remove(filepath.Join(s.AutoDir(), "gc", "use", k+".json")); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(s.AutoEntryDir(k), ".yolo-capture-complete")
		if err := os.Chtimes(marker, now.Add(-10*24*time.Hour), now.Add(-10*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := ExecuteWithFree(s, storegc.DefaultPolicy(), now, func() (map[string]bool, error) {
		return map[string]bool{handedKey: true}, nil
	}, ampleFreeSpace)
	if err != nil {
		t.Fatal(err)
	}
	retired := map[string]bool{}
	for _, k := range rep.Retired {
		retired[k] = true
	}
	if !retired[oldKey] {
		t.Fatalf("superseded entry %s past the 7d window was not retired; retired=%v plan=%+v", oldKey, rep.Retired, rep.Plan)
	}
	if retired[handedKey] || retired[newKey] {
		t.Fatalf("handed or current entry was retired: %v", rep.Retired)
	}
	if rep.Skipped < 1 {
		t.Fatalf("handed key was planned but not counted as skipped: %+v", rep)
	}
}

// ampleFreeSpace is a fixed reading well above the free-space pressure threshold, so the
// retention outcome never depends on the host's live /tmp headroom.
func ampleFreeSpace(string) storegc.FreeSpace {
	return storegc.FreeSpace{Known: true, Available: 100 * storegc.GiB, Capacity: 200 * storegc.GiB}
}

func TestExecuteUnknownProtectionRetainsEverything(t *testing.T) {
	s := &capture.Store{Dir: t.TempDir()}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	admitSnapshotEntry(t, s, "old", "tool", "old-payload", now.Add(-60*24*time.Hour))
	admitSnapshotEntry(t, s, "new", "tool", "new-payload", now.Add(-time.Hour))

	rep, err := Execute(s, storegc.DefaultPolicy(), now, func() (map[string]bool, error) {
		return nil, errUnknownProtection
	})
	if err == nil || len(rep.Retired) != 0 {
		t.Fatalf("unknown protection must retain everything: err=%v retired=%v", err, rep.Retired)
	}
}

var errUnknownProtection = errString("protection unreadable")

type errString string

func (e errString) Error() string { return string(e) }
