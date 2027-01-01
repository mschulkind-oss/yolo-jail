package entrypoint

// ldcache.go is the ld_cache family of the boot input-digest cache (container-boot-and-teardown-perf
// §2.10, CBT-D10). generate_ld_cache runs ldconfig to populate /run/ld.so.cache. On an unchanged
// input set the saved copy beside the boot record is restored instead, and ldconfig does not run.
//
// The digest covers the family version, the resolved ldconfig, /etc/ld.so.conf, and every directory
// ldconfig will scan. A directory that resolves into /nix/store is identified by its resolved path,
// and its contents are never read. Any other directory is read as its *.so* entries (top level and
// glibc-hwcaps), each by resolved path when that is in the store and by content hash otherwise. An ld.so.conf line that is neither a comment nor an absolute path (an `include`)
// makes the input set uncacheable: ldconfig would read files the digest never saw.
//
// A run's record is dropped BEFORE ldconfig starts, so a failed or killed run leaves nothing to
// restore. The record is stored only after ldconfig exits 0 and the saved copy is written and hashed.

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	familyLdCache    = "ld_cache"
	ldCacheSavedName = ".ld.so.cache"

	// ldCacheDigestVersion names the digest's shape and the ldconfig arguments. Bump it by hand when
	// either changes. It stands in the key for the build stamp and the argument list, so a new yolo
	// build does not rerun ldconfig over unchanged libraries.
	ldCacheDigestVersion = "1"
)

// ldStoreRoot is the store whose directories are identified by listing rather than content. It is
// a variable only so a test can stand a temp directory in for the store.
var ldStoreRoot = "/nix/store/"

// ldCacheSavedPath is the saved copy of /run/ld.so.cache, beside the boot record.
func ldCacheSavedPath(e *Env) string { return filepath.Join(e.GeneratedBinDir(), ldCacheSavedName) }

// ldCacheConfDirs returns the directories /etc/ld.so.conf names, or false when it names a relative
// path (an include or a bare name) the digest cannot see.
func ldCacheConfDirs(conf []byte) ([]string, bool) {
	var dirs []string
	for _, line := range strings.Split(string(conf), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if !filepath.IsAbs(t) {
			return nil, false
		}
		dirs = append(dirs, t)
	}
	return dirs, true
}

// ldCacheInputDigest hashes every input ldconfig reads for this run: the family version, the
// resolved ldconfig, /etc/ld.so.conf, and each scanned directory (the store-package lib dirs and the
// dirs the conf names). It reports false when any input cannot be recorded faithfully, and the run
// then is never cached.
func ldCacheInputDigest(e *Env, ldconfig string, extraDirs []string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(ldconfig)
	if err != nil {
		return "", false
	}
	binID, ok := ldCacheBinaryID(resolved)
	if !ok {
		return "", false
	}
	conf, err := os.ReadFile(ldSoConfPath)
	if err != nil && !os.IsNotExist(err) {
		return "", false
	}
	confDirs, ok := ldCacheConfDirs(conf)
	if !ok {
		return "", false
	}
	h := sha256.New()
	d := digester{h}
	d.str("boot-cache", string(rune(bootCacheVersion)), familyLdCache, ldCacheDigestVersion)
	d.str("ldconfig", resolved, binID)
	d.str("conf", ldSoConfPath, string(conf))
	for _, dir := range append(append([]string(nil), extraDirs...), confDirs...) {
		if !digestLdDir(d, dir) {
			return "", false
		}
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// inLdStore reports whether a resolved path lies in the store.
func inLdStore(resolved string) bool { return strings.HasPrefix(resolved+"/", ldStoreRoot) }

// ldCacheBinaryID identifies ldconfig: a store binary by its resolved path alone (the path is
// already in the key), any other by its content hash.
func ldCacheBinaryID(resolved string) (string, bool) {
	if inLdStore(resolved) {
		return "store", true
	}
	sum, ok := hashFile(resolved)
	return "content:" + sum, ok
}

// digestLdDir records one scanned directory. A missing directory is an input (it is absent today),
// not an error, because ldconfig skips it. A directory that resolves into the store is its resolved
// path alone: store contents never change under the same path, and their bytes are never read.
func digestLdDir(d digester, dir string) bool {
	info, err := os.Stat(dir)
	if os.IsNotExist(err) {
		d.str("ldir", dir, "absent")
		return true
	}
	if err != nil || !info.IsDir() {
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	if inLdStore(resolved) {
		d.str("ldir", dir, "store", resolved)
		return true
	}
	d.str("ldir", dir, "tree", resolved)
	return digestLdTree(d, resolved)
}

// digestLdTree records the *.so* entries ldconfig reads from a non-store directory: those at its top
// level, and those under glibc-hwcaps. root is already resolved, because WalkDir does not follow a
// symlinked root.
func digestLdTree(d digester, root string) bool {
	top, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, de := range top {
		if !strings.Contains(de.Name(), ".so") {
			continue
		}
		if !digestLdEntry(d, root, de.Name()) {
			return false
		}
	}
	hw := filepath.Join(root, "glibc-hwcaps")
	info, err := os.Stat(hw)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !info.IsDir() {
		return false
	}
	ok := true
	err = filepath.WalkDir(hw, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			ok = false
			return fs.SkipAll
		}
		if de.IsDir() || !strings.Contains(de.Name(), ".so") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if !digestLdEntry(d, root, rel) {
			ok = false
			return fs.SkipAll
		}
		return nil
	})
	return ok && err == nil
}

// digestLdEntry records one library entry by name: with its resolved path when that is in the store,
// and by content hash otherwise.
func digestLdEntry(d digester, root, rel string) bool {
	p := filepath.Join(root, rel)
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	if inLdStore(real) {
		d.str("so", rel, "store", real)
		return true
	}
	sum, ok := hashFile(p)
	if !ok {
		return false
	}
	d.str("so", rel, "content", sum)
	return true
}

// restoreLdCache writes the saved copy to /run/ld.so.cache when the record still matches and the
// copy still hashes to what was recorded. It reports false on any miss, and the caller then runs
// ldconfig.
func restoreLdCache(e *Env, key string) bool {
	rec, ok := readBootCache(e).Families[familyLdCache]
	if !ok || rec.InputDigest != key || !verifyOutputs(rec, nil) {
		return false
	}
	raw, err := os.ReadFile(ldCacheSavedPath(e))
	if err != nil {
		return false
	}
	if _, err := WriteInPlaceContentIfChanged(ldSoCachePath, raw, 0o644); err != nil {
		return false
	}
	return true
}

// storeLdCache saves the fresh /run/ld.so.cache beside the record. It is best-effort: a failure
// leaves no record, so the next boot runs ldconfig again.
func storeLdCache(e *Env, key string) {
	raw, err := os.ReadFile(ldSoCachePath)
	if err != nil {
		return
	}
	saved := ldCacheSavedPath(e)
	if err := os.MkdirAll(e.GeneratedBinDir(), 0o755); err != nil {
		return
	}
	if err := WriteInPlace(saved, raw, 0o644); err != nil {
		return
	}
	outputs, absent, ok := snapshotFiles([]string{saved}, nil, nil)
	if !ok {
		return
	}
	storeBootCache(e, familyLdCache, bootCacheRecord{InputDigest: key, Outputs: outputs, Absent: absent})
}
