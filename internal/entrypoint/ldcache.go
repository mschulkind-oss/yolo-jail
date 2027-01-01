package entrypoint

// ldcache.go is the ld_cache family of the boot input-digest cache (container-boot-and-teardown-perf
// §2.10, CBT-D10). generate_ld_cache runs ldconfig to populate /run/ld.so.cache. On an unchanged
// input set the saved copy beside the boot record is restored instead, and ldconfig does not run.
//
// The digest covers the build, the resolved ldconfig, its arguments, /etc/ld.so.conf, and every
// directory ldconfig will scan. Store directories (/nix/store) are read as a listing with link
// targets, so a changed store-package farm misses. Any other directory is read as its *.so* files
// by content hash. An ld.so.conf line that is neither a comment nor an absolute path (an `include`)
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

// ldCacheInputDigest hashes every input ldconfig reads for this run. It reports false when any
// input cannot be recorded faithfully, and the run then is never cached.
func ldCacheInputDigest(e *Env, ldconfig string, argv, extraDirs []string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(ldconfig)
	if err != nil {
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
	d.str("boot-cache", string(rune(bootCacheVersion)), familyLdCache, buildStamp(), resolved)
	d.str(append([]string{"argv"}, argv...)...)
	d.str("conf", ldSoConfPath, string(conf))
	for _, dir := range append(append([]string(nil), extraDirs...), confDirs...) {
		if !digestLdDir(d, dir) {
			return "", false
		}
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// digestLdDir records one scanned directory. A missing directory is an input (it is absent today),
// not an error, because ldconfig skips it.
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
	if strings.HasPrefix(resolved+"/", ldStoreRoot) {
		d.str("ldir", dir, "store", resolved)
		return walkLdEntries(d, dir, false)
	}
	d.str("ldir", dir, "tree", resolved)
	return walkLdEntries(d, dir, true)
}

// walkLdEntries records the entries under dir in lexical order. With hash set, each *.so* file is
// recorded by content; otherwise each entry is recorded by name, type and link target.
func walkLdEntries(d digester, dir string, hash bool) bool {
	ok := true
	err := filepath.WalkDir(dir, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			ok = false
			return fs.SkipAll
		}
		rel, _ := filepath.Rel(dir, p)
		if de.IsDir() {
			d.str("dir", rel)
			return nil
		}
		if !hash {
			target, _ := os.Readlink(p)
			d.str("entry", rel, de.Type().String(), target)
			return nil
		}
		if !strings.Contains(de.Name(), ".so") {
			return nil
		}
		sum, good := hashFile(p)
		if !good {
			ok = false
			return fs.SkipAll
		}
		d.str("so", rel, sum)
		return nil
	})
	return ok && err == nil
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
