package buildcache

import (
	"archive/tar"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultMaxSnapshotsPerScope is the per-(pack, contribution, platform) LRU cap
	// enforced after each snapshot commit (CBC-D5).
	DefaultMaxSnapshotsPerScope = 5

	// SnapshotFormatTarGzip is the archive format recorded in SnapshotMeta.
	SnapshotFormatTarGzip = "tar+gzip"
)

// SnapshotMeta is the sidecar metadata written beside each <entry-sha256-16>.tar.gz
// snapshot in build-cache-keyed/ (CBC-D4).
type SnapshotMeta struct {
	Version   int       `json:"version"`
	Format    string    `json:"format"`
	Scope     string    `json:"scope"`
	Key       string    `json:"key"`
	CreatedAt time.Time `json:"created_at"`
	Paths     []string  `json:"paths"`
}

// Store manages host-only keyed build-cache snapshots under Root (paths.SealedKeyedCacheDir).
type Store struct {
	Root        string
	MaxPerScope int
	Now         func() time.Time
}

func (s *Store) maxPerScope() int {
	if s != nil && s.MaxPerScope > 0 {
		return s.MaxPerScope
	}
	return DefaultMaxSnapshotsPerScope
}

func (s *Store) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ScopeID returns the 16-hex-char namespace directory name for (pack, kind, target, platform).
func ScopeID(packName, contribKind, target, platform string) string {
	normPlatform := strings.ReplaceAll(platform, "/", "-")
	sum := sha256.Sum256([]byte(packName + "\x00" + contribKind + "\x00" + target + "\x00" + normPlatform))
	return hex.EncodeToString(sum[:8])
}

// EntryID returns the 16-hex-char snapshot filename stem for a rendered cache key.
func EntryID(renderedKey string) string {
	sum := sha256.Sum256([]byte(renderedKey))
	return hex.EncodeToString(sum[:8])
}

// RestoreEntryResult describes the outcome of restoring one build_caches entry.
type RestoreEntryResult struct {
	// Key is the rendered exact key for this entry.
	Key string
	// MatchedKey is the snapshot key that matched ("exact" or "prefix"), empty on miss.
	MatchedKey string
	// Hit is "exact", "prefix", or "miss".
	Hit string
	// ExactExisted is true when an exact snapshot existed and restored cleanly.
	ExactExisted bool
	// FilesRestored is the count of files/dirs/symlinks created in srcDir.
	FilesRestored int
	// Warnings collects non-fatal warnings (e.g. corrupt archive quarantined).
	Warnings []string
	// Paths are the declared path patterns from the entry (carried for Save).
	Paths []string
}

// SaveResult describes the outcome of saving one build_caches entry after a build.
type SaveResult struct {
	Key     string
	Status  string // "saved", "skipped-empty", "concurrent-exists", "failed"
	Files   int
	Bytes   int64
	Warning string
}

type scopeSnapshot struct {
	stem     string
	tarPath  string
	metaPath string
	key      string
	modTime  time.Time
}

// CacheSpec describes one keyed build cache entry to restore or save.
type CacheSpec struct {
	Key         string
	RestoreKeys []string
	Paths       []string
}

