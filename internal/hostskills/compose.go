package hostskills

// compose.go is the host-target SKILLS composition: yolo owns each skills destination
// WHOLESALE, exactly as the jail does, and the user's own tree MOVES into the local pack.
//
// Maintainer ruling, 2026-08-04 (roadmap.md §6a-2): *"I want to force user-level skills
// migration so we can cleanly own them. Out-of-sync skills between agents is the bigger risk."*
//
// WHAT THIS REPLACED, AND WHY IT IS THE SIMPLIFICATION. Delivery used to be per-pack and
// per-entry, negotiating with the destination through the ownership manifest: an entry yolo could
// not prove it wrote was reported `skipped (yours)` and left. That rule is correct for a user's
// hand-written skill and WRONG for a second pack's entry — a later pack could not overwrite an
// earlier pack's recorded name at all (§6a-5), so the local pack, defined as the layer that
// outranks everything, LOST a flat-tier collision. Under composition "later wins" is the
// mechanism rather than something a record has to permit, so that defect is not fixed here, it is
// unrepresentable.
//
// The decisions this encodes:
//
//   - ONE COMPOSITION AT BOTH NOTCHES: packs in config order, with the LOCAL PACK last. That
//     ordering is what config.LoadPacks produces, so it is inherited from the pack order rather
//     than restated here. Since S1 a same-named skill from two packs is a refusal, not a win for
//     the later one, and since OQ-NC11 the jail composes through this package too (ComposeInto),
//     so the refusal and the tiers are the same in a jail.
//   - Generated host built-ins use a distinct core-owned identity in the same composition and
//     ownership record; they are not selected/configured packs and cannot be adopted as user files.
//   - TIERS DO NOT COLLAPSE, and that is the answer to the question §6a-2 left open. What a tier
//     decides is now only how the destination TOOL invokes a skill (`/<pack>:<name>` under a
//     per-pack subtree vs `/<name>` in a flat dir) and therefore what shape yolo writes — not
//     what yolo may overwrite, which is the half composition dissolves. Removing the concept
//     would change every namespaced invocation name, which no ruling asked for.
//   - THE USER'S TREE MOVES, it is not archived away. A hand-written skill is migrated into
//     ~/.config/yolo-jail/local/skills/, where the local pack composes it back into EVERY
//     destination — so the migration is behavior-PRESERVING and fixes the divergence the ruling
//     names, rather than merely not destroying anything. Archiving is the FALLBACK.
//   - A FIRST APPLY THAT ADOPTS A DESTINATION IS CONFIRMED. This package reports what WOULD be
//     adopted (Adoptions) and never decides; the CLI owns the gate.
//   - IDENTICAL CONTENT UNDER ONE NAME IS NOT A COLLISION. Measured before designing: every name
//     shared across this jail's four agent skills dirs was byte-identical (§6a-2), so comparing
//     CONTENT rather than names resolves the common case silently and correctly. DIFFERING
//     content under one name is a real conflict, gets a suffix, keeps BOTH, and warns naming both
//     sources — losing one of two hand-written skills silently is the failure the whole ruling
//     exists to prevent.

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packname"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pluginpack"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/treedigest"
)

// THE COMPOSED RECORD holds path → LAST COMPOSING PACK, and both halves of that are decisions.
//
// A REAL PACK NAME, not a pseudo-owner — which is where this deliberately diverges from the sibling
// briefing kind, whose record uses one (entrypoint.HostBriefingOwner). There, a destination is one
// FILE many packs concatenate into, so no single pack owns it and naming one would make dropping
// that pack read as "the file is the user's". Here a destination is a DIRECTORY and each entry in it
// has exactly one composer, so the pack name is both true and the only thing that answers the
// question ruling R1 asks: "did a pack that LEFT `packs` put this in my home?" A pseudo-owner cannot
// answer it, and R1's confirmation would have been silently dropped for skills.
//
// MEMBERSHIP, not equality, is what the write gate reads. That distinction IS the §6a-5 fix: the old
// rule was `OwnedBy(dest, thisPack)`, so a later pack could not overwrite an earlier pack's recorded
// name whatever the order and the local pack — appended last precisely because it outranks
// everything — lost a flat-tier collision. Asking only "is this path yolo's?" lets the LAYER ORDER
// be the precedence, and a name legitimately changing composer between applies is then self-healing
// rather than a permanent refusal.
//
// It is nonetheless its OWN FILE, and that half of §6a-6 defect 1 still holds: this record is
// rewritten wholesale by a mechanism that owns whole directories, while the per-entry record
// (hostSkillsManifestPath) is shared with the `files` kind and predates composition. One file, two
// writers with different notions of what a path means, is how the briefing record got every
// composed destination retired as a dropped pack's output.

// GeneratedOwner is the provenance identity for built-in skills rendered by yolo itself. It is
// deliberately not a pack name and is never inserted into a configured-pack set.
const GeneratedOwner = "yolo:generated-skills"

// Layer is ONE pack's contribution to ONE destination, in composition order.
type Layer struct {
	// Pack is the contributing pack's name. At a namespaced destination it is also the subtree
	// name and the invocation namespace, so it is user-visible.
	Pack string
	// Description goes into the namespaced plugin manifest.
	Description string
	// Generated marks a core-generated contribution, whose ownership identity is not a pack.
	Generated bool
	// Namespace is the word every name this layer delivers starts with, `<namespace>-<skill>`
	// and `<namespace>-<plugin>`, "" for a layer delivered bare (docs/reference/pack-system.md#delivered-names).
	// It comes from the user's config entry (packload.Pack.Namespace), never from the pack, and
	// never from what else is selected (PN-D3).
	Namespace string
	// BareStep is the one command that lists the layer's pack bare (packload.Pack.BareStep), named
	// by a refusal of two of its names that Namespace delivers alike; "" when not known.
	BareStep string
	// NamespaceStep is the one command that gives a bare pack a namespace (packload.Pack.NamespaceStep).
	NamespaceStep string
	// Shipped marks a layer of a pack yolo ships, for the clash message: its names are bare and
	// not the user's to change (pack-system.md#pack-name-clashes).
	Shipped bool
	// Local marks a layer of a local pack (file:// or the conventional ~/.config/yolo-jail/local
	// pack), whose skills the user can rename directly.
	Local bool
	// Tier is the pack's `skills_tier`, and it now decides ONE thing: whether a WRAPPED PLUGIN is
	// delivered whole at `<namespace>-<plugin>` (namespaced, the wrapper's opt-in) or as its skills
	// alone, named like any other skill, with its hooks and MCP servers refused by name (flat, the
	// default). It never renames a skill: names are the user's namespace choice
	// (docs/reference/pack-system.md PN-D9), so a pack's own skills are delivered one by one at
	// either tier.
	Tier Tier
	// InferredTier is true when Tier was promoted to TierNamespaced by Pack.InferredRootPluginTier
	// (MOD-D1) rather than explicitly set by a pack manifest.
	InferredTier bool
	// Aliases is {other name → the name this layer delivers}: a name the layer does not write but
	// stands for, so another layer's entry under it is a clash as one under the delivered name is.
	// yolo's built-in suite under a shipped_skill_prefix claims each skill's bare name this way
	// (docs/reference/pack-system.md PN-D13).
	Aliases map[string]string
	// Sources are the pack-relative skills dirs this contribution resolved to, empty when the
	// declared `from` could not be honored (Problem then says so).
	Sources []string
	// Registrations are typed sourced rows, never source directories. Their links
	// are computed only from validated payload records at the reading notch.
	Registrations        []packload.SourcedSkill
	RegistrationReserved []string
	// Plugins are the wrapped plugin trees this pack carries, code-running components
	// included.
	//
	// THERE WAS A Refusals BESIDE IT, the per-component refusals a FETCHED pack's origin
	// denied, rendered as ActionRefused rows below. OQ-TP9 deleted the gate that produced
	// them (docs/reference/trust-paths.md, 2026-09-04), so a wrapped plugin is delivered whole
	// whoever shipped it.
	Plugins []*pluginpack.Plugin
	// SignInFormats binds selected bundle declarations to their source plugin root.
	SignInFormats map[string]string
	// Problem is a failure to report about this layer: an unresolvable source.
	Problem string
	// Unresolved marks a layer whose DECLARED source could not be read, which is the sharper half
	// of Problem and the one with a consequence: the composition of this destination is incomplete,
	// so it must be left entirely alone rather than composed from the remaining layers. Composing
	// anyway would retire every other pack's skills there because one pack's `from` was misspelled.
	Unresolved bool
	// SourceOf maps a path under Sources to the file the user edits, for a message: the host
	// notch reads a STAGED copy of every pack (config.ResolvePack), and a collision naming the
	// copy names nothing the user can rename. packload.Pack.SourcePath; nil means identity.
	SourceOf func(path string) string
}

// source is SourceOf applied, identity when unset.
func (l Layer) source(path string) string {
	if l.SourceOf == nil {
		return path
	}
	return l.SourceOf(path)
}

// Destination is one skills dir and every layer composing into it, in pack order.
type Destination struct {
	// Dir is the absolute destination in the user's home.
	Dir string
	// Layers are the contributing packs' contributions, in composition order — so a LATER layer
	// wins a same-named skill at flat tier, which is what makes the local pack outrank a shared
	// pack's copy.
	Layers []Layer
	// Reserved names children of Dir that yolo must not touch, declared by the packs
	// contributing here. UNION across layers, not last-wins: a fence is a safety property, so
	// one pack declaring a name is enough and a later layer cannot un-declare it.
	Reserved []string
	// ReservedNotes is what each reserved child IS, in the owning pack's words
	// (packdecl.Contribution.ReservedNotes), for the notice. First declaration wins.
	ReservedNotes map[string]string
	// Agent is the agent reading Dir (packdecl.Contribution.Agent), "" when unknown. It decides
	// which names a whole wrapped plugin puts in front of that agent (destinationClaims).
	Agent string
}

