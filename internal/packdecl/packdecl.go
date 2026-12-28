// Package packdecl is the pack MANIFEST: what a pack declares about itself.
//
// This is the schema that replaces agents.AgentSpec. The core deliberately does not
// know what an "agent" is — a pack declares PATHS and CONTENT, and core mounts and
// stages them. A pack that installs a coding agent is just a pack whose declarations
// happen to describe one.
//
// That framing is the whole point, so it is worth stating what it buys: every
// per-agent loop in the mount assembler only ever needed paths (mount this staged
// tree there, make that dir writable, one host file may cross). None of them needed
// the concept. Keeping "agent" out of the core means adding a seventh tool is a pack
// file, not a Go change.
//
// It lives in its own package, dependency-free on the rest of the repo, because both
// the host CLI (mount assembly, `yolo pack lint`) and the in-jail entrypoint (surface
// rendering) read it, and neither should have to import the other's world.
package packdecl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/json5"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	// ManifestLegacyJSONName is the legacy pack manifest filename.
	ManifestLegacyJSONName = paths.PackManifestLegacyJSONName
	// ManifestName is retained as the legacy filename used by existing JSON readers.
	ManifestName = ManifestLegacyJSONName
	// ManifestLegacyJSONCName is the transitional JSONC manifest filename.
	ManifestLegacyJSONCName = paths.PackManifestLegacyJSONCName
	// ManifestTOMLName is the grouped authoring manifest filename.
	ManifestTOMLName = paths.PackManifestTOMLName
)

func cleanJSON5(data []byte) ([]byte, error) {
	v, err := json5.Decode(data)
	if err != nil {
		return nil, err
	}
	return json.Marshal(jsonx.Plain(v))
}

// Manifest is a pack's self-declaration.
//
// Every field is OPTIONAL. A pack with only skills/ and an AGENTS.md needs no manifest
// at all — that is the common case and it must stay zero-ceremony. A manifest is how a
// pack asks for something more: a writable dir, a mount target, a host file.
type Manifest struct {
	// Origin identifies the manifest syntax that produced this normalized view.
	Origin ManifestOrigin `json:"-"`
	// LegacySpellings lists each legacy provider or profile spelling a pack.toml still writes
	// (RC-D69): `[[provider]] name = "<id>"` and `[[profile]]`, read for a few releases, which
	// `yolo check` notes naming `yolo pack migrate <path>`. Nil for a pack.json.
	LegacySpellings []string `json:"-"`
	// Name is the pack's own name for itself, and it is INFORMATIONAL — nothing derives
	// the pack's effective name from it.
	//
	// This said "the `packs` config entry may override it; this is the default and what
	// `yolo pack ls` shows" until 2026-09-05, and all three clauses were wrong. The
	// effective name is the config entry's (its explicit `name`, else the last segment of
	// its source address), or for an embedded pack its directory under packs/; `yolo pack
	// ls` prints that, not this. packload.Pack's Name field comment has the reason — the
	// name is also the staging dir, the prune key and the /ctx mount path, and all three
	// are derived before any pack.json is read.
	//
	// Kept as an accepted key because packs declare it (the strict decoder refuses an
	// unknown one) and because it is the only place a pack states what it calls itself.
	// For the packs yolo ships it is pinned equal to the directory name, so the two
	// spellings cannot drift (packload.TestEmbeddedPackManifestNamesMatchTheirDirs).
	Name string `json:"name,omitempty"`

	// Description is one line, shown by `yolo pack ls`.
	Description string `json:"description,omitempty"`

	// SkillsTier is the pack's POSITIVE OPT-IN to having its own skills namespaced in a
	// real home (maintainer ruling 2026-08-05, roadmap.md S1/S2). Values:
	//
	//   ""            unnamespaced — every skill this pack ships is a bare name, and a
	//                 collision with another pack's bare name is FATAL at apply time
	//                 (internal/hostskills' Collisions) rather than silently resolved
	//   "flat"        the same thing said out loud
	//   "namespaced"  yolo writes ONE subtree per destination — <skills-dir>/<pack>/ with a
	//                 plugin manifest — and this pack's skills invoke as <pack>:<skill>
	//
	// PER PACK, not per contribution, and that is the whole of S2. A tier decides what a
	// skill is CALLED, which is a global property; declared per contribution it could not
	// express a consistent name, and a zero-ceremony pack (which declares no destinations at
	// all, borrowing them from the other selected packs) INHERITED a tier per destination —
	// which is how the local pack came to be namespaced in Claude and flat everywhere else
	// without ever choosing either.
	//
	// So it is the PACK's choice at every destination it reaches, never yolo's per
	// destination. The consequence, stated because it is a real trade: a pack that opts in
	// gets a namespaced subtree at EVERY destination it names, including one whose tool may
	// not load a plugin manifest. ProbeTier still refuses the shape where the destination
	// itself rules it out, but it cannot ask a tool what it supports — and under this ruling
	// guessing on the pack's behalf is the thing being removed.
	SkillsTier string `json:"skills_tier,omitempty"`

	// SelectedByDefault, spelled `selected_by_default = true`, puts the pack in every launch's
	// selection with no `packs` line naming it: config.LoadPacks appends it after the configured
	// entries and before the conventional local pack, so the launch, `yolo check` and
	// `yolo host apply` all read it as selected (docs/reference/loophole-grants.md
	// PD-13). It does not count as a configured pack, so the "no coding agent" notice still
	// prints when it is the only one (run.warnIfNoPacks), and a loophole it ships that is inert on
	// this setup is not reported at launch, only by `yolo loopholes status`, since the user did
	// not choose it (LG-D13).
	//
	// HONORED FOR A PACK YOLO SHIPS ONLY. A configured pack — local or fetched — that declares it
	// is refused when it resolves (config.ResolvePack), naming the line to delete: a pack a user
	// names is already selected by that line, and a fetched pack must not be able to promote
	// itself into every launch. `cgroup-delegate` is the one shipped pack that sets it, because
	// its loophole can only narrow the jail (LG-D13). There is no per-workspace way to deselect
	// it yet; that arrives with the pack's per-workspace `off` (LG-D9).
	SelectedByDefault bool `json:"selected_by_default,omitempty"`

	// Supersedes is the pack's claim that some capability's job no longer needs doing,
	// so whichever loophole SERVES it can stop (docs/reference/pack-system.md §2).
	// Each entry carries a MANDATORY `because` — see supersedes.go for why it is a
	// top-level key rather than a 16th contribution kind, and why the asymmetry with
	// `serves` is enforced rather than merely recommended.
	Supersedes []Supersession `json:"supersedes,omitempty"`

	// Needs is the pack's conditional pack dependencies: packs that join the
	// launch beside this one when a condition on the selected set holds
	// (docs/reference/wire-bridge.md §3.1). See needs.go for why it is a top-level
	// key rather than a 19th contribution kind, which rules bind the vocabulary
	// (WB-D9..D12), and what is validated here versus at resolution.
	Needs []PackNeed `json:"needs,omitempty"`

	// RemoteMCPTransportsDecl is the set of remote MCP transports this pack's derives render.
	RemoteMCPTransportsDecl []string `json:"mcp_remote_transports,omitempty"`

	// MCPAuth is the first (and only) `mcp-auth` contribution, projected for schema readers that
	// need the pack's single declaration. It is derived from Contributes on every decode, never
	// serialized as a second copy.
	MCPAuth *MCPAuth `json:"-"`

	// Managed MCP capabilities are authored in TOML only (MS-D4, MS-D11).
	MCPSignInFormats []string `json:"-"`
	MCPHeaderForm    string   `json:"-"`
	MCPSignInPaste   bool     `json:"-"`

	// Formerly records the names this pack and its profiles had before a rename, read only to
	// word the refusal of an old name (formerly.go; docs/reference/providers.md PE-D7).
	Formerly *Formerly `json:"formerly,omitempty"`

	// ModelListChecks is optional check-only metadata, keyed by this pack's own non-fork
	// program bins (docs/design/model-lists-and-pickers.md MM-D41). An absent bin opts out;
	// an empty object opts in without restricting makers. It is pack-wide so older use
	// readers ignore the unknown field without dropping any program contribution. Read
	// through ProgramModelListCheck; never projected into install or derive payloads.
	ModelListChecks map[string]*ModelListCheck `json:"model_list_check,omitempty"`

	// HostKeychainEnvByBin names, per program bin, the HOST KEYCHAIN items whose secret a launch
	// hands that program through an environment variable it already reads, on a backend where
	// the program cannot reach a keychain itself (hostkeychainenv.go;
	// docs/design/keychain-from-a-jail.md OQ-KC5). PACK-WIDE, like provider_keys, so an older
	// reader ignores the unknown key instead of dropping the program contribution. Read it
	// through HostKeychainEnv.
	HostKeychainEnvByBin map[string][]HostKeychainEnv `json:"host_keychain_env,omitempty"`

	// UpdateProbeByBin is, per program bin, the address a failed update verb is probed at
	// (updateprobe.go), spelled `update_probes = { claude = "https://…" }`. PACK-WIDE, like
	// host_keychain_env, so an older reader ignores the unknown key instead of dropping the
	// program contribution. Projected onto Install.UpdateProbeURL.
	UpdateProbeByBin map[string]string `json:"update_probes,omitempty"`

	// AdvisoryMinVersionByBin is, per program bin, a soft minimum version host-side `yolo check`
	// warns below (advisoryminversion.go, docs/reference/mcp-configuration.md MC-D1), spelled
	// `advisory_min_versions = { pi = { version = "0.99.0", reason = "…" } }`. PACK-WIDE, like
	// update_probes and host_keychain_env, so an older reader ignores the unknown key instead of
	// dropping the program contribution. Projected onto Install.AdvisoryMinVersion.
	AdvisoryMinVersionByBin map[string]AdvisoryMinVersion `json:"advisory_min_versions,omitempty"`

	// ProviderKeysByBin are the settings in each of this pack's programs' OWN config that the
	// program's provider SELECTION decides, keyed by the program's bin: at a jail no captured
	// in-jail edit may set one (providerkeys.go). PACK-WIDE, like model_list_check, so an older
	// reader ignores the unknown key instead of dropping the program contribution that would
	// otherwise carry it (packs/releasedecode_test.go measures that drop).
	ProviderKeysByBin map[string][]ProviderKey `json:"provider_keys,omitempty"`

	// ProviderEnvByBin names, per program bin, the object in the program's own config whose
	// members ARE its process environment (claude's settings `env` block): every provider key
	// directly beneath it is also a variable each launcher of the program sets exactly as the
	// selection says (providerenv.go). Pack-wide, like provider_keys, for the same reason.
	ProviderEnvByBin map[string]ProviderEnvSource `json:"provider_env,omitempty"`

	// LaunchComputedByBin are, per program bin, the computed keys of its launch selection's
	// surface that one `yolo host -p` launch hands as argv words (launchcomputed.go;
	// docs/reference/pack-system.md#launch_computed). Pack-wide, like provider_keys, for the same
	// reason; projected onto the program's LaunchSelection.Computed.
	LaunchComputedByBin map[string][]LaunchComputedFlag `json:"launch_computed,omitempty"`

	// SessionHomeDecls are the pack's session-home declarations, spelled `session_homes`
	// (sessionhome.go; docs/reference/per-session-profiles.md SP-D13): the directory its program
	// reads its config from, the variable that relocates it, and the names in it that are shared
	// state. Top-level, so an older reader ignores the unknown key instead of dropping a
	// contribution. Read it through SessionHomes().
	SessionHomeDecls []SessionHome `json:"session_homes,omitempty"`

	// PerSetupStateDecls are the pack's carve-outs from the unified workspace home, spelled
	// `per_setup_state` (persetupstate.go; docs/design/unified-workspace-home.md §6.3): the paths
	// in a workspace state directory that each setup keeps in its own home. Top-level for the
	// reason `session_homes` is. Read it through PerSetupState().
	PerSetupStateDecls []PerSetupState `json:"per_setup_state,omitempty"`
	// SessionPathsDecls are the pack's session children, spelled `session_paths`
	// (sessionpaths.go; docs/design/unified-workspace-home-plan.md UHP-D33): the only paths a
	// workspace set shares. Read it through SessionPaths().
	SessionPathsDecls []SessionPaths `json:"session_paths,omitempty"`

	// WorkspaceMCPSourceDecls are the workspace-relative MCP config files this pack's tool
	// reads, spelled `workspace_mcp_sources` (workspacemcpsources.go;
	// docs/design/workspace-mcp-sources.md WM-D1). Top-level so an older reader ignores the
	// unknown key instead of dropping a contribution. Read it through WorkspaceMCPSources().
	WorkspaceMCPSourceDecls []WorkspaceMCPSource `json:"workspace_mcp_sources,omitempty"`

	// WorktreeRootDecls are the workspace directories this pack's tools create git worktrees in,
	// spelled `worktree_roots` (worktreeroots.go; docs/design/pack-worktree-visibility-and-pruning.md
	// PW-D1). Top-level, so an older reader ignores the unknown key instead of dropping a
	// contribution. Read it through WorktreeRoots().
	WorktreeRootDecls []WorktreeRoot `json:"worktree_roots,omitempty"`

	// Agent is the pack-scope agent identity (`agent = "pi"`) that owns the pack's `exposes`
	// slots (docs/reference/pack-system.md#OQ-D5).
	Agent string `json:"agent,omitempty"`

	// Exposes declares the named slots this pack accepts content into (`[[exposes]]`).
	Exposes []Slot `json:"exposes,omitempty"`

	// Contributes is the pack's effects: one list of typed contributions, each with
	// an explicit `kind` from the closed set (see contributes.go / kinds.go). It
	// each with an explicit kind from the closed core-owned set
	// (docs/reference/pack-system.md §2-§3). Read it through Contributions().
	Contributes []Contribution `json:"contributes,omitempty"`
}

