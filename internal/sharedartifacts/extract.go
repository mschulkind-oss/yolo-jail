package sharedartifacts

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ArchiveFormat identifies the payload format of a downloaded artifact.
type ArchiveFormat string

const (
	FormatRaw    ArchiveFormat = "raw"
	FormatTar    ArchiveFormat = "tar"
	FormatTarGz  ArchiveFormat = "tar.gz"
	FormatTgz    ArchiveFormat = "tgz"
	FormatTarZst ArchiveFormat = "tar.zst"
	FormatZip    ArchiveFormat = "zip"
)

const (
	// DefaultMaxEntries is the default archive entry limit per SDA-D8.
	DefaultMaxEntries = 50_000
	// DefaultMaxExpansionRatio is the default compressed-to-uncompressed cap per SDA-D8.
	DefaultMaxExpansionRatio int64 = 100
	// DefaultMaxUncompressedBytes is the default 64 GiB uncompressed cap per SDA-D8.
	DefaultMaxUncompressedBytes int64 = 64 << 30
)

// ExtractLimits bounds hardened archive extraction (SDA-D1, SDA-D8).
type ExtractLimits struct {
	MaxEntries           int
	MaxExpansionRatio    int64
	MaxUncompressedBytes int64
}

func (l ExtractLimits) withDefaults() ExtractLimits {
	if l.MaxEntries <= 0 {
		l.MaxEntries = DefaultMaxEntries
	}
	if l.MaxExpansionRatio <= 0 {
		l.MaxExpansionRatio = DefaultMaxExpansionRatio
	}
	if l.MaxUncompressedBytes <= 0 {
		l.MaxUncompressedBytes = DefaultMaxUncompressedBytes
	}
	return l
}

// ExtractResult summarizes a completed hardened extraction.
type ExtractResult struct {
	Entries           int   `json:"entries"`
	UncompressedBytes int64 `json:"uncompressed_bytes"`
}

// ExtractArchive verifies and extracts archivePath into destDir without executing
// any host code. destDir must be an existing or creatable directory.
func ExtractArchive(archivePath, destDir string, format ArchiveFormat, limits ExtractLimits) (ExtractResult, error) {
	limits = limits.withDefaults()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return ExtractResult{}, fmt.Errorf("create extract destination %s: %w", destDir, err)
	}
	rootAbs, err := filepath.Abs(destDir)
	if err != nil {
		return ExtractResult{}, err
	}

	switch format {
	case "", FormatRaw:
		return extractRaw(archivePath, rootAbs, limits)
	case FormatTar:
		f, err := os.Open(archivePath)
		if err != nil {
			return ExtractResult{}, err
		}
		defer f.Close()
		return extractTarStream(f, rootAbs, 0, limits)
	case FormatTarGz, FormatTgz:
		st, err := os.Stat(archivePath)
		if err != nil {
			return ExtractResult{}, err
		}
		f, err := os.Open(archivePath)
		if err != nil {
			return ExtractResult{}, err
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return ExtractResult{}, fmt.Errorf("open gzip stream: %w", err)
		}
		defer gz.Close()
		return extractTarStream(gz, rootAbs, st.Size(), limits)
	case FormatZip:
		return extractZip(archivePath, rootAbs, limits)
	case FormatTarZst:
		return ExtractResult{}, fmt.Errorf("archive format %q is unsupported in v1: tar.zst needs a vendored pure-Go zstd decoder (SDA-D1); use one of the supported v1 formats: raw, tar, tar.gz, tgz, zip", format)
	default:
		return ExtractResult{}, fmt.Errorf("unsupported archive format %q", format)
	}
}

func extractRaw(srcPath, destDir string, limits ExtractLimits) (ExtractResult, error) {
	st, err := os.Stat(srcPath)
	if err != nil {
		return ExtractResult{}, err
	}
	if st.Size() > limits.MaxUncompressedBytes {
		return ExtractResult{}, fmt.Errorf("raw payload size %d exceeds max uncompressed cap %d", st.Size(), limits.MaxUncompressedBytes)
	}
	dstPath := filepath.Join(destDir, "payload")
	sf, err := os.Open(srcPath)
	if err != nil {
		return ExtractResult{}, err
	}
	defer sf.Close()
	df, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return ExtractResult{}, err
	}
	n, copyErr := io.Copy(df, io.LimitReader(sf, limits.MaxUncompressedBytes+1))
	closeErr := df.Close()
	if copyErr != nil {
		return ExtractResult{}, copyErr
	}
	if closeErr != nil {
		return ExtractResult{}, closeErr
	}
	if n > limits.MaxUncompressedBytes {
		_ = os.Remove(dstPath)
		return ExtractResult{}, fmt.Errorf("raw payload exceeds max uncompressed cap %d", limits.MaxUncompressedBytes)
	}
	return ExtractResult{Entries: 1, UncompressedBytes: n}, nil
}

