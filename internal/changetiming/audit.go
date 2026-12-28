package changetiming

// audit.go is the explicit census of every schemaRows key, by the six audit buckets of
// docs/design/zero-restart-live-operation.md §2.3 (ZRL-D1). A bucket says what reads the key,
// which decides its timing; the reason text says why a key that waits for a restart waits.
//
// The census is checked as a SET against schemaRows, in both directions, by
// TestEveryAuditedKeyIsInExactlyOneBucket. A key that joins schemaRows later is placed here by
// what reads it for a running Podman jail (§2.3's rule), and the reason text is added in the
// same change: nothing may fall through to an unexplained "at next restart".

// AuditBucket is one of the six buckets of §2.3, numbered as the design numbers them.
type AuditBucket int

const (
	// BucketLiveBuilt: live now, already built (applied now where the runtime proves it).
	BucketLiveBuilt AuditBucket = 1
	// BucketLivePromoted: live now once the host live publisher or the keeper reaches the
	// running broker; restart-only until then.
	BucketLivePromoted AuditBucket = 2
	// BucketNextSessionBuilt: next session, already built.
	BucketNextSessionBuilt AuditBucket = 3
	// BucketNextSessionPromoted: next session, promoted by ZRL-D7.
	BucketNextSessionPromoted AuditBucket = 4
	// BucketRestartOnly: physically restart-only (image, kernel, cgroup, binds, pack tree).
	BucketRestartOnly AuditBucket = 5
	// BucketHostPolicy: host-only or user-scope policy and CLI verbs.
	BucketHostPolicy AuditBucket = 6
)

// AuditBucketOf returns the §2.3 bucket of a schemaRows key, and false for a key that has none.
func AuditBucketOf(key string) (AuditBucket, bool) {
	b, ok := auditBuckets[key]
	return b, ok
}

// auditBuckets places every schemaRows key in exactly one bucket (§2.3, 76 keys at 736ee96df).
var auditBuckets = map[string]AuditBucket{
	// 1. Live now, already built.
	"brokered": BucketLiveBuilt, "requests": BucketLiveBuilt, "mounts": BucketLiveBuilt,
	"resources": BucketLiveBuilt, "network": BucketLiveBuilt,

	// 2. Live now, promoted by ZRL-D7.
	"call_roots": BucketLivePromoted, "scopes": BucketLivePromoted, "contexts": BucketLivePromoted,
	"repos": BucketLivePromoted, "loopholes": BucketLivePromoted, "artifacts": BucketLivePromoted,
	"artifact_catalogs": BucketLivePromoted, "aws_ec2_fences": BucketLivePromoted, "on_request": BucketLivePromoted,

	// 3. Next session, already built.
	"env_sources": BucketNextSessionBuilt, "providers": BucketNextSessionBuilt, "profiles": BucketNextSessionBuilt,
	"profile": BucketNextSessionBuilt, "model_facts": BucketNextSessionBuilt, "adapters": BucketNextSessionBuilt,
	"mcp_servers": BucketNextSessionBuilt, "lsp_servers": BucketNextSessionBuilt, "security": BucketNextSessionBuilt,
	"mise_tools": BucketNextSessionBuilt, "agents_md_extra": BucketNextSessionBuilt, "briefing_provenance": BucketNextSessionBuilt,

	// 4. Next session, promoted by ZRL-D7.
	"repo_instructions": BucketNextSessionPromoted, "perf_logging": BucketNextSessionPromoted, "skill_imports": BucketNextSessionPromoted,

	// 5. Physically restart-only.
	"packages": BucketRestartOnly, "gpu": BucketRestartOnly, "devices": BucketRestartOnly, "kvm": BucketRestartOnly,
	"resources.cpu_priority": BucketRestartOnly, "resource_groups": BucketRestartOnly, "setup": BucketRestartOnly,
	"setups": BucketRestartOnly, "workspace_readonly": BucketRestartOnly, "per_side_paths": BucketRestartOnly,
	"writable_home_dirs": BucketRestartOnly, "ephemeral_storage": BucketRestartOnly, "ephemeral_storage_size": BucketRestartOnly,
	"scratch_dir": BucketRestartOnly, "share_host_fonts": BucketRestartOnly, "cache_relocations": BucketRestartOnly,
	"mise_store": BucketRestartOnly, "macos_user_shared_tmp": BucketRestartOnly, "host_files": BucketRestartOnly,
	"storage": BucketRestartOnly, "http_proxy": BucketRestartOnly, "packs": BucketRestartOnly, "include_if_found": BucketRestartOnly,
	"shipped_skill_prefix": BucketRestartOnly, "host_import_exclusions": BucketRestartOnly,

	// 6. Host-only or user-scope policy and CLI verbs.
	"workspace_packs": BucketHostPolicy, "workspace_skill_imports": BucketHostPolicy, "required_capabilities": BucketHostPolicy,
	"forbid_host": BucketHostPolicy, "provisioners": BucketHostPolicy, "programs": BucketHostPolicy,
	"agent_updates": BucketHostPolicy, "auth_services": BucketHostPolicy, "mcp_sign_in_store": BucketHostPolicy,
	"envs": BucketHostPolicy, "prune": BucketHostPolicy, "store_maintenance": BucketHostPolicy, "stores": BucketHostPolicy,
	"update_check": BucketHostPolicy, "promotion_target": BucketHostPolicy, "local_clones": BucketHostPolicy,
	"workspace_sets": BucketHostPolicy, "image_paste": BucketHostPolicy, "host_apply_on_launch": BucketHostPolicy,
	"host_floor": BucketHostPolicy, "host_management": BucketHostPolicy, "host_path": BucketHostPolicy,
	"host_shared_credentials": BucketHostPolicy, "host_wrappers": BucketHostPolicy,
}

