package check

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// sectionHostRetiredFiles warns on leftover host-home sibling files declared in any selected
// pack surface's `retireIfMatchesRender` (docs/reference/mcp-configuration.md MC-D1).
//
// In a jail, the entrypoint retires a copy that still matches yolo's render; at the host,
// `yolo host apply` never deletes files in the user's real home. This observe-only section
// checks each declared sibling path with os.Lstat (never following symlinks, per
// no-symlink-guessing-principle.md) and warns with the exact `rm` command when one is present.
// Silent in a jail, when no packs were resolved, or when no leftover file exists.
func (o *Options) sectionHostRetiredFiles(r *reporter) {
	if o.inJail() || !o.selectedPacksKnown {
		return
	}
	home := paths.Home()
	if home == "" {
		return
	}
	type leftover struct {
		surface string
		ownPath string
		sibling string
	}
	seen := map[string]bool{}
	var found []leftover
	for _, p := range o.selectedPacks {
		surfaces, _ := p.SurfacesFor(false)
		for _, s := range surfaces {
			if len(s.RetireIfMatchesRender) == 0 || !strings.HasPrefix(s.Path, "~/") {
				continue
			}
			own := filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(s.Path, "~/")))
			dir := filepath.Dir(own)
			for _, name := range s.RetireIfMatchesRender {
				sibling := filepath.Join(dir, name)
				if seen[sibling] {
					continue
				}
				seen[sibling] = true
				fi, err := os.Lstat(sibling)
				if err != nil || fi.IsDir() {
					continue
				}
				label := s.Name
				if s.Agent != "" {
					label = s.Agent + "/" + s.Name
				}
				found = append(found, leftover{
					surface: label,
					ownPath: s.Path,
					sibling: sibling,
				})
			}
		}
	}
	if len(found) == 0 {
		return
	}
	r.sectionHeader("Leftover files from older yolo versions")
	for _, f := range found {
		r.warn(
			fmt.Sprintf("%s is a leftover file for %s, and yolo now writes %s instead", f.sibling, f.surface, f.ownPath),
			fmt.Sprintf("`yolo host apply` does not delete files in your home; remove it if you no longer need it:\n  rm %s", shquote.Quote(f.sibling)),
		)
	}
	r.blank()
}
