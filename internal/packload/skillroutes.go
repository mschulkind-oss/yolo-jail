package packload

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// skillroutes.go is the one answer to "where does each pack's skills content land?" that both
// notches read. It is ResolveDestinations (mergedest.go) viewed per contribution for the skills
// kind: the host composes each skills contribution only into the destinations this resolution
// gives it (hostskills.ComposeHostSkillsFor), and the jail stages each source only into the
// destinations the same resolution gives its contribution (run.routeSkillSources). A notch that
// asked the question another way would be the second rule the parity ruling forbids
// (docs/plans/BACKLOG.md, OQ-S4).
//
// THE UNIT IS THE CONTRIBUTION, not the pack. Two contributions of one pack can name two
// different destinations, and folding them into one list per pack loses which source goes where:
// `a` into alpha and `b` into beta would then reach both. So every route below keeps the pairing
// of a source (a directory, or a sourced-skill row) with the destinations it reached.

// SkillDelivery is one resolved skills delivery of a pack: one contribution, one destination.
type SkillDelivery struct {
	// Source is the contribution's source as the pack declares it: its cleaned `from` (the
	// conventional skills/ tree when omitted), or the sourced skill's `source` for a registration.
	Source string
	// Sourced is true for a registration row (a sourced skill), false for a directory source.
	Sourced bool
	// Dest is the destination path: the `into` of the destination the skills land in.
	Dest string
	// Declared is true when the contribution named Dest with its own `into`. False means it
	// omitted `into`, and ResolveDestinations borrowed Dest, because the destination's `agent`
	// matched the contribution's `agents` audience or the contribution named no audience.
	Declared bool
}

// SkillRoute is one pack's resolved skills delivery across the selected set.
type SkillRoute struct {
	// Deliveries is one entry per (contribution, destination) the resolution made for this pack,
	// in resolution order. It is what `yolo pack footprint` reports and what the host writes.
	Deliveries []SkillDelivery
	// Dests is the union of the destinations of this pack's directory-source deliveries, each once.
	// It is where the pack's wrapped plugins ride: the host writes a pack's plugins into every
	// destination one of its non-sourced skills contributions reaches, so the jail does the same.
	// EMPTY means no selected destination admits any of this pack's directory sources.
	Dests []string
	// Dirs maps each absolute source directory to the destinations it reaches: the union over
	// every contribution that names that directory. A directory a contribution names with no
	// destination is absent, which is the inert case.
	Dirs map[string][]string
	// Rows maps each sourced-skill row (SourcedSkill.Row) to the destinations it reaches.
	Rows map[int][]string
}

// SkillRoutes resolves `set` through ResolveDestinations and returns each pack's skills route,
// keyed by pack name. The packs the host composes and the jail stages are the same resolution;
// this only reads the skills contributions off it.
func SkillRoutes(set []*Pack) map[string]SkillRoute {
	_, outcomes := ResolveDestinations(set)
	out := make(map[string]SkillRoute, len(outcomes))
	for _, d := range outcomes {
		if d.Pack == nil || d.Pack.Decl == nil {
			continue
		}
		out[d.Pack.Name] = routeOf(d.Pack)
	}
	return out
}

// routeOf reads one RESOLVED pack's skills contributions into its route. Whether a delivery was
// declared is read off the pack's own declaration (declaration), which ResolveDestinations never
// rewrites; a destination it synthesized is by construction absent from that declaration.
func routeOf(p *Pack) SkillRoute {
	declared := explicitSkillDestinations(p)
	r := SkillRoute{Dirs: map[string][]string{}, Rows: map[int][]string{}}
	for _, c := range p.Decl.Contributions() {
		if c.Kind != packdecl.KindSkills || c.Agent != "" || c.Into == "" {
			continue
		}
		key := skillDeliveryKey(c)
		src := c.SourceKey()
		if c.IsSourcedSkill() {
			src = c.Source
			for _, row := range p.SourcedSkillsFor(c) {
				r.Rows[row.Row] = appendOnce(r.Rows[row.Row], c.Into)
			}
		} else {
			if dir, _ := p.SkillsSourceDir(c); dir != "" {
				r.Dirs[dir] = appendOnce(r.Dirs[dir], c.Into)
			}
			r.Dests = appendOnce(r.Dests, c.Into)
		}
		r.Deliveries = append(r.Deliveries, SkillDelivery{
			Source:   src,
			Sourced:  c.IsSourcedSkill(),
			Dest:     c.Into,
			Declared: declared[key][c.Into],
		})
	}
	return r
}

// explicitSkillDestinations is the set of (contribution, destination) pairs the pack DECLARED
// with its own `into`, read from its original declaration so a synthesized borrower never counts.
func explicitSkillDestinations(p *Pack) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, c := range p.declaration() {
		if c.Kind != packdecl.KindSkills || c.Agent != "" || c.Into == "" {
			continue
		}
		key := skillDeliveryKey(c)
		if out[key] == nil {
			out[key] = map[string]bool{}
		}
		out[key][c.Into] = true
	}
	return out
}

// skillDeliveryKey identifies a skills contribution by what it reads: a sourced skill by its
// source, as, and license, and a directory source by its cleaned source key.
func skillDeliveryKey(c packdecl.Contribution) string {
	if c.IsSourcedSkill() {
		return "sourced\x00" + c.Source + "\x00" + c.As + "\x00" + c.License
	}
	return "dir\x00" + c.SourceKey()
}

// appendOnce appends v to list unless it is already there, preserving resolution order.
func appendOnce(list []string, v string) []string {
	for _, have := range list {
		if have == v {
			return list
		}
	}
	return append(list, v)
}

// BorrowedSkillClaims is one `yolo pack footprint` claim per BORROWED delivery of the pack: a
// skills contribution that omitted `into`, whose content ResolveDestinations sent to a destination
// another pack declared. FootprintOf reads only the pack's own declaration and cannot see these;
// the footprint report adds them from the resolved set, so the printed delivery is the one the
// host and jail writers consume. A declared delivery is already in FootprintOf's own claims.
//
// Display only. Collisions does not read these: borrowed skills merge by design (CombineMerge),
// so no two of them are a conflict.
func BorrowedSkillClaims(pack string, r SkillRoute) []Claim {
	var out []Claim
	for _, d := range r.Deliveries {
		if d.Declared {
			continue
		}
		out = append(out, Claim{
			Kind:   packdecl.KindSkills,
			Target: d.Dest,
			Pack:   pack,
			Detail: fmt.Sprintf("borrowed from %s: no `into` on this skills contribution, so ResolveDestinations delivers it here; "+
				"the destination's `agent` matches the contribution's `agents` audience, or the contribution names none", d.Source),
		})
	}
	return out
}