// RestoreAll evaluates and restores each build_caches entry into evalCtx.SrcDir.
// Existing files in evalCtx.SrcDir are never overwritten. Corrupt archives are
// quarantined (unlinked) with a warning and do not fail the build.
func (s *Store) RestoreAll(scopeID string, evalCtx EvalContext, entries []CacheSpec) ([]RestoreEntryResult, error) {
	if s == nil || s.Root == "" {
		return nil, errors.New("keyed build cache store root is required")
	}
	if scopeID == "" {
		return nil, errors.New("keyed build cache scope is required")
	}
	if evalCtx.SrcDir == "" {
		return nil, errors.New("source directory is required")
	}

	results := make([]RestoreEntryResult, 0, len(entries))
	scopeDir := filepath.Join(s.Root, scopeID)

	for _, entry := range entries {
		exactTmpl, err := ParseTemplate(entry.Key)
		if err != nil {
			return nil, fmt.Errorf("parsing cache key %q: %w", entry.Key, err)
		}
		exactKey, err := exactTmpl.Eval(evalCtx)
		if err != nil {
			return nil, fmt.Errorf("evaluating cache key %q: %w", entry.Key, err)
		}
		prefixes := make([]string, 0, len(entry.RestoreKeys))
		for _, rk := range entry.RestoreKeys {
			t, err := ParseTemplate(rk)
			if err != nil {
				return nil, fmt.Errorf("parsing restore_key %q: %w", rk, err)
			}
			rendered, err := t.Eval(evalCtx)
			if err != nil {
				return nil, fmt.Errorf("evaluating restore_key %q: %w", rk, err)
			}
			prefixes = append(prefixes, rendered)
		}

		res := RestoreEntryResult{
			Key:   exactKey,
			Hit:   "miss",
			Paths: slices.Clone(entry.Paths),
		}

		exactID := EntryID(exactKey)
		exactTar := filepath.Join(scopeDir, exactID+".tar.gz")
		exactMeta := filepath.Join(scopeDir, exactID+".meta.json")
		if isRegularNonSymlink(exactTar) {
			now := s.now()
			touchPair(exactTar, exactMeta, now)
			n, err := extractTarGzIntoDir(exactTar, evalCtx.SrcDir)
			if err == nil {
				res.Hit = "exact"
				res.MatchedKey = exactKey
				res.ExactExisted = true
				res.FilesRestored = n
				results = append(results, res)
				continue
			}
			quarantinePair(exactTar, exactMeta)
			res.Warnings = append(res.Warnings, fmt.Sprintf("quarantined corrupt keyed cache %q (%s): %v", exactKey, exactID, err))
		}

		if len(prefixes) > 0 {
			snaps := readScopeSnapshots(scopeDir)
			restored := false
			for _, prefix := range prefixes {
				var matches []scopeSnapshot
				for _, snap := range snaps {
					if strings.HasPrefix(snap.key, prefix) {
						matches = append(matches, snap)
					}
				}
				sort.Slice(matches, func(i, j int) bool {
					if !matches[i].modTime.Equal(matches[j].modTime) {
						return matches[i].modTime.After(matches[j].modTime)
					}
					return matches[i].stem < matches[j].stem
				})
				for _, match := range matches {
					now := s.now()
					touchPair(match.tarPath, match.metaPath, now)
					n, err := extractTarGzIntoDir(match.tarPath, evalCtx.SrcDir)
					if err == nil {
						res.Hit = "prefix"
						res.MatchedKey = match.key
						res.FilesRestored = n
						restored = true
						break
					}
					quarantinePair(match.tarPath, match.metaPath)
					res.Warnings = append(res.Warnings, fmt.Sprintf("quarantined corrupt keyed cache %q (%s): %v", match.key, match.stem, err))
				}
				if restored {
					break
				}
			}
		}

		results = append(results, res)
	}
	return results, nil
}

