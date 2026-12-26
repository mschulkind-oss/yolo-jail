package config

// packs.go implements the `packs` config key: agent-configuration packs, fetched
// host-side and staged into the jail.
//
// SCOPE, and it is the whole security model of the feature: `packs` is USER-SCOPE
// ONLY, read from paths.UserConfigPath() DIRECTLY rather than from the merged
// config. Workspace scope is therefore inexpressible by construction — not
// validated-against, which is a weaker guarantee that has to be maintained
// correctly forever.
//
// The reason is the same one that retired host_claude_files: a workspace config
// travels with the repo and is agent-editable, so it must not be able to name
// content that enters the jail. A pack can carry skills and briefing prose an agent
// then follows, and (later) surface fragments; that is influence a committed,
// agent-writable file may not have. This mirrors LoadHostFiles' source-bearing half
// exactly (hostfiles.go), which is the only shape of this boundary that has held
// here.
//
// A repo that wants to configure its own agents does not need this key: it already
// has a git repo and can lay out whatever it likes in the workspace. Packs solve
// cross-machine, cross-person distribution, which is inherently user-level. That
// ruling is why there is no workspace half, no `pack_requests`, and no approval
// verb to promote one.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	_ "github.com/mschulkind-oss/yolo-jail/internal/packreg" // registers the embedded packs with packload
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/slug"
)

// packsKey is the top-level config key.
const packsKey = "packs"

// NoPacksMessage / NoPacksGuidance are the empty-packs notice, shared by the two
// surfaces that report it: the launch-time warning (internal/cli/run) and the
// `yolo check` Packs section (internal/cli/check). It lives HERE, next to LoadPacks,
// because check cannot import the run pipeline — the dependency only ever goes the
// other way — and a copy in each was free to drift in wording with no test noticing.
// Both already import this package to load the packs it describes.
//
// NoPacksMessage carries NO trailing period so a `yolo check` badge can use it
// verbatim (no badge line in the reporter ends in one), while the launch notice, which
// is prose, appends one. That is the whole reason the punctuation is not baked in.
const (
	NoPacksMessage  = "No packs are configured, so this jail has no coding agent"
	NoPacksGuidance = "Each agent comes in a pack. To add one, run `yolo pack add claude` on the host. " +
		"`yolo pack --help` lists the other ways."
)

// knownPackKeys is the accepted key set of the object form.
var knownPackKeys = set(
	"source", "name", "only", "exclude",
)

// PackEntry is one validated `packs` entry, lowered from either the string (sugar)
// or object form.
//
// The json tags define the YOLO_PACKS wire form (see MarshalPacks): the host CLI
// resolves entries and hands them to the entrypoint through that env var, so the
// entrypoint never re-reads config — the same contract YOLO_HOST_FILES uses, and
// the reason the in-jail side cannot widen the set.
//
// A PACK APPLIES TO THE WHOLE JAIL. There used to be a per-entry `agents` filter
// ("stage this pack only for claude"), and it is gone: it presumed a fixed, known
// agent list, which is the assumption the pack model deletes — a pack that installs
// an agent is just a pack, and nothing in this machinery knows what an agent is.
// The filter was also redundant with where filtering actually happens: staging is
// per-agent at the DELIVERY end (jailcontent.PrepareSkills layers every pack's skills/
// into each agent that has a skills dir), so the config-side filter was a second,
// weaker copy of a decision already made downstream.
type PackEntry struct {
	// Subdir relocates the source root; Skills selects modern candidate names.
	// Origin identifies the authored config item for scoped selection diagnostics.
	Subdir       string                  `json:"subdir,omitempty"`
	Skills       *packsrc.SkillSelection `json:"skills,omitempty"`
	ConfigOrigin string                  `json:"configOrigin,omitempty"`
	// Source is the pack address. Always set, and always ABSOLUTE: either a `file://`
	// URL (a local path, the only form phase 0 fetches) or a `git+<transport>://` URL.
	// A config may write a local pack as a plain path — `~/dotfiles/packs/mine` or
	// `/opt/packs/mine` — and lowerPackSource normalizes it to the file:// form
	// before this field is set, so no consumer sees a bare path or a `~`
	// (localPackAddress has the reasoning).
	Source string `json:"source"`

	// Name is the author-facing pack handle. A qualified handle remains distinct from
	// the source tree and from Slug, which is the filesystem staging identity.
	Name string `json:"name"`

	// SourceID identifies the named source (or direct git repository) that produced this
	// entry. LocalPath is the expanded address path; PhysicalPath is its symlink-resolved
	// identity. Neither replaces the authored handle or lock address.
	SourceID     string `json:"sourceID,omitempty"`
	LocalPath    string `json:"-"`
	PhysicalPath string `json:"-"`

	// EmbeddedName is the shipped pack identity behind an explicit yolo/<name> handle.
	EmbeddedName string `json:"embeddedName,omitempty"`

	// Namespace, NamespaceOwner and Landing name the pack for agents
	// (docs/reference/pack-system.md#pack-namespace, #delivered-names; packsrc.PackReference has each one's meaning).
	// Empty for a shipped pack, a legacy JSONC entry and the conventional local pack, all of
	// which deliver under their own names as they always have.
	Namespace      string `json:"namespace,omitempty"`
	NamespaceOwner string `json:"namespaceOwner,omitempty"`
	Landing        string `json:"landing,omitempty"`
	// KeepNamesStep is packsrc.PackReference.KeepNamesStep: set when Namespace is the default one.
	KeepNamesStep string `json:"keepNamesStep,omitempty"`
	// AcceptNamesStep, BareStep and NamespaceStep are packsrc.PackReference's fields of these names.
	AcceptNamesStep string `json:"acceptNamesStep,omitempty"`
	BareStep        string `json:"bareStep,omitempty"`
	NamespaceStep   string `json:"namespaceStep,omitempty"`

	// Local is the entry's `local` key: the user's clone of this repository, `~` expanded and absolute
	// (docs/reference/local-pack-clones.md#the-key, LPC-D7). Empty when unset. The per-launch copy rule
	// (packsrc decideLocalCopy) reads it. json:"-": a host path never crosses into the jail through YOLO_PACKS.
	Local string `json:"-"`

	// LocalDirty is the entry's `dirty` key: opt-in to staging uncommitted working-tree changes from
	// `local` (docs/reference/local-pack-clones.md#the-key, LPC-D19). Defaults to false (committed
	// branch tip `refs/heads/<ref>` only). json:"-" like Local.
	LocalDirty bool `json:"-"`

	// AllowDefaultRef carries the authored omitted-ref state into the resolver and the
	// refresh adapter. It is never inferred from an empty ref in a legacy address.
	AllowDefaultRef bool `json:"allowDefaultRef,omitempty"`

	// Only and Exclude filter the pack tree by glob, applied in that order. `only`
	// is a documented first-line ergonomic, not an escape hatch: "give me just
	// these three skills" is the dominant demand once a shared corpus is large
	// enough that a blanket import stops being trusted.
	Only    []string `json:"only,omitempty"`
	Exclude []string `json:"exclude,omitempty"`

	// IsEmbedded marks a pack shipped inside yolo. Set by the embedded-pack loader,
	// NEVER decoded from config: `yolo pack install` skips it (nothing to fetch, no commit
	// to pin) and reports treat it as reviewed-with-the-release, so a user-writable field
	// would let a config line claim a provenance it does not have. Hence json:"-".
	IsEmbedded bool `json:"-"`

	// There was an AllowExec here (wire name "allowExec", config key "allow_exec"),
	// the consumer's opt-in to staging a file with the exec bit. Removed 2026-08-30
	// along with the gate it fed — see internal/packstage's package doc for why the
	// gate was the wrong instrument. A config still carrying "allow_exec" now fails
	// the knownPackKeys check above as an unknown key, which is the intended outcome:
	// the key does nothing, and a key that does nothing must not be accepted quietly.
	// The wire form is tolerant in both skew directions (UnmarshalPacks uses plain
	// encoding/json, so an older host's "allowExec" is ignored by a newer entrypoint,
	// and the field was omitempty in the other direction).

	// Implicit marks an entry NO config line asked for — today only the conventional
	// local pack (LocalPackName). json:"-" like IsEmbedded, and for a stronger reason: a
	// config-settable "this entry is implicit" would be a lie a user could write.
	//
	// It exists because two surfaces ask "did the user configure any packs?" and mean
	// "has this jail got an agent" (NoPacksMessage). A local pack is content, never an
	// agent, so counting it there would silence a warning that is still true. See
	// HasConfiguredPack.
	Implicit bool `json:"-"`

	// ByDefault marks a shipped pack in the selection because its manifest says
	// `selected_by_default = true`, not because a config line named it (appendImplicitPacks;
	// docs/reference/loophole-grants.md PD-13). json:"-" for Implicit's reason. Like
	// the local pack, it is not a CONFIGURED pack: HasConfiguredPack skips it, so a jail whose
	// only packs are default ones still hears that it has no coding agent.
	ByDefault bool `json:"-"`

	// WorkspaceFile is the workspace config filename (e.g. "yolo-jail.toml") that selected
	// this pack when it entered the selection from workspace scope (docs/reference/workspace-packs.md
	// WP-D1). Empty for user-scope, default-selected, and local packs. Serialized in YOLO_PACKS
	// so in-jail program readiness refusals can name the workspace file and veto command.
	WorkspaceFile string `json:"workspaceFile,omitempty"`

	// AlsoNamedByWorkspaceFile is set on a user-scope entry when the workspace config also
	// named the same pack (WP-D1 rule 2: user entry wins, launch prints "also named by the
	// workspace"). Never serialized.
	AlsoNamedByWorkspaceFile string `json:"-"`
}