// Hook is one requested imperative capability, with the parameters that hook needs.
//
// ⚠ NOTHING DECODES THIS STRUCT, so its json tags describe no manifest. A hook is declared
// as a contribution (`{"kind":"hook","hook":…,"from":…,"at":…}`) and HookContributions
// ADAPTS one of those into this shape: `from` becomes File and `at` becomes SharedDir. The
// tags are the pre-contribution spelling and are kept only because this type is the one the
// entrypoint's dispatch reads.
//
// The comment here used to claim that a field unused by a given hook is an error rather than
// ignored. It is not: hookFieldProblems validates the fields each hook REQUIRES, and an
// extra one is ignored. Requiring them is what keeps a missing `from` a `yolo check` refusal
// instead of a boot failure; refusing a surplus one buys nothing that the footprint does not
// already show.
type Hook struct {
	// Name is the hook, from core's closed set (see internal/entrypoint/packhooks.go).
	Name string `json:"name"`
	// File is the home-relative path the hook acts on — a FILE for shared_credentials and
	// per_jail_history, a DIRECTORY for shared_directory. Spelled `from` in a manifest.
	File string `json:"file,omitempty"`
	// SharedDir is a home-relative directory from the pack's own sharedDirs, for a hook
	// that links into the machine-global tier. Spelled `at` in a manifest.
	SharedDir string `json:"sharedDir,omitempty"`
	// Args are the arguments boot_check passes its script, after the script's path. Spelled
	// `flags` in a manifest, the field `program` and `blocked-tool` already use for a list of
	// argv words; boot_check is the one hook that takes it.
	Args []string `json:"args,omitempty"`
	// HostView declares how `yolo host -- <agent>` points the agent at its managed host view
	// under paths.HostAgentStoreDir(<pack>) when host_shared_credentials is enabled (ULS-D1).
	// Spelled `host_view` in a manifest; valid only on `shared_credentials` hooks.
	HostView *HostViewDecl `json:"hostView,omitempty"`
}

// HostViewMode values for HostViewDecl.Mode (docs/reference/agent-credentials.md, ULS-D1).
const (
	// HostViewModeSessionHome redirects the credential file inside the pack's declared
	// session_homes entry to paths.HostAgentStoreDir(<pack>)/<basename>.
	HostViewModeSessionHome = "session_home"
	// HostViewModeEnv exports HostViewDecl.Env set to paths.HostAgentStoreDir(<pack>).
	HostViewModeEnv = "env"
)

// HostViewDecl declares how `yolo host -- <agent>` redirects an agent to its managed host
// credential view under paths.HostAgentStoreDir(<pack>) (ULS-D1).
type HostViewDecl struct {
	Mode string `json:"mode"`
	Env  string `json:"env,omitempty"`
}

// KnownHooks is the closed set of hook names, so a manifest can be validated on the HOST
// (where `yolo check` runs) without importing the entrypoint's implementation.
//
// Duplicating the names is the lesser evil versus a package dependency from the host CLI
// into the entrypoint; HookSetsAgree pins them together so the duplicate cannot drift.
var KnownHooks = []string{"shared_credentials", "shared_directory", "unshare_directory", "per_jail_history", HookBootCheck}

// HookBootCheck is the hook that runs a check script the pack delivers, once at boot, and
// prints what it says as a warning (docs/reference/mcp-configuration.md, OQ-MP9): `from` is the
// script's home-relative path, run as `/bin/sh <home>/<from> <flags...>`. Spelled here as well
// as in the entrypoint because the host validates the one field only this hook takes (`flags`).
const HookBootCheck = "boot_check"

// hookRequiredFields is what each hook cannot run without, in MANIFEST spelling — the
// contribution keys an author writes, not Hook's field names.
//
// It exists because the `hook` case validated only the NAME, so a `shared_credentials`
// declaration missing `from` passed `yolo check` on the host and then failed at BOOT through
// badHookError. That is the host-validates/jail-breaks direction TestHookSetsAgree's own
// comment calls "silent in the worst direction", reached by a different route: the config
// looked fine and the jail broke.
//
// A hook absent from this map requires nothing beyond its name; per_jail_history is here
// because it needs the file it isolates.
var hookRequiredFields = map[string][]string{
	"shared_credentials": {"from", "at"},
	"shared_directory":   {"from", "at"},
	"unshare_directory":  {"from", "at"},
	"per_jail_history":   {"from"},
	HookBootCheck:        {"from"},
}

// retiredHooks names a hook this build has REMOVED, and what an author writes instead.
//
// A RETIRED HOOK IS NOT AN UNKNOWN ONE, for retiredKinds' reason (kinds.go) applied one
// level down: "unknown hook" is the right answer for a typo and the wrong answer for a
// name yolo's own claude pack shipped, because it tells an author their declaration is
// wrong and nothing about what replaces it — and it reads identically whether the hook
// never existed or was deliberately taken away. This is the fourth member of the
// retired-declaration set, after validate.go's `journal`/`host_processes` (config keys),
// retiredFieldProblems (contribution fields) and retiredKinds (contribution kinds).
//
// An entry stays here until no manifest anyone could stage still carries the name.
var retiredHooks = map[string]string{
	"claude_plugins": `hook "claude_plugins" was removed, and nothing replaces it. ` +
		`yolo places a plugin's files and no longer runs a vendor's install command ` +
		`inside the jail. Ship the content instead: split the plugin into ` +
		"`skills`, `config` and `files` entries, or ship one Agent Plugins 1.0 plugin " +
		`as pack content and let the agent read it. The ` +
		"`enabledPlugins`" + ` setting never came from this hook and is still written.`,
}

// RetiredHook returns the migration message for a hook this build has removed, or "" for
// any other name — including a live hook and a name that was never one here.
func RetiredHook(name string) string { return retiredHooks[name] }

// VersionCompatibility declares a narrow version boundary a native program launcher refuses
// in a trusted launch context. Versions are numeric major.minor.patch triplets; the launcher
// compares them numerically and uses Message as the actionable refusal.
type VersionCompatibility struct {
	RefuseAtOrAbove string `json:"refuse_at_or_above"`
	Message         string `json:"message"`
}

// AdvisoryMinVersion declares a soft minimum version a `program` asks host-side `yolo check`
// to warn below (docs/reference/mcp-configuration.md MC-D1). Unlike `node_floor` or
// `version_compatibility`, it never refuses a launch or apply; `yolo check` at the host
// compares the observed version numerically (CompareVersions) and warns naming both versions,
// Reason, and the one command that updates the copy `yolo host` runs.
type AdvisoryMinVersion struct {
	// Version is the minimum version in ValidNodeFloor grammar (one to three dot-separated
	// non-negative integers, e.g. "0.99.0"), compared via CompareVersions.
	Version string `json:"version"`
	// Reason explains why copies older than Version are warned on (e.g. missing a feature
	// yolo's rendered config expects).
	Reason string `json:"reason"`
}

