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
	"slices"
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
	root, err := os.OpenRoot(rootAbs)
	if err != nil {
		return ExtractResult{}, fmt.Errorf("open extract root %s: %w", rootAbs, err)
	}
	defer root.Close()

	switch format {
	case "", FormatRaw:
		return extractRaw(archivePath, root, limits)
	case FormatTar:
		f, err := os.Open(archivePath)
		if err != nil {
			return ExtractResult{}, err
		}
		defer f.Close()
		return extractTarStream(f, root, 0, limits)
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
		return extractTarStream(gz, root, st.Size(), limits)
	case FormatZip:
		return extractZip(archivePath, root, limits)
	case FormatTarZst:
		return ExtractResult{}, fmt.Errorf("archive format %q is unsupported in v1: tar.zst needs a vendored pure-Go zstd decoder (SDA-D1); use one of the supported v1 formats: raw, tar, tar.gz, tgz, zip", format)
	default:
		return ExtractResult{}, fmt.Errorf("unsupported archive format %q", format)
	}
}

func extractRaw(srcPath string, root *os.Root, limits ExtractLimits) (ExtractResult, error) {
	st, err := os.Stat(srcPath)
	if err != nil {
		return ExtractResult{}, err
	}
	if st.Size() > limits.MaxUncompressedBytes {
		return ExtractResult{}, fmt.Errorf("raw payload size %d exceeds max uncompressed cap %d", st.Size(), limits.MaxUncompressedBytes)
	}
	sf, err := os.Open(srcPath)
	if err != nil {
		return ExtractResult{}, err
	}
	defer sf.Close()
	if err := root.Remove("payload"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ExtractResult{}, err
	}
	df, err := root.OpenFile("payload", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return ExtractResult{}, err
	}
	n, copyErr := io.Copy(df, io.LimitReader(sf, limits.MaxUncompressedBytes+1))
	closeErr := df.Close()
	if copyErr != nil {
		_ = root.Remove("payload")
		return ExtractResult{}, copyErr
	}
	if closeErr != nil {
		_ = root.Remove("payload")
		return ExtractResult{}, closeErr
	}
	if n > limits.MaxUncompressedBytes {
		_ = root.Remove("payload")
		return ExtractResult{}, fmt.Errorf("raw payload exceeds max uncompressed cap %d", limits.MaxUncompressedBytes)
	}
	return ExtractResult{Entries: 1, UncompressedBytes: n}, nil
}

func extractTarStream(r io.Reader, root *os.Root, compressedSize int64, limits ExtractLimits) (ExtractResult, error) {
	tr := tar.NewReader(r)
	var res ExtractResult
	maxBytes := effectiveUncompressedCap(compressedSize, limits)
	symlinks := make(map[string]string)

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

		if err := ensureNoSymlinkParent(root, rel); err != nil {
			return res, err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			mode := safeDirMode(fs.FileMode(hdr.Mode))
			if err := ensureDir(root, rel, mode); err != nil {
				return res, err
			}
		case tar.TypeReg:
			if hdr.Size < 0 {
				return res, fmt.Errorf("negative file size for %q", hdr.Name)
			}
			if res.UncompressedBytes+hdr.Size > maxBytes {
				return res, fmt.Errorf("archive uncompressed size exceeds cap (%d bytes)", maxBytes)
			}
			if err := ensureDir(root, filepath.Dir(rel), 0o755); err != nil {
				return res, err
			}
			mode := safeFileMode(fs.FileMode(hdr.Mode))
			n, err := writeLimitedFile(root, rel, tr, mode, maxBytes-res.UncompressedBytes)
			if err != nil {
				return res, fmt.Errorf("extract %q: %w", hdr.Name, err)
			}
			res.UncompressedBytes += n
		case tar.TypeSymlink:
			if err := validateLinkTarget(root, rel, hdr.Linkname); err != nil {
				return res, fmt.Errorf("symlink %q -> %q rejected: %w", hdr.Name, hdr.Linkname, err)
			}
			if err := ensureDir(root, filepath.Dir(rel), 0o755); err != nil {
				return res, err
			}
			if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return res, err
			}
			if err := root.Symlink(hdr.Linkname, rel); err != nil {
				return res, err
			}
			symlinks[rel] = hdr.Linkname
		case tar.TypeLink:
			linkRel, linkRoot, err := sanitizeArchivePath(hdr.Linkname)
			if err != nil || linkRoot {
				return res, fmt.Errorf("hardlink %q -> %q rejected: invalid target", hdr.Name, hdr.Linkname)
			}
			if err := ensureNoSymlinkParent(root, linkRel); err != nil {
				return res, fmt.Errorf("hardlink %q -> %q rejected: %w", hdr.Name, hdr.Linkname, err)
			}
			if st, err := root.Lstat(linkRel); err != nil || st.Mode()&os.ModeSymlink != 0 {
				return res, fmt.Errorf("hardlink %q -> %q rejected: target missing or symlink", hdr.Name, hdr.Linkname)
			}
			if err := ensureDir(root, filepath.Dir(rel), 0o755); err != nil {
				return res, err
			}
			if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return res, err
			}
			if err := root.Link(linkRel, rel); err != nil {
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
	if err := verifyExtractedSymlinks(root, symlinks); err != nil {
		return res, err
	}
	return res, nil
}