// SaveEntry archives declared paths from srcDir under renderedKey in scopeID using
// atomic first-writer-wins commit and enforces the per-scope LRU cap.
func (s *Store) SaveEntry(scopeID, srcDir, renderedKey string, patterns []string) SaveResult {
	res := SaveResult{Key: renderedKey}
	if s == nil || s.Root == "" {
		res.Status = "failed"
		res.Warning = "keyed build cache store root is not configured"
		return res
	}
	if scopeID == "" || srcDir == "" || renderedKey == "" {
		res.Status = "failed"
		res.Warning = "keyed build cache save missing scope, source dir, or key"
		return res
	}

	collected, err := collectPathsInDir(srcDir, patterns)
	if err != nil {
		res.Status = "failed"
		res.Warning = fmt.Sprintf("refused saving keyed cache %q: %v", renderedKey, err)
		return res
	}
	if len(collected) == 0 {
		res.Status = "skipped-empty"
		return res
	}

	scopeDir := filepath.Join(s.Root, scopeID)
	if err := os.MkdirAll(scopeDir, 0o755); err != nil {
		res.Status = "failed"
		res.Warning = fmt.Sprintf("could not create keyed build cache directory %s: %v — check free space and permissions on %s", scopeDir, err, s.Root)
		return res
	}

	entryID := EntryID(renderedKey)
	randHex := randomHex(8)
	tmpTar := filepath.Join(scopeDir, fmt.Sprintf(".tmp.%s.%d.%s.tar.gz", entryID, os.Getpid(), randHex))
	tmpMeta := filepath.Join(scopeDir, fmt.Sprintf(".tmp.%s.%d.%s.meta.json", entryID, os.Getpid(), randHex))
	cleanupTmp := func() {
		_ = os.Remove(tmpTar)
		_ = os.Remove(tmpMeta)
	}

	archiveBytes, err := writeTarGzFromDir(tmpTar, srcDir, collected)
	if err != nil {
		cleanupTmp()
		res.Status = "failed"
		res.Warning = fmt.Sprintf("could not write keyed cache %q: %v — check free space and permissions on %s", renderedKey, err, s.Root)
		return res
	}

	meta := SnapshotMeta{
		Version:   1,
		Format:    SnapshotFormatTarGzip,
		Scope:     scopeID,
		Key:       renderedKey,
		CreatedAt: s.now().UTC(),
		Paths:     slices.Clone(patterns),
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		cleanupTmp()
		res.Status = "failed"
		res.Warning = fmt.Sprintf("could not encode metadata for keyed cache %q: %v", renderedKey, err)
		return res
	}
	metaBytes = append(metaBytes, '\n')
	if err := os.WriteFile(tmpMeta, metaBytes, 0o644); err != nil {
		cleanupTmp()
		res.Status = "failed"
		res.Warning = fmt.Sprintf("could not write metadata for keyed cache %q: %v — check free space and permissions on %s", renderedKey, err, s.Root)
		return res
	}

	finalTar := filepath.Join(scopeDir, entryID+".tar.gz")
	finalMeta := filepath.Join(scopeDir, entryID+".meta.json")
	if err := os.Link(tmpTar, finalTar); err != nil {
		cleanupTmp()
		if errors.Is(err, os.ErrExist) {
			res.Status = "concurrent-exists"
			return res
		}
		res.Status = "failed"
		res.Warning = fmt.Sprintf("could not commit keyed cache %q: %v — check permissions on %s", renderedKey, err, s.Root)
		return res
	}
	_ = os.Remove(tmpTar)
	if err := os.Link(tmpMeta, finalMeta); err != nil && !errors.Is(err, os.ErrExist) {
		_ = os.Remove(tmpMeta)
		_ = os.Remove(finalTar)
		res.Status = "failed"
		res.Warning = fmt.Sprintf("could not commit metadata for keyed cache %q: %v — check permissions on %s", renderedKey, err, s.Root)
		return res
	}
	_ = os.Remove(tmpMeta)

	s.trimScopeLRU(scopeDir)

	res.Status = "saved"
	res.Files = len(collected)
	res.Bytes = archiveBytes
	return res
}

func (s *Store) trimScopeLRU(scopeDir string) {
	capN := s.maxPerScope()
	entries, err := os.ReadDir(scopeDir)
	if err != nil {
		return
	}
	type item struct {
		stem     string
		tarPath  string
		metaPath string
		modTime  time.Time
	}
	var items []item
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".tmp.") || !strings.HasSuffix(name, ".tar.gz") {
			continue
		}
		tarPath := filepath.Join(scopeDir, name)
		st, err := os.Lstat(tarPath)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		stem := strings.TrimSuffix(name, ".tar.gz")
		items = append(items, item{
			stem:     stem,
			tarPath:  tarPath,
			metaPath: filepath.Join(scopeDir, stem+".meta.json"),
			modTime:  st.ModTime(),
		})
	}
	if len(items) <= capN {
		return
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].modTime.Equal(items[j].modTime) {
			return items[i].modTime.Before(items[j].modTime)
		}
		return items[i].stem < items[j].stem
	})
	excess := len(items) - capN
	for i := 0; i < excess; i++ {
		_ = os.Remove(items[i].tarPath)
		_ = os.Remove(items[i].metaPath)
	}
}

func isRegularNonSymlink(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode()&os.ModeSymlink == 0 && st.Mode().IsRegular()
}

func touchPair(tarPath, metaPath string, t time.Time) {
	_ = os.Chtimes(tarPath, t, t)
	_ = os.Chtimes(metaPath, t, t)
}