// Identity is the pack's identity (packsrc.PackIdentity; docs/reference/pack-system.md#pack-identity): where
// it is read from, whatever its handle. "" when that cannot be told.
func (p PackEntry) Identity() string {
	embedded := p.EmbeddedName
	if embedded == "" && p.IsEmbedded {
		embedded = p.Name
	}
	return packsrc.PackIdentity(embedded, p.PhysicalPath, p.Source)
}

// ImportIdentity is the authored tuple, independent of physical source identity
// and selection content. Empty raw dir distinguishes typed and whole at the root.
func (p PackEntry) ImportIdentity() string {
	dir := ""
	if p.Skills != nil {
		dir = p.Skills.Dir
	}
	return p.Name + "\x00" + p.Subdir + "\x00" + dir
}

// Slug returns a filesystem-safe identifier for this pack's staging dir: internal/slug's
// escape, the one HostFileEntry.Slug and every other path built from a pack name use, so one
// escaping bug cannot exist in two forms and one name has one spelling (RC-D48).
func (p PackEntry) Slug() string {
	base := slug.Escape(p.Name)
	if p.Skills == nil && p.Subdir == "" {
		return base
	}
	raw, _ := json.Marshal(struct {
		Tuple            string
		Selection        *packsrc.SkillSelection
		Namespace, Owner string
	}{p.ImportIdentity(), p.Skills, p.Namespace, p.NamespaceOwner})
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("%s-%x", base, digest[:6])
}

// IsLocal reports whether Source is a file:// address, which needs no fetch.
func (p PackEntry) IsLocal() bool {
	return strings.HasPrefix(p.Source, "file://")
}

// Origin classifies where a pack's CONTENT came from.
//
// IT DECIDES NOTHING ABOUT TRUST any more. Until OQ-TP9 (docs/reference/trust-paths.md,
// 2026-09-04) this was the input to MayGrantHostFiles and through it to every host-access
// gate in the product; that whole chain is deleted, and a pack's declarations are honored
// the same whoever shipped it. What origin still names is the DELIVERY ROUTE — a fetched
// pack reaches the store by a fetch (a host launch's refresh, or `yolo pack install`) and
// gets a lockfile entry with a commit, an embedded one is already in the binary, a local one
// is read in place — which is
// what `pack install`, `pack status` and the drift report key on (through Embedded() and
// IsLocal(), which are the two questions those paths actually ask).
type Origin int

const (
	// OriginFetched is content pulled from someone else's repository.
	OriginFetched Origin = iota
	// OriginLocal is content at a path on this machine — authored or vendored by the
	// user, and readable by them without yolo's help.
	OriginLocal
	// OriginEmbedded is content shipped inside yolo itself: reviewed with the release,
	// and needing no fetch, so `pack install` records no pin for it.
	OriginEmbedded
)

// Embedded marks a pack as yolo-shipped. Set by the embedded-pack loader, never by
// config — an entry a user writes can only ever be local or fetched.
func (p PackEntry) Embedded() bool { return p.IsEmbedded || p.EmbeddedName != "" }