// Install declares a program the pack wants present in the jail.
type Install struct {
	// Kind is "npm", "native" or "source" (InstallKindSource: a fork's, or a pack-tree
	// program's, which IsPackTree tells apart).
	Kind string `json:"kind"`
	// Bin is the binary name on PATH, and the lazy-launcher filename.
	Bin string `json:"bin"`
	// Package is the npm package (kind == "npm"), optionally carrying a version
	// selector: `foo`, `foo@1.2.3`, `foo@next`, `@scope/foo@^1.0.0`.
	//
	// No selector means `@latest`, re-resolved by the launcher at most once per
	// jail start when this jail's `agent_updates` policy allows it (§3.5's evergreen
	// ruling, OQ-PD12). A selector turns that off — the registry's `latest` is not an
	// answer to a declaration that named its own version. (Until 2026-08-17 the launcher appended `@latest`
	// unconditionally, so a version was not expressible at all: `foo@1.2.3` was
	// installed as `foo@1.2.3@latest`. See internal/entrypoint/npmspec.go.)
	Package string `json:"package,omitempty"`
	// Flags are extra npm install flags.
	Flags []string `json:"flags,omitempty"`
	// NodeFloor is the minimum Node version this program's entrypoint requires, projected from
	// the contribution so the launcher generator can resolve an interpreter without re-reading
	// the manifest. "" means the program declared none and keeps today's exec exactly.
	//
	// Projected for EVERY via rather than inside the kind switch, for UpdateVerb's reason: it is
	// a fact about the PROGRAM's entrypoint, not about how the program arrived. Only the npm
	// launcher consumes it today — a native installer's binary is not exec'd through an
	// interpreter — but a projection that dropped it for other vias would silently discard a
	// declaration the schema accepted.
	NodeFloor string `json:"node_floor,omitempty"`
	// InstallerURL is a curl-piped installer (kind == "native").
	//
	// This is the sharpest thing a manifest can name: a URL whose contents run as a
	// shell script in the jail. It is NOT gated on the pack's origin. A fetched pack's
	// installer used to be refused, and OQ-TP9 (docs/reference/trust-paths.md, 2026-09-04)
	// deleted that rule with the approval gate: `npm install -g` from the same fetched
	// tree runs `postinstall` ungated, so refusing only this path contained nothing.
	// What is left is disclosure — the footprint marks a `via: installer` program
	// review-worthy and the launch banner names it.
	InstallerURL string `json:"installerUrl,omitempty"`
	// UpdateVerb is the argv the PROGRAM ITSELF is run with to update itself, with the
	// bin omitted: `["install"]` for claude, `["update", "--self"]` for pi.
	//
	// Declared by the pack because the vendors disagree and core cannot hardcode one
	// (program-delivery.md OQ-PD14). Empty means "re-run the declared installer", or
	// `npm install -g <package>` for kind "npm" — a fallback per `via`, never a guess at
	// a verb.
	//
	// A LIST, not a string, and not a closed enum. It is a vendor's argv, so the words
	// are the vendor's to choose and splitting a string in the shell would re-derive
	// quoting rules the launcher has no business owning; and §6.2's `via` tolerance does
	// not apply, because there is no mechanism here for a later build to learn.
	UpdateVerb []string `json:"update,omitempty"`
	// UpdateProbeURL is the address a failed update verb's probe asks, "" for InstallerURL
	// (Contribution.UpdateProbe carries the reasoning).
	UpdateProbeURL string `json:"updateProbeUrl,omitempty"`
	// Refresh is the program's PRE-LAUNCH REFRESH, nil when it declares none. The
	// Contribution field of the same name carries the reasoning; see Refresh for the shape.
	Refresh *Refresh `json:"refresh,omitempty"`
	// ProbeArgs are the first arguments that make an invocation a VERSION PROBE, nil when the
	// program declares none. The Contribution field of the same name carries the reasoning.
	ProbeArgs []string `json:"probe_args,omitempty"`
	// AdvisoryMinVersion is the soft minimum version host-side `yolo check` warns below, nil
	// when the program declares none. The Contribution field of the same name carries the
	// reasoning.
	AdvisoryMinVersion *AdvisoryMinVersion `json:"advisory_min_version,omitempty"`
	// HerdrAgent is the name herdr knows the program by, "" when it declares none (the launcher
	// then reports Bin). The Contribution field of the same name carries the reasoning.
	HerdrAgent string `json:"herdr_agent,omitempty"`
	// ResumeArgs is the argument template for host-built herdr resume commands (HR-D11),
	// containing `{id}` where the validated session id is substituted.
	ResumeArgs []string `json:"resume_args,omitempty"`
	// VersionCompatibility is populated from pack-owned compatibility data when the selected
	// program's launcher is generated. It is not a program manifest field.
	VersionCompatibility *VersionCompatibility `json:"-"`
	// TempCaches names the directories the program keeps compiled code in under its temporary
	// directory, nil when it declares none. The Contribution field of the same name carries the
	// reasoning.
	TempCaches []string `json:"temp_caches,omitempty"`
	// SandboxTmpdirEnv names the program's environment variables that follow the final native
	// sandbox TMPDIR. The Contribution field of the same name carries the reasoning.
	SandboxTmpdirEnv []string `json:"sandbox_tmpdir_env,omitempty"`
	// VersionsDir is the home-relative directory the program's installer keeps one entry per
	// installed version in, "" meaning the default `.local/share/<bin>/versions`. The
	// Contribution field of the same name carries the reasoning; read it through
	// VersionsDirOrDefault, which is the one place the default is spelled.
	VersionsDir string `json:"versions_dir,omitempty"`
	// InstallerEnv is the environment the native launcher gives the vendor installer (kind ==
	// "native"), nil when the program declares none. The Contribution field of the same name
	// carries the reasoning; read a value through InstallerEnvHomePath, which is the one place
	// its `~` grammar is spelled.
	InstallerEnv map[string]string `json:"installer_env,omitempty"`
	// Platforms is WHERE THE VENDOR PUBLISHES A BUILD: `<goos>` or `<goos>/<goarch>`
	// entries, absent meaning every platform. The Contribution field of the same name
	// carries the grammar and the reasoning; this is its projection, and
	// SupportsPlatform below is the predicate every consumer must ask before installing.
	Platforms []string `json:"platforms,omitempty"`
	// InstallHints is the contribution's install_hints: the package each host manager names this
	// program by, nil when it declares none. The Contribution field of the same name carries the
	// grammar. The host floor reads it to ask whether the user's provisioner order gives the
	// program to a manager instead (docs/reference/provisioner-sets.md PS-D12).
	InstallHints map[string]string `json:"install_hints,omitempty"`
	// ModelCatalog is the program's declared model catalog files (kind == "npm"): globs relative
	// to the installed package's directory. The Contribution field of the same name carries the
	// grammar and the reasoning; `yolo check` is its one reader (MM-D16).
	ModelCatalog []string `json:"model_catalog,omitempty"`
	// Source, Build and Produces are a FORK's delivery (kind == "source"): the pinned source
	// address, the one build command line, and the home-relative paths the build must leave.
	// An Install of this kind exists only on a BASE pack's program that the selection's fork
	// rewrite replaced the delivery of (packload.ApplyForks); a fork pack's own contribution
	// projects to none. The Contribution fields of the same names carry the grammar.
	Source      string       `json:"source,omitempty"`
	Build       string       `json:"build,omitempty"`
	Produces    []string     `json:"produces,omitempty"`
	Inputs      []string     `json:"inputs,omitempty"`
	BuildCaches []BuildCache `json:"build_caches,omitempty"`
	// Patches and TagPrefix are a PATCHED FORK's series directory and optional release-tag prefix.
	// Follow is retained only for manifests from the retired source-rule field. All are empty for a plain fork.
	Patches   string `json:"patches,omitempty"`
	Follow    string `json:"follow,omitempty"` // retained to reject the retired manifest key
	TagPrefix string `json:"tag_prefix,omitempty"`
	// PatchBranch is a PATCH BRANCH fork's (docs/reference/patched-forks.md §3.5): the patch branch repository and branch
	// as the fork writes it, in place of Patches. The Contribution field of the same name carries the
	// grammar.
	PatchBranch string `json:"patch_branch,omitempty"`
	// PackFrom, PackRun and Prebuilt are a PACK-TREE PROGRAM's delivery (packtree.go, `via:
	// "pack"`): the pack-relative source directory, the file the program is relative to it, and the
	// per-platform downloads. Build carries its optional build line, and Produces its two
	// synthesized paths (PackTreeProduces). Its Kind is "source", so the source launcher, the
	// materialize and readiness serve it unchanged; every reader of a FORK's pin, source address
	// or recipe asks IsPackTree first and leaves it out (IsForkBuild). The Contribution fields
	// From, Run and Prebuilt carry the grammar.
	PackFrom string                   `json:"pack_from,omitempty"`
	PackRun  string                   `json:"pack_run,omitempty"`
	Prebuilt map[string]PrebuiltBuild `json:"prebuilt,omitempty"`
	// Formula and BrewPath are a HOMEBREW TAP PROGRAM's delivery (brew.go, `via: "brew"`):
	// Formula is the fully-qualified `owner/tap/name` formula and BrewPath is the optional clean
	// relative path inside the downloaded archive when the executable is not the unique file named
	// Bin (docs/reference/private-tap-programs.md PT-D13).
	Formula  string `json:"formula,omitempty"`
	BrewPath string `json:"brew_path,omitempty"`
	// PackRoot is a pack-tree program's pack root as loaded (packload's HonoredInstalls fills it),
	// which PackFrom is relative to: the host floor asks whether the source directory is there
	// without digesting it. "" for every other program, and when no loader filled it. Never
	// serialized.
	PackRoot string `json:"-"`
	// PackCommit is a pack-tree program's enclosing pack's full resolved git commit SHA (HonoredInstalls
	// fills it from Pack.Commit), exported to its build as YOLO_PACK_COMMIT. "" when the pack did not come
	// from a pinned git commit. Runtime-only: never serialized (PKC-D2).
	PackCommit string `json:"-"`
	// ForkedBy names the fork pack whose build this program is, "" for every program that is
	// not a fork's. Provenance only: every line that says what a source-built program is names
	// the pack that supplied its bytes, not only the pack that owns its name.
	ForkedBy string `json:"forked_by,omitempty"`
	// ForkRoot is the fork pack's root directory (Contribution.ForkRoot), which a patched fork's
	// Patches is relative to; "" for every program that is not a fork's. Never serialized.
	ForkRoot string `json:"-"`
	// ForkPatchBranchDir is the directory a relative `patch_branch` is resolved against
	// (Contribution.ForkPatchBranchDir); "" for every program that is not a fork's. Never serialized.
	ForkPatchBranchDir string `json:"-"`
	// ForkPatchBranchRepoIdentity is the host-established identity of a relative branch repository,
	// carried through the selected pack-tree record and never serialized.
	ForkPatchBranchRepoIdentity string `json:"-"`
	// Gate is NOT a manifest field, and no manifest can set it: the jail's launcher generator sets
	// it on its copy of an OWNING AGENT PACK's program when a patched extension that agent loads
	// has no build this launch (docs/reference/pi-extensions.md PPX-D18), and the launcher stops
	// before exec with it. "" for every program that may start.
	Gate string `json:"-"`
	// ModelMenu is the program's declared model menu, nil when it declares none. The
	// Contribution field of the same name carries the reasoning; the generated launcher is its
	// one reader (MM-D9, MM-D22).
	ModelMenu *ModelMenu `json:"model_menu,omitempty"`
	// LaunchSelection is how one `yolo host -p` launch hands the program the selection its config
	// surface's derive composes, nil when it declares none. The LaunchSelection type carries the
	// grammar; `yolo host --` is its one reader (docs/design/model-lists-and-pickers.md MM-D30).
	LaunchSelection *LaunchSelection `json:"launch_selection,omitempty"`
	// HostWrapper sets the pack-declared default for whether `yolo host apply` generates a host
	// PATH wrapper shim for this program (true when nil or true; false to omit by default).
	HostWrapper *bool `json:"host_wrapper,omitempty"`
}

// HostWrapperDefault reports whether this program is eligible for a host PATH wrapper by
// default (true unless the manifest explicitly declares host_wrapper = false).
func (in Install) HostWrapperDefault() bool {
	return in.HostWrapper == nil || *in.HostWrapper
}

