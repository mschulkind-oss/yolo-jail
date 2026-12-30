package packdecl

// fork.go is the vocabulary of a FORK: a `program` delivered `via: "source"`, whose bytes come
// from a pinned source address and one build command instead of a registry or a vendor
// installer (docs/reference/forked-programs-as-packs.md, OQ-FP3 and FP-D5).
//
// A fork is declared as a fork OF a base pack and claims no name of its own (§4.1, OQ-FP5): the
// base keeps the bin, and the selection rewrites a copy of the base's program with the fork's
// delivery (packload.ApplyForks). So this file's rules are about the manifest shape alone. Which
// fields a fork may carry is FP-D6's split, read one field at a time: the fields that say HOW THE
// BYTES ARRIVE are the fork's, and the fields that say WHAT THE PROGRAM DOES once it is there stay
// the base's, where a fork cannot restate them.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// The mechanism's three names, spelled once (the plan's house style): the manifest's
// `via: "source"`, the Install.Kind the jail's installer switches on, and the receipt kind a
// build's store entry is recorded under (entrypoint.ReceiptKindBuild).
const (
	// ViaSource is the `via` a fork declares.
	ViaSource = "source"
	// InstallKindSource is Install.Kind for a program a fork's build delivers, and for a pack-tree
	// program's (packtree.go), which Install.IsPackTree tells apart.
	InstallKindSource = "source"
)

// IsFork reports whether c is a fork's own program contribution: `kind: "program"` with a
// `fork_of`. Such a contribution installs nothing by itself (InstallContributions skips it) and
// claims no agent name; its delivery reaches the base pack's program through the selection's
// rewrite, which leaves `fork_of` off the copy it makes.
func (c Contribution) IsFork() bool {
	return c.Kind == KindProgram && c.ForkOf != ""
}

// forkFields are the four fields a fork adds, for the placement refusal.
func forkFields(c Contribution) []struct {
	name string
	set  bool
} {
	return []struct {
		name string
		set  bool
	}{
		{"fork_of", c.ForkOf != ""},
		{"source", c.Source != ""},
		{"build", c.Build != ""},
		{"produces", c.Produces != nil},
		{"inputs", c.Inputs != nil},
	}
}

// IsPatchedFork reports whether c is a PATCHED FORK's own program contribution: a fork that
// declares `patches` (docs/reference/patched-forks.md PF-D1) or a `patch_branch` in its place (§3.5). Its
// `source` names the upstream, and its bytes are that upstream at a commit with the series
// replayed, or with the patch branch merged.
func (c Contribution) IsPatchedFork() bool {
	return c.IsFork() && (c.Patches != "" || c.PatchBranch != "")
}

// IsPatchedFork reports whether this Install is a patched fork's delivery: a base program the
// fork rewrite gave a fork's build whose fork declares `patches` or a `patch_branch`.
func (in Install) IsPatchedFork() bool {
	return in.Kind == InstallKindSource && (in.Patches != "" || in.PatchBranch != "")
}

// patchedForkFields are the two fields a PATCHED fork adds to a fork's four, for the placement
// refusal: on anything but a fork they are read by no consumer.
func patchedForkFields(c Contribution) []struct {
	name string
	set  bool
} {
	return []struct {
		name string
		set  bool
	}{
		{"patches", c.Patches != ""},
		{"follow", c.Follow != "" || c.FollowSet},
		{"tag_prefix", c.TagPrefix != "" || c.TagPrefixSet},
		{"patch_branch", c.PatchBranch != ""},
	}
}

