package prune

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SessionStrayResult summarizes stale `.yolo-sessions/<id>` directories found in a workspace.
type SessionStrayResult struct {
	Found          []string
	Removed        []string
	Bytes          int64
	SkippedRunning bool
	Errors         []string
}

// ReapWorkspaceSessionStrays scans workspace for stale `.yolo-sessions/<id>` directories
// (kept because a program left unlinked/unrendered files inside them). When jailRunning is true,
// nothing is deleted even if apply is true.
func ReapWorkspaceSessionStrays(workspace string, jailRunning bool, apply bool) SessionStrayResult {
	var res SessionStrayResult
	if workspace == "" {
		return res
	}

	var searchRoots []string
	if setups, err := os.ReadDir(filepath.Join(workspace, ".yolo", "setups")); err == nil {
		for _, s := range setups {
			if s.IsDir() {
				searchRoots = append(searchRoots, filepath.Join(workspace, ".yolo", "setups", s.Name(), "home"))
			}
		}
	}
	for _, rel := range []string{
		filepath.Join(workspace, ".yolo", "home"),
		filepath.Join(workspace, ".yolo", "unified-home"),
	} {
		if info, err := os.Lstat(rel); err == nil && info.IsDir() {
			searchRoots = append(searchRoots, rel)
		}
	}

	seen := map[string]bool{}
	for _, root := range searchRoots {
		collectSessionStrays(root, 0, 4, seen, &res)
	}
	sort.Strings(res.Found)

	if len(res.Found) == 0 {
		return res
	}
	if jailRunning {
		res.SkippedRunning = true
		return res
	}
	if !apply {
		return res
	}
	for _, dir := range res.Found {
		if err := os.RemoveAll(dir); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("remove %s: %v", dir, err))
			continue
		}
		res.Removed = append(res.Removed, dir)
	}
	return res
}

func collectSessionStrays(dir string, depth, maxDepth int, seen map[string]bool, res *SessionStrayResult) {
	if depth > maxDepth {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		if entry.Name() == ".yolo-sessions" {
			children, err := os.ReadDir(full)
			if err != nil {
				continue
			}
			for _, child := range children {
				if child.Type()&os.ModeSymlink != 0 || !child.IsDir() {
					continue
				}
				sessionDir := filepath.Join(full, child.Name())
				if seen[sessionDir] {
					continue
				}
				seen[sessionDir] = true
				res.Found = append(res.Found, sessionDir)
				res.Bytes += dirBytes(sessionDir)
			}
			continue
		}
		if strings.HasPrefix(entry.Name(), "home.fresh-") {
			continue
		}
		collectSessionStrays(full, depth+1, maxDepth, seen, res)
	}
}

func dirBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func runningWorkspaceMap(rt string, run RunFunc, macosUser bool) (map[string]bool, bool) {
	out := map[string]bool{}
	if macosUser || rt == "" {
		return out, true
	}
	res := run([]string{rt, "ps", "--format", "{{.Names}}"}, psTimeout)
	if !res.Ran || res.RC != 0 {
		return out, false
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		name := strings.TrimSpace(line)
		if !strings.HasPrefix(name, "yolo-") {
			continue
		}
		if ws, ok := InspectWorkspaceMount(rt, name, run); ok {
			out[resolvePath(ws)] = true
		}
	}
	return out, true
}