// Refresh declares a program's PRE-LAUNCH REFRESH — a term coined here (2026-09-25) for the
// step docs/reference/pi-extensions.md §17.2 calls the execution tier: an argv the
// generated launcher runs the INSTALLED program with, before exec'ing it, to bring up to
// date what the program manages BESIDE ITSELF. Pi's extension packages are the case that
// bought it: `pi update --extensions` refreshes the workspace's own npm prefix and git
// checkouts (a machine-scoped store every jail read until XB-D14 of
// docs/reference/pi-extension-store-builds.md).
//
// It is not the update verb (Install.UpdateVerb), and the two must not be merged. The verb
// moves the PROGRAM, so it is gated by the program's own pin and stamp; a refresh moves the
// program's add-ons and leaves the binary alone, so it runs whether or not the binary is
// pinned, on a stamp of its own, and never through `yolo pack update`.
//
// What the launcher guarantees around it (§3.2–§3.3), none of which the pack can turn off:
// at most once per jail start, on a stamp kept beside Lock, so with the lock's scope;
// only when the jail's
// `agent_updates` policy lets this pack move; bounded by the launcher's UPDATE_TIMEOUT;
// stdin from /dev/null and stdout sent to stderr, so it can neither prompt nor pollute a
// piped launch; and only while holding Lock. Its failure is reported and the program
// launches anyway.
type Refresh struct {
	// Argv is the program's own argv for the refresh, with the bin omitted:
	// `["update", "--extensions"]` for pi. A vendor's words, so neither a closed enum nor a
	// string to split — the same reasoning as UpdateVerb. Required and non-empty.
	Argv []string `json:"argv"`
	// Lock is the home-relative path of the refresh's LOCK DIRECTORY, taken with a
	// non-blocking mkdir (§3.3): `.pi/.yolo-update.lock` for pi, the workspace's own state.
	//
	// ITS PARENT IS THE STORE THE REFRESH WRITES, and that is why a pack declares it rather
	// than core choosing one: the lock must live where every writer of that store can see
	// it, which is a directory the pack itself declared. The refresh's stamp and its
	// seen-content markers live beside it, in a yolo-named directory of that store
	// (entrypoint.RefreshStateDirName), so a throttle has the lock's scope (XB-D14 of
	// docs/reference/pi-extension-store-builds.md). The launcher never creates the parent — a
	// missing store is a fault to report, not a directory to invent in a per-workspace home —
	// and a refresh whose lock it cannot take does not run.
	//
	// ITS NAME MUST START WITH StoreBookkeepingPrefix, because the lock lives inside a store
	// that other code judges by its contents: a store the shared_directory hook shares holds
	// ONLY this lock while the first refresh runs (and after an interrupted one), and a lock
	// counted as content made that store "populated", so the hook discarded a workspace's
	// real tree in favor of an empty one. Required.
	Lock string `json:"lock"`
	// DueOnChange lists home-relative FILES whose content, when it differs from every
	// content a refresh has already SUCCEEDED for in the lock's store, makes the refresh due
	// regardless of the hourly stamp: `[".pi/agent/settings.json"]` for pi.
	//
	// It exists because the stamp alone lets a program install its add-ons OUTSIDE the lock.
	// Pi installs a newly configured extension itself, at startup, whenever the refresh is not
	// due; per workspace that was harmless, but a machine-shared store makes it two jails
	// cloning one checkout at once, where the loser's cleanup deletes the winner's tree
	// (docs/reference/pack-system.md, `program`, "the first-install race"). Watching the file
	// that names the add-ons routes their first install through the locked refresh.
	//
	// CONTENT, not mtime: yolo rewrites a composed config file on every boot, so its mtime
	// moves when nothing a refresh cares about did. The launcher records one marker per
	// content key beside the refresh stamp, only when a refresh exits 0, so a failed or
	// skipped refresh leaves the change due; an absent file has a content of its own, so
	// absent and present differ. Optional; omit it for a stamp-only refresh.
	DueOnChange []string `json:"due_on_change,omitempty"`
	// OnlyIf says when the refresh is WORTH RUNNING at all (docs/reference/pi-extension-store-builds.md
	// XB-D23): the launcher skips the refresh, and the second program process it costs, when none
	// of the named files holds any of the named strings. For pi: its user and project settings,
	// and the prefixes pi parses as a source it installs itself (`"npm:`, `"git:`, a URL), so a
	// workspace whose every extension is a tree yolo built refreshes nothing. nil runs the refresh
	// whenever it is due.
	OnlyIf *RefreshOnlyIf `json:"only_if,omitempty"`
	// SessionHomes are the pack's session-home declarations (Manifest.SessionHomes), projected
	// here by InstallContributions so the launcher resolves a watched file in DueOnChange or
	// OnlyIf.Files that lies under a declared directory under the declared variable when it is
	// set: a session reads its own copy of that file (docs/reference/per-session-profiles.md, Declared packs).
	// Never decoded: a manifest declares it as the top-level `session_homes`.
	SessionHomes []SessionHome `json:"-"`
}

// RefreshOnlyIf is a refresh's worth-running test (Refresh.OnlyIf): the refresh runs when any file
// it names holds any string it names, as fixed text; a file that is absent holds nothing.
type RefreshOnlyIf struct {
	// Files are home-relative files, as DueOnChange's are.
	Files []string `json:"files,omitempty"`
	// ProjectFiles are relative to the directory the program starts in — the one path a
	// declaration names outside the home, because that is where an agent reads its project's own
	// settings (pi: `.pi/settings.json`).
	ProjectFiles []string `json:"project_files,omitempty"`
	// Contains are the fixed strings, compared byte for byte; at least one.
	Contains []string `json:"contains"`
}

// StoreBookkeepingPrefix begins the name of every entry yolo itself keeps inside a
// directory that holds a TOOL's content — a pre-launch refresh's lock (Refresh.Lock), the
// shared_directory hook's incomplete-copy marker. Such an entry is never content: code that
// asks whether a store is empty skips it, and Refresh.Lock is refused without it so that
// question keeps a single answer.
const StoreBookkeepingPrefix = ".yolo-"

// SupportsPlatform reports whether this program's vendor publishes a build for the
// given GOOS/GOARCH pair.
//
// The SAME PREDICATE loopholedecl.Manifest.SupportsPlatform is, spelled here for the
// reason knownRestart's values are (this package imports none of the repo's world), and
// with the same two properties: an install declaring no `platforms` supports every
// platform, so a caller may ask unconditionally; an entry naming only a GOOS matches
// every architecture on it, because a Node CLI is OS-shaped far more often than it is
// machine-shaped. PURE, and passed the pair rather than reading runtime.GOOS, so every
// combination is testable from one process.
//
// The two spellings are held together by a test in the package that imports BOTH
// schemas (internal/entrypoint, the consumer) — the mechanism packload's
// TestCapabilityNameRulesAgree uses for the other rule this package may not import.
func (in Install) SupportsPlatform(goos, goarch string) bool {
	return publishedFor(in.Platforms, goos, goarch)
}

// UnpublishedReason reports WHY this program cannot be installed on goos/goarch, or "" when its
// vendor publishes a build there (or the pack declared no `platforms`, which means everywhere).
//
// THE ONE INSTALLABLE-PROGRAM PREDICATE (docs/plans/notch-convergence.md item 7, row B5), and the
// sentence that states its answer. A jail asks it before writing a lazy launcher
// (entrypoint's GenerateAgentLaunchers); the host asks it before offering an install
// (DepRequirement.UnpublishedReason, read by `yolo host apply` and `yolo check-deps` through
// internal/depcheck). The host used to ignore `platforms` altogether, so host apply offered to
// run a vendor installer for a build the vendor does not publish.
//
// The declared set is named beside this machine's platform, in one sentence, because that
// pairing is what makes a MISSPELLED entry visible — this package may not import
// loopholedecl's closed GOOS/GOARCH list, so the line stands in for it (`linux-x64` read next
// to `linux/amd64`). The closing clause is loopholedecl's own wording, for its own reason: the
// failure this field exists to end is a vendor's platform refusal misread as a missing
// prerequisite, and the sentence has to say there is nothing to install or the reader spends
// the afternoon proving it.
func (in Install) UnpublishedReason(goos, goarch string) string {
	return unpublishedReason(in.Platforms, goos, goarch)
}

// publishedFor is SupportsPlatform's body over a bare `platforms` list, shared with
// DepRequirement so the two projections of one `program` contribution answer alike.
func publishedFor(platforms []string, goos, goarch string) bool {
	if len(platforms) == 0 {
		return true
	}
	for _, entry := range platforms {
		want, wantArch, _ := strings.Cut(entry, "/")
		if want != goos {
			continue
		}
		if wantArch == "" || wantArch == goarch {
			return true
		}
	}
	return false
}

// unpublishedReason is UnpublishedReason's body over a bare `platforms` list.
func unpublishedReason(platforms []string, goos, goarch string) string {
	if publishedFor(platforms, goos, goarch) {
		return ""
	}
	declared := append([]string(nil), platforms...)
	sort.Strings(declared)
	return "the pack declares its vendor publishes for " + strings.Join(declared, ", ") +
		" and this machine is " + goos + "/" + goarch + " — nothing is missing on this " +
		"machine and nothing can be installed to fix it"
}

// PlatformsDeclared returns the declared platform strings, sorted, for a message that
// has to say what IS published. Empty when the install declares none (i.e. every
// platform), so a caller rendering "publishes for <joined>" must check that first
// rather than reading an empty list as "nothing" — loopholedecl's same-named accessor
// carries the identical caveat.
func (in Install) PlatformsDeclared() []string {
	out := append([]string(nil), in.Platforms...)
	sort.Strings(out)
	return out
}

// DefaultVersionsDirFor is the home-relative versions directory a program that declares none
// is pruned in: `.local/share/<bin>/versions`, the layout the V-axis prune was written against.
func DefaultVersionsDirFor(bin string) string {
	return path.Join(".local", "share", bin, "versions")
}

// VersionsDirOrDefault returns the declared versions directory, or DefaultVersionsDirFor(Bin)
// when the program declares none. Every reader goes through it, so the default has one spelling.
func (in Install) VersionsDirOrDefault() string {
	if in.VersionsDir != "" {
		return in.VersionsDir
	}
	return DefaultVersionsDirFor(in.Bin)
}

// InstallerEnvHomePath reads one InstallerEnv value: for `~` or a value starting `~/` it returns
// the part after the `~` ("" or "/<rest>") and true, meaning the value is that path under the
// home the installer runs with; for anything else it returns v and false, a literal. The one
// spelling of the grammar, so the launcher that expands it and any reader that reports it agree.
func InstallerEnvHomePath(v string) (string, bool) {
	if v == "~" || strings.HasPrefix(v, "~/") {
		return v[1:], true
	}
	return v, false
}

// Mount stages one of the pack's own files or directories and mounts it read-only.
type Mount struct {
	// From is the pack-relative source path.
	From string `json:"from"`
	// To is the home-relative jail destination.
	To string `json:"to"`
	// HostOverlay is an optional host-home path whose content is PREPENDED to the
	// staged file (the "your own AGENTS.md first, then the pack's" case).
	//
	// Part of the credential boundary: it reads the host home, so it obeys the same
	// origin rule as HostFiles.
	HostOverlay string `json:"hostOverlay,omitempty"`
}

// HostFile is one host-home file to mount read-only into the jail.
type HostFile struct {
	// From is the host-home-relative source (e.g. ".claude/settings.json").
	From string `json:"from"`
	// Optional and SamePlatform are a `mount` contribution's modifiers (Contribution.Optional,
	// Contribution.SamePlatform), carried so the delivery decider and the footprint see them.
	// Zero on a reads-host file, which has no delivery gate.
	Optional     bool `json:"optional,omitempty"`
	SamePlatform bool `json:"same_platform,omitempty"`
	// To is the jail destination under /ctx. Empty means
	// /ctx/host-<the pack's STAGED DIRECTORY>/<basename> — the directory, not the pack's
	// name: the two differ for a name yolo's staging escaping alters, and only the
	// directory is a string both halves can derive (packload.Pack.StagedSlug). Every pack
	// yolo ships sets `to` explicitly, so this default is a user-pack path.
	To string `json:"to,omitempty"`
}

// Decode parses a manifest, reporting EVERY problem rather than the first so a pack
// author fixing one gets the whole list instead of one edit-check cycle per mistake.
//
// Strict about unknown fields: a misspelled key would otherwise be a declaration that
// silently does nothing, and the author would have no signal at all.
//
// Use DecodeTolerant instead when reading a manifest that some OTHER build wrote — see its
// doc for why the strictness has to stop at the version boundary.
func Decode(data []byte) (*Manifest, []string) {
	clean, err := cleanJSON5(data)
	if err != nil {
		return nil, []string{ManifestName + ": " + err.Error()}
	}
	return decodeStrictClean(clean)
}

