package prune

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GoCacheDefaultMaxBytes is the default target ceiling for `yolo prune --go-cache` (20 GiB).
const GoCacheDefaultMaxBytes int64 = 20 << 30

// ErrNotGoBuildCache is returned when a directory does not look like a standard Go build cache
// (missing README or 00..ff bucket layout), so the trimmer refuses to delete arbitrary files.
var ErrNotGoBuildCache = errors.New("directory does not look like a Go build cache (expected README and 00..ff subdirectories)")

// GoCacheTrimReport summarizes one TrimGoCache run (dry-run or apply).
type GoCacheTrimReport struct {
	Dir           string
	TotalBefore   int64
	TotalAfter    int64
	Reclaimed     int64
	FilesRemoved  int
	GroupsRemoved int
	FilesKept     int
	DryRun        bool
}

// ResolveGoCacheDir returns the effective Go build cache directory using Go's own precedence:
//   - GOCACHE=off => ("", false) (caching disabled)
//   - GOCACHE=<abs path> => (cleaned path, true)
//   - darwin => $HOME/Library/Caches/go-build
//   - other  => $XDG_CACHE_HOME/go-build (if absolute), else $HOME/.cache/go-build
//
// Returns ("", false) when no path can be resolved.
func ResolveGoCacheDir(getenv func(string) string, goos string) (string, bool) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if goos == "" {
		goos = goruntime.GOOS
	}
	if v := strings.TrimSpace(getenv("GOCACHE")); v != "" {
		if v == "off" {
			return "", false
		}
		if filepath.IsAbs(v) {
			return filepath.Clean(v), true
		}
	}
	if goos == "darwin" {
		if home := getenv("HOME"); filepath.IsAbs(home) {
			return filepath.Join(filepath.Clean(home), "Library", "Caches", "go-build"), true
		}
		return "", false
	}
	if xdg := getenv("XDG_CACHE_HOME"); filepath.IsAbs(xdg) {
		return filepath.Join(filepath.Clean(xdg), "go-build"), true
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(filepath.Clean(home), ".cache", "go-build"), true
	}
	return "", false
}

// ParseByteSize parses a non-negative byte size with an optional unit suffix:
// plain integer bytes ("1048576"), binary ("20GiB", "20G", "512MiB", "512M", "10KiB", "10K", "1TiB", "1T"),
// or decimal SI ("20GB", "500MB", "10KB", "1TB", "100B"). Case-insensitive; fractional values like
// "1.5GiB" are accepted.
func ParseByteSize(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty byte size")
	}
	// Split numeric prefix from unit suffix.
	i := 0
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '.' || s[i] == '+' || s[i] == '-') {
		i++
	}
	numStr := s[:i]
	unit := strings.ToUpper(strings.TrimSpace(s[i:]))
	if numStr == "" {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}
	var mult float64
	switch unit {
	case "", "B":
		mult = 1
	case "K", "KIB":
		mult = 1 << 10
	case "M", "MIB":
		mult = 1 << 20
	case "G", "GIB":
		mult = 1 << 30
	case "T", "TIB":
		mult = 1 << 40
	case "KB":
		mult = 1e3
	case "MB":
		mult = 1e6
	case "GB":
		mult = 1e9
	case "TB":
		mult = 1e12
	default:
		return 0, fmt.Errorf("unknown byte-size unit %q in %q (use e.g. 20G, 20GiB, 20GB, or bytes)", s[i:], raw)
	}
	// Preserve exact integer precision when there is no decimal point.
	if !strings.Contains(numStr, ".") {
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid byte size %q: %w", raw, err)
		}
		if n < 0 {
			return 0, fmt.Errorf("byte size must be non-negative: %q", raw)
		}
		m := int64(mult)
		if n > 0 && n > math.MaxInt64/m {
			return 0, fmt.Errorf("byte size overflows int64: %q", raw)
		}
		return n * m, nil
	}
	f, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}
	if f < 0 {
		return 0, fmt.Errorf("byte size must be non-negative: %q", raw)
	}
	bytes := f * mult
	if bytes > float64(math.MaxInt64) {
		return 0, fmt.Errorf("byte size overflows int64: %q", raw)
	}
	return int64(bytes), nil
}

// isTwoHex reports whether name is a 2-lowercase-hex-digit Go build-cache bucket ("00".."ff").
func isTwoHex(name string) bool {
	if len(name) != 2 {
		return false
	}
	return isLowerHex(name[0]) && isLowerHex(name[1])
}

func isLowerHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')
}

// goCacheBuckets validates that cacheDir looks like a Go build cache (existing directory with a
// regular README file and at least one 00..ff bucket subdirectory) and returns the sorted list of
// 2-hex-digit bucket names.
func goCacheBuckets(cacheDir string) ([]string, error) {
	info, err := os.Stat(cacheDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: %w", cacheDir, ErrNotGoBuildCache)
	}
	readmeInfo, err := os.Lstat(filepath.Join(cacheDir, "README"))
	if err != nil || !readmeInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", cacheDir, ErrNotGoBuildCache)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil, err
	}
	var buckets []string
	for _, e := range entries {
		if !isTwoHex(e.Name()) {
			continue
		}
		if e.IsDir() {
			buckets = append(buckets, e.Name())
		}
	}
	if len(buckets) == 0 {
		return nil, fmt.Errorf("%s: %w", cacheDir, ErrNotGoBuildCache)
	}
	sort.Strings(buckets)
	return buckets, nil
}

