package config

import (
	"sort"
	"strings"
)

// SchemaScope describes which authored config scope may contain a key. It is descriptive
// metadata only; validation remains the authority for mixed and value-sensitive keys.
type SchemaScope uint8

const (
	SchemaScopeBoth SchemaScope = iota + 1
	SchemaScopeUserOnly
	SchemaScopeWorkspaceOnly
	SchemaScopeFieldSensitive
)

// SchemaType is the existing schema's value-shape category. It is not a decoder.
type SchemaType uint8

const (
	SchemaTypeAny SchemaType = iota + 1
	SchemaTypeObject
	SchemaTypeString
	SchemaTypeBoolean
	SchemaTypeNumber
	SchemaTypeList
	SchemaTypeObjectOrList
	SchemaTypeMixed
)

// SchemaKey describes one concrete or wildcard path in a config vocabulary. Wildcard path
// components name arbitrary keys/items; they are never literal accepted keys.
type SchemaKey struct {
	Path                string
	Scope               SchemaScope
	Type                SchemaType
	Removal             RemovalPolicy
	CrossScopeClearable bool
}

// SchemaKeys returns the deterministic legacy JSONC path census, including retired keys kept
// alive for targeted refusals. It does not enable TOML reads or alter legacy validation.
func SchemaKeys() []SchemaKey {
	paths := map[string]struct{}{}
	add := func(path string) { paths[path] = struct{}{} }
	addSet := func(prefix string, keys map[string]struct{}) {
		for key := range keys {
			add(prefix + "." + key)
		}
	}
	for path := range knownTopLevelConfigKeys {
		add(path)
	}
	for prefix, fields := range map[string]map[string]struct{}{
		"network": knownNetworkKeys, "security": knownSecurityKeys,
		"security.blocked_tools.*": knownBlockedToolKeys, "packages.*": knownPackageKeys,
		"lsp_servers.*": knownLSPServerKeys, "mcp_servers.*": knownMCPServerKeys,
		"auth_services.*": knownAuthServiceKeys,
		"providers.*":     knownProviderKeys, "providers.*.endpoints.*": knownEndpointKeys,
		"providers.*.models.*": knownModelKeys, "providers.*.models.*.cost": knownModelCostKeys,
		"model_facts.*": knownSharedModelKeys, "devices.*": knownDeviceKeys,
		"resources": knownResourcesKeys, "resource_groups": knownResourceGroupsKeys, "loopholes.*": knownHostServiceKeys,
		"loopholes.*.settings": knownLoopholeOverrideKeys, "profiles.*": knownProfileKeys,
		"brokered.*": knownBrokeredSourceKeys, "brokered.*.grants.*": knownBrokeredGrantKeys,
		"brokered.*.sets.*": knownBrokeredSetKeys, "programs": knownProgramsKeys,
		"programs.overrides.*": knownProgramOverrideKeys, "host_files.*": knownHostFileKeys,
		"gpu": knownGPUKeys, "prune": knownPruneKeys, "repo_instructions": knownRepoInstructionsKeys,
	} {
		addSet(prefix, fields)
	}
	for key := range mountObjectKeys {
		add("mounts.*." + key)
	}
	for _, path := range []string{
		"mounts.*", "network.ports.*", "network.forward_host_ports.*", "env_sources.*",
		"resource_groups.workspaces", "resource_groups.projects",
		"resource_groups.workspaces.*", "resource_groups.projects.*",
		"env_sources.*.*", "mise_tools.*", "lsp_servers.*.args.*", "mcp_servers.*.args.*",
		"mcp_servers.*.env.*", "mcp_servers.*.headers.*", "mcp_servers.*.oauth.client_id",
		"mcp_servers.*.oauth.scopes", "mcp_servers.*.oauth.scopes.*", "mcp_servers.*.oauth.callback_port",
		"providers.*.options.*", "providers.*.models.*.input.*",
		"providers.*.models.*", "mcp_servers.*", "profiles.*", "profiles.*.*",
		"profiles.*.model", "profiles.*.subagents.default", "profiles.*.subagents.roles.*",
		"profile.*", "profile.*.*", "brokered.*.grants.*", "brokered.*.grants.*.*",
		"brokered.*.repos.*", "brokered.*.sets.*.admit.*", "loopholes.*.settings.*",
		"loopholes.*.env.*", "host_files.*", "host_wrappers.*", "programs.*",
		"programs.overrides.*", "cache_relocations.*", "writable_home_dirs.*",
		"include_if_found.*", "required_capabilities.*", "adapters.*", "local_clones.*",
		"host_import_exclusions.*", "host_path.*", "security.blocked_tools.*",
		"packages.*.outputs.*", "packages.*.platforms.*",
		// The per-pack `host_floor` opt-out, so `yolo config set host_floor.<pack> false --user`
		// can write the step the floor refusals name.
		"host_floor.*",
		// The per-pack `workspace_packs` veto, so `yolo config set workspace_packs.<pack> false --user`
		// can write the step the workspace-packs notices name (docs/reference/workspace-packs.md WP-D3).
		"workspace_packs.*",
		// A workspace set and its one field (UHP-D32).
		"workspace_sets.*", "workspace_sets.*.workspaces", "workspace_sets.*.workspaces.*",
		// Generalized host-side OAuth service registrations (GS-D1, user-only).
		"auth_services.*", "auth_services.*.client_secret_command.*",
		"auth_services.*.scopes.*", "auth_services.*.extra_auth_params.*",
		"mcp_servers.*.auth_service",
		// Pack-free HTTP auth proxies (PFHP-D1, user-only).
		"http_proxy.*",
		// User-scope advisory store budgets and the headroom floor (OQ-SB1, SB-D2).
		"stores.headroom_floor", "stores.budgets", "stores.budgets.*",
	} {
		add(path)
	}
	// Named setups (setups.go): `setups.*.*` takes any field so setup.Decode, not the walk,
	// refuses an unknown one with its own next step.
	// [storage] (storage.go): user scope only; validateStorage refuses an unknown artifact tier key.
	for _, path := range []string{"storage", "storage.artifacts_fast_root", "storage.artifacts_cold_root"} {
		add(path)
	}
	for _, path := range []string{"setups.*", "setups.*.*", "setups.*.confinement", "setups.*.run_as", "setups.*.provider", "setups.*.provider_bin"} {
		add(path)
	}
	// Named execution environments (envs.go): user-scope only. `envs.*.*` takes any field so
	// decodeExecEnv, not the walk, refuses an unknown one with its own next step.
	for _, path := range []string{
		"envs.*", "envs.*.*",
		"envs.*.description", "envs.*.setup", "envs.*.network", "envs.*.workdir", "envs.*.scratch_root",
		"envs.*.ephemeral",
		"envs.*.packs", "envs.*.packs.*",
		"envs.*.packages", "envs.*.packages.*",
		"envs.*.loopholes", "envs.*.loopholes.*",
		"envs.*.shims", "envs.*.shims.*",
		"envs.*.profile", "envs.*.profile.*",
		"envs.*.env", "envs.*.env.*",
	} {
		add(path)
	}
	return schemaKeys(paths, legacySchemaScope, legacySchemaType, removalPolicy)
}

