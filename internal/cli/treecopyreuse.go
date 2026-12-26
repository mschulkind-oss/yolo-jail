package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/treedigest"
)

// treecopyreuse.go is the macos-user tree arm's copy (run.TreeBuildRequest.ReuseCopies): a patched
// extension's build copied out of the capture store ONCE per build, under the workspace's stable
// root (paths.TreeCopyRoot), and handed as it is to every later launch handed the same build.
//
// WHY ONLY macos-user. A container mounts its copy for the jail's whole life, so a copy is one
// launch's and goes with its pack tree. macos-user reads its copy once, into the home overlay, and
// the overlay's own reuse keys on the copy's store entry and prefix (run's patchedTreeIdentities),
// so a copy whose bytes are the entry's can be shared by every launch of that build.
//
// THE LAYOUT. <root>/<PatchedCopySlug(key)>/<hash of entry and prefix>/ holds `tree`, the copy, and
// `lease`, an empty file. A copy is made in a `.tmp-` directory beside it, checked against the
// entry's completion marker as every copy is (copyTreeForLaunch), and only then RENAMED into place,
// so a copy at its final name is whole: nothing is ever written into one after the rename.
//
// LIVENESS, NOT AGE. Each launch that hands a copy holds a shared flock on its lease for the rest of
// its process. A launch settling its own copy reaps only the leftovers no copy can be handed from: a
// `.tmp-` a crashed copy left with no stamp and no lease held, and a `.reap-` an interrupted removal
// left. A superseded copy another entry made, or a stamped `.tmp-` a container may still mount, is
// PruneSharedTreeCopies' to reclaim under its live-mount evidence, never a launch's. Creating a
// directory with its lease and reaping both happen under the extension's own lock (<slug>.lock), so
// a reaper never sees a directory between its creation and its lease, and a launch never takes a
// lease on a directory being reaped.
//
// THE TRUST is the overlay's: the copy is the host user's, in yolo's host state dir, which the
// sandbox account cannot write; and the overlay that reads it is itself reused on its digest.

const (
	treeCopyTreeLeaf  = "tree"
	treeCopyLeaseLeaf = "lease"
	treeCopyStampLeaf = "stamp"
	treeCopyTmpPrefix = ".tmp-"
	treeCopyReapLeaf  = ".reap-"
)

// heldTreeCopies are the leases this process holds, one open descriptor each, never closed: a
// lease ends with the process, which is how a reaper knows the copy is no longer read.
var (
	heldTreeCopiesMu sync.Mutex
	heldTreeCopies   []*os.File
)

func holdTreeCopyLease(f *os.File) {
	heldTreeCopiesMu.Lock()
	heldTreeCopies = append(heldTreeCopies, f)
	heldTreeCopiesMu.Unlock()
}

// treeCopyFormat is folded into every copy's name and stamp. Bump it whenever what a copy holds
// for the same entry changes (capture.CopyTree's modes or link handling), so no copy an older yolo
// made is handed.
const treeCopyFormat = "tree-copy/3"

// treeCopyStamp records the identity and integrity digest of a reusable tree copy.
type treeCopyStamp struct {
	Format      string `json:"format"`
	Key         string `json:"key"`
	Prefix      string `json:"prefix"`
	Ext         string `json:"ext"`
	PatchDigest string `json:"patch_digest,omitempty"`
	TreeDigest  string `json:"tree_digest"`
	StatDigest  string `json:"stat_digest,omitempty"`
}

// treeCopyName is the directory name of the copy of entry key's prefix.
func treeCopyName(key, prefix string) string {
	sum := sha256.Sum256([]byte(treeCopyFormat + "\x00" + key + "\x00" + prefix))
	return hex.EncodeToString(sum[:])[:32]
}

// treeCopyStats summarizes what copyTreeForLaunchStats did for perf span attributes.
type treeCopyStats struct {
	mode  string
	files int
	bytes int64
}

