package cli

// packworktrees.go is the worktree-root provider `yolo stores` runs for SectionPackWorktrees
// (docs/design/pack-worktree-visibility-and-pruning.md PW-D2). It is wired here, not in
// internal/cli/stores, because only this layer may read the workspace's selected packs.

import (
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/stores"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packworktree"
)

// packWorktreeRoots returns the provider for yolo stores: the packs yolo ships, plus each local
// directory pack the workspace's selection names, read in place. selected is config's selection
// in production. It is injected so a test can supply one without a workspace config.
//
// Nothing here stages, fetches, or writes. A selection that cannot be read falls back to the
// shipped packs alone, so yolo stores never fails on it.
func packWorktreeRoots(selected func(workspace string) ([]config.PackEntry, error)) func(string) []packworktree.PackRoots {
	return func(workspace string) []packworktree.PackRoots {
		out := stores.EmbeddedPackWorktreeRoots()
		entries, err := selected(workspace)
		if err != nil {
			return out
		}
		for _, e := range entries {
			if e.Embedded() || !e.IsLocal() || e.LocalPath == "" {
				continue
			}
			root := e.LocalPath
			if e.Subdir != "" {
				root = filepath.Join(root, e.Subdir)
			}
			pack, _ := packload.LoadDirForUse(root, e.Name)
			if pack == nil || pack.Decl == nil {
				continue
			}
			if roots := pack.Decl.WorktreeRoots(); len(roots) > 0 {
				out = append(out, packworktree.PackRoots{Pack: e.Name, Roots: roots})
			}
		}
		return out
	}
}

// selectedPacksForWorkspace is config's effective pack selection for a workspace, without a
// warning sink: a warning here is not a stores row.
func selectedPacksForWorkspace(workspace string) ([]config.PackEntry, error) {
	entries, _, err := config.LoadEffectivePacks(workspace, nil)
	return entries, err
}