// forkFieldPlacementProblems refuses the four fork fields anywhere but a `program` delivered
// `via: "source"`, in `update`'s position and for its reason: on any other kind, or beside any
// other via, no consumer reads them, so accepting them would be a declaration that silently
// does nothing. The reverse — `via: "source"` without them — is forkProblems' required-field
// check. A patched fork's two fields, `patches` and `follow`, are refused in the same place with
// the declaration that does read them named.
//
// A PATCHED EXTENSION is the one other placement (docs/reference/pi-extensions.md §4, PPX-D1):
// `source`, `build`, `produces`, `patches` and `follow` on `files` beside `patches`, which
// patchedExtensionProblems validates, refusing `fork_of` there by name. A `files` contribution
// with any of them and no `patches` is refused here, with this message unchanged.
func forkFieldPlacementProblems(label string, c Contribution) []string {
	if c.Kind == KindProgram && c.Via == ViaSource {
		return nil
	}
	if c.IsBuiltTree() {
		return nil
	}
	var problems []string
	for _, f := range patchedForkFields(c) {
		if !f.set {
			continue
		}
		on := fmt.Sprintf("kind %q does not take %q", c.Kind, f.name)
		if c.Kind == KindProgram {
			on = fmt.Sprintf("a program delivered via %q does not take %q", c.Via, f.name)
		}
		problems = append(problems, fmt.Sprintf(
			"%s: %s — it is part of a PATCHED FORK's delivery (a patch series replayed onto an "+
				"upstream and built in a capture jail), which only a \"program\" with via %q, "+
				"\"fork_of\" and \"patches\" declares; no consumer reads it here",
			label, on, ViaSource))
	}
	for _, f := range forkFields(c) {
		if !f.set || (f.name == "source" && c.IsSourcedSkill()) {
			continue
		}
		// `build` and `inputs` are PACK-TREE program fields too (packtree.go): a pack-tree program
		// runs its one build line in its own source directory and may scope which paths trigger a
		// rebuild, so no fork field is refused on it but the remaining ones.
		readers := fmt.Sprintf("via %q", ViaSource)
		if f.name == "build" || f.name == "inputs" {
			readers = fmt.Sprintf("via %q or %q", ViaSource, ViaPack)
			if c.Kind == KindProgram && c.Via == ViaPack {
				continue
			}
		}
		if c.Kind == KindProgram {
			problems = append(problems, fmt.Sprintf(
				"%s: only a \"program\" with %s takes %q — it is part of a FORK's delivery "+
					"(a pinned source address built in a capture jail); this program is delivered "+
					"via %q, which reads none of it", label, readers, f.name, c.Via))
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take %q — it is part of a FORK's delivery, which only a "+
				"\"program\" with %s declares; no consumer reads it on this kind",
			label, c.Kind, f.name, readers))
	}
	return problems
}

// forkBaseField is one program field a fork may not carry, with why it is the base's.
type forkBaseField struct {
	name, why string
	set       bool
}

// forkBaseFields are the program fields refused on a fork (FP-D6). Each is either another via's
// delivery field, which a source build has no use for, or a fact about what the program DOES,
// which the base pack declares and keeps: restating it on the fork would give one program two
// declarations of it, and the rewrite keeps the base's either way.
func forkBaseFields(c Contribution) []forkBaseField {
	const base = "it is the base pack's to declare — the fork supplies the program's bytes and " +
		"the base keeps everything else"
	return []forkBaseField{
		{"package", "it names an npm package, and a fork's bytes come from its build", c.Package != ""},
		{"url", "it names a vendor installer, and a fork's bytes come from its build", c.URL != ""},
		{"flags", "they are npm install flags, and a fork is not installed by npm", c.Flags != nil},
		{"update", "a self-update verb would replace the pinned build with the vendor's release, and " +
			"a fork that drifts from its lock is reported, never silently refreshed", c.Update != nil},
		{"versions_dir", "it is where a vendor installer keeps its releases, which a build has none of",
			c.VersionsDir != ""},
		{"installer_env", "it is the environment of a vendor installer, and a fork's bytes come from its build",
			c.InstallerEnv != nil},
		{"install_hints", "a host package manager's package is the UPSTREAM program, which a " +
			"`yolo check-deps` remedy would then install in the fork's place", c.InstallHints != nil},
		{"model_catalog", "its entries name files inside an npm package's directory, and a fork " +
			"installs no npm package", c.ModelCatalog != nil},
		{"refresh", base, c.Refresh != nil},
		{"probe_args", base, c.ProbeArgs != nil},
		{"herdr_agent", base, c.HerdrAgent != nil},
		{"resume_args", base, c.ResumeArgs != nil},
		{"temp_caches", base, c.TempCaches != nil},
		{"sandbox_tmpdir_env", base, c.SandboxTmpdirEnv != nil},
		{"provider_sets", base, c.ProviderSets},
		{"capabilities", base, c.Capabilities != nil},
		{"protocols", base, c.Protocols != nil},
		{"platform_switches", base, c.PlatformSwitches != nil},
		{"platform_regions", base, c.PlatformRegions != nil},
		{"unlisted_background_models", base, c.UnlistedBackgroundModels},
		{"exact_menu_refuses", base, c.ExactMenuRefuses != nil},
		{"agent_files", base, c.AgentFiles != nil},
		{"needs_model_list", base, c.NeedsModelList != nil},
		{"built_in_providers", base, c.BuiltInProviders != nil},
	}
}