// IsReserved reports whether a child NAME of this destination is fenced off.
//
// Compared against one directory entry name, which is why the schema refuses a reserved entry
// carrying path structure: it could never match, and a fence that cannot match is worse than no
// fence because it reads as protection.
func (d Destination) IsReserved(name string) bool {
	for _, r := range d.Reserved {
		if r == name {
			return true
		}
	}
	return false
}

// Packs names the contributing packs in composition order, for a report line.
func (d Destination) Packs() []string {
	out := make([]string, 0, len(d.Layers))
	for _, l := range d.Layers {
		out = append(out, l.Pack)
	}
	return out
}

// ComposeRequest carries what a host skills composition needs beyond the packs. Same shape and
// same reason as HostBriefingRequest: the caller owns path layout, this package stays pointed at
// whatever dirs it is handed so tests can use temps.
type ComposeRequest struct {
	// Composed is the record of what this mechanism wrote — its own file, keyed by absolute path,
	// every owner being ComposedOwner. Required for the adoption gate to mean anything: without
	// it every existing entry reads as the user's, which is safe (nothing is adopted unconfirmed)
	// but means yolo can never regenerate its own output unprompted.
	Composed *Manifest
	// Legacy is the PER-ENTRY, per-pack record the pre-composition delivery kept (shared with the
	// `files` kind). It is read and never written: its only remaining job is to stop a skill a
	// previous yolo delivered from being adopted as though the user had written it, which would
	// migrate yolo's own output into the user's local pack on the very first apply after upgrade.
	Legacy *Manifest
	// ArchiveRoot is where a retired entry, or content that cannot be MOVED, is archived.
	ArchiveRoot ArchiveRoot
	// Stamp names the archive generation, so one apply groups its moves together.
	Stamp string
	// LocalPackSkills is the absolute path of the local pack's own skills/ dir — where an adopted
	// entry MOVES to. Empty disables the move and falls back to archiving, which is what a caller
	// with no resolvable local-pack location should do rather than guess one.
	LocalPackSkills string
	// PackSetComplete asserts that every pack the config NAMES resolved this run. Only then may
	// EITHER retire pass conclude that content has no contributor left.
	//
	// It gates the RENDER's own retire as well as PruneHostSkills, and that is sharper than the
	// briefing analogue it is modelled on. There, an unresolvable pack could only produce an orphan
	// the PRUNE would find. Here the agent pack that NAMES the destination stays resolvable while
	// the content pack does not — so the destination is still composed, and a retire keyed only on
	// "no remaining layer ships this name" archives the unreachable pack's skills on every offline
	// apply while reporting the directory as successfully composed. Found by running the lifecycle.
	//
	// FALSE IS THE FAIL-CLOSED ZERO VALUE: archiving on a bad guess costs the user a trip to the
	// state dir (§6a-6 defect 3), so a caller that does not answer retires nothing.
	PackSetComplete bool
	// Configured is the set of pack names the config NAMES, resolvable or not. It is the boundary
	// between the retire this package performs SILENTLY and the one ruling R1 requires a
	// confirmation for — see retireComposed's gate comment for why those are different user actions.
	//
	// NIL IS THE FAIL-CLOSED ZERO VALUE and it means "retire nothing", which is why every retire
	// path consults it rather than only the prune: a still-live destination's record can name a pack
	// the user has since dropped, and the RENDER reaches those entries first. Found by running the
	// lifecycle — the first cut gated only the prune, so R1's [y/N] silently stopped firing for
	// `skills` while the gate itself was still there.
	Configured map[string]bool
}

// ComposeHostSkills resolves every skills destination the given packs name into its layers, in
// pack order.
//
// A PURE function of the pack set — no writes, no ownership questions — because four passes need
// the same answer for different reasons: the adoption scan reads the destinations, the migration
// reads them, the render writes them, and the prune needs to know which still have a contributor.
// Computing it four times from four loops is how the two notches came to disagree about `from` in
// the first place (skillssource.go's opening comment).
func ComposeHostSkills(packs []*packload.Pack, homeDir string) []Destination {
	return ComposeHostSkillsFor(packs, homeDir, nil)
}

// Delivers reports whether the host notch delivers kind k of pack's own contributions: the
// `describes` gate's census (entrypoint.HostDelivery.Delivers, which `yolo host apply` builds per
// contribution). nil is the per-kind fallback, render.HostDelivers.
type Delivers func(pack string, k packdecl.Kind) bool

// ComposeHostSkillsFor is ComposeHostSkills with the `describes` gate's census: a skills
// contribution whose governor describes a kind of its pack that delivers says the host does not
// deliver contributes no layer (docs/reference/agent-briefings.md BD-D3), as a briefing file about one
// is withheld from every host briefing (entrypoint.HostDeliveredBriefing). The jail stager does
// not ask: a jail delivers every kind a shipped pack describes.
func ComposeHostSkillsFor(packs []*packload.Pack, homeDir string, delivers Delivers) []Destination {
	if delivers == nil {
		delivers = func(_ string, k packdecl.Kind) bool {
			return render.HostDelivers(render.HostFields(), k)
		}
	}
	var order []string
	byDir := map[string]*Destination{}
	for _, p := range packs {
		if p == nil {
			continue
		}
		// Per PACK, not per contribution: a wrapped plugin is carried BY the pack's skills
		// contributions, so a pack declaring two destinations delivers its plugin to both — the
		// behavior the per-pack delivery had.
		base := PackLayer(p)
		for _, s := range p.Decl.Slots() {
			if s.EffectiveAccepts() != packdecl.AcceptsSkills || s.Into == "" {
				continue
			}
			dir := filepath.Join(homeDir, filepath.FromSlash(s.Into))
			d, seen := byDir[dir]
			if !seen {
				d = &Destination{Dir: dir}
				byDir[dir] = d
				order = append(order, dir)
			}
			// A slot exposes the destination, not a skills source: wrapped plugins belong to
			// the [[skills]] contributions below, or a pack that both exposes a slot and
			// contributes a wrapped plugin to it would claim its own plugin name twice.
			slotLayer := base
			slotLayer.Plugins = nil
			d.Layers = append(d.Layers, slotLayer)
			for _, r := range s.Reserved {
				if !d.IsReserved(r) {
					d.Reserved = append(d.Reserved, r)
				}
			}
			for name, note := range s.ReservedNotes {
				if d.ReservedNotes == nil {
					d.ReservedNotes = map[string]string{}
				}
				if _, set := d.ReservedNotes[name]; !set {
					d.ReservedNotes[name] = note
				}
			}
			if d.Agent == "" {
				d.Agent = s.Agent
			}
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packdecl.KindSkills || c.Agent != "" || c.Into == "" {
				continue
			}
			if len(WithheldKinds(p, c, delivers)) > 0 {
				continue
			}
			dir := filepath.Join(homeDir, filepath.FromSlash(c.Into))
			d, seen := byDir[dir]
			if !seen {
				d = &Destination{Dir: dir}
				byDir[dir] = d
				order = append(order, dir)
			}
			// The tier comes off the PACK, so every layer this pack contributes carries the same
			// one and its skills are called the same thing wherever they land (S2).
			l := base
			if c.IsSourcedSkill() {
				l.Plugins = nil
				l.Registrations = p.SourcedSkillsFor(c)
			}
			src, prob := p.SkillsSourceDir(c)
			if prob != "" {
				l.Problem, l.Unresolved = prob, true
			}
			if src != "" {
				l.Sources = []string{src}
			}
			d.Layers = append(d.Layers, l)
			for _, r := range c.Reserved {
				if !d.IsReserved(r) {
					d.Reserved = append(d.Reserved, r)
				}
			}
			for name, note := range c.ReservedNotes {
				if d.ReservedNotes == nil {
					d.ReservedNotes = map[string]string{}
				}
				if _, set := d.ReservedNotes[name]; !set {
					d.ReservedNotes[name] = note
				}
			}
			// The agent pack's own contribution names who reads this dir; first declaration wins.
			if d.Agent == "" {
				d.Agent = c.Agent
			}
		}
	}
	out := make([]Destination, 0, len(order))
	for _, dir := range order {
		out = append(out, *byDir[dir])
	}
	return out
}

