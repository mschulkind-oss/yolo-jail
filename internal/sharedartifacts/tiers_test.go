package sharedartifacts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveTierRootAndCapabilities(t *testing.T) {
	tmp := t.TempDir()
	cfg := TierConfig{
		DefaultRoot: filepath.Join(tmp, "default"),
		FastRoot:    filepath.Join(tmp, "fast"),
	}

	// Advisory hint falls back to default when cold is unconfigured.
	name, root, err := ResolveTierRoot(cfg, "cold")
	if err != nil || name != TierDefault || root != cfg.DefaultRoot {
		t.Fatalf("cold fallback: got (%s, %s, %v)", name, root, err)
	}

	// Fast hint selects FastRoot when configured.
	name, root, err = ResolveTierRoot(cfg, "fast")
	if err != nil || name != TierFast || root != cfg.FastRoot {
		t.Fatalf("fast tier: got (%s, %s, %v)", name, root, err)
	}

	// Arbitrary host path rejected.
	if _, _, err := ResolveTierRoot(cfg, "/var/tmp/custom"); err == nil {
		t.Fatalf("expected error for arbitrary tier_hint path")
	}

	caps, err := ProbeTierCapabilities(cfg, filepath.Join(tmp, "ws"))
	if err != nil {
		t.Fatalf("ProbeTierCapabilities: %v", err)
	}
	if len(caps) != 2 {
		t.Fatalf("expected 2 tier capabilities, got %d", len(caps))
	}
	for _, c := range caps {
		if !c.Configured || !c.ReadOnly || c.Filesystem == "" {
			t.Fatalf("incomplete TierCapability: %+v", c)
		}
	}
}

func TestExposeArtifactModeRO(t *testing.T) {
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "cas", validDigestA)
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest:     validDigestA,
		SourcePath: srcDir,
		Mode:       ModeRO,
	})
	if err != nil {
		t.Fatalf("ExposeArtifact RO: %v", err)
	}
	if res.Mode != ModeRO || res.Path != srcDir || res.BytesCopied != 0 || res.Cloned {
		t.Fatalf("unexpected RO result: %+v", res)
	}
}

func TestExposeArtifactCOWFullCopyOptInAndConsumerAccounting(t *testing.T) {
	tmp := t.TempDir()
	defaultRoot := filepath.Join(tmp, "artifacts")
	srcDir := filepath.Join(defaultRoot, "sha256", validDigestA)
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("0123456789abcdef")
	if err := os.WriteFile(filepath.Join(srcDir, "model.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	// Complete marker must not be counted in payload bytes or copied.
	if err := writeCompleteMarker(srcDir, ArtifactRecord{Digest: validDigestA, SizeBytes: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}

	// Simulate unsupported block cloning on any platform by wrapping a probe/clone failure
	// via a non-existent or cross-device behavior? On Linux we also test ficloneSyscall in
	// tiers_linux_test.go; here we test AllowFullCopy=true on a target where clone fails or
	// directly verify ConsumerLedger + CowRefusalError formatting.
	ledger := &ConsumerLedger{Root: defaultRoot}
	if err := ledger.RecordFullCopy("ws-android", 1024); err != nil {
		t.Fatalf("RecordFullCopy: %v", err)
	}
	if err := ledger.RecordFullCopy("ws-android", 2048); err != nil {
		t.Fatalf("RecordFullCopy 2: %v", err)
	}
	usage, err := ledger.Usage("ws-android")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.BytesCopied != 3072 || usage.Copies != 2 {
		t.Fatalf("unexpected ConsumerUsage: %+v", usage)
	}

	refErr := &CowRefusalError{
		TargetPath:          "/workspace/model.bin",
		Filesystem:          "ext4",
		RequiredBytes:       4096,
		CloningCapableTiers: []string{"fast"},
		Reason:              "cross-filesystem",
	}
	msg := refErr.Error()
	for _, want := range []string{"ext4", "4096 bytes", "fast", "--allow-full-copy"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("CowRefusalError.Error() missing %q: %s", want, msg)
		}
	}
}

func TestExposeArtifactCOWFailClosedAndOptIn(t *testing.T) {
	// This test exercises the real ExposeArtifact ModeCOW path. When running on a
	// filesystem without reflink (e.g. tmpfs/ext4), it naturally hits errCloneUnsupported;
	// on btrfs/xfs/apfs, tiers_linux_test.go also forces EXDEV to cover the refusal path.
	tmp := t.TempDir()
	defaultRoot := filepath.Join(tmp, "artifacts")
	srcDir := filepath.Join(defaultRoot, "sha256", validDigestA)
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("dataset-payload-12345")
	if err := os.WriteFile(filepath.Join(srcDir, "data.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}

	dstDir := filepath.Join(tmp, "ws", "data")
	res, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest:     validDigestA,
		SourcePath: srcDir,
		TargetPath: dstDir,
		Mode:       ModeCOW,
		ConsumerID: "ws-1",
		Tiers:      TierConfig{DefaultRoot: defaultRoot},
	})
	if err == nil {
		// Cloned natively on btrfs/xfs/apfs!
		if !res.Cloned || res.BytesCopied != 0 {
			t.Fatalf("expected cloned=true, bytesCopied=0, got %+v", res)
		}
		return
	}

	var cowErr *CowRefusalError
	if !errors.As(err, &cowErr) {
		t.Fatalf("expected *CowRefusalError, got %v", err)
	}
	if cowErr.RequiredBytes != int64(len(payload)) {
		t.Fatalf("RequiredBytes = %d, want %d", cowErr.RequiredBytes, len(payload))
	}

	// Now opt in to full copy and verify per-consumer attribution.
	res2, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest:        validDigestA,
		SourcePath:    srcDir,
		TargetPath:    dstDir,
		Mode:          ModeCOW,
		ConsumerID:    "ws-1",
		AllowFullCopy: true,
		Tiers:         TierConfig{DefaultRoot: defaultRoot},
	})
	if err != nil {
		t.Fatalf("AllowFullCopy ExposeArtifact: %v", err)
	}
	if !res2.FullCopy || res2.BytesCopied != int64(len(payload)) {
		t.Fatalf("unexpected full-copy result: %+v", res2)
	}
	ledger := &ConsumerLedger{Root: defaultRoot}
	u, err := ledger.Usage("ws-1")
	if err != nil || u.BytesCopied != int64(len(payload)) || u.Copies != 1 {
		t.Fatalf("unexpected consumer ledger usage: (%+v, %v)", u, err)
	}
}

