package stores

// packworktrees.go is SectionPackWorktrees: the git worktrees that packs declare their tools
// create inside a workspace (docs/design/pack-worktree-visibility-and-pruning.md PW-D3). They are
// NOT yolo's bytes. Each non-empty root gets one advisory row, verdict "not yolo's", that yolo
// never reclaims and that is kept out of "What nothing reclaims".

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/durable"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packworktree"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// SectionPackWorktrees names the advisory rows of pack-declared workspace worktree roots.
const SectionPackWorktrees = "pack-declared workspace worktrees (advisory)"

// EmbeddedPackWorktreeRoots is every pack yolo ships and its worktree-root declarations. It reads
// the embedded packs only: no workspace config, no staging, no network. The caller adds any local
// pack a workspace selects.
func EmbeddedPackWorktreeRoots() []packworktree.PackRoots {
	var out []packworktree.PackRoots
	for _, p := range packload.Embedded() {
		if p == nil || p.Decl == nil {
			continue
		}
		if roots := p.Decl.WorktreeRoots(); len(roots) > 0 {
			out = append(out, packworktree.PackRoots{Pack: p.Name, Roots: roots})
		}
	}
	return out
}

// packWorktreeStores scans every known workspace for the roots its packs declare and emits one
// row per root that holds something: a matched child, a refused symlink, or a root that could not
// be read. Absent and empty roots produce no row.
func packWorktreeStores(o Options) []Store {
	var out []Store
	for _, ws := range knownWorkspaces(o) {
		roots := packworktree.CollectRoots(o.PackWorktreeRoots(ws))
		if len(roots) == 0 {
			continue
		}
		for _, sc := range packworktree.ScanWorkspace(ws, roots, o.Budget, o.Now) {
			if sc.Absent || !nonEmpty(sc) {
				continue
			}
			out = append(out, packWorktreeStore(ws, sc, o))
		}
	}
	return out
}

// nonEmpty reports whether a scan has anything to say: a matched child, a refused link, or a root
// that could not be read.
func nonEmpty(sc packworktree.Scan) bool {
	return len(sc.Children) > 0 || sc.Refused > 0 || sc.Refusal != "" || sc.Err != ""
}

// packWorktreeStore folds one root's scan into a row.
func packWorktreeStore(ws string, sc packworktree.Scan, o Options) Store {
	r := sc.Root
	packs := strings.Join(r.Packs, ", ")
	s := Store{
		Key:        "pack-worktrees." + shortHash(ws) + "." + shortHash(r.Path+"\x00"+r.Pattern),
		Section:    SectionPackWorktrees,
		Name:       richtext.Escape(durable.Printable(filepath.Base(ws) + "/" + r.Path)),
		Path:       richtext.Escape(filepath.Join(ws, r.Path)),
		Verdict:    VerdictNotOurs,
		Count:      len(sc.Children),
		CountLabel: "worktrees",
		Reclaimer: Reclaimer{Detail: "advisory (non-yolo, declared by pack " + packs +
			"); inspect and remove in-jail with `git worktree remove`"},
	}
	switch {
	case sc.Refusal != "" || sc.Err != "":
		s.Sizing = SizingUnknown
		s.Reason = richtext.Escape(durable.Printable(sc.Refusal + sc.Err))
	case sc.Measured == 0:
		// Something matched, or was refused, but nothing could be sized: never a measured zero.
		s.Sizing = SizingUnknown
		s.Reason = unmeasuredReason(sc)
	case sc.Partial:
		s.Sizing, s.Bytes = SizingPartial, sc.Bytes
		s.Reason = fmt.Sprintf("walk budget %s exhausted or a subtree was unreadable", o.Budget)
	default:
		s.Sizing, s.Bytes = SizingMeasured, sc.Bytes
	}
	s.Note = packWorktreeNote(ws, sc, packs, o.Now())
	return s
}

// unmeasuredReason says why a root's matched entries could not be sized.
func unmeasuredReason(sc packworktree.Scan) string {
	if sc.Refused > 0 {
		return "matched entries are symlinks, refused and not followed; nothing could be measured"
	}
	return "matched entries could not be opened; nothing could be measured"
}

// packWorktreeNote is the row's sentence: where it is, who declared it, how old the oldest one is,
// and what yolo will not do about it. Every name the workspace chose is escaped before it is shown.
func packWorktreeNote(ws string, sc packworktree.Scan, packs string, now time.Time) string {
	var parts []string
	parts = append(parts, "workspace "+richtext.Escape(durable.Printable(ws)))
	parts = append(parts, "declared by pack(s) "+richtext.Escape(packs)+" as "+richtext.Escape(sc.Root.Pattern))
	if sc.NotGit {
		parts = append(parts, "not a git repository; registrations not verified")
	}
	if len(sc.Children) > 0 {
		oldest := sc.Children[0]
		idle := durable.HumanIdle(now.Sub(oldest.LastActive))
		origin := "(dir mtime)"
		if oldest.Registered {
			origin = "git admin entry"
		}
		parts = append(parts, fmt.Sprintf("oldest idle %s (%s, %s)", idle,
			richtext.Escape(durable.Printable(oldest.Name)), origin))
		if unreg := unregisteredCount(sc.Children); unreg > 0 {
			parts = append(parts, fmt.Sprintf("%d unregistered", unreg))
		}
	}
	if sc.Refused > 0 {
		parts = append(parts, fmt.Sprintf("%d symlink(s) refused and not followed", sc.Refused))
	}
	return strings.Join(parts, "; ") + ". Not yolo's bytes: yolo never reclaims them. " +
		"Inspect with `git worktree list` in that workspace and remove one with `git worktree remove`."
}

func unregisteredCount(children []packworktree.Child) int {
	n := 0
	for _, c := range children {
		if !c.Registered {
			n++
		}
	}
	return n
}
