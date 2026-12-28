package config

// RemovalPolicy describes an authored removal spelling. Unspecified is deliberate: legacy
// null values are path- and presence-sensitive, so an unrecorded path must not inherit a
// generic interpretation.
type RemovalPolicy uint8

const (
	RemovalUnspecified RemovalPolicy = iota
	RemovalUnsupported
	RemovalNull
	RemovalEmptyList
	RemovalOffString
	RemovalNativeString
	RemovalTombstone
	RemovalUnsetList
)

// RemovalRule attaches one explicitly known removal convention to an exact schema path.
type RemovalRule struct {
	Path                string
	Policy              RemovalPolicy
	CrossScopeClearable bool
}

// RemovalPolicies returns only legacy paths whose null/removal behavior is uniform and known.
// It does not convert values or collapse the legacy null/presence distinctions.
func RemovalPolicies() []RemovalRule {
	return []RemovalRule{
		{Path: "model_facts.*", Policy: RemovalNull},
		{Path: "profile", Policy: RemovalNull},
		{Path: "profile.*", Policy: RemovalNull},
		{Path: "providers.*.models.*", Policy: RemovalNull},
		{Path: "providers.*.models.*.*", Policy: RemovalTombstone},
	}
}

// ReadableRemovalPolicies lists settled removal values in the new authored vocabulary.
func ReadableRemovalPolicies() []RemovalRule {
	return []RemovalRule{
		{Path: "call_roots.*", Policy: RemovalEmptyList},
		{Path: "active_provider.default", Policy: RemovalNativeString},
		{Path: "active_provider.*", Policy: RemovalNativeString},
		{Path: "packs", Policy: RemovalEmptyList},
		{Path: "packs.*.skills.only", Policy: RemovalUnsupported},
		{Path: "packs.*.skills.exclude", Policy: RemovalUnsupported},
		{Path: "skill_imports.*.only", Policy: RemovalEmptyList},
		{Path: "mounts", Policy: RemovalEmptyList},
		{Path: "artifact_catalogs", Policy: RemovalEmptyList},
		{Path: "artifacts", Policy: RemovalEmptyList},
		{Path: "install.nix", Policy: RemovalEmptyList},
		{Path: "install.nix.*.outputs", Policy: RemovalEmptyList},
		{Path: "install.nix.*.platforms", Policy: RemovalEmptyList},
		{Path: "machine.ports", Policy: RemovalEmptyList},
		{Path: "machine.forward", Policy: RemovalEmptyList},
		{Path: "mcp_servers.*.command", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "mcp_servers.*.args", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "mcp_servers.*.oauth.scopes", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "mcp_servers.*.requires_env", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "env.sources", Policy: RemovalEmptyList},
		{Path: "env.sources.*.unset", Policy: RemovalEmptyList},
		{Path: "env.files", Policy: RemovalEmptyList},
		{Path: "env.secrets.files", Policy: RemovalEmptyList},
		{Path: "env.unset", Policy: RemovalEmptyList},
		{Path: "env.set.*", Policy: RemovalUnsetList},
		{Path: "include_if_found", Policy: RemovalEmptyList},
		{Path: "devices", Policy: RemovalEmptyList},
		{Path: "writable_home_dirs", Policy: RemovalEmptyList},
		{Path: "host_files", Policy: RemovalEmptyList},
		{Path: "host_path", Policy: RemovalEmptyList},
		{Path: "workspace_sets.*.workspaces", Policy: RemovalEmptyList},
		{Path: "http_proxy.*.allowed_routes", Policy: RemovalEmptyList},
		{Path: "aws_ec2_fences.*.instance_types", Policy: RemovalEmptyList},
		{Path: "aws_ec2_fences.*.subnets", Policy: RemovalEmptyList},
		{Path: "aws_ec2_fences.*.security_groups", Policy: RemovalEmptyList},
		{Path: "aws_ec2_fences.*.iam_instance_profiles", Policy: RemovalEmptyList},
		{Path: "aws_ec2_fences.*.ami_name_prefixes", Policy: RemovalEmptyList},
		{Path: "http_proxy.*.allowed_methods", Policy: RemovalEmptyList},
		{Path: "http_proxy.*.strip_headers", Policy: RemovalEmptyList},
		{Path: "http_proxy.*.workspaces", Policy: RemovalEmptyList},
		{Path: "requests.http_proxy.*.allowed_routes", Policy: RemovalEmptyList},
		{Path: "requests.http_proxy.*.allowed_methods", Policy: RemovalEmptyList},
		{Path: "envs.*.packs", Policy: RemovalEmptyList},
		{Path: "envs.*.packages", Policy: RemovalEmptyList},
		{Path: "envs.*.loopholes", Policy: RemovalEmptyList},
		{Path: "envs.*.shims", Policy: RemovalEmptyList},
		{Path: "required_capabilities", Policy: RemovalEmptyList},
		{Path: "providers.*.capabilities", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "providers.*.variants.*.capabilities", Policy: RemovalEmptyList},
		{Path: "providers.*.every_model.thinking", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "providers.*.every_model.accepts", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "providers.*.models.*.thinking", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "providers.*.models.*.accepts", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "model_facts.*.thinking", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "model_facts.*.accepts", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "allow.*.always", Policy: RemovalEmptyList},
		{Path: "allow.*.on_request", Policy: RemovalEmptyList},
		{Path: "allow.*.never", Policy: RemovalEmptyList},
		{Path: "allow.auth_services.always", Policy: RemovalEmptyList},
		{Path: "allow.auth_services.on_request", Policy: RemovalEmptyList},
		{Path: "allow.auth_services.never", Policy: RemovalEmptyList},
		{Path: "requests.auth_services", Policy: RemovalEmptyList},
		{Path: "allow.mcp_servers.always", Policy: RemovalEmptyList},
		{Path: "allow.mcp_servers.on_request", Policy: RemovalEmptyList},
		{Path: "allow.mcp_servers.never", Policy: RemovalEmptyList},
		{Path: "requests.mcp_servers", Policy: RemovalEmptyList},
		{Path: "allow.artifacts.always", Policy: RemovalEmptyList},
		{Path: "allow.artifacts.on_request", Policy: RemovalEmptyList},
		{Path: "allow.artifacts.never", Policy: RemovalEmptyList},
		{Path: "requests.artifacts", Policy: RemovalEmptyList},
		{Path: "auth_services.*.client_secret_command", Policy: RemovalEmptyList},
		{Path: "auth_services.*.scopes", Policy: RemovalEmptyList},
		{Path: "scopes.*.resources", Policy: RemovalEmptyList},
		{Path: "scopes.*.allow.always", Policy: RemovalEmptyList},
		{Path: "scopes.*.allow.on_request", Policy: RemovalEmptyList},
		{Path: "scopes.*.allow.never", Policy: RemovalEmptyList},
		{Path: "repos.*.allow.always", Policy: RemovalEmptyList},
		{Path: "repos.*.allow.on_request", Policy: RemovalEmptyList},
		{Path: "repos.*.allow.never", Policy: RemovalEmptyList},
		{Path: "repos.*.allow.*.always", Policy: RemovalEmptyList},
		{Path: "repos.*.allow.*.on_request", Policy: RemovalEmptyList},
		{Path: "repos.*.allow.*.never", Policy: RemovalEmptyList},
		{Path: "requests.git.push", Policy: RemovalEmptyList},
		{Path: "requests.git.push_tags", Policy: RemovalEmptyList},
		{Path: "requests.github.runs", Policy: RemovalEmptyList},
		{Path: "requests.github.dispatch_workflows", Policy: RemovalEmptyList},
		{Path: "requests.github.dispatch_refs", Policy: RemovalEmptyList},
		{Path: "requests.github.approve_runs", Policy: RemovalEmptyList},
		{Path: "requests.github.approve_fork_runs", Policy: RemovalEmptyList},
		{Path: "requests.github.releases", Policy: RemovalEmptyList},
		{Path: "requests.github.projects", Policy: RemovalEmptyList},
		{Path: "requests.*.repos", Policy: RemovalEmptyList},
		{Path: "requests.github.repos", Policy: RemovalEmptyList},
		// A project's `requests.<pack> = "off"` asks for nothing of the pack and takes nothing
		// from it (OQ-RC7's string in a table's place; docs/reference/config/rulings.md LC-D18).
		{Path: "requests.*", Policy: RemovalOffString},
		{Path: "mcp_servers.*", Policy: RemovalOffString},
		// A legacy null under each of these dropped what a lower layer wrote; TOML says it with
		// the spelling the readable merge already gives that meaning (RC-D52).
		{Path: "lsp_servers.*", Policy: RemovalOffString},
		{Path: "install.mise.*", Policy: RemovalOffString},
		{Path: "security.blocked_tools", Policy: RemovalEmptyList, CrossScopeClearable: true},
		{Path: "providers.*", Policy: RemovalOffString},
		{Path: "providers.*.variants.*", Policy: RemovalOffString},
	}
}

func removalPolicy(path string) RemovalPolicy {
	for _, rule := range RemovalPolicies() {
		if path == rule.Path {
			return rule.Policy
		}
	}
	return RemovalUnspecified
}

// IsEmptyListRemovalPath reports whether path is a readable-config list key whose TOML `[]`
// acts as a clearList reset (RemovalEmptyList).
func IsEmptyListRemovalPath(path []string) bool {
	return readableMergeRemovalPolicy(path) == RemovalEmptyList
}

// RemovalClearsAcrossScopes reports whether an explicit empty list at path clears
// user-scope entries across the user -> workspace scope boundary (RC-D76).
func RemovalClearsAcrossScopes(path []string) bool {
	return readableMergeCrossScopeClearable(path)
}