func extractTarStream(r io.Reader, rootAbs string, compressedSize int64, limits ExtractLimits) (ExtractResult, error) {
	tr := tar.NewReader(r)
	var res ExtractResult
	maxBytes := effectiveUncompressedCap(compressedSize, limits)

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, fmt.Errorf("read tar header: %w", err)
		}

		res.Entries++
		if res.Entries > limits.MaxEntries {
			return res, fmt.Errorf("archive entry count exceeds cap of %d", limits.MaxEntries)
		}

		if err := rejectSpecialMode(hdr.Name, fs.FileMode(hdr.Mode)); err != nil {
			return res, err
		}

		rel, isRoot, err := sanitizeArchivePath(hdr.Name)
		if err != nil {
			return res, err
		}
		if isRoot {
			continue
		}

		targetPath := filepath.Join(rootAbs, rel)
		if err := ensureNoSymlinkParent(rootAbs, rel); err != nil {
			return res, err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			mode := safeDirMode(fs.FileMode(hdr.Mode))
			if err := os.MkdirAll(targetPath, mode); err != nil {
				return res, err
			}
		case tar.TypeReg:
			if hdr.Size < 0 {
				return res, fmt.Errorf("negative file size for %q", hdr.Name)
			}
			if res.UncompressedBytes+hdr.Size > maxBytes {
				return res, fmt.Errorf("archive uncompressed size exceeds cap (%d bytes)", maxBytes)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return res, err
			}
			mode := safeFileMode(fs.FileMode(hdr.Mode))
			n, err := writeLimitedFile(targetPath, tr, mode, maxBytes-res.UncompressedBytes)
			if err != nil {
				return res, fmt.Errorf("extract %q: %w", hdr.Name, err)
			}
			res.UncompressedBytes += n
		case tar.TypeSymlink:
			if err := validateLinkTarget(rel, hdr.Linkname); err != nil {
				return res, fmt.Errorf("symlink %q -> %q rejected: %w", hdr.Name, hdr.Linkname, err)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return res, err
			}
			_ = os.Remove(targetPath)
			if err := os.Symlink(hdr.Linkname, targetPath); err != nil {
				return res, err
			}
		case tar.TypeLink:
			linkRel, linkRoot, err := sanitizeArchivePath(hdr.Linkname)
			if err != nil || linkRoot {
				return res, fmt.Errorf("hardlink %q -> %q rejected: invalid target", hdr.Name, hdr.Linkname)
			}
			if err := ensureNoSymlinkParent(rootAbs, linkRel); err != nil {
				return res, fmt.Errorf("hardlink %q -> %q rejected: %w", hdr.Name, hdr.Linkname, err)
			}
			linkTarget := filepath.Join(rootAbs, linkRel)
			if st, err := os.Lstat(linkTarget); err != nil || st.Mode()&os.ModeSymlink != 0 {
				return res, fmt.Errorf("hardlink %q -> %q rejected: target missing or symlink", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return res, err
			}
			_ = os.Remove(targetPath)
			if err := os.Link(linkTarget, targetPath); err != nil {
				return res, err
			}
		case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			return res, fmt.Errorf("device or fifo node %q is forbidden", hdr.Name)
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			// Metadata headers handled by archive/tar.
		default:
			return res, fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
		}
	}
	return res, nil
}

func extractZip(archivePath, rootAbs string, limits ExtractLimits) (ExtractResult, error) {
	st, err := os.Stat(archivePath)
	if err != nil {
		return ExtractResult{}, err
	}
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return ExtractResult{}, fmt.Errorf("open zip archive: %w", err)
	}
	defer zr.Close()

	var res ExtractResult
	maxBytes := effectiveUncompressedCap(st.Size(), limits)

	for _, zf := range zr.File {
		res.Entries++
		if res.Entries > limits.MaxEntries {
			return res, fmt.Errorf("archive entry count exceeds cap of %d", limits.MaxEntries)
		}

		mode := zf.Mode()
		if err := rejectSpecialMode(zf.Name, mode); err != nil {
			return res, err
		}

		rel, isRoot, err := sanitizeArchivePath(zf.Name)
		if err != nil {
			return res, err
		}
		if isRoot {
			continue
		}

		targetPath := filepath.Join(rootAbs, rel)
		if err := ensureNoSymlinkParent(rootAbs, rel); err != nil {
			return res, err
		}

		if mode&os.ModeSymlink != 0 {
			rc, err := zf.Open()
			if err != nil {
				return res, err
			}
			linkBytes, err := io.ReadAll(io.LimitReader(rc, 4096))
			_ = rc.Close()
			if err != nil {
				return res, err
			}
			linkTarget := string(linkBytes)
			if err := validateLinkTarget(rel, linkTarget); err != nil {
				return res, fmt.Errorf("zip symlink %q -> %q rejected: %w", zf.Name, linkTarget, err)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return res, err
			}
			_ = os.Remove(targetPath)
			if err := os.Symlink(linkTarget, targetPath); err != nil {
				return res, err
			}
			continue
		}

		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, safeDirMode(mode)); err != nil {
				return res, err
			}
			continue
		}

		if res.UncompressedBytes+int64(zf.UncompressedSize64) > maxBytes {
			return res, fmt.Errorf("archive uncompressed size exceeds cap (%d bytes)", maxBytes)
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return res, err
		}
		rc, err := zf.Open()
		if err != nil {
			return res, err
		}
		n, writeErr := writeLimitedFile(targetPath, rc, safeFileMode(mode), maxBytes-res.UncompressedBytes)
		closeErr := rc.Close()
		if writeErr != nil {
			return res, fmt.Errorf("extract %q: %w", zf.Name, writeErr)
		}
		if closeErr != nil {
			return res, closeErr
		}
		res.UncompressedBytes += n
	}

	return res, nil
}

