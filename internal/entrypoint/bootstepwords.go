package entrypoint

// bootStepDoing is what each boot step does, in the words the terminal shows. The step's own
// name (generate_bashrc) is an identifier the user sees nowhere else, so it stays in boot.log.
// A step missing here prints under its name, so an unlisted step is still reported.
var bootStepDoing = map[string]string{
	"hydrate_user_env":                   "reading your environment settings",
	"hydrate_session_env":                "reading this session's environment settings",
	"start_egress_probe":                 "starting the outbound-network check",
	"configure_timezone":                 "setting the jail's time zone",
	"scratch_permissions":                "preparing the jail's scratch directories",
	"write_jail_start":                   "recording when the jail started",
	"generate_store_packages":            "preparing the packages from the nix store",
	"configure_graphics_drivers":         "setting up the graphics drivers",
	"export_image_ld_lib":                "setting up the jail's shared libraries",
	"export_podman_required_conf":        "setting up the container settings for nested jails",
	"export_chromium_executable_env":     "setting up default Chromium executable paths",
	"export_gotmpdir":                    "setting the default Go temp directory",
	"generate_ld_cache":                  "building the jail's library cache",
	"generate_shims":                     "writing the jail's tool shims",
	"generate_agent_launchers":           "writing the agent launchers",
	"generate_package_manager_launchers": "writing the package manager launchers",
	"deliver_launch_flags":               "delivering the launch flags",
	"assert_required_bins":               "checking the programs the jail needs",
	"catalog_installed_orphans":          "listing programs left from earlier launches",
	"reconcile_installed_programs":       "matching installed programs to your packs",
	"report_durable_dir":                 "checking the durable directory",
	"generate_ca_bundle":                 "building the jail's trusted-certificate list",
	"generate_bashrc":                    "writing the shell's startup file",
	"generate_bootstrap_script":          "writing the jail's bootstrap script",
	"generate_venv_precreate_script":     "writing the Python environment setup script",
	"generate_mise_config":               "writing the mise tool configuration",
	"mise_uninstall_retired":             "removing retired mise tools",
	"generate_mcp_wrappers":              "writing the MCP server wrappers",
	"skills_skipped":                     "checking which skills were skipped",
	"configure_git":                      "setting up git",
	"prepare_session_homes":              "preparing the session home directories",
	"configure_pack_surfaces":            "writing the config files your packs declare",
	"configure_host_files":               "copying the host files your packs ask for",
	"install_home_overlay":               "installing the home directory overlay",
	"link_context_dir":                   "linking the shared context directory",
	"run_pack_boot_checks":               "running the boot checks your packs declare",
	"generate_darwin_bootstrap_script":   "writing the sandbox's bootstrap script",
	"retire_yolo_log":                    "retiring the old yolo log",
	"write_login_rc":                     "writing the login shell's startup file",
	"cgroup_delegation":                  "setting up cgroup delegation",
	"cleanup_stale_wrappers":             "removing out-of-date wrappers",
	"published_port_localnet":            "setting up published ports",
	"port_forwarding":                    "setting up port forwarding",
	"note_service_caller_auth":           "recording how the jail's services identify callers",
	"write_caller_token_files":           "writing the keys the jail's services check",
	"start_jail_daemon_supervisor":       "starting the jail's background services",
	"start_nix_root_watcher":             "starting the nix root watcher",
	"report_egress":                      "checking outbound network access",
	"probe_service_reachability":         "checking the host services",
	"reconcile_pack_surfaces":            "checking that every config file your packs declare was written",
	"pack_config_overlays":               "applying the config overlays your packs declare",
	"load_packs":                         "loading your packs",
	"darwin_home_layout":                 "laying out the sandbox's home directory",
	"session_render_lock":                "locking the session's config files",
}

// stepDoing is the plain words for a failed step: what the step's record says it was doing,
// else the table above, else "" for a step this boot has no words for.
func stepDoing(label string, about genAbout) string {
	if about.doing != "" {
		return about.doing
	}
	return bootStepDoing[label]
}
