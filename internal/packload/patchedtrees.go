package packload

// patchedtrees.go is the pack-set half of a PATCHED EXTENSION (docs/reference/pi-extensions.md):
// which patched extensions a selection carries, the OWNING AGENT PACK of each, and the lint that
// says when no list entry names the tree.
//
// A PATCHED EXTENSION IS A Fork WITH AN Into. The patched-fork mode's check, replay, ratchet and
// explicit acts are keyed by an OWNER KEY (patched-forks.md PF-D22), `<pack>/<bin>` for a fork and
// `<pack>/<name>` for an extension, and one implementation serves both; so an extension reaches
// that implementation as the same value a patched fork does, with Bin its name (the last segment
// of `into`), Into its landing, and Owner in place of Base. Nothing that rewrites programs
// (ApplyForks, Forks) ever lists one, because it is not a `program`.
//
// THE OWNING AGENT PACK (PPX-D4) is the selected pack that declares the surface of the
// contributing pack's `config-list` or posture-list entry naming `~/<into>` or a path inside it
// (loadsTree, PPX-D36): the entry that makes the agent load the tree. Compared as a path, so core
// reads none of an agent's grammar. With no such entry there is none, and the agent never loads
// the tree, which LintPatchedTrees says.

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// IsTree reports whether f is a PATCHED EXTENSION (a tree landing at Into), not a fork of a
// program.
func (f Fork) IsTree() bool { return f.Into != "" }

// Label is how a line names f: "fork <key>" for a fork, "extension <key>" for a patched extension.
// Every line of the shared implementation names its subject through here, so a fork's lines stay
// what they were and an extension's say what it is.
func (f Fork) Label() string {
	suffix := ""
	if f.Upstream {
		suffix = " (upstream)" // an upstream build's lines name the fork, and that it is its upstream build
	}
	if f.IsTree() {
		return "extension " + f.SeriesKey() + suffix
	}
	if f.IsPackTree() && f.Checkout != "" {
		return "program " + f.SeriesKey() + " (built from your checkout " + f.Checkout + ")"
	}
	if f.IsPackTree() {
		return "program " + f.SeriesKey() + " (built from its pack's tree)"
	}
	return "fork " + f.SeriesKey() + suffix
}

// ShortLabel is a concise display name for f in live progress panels, heartbeats, and compact
// summaries (BUI-D1). Unlike Label, it omits kind prefixes and long pack paths while keeping
// Upstream visible; Label stays unchanged for trust disclosures and log headers.
func (f Fork) ShortLabel() string {
	suffix := ""
	if f.Upstream {
		suffix = " (upstream)"
	}
	var name string
	switch {
	case f.Bin == "":
		if sk := f.SeriesKey(); sk != "" && sk != "/" {
			name = sk
		} else if k := f.Key(); k != "" && k != "/" {
			name = k
		} else {
			return f.Label()
		}
	case f.IsPackTree() || f.IsTree():
		name = f.Bin
	case f.Pack == "" || f.Pack == f.Bin:
		name = f.Bin
	default:
		name = f.SeriesKey()
	}
	return name + suffix
}

// Thing is what a jail goes without when f has nothing to serve: the program's bin for a fork,
// "extension <key>" for a patched extension.
func (f Fork) Thing() string {
	if f.IsTree() {
		return "extension " + f.SeriesKey()
	}
	return f.Bin
}

// CaptureArg is what `yolo capture` takes to build f now: a fork's bin, an extension's key. An
// upstream build's is the fork's own, which `yolo capture` builds as one under YOLO_SKIP_PATCHES.
func (f Fork) CaptureArg() string {
	if f.IsTree() {
		return f.SeriesKey()
	}
	return f.Bin
}

