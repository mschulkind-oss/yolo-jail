// Package packworktree finds the git worktrees that packs declare their tools create inside a
// workspace (docs/design/pack-worktree-visibility-and-pruning.md PW-D2), and measures them
// read-only for `yolo stores`. It never runs git: the registrations are read from the admin
// files under `.git/worktrees`, and every path is opened through an os.Root that refuses links.
package packworktree

import (
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// PackRoots is one pack's worktree-root declarations, named by the pack that made them.
type PackRoots struct {
	Pack  string
	Roots []packdecl.WorktreeRoot
}

// ResolvedRoot is one (path, pattern) pair after every pack's declaration of it is merged.
// Packs names every pack that declared it, sorted; Label is the first non-empty label in pack
// name order, or "<first pack> worktrees" when no declaration gave one.
type ResolvedRoot struct {
	Path    string
	Pattern string
	Label   string
	Packs   []string
}

// CollectRoots merges every pack's declarations into one list, deduplicated by (path, pattern)
// and sorted by path, then pattern. It does no I/O: the same input always gives the same output,
// whatever order the packs arrive in.
func CollectRoots(packs []PackRoots) []ResolvedRoot {
	ordered := append([]PackRoots(nil), packs...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Pack < ordered[j].Pack })

	type key struct{ path, pattern string }
	byKey := map[key]*ResolvedRoot{}
	for _, p := range ordered {
		for _, r := range p.Roots {
			k := key{r.Path, r.Pattern}
			got, ok := byKey[k]
			if !ok {
				got = &ResolvedRoot{Path: r.Path, Pattern: r.Pattern}
				byKey[k] = got
			}
			if got.Label == "" {
				got.Label = r.Label
			}
			got.Packs = append(got.Packs, p.Pack)
		}
	}
	out := make([]ResolvedRoot, 0, len(byKey))
	for _, got := range byKey {
		sort.Strings(got.Packs)
		got.Packs = dedupeSorted(got.Packs)
		if got.Label == "" {
			got.Label = got.Packs[0] + " worktrees"
		}
		out = append(out, *got)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Pattern < out[j].Pattern
	})
	return out
}

// dedupeSorted drops adjacent repeats from a sorted slice, so a pack that lists the same pair
// twice is named once.
func dedupeSorted(s []string) []string {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}
