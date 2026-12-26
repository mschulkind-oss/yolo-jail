package prune

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// sharedTreeFormat is the stamp format a launch writes into a verified shared tree copy
// (internal/cli treeCopyFormat). A copy whose stamp does not carry it is not reusable.
const sharedTreeFormat = "tree-copy/3"

// SharedTreeCopiesReap is the outcome of one PruneSharedTreeCopies pass.
type SharedTreeCopiesReap struct {
	// Declined is true when the sweep could not make a safe decision (unknown mounts, an
	// unreadable root, or a slug lock that could not be taken). A declined sweep deletes nothing.
	Declined bool
	Removed  int
	Bytes    int64
	Names    []string
	// Kept counts what survived, by reason: newest, leased, mounted, fresh.
	Kept   map[string]int
	Errors []string
}

// sharedTreeStamp is the part of the stamp this sweep reads.
type sharedTreeStamp struct {
	Format string `json:"format"`
}

// sharedTreeValidStamp returns the stamp's mtime and whether dir carries a readable tree-copy/3
// stamp. A stamp that is a symlink, unreadable or of another format is not valid.
func sharedTreeValidStamp(dir string) (time.Time, bool) {
	p := filepath.Join(dir, "stamp")
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return time.Time{}, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return time.Time{}, false
	}
	var s sharedTreeStamp
	if json.Unmarshal(raw, &s) != nil || s.Format != sharedTreeFormat {
		return time.Time{}, false
	}
	return st.ModTime(), true
}

// sharedTreeLeased reports whether a launch holds the lease of copy dir. The lease is probed with
// a non-blocking exclusive flock: it succeeds only when no launch holds the shared lease. A
// missing lease holds nothing; a lease that cannot be opened is treated as held (kept).
func sharedTreeLeased(dir string) bool {
	f, err := os.OpenFile(filepath.Join(dir, "lease"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil
}

// removeSharedTree deletes p. A read-only directory tree is made owner-writable and retried, so a
// copy the verified tree left read-only still goes; only a removal that succeeds is counted.
func removeSharedTree(p string) error {
	if err := os.RemoveAll(p); err == nil {
		return nil
	}
	_ = filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(p)
}

// PruneSharedTreeCopies reclaims superseded and unleased copies under the machine-wide root
// (STC-D1..D5). Per slug, the newest valid published copy is always kept. Any other copy is kept
// while a launch holds its lease or a live container mounts it; a .tmp- fresh within the grace is
// kept too. The rest is renamed under the slug lock into a .reap- directory and deleted after the
// lock is released.
//
// mountsKnown=false declines with zero reads and zero deletions. apply=false reports exactly what
// an apply would remove. guard brackets each deletion (nil runs it directly).
func PruneSharedTreeCopies(root string, mountSources map[string]bool, mountsKnown, apply bool,
	now time.Time, guard Guard) SharedTreeCopiesReap {
	rep := SharedTreeCopiesReap{Names: []string{}, Kept: map[string]int{}}
	if !mountsKnown {
		rep.Declined = true
		return rep
	}
	if root == "" {
		return rep
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return rep
	}
	if err != nil {
		rep.Declined = true
		return rep
	}
	for _, e := range entries {
		slug := e.Name()
		if strings.HasSuffix(slug, ".lock") || strings.HasPrefix(slug, ".") {
			continue
		}
		slugDir := filepath.Join(root, slug)
		if st, err := os.Lstat(slugDir); err != nil || !st.IsDir() {
			continue
		}
		pruneSharedSlug(slug, slugDir, mountSources, apply, now, guard, &rep)
	}
	sort.Strings(rep.Names)
	return rep
}

// sharedCandidate is one directory the sweep wants gone, inside slugDir.
type sharedCandidate struct {
	name  string
	dir   string
	bytes int64
	// reap marks a leftover .reap- directory: already renamed, so it is deleted without a rename.
	reap bool
}

// doomed is a renamed copy waiting, outside the lock, for its .reap- directory to be deleted.
type doomed struct {
	name  string
	reap  string
	bytes int64
}

// pruneSharedSlug sweeps one slug directory under its <slug>.lock. The lock is taken blocking,
// as a launch takes it, and is never unlinked.
func pruneSharedSlug(slug, slugDir string, mountSources map[string]bool, apply bool,
	now time.Time, guard Guard, rep *SharedTreeCopiesReap) {
	lf, err := os.OpenFile(slugDir+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		rep.Declined = true
		rep.Errors = append(rep.Errors, fmt.Sprintf("slug %s: lock: %v", slug, err))
		return
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		lf.Close()
		rep.Declined = true
		rep.Errors = append(rep.Errors, fmt.Sprintf("slug %s: lock: %v", slug, err))
		return
	}
	var gone []doomed
	func() {
		defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN); lf.Close() }()
		gone = collectSharedSlug(slug, slugDir, mountSources, apply, now, guard, rep)
	}()
	// Deletion happens after the lock is released: only the rename needed the lock.
	for _, d := range gone {
		if err := removeSharedTree(d.reap); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("slug %s: remove %s: %v", slug, d.name, err))
			continue
		}
		rep.Removed++
		rep.Bytes += d.bytes
		rep.Names = append(rep.Names, slug+"/"+d.name)
	}
}

