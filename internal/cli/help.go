package cli

import "strings"

// commandHelp is the ordered, user-facing command list for `yolo --help`. Order
// and blurbs are curated (a map has no stable order); every entry MUST be a key
// in the dispatch registry, and TestUsageListedCommandsAreRegistered enforces
// that so a rename can't leave a stale help line. The hidden `internal`
// namespace is deliberately absent.
//
// THE LIST IS EXHAUSTIVE OVER THE REGISTRY, minus hiddenFromCommandHelp — that
// is the standard's item 4 ("top-level help lists every registered command",
// docs/reference/self-documenting-cli.md) and it is now enforced in BOTH
// directions: TestEveryRegisteredCommandIsListedInHelp walks the registry and
// requires each key to be RENDERED here or explicitly hidden with a reason.
// Until 2026-09-09 only help→registry was checked, and four registered commands
// had drifted out of sight underneath it: `yolo-account remove`, `yolo-account unshare`,
// `doctor` and — the one that mattered — `host`, the whole host-execution
// surface, unreachable from `yolo --help` since it shipped.
var commandHelp = []struct{ name, blurb string }{
	{"run", "Run a command (or an interactive shell) inside the jail"},
	// Directly under `run`, because the two are the same act at different notches
	// of the confinement dial and the contrast is what makes this one findable: a
	// reader looking for "how do I run my agent" reads both lines at once and
	// learns that the host notch exists. It was absent from this list for the
	// nine days between shipping and 2026-09-09, so the entire surface —
	// `yolo host -- <cmd>`, `yolo host apply`, `yolo host env` — could only be
	// found by reading dispatch.go.
	{"host", "Run agents directly on this machine, outside a jail: 'host -- <cmd>', 'host apply'"},
	{"stop", "Stop this workspace's running jail (idempotent; the next launch is fresh)"},
	// Beside the launch verbs: a setup is the answer to "where does this agent run?"
	// (docs/reference/named-setups.md), and these are the verbs that list and define them.
	{"setup", "Where agents run: 'setup list', 'show <name>', 'new <name> --from <setup>'"},
	{"env", "Named execution environments (virtualenvs): 'env list', 'show', 'shim', 'run'"},
	{"check", "Validate runtime, nix, config, image, and running jails (alias: doctor)"},
	{"update", "Check for a newer yolo-jail and safely update self-contained installs"},
	{"ps", "List running yolo-* jails and their workspaces"},
	{"trace", "List collected startup traces machine-wide; 'show [id]' summarizes an offline trace"},
	{"prune", "Reclaim disk: stale containers, images, caches (dry-run unless --apply)"},
	// Sits beside prune because the two answer different questions about the same
	// disk: prune prices what it WOULD delete, stores prices what EXISTS — including
	// the stores nothing reclaims, which prune cannot show by construction.
	{"stores", "Inventory every store: size, growth, what reclaims it (and what nothing does)"},
	{"artifacts", "Shared data artifacts and catalogs: 'tiers', 'list', 'status', 'ensure <ref>'"},
	// Beside the disk verbs: a managed nix root holds host disk, and this is where it is seen
	// and given back.
	{"nix-roots", "Nix roots a jail's links hold on the host: 'list', 'keep <link>', 'release', 'prune'"},
	// The host-daemon verb, with `broker` DIRECTLY BELOW IT and saying it is an
	// alias — the same reason `host` sits directly under `run`: a reader looking
	// for "how do I restart the broker" reads both lines at once and learns that
	// the broker is one of several host-wide daemons. This line said "Manage the
	// Claude OAuth broker" and was the whole surface until 2026-09-20, while two
	// other host daemons had no management verb at all (OQ-HD2). Since HD-R1 each jail runs
	// its own, so the verb reports and stops what the jails are running.
	{"host-daemon", "See and stop the host daemons jails run: 'host-daemon status', 'stop|restart|logs <name>'"},
	{"broker", "Alias for 'host-daemon <verb> claude-oauth-broker' (the Claude OAuth broker)"},
	// Directly under the two daemon lines, because the daemon it talks to is one of
	// them (`openai-auth-broker`) and the pair divides cleanly: host-daemon reports on
	// the PROCESS, this reports on the CREDENTIAL that process guards. It was
	// `yolo internal openai-auth` until 2026-09-20 — a hidden address for an operation
	// that deletes one credential out of every workspace and every jail at once.
	{"openai-auth", "OpenAI subscription: 'token' for granted host daemons; 'status', 'import --from', 'logout'"},
	// Its Claude twin, directly below for the same reason (OQ-CL2): a jail's /logout signs out
	// only that workspace now, so signing the MACHINE out is this verb's.
	{"claude-auth", "Claude subscription: 'token' and 'usage' for host daemons; 'status', 'inspect', 'refresh', 'logout'"},
	// The GitHub Copilot twin (CWB-D3): manages the host broker's credentials.json.
	{"copilot-auth", "Copilot subscription: 'token' for granted host daemons; 'login', 'import', 'status', 'logout'"},
	{"auth", "Manage host-only OAuth sign-ins for user-scope [auth_services.<name>]: 'login', 'status', 'logout'"},
	{"usage", "Print live subscription quota JSON: 'usage claude', 'usage codex', 'usage agy'"},
	{"loopholes", "List the host features wired into jails, and check that each one works"},
	// Beside the login verbs: it hands an agent the one MCP sign-in every jail shares.
	{"mcp-auth", "Print an MCP server's Authorization header from the one shared sign-in: 'header <server>'"},
	// The github-broker's two ends, together: what a jail runs, and what the host kept.
	{"gh", "In a jail: run gh through the github-broker, with the host's login (host-approved exact writes)"},
	{"access", "In a jail: read GitHub broker standing, predict a call, or file an approval first"},
	{"git-remote", "In a jail: git's remote helper for the git-broker"},
	{"audit", "List every brokered call (e.g. the jail's gh commands) and what became of it"},
	{"approve", "On the host: answer an agent's requests, and see or revoke what you allowed"},
	{"github", "On the host: list the GitHub working set and how each item entered, or take one out"},
	{"herdr", "Host-only herdr approval alerts and readiness check: 'herdr on-request', 'herdr check [--ring]'"},
	{"host-run", "Run one command on the host for this workspace's agent, and deliver its output to the jail ('check', 'wait', 'show')"},
	{"wait", "In a jail: wait for the host's answer to an approval request (r-<id>) or a host-run label, and exit with it"},
	// Beside host-run: the other host command whose result lands in the workspace for the agent.
	{"paste", "On the host: save the clipboard's image into the workspace and put its in-jail path on the clipboard"},
	{"history", "What happened to this workspace's broker requests: answered how, when they ran, what to do next"},
	{"init", "Scaffold yolo-jail.toml in the current workspace"},
	{"init-user-config", "Write user-level defaults at ~/.config/yolo-jail/config.toml"},
	{"config", "Edit and inspect yolo's own configuration: 'config apply', 'config drift', 'config dump'"},
	{"docs", "Browse all commands by task, inspect topics, or emit the CLI reference / JSON schema"},
	{"allow", "Allow a broker capability in your user config, then offer this workspace's approval"},
	{"request", "Request a broker capability in this project's config, then check it"},
	{"active-provider", "Choose which provider an agent uses, in your user config"},
	{"surface", "See and manage the agent config files yolo writes: 'surface ls', 'render', 'diff', 'reset'"},
	{"describe", "Print the resolved environment description (--json, --hash)"},
	{"resolve-home-path", "Translate home-relative paths into their host paths for one or more workspaces"},
	// At the jail notch the verb IS the launch `yolo -- true` performs (JR-D1, apply.go), which
	// installs every program a selected pack declares before it exits (OQ-JR1).
	{"apply", "Make the environment match its config, installing what it declares but starting no agent (--setup <name>)"},
	{"check-deps", "Probe the host for binaries the packs need; write an install manifest"},
	// Leads with what a pack delivers rather than the authoring verbs: with the `agents`
	// config key gone, `pack` is the only channel content reaches a jail through, so this
	// line is what a new user scanning `yolo --help` needs to land on. It says "agent
	// config", not "add an agent" — a pack cannot install an agent yet (see packUsage),
	// and a blurb promising otherwise sends people down a path that does not exist.
	{"pack", "Select packs for agent config and skills: 'pack add <name>', 'remove <name>', 'ls'; 'pack --help' for the rest"},
	{"catalog", "Published asset catalogs: 'catalog publish|rollback|list|pin|unpin|unrequest'"},
	{"skills", "Import third-party Git skills through this workspace's approved Git broker"},
	{"capture", "Record a vendor installer's output once per machine, for reuse by every jail"},
	// In-jail only, and the blurb says so: the programs it reports on live in a
	// jail's per-workspace home, and on the host every one of them would read as
	// undeclared. Listed anyway — an act a user cannot find in `yolo --help` is a
	// dead end with extra steps, the same argument yolo-account share carries.
	{"programs", "In a jail: what is installed, what nothing declares, and remove the orphans"},
	{"config-ref", "Print the full configuration reference"},
	// Beside config-ref: the reference says what a pack may declare, and this says which of
	// it THIS build reads, which a version string cannot (patched-forks.md PF-D71).
	{"features", "List what this yolo can read in a pack (patch-series, kind:<kind>, ...)"},
	// One line for the four verbs, which its usage lists as TWO INVERSE PAIRS: create/remove
	// own the yolo ACCOUNT, share/unshare a WORKSPACE's ACLs. `share` is the REMEDY a launch
	// names for a workspace created before the account (macOS applies an inherited ACL at
	// creation time only), so the verb must be findable from `yolo --help`.
	{"yolo-account", "The yolo account agents run as on a Mac: 'create', 'remove', 'share [path]', 'unshare <path>'"},
	{"import", "Import a SandVault or Agent Safehouse setup into a per-workspace .imported.toml"},
	{"try", "Try a detected SandVault or Agent Safehouse setup without writing configuration"},
}

