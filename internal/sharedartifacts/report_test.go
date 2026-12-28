package sharedartifacts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReportTiersAttributesFullCopiesPerConsumerAndNeverCreatesAbsentRoots(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default")
	if err := os.MkdirAll(def, 0o755); err != nil {
		t.Fatal(err)
	}
	fast := filepath.Join(dir, "fast-absent")
	cfg := TierConfig{DefaultRoot: def, FastRoot: fast}

	ledger := &ConsumerLedger{Root: def}
	if err := ledger.RecordFullCopy("small", 100); err != nil {
		t.Fatal(err)
	}
	if err := ledger.RecordFullCopy("big", 300); err != nil {
		t.Fatal(err)
	}

	reps := ReportTiers(cfg)
	if len(reps) != 2 {
		t.Fatalf("want 2 tiers, got %d", len(reps))
	}
	d := reps[0]
	if d.Name != TierDefault || !d.Exists {
		t.Fatalf("default tier: name=%s exists=%v", d.Name, d.Exists)
	}
	if len(d.Consumers) != 2 || d.Consumers[0].ConsumerID != "big" || d.Consumers[0].BytesCopied != 300 ||
		d.Consumers[1].ConsumerID != "small" || d.Consumers[1].BytesCopied != 100 {
		t.Fatalf("consumers not attributed largest-first: %+v", d.Consumers)
	}
	f := reps[1]
	if f.Name != TierFast || f.Exists || f.Capability.Filesystem != "absent" {
		t.Fatalf("absent fast tier misreported: %+v", f)
	}
	if _, err := os.Stat(fast); !os.IsNotExist(err) {
		t.Fatalf("report must not create the absent fast root, stat err=%v", err)
	}
}
