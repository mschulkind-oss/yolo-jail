package packload

// foreignparent.go answers FS-D8 (docs/design/pack-files-for-agent-state.md §6): a
// FOREIGN-PARENT DELIVERY (a term coined there) is a path-addressed `files` destination inside a
// folder some pack yolo knows of declares as `[[state]]`, in a set that does not select that pack.
// The content pack means "give this to the agent that reads here", and yolo has a spelling for
// that: `files` addressed to the agent's slot (`to = "<agent>/<slot>"`), which lands only while the
// agent's pack is selected.
//
// It is ADVICE, never a refusal, and it reserves nothing (OQ-BH14, docs/reference/jail-home.md):
// the delivery works on every backend and is the intent at `yolo host apply`, so every reader —
// `yolo pack lint` (a note), `yolo check`, the launch pre-flight and `yolo host apply` (a warning)
// — prints it and goes on. It is silent for a nested delivery under a SELECTED pack's state, which
// is legal everywhere, and for a folder no known pack claims, which is the pack's own business.
//
// The vocabulary of packs that could own a folder is the set yolo ships: a pack named in the
// user's `packs` is selected (a per-workspace `off` is not built), and a pack yolo has never seen
// cannot be asked (FS-D6's premise), so a delivery into its folder says nothing.

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// ForeignParent is one path-addressed `files` destination of a selected pack that lies inside a
// folder an unselected known pack keeps its state in.
type ForeignParent struct {
	Pack     string // the delivering pack
	Into     string // the destination as written, home-relative
	StateDir string // the owning pack's `[[state]] at`
	Owner    string // the pack that keeps its state there
	// Target is the owner's tree slot whose folder holds the destination, as `<agent>/<slot>`,
	// or "" when the owner exposes none there: the advice then names the pack and fabricates no
	// address.
	Target string
}

// Line is the finding, in the words `yolo check`, the launch and `yolo host apply` share.
func (f ForeignParent) Line() string {
	return fmt.Sprintf("pack %s: files into ~/%s lands inside ~/%s, where the %s pack keeps its state, and %s is not selected",
		f.Pack, f.Into, f.StateDir, f.Owner, f.Owner)
}

// NextStep is the remedy: the agent-addressed spelling when the owner exposes a tree slot there,
// else selecting the owner or delivering outside its folder.
func (f ForeignParent) NextStep() string {
	if f.Target != "" {
		return fmt.Sprintf("Address the agent's slot instead; the files then land in %s's own folder when %s is selected, "+
			"and nowhere when it is not. In that [[files]] entry of the pack's manifest, replace the into line with "+
			"to = %q, then run yolo check", f.Owner, f.Owner, f.Target)
	}
	return fmt.Sprintf("The %s pack keeps its state in ~/%s: select it where this pack runs (yolo pack add %s), "+
		"or have pack %s deliver outside that folder", f.Owner, f.StateDir, f.Owner, f.Pack)
}

// LintNote is `yolo pack lint`'s note: lint reads one pack and no config, so it says what the
// destination lands in and the spelling to use, without claiming what is selected.
func (f ForeignParent) LintNote() string {
	if f.Target != "" {
		return fmt.Sprintf("files into %s lands inside %s, where the %s pack keeps its state. Address its agent slot instead, "+
			"so the files land in %s's folder when %s is selected and nowhere when it is not: in that [[files]] entry, "+
			"replace the into line with to = %q", f.Into, f.StateDir, f.Owner, f.Owner, f.Owner, f.Target)
	}
	return fmt.Sprintf("files into %s lands inside %s, where the %s pack keeps its state; in a launch that does not "+
		"select %s, the folder exists only for this pack", f.Into, f.StateDir, f.Owner, f.Owner)
}

// ForeignParentDeliveries returns every path-addressed `files` destination of `selected` inside a
// `[[state]]` folder that a pack in `known` (packload.Embedded() at every caller) declares and no
// selected pack declares, one per (pack, destination, owner), in a deterministic order. A known
// pack of a selected pack's name is the selected one, and never an owner.
func ForeignParentDeliveries(selected, known []*Pack) []ForeignParent {
	selectedNames := map[string]bool{}
	selectedState := map[string]bool{}
	for _, p := range selected {
		if p == nil || p.Decl == nil {
			continue
		}
		selectedNames[p.Name] = true
		for _, at := range stateDirs(p) {
			selectedState[at] = true
		}
	}
	type owner struct {
		pack  *Pack
		state string
	}
	var owners []owner
	for _, k := range known {
		if k == nil || k.Decl == nil || selectedNames[k.Name] {
			continue
		}
		for _, at := range stateDirs(k) {
			if !selectedState[at] {
				owners = append(owners, owner{k, at})
			}
		}
	}
	if len(owners) == 0 {
		return nil
	}
	var out []ForeignParent
	seen := map[ForeignParent]bool{}
	for _, p := range selected {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packdecl.KindFiles || c.Into == "" || c.Agent != "" || len(c.Agents) > 0 || len(c.To) > 0 {
				continue // a slot, or addressed content: not a path-addressed destination
			}
			if c.WhenPack != "" && !selectedNames[c.WhenPack] {
				continue // gated on a pack this set does not select: it delivers nothing here
			}
			into := cleanHomeRel(c.Into)
			for _, o := range owners {
				if !under(into, o.state) || coveredBySelectedState(into, selectedState) {
					continue
				}
				f := ForeignParent{Pack: p.Name, Into: into, StateDir: o.state, Owner: o.pack.Name,
					Target: treeSlotHolding(o.pack, into)}
				if !seen[f] {
					seen[f] = true
					out = append(out, f)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pack != out[j].Pack {
			return out[i].Pack < out[j].Pack
		}
		if out[i].Into != out[j].Into {
			return out[i].Into < out[j].Into
		}
		return out[i].Owner < out[j].Owner
	})
	return out
}

// stateDirs is every `[[state]] at` p declares, cleaned, at any scope.
func stateDirs(p *Pack) []string {
	var out []string
	for _, c := range p.Decl.Contributions() {
		if c.Kind == packdecl.KindState && c.At != "" {
			if at := cleanHomeRel(c.At); at != "" && at != "." {
				out = append(out, at)
			}
		}
	}
	return out
}

// coveredBySelectedState reports whether a selected pack's state folder holds into: the nested
// case, which is legal on every backend and silences the finding.
func coveredBySelectedState(into string, selectedState map[string]bool) bool {
	for at := range selectedState {
		if under(into, at) {
			return true
		}
	}
	return false
}

// treeSlotHolding names owner's tree slot whose folder is into or holds it, as `<agent>/<slot>`.
func treeSlotHolding(owner *Pack, into string) string {
	for _, s := range owner.Decl.Slots() {
		if s.Agent == "" || s.Accepts != packdecl.AcceptsTree || s.Into == "" {
			continue
		}
		if under(into, cleanHomeRel(s.Into)) {
			return s.Agent + "/" + s.Name
		}
	}
	return ""
}

// cleanHomeRel is a home-relative path in one spelling: no leading "~/" or "/", cleaned.
func cleanHomeRel(p string) string {
	p = strings.TrimPrefix(p, "~/")
	p = strings.TrimLeft(p, "/")
	return path.Clean(p)
}

// under reports whether p is dir or lies beneath it.
func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}
