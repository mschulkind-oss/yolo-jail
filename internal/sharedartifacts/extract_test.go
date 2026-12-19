package sharedartifacts

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tarSpec struct {
	name     string
	typeflag byte
	body     string
	linkname string
	mode     int64
}

func buildTarBytes(t *testing.T, specs []tarSpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, s := range specs {
		mode := s.mode
		if mode == 0 {
			if s.typeflag == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		tf := s.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     s.name,
			Typeflag: tf,
			Size:     int64(len(s.body)),
			Linkname: s.linkname,
			Mode:     mode,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader(%s): %v", s.name, err)
		}
		if tf == tar.TypeReg && len(s.body) > 0 {
			if _, err := tw.Write([]byte(s.body)); err != nil {
				t.Fatalf("Write(%s): %v", s.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("Close tar: %v", err)
	}
	return buf.Bytes()
}

func writeTarGzFile(t *testing.T, path string, specs []tarSpec) {
	t.Helper()
	raw := buildTarBytes(t, specs)
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	if err := os.WriteFile(path, gzBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestExtractArchiveValidFormats(t *testing.T) {
	tmp := t.TempDir()

	// tar.gz with regular file, subdir, and safe relative symlink.
	tgzPath := filepath.Join(tmp, "valid.tar.gz")
	writeTarGzFile(t, tgzPath, []tarSpec{
		{name: "dir/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "dir/hello.txt", typeflag: tar.TypeReg, body: "hello-world", mode: 0o644},
		{name: "dir/link.txt", typeflag: tar.TypeSymlink, linkname: "hello.txt", mode: 0o777},
	})
	outTgz := filepath.Join(tmp, "out-tgz")
	res, err := ExtractArchive(tgzPath, outTgz, FormatTarGz, ExtractLimits{})
	if err != nil {
		t.Fatalf("extract valid tar.gz: %v", err)
	}
	if res.Entries != 3 || res.UncompressedBytes != int64(len("hello-world")) {
		t.Fatalf("unexpected ExtractResult: %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(outTgz, "dir", "hello.txt"))
	if err != nil || string(got) != "hello-world" {
		t.Fatalf("read extracted file: got (%q, %v)", got, err)
	}

	// zip with regular file.
	zipPath := filepath.Join(tmp, "valid.zip")
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, err := zw.Create("sub/data.bin")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("zip-bytes"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, zbuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	outZip := filepath.Join(tmp, "out-zip")
	zres, err := ExtractArchive(zipPath, outZip, FormatZip, ExtractLimits{})
	if err != nil {
		t.Fatalf("extract valid zip: %v", err)
	}
	if zres.Entries != 1 || zres.UncompressedBytes != int64(len("zip-bytes")) {
		t.Fatalf("unexpected zip ExtractResult: %+v", zres)
	}
}

func TestExtractTarRejectsMaliciousEntries(t *testing.T) {
	cases := []struct {
		name  string
		specs []tarSpec
		want  string
	}{
		{
			name:  "dotdot traversal",
			specs: []tarSpec{{name: "../escape.txt", typeflag: tar.TypeReg, body: "x"}},
			want:  "traversal",
		},
		{
			name:  "nested dotdot traversal",
			specs: []tarSpec{{name: "a/../../escape.txt", typeflag: tar.TypeReg, body: "x"}},
			want:  "traversal",
		},
		{
			name:  "absolute path",
			specs: []tarSpec{{name: "/etc/passwd", typeflag: tar.TypeReg, body: "x"}},
			want:  "absolute",
		},
		{
			name:  "symlink escape relative",
			specs: []tarSpec{{name: "sub/bad", typeflag: tar.TypeSymlink, linkname: "../../outside"}},
			want:  "escapes",
		},
		{
			name:  "symlink escape absolute",
			specs: []tarSpec{{name: "bad", typeflag: tar.TypeSymlink, linkname: "/etc/shadow"}},
			want:  "absolute symlink",
		},
		{
			name: "write through symlink parent",
			specs: []tarSpec{
				{name: "dir", typeflag: tar.TypeSymlink, linkname: "."},
				{name: "dir/file.txt", typeflag: tar.TypeReg, body: "x"},
			},
			want: "is a symlink",
		},
		{
			name:  "hardlink escape",
			specs: []tarSpec{{name: "hl", typeflag: tar.TypeLink, linkname: "../outside"}},
			want:  "hardlink",
		},
		{
			name:  "char device node",
			specs: []tarSpec{{name: "devnull", typeflag: tar.TypeChar, mode: 0o666}},
			want:  "forbidden",
		},
		{
			name:  "block device node",
			specs: []tarSpec{{name: "sda", typeflag: tar.TypeBlock, mode: 0o660}},
			want:  "forbidden",
		},
		{
			name:  "fifo node",
			specs: []tarSpec{{name: "pipe", typeflag: tar.TypeFifo, mode: 0o600}},
			want:  "forbidden",
		},
		{
			name:  "setuid bit",
			specs: []tarSpec{{name: "suid", typeflag: tar.TypeReg, body: "x", mode: 0o4755}},
			want:  "setuid",
		},
		{
			name:  "setgid bit",
			specs: []tarSpec{{name: "sgid", typeflag: tar.TypeReg, body: "x", mode: 0o2755}},
			want:  "setuid/setgid",
		},
	}

	tmp := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(tmp, strings.ReplaceAll(tc.name, " ", "_")+".tar")
			if err := os.WriteFile(p, buildTarBytes(t, tc.specs), 0o644); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(tmp, "dest-"+strings.ReplaceAll(tc.name, " ", "_"))
			_, err := ExtractArchive(p, dest, FormatTar, ExtractLimits{})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestExtractZipRejectsTraversalSymlinkEscapeAndSetuid(t *testing.T) {
	tmp := t.TempDir()

	// Traversal in zip.
	t.Run("zip traversal", func(t *testing.T) {
		p := filepath.Join(tmp, "trav.zip")
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("../evil.txt")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
		_ = zw.Close()
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		_, err = ExtractArchive(p, filepath.Join(tmp, "out1"), FormatZip, ExtractLimits{})
		if err == nil || !strings.Contains(err.Error(), "traversal") {
			t.Fatalf("expected traversal error, got %v", err)
		}
	})

	// Zip symlink escape.
	t.Run("zip symlink escape", func(t *testing.T) {
		p := filepath.Join(tmp, "sym.zip")
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		hdr := &zip.FileHeader{Name: "sub/link"}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("../../etc/passwd"))
		_ = zw.Close()
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		_, err = ExtractArchive(p, filepath.Join(tmp, "out2"), FormatZip, ExtractLimits{})
		if err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected symlink escape error, got %v", err)
		}
	})

	// Zip setuid.
	t.Run("zip setuid", func(t *testing.T) {
		p := filepath.Join(tmp, "suid.zip")
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		hdr := &zip.FileHeader{Name: "bin/suid"}
		hdr.SetMode(os.ModeSetuid | 0o755)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
		_ = zw.Close()
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		_, err = ExtractArchive(p, filepath.Join(tmp, "out3"), FormatZip, ExtractLimits{})
		if err == nil || !strings.Contains(err.Error(), "setuid") {
			t.Fatalf("expected setuid error, got %v", err)
		}
	})
}

func TestExtractEnforcesCapsAndBombProtection(t *testing.T) {
	tmp := t.TempDir()

	// Entry count cap.
	t.Run("max entries", func(t *testing.T) {
		p := filepath.Join(tmp, "many.tar")
		specs := make([]tarSpec, 5)
		for i := range specs {
			specs[i] = tarSpec{name: string(rune('a'+i)) + ".txt", typeflag: tar.TypeReg, body: "x"}
		}
		_ = os.WriteFile(p, buildTarBytes(t, specs), 0o644)
		_, err := ExtractArchive(p, filepath.Join(tmp, "out-many"), FormatTar, ExtractLimits{MaxEntries: 3})
		if err == nil || !strings.Contains(err.Error(), "entry count exceeds cap") {
			t.Fatalf("expected entry count cap error, got %v", err)
		}
	})

	// Uncompressed byte cap.
	t.Run("max uncompressed bytes", func(t *testing.T) {
		p := filepath.Join(tmp, "big.tar")
		_ = os.WriteFile(p, buildTarBytes(t, []tarSpec{
			{name: "big.bin", typeflag: tar.TypeReg, body: strings.Repeat("A", 1024)},
		}), 0o644)
		_, err := ExtractArchive(p, filepath.Join(tmp, "out-big"), FormatTar, ExtractLimits{MaxUncompressedBytes: 512})
		if err == nil || !strings.Contains(err.Error(), "exceeds cap") {
			t.Fatalf("expected uncompressed cap error, got %v", err)
		}
	})

	// Gzip expansion ratio bomb (>100x).
	t.Run("gzip expansion bomb", func(t *testing.T) {
		p := filepath.Join(tmp, "bomb.tar.gz")
		zeros := strings.Repeat("\x00", 2*1024*1024) // 2 MiB of zeros compresses to ~2 KiB (>100x)
		writeTarGzFile(t, p, []tarSpec{
			{name: "zeros.bin", typeflag: tar.TypeReg, body: zeros},
		})
		_, err := ExtractArchive(p, filepath.Join(tmp, "out-bomb"), FormatTarGz, ExtractLimits{MaxExpansionRatio: 100})
		if err == nil || !strings.Contains(err.Error(), "exceeds cap") {
			t.Fatalf("expected expansion ratio cap error, got %v", err)
		}
	})
}

func TestExtractArchiveTarZstRefusedInV1(t *testing.T) {
	tmp := t.TempDir()
	archive := filepath.Join(tmp, "payload.tar.zst")
	if err := os.WriteFile(archive, []byte("not really zstd"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(tmp, "out")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := ExtractArchive(archive, dest, FormatTarZst, ExtractLimits{})
	if err == nil {
		t.Fatal("expected tar.zst refusal")
	}
	for _, want := range []string{"tar.zst", "unsupported in v1", "raw, tar, tar.gz, tgz, zip"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err.Error(), want)
		}
	}
}
