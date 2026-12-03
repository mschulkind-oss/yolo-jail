package run

// unmatchedaudience.go is the JAIL launch's half of risk R1
// (docs/reference/agent-briefings.md#ba-r1): an ADDRESSED contribution — content that names an
// audience with `agents` instead of a destination with `into` — whose audience matches no
// destination of its own kind in this jail. Such content is composed into nothing, and its
// author believes it was delivered.
//
// A REPORT, NEVER A REFUSAL, and that is the ruling rather than a softness. A contribution none
// of whose names is in this jail's vocabulary is not reported here: it was SKIPPED, and
// discloseAudienceSkips has already said so in its own words (FS-D6). So every contribution
// reported here names at least one agent a selected pack owns. The addressing pack's `agents`
// is therefore plausible, and what is missing is an `agent`
// on the OWNING pack's destination of that kind: refusing would punish the wrong author
// (agent-briefings.md, "Two severities"). `yolo host apply` prints the same fact as a `no effect`
// warning at exit status 0 (reportInferredDestinations in internal/cli); this is the line the
// jail launch used to lack.
//
// IT READS THE JAIL'S OWN DESTINATION ENUMERATIONS. For briefings and skills that is NOT
// packload.ResolveDestinations: the jail composes each of those out of the whole pack set,
// filtering by the destination's declared identity (jailbriefingaudience_test.go's header has
// why the two notches' mechanisms differ) — so an answer computed the host's way could say
// "delivered" about content the jail composes into nothing, or the reverse. Each kind is asked
// of the enumeration the jail actually delivers through:
//
//   - `briefing`: briefingDestinations — the SAME deduplicated list refreshJailBriefings composes
//     and assembleRunCmd mounts, so a second pack's identity at an already-claimed path is not a
//     destination here either, exactly as it is not one at composition.
//   - `skills`: packSkillTargets — the targets jailcontent.PrepareSkills stages into, pinned
//     against the stager itself (its per-target audience filter included) by
//     TestUnmatchedSkillsAudienceAgreesWithSkillStaging.
//   - `files`: packload.ResolveDestinations' own answer, its AddressedDelivery with no `Into`.
//     The jail's files half DOES resolve through it (packFilesTargets, since notch-convergence
//     item 21), so for this kind the host's resolver is the jail's enumeration, and asking it is
//     what keeps the report from being a second copy of its slot rule. Pinned against
//     packFilesTargets by TestUnmatchedFilesAudienceAgreesWithPackFilesTargets.
//
// The sources are packload.GovernedSources for the two kinds that have a convention, the ONE
// governance reader (pack-system.md#one-governance-reader), so a file this report names is a
// file the jail would have delivered had a destination matched.
import (
	"fmt"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// discloseAudienceSkips prints one line per `agents` name no selected pack provides
// (packload.AgentAudienceSkips; FS-D6, docs/design/pack-files-for-agent-state.md §4.2): what was
// skipped and why, and the `yolo pack add` that makes it apply when a pack yolo ships provides
// the agent. Called once per launch, from stagePacksInto, whatever the selection; a narrowed
// build jail (selectionNarrowed) gets no next step, because its narrowing dropped the agent.
func (o *Options) discloseAudienceSkips(packs []*packload.Pack, narrowed bool) {
	for _, s := range packload.AgentAudienceSkips(packs, packload.Embedded()) {
		line := "packs: skipped — " + s.Line()
		if next := s.NextStep(); next != "" && !narrowed {
			line += ". " + next
		}
		o.pr(o.Stderr).print("[yellow]" + richtext.Escape(line) + "[/yellow]")
	}
}

// reportUnmatchedAudiences prints one warning per addressed contribution in the selected set
// whose audience reaches no destination of its kind (unmatchedAudiences). Called once per
// launch, from stagePacks, after the skip disclosure (discloseAudienceSkips) and before anything is delivered.
func (o *Options) reportUnmatchedAudiences(packs []*packload.Pack) {
	for _, line := range unmatchedAudiences(packs) {
		o.pr(o.Stderr).print("[yellow]Warning: " + line + "[/yellow]")
	}
	for _, m := range packload.CheckSlotTargets(packs).MissingSlots {
		o.pr(o.Stderr).print("[yellow]Warning: " + richtext.Escape(m.Line()) + "[/yellow]")
	}
	o.warnForeignParents(packs)
}

// warnForeignParents prints one warning per path-addressed `files` destination inside a folder a
// known, unselected pack keeps its state in (packload.ForeignParentDeliveries; FS-D8,
// docs/design/pack-files-for-agent-state.md §6). Advice only: the launch delivers it and goes on.
func (o *Options) warnForeignParents(packs []*packload.Pack) {
	for _, f := range packload.ForeignParentDeliveries(packs, packload.Embedded()) {
		o.pr(o.Stderr).print("[yellow]Warning: " + richtext.Escape(f.Line()+". "+f.NextStep()) + "[/yellow]")
	}
}

// unmatchedAudiences returns one report line per addressed content contribution in `packs`
// whose `agents` names no destination of its kind this jail declares, in pack order and then
// kind order (briefing, skills, files). A contribution that reaches at least one destination
// is not reported, however many of its names matched nothing: that is `yolo host apply`'s
// granularity too (an AddressedDelivery with a non-empty Into prints no warning).
//
// Problems GovernedSources reports (a declared `from` that cannot be read) are deliberately
// dropped here: packBriefingProses and packSkillSourceDirs have already printed each of them
// on this launch, and this reader asks a different question about the sources that DO exist.
func unmatchedAudiences(packs []*packload.Pack) []string {
	dests := map[packdecl.Kind]map[string]bool{
		packdecl.KindBriefing: {},
		packdecl.KindSkills:   {},
	}
	for _, d := range briefingDestinations(packs) {
		if d.Agent != "" {
			dests[packdecl.KindBriefing][d.Agent] = true
		}
	}
	for _, t := range packSkillTargets(packs) {
		if t.Agent != "" {
			dests[packdecl.KindSkills][t.Agent] = true
		}
	}

	// A contribution none of whose names any selected pack provides was skipped (FS-D6), and is
	// disclosed by discloseAudienceSkips; this report is for the names the jail HAS.
	vocab := packload.AgentVocabulary(packs)

	var lines []string
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, kind := range []packdecl.Kind{packdecl.KindBriefing, packdecl.KindSkills} {
			sources, _ := p.GovernedSources(kind)
			// One line per GOVERNING contribution, naming every source it governs: a
			// `{"kind":"briefing","agents":["x"]}` with no `from` governs every unnamed
			// briefing/*.md, and one mistake is one line.
			type group struct {
				agents []string
				rels   []string
			}
			var order []string
			groups := map[string]*group{}
			for _, src := range sources {
				if len(src.By.Agents) == 0 || reachesAny(src.By.Agents, dests[kind]) ||
					!packload.AudienceKnown(src.By.Agents, vocab) {
					continue
				}
				key := src.By.SourceKey() + "\x00" + strings.Join(src.By.Agents, "\x00")
				g, seen := groups[key]
				if !seen {
					g = &group{agents: src.By.Agents}
					groups[key] = g
					order = append(order, key)
				}
				g.rels = append(g.rels, src.Rel)
			}
			for _, key := range order {
				g := groups[key]
				sort.Strings(g.rels)
				lines = append(lines, unmatchedAudienceLine(p.Name, kind, g.rels, g.agents))
			}
		}
		for _, a := range p.ResolveDestinations(packs).Addressed {
			if a.Kind != packdecl.KindFiles || len(a.Into) > 0 || !packload.AudienceKnown(a.Agents, vocab) {
				continue
			}
			lines = append(lines, unmatchedAudienceLine(p.Name, a.Kind, []string{a.From}, a.Agents))
		}
	}
	return lines
}

