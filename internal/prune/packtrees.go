package prune

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

const (
	// PackTreeKeep is the number of most recently used complete trees retained per
	// (repo_slug, subdir_key) group regardless of age (BGC-D1).
	PackTreeKeep = 3
	// PackTreeMaxAge is the inactivity threshold after which trees beyond PackTreeKeep
	// (and legacy trees without .yolo-tree-meta.json) are evicted.
	PackTreeMaxAge = 14 * 24 * time.Hour
	// PackTreeGroupCeiling is the hard per-group cap above which the oldest unused
	// trees are evicted immediately without waiting for PackTreeMaxAge.
	PackTreeGroupCeiling = 10
	// PackTreeStagingGrace protects recently materialized or resolved trees and
	// in-flight checkouts from concurrent pruning.
	PackTreeStagingGrace = time.Hour
)

// PackTreeEntry describes one pack commit tree inspected by PrunePackTrees.
type PackTreeEntry struct {
	Name      string
	Path      string
	RepoSlug  string
	SubdirKey string
	Bytes     int64
	Why       string
	Err       error
}

// PackTreesReap is the outcome of PrunePackTrees.
type PackTreesReap struct {
	Removed  []PackTreeEntry
	Kept     []PackTreeEntry
	Bytes    int64
	Declined string
}

// RemovedCount returns the number of trees removed (or that would be removed in dry-run).
func (r PackTreesReap) RemovedCount() int {
	n := 0
	for _, e := range r.Removed {
		if e.Err == nil {
			n++
		}
	}
	return n
}

type packTreeGroupKey struct {
	RepoSlug  string
	SubdirKey string
}

type packTreeCandidate struct {
	name      string
	path      string
	repoSlug  string
	subdirKey string
	lastUsed  time.Time
	modTime   time.Time
	pinned    bool
	why       string
}

