package prune

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/durable"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// WorkspaceStateReapResult summarizes one opt-in per-workspace state retention pass
// (for .yolo/durable, .yolo/setups, or .yolo/unified-home).
type WorkspaceStateReapResult struct {
	Bytes           int64
	Files           int
	DirsRemoved     int
	SkippedSymlinks int
	Errors          []string
}

// PruneWorkspaceDurable removes regular files (and empty directories left behind) in
// <ws>/.yolo/durable older than olderThanDays. STRICTLY OPT-IN: when olderThanDays <= 0
// it returns immediately without touching anything. Never follows symlinks.
func PruneWorkspaceDurable(workspaces []string, olderThanDays int, apply bool, now time.Time) WorkspaceStateReapResult {
	var res WorkspaceStateReapResult
	if olderThanDays <= 0 {
		return res
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-time.Duration(olderThanDays) * 24 * time.Hour)
	for _, ws := range workspaces {
		root, err := durable.Open(ws)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %s", durable.HostPath(ws), durable.Printable(durable.Reason(err, ws))))
			continue
		}
		sweepStateRoot(root, "", cutoff, apply, nil, &res)
		root.Close()
	}
	return res
}

// PruneWorkspaceSetups removes regular files (and empty directories left behind) in
// <ws>/.yolo/setups older than olderThanDays, preserving fresh-home-*, fresh-prism-*, and prism
// directories. STRICTLY OPT-IN: when olderThanDays <= 0 it returns immediately. Never follows symlinks.
func PruneWorkspaceSetups(workspaces []string, olderThanDays int, apply bool, now time.Time) WorkspaceStateReapResult {
	var res WorkspaceStateReapResult
	if olderThanDays <= 0 {
		return res
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-time.Duration(olderThanDays) * 24 * time.Hour)
	skip := func(rel string) bool {
		base := filepath.Base(rel)
		return base == "prism" ||
			strings.HasPrefix(base, paths.FreshHomePrefix) ||
			strings.HasPrefix(base, paths.FreshPrismPrefix)
	}
	for _, ws := range workspaces {
		root, err := paths.OpenWorkspaceStateRel(ws, "setups")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %s", paths.SetupsDir(ws), durable.Printable(durable.Reason(err, ws))))
			continue
		}
		sweepStateRoot(root, "", cutoff, apply, skip, &res)
		root.Close()
	}
	return res
}

// PruneWorkspaceUnifiedHome removes regular files (and empty directories left behind) in
// <ws>/.yolo/unified-home older than olderThanDays, preserving .claude/projects transcripts
// (durable user data). STRICTLY OPT-IN: when olderThanDays <= 0 it returns immediately. Never follows symlinks.
func PruneWorkspaceUnifiedHome(workspaces []string, olderThanDays int, apply bool, now time.Time) WorkspaceStateReapResult {
	var res WorkspaceStateReapResult
	if olderThanDays <= 0 {
		return res
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-time.Duration(olderThanDays) * 24 * time.Hour)
	skip := func(rel string) bool {
		slash := filepath.ToSlash(rel)
		return slash == ".claude/projects" || strings.HasPrefix(slash, ".claude/projects/")
	}
	for _, ws := range workspaces {
		root, err := paths.OpenUnifiedHomeRoot(ws)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %s", paths.UnifiedHome(ws), durable.Printable(durable.Reason(err, ws))))
			continue
		}
		sweepStateRoot(root, "", cutoff, apply, skip, &res)
		root.Close()
	}
	return res
}

// sweepStateRoot walks an already-opened *os.Root without following symlinks, removing regular
// files whose mtime is before cutoff (and empty directories left behind) when apply is true.
// Returns true if the directory is empty after the sweep (for apply mode).
func sweepStateRoot(r *os.Root, relPrefix string, cutoff time.Time, apply bool, skip func(rel string) bool, res *WorkspaceStateReapResult) bool {
	f, err := r.Open(".")
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return false
	}
	defer f.Close()

	allEmpty := true
	const batch = 256
	for {
		entries, err := f.ReadDir(batch)
		for _, e := range entries {
			name := e.Name()
			rel := name
			if relPrefix != "" {
				rel = relPrefix + "/" + name
			}
			if skip != nil && skip(rel) {
				allEmpty = false
				continue
			}
			switch t := e.Type(); {
			case t&fs.ModeSymlink != 0:
				res.SkippedSymlinks++
				allEmpty = false
			case t.IsDir():
				sub, serr := paths.OpenStateSubdirRoot(r, name, name)
				if serr != nil {
					res.Errors = append(res.Errors, serr.Error())
					allEmpty = false
					continue
				}
				childEmpty := sweepStateRoot(sub, rel, cutoff, apply, skip, res)
				sub.Close()
				if apply && childEmpty {
					if rerr := r.Remove(name); rerr == nil {
						res.DirsRemoved++
					} else {
						allEmpty = false
					}
				} else {
					allEmpty = false
				}
			case t.IsRegular():
				info, lerr := r.Lstat(name)
				if lerr != nil || !info.Mode().IsRegular() {
					allEmpty = false
					continue
				}
				if info.ModTime().Before(cutoff) {
					if apply {
						if rerr := r.Remove(name); rerr != nil {
							res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", rel, rerr))
							allEmpty = false
							continue
						}
					}
					res.Bytes += info.Size()
					res.Files++
				} else {
					allEmpty = false
				}
			default:
				allEmpty = false
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				res.Errors = append(res.Errors, err.Error())
				allEmpty = false
			}
			return allEmpty
		}
	}
}
