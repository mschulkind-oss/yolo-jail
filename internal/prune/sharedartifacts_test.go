package prune

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

func seedTestArtifact(t *testing.T, st *sharedartifacts.Store, payload []byte, jailID string) string {
	t.Helper()
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	st.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}
	if _, err := st.Ensure(context.Background(), sharedartifacts.EnsureRequest{
		Ref:    digest[:8],
		URL:    "https://example.com/" + digest[:8] + ".bin",
		SHA256: digest,
		Format: sharedartifacts.FormatRaw,
		JailID: jailID,
	}); err != nil {
		t.Fatalf("seed artifact %s: %v", digest[:8], err)
	}
	return digest
}

func TestPruneSharedArtifactsPinSafeLRU(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	st := sharedartifacts.NewStore(sharedartifacts.TierConfig{DefaultRoot: root})
	st.Now = func() time.Time { return now }

	// Oldest artifact is PINNED by running jail-1 -> must NEVER be evicted.
	pinnedDigest := seedTestArtifact(t, st, bytes.Repeat([]byte("P"), 1024), "jail-1")
	now = now.Add(time.Minute)
	// Second oldest is UNPINNED -> must be evicted when over budget.
	oldUnpinned := seedTestArtifact(t, st, bytes.Repeat([]byte("U"), 1024), "")
	now = now.Add(time.Minute)
	// Newest is UNPINNED -> kept within 2048B cap once oldUnpinned is evicted.
	newUnpinned := seedTestArtifact(t, st, bytes.Repeat([]byte("N"), 1024), "")

	// Dry-run: must report 1 eviction (oldUnpinned) and delete nothing.
	dry, err := PruneSharedArtifacts(sharedartifacts.TierConfig{DefaultRoot: root}, 2048, false)
	if err != nil {
		t.Fatalf("PruneSharedArtifacts dry-run: %v", err)
	}
	if len(dry.EvictedDigests) != 1 || dry.EvictedDigests[0] != oldUnpinned {
		t.Fatalf("dry-run EvictedDigests = %v, want [%s]", dry.EvictedDigests, oldUnpinned)
	}
	if dry.PinnedSkipped != 1 {
		t.Fatalf("dry-run PinnedSkipped = %d, want 1", dry.PinnedSkipped)
	}
	if _, err := os.Stat(filepath.Join(root, "sha256", oldUnpinned)); err != nil {
		t.Fatalf("dry-run deleted %s: %v", oldUnpinned, err)
	}

	// Apply: evicts oldUnpinned, keeps pinnedDigest and newUnpinned.
	applied, err := PruneSharedArtifacts(sharedartifacts.TierConfig{DefaultRoot: root}, 2048, true)
	if err != nil {
		t.Fatalf("PruneSharedArtifacts apply: %v", err)
	}
	if len(applied.EvictedDigests) != 1 || applied.EvictedDigests[0] != oldUnpinned {
		t.Fatalf("apply EvictedDigests = %v, want [%s]", applied.EvictedDigests, oldUnpinned)
	}
	if _, err := os.Stat(filepath.Join(root, "sha256", oldUnpinned)); !os.IsNotExist(err) {
		t.Errorf("expected %s to be deleted after apply", oldUnpinned)
	}
	if _, err := os.Stat(filepath.Join(root, "sha256", pinnedDigest)); err != nil {
		t.Errorf("pinned artifact %s was evicted: %v", pinnedDigest, err)
	}
	if _, err := os.Stat(filepath.Join(root, "sha256", newUnpinned)); err != nil {
		t.Errorf("newest artifact %s was evicted: %v", newUnpinned, err)
	}

	// Even with cap=1, pinnedDigest is NEVER evicted while jail-1 holds its pin.
	stillPinned, err := PruneSharedArtifacts(sharedartifacts.TierConfig{DefaultRoot: root}, 1, true)
	if err != nil {
		t.Fatalf("PruneSharedArtifacts cap=1: %v", err)
	}
	if stillPinned.PinnedSkipped != 1 {
		t.Fatalf("PinnedSkipped = %d, want 1", stillPinned.PinnedSkipped)
	}
	if _, err := os.Stat(filepath.Join(root, "sha256", pinnedDigest)); err != nil {
		t.Errorf("pinned artifact %s was evicted under cap=1: %v", pinnedDigest, err)
	}
}

func TestPruneRunReportsSharedArtifactsSection(t *testing.T) {
	dir := t.TempDir()
	storage := filepath.Join(dir, "storage")
	artifactsDir := filepath.Join(storage, "artifacts")
	st := sharedartifacts.NewStore(sharedartifacts.TierConfig{DefaultRoot: artifactsDir})
	_ = seedTestArtifact(t, st, bytes.Repeat([]byte("X"), 512), "jail-live")
	_ = seedTestArtifact(t, st, bytes.Repeat([]byte("Y"), 512), "")

	var out bytes.Buffer
	o := Options{
		Apply:                   false,
		NoHardlink:              true,
		NoContainers:            true,
		NoImages:                true,
		NoImageCache:            true,
		NoBuildRoots:            true,
		NoImageRoots:            true,
		NoShadowedHome:          true,
		NoEmbeddedPacks:         true,
		CacheAge:                0,
		Out:                     &out,
		IsTTYStdout:             func() bool { return false },
		DetectRuntime:           func() string { return "podman" },
		HasBinary:               func(string) bool { return false },
		Exec:                    func([]string, time.Duration) ProbeResult { return ProbeResult{Ran: true} },
		GlobalStorage:           func() string { return storage },
		GlobalHome:              func() string { return filepath.Join(dir, "home") },
		GlobalCache:             func() string { return filepath.Join(dir, "cache") },
		BuildDir:                func() string { return filepath.Join(dir, "build") },
		SharedArtifactsDir:      func() string { return artifactsDir },
		SharedArtifactsMaxBytes: 512,
	}
	if rc := Run(o); rc != 0 {
		t.Fatalf("prune.Run rc = %d, want 0\n%s", rc, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "Shared data artifacts") {
		t.Fatalf("output missing Shared data artifacts section:\n%s", text)
	}
	if !strings.Contains(text, "would remove 512 B across 1 unpinned artifact(s)") {
		t.Errorf("output missing dry-run eviction line:\n%s", text)
	}
	if !strings.Contains(text, "1 pinned kept") {
		t.Errorf("output missing pinned-kept disclosure:\n%s", text)
	}
}
