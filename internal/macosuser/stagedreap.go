package macosuser

// stagedreap.go reclaims the staged per-jail trees under the state directory's home-overlay/ and
// ctx/ directories, which no launch removes when its workspace goes away (MSO-D1). It applies
// the same fail-closed contract as reapPackTrees: a question it cannot answer declines the
// whole sweep, and a tree a running session or a sandbox process may read is kept.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// stagedNewSuffix marks an in-progress or interrupted staging sibling of a tree.
const stagedNewSuffix = ".new"

// PruneStagedHomeOverlays is `yolo prune`'s sweep of <state dir>/home-overlay: every staged
// overlay whose jail has no running session and that no sandbox process may still read.
// apply false removes nothing.
func PruneStagedHomeOverlays(mode Mode, apply bool) PackTreeReap {
	return reapStagedDir(stateDir, homeOverlayLeaf, SessionRecordsDir(),
		func() ([]GuestProc, error) { return guestProcessesReal(mode) }, runReal, os.Geteuid(), apply)
}

// PruneStagedCtx is PruneStagedHomeOverlays for <state dir>/ctx.
func PruneStagedCtx(mode Mode, apply bool) PackTreeReap {
	return reapStagedDir(stateDir, ctxLeaf, SessionRecordsDir(),
		func() ([]GuestProc, error) { return guestProcessesReal(mode) }, runReal, os.Geteuid(), apply)
}

// reapStagedDir is the sweep of <sd>/<leaf> with every input injected. Entries are named by
// jail (cname), or <cname>.new for a staging sibling, which the jail's liveness gates too.
func reapStagedDir(sd, leaf, sessionDir string, procs func() ([]GuestProc, error), run func([]string) int, uid int, apply bool) PackTreeReap {
	r := PackTreeReap{Dir: filepath.Join(sd, leaf)}
	entries, err := os.ReadDir(r.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return r
	}
	r.Applicable = true
	if err != nil {
		r.Declined = "the directory could not be read (" + err.Error() + ")"
		return r
	}
	type staged struct {
		path, cname string
		info        fs.FileInfo
	}
	var cands []staged
	for _, e := range entries {
		path := filepath.Join(r.Dir, e.Name())
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != uid {
			r.Kept = append(r.Kept, PackTreeReapEntry{Path: path, Reason: "another account's"})
			continue
		}
		cands = append(cands, staged{path: path, cname: strings.TrimSuffix(e.Name(), stagedNewSuffix), info: info})
	}
	if len(cands) == 0 {
		return r
	}
	sessions, known := liveSessionCnames(sessionDir)
	if !known {
		r.Declined = "the sessions' liveness records in " + sessionDir + " could not all be read"
		return r
	}
	table, err := procs()
	if err != nil {
		r.Declined = "the sandbox's processes could not be listed (" + err.Error() + ")"
		return r
	}
	for _, c := range cands {
		e := PackTreeReapEntry{Path: c.path, Bytes: treeBytes(c.path)}
		if sessions[c.cname] {
			e.Reason = "its workspace has a running session"
			r.Kept = append(r.Kept, e)
			continue
		}
		if h := packTreeHolders(table, 0, nil, c.info.ModTime().Add(-packTreeAnchorSlack), c.path); len(h) > 0 {
			e.Reason, e.Detail = "a sandbox process may still read it", describeHolders(h)
			r.Kept = append(r.Kept, e)
			continue
		}
		if apply && !removeSealedTree(run, c.path) {
			e.Err = errors.New("unseal or remove failed")
		}
		r.Removed = append(r.Removed, e)
	}
	return r
}