func effectiveUncompressedCap(compressedSize int64, limits ExtractLimits) int64 {
	capBytes := limits.MaxUncompressedBytes
	if compressedSize > 0 && limits.MaxExpansionRatio > 0 {
		// Guard against int64 overflow.
		if compressedSize <= limits.MaxUncompressedBytes/limits.MaxExpansionRatio {
			ratioCap := compressedSize * limits.MaxExpansionRatio
			if ratioCap < capBytes {
				capBytes = ratioCap
			}
		}
	}
	return capBytes
}

func rejectSpecialMode(name string, mode fs.FileMode) error {
	if mode&(os.ModeSetuid|os.ModeSetgid) != 0 || mode&0o6000 != 0 {
		return fmt.Errorf("setuid/setgid bits on %q are forbidden", name)
	}
	if mode&(os.ModeDevice|os.ModeCharDevice|os.ModeNamedPipe|os.ModeSocket) != 0 {
		return fmt.Errorf("device/special node %q is forbidden", name)
	}
	return nil
}

func sanitizeArchivePath(raw string) (rel string, isRoot bool, err error) {
	if raw == "" {
		return "", false, fmt.Errorf("empty archive entry path")
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", false, fmt.Errorf("NUL byte in archive path %q", raw)
	}
	if strings.ContainsRune(raw, '\\') {
		return "", false, fmt.Errorf("backslash in archive path %q is forbidden", raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", false, fmt.Errorf("absolute archive path %q is forbidden", raw)
	}
	// Reject Windows-style drive prefixes like C:foo.
	if len(raw) >= 2 && raw[1] == ':' {
		return "", false, fmt.Errorf("drive-qualified archive path %q is forbidden", raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", false, fmt.Errorf("path traversal %q is forbidden", raw)
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", true, nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false, fmt.Errorf("path traversal %q is forbidden", raw)
	}
	return filepath.FromSlash(cleaned), false, nil
}

func validateLinkTarget(entryRel, linkTarget string) error {
	if linkTarget == "" {
		return fmt.Errorf("empty symlink target")
	}
	if strings.ContainsRune(linkTarget, '\x00') || strings.ContainsRune(linkTarget, '\\') {
		return fmt.Errorf("invalid characters in symlink target")
	}
	if strings.HasPrefix(linkTarget, "/") {
		return fmt.Errorf("absolute symlink target is forbidden")
	}
	if len(linkTarget) >= 2 && linkTarget[1] == ':' {
		return fmt.Errorf("drive-qualified symlink target is forbidden")
	}
	entrySlash := filepath.ToSlash(entryRel)
	resolved := path.Clean(path.Join(path.Dir(entrySlash), linkTarget))
	if resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
		return fmt.Errorf("symlink escapes extraction root (resolves to %q)", resolved)
	}
	return nil
}

// ensureNoSymlinkParent verifies that no existing directory component between
// rootAbs and the parent of rel is a symlink.
func ensureNoSymlinkParent(rootAbs, rel string) error {
	dir := filepath.Dir(rel)
	if dir == "." || dir == "" {
		return nil
	}
	cur := rootAbs
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("parent path %q is a symlink", cur)
		}
	}
	return nil
}

func writeLimitedFile(dst string, r io.Reader, mode fs.FileMode, remaining int64) (int64, error) {
	df, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(df, io.LimitReader(r, remaining+1))
	closeErr := df.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return n, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return n, closeErr
	}
	if n > remaining {
		_ = os.Remove(dst)
		return n, fmt.Errorf("uncompressed size exceeds remaining budget (%d bytes)", remaining)
	}
	return n, nil
}

func safeDirMode(m fs.FileMode) fs.FileMode {
	perm := m.Perm() &^ 0o6000
	if perm == 0 {
		return 0o755
	}
	return perm | 0o700
}

func safeFileMode(m fs.FileMode) fs.FileMode {
	perm := m.Perm() &^ 0o6000
	if perm == 0 {
		return 0o644
	}
	return perm
}
