package reflink

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCopyFileAndFallbackPreserveBytesAndModes(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.sh")
	want := bytes.Repeat([]byte("yolo-reflink-payload\n"), 2048)
	if err := os.WriteFile(src, want, 0o644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "dst.sh")
	if _, err := CopyFile(src, dst, 0o755); err != nil {
		t.Fatalf("CopyFile: %v", err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("copied content mismatch: got %d bytes, want %d bytes", len(got), len(want))
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %o, want 0755", st.Mode().Perm())
	}

	// CopyFile must fail with EEXIST rather than clobbering an existing file.
	if _, err := CopyFile(src, dst, 0o644); !os.IsExist(err) {
		t.Fatalf("expected os.IsExist error on existing dst, got %v", err)
	}

	// Unlinking src must leave dst readable and intact (own inode).
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	gotAfterUnlink, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotAfterUnlink, want) {
		t.Fatalf("dst content changed after src unlink")
	}
}

func TestCloneOrCopyFileWithBuffer(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in.bin")
	dst := filepath.Join(dir, "out.bin")
	want := []byte("hello reflink buffer")
	if err := os.WriteFile(src, want, 0o600); err != nil {
		t.Fatal(err)
	}

	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if _, err := CloneOrCopyFile(in, out, buf); err != nil {
		out.Close()
		t.Fatalf("CloneOrCopyFile: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
