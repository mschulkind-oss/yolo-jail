package run

// unifyset.go is the launch's workspace-set half of the unified workspace home
// (docs/design/unified-workspace-home.md §11, unified-workspace-home-plan.md UHP-D32/UHP-D33): a
// member of a user-scope `workspace_sets` set composes its pack-declared `session_paths` to the
// set's store under yolo's data directory, so every member's sessions are one list. Joining is
// one way: sessions merged into the store cannot be told apart by workspace afterwards, so the
// launch SAYS so before it merges.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/unifiedhome"
)

// workspaceSetFor names the set the workspace is a member of; a test stands another in.
var workspaceSetFor = func(workspace string) (string, bool) {
	return config.WorkspaceSetFor(config.UserScopeConfigOrEmpty(), workspace)
}

// sessionPaths is, per workspace-scope state directory of the SELECTED packs, the declared session
// children (UHP-D33), relative to it and slash separated.
func sessionPaths(packs []*packload.Pack) map[string][]string {
	out := map[string][]string{}
	for _, dir := range packload.WritableDirs(packs) {
		d := strings.Trim(filepath.ToSlash(dir), "/")
		for _, p := range packs {
			if p == nil || p.Decl == nil {
				continue
			}
			for _, s := range p.Decl.SessionPaths() {
				if strings.Trim(filepath.ToSlash(s.Dir), "/") == d {
					out[dir] = append(out[dir], s.Paths...)
				}
			}
		}
		sort.Strings(out[dir])
	}
	return out
}

// setDisclosureLine is said before the first merge into a set's store (UH-D12).
func setDisclosureLine(set, store string) string {
	return fmt.Sprintf("This workspace is in the %q workspace set. Its sessions are about to merge into %s, which every "+
		"workspace in the set shares. Joining is one way: once merged, a session cannot be told apart by workspace, "+
		"and it stays in the set if this workspace leaves.", set, store)
}

// setJoin is one member's composition to the set store.
type setJoin struct {
	Set, Workspace string
	Store          string // the store's absolute host path
	Unified, Own   *os.Root
	Sessions       map[string][]string // state dir -> session paths
	SliceDir       func(dir string) string
	FromSliceRoot  string // the unified home from the slice root, for recognizing the links a launch laid
	Opts           unifiedhome.Options
	Say            func(format string, a ...any)
}

// joinWorkspaceSet moves the workspace's unified session children and the member's own into the set
// store and links the member's session paths to it. The disclosure line is said first, before any
// move, the first time this workspace joins. It reports how many files moved.
func joinWorkspaceSet(j setJoin) (moved int, err error) {
	if err := os.MkdirAll(j.Store, 0o700); err != nil {
		return 0, fmt.Errorf("the workspace set store %s could not be made: %w", j.Store, err)
	}
	if fi, err := os.Lstat(j.Store); err != nil || fi.Mode()&fs.ModeSymlink != 0 {
		return 0, fmt.Errorf("the workspace set store %s is a symbolic link, which yolo never writes beneath", j.Store)
	}
	store, err := os.OpenRoot(j.Store)
	if err != nil {
		return 0, err
	}
	defer store.Close()
	sum := sha256.Sum256([]byte(filepath.Clean(j.Workspace)))
	marker := path.Join(".joined", hex.EncodeToString(sum[:8]))
	if _, err := store.Lstat(marker); err != nil {
		j.Say("%s", setDisclosureLine(j.Set, j.Store))
	}
	var failures []error
	for dir, rels := range j.Sessions {
		// 1. The workspace's unified home joins as a source: moved, no link left in it, since the
		// container and the guest spell the store differently.
		rep, err := unifiedhome.Compose(j.Unified, dir, store, dir, unifiedhome.ComposeSpec{
			Label: j.Set, HomePath: j.Store, Only: rels, NoLink: true}, j.Opts)
		moved += rep.Moved
		failures = append(failures, err)
		// 2. A link an earlier launch laid to the unified home is yolo's own: replace it.
		sd := j.SliceDir(dir)
		for _, rel := range rels {
			j.dropLaidLink(path.Join(sd, rel), dir, rel, strings.Count(sd, "/")+strings.Count(rel, "/")+1)
		}
		// 3. The member's own session paths, then the links.
		rep, err = unifiedhome.Compose(j.Own, sd, store, dir, unifiedhome.ComposeSpec{
			Label: j.Set, HomePath: j.Store, Only: rels}, j.Opts)
		moved += rep.Moved
		failures = append(failures, err)
		if rep.Declined {
			j.Say("%s", rep.DeclinedLine)
			break
		}
	}
	if err := errors.Join(failures...); err != nil {
		return moved, err
	}
	if err := store.MkdirAll(".joined", 0o700); err == nil {
		if f, err := store.OpenFile(marker, os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			f.Close()
		}
	}
	return moved, nil
}

// dropLaidLink removes the link at rel in the slice when it is exactly what a launch lays to the
// unified home, and leaves anything else (the user's own link, a real directory) alone.
func (j setJoin) dropLaidLink(rel, dir, sessionRel string, depth int) {
	got, err := j.Own.Readlink(rel)
	if err != nil {
		return
	}
	for _, f := range []unifiedhome.LinkForm{{HomePath: jailUnifiedHome}, {FromSliceRoot: j.FromSliceRoot}} {
		if (f.HomePath != "" || f.FromSliceRoot != "") && got == f.Target(depth, path.Join(dir, sessionRel)) {
			_ = j.Own.Remove(rel)
			return
		}
	}
}