// commandSections groups commandHelp for `yolo --help`, in render order. Every
// commandHelp name is in exactly one section (TestEveryListedCommandHasOneSection),
// so a new command cannot be listed without choosing where a reader finds it.
var commandSections = []struct {
	title string
	names []string
}{
	{"Launch", []string{"run", "host", "env", "try", "stop", "ps"}},
	{"Setup & Check", []string{"setup", "check", "update", "trace", "prune", "stores", "artifacts", "nix-roots",
		"init", "init-user-config", "apply", "check-deps", "programs", "capture", "yolo-account", "host-daemon"}},
	{"Config & Packs", []string{"config", "config-ref", "docs", "features", "describe", "resolve-home-path", "surface", "pack",
		"catalog", "skills", "active-provider", "import"}},
	{"Approvals & Brokers", []string{"allow", "request", "approve", "wait", "host-run", "paste", "history",
		"audit", "loopholes", "broker", "openai-auth", "claude-auth", "copilot-auth", "auth", "usage", "mcp-auth", "gh", "access",
		"git-remote", "github", "herdr"}},
}

// hiddenFromCommandHelp names the registry keys deliberately absent from
// commandHelp, each mapped to the reason it is absent. It is the ONLY sanctioned
// exception to item 4, and it lives here rather than in the test on purpose:
// "why is this command not in `yolo --help`?" is a question about the CLI
// surface, so the answer belongs beside the surface, where the next person to
// add a command reads it. A test-local list would let the code look complete
// while the exception hid in a file nobody opens.
//
// It is not a mute button. TestEveryRegisteredCommandIsListedInHelp requires
// every entry here to (a) still be a registry key, (b) carry a non-empty reason,
// and (c) have its NAME appear somewhere in the rendered `yolo --help` text
// anyway — so hiding a command from the LIST can never cost it discoverability,
// and silencing a genuine omission by adding a line here fails the test instead.
var hiddenFromCommandHelp = map[string]string{
	// Same handler, same body, same flags as `check`. A second line for one
	// command is a duplicate rather than a discovery, so the alias is carried by
	// check's own blurb ("alias: doctor") and by checkUsage's second Usage line —
	// which is what clause (c) above checks for.
	"doctor": "alias for `check`; named in check's blurb and in `yolo check --help`, so a second list line would be a duplicate",
}

