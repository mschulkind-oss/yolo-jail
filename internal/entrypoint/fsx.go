// Filesystem incident history codified in Go, so idiomatic-Go habits
// (tmp+rename onto bind mounts, rmtree of mount anchors) can't reintroduce
// documented breakages.
//
// The load-bearing rules:
//
//   - WriteInPlace: truncate + write the SAME inode; NEVER tmp+rename. A
//     file->file bind mount is pinned to the inode it captured at container
//     start, so an atomic rename swaps in a new inode the mount can't see, and
//     running jails silently stop seeing refreshes (docs/reference/agent-briefings.md,
//     "treat as load-bearing"). Go's os.WriteFile already truncates in place —
//     this wrapper exists to NAME the invariant and to be the single audited
//     write path (a lint rule bans rename-based writes outside fsx).
//   - ClearContents: empty a directory's CONTENTS without removing the dir
//     itself — the dir is a mount anchor; removing it detaches the mount
//     (2026-07-04 regression).
//     recreate" pattern.
//   - Relative symlinks: created RELATIVE and compared as raw link strings
//     (ensure_global_storage creates relative symlinks; the drift/golden
//     compares readlink targets as strings, not resolved paths).
//
// Source of truth: docs/reference/agent-briefings.md + the storage/prune incident
// history.
package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
)

// WriteInPlace writes data to path by TRUNCATING the existing file in place
// (never tmp+rename), preserving the inode a bind mount may be pinned to.
// Creates the file (mode perm) if absent. This is the ONLY sanctioned write
// path for bind-mount-visible files.
func WriteInPlace(path string, data []byte, perm os.FileMode) error {
	// os.WriteFile opens with O_WRONLY|O_CREATE|O_TRUNC — truncates the
	// existing inode, does not unlink+recreate. That is exactly the required
	// semantic; we wrap it to make the invariant explicit and greppable.
	// The chmod's error is dropped because the very next line reports the same fact
	// better: this unlock exists only so the O_TRUNC below can succeed, so a chmod
	// that failed for a reason that MATTERS comes back as the WriteFile's EACCES,
	// which is returned to the caller. A chmod that failed for a reason that does not
	// (the file is already writable by another route — a root agent, an ACL) would
	// produce a warning about a write that then worked.
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o200 == 0 {
		_ = os.Chmod(path, 0o644)
	}
	return os.WriteFile(path, data, perm)
}

// WriteInPlaceIfChanged is WriteInPlace that touches nothing when path already is a REGULAR
// file (os.Lstat: a symlink is never taken for a match) of exactly these bytes and exactly
// these permission bits. It reports whether it wrote. A match costs one lstat and one read:
// no O_TRUNC, no chmod, so a bind-mounted file keeps its inode and its mtime.
func WriteInPlaceIfChanged(path string, data []byte, perm os.FileMode) (bool, error) {
	inPass := claimAnchorEntry(path)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode().IsRegular() && info.Mode().Perm() == perm.Perm() && info.Size() == int64(len(data)) {
			if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
				return false, nil
			}
		}
		// In a generated-script directory only, act on the NAME: a link planted there is
		// replaced by a regular file, never written through to whatever it points at
		// (no-symlink-guessing). Elsewhere a link is the user's layout (the home's .bashrc)
		// and is written through, as WriteInPlace always did.
		if inPass && info.Mode()&os.ModeSymlink != 0 {
			if err := os.Remove(path); err != nil {
				return true, err
			}
		}
	}
	if err := WriteInPlace(path, data, perm); err != nil {
		return true, err
	}
	return true, os.Chmod(path, perm)
}

// WriteInPlaceContentIfChanged is WriteInPlace that touches nothing when path already is a regular
// file holding exactly these bytes. Unlike WriteInPlaceIfChanged it neither compares nor sets the
// mode: WriteInPlace's perm applies at creation only, so a file keeps the mode it has, which is the
// contract the surface and side-file writers have always had. It reports whether it wrote.
func WriteInPlaceContentIfChanged(path string, data []byte, perm os.FileMode) (bool, error) {
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
			return false, nil
		}
	}
	return true, WriteInPlace(path, data, perm)
}

// WriteStringInPlace is the string convenience form of WriteInPlace.
func WriteStringInPlace(path, data string, perm os.FileMode) error {
	return WriteInPlace(path, []byte(data), perm)
}

// IsMountPoint returns true if path is a mount point inside the container.
func IsMountPoint(path string) bool {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	return mountPointIn(string(data), path)
}

// mountPointIn reports whether path is the mount point of a line of mountinfo. The kernel
// writes a space, tab, newline or backslash in that field as an octal escape (\040, \011,
// \012, \134) — which is what lets a line be split on whitespace at all — so the field is
// decoded before it is compared, or a mount at a path with a space in it is never one.
func mountPointIn(mountinfo, path string) bool {
	clean := filepath.Clean(path)
	for _, line := range strings.Split(mountinfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && ioprio.UnescapeMountinfo(fields[4]) == clean {
			return true
		}
	}
	return false
}