// WithheldKinds is the kinds the governors of skills contribution c describe that the host does
// not deliver for p (delivers, nil for the per-kind fallback), each once, in declaration order;
// nil when the host delivers c. A destination (`agent` set) governs nothing and is never withheld.
func WithheldKinds(p *packload.Pack, c packdecl.Contribution, delivers Delivers) []packdecl.Kind {
	if delivers == nil {
		delivers = func(_ string, k packdecl.Kind) bool {
			return render.HostDelivers(render.HostFields(), k)
		}
	}
	var out []packdecl.Kind
	if c.IsSourcedSkill() {
		for _, row := range p.SourcedSkillsFor(c) {
			for _, k := range row.By.Describes {
				if !delivers(p.Name, k) && !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		}
		return out
	}
	for _, s := range p.GovernedSkillsFor(c) {
		for _, k := range s.By.Describes {
			if !delivers(p.Name, k) && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// PackLayer is the layer a pack contributes wherever its skills land, before any source is
// resolved: its name, description, tier and wrapped plugins, and the map from its staged tree back
// to the files the user edits. Sources, Problem and Unresolved are each destination's to fill.
//
// ONE CONSTRUCTOR FOR BOTH NOTCHES (docs/plans/notch-convergence.md#7-decision-ledger): the host composition
// above and the jail's layer plan (jailcontent.PackSkillSource, which the run pipeline fills from
// this) read a pack's tier and plugins through it, so the two cannot disagree about what a pack's
// skills are called.
func PackLayer(p *packload.Pack) Layer {
	if p == nil {
		return Layer{}
	}
	plugins, _ := p.HonoredPlugins()
	home := paths.Home()
	l := Layer{
		Pack:          p.Name,
		Namespace:     p.Namespace,
		BareStep:      p.BareStep,
		NamespaceStep: p.NamespaceStep,
		Shipped:       p.Official,
		Local:         p.Local && !p.Official,
		Plugins:       plugins,
		SourceOf: func(path string) string {
			return p.DisplaySourcePath(path, home)
		},
	}
	if p.Official && l.Namespace == "" {
		// A shipped pack's skills take the user's shipped_skill_prefix, as yolo's built-in skills
		// do (docs/reference/pack-system.md PN-D13); unset, they stay bare.
		l.Namespace = shippedSkillPrefix()
	}
	if p.Decl != nil {
		// The pack's `skills_tier` decides only how a wrapped plugin is delivered (Layer.Tier);
		// what anything is called is the user's namespace choice (pack-system.md PN-D9).
		l.Description, l.Tier = p.Decl.Description, PackTier(p.Decl.SkillsTier)
		l.SignInFormats = map[string]string{}
		for _, bundle := range p.Decl.SignInBundles() {
			l.SignInFormats[filepath.Join(p.Root, filepath.FromSlash(bundle.Bundle))] = bundle.Format
		}
	}
	if l.Tier == TierFlat && p.InferredRootPluginTier() {
		l.Tier = TierNamespaced
		l.InferredTier = true
	}
	return l
}

// agentSupportsPluginTree reports whether agent loads a .claude-plugin/plugin.json tree directly
// from its skills directory. An empty agent (hand-built destinations without an agent tag) keeps
// the layer's tier unchanged.
func agentSupportsPluginTree(agent string) bool {
	return agent == "" || agent == "claude" || agent == "copilot"
}

// EffectiveTier returns the plugin delivery tier for a destination owned by agent. An inferred
// root-plugin tier (MOD-D1, manifest-less .claude-plugin/plugin.json) applies only to agents that
// load plugin manifests from their skills directory; other agents discover flat <skill>/SKILL.md
// entries and receive the plugin's skills flat.
func (l Layer) EffectiveTier(agent string) Tier {
	if l.InferredTier && !agentSupportsPluginTree(agent) {
		return TierFlat
	}
	return l.Tier
}

// Collision is one NAME two packs both want at one destination — the S1 refusal.
//
// Maintainer ruling, 2026-08-05: *"I want unnamespaced by default with a fatal collision error if
// skills collide on name. Namespacing should be possible by the pack's choice, but it should be a
// positive choice."*
//
// WHAT IT REPLACED, measured before the ruling: two packs both shipping `dup`, one apply. At flat
// tier ONE silently won and there was no warning on the loss at all — a pack's skill vanished with
// no output line. At namespaced tier BOTH survived, so what the user thinks of as one skill had two
// invocations (`/sp:dup` and `/local:dup`). The first is the silent-failure class this whole body of
// work exists to remove; the second is a name yolo invented on the user's behalf.
//
// Refusing makes the failure UNREPRESENTABLE rather than negotiated, which is the same move as the
// doubly-declared-config-surface refusal. It costs the deliberate flat-tier OVERRIDE that §6a-5
// established (the local pack's copy winning a shared pack's same-named skill), and that is the
// ruling's own trade: an override and an accident are the same declaration, so yolo cannot tell them
// apart, and the ruling says the user should. The `-from-<agent>` suffix the MIGRATION applies is
// untouched — adoption preserves, declaration refuses.
type Collision struct {
	// Dir is the destination both packs write into.
	Dir string
	// Name is the top-level entry name they both want. That is the unit of collision rather than
	// "a skill": at flat tier it is a skill's dir, at namespaced tier it is a pack's whole subtree,
	// and the two CAN contend for one name (a flat pack shipping a skill called `foo` against a
	// namespaced pack called `foo`).
	Name string
	// Claims are the contending claims in composition order — always at least two.
	Claims []Claim
}

// Claim is one pack's claim on one top-level name at one destination.
type Claim struct {
	// Sourced preserves strict same-pack row identity; ordinary source order still wins.
	Sourced bool
	// Pack is the claiming pack.
	Pack string
	// Source is where the content comes from: the skill's or plugin's source dir, or "" for a
	// per-pack subtree, which has no single source path (it is the pack's whole skills tree).
	Source string
	// Namespaced says the claim is a whole per-pack subtree rather than one skill.
	Namespaced bool
	// Namespace is the claiming layer's namespace, "" for a bare one (Layer.Namespace).
	Namespace string
	// Shipped and Generated say the bare name is yolo's, not the user's to change.
	Shipped, Generated bool
	// Local says the claiming layer is a local pack whose skill the user can rename directly.
	Local bool
	// Author is the name the pack's author gave the entry, before the namespace was added.
	Author string
	// Inner says the claim is a skill inside a whole wrapped plugin, which this destination's
	// agent shows by its own frontmatter name whatever the pack's namespace is.
	Inner bool
	// BareStep is the claiming layer's (Layer.BareStep).
	BareStep string
	// NamespaceStep is the claiming layer's (Layer.NamespaceStep).
	NamespaceStep string
}

// CollisionGroup is one distinct skill name collision grouped across every destination where it
// occurs with identical claims and resolution step (SCM-D1).
type CollisionGroup struct {
	// Dirs are the unique affected destinations in sorted lexicographic order.
	Dirs []string
	// Name is the colliding top-level entry name.
	Name string
	// Claims are the contending claims in composition order.
	Claims []Claim
	// Step is the resolution step (from Collision.step()).
	Step string
}

// GroupCollisions collapses identical collisions across destinations into one CollisionGroup with
// sorted unique Dirs, keeping collisions with differing claims or steps separate (SCM-D1).
func GroupCollisions(cols []Collision) []CollisionGroup {
	if len(cols) == 0 {
		return nil
	}
	type bucket struct {
		group CollisionGroup
		key   string
	}
	index := map[string]int{}
	var buckets []bucket
	for _, c := range cols {
		step := c.step()
		key := collisionGroupKey(c.Name, c.Claims, step)
		if idx, ok := index[key]; ok {
			if !slices.Contains(buckets[idx].group.Dirs, c.Dir) {
				buckets[idx].group.Dirs = append(buckets[idx].group.Dirs, c.Dir)
			}
			continue
		}
		index[key] = len(buckets)
		buckets = append(buckets, bucket{
			group: CollisionGroup{
				Dirs:   []string{c.Dir},
				Name:   c.Name,
				Claims: slices.Clone(c.Claims),
				Step:   step,
			},
			key: key,
		})
	}
	for i := range buckets {
		sort.Strings(buckets[i].group.Dirs)
	}
	sort.Slice(buckets, func(i, j int) bool {
		a, b := buckets[i].group, buckets[j].group
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		aDir, bDir := "", ""
		if len(a.Dirs) > 0 {
			aDir = a.Dirs[0]
		}
		if len(b.Dirs) > 0 {
			bDir = b.Dirs[0]
		}
		if aDir != bDir {
			return aDir < bDir
		}
		if d := strings.Compare(strings.Join(a.Dirs, "\x00"), strings.Join(b.Dirs, "\x00")); d != 0 {
			return d < 0
		}
		return buckets[i].key < buckets[j].key
	})
	out := make([]CollisionGroup, len(buckets))
	for i := range buckets {
		out[i] = buckets[i].group
	}
	return out
}

func collisionGroupKey(name string, claims []Claim, step string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q|%q|", name, step)
	for _, cl := range claims {
		fmt.Fprintf(&b, "%t,%q,%q,%t,%q,%t,%t,%t,%q,%t,%q,%q;",
			cl.Sourced, cl.Pack, cl.Source, cl.Namespaced, cl.Namespace,
			cl.Shipped, cl.Generated, cl.Local, cl.Author, cl.Inner,
			cl.BareStep, cl.NamespaceStep)
	}
	return b.String()
}

// Message is the refusal a user reads (docs/reference/pack-system.md#pack-name-clashes): every
// contending entry, its source, all affected destinations, and the one step that resolves this
// kind of clash.
func (g CollisionGroup) Message() string {
	var b strings.Builder
	for _, claim := range g.Claims {
		if claim.Sourced {
			b.WriteString("pack skill name collision: ")
			break
		}
	}
	who := "packs"
	if len(dedupePacks(g.Claims)) == 1 {
		who = "entries of one pack"
	}
	fmt.Fprintf(&b, "%s: %d %s deliver the name %q, and yolo will not choose one or rename "+
		"either:", strings.Join(g.Dirs, ", "), len(g.Claims), who, g.Name)
	for _, cl := range g.Claims {
		who := "pack " + cl.Pack
		switch {
		case cl.Generated:
			who = "yolo's built-in skill"
		case cl.Shipped:
			who = "shipped pack " + cl.Pack
		case cl.Namespace != "":
			who += " (namespace " + cl.Namespace + ")"
		default:
			who += " (bare)"
		}
		switch {
		case cl.Namespaced:
			fmt.Fprintf(&b, "\n    %s — its subtree is called %q", who, g.Name)
		case cl.Source != "":
			fmt.Fprintf(&b, "\n    %s — %q, from %s", who, cl.Author, cl.Source)
		default:
			fmt.Fprintf(&b, "\n    %s — %q", who, cl.Author)
		}
	}
	step := g.Step
	if step == "" && len(g.Claims) > 0 {
		step = (Collision{Name: g.Name, Claims: g.Claims}).step()
	}
	if step != "" {
		b.WriteString("\n  " + step)
	}
	return b.String()
}

// Message is the refusal a user reads (docs/reference/pack-system.md#pack-name-clashes): every contending entry,
// its source, and the one step that resolves this kind of clash. yolo never renames anything to
// resolve one (PN-D3), so the step is always the user's or the pack author's.
func (c Collision) Message() string {
	return CollisionGroup{
		Dirs:   []string{c.Dir},
		Name:   c.Name,
		Claims: c.Claims,
		Step:   c.step(),
	}.Message()
}

func capitalizeFirst(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// step is the §3.5 step for this clash's kind.
func (c Collision) step() string {
	if len(c.Claims) == 0 {
		return ""
	}
	for _, claim := range c.Claims {
		if claim.Sourced {
			return "Set a different as name on the sourced skills row, change its selecting namespace, or remove the row; then run yolo check."
		}
	}
	sameNamespace := c.Claims[0].Namespace != ""
	anyBare, anyNamespaced := false, false
	for _, cl := range c.Claims {
		sameNamespace = sameNamespace && cl.Namespace == c.Claims[0].Namespace
		userBare := cl.Namespace == "" && !cl.Shipped && !cl.Generated
		anyBare = anyBare || userBare
		anyNamespaced = anyNamespaced || cl.Namespace != ""
	}
	onePack, inner := true, false
	for _, cl := range c.Claims {
		onePack = onePack && cl.Pack == c.Claims[0].Pack
		inner = inner || cl.Inner
	}
	switch {
	case onePack:
		return "Pack " + c.Claims[0].Pack + " names these entries differently, but its namespace " +
			"delivers them alike. " + aliketStep(c.Claims[0].Pack, c.Claims[0].BareStep)
	case inner:
		// No namespace renames a skill inside a whole plugin here: this agent shows it by its own
		// frontmatter name. What can help is the OTHER claimant's name, or one pack fewer.
		var steps, removes, localRenames []string
		for _, cl := range c.Claims {
			if !cl.Inner && cl.Namespace == "" && !cl.Shipped && !cl.Generated {
				if cl.NamespaceStep != "" {
					steps = append(steps, "give pack "+cl.Pack+" a namespace with "+cl.NamespaceStep+" (its skill becomes `<namespace>-"+cl.Author+"`)")
				} else if !cl.Local && cl.Pack != "local" {
					steps = append(steps, "give pack "+cl.Pack+" a namespace with `yolo config set` (`bare = false` on its entry or source, so its skill becomes `<namespace>-"+cl.Author+"`)")
				}
			}
			if !cl.Generated && cl.Pack != "local" {
				if r := "`yolo pack remove " + cl.Pack + "`"; !slices.Contains(removes, r) {
					removes = append(removes, r)
				}
			}
			if !cl.Inner && (cl.Local || cl.Pack == "local") {
				if !slices.Contains(localRenames, cl.Pack) {
					localRenames = append(localRenames, cl.Pack)
				}
			}
		}
		if len(removes) > 0 {
			steps = append(steps, "remove one of the packs ("+strings.Join(removes, " or ")+")")
		}
		if len(localRenames) > 0 {
			steps = append(steps, "rename your own skill in "+strings.Join(localRenames, " or "))
		}
		return "This agent lists a whole plugin's inner skills by their own names, so no namespace on " +
			"the plugin's pack changes this one: " + strings.Join(steps, ", or ") + "; then run `yolo check`."
	case sameNamespace:
		return "These packs share the namespace " + c.Claims[0].Namespace + ", whose author named " +
			"both entries alike: select only one of them, then run `yolo check`, which reports this " +
			"clash until it is gone. The defect is the source author's to fix."
	case anyBare && !anyNamespaced:
		var nsSteps, removes, localRenames []string
		for _, cl := range c.Claims {
			if cl.NamespaceStep != "" && !slices.Contains(nsSteps, cl.NamespaceStep) {
				nsSteps = append(nsSteps, cl.NamespaceStep)
			}
			if !cl.Generated && cl.Pack != "local" {
				if r := "`yolo pack remove " + cl.Pack + "`"; !slices.Contains(removes, r) {
					removes = append(removes, r)
				}
			}
			if cl.Local || cl.Pack == "local" {
				if !slices.Contains(localRenames, cl.Pack) {
					localRenames = append(localRenames, cl.Pack)
				}
			}
		}
		var parts []string
		if len(nsSteps) > 0 {
			parts = append(parts, "give one pack a namespace with "+strings.Join(nsSteps, " or ")+
				" (its skills become `<namespace>-<skill>`)")
		} else {
			parts = append(parts, "give one entry a namespace with `yolo config set` (`bare = false` on the entry or its source, so its skills become `<namespace>-<skill>`)")
		}
		if len(removes) > 0 {
			parts = append(parts, "remove one pack with "+strings.Join(removes, " or "))
		}
		if len(localRenames) > 0 {
			parts = append(parts, "rename your own skill in "+strings.Join(localRenames, " or "))
		} else if len(nsSteps) == 0 {
			parts = append(parts, "rename your own skill")
		}
		return capitalizeFirst(strings.Join(parts, ", ")) + "; then run `yolo check`."
	default:
		var removes, localRenames []string
		for _, cl := range c.Claims {
			if !cl.Generated && cl.Pack != "local" {
				if r := "`yolo pack remove " + cl.Pack + "`"; !slices.Contains(removes, r) {
					removes = append(removes, r)
				}
			}
			if cl.Local || cl.Pack == "local" {
				if !slices.Contains(localRenames, cl.Pack) {
					localRenames = append(localRenames, cl.Pack)
				}
			}
		}
		var parts []string
		parts = append(parts, "choose a different namespace for either entry with `yolo config set` (`namespace = \"…\"` on a pack listed on its own; for a source, rename its `[pack_sources]` key and the handles that use it)")
		if len(removes) > 0 {
			parts = append(parts, "remove one pack with "+strings.Join(removes, " or "))
		}
		if len(localRenames) > 0 {
			parts = append(parts, "rename your own skill in "+strings.Join(localRenames, " or "))
		} else {
			parts = append(parts, "rename your own skill if one of them is yours")
		}
		return capitalizeFirst(strings.Join(parts, ", ")) + "; then run `yolo check`."
	}
}

// Collisions returns every name two packs both claim at one destination, sorted by destination then
// name, so a report is stable and a user fixing one is not handed a different order next run.
//
// A PURE function of the composed destinations, like ComposeHostSkills, because three callers need
// the same answer: the CLI refuses the apply with it, the render refuses to write without checking
// it, and a preview reports it.
//
// Two claims from ONE pack are not a collision — a pack whose two sources ship one name resolves
// that itself (collectSkills, later source wins), which is its own tree to order.
//
// An UNRESOLVED layer's destination is skipped entirely: its content could not be read, so the
// claim set is unknown and a collision computed from the remaining layers would be an accusation
// about packs that did nothing wrong. The render leaves such a destination alone anyway.
func Collisions(dests []Destination) []Collision {
	var out []Collision
	for _, d := range dests {
		unresolved := false
		for _, l := range d.Layers {
			unresolved = unresolved || l.Unresolved
		}
		if unresolved {
			continue
		}
		byName := destinationClaims(d)
		order := make([]string, 0, len(byName))
		for name := range byName {
			order = append(order, name)
		}
		sort.Strings(order)
		for _, name := range order {
			claims := dedupePackClaims(byName[name])
			if len(claims) < 2 {
				continue
			}
			out = append(out, Collision{Dir: d.Dir, Name: name, Claims: claims})
		}
	}
	return out
}

// ClaimsAt is every pack whose layer in d puts an entry called name at d's top level, one claim per
// pack, in layer order: the question "who else would write here?" asked of the same authority
// Collisions reads (layerClaims). Unlike Collisions it reads an unresolved destination's resolved
// layers too; a caller that must not accuse on a guess checks Layer.Unresolved itself.
func ClaimsAt(d Destination, name string) []Claim {
	return dedupePackClaims(destinationClaims(d)[name])
}

// NamesInNamespace is every distinct top-level name the layers in namespace deliver across dests,
// sorted: the agent-facing names a rename of that namespace changes (pack-system.md#renaming-a-source). A whole
// plugin's inner skill is shown by its own name whatever the namespace, so it is not one of them.
func NamesInNamespace(dests []Destination, namespace string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dests {
		for name, claims := range destinationClaims(d) {
			for _, cl := range claims {
				if cl.Namespace == namespace && !cl.Inner && !seen[name] {
					seen[name] = true
					out = append(out, name)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// destinationClaims is {top-level name → the claims on it}, every layer of d in order.
//
// A wrapped plugin delivered whole claims its own delivered name everywhere, and ALSO each inner
// skill under its frontmatter name at a destination whose agent lists a plugin's skills bare
// (agentShowsPluginSkillsBare): pi walks the copied tree recursively and lists every SKILL.md it
// finds by its own `name`, so an inner `review` meets another pack's `review` there even though
// the plugin's directory is called something else.
func destinationClaims(d Destination) map[string][]Claim {
	byName := map[string][]Claim{}
	for _, l := range d.Layers {
		claimed := layerClaims(l, d.Agent)
		names := make([]string, 0, len(claimed))
		for name := range claimed {
			names = append(names, name)
		}
		sort.Strings(names)
		add := func(name string, c layerClaim, inner bool) {
			if c.sourced && d.IsReserved(name) {
				return
			}
			src := ""
			if c.source != "" {
				src = l.source(c.source)
			}
			byName[name] = append(byName[name], Claim{Pack: l.Pack, Source: src,
				Namespaced: c.subtree, Namespace: l.Namespace,
				Shipped: l.Shipped, Generated: l.Generated, Local: l.Local, Author: c.author,
				Inner: inner, BareStep: l.BareStep, NamespaceStep: l.NamespaceStep, Sourced: c.sourced})
		}
		for _, name := range names {
			for _, c := range claimed[name] {
				add(name, c, false)
				if c.plugin == nil || !agentShowsPluginSkillsBare(d.Agent) {
					continue
				}
				inner := c.plugin.SkillDirs()
				for _, n := range sortedKeys(inner) {
					if shown := skillShownName(inner[n], n); shown != name {
						add(shown, layerClaim{source: inner[n], author: shown}, true)
					}
				}
			}
		}
		for _, alias := range sortedKeys(l.Aliases) {
			if alias == l.Aliases[alias] {
				continue
			}
			for _, c := range claimed[l.Aliases[alias]] {
				add(alias, c, false)
			}
		}
	}
	return byName
}

// agentShowsPluginSkillsBare reports whether the agent reading a destination lists a whole
// plugin's inner skills under their own bare names rather than under the plugin's. Claude Code
// namespaces them (`/plugin:skill`); the other agents yolo delivers to do not — pi loads a skills
// dir recursively by frontmatter name, and Copilot dedups plugin skills by bare name. An unnamed
// agent (a hand-built destination) is read as the stricter kind.
func agentShowsPluginSkillsBare(agent string) bool {
	return agent != "claude"
}

// layerClaim is where one claimed name comes from: its source path, the author's own name for it,
// whether it is a per-pack subtree, and the wrapped plugin when the claim is a whole plugin tree.
type layerClaim struct {
	source, author string
	sourced        bool
	subtree        bool
	plugin         *pluginpack.Plugin
}

// layerClaims is {delivered top-level name → its claims} for one layer: exactly the names this
// layer would create at the destination's top level, which is what can collide. Every name is the
// DELIVERED one, `<namespace>-<name>` or bare (packname.Delivered), so two packs whose names
// hyphenate alike collide here like any other two (docs/reference/pack-system.md#pack-name-clashes). One layer
// may claim a name under two author names that deliver alike; both are kept, so the clash is
// refused naming both rather than settled by map order.
//
// It mirrors writeLayer's deliveries rather than guessing: one name per skill, from the same
// sources Deliver reads (the pack's skills dirs MINUS the plugin subtrees inside them), and per
// WRAPPED PLUGIN either its whole tree at its own delivered name (a wrapper that set
// skills_tier = "namespaced", deliverPluginTree) or its skills, named like any other
// (deliverPluginFlat).
//
// An unreadable source contributes no claims. That direction is deliberate: a collision is a
// REFUSAL, and refusing on content nobody could read would block an apply over a guess.
//
// A pack that CARRIES NO SKILLS claims nothing, and that is load-bearing rather than an
// optimization: the shipped agent packs declare a `skills` contribution purely to NAME the
// destination other packs merge into, so counting a directory Deliver never writes (its
// `len(skills) == 0` early return) would have `claude` collide with a pack called `claude`.
func layerClaims(l Layer, agent string) map[string][]layerClaim {
	pluginDirs := make([]string, 0, len(l.Plugins))
	for _, pl := range l.Plugins {
		pluginDirs = append(pluginDirs, pl.Dir)
	}
	skills, err := collectSkills(l.Sources, pluginDirs)
	if err != nil {
		skills = nil
	}
	out := map[string][]layerClaim{}
	add := func(name string, c layerClaim) {
		for _, have := range out[name] {
			if have.author == c.author {
				return // one author name twice in one pack: the pack's own source order settles it
			}
		}
		out[name] = append(out[name], c)
	}
	for _, name := range sortedKeys(skills) {
		add(packname.Delivered(l.Namespace, name), layerClaim{source: skills[name], author: name})
	}
	for _, row := range l.Registrations {
		if row.Withheld != "" {
			continue
		}
		name := row.By.SkillBaseName()
		delivered := packname.Delivered(l.Namespace, name)
		out[delivered] = append(out[delivered], layerClaim{source: fmt.Sprintf("%s (skills[%d])", row.By.Source, row.Row), author: name, sourced: true})
	}
	for _, pl := range l.Plugins {
		if l.EffectiveTier(agent) == TierNamespaced {
			// The wrapper opted in: the plugin's whole tree lands at its own delivered name.
			add(packname.Delivered(l.Namespace, pl.Name()),
				layerClaim{source: pl.Dir, author: pl.Name(), plugin: pl})
			continue
		}
		// Flat: the plugin contributes its SKILLS, named like any other skill
		// (deliverPluginFlat), and nothing else; every other component is refused there by name.
		inner := pl.SkillDirs()
		for _, name := range sortedKeys(inner) {
			add(packname.Delivered(l.Namespace, name), layerClaim{source: inner[name], author: name})
		}
	}
	return out
}

// dedupePacks is the distinct packs among claims, in order.
func dedupePacks(claims []Claim) []string {
	var out []string
	for _, c := range claims {
		if !slices.Contains(out, c.Pack) {
			out = append(out, c.Pack)
		}
	}
	return out
}

// dedupePackClaims collapses several claims from ONE pack under ONE author name to the first, so a
// pack contributing a name twice (its own skill and a wrapped plugin's, say) does not read as
// colliding with itself. Two DIFFERENT author names from one pack that deliver alike are kept: the
// pack's own names clash once namespaced, and the refusal names both.
func dedupePackClaims(claims []Claim) []Claim {
	type key struct{ pack, author, row string }
	seen := map[key]bool{}
	out := make([]Claim, 0, len(claims))
	for _, c := range claims {
		k := key{pack: c.Pack, author: c.Author}
		if c.Sourced {
			k.row = c.Source
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	return out
}

// Adoption is one entry at a composed destination that yolo cannot prove it wrote — the user's
// own skill, about to be taken over. It is what the CLI's confirmation gate names and what
// MigrateHostSkills acts on once confirmed.
type Adoption struct {
	// Dir is the destination the entry sits in.
	Dir string
	// Name is the entry's directory name — the identity the tool invokes.
	Name string
	// Path is the absolute path of the entry.
	Path string
	// Delivered is every configured layer that already delivers Name bare, at any destination. It
	// is set by Adoptions because only it sees the layers; MigrateHostSkills must not move the entry
	// into the local pack while one of these is present, since the local copy would then collide
	// with it on the very next render (a refusal that breaks host apply and every jail launch).
	Delivered []PackCopy
}

// PackCopy is one configured layer's bare delivery of a name: the pack, the destination it
// composes into, the source it composes from, and that source's content digest. Digest is "" when
// the source cannot be read, which compares unequal to everything.
type PackCopy struct {
	Pack, Dir, Source, Digest string
}

// Adoptions returns every entry at these destinations that yolo did not write, sorted by path.
//
// OWNERSHIP IS PROVED FROM A RECORD OR A MARKER, never inferred from content. Four kinds of entry
// are excluded, and each exclusion is a decision:
//
//   - a path in the COMPOSED record, whichever pack it names: yolo's own output, its to regenerate.
//     Owner-agnostic for ownedHere's reason — the question is "is this yolo's?", never "is this
//     THIS pack's?" (§6a-5).
//   - a path in the LEGACY per-entry record: yolo's own output from before this mechanism. Without
//     this the first apply after an upgrade would migrate every skill yolo had ever delivered into
//     the user's local pack, which is the loudest possible way to get the migration wrong.
//   - a yolo-marked PLUGIN dir: the namespaced shape, proved by its own manifest (tier.go).
//   - a HAND-AUTHORED plugin dir: a plugin is not a skill. Moving one into the local pack's
//     skills/ would re-deliver it under a different namespace and break the component paths its
//     manifest declares, so it is left alone and reported. That is the one place the "yolo owns
//     the directory" claim yields, and it yields to content this kind does not model rather than
//     to content it merely did not write.
//
// A DANGLING SYMLINK is not an adoption either: it is absent content, cleared by the render
// (dangling.go), and archiving or moving a broken link would put a file in the local pack the user
// can find and cannot use. A loose FILE is not an adoption because it is not a skill to any of
// these tools; a dot-entry is not one because the composition never writes one at a destination's
// top level.
func Adoptions(dests []Destination, req ComposeRequest) (adoptions []Adoption, plugins []Result) {
	for _, d := range dests {
		entries, err := os.ReadDir(d.Dir)
		if err != nil {
			continue // a destination nothing has been written to yet
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			path := filepath.Join(d.Dir, name)
			// Stat, not the DirEntry: a symlink to a directory is a legitimate skill (the tools
			// follow them) and an Lstat-shaped IsDir would drop it.
			fi, serr := os.Stat(path)
			if serr != nil || !fi.IsDir() {
				continue
			}
			if req.Composed != nil {
				if _, ok := req.Composed.Owner(path); ok {
					continue
				}
			}
			if req.Legacy != nil {
				if _, ok := req.Legacy.Owner(path); ok {
					continue
				}
			}
			// THE FENCE (docs/reference/pack-system.md, OQ-ST2). It comes before
			// the manifest probe that let `synced` through, and before adoption — which is the
			// position that matters, since adoption is the damage.
			//
			// ⚠ It does NOT come before every skip: the two ownership checks above run first, so
			// a home an EARLIER apply already adopted never reaches here — the tree is in the
			// composed record and is skipped as yolo's own. That population is reached by
			// `ReservedInLocalPack` instead (ST-R), which finds a local-pack skills/ entry carrying
			// a reserved name; a name can only have got there by adoption. Do not "fix" this
			// ordering without reading ST-R: the fence and that report cover two different homes.
			//
			// A reserved child cleared every check below it: `synced` is not dot-prefixed, IS a
			// directory, sits in no ownership record, and carries no manifest AT THIS LEVEL —
			// its manifests are two levels down, one per identity bucket. So it was adopted,
			// moved into the local pack, and composed back byte-identically. That looks like
			// success, and the loss lands on the NEXT upstream sync.
			//
			// Reported rather than skipped silently, and only when NON-EMPTY: a fence nobody is
			// told about is how a user concludes yolo lost their skills. WouldChange is false at
			// every posture — this is a thing yolo declines to touch, not a pending change.
			if d.IsReserved(name) {
				if reservedTreeHasContent(path) {
					// ONE LINE: what the tree is, in the owning pack's words, and that yolo leaves
					// it alone (ST-N2, pack-system.md). The three-part notice it replaces
					// pointed at `claude plugin list`, which on the maintainer's machine said
					// "No plugins installed" about a tree claude.ai's skills sync fills.
					what := d.ReservedNotes[name]
					if what == "" {
						what = "another tool's sync root"
					}
					plugins = append(plugins, Result{
						Name: name, Path: path, Action: ActionReserved,
						Detail:      what + "; yolo leaves it alone",
						WouldChange: false,
					})
				}
				continue
			}
			if IsYoloPluginDir(path) {
				continue
			}
			if _, isPlugin := pluginpack.ManifestPath(path); isPlugin {
				plugins = append(plugins, Result{
					Name: name, Path: path, Action: ActionSkippedUser,
					Detail: "a plugin you authored — yolo composes SKILLS here and does not " +
						"model a plugin's components, so it is left exactly as it is",
					// Left alone at every posture, so never a pending change.
					WouldChange: false,
				})
				continue
			}
			adoptions = append(adoptions, Adoption{Dir: d.Dir, Name: name, Path: path,
				Delivered: deliveredBare(dests, name)})
		}
	}
	sort.Slice(adoptions, func(i, j int) bool { return adoptions[i].Path < adoptions[j].Path })
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Path < plugins[j].Path })
	return adoptions, plugins
}

// deliveredBare is every configured layer that already delivers name bare (undotted, unnamespaced)
// at any destination, with the digest of the content it would compose. Local-pack layers are not
// configured packs and are excluded: their skills are what adoption is moving INTO.
//
// A namespaced layer delivers `<namespace>-<name>`, which cannot collide with a bare name, so
// layerClaims' keys keep it out without a special case. Registration rows have no source directory
// to digest, so they are not claims here; a plugin tree claiming the name compares unequal to a
// skill and so takes the suffix path, the direction that keeps both.
func deliveredBare(dests []Destination, name string) []PackCopy {
	var out []PackCopy
	for _, d := range dests {
		for _, l := range d.Layers {
			if l.Local {
				continue
			}
			for _, c := range layerClaims(l, d.Agent)[name] {
				if c.sourced || c.source == "" {
					continue
				}
				digest, err := treeDigest(c.source)
				if err != nil {
					digest = ""
				}
				out = append(out, PackCopy{Pack: l.Pack, Dir: d.Dir, Source: c.source, Digest: digest})
			}
		}
	}
	return out
}

// MigrateHostSkills moves each adopted entry into the local pack's skills/, so the user's skills
// keep reaching their agents — through the layer model instead of loose per-agent copies. Returns
// one Result per adoption.
//
// MOVE, NOT ARCHIVE (§6a-2). Archiving is safe but it is not a MIGRATION: the skill ends up in a
// timestamped directory nothing reads. Moving it into the pack yolo already composes means the
// same skill reaches EVERY agent on the very next render — which is also the fix for the risk the
// ruling names, since one copy cannot drift per agent. Archiving stays the FALLBACK for anything
// that cannot be moved, so nothing is ever deleted whichever path runs.
//
// THE UNION IS BY CONTENT. Two agents holding byte-identical copies of one name is the measured
// common case (§6a-2), and it is not a collision: the first copy moves, the second is dropped
// silently because it is already there. DIFFERING content under one name is a real conflict and
// gets a suffix, keeping both — the caller warns, naming both sources.
//
// observe computes and writes nothing, which is why the caller can preview a migration it has not
// confirmed. The union/suffix decision is taken against a PLANNED view of the local pack rather
// than the filesystem, so the dry run cannot resolve a name differently from the write: without
// it, observe would see every target absent (nothing having moved yet) and promise `mine` for two
// entries the write would split into `mine` and `mine-from-codex`.
func MigrateHostSkills(adoptions []Adoption, req ComposeRequest, observe bool) ([]Result, error) {
	planned := plannedLocalPack(req.LocalPackSkills)
	var out []Result
	for _, a := range adoptions {
		res := Result{Name: a.Name, Path: a.Path}
		if req.LocalPackSkills == "" {
			// No local pack location: fall back to the archive, which loses nothing but does not
			// preserve behavior. Named as the fallback so the difference is visible.
			res.Action, res.Detail, res.WouldChange = archivedAction(observe),
				skillsArchiveDetail(a.Path, req, observe, "no local pack to move it into"), true
			out = append(out, res)
			continue
		}
		digest, derr := treeDigest(a.Path)
		if derr != nil {
			// Unreadable content cannot be compared, so it cannot be unioned. Archiving it is the
			// fallback the ruling reserves for exactly this, and leaving it in place would let the
			// render compose over content nobody proved anything about.
			res.Action, res.Detail, res.WouldChange = archivedAction(observe),
				skillsArchiveDetail(a.Path, req, observe, "could not read it: "+derr.Error()), true
			out = append(out, res)
			continue
		}
		if pc, ok := identicalPackCopy(a.Delivered, digest); ok {
			// A configured pack already composes these exact bytes, so the local pack must not take a
			// second copy. Where that pack delivers into THIS destination the entry is a redundant
			// duplicate and is removed, as the union is. Where it delivers somewhere else, removing the
			// entry would drop the skill from this agent, so it is archived instead: recoverable, and it
			// is not composed back anywhere.
			if pc.Dir == a.Dir {
				res.Action, res.WouldChange = unionedAction(observe), true
				res.Detail = "an identical copy is already delivered here by pack " + pc.Pack +
					" (" + pc.Source + ")"
				if !observe {
					if err := os.RemoveAll(a.Path); err != nil {
						res.Action, res.Detail, res.WouldChange = ActionRefused, err.Error(), false
					}
				}
			} else {
				res.Action, res.WouldChange = archivedAction(observe), true
				res.Detail = skillsArchiveDetail(a.Path, req, observe, "pack "+pc.Pack+
					" already delivers an identical skill, but to "+pc.Dir+", not here")
			}
			out = append(out, res)
			continue
		}
		// A configured pack delivering DIFFERENT content under this name occupies it for the local
		// pack too, so the copy takes a suffix exactly as it would against a local skill.
		view := planned
		if _, occupied := planned[a.Name]; !occupied && len(a.Delivered) > 0 {
			view = maps.Clone(planned)
			view[a.Name] = a.Delivered[0].Digest
		}
		target, existing, renamed := planLocalPackTarget(view, a.Name, digest, a.Dir)
		dest := filepath.Join(req.LocalPackSkills, target)
		switch {
		case existing:
			// Already in the local pack, byte-identical. The entry here is a redundant per-agent
			// copy — exactly the duplication the ruling is about — so it is simply removed, which
			// is what makes the union silent in the common case.
			// A MIGRATION is a change even though nothing is copied in: the entry leaves the
			// user's agent dir. See Result.WouldChange's last paragraph.
			res.Action, res.WouldChange = unionedAction(observe), true
			res.Detail = "an identical copy is already in your local pack (" + dest + ")"
			if !observe {
				if err := os.RemoveAll(a.Path); err != nil {
					res.Action, res.Detail, res.WouldChange = ActionRefused, err.Error(), false
				}
			}
		case renamed != "" && len(a.Delivered) > 0:
			res.Action, res.WouldChange = renamedAction(observe), true
			res.Detail = "kept BOTH: pack " + a.Delivered[0].Pack + " delivers a DIFFERENT skill named " +
				a.Name + " (" + a.Delivered[0].Source + "), so this one moves to " + dest
			if !observe {
				if err := moveTree(a.Path, dest); err != nil {
					res.Action, res.Detail = archivedAction(observe),
						skillsArchiveDetail(a.Path, req, observe,
							"could not move it into the local pack: "+err.Error())
				}
			}
		case renamed != "":
			res.Action, res.WouldChange = renamedAction(observe), true
			res.Detail = "kept BOTH: " + renamed + " already holds a DIFFERENT skill of this " +
				"name, so this one moves to " + dest
			if !observe {
				if err := moveTree(a.Path, dest); err != nil {
					res.Action, res.Detail = archivedAction(observe),
						skillsArchiveDetail(a.Path, req, observe,
							"could not move it into the local pack: "+err.Error())
				}
			}
		default:
			res.Action, res.WouldChange = movedAction(observe), true
			res.Detail = "moved to " + dest + " — yolo composes it back into every destination"
			if !observe {
				if err := moveTree(a.Path, dest); err != nil {
					// A failed move must not silently become a wholesale overwrite on the render
					// that follows. Archive instead, and report both halves so the user knows
					// which one ran.
					res.Action, res.Detail = archivedAction(observe),
						skillsArchiveDetail(a.Path, req, observe,
							"could not move it into the local pack: "+err.Error())
				}
			}
		}
		planned[target] = digest
		out = append(out, res)
	}
	return out, nil
}

// identicalPackCopy is the first configured delivery whose content equals digest. An empty digest on
// either side is never identical: an unreadable source proves nothing, and the suffix path keeps both.
func identicalPackCopy(delivered []PackCopy, digest string) (PackCopy, bool) {
	if digest == "" {
		return PackCopy{}, false
	}
	for _, pc := range delivered {
		if pc.Digest == digest {
			return pc, true
		}
	}
	return PackCopy{}, false
}

// plannedLocalPack is {skill name → content digest} for the local pack's skills dir, the view
// MigrateHostSkills resolves names against. An unreadable entry gets an empty digest, which
// compares unequal to everything and so is treated as a DIFFERENT skill — the direction that
// keeps both copies.
func plannedLocalPack(dir string) map[string]string {
	out := map[string]string{}
	if dir == "" {
		return out
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if fi, serr := os.Stat(path); serr != nil || !fi.IsDir() {
			continue
		}
		digest, _ := treeDigest(path)
		out[e.Name()] = digest
	}
	return out
}

// planLocalPackTarget decides where one adopted entry lands in the local pack: the name itself
// when it is free, "already there" when an identical copy holds it, or a suffixed name when a
// DIFFERENT skill does. `renamed` is the occupied name a suffix was needed for, so the caller can
// warn naming both sources.
func planLocalPackTarget(planned map[string]string, name, digest, fromDir string) (
	target string, existing bool, renamed string) {
	have, occupied := planned[name]
	switch {
	case !occupied:
		return name, false, ""
	case have == digest && digest != "":
		return name, true, ""
	}
	// A real conflict: two hand-written skills sharing a name. Suffix by the destination the
	// loser came FROM, because that is the fact the user needs to tell the two apart — "which of
	// my agents did this one live in?" — and it is stable across applies, unlike a counter.
	base := name + "-from-" + destinationLabel(fromDir)
	for i, candidate := 2, base; ; i++ {
		if have, occupied := planned[candidate]; !occupied {
			return candidate, false, name
		} else if have == digest && digest != "" {
			return candidate, true, ""
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
}

// destinationLabel names a skills destination the way its user would: the agent whose home it is.
//
// Derived from the PATH rather than from the destination's contributing packs, and that is
// deliberate. The contributing pack list is in config order, so its first entry is whichever pack
// the user happened to list first — `packs: ["sflat","codex"]` would label a `.codex/skills`
// conflict "from-sflat", which is actively misleading. The path is the thing the user typed into
// no config and recognizes on sight.
//
// Scanned from the RIGHT — inward from the skills dir — because that is where the agent's name
// sits and where the path stops being about the agent: leftward lies `/home/<user>`, which every
// destination shares and which labels nothing. Structural segments on the way are dropped, so a
// nested layout still yields a tool name: `.pi/agent/skills` → `pi`, `.config/opencode/skills` →
// `opencode`, `.claude/skills` → `claude`.
func destinationLabel(dir string) string {
	skip := map[string]bool{"skills": true, "agent": true, "config": true, "": true}
	segs := strings.Split(filepath.ToSlash(dir), "/")
	for i := len(segs) - 1; i >= 0; i-- {
		label := strings.TrimPrefix(segs[i], ".")
		if skip[label] {
			continue
		}
		if label != "" {
			return label
		}
	}
	return "your-agent"
}

// skillsArchiveDetail archives a path and returns the detail line, or a refusal.
func skillsArchiveDetail(path string, req ComposeRequest, observe bool, why string) string {
	if observe {
		return "would archive (" + why + ")"
	}
	at, err := archiveComposed(req.ArchiveRoot, req.Stamp, "skills", path, req.Composed)
	if err != nil {
		return "refused: could not archive it: " + err.Error()
	}
	return "archived (" + why + ") → " + at
}

// RenderHostSkills composes every destination wholesale and returns one Result per entry
// considered.
//
// PER DESTINATION rather than per pack, and that is the structural consequence of the ruling: the
// directory's content is the union of every contributing pack's skills, so a per-pack pass would
// have to either leave an earlier pack's stale entry behind (which is what the per-entry retire
// did) or refuse to overwrite it (which is §6a-5).
//
// The order inside one destination is load-bearing:
//
//  1. CLEAR a dangling link standing where a directory has to be, before anything stats the tree.
//  2. WRITE each layer in composition order, so a later layer's same-named skill wins. Overwriting
//     an entry the composed record owns needs no negotiation — it is yolo's own output either way.
//  3. RETIRE what the composed record still names and this composition no longer ships.
//
// Retire LAST, not first: a name that moves from one pack to another between applies must not be
// archived and immediately rewritten, which is what a retire-then-write order produces (an archive
// entry per apply, forever, for a destination that never changed).
//
// A COLLISION IS FATAL BEFORE ANY DESTINATION IS TOUCHED (S1). Checked here rather than only at the
// call site, and for the whole SET rather than per destination, because both alternatives write
// something first: a per-destination check would compose `.claude/skills` and then refuse
// `.codex/skills`, leaving the home half-composed from a pack set the user is about to change. The
// error is what the CLI prints; every collision is in it, so one run names every rename to make.
func RenderHostSkills(dests []Destination, req ComposeRequest, observe bool) ([]Result, error) {
	if cols := Collisions(dests); len(cols) > 0 {
		return nil, CollisionError(cols)
	}
	if !observe {
		if err := sourcedReadinessError(dests); err != nil {
			return nil, err
		}
	}
	var out []Result
	for _, d := range dests {
		res, err := renderDestination(d, req, observe)
		out = append(out, res...)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// CollisionError is the fatal every collision folds into, one per line.
//
// It refuses in OBSERVE posture too, which is not merely consistency: a dry run exists to say what
// the write would do, and what this write would do is refuse. Reporting the collisions and then
// previewing a composition that cannot happen would be the dry run disagreeing with the write.
func CollisionError(cols []Collision) error {
	groups := GroupCollisions(cols)
	msgs := make([]string, 0, len(groups))
	for _, g := range groups {
		msgs = append(msgs, g.Message())
	}
	noun := "skill names are"
	if len(groups) == 1 {
		noun = "skill name is"
	}
	return fmt.Errorf("yolo did not install the skills: %d %s used by more than one pack:\n  %s",
		len(groups), noun, strings.Join(msgs, "\n  "))
}

func renderDestination(d Destination, req ComposeRequest, observe bool) ([]Result, error) {
	out := clearDanglingDirs(d.Dir, d.Dir, observe)
	// The paths yolo owned here BEFORE this apply. Snapshotted because the write loop records as
	// it goes: without it, the second layer to touch a name would see the first layer's brand-new
	// record and archive a copy of content that was never in the user's home.
	preOwned := map[string]bool{}
	if req.Composed != nil {
		for _, p := range req.Composed.EntriesUnder(d.Dir) {
			preOwned[p] = true
		}
	}

	var problems []Result
	unresolved := false
	for _, l := range d.Layers {
		if l.Problem != "" {
			problems = append(problems, Result{Name: l.Pack, Path: d.Dir,
				Action: ActionRefused, Detail: l.Problem})
		}
		unresolved = unresolved || l.Unresolved
	}
	out = append(out, problems...)
	// A destination with an UNRESOLVED layer is left entirely alone — not composed from the rest,
	// and not retired. The whole point of a wholesale render is that the destination's content is a
	// function of the pack set; if one member of that set could not be read, the function has no
	// value and writing a partial answer would archive every other pack's skills there because one
	// pack's `from` was misspelled. The refusal above is the report.
	//
	// This is where the cost of being wrong went UP relative to the per-pack delivery: there, a
	// pack with a bad `from` merely delivered nothing of its own (sourceList's reason).
	if unresolved {
		return out, nil
	}

	// The destination dir is NOT created here. Each layer's delivery creates it if it has content,
	// which is what keeps "a pack that ships no skills leaves NO trace" true — and it has to stay
	// true, because all six shipped agent packs declare a `skills` contribution purely to NAME the
	// destination other packs merge into. Creating it here would put an empty ~/.claude/skills in
	// every home that selects one.
	want := map[string]string{}
	for _, l := range d.Layers {
		l.RegistrationReserved = d.Reserved
		res, err := writeLayer(d.Dir, d.Agent, l, req, preOwned, want, observe)
		out = append(out, res...)
		if err != nil {
			return out, err
		}
	}
	if !req.PackSetComplete {
		// A pack the config still names but that did not resolve contributes no layer, so its
		// skills look like content no pack composes any more — while the AGENT pack that names this
		// destination is still here, so the destination IS composed and the retire would run. See
		// ComposeRequest.PackSetComplete.
		return out, nil
	}
	return append(out, retireComposed(d.Dir, want, req, observe)...), nil
}

// writeLayer writes one pack's contribution into the destination, at the tier it declared, and
// records every path it claimed in `want` so the retire below can tell the composition from the
// residue of an older one.
func writeLayer(dir, agent string, l Layer, req ComposeRequest, preOwned map[string]bool, want map[string]string,
	observe bool) ([]Result, error) {
	pluginDirs := make([]string, 0, len(l.Plugins))
	for _, pl := range l.Plugins {
		pluginDirs = append(pluginDirs, pl.Dir)
	}
	var out []Result
	// A wrapped plugin goes out whole only when its wrapper opted in (Layer.Tier), otherwise as its
	// skills alone. A pack's own skills are always delivered one by one (Deliver below, TierFlat):
	// the tier no longer names anything (docs/reference/pack-system.md PN-D9).
	for _, pl := range l.Plugins {
		res, err := DeliverPlugin(PluginRequest{
			Pack: l.Pack, Namespace: l.Namespace, BareStep: l.BareStep, Plugin: pl, SkillsDir: dir,
			Tier: l.EffectiveTier(agent), Agent: agent, TierInferred: l.InferredTier,
			SignInFormat: l.SignInFormats[pl.Dir],
			Composed:     req.Composed, Legacy: req.Legacy, PreOwned: preOwned, Claimed: want,
			ArchiveRoot: req.ArchiveRoot, Stamp: req.Stamp, Observe: observe,
		})
		out = append(out, res...)
		if err != nil {
			return out, err
		}
	}
	owner := l.Pack
	if l.Generated {
		owner = GeneratedOwner
	}
	registrations, err := writeSourcedRegistrations(dir, l, req, preOwned, want, observe)
	out = append(out, registrations...)
	if err != nil || len(l.Sources) == 0 {
		return out, err
	}
	res, err := Deliver(Request{
		Pack: l.Pack, Namespace: l.Namespace, BareStep: l.BareStep, Owner: owner, Description: l.Description,
		Sources: l.Sources, SkipSources: pluginDirs,
		SkillsDir: dir, Tier: TierFlat,
		Composed: req.Composed, Legacy: req.Legacy, PreOwned: preOwned, Claimed: want,
		ArchiveRoot: req.ArchiveRoot, Stamp: req.Stamp, Observe: observe,
	})
	return append(out, res...), err
}

// retireComposed archives every path the composed record still names under dir that this
// composition no longer ships — but ONLY where the recorded composer is a pack the user still has.
//
// ARCHIVED, never deleted, and UNCONFIRMED: every byte being moved is a byte yolo composed, so there
// is no user content to ask about (the same asymmetry PruneHostBriefings carries), and being wrong
// costs one `mv` back.
//
// THE `stillConfigured` GATE IS WHERE THIS STOPS AND RULING R1 STARTS, and the boundary is not an
// implementation detail — it is the difference between two user actions with two different answers:
//
//   - "the pack I still have stopped shipping this skill" → yolo's own upkeep of a directory it
//     composes. Nothing the user did, nothing to ask about, so it happens silently and is reported.
//   - "I removed a pack from `packs`" → R1: *the user's mental model is "I edited a config list" and
//     the consequence is "files left my real home"*, which is far enough apart that the action has
//     to be named at the moment it happens. That retire rides pruneDroppedPackOutput's confirmation.
//
// Found by running the lifecycle: without the gate this pass reached a dropped pack's skills FIRST
// and archived them unconfirmed, so R1's [y/N] never fired for `skills` at all — the gate was intact,
// the code had simply stopped arriving at it. It applies on BOTH retire paths, not only the prune,
// because a destination the render still visits can hold a dropped pack's entries too: the agent pack
// naming the dir stays while the content pack leaves.
func retireComposed(dir string, want map[string]string, req ComposeRequest, observe bool) []Result {
	if req.Composed == nil {
		return nil
	}
	var out []Result
	for _, path := range req.Composed.EntriesUnder(dir) {
		if _, composed := want[path]; composed {
			continue
		}
		owner, _ := req.Composed.Owner(path)
		if owner != GeneratedOwner && !req.Configured[owner] {
			continue // R1's, not ours — see above
		}
		if _, err := os.Lstat(path); err != nil {
			// The record outlived the path. Bookkeeping only: forget it so the next apply does not
			// report a phantom removal.
			if !observe {
				req.Composed.Forget(path)
			}
			continue
		}
		r := Result{Name: filepath.Base(path), Path: path, Action: archivedAction(observe),
			Detail: "no pack composes it here any more", WouldChange: true}
		if target := danglingLink(path); target != "" {
			// A retiring entry that has become a dangling link is CLEARED, not archived: renaming
			// a broken link into the archive would report "moved to <path>" as though the content
			// were recoverable there, when there is none.
			r.Action = clearedAction(observe)
			r.Detail = "was → " + target + ", which no longer exists — no pack composes it here " +
				"any more and there is nothing to archive"
			if !observe {
				if err := clearLinks([]clearedLink{{Path: path, Target: target}}); err != nil {
					r.Action, r.Detail, r.WouldChange = ActionRefused, err.Error(), false
				} else {
					req.Composed.Forget(path)
				}
			}
			out = append(out, r)
			continue
		}
		if !observe {
			at, err := archiveComposed(req.ArchiveRoot, req.Stamp, "skills", path, req.Composed)
			if err != nil {
				r.Action, r.Detail = ActionRefused, err.Error()
			} else {
				// Forget only AFTER the move: a record dropped for a path still in the home would
				// make the next apply read it as the user's own, which is the one state yolo can
				// never clean up from.
				req.Composed.Forget(path)
				r.Detail += " → " + at
			}
		} else {
			r.Detail += " (would move to the archive)"
		}
		out = append(out, r)
	}
	return out
}

// PruneHostSkills retires the composed output at a destination NO active pack contributes skills
// to any more — the orphan case: generated content left behind with nobody to regenerate it.
//
// It is a separate entry from RenderHostSkills for PruneHostBriefings' reason: a pack DROPPED from
// config never appears in the render loop, so the only way its destination is visited at all is a
// pass that knows the destinations independently of the active set. candidates supplies the packs
// whose destinations to look at (every pack yolo can resolve — embedded plus configured), active
// names the packs whose destinations are legitimate.
//
// A nil active set is REFUSED rather than read as "nothing is active": that reading would retire
// every composed destination on a caller bug, which is the one outcome this file exists to
// prevent. An empty non-nil map is the honest "no packs configured".
//
// req.PackSetComplete is the second guard, for the offline-remote case — see its field comment.
//
// req.Configured is the third: it retires only what a pack the user STILL HAS composed, leaving a
// DROPPED pack's content to ruling R1's confirmed retire (retireComposed's gate comment). The two
// cases do overlap — dropping the only pack that named a destination is both — and R1 wins the
// overlap, which is the direction that cannot surprise anyone.
func PruneHostSkills(candidates []*packload.Pack, active map[string]bool, homeDir string,
	req ComposeRequest, observe bool) ([]Result, error) {
	if active == nil {
		return nil, fmt.Errorf("yolo did not remove old skills, because it could not tell which packs are selected. Run `yolo check`, fix what it reports, then run the command again")
	}
	if !req.PackSetComplete {
		return nil, nil
	}
	var activePacks []*packload.Pack
	for _, p := range candidates {
		if p != nil && active[p.Name] {
			activePacks = append(activePacks, p)
		}
	}
	live := map[string]bool{}
	for _, d := range ComposeHostSkills(activePacks, homeDir) {
		live[d.Dir] = true
	}
	var out []Result
	for _, d := range ComposeHostSkills(candidates, homeDir) {
		if live[d.Dir] {
			continue // still visited by the render, which retires its own residue
		}
		out = append(out, retireComposed(d.Dir, nil, req, observe)...)
	}
	return out, nil
}

// treeDigest is internal/treedigest, kept as a package-local name because it is what this
// package's callers and its tests already say. The body moved to that package on 2026-09-04 so
// the installer-capture store (internal/capture) hashes a tree the same way this one does; these
// tests are the gate that the lift was faithful, so they were not touched. See the treedigest
// package comment for the canonical form and why a symlink is recorded by readlink rather than
// followed.
//
// ITS ONE REMAINING USE HERE IS THE MIGRATION UNION — this function and plannedLocalPack, asking
// "is this adopted skill already in the local pack?" of two of the USER's trees, neither of which
// is materialized by the comparison. That is the identity question treedigest exists for: two
// dotfile-managed copies pointing at DIFFERENT sources are different skills.
//
// The DELIVERY predicate is not this and must never be lifted back onto it — see delivered.go for
// what a delivery preserves and why measuring anything else never converges.
func treeDigest(root string) (string, error) { return treedigest.Of(root) }

// moveTree moves src to dst, creating dst's parent. A rename first (cheap, atomic within a
// filesystem), then copy+remove for the cross-device case — the local pack lives under the config
// dir and a skills dir under the agent's home, which need not be the same filesystem.
//
// The copy happens BEFORE the removal, always: the reverse order loses the user's skill if the
// copy fails, which is the one outcome a MIGRATION may never produce.
func moveTree(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyTree(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

// reservedTreeHasContent reports whether a reserved tree holds anything a user would recognise
// as theirs — the predicate the notice fires on (§4.2).
//
// # It is keyed on CONTENT, and "has an entry" is the wrong test
//
// A sync root's bucket is minted from the user's IDENTITY, so it exists as soon as the feature is
// switched on and is EMPTY until something syncs; beside it sits a zero-byte `.bucket-<uuid>`
// marker (§2.4, measured). Both are entries. A notice keyed on existence would therefore fire for
// every user who has the feature on and nothing synced, forever, about nothing — which is the
// cried-wolf line that teaches a reader to skip yolo's output.
//
// So: dot-prefixed entries are markers and never content, and a child DIRECTORY counts only if it
// holds a non-dot entry of its own. An unreadable dir counts as empty — the notice is a courtesy,
// and failing to stat is not worth a report.
func reservedTreeHasContent(path string) bool {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			// The `.bucket-<uuid>` marker, and any other dotfile the owning tool keeps BESIDE
			// its buckets. Dot-skipping applies at THIS level only: inside a bucket a dot-entry
			// is real content — a synced plugin is exactly a `.claude-plugin/` directory — and
			// skipping it there would go silent on a tree the user does have.
			continue
		}
		if !e.IsDir() {
			return true // a loose file someone put there is content
		}
		inner, err := os.ReadDir(filepath.Join(path, e.Name()))
		if err != nil {
			continue
		}
		if len(inner) > 0 {
			return true // a bucket with anything in it
		}
	}
	return false
}

// ReservedInLocalPack finds the damage the fence arrived too late to prevent: a local-pack skills
// entry whose NAME is a reserved child of some declared destination.
//
// That is a sync root a previous `yolo host apply --assert` adopted — moved out of the user's home
// and composed back byte-identically, so the tree looked right and the loss landed on the owning
// tool's next sync (docs/reference/pack-system.md, ST-R).
//
// # Report only, deliberately
//
// This returns findings and moves nothing. §7 rules the recovery "reports it and offers to put it
// back, and does nothing without being told" — not automatic, because by now the two copies may
// have diverged and yolo cannot know which the user wants; not silent, because the whole defect was
// that it was silent. R1 ships the REPORT half first, which is this function; the offer is not built.
//
// # Why the name is enough, and what it cannot tell
//
// A reserved name is declared by the pack that owns the destination, so an entry carrying that name
// in the local pack can only have got there by adoption — a user does not spontaneously create a
// `skills/synced/` of their own. What this CANNOT tell is whether the sync root has since refilled
// itself: §2.4's regeneration means most users' destination already holds newer content and the
// local copy is a stale fork, but a user who never re-authenticated, or whose organization turned
// Skills off, holds the only copy there is. Those users are indistinguishable from here, which is
// exactly why nothing moves without being told.
func ReservedInLocalPack(dests []Destination, localPackSkills string) []Result {
	if localPackSkills == "" {
		return nil
	}
	entries, err := os.ReadDir(localPackSkills)
	if err != nil {
		return nil
	}
	var out []Result
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(localPackSkills, name)
		if fi, serr := os.Stat(path); serr != nil || !fi.IsDir() {
			continue
		}
		for _, d := range dests {
			if !d.IsReserved(name) {
				continue
			}
			out = append(out, Result{
				Name: name, Path: path, Action: ActionReserved,
				Detail: "this is a sync root a PREVIOUS apply adopted out of " +
					filepath.Join(d.Dir, name) + " — another tool owns that tree, so the copy here " +
					"is a fork that tool stopped updating. yolo now fences the name and will not " +
					"touch it again, but it does not put this back on its own: the two copies may " +
					"have diverged, and only you know which one you want. Check whether that tool " +
					"has already refilled the original; if it has, this copy is stale and can go",
				WouldChange: false,
			})
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
