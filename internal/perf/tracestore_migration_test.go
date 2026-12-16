package perf

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyStoreTree copies src to dst with fresh inode numbers, preserving 0700/0600 permissions,
// simulating a cross-filesystem migration (cp -a / rsync / btrfs subvolume move).
func copyStoreTree(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMigratedTraceStoreAdmitsNewTracesAndPrunesOld(t *testing.T) {
	base := t.TempDir()
	rootA := filepath.Join(base, "root-a")
	privA := filepath.Join(base, "priv-a")

	storeA, err := OpenTraceStore(rootA, privA)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Published pending trace (oldest).
	pubID := "11111111111111111111111111111111"
	pubMeta := TraceMetadata{
		Trace:     pubID,
		Kind:      "launch",
		Start:     1000,
		Jail:      "jail0001",
		Workspace: "ws000001",
		Version:   "0.22.0",
		Commit:    "abcdef123456",
	}
	claimPub, err := storeA.MintPending(pubID, pubMeta.Start)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claimPub.PublishPending(pubMeta); err != nil {
		t.Fatal(err)
	}
	if err := claimPub.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. Interrupted pending trace (second oldest).
	pendID := "22222222222222222222222222222222"
	claimPend, err := storeA.MintPending(pendID, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if err := claimPend.Close(); err != nil {
		t.Fatal(err)
	}

	// 3. Non-pending published trace (third oldest).
	plainID := "33333333333333333333333333333333"
	plainMeta := TraceMetadata{
		Trace:     plainID,
		Kind:      "launch",
		Start:     3000,
		Jail:      "jail0003",
		Workspace: "ws000003",
		Version:   "0.22.0",
		Commit:    "abcdef123456",
	}
	claimPlain, err := storeA.Mint(plainMeta)
	if err != nil {
		t.Fatal(err)
	}
	if err := claimPlain.Close(); err != nil {
		t.Fatal(err)
	}

	if err := storeA.Close(); err != nil {
		t.Fatal(err)
	}

	// Migrate both roots to brand-new directories with brand-new inode numbers.
	rootB := filepath.Join(base, "root-b")
	privB := filepath.Join(base, "priv-b")
	copyStoreTree(t, rootA, rootB)
	copyStoreTree(t, privA, privB)

	// Record .identity bytes before Usage to verify zero-write inventory.
	idBefore, err := os.ReadFile(filepath.Join(rootB, pubID, ".identity"))
	if err != nil {
		t.Fatal(err)
	}

	storeB, err := OpenTraceStore(rootB, privB)
	if err != nil {
		t.Fatal(err)
	}
	defer storeB.Close()

	usage, err := storeB.Usage()
	if err != nil {
		t.Fatalf("Usage on migrated store failed: %v", err)
	}
	if usage.Traces != 3 {
		t.Fatalf("Usage.Traces = %d, want 3", usage.Traces)
	}
	idAfter, err := os.ReadFile(filepath.Join(rootB, pubID, ".identity"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(idBefore, idAfter) {
		t.Fatal("Usage mutated .identity on migrated entry")
	}

	// Migrated entries remain strictly read-only: Join must be refused.
	if c, err := storeB.Join(pubID); err == nil {
		_ = c.Close()
		t.Fatal("Join succeeded on migrated trace; want refusal")
	}

	// Minting a new trace when at capacity prunes the oldest migrated entry (pubID) and succeeds.
	prevMax := maxRetainedTraces
	maxRetainedTraces = 3
	t.Cleanup(func() { maxRetainedTraces = prevMax })

	newID := "44444444444444444444444444444444"
	newMeta := TraceMetadata{
		Trace:     newID,
		Kind:      "launch",
		Start:     4000,
		Jail:      "jail0004",
		Workspace: "ws000004",
		Version:   "0.23.0",
		Commit:    "123456abcdef",
	}
	claimNew, err := storeB.MintPending(newID, newMeta.Start)
	if err != nil {
		t.Fatalf("MintPending on full migrated store failed: %v", err)
	}
	if _, err := claimNew.PublishPending(newMeta); err != nil {
		t.Fatalf("PublishPending on migrated store failed: %v", err)
	}
	if err := claimNew.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(rootB, pubID)); !os.IsNotExist(err) {
		t.Fatalf("oldest migrated entry %s was not pruned (stat err=%v)", pubID, err)
	}
	if _, err := os.Stat(filepath.Join(rootB, pendID)); err != nil {
		t.Fatalf("second migrated entry %s should still exist: %v", pendID, err)
	}
}

func TestSameRootInodeMismatchRemainsDeclined(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	priv := filepath.Join(base, "priv")

	store, err := OpenTraceStore(root, priv)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	claim, err := store.MintPending(id, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := claim.Close(); err != nil {
		t.Fatal(err)
	}

	// Replace lock file via write-then-rename while the original still exists so ext4/tmpfs
	// cannot immediately reuse the freed inode, and verify the inode actually changed.
	lockPath := filepath.Join(root, id, "lock")
	oldInfo, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	lockNew := lockPath + ".new"
	if err := os.WriteFile(lockNew, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(lockNew, lockPath); err != nil {
		t.Fatal(err)
	}
	newInfo, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(oldInfo, newInfo) {
		t.Fatalf("fixture failed to replace %s with a distinct inode", lockPath)
	}

	_, err = store.Usage()
	if err == nil {
		t.Fatal("Usage succeeded despite same-root lock inode tampering; want decline")
	}
	if !strings.Contains(err.Error(), filepath.Join(root, id)) || !strings.Contains(err.Error(), "rm -rf") {
		t.Fatalf("decline error should name offending path and rm -rf cleanup, got: %v", err)
	}
}

func TestMigratedCorruptSealRemainsDeclined(t *testing.T) {
	base := t.TempDir()
	rootA := filepath.Join(base, "root-a")
	privA := filepath.Join(base, "priv-a")

	storeA, err := OpenTraceStore(rootA, privA)
	if err != nil {
		t.Fatal(err)
	}
	id := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	meta := TraceMetadata{
		Trace:     id,
		Kind:      "launch",
		Start:     1000,
		Jail:      "jail0001",
		Workspace: "ws000001",
		Version:   "0.22.0",
		Commit:    "abcdef123456",
	}
	claim, err := storeA.MintPending(id, meta.Start)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claim.PublishPending(meta); err != nil {
		t.Fatal(err)
	}
	if err := claim.Close(); err != nil {
		t.Fatal(err)
	}
	if err := storeA.Close(); err != nil {
		t.Fatal(err)
	}

	rootB := filepath.Join(base, "root-b")
	privB := filepath.Join(base, "priv-b")
	copyStoreTree(t, rootA, rootB)
	copyStoreTree(t, privA, privB)

	// Corrupt one byte of .publication-seal.
	sealPath := filepath.Join(rootB, id, ".publication-seal")
	seal, err := os.ReadFile(sealPath)
	if err != nil {
		t.Fatal(err)
	}
	seal[len(seal)-1] ^= 0xff
	if err := os.WriteFile(sealPath, seal, 0o600); err != nil {
		t.Fatal(err)
	}

	storeB, err := OpenTraceStore(rootB, privB)
	if err != nil {
		t.Fatal(err)
	}
	defer storeB.Close()

	_, err = storeB.Usage()
	if err == nil {
		t.Fatal("Usage succeeded on migrated entry with corrupt seal; want decline")
	}
	if !strings.Contains(err.Error(), filepath.Join(rootB, id)) || !strings.Contains(err.Error(), "rm -rf") {
		t.Fatalf("decline error should name offending path and rm -rf cleanup, got: %v", err)
	}
}