// Origin returns the pack's content origin.
func (p PackEntry) Origin() Origin {
	switch {
	case p.IsEmbedded:
		return OriginEmbedded
	case p.IsLocal():
		return OriginLocal
	default:
		return OriginFetched
	}
}

// THERE IS NO MayGrantHostFiles PREDICATE ANY MORE. It answered "may this pack's content
// name a HOST FILE to cross into the jail", returning false for a FETCHED pack, and it was
// the input to every host-access gate in the product. OQ-TP9 deleted those gates on
// 2026-09-04 (docs/reference/trust-paths.md), so every caller wanted `true` and an
// always-true predicate is worse than none — a reader sees a gate and stops looking
// (gate-placement-principle.md, "The artifact form").
//
// ITS ARGUMENT WAS: installing a third-party pack approves distributing skills and prose,
// not handing that repository your ~/.claude/settings.json. What refuted it is the actor
// test, not a change of mind about the stakes — to install that pack at all you edited
// `packs` in ~/.config/yolo-jail/config.jsonc as the host user, which is strictly more
// than the predicate withheld. THE HALF THAT SURVIVES IS THE SCOPE RULE ABOVE: `packs` is
// user-scope only and inexpressible at workspace scope, which passes Test 1 because the
// actor genuinely changes (a workspace config is agent-editable). Do not weaken that in
// the belief this predicate is still behind it.

// LoadPacks returns the validated `packs` entries from the USER config only.
//
// It deliberately takes no merged config: reading the user file directly is what
// makes workspace scope inexpressible (see the file header). Callers pass the merged
// map to nothing here — if a future caller wants to, that is the change to refuse.
//
// A malformed user config is an ERROR, never a silently empty list: dropping a pack
// silently looks exactly like the feature not working, which is the failure this
// plumbing exists to avoid (the same call LoadHostFiles makes).
func LoadPacks(warn Warn) ([]PackEntry, error) {
	if warn == nil {
		warn = func(string) {}
	}
	entries, problems, err := loadPackEntries(warn)
	// Each skipped entry names the file and line it was written at (sources.go): the user
	// scope is many files, and this warning reaches verbs that run no validation.
	for _, p := range locateInUserScope(problems) {
		warn(p + " — entry skipped")
	}
	return entries, err
}

// LoadPacksForWorkspace is LoadPacks with workspace's `.imported.toml` layer included
// at `--user-layer` precedence (NB-D14).
func LoadPacksForWorkspace(workspace string, warn Warn) ([]PackEntry, error) {
	if warn == nil {
		warn = func(string) {}
	}
	entries, problems, err := loadPackEntriesForContext(workspace, nil, warn)
	for _, p := range locateInUserScope(problems) {
		warn(p + " — entry skipped")
	}
	return entries, err
}

// LoadPackEntries is LoadPacks returning the `packs` entries it could not lower instead of
// handing them to a warning sink: one problem per malformed entry, in list order, each naming
// the entry (`config.packs[1]: …`). The entries returned are the ones that lowered, the
// conventional local pack appended last, exactly as LoadPacks returns them.
//
// It exists because a warning is a disposition, and the disposition belongs to the verb
// (docs/plans/notch-convergence.md NC-D5): a launch-shaped verb refuses a malformed entry at
// every notch, which it cannot do with a problem already printed and discarded. The jail's
// launch refused it through config validation while `yolo host` dropped it with no word.
//
// The problems keep that `config.packs[1]: …` shape, unlocated, because a caller reads the
// entry's place off it (the host verbs' unresolvedPack names it); UserScopeSources().Locations
// of that place says where the entry was written.
func LoadPackEntries() ([]PackEntry, []string, error) {
	return loadPackEntries(func(string) {})
}

// loadPackEntries is the read both spellings share; warn receives only the loader's own
// warnings, never an entry problem.
func loadPackEntries(warn Warn) ([]PackEntry, []string, error) {
	return loadPackEntriesForContext("", nil, warn)
}

func loadPacksDirect(warn Warn) ([]PackEntry, error) {
	if warn == nil {
		warn = func(string) {}
	}
	userPath := paths.UserConfigPath()
	_, _, readable, pathErr := resolveUserConfigPath(userPath)
	if pathErr != nil {
		return nil, pathErr
	}
	readable = readable || userLayerIsTOML()
	var (
		userCfg *jsonx.OrderedMap
		sources *Sources
		err     error
	)
	if readable {
		userCfg, sources, err = userScopeConfigWithSourcesDirect(true, warn)
	} else {
		userCfg, err = loadUserScopeConfig(userPath, userPath, true, warn)
	}
	if err != nil {
		return nil, err
	}
	entries, problems := packEntriesFromUserConfig(userCfg, sources, readable)
	for _, p := range locateInUserScope(problems) {
		warn(p + " — entry skipped")
	}
	return entries, nil
}

func packEntriesFromUserConfig(userCfg *jsonx.OrderedMap, sources *Sources, readable bool) ([]PackEntry, []string) {
	var entries []PackEntry
	var problems []string
	if readable {
		entries, problems = lowerReadablePackEntries(userCfg, sources)
	} else if v, present := userCfg.Get(packsKey); present && v != nil {
		entries, problems = checkPacksWithEmbeddedNames(v, packload.EmbeddedNames())
	}
	entries = appendImplicitPacks(entries)
	return entries, problems
}

func loadPackEntriesForContext(workspace string, trial *TrialLayer, warn Warn) ([]PackEntry, []string, error) {
	userPath := paths.UserConfigPath()
	_, _, readable, pathErr := resolveUserConfigPath(userPath)
	if pathErr != nil {
		return nil, nil, pathErr
	}
	// A TOML --user-layer names its packs by readable handle, over a legacy user config too:
	// the readable reader takes each entry in the spelling of the file that wrote it, so the
	// user config's legacy entries still read as they did (RC-D46, a converted layer).
	readable = readable || userLayerIsTOML()
	var userCfg *jsonx.OrderedMap
	var sources *Sources
	var err error
	if workspace != "" || trial != nil {
		var node *srcNode
		var imp *ImportedFile
		userCfg, node, imp, err = loadReadableUserScopeForContextWithInputUse(userPath, workspace, trial, true, warn, true, nil, nil)
		if err != nil {
			return nil, nil, err
		}
		sources = sourcesOf(node)
		if imp != nil && imp.Applies {
			readable = true
		}
	} else if readable {
		userCfg, sources, err = LoadReadableUserScopeConfigWithSources(true, warn)
	} else {
		userCfg, err = loadUserScopeConfig(userPath, userPath, true, warn)
	}
	if err != nil {
		return nil, nil, err
	}
	entries, problems := packEntriesFromUserConfig(userCfg, sources, readable)
	return entries, problems, nil
}

