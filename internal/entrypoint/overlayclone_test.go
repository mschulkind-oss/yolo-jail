package entrypoint

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// overlayclone_test.go pins copyFileAt's copy-on-write arm at its call site: a clone that works is
// used and given the delivered mode, a clone the platform cannot make falls back to a byte copy,
// any other clone error is reported, and every result is an independent inode (MMP-D35).

func stubClone(t *testing.T, fn func(from string, dirfd int, name string) error) *int {
	t.Helper()
	old := cloneFileAt
	n := 0
	cloneFileAt = func(from string, dirfd int, name string) error { n++; return fn(from, dirfd, name) }
	t.Cleanup(func() { cloneFileAt = old })
	return &n
}

func cloneFixture(t *testing.T) (src, dstDir string, dirfd int) {
	t.Helper()
	root := t.TempDir()
	src = filepath.Join(root, "staged")
	if err := os.WriteFile(src, []byte("payload"), 0o444); err != nil {
		t.Fatal(err)
	}
	dstDir = filepath.Join(root, "home")
	if err := os.Mkdir(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(dstDir, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(fd) })
	return src, dstDir, fd
}

func TestCopyFileAtUsesACloneWhenTheFilesystemMakesOne(t *testing.T) {
	src, dir, fd := cloneFixture(t)
	calls := stubClone(t, func(from string, dirfd int, name string) error {
		// A clone arrives with its own inode and the staged mode, possibly wider than asked.
		return os.WriteFile(filepath.Join(dir, name), []byte("payload"), 0o666)
	})
	if err := copyFileAt(src, 0o444, fd, "f", "f"); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("clone tried %d times, want 1", *calls)
	}
	fi, err := os.Lstat(filepath.Join(dir, "f"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o444 {
		t.Errorf("delivered mode %v, want 0444", fi.Mode().Perm())
	}
}

func TestCopyFileAtFallsBackToABytesCopyWhenACloneIsUnavailable(t *testing.T) {
	for _, errno := range []error{unix.ENOTSUP, unix.EXDEV, unix.EPERM} {
		t.Run(errno.Error(), func(t *testing.T) {
			src, dir, fd := cloneFixture(t)
			calls := stubClone(t, func(string, int, string) error { return errno })
			if err := copyFileAt(src, 0o444, fd, "f", "f"); err != nil {
				t.Fatalf("a refused clone failed the delivery instead of copying: %v", err)
			}
			if *calls != 1 {
				t.Fatalf("clone tried %d times, want 1", *calls)
			}
			got := filepath.Join(dir, "f")
			if b, _ := os.ReadFile(got); string(b) != "payload" {
				t.Fatalf("delivered bytes %q", b)
			}
			gi, _ := os.Lstat(got)
			si, _ := os.Lstat(src)
			if os.SameFile(gi, si) || gi.Mode().Perm() != 0o444 {
				t.Errorf("fallback copy shares the staged inode or has mode %v (MMP-D35)", gi.Mode().Perm())
			}
		})
	}
}

func TestCopyFileAtReportsACloneErrorThatIsNotAnUnavailableClone(t *testing.T) {
	src, dir, fd := cloneFixture(t)
	stubClone(t, func(string, int, string) error { return unix.EEXIST })
	if err := copyFileAt(src, 0o444, fd, "f", "f"); err == nil {
		t.Fatal("an EEXIST from the clone was swallowed")
	}
	if _, err := os.Lstat(filepath.Join(dir, "f")); err == nil {
		t.Error("a failed clone fell back and wrote the name anyway")
	}
}

func TestClonedDeliveryIsInvalidatedByAContentChange(t *testing.T) {
	src, dir, fd := cloneFixture(t)
	stubClone(t, func(from string, dirfd int, name string) error {
		return os.WriteFile(filepath.Join(dir, name), []byte("payload"), 0o444)
	})
	if err := copyFileAt(src, 0o444, fd, "f", "f"); err != nil {
		t.Fatal(err)
	}
	si, _ := os.Lstat(src)
	if !sameCopyAt(src, si, fd, "f") {
		t.Fatal("an unchanged clone is not recognized as current")
	}
	if err := os.Chmod(src, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("payloaX"), 0o644); err != nil {
		t.Fatal(err)
	}
	si, _ = os.Lstat(src)
	if sameCopyAt(src, si, fd, "f") {
		t.Fatal("a changed staged file still counts as delivered")
	}
}