// reachesAny reports whether any name in the audience owns a destination in dests.
func reachesAny(agents []string, dests map[string]bool) bool {
	for _, a := range agents {
		if dests[a] {
			return true
		}
	}
	return false
}

// unmatchedAudienceLine is the warning text. It names the pack, the kind, the pack-relative
// sources and the audience, and states the remedy the way `yolo host apply` does — with the one
// difference a launch allows: unmatchedAudiences reports only a contribution naming at least one
// agent a selected pack owns, so "select the pack" is not the remedy here and is not offered.
func unmatchedAudienceLine(pack string, kind packdecl.Kind, sources, agents []string) string {
	quoted := make([]string, 0, len(sources))
	for _, s := range sources {
		quoted = append(quoted, "`"+s+"`")
	}
	return fmt.Sprintf("pack %s: %s from %s is addressed to %s (its `agents` selector), and no %s "+
		"destination in this jail declares a matching `agent`, so this launch delivers it to no "+
		"agent. The pack that owns %s has to declare one (an `agent` beside its own `into`), or "+
		"correct `agents` in %s's pack.json; declaring `into` is not the remedy: a contribution "+
		"names an audience or a destination, never both",
		pack, kind, strings.Join(quoted, ", "), quotedAgents(agents), kind, quotedAgents(agents), pack)
}

// quotedAgents renders an audience: the names quoted, joined with "or", because the selector
// is an allowlist and any ONE of them matching would have routed the content. The same
// rendering `yolo host apply`'s report uses (internal/cli's quotedAgents), so the two notches
// print one audience one way.
func quotedAgents(agents []string) string {
	quoted := make([]string, 0, len(agents))
	for _, a := range agents {
		quoted = append(quoted, fmt.Sprintf("%q", a))
	}
	if len(quoted) < 2 {
		return strings.Join(quoted, "")
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
}