// decodeStrictClean is Decode for a manifest already in the clean JSON cleanJSON5 returns. A
// caller whose bytes came from json.Marshal skips the JSON5 pass, which is an identity on them.
func decodeStrictClean(clean []byte) (*Manifest, []string) {
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(clean))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, []string{ManifestName + ": " + err.Error() + unknownFieldHint(err)}
	}
	m.markRetiredFollowFields(clean)
	problems := append(m.retiredFieldProblems(), m.installHintProblems()...)
	m.setLegacyOrigin()
	m.projectMCPAuth()
	return &m, append(problems, m.Validate()...)
}

// unknownFieldHint is the next step a strict decode's unknown-field refusal names, "" for any
// other decode error (docs/reference/patched-forks.md PF-D1). A field this build does not know is
// either a typo or a field a NEWER yolo reads — a pack published for a newer yolo, such as a
// patched fork's `patches` read by a yolo older than the mode — and encoding/json's bare
// `json: unknown field "x"` names neither. It helps the next new field, not one an older binary
// already refuses.
//
// A field this build RENAMED (renames.go) is neither, and updating yolo cannot help it: the hint
// names the new spelling instead.
func unknownFieldHint(err error) string {
	field := unknownFieldName(err)
	if field == "" {
		return ""
	}
	if step := renameStep(field); step != "" {
		return " — " + step
	}
	return " — check its spelling; if the pack was written for a newer yolo, that yolo may read " +
		"this field: update yolo"
}

// retiredFieldProblems reports a field this build has RETIRED — decodable, so the strict
// decoder does not answer it with an unhelpful `json: unknown field`, but refused with the
// migration named.
//
// AUTHORING-ONLY, and that boundary is the whole point rather than a detail. It is NOT part of
// Validate, so DecodeTolerant does not run it: a retired field is a VERSION-SKEW fact, which is
// exactly the class the tolerant decoder exists to survive. Making it a validation problem
// reproduced the original `tier` incident in mirror image — a manifest yolo SHIPS gained
// `skills_tier`, and an older baked entrypoint reading the newly-staged tree refused it:
//
//	yolo-entrypoint: refusing to start the jail: 2 boot step(s) failed:
//	  - load_packs: pack claude: contributes[2]: "tier" is no longer a contribution field …
//
// Caught by running a nested jail against the previous baked image. The asymmetry is right in
// both directions: an author must hear that their declaration is retired, and a jail must still
// boot when the two ends of the version boundary disagree about which fields exist.
func (m *Manifest) markRetiredFollowFields(clean []byte) {
	var raw struct {
		Contributes []map[string]json.RawMessage `json:"contributes"`
	}
	if json.Unmarshal(clean, &raw) != nil {
		return
	}
	for i, fields := range raw.Contributes {
		if i >= len(m.Contributes) {
			continue
		}
		if _, present := fields["follow"]; present {
			m.Contributes[i].FollowSet = true
		}
		if _, present := fields["tag_prefix"]; present {
			m.Contributes[i].TagPrefixSet = true
		}
	}
}

func (m *Manifest) retiredFieldProblems() []string {
	var problems []string
	for i, c := range m.Contributes {
		if c.Follow != "" || c.FollowSet {
			problems = append(problems, retiredFollowProblem(fmt.Sprintf("contributes[%d]", i)))
		}
		if c.Tier != "" {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: \"tier\" moved to the top of the manifest. Remove it here, "+
					"and write skills_tier = %q at the top level.", i, c.Tier))
		}
		if c.RequiresProvider != "" {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: \"requires_provider\" was renamed. A [[profile]] table must "+
					"name its provider: write name = %q and provider = %q. Run `yolo pack migrate <path>` "+
					"on the pack's directory to convert a legacy pack.json to pack.toml.",
				i, c.Name, c.RequiresProvider))
		}
		// The two body halves the profile kind carried and no kind carries any more. The
		// refusal names the modifier each half becomes, because that IS the migration:
		// a body gated on a profile name is a contribution with `profile` set, not a
		// variant (§5.2's decomposition table).
		if len(c.Launch) > 0 {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: a profile no longer takes \"launch\". Move the flags to a "+
					"separate launch entry, and set its \"profile\" to this profile's name.", i))
		}
		if len(c.Env) > 0 {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: a profile no longer takes \"env\". Move the variables to a "+
					"separate env entry (as \"vars\", not \"env\"), and set its \"profile\" to this "+
					"profile's name.", i))
		}
		// A retired hook NAME, not a retired field — the same class one level down, and
		// it lands here rather than in validateContribution for exactly the reason this
		// function exists: the authoring path must name the replacement, and the jail
		// path must not treat a staged older manifest as a fatal boot problem
		// (DecodeTolerant skips it instead).
		if msg := RetiredHook(c.Hook); msg != "" {
			problems = append(problems, fmt.Sprintf("contributes[%d]: %s", i, msg))
		}
	}
	return problems
}

// DecodeTolerant parses a manifest, SKIPPING the contributions whose kind, `via` or field this
// build does not know, and IGNORING a pack-wide field it does not know, each reported in
// `skipped` (a contribution of a kind that only restricts is kept without the field instead:
// DecodeForUse, which the host's use read runs, says which).
//
// The strictness in Decode is right for authoring — a misspelled key that silently does
// nothing is the worst outcome for a pack author — but it is wrong across a VERSION
// BOUNDARY, and the jail is exactly that. The host CLI and the in-jail `yolo-entrypoint`
// come from different places (the CLI is `go install`ed or freshly built; the entrypoint is
// baked into the image at the last `just load`), so a newer CLI staging a pack that uses a
// newer manifest field is a NORMAL state, not a corruption.
//
// Verified the hard way: adding the `tier` field to `skills` made every jail refuse to start
// against an older baked image —
//
//	yolo-entrypoint: refusing to start the jail: 2 boot step(s) failed:
//	  - load_packs: pack claude: pack.json: json: unknown field "tier"
//
// with no route to recovery except rebuilding the image, since the failing manifest is one
// yolo SHIPS. A field the entrypoint cannot use is a feature it cannot render, which is a
// degraded jail; a field it refuses to read is no jail at all. The first is recoverable and
// the second is not, so the version boundary reads tolerantly.
//
// An unknown `via` VALUE on a `program` is the same class one level DOWN, and it was paid
// here ahead of the third delivery mechanism rather than after it (program-delivery.md §6.2,
// risk R6); the third, a fork's `source`, has since arrived. `via` is a closed set, so a pack
// declaring `via: "uv"` staged for an
// older baked entrypoint would be a refused boot — the `tier` shape a fourth time. An EMPTY
// `via` is NOT skew and stays a hard problem on both paths: a program that names no
// mechanism installs nothing, which is a defect both ends of the version boundary understand.
//
// An unknown contribution KIND is the same class, one level up (docs/reference/loophole-system.md#strict-and-tolerant-and-why-both —
// the `tier` incident's shape, third time): a newer build's kind staged for an older baked
// entrypoint is skew, not corruption, and validating it as structure made the jail refuse
// to boot. So a contributes entry whose kind this build does not know is DROPPED from the
// returned manifest and reported in `skipped`, one note per entry, naming the kind — never
// returned as a problem, because the boot path treats any problem as fatal (A12). The
// asymmetry is right in both directions: an author must hear that their declaration is
// unknown (Decode → Validate still refuses it loudly), and a jail must boot when the two
// ends of the version boundary disagree about which kinds exist.
//
// Structural validation still runs over what is KEPT, so a manifest that is malformed in a
// way BOTH builds understand (a missing "kind", a missing required field) still fails
// loudly here — with each problem labeled by the entry's ORIGINAL index, the one the
// author sees in pack.json.
func DecodeTolerant(data []byte) (m *Manifest, problems, skipped []string) {
	m, problems, skipped, _ = decodeTolerantWithIndexes(data)
	return m, problems, skipped
}

func decodeTolerantWithIndexes(data []byte) (m *Manifest, problems, skipped []string, retainedIndexes []int) {
	clean, err := cleanJSON5(data)
	if err != nil {
		return nil, []string{ManifestName + ": " + err.Error()}, nil, nil
	}
	return decodeTolerantClean(clean)
}

// decodeTolerantClean is decodeTolerantWithIndexes for a manifest already in clean JSON.
func decodeTolerantClean(clean []byte) (m *Manifest, problems, skipped []string, retainedIndexes []int) {
	man, fields, skipped, err := readManifest(clean)
	if err != nil {
		return nil, []string{ManifestName + ": " + err.Error()}, nil, nil
	}
	man.setLegacyOrigin()
	// A FIELD this build does not know, which json.Unmarshal above ignores, is the same class as
	// an unknown kind one level down, and is read as the host's use read reads it
	// (DecodeForUse, docs/reference/patched-forks.md PF-D68 and PF-D69), so a jail renders what
	// its launch said it would: the contribution holding it is skipped and named, unless its
	// kind only restricts the agent, which is kept without the field. It used to be ignored in
	// silence here, which rendered a contribution with half its declaration, and that half could
	// be one validation refuses, which failed the boot.
	skipped = append(skipped, stripDirectoryEntryUnknownFields(man.Contributes)...)
	problems = append(man.validateAgent(), man.validateSkillsTier()...)
	problems = append(problems, man.validateSupersedes()...)
	problems = append(problems, man.validateNeeds()...)
	problems = append(problems, man.validateMCPRemoteTransports()...)
	if len(man.Exposes) > 0 {
		keptSlots := make([]Slot, 0, len(man.Exposes))
		for i, s := range man.Exposes {
			if note := unknownAcceptsSkip(i, s); note != "" {
				skipped = append(skipped, note)
				continue
			}
			problems = append(problems, validateSlot(fmt.Sprintf("exposes[%d]", i), s)...)
			keptSlots = append(keptSlots, s)
		}
		if len(keptSlots) != len(man.Exposes) {
			man.Exposes = keptSlots
		}
	}
	kept := make([]Contribution, 0, len(man.Contributes))
	index := make([]int, 0, len(man.Contributes))
	skippedService := -1
	firstAutonomy := -1
	firstMCPAuth := -1
	for i, c := range man.Contributes {
		if c.Kind != "" && !KnownKind(c.Kind) {
			// A RETIRED kind is skipped exactly like an unknown one — the boot must not
			// fail on either — but its note says the truth about it. "a build that knows
			// the kind will render it" is a promise no build can keep once the kind is
			// gone, and a note that sends a reader looking for a newer yolo is worse than
			// none. ValidateKind carries the same text on the authoring path.
			if msg := RetiredKind(c.Kind); msg != "" {
				skipped = append(skipped, fmt.Sprintf(
					"contributes[%d]: yolo skipped this entry, and no yolo version will use kind %q again. %s",
					i, c.Kind, msg))
				continue
			}
			skipped = append(skipped, unknownKindNote(i, c.Kind))
			continue
		}
		if msg := RetiredHook(c.Hook); msg != "" {
			// The RETIRED-hook twin of the retired-KIND skip above, and it must stay a
			// skip rather than a problem: the boot path treats any problem as fatal
			// (A12), so refusing here would brick every jail whose staged tree still
			// carries the name — the `tier` incident's shape, which is the whole reason
			// this decoder is tolerant. The note says the truth: no build will run it
			// again, so a reader is not sent looking for a newer yolo.
			skipped = append(skipped, fmt.Sprintf(
				"contributes[%d]: skipping retired hook %q — this hook is not run, and "+
					"no build will run it again. %s", i, c.Hook, msg))
			continue
		}
		if note := unknownViaSkip(i, c); note != "" {
			skipped = append(skipped, note)
			continue
		}
		if note, keep := unknownFieldSkip(i, c, fieldAt(fields, i)); note != "" {
			skipped = append(skipped, note)
			if !keep {
				skippedService = serviceSkipped(skippedService, i, c)
				continue
			}
		}
		if trimmed, notes := unknownWireAPISkip(i, c); len(notes) > 0 {
			skipped = append(skipped, notes...)
			c = trimmed
		}
		// A SECOND autonomy contribution is dropped here rather than kept for the readers to
		// ignore: PostureFor and ListContributions read the first, and FootprintOf walks every
		// contribution, so keeping it would disclose postures no notch renders. Skipped, not a
		// problem, for the boot's sake; the strict path refuses it (validateSingleAutonomy).
		if note := secondAutonomySkip(i, c, firstAutonomy); note != "" {
			skipped = append(skipped, note)
			continue
		}
		if c.Kind == KindAutonomy {
			firstAutonomy = i
		}
		if note := secondMCPAuthSkip(i, c, firstMCPAuth); note != "" {
			skipped = append(skipped, note)
			continue
		}
		if c.Kind == KindMCPAuth {
			firstMCPAuth = i
		}
		if slot, shadowed := man.legacySlotShadowed(c); shadowed {
			skipped = append(skipped, fmt.Sprintf(
				"contributes[%d]: skipping legacy %s destination for agent %q — shadowed by exposes slot %q",
				i, c.Kind, c.Agent, slot.Name))
			continue
		}
		if len(c.To) > 1 {
			c.To = deduplicateSlotTargets(c.To)
		}
		problems = append(problems, validateContributionAtWithPackAgent(i, c, man.Agent)...)
		problems = append(problems, mcpContributionProblems(fmt.Sprintf("contributes[%d]", i), c)...)
		kept = append(kept, c)
		index = append(index, i)
	}
	// A sibling that cannot work without a skipped contribution is skipped too, as the host's use
	// read skips it (dependentSkips, PF-D76).
	kept, index, notes := dependentSkips(kept, index, skippedService)
	skipped = append(skipped, notes...)
	if len(skipped) > 0 {
		man.Contributes = kept
	}
	man.projectMCPAuth()
	return &man, problems, skipped, index
}