// frontDoorCommands is the curated 6-command front door for `yolo --help`
// in task order (GF-D1). Descriptions are pulled from commandHelp so there is
// a single source of truth; the full task-grouped index lives in `yolo docs`.
var frontDoorCommands = []string{"run", "host", "check", "ps", "stop", "config"}

// usageText renders the curated top-level `yolo --help` front door with rich
// markup ([bold] section headers, [cyan] command names). It is PURE (no I/O,
// no TTY probe) so it stays unit-testable; the caller renders it to ANSI on a
// TTY or strips the tags off a pipe.
func usageText() string {
	var b strings.Builder
	b.WriteString("[bold]yolo[/bold] — describe your agentic development environment once — agents, config, skills, tools and credentials — and run it anywhere from inside a jail to your own shell.\n\n")
	b.WriteString("[bold]Usage:[/bold]\n")
	b.WriteString("  [cyan]yolo -- <command>[/cyan] [args...]     Run <command> inside the jail\n")
	b.WriteString("  [cyan]yolo <subcommand>[/cyan] [args...]     Run a management subcommand\n")
	b.WriteString("  [cyan]yolo --version[/cyan]                  Print the version (--full adds the commit and binary sha256)\n")
	b.WriteString("  [cyan]yolo --help[/cyan]                     Show this help\n\n")
	blurbs := commandBlurbMap()
	width := 0
	for _, name := range frontDoorCommands {
		if len(name) > width {
			width = len(name)
		}
	}
	b.WriteString("[bold]Commands:[/bold]\n")
	for _, name := range frontDoorCommands {
		b.WriteString("  [cyan]" + name + "[/cyan]" + strings.Repeat(" ", width-len(name)+2) + blurbs[name] + "\n")
	}
	b.WriteString("\n[bold]Examples:[/bold]\n")
	b.WriteString("  [cyan]yolo -- claude[/cyan]                  Launch claude inside the workspace jail\n")
	b.WriteString("  [cyan]yolo check[/cyan]                      Validate runtime, nix, config, image, and jails\n")
	b.WriteString("  [cyan]yolo ps --format json[/cyan]           List running jails as JSON\n")
	b.WriteString("  [cyan]yolo stop[/cyan]                       Stop this workspace's running jail\n")
	// GLOBAL flags, listed after the commands because they apply to all of them. Only
	// --user-layer is here: it is the one flag consumed before subcommand routing, so it is
	// the one a reader cannot discover from any single subcommand's help.
	b.WriteString("\n[bold]Global options:[/bold]\n")
	b.WriteString("  [cyan]--user-layer <file>[/cyan]  Layer a config file (TOML, or legacy JSONC) in at " +
		"USER-LEVEL\n")
	b.WriteString("                       precedence for this invocation only. Inert unless " +
		"passed; a workspace\n")
	b.WriteString("                       config still wins over it. " +
		"Reaches every command that reads user\n")
	b.WriteString("                       scope, so `pack`/`loopholes`/`check` agree with what\n")
	b.WriteString("                       a launch would compose.\n")
	b.WriteString("                       Inside a jail this is how you install a loophole for " +
		"a nested\n")
	b.WriteString("                       jail: write the layer in your own home and pass it.\n")
	// The banner is not a flag, so it is not in the Global options list — but its
	// hatch is the one thing about it a user needs a name for, and `yolo --help` is
	// where they will look for it.
	b.WriteString("\n[bold]Startup banner:[/bold]\n")
	b.WriteString("  Every subcommand writes `yolo-jail <version> | <platform> | host|in-jail` to\n")
	b.WriteString("  stderr first, so a pasted bug report carries them. Never on stdout, and not\n")
	b.WriteString("  gated on a terminal. Set [cyan]YOLO_NO_BANNER[/cyan] to any non-empty value to turn it off.\n")
	b.WriteString("\nRun '[cyan]yolo docs[/cyan]' for all commands, '[cyan]yolo <subcommand> --help[/cyan]' for a command's own help, or '[cyan]yolo config-ref[/cyan]' for config keys.\n")
	return b.String()
}

func commandBlurbMap() map[string]string {
	blurbs := make(map[string]string, len(commandHelp))
	for _, c := range commandHelp {
		blurbs[c.name] = c.blurb
	}
	return blurbs
}