func quarantinePair(tarPath, metaPath string) {
	_ = os.Remove(tarPath)
	_ = os.Remove(metaPath)
}

func readScopeSnapshots(scopeDir string) []scopeSnapshot {
	entries, err := os.ReadDir(scopeDir)
	if err != nil {
		return nil
	}
	var out []scopeSnapshot
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".tmp.") || !strings.HasSuffix(name, ".meta.json") {
			continue
		}
		metaPath := filepath.Join(scopeDir, name)
		stMeta, err := os.Lstat(metaPath)
		if err != nil || stMeta.Mode()&os.ModeSymlink != 0 || !stMeta.Mode().IsRegular() {
			continue
		}
		stem := strings.TrimSuffix(name, ".meta.json")
		tarPath := filepath.Join(scopeDir, stem+".tar.gz")
		stTar, err := os.Lstat(tarPath)
		if err != nil || stTar.Mode()&os.ModeSymlink != 0 || !stTar.Mode().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var meta SnapshotMeta
		if err := json.Unmarshal(raw, &meta); err != nil {
			continue
		}
		if meta.Version != 1 || meta.Format != SnapshotFormatTarGzip || meta.Key == "" {
			continue
		}
		out = append(out, scopeSnapshot{
			stem:     stem,
			tarPath:  tarPath,
			metaPath: metaPath,
			key:      meta.Key,
			modTime:  stTar.ModTime(),
		})
	}
	return out
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// extractTarGzIntoDir extracts tarGzPath into dstDir with strict confinement:
// only regular files, directories, and intra-workspace relative symlinks are allowed,
// .git is never touched, and existing files/symlinks in dstDir are never overwritten.
func extractTarGzIntoDir(tarGzPath, dstDir string) (int, error) {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, fmt.Errorf("gzip header: %w", err)
	}
	defer gz.Close()

	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		return 0, err
	}
	defer dstRoot.Close()

	tr := tar.NewReader(gz)
	restored := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return restored, fmt.Errorf("tar entry: %w", err)
		}
		clean, skip, err := validateTarEntryPath(hdr.Name)
		if err != nil {
			return restored, err
		}
		if skip {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			st, err := dstRoot.Lstat(clean)
			if err == nil {
				if !st.IsDir() {
					// Never overwrite an existing file or symlink with a directory.
					continue
				}
				continue
			}
			if !errors.Is(err, os.ErrNotExist) {
				return restored, err
			}
			if err := mkdirAllInRoot(dstRoot, clean, dirMode(hdr.Mode)); err != nil {
				return restored, err
			}
			restored++

		case tar.TypeReg:
			if _, err := dstRoot.Lstat(clean); err == nil {
				// Never overwrite existing checkout/patched files.
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return restored, err
			}
			if err := mkdirAllInRoot(dstRoot, path.Dir(clean), 0o755); err != nil {
				return restored, err
			}
			out, err := dstRoot.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode(hdr.Mode))
			if err != nil {
				return restored, err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return restored, copyErr
			}
			if closeErr != nil {
				return restored, closeErr
			}
			restored++

		case tar.TypeSymlink:
			if err := validateRelativeSymlinkTarget(clean, hdr.Linkname); err != nil {
				return restored, err
			}
			if _, err := dstRoot.Lstat(clean); err == nil {
				// Never overwrite existing checkout/patched files.
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return restored, err
			}
			if err := mkdirAllInRoot(dstRoot, path.Dir(clean), 0o755); err != nil {
				return restored, err
			}
			if err := dstRoot.Symlink(hdr.Linkname, clean); err != nil {
				return restored, err
			}
			restored++

		default:
			return restored, fmt.Errorf("disallowed tar entry type %q at %q", hdr.Typeflag, clean)
		}
	}
	return restored, nil
}

func validateTarEntryPath(raw string) (clean string, skip bool, err error) {
	if raw == "" {
		return "", true, nil
	}
	if strings.ContainsRune(raw, '\x00') || strings.ContainsRune(raw, '\\') {
		return "", false, fmt.Errorf("invalid tar path %q", raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", false, fmt.Errorf("absolute tar path %q is disallowed", raw)
	}
	trimmed := strings.TrimSuffix(raw, "/")
	if trimmed == "" || trimmed == "." {
		return "", true, nil
	}
	clean = path.Clean(trimmed)
	if clean == "." {
		return "", true, nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false, fmt.Errorf("escaping tar path %q is disallowed", raw)
	}
	if clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return "", false, fmt.Errorf("tar path %q targeting .git is disallowed", raw)
	}
	return clean, false, nil
}