// unknownViaSkip returns the skew note for a `program` whose `via` names a delivery
// mechanism this build does not know, or "" when there is nothing to skip.
//
// The VALUE-level twin of the unknown-KIND rule in DecodeTolerant, deliberately kept
// beside it: both drop the contribution and report it, and the strict path
// (validateContribution) still refuses both loudly, so an author hears and a jail boots.
//
// An empty `via` returns "" — it is a hard problem on BOTH paths, never skew.
//
// The set it tests against is KnownVia's and not a third spelling of the two values:
// the day a `uv` lands, this skip and validateContribution's refusal have to change
// together or a manifest validates for its author and installs nothing in the jail
// (knownVias in contributes.go records the measurement).
func unknownViaSkip(i int, c Contribution) string {
	if c.Kind != KindProgram || c.Via == "" || KnownVia(c.Via) {
		return ""
	}
	return fmt.Sprintf(
		"contributes[%d]: this yolo does not know via %q for program %q, so it skipped "+
			"this entry. Update yolo to use it.", i, c.Via, c.Bin)
}

// unknownWireAPISkip returns the provider contribution with every endpoint's wire_api
// naming a protocol this build does not know DROPPED — the endpoint keeps its base_url,
// the provider keeps everything else — plus one skew note per dropped value, or (c, nil)
// when there is nothing to drop.
//
// The VALUE-level twin of unknownViaSkip, one grain finer: an unknown via costs the
// whole program, an unknown wire_api costs only the protocol CLAIM of one endpoint, and
// in both cases the rest of the contribution renders exactly as declared. A skip that took the provider with it would unresolve every profile naming
// it for want of a protocol name no build was going to speak; a skip that took the
// endpoint would drop a base_url this build renders fine.
//
// What the degradation costs is real and worth naming: the composed providers table
// carries the endpoint with no `wire_api` (shippedProviderEntry omits the empty field),
// so the consumer's own default protocol applies — a jail that talks, possibly in the
// wrong dialect, rather than a jail that refuses to boot.
//
// An EMPTY value drops nothing — it is the absent claim, not skew (see KnownWireAPI for
// why this field's empty value is nobody's problem, unlike `via`'s).
//
// Membership is KnownWireAPI's and not a second spelling of the set: the strict
// validator (validateProviderEndpoints) and this skip have to change together or a
// manifest validates for its author and declares no protocol in the jail (knownVias
// records the `via` measurement of that drift).
func unknownWireAPISkip(i int, c Contribution) (Contribution, []string) {
	if c.Kind != KindProvider || len(c.Endpoints) == 0 {
		return c, nil
	}
	var notes []string
	trimmed := make(map[string]ProviderEndpoint, len(c.Endpoints))
	for _, proto := range sortedKeys(c.Endpoints) {
		ep := c.Endpoints[proto]
		if ep.WireAPI != "" && !KnownWireAPI(ep.WireAPI) {
			notes = append(notes, fmt.Sprintf(
				"contributes[%d]: this yolo does not know wire_api %q for provider %q "+
					"(endpoints[%q].wire_api), so it ignored it. The endpoint declares no wire "+
					"protocol and the agent's own default applies. Update yolo to use it.",
				i, ep.WireAPI, c.Name, proto))
			ep.WireAPI = ""
		}
		trimmed[proto] = ep
	}
	if notes == nil {
		return c, nil
	}
	out := c
	out.Endpoints = trimmed
	return out, notes
}

// Validate reports every structural problem — the pack-level fields, then per-kind over
// contributes[].
func (m *Manifest) Validate() []string {
	problems := m.validateAgent()
	problems = append(problems, m.validateSkillsTier()...)
	problems = append(problems, m.validateSupersedes()...)
	problems = append(problems, m.validateNeeds()...)
	problems = append(problems, m.validateMCPRemoteTransports()...)
	problems = append(problems, m.validateFormerly()...)
	problems = append(problems, m.validateExposes()...)
	problems = append(problems, m.validateContributions()...)
	problems = append(problems, m.validateModelListChecks()...)
	problems = append(problems, m.validateLaunchComputed()...)
	problems = append(problems, m.validateProviderKeys()...)
	problems = append(problems, m.validateProviderEnv()...)
	problems = append(problems, m.validateSessionHomes()...)
	problems = append(problems, m.validatePerSetupState()...)
	problems = append(problems, m.validateSessionPaths()...)
	problems = append(problems, m.validateHostKeychainEnv()...)
	problems = append(problems, m.validateUpdateProbes()...)
	problems = append(problems, m.validateAdvisoryMinVersions()...)
	problems = append(problems, m.validateWorkspaceMCPSources()...)
	problems = append(problems, m.validateWorktreeRoots()...)
	problems = append(problems, m.validateDirectoryCredentials()...)
	return append(problems, m.validateMCP()...)
}

// validateSkillsTier rejects a misspelled `skills_tier`.
//
// An ERROR, not a silent downgrade, for the reason the per-contribution field's check gave and
// one more the move makes sharper: this is now a PACK-level declaration, so reading it as flat
// would unnamespace every skill the pack ships at every destination — and the author's only
// symptom would be collisions they did not cause.
//
// THE ENUM IS SKEW-SENSITIVE, and this check runs unconditionally on the TOLERANT path too.
// That is right while there are exactly two values (a third spelling is a typo both ends of
// the version boundary agree about), and it becomes the `tier` incident a FOURTH time the day
// a third tier VALUE ships: a newer host staging it bricks every jail on a pre-`just load`
// image, exactly as an unknown contribution kind used to
// (docs/reference/loophole-system.md#strict-and-tolerant-and-why-both).
// Whoever adds a value extends the tolerance first — unknown values skipped-and-reported
// under DecodeTolerant, refused loudly under Decode — and only then the value.
func (m *Manifest) validateSkillsTier() []string {
	switch m.SkillsTier {
	case "", "flat", "namespaced":
		return nil
	}
	return []string{fmt.Sprintf("skills_tier: unknown tier %q (flat or namespaced)", m.SkillsTier)}
}

// WantsNamespacedSkills reports whether this pack opted in to namespacing. THE accessor for
// the tier, so no reader compares the string itself — the `tier` field this replaced was read
// in four places and one of them (mergedest's inheritance) is exactly what S2 removed.
func (m *Manifest) WantsNamespacedSkills() bool { return m.SkillsTier == "namespaced" }

// appendPathProblems rejects a path that escapes the tree it is relative to.
//
// Absolute paths and `..` are both refused: every path in a manifest is relative to
// either the pack root, the jail home, or the host home, and a pack must not be able
// to reach outside whichever one it was given. A fetched pack could otherwise name
// "../../etc/shadow" and have core mount it.
func appendPathProblems(problems []string, field, p string) []string {
	if p == "" {
		return problems
	}
	if strings.HasPrefix(p, "/") {
		return append(problems, field+": must be relative, not absolute ("+p+")")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return append(problems, field+": must not contain \"..\" ("+p+")")
		}
	}
	if strings.Contains(p, ":") {
		// A colon would be parsed as a mount-option separator by the container
		// runtime, silently turning part of the path into a flag.
		return append(problems, field+": must not contain \":\" ("+p+")")
	}
	return problems
}

// appendJailPathProblems refuses a home-relative destination that would land on the
// jail's PATH — the dir itself, a parent of it, or anything inside it.
//
// All three, because all three reach PATH. Naming `.local/bin` IS the PATH dir; naming
// `.local` mounts a tree whose own `bin/` then sits on PATH; naming `.local/bin/tools`
// puts files in it. A rule that caught only the exact match would be a rule an author
// routes around by accident on the first try.
//
// THE REFUSAL POINTS AT `program`, because that is what this is for. A name on PATH is
// something a pack DECLARES (kind "program": it owns the launcher filename, it is
// exclusive by that name, it is disclosed at launch and recorded in the footprint), not
// something it achieves by dropping a file where the shell will find it. The second
// route claims nothing, collides silently, and makes the footprint a lie. It is NOT a
// containment boundary and the message must never imply one — see paths.JailPathHomeDirs.
func appendJailPathProblems(problems []string, field, p string) []string {
	if p == "" {
		return problems
	}
	clean := path.Clean(strings.TrimPrefix(path.Clean("/"+filepath.ToSlash(p)), "/"))
	if clean == "" || clean == "." {
		return problems
	}
	for _, dir := range paths.JailPathHomeDirs {
		if clean == dir ||
			strings.HasPrefix(clean, dir+"/") || // inside a PATH dir
			strings.HasPrefix(dir, clean+"/") { // a parent of one
			return append(problems, field+": "+p+" is on the jail's PATH (~/"+dir+
				"). A pack puts a name on PATH by DECLARING it — kind \"program\", which "+
				"owns the launcher and says so in the footprint — not by delivering a file "+
				"where the shell happens to look.")
		}
	}
	return problems
}