// appendImplicitPacks appends the entries no config line asked for to the configured ones, in
// this order: every shipped pack whose manifest says `selected_by_default = true`
// (appendDefaultSelectedPacks), then the conventional local pack, LAST (localPackEntry says why).
// Every reader of the user scope's selection lowers its entries and then calls this, so the
// launch, `yolo check`, `yolo host apply`, edit validation and the broker selection agree on
// what is selected.
func appendImplicitPacks(entries []PackEntry) []PackEntry {
	entries = appendDefaultSelectedPacks(entries, packload.EmbeddedSelectedByDefault())
	if local, ok := localPackEntry(); ok && !hasPackNamed(entries, local.Name) {
		entries = append(entries, local)
	}
	return entries
}

// appendDefaultSelectedPacks appends one entry per name in defaults, each the entry a bare
// `packs = ["<name>"]` lowers to, marked ByDefault (docs/reference/loophole-grants.md
// PD-13). `cgroup-delegate` is the one such pack today (LG-D13).
//
// A configured entry already selecting the pack — or any configured pack already using the
// name — wins the slot, for the reason the local pack yields: two entries with one name share a
// staging dir. Selecting the pack explicitly therefore changes nothing but the entry's
// ByDefault, which only HasConfiguredPack reads.
//
// NO CONFIG LINE DESELECTS IT YET. Removing the `packs` line leaves the pack selected; its
// per-workspace `off` arrives with L4's (LG-D9).
func appendDefaultSelectedPacks(entries []PackEntry, defaults []string) []PackEntry {
	for _, name := range defaults {
		if hasPackNamed(entries, name) || hasEmbeddedPackNamed(entries, name) {
			continue
		}
		e := EmbeddedPackEntry(name)
		e.ByDefault = true
		entries = append(entries, e)
	}
	return entries
}

// hasEmbeddedPackNamed reports whether an entry already selects the shipped pack of this name
// under any handle (`yolo/<name>` included).
func hasEmbeddedPackNamed(entries []PackEntry, name string) bool {
	for _, e := range entries {
		if e.EmbeddedName == name {
			return true
		}
	}
	return false
}

func lowerReadablePackEntries(userCfg *jsonx.OrderedMap, sources *Sources) ([]PackEntry, []string) {
	return lowerReadablePackEntriesWithOptions(userCfg, sources, packload.EmbeddedNames, false)
}

func lowerReadablePackEntriesForLiveBroker(userCfg *jsonx.OrderedMap, sources *Sources) ([]PackEntry, []string) {
	return lowerReadablePackEntriesWithOptions(userCfg, sources, packload.EmbeddedNames, liveUserConfigFallbackEnabled())
}

func lowerReadablePackEntriesFromEmbeddedNames(userCfg *jsonx.OrderedMap, sources *Sources, embeddedNames []string) ([]PackEntry, []string) {
	return lowerReadablePackEntriesWithOptions(userCfg, sources, func() []string { return embeddedNames }, false)
}

func lowerReadablePackEntriesWithOptions(userCfg *jsonx.OrderedMap, sources *Sources, embeddedNames func() []string, forwardCompat bool) ([]PackEntry, []string) {
	var entries []PackEntry
	var problems []string
	var rawSources any
	if value, ok := userCfg.Get("pack_sources"); ok {
		rawSources = value
	}
	sourceDefs, sourceErr := packsrc.ParseSourceDefinitions(rawSources)
	if sourceErr != nil {
		problem := "config.pack_sources: " + sourceErr.Error()
		if key, _, ok := strings.Cut(sourceErr.Error(), ":"); ok {
			if locations := sources.Locations("config." + key); len(locations) > 0 {
				problem = locations[0] + ": " + sourceErr.Error()
			}
		}
		problems = append(problems, problem)
	}
	if v, present := userCfg.Get(packsKey); present && v != nil && sourceErr == nil {
		var entryProblems []string
		entries, entryProblems = checkReadablePacksFromEmbeddedNamesWithOptions(v, sourceDefs, sources, embeddedNames(), forwardCompat)
		problems = append(problems, entryProblems...)
	}
	return entries, problems
}

// hasPackNamed reports whether any entry already carries this name.
func hasPackNamed(entries []PackEntry, name string) bool {
	for _, e := range entries {
		if e.Name == name {
			return true
		}
	}
	return false
}

// LocalPackName is the pack name the conventional local pack carries. Exported because a
// report that names packs (`pack ls`, the apply report, a prune notice) needs to distinguish
// "the dir yolo included for you" from a pack the user wrote a config line for.
//
// A configured pack may take this name, and then it WINS: LoadPacks skips the implicit entry
// rather than appending a second pack with one name (see hasPackNamed). An explicit config
// line outranks a convention.
const LocalPackName = packload.LocalPackName

// localPackEntry is the implicitly-included entry for paths.LocalPackDir, or ok=false when
// there is no such directory.
//
// ORDER IS LOAD-BEARING, AND IT IS LAST. The caller appends this after every configured
// entry, and PackSelection.Packs, the one precedence order (OQ-NC4), places it after the
// selection closure's additions too, so it is last in the delivery order at every notch — the
// jail merges pack skills dirs in this order (jailcontent.PrepareSkills' packSkillDirs loop,
// later wins a same-named skill) and the host renders `loaded` in this order. Last therefore
// means a PERSONAL skill outranks a shared pack's, which preserves the precedence the jail
// already had when the user's tree was a separate layer written after the packs: the user's
// own copy wins. Moving it earlier would silently invert that.
//
// TRUST: the local pack MAY read the host, exactly like every other pack since OQ-TP9
// (docs/reference/trust-paths.md, 2026-09-04) — but it was the one origin nobody ever argued
// about, and the reason is worth keeping: it is a directory the user created, inside the
// config dir yolo already reads their config from, holding files only they can write. A
// pack cannot gain access its author already has, and the author is the user. Gating it
// would have been theatre in the plainest possible way: anything it could declare, the user
// could declare in config.jsonc one directory up. That argument is the one the ruling later
// found applies to a FETCHED pack too, since naming one means editing the same file.
//
// ABSENT IS SILENT AND FREE. Most users will not have this directory; its absence yields no
// warning, no error, and one Stat. A NON-DIRECTORY at that path (a file, a dangling
// symlink) is treated as absent for the same reason — pointing it at a pack loader would
// produce a confusing failure about a path nothing asked for.
func localPackEntry() (PackEntry, bool) {
	dir := paths.LocalPackDir()
	fi, err := os.Stat(dir) // Stat, not Lstat: a symlinked local pack dir is legitimate
	if err != nil || !fi.IsDir() {
		return PackEntry{}, false
	}
	return PackEntry{
		Source:   "file://" + filepath.ToSlash(dir),
		Name:     LocalPackName,
		Implicit: true,
	}, true
}