func validateRelativeSymlinkTarget(linkPath, target string) error {
	if target == "" {
		return fmt.Errorf("empty symlink target at %q", linkPath)
	}
	if strings.ContainsRune(target, '\x00') || strings.ContainsRune(target, '\\') {
		return fmt.Errorf("invalid symlink target %q at %q", target, linkPath)
	}
	if strings.HasPrefix(target, "/") {
		return fmt.Errorf("absolute symlink target %q at %q escapes workspace", target, linkPath)
	}
	resolved := path.Clean(path.Join(path.Dir(linkPath), target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("relative symlink %q -> %q escapes workspace", linkPath, target)
	}
	if resolved == ".git" || strings.HasPrefix(resolved, ".git/") {
		return fmt.Errorf("symlink %q -> %q targets .git", linkPath, target)
	}
	return nil
}

func mkdirAllInRoot(root *os.Root, relDir string, mode os.FileMode) error {
	if relDir == "" || relDir == "." {
		return nil
	}
	parts := strings.Split(relDir, "/")
	cur := ""
	for _, seg := range parts {
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		st, err := root.Lstat(cur)
		if err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("parent path %q is a symlink", cur)
			}
			if !st.IsDir() {
				return fmt.Errorf("parent path %q is not a directory", cur)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := root.Mkdir(cur, mode); err != nil {
			if st2, err2 := root.Lstat(cur); err2 == nil && st2.IsDir() {
				continue
			}
			return err
		}
	}
	return nil
}

func dirMode(m int64) os.FileMode {
	perm := fs.FileMode(m).Perm()
	if perm == 0 {
		return 0o755
	}
	return perm | 0o700
}

func fileMode(m int64) os.FileMode {
	perm := fs.FileMode(m).Perm()
	if perm == 0 {
		return 0o644
	}
	return perm | 0o200
}

type collectedEntry struct {
	rel        string
	info       fs.FileInfo
	linkTarget string
}

func collectPathsInDir(srcDir string, patterns []string) ([]collectedEntry, error) {
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	seen := map[string]collectedEntry{}
	addEntry := func(rel string, info fs.FileInfo) error {
		if rel == ".git" || strings.HasPrefix(rel, ".git/") {
			return fmt.Errorf("path %q targets .git", rel)
		}
		mode := info.Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			target, err := root.Readlink(rel)
			if err != nil {
				return err
			}
			if err := validateRelativeSymlinkTarget(rel, target); err != nil {
				return err
			}
			seen[rel] = collectedEntry{rel: rel, info: info, linkTarget: target}
		case info.IsDir():
			seen[rel] = collectedEntry{rel: rel, info: info}
		case mode.IsRegular():
			seen[rel] = collectedEntry{rel: rel, info: info}
		default:
			return fmt.Errorf("special file %q (mode %s) is disallowed", rel, mode)
		}
		return nil
	}

	var walkSubtree func(rel string, info fs.FileInfo) error
	walkSubtree = func(rel string, info fs.FileInfo) error {
		if err := addEntry(rel, info); err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil
		}
		dirFile, err := root.Open(rel)
		if err != nil {
			return err
		}
		names, err := dirFile.Readdirnames(-1)
		_ = dirFile.Close()
		if err != nil {
			return err
		}
		for _, name := range names {
			if name == ".git" {
				continue
			}
			childRel := rel + "/" + name
			childInfo, err := root.Lstat(childRel)
			if err != nil {
				return err
			}
			if err := walkSubtree(childRel, childInfo); err != nil {
				return err
			}
		}
		return nil
	}

	for _, pat := range patterns {
		if err := ValidatePath(pat); err != nil {
			return nil, err
		}
		if !hasGlobMeta(pat) {
			info, err := root.Lstat(pat)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return nil, err
			}
			if err := walkSubtree(pat, info); err != nil {
				return nil, err
			}
			continue
		}
		startDir := literalDirPrefix(pat)
		if startDir != "." {
			st, err := root.Lstat(startDir)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return nil, err
			}
			if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
				continue
			}
		}
		if err := walkForGlob(root, startDir, pat, walkSubtree); err != nil {
			return nil, err
		}
	}

	out := make([]collectedEntry, 0, len(seen))
	for _, entry := range seen {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].rel < out[j].rel
	})
	return out, nil
}

