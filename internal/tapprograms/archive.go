package tapprograms

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
)

// maxExtractedBinaryBytes bounds a single extracted binary read to avoid unbounded memory use.
const maxExtractedBinaryBytes = 512 << 20 // 512 MiB

// ExtractBinary extracts the executable for bin from archivePath (either an archive or a raw
// binary). When relPath is non-empty, it matches that exact cleaned relative path inside the
// archive; otherwise it matches the unique regular file whose basename is bin.
func ExtractBinary(archivePath, bin, relPath string) ([]byte, error) {
	raw, err := os.ReadFile(archivePath)
	if err != nil {
		return nil, fmt.Errorf("reading cached brew download: %w", err)
	}
	if len(raw) == 0 {
		return nil, errors.New("cached brew download is empty")
	}

	switch {
	case isGzip(raw):
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("opening gzip archive: %w", err)
		}
		defer func() { _ = gr.Close() }()
		return extractFromTar(gr, bin, relPath)

	case isZip(raw):
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, fmt.Errorf("opening zip archive: %w", err)
		}
		return extractFromZip(zr, bin, relPath)

	case isBzip2(raw):
		return extractFromTar(bzip2.NewReader(bytes.NewReader(raw)), bin, relPath)

	case isXZ(raw):
		cmd := exec.Command("xz", "-dc")
		cmd.Stdin = bytes.NewReader(raw)
		decompressed, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("decompressing xz archive: %w", err)
		}
		return extractFromTar(bytes.NewReader(decompressed), bin, relPath)

	case isTar(raw):
		return extractFromTar(bytes.NewReader(raw), bin, relPath)

	default:
		// Raw executable (not an archive).
		if relPath != "" && relPath != bin {
			return nil, fmt.Errorf("download is a single file, not an archive containing path %q", relPath)
		}
		return raw, nil
	}
}

func isGzip(b []byte) bool { return len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b }
func isZip(b []byte) bool {
	return len(b) >= 4 && b[0] == 'P' && b[1] == 'K' && b[2] == 0x03 && b[3] == 0x04
}
func isBzip2(b []byte) bool { return len(b) >= 3 && b[0] == 'B' && b[1] == 'Z' && b[2] == 'h' }
func isXZ(b []byte) bool {
	return len(b) >= 6 && bytes.Equal(b[:6], []byte{0xfd, '7', 'z', 'X', 'Z', 0x00})
}
func isTar(b []byte) bool {
	return len(b) >= 263 && bytes.Equal(b[257:262], []byte("ustar"))
}

func cleanArchivePath(name string) string {
	p := strings.TrimPrefix(name, "./")
	p = strings.TrimPrefix(p, "/")
	return path.Clean(p)
}

func extractFromTar(r io.Reader, bin, relPath string) ([]byte, error) {
	tr := tar.NewReader(r)
	var matches []string
	var matchedBytes []byte
	var allRegular []string

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading tar archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := cleanArchivePath(hdr.Name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			continue
		}
		allRegular = append(allRegular, clean)
		want := (relPath != "" && clean == relPath) || (relPath == "" && path.Base(clean) == bin)
		if !want {
			continue
		}
		matches = append(matches, clean)
		if len(matches) == 1 {
			data, err := io.ReadAll(io.LimitReader(tr, maxExtractedBinaryBytes+1))
			if err != nil {
				return nil, fmt.Errorf("reading %q from tar archive: %w", clean, err)
			}
			if int64(len(data)) > maxExtractedBinaryBytes {
				return nil, fmt.Errorf("archive entry %q exceeds maximum size", clean)
			}
			matchedBytes = data
		}
	}
	return finishExtract(bin, relPath, matches, allRegular, matchedBytes)
}

func extractFromZip(zr *zip.Reader, bin, relPath string) ([]byte, error) {
	var matches []string
	var matchedFile *zip.File
	var allRegular []string

	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		clean := cleanArchivePath(f.Name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			continue
		}
		allRegular = append(allRegular, clean)
		want := (relPath != "" && clean == relPath) || (relPath == "" && path.Base(clean) == bin)
		if !want {
			continue
		}
		matches = append(matches, clean)
		if len(matches) == 1 {
			matchedFile = f
		}
	}
	if len(matches) != 1 {
		return finishExtract(bin, relPath, matches, allRegular, nil)
	}
	rc, err := matchedFile.Open()
	if err != nil {
		return nil, fmt.Errorf("opening %q in zip archive: %w", matches[0], err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxExtractedBinaryBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %q from zip archive: %w", matches[0], err)
	}
	if int64(len(data)) > maxExtractedBinaryBytes {
		return nil, fmt.Errorf("archive entry %q exceeds maximum size", matches[0])
	}
	return data, nil
}

func finishExtract(bin, relPath string, matches, allRegular []string, matchedBytes []byte) ([]byte, error) {
	if len(matches) == 1 {
		return matchedBytes, nil
	}
	sort.Strings(matches)
	sort.Strings(allRegular)
	if len(matches) > 1 {
		return nil, fmt.Errorf("found %d files named %q in archive (%s); set the pack program's \"path\" key to pick one",
			len(matches), bin, strings.Join(matches, ", "))
	}
	if relPath != "" {
		return nil, fmt.Errorf("path %q not found in archive (candidates: %s); check the pack program's \"path\" key",
			relPath, summarizeCandidates(allRegular))
	}
	return nil, fmt.Errorf("no executable named %q found in archive (archive may be a source tarball; candidates: %s); set \"path\" if the binary has another name",
		bin, summarizeCandidates(allRegular))
}

func summarizeCandidates(paths []string) string {
	if len(paths) == 0 {
		return "none"
	}
	const limit = 8
	if len(paths) <= limit {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s, ... (%d total)", strings.Join(paths[:limit], ", "), len(paths))
}