func extractZip(archivePath string, root *os.Root, limits ExtractLimits) (ExtractResult, error) {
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
	symlinks := make(map[string]string)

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

		if err := ensureNoSymlinkParent(root, rel); err != nil {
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
			if err := validateLinkTarget(root, rel, linkTarget); err != nil {
				return res, fmt.Errorf("zip symlink %q -> %q rejected: %w", zf.Name, linkTarget, err)
			}
			if err := ensureDir(root, filepath.Dir(rel), 0o755); err != nil {
				return res, err
			}
			if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return res, err
			}
			if err := root.Symlink(linkTarget, rel); err != nil {
				return res, err
			}
			symlinks[rel] = linkTarget
			continue
		}

		if zf.FileInfo().IsDir() {
			if err := ensureDir(root, rel, safeDirMode(mode)); err != nil {
				return res, err
			}
			continue
		}

		if res.UncompressedBytes+int64(zf.UncompressedSize64) > maxBytes {
			return res, fmt.Errorf("archive uncompressed size exceeds cap (%d bytes)", maxBytes)
		}
		if err := ensureDir(root, filepath.Dir(rel), 0o755); err != nil {
			return res, err
		}
		rc, err := zf.Open()
		if err != nil {
			return res, err
		}
		n, writeErr := writeLimitedFile(root, rel, rc, safeFileMode(mode), maxBytes-res.UncompressedBytes)
		closeErr := rc.Close()
		if writeErr != nil {
			return res, fmt.Errorf("extract %q: %w", zf.Name, writeErr)
		}
		if closeErr != nil {
			return res, closeErr
		}
		res.UncompressedBytes += n
	}

	if err := verifyExtractedSymlinks(root, symlinks); err != nil {
		return res, err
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

const maxSymlinkHops = 40

func validateLinkTargetSyntax(linkTarget string) error {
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
	return nil
}

// validateLinkTarget validates both lexical containment and component-by-component
// symlink resolution through existing symlinks inside root so chained relative
// symlinks cannot escape the extraction root.
func validateLinkTarget(root *os.Root, entryRel, linkTarget string) error {
	if err := validateLinkTargetSyntax(linkTarget); err != nil {
		return err
	}
	entrySlash := filepath.ToSlash(entryRel)
	baseDir := path.Dir(entrySlash)
	resolved := path.Clean(path.Join(baseDir, linkTarget))
	if resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
		return fmt.Errorf("symlink escapes extraction root (resolves to %q)", resolved)
	}

	var cur []string
	if baseDir != "." && baseDir != "" {
		for _, seg := range strings.Split(baseDir, "/") {
			if seg != "" && seg != "." {
				cur = append(cur, seg)
			}
		}
	}

	queue := strings.Split(linkTarget, "/")
	hops := 0
	for len(queue) > 0 {
		seg := queue[0]
		queue = queue[1:]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(cur) == 0 {
				return fmt.Errorf("symlink escapes extraction root through symlink chain")
			}
			cur = cur[:len(cur)-1]
			continue
		}

		cur = append(cur, seg)
		relCur := filepath.FromSlash(strings.Join(cur, "/"))
		st, err := root.Lstat(relCur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return fmt.Errorf("symlink loop or excessive symlink depth")
			}
			nextTarget, err := root.Readlink(relCur)
			if err != nil {
				return err
			}
			if err := validateLinkTargetSyntax(nextTarget); err != nil {
				return fmt.Errorf("symlink chain target %q rejected: %w", nextTarget, err)
			}
			cur = cur[:len(cur)-1]
			queue = append(strings.Split(nextTarget, "/"), queue...)
		}
	}
	return nil
}

// verifyExtractedSymlinks re-validates every symlink created during extraction
// once all entries are in place, catching reverse-ordered symlink chains.
func verifyExtractedSymlinks(root *os.Root, symlinks map[string]string) error {
	if len(symlinks) == 0 {
		return nil
	}
	rels := make([]string, 0, len(symlinks))
	for rel := range symlinks {
		rels = append(rels, rel)
	}
	slices.Sort(rels)
	for _, rel := range rels {
		st, err := root.Lstat(rel)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		if st.Mode()&os.ModeSymlink == 0 {
			continue
		}
		target, err := root.Readlink(rel)
		if err != nil {
			return err
		}
		if err := validateLinkTarget(root, rel, target); err != nil {
			_ = root.Remove(rel)
			return fmt.Errorf("symlink %q -> %q rejected: %w", rel, target, err)
		}
	}
	return nil
}

// ensureNoSymlinkParent verifies that no existing directory component between
// root and the parent of rel is a symlink.
func ensureNoSymlinkParent(root *os.Root, rel string) error {
	dir := filepath.Dir(rel)
	if dir == "." || dir == "" {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		if cur == "" {
			cur = part
		} else {
			cur = filepath.Join(cur, part)
		}
		st, err := root.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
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

func ensureDir(root *os.Root, dir string, perm fs.FileMode) error {
	if dir == "." || dir == "" {
		return nil
	}
	if st, err := root.Lstat(dir); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("directory path %q is a symlink", dir)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return root.MkdirAll(dir, perm)
}

func writeLimitedFile(root *os.Root, rel string, r io.Reader, mode fs.FileMode, remaining int64) (int64, error) {
	if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	df, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(df, io.LimitReader(r, remaining+1))
	closeErr := df.Close()
	if copyErr != nil {
		_ = root.Remove(rel)
		return n, copyErr
	}
	if closeErr != nil {
		_ = root.Remove(rel)
		return n, closeErr
	}
	if n > remaining {
		_ = root.Remove(rel)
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
