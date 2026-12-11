package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// copierStorePrefix is the required prefix for cached copier store paths.
// Overridden in tests so cache-hit validation can run against a temp dir.
var copierStorePrefix = "/nix/store/"

// hostNixSystem maps a Go OS/arch pair to the Nix system string used by
// packages.imageCopier, returning "" for unsupported platforms.
func hostNixSystem(goos, goarch string) string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	if arch == "" {
		return ""
	}
	sys := arch + "-" + goos
	switch sys {
	case "x86_64-linux", "aarch64-linux", "x86_64-darwin", "aarch64-darwin":
		return sys
	default:
		return ""
	}
}

// copierCacheKey computes the SHA-256 hex cache key from flake.nix, flake.lock,
// and the host Nix system without spawning any subprocesses. Returns "" when
// repoRoot is empty, either flake file is unreadable, or the host system is
// unsupported.
func copierCacheKey(repoRoot string) string {
	return copierCacheKeyForSystem(repoRoot, hostNixSystem(runtime.GOOS, runtime.GOARCH))
}

func copierCacheKeyForSystem(repoRoot, system string) string {
	if repoRoot == "" {
		return ""
	}
	switch system {
	case "x86_64-linux", "aarch64-linux", "x86_64-darwin", "aarch64-darwin":
	default:
		return ""
	}
	flakeNix, err := os.ReadFile(filepath.Join(repoRoot, "flake.nix"))
	if err != nil {
		return ""
	}
	flakeLock, err := os.ReadFile(filepath.Join(repoRoot, "flake.lock"))
	if err != nil {
		return ""
	}
	nixSum := sha256.Sum256(flakeNix)
	lockSum := sha256.Sum256(flakeLock)
	input, err := json.Marshal([]string{
		hex.EncodeToString(nixSum[:]),
		hex.EncodeToString(lockSum[:]),
		system,
	})
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(input)
	return hex.EncodeToString(digest[:])
}

func copierCachePath(key string) string {
	return filepath.Join(paths.BuildDir(), "image-copiers", key)
}

// cachedImageCopier returns the recorded store path for key if it is an
// absolute path under /nix/store/ whose skopeo binary exists as an executable
// regular file. Returns "" on any miss or invalid entry.
func cachedImageCopier(key string) string {
	if key == "" {
		return ""
	}
	data, err := os.ReadFile(copierCachePath(key))
	if err != nil {
		return ""
	}
	storePath := strings.TrimSpace(string(data))
	if !isValidCopierStorePath(storePath) {
		return ""
	}
	return storePath
}

func isValidCopierStorePath(storePath string) bool {
	if !filepath.IsAbs(storePath) || !strings.HasPrefix(storePath, copierStorePrefix) {
		return false
	}
	fi, err := os.Stat(ImageCopierBinary(storePath))
	if err != nil {
		return false
	}
	return fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

// writeCopierCache atomically persists storePath under key. Write failures are
// ignored so an unwritable build dir never blocks image delivery.
func writeCopierCache(key, storePath string) {
	if key == "" || storePath == "" {
		return
	}
	path := copierCachePath(key)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".copier-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(storePath + "\n"); err != nil {
		_ = f.Close()
		return
	}
	if err := f.Close(); err != nil {
		return
	}
	_ = os.Rename(f.Name(), path)
}

// ensureCopierOutLink ensures outLink points at storePath without failing the
// hit if the symlink cannot be updated.
func ensureCopierOutLink(outLink, storePath string) {
	if target, err := os.Readlink(outLink); err == nil && target == storePath {
		return
	}
	dir := filepath.Dir(outLink)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".image-copier-link-*")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpPath)
	if err := os.Symlink(storePath, tmpPath); err != nil {
		return
	}
	if err := os.Rename(tmpPath, outLink); err != nil {
		_ = os.Remove(tmpPath)
	}
}
