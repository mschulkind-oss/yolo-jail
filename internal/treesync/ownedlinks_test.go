package treesync

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncOwnedLinksPreservesOnlyPlannedLinksAndDirectoryInode(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	external := filepath.Join(t.TempDir(), "external")
	if err := os.WriteFile(external, []byte("untouched"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(src, "chosen"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "chosen/SKILL.md"), []byte("private"), 0644); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(t.TempDir(), "jail-path")
	if err := os.Symlink(dangling, filepath.Join(src, "chosen/scripts")); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(src, dst); err == nil {
		t.Fatal("ordinary Sync accepted a link")
	}
	before, _ := os.Stat(dst)
	if err := os.Symlink(external, filepath.Join(dst, "stale")); err != nil {
		t.Fatal(err)
	}
	plan := map[string]string{"chosen/scripts": dangling}
	if changed, err := SyncOwnedLinks(src, dst, plan); err != nil || !changed {
		t.Fatalf("sync: %v %v", changed, err)
	}
	after, _ := os.Stat(dst)
	if !os.SameFile(before, after) {
		t.Fatal("bound destination inode replaced")
	}
	if target, err := os.Readlink(filepath.Join(dst, "chosen/scripts")); err != nil || target != dangling {
		t.Fatalf("link: %q %v", target, err)
	}
	if data, err := os.ReadFile(external); err != nil || string(data) != "untouched" {
		t.Fatal("stale link target touched")
	}
	if changed, err := SyncOwnedLinks(src, dst, plan); err != nil || changed {
		t.Fatalf("unchanged sync: %v %v", changed, err)
	}
	if _, err := SyncOwnedLinks(src, dst, map[string]string{"chosen/scripts": "/wrong"}); err == nil {
		t.Fatal("unplanned target allowed")
	}
}

func TestSyncOwnedLinksReplacesExistingDirectoryWithPlannedSymlink(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	externalDir := t.TempDir()
	externalFile := filepath.Join(externalDir, "keep.md")
	if err := os.WriteFile(externalFile, []byte("host-store-file"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Destination starts with a real directory tree (e.g. a previously copied skill).
	oldNested := filepath.Join(dst, "impeccable", "reference", "degraded")
	if err := os.MkdirAll(oldNested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldNested, "asset-producer.md"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Source replaces that directory with a planned symlink pointing outside dst.
	if err := os.Symlink(externalDir, filepath.Join(src, "impeccable")); err != nil {
		t.Fatal(err)
	}
	plan := map[string]string{"impeccable": externalDir}

	changed, err := SyncOwnedLinks(src, dst, plan)
	if err != nil {
		t.Fatalf("SyncOwnedLinks replacing directory with symlink failed: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true when replacing directory with symlink")
	}
	target, err := os.Readlink(filepath.Join(dst, "impeccable"))
	if err != nil || target != externalDir {
		t.Fatalf("dst link = %q (%v), want %q", target, err, externalDir)
	}
	if data, err := os.ReadFile(externalFile); err != nil || string(data) != "host-store-file" {
		t.Fatalf("external target modified: %q (%v)", string(data), err)
	}

	// Also verify replacing a nested directory with a regular file does not try to
	// remove former descendants through the new file.
	src2 := t.TempDir()
	dst2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dst2, "dir", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst2, "dir", "sub", "leaf.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src2, "dir"), []byte("now-a-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := SyncOwnedLinks(src2, dst2, nil); err != nil || !changed {
		t.Fatalf("SyncOwnedLinks replacing directory with file: changed=%v err=%v", changed, err)
	}
	if got, err := os.ReadFile(filepath.Join(dst2, "dir")); err != nil || string(got) != "now-a-file" {
		t.Fatalf("dst2/dir = %q (%v), want now-a-file", string(got), err)
	}
}
