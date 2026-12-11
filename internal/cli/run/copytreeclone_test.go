package run

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func overlayFixture(t *testing.T) (src, dst string) {
	t.Helper()
	src, dst = t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "tool"), []byte("bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	return src, dst
}

func copyOverlay(t *testing.T, src, dst string) {
	t.Helper()
	root, err := os.OpenRoot(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := copyTreeLinksBeneath(src, root, ".", stagedFileMode); err != nil {
		t.Fatal(err)
	}
}

// The overlay copy asks for a clone of every regular file, through the production walk, and lands
// the staged mode on what the clone made.
func TestOverlayCopyTriesACloneForEveryFile(t *testing.T) {
	var cloned []string
	old := cloneFileInDir
	cloneFileInDir = func(p string, dir *os.File, name string) error {
		cloned = append(cloned, name)
		in, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir.Name(), name), in, 0o600)
	}
	t.Cleanup(func() { cloneFileInDir = old })
	src, dst := overlayFixture(t)
	copyOverlay(t, src, dst)
	if len(cloned) != 1 || cloned[0] != "tool" {
		t.Fatalf("clone attempts = %v, want [tool]", cloned)
	}
	fi, err := os.Stat(filepath.Join(dst, "tool"))
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("delivered mode = %v, %v; want 0755", fi, err)
	}
	if sfi, _ := os.Stat(filepath.Join(src, "tool")); os.SameFile(sfi, fi) {
		t.Fatal("the delivered file is the source inode (MMP-D35)")
	}
}

// A filesystem that cannot or will not clone still gets the bytes, as an independent inode.
func TestOverlayCopyFallsBackToBytesWhenCloneIsRefused(t *testing.T) {
	for _, errno := range []error{syscall.ENOTSUP, syscall.EXDEV, syscall.EPERM} {
		old := cloneFileInDir
		cloneFileInDir = func(string, *os.File, string) error { return errno }
		src, dst := overlayFixture(t)
		copyOverlay(t, src, dst)
		cloneFileInDir = old
		got, err := os.ReadFile(filepath.Join(dst, "tool"))
		if err != nil || string(got) != "bytes" {
			t.Fatalf("%v: fallback copy = %q, %v", errno, got, err)
		}
		fi, _ := os.Stat(filepath.Join(dst, "tool"))
		sfi, _ := os.Stat(filepath.Join(src, "tool"))
		if os.SameFile(sfi, fi) || fi.Mode().Perm() != 0o755 {
			t.Fatalf("%v: fallback not an independent 0755 file (%v)", errno, fi.Mode())
		}
	}
}
