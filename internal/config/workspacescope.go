package config

// WorkspaceUserScopeOnlyKey reports keys whose complete top-level value is rejected in
// workspace scope by validation. Mixed keys (for example providers and mounts) deliberately
// return false; their field/value-specific scope rules are not represented as whole-key facts.
// Keep this predicate as the adapter seam shared by validation and applied guidance.
func WorkspaceUserScopeOnlyKey(key string) bool {
	switch key {
<<<<<<< HEAD
	case "adapters", "agent_updates", "auth_services", "cache_relocations", "forbid_host", "host_apply_on_launch", "host_floor", "host_import_exclusions", "host_management", "host_path", "host_shared_credentials", "host_wrappers", "image_paste", "local_clones", "macos_user_shared_tmp", "mise_store", "on_request", "perf_logging", "profile", "profiles", "programs", "promotion_target", "resource_groups", "scratch_dir", "setup", "setups", "share_host_fonts", "shipped_skill_prefix", "store_maintenance", "update_check", "workspace_packs", "workspace_sets", "workspace_skill_imports":
=======
	case "adapters", "agent_updates", "auth_services", "cache_relocations", "envs", "forbid_host", "host_apply_on_launch", "host_floor", "host_import_exclusions", "host_management", "host_path", "host_shared_credentials", "host_wrappers", "image_paste", "local_clones", "macos_user_shared_tmp", "mise_store", "on_request", "perf_logging", "profile", "profiles", "programs", "promotion_target", "resource_groups", "setup", "setups", "share_host_fonts", "shipped_skill_prefix", "store_maintenance", "update_check", "workspace_packs", "workspace_sets", "workspace_skill_imports":
>>>>>>> 56535a83e (feat(envs): add named execution environments ([envs.<name>]) and generated shims)
		return true
	default:
		return false
	}
}