// HoldPacks are the packs whose `agent_updates` holds f's upstream (PF-D19, PPX-D9): a fork's own
// pack and its base; a patched extension's contributing pack, its owning agent pack, and every
// fork of the owning agent's programs in the selection.
func (f Fork) HoldPacks() []string {
	if f.IsPackTree() {
		return []string{f.Pack} // it forks nothing, so no base holds it
	}
	if !f.IsTree() {
		return []string{f.Pack, f.Base}
	}
	out := []string{f.Pack}
	if f.Owner != "" {
		out = append(out, f.Owner)
	}
	return append(out, f.OwnerForks...)
}

// PatchedTrees lists every BUILT TREE the packs carry — each patched extension and each UNMODIFIED
// one (docs/reference/pi-extension-store-builds.md §4.1, XB-D1), which is a patched extension with no
// series and goes through every reader of this list unchanged — in pack order and then declaration
// order, each with its owning agent pack and where the list entry naming it reaches.
//
// An unmodified extension's value carries what its declaration leaves to defaults, so no reader
// re-derives them: Follow is `head` for a git source that names none (XB-D2), and Build the line its
// tree is built with (packdecl.Contribution.TreeBuild: XB-D3's dependency install for a git source,
// npm's own install for an npm one).
func PatchedTrees(packs []*Pack) []Fork {
	var out []Fork
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.Contributions() {
			if !c.IsBuiltTree() {
				continue
			}
			follow := c.Follow
			if c.IsUnmodifiedExtension() && follow == "" && !packsrc.IsNpmSource(c.Source) {
				follow = "head"
			}
			f := Fork{
				Pack: p.Name, Bin: c.ExtensionName(), Source: c.Source, Build: c.TreeBuild(),
				Produces:    append([]string(nil), c.Produces...),
				BuildCaches: packdecl.CloneBuildCaches(c.BuildCaches),
				Root:        p.Root, Patches: c.Patches, PatchBranch: c.PatchBranch,
				PatchBranchDir:          patchBranchDirOf(p, c.ExtensionName()),
				PatchBranchRepoIdentity: patchBranchRepositoryOf(p, c.ExtensionName()), Follow: follow, TagPrefix: c.TagPrefix,
				Into: c.Into, Fallback: c.Fallback,
				PackBases: forkBaseClosure(packs, p),
			}
			f.Owner, f.ListedInJail, f.ListedAtHost = owningAgentPack(packs, p, c.TreeListEntry())
			if f.Owner != "" {
				for _, fk := range Forks(packs) {
					if fk.Base == f.Owner {
						f.OwnerForks = append(f.OwnerForks, fk.Pack)
					}
				}
			}
			out = append(out, f)
		}
	}
	return out
}

// PatchedForks lists every PATCHED FORK the packs carry — a fork of a program that declares
// `patches`, so its upstream is checked and its series replayed and built (patched-forks.md PF-D1)
// — in pack order and then declaration order, each as Forks returns it. The fork half of the
// background advance's key resolution (docs/reference/pi-extension-store-builds.md XB-D28), beside
// PatchedTrees; a patched extension is a built tree, not a fork of a program, and never listed
// here.
func PatchedForks(packs []*Pack) []Fork {
	var out []Fork
	for _, f := range Forks(packs) {
		if f.Patched() && !f.IsTree() {
			out = append(out, f)
		}
	}
	return out
}

// ListEntry is the list entry f's agent loads its tree through (packdecl.TreeListEntry): `~/<into>`,
// or for an npm source the package inside the npm prefix the tree is. An entry loads the tree when
// it is this or a path inside it, cleaned (loadsTree, PPX-D36), so `~/<into>/` loads it too; the pi
// pack's subagents render still matches only the spelling with no slash, which the guide says.
func (f Fork) ListEntry() string { return packdecl.TreeListEntry(f.Source, f.Into) }