// collectSharedSlug decides what in slugDir goes and, on apply, renames each doomed copy to
// <reap>/x under the lock. It returns the renamed copies. Dry runs return nothing: they count
// what an apply would remove directly into rep.
func collectSharedSlug(slug, slugDir string, mountSources map[string]bool, apply bool,
	now time.Time, guard Guard, rep *SharedTreeCopiesReap) []doomed {
	entries, err := os.ReadDir(slugDir)
	if err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("slug %s: read: %v", slug, err))
		rep.Declined = true
		return nil
	}
	type published struct {
		name  string
		dir   string
		stamp time.Time
		valid bool
	}
	var pubs []published
	var cands []sharedCandidate
	for _, e := range entries {
		name := e.Name()
		dir := filepath.Join(slugDir, name)
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() {
			continue
		}
		switch {
		case strings.HasPrefix(name, ".reap-"):
			// A leftover of an interrupted deletion: no grace. Its nested copy's lease still guards it.
			cands = append(cands, sharedCandidate{name: name, dir: dir, bytes: dirSizeBytes(dir), reap: true})
		case strings.HasPrefix(name, ".tmp-"):
			// An unstamped .tmp- is a copy still being built: kept while fresh. A stamped one is a fallback a
			// launch may serve; it is not an election candidate and gets no grace.
			if !sharedStampPresent(dir) && now.Sub(st.ModTime()) < StaleAgentSubdirGrace {
				rep.Kept["fresh"]++
				continue
			}
			cands = append(cands, sharedCandidate{name: name, dir: dir, bytes: dirSizeBytes(dir)})
		default:
			stamp, valid := sharedTreeValidStamp(dir)
			pubs = append(pubs, published{name: name, dir: dir, stamp: stamp, valid: valid})
		}
	}
	// The election: only published copies with a valid stamp compete; the newest stamp wins.
	newest := -1
	for i, p := range pubs {
		if p.valid && (newest < 0 || p.stamp.After(pubs[newest].stamp)) {
			newest = i
		}
	}
	for i, p := range pubs {
		if i == newest {
			rep.Kept["newest"]++
			continue
		}
		cands = append(cands, sharedCandidate{name: p.name, dir: p.dir, bytes: dirSizeBytes(p.dir)})
	}
	var out []doomed
	for _, c := range cands {
		lease := c.dir
		if c.reap {
			// A leftover .reap- holds the renamed copy at x; its lease moved with it.
			lease = filepath.Join(c.dir, "x")
		}
		if sharedTreeLeased(lease) {
			rep.Kept["leased"]++
			continue
		}
		if mountedUnder(c.dir, mountSources) {
			rep.Kept["mounted"]++
			continue
		}
		if !apply {
			rep.Removed++
			rep.Bytes += c.bytes
			rep.Names = append(rep.Names, slug+"/"+c.name)
			continue
		}
		if c.reap {
			out = append(out, doomed{name: c.name, reap: c.dir, bytes: c.bytes})
			continue
		}
		dir := c.dir
		var reap string
		ran := guard.Do(func() bool {
			return !sharedTreeLeased(dir) && !mountedUnder(dir, mountSources) && sharedExists(dir)
		}, func() {
			tmp, err := os.MkdirTemp(slugDir, ".reap-")
			if err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("slug %s: %v", slug, err))
				return
			}
			// The copy moves INSIDE the reap directory, so the reap directory is the unit deleted later.
			if err := os.Rename(dir, filepath.Join(tmp, "x")); err != nil {
				_ = os.Remove(tmp)
				rep.Errors = append(rep.Errors, fmt.Sprintf("slug %s: %v", slug, err))
				return
			}
			reap = tmp
		})
		if ran && reap != "" {
			out = append(out, doomed{name: c.name, reap: reap, bytes: c.bytes})
		}
	}
	return out
}

// sharedStampPresent reports whether dir carries a stamp file at all, valid or not.
func sharedStampPresent(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, "stamp"))
	return err == nil
}

// sharedExists reports whether p is present (no follow).
func sharedExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