// forkProblems validates a `program` delivered `via: "source"`: the four fork fields required and
// well-formed, and every program field that is not the fork's refused by name. `platforms` (where
// the fork builds) and `node_floor` (the Node its entrypoint needs) are the two it may add.
func forkProblems(label string, c Contribution) []string {
	var problems []string
	for _, f := range forkBaseFields(c) {
		if f.set {
			problems = append(problems, fmt.Sprintf("%s: a fork (via %q) does not take %q — %s",
				label, ViaSource, f.name, f.why))
		}
	}
	switch {
	case c.ForkOf == "":
		problems = append(problems, label+": a fork (via \"source\") needs \"fork_of\" — the pack "+
			"whose program it builds; the base keeps the name, and the fork supplies the bytes")
	case !ValidPackName(c.ForkOf):
		problems = append(problems, fmt.Sprintf("%s.fork_of: %q is not a pack name — a bare name, "+
			"with no \"/\", \":\", \"=\" or \"..\"", label, c.ForkOf))
	}
	if c.Source == "" {
		problems = append(problems, label+": a fork (via \"source\") needs \"source\" — a git "+
			"address pinned by ref, e.g. git+https://github.com/you/fork?ref=main")
	} else if c.IsPatchedFork() {
		if why := PatchedSourceProblem(c.Source); why != "" {
			problems = append(problems, fmt.Sprintf("%s.source %q: %s", label, c.Source, why))
		}
	} else if why := ForkSourceProblem(c.Source); why != "" {
		problems = append(problems, fmt.Sprintf("%s.source %q: %s", label, c.Source, why))
	}
	switch {
	case strings.TrimSpace(c.Build) == "":
		problems = append(problems, label+": a fork (via \"source\") needs \"build\" — one command "+
			"line, run by bash in the checked-out source with the capture jail's home as HOME")
	case strings.ContainsAny(c.Build, "\r\n\x00"):
		problems = append(problems, label+".build: must be ONE command line — a newline makes it "+
			"a script, which belongs in the fork's repository where the command can call it")
	}
	problems = append(problems, producesProblems(label, c.Bin, c.Produces)...)
	problems = append(problems, inputPathProblems(label+".inputs", c.Inputs)...)
	problems = append(problems, patchedForkProblems(label, c)...)
	return problems
}

// maxForkInputs caps a fork's `inputs`: they are the paths a build reads, and a list this long is a
// whole tree named one entry at a time.
const maxForkInputs = 64