// ReadableSchemaKeys returns the canonical vocabulary proposed by the accepted readable-config
// design. It is metadata for later consumers, not a reader switch: old spellings are not
// accepted as aliases by this declaration.
func ReadableSchemaKeys() []SchemaKey {
	paths := map[string]SchemaKey{}
	add := func(path string, scope SchemaScope, typ SchemaType) {
		if strings.HasPrefix(path, "providers") {
			scope = readableProviderScope(path)
		}
		paths[path] = SchemaKey{Path: path, Scope: scope, Type: typ, Removal: readableRemovalPolicy(path)}
	}
	// Keep unchanged legacy paths in the canonical schema, and omit only the paths whose
	// accepted redesign explicitly gives them a new name or representation.
	removedRoots := map[string]bool{}
	// `model_facts` is spelled anew below (docs/design/model-facts-migration.md MF-D2): its entries
	// take the row fact spellings, so none of its legacy paths carry over.
	for _, root := range []string{"packages", "mise_tools", "gpu", "resources", "env_sources", "brokered", "profile", "profiles", "loopholes", "model_facts"} {
		removedRoots[root] = true
	}
	for _, retired := range RetiredConfigKeys() {
		removedRoots[retired] = true
	}
	for _, legacy := range SchemaKeys() {
		root := strings.SplitN(legacy.Path, ".", 2)[0]
		if removedRoots[root] || root == "providers" && (legacy.Path == "providers" || strings.HasPrefix(legacy.Path, "providers.*.models")) {
			continue
		}
		if legacy.Path == "network.ports" || legacy.Path == "network.ports.*" ||
			legacy.Path == "network.forward_host_ports" || legacy.Path == "network.forward_host_ports.*" ||
			legacy.Path == "providers.*.base_url" {
			continue
		}
		scope := legacy.Scope
		if root == "providers" {
			scope = readableProviderScope(legacy.Path)
		}
		add(legacy.Path, scope, legacy.Type)
	}
	// Register rename destinations first so the readable schema is built from the same source
	// table migration and refusal code will consume. Explicit entries below add settled fields
	// and refine field-level scope/type metadata where a whole old key was mixed.
	for _, rename := range RenameDescriptors() {
		for _, path := range rename.Replacements {
			if strings.Contains(path, ".") && !strings.ContainsAny(path, " <>\n") {
				add(path, rename.Scope, SchemaTypeAny)
			}
		}
	}
	both, user, workspace, mixed := SchemaScopeBoth, SchemaScopeUserOnly, SchemaScopeWorkspaceOnly, SchemaScopeFieldSensitive
	entries := []SchemaKey{
		{Path: "call_roots", Scope: workspace, Type: SchemaTypeObject},
		{Path: "call_roots.*", Scope: workspace, Type: SchemaTypeList},
		{Path: "call_roots.*.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "devices", Scope: both, Type: SchemaTypeList},
		{Path: "devices.*", Scope: both, Type: SchemaTypeMixed},
		{Path: "devices.*.usb", Scope: both, Type: SchemaTypeString},
		{Path: "devices.*.description", Scope: both, Type: SchemaTypeString},
		{Path: "devices.*.cgroup_rule", Scope: both, Type: SchemaTypeString},
		{Path: "packs", Scope: SchemaScopeFieldSensitive, Type: SchemaTypeList},
		{Path: "packs.*", Scope: SchemaScopeFieldSensitive, Type: SchemaTypeMixed},
		{Path: "packs.*.git", Scope: both, Type: SchemaTypeString},
		{Path: "packs.*.ref", Scope: both, Type: SchemaTypeString},
		{Path: "packs.*.pack", Scope: user, Type: SchemaTypeString},
		{Path: "packs.*.bare", Scope: both, Type: SchemaTypeBoolean},
		{Path: "packs.*.namespace", Scope: both, Type: SchemaTypeString},
		{Path: "packs.*.subdir", Scope: both, Type: SchemaTypeString},
		{Path: "packs.*.local", Scope: both, Type: SchemaTypeString},
		{Path: "packs.*.dirty", Scope: both, Type: SchemaTypeBoolean},
		{Path: "packs.*.skills", Scope: both, Type: SchemaTypeObject},
		{Path: "packs.*.skills.dir", Scope: both, Type: SchemaTypeString},
		{Path: "packs.*.skills.only", Scope: both, Type: SchemaTypeList},
		{Path: "packs.*.skills.only.*", Scope: both, Type: SchemaTypeString},
		{Path: "packs.*.skills.exclude", Scope: both, Type: SchemaTypeList},
		{Path: "packs.*.skills.exclude.*", Scope: both, Type: SchemaTypeString},
		{Path: "pack_sources", Scope: user, Type: SchemaTypeObject},
		{Path: "pack_sources.*", Scope: user, Type: SchemaTypeMixed},
		{Path: "pack_sources.*.git", Scope: user, Type: SchemaTypeString},
		{Path: "pack_sources.*.ref", Scope: user, Type: SchemaTypeString},
		{Path: "pack_sources.*.path", Scope: user, Type: SchemaTypeString},
		{Path: "pack_sources.*.bare", Scope: user, Type: SchemaTypeBoolean},
		{Path: "skill_imports", Scope: workspace, Type: SchemaTypeObject},
		{Path: "skill_imports.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "skill_imports.*.git", Scope: workspace, Type: SchemaTypeString},
		{Path: "skill_imports.*.rev", Scope: workspace, Type: SchemaTypeString},
		{Path: "skill_imports.*.ref", Scope: workspace, Type: SchemaTypeString},
		{Path: "skill_imports.*.path", Scope: workspace, Type: SchemaTypeString},
		{Path: "skill_imports.*.only", Scope: workspace, Type: SchemaTypeList},
		{Path: "skill_imports.*.only.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "workspace_skill_imports", Scope: user, Type: SchemaTypeBoolean},
		{Path: "install", Scope: both, Type: SchemaTypeObject},
		{Path: "install.nix", Scope: both, Type: SchemaTypeList},
		{Path: "install.nix.*", Scope: both, Type: SchemaTypeMixed},
		{Path: "install.nix.*.name", Scope: both, Type: SchemaTypeString},
		{Path: "install.nix.*.nixpkgs", Scope: both, Type: SchemaTypeString},
		{Path: "install.nix.*.version", Scope: both, Type: SchemaTypeString},
		{Path: "install.nix.*.url", Scope: both, Type: SchemaTypeString},
		{Path: "install.nix.*.hash", Scope: both, Type: SchemaTypeString},
		{Path: "install.nix.*.outputs", Scope: both, Type: SchemaTypeList},
		{Path: "install.nix.*.outputs.*", Scope: both, Type: SchemaTypeString},
		{Path: "install.nix.*.platforms", Scope: both, Type: SchemaTypeList},
		{Path: "install.nix.*.platforms.*", Scope: both, Type: SchemaTypeString},
		{Path: "install.mise", Scope: both, Type: SchemaTypeObject},
		{Path: "install.mise.*", Scope: both, Type: SchemaTypeString},
		{Path: "machine", Scope: both, Type: SchemaTypeObject},
		{Path: "machine.gpu", Scope: both, Type: SchemaTypeMixed},
		{Path: "machine.gpu.enabled", Scope: both, Type: SchemaTypeBoolean},
		{Path: "machine.gpu.devices", Scope: both, Type: SchemaTypeString},
		{Path: "machine.gpu.capabilities", Scope: both, Type: SchemaTypeString},
		{Path: "machine.gpu.vendor", Scope: both, Type: SchemaTypeString},
		{Path: "machine.gpu.mode", Scope: both, Type: SchemaTypeString},
		{Path: "machine.gpu.hsa_override_gfx_version", Scope: both, Type: SchemaTypeString},
		{Path: "machine.gpu.seccomp_unconfined", Scope: both, Type: SchemaTypeBoolean},
		{Path: "machine.gpu.vaapi", Scope: both, Type: SchemaTypeBoolean},
		{Path: "machine.resources.cpus", Scope: both, Type: SchemaTypeMixed},
		{Path: "machine.resources.cpu_priority", Scope: user, Type: SchemaTypeString},
		{Path: "machine.resources.io", Scope: both, Type: SchemaTypeMixed},
		{Path: "machine.resources.io.priority", Scope: both, Type: SchemaTypeString},
		{Path: "machine.resources.io.*", Scope: both, Type: SchemaTypeAny},
		// A project may request one; validateMountScope judges it against allow.mounts (RC-D24).
		{Path: "mounts.*.write", Scope: mixed, Type: SchemaTypeBoolean},
		{Path: "machine.resources", Scope: both, Type: SchemaTypeObject},
		{Path: "machine.resources.memory", Scope: both, Type: SchemaTypeString},
		{Path: "machine.resources.pids_limit", Scope: both, Type: SchemaTypeNumber},
		{Path: "machine.ports", Scope: both, Type: SchemaTypeList},
		{Path: "machine.ports.*", Scope: both, Type: SchemaTypeObject},
		{Path: "machine.ports.*.host", Scope: both, Type: SchemaTypeNumber},
		{Path: "machine.ports.*.host_env", Scope: both, Type: SchemaTypeString},
		{Path: "machine.ports.*.jail", Scope: both, Type: SchemaTypeNumber},
		// The interface a port binds on the host and its protocol, a legacy entry's
		// `address:host:jail/protocol` (RC-D53).
		{Path: "machine.ports.*.address", Scope: both, Type: SchemaTypeString},
		{Path: "machine.ports.*.protocol", Scope: both, Type: SchemaTypeString},
		{Path: "machine.forward", Scope: both, Type: SchemaTypeList},
		{Path: "machine.forward.*", Scope: both, Type: SchemaTypeObject},
		{Path: "machine.forward.*.host", Scope: both, Type: SchemaTypeNumber},
		{Path: "machine.forward.*.jail", Scope: both, Type: SchemaTypeNumber},
		{Path: "env", Scope: both, Type: SchemaTypeObject},
		{Path: "env.sources", Scope: both, Type: SchemaTypeList},
		{Path: "env.sources.*", Scope: both, Type: SchemaTypeString}, // or a { set, unset } table (readableLegacyShapeAccepted)
		{Path: "env.sources.*.set", Scope: both, Type: SchemaTypeObject},
		{Path: "env.sources.*.set.*", Scope: both, Type: SchemaTypeString},
		{Path: "env.sources.*.unset", Scope: both, Type: SchemaTypeList},
		{Path: "env.sources.*.unset.*", Scope: both, Type: SchemaTypeString},
		{Path: "env.files", Scope: both, Type: SchemaTypeList},
		{Path: "env.files.*", Scope: both, Type: SchemaTypeString},
		{Path: "env.set", Scope: both, Type: SchemaTypeObject},
		{Path: "env.set.*", Scope: both, Type: SchemaTypeString},
		{Path: "env.unset", Scope: both, Type: SchemaTypeList},
		{Path: "env.unset.*", Scope: both, Type: SchemaTypeString},
		// The private set (docs/reference/providers.md#the-two-env-sets-public-and-private, SE-D3): files and set, no sources
		// and no unset; a value here reaches only the agents whose provider or MCP server claims it.
		{Path: "env.secrets", Scope: both, Type: SchemaTypeObject},
		{Path: "env.secrets.files", Scope: both, Type: SchemaTypeList},
		{Path: "env.secrets.files.*", Scope: both, Type: SchemaTypeString},
		{Path: "env.secrets.set", Scope: both, Type: SchemaTypeObject},
		{Path: "env.secrets.set.*", Scope: both, Type: SchemaTypeString},
		{Path: "allow", Scope: user, Type: SchemaTypeObject},
		{Path: "allow.*", Scope: user, Type: SchemaTypeObject},
		{Path: "allow.*.always", Scope: user, Type: SchemaTypeList},
		{Path: "allow.*.always.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.*.on_request", Scope: user, Type: SchemaTypeList},
		{Path: "allow.*.on_request.*", Scope: user, Type: SchemaTypeString},
		// The off switch of a pack's off-switch loophole (docs/reference/config/rulings.md
		// LC-D3); a pack that ships none is refused for it (AllowNudgeOffNoSwitch).
		{Path: "allow.*.off", Scope: user, Type: SchemaTypeBoolean},
		{Path: "allow.*.*", Scope: user, Type: SchemaTypeAny},
		{Path: "allow.*.never", Scope: user, Type: SchemaTypeList},
		{Path: "allow.*.never.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.*.context", Scope: user, Type: SchemaTypeString},
		{Path: "requests.*.read", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "requests.*.read.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "requests.*.all", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.*.all.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "requests.*.working_set", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.*.working_set.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "requests.*.review_requested", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.*.review_requested.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "scopes", Scope: both, Type: SchemaTypeObject},
		{Path: "scopes.*", Scope: both, Type: SchemaTypeObject},
		{Path: "scopes.*.source", Scope: both, Type: SchemaTypeString},
		{Path: "scopes.*.resource", Scope: both, Type: SchemaTypeString},
		{Path: "scopes.*.resources", Scope: both, Type: SchemaTypeList},
		{Path: "scopes.*.resources.*", Scope: both, Type: SchemaTypeString},
		{Path: "scopes.*.context", Scope: user, Type: SchemaTypeString},
		{Path: "scopes.*.allow", Scope: user, Type: SchemaTypeObject},
		{Path: "scopes.*.allow.always", Scope: user, Type: SchemaTypeList},
		{Path: "scopes.*.allow.always.*", Scope: user, Type: SchemaTypeString},
		{Path: "scopes.*.allow.on_request", Scope: user, Type: SchemaTypeList},
		{Path: "scopes.*.allow.on_request.*", Scope: user, Type: SchemaTypeString},
		{Path: "scopes.*.allow.never", Scope: user, Type: SchemaTypeList},
		{Path: "scopes.*.allow.never.*", Scope: user, Type: SchemaTypeString},
		{Path: "scopes.*.requests", Scope: workspace, Type: SchemaTypeObject},
		{Path: "scopes.*.requests.read", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "scopes.*.requests.read.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "scopes.*.requests.all", Scope: workspace, Type: SchemaTypeObject},
		{Path: "scopes.*.requests.all.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "scopes.*.requests.working_set", Scope: workspace, Type: SchemaTypeObject},
		{Path: "scopes.*.requests.working_set.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "scopes.*.requests.review_requested", Scope: workspace, Type: SchemaTypeObject},
		{Path: "scopes.*.requests.review_requested.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "contexts", Scope: user, Type: SchemaTypeObject},
		{Path: "contexts.*", Scope: user, Type: SchemaTypeObject},
		{Path: "contexts.*.source", Scope: user, Type: SchemaTypeString},
		{Path: "contexts.*.*", Scope: user, Type: SchemaTypeString},
		{Path: "requests", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.*", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.git.push", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.git.push.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.git.new_branches", Scope: workspace, Type: SchemaTypeBoolean},
		{Path: "requests.git.push_tags", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.git.push_tags.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.*.repos", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.*.repos.*", Scope: workspace, Type: SchemaTypeString},
		// A project's off switch for its pack's off-switch loophole, this workspace's
		// launches only (docs/reference/config/rulings.md LC-D3, LC-D15).
		{Path: "requests.*.off", Scope: workspace, Type: SchemaTypeBoolean},
		// Pack-free HTTP auth proxy workspace opt-ins (OQ-PFHP1, OQ-PFHP2).
		{Path: "requests.http_proxy", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.http_proxy.*", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.http_proxy.*.allowed_routes", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.http_proxy.*.allowed_routes.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.http_proxy.*.allowed_methods", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.http_proxy.*.allowed_methods.*", Scope: workspace, Type: SchemaTypeString},
		// Pack-free HTTP auth proxies (PFHP-D1, user-only).
		{Path: "http_proxy", Scope: user, Type: SchemaTypeObject},
		{Path: "http_proxy.*", Scope: user, Type: SchemaTypeObject},
		{Path: "http_proxy.*.url", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.token_file", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.listen", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.env", Scope: user, Type: SchemaTypeMixed},
		{Path: "http_proxy.*.env.*", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.allowed_routes", Scope: user, Type: SchemaTypeList},
		{Path: "http_proxy.*.allowed_routes.*", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.allowed_methods", Scope: user, Type: SchemaTypeList},
		{Path: "http_proxy.*.allowed_methods.*", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.caller_token", Scope: user, Type: SchemaTypeBoolean},
		{Path: "http_proxy.*.strip_headers", Scope: user, Type: SchemaTypeList},
		{Path: "http_proxy.*.strip_headers.*", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.inject_headers", Scope: user, Type: SchemaTypeObject},
		{Path: "http_proxy.*.inject_headers.*", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.workspaces", Scope: user, Type: SchemaTypeList},
		{Path: "http_proxy.*.workspaces.*", Scope: user, Type: SchemaTypeString},
		{Path: "http_proxy.*.on_request", Scope: user, Type: SchemaTypeBoolean},
		// Host-enforced EC2/SSM tag fences, shape/count/volume/TTL caps, and network pins (YOLO-JAIL-102, user-only).
		{Path: "aws_ec2_fences", Scope: user, Type: SchemaTypeObject},
		{Path: "aws_ec2_fences.*", Scope: user, Type: SchemaTypeObject},
		{Path: "aws_ec2_fences.*.tags", Scope: user, Type: SchemaTypeObject},
		{Path: "aws_ec2_fences.*.tags.*", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.instance_types", Scope: user, Type: SchemaTypeList},
		{Path: "aws_ec2_fences.*.instance_types.*", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.max_instances", Scope: user, Type: SchemaTypeNumber},
		{Path: "aws_ec2_fences.*.max_volume_gb", Scope: user, Type: SchemaTypeNumber},
		{Path: "aws_ec2_fences.*.max_ttl", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.subnets", Scope: user, Type: SchemaTypeList},
		{Path: "aws_ec2_fences.*.subnets.*", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.security_groups", Scope: user, Type: SchemaTypeList},
		{Path: "aws_ec2_fences.*.security_groups.*", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.iam_instance_profiles", Scope: user, Type: SchemaTypeList},
		{Path: "aws_ec2_fences.*.iam_instance_profiles.*", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.ami_name_prefixes", Scope: user, Type: SchemaTypeList},
		{Path: "aws_ec2_fences.*.ami_name_prefixes.*", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.shutdown_behavior", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.profile", Scope: user, Type: SchemaTypeString},
		{Path: "aws_ec2_fences.*.region", Scope: user, Type: SchemaTypeString},
		// A pack's request for a grant kind (`<kind> = true`, or `<kind> = [values]` for a valued
		// one) or a workspace-scope setting: typed by the selected pack's declarations
		// (ResolveReadableAllowance, ResolveLoopholeGrants), as `allow.*.*` is.
		{Path: "requests.*.*", Scope: workspace, Type: SchemaTypeAny},
		// A named repository (GW-D76, GW-D79): `repo` is its identity, `requests.<broker>` its own
		// write lines, read by ResolveReadableAllowance; a broker's value is typed there, per the
		// capability it names, so the walk stops at the any row.
		{Path: "repos", Scope: both, Type: SchemaTypeObject},
		{Path: "repos.*", Scope: both, Type: SchemaTypeObject},
		{Path: "repos.*.repo", Scope: both, Type: SchemaTypeString},
		// A user's ceiling for one named repository (GW-D64): `allow.<broker>` lists under the table,
		// read by BrokeredGrantKindsForRepo and checked by the gate as [allow.<broker>] is.
		{Path: "repos.*.allow", Scope: user, Type: SchemaTypeObject},
		{Path: "repos.*.allow.*", Scope: user, Type: SchemaTypeAny},
		{Path: "repos.*.allow.always", Scope: user, Type: SchemaTypeList},
		{Path: "repos.*.allow.always.*", Scope: user, Type: SchemaTypeString},
		{Path: "repos.*.allow.on_request", Scope: user, Type: SchemaTypeList},
		{Path: "repos.*.allow.on_request.*", Scope: user, Type: SchemaTypeString},
		{Path: "repos.*.allow.never", Scope: user, Type: SchemaTypeList},
		{Path: "repos.*.allow.never.*", Scope: user, Type: SchemaTypeString},
		{Path: "repos.*.allow.*.always", Scope: user, Type: SchemaTypeList},
		{Path: "repos.*.allow.*.always.*", Scope: user, Type: SchemaTypeString},
		{Path: "repos.*.allow.*.on_request", Scope: user, Type: SchemaTypeList},
		{Path: "repos.*.allow.*.on_request.*", Scope: user, Type: SchemaTypeString},
		{Path: "repos.*.allow.*.never", Scope: user, Type: SchemaTypeList},
		{Path: "repos.*.allow.*.never.*", Scope: user, Type: SchemaTypeString},
		{Path: "repos.*.requests", Scope: workspace, Type: SchemaTypeObject},
		{Path: "repos.*.requests.*", Scope: workspace, Type: SchemaTypeAny},
		{Path: "repos.*.requests.read", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "repos.*.requests.*.read", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "repos.*.requests.github.working_set", Scope: workspace, Type: SchemaTypeObject},
		{Path: "repos.*.requests.github.working_set.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "repos.*.requests.github.review_requested", Scope: workspace, Type: SchemaTypeObject},
		{Path: "repos.*.requests.github.review_requested.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "repos.*.requests.github.all", Scope: workspace, Type: SchemaTypeObject},
		{Path: "repos.*.requests.github.all.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "requests.github.repos", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.repos.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.github.create_pr", Scope: workspace, Type: SchemaTypeBoolean},
		{Path: "requests.github.create_issue", Scope: workspace, Type: SchemaTypeBoolean},
		{Path: "requests.github.runs", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.runs.*", Scope: workspace, Type: SchemaTypeString},
		// The former spelling of requests.github.runs, read as it (formerspellings.go, GW-D78).
		{Path: "requests.github.dispatch_workflows", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.dispatch_workflows.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.github.dispatch_refs", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.dispatch_refs.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.github.approve_runs", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.approve_runs.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.github.approve_fork_runs", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.approve_fork_runs.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.github.releases", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.releases.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.github.labels", Scope: workspace, Type: SchemaTypeBoolean},
		{Path: "requests.github.projects", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.github.projects.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "requests.github.working_set", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.github.working_set.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "requests.github.review_requested", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.github.review_requested.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "requests.github.all", Scope: workspace, Type: SchemaTypeObject},
		{Path: "requests.github.all.*", Scope: workspace, Type: SchemaTypeMixed},
		{Path: "active_provider", Scope: user, Type: SchemaTypeObject},
		{Path: "active_provider.default", Scope: user, Type: SchemaTypeMixed},
		{Path: "active_provider.*", Scope: user, Type: SchemaTypeMixed},
		{Path: "active_provider.default.*", Scope: user, Type: SchemaTypeString},
		{Path: "active_provider.*.*", Scope: user, Type: SchemaTypeString},
		{Path: "providers", Scope: mixed, Type: SchemaTypeObject},
		{Path: "providers.*", Scope: mixed, Type: SchemaTypeMixed},
		// A provider's `name` and `alias`, a variant's `name` and `alias` (RC-D68): a name
		// replaces the default selection spelling, and an alias is a name or a list of them.
		{Path: "providers.*.name", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.alias", Scope: user, Type: SchemaTypeMixed},
		{Path: "providers.*.alias.*", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.region", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.model", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.via", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants", Scope: user, Type: SchemaTypeObject},
		{Path: "providers.*.variants.*", Scope: user, Type: SchemaTypeMixed},
		{Path: "providers.*.variants.*.name", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants.*.alias", Scope: user, Type: SchemaTypeMixed},
		{Path: "providers.*.variants.*.alias.*", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants.*.model", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants.*.via", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants.*.capabilities", Scope: user, Type: SchemaTypeList},
		{Path: "providers.*.variants.*.capabilities.*", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants.*.enforce_models", Scope: user, Type: SchemaTypeBoolean},
		{Path: "providers.*.variants.*.subagents", Scope: user, Type: SchemaTypeObject},
		{Path: "providers.*.variants.*.subagents.default", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants.*.subagents.roles", Scope: user, Type: SchemaTypeObject},
		{Path: "providers.*.variants.*.subagents.roles.*", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.variants.*.*", Scope: user, Type: SchemaTypeAny},
		{Path: "providers.*.every_model", Scope: both, Type: SchemaTypeObject},
		{Path: "providers.*.every_model.api", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.every_model.thinking", Scope: both, Type: SchemaTypeList},
		{Path: "providers.*.every_model.thinking.*", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.every_model.accepts", Scope: both, Type: SchemaTypeList},
		{Path: "providers.*.every_model.accepts.*", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.every_model.max_tokens", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.reasoning", Scope: both, Type: SchemaTypeBoolean},
		{Path: "providers.*.every_model.strict_tools", Scope: both, Type: SchemaTypeBoolean},
		{Path: "providers.*.every_model.context", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.base", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.every_model.openrouter_routing", Scope: both, Type: SchemaTypeObject},
		{Path: "providers.*.every_model.description", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.every_model.name", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.every_model.price", Scope: both, Type: SchemaTypeObject},
		{Path: "providers.*.every_model.price.*", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.price.input", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.price.output", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.price.cache_read", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.price.cache_write", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.images", Scope: both, Type: SchemaTypeObject},
		{Path: "providers.*.every_model.images.max_width", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.images.max_height", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.images.max_bytes", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.images.jpeg_quality", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.every_model.*", Scope: both, Type: SchemaTypeAny},
		{Path: "providers.*.every_model.*.*", Scope: both, Type: SchemaTypeAny},
		{Path: "providers.*.models", Scope: user, Type: SchemaTypeObject},
		{Path: "providers.*.models.*", Scope: user, Type: SchemaTypeObject},
		{Path: "providers.*.models.*.name", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.api", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.vendor", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.accepts", Scope: both, Type: SchemaTypeList},
		{Path: "providers.*.models.*.accepts.*", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.max_tokens", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.reasoning", Scope: both, Type: SchemaTypeBoolean},
		{Path: "providers.*.models.*.strict_tools", Scope: both, Type: SchemaTypeBoolean},
		{Path: "providers.*.models.*.thinking", Scope: both, Type: SchemaTypeList},
		{Path: "providers.*.models.*.thinking.*", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.context", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.description", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.price", Scope: both, Type: SchemaTypeObject},
		{Path: "providers.*.models.*.price.*", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.price.input", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.price.output", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.price.cache_read", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.price.cache_write", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.twin_of", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.compact_at", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.images", Scope: both, Type: SchemaTypeObject},
		{Path: "providers.*.models.*.images.max_width", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.images.max_height", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.images.max_bytes", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.images.jpeg_quality", Scope: both, Type: SchemaTypeNumber},
		{Path: "providers.*.models.*.base", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.extends", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.openrouter_routing", Scope: both, Type: SchemaTypeObject},
		{Path: "providers.*.models.*.openrouter_routing.*", Scope: both, Type: SchemaTypeAny},
		// A row keyed by a name says which model it is (MF-D1); a row may send another id
		// (MF-D3). docs/design/model-facts-migration.md.
		{Path: "providers.*.models.*.model", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.models.*.wire_id", Scope: both, Type: SchemaTypeString},
		// Facts written once and shared by a model's routes (MF-D2), in the row fact spellings,
		// without what only a route can say (packdecl.ModelFactsRouteOnlyKeys). Either scope: the
		// legacy reader merges a workspace's entries too (docs/reference/config/rulings.md LC-D9).
		{Path: "model_facts", Scope: both, Type: SchemaTypeObject},
		{Path: "model_facts.*", Scope: both, Type: SchemaTypeObject},
		{Path: "model_facts.*.name", Scope: both, Type: SchemaTypeString},
		{Path: "model_facts.*.description", Scope: both, Type: SchemaTypeString},
		{Path: "model_facts.*.vendor", Scope: both, Type: SchemaTypeString},
		{Path: "model_facts.*.api", Scope: both, Type: SchemaTypeString},
		{Path: "model_facts.*.thinking", Scope: both, Type: SchemaTypeList},
		{Path: "model_facts.*.thinking.*", Scope: both, Type: SchemaTypeString},
		{Path: "model_facts.*.accepts", Scope: both, Type: SchemaTypeList},
		{Path: "model_facts.*.accepts.*", Scope: both, Type: SchemaTypeString},
		{Path: "model_facts.*.max_tokens", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.reasoning", Scope: both, Type: SchemaTypeBoolean},
		{Path: "model_facts.*.strict_tools", Scope: both, Type: SchemaTypeBoolean},
		{Path: "model_facts.*.context", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.base", Scope: both, Type: SchemaTypeString},
		{Path: "model_facts.*.openrouter_routing", Scope: both, Type: SchemaTypeObject},
		{Path: "model_facts.*.openrouter_routing.*", Scope: both, Type: SchemaTypeAny},
		{Path: "model_facts.*.price", Scope: both, Type: SchemaTypeObject},
		{Path: "model_facts.*.price.input", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.price.output", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.price.cache_read", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.price.cache_write", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.images", Scope: both, Type: SchemaTypeObject},
		{Path: "model_facts.*.images.max_width", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.images.max_height", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.images.max_bytes", Scope: both, Type: SchemaTypeNumber},
		{Path: "model_facts.*.images.jpeg_quality", Scope: both, Type: SchemaTypeNumber},
		{Path: "network.mode", Scope: both, Type: SchemaTypeString},
		{Path: "providers.*.api_key_env_name", Scope: user, Type: SchemaTypeMixed},
		{Path: "providers.*.platform", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.inherits", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.models_only", Scope: user, Type: SchemaTypeBoolean},
		{Path: "providers.*.capabilities", Scope: user, Type: SchemaTypeList},
		{Path: "providers.*.capabilities.*", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.wire_api", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.endpoints", Scope: user, Type: SchemaTypeObject},
		{Path: "providers.*.endpoints.*", Scope: user, Type: SchemaTypeObject},
		{Path: "providers.*.endpoints.*.base_url", Scope: user, Type: SchemaTypeString},
		{Path: "providers.*.endpoints.*.wire_api", Scope: user, Type: SchemaTypeString},
		{Path: "mounts", Scope: mixed, Type: SchemaTypeList},
		{Path: "mounts.*", Scope: mixed, Type: SchemaTypeMixed},
		{Path: "mounts.*.host", Scope: mixed, Type: SchemaTypeString},
		{Path: "mounts.*.at", Scope: mixed, Type: SchemaTypeString},
		{Path: "mounts.*.mode", Scope: mixed, Type: SchemaTypeString},
		{Path: "mounts.*.optional", Scope: mixed, Type: SchemaTypeBoolean},
		// A list of entries, each a path string or a table (checkHostFiles), as in the legacy file.
		{Path: "host_files", Scope: mixed, Type: SchemaTypeList},
		{Path: "host_files.*", Scope: mixed, Type: SchemaTypeMixed},
		{Path: "host_files.*.path", Scope: mixed, Type: SchemaTypeString},
		{Path: "host_files.*.source", Scope: mixed, Type: SchemaTypeString},
		{Path: "host_files.*.content", Scope: mixed, Type: SchemaTypeString},
		{Path: "host_files.*.codec", Scope: mixed, Type: SchemaTypeString},
		{Path: "host_files.*.managed", Scope: mixed, Type: SchemaTypeAny},
		{Path: "host_files.*.defaults", Scope: mixed, Type: SchemaTypeAny},
		{Path: "host_files.*.mode", Scope: mixed, Type: SchemaTypeString},
		{Path: "programs.autoprune", Scope: user, Type: SchemaTypeBoolean},
		{Path: "programs.overrides.*.path", Scope: user, Type: SchemaTypeString},
		{Path: "programs.overrides.*.prebuilt", Scope: user, Type: SchemaTypeBoolean},
		{Path: "programs.overrides.*.run", Scope: user, Type: SchemaTypeString},
		// A language server's entry, so its removal spelling ("off", RC-D52) has a path.
		{Path: "lsp_servers.*", Scope: both, Type: SchemaTypeObject},
		{Path: "mcp_servers", Scope: both, Type: SchemaTypeObject},
		{Path: "mcp_servers.*", Scope: both, Type: SchemaTypeObject},
		{Path: "mcp_servers.*.command", Scope: both, Type: SchemaTypeList},
		{Path: "mcp_servers.*.command.*", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.args", Scope: both, Type: SchemaTypeList},
		{Path: "mcp_servers.*.args.*", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.env", Scope: both, Type: SchemaTypeObject},
		{Path: "mcp_servers.*.env.*", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.requires_env", Scope: both, Type: SchemaTypeList},
		{Path: "mcp_servers.*.requires_env.*", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.provides", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.url", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.transport", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.headers", Scope: both, Type: SchemaTypeObject},
		{Path: "mcp_servers.*.headers.*", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.oauth", Scope: both, Type: SchemaTypeObject},
		{Path: "mcp_servers.*.oauth.client_id", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.oauth.scopes", Scope: both, Type: SchemaTypeList},
		{Path: "mcp_servers.*.oauth.scopes.*", Scope: both, Type: SchemaTypeString},
		{Path: "mcp_servers.*.oauth.callback_port", Scope: both, Type: SchemaTypeNumber},
		// User scope only (MA-D11): it moves the server's sign-in into the machine-wide tier.
		{Path: "mcp_servers.*.sign_in", Scope: user, Type: SchemaTypeString},
		// User scope only (GS-D4): binds the remote MCP server to a host-only [auth_services.<name>].
		{Path: "mcp_servers.*.auth_service", Scope: user, Type: SchemaTypeString},
		// User scope only (GS-D1): generalized host-side OAuth service registrations.
		{Path: "auth_services", Scope: user, Type: SchemaTypeObject},
		{Path: "auth_services.*", Scope: user, Type: SchemaTypeObject},
		{Path: "auth_services.*.type", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.issuer", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.authorization_endpoint", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.token_endpoint", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.client_id", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.client_secret_file", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.client_secret_command", Scope: user, Type: SchemaTypeList},
		{Path: "auth_services.*.client_secret_command.*", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.scopes", Scope: user, Type: SchemaTypeList},
		{Path: "auth_services.*.scopes.*", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.extra_auth_params", Scope: user, Type: SchemaTypeObject},
		{Path: "auth_services.*.extra_auth_params.*", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.callback_port", Scope: user, Type: SchemaTypeNumber},
		{Path: "auth_services.*.resource", Scope: user, Type: SchemaTypeString},
		{Path: "auth_services.*.audience", Scope: user, Type: SchemaTypeString},
		{Path: "allow.auth_services", Scope: user, Type: SchemaTypeObject},
		{Path: "allow.auth_services.always", Scope: user, Type: SchemaTypeList},
		{Path: "allow.auth_services.always.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.auth_services.on_request", Scope: user, Type: SchemaTypeList},
		{Path: "allow.auth_services.on_request.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.auth_services.never", Scope: user, Type: SchemaTypeList},
		{Path: "allow.auth_services.never.*", Scope: user, Type: SchemaTypeString},
		{Path: "requests.auth_services", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.auth_services.*", Scope: workspace, Type: SchemaTypeString},
		// Default-off per-workspace grants for sign_in = "once" MCP servers (mcpservergrants.go).
		{Path: "allow.mcp_servers", Scope: user, Type: SchemaTypeObject},
		{Path: "allow.mcp_servers.always", Scope: user, Type: SchemaTypeList},
		{Path: "allow.mcp_servers.always.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.mcp_servers.on_request", Scope: user, Type: SchemaTypeList},
		{Path: "allow.mcp_servers.on_request.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.mcp_servers.never", Scope: user, Type: SchemaTypeList},
		{Path: "allow.mcp_servers.never.*", Scope: user, Type: SchemaTypeString},
		{Path: "requests.mcp_servers", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.mcp_servers.*", Scope: workspace, Type: SchemaTypeString},
		{Path: "allow.artifacts", Scope: user, Type: SchemaTypeObject},
		{Path: "allow.artifacts.always", Scope: user, Type: SchemaTypeList},
		{Path: "allow.artifacts.always.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.artifacts.on_request", Scope: user, Type: SchemaTypeList},
		{Path: "allow.artifacts.on_request.*", Scope: user, Type: SchemaTypeString},
		{Path: "allow.artifacts.never", Scope: user, Type: SchemaTypeList},
		{Path: "allow.artifacts.never.*", Scope: user, Type: SchemaTypeString},
		{Path: "requests.artifacts", Scope: workspace, Type: SchemaTypeList},
		{Path: "requests.artifacts.*", Scope: workspace, Type: SchemaTypeString},
		// Shared data artifacts and catalogs (OQ-SDA1..OQ-SDA3, SDA-D5).
		{Path: "artifact_catalogs", Scope: both, Type: SchemaTypeList},
		{Path: "artifact_catalogs.*", Scope: both, Type: SchemaTypeObject},
		{Path: "artifact_catalogs.*.name", Scope: both, Type: SchemaTypeString},
		{Path: "artifact_catalogs.*.url", Scope: both, Type: SchemaTypeString},
		{Path: "artifact_catalogs.*.requires_auth", Scope: both, Type: SchemaTypeBoolean},
		{Path: "artifact_catalogs.*.credential_ref", Scope: both, Type: SchemaTypeString},
		{Path: "artifact_catalogs.*.headers", Scope: both, Type: SchemaTypeObject},
		{Path: "artifact_catalogs.*.headers.*", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts", Scope: both, Type: SchemaTypeList},
		{Path: "artifacts.*", Scope: both, Type: SchemaTypeObject},
		{Path: "artifacts.*.ref", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.url", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.sha256", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.format", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.target", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.mode", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.tier_hint", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.requires_auth", Scope: both, Type: SchemaTypeBoolean},
		{Path: "artifacts.*.credential_ref", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.headers", Scope: both, Type: SchemaTypeObject},
		{Path: "artifacts.*.headers.*", Scope: both, Type: SchemaTypeString},
		{Path: "artifacts.*.allow_full_copy", Scope: both, Type: SchemaTypeBoolean},
	}
	for _, key := range entries {
		add(key.Path, key.Scope, key.Type)
	}
	// One bounded env layer grammar, repeated for the three classes and target map.
	var envFields []SchemaKey
	for path, key := range paths {
		if strings.HasPrefix(path, "env.") {
			envFields = append(envFields, key)
		}
	}
	prefixes := []string{"env", "env.layers.*"}
	add("env.layers", both, SchemaTypeList)
	add("env.layers.*", both, SchemaTypeObject)
	for _, prefix := range prefixes {
		if prefix != "env" {
			for _, field := range envFields {
				add(prefix+strings.TrimPrefix(field.Path, "env"), both, field.Type)
			}
		}
		add(prefix+".for", both, SchemaTypeObject)
		for _, scope := range []string{"container", "guest", "host", "for.*"} {
			add(prefix+"."+scope, both, SchemaTypeObject)
			for _, field := range envFields {
				add(prefix+"."+scope+strings.TrimPrefix(field.Path, "env"), both, field.Type)
			}
		}
	}
	out := make([]SchemaKey, 0, len(paths))
	for path, key := range paths {
		key.Removal = readableRemovalPolicy(path)
		key.CrossScopeClearable = readableCrossScopeClearable(path)
		out = append(out, key)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func readableProviderScope(path string) SchemaScope {
	if path == "providers" || path == "providers.*" {
		return SchemaScopeFieldSensitive
	}
	for _, prefix := range []string{
		"providers.*.name", "providers.*.alias", "providers.*.model", "providers.*.via",
		"providers.*.base_url", "providers.*.wire_api", "providers.*.api_key_env_name",
		"providers.*.platform", "providers.*.endpoints", "providers.*.variants", "providers.*.inherits",
		"providers.*.models_only",
	} {
		if path == prefix || strings.HasPrefix(path, prefix+".") {
			return SchemaScopeUserOnly
		}
	}
	return SchemaScopeBoth
}

func schemaKeys(paths map[string]struct{}, scope func(string) SchemaScope, typ func(string) SchemaType, removal func(string) RemovalPolicy) []SchemaKey {
	out := make([]SchemaKey, 0, len(paths))
	for path := range paths {
		out = append(out, SchemaKey{Path: path, Scope: scope(path), Type: typ(path), Removal: removal(path)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func legacySchemaScope(path string) SchemaScope {
	if path == "resources.cpu_priority" {
		return SchemaScopeUserOnly
	}
	for _, root := range TopLevelConfigKeys() {
		if WorkspaceUserScopeOnlyKey(root) && (path == root || strings.HasPrefix(path, root+".")) {
			return SchemaScopeUserOnly
		}
	}
	if fieldSensitivePath(path) {
		return SchemaScopeFieldSensitive
	}
	return SchemaScopeBoth
}

func fieldSensitivePath(path string) bool {
	for _, root := range []string{"providers", "mounts", "loopholes", "brokered", "host_files", "packs"} {
		if path == root || strings.HasPrefix(path, root+".") {
			return true
		}
	}
	return false
}

func legacySchemaType(path string) SchemaType {
	switch path {
	case "setup", "mise_store", "storage.artifacts_fast_root", "storage.artifacts_cold_root", "mcp_sign_in_store", "scratch_dir", "ephemeral_storage", "ephemeral_storage_size", "agents_md_extra", "on_request", "promotion_target", "shipped_skill_prefix",
		"setups.*.confinement", "setups.*.run_as", "setups.*.provider", "setups.*.provider_bin",
		"envs.*.description", "envs.*.setup", "envs.*.network", "envs.*.workdir", "envs.*.scratch_root",
		"envs.*.packs.*", "envs.*.packages.*", "envs.*.loopholes.*", "envs.*.shims.*", "envs.*.profile.*", "envs.*.env.*",
		"mcp_servers.*.command", "mcp_servers.*.url", "mcp_servers.*.transport",
		"mcp_servers.*.provides", "mcp_servers.*.headers.*", "mcp_servers.*.oauth.client_id",
		"mcp_servers.*.oauth.scopes.*":
		return SchemaTypeString
	case "stores.headroom_floor", "stores.budgets.*":
		// Mixed: a size is a string ("10 GiB") or an integer byte count; storesValue checks the value.
		return SchemaTypeMixed
	case "stores", "stores.budgets":
		return SchemaTypeObject
	case "setups", "setups.*", "envs", "envs.*", "envs.*.env", "workspace_sets", "workspace_sets.*", "storage":
		return SchemaTypeObject
	case "workspace_sets.*.workspaces.*":
		return SchemaTypeString
	case "repo_path", "programs.overrides.*.run",
		"providers.*.region", "providers.*.base_url", "providers.*.wire_api",
		"providers.*.endpoints.*.base_url", "providers.*.endpoints.*.wire_api",
		"providers.*.models.*.id", "providers.*.models.*.name", "providers.*.models.*.description",
		"providers.*.models.*.vendor", "providers.*.models.*.base", "providers.*.models.*.wire_id",
		"profiles.*.model", "profiles.*.provider", "profiles.*.via",
		"mounts.*.host", "mounts.*.at", "mounts.*.mode", "host_files.*.path", "host_files.*.source",
		"host_files.*.content", "host_files.*.codec", "host_files.*.mode",
		"devices.*.usb", "devices.*.description", "devices.*.cgroup_rule",
		"gpu.devices", "gpu.capabilities", "gpu.vendor", "gpu.mode", "gpu.hsa_override_gfx_version",
		"network.mode", "resources.memory", "resources.cpu_priority", "repo_instructions.mode", "repo_instructions.replace_with",
		"brokered.*.grants.*.kind", "brokered.*.grants.*.repo", "brokered.*.grants.*.branch", "brokered.*.grants.*.tag",
		"brokered.*.sets.*.name", "brokered.*.sets.*.mode", "brokered.*.sets.*.window",
		"brokered.*.sets.*.max_window":
		return SchemaTypeString
	case "include_if_found.*", "packages.*.name", "packages.*.nixpkgs", "packages.*.version", "packages.*.url", "packages.*.hash",
		"packages.*.outputs.*", "packages.*.platforms.*", "providers.*.models.*.input.*", "host_path.*":
		return SchemaTypeString
	case "resource_groups.default", "resource_groups.maintenance", "resource_groups.workspaces.*", "resource_groups.projects.*":
		return SchemaTypeString
	case "resource_groups.agent_percent":
		return SchemaTypeNumber
	case "packages", "env_sources", "include_if_found", "writable_home_dirs", "required_capabilities",
		"mcp_servers.*.oauth.scopes",
		"providers.*.capabilities", "providers.*.models.*.input",
		"brokered.*.repos", "brokered.*.grant_kinds", "brokered.*.grants", "network.ports", "network.forward_host_ports",
		"devices", "packages.*.outputs", "packages.*.platforms", "host_path", "host_files", "workspace_sets.*.workspaces",
		"envs.*.packs", "envs.*.packages", "envs.*.loopholes", "envs.*.shims":
		return SchemaTypeList
	case "mounts.*.optional", "programs.autoprune", "programs.overrides.*.prebuilt", "profiles.*.enforce_models",
		"gpu.enabled", "gpu.seccomp_unconfined", "gpu.vaapi", "providers.*.models_only", "providers.*.models.*.reasoning", "loopholes.*.enabled",
		"host_floor.*", "host_wrappers.*", "workspace_packs.*", "envs.*.ephemeral":
		return SchemaTypeBoolean
	case "providers.*.models.*.context_window", "providers.*.models.*.max_tokens",
		"providers.*.models.*.cost.input", "providers.*.models.*.cost.output",
		"providers.*.models.*.cost.cache_read", "providers.*.models.*.cost.cache_write",
		"brokered.*.sets.*.uses", "resources.pids_limit":
		return SchemaTypeNumber
	case "mcp_servers.*.headers", "mcp_servers.*.oauth":
		return SchemaTypeObject
	case "resource_groups", "resource_groups.workspaces", "resource_groups.projects":
		return SchemaTypeObject
	case "mcp_servers.*.oauth.callback_port":
		return SchemaTypeNumber
	case "network", "security", "providers", "profiles", "loopholes", "brokered", "resources", "gpu", "repo_instructions", "mcp_servers.*",
		"providers.*.endpoints", "providers.*.models", "providers.*.options", "providers.*.models.*.cost",
		"model_facts", "model_facts.*", "profiles.*", "loopholes.*.settings", "programs", "programs.overrides", "programs.overrides.*",
		"brokered.*", "brokered.*.grants.*", "brokered.*.sets", "brokered.*.sets.*":
		return SchemaTypeObject
	case "host_files.*.managed", "host_files.*.defaults":
		return SchemaTypeAny
	case "profile", "packs", "mounts.*", "host_files.*", "devices.*", "packages.*", "resources.cpus", "resources.io",
		"security.blocked_tools.*", "envs.*.profile":
		return SchemaTypeMixed
	case "profile.*", "profile.*.*", "profiles.*.*":
		return SchemaTypeMixed
	case "brokered.*.sets.*.admit":
		return SchemaTypeList
	default:
		return SchemaTypeAny
	}
}

func readableRemovalPolicy(path string) RemovalPolicy {
	if path == "env.layers" {
		return RemovalEmptyList
	}
	if strings.HasPrefix(path, "env.") {
		parts := strings.Split(strings.TrimPrefix(path, "env."), ".")
		if len(parts) >= 2 && parts[0] == "layers" && parts[1] == "*" {
			parts = parts[2:]
		}
		if len(parts) > 0 {
			switch parts[0] {
			case "container", "guest", "host":
				parts = parts[1:]
			case "for":
				if len(parts) >= 2 {
					parts = parts[2:]
				}
			}
		}
		path = "env." + strings.Join(parts, ".")
	}
	for _, rule := range ReadableRemovalPolicies() {
		if rule.Path == path {
			return rule.Policy
		}
	}
	return RemovalUnspecified
}

func readableCrossScopeClearable(path string) bool {
	for _, rule := range ReadableRemovalPolicies() {
		if rule.Path == path {
			return rule.CrossScopeClearable
		}
	}
	return false
}