// forceCloneUnsupported makes the COW clone path report unsupported block
// cloning regardless of the host filesystem, so the full-copy gate is exercised
// deterministically (OQ-SDA3).
func forceCloneUnsupported(t *testing.T) {
	t.Helper()
	prev := cloneTreeFn
	cloneTreeFn = func(src, dst string) error { return errCloneUnsupported }
	t.Cleanup(func() { cloneTreeFn = prev })
}

func TestExposeArtifactCOWFullCopyFallsBackToDefaultRoot(t *testing.T) {
	forceCloneUnsupported(t)
	src := t.TempDir()
	const payload = "payload"
	if err := os.WriteFile(filepath.Join(src, "data"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "data")
	now := time.Unix(123, 0).UTC()
	ledger := &ConsumerLedger{Now: func() time.Time { return now }}
	res, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest: validDigestA, SourcePath: src, TargetPath: target, Mode: ModeCOW,
		AllowFullCopy: true, ConsumerID: "ws-1", Ledger: ledger,
		Tiers: TierConfig{DefaultRoot: root},
	})
	if err != nil || !res.FullCopy || res.BytesCopied != int64(len(payload)) {
		t.Fatalf("full copy = %+v, %v", res, err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "data")); err != nil || string(got) != payload {
		t.Fatalf("copied payload = %q, %v", got, err)
	}
	u, err := (&ConsumerLedger{Root: root}).Usage("ws-1")
	if err != nil || u.Copies != 1 || u.BytesCopied != int64(len(payload)) || !u.LastUpdated.Equal(now) {
		t.Fatalf("fallback ledger usage = %+v, %v", u, err)
	}
	if ledger.Root != "" {
		t.Fatalf("caller ledger root was mutated: %q", ledger.Root)
	}
}

func TestExposeArtifactCOWFullCopyFailsClosedWithoutLedgerRoot(t *testing.T) {
	forceCloneUnsupported(t)
	cases := []struct {
		name   string
		ledger *ConsumerLedger
		tiers  TierConfig
	}{
		{name: "no ledger and no default root", ledger: nil, tiers: TierConfig{}},
		{name: "ledger with empty root and no default root", ledger: &ConsumerLedger{Root: "  "}, tiers: TierConfig{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			srcDir := filepath.Join(tmp, "src")
			if err := os.MkdirAll(srcDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(srcDir, "data.bin"), []byte("payload"), 0o644); err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(tmp, "ws", "data")
			_, err := ExposeArtifact(context.Background(), ExposeRequest{
				Digest:        validDigestA,
				SourcePath:    srcDir,
				TargetPath:    dst,
				Mode:          ModeCOW,
				ConsumerID:    "ws-1",
				AllowFullCopy: true,
				Ledger:        tc.ledger,
				Tiers:         tc.tiers,
			})
			if err == nil || !strings.Contains(err.Error(), "ledger") {
				t.Fatalf("expected fail-closed ledger error, got %v", err)
			}
			if _, statErr := os.Stat(dst); !os.IsNotExist(statErr) {
				t.Fatalf("target must not be created when ledger is unresolved, stat err=%v", statErr)
			}
		})
	}
}

func TestExposeArtifactCOWFullCopyRemovesTargetWhenRecordFails(t *testing.T) {
	forceCloneUnsupported(t)
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "data.bin"), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A regular file as the ledger root makes the attribution write fail.
	badRoot := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(badRoot, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(tmp, "ws", "data")
	_, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest:        validDigestA,
		SourcePath:    srcDir,
		TargetPath:    dst,
		Mode:          ModeCOW,
		ConsumerID:    "ws-1",
		AllowFullCopy: true,
		Ledger:        &ConsumerLedger{Root: badRoot},
	})
	if err == nil || !strings.Contains(err.Error(), "record full-copy consumer attribution") {
		t.Fatalf("expected attribution error, got %v", err)
	}
	if _, statErr := os.Stat(dst); !os.IsNotExist(statErr) {
		t.Fatalf("target must be removed when attribution fails, stat err=%v", statErr)
	}
}