// reusableTreeCopy is copyTreeForLaunch under a stable root: the copy an earlier launch made of
// this entry when there is one, a new one otherwise, and every copy of f no launch holds reaped.
// errTreeEntryGone when the entry is no longer in the store, whether or not a copy of it exists,
// so the caller re-reads the record as it does for a copy cut short.
func reusableTreeCopy(f packload.Fork, key, root string, errw io.Writer) (string, treeCopyStats, error) {
	store := &capture.Store{Dir: paths.CapturesDir()}
	prefix := packdecl.TreeReservedDir(f.Bin)
	slugDir := filepath.Join(root, run.PatchedCopySlug(f.Key()))
	name := treeCopyName(key, prefix)
	final := filepath.Join(slugDir, name)
	entry, err := store.Resolve(key)
	if err != nil {
		return "", treeCopyStats{mode: "reaped"}, errTreeEntryGone
	}
	if err := os.MkdirAll(slugDir, 0o700); err != nil {
		return "", treeCopyStats{mode: "error"}, err
	}

	patchDigest := ""
	if series, err := f.ReadSeries(); err == nil {
		patchDigest = series.Digest
	}
	want := treeCopyStamp{
		Format:      treeCopyFormat,
		Key:         key,
		Prefix:      prefix,
		Ext:         f.Key(),
		PatchDigest: patchDigest,
	}

	// UNDER THE EXTENSION'S LOCK: take the existing copy's lease (after verifying its stamp and
	// destination tree digest), or make the directory a new copy goes into with its lease held;
	// then reap what no launch holds.
	var tmp string
	var lease *os.File
	var reaped []string
	err = withTreeCopyLock(slugDir, func() error {
		if l, ok := leaseTreeCopy(final, want); ok {
			lease = l
		} else {
			// Anything at the final name that is not a whole, leasable, verified copy is left alone:
			// a later launch's copy is made beside it.
			d, err := os.MkdirTemp(slugDir, treeCopyTmpPrefix)
			if err != nil {
				return err
			}
			l, err := createTreeCopyLease(d)
			if err != nil {
				_ = os.RemoveAll(d)
				return err
			}
			tmp, lease = d, l
		}
		reaped = reapTreeCopyLeftovers(slugDir, tmp)
		return nil
	})
	// THE REMOVALS RUN OUTSIDE THE LOCK: each reaped copy was renamed aside under it, so no launch can
	// take it, and a large tree's removal must not hold up another launch of the extension.
	for _, p := range reaped {
		_ = removeTreeCopy(p)
	}
	if err != nil {
		return "", treeCopyStats{mode: "error"}, err
	}
	if tmp == "" {
		holdTreeCopyLease(lease)
		return filepath.Join(final, treeCopyTreeLeaf), treeCopyStats{mode: "reused"}, nil
	}

	// A NEW COPY, made outside the lock (it is the slow part) into the leased directory.
	res, cerr := capture.CopyTree(capture.CopyTreeOptions{Entry: entry, Prefix: prefix,
		Dest: filepath.Join(tmp, treeCopyTreeLeaf), Stderr: errw})
	treeCopied(key)
	if _, err := store.Resolve(key); err != nil {
		_ = lease.Close()
		_ = os.RemoveAll(tmp)
		stats := treeCopyStats{mode: "reaped"}
		if res != nil {
			stats.files, stats.bytes = res.Files, res.Bytes
		}
		return "", stats, errTreeEntryGone
	}
	if cerr != nil {
		_ = lease.Close()
		_ = os.RemoveAll(tmp)
		return "", treeCopyStats{mode: "error"}, cerr
	}
	treePath := filepath.Join(tmp, treeCopyTreeLeaf)
	treeDigest, err := treedigest.Of(treePath)
	if err != nil {
		_ = lease.Close()
		_ = os.RemoveAll(tmp)
		return "", treeCopyStats{mode: "error"}, err
	}
	statDigest, err := statTreeDigest(treePath)
	if err != nil {
		_ = lease.Close()
		_ = os.RemoveAll(tmp)
		return "", treeCopyStats{mode: "error"}, err
	}
	want.TreeDigest = treeDigest
	want.StatDigest = statDigest
	stampBytes, err := json.Marshal(want)
	if err != nil {
		_ = lease.Close()
		_ = os.RemoveAll(tmp)
		return "", treeCopyStats{mode: "error"}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, treeCopyStampLeaf), stampBytes, 0o644); err != nil {
		_ = lease.Close()
		_ = os.RemoveAll(tmp)
		return "", treeCopyStats{mode: "error"}, err
	}
	var dir string
	reusedWinner := false
	err = withTreeCopyLock(slugDir, func() error {
		if err := os.Rename(tmp, final); err == nil {
			dir = final
			return nil
		}
		// ANOTHER LAUNCH NAMED ITS COPY OF THIS ENTRY FIRST: hand that one if valid, and drop this.
		if l, ok := leaseTreeCopy(final, want); ok {
			_ = lease.Close()
			lease, dir = l, final
			reusedWinner = true
			_ = os.RemoveAll(tmp)
			return nil
		}
		// final is still held by another launch but failed verification (e.g. tampered or
		// different patch stamp); hand this launch's verified tmp copy without disturbing final.
		dir = tmp
		return nil
	})
	if err != nil {
		_ = lease.Close()
		_ = os.RemoveAll(tmp)
		return "", treeCopyStats{mode: "error"}, err
	}
	holdTreeCopyLease(lease)
	if reusedWinner {
		return filepath.Join(dir, treeCopyTreeLeaf), treeCopyStats{mode: "reused"}, nil
	}
	stats := treeCopyStats{mode: res.Mechanism(), files: res.Files, bytes: res.Bytes}
	return filepath.Join(dir, treeCopyTreeLeaf), stats, nil
}

