package config

// WorkspaceUserScopeOnlyKey reports keys whose complete top-level value is rejected in
// workspace scope by validation. Mixed keys (for example providers and mounts) deliberately
// return false; their field/value-specific scope rules are not represented as whole-key facts.
// Keep this predicate as the adapter seam shared by validation and applied guidance.
func WorkspaceUserScopeOnlyKey(key string) bool {
	switch key {
	case "adapters", "agent_updates", "auth_services", "aws_ec2_fences", "cache_relocations", "envs", "forbid_host", "host_apply_on_launch", "host_floor", "host_import_exclusions", "host_management", "host_path", "host_shared_credentials", "host_wrappers", "http_proxy", "image_paste", "local_clones", "macos_user_shared_tmp", "mcp_sign_in_store", "mise_store", "on_request", "perf_logging", "profile", "profiles", "programs", "promotion_target", "resource_groups", "scratch_dir", "setup", "setups", "share_host_fonts", "shipped_skill_prefix", "store_maintenance", "storage", "stores", "update_check", "provisioners", "workspace_packs", "workspace_sets", "workspace_skill_imports":
		return true
	default:
		return false
	}
}
