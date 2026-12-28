package render

// configkeys.go extends the census from contribution kinds to CONFIG KEYS
// (docs/reference/declaration-parity.md, OQ-DP5's second half, ruled 2026-09-13; DP-B31).
//
// THE GAP IT CLOSES. FieldSet was the machinery built to guarantee that nothing a pack declares
// is silently absent at a target, and it was keyed on packdecl.Kind alone. A top-level config
// key is not a kind, so the census could not see `packages`, `mounts`, `network` or `resources`
// at all: `yolo host apply` was taught to name `packages` and `mise_tools` by two hand-written
// calls, and every other key a host does nothing with went unsaid. A hand-written call closes
// one instance; the next key added to the schema got no better treatment.
//
// THE SHAPE IS internal/config/inherit.go's, as the ruling asked: one entry per top-level key,
// each with a disposition AND a reason, exhaustive over the schema by test
// (TestHostConfigKeyCensusIsTotal), so a key added to the config fails the build until it is
// classified here. The reason is written for the reader who re-decides the key when its
// consumers change; like the kinds' reasons (render.refusalReasons, render.hostUnimplemented),
// NO TERMINAL VIEW PRINTS IT. The report names the key and stops.
//
// THE UNIT IS THE NOTCH, NOT ONE COMMAND. A key is KeyHonored at the host when ANY host-notch
// verb does what it declares — `yolo host apply`, `yolo host -- <cmd>`, `yolo host env`, the
// host floor, or a host-side command acting on a setting of this machine's, as `yolo check`
// warns at the `prune` threshold. A command that only READS a key to account for its effect in
// a jail does not honor it: `yolo stores` and `yolo prune` read `cache_relocations` to find the
// segments it moved, and what the key declares, a jail's cache on a host path, is still a
// jail's. That differs on purpose from the kinds' honored-but-unbuilt map, which is a
// limit of the APPLY command (`env` is there because apply never starts a process, though
// `yolo host --` delivers it): a config key the report names is one no host verb honors, so
// "does not apply at the host" is true of every key it prints. `env_sources` and `adapters`,
// which only `yolo host --` reads, are therefore honored here and never named by the apply.

// KeyDisposition is what a target does with one top-level config key.
type KeyDisposition int

const (
	// KeyUnclassified is the zero value: the census states nothing for the key at this target
	// (a jail's FieldSet, or a key the schema does not have).
	KeyUnclassified KeyDisposition = iota
	// KeyHonored: some verb at this target acts on the key. The reason names the reader.
	KeyHonored
	// KeyNotApplicable: the key has no meaning at this target, and the reason is terminal —
	// OQ-DP5's shape (a), a decline yolo decides, said in one line.
	KeyNotApplicable
	// KeyUnbuilt: the key applies at this target and nothing honors it yet — OQ-DP5's shape
	// (c), held as data. Like render.hostUnimplemented, an entry leaves this disposition the
	// day its reader is built, and none left is the end state.
	KeyUnbuilt
)

// LeftUndone reports whether a declaration of the key does nothing at the target, which is
// the question the report asks: both a key with no meaning here and one not built yet.
func (d KeyDisposition) LeftUndone() bool {
	return d == KeyNotApplicable || d == KeyUnbuilt
}

// keyCensusEntry is one key's classification at one target.
type keyCensusEntry struct {
	at KeyDisposition
	// reason explains the classification in one sentence, in terms of the reader (honored) or
	// of why there is none. Required for every entry, honored ones included, for inherit.go's
	// reason: a classification with no stated reason is indistinguishable from a guess.
	reason string
}

// ConfigKey returns what this FieldSet's target does with a top-level config key, and the
// census reason. KeyUnclassified, "" when the target states no key census (JailFields: a jail
// launch is the maximal target, and its readers are the launch pipeline itself) or the key is
// not one the schema has.
//
// Target.Fields() hands the host's FieldSet to `guest`, `preview` and an unset target too, so
// those get the host's key answers, exactly as they get its kind answers (DP-B28's caveat,
// which applies here unchanged).
func (f FieldSet) ConfigKey(key string) (KeyDisposition, string) {
	e, ok := f.keys[key]
	if !ok {
		return KeyUnclassified, ""
	}
	return e.at, e.reason
}