// owningAgentPack is PPX-D4: the selected pack declaring the surface of contributing's list entry
// naming the tree's entry (packdecl.TreeListEntry) or a path inside it (loadsTree) — a
// `config-list` (every notch) or a posture list (its posture's notches) — and whether an entry
// reaches a jail (a `config-list`, or the autonomous posture's) and the host (a `config-list`, or
// the guarded posture's). "" when no entry names the tree, or no selected pack declares the surface
// one names.
func owningAgentPack(packs []*Pack, contributing *Pack, want string) (owner string, inJail, atHost bool) {
	for _, l := range contributing.Decl.ListContributions() {
		if !listAdds(l.Add, want) {
			continue
		}
		key, err := manifest.ParseSurfaceID(l.Surface)
		if err != nil {
			continue
		}
		pack := surfaceOwner(packs, key)
		if pack == "" {
			continue
		}
		if owner == "" {
			owner = pack
		}
		if pack != owner {
			continue
		}
		switch l.Posture {
		case "":
			inJail, atHost = true, true
		case packdecl.PostureAutonomous:
			inJail = true
		case packdecl.PostureGuarded:
			atHost = true
		}
	}
	return owner, inJail, atHost
}

// listAdds reports whether a list body's `add` array holds a string that loads the tree whose own
// entry is want (loadsTree).
func listAdds(add json.RawMessage, want string) bool {
	var entries []any
	if err := json.Unmarshal(add, &entries); err != nil {
		return false
	}
	for _, e := range entries {
		if s, ok := e.(string); ok && loadsTree(s, want) {
			return true
		}
	}
	return false
}

// surfaceOwner is the selected pack that declares the surface key, "" when none does.
func surfaceOwner(packs []*Pack, key manifest.SurfaceKey) string {
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		surfaces, _ := p.Surfaces()
		for _, s := range surfaces {
			if s.Agent == key.Agent && s.Name == key.Name {
				return p.Name
			}
		}
	}
	return ""
}

// LintPatchedTrees is the one lint a patched extension gets at `yolo pack lint` and once at launch
// (PPX-D10, PC-D4): a warning, naming the line to add, for every patched extension of p that no list
// entry in p names, so the tree is built and mounted and no agent loads it. An entry names it when
// it is `~/<into>` or a path inside it (loadsTree): core reads none of an agent's package grammar.
// The list hint (surface and path) is derived from registering slots declared in set; when set
// declares none, only the entry `~/<into>` is named with no agent name or surface path.
func LintPatchedTrees(p *Pack, set []*Pack) []string {
	if p == nil || p.Decl == nil {
		return nil
	}
	hint := registeringListHint(set)
	var out []string
	for _, c := range p.Decl.Contributions() {
		if !c.IsBuiltTree() || c.Into == "" {
			continue
		}
		entry := c.TreeListEntry()
		if listedAnywhere(p, entry) {
			continue
		}
		drop := "drop the extension's own git: entry in the same edit so it does not load twice"
		if c.IsUnmodifiedExtension() {
			drop = "drop the extension's own raw entry in the same edit so it does not load twice — " +
				"or keep that string as the entry's \"fallback\", which takes its place where no " +
				"tree is handed"
		}
		where := `to a "config-list" entry`
		if hint != "" {
			where = fmt.Sprintf("to a list (%s)", hint)
		}
		out = append(out, fmt.Sprintf("pack %s: extension %s/%s is built and mounted at ~/%s, and no "+
			"list entry in the pack names it, so no agent loads it — add %q %s, and %s",
			p.Name, p.Name, c.ExtensionName(), strings.TrimSuffix(c.Into, "/"), entry, where, drop))
	}
	return out
}

func registeringListHint(set []*Pack) string {
	var parts []string
	seen := map[string]bool{}
	add := func(r *packdecl.FilesRegister) {
		if r == nil {
			return
		}
		key := r.Surface + "\x00" + r.Path
		if seen[key] {
			return
		}
		seen[key] = true
		parts = append(parts, fmt.Sprintf(`a "config-list" on %q at %q`, r.Surface, r.Path))
	}
	for _, sp := range set {
		if sp == nil || sp.Decl == nil {
			continue
		}
		for _, s := range sp.Decl.Slots() {
			add(s.Register)
		}
		for _, c := range sp.Decl.Contributions() {
			if c.Kind == packdecl.KindFiles {
				add(c.Register)
			}
		}
	}
	return strings.Join(parts, ", or ")
}

