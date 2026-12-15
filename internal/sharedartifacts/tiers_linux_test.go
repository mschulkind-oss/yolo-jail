//go:build linux

package sharedartifacts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestExposeArtifactCOWLinuxFicloneRefusalAndSuccess(t *testing.T) {
	tmp := t.TempDir()
	defaultRoot := filepath.Join(tmp, "artifacts")
	srcDir := filepath.Join(defaultRoot, "sha256", validDigestA)
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("linux-ficlone-payload")
	if err := os.WriteFile(filepath.Join(srcDir, "img.raw"), payload, 0o644); err != nil {
		t.Fatal(err)
	}

	origFiclone := ficloneSyscall
	t.Cleanup(func() { ficloneSyscall = origFiclone })

	// Case 1: EXDEV -> fail closed with *CowRefusalError and upfront byte cost.
	ficloneSyscall = func(dstFd, srcFd int) error {
		return unix.EXDEV
	}
	dstFail := filepath.Join(tmp, "ws", "fail")
	_, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest:     validDigestA,
		SourcePath: srcDir,
		TargetPath: dstFail,
		Mode:       ModeCOW,
		ConsumerID: "ws-linux",
		Tiers:      TierConfig{DefaultRoot: defaultRoot},
	})
	var cowErr *CowRefusalError
	if !errors.As(err, &cowErr) {
		t.Fatalf("expected *CowRefusalError on EXDEV, got %v", err)
	}
	if cowErr.RequiredBytes != int64(len(payload)) {
		t.Fatalf("RequiredBytes = %d, want %d", cowErr.RequiredBytes, len(payload))
	}
	if _, statErr := os.Stat(dstFail); !os.IsNotExist(statErr) {
		t.Fatalf("partial target %s should be cleaned up on refusal", dstFail)
	}

	// Case 2: AllowFullCopy=true -> succeeds and attributes bytes to ws-linux.
	resFull, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest:        validDigestA,
		SourcePath:    srcDir,
		TargetPath:    dstFail,
		Mode:          ModeCOW,
		ConsumerID:    "ws-linux",
		AllowFullCopy: true,
		Tiers:         TierConfig{DefaultRoot: defaultRoot},
	})
	if err != nil {
		t.Fatalf("AllowFullCopy failed: %v", err)
	}
	if !resFull.FullCopy || resFull.BytesCopied != int64(len(payload)) {
		t.Fatalf("unexpected full-copy result: %+v", resFull)
	}
	ledger := &ConsumerLedger{Root: defaultRoot}
	u, err := ledger.Usage("ws-linux")
	if err != nil || u.BytesCopied != int64(len(payload)) {
		t.Fatalf("unexpected ConsumerUsage: (%+v, %v)", u, err)
	}

	// Case 3: ficlone succeeds -> Cloned=true, BytesCopied=0.
	ficloneSyscall = func(dstFd, srcFd int) error {
		return nil
	}
	dstClone := filepath.Join(tmp, "ws", "cloned")
	resClone, err := ExposeArtifact(context.Background(), ExposeRequest{
		Digest:     validDigestA,
		SourcePath: srcDir,
		TargetPath: dstClone,
		Mode:       ModeCOW,
		ConsumerID: "ws-linux",
		Tiers:      TierConfig{DefaultRoot: defaultRoot},
	})
	if err != nil {
		t.Fatalf("cloned ExposeArtifact failed: %v", err)
	}
	if !resClone.Cloned || resClone.CloneMechanism != "reflink" || resClone.BytesCopied != 0 {
		t.Fatalf("unexpected clone result: %+v", resClone)
	}
}