// MeasureGoCache returns the total size in bytes and regular-file count across the 00..ff buckets
// of a Go build cache. Returns ErrNotGoBuildCache if cacheDir does not have the Go cache layout.
func MeasureGoCache(cacheDir string) (int64, int, error) {
	buckets, err := goCacheBuckets(cacheDir)
	if err != nil {
		return 0, 0, err
	}
	var total int64
	var files int
	for _, b := range buckets {
		bucketDir := filepath.Join(cacheDir, b)
		entries, err := os.ReadDir(bucketDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return 0, 0, err
		}
		for _, e := range entries {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return 0, 0, err
			}
			if !fi.Mode().IsRegular() {
				continue
			}
			total += fi.Size()
			files++
		}
	}
	return total, files, nil
}

type goCacheFile struct {
	path    string
	size    int64
	modTime time.Time
}

type goCacheGroup struct {
	key    string
	newest time.Time
	size   int64
	files  []goCacheFile
}

// goCacheKey strips the standard Go cache suffix ("-a" action entry or "-d" output data) so
// matching <key>-a and <key>-d pairs are grouped and evicted together.
func goCacheKey(bucket, name string) string {
	base := name
	if strings.HasSuffix(name, "-a") || strings.HasSuffix(name, "-d") {
		base = name[:len(name)-2]
	}
	return bucket + "/" + base
}

// TrimGoCache scans the standard Go build-cache 2-hex-digit subdirectories (00..ff, skipping
// README, trim.txt, fuzz, etc.), groups matching <key>-a and <key>-d pairs together by the newest
// mtime of the pair, and evicts the oldest groups until total size <= maxBytes.
//
// It refuses with ErrNotGoBuildCache if cacheDir does not look like a Go build cache, and is a
// no-op when the cache is already <= maxBytes. When dryRun is true, no files are deleted.
func TrimGoCache(cacheDir string, maxBytes int64, dryRun bool) (GoCacheTrimReport, error) {
	rep := GoCacheTrimReport{
		Dir:    cacheDir,
		DryRun: dryRun,
	}
	if maxBytes < 0 {
		return rep, fmt.Errorf("maxBytes must be non-negative (got %d)", maxBytes)
	}
	buckets, err := goCacheBuckets(cacheDir)
	if err != nil {
		return rep, err
	}

	groupMap := make(map[string]*goCacheGroup)
	var totalBytes int64
	var totalFiles int

	for _, b := range buckets {
		bucketDir := filepath.Join(cacheDir, b)
		entries, err := os.ReadDir(bucketDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return rep, err
		}
		for _, e := range entries {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return rep, err
			}
			if !fi.Mode().IsRegular() {
				continue
			}
			sz := fi.Size()
			mt := fi.ModTime()
			totalBytes += sz
			totalFiles++

			key := goCacheKey(b, e.Name())
			g, ok := groupMap[key]
			if !ok {
				g = &goCacheGroup{key: key, newest: mt}
				groupMap[key] = g
			} else if mt.After(g.newest) {
				g.newest = mt
			}
			g.size += sz
			g.files = append(g.files, goCacheFile{
				path:    filepath.Join(bucketDir, e.Name()),
				size:    sz,
				modTime: mt,
			})
		}
	}

	rep.TotalBefore = totalBytes
	rep.TotalAfter = totalBytes
	rep.FilesKept = totalFiles

	if totalBytes <= maxBytes {
		return rep, nil
	}

	groups := make([]*goCacheGroup, 0, len(groupMap))
	for _, g := range groupMap {
		groups = append(groups, g)
	}
	// Oldest groups first; break ties deterministically by key.
	sort.Slice(groups, func(i, j int) bool {
		if !groups[i].newest.Equal(groups[j].newest) {
			return groups[i].newest.Before(groups[j].newest)
		}
		return groups[i].key < groups[j].key
	})

	remaining := totalBytes
	for _, g := range groups {
		if remaining <= maxBytes {
			break
		}
		if dryRun {
			rep.Reclaimed += g.size
			rep.FilesRemoved += len(g.files)
			rep.GroupsRemoved++
			remaining -= g.size
			continue
		}
		groupRemoved := false
		for _, f := range g.files {
			if err := os.Remove(f.path); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				rep.TotalAfter = remaining
				rep.FilesKept = totalFiles - rep.FilesRemoved
				return rep, fmt.Errorf("remove %s: %w", f.path, err)
			}
			rep.Reclaimed += f.size
			rep.FilesRemoved++
			remaining -= f.size
			groupRemoved = true
		}
		if groupRemoved {
			rep.GroupsRemoved++
		}
	}

	rep.TotalAfter = remaining
	rep.FilesKept = totalFiles - rep.FilesRemoved
	return rep, nil
}