// inputPathProblems validates each entry of a fork's inputs: a clean path relative to the source
// root, not the root itself, with no repeats, and at most maxForkInputs entries.
func inputPathProblems(field string, inputs []string) []string {
	if len(inputs) > maxForkInputs {
		return []string{fmt.Sprintf("%s: at most %d paths, got %d", field, maxForkInputs, len(inputs))}
	}
	var problems []string
	seen := map[string]int{}
	for i, p := range inputs {
		entry := fmt.Sprintf("%s[%d]", field, i)
		hasDotDot := false
		for _, seg := range strings.Split(p, "/") {
			if seg == ".." {
				hasDotDot = true
			}
		}
		switch {
		case p == "":
			problems = append(problems, entry+": is empty — name a path relative to the source root")
		case p == ".":
			problems = append(problems, entry+`: "." names the source root; list the paths the build reads`)
		case strings.HasPrefix(p, "/"):
			problems = append(problems, fmt.Sprintf("%s: must be relative to the source root, not absolute (%s)", entry, p))
		case strings.Contains(p, `\`):
			problems = append(problems, fmt.Sprintf(`%s: must use "/" as the separator (%s)`, entry, p))
		case hasDotDot:
			problems = append(problems, fmt.Sprintf(`%s: must not contain ".." (%s)`, entry, p))
		case path.Clean(p) != p:
			problems = append(problems, fmt.Sprintf("%s: %q must be a clean path (no ./, //, or trailing /)", entry, p))
		default:
			if first, dup := seen[p]; dup {
				problems = append(problems, fmt.Sprintf("%s: %q is already listed at [%d]", entry, p, first))
				continue
			}
			seen[p] = i
		}
	}
	return problems
}

// patchedForkProblems validates a fork's `patches` and `follow` statically
// (docs/reference/patched-forks.md §3.1, PF-D1 to PF-D3): the series directory is a clean
// pack-relative path, `follow` is in its grammar and only beside `patches`, and a patched fork's
// ref is not `HEAD`. What the directory holds is read at each check, never here, so a broken
// series is the fork's reason at launch rather than a pack this build refuses to load.
func retiredFollowProblem(label string) string {
	return fmt.Sprintf("%s.follow: \"follow\" is retired; remove it. Omit ?ref= "+
		"(optionally with tag_prefix) to follow release tags, or use ?ref=<branch> to follow a branch", label)
}

func patchedForkProblems(label string, c Contribution) []string {
	var problems []string
	if c.Follow != "" && !c.FollowSet {
		problems = append(problems, retiredFollowProblem(label))
	}
	if (c.TagPrefix != "" || c.TagPrefixSet) && c.Patches == "" && c.PatchBranch == "" {
		problems = append(problems, fmt.Sprintf("%s.tag_prefix: valid only on a patched contribution; add patches/patch_branch or remove tag_prefix", label))
	}
	if c.TagPrefix != "" || c.TagPrefixSet {
		if _, err := packsrc.ParseTagPrefix(c.TagPrefix); err != nil {
			problems = append(problems, fmt.Sprintf("%s.tag_prefix: %v", label, err))
		}
		if a, err := packsrc.ParsePatchedSource(c.Source); err == nil && a.Ref != "" {
			problems = append(problems, fmt.Sprintf("%s.tag_prefix: cannot be combined with source ?ref=%s; "+
				"remove ?ref= to follow release tags, or remove tag_prefix", label, a.Ref))
		}
	}
	if c.PatchBranch != "" {
		problems = append(problems, patchBranchProblems(label, c.PatchBranch)...)
	}
	if c.Patches == "" && c.PatchBranch == "" {
		return problems
	}
	if c.Patches != "" {
		if why := PatchesDirProblem(c.Patches); why != "" {
			problems = append(problems, fmt.Sprintf("%s.patches %q: %s", label, c.Patches, why))
		}
	}
	if a, err := packsrc.ParsePatchedSource(c.Source); err == nil && a.Ref == "HEAD" {
		problems = append(problems, fmt.Sprintf("%s.source %q: a patched fork's ?ref= names a branch "+
			"to follow, or a tag or a full commit to hold at, and HEAD is none of them — it moves "+
			"with its branch whenever yolo fetches the pack's repository, so it would read as held while it "+
			"moves; name the branch (?ref=main), a tag or a full commit", label, c.Source))
	}
	return problems
}

// patchBranchProblems validates a `patch_branch` statically (docs/reference/patched-forks.md §3.5): a git
// repository — a path relative to the pack's own directory (`../..?ref=patches`, packsrc.ParseFrom), a
// git+file:// address or a URL — with a `?ref=` naming the branch to merge, and never `HEAD`, which moves
// with whatever the repository has checked out. The manifest knows no directory, so a relative path's
// climb is bounded where the pack's directory is known (lint, and every check); the commit graph it
// names is fetched and asked about at each check, never here.
func patchBranchProblems(label, patchBranch string) []string {
	const example = "a patch branch is the repository and branch whose commits are merged against the upstream: " +
		"../..?ref=patches for the repository the pack lives in, or git+https://github.com/you/pi?ref=patches"
	a, err := packsrc.ParseFrom(patchBranch, "")
	switch {
	case err != nil:
		return []string{fmt.Sprintf("%s.patch_branch %q: %s — %s", label, patchBranch, err.Error(), example)}
	case a.Kind != packsrc.KindGit:
		return []string{fmt.Sprintf("%s.patch_branch %q: a patch branch is a REVISION, and a file:// directory has "+
			"none to merge — %s", label, patchBranch, example)}
	}
	if a.Ref == "HEAD" {
		return []string{fmt.Sprintf("%s.patch_branch %q: ?ref=HEAD is whatever the repository has checked "+
			"out, not a branch — name the branch (?ref=patches), or a full commit to hold at",
			label, patchBranch)}
	}
	if a.Path != "" {
		return []string{fmt.Sprintf("%s.patch_branch %q: a patch branch is merged as a whole repository, so it names "+
			"no //%s — the subdirectory the build runs in is the upstream \"source\"'s; drop it from the patch branch",
			label, patchBranch, a.Path)}
	}
	return nil
}

// validatePatchBranchOrSeries refuses one contribution naming both `patch_branch` and `patches` (PF-D87, under
// OQ-PFK6): the two answer one question, what is applied to the upstream, in two ways, and a
// contribution that names both says two things about one OWNER KEY (PF-D22). Refused here, at the
// pack's decode, before any check fetches either. Two contributions of one pack, one with each,
// are two owner keys and fine.
func (m *Manifest) validatePatchBranchOrSeries() []string {
	pack := m.Name
	if pack == "" {
		pack = "<pack>"
	}
	var problems []string
	for i, c := range m.Contributes {
		if c.PatchBranch == "" || c.Patches == "" {
			continue
		}
		name := c.Bin
		if c.Kind == KindFiles {
			name = ExtensionName(c.Into)
		}
		problems = append(problems, fmt.Sprintf("contributes[%d]: names both \"patches\" (%q) and "+
			"\"patch_branch\" (%q) for the owner key %s/%s — one entry takes one of them, and both "+
			"is a conflict: keep \"patch_branch\" to merge a branch whose history includes the upstream's, or "+
			"keep \"patches\" to replay a `git format-patch` series, and delete the other",
			i, c.Patches, c.PatchBranch, pack, name))
	}
	return problems
}

// PatchesDirProblem says why p cannot name a patched fork's series directory, or "": it must be a
// clean path relative to the fork pack's root, inside it, and not the root itself. The same
// directory is read at every check (packsrc.ReadSeries), which also refuses a link anywhere on
// the way to it; this is the half that needs no file system.
func PatchesDirProblem(p string) string {
	switch {
	case strings.HasPrefix(p, "/"):
		return "must be relative to the pack's root, not absolute"
	case strings.Contains(p, "\\"):
		return "must use \"/\" as its separator"
	case p == ".":
		return "names the pack's root itself — the series is a directory of its own inside the " +
			"pack, e.g. \"patches\""
	case path.Clean(p) != p:
		return "must be a clean path (no ./, //, or trailing /)"
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "must stay inside the pack (no \"..\")"
		}
	}
	return ""
}

// PatchedSourceProblem validates the source grammar unique to patched contributions, where an
// omitted ref means repository-global stable release tags.
func PatchedSourceProblem(source string) string {
	a, err := packsrc.ParsePatchedSource(source)
	if err != nil {
		return err.Error()
	}
	if a.Kind != packsrc.KindGit {
		return "a fork builds a REVISION, and a patched extension builds a git revision — name a git repository"
	}
	return ""
}

// ForkSourceProblem says why a fork's `source` cannot key a build, or "" when it can: it must
// parse as a pack source address (packsrc.Parse, so the grammar is the one `packs` entries use)
// AND be a git transport. A `file://` directory is refused because a directory has no revision,
// and the store keys a fork entry on the revision it was built at (§6) — `git+file://` names a
// local REPOSITORY, which does have one.
func ForkSourceProblem(source string) string {
	a, err := packsrc.Parse(source)
	if err != nil {
		return err.Error()
	}
	if a.Kind != packsrc.KindGit {
		return "a fork builds a REVISION, and a file:// directory has none to pin or key a build " +
			"on — name a git repository (git+https://…, git+ssh://…, or git+file:// for a local " +
			"one) with ?ref="
	}
	return ""
}

// producesProblems validates `produces`: at least one entry, each a clean home-relative path
// strictly inside one of the program surfaces a capture walks (paths.InstalledProgramSurfaces),
// no duplicates, and one of them the program itself at `<surface>/bin/<bin>` on a surface whose
// bin directory is on PATH (paths.HomeSurfaces).
func producesProblems(label, bin string, produces []string) []string {
	field := label + ".produces"
	if len(produces) == 0 {
		return []string{label + ": a fork (via \"source\") needs \"produces\" — the home-relative " +
			"paths its build must leave, one of them the program at " + forkProgramExample(bin)}
	}
	var problems []string
	seen := map[string]int{}
	for i, p := range produces {
		entry := fmt.Sprintf("%s[%d]", field, i)
		before := len(problems)
		problems = appendPathProblems(problems, entry, p)
		if len(problems) > before {
			continue
		}
		if p == "" || path.Clean(p) != p || p == "." {
			problems = append(problems, fmt.Sprintf("%s: %q must be a clean home-relative path "+
				"(no ./, //, or trailing /)", entry, p))
			continue
		}
		if first, dup := seen[p]; dup {
			problems = append(problems, fmt.Sprintf("%s: %q is already listed at [%d]", entry, p, first))
			continue
		}
		seen[p] = i
		if why := underProgramSurface(p); why != "" {
			problems = append(problems, fmt.Sprintf("%s: %q %s", entry, p, why))
		}
	}
	if len(problems) == 0 && ForkProgramPath(bin, produces) == "" {
		problems = append(problems, fmt.Sprintf("%s: none of the entries is the program itself — "+
			"one must be %s, a program directory's bin directory on PATH, or the build leaves nothing a "+
			"launcher can run", field, forkProgramExample(bin)))
	}
	return problems
}

// underProgramSurface says why p is not strictly inside a program surface, or "".
//
// THE SURFACES ARE CAPTURE'S (paths.InstalledProgramSurfaces), because a build's result is what
// the capture driver moves out of them: a path anywhere else is not in the delta, so a build that
// left it would be refused as missing its outputs every time. A surface's ROOT is refused too —
// it exists before any build runs, so it is never in the delta either.
func underProgramSurface(p string) string {
	var roots []string
	for _, s := range paths.InstalledProgramSurfaces() {
		rel := filepath.ToSlash(s.HomeRel)
		roots = append(roots, rel)
		if p == rel {
			return "names a whole program directory, which exists before the build runs and is " +
				"never in its result — name what the build puts inside it"
		}
		if strings.HasPrefix(p, rel+"/") {
			return ""
		}
	}
	return "is not inside a program directory (" + strings.Join(roots, ", ") + ") — a build's " +
		"result is what it leaves there, and nothing outside them is captured"
}

// ForkProgramPath returns the entry of produces that is the program itself — `<surface>/bin/<bin>`
// on a surface whose bin directory is on the jail's PATH — or "" when none is. The source
// launcher execs it and the catalog accounts for it, so both read it from here.
func ForkProgramPath(bin string, produces []string) string {
	if bin == "" {
		return ""
	}
	for _, p := range produces {
		for _, s := range paths.HomeSurfaces() {
			if p == filepath.ToSlash(filepath.Join(s.HomeRel, "bin", bin)) {
				return p
			}
		}
	}
	return ""
}

// ProgramPath is ForkProgramPath for this Install: the home-relative path of the program a fork's
// build leaves — or a pack-tree program's, whose synthesized Produces put its link first
// (PackTreeProduces) — "" for any program built from no source.
func (in Install) ProgramPath() string {
	if in.Kind != InstallKindSource {
		return ""
	}
	return ForkProgramPath(in.Bin, in.Produces)
}

// ForkRecipe is a fork build's RECIPE HASH (docs/reference/forked-programs-as-packs.md,
// "Build receipt identity and selection", FP-D8): the
// sha256, in hex, of a canonical form of everything besides the revision that could change the
// bytes a build leaves — its command line, the paths it must leave, and the source subdirectory it
// runs in. Editing any of them is a different recipe, so an entry built from the old one is a miss.
//
// THE CANONICAL FORM is the JSON array [build, sorted produces, subdir]: JSON so no separator can
// be spelled inside a value, and produces sorted because their order changes nothing the build does.
// The toolchain is deliberately not in it (OQ-FP2): it is recorded on the receipt instead.
//
// THE INPUTS are the source paths the build reads (`inputs`, inputsProblems). They are a field of
// the recipe only when there are some: the canonical array gains one trailing element, the sorted
// inputs, so a fork that declares none keeps the recipe it had before the field existed.
func ForkRecipe(build string, produces []string, subdir string, inputs []string) string {
	sorted := append([]string(nil), produces...)
	sort.Strings(sorted)
	return recipeHash(inputs, []any{build, sorted, subdir})
}

// recipeHash is the sha256, in hex, of the canonical JSON array fixed, followed by the sorted inputs
// when there are any.
func recipeHash(inputs []string, fixed []any) string {
	if len(inputs) > 0 {
		sorted := append([]string(nil), inputs...)
		sort.Strings(sorted)
		fixed = append(fixed, sorted)
	}
	canonical, _ := json.Marshal(fixed)
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// PatchedForkRecipe is a PATCHED fork build's recipe hash (docs/reference/patched-forks.md §6.3,
// PF-D7): ForkRecipe's canonical array with the series digest appended, [build, sorted produces,
// subdir, series digest]. A patched build's bytes are the upstream commit with the series
// replayed, so two series must never share an entry, and the series digest is the one input
// besides the commit that says which. A plain fork's recipe is ForkRecipe's, byte for byte as it
// was before this mode existed, so no entry a plain fork built stops hitting
// (TestAPlainForkRecipeIsByteForByteWhatItWas).
func PatchedForkRecipe(build string, produces []string, subdir, series string, inputs []string) string {
	sorted := append([]string(nil), produces...)
	sort.Strings(sorted)
	return recipeHash(inputs, []any{build, sorted, subdir, series})
}

// ForkSourceRecipe is ForkRecipe for a fork's declaration as the manifest spells it: the source
// subdirectory is read off the source address (the `//sub` of a pack address), so every reader —
// the build act that records a build, the jail launch and the host floor that ask for one — keys a
// build on one spelling of the same three facts.
func ForkSourceRecipe(source, build string, produces, inputs []string) string {
	sub := ""
	if a, err := packsrc.ParsePatchedSource(source); err == nil {
		sub = a.Path
	}
	return ForkRecipe(build, produces, sub, inputs)
}

// SourceRecipe is ForkSourceRecipe for this Install's fork delivery, "" for a program that is not
// a fork's — and "" for a PATCHED fork's, whose recipe also needs the series digest no manifest
// carries (the series is read at each check, never at selection): its readers ask
// PatchedSourceRecipe with the digest of the series they read, or read the good build's recipe.
// "" matches no build a store holds, so a reader that missed the patched arm finds nothing to
// serve rather than a plain fork's build of the unpatched upstream.
func (in Install) SourceRecipe() string {
	// A PACK-TREE program has no fork recipe either: its recipe is PackTreeRecipe, and a fork's
	// reader that asked this one must find nothing to serve.
	if in.Kind != InstallKindSource || in.IsPackTree() || in.Patches != "" || in.PatchBranch != "" {
		return ""
	}
	return ForkSourceRecipe(in.Source, in.Build, in.Produces, in.Inputs)
}

// PatchedSourceRecipe is PatchedForkRecipe for this Install's patched-fork delivery and the given
// series digest, "" for a program that is not a patched fork's.
func (in Install) PatchedSourceRecipe(series string) string {
	if !in.IsPatchedFork() {
		return ""
	}
	return ForkSourcePatchedRecipe(in.Source, in.Build, in.Produces, series, in.Inputs)
}

// ForkSourcePatchedRecipe is PatchedForkRecipe for a patched fork's declaration as the manifest
// spells it, the subdirectory read off the source address as ForkSourceRecipe reads it.
func ForkSourcePatchedRecipe(source, build string, produces []string, series string, inputs []string) string {
	sub := ""
	if a, err := packsrc.ParsePatchedSource(source); err == nil {
		sub = a.Path
	}
	return PatchedForkRecipe(build, produces, sub, series, inputs)
}

// forkProgramExample renders the accepted program paths for a message.
func forkProgramExample(bin string) string {
	if bin == "" {
		bin = "<bin>"
	}
	var alts []string
	for _, s := range paths.HomeSurfaces() {
		alts = append(alts, filepath.ToSlash(filepath.Join(s.HomeRel, "bin", bin)))
	}
	return strings.Join(alts, " or ")
}