// listedAnywhere reports whether any list body of p adds entry, whatever surface it names.
func listedAnywhere(p *Pack, entry string) bool {
	for _, l := range p.Decl.ListContributions() {
		if listAdds(l.Add, entry) {
			return true
		}
	}
	return false
}

// patchedTreeClaimDetailPrefix opens a PATCHED EXTENSION's footprint claim Detail, which
// Claim.DisclosureSentence keys its sentence on, in place of a plain tree's "read-only tree".
const patchedTreeClaimDetailPrefix = "patched extension build: "

// unmodifiedTreeClaimDetailPrefix opens an UNMODIFIED EXTENSION's claim Detail
// (docs/reference/pi-extension-store-builds.md §4.1): an upstream's code built from source as a patched
// extension's is, with no series.
const unmodifiedTreeClaimDetailPrefix = "unmodified extension build: "

// IsPatchedExtension reports whether c is a PATCHED EXTENSION's claim (PPX-D15).
func (c Claim) IsPatchedExtension() bool {
	return c.Kind == packdecl.KindFiles && strings.HasPrefix(c.Detail, patchedTreeClaimDetailPrefix)
}

// IsBuiltTree reports whether c is a BUILT TREE's claim, patched or unmodified: the `files` claims
// that are review-worthy, which the launch's disclosure routes per claim, as it routes a wrapped
// plugin's code-running claim — an upstream's code, built from source, that the agent loading the
// tree runs.
func (c Claim) IsBuiltTree() bool {
	return c.IsPatchedExtension() ||
		c.Kind == packdecl.KindFiles && strings.HasPrefix(c.Detail, unmodifiedTreeClaimDetailPrefix)
}

// unmodifiedTreeClaimDetail is an unmodified extension's claim Detail: the source as written, the
// follow rule a git source takes, the build line its tree is built with, and the fallback, so two
// extensions that differ in any of them render as two lines.
func unmodifiedTreeClaimDetail(c packdecl.Contribution) string {
	detail := unmodifiedTreeClaimDetailPrefix + c.Source
	if !packsrc.IsNpmSource(c.Source) {
		if a, err := packsrc.Parse(c.Source); err == nil {
			detail += ", following branch " + a.Ref
		}
	}
	detail += ", " + BuildLineQuote(c.TreeBuild())
	if c.Fallback != "" {
		detail += ", falling back to " + c.Fallback + " where no tree is handed"
	}
	return detail
}

// patchedTreeClaimDetail is a patched extension's claim Detail (PPX-D15): the source as written
// (its ref included), the series — its directory, and its patch count and digest when root's series
// reads — the follow rule and the build line, so two extensions that differ in any of them render
// as two lines. The landing is the claim's Target.
func patchedTreeClaimDetail(root string, c packdecl.Contribution) string {
	rule := "following release tags"
	if c.TagPrefix != "" {
		rule = "following release tags (prefix " + c.TagPrefix + ")"
	} else if a, err := packsrc.ParsePatchedSource(c.Source); err == nil && a.Ref != "" {
		rule = "following branch " + a.Ref
	}
	series := "the series in " + c.Patches
	if c.PatchBranch != "" {
		series = "the patch branch " + c.PatchBranch
	} else if s, err := packsrc.ReadSeries(root, c.Patches); err == nil {
		series = fmt.Sprintf("%d %s in %s (series %s)", s.Len(), plural(s.Len(), "patch", "patches"),
			c.Patches, s.ShortDigest())
	}
	build := "no build line"
	if strings.TrimSpace(c.Build) != "" {
		build = BuildLineQuote(c.Build)
	}
	return patchedTreeClaimDetailPrefix + c.Source + " + " + series + ", " + rule + ", " + build
}
