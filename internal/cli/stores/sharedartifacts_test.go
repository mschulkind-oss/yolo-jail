package stores

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

func TestInventoryIncludesSharedArtifactsRowWithPinsAndConsumers(t *testing.T) {
	dir := t.TempDir()
	storage := filepath.Join(dir, "storage")
	artifactsDir := filepath.Join(storage, "artifacts")

	st := sharedartifacts.NewStore(sharedartifacts.TierConfig{DefaultRoot: artifactsDir})
	payload := bytes.Repeat([]byte("S"), 2048)
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	st.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}
	if _, err := st.Ensure(context.Background(), sharedartifacts.EnsureRequest{
		Ref:    "ds",
		URL:    "https://example.com/ds.bin",
		SHA256: digest,
		Format: sharedartifacts.FormatRaw,
		JailID: "jail-active",
	}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	ledger := &sharedartifacts.ConsumerLedger{Root: artifactsDir}
	if err := ledger.RecordFullCopy("/ws/demo", 4096); err != nil {
		t.Fatalf("RecordFullCopy: %v", err)
	}

	o := Options{
		GlobalStorage: func() string { return storage },
		GlobalCache:   func() string { return filepath.Join(dir, "cache") },
		InJail:        func() bool { return false },
		IsMacOS:       func() bool { return false },
		SamplesDir:    func() string { return filepath.Join(storage, "store-samples") },
	}
	rep := Inventory(o)

	var found *Store
	for i := range rep.Stores {
		if rep.Stores[i].Key == "state.artifacts" {
			found = &rep.Stores[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("Inventory missing state.artifacts row: %+v", rep.Stores)
	}
	if found.Verdict != VerdictYolo || found.Reclaimer.Func != "PruneSharedArtifacts" {
		t.Errorf("unexpected verdict/reclaimer: verdict=%q reclaimer=%+v", found.Verdict, found.Reclaimer)
	}
	if found.Count != 1 || found.CountLabel != "artifacts" {
		t.Errorf("unexpected count: %d %q", found.Count, found.CountLabel)
	}
	if !strings.Contains(found.Note, "1 cached") || !strings.Contains(found.Note, "1 pinned by running jails") {
		t.Errorf("note missing cached/pinned summary: %q", found.Note)
	}
	if !strings.Contains(found.Note, "full-copy") || !strings.Contains(found.Note, "by /ws/demo in 1 copy(ies)") {
		t.Errorf("note missing per-consumer full-copy attribution: %q", found.Note)
	}
	if !strings.Contains(found.Note, "tier default ") || !strings.Contains(found.Note, "ro, cow=") {
		t.Errorf("note missing tier capability: %q", found.Note)
	}

}