// HasConfiguredPack reports whether any entry came from the user's `packs` list — i.e.
// whether the empty-packs notice (NoPacksMessage) still applies.
//
// It exists because "no packs" means "no agent", and the local pack is content: a jail whose
// only pack is `~/.config/yolo-jail/local` has skills and prose and still nothing to run
// them. Answering that question with len(entries) would silence the notice for a user whose
// jail genuinely has no coding agent — the exact contradiction the opt-in ruling removed.
func HasConfiguredPack(entries []PackEntry) bool {
	for _, e := range entries {
		if !e.Implicit && !e.ByDefault {
			return true
		}
	}
	return false
}

func checkPacksWithEmbeddedNames(v any, embeddedNames []string) ([]PackEntry, []string) {
	return checkPacksWithLowerer(v, func(raw any, itemPath string) (PackEntry, string) {
		return checkPackEntryWithEmbeddedNames(raw, itemPath, embeddedNames)
	})
}

func checkPacksWithLowerer(v any, lower func(any, string) (PackEntry, string)) ([]PackEntry, []string) {
	list, ok := asList(v)
	if !ok {
		return nil, []string{"config." + packsKey + ": expected a list of pack entries"}
	}
	var entries []PackEntry
	var problems []string
	seenName := map[string]int{}
	seenLocal := map[string]int{}
	for i, raw := range list {
		entry, problem := lower(raw, fmt.Sprintf("config.%s[%d]", packsKey, i))
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		// A duplicate name would make two packs share a staging dir, so the second
		// would silently overwrite the first.
		if prev, dup := seenName[entry.Name]; dup {
			problems = append(problems, fmt.Sprintf(
				"config.%s[%d]: duplicate pack name %q (also at config.%s[%d]) — "+
					"give one an explicit \"name\"", packsKey, i, entry.Name, packsKey, prev))
			continue
		}
		if entry.IsLocal() {
			if u, err := url.Parse(entry.Source); err == nil {
				if identity, err := packsrc.LocalDirectoryIdentity(u.Path); err == nil {
					if prev, dup := seenLocal[identity]; dup {
						problems = append(problems, fmt.Sprintf(
							"config.%s[%d]: duplicate local pack directory %q (also at config.%s[%d]) — list the physical directory once",
							packsKey, i, entry.Source, packsKey, prev))
						continue
					}
					seenLocal[identity] = i
				}
			}
		}
		seenName[entry.Name] = i
		entries = append(entries, entry)
	}
	return entries, problems
}

func checkPackEntryWithEmbeddedNames(raw any, itemPath string, embeddedNames []string) (PackEntry, string) {
	return checkPackEntryWithLowerer(raw, itemPath, func(source, name, path string) (PackEntry, string) {
		return lowerPackSourceWithEmbeddedNames(source, name, path, embeddedNames)
	})
}

func checkPackEntryWithLowerer(raw any, itemPath string, lower func(string, string, string) (PackEntry, string)) (PackEntry, string) {
	if s, isStr := asStr(raw); isStr {
		return lower(s, "", itemPath)
	}
	m, isMap := raw.(*jsonx.OrderedMap)
	if !isMap {
		return PackEntry{}, itemPath + ": expected a source string or a table"
	}
	for _, k := range m.Keys() {
		if _, known := knownPackKeys[k]; !known {
			return PackEntry{}, itemPath + "." + k + ": unknown key"
		}
	}
	rawSource, has := m.Get("source")
	if !has {
		return PackEntry{}, itemPath + ": missing required \"source\""
	}
	sourceStr, ok := asStr(rawSource)
	if !ok {
		return PackEntry{}, itemPath + ".source: expected a string address"
	}
	name := ""
	if rawName, hasName := m.Get("name"); hasName {
		if name, ok = asStr(rawName); !ok {
			return PackEntry{}, itemPath + ".name: expected a string"
		}
	}
	entry, problem := lower(sourceStr, name, itemPath)
	if problem != "" {
		return PackEntry{}, problem
	}
	for _, field := range []struct {
		key string
		dst *[]string
	}{{"only", &entry.Only}, {"exclude", &entry.Exclude}} {
		rawVal, hasVal := m.Get(field.key)
		if !hasVal || rawVal == nil {
			continue
		}
		items, isList := asList(rawVal)
		if !isList {
			return PackEntry{}, itemPath + "." + field.key + ": expected a list of strings"
		}
		for _, it := range items {
			s, isStr := asStr(it)
			if !isStr {
				return PackEntry{}, itemPath + "." + field.key + ": expected a list of strings"
			}
			*field.dst = append(*field.dst, s)
		}
	}
	return entry, ""
}

