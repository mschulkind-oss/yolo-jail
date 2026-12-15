//go:build darwin

package macosuser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCloneOrCopyFileUsesClonefileAndFallsBackOnError(t *testing.T) {
	root := evalTempDir(t)
	src := filepath.Join(root, "src.txt")
	if err := os.WriteFile(src, []byte("hello-apfs"), 0o640); err != nil {
		t.Fatal(err)
	}

	// Normal darwin path: clonefile (or fallback if test filesystem is non-APFS).
	dst := filepath.Join(root, "dst.txt")
	if err := cloneOrCopyFile(src, dst, 0o640); err != nil {
		t.Fatalf("cloneOrCopyFile: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "hello-apfs" {
		t.Fatalf("dst = (%q, %v), want hello-apfs", got, err)
	}
	fi, err := os.Stat(dst)
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("dst mode = (%v, %v), want 0640", fi.Mode().Perm(), err)
	}

	// Forced clonefile error -> transparent regular-copy fallback.
	orig := clonefileFn
	t.Cleanup(func() { clonefileFn = orig })
	called := false
	clonefileFn = func(string, string, int) error {
		called = true
		return errors.New("EXDEV")
	}
	dstFallback := filepath.Join(root, "dst-fallback.txt")
	if err := cloneOrCopyFile(src, dstFallback, 0o640); err != nil {
		t.Fatalf("cloneOrCopyFile fallback: %v", err)
	}
	if !called {
		t.Fatal("expected clonefileFn to be called before fallback")
	}
	gotFB, err := os.ReadFile(dstFallback)
	if err != nil || string(gotFB) != "hello-apfs" {
		t.Fatalf("fallback dst = (%q, %v), want hello-apfs", gotFB, err)
	}
}