// restartReasons is the reason a key waits for a restart, or is not applied, on a container jail
// (Podman or Apple Container). Classify fills it in only where a row has no more specific reason,
// so every restart-only outcome names its physical or policy cause.
var restartReasons = map[string]string{
	"packages":               "the image's packages are baked in when the jail's image is built, so a running jail keeps the set it started with",
	"gpu":                    "GPU passthrough is attached when the container is created",
	"devices":                "device nodes are attached when the container is created",
	"kvm":                    "the /dev/kvm passthrough is attached when the container is created",
	"resources.cpu_priority": "the CPU priority lives in a systemd slice that is created with the jail, and podman cannot move a running container into another",
	"resource_groups":        "resource groups create their systemd slices and cgroups when the jail starts",
	"setup":                  "the setup picks the backend when a launch starts, so a running jail keeps its own",
	"setups":                 "the setups table is read when a launch starts, so a running jail keeps the setup it started with",
	"workspace_readonly":     "read-only binds are fixed when the container is created",
	"per_side_paths":         "per-side path binds are fixed when the container is created",
	"writable_home_dirs":     "the home skeleton and its writable mounts are fixed when the container is created",
	"ephemeral_storage":      "the ephemeral storage mount is fixed when the container is created",
	"ephemeral_storage_size": "the ephemeral storage size is fixed when the container is created",
	"scratch_dir":            "the scratch bind is fixed when the container is created",
	"share_host_fonts":       "the host font mount is fixed when the container is created",
	"cache_relocations":      "cache relocation binds are fixed when the container is created",
	"mise_store":             "the mise store mount is fixed when the container is created",
	"macos_user_shared_tmp":  "the shared /tmp is a Seatbelt profile setting for native macos-user sessions; a container jail reads it only at its next restart",
	"host_files":             "host files are bound or copied into the home when the container is created",
	"http_proxy":             "the two-hop http:// adapter and its client address are bound when the proxy boots, so adding, removing, or re-binding an entry waits for a restart (mediated requests.http_proxy.* grants on a running proxy apply live)",
	"packs":                  "the pack tree is immutable for each launch (OQ-PK2); `yolo pack upgrade` swaps binaries",
	"include_if_found":       "the config include graph is resolved at launch; each changed key classifies under its own row",
	"shipped_skill_prefix":   "the shipped skill prefix is part of the immutable per-launch pack tree (OQ-PK2)",
	"host_import_exclusions": "host imports are staged into the jail's home when it launches",

	"repos":             "a running broker takes a named repository live only when it proved live scope (GW-D76, ZRL-D13); otherwise the next restart",
	"loopholes":         "a loophole's bind, device, or interception is fixed when the container starts; a single-hop loopback broker starts and stops live only through `yolo config apply` on a podman jail that proved its live broker mount; otherwise the next restart",
	"storage":           "the [storage] artifact tier roots are read when the host artifact store opens; a running jail never reads them",
	"artifacts":         "shared artifacts go live through the keeper doorway (SDA-D3, ZRL-D2); until then, the next restart",
	"artifact_catalogs": "shared artifact catalogs go live through the keeper doorway (SDA-D3, ZRL-D2); until then, the next restart",
	"aws_ec2_fences":    "a running broker reads this from user config on every EC2 or SSM call, but only a jail whose broker can reach that config is covered; otherwise the next restart",
	"on_request":        "a broker reads on_request per request only when its jail carries the live-broker-asks tag; otherwise the next restart",
	"call_roots":        "a running broker takes a declared root live only when it proved live scope (ZRL-D7); otherwise the next restart",
	"scopes":            "a running broker takes a scope live only when it proved live scope (ZRL-D7); otherwise the next restart",
	"contexts":          "on Podman a running broker reads contexts from user config on every call, so the change applies now (ZRL-D13); elsewhere it waits for the next session or restart",
	"brokered":          "a running broker takes a repository scope live only when it proved live scope; otherwise the next restart",
	"requests":          "requests are read when the jail launches, except mediated grants, which a running daemon reads at its next request",
	"network":           "the network mode and published ports are fixed when the container is created; machine.forward applies live where it was proved",
	"mounts":            "a /ctx mount change applies live only on a Linux podman jail that proved live mounts; otherwise the next restart",
	"resources":         "resource limits change live only on a podman jail that proved a cgroup v2 witness; otherwise the next restart",

	"env_sources":         "the environment is read when a session starts, so a running session keeps the values it started with",
	"providers":           "providers are read when a session starts",
	"profiles":            "profiles are read when a session starts",
	"profile":             "the profile is read when a session starts",
	"model_facts":         "model facts are read when a session starts",
	"adapters":            "adapters are read when a session starts",
	"mcp_servers":         "the MCP config is written from the per-entry channel, which a jail launched before session inputs does not read",
	"lsp_servers":         "the LSP config is written from the per-entry channel, which a jail launched before session inputs does not read",
	"security":            "the blocked-tool list is written from the per-entry channel, which a jail launched before session inputs does not read",
	"mise_tools":          "the mise table is read from the per-entry channel, which a jail launched before session inputs does not read",
	"agents_md_extra":     "the briefing is copied on attach, so a jail that did not re-copy it waits for its next session",
	"briefing_provenance": "the briefing provenance is copied on attach, so a jail that did not re-copy it waits for its next session",

	"repo_instructions": "the repo_instructions mode rides the per-entry session channel, which a jail launched before session inputs does not read",
	"perf_logging":      "perf logging is a user-scope setting; it applies to the next session once the session channel carries it",
	"skill_imports":     "workspace skill imports are staged on attach; a jail that predates the briefing render waits for its next session",

	"workspace_packs":         "the host admits or vetoes workspace packs when a launch starts; a container jail does not read it",
	"workspace_skill_imports": "the host admits workspace skill imports when a launch starts; a container jail does not read it",
	"required_capabilities":   "the host checks required capabilities when a launch starts; a container jail does not read it",
	"forbid_host":             "the host launch veto is read when a launch starts; a container jail does not read it",
	"provisioners":            "the provisioner order is user-scope policy read at run time; only the user config can set it",
	"programs":                "the user-scope refresh flags reach a container jail through its boot environment, read at the next restart",
	"agent_updates":           "the user-scope refresh flags reach a container jail through its boot environment, read at the next restart",
	"auth_services":           "host OAuth custody feeds host brokers on their next request; a container jail does not hold it",
	"envs":                    "named execution environments are resolved when `yolo env run` or a shim launches, not in a running container",
	"prune":                   "prune is a user-scope host verb; a container jail does not read it",
	"store_maintenance":       "store maintenance is a user-scope host verb; a container jail does not read it",
	"stores":                  "the store budgets and headroom floor are user-scope host settings read by yolo stores and the host launch warning; a container jail does not read them",
	"update_check":            "the update check is a user-scope host verb; a container jail does not read it",
	"promotion_target":        "the promotion target is a user-scope host verb; a container jail does not read it",
	"local_clones":            "local clones are a user-scope host setting; a container jail does not read it",
	"workspace_sets":          "workspace sets are a user-scope host setting; a container jail does not read it",
	"image_paste":             "image paste belongs to the outer host terminal; a container jail does not read it",
	"host_apply_on_launch":    "the host apply runs on the host when a launch starts; a container jail does not read it",
	"host_floor":              "the unconfined host settings are read only by `yolo host`; a container jail does not read them",
	"host_management":         "the unconfined host settings are read only by `yolo host`; a container jail does not read them",
	"host_path":               "the unconfined host settings are read only by `yolo host`; a container jail does not read them",
	"host_shared_credentials": "the unconfined host settings are read only by `yolo host`; a container jail does not read them",
	"host_wrappers":           "the unconfined host settings are read only by `yolo host`; a container jail does not read them",
}

// AuditReason is the setup-aware reason a key reports when its outcome is not applied now or
// next session on a container jail. It is "" for a key with no reason of its own.
func AuditReason(key string) string { return restartReasons[key] }