// knownHook reports whether a hook name may appear in a manifest at all — which is TRUE
// for a RETIRED name as well as a live one, and that is deliberate rather than a leak.
//
// The caller's generic diagnostic is "unknown hook %q", and a boolean cannot carry a
// migration. Answering false for a retired name would print that sentence BESIDE the
// retirement message retiredFieldProblems already emits on the same path, so an author
// would be told their declaration is both retired (with the replacement named) and
// unknown (with the whole vocabulary implied). retiredKinds settled that trade for kinds
// — "one message, not two" — and this is the same trade for a hook name.
//
// Nothing renders a retired hook as a result: the strict path (Decode) has already
// refused the manifest, and the tolerant path (DecodeTolerant) SKIPS the contribution
// before it is kept, so it never reaches the entrypoint's hook dispatch.
func knownHook(name string) bool {
	if _, retired := retiredHooks[name]; retired {
		return true
	}
	for _, k := range KnownHooks {
		if k == name {
			return true
		}
	}
	return false
}

// The two placeholders a LaunchSelection argv word spells: LaunchSelectionValue for a value, and
// LaunchSelectionKey for the dotted path of the leaf whose value it is (the `each` form only).
const (
	LaunchSelectionValue = "{value}"
	LaunchSelectionKey   = "{key}"
)

// LaunchSelection declares a program's LAUNCH SELECTION — a term coined here (2026-10-05) for the
// selection a program's config-surface derive composes for ONE `yolo host` launch, handed to that
// launch's process as argv words or environment variables instead of being written into the
// program's config files (docs/design/model-lists-and-pickers.md MM-D30, OQ-MM5). It is what lets a
// `yolo host -p <profile> -- <bin>` move a program whose provider and model live in its own config
// file (codex's `model_provider`, opencode's `model`, pi's `defaultProvider`), which only `yolo
// host apply` writes, and only for the configured profile (host-agent-environment.md OQ-HC3).
//
// WHAT IS HANDED, all of it composed by the pack's own derive over the launch's own tables, as a
// jail's boot composes it (MM-D24's one code path), and none of it written:
//
//   - the reserved `selection` namespace the derive returns for Surface (agentcfg.SelectionKey),
//     with Defaults filling a key it omits;
//   - when Rows is set, each row of Surface's Rows.Table whose key a Rows.NamedBy selection value
//     names (a provider entry the selection points at), since the program reads the selection
//     against rows the configured file may not hold;
//   - when Surfaces is set, each further computed surface's whole content, as this launch's
//     derive composes it, in the variable that surface names.
//
// HOW, by exactly one of three forms, each a fact about how a release of the program reads a
// one-launch override, so the words are the pack's (AGENTS.md, "Core does not know what an agent
// is"):
//
//   - Each: argv words repeated for every leaf of the selection and the rows, `{key}` the leaf's
//     dotted path and `{value}` its value in Surface's codec: `["-c", "{key}={value}"]` for codex,
//     whose `-c` takes a dotted TOML path and a TOML value.
//   - Flags: argv words per selection key, `{value}` the value as a plain word, an array's items
//     joined by commas: `--provider {value}` for pi. A key no entry names is not handed; a flag's
//     optional `requires` keys must also be present before it is handed.
//   - Env: one variable that receives the selection and the rows as one document in Surface's
//     codec: OPENCODE_CONFIG_CONTENT for opencode.
//
// WHAT THE LAUNCH GUARANTEES around it, none of which the pack can turn off: it hands anything
// only when a `-p` was typed and what it would hand differs from what the configured profile
// composes, so a wrapped launch and a bare `yolo host --` leave the program on its file; argv
// words go right after argv[0], so a user's own later flag of the same name still wins, and none
// go in front of a word Subcommands names; every handoff is disclosed (a launch has no quiet
// mode); YOLO_NO_LAUNCH_FLAGS=1 skips it and says so; in a jail it does nothing, the jail's own
// render having written the -p's selection already; and `yolo host env`, which carries no argv,
// exports the env form and names the launch for the others.
type LaunchSelection struct {
	// Surface is the home-relative path of the program's config surface whose derive composes the
	// selection: `.codex/config.toml` for codex. The path must be one of the pack's own `config`
	// surfaces, which the launch checks when it runs the derive.
	Surface string `json:"surface"`
	// Each is the per-leaf argv form. See the type.
	Each []string `json:"each,omitempty"`
	// Flags is the per-key argv form, in the order the words are handed. See the type.
	Flags []LaunchSelectionFlag `json:"flags,omitempty"`
	// Env is the document form's variable name. See the type.
	Env string `json:"env,omitempty"`
	// Rows, when set, is the table whose entries the selection names, handed beside it.
	Rows *LaunchSelectionRows `json:"rows,omitempty"`
	// Defaults are selection keys and the value handed when the launch's selection omits one,
	// standing for what a jail's render does by clearing a key yolo wrote earlier (the selection's
	// deselect rule): `{"model_provider": "openai"}` for codex, whose subscription selection names
	// no provider and whose file may name another.
	Defaults map[string]string `json:"defaults,omitempty"`
	// Surfaces maps a further config surface's home-relative path to the variable that carries
	// its content for this launch: pi's model-list files, which pi's extensions read from the
	// variable before the file. Each path must be a computed surface of the pack.
	Surfaces map[string]string `json:"surfaces,omitempty"`
	// Computed are the program's LAUNCH COMPUTED FLAGS (LaunchComputedFlag), projected from the
	// pack-wide `launch_computed` (Manifest.LaunchComputedByBin) and never read from the
	// contribution itself: computed keys of Surface's layer handed after the selection's words.
	Computed []LaunchComputedFlag `json:"-"`
	// Subcommands are the words a release of the program reads as a subcommand only when it is
	// argv[1], where argv words the launch put right after argv[0] would push it out and the
	// program would take it for something else: pi 1.0.1 reads `pi --provider zai update` as a
	// session whose first prompt is "update". A launch whose argv[1], as the user typed it, is one
	// of them hands nothing of the selection, argv or variables, and says so, so the subcommand
	// runs as typed. Only an argv form (Each, Flags) takes it, since the Env form moves no word.
	Subcommands []string `json:"subcommands,omitempty"`
}

// LaunchSelectionFlag is one selection key's argv words in the Flags form.
type LaunchSelectionFlag struct {
	// Key is the selection key handed: `defaultProvider` for pi.
	Key string `json:"key"`
	// Argv is the words, one holding LaunchSelectionValue: `["--provider", "{value}"]`.
	Argv []string `json:"argv"`
	// Requires are selection keys that must be present before this flag is handed.
	Requires []string `json:"requires,omitempty"`
}

// LaunchSelectionRows names the rows a selection points at.
type LaunchSelectionRows struct {
	// Table is Surface's top-level table of rows keyed by provider: `model_providers` for codex.
	Table string `json:"table"`
	// NamedBy is the selection keys whose value (or, for an array, whose items) name a row of
	// Table: `["model_provider"]` for codex. A name with no row hands none.
	NamedBy []string `json:"named_by"`
}

// launchSelectionProblems refuses a `launch_selection` no launch could hand: on a kind with no
// program, with a surface path that is not a clean home-relative file path, with no form or more
// than one, a form whose words never carry a value (or, for `each`, never name the leaf), a row
// declaration the Flags form has no word for, an empty key or variable name, a flag requirement
// that names no declared flag key or names one twice, two surfaces handed in one variable, or a
// subcommand word that is empty, a flag, named twice, or declared for the Env form, which moves no
// word.
func launchSelectionProblems(label string, c Contribution) []string {
	ls := c.LaunchSelection
	if ls == nil {
		return nil
	}
	if c.Kind != KindProgram {
		return []string{fmt.Sprintf("%s: kind %q does not take \"launch_selection\" — it hands a "+
			"PROGRAM's selection to one launch of it, so only \"program\" has a launch to hand it to",
			label, c.Kind)}
	}
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: \"launch_selection\" "+format, append([]any{label}, args...)...))
	}
	if prob := homeRelativeFileProblem(ls.Surface); prob != "" {
		add("\"surface\" %s", prob)
	}
	forms := 0
	for _, set := range []bool{len(ls.Each) > 0, len(ls.Flags) > 0, ls.Env != ""} {
		if set {
			forms++
		}
	}
	switch {
	case forms == 0:
		add("names no way to hand the selection: give exactly one of \"each\", \"flags\" or \"env\"")
	case forms > 1:
		add("names more than one way to hand the selection: give exactly one of \"each\", \"flags\" or \"env\"")
	}
	words := func(field string, argv []string, needKey bool) {
		value, key := false, false
		for _, w := range argv {
			if w == "" {
				add("%s has an empty word", field)
			}
			value = value || strings.Contains(w, LaunchSelectionValue)
			key = key || strings.Contains(w, LaunchSelectionKey)
		}
		if !value {
			add("%s must carry the value with %q in one of its words", field, LaunchSelectionValue)
		}
		if needKey && !key {
			add("%s must name the leaf with %q in one of its words, or every leaf is handed the same words",
				field, LaunchSelectionKey)
		}
	}
	if len(ls.Each) > 0 {
		words("\"each\"", ls.Each, true)
	}
	flagged := map[string]bool{}
	for _, f := range ls.Flags {
		if f.Key != "" {
			flagged[f.Key] = true
		}
	}
	seen := map[string]bool{}
	for i, f := range ls.Flags {
		field := fmt.Sprintf("\"flags\"[%d]", i)
		if f.Key == "" {
			add("%s names no \"key\"", field)
		} else if seen[f.Key] {
			add("%s hands key %q a second time", field, f.Key)
		}
		seen[f.Key] = true
		if len(f.Argv) == 0 {
			add("%s has no \"argv\"", field)
			continue
		}
		words(field+".argv", f.Argv, false)
		requires := map[string]bool{}
		for _, required := range f.Requires {
			switch {
			case required == "":
				add("%s has an empty \"requires\" key", field)
			case requires[required]:
				add("%s requires key %q a second time", field, required)
			case !flagged[required]:
				add("%s requires key %q, which no \"flags\" entry names", field, required)
			}
			requires[required] = true
		}
	}
	if ls.Env != "" && !ValidEnvName(ls.Env) {
		add("\"env\" %q is not a variable name (must match [A-Za-z_][A-Za-z0-9_]*)", ls.Env)
	}
	if r := ls.Rows; r != nil {
		if r.Table == "" {
			add("\"rows\" names no \"table\"")
		}
		if len(r.NamedBy) == 0 {
			add("\"rows\" names no \"named_by\" key, so no row is ever named")
		}
		for _, k := range r.NamedBy {
			if k == "" {
				add("\"rows\".\"named_by\" has an empty key")
			}
		}
		if len(ls.Flags) > 0 {
			add("\"rows\" cannot be handed by \"flags\", which hand selection keys one by one and have " +
				"no word for a row: use \"each\" or \"env\", or drop \"rows\"")
		}
	}
	for _, k := range sortedKeys(ls.Defaults) {
		switch {
		case k == "":
			add("\"defaults\" has an empty key")
		case ls.Defaults[k] == "":
			add("\"defaults\" gives %q an empty value", k)
		case len(ls.Flags) > 0 && !flagged[k]:
			add("\"defaults\" names %q, which no \"flags\" entry hands", k)
		}
	}
	vars := map[string]string{}
	if ls.Env != "" {
		vars[ls.Env] = "\"env\""
	}
	for _, p := range sortedKeys(ls.Surfaces) {
		name := ls.Surfaces[p]
		if prob := homeRelativeFileProblem(p); prob != "" {
			add("\"surfaces\" path %q %s", p, prob)
		} else if p == ls.Surface {
			add("\"surfaces\" names %q, the \"surface\" file itself, which is handed in already", p)
		}
		if !ValidEnvName(name) {
			add("\"surfaces\" gives %q the variable %q, which is not a variable name "+
				"(must match [A-Za-z_][A-Za-z0-9_]*)", p, name)
			continue
		}
		if prev, dup := vars[name]; dup {
			add("\"surfaces\" hands %q in %s, which %s already uses", p, name, prev)
			continue
		}
		vars[name] = fmt.Sprintf("%q", p)
	}
	if len(ls.Subcommands) > 0 && len(ls.Each) == 0 && len(ls.Flags) == 0 {
		add("\"subcommands\" are for an argv form: the selection is handed in no argv word, so none " +
			"can push a subcommand out of argv[1]; drop \"subcommands\"")
	}
	named := map[string]bool{}
	for i, w := range ls.Subcommands {
		field := fmt.Sprintf("\"subcommands\"[%d]", i)
		switch {
		case w == "":
			add("%s is empty", field)
		case strings.HasPrefix(w, "-"):
			add("%s %q is a flag, not a subcommand word: a launch compares it with argv[1] as typed", field, w)
		case strings.ContainsAny(w, " \t\n"):
			add("%s %q holds a space, and one argv word cannot", field, w)
		case named[w]:
			add("%s names %q a second time", field, w)
		}
		named[w] = true
	}
	return problems
}

