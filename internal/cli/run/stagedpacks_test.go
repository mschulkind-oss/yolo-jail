package run

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
	"golang.org/x/sys/unix"
)

// TestTheStagedPackClassReclaimsUnleasedTreesAndKeepsHeldOnes: an unleased stale final tree
// is reclaimed by the store-gc family, while a tree a running process holds a shared lease on
// survives.
func TestTheStagedPackClassReclaimsUnleasedTreesAndKeepsHeldOnes(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	o := buildStateOptions(t, liveRuntime)
	base := packload.StagedPacksDir()
	stale := filepath.Join(base, "00000000000000000000000000000001")
	held := filepath.Join(base, "00000000000000000000000000000002")
	for _, d := range []string{stale, held} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(d, old, old); err != nil {
			t.Fatal(err)
		}
	}
	// A lease with no holder is free; a shared flock held here is what a live reader keeps.
	if err := os.WriteFile(filepath.Join(stale, packload.EmbeddedLeaseName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	lease, err := os.OpenFile(filepath.Join(held, packload.EmbeddedLeaseName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := unix.Flock(int(lease.Fd()), unix.LOCK_SH); err != nil {
		t.Fatal(err)
	}

	if res := o.reapStagedPackTrees(); res.Verdict != storegc.VerdictDone {
		t.Fatalf("verdict = %+v, want done", res)
	}

	if present(stale) {
		t.Error("an unleased stale staged-pack tree survived the store-gc family")
	}
	if !present(held) {
		t.Error("a staged-pack tree with a held lease was removed")
	}
}