func walkForGlob(root *os.Root, dirRel, pattern string, onMatch func(string, fs.FileInfo) error) error {
	f, err := root.Open(dirRel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		return err
	}
	for _, name := range names {
		if name == ".git" {
			continue
		}
		childRel := name
		if dirRel != "." {
			childRel = dirRel + "/" + name
		}
		info, err := root.Lstat(childRel)
		if err != nil {
			return err
		}
		if matchGlob(pattern, childRel) {
			if err := onMatch(childRel, info); err != nil {
				return err
			}
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() && couldMatchDescendant(pattern, childRel) {
			if err := walkForGlob(root, childRel, pattern, onMatch); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasGlobMeta(p string) bool {
	return strings.ContainsAny(p, "*?[")
}

func literalDirPrefix(pattern string) string {
	segs := strings.Split(pattern, "/")
	var prefix []string
	for i := 0; i < len(segs)-1; i++ {
		if hasGlobMeta(segs[i]) {
			break
		}
		prefix = append(prefix, segs[i])
	}
	if len(prefix) == 0 {
		return "."
	}
	return strings.Join(prefix, "/")
}

func couldMatchDescendant(pattern, dirRel string) bool {
	patSegs := strings.Split(pattern, "/")
	dirSegs := strings.Split(dirRel, "/")
	for i, ds := range dirSegs {
		if i >= len(patSegs) {
			return false
		}
		if patSegs[i] == "**" {
			return true
		}
		ok, err := path.Match(patSegs[i], ds)
		if err != nil || !ok {
			return false
		}
	}
	return len(patSegs) > len(dirSegs)
}

// PathMatches reports whether the slash-separated path rel, relative to a build's source, matches a
// declared build_caches pattern.
func PathMatches(pattern, rel string) bool {
	return matchGlob(pattern, rel)
}

// matchGlob matches slash-separated relative paths against a pattern supporting *, ?, [...],
// and ** (zero or more path segments).
func matchGlob(pattern, rel string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(rel, "/"))
}

func matchSegments(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(segs); i++ {
			if matchSegments(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(pat[0], segs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(pat[1:], segs[1:])
}

func writeTarGzFromDir(dstPath, srcDir string, entries []collectedEntry) (int64, error) {
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return 0, err
	}
	defer root.Close()

	f, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	gz, err := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if err != nil {
		return 0, err
	}
	tw := tar.NewWriter(gz)

	for _, e := range entries {
		mode := e.info.Mode()
		hdr := &tar.Header{
			Name:    e.rel,
			Mode:    int64(mode.Perm()),
			ModTime: e.info.ModTime().UTC(),
		}
		switch {
		case mode&os.ModeSymlink != 0:
			hdr.Typeflag = tar.TypeSymlink
			hdr.Linkname = e.linkTarget
			if err := tw.WriteHeader(hdr); err != nil {
				return 0, err
			}
		case e.info.IsDir():
			hdr.Typeflag = tar.TypeDir
			hdr.Name = e.rel + "/"
			if err := tw.WriteHeader(hdr); err != nil {
				return 0, err
			}
		case mode.IsRegular():
			hdr.Typeflag = tar.TypeReg
			hdr.Size = e.info.Size()
			if err := tw.WriteHeader(hdr); err != nil {
				return 0, err
			}
			srcFile, err := root.Open(e.rel)
			if err != nil {
				return 0, err
			}
			_, copyErr := io.CopyN(tw, srcFile, hdr.Size)
			closeErr := srcFile.Close()
			if copyErr != nil {
				return 0, copyErr
			}
			if closeErr != nil {
				return 0, closeErr
			}
		}
	}
	if err := tw.Close(); err != nil {
		return 0, err
	}
	if err := gz.Close(); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}
