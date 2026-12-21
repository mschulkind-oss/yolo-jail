package prune

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The byte cap on the shared cache/ (owner ruling OQ-GSM2, 2026-12-18, in
// docs/design/good-citizen-storage-management.md): when the allowlisted CachePurgeDefaultSubdirs
// together hold more than CacheSizeHighBytes, the oldest-mtime-first eviction removes files until
// they hold no more than CacheSizeTargetBytes. It is built in: there is no config key (OQ-DF4).
//
// A var only so a test can lower the line and not write 20 GiB; nothing else assigns it.
var (
	CacheSizeHighBytes   int64 = 20 << 30
	CacheSizeTargetBytes int64 = 15 << 30
)

// CacheSizeResult is one bounded pass of PurgeCacheToSize.
type CacheSizeResult struct {
	Total   int64 // bytes under the allowlisted subdirs, measured before any removal
	Bytes   int64 // bytes removed (on a dry run, the bytes that would be)
	Files   int
	Evicted bool     // Total was over the high-water mark, so the eviction ran
	Partial bool     // the deadline stopped the pass: nothing is removed past it, Total is a lower bound
	Failed  []string // each file the eviction could not remove, with its path
}

// sizeCandidate is one file the eviction may remove, with what the removal must recheck.
type sizeCandidate struct {
	root *os.Root
	rel  string // relative to root
	show string // for reporting
	size int64
	mod  time.Time
}

// PurgeCacheToSize enforces the byte cap over the allowlisted subdirs (subdirs; the production
// caller passes CachePurgeDefaultSubdirs). It measures every regular file under them, then, when
// the total is over high, removes the least recently modified files it may remove until the total
// is at or under target. Its rules are the age purge's:
//   - only the named subdirs are read, and cachePurgeForbidden subdirs are skipped even when named;
//   - cacheHeld files (credentials and locks) count toward the total but are never removed;
//   - files inside a cachePurgeUnits unit are counted but never removed one by one: a unit goes whole
//     only by the age cutoff, because a tool trusts its directory's existence;
//   - symlinks are neither followed nor removed; a relocated subdir is read at its real target;
//   - removals go beneath an os.Root, and each is rechecked under guard (a nil guard runs directly);
//   - the walk stops at deadline (zero: none). A pass the deadline stops removes nothing: it
//     cannot know which files are oldest across a partial census, so it reports Partial and the
//     next pass decides.
//
// It does not remove anything in an unlisted top-level directory: that is P5 of
// docs/reference/disk-footprint.md, and the allowlist is the only list it reads.
func PurgeCacheToSize(cacheRoot string, subdirs []string, relocations map[string]string, high, target int64, apply bool, guard Guard, deadline time.Time) CacheSizeResult {
	var res CacheSizeResult
	cache, _ := os.OpenRoot(cacheRoot)
	if cache != nil {
		defer cache.Close()
	}
	var opened []*os.Root
	defer func() {
		for _, r := range opened {
			r.Close()
		}
	}()

	var cands []sizeCandidate
	expired := func() bool {
		return !deadline.IsZero() && !purgeClock().Before(deadline)
	}
	for _, sub := range subdirs {
		if _, forbidden := cachePurgeForbidden[sub]; forbidden {
			continue
		}
		r, walkRoot, prefix := cache, sub, sub+"/"
		var showRoot string
		if target := relocations[sub]; target != "" {
			rr, err := os.OpenRoot(target)
			if err != nil {
				continue
			}
			opened = append(opened, rr)
			r, walkRoot, prefix, showRoot = rr, ".", "", target
		} else {
			showRoot = cacheRoot
		}
		if r == nil {
			continue
		}
		_ = fs.WalkDir(r.FS(), walkRoot, func(p string, d fs.DirEntry, err error) error {
			if expired() {
				res.Partial = true
				return fs.SkipAll
			}
			if err != nil || d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			res.Total += info.Size()
			relSub := strings.TrimPrefix(p, prefix)
			if cacheHeld(sub, relSub) || inCachePurgeUnit(sub, relSub) {
				return nil
			}
			cands = append(cands, sizeCandidate{root: r, rel: p, show: filepath.Join(showRoot, p),
				size: info.Size(), mod: info.ModTime()})
			return nil
		})
		if res.Partial {
			return res
		}
	}

	if res.Total <= high {
		return res
	}
	res.Evicted = true
	slices.SortStableFunc(cands, func(a, b sizeCandidate) int {
		if c := a.mod.Compare(b.mod); c != 0 {
			return c
		}
		return strings.Compare(a.show, b.show)
	})
	need := res.Total - target
	for _, c := range cands {
		if need <= 0 {
			break
		}
		if expired() {
			res.Partial = true
			break
		}
		removed := !apply
		ran := true
		if apply {
			ran = guard.Do(func() bool {
				again, err := c.root.Lstat(c.rel)
				return err == nil && again.Mode().IsRegular() && again.ModTime().Equal(c.mod)
			}, func() {
				removed = c.root.Remove(c.rel) == nil
			})
		}
		if !ran {
			continue // changed since the walk: a later pass judges it again
		}
		if !removed {
			res.Failed = append(res.Failed, c.show)
			continue
		}
		res.Bytes += c.size
		res.Files++
		need -= c.size
	}
	return res
}

// inCachePurgeUnit reports whether rel (relative to the subdir bucket) lies strictly inside one of
// the bucket's cachePurgeUnits directories. A unit directory itself is not a file inside it.
func inCachePurgeUnit(bucket, rel string) bool {
	parts := strings.Split(rel, "/")
	for _, pat := range cachePurgeUnits[bucket] {
		if len(parts) <= len(pat) {
			continue
		}
		match := true
		for i, want := range pat {
			if want != "*" && want != parts[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