// ClearContents removes every entry INSIDE dir but leaves dir itself in place
// (it may be a mount anchor). A missing dir is not an error (nothing to clear).
func ClearContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// EnsureRelativeSymlink makes linkPath a symlink whose RAW target is exactly
// target (a relative string, as ensure_global_storage creates them). If
// linkPath already exists as a symlink with the identical raw target, it is a
// no-op; if it exists with a different target (or as a non-symlink), it is
// replaced. The stored target is compared as a raw string — never resolved.
func EnsureRelativeSymlink(target, linkPath string) error {
	if cur, err := os.Readlink(linkPath); err == nil {
		if cur == target {
			return nil
		}
		if err := os.Remove(linkPath); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		// linkPath exists but isn't a symlink (Readlink returns EINVAL) — or
		// hit another error. Remove a non-symlink so we can create the link;
		// propagate genuine errors.
		if _, statErr := os.Lstat(linkPath); statErr == nil {
			if err := os.Remove(linkPath); err != nil {
				return err
			}
		}
	}
	return os.Symlink(target, linkPath)
}

// SameInode reports whether two paths refer to the same (dev, inode) — used by
// callers guarding "only unlink the socket file WE bound" style checks.
func SameInode(a, b string) (bool, error) {
	sa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	sb, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(sa, sb), nil
}

// anchorPasses holds the open convergent syncs of generated-script directories. A directory
// under a bind-mount anchor is never emptied up front (resetAnchorDir did, and rewrote every
// file); a pass records the names the generators write into it and removes only the rest.
var anchorPasses = struct {
	sync.Mutex
	claimed map[string]map[string]bool
}{claimed: map[string]map[string]bool{}}

// beginAnchorSync opens a convergent pass over dir: it creates dir if absent and leaves its
// contents alone. Every file a generator then writes into dir is claimed
// (claimAnchorEntry); pruneAnchorDir removes the unclaimed.
func beginAnchorSync(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	anchorPasses.Lock()
	anchorPasses.claimed[filepath.Clean(dir)] = map[string]bool{}
	anchorPasses.Unlock()
	return nil
}

func claimAnchorEntry(path string) (inPass bool) {
	path = filepath.Clean(path)
	anchorPasses.Lock()
	defer anchorPasses.Unlock()
	// A file at any depth claims the top-level entry of every open pass it lies under, so a
	// generated subdirectory (block/claude-security/...) is kept whole.
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if c, ok := anchorPasses.claimed[dir]; ok {
			inPass = true
			rel, err := filepath.Rel(dir, path)
			if err == nil {
				c[strings.SplitN(rel, string(filepath.Separator), 2)[0]] = true
			}
		}
	}
	return inPass
}

// claimedOrExists answers "does a carrier for this name exist in THIS generation": inside an
// open pass only a claimed name counts (a leftover from the last boot is stale until written),
// outside one the file's existence.
func claimedOrExists(path string) bool {
	path = filepath.Clean(path)
	anchorPasses.Lock()
	c, ok := anchorPasses.claimed[filepath.Dir(path)]
	hit := ok && c[filepath.Base(path)]
	anchorPasses.Unlock()
	if ok {
		return hit
	}
	return pathExists(path)
}

// pruneAnchorDir removes every entry of dir this pass did not claim, never dir itself, and
// keeps the pass open so a later writer's claims still count. names in keep are exempt.
func pruneAnchorDir(dir string, keep ...string) error {
	dir = filepath.Clean(dir)
	anchorPasses.Lock()
	c, open := anchorPasses.claimed[dir]
	anchorPasses.Unlock()
	if !open {
		return nil // no pass: nothing was claimed, so nothing may be called stale
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	exempt := map[string]bool{}
	for _, k := range keep {
		exempt[k] = true
	}
	for _, en := range entries {
		if c[en.Name()] || exempt[en.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, en.Name())); err != nil {
			return err
		}
	}
	return nil
}

// endAnchorSync prunes dir's unclaimed entries and closes its pass.
func endAnchorSync(dir string) error {
	err := pruneAnchorDir(dir)
	anchorPasses.Lock()
	delete(anchorPasses.claimed, filepath.Clean(dir))
	anchorPasses.Unlock()
	return err
}

// syncAnchorDir converges dir to exactly desired (name -> content, mode 0o755): changed files
// are rewritten in place, unchanged ones are not touched, stale ones are removed.
func syncAnchorDir(dir string, desired map[string]string) error {
	if err := beginAnchorSync(dir); err != nil {
		return err
	}
	for name, content := range desired {
		if err := writeExecutableIfChanged(filepath.Join(dir, name), content); err != nil {
			return err
		}
	}
	return endAnchorSync(dir)
}
