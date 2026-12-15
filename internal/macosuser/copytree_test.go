package macosuser

import (
	"os"
	"path/filepath"
	"testing"
)

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCopyTreeCopiesDirsFilesModesAndSymlinksWithoutDereferencing(t *testing.T) {
	root := evalTempDir(t)
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	outside := filepath.Join(root, "outside-secret")
	if err := os.WriteFile(outside, []byte("host-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "nested", "ro-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "nested", "script.sh"), []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "nested", "ro-dir", "data.txt"), []byte("payload"), 0o444); err != nil {
		t.Fatal(err)
	}
	// Make source dir read-only to confirm copyTree creates dst dirs writable.
	if err := os.Chmod(filepath.Join(src, "nested", "ro-dir"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(src, "nested", "ro-dir"), 0o755)
	})
	if err := os.Symlink(outside, filepath.Join(src, "link-to-outside")); err != nil {
		t.Fatal(err)
	}

	if err := copyTree(src, dst); err != nil {
		t.Fatalf("copyTree: %v", err)
	}

	gotBytes, err := os.ReadFile(filepath.Join(dst, "nested", "ro-dir", "data.txt"))
	if err != nil || string(gotBytes) != "payload" {
		t.Fatalf("data.txt = (%q, %v), want %q", gotBytes, err, "payload")
	}
	scriptInfo, err := os.Lstat(filepath.Join(dst, "nested", "script.sh"))
	if err != nil || scriptInfo.Mode().Perm() != 0o755 {
		t.Fatalf("script.sh mode = (%v, %v), want 0755", scriptInfo.Mode().Perm(), err)
	}
	linkInfo, err := os.Lstat(filepath.Join(dst, "link-to-outside"))
	if err != nil || linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link-to-outside should remain a symlink, got (%v, %v)", linkInfo, err)
	}
	linkTarget, err := os.Readlink(filepath.Join(dst, "link-to-outside"))
	if err != nil || linkTarget != outside {
		t.Fatalf("link target = (%q, %v), want %q", linkTarget, err, outside)
	}
}

func TestCopyTreeErrorsOnMissingOrNonDirSource(t *testing.T) {
	root := evalTempDir(t)
	if err := copyTree(filepath.Join(root, "missing"), filepath.Join(root, "dst")); err == nil {
		t.Fatal("expected error for missing source")
	}
	fileSrc := filepath.Join(root, "file")
	if err := os.WriteFile(fileSrc, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(fileSrc, filepath.Join(root, "dst")); err == nil {
		t.Fatal("expected error for non-directory source")
	}
}