// PrunePackTrees reclaims unused pack commit checkouts under <packsDir>/trees (BGC-D1).
//
// Retention per (repo_slug, subdir_key) group:
//   - Always keep pinned commits from lockPath (packs.lock.json), trees within 1h staging
//     grace, incomplete trees with a held mirror lock or within 1h grace, and the newest
//     PackTreeKeep (3) complete trees per group.
//   - Evict trees beyond PackTreeKeep once unused > PackTreeMaxAge (14 days) or above
//     PackTreeGroupCeiling (10) per group (oldest-used first).
//   - Legacy trees without .yolo-tree-meta.json are kept if pinned or <= 14 days old.
//
// Fail-closed: if packs/trees, packs/locks, or an existing packs.lock.json cannot be read,
// Declined is set and nothing is removed.
func PrunePackTrees(packsDir, lockPath string, now time.Time, apply bool, guard Guard) PackTreesReap {
	var res PackTreesReap
	if packsDir == "" {
		return res
	}
	if now.IsZero() {
		now = time.Now()
	}

	treesDir := filepath.Join(packsDir, "trees")
	entries, err := os.ReadDir(treesDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return res
		}
		res.Declined = fmt.Sprintf("cannot list %s: %v", treesDir, err)
		return res
	}

	pinnedCommits := map[string]bool{}
	if lockPath != "" {
		lock, lerr := packsrc.LoadLock(lockPath)
		if lerr != nil {
			res.Declined = fmt.Sprintf("cannot read pack lock %s: %v", lockPath, lerr)
			return res
		}
		for _, entry := range lock.Packs {
			if entry.Commit != "" {
				pinnedCommits[strings.ToLower(entry.Commit)] = true
			}
		}
	}

	var anyMirrorHeld *bool
	mirrorBusy := func() (bool, error) {
		if anyMirrorHeld != nil {
			return *anyMirrorHeld, nil
		}
		held, herr := anyMirrorLockHeld(packsDir)
		if herr != nil {
			return false, herr
		}
		anyMirrorHeld = &held
		return held, nil
	}

	groups := map[packTreeGroupKey][]packTreeCandidate{}
	var legacy []packTreeCandidate
	var incomplete []packTreeCandidate

	for _, e := range entries {
		name := e.Name()
		treePath := filepath.Join(treesDir, name)
		info, lerr := os.Lstat(treePath)
		if lerr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}

		if _, cerr := os.Stat(filepath.Join(treePath, packsrc.TreeCompleteMarker)); cerr != nil {
			if errors.Is(cerr, fs.ErrNotExist) {
				incomplete = append(incomplete, packTreeCandidate{
					name:    name,
					path:    treePath,
					modTime: info.ModTime(),
				})
				continue
			}
			res.Kept = append(res.Kept, PackTreeEntry{Name: name, Path: treePath, Why: "unreadable marker"})
			continue
		}

		pinned := isCommitPinned(name, pinnedCommits)
		meta, merr := packsrc.ReadTreeMeta(treePath)
		if merr != nil {
			if errors.Is(merr, fs.ErrNotExist) {
				legacy = append(legacy, packTreeCandidate{
					name:     name,
					path:     treePath,
					lastUsed: info.ModTime(),
					modTime:  info.ModTime(),
					pinned:   pinned,
				})
				continue
			}
			res.Kept = append(res.Kept, PackTreeEntry{Name: name, Path: treePath, Why: "unreadable metadata"})
			continue
		}

		lastUsed := meta.LastUsed
		if lastUsed.IsZero() {
			lastUsed = info.ModTime()
		}
		key := packTreeGroupKey{RepoSlug: meta.RepoSlug, SubdirKey: meta.SubdirKey}
		groups[key] = append(groups[key], packTreeCandidate{
			name:      name,
			path:      treePath,
			repoSlug:  meta.RepoSlug,
			subdirKey: meta.SubdirKey,
			lastUsed:  lastUsed,
			modTime:   info.ModTime(),
			pinned:    pinned,
		})
	}

	var toRemove []packTreeCandidate

	for _, c := range incomplete {
		if now.Sub(c.modTime) < PackTreeStagingGrace {
			res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, Why: "staging grace"})
			continue
		}
		busy, berr := mirrorBusy()
		if berr != nil {
			res.Declined = fmt.Sprintf("cannot inspect mirror locks: %v", berr)
			res.Removed = nil
			res.Bytes = 0
			return res
		}
		if busy {
			res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, Why: "mirror lock held"})
			continue
		}
		c.why = "incomplete"
		toRemove = append(toRemove, c)
	}

	for _, c := range legacy {
		switch {
		case c.pinned:
			res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, Why: "pinned"})
		case now.Sub(c.lastUsed) < PackTreeStagingGrace:
			res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, Why: "staging grace"})
		case now.Sub(c.lastUsed) <= PackTreeMaxAge:
			res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, Why: "legacy within 14d"})
		default:
			c.why = "legacy >14d"
			toRemove = append(toRemove, c)
		}
	}

	groupKeys := make([]packTreeGroupKey, 0, len(groups))
	for k := range groups {
		groupKeys = append(groupKeys, k)
	}
	sort.Slice(groupKeys, func(i, j int) bool {
		if groupKeys[i].RepoSlug != groupKeys[j].RepoSlug {
			return groupKeys[i].RepoSlug < groupKeys[j].RepoSlug
		}
		return groupKeys[i].SubdirKey < groupKeys[j].SubdirKey
	})

	for _, k := range groupKeys {
		list := groups[k]
		sort.Slice(list, func(i, j int) bool {
			if !list[i].lastUsed.Equal(list[j].lastUsed) {
				return list[i].lastUsed.After(list[j].lastUsed)
			}
			return list[i].name > list[j].name
		})
		for i, c := range list {
			switch {
			case i < PackTreeKeep:
				res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, RepoSlug: c.repoSlug, SubdirKey: c.subdirKey, Why: "keep-3"})
			case c.pinned:
				res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, RepoSlug: c.repoSlug, SubdirKey: c.subdirKey, Why: "pinned"})
			case now.Sub(c.lastUsed) < PackTreeStagingGrace:
				res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, RepoSlug: c.repoSlug, SubdirKey: c.subdirKey, Why: "staging grace"})
			case i >= PackTreeGroupCeiling:
				c.why = "ceiling >10"
				toRemove = append(toRemove, c)
			case now.Sub(c.lastUsed) > PackTreeMaxAge:
				c.why = "unused >14d"
				toRemove = append(toRemove, c)
			default:
				res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, RepoSlug: c.repoSlug, SubdirKey: c.subdirKey, Why: "within 14d"})
			}
		}
	}

	sort.Slice(toRemove, func(i, j int) bool { return toRemove[i].name < toRemove[j].name })

	for _, c := range toRemove {
		sz := dirSizeBytes(c.path)
		entry := PackTreeEntry{
			Name:      c.name,
			Path:      c.path,
			RepoSlug:  c.repoSlug,
			SubdirKey: c.subdirKey,
			Bytes:     sz,
			Why:       c.why,
		}
		if !apply {
			res.Removed = append(res.Removed, entry)
			res.Bytes += sz
			continue
		}

		var lockHeld bool
		var removeErr error
		ran := guard.Do(func() bool {
			again, lerr := os.Lstat(c.path)
			if lerr != nil || again.Mode()&os.ModeSymlink != 0 || !again.IsDir() {
				return false
			}
			if now.Sub(again.ModTime()) < PackTreeStagingGrace {
				return false
			}
			if meta, merr := packsrc.ReadTreeMeta(c.path); merr == nil && !meta.LastUsed.IsZero() {
				if now.Sub(meta.LastUsed) < PackTreeStagingGrace {
					return false
				}
			}
			return true
		}, func() {
			if c.repoSlug != "" {
				unlock, lerr := packsrc.TryLockMirrorBySlug(packsDir, c.repoSlug)
				if lerr != nil {
					if errors.Is(lerr, packsrc.ErrLockHeld) {
						lockHeld = true
						return
					}
					removeErr = lerr
					return
				}
				defer unlock()
			}
			removeErr = os.RemoveAll(c.path)
		})

		if lockHeld || !ran {
			why := "staging grace"
			if lockHeld {
				why = "mirror lock held"
			}
			res.Kept = append(res.Kept, PackTreeEntry{Name: c.name, Path: c.path, RepoSlug: c.repoSlug, SubdirKey: c.subdirKey, Why: why})
			continue
		}
		if removeErr != nil {
			entry.Err = removeErr
			res.Removed = append(res.Removed, entry)
			continue
		}
		res.Removed = append(res.Removed, entry)
		res.Bytes += sz
	}

	return res
}

func isCommitPinned(treeName string, pinned map[string]bool) bool {
	if len(pinned) == 0 {
		return false
	}
	lower := strings.ToLower(treeName)
	if pinned[lower] {
		return true
	}
	if commit, _, ok := strings.Cut(lower, "-"); ok {
		return pinned[commit]
	}
	return false
}

func anyMirrorLockHeld(packsDir string) (bool, error) {
	locksDir := filepath.Join(packsDir, "locks")
	entries, err := os.ReadDir(locksDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".lock") ||
			strings.HasPrefix(name, "lockfile-") ||
			strings.HasPrefix(name, "check-") {
			continue
		}
		slug := strings.TrimSuffix(name, ".lock")
		unlock, err := packsrc.TryLockMirrorBySlug(packsDir, slug)
		if err != nil {
			if errors.Is(err, packsrc.ErrLockHeld) {
				return true, nil
			}
			return true, nil // fail-closed on lock probe error
		}
		unlock()
	}
	return false, nil
}
