// Package config provides yolo-jail.jsonc parsing, merging, validation,
// env_sources resolution, and the config-snapshot diff. It is built on
// internal/json5 (JSONC/JSON5 decode), internal/jsonx (OrderedMap +
// DumpsSnapshot — the config-snapshot bytes), and internal/pytext (repr
// for the {x!r} bits of validation error strings).
// The snapshot writer bytes, the merge/dedup semantics, and every validation
// error/warning string are emitted in a fixed order that is a frozen contract:
// callers diff snapshots, and `yolo internal config-dump` prints the errors and
// warnings as data. No oracle pins the ORDER any more — the differential
// config_parity_test.go this comment used to cite went away with the Python
// implementation it compared against — so the freeze is a convention the tests
// around each rule uphold, not a checked invariant.
// Non-obvious edge-case behavior is PRESERVED and noted, never "fixed".
// Config data flows through *jsonx.OrderedMap everywhere (never a plain Go map):
// key order is load-bearing for the snapshot bytes.
//
// The config files, scopes, merge order and removal spellings, and the rulings behind them:
// docs/reference/config/README.md.
package config

import (
	"fmt"
	"regexp"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ConfigError is the only error type users ever see when their yolo-jail.jsonc
// is malformed. Fact and Step, when set, are the refusal split in two (RC-D59): the one
// sentence of fact `yolo check` FAILs with, and the next step its note names. Msg is still the
// whole refusal a launch prints.
type ConfigError struct {
	Msg  string
	Fact string
	Step string
}

func (e *ConfigError) Error() string { return e.Msg }

func configErr(format string, args ...any) *ConfigError {
	return &ConfigError{Msg: fmt.Sprintf(format, args...)}
}

// Config file names.
const (
	// Existing JSONC names stay active until the reader switch is implemented.
	WorkspaceConfigName            = paths.WorkspaceConfigLegacyJSONCName
	WorkspaceLocalConfigName       = paths.WorkspaceLocalConfigLegacyJSONCName
	WorkspaceLegacyConfigName      = paths.WorkspaceConfigLegacyJSONCName
	WorkspaceLocalLegacyConfigName = paths.WorkspaceLocalConfigLegacyJSONCName
	WorkspaceTOMLConfigName        = paths.WorkspaceConfigTOMLName
	WorkspaceLocalTOMLConfigName   = paths.WorkspaceLocalConfigTOMLName
)

// ---------------------------------------------------------------------------
// Schema constants
// ---------------------------------------------------------------------------

// knownTopLevelConfigKeys is the accepted top-level key set.
var knownTopLevelConfigKeys = set(
	// `repo_path`, `agents`, `host_processes` and `journal` are RETIRED but stay listed:
	// a key in this set gets only its own targeted retirement message (validateRepoPath /
	// validateAgentsRetired / validateHostProcessesRetired / validateJournalRetired),
	// whereas removing it here would ALSO trigger the generic "unknown key" error and the
	// user would see the same problem reported twice — once uselessly.
	//
	// `host_processes` and `journal` are the two newest, they retired within a day of
	// each other, and their retirement is a MOVE rather than a deletion: each key's
	// values are now declared by its own loophole's manifest, shipped in the official
	// pack of the same name (docs/reference/pack-system.md; the live residue is the
	// "Retired top-level config keys" row of
	// docs/reference/loophole-system.md#current-values). The FINDING that drove the move
	// — core's own schema hardcoded two loopholes by name — did NOT graduate with the
	// loophole docs and exists only in git:
	// `git show 9190a4d1^:docs/design/loophole-activation.md`, §1.4.
	// THEY WERE ALSO THE ONLY TWO LOOPHOLES THIS SCHEMA NAMED, which is what
	// makes the pair worth reading together: with both gone, core's config schema names
	// no loophole at all, and "convert the loophole to a pack" stops being a separation
	// in appearance only.
	"runtime", "confinement", "repo_path", "agents", "packages", "mounts", "workspace_readonly",
	"per_side_paths", "network", "security", "mise_tools", "lsp_servers",
	"mcp_servers", "mcp_presets", "devices", "gpu", "resources", "env_sources",
	"loopholes", "brokered", "host_processes", "journal",
	"kvm", "prune", "programs", "ephemeral_storage", "ephemeral_storage_size", "macos_log", "include_if_found", "agents_md_extra", "repo_instructions",
	"briefing_provenance",
	"cache_relocations", "mise_store", "storage", "scratch_dir", "writable_home_dirs", "host_files", "host_wrappers", "share_host_fonts", "image_paste", "local_clones",
	"host_apply_on_launch", "host_shared_credentials", "forbid_host", "host_management", "host_import_exclusions", "agent_updates", "host_floor", "host_path", "provisioners", "packs", "perf_logging", "macos_user_mode", "macos_user_shared_tmp", "on_request", "mcp_sign_in_store",
	// Named setups (docs/reference/named-setups.md): your default and your own; user scope only.
	"setup", "setups",
	// Named execution environments ("virtualenvs"): user scope only.
	"envs",
	"update_check", "store_maintenance", "stores", "promotion_target", "shipped_skill_prefix", "resource_groups",
	"providers", "model_facts", "profiles", "profile", "required_capabilities", "adapters",
	"skill_imports", "workspace_skill_imports", "workspace_packs", "workspace_sets",
	"auth_services", "aws_ec2_fences", "http_proxy", "artifact_catalogs", "artifacts",
	// `agent_profiles` retired 2026-09-01, renamed to `pack_profiles` (the keys were
	// always CLI names, and core knows packs, not agents — docs/design/
	// docs/reference/providers.md#declaring-and-selecting-a-profile), which was itself renamed to `use_profiles`
	// on 2026-09-02 (docs/reference/providers.md — Profiles and options: `pack` named neither of
	// the two things the key holds). `pack_profiles` never shipped in a release, which is why
	// it earns no census entry of its own — see knownProviderKeys below for the rule.
	// `agent_profiles` KEEPS its entry: that spelling is written into every host-generated
	// jail snapshot in existence. `use_profiles` shipped in every release from v0.9.0 through
	// v0.11.0 and was renamed to `profile` on 2026-09-29, mirroring -p/--profile
	// (docs/reference/providers.md PP-D10), so it keeps an entry for the same reason.
	// Listed so the retirement message is the only error, per the convention above.
	"agent_profiles", "use_profiles",
)

// retiredTopLevelConfigKeys are the keys knownTopLevelConfigKeys keeps ONLY so
// each earns its own targeted retirement message instead of a generic
// unknown-key error (see that var's comment). They are not part of the schema
// any more: writing one is an error, and `yolo config-ref` documents the
// refusal where it documents anything at all — never the key.
//
// The set is named rather than left implicit because a doc-coverage check has to
// be able to tell "accepted and undocumented" (a hole) from "refused and
// undocumented" (correct). Without it such a check either demands that config-ref
// document keys yolo refuses, or is silenced with an allowlist of its own that
// drifts from this list.
var retiredTopLevelConfigKeys = set(
	"repo_path", "agents", "host_processes", "journal", "agent_profiles", "use_profiles",
	"macos_log", "mcp_presets", "runtime", "confinement", "macos_user_mode",
)

// TopLevelConfigKeys returns the LIVE top-level config keys — everything
// knownTopLevelConfigKeys accepts, minus the retired spellings it only keeps for
// their error messages — sorted.
//
// Exported for the config-ref coverage check
// (docs/reference/self-documenting-cli.md, enforcement item 3): config_ref.txt is
// hand-maintained and lives in another package, so "is every accepted key
// documented?" needs the schema's own list rather than a second copy of it in a
// test. A copy is what the check exists to catch.
func TopLevelConfigKeys() []string {
	out := make([]string, 0, len(knownTopLevelConfigKeys))
	for k := range knownTopLevelConfigKeys {
		if _, retired := retiredTopLevelConfigKeys[k]; retired {
			continue
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RetiredConfigKeys returns the retired top-level spellings, sorted — the
// complement of TopLevelConfigKeys within the accepted set.
func RetiredConfigKeys() []string {
	out := make([]string, 0, len(retiredTopLevelConfigKeys))
	for k := range retiredTopLevelConfigKeys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// `journalModes` — the off/user/full vocabulary — went with the key on 2026-08-18.
// TYPE AND ENUM CHECKS GO WITH A RETIRED KEY, always: reporting
// `config.journal: expected one of ['off', 'user', 'full']` beside "this key was
// removed" asks the user to fix the shape of something they must delete. The mode is
// now the `journal` loophole's own `full` setting, a BOOLEAN core type-checks through
// the settings declaration (validateLoopholeSettings), which is a narrower vocabulary
// than the string ever was — see the manifest for why a string could not be validated
// at all.

var ephemeralStorageModes = []string{"volume", "tmpfs", "auto"}

// `MacosLogModes` — the macos_log off/user/full vocabulary — went with the key on
// 2026-10-09, when the unified log became the `macos-log` loophole's
// (packs/macos-log/README.md). Its type check went with it, for `journal`'s reason above.

// knownPruneKeys is the census for the `prune` block — ONE key, because one key is
// all anything reads (`yolo check`'s disk-usage nudge, sections_misc.go's
// checkDiskUsage). The block was accepted with NO validator at all until 2026-09-16,
// so `prune: "hello"` and `prune: {"warn_threshold": 40}` both passed and did nothing:
// the shape was unchecked and a misspelled sub-key was silence, on a key whose only
// job is a number. G24 in docs/plans/setup-support-gaps.md.
//
// The one-key census is the point rather than an accident of size. `yolo prune`'s
// behaviour is flag-driven (--image-cache-keep, --cache-age, --nix-gc-max), so a
// reader who assumes this block mirrors those flags is exactly the reader a census
// catches — they get "unknown key" naming their spelling instead of a threshold that
// never applied.
var knownPruneKeys = set("warn_threshold_gb")

var (
	knownNetworkKeys     = set("mode", "ports", "forward_host_ports")
	knownSecurityKeys    = set("blocked_tools")
	knownBlockedToolKeys = set("name", "message", "suggestion", "block_flags")
	knownPackageKeys     = set("name", "nixpkgs", "version", "url", "hash", "outputs", "platforms")
	knownLSPServerKeys   = set("command", "args", "fileExtensions")
	knownMCPServerKeys   = set("command", "args", "env", "env_vars", "requires_env", "provides", "url", "transport", "headers", "oauth", "sign_in", "auth_service")
	knownMCPOAuthKeys    = set("client_id", "scopes", "callback_port")
	knownAuthServiceKeys = set("type", "issuer", "authorization_endpoint", "token_endpoint", "client_id", "client_secret_file", "client_secret_command", "scopes", "extra_auth_params", "callback_port", "resource", "audience")
	knownDeviceKeys      = set("usb", "description", "cgroup_rule")
	// `io` is the disk I/O priority, read by internal/ioprio's Parse in validation and by
	// every reader after it (docs/reference/io-priority.md §4).
	knownResourcesKeys      = set("memory", "cpus", "pids_limit", "io", "cpu_priority")
	knownResourceGroupsKeys = set("default", "maintenance", "agent_percent", "workspaces", "projects")
	// knownHostServiceKeys is the INLINE loophole entry's key census. It must
	// cover every key the loader reads: `description` and `doctor_cmd` are read
	// by discover.go's synthesizeConfigLoopholes, and `jail_endpoint` is the
	// canonical form of the `jail_socket` alias that validateInlineService
	// itself prefix-checks — all three used to be "unknown key" errors here
	// while the rest of the machinery honored them. That drift was found while
	// the loophole packaging design was being written and is recorded nowhere
	// today: it did not graduate into docs/reference/loophole-system.md, whose
	// own `R5` is a DIFFERENT rule (install is user-scope, enable is either).
	// The original is the doc/code-drift risk R5 in
	// `git show 9190a4d1^:docs/design/loophole-packaging.md`;
	// TestInlineLoopholeKeysLoaderReadsAreKnown is what keeps it fixed.
	//
	// `preamble` is the same rule applied on arrival rather than in arrears:
	// synthesizeConfigLoopholes reads it (defaulting FALSE, the opposite of a
	// manifest's), so it validates. It belongs to the INLINE census and not to
	// knownLoopholeOverrideKeys, because applyWorkspaceOverrides does not read
	// it — on an override the key would be inert, which is precisely what the
	// doctor_cmd refusal in validateLoopholeOverride exists to prevent.
	//
	// `enabled` is the FOURTH key the reconciliation missed, and the one it could
	// least afford to: synthesizeConfigLoopholes reads it (defaulting TRUE — an
	// inline entry is a service the user wrote out by hand, so writing it IS the
	// deliberate act), and it is the only way to switch an inline service off
	// without deleting its argv. Omitting it here made
	// `{"command": [...], "enabled": false}` a hard config ERROR, which also made
	// `yolo loopholes disable`'s old instruction — "that key works for every
	// source (bundled, pack-shipped, config-inline)" — false for the third source
	// it names. It is in BOTH censuses because both loaders read it: on an
	// override applyWorkspaceOverrides honors it too.
	knownHostServiceKeys = set("command", "env", "jail_socket", "jail_endpoint",
		"doctor_cmd", "description", "preamble", "enabled")
	// `settings` is the pack-declared config-key block
	// (docs/reference/pack-system.md): a NESTED map whose inner keys are checked
	// against the loophole's manifest declarations, which is what keeps THIS census
	// closed while still letting a pack own a key. It is deliberately NOT in
	// knownHostServiceKeys: an INLINE config loophole has no manifest, hence no
	// declarations, hence nothing core could validate a value against — and the one
	// rule this whole mechanism rests on is that core never hands a host daemon a
	// value it could not validate (OQ-K1). An inline entry writes its daemon's argv
	// by hand and can put the values there.
	knownLoopholeOverrideKeys = set("enabled", "env", "jail_env", "settings")
	knownGPUKeys              = set(
		"enabled", "devices", "capabilities", "vendor", "mode",
		"hsa_override_gfx_version", "seccomp_unconfined", "vaapi",
	)
)

// Package/name/id validation patterns. Go's regexp is RE2 (no backtracking),
// sufficient for these simple anchored patterns.
var (
	// packageNameRe is a nixpkgs ATTRIBUTE PATH, the part after `nixpkgs#` in
	// `nix build nixpkgs#<path>`: names separated by single dots, each one letters,
	// digits, '_' and '-', or quoted the way Nix quotes the rest (`nerd-fonts."m+"`,
	// `rubyPackages."http_parser.rb"`). A string `packages` entry and an object's
	// `name` are both one (docs/reference/image-staging-vs-baking.md, OQ-NP1), and
	// flake.nix's packageAttrPath parses exactly this shape.
	packageNameRe   = regexp.MustCompile(`^(?:[a-zA-Z0-9_-]+|"[^"]+")(?:\.(?:[a-zA-Z0-9_-]+|"[^"]+"))*$`)
	packageOutputRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)
	hostServiceName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)
	usbIDRe         = regexp.MustCompile(`^[0-9a-fA-F]{4}:[0-9a-fA-F]{4}$`)
	memoryRe        = regexp.MustCompile(`^\d+[bkmgBKMG]?$`)
	envVarNameRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

var vaapiPackages = []string{"mesa", "libva-utils"}

// Default mise tools, merged under any user overrides.
//
// DELIBERATELY EMPTY. yolo ships no mise tool of its own: every default runtime is
// baked into the image as a nix package, which is self-contained (RPATH, no
// LD_LIBRARY_PATH dependency) and present at boot rather than downloaded on first use
// — see the `imagePkgs.go` comment in flake.nix for the same reasoning applied to Go.
// `neovim: stable` used to live here; it was removed because a tool yolo wants in every
// jail belongs in the image, not in a per-workspace mise store that re-installs it.
//
// Kept as a seam rather than deleted: `mise_tools` remains a real user knob (the
// legitimate case is "mine, in every jail, but not on my host" — see
// docs/reference/composed-file-permissions.md §3.0.1), and MergeMiseTools still folds user
// entries over this empty base. If a future default is genuinely un-bakeable, it goes
// here; anything bakeable goes in flake.nix instead.
var defaultMiseToolsKeys = []string{}
var defaultMiseToolsVals = map[string]string{}

// Default mise disabled tools. DELIBERATELY EMPTY (OQ-PD19, docs/reference/program-delivery/rulings.md):
// "pnpm" used to live here, which hid a project's own mise.toml pnpm pin. The fallback pnpm
// launcher now delegates to mise when mise configures pnpm for $PWD, so mise stays free to
// see pnpm on every launch; MergeMiseDisabledTools still forwards any user-explicit
// MISE_DISABLE_TOOLS.
var defaultMiseDisabledTools = []string{}

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

// set builds a Go set from string literals. Membership only — never iterated
// for output, so ordering does not matter (the one place a known-key set feeds
// output — reportUnknownKeys — sorts the MAPPING keys, not the set).
func set(items ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(items))
	for _, it := range items {
		m[it] = struct{}{}
	}
	return m
}

// KnownProviderKeys is the closed key set a user's `providers.<name>` entry may carry, sorted:
// the list `yolo config-ref`'s `providers` section documents entry by entry, which
// internal/cli's drift gate holds it to (a key this accepts and the reference never names is
// one a user can only discover by reading the source).
func KnownProviderKeys() []string {
	out := make([]string, 0, len(knownProviderKeys))
	for k := range knownProviderKeys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// asMap returns v as *jsonx.OrderedMap and true, for a JSON-object value.
func asMap(v any) (*jsonx.OrderedMap, bool) {
	m, ok := v.(*jsonx.OrderedMap)
	return m, ok
}

// asList returns v as []any and true, for a JSON-array value.
func asList(v any) ([]any, bool) {
	l, ok := v.([]any)
	return l, ok
}

// asStr returns v as string and true, for a JSON-string value.
func asStr(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// isBool reports whether v is a JSON boolean (jsonx decodes true/false to a Go
// bool).
func isBool(v any) bool {
	_, ok := v.(bool)
	return ok
}

// getOr is m.get(key, default): returns the value if present, else def.
func getOr(m *jsonx.OrderedMap, key string, def any) any {
	if v, ok := m.Get(key); ok {
		return v
	}
	return def
}