// clone is a deep copy, so a consumer that edits its Install cannot reach back into the manifest.
func (ls *LaunchSelection) clone() *LaunchSelection {
	if ls == nil {
		return nil
	}
	out := &LaunchSelection{Surface: ls.Surface, Env: ls.Env, Each: append([]string(nil), ls.Each...)}
	if len(out.Each) == 0 {
		out.Each = nil
	}
	for _, f := range ls.Flags {
		out.Flags = append(out.Flags, LaunchSelectionFlag{Key: f.Key, Argv: append([]string(nil), f.Argv...),
			Requires: append([]string(nil), f.Requires...)})
	}
	if ls.Rows != nil {
		out.Rows = &LaunchSelectionRows{Table: ls.Rows.Table, NamedBy: append([]string(nil), ls.Rows.NamedBy...)}
	}
	if ls.Defaults != nil {
		out.Defaults = make(map[string]string, len(ls.Defaults))
		for k, v := range ls.Defaults {
			out.Defaults[k] = v
		}
	}
	if ls.Surfaces != nil {
		out.Surfaces = make(map[string]string, len(ls.Surfaces))
		for k, v := range ls.Surfaces {
			out.Surfaces[k] = v
		}
	}
	if len(ls.Subcommands) > 0 {
		out.Subcommands = append([]string(nil), ls.Subcommands...)
	}
	for _, f := range ls.Computed {
		out.Computed = append(out.Computed, f.clone())
	}
	return out
}

// TakesSubcommand reports whether argv, a program's argv as the user typed it (argv[0] the
// program), runs one of ls's Subcommands, so the launch hands it nothing of the selection.
func (ls *LaunchSelection) TakesSubcommand(argv []string) bool {
	if ls == nil || len(argv) < 2 {
		return false
	}
	for _, w := range ls.Subcommands {
		if argv[1] == w {
			return true
		}
	}
	return false
}

// MCPHomePrefix begins an `mcp` entry's `command` or `args` word that names a path under the home
// of the notch the entry renders for: `~/.local/share/x/wrapper`. The composer replaces the `~`
// with that home (packload.ComposeMCPServers), because an MCP client spawns its servers with a
// scrubbed environment and so needs an absolute path, and the home differs per notch: /home/agent in
// a container jail, the sandbox account's home on macos-user, your own at `yolo host`. It is the
// whole path vocabulary the kind has (docs/reference/mcp-configuration.md OQ-MP4).
const MCPHomePrefix = "~/"

// mcpEntryKeys is the field set of an `mcp` contribution's entry: the keys a user's own
// `mcp_servers` entry takes (the config package's knownMCPServerKeys, which this package may not
// import, and TestTheMCPKindCarriesEveryMCPServerKey there pins the two together), so a pack's
// server is never second-class to a hand-written one, nor able to say what one cannot
// (docs/reference/mcp-configuration.md MP-D6).
var mcpEntryKeys = []string{"args", "command", "env", "env_vars", "headers", "oauth", "provides", "requires_env", "transport", "url"}

// MCPEntryKeys returns mcpEntryKeys, sorted, for the test that pins it against the config's set.
func MCPEntryKeys() []string { return append([]string(nil), mcpEntryKeys...) }

// MCPContribution is one `mcp` contribution: the server's name, the program it runs (Bin, "" for
// none named), the optional provider platform gate (Platform, "" for unconditional; OQ-BR22),
// and its entry as declared (Entry, a JSON object in mcp_servers' shape, `~/` words not yet
// joined to any home).
type MCPContribution struct {
	Name     string
	Bin      string
	Platform string
	Entry    json.RawMessage
}

// MCPContributions returns every `mcp` contribution, in declaration order.
func (m *Manifest) MCPContributions() []MCPContribution {
	var out []MCPContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindMCP {
			continue
		}
		out = append(out, MCPContribution{Name: c.Name, Bin: c.Bin, Platform: c.Platform,
			Entry: append(json.RawMessage(nil), c.Raw...)})
	}
	return out
}

// mcpContributionProblems checks one `mcp` contribution: a server name, a `bin` that is a bare
// program name, and an entry an MCP client could start — an object whose keys are mcp_servers'
// own, a non-empty `command`, string `args`, string `env` values under variable names, variable
// names in `requires_env`, a non-empty `provides`, and every `~/` word a clean path under the
// home. Run on both decode paths: an entry malformed in a way every build understands is a
// problem at either end of the version boundary. nil on any other kind.
func mcpContributionProblems(label string, c Contribution) []string {
	if c.Kind != KindMCP {
		return nil
	}
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: "+format, append([]any{label}, args...)...))
	}
	switch {
	case c.Name == "":
		add("kind \"mcp\" needs \"name\", the server's name — the key it lands under in mcp_servers")
	case strings.TrimSpace(c.Name) != c.Name || strings.IndexFunc(c.Name, func(r rune) bool {
		return r <= ' ' || r == 0x7f
	}) >= 0:
		add("kind \"mcp\" name %q must hold no whitespace or control characters — it is a key "+
			"every agent's config file spells", c.Name)
	}
	if c.Bin != "" && !ValidBinName(c.Bin) {
		add("\"bin\" must be a bare program name — no \"/\", \"..\", \":\" or absolute path (%s)", c.Bin)
	}
	if len(c.Raw) == 0 {
		add("kind \"mcp\" needs \"config\", the server's entry in mcp_servers' shape: " +
			"config = { command = \"<program>\", args = [...] }")
		return problems
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(c.Raw, &entry); err != nil || entry == nil {
		add("kind \"mcp\" \"config\" must be an object — the server's entry in mcp_servers' shape")
		return problems
	}
	for _, k := range sortedKeys(entry) {
		known := false
		for _, want := range mcpEntryKeys {
			known = known || k == want
		}
		if !known {
			add("\"config\" has %q, which no mcp_servers entry takes (expected one of %s)",
				k, strings.Join(mcpEntryKeys, ", "))
		}
	}
	homeWord := func(field, w string) {
		if w == "~" {
			add("%s %q names the home itself: write %q followed by the path under it", field, w, MCPHomePrefix)
			return
		}
		rest, ok := strings.CutPrefix(w, MCPHomePrefix)
		if !ok {
			return
		}
		if rest == "" {
			add("%s %q names the home itself: write the path under it after %q", field, w, MCPHomePrefix)
			return
		}
		problems = appendPathProblems(problems, label+": "+field, rest)
	}
	var command string
	commandRaw, hasCommand := entry["command"]
	_, hasURL := entry["url"]
	switch {
	case hasCommand && hasURL:
		add("\"config\" has both \"command\" and \"url\"; a server is local or remote, so remove one")
	case !hasCommand && !hasURL:
		add("\"config\" needs \"command\" or \"url\", the local program or remote endpoint")
	case hasCommand:
		if err := json.Unmarshal(commandRaw, &command); err != nil || strings.TrimSpace(command) == "" {
			add("\"config\".\"command\" must be a non-empty string")
		} else {
			homeWord("\"config\".\"command\"", command)
		}
		for _, key := range []string{"transport", "headers", "oauth"} {
			if _, present := entry[key]; present {
				add("\"config\".%q applies only to a remote server (url)", key)
			}
		}
	case hasURL:
		problems = append(problems, mcpRemoteEntryProblems(label+".config", entry)...)
		if _, present := entry["args"]; present {
			add("\"config\".\"args\" applies only to a local server")
		}
		if _, present := entry["env"]; present {
			add("\"config\".\"env\" applies only to a local server")
		}
		if _, present := entry["env_vars"]; present {
			add("\"config\".\"env_vars\" applies only to a local server")
		}
	}
	if raw, ok := entry["args"]; ok {
		var args []string
		if err := json.Unmarshal(raw, &args); err != nil {
			add("\"config\".\"args\" must be a list of strings")
		}
		for i, a := range args {
			homeWord(fmt.Sprintf("\"config\".\"args\"[%d]", i), a)
		}
	}
	if raw, ok := entry["env"]; ok {
		var env map[string]string
		if err := json.Unmarshal(raw, &env); err != nil {
			add("\"config\".\"env\" must be an object of string values — literal, as every env value is")
		}
		for _, k := range sortedKeys(env) {
			if !ValidEnvName(k) {
				add("\"config\".\"env\" key %q is not a variable name (must match [A-Za-z_][A-Za-z0-9_]*)", k)
			}
		}
	}
	if raw, ok := entry["env_vars"]; ok {
		var names []string
		if err := json.Unmarshal(raw, &names); err != nil {
			add("\"config\".\"env_vars\" must be a list of variable names")
		}
		for i, n := range names {
			if !ValidEnvName(n) {
				add("\"config\".\"env_vars\"[%d] %q is not a variable name (must match "+
					"[A-Za-z_][A-Za-z0-9_]*)", i, n)
			}
		}
	}
	if raw, ok := entry["requires_env"]; ok {
		var names []string
		if err := json.Unmarshal(raw, &names); err != nil {
			add("\"config\".\"requires_env\" must be a list of variable names")
		}
		for i, n := range names {
			if !ValidEnvName(n) {
				add("\"config\".\"requires_env\"[%d] %q is not a variable name (must match "+
					"[A-Za-z_][A-Za-z0-9_]*)", i, n)
			}
		}
	}
	if raw, ok := entry["provides"]; ok {
		var provides string
		if err := json.Unmarshal(raw, &provides); err != nil || strings.TrimSpace(provides) == "" {
			add("\"config\".\"provides\" must be a non-empty string, the capability the server provides")
		}
	}
	return problems
}

// validateMCP is the strict path's `mcp` check: each contribution's own problems, then a server
// name one pack declares twice, which would land two entries on one key with the second silently
// replacing the first. DecodeTolerant runs the per-contribution half itself, in its loop.
func (m *Manifest) validateMCP() []string {
	var problems []string
	seen := map[string]int{}
	for i, c := range m.Contributes {
		if c.Kind != KindMCP {
			continue
		}
		problems = append(problems, mcpContributionProblems(fmt.Sprintf("contributes[%d]", i), c)...)
		if c.Name == "" {
			continue
		}
		if first, dup := seen[c.Name]; dup {
			problems = append(problems, fmt.Sprintf("contributes[%d]: this pack already declares an MCP server named %q (at "+
				"contributes[%d]). Rename one of them or remove one.", i, c.Name, first))
			continue
		}
		seen[c.Name] = i
	}
	return problems
}