// hostConfigKeys classifies every LIVE top-level config key at the host notch. THIS IS THE
// CENSUS for config keys; HostFields carries it. Retired spellings are not here: validation
// refuses them before any target is reached, so a disposition for one would be data nothing
// reads.
//
// Every honored entry names its reader, and each was checked against the tree when written
// (2026-10-01); re-check one before relying on it, because a reader that moves is exactly what
// turns an entry false without touching this file.
var hostConfigKeys = map[string]keyCensusEntry{
	// ---- Honored: some host-notch verb acts on the key ---------------------------------
	"packs": {KeyHonored, "the selection `yolo host apply` renders and `yolo host --` launches from"},
	"profile": {KeyHonored, "the selection the host composes for each agent, applied edge-triggered " +
		"by `yolo host apply` and resolved by `yolo host --`"},
	"profiles":  {KeyHonored, "user-declared profiles the host resolves the selection over"},
	"providers": {KeyHonored, "the provider table `yolo host apply` derives and `yolo host --` compose"},
	"model_facts": {KeyHonored, "facts a model's routes share, composed under each route's own by " +
		"`yolo host --`"},
	"adapters": {KeyHonored, "the address an adapted provider is reached at, read by `yolo host --`'s " +
		"provider composition"},
	"env_sources": {KeyHonored, "the dotenv files and values `yolo host --` and `yolo host env` " +
		"deliver through the credential gate"},
	// Honored as a KEY, and its one undone entry shape is named PER ENTRY rather than here: an
	// inline loophole (an entry with a `command` and no manifest) is a host daemon whose only
	// client is a jail, and `yolo host apply` names each enabled one on its notch line
	// (cli.inertInlineLoopholes, run.HostInlineLoopholes), as it names a source-bearing
	// host_files entry by destination.
	"loopholes": {KeyHonored, "`yolo host --` connects an enabled loophole for the agent whose " +
		"selection asks for one, and a loophole's settings feed the region fill; " +
		"the jail daemons themselves have no client off-container, and an inline loophole is named " +
		"by entry as not applying"},
	"auth_services": {KeyHonored, "user-scope OAuth service registrations and host-only custody " +
		"(internal/config/authservices.go, internal/mcpauth/servicecustody.go) validated on the host " +
		"with default-off per-workspace grants"},
	"artifact_catalogs": {KeyHonored, "declared artifact catalogs validated by internal/config/artifacts.go and read by `yolo artifacts` on the host"},
	"artifacts":         {KeyHonored, "declared shared data artifacts validated by internal/config/artifacts.go and materialized by `yolo artifacts` on the host"},
	"storage":           {KeyHonored, "user-scope artifact tier roots validated by config.ValidateArtifactTierRoot (internal/config/storage.go) and loaded by config.LoadSharedArtifactTiers (internal/config/storage.go), whose host consumer is loadArtifactsCLIOptions (internal/cli/artifacts.go) behind `yolo artifacts`; inert in a jail"},
	"mcp_servers": {KeyHonored, "composed into every agent's MCP files by `yolo host apply` " +
		"(composeHostInputs), over the selected packs' `mcp` entries, less an entry naming a path " +
		"only a jail has, which it names"},
	"lsp_servers": {KeyHonored, "composed into every agent's LSP files by `yolo host apply` " +
		"(composeHostInputs), Claude's as the yolo-lsp plugin in every skills destination " +
		"(applyHostLSPPlugin), less an entry naming a path only a jail has, which it names"},
	"host_files": {KeyHonored, "a source-less entry is written into your real home by `yolo host " +
		"apply`; one with a source mirrors a host file into a jail and is named by destination"},
	"host_management": {KeyHonored, "the ownership contract `yolo host apply` renders your real " +
		"home under"},
	"host_apply_on_launch": {KeyHonored, "gates the apply a wrapped `yolo host -- <agent>` runs " +
		"before it execs"},
	"forbid_host":             {KeyHonored, "user-scope switch forbidding `yolo host` on this machine"},
	"host_shared_credentials": {KeyHonored, "gates managed host credential views at `yolo host`"},
	"http_proxy":              {KeyNotApplicable, "pack-free HTTP auth proxies front jail loopback adapters to host services; `yolo host` runs directly on the host"},
	"aws_ec2_fences":          {KeyNotApplicable, "host-enforced aws-broker EC2/SSM tag fences govern brokered jail calls; `yolo host` runs directly on the host"},
	"workspace_sets":          {KeyNotApplicable, "joins session history of jail workspaces in a store under yolo's data directory; `yolo host` has no unified home to join"},
	"workspace_packs":         {KeyHonored, "user-scope veto over workspace-selected packs"},
	"host_wrappers":           {KeyHonored, "the launch wrappers `yolo host apply` writes for the host's PATH"},
	"host_floor":              {KeyHonored, "which selected packs' programs `yolo host` installs"},
	"host_path":               {KeyHonored, "folders `yolo host`'s tool lookup searches after its own PATH"},
	"provisioners": {KeyHonored, "the order `yolo check-deps`, `yolo host apply` and `yolo host` " +
		"resolve a program's install remedy in"},
	"agent_updates": {KeyHonored, "`yolo host`'s update policy, as it is a jail launcher's"},
	"agents_md_extra": {KeyHonored, "prose `yolo host apply` appends to the briefing it writes " +
		"(applyhostbriefings.go)"},
	"repo_instructions": {KeyHonored, "`yolo host -- <agent>` hands each agent its own flag for the " +
		"user-scope mode; `yolo host apply` writes the user-scope `replace` text into the briefing it " +
		"writes and no per-workspace setting into the shared real home"},
	"briefing_provenance": {KeyHonored, "shapes the text of the briefing `yolo host apply` writes"},
	"include_if_found":    {KeyHonored, "resolved by the loader into the user scope every host verb reads"},
	"update_check":        {KeyHonored, "gates this machine's own update check"},
	"store_maintenance":   {KeyHonored, "gates this machine's automatic store maintenance scheduler"},
	"stores":              {KeyHonored, "advisory store budgets and headroom floor read by this machine's yolo stores and launch headroom warning"},
	"promotion_target": {KeyHonored, "where `yolo surface promote`, a host-side command, writes " +
		"captured settings"},
	"shipped_skill_prefix": {KeyHonored, "`yolo host apply` delivers every skill yolo ships, " +
		"built-in and shipped-pack alike, as `<prefix>-<skill>`"},
	"prune": {KeyHonored, "the free-disk threshold `yolo check`'s disk section warns at, on this " +
		"machine"},
	"setup": {KeyNotApplicable, "chooses the setup a jail launch runs; a host setup is never chosen " +
		"by config, so `yolo host` runs host-self or the one its --setup names"},
	"setups": {KeyNotApplicable, "defines setups a jail launch may choose; `yolo host` runs a " +
		"built-in host setup, so a table of yours has no meaning for `yolo host`"},
	"envs": {KeyHonored, "named execution environments decoded by config.UserEnvs and launched by " +
		"`yolo env run` / generated shims, including on a host setup"},
	"share_host_fonts": {KeyNotApplicable, "shares the user's font folder into a jail that does " +
		"not run as them; under `yolo host` the agent already is the user and reads its own fonts"},
	"mcp_sign_in_store": {KeyHonored, "controls whether `yolo host` leaves agents on their own " +
		"credential store (`agent`, default) or switches them to the file store (`file`) so the broker can share sign-ins"},
	"image_paste": {KeyNotApplicable, "controls the terminal proxy's Ctrl+V image paste arm in a " +
		"jail; under `yolo host` the agent reads the clipboard natively"},
	"macos_user_shared_tmp": {KeyNotApplicable, "opens the shared /tmp to a macos-user launch's " +
		"profile, in either mode; `yolo host` runs no profile, so the key has no meaning for `yolo host`"},
	"skill_imports": {KeyNotApplicable, "declares workspace-only skills staged into a jail; `yolo host` has " +
		"no workspace skills layer and does not project imported skills"},
	"workspace_skill_imports": {KeyNotApplicable, "disables workspace imports at the jail boundary; `yolo host` " +
		"does not stage workspace skills"},
	"perf_logging": {KeyHonored, "`yolo host --` and `yolo host apply` record their spans when it " +
		"is on, silently, into the machine-wide host perf log, as a jail launch records into its workspace's file"},
	"required_capabilities": {KeyHonored, "`yolo host --` checks the required capabilities of the user scope " +
		"it composes from, after the pack refresh and before its apply gate " +
		"(refuseHostUnmetCapabilities), refusing as a jail launch does"},
	"resource_groups": {KeyHonored, "`yolo host --` and jail launch gates read the owner mapping and place " +
		"the launcher in the assigned group's agent child, refusing what they cannot observe"},
	"security": {KeyHonored, "the user scope's `blocked_tools` are rendered by `yolo host --` into " +
		"shims first on the PATH of the program it starts, beside the selected packs' " +
		"a workspace's are never read at the host"},

	// ---- Not applicable: the key means nothing off-container -------------------------
	// A GRANT, not a mechanism (docs/reference/what-yolo-is.md, the confinement dial: "the grants stay
	// where they are … below `jail` there is no wall, so they are inert"). The reason used to be "a mount needs a
	// mount namespace", false of macos-user, which links a context mount into its sandbox with
	// none.
	"mounts": {KeyNotApplicable, "a mount grants a jail a host folder through the jail's wall; at " +
		"the host there is no wall, and the folder is already where you are"},
	"workspace_readonly": {KeyNotApplicable, "locks workspace paths read-only inside a jail; at the " +
		"host the workspace is your own directory"},
	"per_side_paths": {KeyNotApplicable, "shadow-mounts a jail's own copy over workspace paths, so " +
		"host and jail keep separate ones; at the host there is only the one side"},
	"writable_home_dirs": {KeyNotApplicable, "names jail-writable home subtrees; off-container the " +
		"home simply is writable"},
	"ephemeral_storage": {KeyNotApplicable, "the backing for a container's /tmp, /var/tmp and " +
		"/var/lib/containers; the host's are your own"},
	"ephemeral_storage_size": {KeyNotApplicable, "the size cap for a container's tmpfs scratch " +
		"mounts; the host's /tmp is your own"},
	"local_clones": {KeyHonored, "the pack check `yolo host` runs resolves a patch branch URL against " +
		"a registered clone (config.LocalClones), as a jail launch's does"},
	"cache_relocations": {KeyNotApplicable, "moves a jail's cache segments onto host paths; " +
		"off-container the caches are already yours (host-side, `yolo stores` and `yolo prune` " +
		"read it only to account for the relocated segments)"},
	"mise_store": {KeyNotApplicable, "selects the host directory mounted at /mise on Linux " +
		"rootless Podman; `yolo host` uses the host environment and refuses an explicit " +
		"mise_store"},
	"scratch_dir": {KeyNotApplicable, "mounts a dedicated host scratch directory at /scratch and " +
		"exports YOLO_SCRATCH_DIR inside a container; at the host your filesystems are already yours"},
	"network": {KeyNotApplicable, "a container's network mode, published ports and forwarded host " +
		"ports; a host process is already on your network"},
	"resources": {KeyNotApplicable, "the memory, CPU, CPU priority and disk I/O limits a jail is run under; " +
		"yolo bounds no process it does not contain"},
	"devices": {KeyNotApplicable, "passes host devices into a container; at the host they are " +
		"already yours"},
	"gpu": {KeyNotApplicable, "passes the host GPU into a container; at the host it is already yours"},
	"kvm": {KeyNotApplicable, "passes /dev/kvm into a container; at the host it is already yours"},
	"mise_tools": {KeyNotApplicable, "a jail composes mise's config from it, and nothing at the " +
		"host manages your own mise"},
	"on_request": {KeyNotApplicable, "names the command a jail's host broker runs per request it files; " +
		"the broker is not offered at the host, so no request is " +
		"ever filed there"},
	// `brokered` is read only by a jail launch and by `yolo check`'s report of its gate; no
	// host-notch verb starts a broker. Its workspace half, `brokered.<source>.repos` and
	// `.grants`, is approved at the launch's config-change gate and handed to the broker's scope
	// file (run's writeScopeFiles). Its user half, `brokered.<source>.sets` and `.grant_kinds`,
	// names the permission sets a broker runs under and the grant kinds a workspace may name
	// (docs/design/boundary-broker.md BB-D23, docs/reference/git-broker.md ID-10); the user
	// scope refuses every other key, so `yolo host apply` has nothing here to render.
	"brokered": {KeyNotApplicable, "configures a jail's brokers: a workspace's own config lists the " +
		"repositories and grants its broker admits, and the user config the permission sets the " +
		"broker runs under and the grant kinds a workspace may name; no broker is offered at the " +
		"host, where an agent runs your own gh and git"},
	"programs": {KeyNotApplicable, "`programs.autoprune` lets a jail's boot delete the orphaned " +
		"agent binaries in its home; `yolo host` removes a deselected program on an owned " +
		"host's `yolo host apply --assert` whatever this key says, and under \"none\" " +
		"`yolo check` names the removal by hand. `programs.overrides` (a dev checkout for one " +
		"program) is user scope and no `yolo host apply` file renders it yet"},
	// Not unbuilt: host-agent-environment.md's HP-DIR3 (2026-09-29) rules that at the host yolo
	// manages the agent's environment and never the workspace's runtime, which is what
	// `packages:` declares, so provisioner-sets.md's OQ-PS1 gives darwinpkg.MaterializeAt no host
	// caller and OQ-NX8 calls the key permanently inert here.
	"packages": {KeyNotApplicable, "the workspace's runtime, which a jail gets from its image or the " +
		"boot-written store farm; at the host yolo never provisions it, and the tools " +
		"there are the ones on your own PATH"},

	// Exclusions filter user host bytes only when they are imported into a jail; no host-notch
	// verb applies them to host configuration.
	"host_import_exclusions": {KeyNotApplicable, "filters user host config bytes imported into a jail; `yolo host apply` does not read it"},

	// ---- Unbuilt: the key applies at the host and nothing honors it yet ---------------
	// None, since 2026-10-04: `required_capabilities`, the last, gained its host reader.
	// KeyUnbuilt stays the disposition for the next key that applies here before its reader
	// exists.
}