// localPackAddress normalizes a LOCAL pack address written as a plain filesystem
// path — "~/dotfiles/packs/mine" or "/opt/packs/mine" — into the `file://` form the
// rest of the pipeline speaks. Anything else is returned unchanged, and a
// `file://~/…` is REFUSED with a non-empty reason.
//
// WHY A BARE PATH IS ACCEPTED AT ALL. The `packs` value is a union: a bare word
// selects an EMBEDDED pack ("claude"), an address selects an external one. The
// `file://` scheme was carrying that disambiguation — but it never had to, because
// checkPackName forbids "/" "\\" and ":" in a pack name, so an entry containing a
// separator cannot be an embedded name and cannot become one later. The scheme is
// therefore load-bearing only for `git+…://`, where the string is genuinely not a
// path. `file://` keeps working (every existing config uses it); it is now the long
// spelling of the short thing.
//
// WHY "~/" IS THE POINT. A `packs` entry is user-scope config, and the same user
// config already names host files and env_sources with "~/" — so this was the one
// path surface refusing the spelling its neighbours accept. The cost was concrete: a
// dotfiles tree shared between a Linux host and a Mac cannot name one pack directory
// with an absolute path, because "/home/matt" and "/Users/matt" are not the same
// string (measured on the maintainer's Mac, 2026-09-03).
//
// IT GRANTS NO NEW AUTHORITY. `packs` is user-scope only and a user config could
// already name any absolute path on the machine, so this is a spelling and not a
// widening (gate-placement-principle.md test 1). A workspace config still cannot
// name a pack at all, which is the boundary that matters.
//
// `file://~/…` IS REFUSED, NOT EXPANDED. It is a malformed URL — RFC 8089 reads the
// "~" as the authority — and an earlier cut of this function accepted it anyway, on
// the grounds that packsrc's parseFile would otherwise force-absolutize it to the
// literal path "/~/x" and fail as "not a directory". That reasoning was wrong in a
// specific way worth keeping: accepting a malformed URL means yolo's reading of a
// string and every other URL parser's reading of it disagree, and a config that
// works here and breaks in any other tool is a worse outcome than a clear refusal.
// The silent "/~/x" mis-parse is fixed by REFUSING here, before packsrc ever sees
// it, and naming the one-word fix.
//
// NOT relative paths. "./x" and "../x" stay refused: the anchor a relative entry
// would need is "beside the declaring file" (the ruling env_sources implements,
// docs/reference/agent-credentials.md), packs loads through loadUserScopeConfig
// rather than the LoadJSONCWithIncludes funnel anchoring lives in, and packsrc.Parse
// rejects ".." outright — so the natural spelling for a tree outside
// ~/.config/yolo-jail/ would be refused a layer down even if the anchor existed.
//
// paths.Home() rather than os.UserHomeDir(): it carries the Python-parity resolution
// the rest of the path layer depends on (see paths.home).
func localPackAddress(source string) (normalized, refuse string) {
	if rest, ok := strings.CutPrefix(source, "file://"); ok {
		if rest == "~" || strings.HasPrefix(rest, "~/") {
			return "", "a home-relative path takes no file:// scheme, because the \"~\" would parse as the host. Write " +
				quoteValue(rest) + " on its own."
		}
		return source, ""
	}
	switch {
	case source == "~":
		return "file://" + filepath.ToSlash(paths.Home()), ""
	case strings.HasPrefix(source, "~/"):
		return "file://" + filepath.ToSlash(
			filepath.Join(paths.Home(), strings.TrimPrefix(source, "~/"))), ""
	case strings.HasPrefix(source, "/"):
		return "file://" + filepath.ToSlash(filepath.Clean(source)), ""
	}
	return source, ""
}

func lowerPackSourceWithEmbeddedNames(source, name, itemPath string, embeddedNames []string) (PackEntry, string) {
	return lowerPackSourceWithNamesAndRename(source, name, itemPath, func() []string { return embeddedNames },
		func(old string) (string, bool) { return renamedEmbeddedPackFromFS(old, packload.EmbeddedFS()) })
}

func lowerPackSourceWithNamesAndRename(source, name, itemPath string, embeddedNames func() []string,
	renamedPack func(string) (string, bool)) (PackEntry, string) {
	source = strings.TrimSpace(source)
	if source == "" {
		return PackEntry{}, itemPath + ".source: must not be empty"
	}
	// Before the scheme check, so a bare "~/path" or "/abs/path" reaches the file://
	// arm instead of the embedded-name arm's "no pack named …" message.
	normalized, refuse := localPackAddress(source)
	if refuse != "" {
		return PackEntry{}, itemPath + ".source: " + refuse
	}
	source = normalized
	scheme, _, hasScheme := strings.Cut(source, "://")
	if !hasScheme {
		// A BARE NAME selects an EMBEDDED pack — `packs: ["claude"]`. This is the whole
		// opt-in surface for the packs yolo ships, and it is deliberately the shortest
		// thing a user can write: naming the tool you want is the entire configuration.
		//
		// Embedded packs are NOT active by default, which is the ruling that makes the
		// launch warning honest. A jail with an empty config really has no agent, and says
		// so; activating six of them unconditionally while printing "no packs are
		// configured" was a contradiction the user would only discover by looking in
		// ~/.yolo/bin/block.
		available := embeddedNames()
		if name, ok := embeddedPackNameFromNames(source, available); ok {
			return EmbeddedPackEntry(name), ""
		}
		// A FORMER NAME of a shipped pack (packdecl.Formerly; docs/reference/providers.md OQ-PE3) is
		// refused naming the pack that took it over, never aliased: the list of everything that
		// ships would bury the one name that answers.
		if now, renamed := renamedPack(source); renamed {
			return PackEntry{}, fmt.Sprintf("%s.source: %q is now %q; write %q", itemPath, source, now, now)
		}
		return PackEntry{}, itemPath + ".source: " + unknownEmbeddedMessageFromNames(source, available)
	}
	switch {
	case scheme == "file":
	case strings.HasPrefix(scheme, "git+"):
	default:
		return PackEntry{}, itemPath + ".source: unsupported scheme " + scheme +
			":// (expected file:// or git+ssh:// / git+https://)"
	}
	if _, err := url.Parse(source); err != nil {
		return PackEntry{}, itemPath + ".source: not a valid URL: " + err.Error()
	}
	if name == "" {
		name = defaultPackName(source)
	}
	if problem := checkPackName(name, itemPath); problem != "" {
		return PackEntry{}, problem
	}
	return PackEntry{Source: source, Name: name}, ""
}