// withTreeCopyLock runs fn holding the exclusive flock of slugDir's lock file.
func withTreeCopyLock(slugDir string, fn func() error) error {
	lf, err := os.OpenFile(slugDir+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) }()
	return fn()
}

// createTreeCopyLease creates dir's lease and holds it shared.
func createTreeCopyLease(dir string) (*os.File, error) {
	l, err := os.OpenFile(filepath.Join(dir, treeCopyLeaseLeaf), os.O_RDONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// leaseTreeCopy holds the lease of the copy at dir, shared, when dir is a real directory holding a
// verified copy, stamp, and lease. Called under the extension's lock, so no reaper holds the lease exclusively.
func leaseTreeCopy(dir string, want treeCopyStamp) (*os.File, bool) {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, false
	}
	if fi, err := os.Lstat(filepath.Join(dir, treeCopyTreeLeaf)); err != nil || !fi.IsDir() {
		return nil, false
	}
	l, err := os.OpenFile(filepath.Join(dir, treeCopyLeaseLeaf), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		_ = l.Close()
		return nil, false
	}
	if !verifyTreeCopyStamp(dir, want) {
		_ = l.Close()
		return nil, false
	}
	return l, true
}

// verifyTreeCopyStamp checks that dir's stamp file matches want and that the copied tree's
// canonical digest matches the stamp's TreeDigest.
func verifyTreeCopyStamp(dir string, want treeCopyStamp) bool {
	raw, err := os.ReadFile(filepath.Join(dir, treeCopyStampLeaf))
	if err != nil {
		return false
	}
	var got treeCopyStamp
	if err := json.Unmarshal(raw, &got); err != nil {
		return false
	}
	if got.Format != want.Format ||
		got.Key != want.Key ||
		got.Prefix != want.Prefix ||
		got.Ext != want.Ext ||
		got.PatchDigest != want.PatchDigest ||
		got.TreeDigest == "" {
		return false
	}
	treePath := filepath.Join(dir, treeCopyTreeLeaf)
	if got.StatDigest != "" {
		actualStat, err := statTreeDigest(treePath)
		return err == nil && actualStat == got.StatDigest
	}
	actual, err := treedigest.Of(treePath)
	if err != nil || actual != got.TreeDigest {
		return false
	}
	if statDigest, err := statTreeDigest(treePath); err == nil {
		got.StatDigest = statDigest
		if updated, err := json.Marshal(got); err == nil {
			_ = writeTreeCopyStampAtomic(filepath.Join(dir, treeCopyStampLeaf), updated)
		}
	}
	return true
}

func writeTreeCopyStampAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".stamp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// statTreeDigest hashes the tree's structure, symlink targets, and file stat metadata
// (exec bit, size, nanosecond mtime) without reading file contents, so unchanged reuse
// verification avoids full-tree byte hashing while still catching edits, chmods, additions,
// deletions, and retargeted symlinks.
//
// Subdirectories are hashed concurrently via a bounded worker semaphore using a deterministic
// Merkle hash per directory, avoiding single-threaded WalkDir and per-entry path/fmt overhead.
func statTreeDigest(root string) (string, error) {
	fi, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s: not a directory", root)
	}
	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}
	sem := make(chan struct{}, workers)
	sum, err := hashStatDir(root, sem)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum[:]), nil
}

