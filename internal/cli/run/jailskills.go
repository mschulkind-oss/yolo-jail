package run

// jailskills.go is the run pipeline's half of OQ-NC11 (docs/plans/notch-convergence.md#7-decision-ledger,
// ruled 2026-09-28 by parity): it fills the jail's skills sources with what the host's layer
// writer needs to deliver them as the host does, and runs the host's collision refusal as a
// launch pre-flight.

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/pluginpack"
)

// jailSkillSources converts one pack's resolved skills sources into the jail's records, each
// carrying the pack's tier, description and source mapping from hostskills.PackLayer — the one
// constructor the host composition reads a pack through — and the wrapped plugins inside it.
//
// ONE CONVERSION FOR BOTH READERS: the launch's own staging (packSkillSourceDirs) and an attach
// adopting the running jail's packs (adoptPackRecords). Two copies of this conversion would be
// two answers to what a pack's skills are called, which is the divergence the ruling removes.
//
// A PLUGIN INSIDE NO SOURCE GETS A RECORD OF ITS OWN, with no Dir. That is the wrap-in-place
// shape, the pack root itself (pluginpack.DiscoverIn), and it is how a Claude Code mod is laid
// out: a manifest and hooks/, with no skills/ folder at all. It used to ride the pack's sources
// instead, so a pack with none delivered its plugin to no jail while `yolo host apply` wrote it
// whole (docs/research/claude-code-mods-management.md, G10), the notch asymmetry the parity ruling
// removed (docs/plans/notch-convergence.md#7-decision-ledger). Its audience is the pack's skills audience
// (packload.Pack.SkillsAudience), and jailcontent.SkillPlan folds the record into the pack's one
// layer, so a pack that does have sources composes exactly as before.
func jailSkillSources(p *packload.Pack, sources []packload.SkillsSource) []jailcontent.PackSkillSource {
	layer := hostskills.PackLayer(p)
	record := func(dir string, agents []string, plugins []*pluginpack.Plugin) jailcontent.PackSkillSource {
		return jailcontent.PackSkillSource{Dir: dir, Agents: agents, Pack: p.Name, Tier: layer.Tier,
			InferredTier: layer.InferredTier, Namespace: layer.Namespace, BareStep: layer.BareStep, NamespaceStep: layer.NamespaceStep, Shipped: layer.Shipped, Local: layer.Local,
			Description: layer.Description, Plugins: plugins, SignInFormats: layer.SignInFormats, SourceOf: layer.SourceOf}
	}
	out := make([]jailcontent.PackSkillSource, 0, len(sources)+1)
	var rooted []*pluginpack.Plugin
	for _, pl := range layer.Plugins {
		inSource := false
		for _, src := range sources {
			inSource = inSource || pluginpack.Contains(src.Dir, pl.Dir)
		}
		if !inSource {
			rooted = append(rooted, pl)
		}
	}
	// First, so the pack's layer lists its plugins in the host's order (PackLayer's: the root,
	// then each source's).
	if len(rooted) > 0 {
		out = append(out, record("", p.SkillsAudience(), rooted))
	}
	var governedSkills []packload.GovernedSource
	governedLoaded := false
	effectiveAgentsForDir := func(src packload.SkillsSource) []string {
		if len(src.Agents) > 0 || p == nil {
			return src.Agents
		}
		if !governedLoaded {
			governedSkills, _ = p.GovernedSources(packdecl.KindSkills)
			governedLoaded = true
		}
		var agents []string
		seen := map[string]bool{}
		for _, g := range governedSkills {
			if g.Abs != src.Dir {
				continue
			}
			eff := effectiveContributionAgents(g.By)
			if len(eff) == 0 {
				return nil
			}
			for _, a := range eff {
				if !seen[a] {
					seen[a] = true
					agents = append(agents, a)
				}
			}
		}
		return agents
	}
	for _, src := range sources {
		// A plugin inside a source belongs to it, so an addressed source's plugin reaches only
		// that source's audience — the same rule its skills follow.
		var plugins []*pluginpack.Plugin
		for _, pl := range layer.Plugins {
			if pluginpack.Contains(src.Dir, pl.Dir) {
				plugins = append(plugins, pl)
			}
		}
		out = append(out, record(src.Dir, effectiveAgentsForDir(src), plugins))
	}
	for _, row := range p.SourcedSkillRows() {
		copy := row
		src := record("", row.By.Agents, nil)
		src.Registration = &copy
		out = append(out, src)
	}
	return out
}

// routeSkillSources stamps each skills record with the destinations ResolveDestinations resolved
// for it (packload.SkillRoutes), the one fan-out rule the host composition also applies (OQ-S4).
// It is per RECORD, not per pack: a directory source reaches the destinations its own contribution
// reached, and a registration reaches the ones its row reached, so two contributions of one pack
// that name different destinations stay different at the jail as they are at the host.
//
// A pack's wrapped plugins are split into a record of their own that reaches every destination
// the pack's directory sources reach. That is the host's rule: a plugin rides every non-sourced
// skills layer its pack has (hostskills.ComposeHostSkillsFor). The launch and an attach both call
// it on the records they built from the selected set, so the staging and the collision pre-flight
// read the same routes. A record whose pack is not in the set keeps Routed false and the
// audience-only fan-out; no selected pack produces one.
func routeSkillSources(sources []jailcontent.PackSkillSource, packs []*packload.Pack) []jailcontent.PackSkillSource {
	routes := packload.SkillRoutes(packs)
	out := make([]jailcontent.PackSkillSource, 0, len(sources))
	for _, src := range sources {
		r, ok := routes[src.Pack]
		if !ok {
			out = append(out, src)
			continue
		}
		src.Routed = true
		switch {
		case src.Registration != nil:
			src.Into = append([]string(nil), r.Rows[src.Registration.Row]...)
		case src.Dir == "":
			// A root-plugin record carries plugins and no directory: it rides the pack's layers.
			src.Into = append([]string(nil), r.Dests...)
		default:
			src.Into = append([]string(nil), r.Dirs[src.Dir]...)
		}
		if src.Dir != "" && len(src.Plugins) > 0 {
			plugins := src
			plugins.Dir = ""
			plugins.Into = append([]string(nil), r.Dests...)
			src.Plugins = nil
			out = append(out, src, plugins)
			continue
		}
		out = append(out, src)
	}
	return out
}

// checkSkillCollisions is the launch pre-flight for a skill NAME two packs ship to one
// destination (S1, and OQ-NC11 for the jail): the host's refusal, over the jail's own plan — its
// destinations, its fan-out, every tier — so the message and its remedies are the host's.
//
// It runs where the pack set becomes complete, beside the agent-name pre-flight, which is before
// any container exists and on an attach too. It is not an A12 boot failure inside a running jail:
// the user re-runs a command, as at the host, rather than losing a session.
func checkSkillCollisions(sources []jailcontent.PackSkillSource, packs []*packload.Pack) error {
	if err := jailcontent.SkillCollisionError(sources, packSkillTargets(packs)); err != nil {
		return fmt.Errorf("packs: %w", err)
	}
	return nil
}