// defaultPackName derives a short name from an address: the last non-empty path
// segment, with any `?ref=` query and a trailing `.git` stripped.
func defaultPackName(source string) string {
	s := source
	if i := strings.IndexByte(s, '?'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(strings.TrimRight(s, "/"), ".git")
	// A git subpath uses `//` to separate repo from directory; the segment after it
	// is the more specific (and more useful) name.
	if i := strings.LastIndex(s, "//"); i > 0 && !strings.HasSuffix(s[:i], ":") {
		if sub := strings.Trim(s[i+2:], "/"); sub != "" {
			s = sub
		}
	}
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// checkPackName rejects a name that would escape or collide in the staging dir.
func checkPackName(name, itemPath string) string {
	switch {
	case name == "":
		return itemPath + ": could not derive a pack name from the source — add an explicit \"name\""
	case name == "." || name == "..":
		return itemPath + ".name: must not be \".\" or \"..\""
	case strings.ContainsAny(name, "/\\:"):
		return itemPath + ".name: must not contain a path separator or ':'"
	}
	return ""
}

// validatePacks reports `packs` problems for `yolo check`, `yolo config check`, and launch.
//
// User-scope `packs` are validated from the user config directly. Workspace-scope `packs` are
// evaluated against WP-D1, WP-D3, and WP-D4: structural/source-form violations are hard errors
// everywhere; unadmittable bare names are errors in check (launchMode=false) and loud warnings
// at launch (launchMode=true).
func validatePacks(workspace string, errs, warns *[]string, launchMode bool, edit ...*editValidationContext) {
	var userEntries []PackEntry
	embeddedFS := packload.EmbeddedFS()
	embeddedNames := packload.EmbeddedNames()
	policyWire := WorkspacePacksWire()

	if len(edit) != 0 && edit[0] != nil {
		if edit[0].rawUser != nil {
			policyWire = workspacePacksWire(edit[0].rawUser)
			if edit[0].embeddedNamesErr != nil {
				add(errs, "config.packs: cannot enumerate the captured embedded pack source: "+edit[0].embeddedNamesErr.Error()+". This yolo is missing the packs it ships with. Reinstall it with `yolo update`.")
			} else {
				embeddedNames = edit[0].embeddedNames
				var problems []string
				userEntries, problems = lowerReadablePackEntriesFromEmbeddedNames(edit[0].rawUser, edit[0].userOrigins, edit[0].embeddedNames)
				for _, problem := range problems {
					add(errs, problem)
				}
			}
		}
	} else {
		var problems []string
		var err error
		userEntries, problems, err = LoadPackEntries()
		if err != nil {
			add(errs, "config.packs: "+err.Error())
		} else {
			for _, problem := range problems {
				add(errs, problem)
			}
		}
	}

	wsRes := EvaluateWorkspacePacks(workspace, userEntries, policyWire, embeddedFS, embeddedNames, edit...)
	for _, w := range wsRes.DuplicateWarnings {
		add(warns, w)
	}
	if launchMode {
		for _, e := range wsRes.StructuralErrors {
			add(errs, e)
		}
		for _, w := range wsRes.LaunchWarnings() {
			add(warns, w)
		}
		return
	}
	for _, e := range wsRes.CheckErrors() {
		add(errs, e)
	}
}

// UseProfileCLINames is the CLI-name namespace a use_profiles key resolves in
// (docs/reference/providers.md#what-the-launch-checks-and-prints): every binary a `program` contribution of a
// RESOLVABLE pack installs — the packs yolo ships plus whatever the user configured,
// selected or not. providers.md#what-the-launch-checks-and-prints's split is why selection is deliberately not consulted here:
// whether a key names a real CLI is answered against the universe, always, and
// selection only decides whether the chosen profile renders.
//
// `program` contributions with a recipe only. One with no recipe ASSERTS a binary exists and
// installs nothing, so it puts no name in the namespace a user can select a profile
// by — and a bin yolo does not install is not a bin a profile can gate.
//
// known=false when the universe cannot be enumerated: a configured pack that cannot
// be resolved from the store (never installed, offline, moved). The caller then steps
// ASIDE rather than refusing keys it cannot check — an unresolvable pack is its own
// failure, reported louder and first by `yolo check`'s Packs section and by the
// launch's staging, and reporting it here too would dress a broken install up as a
// typo'd profile key. Same contract as resolvePackLoopholeModules on the run side,
// whose silent-and-empty answer is this one's twin.
func UseProfileCLINames() ([]string, bool) {
	clis, known := useProfileCLIs()
	if !known {
		return nil, false
	}
	names := make([]string, 0, len(clis))
	for name := range clis {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, true
}

// SetCapableCLINames is the subset of UseProfileCLINames whose program declares
// `provider_sets` (docs/reference/providers.md AP-D2): the CLIs a `profile` LIST
// of more than one profile may be named at. Answered over the same universe, with the same known
// contract, so a validator asking both questions cannot see two different sets of packs.
func SetCapableCLINames() (map[string]bool, bool) {
	clis, known := useProfileCLIs()
	if !known {
		return nil, false
	}
	out := map[string]bool{}
	for name, holds := range clis {
		if holds {
			out[name] = true
		}
	}
	return out, true
}

// ProfileCLINames returns both UseProfileCLINames and SetCapableCLINames from a single
// universe walk.
func ProfileCLINames() ([]string, map[string]bool, bool) {
	clis, known := useProfileCLIs()
	if !known {
		return nil, nil, false
	}
	names := make([]string, 0, len(clis))
	capable := map[string]bool{}
	for name, holds := range clis {
		names = append(names, name)
		if holds {
			capable[name] = true
		}
	}
	sort.Strings(names)
	return names, capable, true
}

type binCapable struct {
	bin     string
	capable bool
}

type embeddedProfileCLIsEntry struct {
	gen  uint64
	once sync.Once
	bins []binCapable
	ok   bool
}

var (
	embeddedProfileCLIsMu    sync.Mutex
	embeddedProfileCLIsCache *embeddedProfileCLIsEntry
)

func cachedEmbeddedProfileCLIs() ([]binCapable, bool) {
	fsys, gen := packload.EmbeddedFSWithGen()

	embeddedProfileCLIsMu.Lock()
	entry := embeddedProfileCLIsCache
	if entry == nil || entry.gen != gen {
		entry = &embeddedProfileCLIsEntry{gen: gen}
		embeddedProfileCLIsCache = entry
	}
	embeddedProfileCLIsMu.Unlock()

	entry.once.Do(func() {
		names, _ := packload.EmbeddedNamesFromFS(fsys)
		// This namespace asks about every shipped program, read directly from the immutable embed.FS
		// without materializing the persistent embedded-pack cache.
		if len(names) > 0 && fsys == nil {
			return
		}
		type itemResult struct {
			bins []binCapable
			ok   bool
		}
		embResults := make([]itemResult, len(names))
		var wg sync.WaitGroup
		for i, name := range names {
			wg.Add(1)
			go func(idx int, packName string) {
				defer wg.Done()
				info, err := fs.Stat(fsys, packName)
				if err != nil || !info.IsDir() {
					return
				}
				root := filepath.Join(string(filepath.Separator), "embedded", packName)
				p, problems, err := packload.ReadSelectedPackFS(fsys, packName, root, packName, nil, nil)
				if err != nil || len(problems) > 0 || p == nil || p.Decl == nil {
					return
				}
				p.Official = true
				installBins := p.InstallBins()
				bins := make([]binCapable, 0, len(installBins))
				for _, bin := range installBins {
					bins = append(bins, binCapable{bin: bin, capable: p.Decl.HoldsProviderSets(bin)})
				}
				embResults[idx] = itemResult{bins: bins, ok: true}
			}(i, name)
		}
		wg.Wait()

		var allBins []binCapable
		for _, r := range embResults {
			if !r.ok {
				return
			}
			allBins = append(allBins, r.bins...)
		}
		entry.bins = allBins
		entry.ok = true
	})

	if !entry.ok {
		return nil, false
	}
	return append([]binCapable(nil), entry.bins...), true
}

// useProfileCLIs is the one walk both namespaces above read: every CLI a resolvable pack
// installs, mapped to whether its program declares `provider_sets`.
func useProfileCLIs() (map[string]bool, bool) {
	entries, err := LoadPacks(func(string) {})
	if err != nil {
		return nil, false
	}
	embBins, ok := cachedEmbeddedProfileCLIs()
	if !ok {
		return nil, false
	}
	type itemResult struct {
		bins []binCapable
		ok   bool
	}
	var nonEmbedded []PackEntry
	for _, entry := range entries {
		if !entry.Embedded() {
			nonEmbedded = append(nonEmbedded, entry)
		}
	}
	cfgResults := make([]itemResult, len(nonEmbedded))
	var wg sync.WaitGroup
	for i, entry := range nonEmbedded {
		wg.Add(1)
		go func(idx int, e PackEntry) {
			defer wg.Done()
			// The one resolver (ResolvePack), declaration mode, so a filtered entry contributes the
			// bins of the tree its filters leave — the tree the launch stages. nil Getenv: the store
			// falls back to the real environment, which is what a resolver running behind a read-only
			// surface wants (the staged-tree fallback is how a nested launch's local packs resolve).
			// A local pack's links are followed, as at every notch (OQ-NC9), so a dotfile-deployed
			// pack does not make it step aside.
			res, err := ResolvePack(e, ResolvePackSpec{ReadOnlyStore: true})
			if err != nil || res.Pack == nil || len(res.Problems) > 0 {
				return
			}
			installBins := res.Pack.InstallBins()
			bins := make([]binCapable, 0, len(installBins))
			for _, bin := range installBins {
				bins = append(bins, binCapable{bin: bin, capable: res.Pack.Decl.HoldsProviderSets(bin)})
			}
			cfgResults[idx] = itemResult{bins: bins, ok: true}
		}(i, entry)
	}
	wg.Wait()

	seen := make(map[string]bool, len(embBins))
	for _, bc := range embBins {
		seen[bc.bin] = bc.capable
	}
	for _, r := range cfgResults {
		if !r.ok {
			return nil, false
		}
		for _, bc := range r.bins {
			seen[bc.bin] = bc.capable
		}
	}
	return seen, true
}

// MarshalPacks renders resolved entries as the compact JSON that travels in
// YOLO_PACKS. Deterministic (entries are already in config order) so an unchanged
// config yields an unchanged argv.
func MarshalPacks(entries []PackEntry) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	b, err := json.Marshal(entries)
	if err != nil {
		return "", fmt.Errorf("marshalling packs for the entrypoint: %w", err)
	}
	return string(b), nil
}

// UnmarshalPacks decodes the YOLO_PACKS wire form. The entrypoint uses this; it
// never reads config, so it cannot widen the set.
func UnmarshalPacks(wire string) ([]PackEntry, error) {
	if strings.TrimSpace(wire) == "" {
		return nil, nil
	}
	var entries []PackEntry
	if err := json.Unmarshal([]byte(wire), &entries); err != nil {
		return nil, fmt.Errorf("decoding YOLO_PACKS: %w", err)
	}
	return entries, nil
}

func embeddedPackNameFromNames(s string, names []string) (string, bool) {
	for _, n := range names {
		if n == s {
			return n, true
		}
	}
	return "", false
}

// embeddedSourceFor is the synthetic Source an embedded entry carries.
//
// Non-empty because Source is documented as always set and several call sites (Slug,
// provenance, `yolo pack ls`) read it. The scheme is deliberately NOT file:// — an embedded
// pack is never resolved through the pack store, so a URL suggesting a path would invite a
// reader to look for one.
func embeddedSourceFor(name string) string { return "embedded:" + name }

func unknownEmbeddedMessageFromNames(s string, names []string) string {
	// A PATH-SHAPED entry is a forgotten scheme, not a misspelled pack name. Offering a
	// list of tool names to someone who wrote "/no/scheme" or "./my-pack" answers a
	// question they did not ask; the plausible names are what a bare word is.
	pathShaped := len(names) == 0 ||
		strings.ContainsAny(s, "/\\.") || strings.Contains(s, ":")
	if pathShaped {
		return "expected a path (~/dotfiles/packs/mine or /opt/packs/mine) or a " +
			"git address (git+ssh://git@host/org/repo//sub?ref=main); a relative " +
			"path has no anchor this key can honor"
	}
	return fmt.Sprintf("no pack named %q ships with yolo (available: %s); for a pack from "+
		"elsewhere, give a full address like file:///path/to/pack or "+
		"git+ssh://git@host/org/repo//sub?ref=main", s, strings.Join(names, ", "))
}

// WithoutSelectedByDefault is entries less the ones selected by default (ByDefault). A verb whose
// "no packs configured" branch is about the user's own selection asks this, so the shipped default
// pack, which no line named, does not turn that branch off (PD-13: it is not a coding agent and
// renders nothing at the host notch).
func WithoutSelectedByDefault(entries []PackEntry) []PackEntry {
	var out []PackEntry
	for _, e := range entries {
		if !e.ByDefault {
			out = append(out, e)
		}
	}
	return out
}

// IsSelectedByDefault reports whether name is a shipped pack every launch selects with no
// `packs` line naming it (appendImplicitPacks). A verb that would tell the user to add or remove
// the pack asks this first: for such a pack neither line changes what a launch selects.
func IsSelectedByDefault(name string) bool {
	for _, n := range packload.EmbeddedSelectedByDefault() {
		if n == name {
			return true
		}
	}
	return false
}

// SelectedByDefaultNoOff is the sentence a verb gives when the user asks to stop a
// default-selected pack: there is no way to yet, and it says where the way will come from.
func SelectedByDefaultNoOff(name string) string {
	return name + " is always on, because it can only limit the jail, and this yolo has no way to turn it off"
}