// hostYoloAccountConfigKeys classifies every LIVE top-level config key for the `host-yolo-account`
// setup: a macos-user launch in account mode with `Unconfined: true` (SUP-D5), which runs the
// account plan with no Seatbelt profile (CMS-D2, docs/reference/confinement-mode-strategies.md#CMS-D2).
// It is the same launch pipeline as the confined macos-user setup minus the profile, so a key
// is KeyHonored when its reader is not the profile, and KeyNotApplicable when the profile (or a
// container, or Linux) was the only thing that gave it meaning. Retired spellings are absent for
// hostConfigKeys's reason. Each reason was checked against internal/setupcensus and
// internal/macosuser when written (2026-12-05); re-check one before relying on it.
var hostYoloAccountConfigKeys = map[string]keyCensusEntry{
	"adapters":                {KeyHonored, "composedProviders reads config.LoadAdapterAddresses from the user file above the dispatch"},
	"agent_updates":           {KeyHonored, "BuildRunPlan sets AgentUpdatesEnv for the darwin bootstrap's launchers, unbranched on Unconfined"},
	"agents_md_extra":         {KeyHonored, "the bootstrap's install_home_overlay copies the briefing into the account home"},
	"briefing_provenance":     {KeyHonored, "prepare.go reads config.BriefingProvenance when it composes the briefing, above the backend's delivery"},
	"brokered":                {KeyHonored, "startLoopholesDisclosed starts the brokers for the account launch through startLoopholesMatching (loopholesruntime.go)"},
	"cache_relocations":       {KeyHonored, "the bootstrap lays each relocation as a link at ~/.cache/<subdir>; Unconfined skips only the profile-clause checks (ctxlinks.go)"},
	"devices":                 {KeyNotApplicable, "allows device control in the Seatbelt profile; Unconfined builds none, and the account already reaches /dev as its own user"},
	"env_sources":             {KeyHonored, "the session env file the account launch writes (writeMacosUserAgentEnvFiles) carries the delivered values"},
	"envs":                    {KeyHonored, "named execution environments decoded by config.UserEnvs and launched by `yolo env run` / generated shims"},
	"ephemeral_storage":       {KeyNotApplicable, "backs a container's scratch dirs; the account writes the Mac's own /tmp and /var/folders (bootsteps.go)"},
	"ephemeral_storage_size":  {KeyNotApplicable, "sizes a container's tmpfs scratch dirs; the account writes the Mac's own /tmp and /var/folders (bootsteps.go)"},
	"forbid_host":             {KeyHonored, "read host-side by `yolo host` (hostforbid.go), which gates the account setup too"},
	"gpu":                     {KeyNotApplicable, "a profile allowance (noteMacosUserPlatformGaps); Unconfined builds no profile and the account's own GPU access is unrestricted"},
	"host_apply_on_launch":    {KeyHonored, "read host-side by a wrapped `yolo host -- <agent>` (hostapplygate.go); no account launch reads it"},
	"host_files":              {KeyHonored, "StageCtxCommands copies a file source into a host-owned tree the account launch links in (macosctxtree.go)"},
	"host_floor":              {KeyHonored, "read host-side by the host floor (config.HostFloorWire)"},
	"host_import_exclusions":  {KeyHonored, "LoadHostImportExclusions reads user scope and carries its policy through the account launch's host-config import"},
	"host_management":         {KeyHonored, "read host-side by `yolo host apply` (render's hostOwnership), which is not Seatbelt-dependent"},
	"host_path":               {KeyHonored, "read host-side by `yolo host`'s tool lookup (internal/hostpath)"},
	"host_shared_credentials": {KeyHonored, "read host-side by a wrapped `yolo host -- <agent>` (hostcredview.go); the account launch is not the reader"},
	"host_wrappers":           {KeyHonored, "read host-side by `yolo host apply`, which writes the wrappers"},
	"image_paste":             {KeyHonored, "MacosUserArm.RunSession runs under the darwin terminal proxy that wires the Ctrl+V paste arm, for the account launch too"},
	"include_if_found":        {KeyHonored, "resolved by the config loader into the user scope every launch reads"},
	"kvm":                     {KeyNotApplicable, "a profile allowance (noteMacosUserPlatformGaps); macOS has no /dev/kvm and Unconfined builds no profile"},
	"local_clones":            {KeyHonored, "the pack check resolves a patch branch URL against a registered clone (config.LocalClones), above the dispatch"},
	"loopholes":               {KeyHonored, "startLoopholesDisclosed starts each admitted host daemon for the account launch, as for any macos-user launch"},
	"lsp_servers":             {KeyHonored, "BuildRunPlan hands the section to the darwin bootstrap, which renders it into each agent's LSP files"},
	"macos_user_shared_tmp":   {KeyHonored, "macosUserRun (cli/commands.go) reads config.MacosUserSharedTmp for the account launch, in either mode"},
	"auth_services":           {KeyHonored, "user-scope OAuth service registrations validated on the host with host-only custody (internal/config/authservices.go, internal/mcpauth/servicecustody.go)"},
	"http_proxy":              {KeyHonored, "pack-free HTTP auth proxies run on the host and serve the sandboxed guest over loopback-TLS"},
	"aws_ec2_fences":          {KeyHonored, "user-scope aws-broker EC2/SSM tag fences are enforced on the host for brokered guest calls over loopback-TLS"},
	"artifact_catalogs":       {KeyHonored, "declared artifact catalogs validated by internal/config/artifacts.go and read by `yolo artifacts` on the host"},
	"artifacts":               {KeyHonored, "declared shared data artifacts validated by internal/config/artifacts.go and materialized by `yolo artifacts` on the host"},
	"storage":                 {KeyHonored, "user-scope artifact tier roots validated by config.ValidateArtifactTierRoot (internal/config/storage.go) and loaded by config.LoadSharedArtifactTiers (internal/config/storage.go), whose host consumer is loadArtifactsCLIOptions (internal/cli/artifacts.go) behind `yolo artifacts`; inert in a jail"},
	"mcp_servers":             {KeyHonored, "BuildRunPlan hands the section to the darwin bootstrap, which renders it into each agent's MCP files"},
	"mise_store":              {KeyNotApplicable, "misestorecutover.go refuses an explicit mise_store on seatbelt-yolo-account (STR-D4), so no value is ever read"},
	"scratch_dir":             {KeyNotApplicable, "container-only mount; macos-user warns when scratch_dir is set and mounts nothing"},
	"mise_tools":              {KeyHonored, "the floor puts mise on the account PATH and the provisioning stage runs `mise install` (macosuser provisioning)"},
	"model_facts":             {KeyHonored, "composedProviders composes the facts under each route's own, above the dispatch"},
	"mounts":                  {KeyHonored, "planMacosUserCtxMounts and macosCtxLinks link each entry into $YOLO_CONTEXT_DIR; Unconfined skips only the Seatbelt read/write rule checks (ctxlinks.go)"},
	"network":                 {KeyNotApplicable, "NetworkRefusal refuses a bridge for macos-user; the account shares the launcher's network stack, so no mode or port set applies to it"},
	"on_request":              {KeyHonored, "the host daemon started by startLoopholesMatching runs it as the invoking user, for the account launch too"},
	"packages":                {KeyHonored, "darwinpkg.Materialize builds a native darwin profile over the floor before the account session starts (macosuser.RunMacosUser)"},
	"packs":                   {KeyHonored, "the staged tree the darwin bootstrap renders for the account launch (YOLO_PACK_ROOT), selected above the dispatch"},
	"per_side_paths":          {KeyNotApplicable, "shadows jail-side copies over workspace paths and is enforced by the profile's rules; Unconfined has no profile, so there is nothing to keep separate"},
	"perf_logging":            {KeyHonored, "fillDefaults reads config.PerfLoggingEnabled once and Run's initPerf starts the collector before the dispatch"},
	"profile":                 {KeyHonored, "launchChannel composes the selection above the dispatch, before the account plan is built"},
	"profiles":                {KeyHonored, "launchChannel resolves the selection over user-declared profiles above the dispatch"},
	"programs":                {KeyHonored, "the darwin bootstrap runs the catalog_installed_orphans step (bootsteps.go) for the account launch"},
	"promotion_target":        {KeyHonored, "read host-side by `yolo surface promote`, which is not Seatbelt-dependent"},
	"providers":               {KeyHonored, "composedProviders composes the table the channel carries, above the dispatch"},
	"provisioners":            {KeyHonored, "read host-side by `yolo check-deps`, `yolo host apply` and the host floor (config.ProvisionerOrder)"},
	"prune":                   {KeyHonored, "the free-disk threshold `yolo check`'s disk section warns at, on this machine"},
	"repo_instructions":       {KeyHonored, "the launch hands the resolved mode to every loaded pack (packload.ApplyInstructions), above the dispatch"},
	"required_capabilities":   {KeyHonored, "refuseUnmetCapabilities runs inside loadAndValidateConfig, above the dispatch"},
	"resource_groups":         {KeyNotApplicable, "placement is Linux-only (OQ-RG1) and the same gate refuses a selected mapping on macOS"},
	"resources":               {KeyHonored, "printResourceDispositions (macosuser orchestrator.go) states how each limit is honored for the account session, profile-independent"},
	"security":                {KeyHonored, "BuildRunPlan hands the user scope's blocked_tools to the darwin bootstrap, which renders the shims, unbranched on Unconfined"},
	"setup":                   {KeyHonored, "validateSetups checks it at every launch and config.SelectSetup reads it from user config, which is how host-yolo-account is chosen"},
	"setups":                  {KeyHonored, "validateSetups decodes each table at every launch; config.UserSetups reads it from user config alone"},
	"share_host_fonts":        {KeyHonored, "the separate-account mode reads a yolo-owned copy of ~/Library/Fonts that its fonts.conf names; account mode is that mode"},
	"mcp_sign_in_store":       {KeyHonored, "controls whether packs declaring a file store setting render it on macos-user (`agent` default or `file`)"},
	"shipped_skill_prefix":    {KeyHonored, "read from user scope by the host when it stages skills (config.ShippedSkillPrefix)"},
	"skill_imports":           {KeyHonored, "Run's macos-user branch calls Options.resolveFreshSkillImports, which the account launch shares"},
	"update_check":            {KeyHonored, "gates this machine's own update check (config.UpdateCheckEnabled)"},
	"store_maintenance":       {KeyHonored, "gates this machine's automatic store maintenance scheduler (config.StoreMaintenanceEnabled)"},
	"stores":                  {KeyHonored, "advisory store budgets and headroom floor read on this machine by yolo stores and the launch headroom warning (config.LoadStoresConfig)"},
	"workspace_packs":         {KeyHonored, "user-scope veto read by the host when it evaluates workspace-selected packs (config.WorkspacePacksWire), above the dispatch"},
	"workspace_readonly":      {KeyNotApplicable, "enforced as Seatbelt write-deny rules (seatbelt.go); Unconfined builds no profile, so the key is inert and the account writes the workspace"},
	"workspace_sets":          {KeyHonored, "the user-scope set store (internal/config/workspacesets.go) is read above the dispatch, so the account launch joins sets as a macos-user launch does"},
	"workspace_skill_imports": {KeyHonored, "Options.resolveFreshSkillImports checks config.WorkspaceSkillImportsEnabled before resolving imports for the account launch"},
	"writable_home_dirs":      {KeyHonored, "the account home is the account's own and writable (macosuser.SandboxHome), with or without a profile"},
}