func hashStatDir(dir string, sem chan struct{}) ([32]byte, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return [32]byte{}, err
	}
	var (
		wg      sync.WaitGroup
		subSums = make([][32]byte, len(ents))
		subErrs = make([]error, len(ents))
		infos   = make([]fs.FileInfo, len(ents))
		links   = make([]string, len(ents))
		kinds   = make([]byte, len(ents)) // 'd', 'l', 'f'
	)
	for i, d := range ents {
		name := d.Name()
		p := filepath.Join(dir, name)
		typ := d.Type()
		if typ == 0 {
			info, err := d.Info()
			if err != nil {
				wg.Wait()
				return [32]byte{}, err
			}
			infos[i] = info
			typ = info.Mode().Type()
		}
		switch {
		case typ&fs.ModeSymlink != 0:
			kinds[i] = 'l'
			target, err := os.Readlink(p)
			if err != nil {
				wg.Wait()
				return [32]byte{}, err
			}
			links[i] = target
		case typ.IsDir():
			kinds[i] = 'd'
			select {
			case sem <- struct{}{}:
				wg.Add(1)
				go func(idx int, subDir string) {
					defer func() {
						<-sem
						wg.Done()
					}()
					subSums[idx], subErrs[idx] = hashStatDir(subDir, sem)
				}(i, p)
			default:
				subSums[i], subErrs[i] = hashStatDir(p, sem)
			}
		default:
			kinds[i] = 'f'
			info := infos[i]
			if info == nil {
				info, err = d.Info()
				if err != nil {
					wg.Wait()
					return [32]byte{}, err
				}
				infos[i] = info
			}
			if !info.Mode().IsRegular() {
				wg.Wait()
				return [32]byte{}, fmt.Errorf("%s: not a regular file, directory or symlink", p)
			}
		}
	}
	wg.Wait()

	h := sha256.New()
	var buf []byte
	for i, d := range ents {
		if subErrs[i] != nil {
			return [32]byte{}, subErrs[i]
		}
		buf = buf[:0]
		switch kinds[i] {
		case 'l':
			buf = append(buf, "l "...)
			buf = append(buf, d.Name()...)
			buf = append(buf, ' ')
			buf = append(buf, links[i]...)
			buf = append(buf, '\n')
		case 'd':
			buf = append(buf, "d "...)
			buf = append(buf, d.Name()...)
			buf = append(buf, ' ')
			buf = append(buf, subSums[i][:]...)
			buf = append(buf, '\n')
		case 'f':
			info := infos[i]
			buf = append(buf, "f "...)
			buf = append(buf, d.Name()...)
			buf = append(buf, ' ')
			buf = strconv.AppendUint(buf, uint64(info.Mode().Perm()&0o111), 8)
			buf = append(buf, ' ')
			buf = strconv.AppendInt(buf, info.Size(), 10)
			buf = append(buf, ' ')
			buf = strconv.AppendInt(buf, info.ModTime().UnixNano(), 10)
			buf = append(buf, '\n')
		}
		_, _ = h.Write(buf)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}

// reapTreeCopyLeftovers renames aside, under slugDir's lock, only the directories a launch can
// never be handed: a `.tmp-` no launch holds (its lease is absent or lockable) that has no stamp,
// which is a copy a crashed launch never finished, and a `.reap-` an earlier removal left behind.
// Each renamed directory is returned for the caller to remove once it has let go of the lock. A
// verified copy at its final name, a stamped `.tmp-` fallback (a container may still mount it after
// its launch exits), a superseded copy, and the lock file are never touched here:
// PruneSharedTreeCopies reclaims those under its live-mount evidence. tmp, this launch's own copy,
// is skipped. Best-effort: a copy left behind costs disk, never a launch.
func reapTreeCopyLeftovers(slugDir, tmp string) (aside []string) {
	ents, err := os.ReadDir(slugDir)
	if err != nil {
		return nil
	}
	for _, e := range ents {
		name := e.Name()
		p := filepath.Join(slugDir, name)
		if p == tmp || !e.IsDir() {
			continue
		}
		switch {
		case strings.HasPrefix(name, treeCopyReapLeaf):
			// An interrupted removal's leftover: already aside, so it is only removed.
		case strings.HasPrefix(name, treeCopyTmpPrefix):
			if !reapableTmpCopy(p) {
				continue
			}
			dir, err := os.MkdirTemp(slugDir, treeCopyReapLeaf)
			if err != nil {
				continue
			}
			if os.Rename(p, filepath.Join(dir, "x")) != nil {
				_ = os.Remove(dir)
				continue
			}
			p = dir
		default:
			continue
		}
		aside = append(aside, p)
	}
	return aside
}

// reapableTmpCopy is whether the `.tmp-` directory dir is a crash leftover: it has no stamp, and no
// launch holds its lease. A stamp means a copy that was whole and verified, which a launch may still
// be mounting after it exits; a stamp that cannot be read is kept too.
func reapableTmpCopy(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, treeCopyStampLeaf)); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	l, err := os.OpenFile(filepath.Join(dir, treeCopyLeaseLeaf), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	defer l.Close()
	return syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// removeTreeCopy removes a copy, giving its directories their owner write bit first should a
// copy have kept a directory without it.
func removeTreeCopy(p string) error {
	if err := os.RemoveAll(p); err == nil {
		return nil
	}
	_ = filepath.WalkDir(p, func(q string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if fi, err := d.Info(); err == nil {
				_ = os.Chmod(q, fi.Mode().Perm()|0o700)
			}
		}
		return nil
	})
	return os.RemoveAll(p)
}
