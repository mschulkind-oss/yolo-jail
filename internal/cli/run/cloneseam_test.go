package run

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/reflink"
)

// recordClones swaps the cloneOrCopy seam for one that counts its calls and records whether
// each call cloned. The real CloneOrCopyFile still runs, so bytes and modes are the real ones.
func recordClones(t *testing.T) *[]bool {
	t.Helper()
	var cloned []bool
	orig := cloneOrCopy
	cloneOrCopy = func(in, out *os.File, buf []byte) (bool, error) {
		c, err := orig(in, out, buf)
		cloned = append(cloned, c)
		return c, err
	}
	t.Cleanup(func() { cloneOrCopy = orig })
	return &cloned
}

// forceFallback swaps the cloneOrCopy seam for one that never clones: it copies with io.Copy
// and reports cloned=false, as a filesystem without FICLONE does. It counts its calls, so the
// fallback tests run the same way on every filesystem.
func forceFallback(t *testing.T) *int {
	t.Helper()
	var n int
	orig := cloneOrCopy
	cloneOrCopy = func(in, out *os.File, _ []byte) (bool, error) {
		n++
		_, err := io.Copy(out, in)
		return false, err
	}
	t.Cleanup(func() { cloneOrCopy = orig })
	return &n
}

func writeSrc(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestCopyFileBeneathReachesCloneOrCopy(t *testing.T) {
	calls := recordClones(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src.sh")
	want := bytes.Repeat([]byte("copy-file-beneath\n"), 512)
	writeSrc(t, src, want, 0o755)
	root := filepath.Join(dir, "state")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := copyFileBeneath(src, root, "sub/dst.sh"); err != nil {
		t.Fatalf("copyFileBeneath: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("copyFileBeneath reached CloneOrCopyFile %d times, want 1", len(*calls))
	}
	got, err := os.ReadFile(filepath.Join(root, "sub", "dst.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("bytes differ: got %d, want %d", len(got), len(want))
	}
	st, err := os.Stat(filepath.Join(root, "sub", "dst.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %o, want 0755", st.Mode().Perm())
	}
}

func TestCopyFileBeneathReplacesPlantedLinkWithoutWritingThrough(t *testing.T) {
	recordClones(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeSrc(t, src, []byte("new"), 0o644)
	root := filepath.Join(dir, "state")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(dir, "host-victim")
	if err := os.WriteFile(victim, []byte("host bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(root, "dst")); err != nil {
		t.Fatal(err)
	}

	if err := copyFileBeneath(src, root, "dst"); err != nil {
		t.Fatalf("copyFileBeneath: %v", err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "host bytes" {
		t.Fatalf("host file written through a planted link: %q", got)
	}
	if fi, err := os.Lstat(filepath.Join(root, "dst")); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("dst is not a regular file after copy: %v", err)
	}
}

func TestCopyTreeBeneathExceptReachesCloneOrCopy(t *testing.T) {
	calls := recordClones(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "tree")
	if err := os.MkdirAll(filepath.Join(src, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSrc(t, filepath.Join(src, "bin", "run.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeSrc(t, filepath.Join(src, "README"), []byte("plain\n"), 0o644)
	writeSrc(t, filepath.Join(src, "skipme"), []byte("skip\n"), 0o644)
	root := filepath.Join(dir, "state")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	if err := copyTreeBeneathExcept(src, r, "dest", "skipme"); err != nil {
		t.Fatalf("copyTreeBeneathExcept: %v", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("copyTreeBeneathExcept reached CloneOrCopyFile %d times, want 2 (skipme excluded)", len(*calls))
	}
	if _, err := os.Stat(filepath.Join(root, "dest", "skipme")); !os.IsNotExist(err) {
		t.Fatalf("skipped entry was copied: %v", err)
	}
	for name, want := range map[string]os.FileMode{"bin/run.sh": 0o755, "README": 0o644} {
		st, err := os.Stat(filepath.Join(root, "dest", name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Fatalf("%s mode = %o, want %o", name, st.Mode().Perm(), want)
		}
	}
	got, _ := os.ReadFile(filepath.Join(root, "dest", "bin", "run.sh"))
	if string(got) != "#!/bin/sh\n" {
		t.Fatalf("run.sh bytes = %q", got)
	}
}

func TestCopyRegularReachesCloneOrCopy(t *testing.T) {
	calls := recordClones(t)
	dir := t.TempDir()
	want := bytes.Repeat([]byte("pack-tree-file\n"), 256)
	from := filepath.Join(dir, "from")
	writeSrc(t, from, want, 0o755)
	to := filepath.Join(dir, "to")

	if err := copyRegular(from, to); err != nil {
		t.Fatalf("copyRegular: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("copyRegular reached CloneOrCopyFile %d times, want 1", len(*calls))
	}
	got, _ := os.ReadFile(to)
	if !bytes.Equal(got, want) {
		t.Fatalf("bytes differ: got %d, want %d", len(got), len(want))
	}
	st, err := os.Stat(to)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %o, want 0755", st.Mode().Perm())
	}

	plain := filepath.Join(dir, "plain")
	writeSrc(t, plain, []byte("x"), 0o600)
	dst := filepath.Join(dir, "plain-out")
	if err := copyRegular(plain, dst); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(dst); st.Mode().Perm() != 0o644 {
		t.Fatalf("non-exec mode = %o, want 0644", st.Mode().Perm())
	}
}

// TestLiveFICLONEThroughTheHelpers runs the real reflink seam and checks that the cloned flag
// comes back true. It skips on a filesystem without reflink support (ext4, tmpfs, overlayfs),
// where the fallback tests above are the coverage.
func TestLiveFICLONEThroughTheHelpers(t *testing.T) {
	dir := t.TempDir()
	probeSrc := filepath.Join(dir, "probe-src")
	if err := os.WriteFile(probeSrc, []byte("probe"), 0o644); err != nil {
		t.Fatal(err)
	}
	probeDst := filepath.Join(dir, "probe-dst")
	if c, err := reflink.CopyFile(probeSrc, probeDst, 0o644); err != nil || !c {
		t.Skipf("filesystem does not support FICLONE here (cloned=%v err=%v)", c, err)
	}

	calls := recordClones(t)
	src := filepath.Join(dir, "live-src")
	want := bytes.Repeat([]byte("live-clone\n"), 4096)
	writeSrc(t, src, want, 0o644)
	if err := copyRegular(src, filepath.Join(dir, "live-dst")); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || !(*calls)[0] {
		t.Fatalf("copyRegular on a clone-capable filesystem did not clone: %v", *calls)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "live-dst"))
	if !bytes.Equal(got, want) {
		t.Fatal("cloned bytes differ")
	}
}

func TestCopyFileBeneathFallbackKeepsBytesAndMode(t *testing.T) {
	n := forceFallback(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src.sh")
	want := []byte("#!/bin/sh\necho fallback\n")
	writeSrc(t, src, want, 0o755)
	root := filepath.Join(dir, "state")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyFileBeneath(src, root, "sub/dst.sh"); err != nil {
		t.Fatalf("copyFileBeneath: %v", err)
	}
	if *n != 1 {
		t.Fatalf("fallback seam called %d times, want 1", *n)
	}
	dst := filepath.Join(root, "sub", "dst.sh")
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, want) {
		t.Fatalf("fallback bytes = %q, want %q", got, want)
	}
	if st, _ := os.Stat(dst); st.Mode().Perm() != 0o755 {
		t.Fatalf("fallback mode = %o, want 0755", st.Mode().Perm())
	}
}

func TestCopyTreeBeneathExceptFallbackKeepsBytesAndModes(t *testing.T) {
	n := forceFallback(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "tree")
	if err := os.MkdirAll(filepath.Join(src, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSrc(t, filepath.Join(src, "bin", "run.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeSrc(t, filepath.Join(src, "README"), []byte("plain\n"), 0o644)
	root := filepath.Join(dir, "state")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := copyTreeBeneathExcept(src, r, "dest", ""); err != nil {
		t.Fatalf("copyTreeBeneathExcept: %v", err)
	}
	if *n != 2 {
		t.Fatalf("fallback seam called %d times, want 2", *n)
	}
	for name, want := range map[string]struct {
		mode os.FileMode
		data string
	}{"bin/run.sh": {0o755, "#!/bin/sh\n"}, "README": {0o644, "plain\n"}} {
		p := filepath.Join(root, "dest", name)
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want.mode {
			t.Fatalf("%s mode = %o, want %o", name, st.Mode().Perm(), want.mode)
		}
		if got, _ := os.ReadFile(p); string(got) != want.data {
			t.Fatalf("%s bytes = %q, want %q", name, got, want.data)
		}
	}
}

func TestCopyRegularFallbackKeepsBytesAndModes(t *testing.T) {
	n := forceFallback(t)
	dir := t.TempDir()
	from := filepath.Join(dir, "from")
	want := []byte("pack-tree fallback\n")
	writeSrc(t, from, want, 0o755)
	to := filepath.Join(dir, "to")
	if err := copyRegular(from, to); err != nil {
		t.Fatalf("copyRegular: %v", err)
	}
	if *n != 1 {
		t.Fatalf("fallback seam called %d times, want 1", *n)
	}
	if got, _ := os.ReadFile(to); !bytes.Equal(got, want) {
		t.Fatalf("fallback bytes = %q, want %q", got, want)
	}
	if st, _ := os.Stat(to); st.Mode().Perm() != 0o755 {
		t.Fatalf("fallback mode = %o, want 0755", st.Mode().Perm())
	}
}

// A destination that is a hard link to its source must not be truncated before it is read:
// the source's bytes survive every helper.
func TestCopyFileBeneathHardLinkSourceSurvives(t *testing.T) {
	forceFallback(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "state")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("shared inode bytes\n")
	src := filepath.Join(root, "shared")
	writeSrc(t, src, want, 0o644)
	if err := copyFileBeneath(src, root, "shared"); err != nil {
		t.Fatalf("copyFileBeneath: %v", err)
	}
	if got, _ := os.ReadFile(src); !bytes.Equal(got, want) {
		t.Fatalf("source erased by a copy onto its hard link: %q", got)
	}
}

func TestCopyTreeBeneathExceptHardLinkSourceSurvives(t *testing.T) {
	forceFallback(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "tree")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("tree shared bytes\n")
	srcFile := filepath.Join(src, "run.sh")
	writeSrc(t, srcFile, want, 0o755)
	root := filepath.Join(dir, "state")
	if err := os.MkdirAll(filepath.Join(root, "dest"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(srcFile, filepath.Join(root, "dest", "run.sh")); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := copyTreeBeneathExcept(src, r, "dest", ""); err != nil {
		t.Fatalf("copyTreeBeneathExcept: %v", err)
	}
	if got, _ := os.ReadFile(srcFile); !bytes.Equal(got, want) {
		t.Fatalf("source erased by a copy onto its hard link: %q", got)
	}
	if st, _ := os.Stat(srcFile); st.Mode().Perm() != 0o755 {
		t.Fatalf("exec bit lost on hard-linked file: %o", st.Mode().Perm())
	}
}

func TestCopyRegularHardLinkSourceSurvives(t *testing.T) {
	forceFallback(t)
	dir := t.TempDir()
	from := filepath.Join(dir, "from")
	want := []byte("regular shared bytes\n")
	writeSrc(t, from, want, 0o644)
	to := filepath.Join(dir, "to")
	if err := os.Link(from, to); err != nil {
		t.Fatal(err)
	}
	if err := copyRegular(from, to); err != nil {
		t.Fatalf("copyRegular: %v", err)
	}
	if got, _ := os.ReadFile(from); !bytes.Equal(got, want) {
		t.Fatalf("source erased by a copy onto its hard link: %q", got)
	}
}
