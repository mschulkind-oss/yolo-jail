package cli

// pack.go implements `yolo pack` — the authoring and inspection loop for agent
// config packs (C4).
//
// Four verbs, chosen because they are what an author and a consumer each need on
// day one and neither can get from `yolo check` alone:
//
//	init     scaffold a valid pack skeleton, so nobody has to reverse-engineer the
//	         layout from docs
//	lint     validate a pack DIRECTORY (not the config), so an author finds the
//	         exec-bit or escaping-symlink refusal before a consumer's jail does
//	ls       list the configured packs and what each would stage
//	explain  show, for one pack, exactly which files stage and which its filters
//	         dropped — the answer to "why isn't my skill showing up?"
//
// `lint` and `explain` deliberately run the REAL executor (internal/packstage)
// rather than reimplementing its rules. A linter that disagrees with the stager is
// worse than no linter.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packname"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
	_ "github.com/mschulkind-oss/yolo-jail/internal/packreg" // registers the embedded packs with packload
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// packUsage is what `yolo pack --help` prints, and it is also the destination the
// empty-packs notice sends a brand-new user to (internal/cli/run.warnIfNoPacks,
// internal/cli/check.sectionPacks). That second audience is why it opens with WHAT A
// PACK IS, before the verb list: a user who has just been told "this jail has no coding
// agent" needs "here is the thing you add", not a command table for authoring.
// `yolo config-ref` remains the exhaustive key schema.
//
// It used to state plainly that an agent-installing pack DID NOT EXIST YET, because
// promising it would have sent a user to configure a pack, watch it silence the very
// warning that told them they had no agent, and still have no agent.
//
// It exists now. A pack declares its own install, mounts, writable dirs, composed
// surfaces and host-file grants (internal/packdecl), and the boot path renders every one
// of them with no switch on any tool name. The packs yolo ships are selected by BARE NAME
// — `packs: ["claude"]` — and nothing is on by default, so the empty-packs warning stays
// true rather than being contradicted by six silently-active packs.
const packUsage = `yolo pack — author and inspect agent config packs

A pack is a directory of jail CONFIG — skills, briefing prose (briefing/*.md), composed
config files, and optionally a tool to install — delivered into every jail you launch.
Everything a jail has beyond a bare shell arrives as a pack: with no packs configured, a
jail gets nothing but the built-ins, and no coding agent.

What a pack delivers:
  • a coding agent: its CLI, its config files, its skills and briefing
  • a SHARED pack of your own skills and house rules, applied in every project
  • direct user TOML narrowing of a corpus, shared across all your workspaces

A zero-ceremony pack needs no manifest: its skills/ tree and every *.md directly inside
its briefing/ dir reach every selected agent. A root AGENTS.md, CLAUDE.md or GEMINI.md
is NEVER shipped — agent tools read those names as the pack REPOSITORY's own
instructions — so shipped prose lives under briefing/.

A pack.toml (or the legacy pack.json, which "yolo pack migrate" converts) adds one typed
entry per effect, with a "kind" from a closed set. A "skills" or "briefing" entry naming neither "into" nor "agents" is a
broadcast, to every agent. Each entry governs only the files its "from" names (an
omitted briefing "from" names every briefing/*.md no other entry names), so declaring
one file's audience never stops another file from shipping:

  program          a tool on PATH: with a "via" recipe yolo installs it ("protocols"
                   names the wire protocols it can be pointed at, in preference
                   order); with none it is a need another selected pack's program
                   provides, or that must already exist
  blocked-tool     refuse a tool in the jail, printing an alternative
                   (flags/allow_flags scope it; replacement gates it on the
                   alternative actually being present)
  intercept        route a command name in the jail to a forwarder the pack declares
                   ({bin, forward}), ahead of the installed tool on PATH
  skills           merge a skills tree (optionally addressed: "agents")
  briefing         prose for the briefing (optionally addressed: "agents")
  files            own a file tree, bind-mounted :ro in the jail; each file keeps
                   its exec bit there and at the host (chmod +x it in the pack)
  config           a config file yolo writes ("readsHost" adds the user's own
                   copy of that same file, from their real home, :ro)
  config-overlay   keys in a config file another pack owns
  config-list      entries appended to one array of a config file
                   ({surface, path: "/<json-pointer>", add: [...]}) without
                   replacing it; overlays replace arrays, this adds to them
  state            a persistent home dir
  reads-host       read one host-home file :ro (for a file that is NOT the twin of
                   a config file the pack writes; that is its "readsHost")
  mount            mount a host-home dir :ro
  env              set static env vars in the jail
  hook             a named capability (shared_credentials, …)
  instructions     which repository instruction files an agent reads, and the one
                   setting or flag that stops it (chosen by the repo_instructions key)
  autonomy         the agent's autonomous/guarded permission postures (which one
                   applies depends on where the agent runs)
  profile          a named selection over a provider — name plus provider, and the
                   provider is required — selected at launch with -p <name> (or
                   -p <cli>=<name>); a profile nothing selects does nothing
  provider         ship a provider's service facts: endpoints by wire protocol, model
                   aliases, and the option names a profile may set; the credential is
                   an env-var NAME only you hydrate
  models           {provider, add: [{id, vendor, alias, name, description, ...}]} or
                   {provider, only: [id, ...]} — shape the model list of any provider,
                   another pack's included: add entries, or keep only the ids named;
                   every add applies before every only, and your own
                   providers.<name>.models writes last. An only may also carry
                   agents: [bin, ...] to narrow just those agents' menus;
                   without agents, the existing provider-wide list is used.
                   Shape and example: yolo config-ref
  adapter          {adapts:{from, to}, address} — a protocol conversion and where the
                   converted wire is served, so an agent speaking one wire can be
                   pointed at a provider offering the other; says nothing about who
                   runs it, and the PAIR is sole-owned across packs
  loophole         ship a host-capability loophole: a module dir with a loophole.toml
  service          contribute a daemon to a namespace — a yolo-jaild subcommand in the
                   jail and/or a host daemon — plus its endpoint file under
                   /run/yolo-services/; no host grant, no boundary crossing
  mcp              {name, bin, config: {command, args, env, requires_env, provides}} —
                   one MCP server entry composed into mcp_servers, which every agent's
                   config renders; a "~/" word is a path under the agent's home, your
                   own mcp_servers entry merges over it, and null removes it
  mcp-sign-in-bundle  declare retained native sign-in content (TOML only); the selected
                   skills layer places it, without adding a server or starting a login
  mcp-auth         declare the agent's MCP sign-in store shape for credential sharing
  directory        read-only map of an agent's directory: classifies paths as state, cache or yours

loophole is the sharpest kind: its module may declare a daemon that runs ON YOUR MACHINE,
TLS intercepts (a CA every client in the jail trusts), host bind mounts and host devices.
Every one of those is a separate line in the pack's footprint, and the daemon line carries
its raw argv — so run yolo pack footprint before you select a pack that ships one.

service is the opposite of loophole: a daemon the JAIL runs for itself (the wire bridge is
the first one), never gated and never a claim. Its jail daemon joins the same supervised
list the loopholes use. Its host daemon half runs at the host and on macos-user as a child
of the one launch that needs it, for a pack yolo ships or a local one: a fetched pack's
host daemon is refused by name.

A program with a recipe is an install: yolo installs the tool (a lazy launcher near the
head of PATH, which also keeps it up to date). A program with no "via" is a need: another
selected pack's program for the same bin provides it, whatever its recipe, and the launch
names that pack; with no provider it must already be there and yolo installs nothing —
which is what a pack needing a baked or user-provided tool wants, and the way for a
pack with no files, which only tells yolo how to install programs on the host. Two selected packs with a
recipe for one bin refuse the launch: drop one from "packs". The old kind "requires" is
refused; write it as a program with no "via".

Examples:
  yolo pack ls                        # what packs are selected, and what they ship
  yolo pack footprint file://./packs/claude   # every claim a pack makes — READ THIS FIRST
  yolo pack install                   # fetch every git pack now (a launch also fetches)
  yolo pack update                    # re-fetch every git pack, tags and commit pins too
  yolo pack build                     # build what packs build from their own tree, as a launch would
  yolo pack upgrade <pack>...         # install or upgrade [[program]] binaries live in a running jail

See ` + "`yolo config-ref`" + ` (the "packs" section) for the full per-kind field reference.

The packs yolo ships are selected by NAME, and none is on by default:

  yolo pack add claude       # or copilot, codex, opencode, pi, agy

ANY pack may read the host home — reads-host, a config file's readsHost, mount, an
installer program, or a host-prepending briefing — whoever shipped it. There is no approval prompt: naming a pack
in "packs" means editing your own user config, which already grants more than a prompt
could withhold. So READ BEFORE YOU SELECT: yolo pack footprint <ref> prints every claim a
pack makes, and every loaded pack's host access is listed in the startup banner at each
launch, with host EXECUTION printed just before it happens.

A LAUNCH FETCHES, AND THE REF DECIDES WHAT MOVES. A launch on the host (yolo -- …,
yolo host -- …, yolo host apply) fetches a git pack that was never fetched, and
re-fetches a BRANCH ("?ref=main") when its last fetch is over an hour old. A TAG
("?ref=v1.2.0") or a full 40-hex commit SHA is never re-fetched by a launch: that is how
you freeze a pack. Every launch that delivers a pack for the first time or moves its
commit says so ("Fetched pack …", "Updated pack …"); a fetch that fails while a copy is
cached warns and uses the copy.

FOLLOWING A BRANCH IS THE TRUST DECISION. A "?ref=main" picks up whatever the author has
pushed, within the hour, at your next launch, and nothing asks you again — putting a
branch in your config is the consent, given once, for every commit that ever lands on it.
So PIN A TAG OR A COMMIT for any pack that carries code, and pin it hardest for the kind
that runs on YOUR OWN MACHINE: a loophole whose module declares a host_daemon or a
doctor_cmd. A pinned pack moves only when you change the pin, or when an explicit
yolo pack install or yolo pack update re-fetches a tag its author re-pointed.

  yolo pack init [dir]        scaffold a pack skeleton (default: current dir)
                              --from-plugin <dir>  wrap an EXISTING agent plugin (a tree with
                              a .claude-plugin/plugin.json) as a pack: its tree is delivered
                              verbatim, so its skills invoke as /<plugin>:<skill> and cannot
                              collide with yours. Components that RUN (hooks, MCP/LSP servers,
                              bin/, workflow scripts, …) are named at init and shown in the
                              pack's footprint.
  yolo pack migrate <path> [--dry-run] [--yes] [--keep-install-hints]
                              rewrite a local pack's pack.json as pack.toml and move its plain
                              files into home/, proving it delivers the same (moves keep their
                              history in a checkout). This release still reads pack.json
  yolo pack lint [--online] [--repo-root <repo-dir>] [dir]
                              check the pack folder and its manifest (pack.toml or pack.json), then print what it adds.
                              A pack whose from = "//..." sources read the repository: --repo-root <repo-dir> names
                              that repository (the pack folder must sit inside it; nothing is searched for a .git)
                              It reads each patched fork's and extension's patch series as a launch
                              does. --online also checks each upstream in a scratch mirror it
                              deletes afterwards: that the ref and the series' base exist, what the
                              follow rule finds, and that the series applies at its base
  yolo pack conformance [--fixtures <file>] [--root <root>] [--loophole <name>] [--json] [dir]
                              run the call-broker conformance kit against a pack directory: loads its
                              call_broker manifest, runs fixture calls twice for classifier determinism,
                              compares act and evaluate verdicts, and checks every lookup classifies as a read
  yolo pack source rename OLD NEW [--dry-run] [--yes]
                              rename a [pack_sources] key, every handle that uses it and every
                              table keyed by those handles, in one edit. The key is the namespace
                              its skills are delivered under, so it lists every agent-facing name
                              that changes and asks. Pins and records follow; nothing re-fetches
  yolo pack add <handle> [--subdir PATH] [--skills-dir PATH]
                              [--only NAME-GLOB] [--exclude NAME-GLOB]
                              [--namespace WORD | --bare]
                              [--project | --project-local] [--dry-run]
                              write one user TOML entry (or workspace entry with --project /
                              --project-local for jail-only packs); repeat --only/--exclude for selectors.
                              --subdir alone imports a whole relocated pack. --only/--exclude
                              select typed skills only; --skills-dir selects raw marker-bearing
                              directories without interpreting the original manifest.
  yolo pack add --git URL [--ref REF] [--local PATH [--dirty]] [the same options]
                              a direct Git repository (optionally paired with a local clone)
  yolo pack add PATH [--ref REF] [--dirty] [the same options]
                              a local git pack directory: auto-detects its remote and branch
                              into a dual { git, ref, local } entry (or use [pack_sources]
                              for a plain directory with no git remote)
  yolo pack remove <handle> [--subdir PATH] [--skills-dir PATH] [--dry-run]
                              remove one authored tuple; an ambiguous handle names indexed
                              config edits or roots to choose, never removes all its tuples
  yolo pack ls [--json]       list configured packs and fork/extension capture build status
  yolo pack explain <name>    inspect every configured tuple for this handle in authored order;
                              whole body or selected rows, roots, index, origin and read basis.
                              Reads available local/shipped/cached content without writes or
                              transport; absent data says "selection not yet verified; resolved
                              at next launch", with no invented rows or counts.
                              Scoped check and add --dry-run share this pure inspection.
                              Check's whole-entry readiness staging remains unchanged.
                              Author lint and footprint keep their directory/ref inputs; they
                              do not resolve a configured handle's scope.
  yolo pack footprint [--repo-root <repo-dir>] [ref]
                              what packs claim on the environment + collisions;
                              [ref] = the name of a pack yolo ships, or a local path or file:// address;
                              --repo-root <repo-dir> names the repository a local pack's "//..." sources read
  yolo pack map <pack>        show a selected pack's directory map and what wiping it loses
  yolo pack install           fetch every configured git pack NOW — tags and commit pins
                              included — write the lockfile and prune entries for packs
                              that left the config. Optional: a launch fetches a missing
                              pack itself. It NEVER asks a registry what the latest version is.
                              It also downloads every program a selected pack's loophole
                              declares under "binaries" for this machine, checks each against
                              its pinned sha256, and caches it with its execute bit set. That
                              one is NOT optional: a launch never downloads a program, and
                              leaves a loophole whose program is missing off, saying so.
                              And it PINS every selected fork (a program built "via":"source")
                              that forks.lock.json does not pin yet: its ref resolved to a
                              commit, which is what a launch builds. Optional too: a launch
                              pins such a fork itself, and fetches a pinned commit it lacks.
                              Neither ever moves a pin
  yolo pack update           install, PLUS the only act that resolves a new version for a
                              pack's npm-declared program, and the act that MOVES a fork's pin
                              to what its ref names now. Run the npm half inside the jail —
                              that is where an agent CLI is installed
  yolo pack upgrade <pack>... [--force]
                              install or upgrade a pack's [[program]] binaries and routed
                              companion files live in a running jail, without a relaunch;
                              --force rebuilds when already current.
  yolo pack upgrade --all <pack> [--force]
                              host only: upgrade <pack> live in every running jail that selects
                              it (binaries and routed companion files), building once per
                              runtime; in-jail --all is refused (exit 2).
                              Other surfaces (skills, config, briefing, and the rest) still
                              need a relaunch
  yolo pack build [<pack>...] [--force] [--setup <name>]
                              run the build a launch would run for each program a selected
                              pack builds from its own tree ("via":"pack"), outside a launch:
                              for CI, or a first install. No argument means every selected
                              pack. One line per program: up to date, built, or failed with
                              its log and the command to retry; a launch then finds the build
                              and builds nothing. --force rebuilds even when the store holds
                              the build; --setup host-self builds for the host instead of a
                              jail. A fork is skipped with a line naming ` + "`yolo capture <bin>`" + `,
                              its explicit rebuild. On the host only: it refuses in a jail
  yolo pack status            show locked commits and fork pins, and flag config/lock drift
  yolo pack status <pack>/<name>
                              print one selected fork's or built tree's full build line and
                              its recipe digest, the digest a launch's disclosure shows in the
                              line's place
  yolo pack prepare start|stop|status
                              manage or inspect the background builder that prepares next-launch updates
  yolo pack series check [dir] [--onto <ref>] [--online]
                              say whether each patch series in a local pack directory (default:
                              the current one) still applies. Patch branches use the current
                              recorded check by default; --online checks them in a disposable
                              scratch copy. Patch series are checked in a scratch copy by default.
                              A missing or stale patch-branch verdict names yolo pack update or
                              a launch to record one. It writes nothing in the pack.
  yolo pack --help, -h        this text (also 'yolo pack help', and after any verb)

Packs are selected with "yolo pack add <name>", which writes your user config's "packs"
list (USER scope only — a workspace config cannot name one): a bare name for a pack yolo
ships, <source>/<name> from [pack_sources], --git URL, or a local git pack path
(which records both the remote and "local" clone path in one entry):

  [pack_sources]
  code = "~/code"

  packs = ["claude",
           "code/my-pack",
           { git = "https://github.com/org/repo", ref = "main", local = "~/code/repo" }]

The next launch fetches a git pack it has never fetched, and refreshes a branch-following
one at every launch; a tag or a commit pin is how to freeze a pack. Run ` + "`yolo pack install`" + `
to fetch everything now instead of at the next launch.

A pack's ` + "`program via npm`" + ` no longer updates itself. Its launcher installs the tool on
first use and afterwards only REPORTS, once per jail start, that a newer version exists —
nothing changes a binary between two invocations with nobody present. ` + "`yolo pack update`" + `,
run inside the jail, is the act that resolves the new version.

For the full entry schema — name, only/exclude — and the precedence
rules, see ` + "`yolo config-ref`" + `.`

// runPack is the registry entry point. Like every handler, args INCLUDES the
// subcommand name itself ("pack"), so the payload is args[1:] — the same shape
// runConfig uses.
func runPack(args []string) int {
	rest := args
	if len(rest) > 0 {
		rest = rest[1:]
	}
	return actionDispatch("pack", rest, os.Stdout, os.Stderr, func(r []string, o, e io.Writer) int {
		return packMain(r, o, e, colorForWriter(os.Stdout))
	})
}

// packMain dispatches a pack subcommand.
//
// IT TAKES NO STDIN, except `source rename`, which asks before renaming a namespace agents
// invoke (docs/reference/pack-system.md#renaming-a-source) and reads packSourceStdin. It used to, for one reason: the install-time host-access approval
// prompt, which OQ-TP9 deleted (docs/reference/trust-paths.md, 2026-09-04). No `yolo pack`
// verb asks a question now — `install`/`update` fetch and report, `series check` fetches patch series
// and explicit `--online` patch branches into scratch copies it deletes, `init` scaffolds a pack, and everything else inspects — so there is no
// reader to thread.
func packMain(args []string, out, errw io.Writer, color bool) int {
	if len(args) == 0 || (packHelpAsked(args[1:]) && args[0] != "upgrade") {
		fmt.Fprintln(out, packUsage)
		return 0
	}
	switch args[0] {
	case "install", "update":
		if rc := packRefuseArguments(args[0], args[1:], errw); rc != 0 {
			return rc
		}
	}
	switch args[0] {
	case "add":
		return packAdd(args[1:], out, errw)
	case "remove":
		return packRemove(args[1:], out, errw)
	case "source":
		return packSource(args[1:], packSourceStdin, out, errw)
	case "init":
		return packInit(args[1:], out, errw)
	case "migrate":
		return packMigrateMain(args[1:], out, errw)
	case "lint":
		return packLint(args[1:], out, errw, color)
	case "conformance":
		return packConformance(context.Background(), args[1:], out, errw, color)
	case "ls":
		return packLs(args[1:], out, errw, color)
	case "explain":
		return packExplain(args[1:], out, errw, color)
	case "footprint":
		return packFootprint(args[1:], out, errw, color)
	case "map":
		return packMap(args[1:], out, errw)
	// install and update are two ACTS, not two spellings of one. Only update may
	// resolve a new version for a pack's npm-declared program — docs/design/
	// docs/reference/trust-paths.md ("Where a pin would change the outcome"), and see packupdate.go for the whole of the difference.
	case "install":
		return packInstall(out, errw, color)
	case "update":
		return packUpdate(out, errw, color)
	case "prepare":
		return packPrepare(args[1:], out, errw, color)
	case "build":
		return packBuild(args[1:], out, errw, color)
	case "upgrade":
		return packUpgrade(args[1:], out, errw, color)
	case "status":
		if len(args) > 1 {
			return packStatusKey(args[1:], out, errw, color)
		}
		return packStatus(out, errw, color)
	case "series":
		return packSeries(args[1:], out, errw, color)
	case "rebase":
		// RETIRED (docs/reference/patched-forks.md PF-D85): named so the stop says what replaced it.
		fmt.Fprintln(errw, "yolo pack rebase was removed: a series that stops applying is rebased with plain git. "+
			"Its error, `yolo pack status` and `yolo pack series check` print the commands with the commits "+
			"filled in; run them yourself or hand them to an agent.")
		return 2
	case "-h", "--help", "help":
		fmt.Fprintln(out, packUsage)
		return 0
	default:
		fmt.Fprintf(errw, "yolo pack: unknown verb %q\n\n%s\n", args[0], packUsage)
		return 1
	}
}

// packHelpAsked is whether a verb's arguments ask for the usage. Read before any verb runs,
// because the verbs that take no argument never look at one: `yolo pack update --help` ran the
// update, a managed host's `yolo host apply --assert` included, and `yolo pack init --help`
// scaffolded a pack in a directory named `--help`.
func packHelpAsked(args []string) bool {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			return true
		}
	}
	return false
}

// packRefuseArguments refuses an argument to verb, a verb that takes none, and returns 0 when it
// was given none. Such a verb covers every configured pack, so running it over an argument it
// ignores (`yolo pack update claude` updated every pack) does more than the user asked for.
func packRefuseArguments(verb string, args []string, errw io.Writer) int {
	if len(args) == 0 {
		return 0
	}
	fmt.Fprintf(errw, "yolo pack %s: unexpected argument %q — it takes no argument, and covers "+
		"every configured pack (see `yolo pack --help`)\n", verb, args[0])
	return 2
}

// packInit scaffolds a minimal, VALID pack: a skills dir with one real skill and one briefing
// file, briefing/<pack>.md. It writes a working example rather than empty placeholders, because
// the first question an author has is "what shape does this need to be", and an empty dir answers
// nothing.
//
// THE PROSE IS UNDER briefing/, NEVER A ROOT AGENTS.md (docs/reference/pack-system.md#briefing-p1). This
// scaffold used to write AGENTS.md, which every agent tool also reads as the pack REPOSITORY's own
// instructions, and then advised an addressed contribution that silently switched that file off
// (pack-system.md#one-governance-reader). The advice now lives in the README, which ships nowhere, and it shows the two shapes the
// per-file rule (pack-system.md#briefing-governance) makes safe: a contribution naming a NEW file ADDS an audience beside the
// broadcast, and one naming a briefing/ file narrows that file alone.
//
// --from-plugin <dir> wraps an EXISTING agent plugin instead, which is what turns "you can
// pull in a plugin" from documented into trivial.
func packInit(args []string, out, errw io.Writer) int {
	dir := "."
	fromPlugin := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--from-plugin":
			if i+1 >= len(args) {
				fmt.Fprintf(errw, "yolo pack init: --from-plugin needs a plugin directory\n")
				return 2
			}
			i++
			fromPlugin = args[i]
		case strings.HasPrefix(a, "--from-plugin="):
			fromPlugin = strings.TrimPrefix(a, "--from-plugin=")
		default:
			dir = a
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack init: %v\n", err)
		return 1
	}
	name := filepath.Base(abs)
	if fromPlugin != "" {
		return packInitFromPlugin(fromPlugin, abs, name, out, errw)
	}

	briefingRel := scaffoldBriefingRel(name)
	type packFile struct{ rel, content string }
	files := []packFile{
		{packdecl.ManifestTOMLName, scaffoldManifestTOML(name)},
		{briefingRel, "# " + name + "\n\n" +
			"Replace this with instructions an agent should follow in every project using\n" +
			"this pack. Every *.md directly inside briefing/ is appended to every selected\n" +
			"agent's briefing, as plain text.\n"},
		{filepath.Join("skills", "example", "SKILL.md"), "---\n" +
			"name: example\n" +
			"description: Replace this with when the agent should read this skill. This line is what an agent sees when deciding whether to open it, so make it specific.\n" +
			"---\n\n# Example skill\n\n" +
			"Skills land in each agent's skills dir. A pack skill overrides a yolo\n" +
			"built-in of the same name, but never the user's own local skill.\n"},
		{"README.md", scaffoldReadme(name, abs, briefingRel)},
	}
	// A SLICE, not a map: `init` output must be deterministic, and Go map iteration
	// is not.
	for _, f := range files {
		if rc := writeScaffoldFile(abs, f.rel, f.content, out, errw); rc != 0 {
			return rc
		}
	}
	fmt.Fprintf(out, "\nPack scaffolded at %s\nNext: yolo pack lint %s\n", abs, dir)
	return 0
}

// scaffoldBriefingRel is the pack-relative briefing file `pack init` writes: briefing/<pack>.md,
// slash-separated (it is shown to the author and compared against lint's listing).
//
// A pack directory NAMED like a repository instruction file (a dir called `CLAUDE`) would scaffold
// briefing/CLAUDE.md, which LoadDir refuses (OQ-PB2) — so the scaffold would fail its own lint.
// That one case falls back to a neutral name.
func scaffoldBriefingRel(name string) string {
	rel := packdecl.DefaultBriefingDir + "/" + name + ".md"
	if !packdecl.ConventionalBriefingFile(rel) || packdecl.RepositoryInstructionFile(rel) {
		rel = packdecl.DefaultBriefingDir + "/prose.md"
	}
	return rel
}

// scaffoldManifestTOML is the pack.toml `pack init` writes: the pack's name and a description to
// replace, and nothing a folder already says. The folders (briefing/, skills/) are the pack; the
// manifest exists for what a folder cannot say (docs/reference/pack-system.md#no-manifest-at-all). A string, not a
// struct, so the comments reach the author; strict packdecl.DecodeTOML pins it.
func scaffoldManifestTOML(name string) string {
	quoted, _ := json.Marshal(name) // a JSON string is a valid TOML basic string, and a directory name may carry a quote
	return "# pack.toml says only what a folder cannot: a program to install, a source to fetch,\n" +
		"# a build, a model. Prose in briefing/ and skills in skills/ need no entry here.\n" +
		"name = " + string(quoted) + "\n" +
		"description = \"Replace this with what the pack gives a jail.\"\n"
}

// scaffoldAddressedExample is the table the scaffold's README tells an author to append to
// pack.toml to ADD prose for one agent. A function, not a literal inside the README, so the test
// that follows the advice (packlintdeliveries_test.go) writes the same bytes the author reads.
func scaffoldAddressedExample(name string) string {
	return "[[briefing]]\nfrom = \"prose/claude.md\"\nagents = [\"claude\"]"
}

// scaffoldReadme is the scaffolded README: how to consume the pack, and how its prose is routed.
func scaffoldReadme(name, abs, briefingRel string) string {
	return "# " + name + "\n\n" +
		"A yolo-jail agent config pack. Consume it by adding it to `packs` in\n" +
		"`~/.config/yolo-jail/config.toml` (`yolo pack add` takes a shipped name or\n" +
		"`source/pack`, not a `file://` address):\n\n" +
		"```toml\npacks = [\"file://" + abs + "\"]\n```\n\n" +
		"Validate changes with `yolo pack lint`, which lists every delivery.\n\n" +
		"## Briefing prose\n\n" +
		"Every `*.md` directly inside `briefing/` reaches every selected agent's briefing,\n" +
		"with no manifest entry. A root `AGENTS.md` or `CLAUDE.md` is this repository's own agent\n" +
		"instructions and is never shipped.\n\n" +
		"To ADD prose for one agent, keep the broadcast and declare only the new file's\n" +
		"audience, by appending this to `pack.toml`:\n\n" +
		"```toml\n" + scaffoldAddressedExample(name) + "\n```\n\n" +
		"`" + briefingRel + "` still reaches every agent; `prose/claude.md` reaches claude\n" +
		"only. Where that agent reads is its own pack's business.\n\n" +
		"To NARROW a file that is already in `briefing/`, name it:\n" +
		"`[[briefing]]` with `from = \"" + briefingRel + "\"` and `agents = [\"claude\"]`.\n" +
		"Every other `briefing/` file keeps broadcasting.\n"
}

// writeScaffoldFile writes one scaffolded file, never clobbering: `init` on an existing pack
// must be safe to re-run. Shared with the --from-plugin path so both report identically.
func writeScaffoldFile(root, rel, content string, out, errw io.Writer) int {
	p := filepath.Join(root, rel)
	if _, err := os.Stat(p); err == nil {
		fmt.Fprintf(out, "  skip %s (exists)\n", rel)
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		fmt.Fprintf(errw, "yolo pack init: %v\n", err)
		return 1
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		fmt.Fprintf(errw, "yolo pack init: %v\n", err)
		return 1
	}
	fmt.Fprintf(out, "  create %s\n", rel)
	return 0
}

// packLint validates a pack DIRECTORY by staging it into a throwaway dir with the
// real executor, so the linter cannot disagree with the stager.
//
// It took a --allow-exec flag until 2026-08-30, supplying the consumer half of an exec-bit
// gate that no longer exists (packstage's package doc records why). The flag is GONE rather
// than accepted-and-ignored: a flag that silently does nothing is how an author concludes
// the gate is still there and goes looking for the config key to match it.
func packLint(args []string, out, errw io.Writer, color bool) int {
	dir, online, repoRoot := ".", false, ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--online":
			online = true
		case a == "--repo-root" || strings.HasPrefix(a, "--repo-root="):
			v, ok := repoRootArg(args, &i)
			if !ok {
				fmt.Fprintf(errw, "yolo pack lint: --repo-root needs the repository directory it sits in: "+
					"`yolo pack lint [--online] [--repo-root <repo-dir>] [dir]` (see `yolo pack --help`)\n")
				return 2
			}
			repoRoot = v
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo pack lint: unknown flag %s — it takes --online, --repo-root <repo-dir>, and a pack directory: "+
				"`yolo pack lint [--online] [--repo-root <repo-dir>] [dir]` (see `yolo pack --help`)\n", a)
			return 2
		default:
			dir = a
		}
	}
	pr := richtext.Printer{W: out, Color: color}

	tmp, err := paths.MkdirTemp("yolo-pack-lint-")
	if err != nil {
		fmt.Fprintf(errw, "yolo pack lint: %v\n", err)
		return 1
	}
	defer os.RemoveAll(tmp)

	// Stage into <tmp>/<the pack's own directory name>, never into tmp itself, so the
	// loaded pack's Root BASENAME is a name and not `yolo-pack-lint-1234567`. That
	// basename is packload.Pack.StagedSlug — the key both halves mount a reads-host grant
	// under — and a temp dir's random name there is the shape that reads as a path and is
	// not one. Absolute first: lint defaults to ".", whose Base is "." rather than a name.
	lintRoot := dir
	if abs, aerr := filepath.Abs(dir); aerr == nil {
		lintRoot = abs
	}
	packDirName := filepath.Base(lintRoot)
	staged := filepath.Join(tmp, packDirName)

	var problems []string

	// A staging failure is collected as a PROBLEM, not returned on, so the manifest
	// validation below still runs and an author gets every problem in one pass rather
	// than one per invocation. (The case that forced this was the exec-bit refusal
	// masking a manifest error; the refusal is gone and the reason to collect is not —
	// an escaping symlink hides a manifest problem exactly the same way.)
	res, err := stageAuthoringPack(lintRoot, staged, repoRoot)
	if err != nil {
		// The staging rules ARE the lint rules: escaping symlink, missing root, and the
		// --repo-root boundary a repo-relative source needs.
		// Reporting the executor's own message keeps the two from drifting.
		problems = append(problems, err.Error())
		// Nothing staged means the content checks below would all fire spuriously, but
		// the MANIFEST is still worth validating: pack.json is read from the source dir
		// when staging produced nothing, so an author gets both halves of the story.
		res = &packstage.Result{}
		// Validate the manifest from the SOURCE dir, since nothing reached the staging
		// dir, so a manifest problem is reported beside the staging failure instead of
		// waiting for the author to fix the first one and run again.
		_, sourceManifestProblems := packload.LoadDir(lintRoot, packDirName)
		problems = append(problems, sourceManifestProblems...)
		for _, p := range problems {
			pr.Printf("[red]✗[/red] %s", p)
		}
		return 1
	}
	if len(res.Staged) == 0 {
		problems = append(problems, "pack contains no stageable files")
	}

	// Manifest validation, BEFORE the content checks below, because those checks depend on
	// it: a `skills` contribution's `from` decides WHICH staged dir holds the skills, so the
	// "no skills dir", "skill without SKILL.md" and plugin-wrapper rules all have to read the
	// declared source rather than assume the conventional one. Linting `skills/` while the
	// pack delivers from `my-skills/` is the same silent-ignore bug in the linter.
	//
	// LoadDir runs packdecl.Decode over the STAGED tree, so an unknown kind, a missing
	// required field, or an unknown top-level key is caught HERE rather than at jail boot
	// (where only the first problem surfaces, one per launch). Staged, not source, so a
	// manifest filtered out by only/exclude is not linted as if it shipped. A manifest is
	// optional, so an absent one is not a problem — LoadDir returns no problems in that case.
	//
	// mayAccessHost=true so a reads-host / installer / host-prepending-briefing
	// contribution is validated for SHAPE regardless of origin; lint checks the
	// declaration, and the origin gate (a fetched pack getting it refused) is a
	// separate, install-time concern.
	pack, manifestProblems := packload.LoadDirStaged(staged, packDirName)
	problems = append(problems, manifestProblems...)
	if pack == nil {
		// A manifest that does not decode loads no pack, and every check below reads one: the
		// problems already gathered ARE the report, as they are for a staging refusal above.
		for _, p := range problems {
			pr.Printf("[red]✗[/red] %s", p)
		}
		return 1
	}

	// A `loophole` contribution points at a module dir, so validating the pack.json entry is
	// only half of it: the manifest INSIDE that dir is the half that declares what runs on
	// the host, and it is read by a decoder pack.json's does not reach. Read STRICTLY here
	// (LoopholeDeclProblems), which is the whole reason lint exists for this kind — a
	// misspelled `host_deamon` otherwise reads as a loophole with no daemon, and the symptom
	// surfaces much later as a missing endpoint.
	//
	// Against the STAGED tree, like the manifest check above, so a module filtered out by
	// only/exclude is reported as absent rather than linted as if it shipped.
	problems = append(problems, pack.LoopholeDeclProblems()...)

	// An overlay BODY is the same story one level down: packdecl checks only that a surface
	// is named and a body is present, and the body is decoded by the render. Lint asks the
	// render's own collector rather than spelling its rules a second time (overlayProblems).
	// Only when the manifest decoded clean, for the reason the briefing check below gives: a
	// missing surface or body is already LoadDir's problem, and the collector would say it again.
	if len(manifestProblems) == 0 {
		problems = append(problems, overlayProblems(pack)...)
	}

	// EVERY PATCH SERIES, read as a launch reads it and in the pack's own directory, as every reader
	// of a series reads it (packlintseries.go, PF-D63): a series that does not read builds nothing at
	// any launch, so it fails here, with the read's own remedy. `--online` then asks each upstream,
	// in a scratch mirror (PF-D64).
	readSeries, seriesProblems := lintSeries(pack, lintRoot)
	problems = append(problems, seriesProblems...)
	var onlineLines []string
	if online {
		var onlineProblems, lines []string
		longOp(errw, "Checking upstreams", func(w io.Writer) bool {
			onlineProblems, lines = lintOnline(pr, readSeries)
			return len(onlineProblems) == 0
		})
		problems = append(problems, onlineProblems...)
		onlineLines = lines
		sourceProblems, sourceLines := lintSourcedSkillsOnline(pack)
		problems = append(problems, sourceProblems...)
		onlineLines = append(onlineLines, sourceLines...)
	} else {
		// OFFLINE, NO REF WAS RESOLVED, and the pass says so where the online lines would be.
		onlineLines = offlineRefLines(readSeries, lintRoot)
		for _, c := range pack.Decl.Contributions() {
			if c.IsSourcedSkill() {
				onlineLines = append(onlineLines, fmt.Sprintf("skills source %s: contents not verified (offline lint); run yolo pack lint --online %s to validate them", c.Source, dir))
			}
		}
	}

	for _, m := range packload.CheckSlotTargets([]*packload.Pack{pack}).AcceptsMismatches {
		problems = append(problems, m.Message())
	}

	// WHAT THIS PACK DELIVERS, from the one governance predicate every notch reads
	// (packload.GovernedSources, docs/reference/pack-system.md#briefing-r5) — never re-derived here. A linter
	// spelling the rule a second time is a linter free to disagree with the jail, and the rule it
	// would have to spell is per FILE (pack-system.md#briefing-governance): the conventional skills/ tree and every unnamed
	// briefing/*.md keep broadcasting beside any narrower declaration.
	skillSources, _ := pack.GovernedSources(packdecl.KindSkills)
	briefingSources, briefingProblems := pack.GovernedSources(packdecl.KindBriefing)

	// The skills SOURCE dirs this pack actually delivers from, pack-relative: every content
	// contribution's source that exists, plus skills/ when nothing names it.
	var skillRoots []string
	for _, src := range skillSources {
		skillRoots = append(skillRoots, src.Rel)
	}

	// pack-system.md#briefing-p4: a declared briefing `from` that is absent, not a file, or blank delivers NOTHING and
	// is reported — at lint, the treatment an unreadable `skills` source gets below, which is a
	// failure. Only when the manifest itself decoded clean: a manifest problem (an escaping or
	// reserved `from`) is already reported by LoadDir, and the predicate would say it twice.
	missingBriefingSource := false
	if len(manifestProblems) == 0 && len(briefingProblems) > 0 {
		missingBriefingSource = true
		problems = append(problems, briefingProblems...)
	}
	// A NON-CONVENTIONAL `from` that stages nothing delivers nothing, at either notch.
	// Reported as a lint failure because this is the authoring boundary: `from` used to be
	// validated for SHAPE and then ignored, so a typo'd source was invisible everywhere — the
	// linter said the manifest was fine and the jail read skills/ instead.
	//
	// The conventional dir is deliberately exempt (the same line packload.SkillsSourceDir
	// draws): a pack whose contribution exists only to NAME a destination other packs merge
	// into carries no skills of its own, and that is what all six shipped packs do. That
	// exemption is STILL load-bearing after the rewrite below — the two checks that replaced
	// "nothing reads this pack" ask about the pack as a whole, and a shipped pack passes both
	// (it has contributions, and it stages no unclaimed content), so neither one would silence
	// a per-contribution complaint about `skills/` being absent. Resolved through
	// SkillsSource() rather than `from` directly, so an OMITTED `from` (which resolves to the
	// convention) is exempt for the same reason an explicit `"skills"` is.
	missingSkillsSource := false
	for _, c := range pack.Decl.Contributions() {
		if c.Kind != packdecl.KindSkills || c.Agent != "" || c.IsSourcedSkill() {
			continue // a destination or Git registration reads no pack-relative tree
		}
		src := c.SkillsSource()
		if path.Clean(src) == packdecl.DefaultSkillsDir {
			continue
		}
		if !stagedUnder(res.Staged, src) {
			missingSkillsSource = true
			problems = append(problems, fmt.Sprintf(
				"skills `from` is %q, but nothing stages under %s/ — that entry would "+
					"deliver no skills (check the path, and any only/exclude filters)",
				src, strings.TrimSuffix(src, "/")))
		}
	}
	// THE SAME QUESTION FOR `files`, which needs it MORE than skills does and did not have
	// it. `from` is REQUIRED on this kind precisely because there is no convention to fall
	// back to (packdecl.appendContributionProblems), so the declaration is the only thing
	// that can name the tree — and until this check existed, a `from` naming a path the pack
	// does not carry lint-passed, footprint-claimed a "read-only tree", and then surfaced at
	// LAUNCH as run.packFilesSkipWarning, one warning per contribution, on a real host
	// (2026-09-09: four of them across two local packs).
	//
	// No exemption, unlike skills: there is no conventional `files` source to be lenient
	// about. And AT-OR-UNDER rather than stagedUnder's prefix-only test, because a `files`
	// `from` may legally name a single FILE — one of the two shapes packFilesMountArgs
	// splits on, and the one the measured host used (`files/models.json`).
	missingFilesSource := false
	for _, c := range pack.Decl.Contributions() {
		if c.Kind != packdecl.KindFiles || c.From == "" {
			continue
		}
		if !stagedAtOrUnder(res.Staged, packdecl.StagedSourcePath(c.From)) {
			missingFilesSource = true
			problems = append(problems, fmt.Sprintf(
				"files `from` is %q, but nothing stages at that path — the entry into "+
					"%q would deliver nothing, and a launch skips it with a warning per "+
					"entry (check the path, and any only/exclude filters)",
				c.From, c.Into))
		}
	}

	// The two checks below replaced ONE bad one: "pack has neither a skills/ dir nor an
	// AGENTS.md — it would stage files nothing reads". That rule asked "did this pack stage
	// skills/ or AGENTS.md?" as a proxy for "does anything read this pack?", which was true
	// when a pack could only ship content and is false now that a pack contributes any of 14
	// kinds. It rejected all six packs yolo ships, and a real user's `files`+`config-overlay`
	// pack — and, decisively, it gave a pack that does ABSOLUTELY NOTHING the identical
	// message, so it was useless in the one case it existed for.
	//
	// The two honest questions, separated (docs/plans/roadmap.md §7):
	briefingRels := make([]string, 0, len(briefingSources))
	for _, src := range briefingSources {
		briefingRels = append(briefingRels, src.Rel)
	}
	claimed, unclaimed := stagedContent(res.Staged, pack, append(skillRoots, briefingRels...))
	notes := unshippedNotes(res.Staged, briefingRels)

	// The two are MUTUALLY EXCLUSIVE by construction, not by accident: a pack that declares
	// nothing gets question 1's answer and a pack that declares something gets question 2's,
	// so one mistake never draws two lines. The old rule's failure was the opposite — one line
	// for two unrelated mistakes.
	//
	// And both yield to the per-contribution complaint above. A typo'd `from` leaves the pack's
	// real skills tree unclaimed, so question 2 fires too — with advice ("move them under
	// skills/") that the author has ALREADY followed. The specific diagnosis is the correct
	// one, and printing a second, contradictory line beside it is how a fixed rule becomes new
	// noise.
	switch {
	case manifestUndecoded(manifestProblems, pack.Decl):
		// The manifest did not decode, so it declares nothing HERE and both questions below
		// would answer about an empty manifest: the decode refusal already names the cause
		// (a renamed field names its new spelling, packdecl's renames.go), and "declares ZERO
		// contributions" beside it reports that one cause twice.
	case missingSkillsSource, missingFilesSource, missingBriefingSource:
		// Already diagnosed, precisely. `files` joins this arm for the identical reason
		// skills is here: a typo'd `from` leaves the pack's real tree UNCLAIMED, so question
		// 2 fires too — telling the author to "move them under skills/" content that is
		// already exactly where their manifest meant to point.
	// 1. DOES THIS PACK DO ANYTHING? Zero declared contributions AND nothing a reader picks
	//    up by convention. Both halves are required: the pack `pack init` scaffolds has no
	//    pack.json at all, and the jail's zero-ceremony merge still delivers its skills/ tree
	//    and its briefing/*.md (packload.GovernedSources' implicit broadcast) — so "declares
	//    nothing" alone would fail-lint the scaffold.
	case len(pack.Decl.Contributions()) == 0 && len(pack.Decl.Slots()) == 0 && len(claimed) == 0:
		msg := "pack declares nothing and ships nothing read by convention, so it " +
			"would do nothing in a jail. Add an entry to its manifest (pack.toml or pack.json) " +
			"(`yolo pack --help` lists the kinds), or ship a skills/ tree or prose under " +
			"briefing/, which a jail reads with no manifest at all"
		if len(unclaimed) > 0 {
			// Name what it DID stage. "Does nothing" is hard to believe while looking at a
			// directory full of files, and the files are the evidence for the claim.
			msg += " (staged, and read by nothing: " + strings.Join(sampleOf(unclaimed, 3), ", ") + ")"
		}
		if roots := rootInstructionFiles(res.Staged); len(roots) > 0 {
			// The likeliest reason a pack reaches this line since the move: its prose is a root
			// AGENTS.md, which is the repository's and never shipped (P1). Said here as well as
			// in the info lines, because this is the line the author reads first.
			msg += " (" + strings.Join(roots, ", ") + " is not shipped: a repository's own agent " +
				"instructions — move shipped prose under briefing/)"
		}
		problems = append(problems, msg)

	// 2. DOES IT STAGE CONTENT NOTHING READS? The old rule NARROWED to the case it was
	//    actually about: files that really would be read by nothing. It fires only when NOT
	//    ONE staged content file is claimed — by a contribution's source or by a
	//    conventionally-read location — because a pack whose content mostly lands correctly
	//    does not need a linter nitpicking a stray file, and a per-file version would flag
	//    every stray note in a working tree.
	case len(claimed) == 0 && len(unclaimed) > 0:
		problems = append(problems, fmt.Sprintf(
			"pack stages %d file(s) nothing reads (%s) — no entry names those paths, "+
				"and none is in a conventionally-read location (skills/, briefing/*.md). Name them "+
				"with a `skills`/`files`/`briefing` entry, or move them under skills/",
			len(unclaimed), strings.Join(sampleOf(unclaimed, 3), ", ")))
	}
	// A skill dir without SKILL.md is invisible to every agent, which is the single
	// most likely authoring mistake and produces no error anywhere else.
	//
	// A WRAPPED PLUGIN is the one exception, and it has to be: a plugin dir is not a skill
	// dir — its skills live one level down and its manifest is what makes them loadable — so
	// the SKILL.md rule would reject every plugin wrapper, including the one
	// `pack init --from-plugin` just wrote. Recognized from the staged tree rather than
	// assumed, so a dir merely NAMED like a plugin still gets the rule. Through pack.Plugins()
	// so discovery scans the declared source dirs, matching what delivery will find.
	pluginDirs := map[string]bool{}
	for _, pl := range pack.Plugins() {
		pluginDirs[filepath.Base(pl.Dir)] = true
	}
	for _, root := range skillRoots {
		for _, d := range skillDirsMissingManifest(res.Staged, root) {
			if pluginDirs[d] {
				continue
			}
			problems = append(problems, root+"/"+d+" has no SKILL.md — agents will not see it")
		}
	}

	// Producer pairing, both directions, from the registrations alone (no producer body runs):
	// a registration no line declares fails lint; a declaration nothing registers warns.
	var pairingWarnings []string
	if len(manifestProblems) == 0 {
		sess, err := packload.NewBriefingSession(pack)
		if err != nil {
			problems = append(problems, err.Error())
		} else {
			pairingWarnings = packload.BriefingPairingWarnings(pack, sess)
			if sess != nil {
				sess.Close()
			}
		}
	}

	if len(problems) > 0 {
		for _, p := range problems {
			pr.Printf("[red]✗[/red] %s", p)
		}
		// The not-shipped lines print on failure too: a pack failing "does nothing" because its
		// prose is a root AGENTS.md needs exactly that line to know why.
		printUnshippedNotes(pr, notes)
		printLegacyLoopholeNotes(pr, pack)
		// And what the online checks found, which took the network to learn.
		printLines(pr, onlineLines)
		return 1
	}

	pr.Printf("[green]✓[/green] pack ok — %d file(s) stage", len(res.Staged))
	if note := res.SkippedNote(); note != "" {
		pr.Printf("[dim]%s[/dim]", richtext.Escape(note))
	}
	printPackDeliveries(pr, pack, skillSources, briefingSources)
	for _, w := range pairingWarnings {
		pr.Printf("[yellow]⚠[/yellow] %s", richtext.Escape(w))
	}
	printUnshippedNotes(pr, notes)
	printLegacyLoopholeNotes(pr, pack)
	// A PATCHED EXTENSION NO LIST ENTRY NAMES (docs/reference/pi-extensions.md §8.2, PPX-D10): a
	// warning, not a failure — the tree is built and mounted, and no agent loads it. And one a list
	// loads twice, from its tree and from a remote entry of the same name (PPX-D34): a warning too,
	// since the agent still starts.
	for _, w := range packload.LintPatchedTrees(pack, withShippedSlots(pack)) {
		pr.Printf("[yellow]⚠[/yellow] %s", richtext.Escape(w))
	}
	for _, w := range packload.LintDuplicateLoads(pack) {
		pr.Printf("[yellow]⚠[/yellow] %s", richtext.Escape(w))
	}
	// `skills_tier = "namespaced"` now decides one thing: that a WRAPPED PLUGIN is delivered whole
	// (docs/reference/pack-system.md PN-D9). On a pack that wraps none it changes nothing.
	if pack.Decl != nil && pack.Decl.WantsNamespacedSkills() {
		if plugins, _ := pack.HonoredPlugins(); len(plugins) == 0 {
			pr.Printf("[yellow]⚠[/yellow] %s", richtext.Escape("skills_tier = \"namespaced\" changes "+
				"nothing here: it only delivers a wrapped plugin whole, and this pack wraps none. "+
				"Its skills are named by the namespace its user's config gives it "+
				"(`<namespace>-<skill>`, or bare), so remove the key"))
		}
	}
	// A patch branch named by a relative or git+file:// locator, which no one installing by URL can reach
	// (packlintlocalbranch.go, PF-D100).
	for _, w := range localPatchBranchWarnings(pack, lintRoot) {
		pr.Printf("[yellow]⚠[/yellow] %s", richtext.Escape(w))
	}
	// A program built from its pack's own tree whose source directory holds nothing (BG-D16).
	for _, w := range packdecl.PackTreeWarnings(pack.Decl.Contributions(), func(dir string) bool {
		return stagedUnder(res.Staged, dir)
	}) {
		pr.Printf("[yellow]⚠[/yellow] %s", richtext.Escape(w))
	}
	printExpectsNotes(pr, []*packload.Pack{pack})
	// A path-addressed `files` destination inside a folder a shipped pack keeps its state in: a
	// note, never a failure, naming that pack's agent slot when it has one (FS-D8,
	// docs/reference/pack-system.md#FS-D8).
	for _, f := range packload.ForeignParentDeliveries([]*packload.Pack{pack}, packload.Embedded()) {
		pr.Printf("[yellow]ℹ[/yellow] %s", richtext.Escape(f.LintNote()))
	}
	// A tree shipping skills/ for one agent: a note, lint's alone (docs/reference/pack-system.md, pi packages), since
	// giving skills to one agent is a choice and the route to every agent is the author's to take.
	for _, n := range packload.SkillsInTreeNotes([]*packload.Pack{pack}, withShippedSlots(pack)) {
		pr.Printf("[yellow]ℹ[/yellow] %s. %s", richtext.Escape(n.Msg), richtext.Escape(n.Fix))
	}
	printLines(pr, onlineLines)

	// Advice: a custom pack whose CONTENT contribution names an `into` an AGENT PACK already
	// declares is told what that line DOES, which is narrow. Under per-file governance
	// (docs/reference/pack-system.md#briefing-governance) the line routes the files it governs to that one path at
	// the host notch, and dropping it returns them to the broadcast — every destination the
	// selected packs declare. So dropping it WIDENS delivery. This advisory used to say the line
	// "adds nothing (drop it…)", which was backwards in the direction that matters (pack-system.md#briefing-lint-listing): an
	// author following it sent prose meant for one agent to all of them.
	//
	// DERIVED FROM THE PACKS, never a literal list. It was a literal until 2026-08-31, and
	// by then 5 of its 11 entries were wrong: it still named `.gemini/antigravity-cli/skills`
	// after agy moved to `.gemini/config/skills`, named `.opencode/AGENTS.md` and
	// `.opencode/skills` when opencode uses `.config/opencode/`, and named `.claude/AGENTS.md`
	// which no pack has ever declared. A stale entry does not merely fail to advise — it
	// advises WRONGLY.
	//
	// A DESTINATION (`agent` set) is not advised on: it sources nothing (P5), so it has no
	// delivery to widen or narrow.
	for i, c := range pack.Decl.Contributions() {
		if (c.Kind != packdecl.KindBriefing && c.Kind != packdecl.KindSkills) || c.Agent != "" {
			continue
		}
		owner, owned := agentPackDest(c.Kind, c.Into, pack.Name)
		if !owned {
			continue
		}
		pr.Printf("[yellow]ℹ[/yellow] contributes[%d]: %s into %q is already declared by the %s "+
			"pack. This line sends %s to that one path at `yolo host apply` (in a jail, every "+
			"agent receives it either way). Dropping it WIDENS that delivery, to every agent the "+
			"selected packs provide. Keep it if you need "+
			"that path when %s is NOT selected; to reach %s and NOTHING ELSE, replace `into` "+
			"with `agents: [\"%s\"]`",
			i, c.Kind, c.Into, owner, governedDescription(c), owner, owner, owner)
	}

	// The footprint: what this pack CLAIMS on the environment. An author who never
	// launches a jail still sees, at lint time, exactly what the manifest declares —
	// the same view `yolo pack footprint` gives, computed from this pack alone.
	printPackFootprint(pr, pack)
	return 0
}

// overlayProblems is every problem the render's overlay collector (packoverlay.Collect, which
// the jail boot and `yolo host apply` both run and treat as fatal) reports for this one pack:
// a config-overlay body manifest.DecodeOverlay refuses, a posture overlay
// manifest.DecodePostureOverlay refuses, an unparseable target, a malformed config-list.
//
// THE COLLECTOR ITSELF, never a second copy of its rules. Lint used to check an overlay for
// packdecl's shape alone, so a body carrying only `defaults` printed "✓ pack ok" and a claim
// line saying it contributes keys, then contributed nothing at the next apply
// (found by a 2026-09-19 host-apply measurement) — and that overlay is the remedy yolo's own loss
// message tells a user to write.
//
// At BOTH postures, because lint knows no notch: the collector decodes every posture's
// overlays but leaves one malformed-entry report at the selected posture to the posture fold,
// so one run alone could miss it. No profile table, because the profile gate sits after the
// body decode, so every body is decoded whatever is active. Orphans are dropped: from a
// one-pack view an overlay on another pack's surface has no owner, which the render reports
// as inert rather than as a problem, and which owner a launch selects is not lint's to know.
func overlayProblems(p *packload.Pack) []string {
	var out []string
	seen := map[string]bool{}
	for _, autonomy := range []bool{false, true} {
		for _, prob := range packoverlay.Collect([]*packload.Pack{p}, autonomy, nil).Problems {
			if !seen[prob] {
				seen[prob] = true
				out = append(out, prob)
			}
		}
	}
	return out
}

// printExpectsNotes warns about each addressed `files` tree of `packs` that lands in a slot whose
// `expects` it misses (packload.ExpectsNotes; docs/reference/pack-system.md PR-D4). A warning,
// never a failure: the tree still lands and is still registered.
//
// ONE pack is read against the slots the packs yolo ships declare, as reportShippedSurfaceClash
// reads them: a content pack addresses an agent whose slot is in another pack, and which packs a
// launch selects is not a single-pack view's to know.
func printExpectsNotes(pr richtext.Printer, packs []*packload.Pack) {
	set := packs
	if len(packs) == 1 {
		set = withShippedSlots(packs[0])
	}
	for _, n := range packload.ExpectsNotes(packs, set) {
		pr.Printf("[yellow]⚠[/yellow] %s. %s", richtext.Escape(n.Msg), richtext.Escape(n.Fix))
	}
}

// withShippedSlots is the set a single-pack view reads one pack's addressed trees against: the
// pack, and every pack yolo ships but one of its name, where the slots it addresses are declared.
func withShippedSlots(pack *packload.Pack) []*packload.Pack {
	set := []*packload.Pack{pack}
	for _, shipped := range packload.Embedded() {
		if shipped.Name != pack.Name {
			set = append(set, shipped)
		}
	}
	return set
}

// printPackFootprint prints one pack's declared claims, flagging the ones a human
// should review (machine-scope state, a host read, an installer URL). Shared by
// `pack lint` and `pack footprint` so their output does not drift.
func printPackFootprint(pr richtext.Printer, p *packload.Pack) {
	fp := packload.FootprintOf(p)
	if len(fp.Claims) == 0 {
		return
	}
	pr.Printf("[dim]declares %d claim(s):[/dim]", len(fp.Claims))
	printClaimLines(pr, fp.Claims)
	reportShippedSurfaceClash(pr, p)
}

// printClaimLines renders one claim per line, with the review marker.
//
// ONE function, called by both `pack lint` (printPackFootprint) and `pack footprint`
// (reportFootprint), because until now the two INLINED the same loop under a comment
// claiming they were shared "so their output does not drift" — which made the claim false
// in the one place it was written down, and meant a new marker had to be added twice or the
// two commands would diverge. It is now shared in fact.
func printClaimLines(pr richtext.Printer, claims []packload.Claim) {
	for _, c := range claims {
		// TWO markers, not one, because ReviewWorthy is a single boolean carrying two very
		// different propositions since the `loophole` kind: "yolo will read a file of yours"
		// and "yolo will execute this argv on your machine". A reader scanning a dozen
		// identically-flagged lines should not have to notice which is which.
		flag := ""
		switch {
		case c.RunsHostCode:
			flag = " [bold red]⚠ RUNS CODE ON YOUR MACHINE[/bold red]"
		case c.ReviewWorthy:
			flag = " [yellow]⚠ review[/yellow]"
		}
		detail := ""
		if c.Detail != "" {
			detail = "  [dim]" + c.Detail + "[/dim]"
		}
		pr.Printf("  [cyan]%-14s[/cyan] %s%s%s", string(c.Kind), c.Target, detail, flag)
	}
}

// reportShippedSurfaceClash warns when the pack under inspection declares a `config`
// surface one of the packs yolo SHIPS already owns.
//
// It exists because the single-pack views (`pack lint`, `pack footprint <dir>`) cannot see
// a cross-pack collision by construction — they hold one pack — and this particular clash
// is REFUSED at launch and at `yolo host apply`. Without this line an author's pack lints
// clean and then fails to boot, which is the worst possible place to learn it: the check
// that exists to be run before configuring a pack would be the one check that misses.
//
// Reads the not-selection-gated embedded set on purpose (the same argument
// packoverlay.shippedOwnerOf makes): the point is to see a pack the author has not
// selected, since that is exactly who they are about to collide with.
//
// A WARNING, not a lint failure, and the distinction is real: whether the two packs are
// ever selected TOGETHER is a config question this command cannot answer. Refusal belongs
// where the pack set is known.
func reportShippedSurfaceClash(pr richtext.Printer, p *packload.Pack) {
	mine, _ := p.Surfaces()
	if len(mine) == 0 {
		return
	}
	for _, shipped := range packload.Embedded() {
		if shipped.Name == p.Name {
			continue // linting a copy of a shipped pack is not a clash with itself
		}
		theirs, _ := shipped.Surfaces()
		for _, s := range theirs {
			for _, m := range mine {
				if m.Key() != s.Key() {
					continue
				}
				id := m.Key().String()
				pr.Printf("[yellow]⚠ %s is already owned by the `%s` pack yolo ships[/yellow] "+
					"[dim]— selecting both is REFUSED at launch and by `yolo host apply` "+
					"(a config file has one owner). Use `config-overlay` to add keys "+
					"instead:[/dim]", id, shipped.Name)
				pr.Printf("[dim]    [[overlay]][/dim]")
				pr.Printf("[dim]    surface = \"%s\"[/dim]", id)
				pr.Printf("[dim]    set.<key> = <value>[/dim]")
			}
		}
	}
}

// packNonContentFiles are the staged ROOT-level names that are not pack CONTENT: yolo reads
// the first two itself (pack.toml and pack.json are the manifest, derive.lua is the surface producer
// entrypoint/packsurfaces.go runs), and a human reads the rest — they are the repo-hygiene
// files `pack init` scaffolds and any real pack carries.
//
// They are excluded from "stages files nothing reads" because a config-only pack with a
// README is a legitimate shape, and flagging its README would make the replacement check
// noise for exactly the packs the rule it replaced wrongly rejected. Root-level only: a
// README INSIDE a skills dir is content, and is claimed by that dir anyway.
//
// A root AGENTS.md, CLAUDE.md or GEMINI.md is ALSO not content, and is tested through
// packdecl.RepositoryInstructionFile rather than listed here, so the names have one authority.
// It is the repository's own agent instructions (docs/reference/pack-system.md#briefing-p1): not shipping it
// is correct for a repository pack, so it draws an INFO line (unshippedNotes), never "nothing
// reads this" — something does read it, just not yolo.
var packNonContentFiles = map[string]bool{
	"pack.toml": true, "pack.json": true, "pack.jsonc": true, "derive.lua": true,
	"README.md": true, "LICENSE": true, "LICENSE.md": true, "CHANGELOG.md": true,
	".gitignore": true, ".gitattributes": true,
}

// isNonContentRootFile reports whether a staged pack-relative path is a root-level file that is
// not pack content (packNonContentFiles, or a repository instruction file).
func isNonContentRootFile(staged string) bool {
	if strings.Contains(staged, "/") {
		return false
	}
	return packNonContentFiles[staged] || packdecl.RepositoryInstructionFile(staged)
}

// stagedContent splits a pack's staged files into the ones some reader would pick up
// (CLAIMED — named by a contribution's source, or sitting in a conventionally-read
// location) and the ones nothing reads (UNCLAIMED). Non-content files (the manifest, the
// derive script, repo hygiene, the repository's own instruction files) are in neither.
//
// It answers the question `pack lint`'s old "neither a skills/ dir nor an AGENTS.md" rule
// was reaching for and got wrong. The difference is that this asks about the CLAIMS a pack
// makes rather than about two hardcoded paths, so a `files` tree, a non-conventional
// `skills` source and a declared `briefing` all count as read — which they are.
//
// delivered is every source the governance predicate says this pack delivers — the skills
// dirs and the briefing files, implicit ones included (packload.GovernedSources) — passed in
// because the caller already computed it and the two must agree: a pack whose content the
// linter reads from one place and counts as claimed in another is the same silent-ignore bug
// in a new place. That is also why no briefing convention is listed here any more. This used
// to append packdecl's retired default-briefing-file list (a root AGENTS.md), and before that
// a hardcoded {"AGENTS.md", "CLAUDE.md"} that went on counting CLAUDE.md as claimed after every
// reader had stopped; the predicate is the one list, so it cannot drift from what a jail reads.
func stagedContent(staged []string, pack *packload.Pack, delivered []string) (claimed, unclaimed []string) {
	// Every pack-relative path a reader looks at. Dirs and single files both.
	sources := append([]string{}, delivered...)
	for _, c := range pack.Decl.Contributions() {
		switch c.Kind {
		// KindLoophole is here for the same reason as `files`: its `from` names a
		// DIRECTORY of content a reader picks up — internal/loopholes loads
		// <from>/loophole.toml (or the legacy manifest.jsonc), and everything the manifest references ({loophole_dir}/x)
		// resolves inside that dir. Omitted, `pack lint` rejected every pack whose only
		// contribution is a loophole ("stages N file(s) nothing reads", naming the manifest
		// the whole pack exists to deliver), which is the accepted-and-ignored shape this
		// check was rewritten to stop producing.
		//
		// KindBriefing is NOT here: its delivered files are in `delivered`, and a declared
		// `from` that delivers nothing (absent, blank) is not "claimed" by being named.
		case packdecl.KindFiles, packdecl.KindLoophole:
			if c.From != "" {
				sources = append(sources, packdecl.StagedSourcePath(c.From))
			}
			if c.Provenance != "" {
				sources = append(sources, c.Provenance)
			}
		case packdecl.KindProgram:
			// A program built from its pack's own tree (packtree.go): its `from` directory is the
			// source its build reads, so that content is shipped for a reason, not unread.
			if c.Via == packdecl.ViaPack && c.From != "" {
				sources = append(sources, packdecl.StagedSourcePath(c.From))
			}
		}
		// A PATCHED fork's or extension's series directory is read by every check and advance
		// (packsrc.ReadSeries), so it is content the pack ships, never content nothing reads.
		if c.Patches != "" && (c.IsPatchedFork() || c.IsPatchedExtension()) {
			sources = append(sources, c.Patches)
		}
	}

	for _, s := range staged {
		if isNonContentRootFile(s) {
			continue
		}
		if stagedPathClaimed(s, sources) {
			claimed = append(claimed, s)
			continue
		}
		unclaimed = append(unclaimed, s)
	}
	return claimed, unclaimed
}

// deliveryNote is one conventional-looking staged path lint will NOT ship, and why
// (docs/reference/pack-system.md#briefing-lint-listing, #briefing-p6). Info, never a failure.
type deliveryNote struct{ rel, why string }

// The two lint-listing reasons (pack-system.md#briefing-lint-listing), verbatim from the retired
// design so the author reads the rule, not a paraphrase.
const (
	notShippedRepositoryFile = "not shipped: this is the repository's own agent instructions — " +
		"ship prose under briefing/"
	notReadInBriefingDir = "not read: briefing/ is read one level deep, *.md only"
)

// rootInstructionFiles is the root-level repository instruction files a pack staged, in
// packdecl's name order.
func rootInstructionFiles(staged []string) []string {
	have := map[string]bool{}
	for _, s := range staged {
		have[s] = true
	}
	var out []string
	for _, n := range packdecl.RepositoryInstructionFileNames() {
		if have[n] {
			out = append(out, n)
		}
	}
	return out
}

// unshippedNotes names every conventional-looking staged file the pack will not ship: a root
// AGENTS.md/CLAUDE.md/GEMINI.md (the repository's, P1), and anything inside briefing/ that the
// convention does not read — a subdirectory (named once) or a non-*.md file. A path a declared
// `from` names IS delivered, so it is never named here; delivered is the governance predicate's
// briefing Rels.
//
// A reserved name INSIDE briefing/ (briefing/AGENTS.md) is not named here: LoadDir refuses it,
// fatally, with the move (OQ-PB2).
func unshippedNotes(staged, delivered []string) []deliveryNote {
	var notes []deliveryNote
	for _, n := range rootInstructionFiles(staged) {
		notes = append(notes, deliveryNote{n, notShippedRepositoryFile})
	}
	isDelivered := map[string]bool{}
	for _, d := range delivered {
		isDelivered[d] = true
	}
	prefix := packdecl.DefaultBriefingDir + "/"
	subdirUnread := map[string]bool{}
	var subdirs []string
	for _, s := range staged {
		rest, ok := strings.CutPrefix(s, prefix)
		if !ok || isDelivered[s] {
			continue
		}
		if sub, _, nested := strings.Cut(rest, "/"); nested {
			if !subdirUnread[sub] {
				subdirUnread[sub] = true
				subdirs = append(subdirs, prefix+sub+"/")
			}
			continue
		}
		if !packdecl.ConventionalBriefingFile(s) {
			notes = append(notes, deliveryNote{s, notReadInBriefingDir})
		}
	}
	for _, d := range subdirs {
		notes = append(notes, deliveryNote{d, notReadInBriefingDir})
	}
	return notes
}

// printUnshippedNotes prints unshippedNotes, one info line each.
func printUnshippedNotes(pr richtext.Printer, notes []deliveryNote) {
	for _, n := range notes {
		pr.Printf("[yellow]ℹ[/yellow] %s: %s", n.rel, n.why)
	}
}

// printLegacyLoopholeNotes prints, one info line each, what a legacy loophole manifest says
// through the legacy window (LC-D10): keys that still read, so lint passes them, but that
// loophole.toml spells differently or not at all.
func printLegacyLoopholeNotes(pr richtext.Printer, p *packload.Pack) {
	for _, n := range p.LoopholeLegacyNotes() {
		pr.Printf("[yellow]ℹ[/yellow] %s", richtext.Escape(n))
	}
}

// printPackDeliveries is lint's delivery listing (docs/reference/pack-system.md#briefing-lint-listing, #briefing-p6): every
// `briefing` file and `skills` tree this pack delivers, where each one goes, and which are the
// IMPLICIT broadcast — the deliveries no line of the manifest names, and so the ones an author
// cannot see by reading it.
//
// Built from the governance predicate the three notches read (the caller passes its answers),
// and deliberately NOT from packload.FootprintOf: the footprint feeds Collisions and the launch
// banners, so an implicit claim added there would change launch output.
//
// What lint cannot see is the selected pack set — it takes one pack and no config — so a
// broadcast says "every agent", and the resolved list is `yolo host apply`'s and the launch
// banner's to print.
func printPackDeliveries(pr richtext.Printer, p *packload.Pack, skills, briefing []packload.GovernedSource) {
	if len(skills)+len(briefing) == 0 && len(packload.BriefingProducers(p)) == 0 {
		return
	}
	// The declaration index of each governor, by SourceKey, so a declared delivery names the
	// line that routes it. First wins, matching the governance fallback for a repeat.
	index := map[packdecl.Kind]map[string]int{}
	for i, c := range p.Decl.Contributions() {
		if c.Agent != "" {
			continue
		}
		if index[c.Kind] == nil {
			index[c.Kind] = map[string]int{}
		}
		if _, seen := index[c.Kind][c.SourceKey()]; !seen {
			index[c.Kind][c.SourceKey()] = i
		}
	}
	pr.Printf("[dim]delivers:[/dim]")
	line := func(src packload.GovernedSource) {
		rel := src.Rel
		if src.By.Kind == packdecl.KindSkills {
			rel += "/"
		}
		where := deliveryAudience(src.By, src.Implicit)
		if !src.Implicit {
			if i, ok := index[src.By.Kind][src.By.SourceKey()]; ok {
				where += fmt.Sprintf("  [dim](contributes[%d])[/dim]", i)
			}
		}
		where += describesGate(src)
		pr.Printf("  [cyan]%-14s[/cyan] %s → %s", string(src.By.Kind), rel, where)
	}
	for _, src := range briefing {
		line(src)
	}
	// Computed producers, listed from the DECLARATION alone: lint never invokes a producer body.
	for _, line := range briefingProducerLines(p) {
		pr.Printf("  [cyan]%-14s[/cyan] %s", string(packdecl.KindBriefing), richtext.Escape(line))
	}
	for _, src := range skills {
		line(src)
	}
}

// deliveryAudience is where one governing contribution sends what it governs, for the listing.
func deliveryAudience(c packdecl.Contribution, implicit bool) string {
	switch {
	case implicit:
		return "every agent (implicit broadcast)"
	case c.Into != "":
		return c.Into
	case len(c.To) > 0:
		return strings.Join(c.To, ", ")
	case len(c.Agents) > 0:
		return strings.Join(c.Agents, ", ")
	}
	return "every agent (declared broadcast)"
}

// describesGate is the listing's note for a source whose governor declares `describes`
// (docs/design/boundary-broker.md BB-D69), "" for one that declares none: the kinds the prose is
// delivered only beside, and what the host does with it.
//
// Lint takes no config and no pack set, so it has no per-contribution census (hostDelivery) and
// asks the host composer's predicate with none (entrypoint.HostWithheldKinds over a nil
// HostDelivery, the per-kind answer). That settles a kind no host verb delivers in any shape
// ("not at the host"). For a kind whose host answer depends on the contribution
// (hostDecidesPerContribution: a loophole with or without a doorway, an env var a jail-only daemon
// serves or not) it cannot, so it says what the answer turns on and leaves it to `yolo host
// apply`, whose notch line names the file when it is withheld.
func describesGate(src packload.GovernedSource) string {
	if len(src.By.Describes) == 0 {
		return ""
	}
	names := make([]string, len(src.By.Describes))
	for i, k := range src.By.Describes {
		names[i] = string(k)
	}
	note := "only where " + strings.Join(names, ", ") + " " +
		plural(len(names), "applies", "apply")
	if withheld := entrypoint.HostWithheldKinds(nil, "", src); len(withheld) > 0 {
		note += " — not at the host"
	} else {
		fields := render.HostFields()
		var depends []string
		for _, k := range src.By.Describes {
			if hostDecidesPerContribution(fields, k) && !slices.Contains(depends, string(k)) {
				depends = append(depends, string(k))
			}
		}
		if len(depends) > 0 {
			note += " — at the host, only if `yolo host --` delivers this pack's " +
				strings.Join(depends, ", ")
		}
	}
	return "  [dim](" + richtext.Escape(note) + ")[/dim]"
}

// governedDescription names what one content contribution governs, in the advisory's words.
func governedDescription(c packdecl.Contribution) string {
	key := c.SourceKey()
	switch {
	case c.Kind == packdecl.KindBriefing && key == "":
		return "every " + packdecl.DefaultBriefingDir + "/*.md no other entry names"
	case c.Kind == packdecl.KindSkills:
		return strings.TrimSuffix(key, "/") + "/"
	}
	return key
}

// stagedPathClaimed reports whether one staged path is the source itself or lives under it.
func stagedPathClaimed(staged string, sources []string) bool {
	for _, src := range sources {
		src = strings.TrimSuffix(filepath.ToSlash(path.Clean(src)), "/")
		if staged == src || strings.HasPrefix(staged, src+"/") {
			return true
		}
	}
	return false
}

// sampleOf returns at most n items, with a "+N more" tail when it truncated — so a lint
// message naming the offending files stays one line for a pack that staged fifty of them.
func sampleOf(items []string, n int) []string {
	if len(items) <= n {
		return items
	}
	return append(append([]string{}, items[:n]...),
		fmt.Sprintf("+%d more", len(items)-n))
}

// stagedAtOrUnder reports whether the pack staged anything AT the pack-relative path `src`
// or under it. The `files` half of "did this contribution's declared source stage
// anything", where `from` may name a single file as legitimately as a directory.
//
// Through stagedPathClaimed so the at-or-under rule has ONE definition: the unclaimed-content
// check already had to answer the same question from the other direction, and two spellings
// of "is this path covered by that source" is exactly the drift the `from` resolvers were
// unified to end.
func stagedAtOrUnder(staged []string, src string) bool {
	for _, s := range staged {
		if stagedPathClaimed(s, []string{src}) {
			return true
		}
	}
	return false
}

// manifestUndecoded reports whether one of a pack's manifest problems is the manifest failing
// to decode at all — packdecl.Decode's "<pack.json>: <decode error>", which packload prefixes with
// "pack <name>: " — rather than a problem with a manifest that decoded.
//
// A pack.toml refusal is LOCATED ("pack.toml:3:1 (files[0]): …") whether the manifest failed to
// decode or decoded with a validation problem, so its text cannot tell the two apart. The decl
// can: a manifest that decoded carries its reader's Origin, and one that did not is the empty
// Manifest packload substitutes. So a problem naming pack.toml beside a decl with no origin is
// the decode failure.
func manifestUndecoded(problems []string, decl *packdecl.Manifest) bool {
	undecodedTOML := decl == nil || decl.Origin.Format == 0
	for _, p := range problems {
		if strings.Contains(p, ": "+packdecl.ManifestName+": ") {
			return true
		}
		if undecodedTOML && strings.Contains(p, ": "+packdecl.ManifestTOMLName+":") {
			return true
		}
	}
	return false
}

// stagedUnder reports whether any staged path lives under the pack-relative dir `root`.
// Used by lint to ask "did this contribution's declared source stage anything", which is a
// question about the DECLARED dir rather than the conventional one.
func stagedUnder(staged []string, root string) bool {
	prefix := strings.TrimSuffix(filepath.ToSlash(root), "/") + "/"
	for _, s := range staged {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// skillDirsMissingManifest returns the <root>/<dir> names that staged files but no
// SKILL.md, for one skills source dir. Sorted, deduped.
//
// root is a parameter rather than the constant "skills/" it used to be, because a `skills`
// contribution's `from` decides where the skills live: linting the conventional dir for a
// pack that delivers from `my-skills/` would check a tree nothing reads and pass every
// missing SKILL.md in the tree that IS read.
func skillDirsMissingManifest(staged []string, root string) []string {
	prefix := strings.TrimSuffix(filepath.ToSlash(root), "/") + "/"
	hasManifest := map[string]bool{}
	seen := map[string]bool{}
	var order []string
	for _, s := range staged {
		rest, ok := strings.CutPrefix(s, prefix)
		if !ok {
			continue
		}
		dir, _, nested := strings.Cut(rest, "/")
		if !nested {
			continue // a loose file directly under skills/
		}
		if !seen[dir] {
			seen[dir] = true
			order = append(order, dir)
		}
		if strings.HasSuffix(s, "/SKILL.md") && strings.Count(rest, "/") == 1 {
			hasManifest[dir] = true
		}
	}
	var out []string
	for _, d := range order {
		if !hasManifest[d] {
			out = append(out, d)
		}
	}
	return out
}

type packLsEntryJSON struct {
	Name          string               `json:"name"`
	Kind          string               `json:"kind"`
	Source        string               `json:"source"`
	Namespace     string               `json:"namespace,omitempty"`
	ByDefault     bool                 `json:"by_default,omitempty"`
	Only          []string             `json:"only,omitempty"`
	Exclude       []string             `json:"exclude,omitempty"`
	CaptureBuilds []captureBuildStatus `json:"capture_builds,omitempty"`
}

type packLsJSON struct {
	Packs         []packLsEntryJSON    `json:"packs"`
	CaptureBuilds []captureBuildStatus `json:"capture_builds"`
}

// packLs lists the configured packs. Reads USER scope only, like LoadPacks.
func packLs(args []string, out, errw io.Writer, color bool) int {
	var asJSON bool
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		default:
			fmt.Fprintf(errw, "yolo pack ls: unexpected argument %q — it takes no argument (only --json), and covers "+
				"every configured pack (see `yolo pack --help`)\n", a)
			return 2
		}
	}
	entries, err := config.LoadPacks(func(msg string) {
		fmt.Fprintf(errw, "Warning: %s\n", msg)
	})
	if err != nil {
		fmt.Fprintf(errw, "yolo pack ls: %v\n", err)
		return 1
	}
	builds := collectCaptureBuildStatuses()
	buildsByPack := make(map[string][]captureBuildStatus, len(builds))
	for _, b := range builds {
		buildsByPack[b.Pack] = append(buildsByPack[b.Pack], b)
	}
	if asJSON {
		payload := packLsJSON{
			Packs:         make([]packLsEntryJSON, 0, len(entries)),
			CaptureBuilds: builds,
		}
		if payload.CaptureBuilds == nil {
			payload.CaptureBuilds = []captureBuildStatus{}
		}
		for _, e := range entries {
			kind := "git"
			switch {
			case e.Embedded():
				kind = "builtin"
			case e.IsLocal():
				kind = "local"
			}
			source := e.Source
			if e.Embedded() {
				source = "(ships with yolo)"
			}
			if e.ByDefault {
				source = "(ships with yolo; selected by default)"
			}
			payload.Packs = append(payload.Packs, packLsEntryJSON{
				Name:          e.Name,
				Kind:          kind,
				Source:        source,
				Namespace:     e.Namespace,
				ByDefault:     e.ByDefault,
				Only:          e.Only,
				Exclude:       e.Exclude,
				CaptureBuilds: buildsByPack[e.Name],
			})
		}
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			fmt.Fprintf(errw, "yolo pack ls: %v\n", err)
			return 1
		}
		fmt.Fprintln(out, string(data))
		return 0
	}
	pr := richtext.Printer{W: out, Color: color}
	if len(config.WithoutSelectedByDefault(entries)) == 0 {
		pr.Printf("[dim]No packs configured. Select one with `yolo pack add <name>` " +
			"(your user config; user scope only).[/dim]")
		if len(entries) == 0 {
			return 0
		}
	}
	pr.Printf("[bold]%-20s %-8s %s[/bold]", "NAME", "KIND", "SOURCE")
	for _, e := range entries {
		// KIND is the pack's ORIGIN, which is the one thing that decides whether its
		// host-access declarations are honored — so it is the column worth showing.
		kind := "git"
		switch {
		case e.Embedded():
			kind = "builtin"
		case e.IsLocal():
			kind = "local"
		}
		source := e.Source
		if e.Embedded() {
			// "embedded:claude" is a synthetic marker, not an address; printing it in a
			// SOURCE column would invite someone to copy it as one.
			source = "(ships with yolo)"
		}
		if e.ByDefault {
			// No config line names it (PD-13), so the row says why it is listed.
			source = "(ships with yolo; selected by default)"
		}
		pr.Printf("%-20s %-8s %s", e.Name, kind, source)
		// The word its skills are delivered under (docs/reference/pack-system.md#pack-namespace).
		if e.Namespace != "" {
			pr.Printf("  [dim]namespace: %s[/dim]", e.Namespace)
		}
		if len(e.Only) > 0 || len(e.Exclude) > 0 {
			pr.Printf("  [dim]only: %v  exclude: %v[/dim]", e.Only, e.Exclude)
		}
		for _, b := range buildsByPack[e.Name] {
			pr.Printf("  %s", formatCaptureBuildHuman(b))
			if line := formatCaptureBuildLogLine(b); line != "" {
				pr.Printf("    %s", line)
			}
		}
	}
	return 0
}

// packExplain reports all authored tuples for a handle, using read-only plans
// for the launch's selected content and filters.
func packExplain(args []string, out, errw io.Writer, color bool) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "yolo pack explain: need a pack name (see `yolo pack ls`)")
		return 1
	}
	name := args[0]
	entries, problems, err := config.LoadPackEntries()
	if filepath.Base(paths.UserConfigDisplayPath()) == paths.UserConfigTOMLName && len(problems) > 0 {
		fmt.Fprintf(errw, "yolo pack explain: %s; run yolo config check, then repair the indexed entry with yolo config set\n", strings.Join(problems, "; "))
		return 1
	}
	if err != nil {
		fmt.Fprintf(errw, "yolo pack explain: %v\n", err)
		return 1
	}
	var entry *config.PackEntry
	var matched []indexedPackEntry
	modern := false
	for i := range entries {
		if entries[i].Name != name {
			continue
		}
		if entry == nil {
			entry = &entries[i]
		}
		matched = append(matched, indexedPackEntry{Index: i, Entry: entries[i]})
		modern = modern || entries[i].Skills != nil || entries[i].Subdir != ""
	}
	if entry == nil {
		fmt.Fprintf(errw, "yolo pack explain: no configured pack named %q "+
			"(see `yolo pack ls`)\n", name)
		return 1
	}
	if modern || len(matched) > 1 {
		return explainPackEntries(matched, out, errw, color)
	}
	return explainWholePack(*entry, out, errw, color, false)
}

func explainWholePack(entry config.PackEntry, out, errw io.Writer, color, grouped bool) int {
	// THROUGH THE ONE RESOLVER (config.ResolvePack), the launch's: whatever the entry's origin,
	// inspected by the launch's own rules without creating a staged copy.
	// This used to stage only a local pack, by trimming "file://" off its source, and refused an
	// embedded one ("its content is fixed, so there are no only/exclude filters to explain") and a
	// git one ("this build cannot fetch yet"). Both answers stopped being true: the resolver reads
	// a fetched pack from the store the way a launch does, and it applies an embedded entry's
	// filters, which every notch used to ignore.
	resolved, err := config.InspectPack(entry, config.ResolvePackSpec{})
	if err != nil {
		if !entry.Embedded() && (errors.Is(err, packsrc.ErrNotFetched) || errors.Is(err, packsrc.ErrNotCheckedOut) || errors.Is(err, packsrc.ErrDefaultRefUnavailable)) {
			fmt.Fprintln(out, "selection not yet verified; resolved at next launch")
			return 0
		}
		fmt.Fprintf(errw, "yolo pack explain: %v\n", err)
		return 1
	}
	res := resolved.Staged
	if res == nil {
		res, err = packstage.Check(packstage.Spec{Root: resolved.Pack.Root, Only: entry.Only, Exclude: entry.Exclude, FollowSymlinks: entry.IsLocal()})
		if err != nil {
			fmt.Fprintf(errw, "yolo pack explain: %v; repair the pack, then rerun yolo pack explain %s\n", err, entry.Name)
			return 1
		}
	}

	pr := richtext.Printer{W: out, Color: color}
	if grouped {
		switch {
		case entry.Embedded():
			pr.Printf("  inspected: shipped")
		case entry.IsLocal():
			pr.Printf("  inspected: local directory")
		default:
			pr.Printf("  inspected: cached commit %s", resolved.Commit)
		}
	}
	packload.ResolveSelectedSkillPayloads([]*packload.Pack{resolved.Pack}, packsrc.LaunchStore(paths.PacksDir()), packsrc.SkillResolveOptions{LockPath: packsrc.SkillsLockPath(paths.UserConfigPath())}, false)
	printSourcedSkillProjection(pr, []*packload.Pack{resolved.Pack})
	pr.Printf("[bold]%s[/bold] → %s", entry.Name, entry.Source)
	pr.Printf("[green]stages %d file(s)[/green]", len(res.Staged))
	for _, s := range res.Staged {
		pr.Printf("  [cyan]%s[/cyan]", s)
	}
	if len(res.Excluded) > 0 {
		// Reported, never silent: an unexpected entry here is the answer to
		// "why isn't my skill showing up?".
		pr.Printf("[yellow]filtered out %d file(s)[/yellow] [dim](only/exclude)[/dim]", len(res.Excluded))
		for _, s := range res.Excluded {
			pr.Printf("  [dim]%s[/dim]", s)
		}
	}
	// Each skill under the name agents see it by (docs/reference/pack-system.md#delivered-names).
	// A shipped pack's namespace is the user's shipped_skill_prefix (PN-D13), as
	// hostskills.PackLayer delivers it.
	if names := packload.SkillNames(resolved.Pack); len(names) > 0 {
		namespace := entry.Namespace
		if namespace == "" && entry.Embedded() {
			namespace = config.ShippedSkillPrefix()
		}
		ns := "bare"
		if namespace != "" {
			ns = "namespace " + namespace
		}
		pr.Printf("[green]delivers %d skill(s)[/green] [dim](%s)[/dim]", len(names), ns)
		for _, n := range names {
			pr.Printf("  [cyan]%s[/cyan]", packname.Delivered(namespace, n))
		}
	}
	return 0
}

// packFootprint prints what each pack CLAIMS on the environment, and the cross-pack
// collisions the one-writer rule forbids. With no argument it reports the embedded
// packs yolo ships. With an argument it reports ONE pack: an embedded name, or a
// local path / file:// source — which is staged, loaded, and reported so an author
// can see their own pack's claims (and any self-collision) before configuring it.
// A git source is not fetched here.
//
// The footprint is computed from each pack's contributes[] via
// packload.FootprintOf, dispatching on contribution kind.
//
// It took a --allow-exec flag until 2026-08-30, mirroring `pack lint`'s, because the two
// disagreeing was worse than either answer. Both are gone with the gate they served.
func packFootprint(args []string, out, errw io.Writer, color bool) int {
	pr := richtext.Printer{W: out, Color: color}

	arg, repoRoot, haveRepoRoot := "", "", false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--repo-root" || strings.HasPrefix(a, "--repo-root="):
			v, ok := repoRootArg(args, &i)
			if !ok {
				fmt.Fprintf(errw, "yolo pack footprint: --repo-root needs the repository directory it sits in: "+
					"`yolo pack footprint [--repo-root <repo-dir>] [pack|dir]` (see `yolo pack --help`)\n")
				return 2
			}
			repoRoot, haveRepoRoot = v, true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo pack footprint: unknown flag %s — it takes --repo-root <repo-dir> and a pack: "+
				"`yolo pack footprint [--repo-root <repo-dir>] [pack|dir]` (see `yolo pack --help`)\n", a)
			return 2
		default:
			arg = a
		}
	}

	if arg != "" {
		// A local path or file:// source → stage + load it, so footprint works on the
		// pack you are AUTHORING, not only the six yolo ships. This is the one command
		// that surfaces a same-into skills collision before boot does, so it must accept
		// a pack that is not yet configured.
		if isLocalPackArg(arg) {
			return packFootprintLocal(arg, repoRoot, pr, errw)
		}
		// Otherwise treat it as an embedded pack name, which has no directory a
		// --repo-root could bound.
		if haveRepoRoot {
			fmt.Fprintf(errw, "yolo pack footprint: --repo-root names the repository of a local pack directory, "+
				"and %q is not one. Pass the pack's directory, or drop --repo-root.\n", arg)
			return 2
		}
		var one []*packload.Pack
		for _, p := range packload.Embedded() {
			if p.Name == arg {
				one = append(one, p)
			}
		}
		if len(one) == 0 {
			fmt.Fprintf(errw, "yolo pack footprint: %q is neither a pack yolo ships nor a "+
				"local path or file:// source. Run `yolo pack ls` to list the packs, or pass a directory to "+
				"measure a pack you are authoring.\n", arg)
			return 1
		}
		return reportFootprint(one, pr)
	}
	if haveRepoRoot {
		fmt.Fprintf(errw, "yolo pack footprint: --repo-root %s needs a pack directory to read: "+
			"`yolo pack footprint --repo-root <repo-dir> <pack-dir>`\n", repoRoot)
		return 2
	}

	packs := packload.Embedded()
	if len(packs) == 0 {
		fmt.Fprintln(errw, "yolo pack footprint: this yolo build contains no packs. Pass a pack directory to measure one, or reinstall yolo.")
		return 1
	}
	return reportFootprint(packs, pr)
}

// isDir reports whether p exists and is a directory.
func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// isLocalPackArg reports whether a footprint/explain argument names a local pack
// (a file:// source or an existing directory) rather than an embedded pack name.
func isLocalPackArg(arg string) bool {
	if strings.HasPrefix(arg, "file://") {
		return true
	}
	// A bare name like "claude" is not a path; only treat it as local if it resolves
	// to an existing directory (covers "./my-pack", "../x", and absolute paths).
	if strings.ContainsAny(arg, "/.") {
		return isDir(strings.TrimPrefix(arg, "file://"))
	}
	return false
}

// repoRootArg reads the value of --repo-root at args[*i]: `--repo-root <dir>` takes the next
// argument (advancing *i), `--repo-root=<dir>` takes the text after the `=`. A missing value, or
// one that is itself a flag, is not a value (ok is false).
func repoRootArg(args []string, i *int) (string, bool) {
	if v, found := strings.CutPrefix(args[*i], "--repo-root="); found {
		return v, v != ""
	}
	if *i+1 >= len(args) || strings.HasPrefix(args[*i+1], "-") {
		return "", false
	}
	*i++
	return args[*i], true
}

// stageAuthoringPack stages the local pack directory root into staged for an authoring read
// (`pack lint`, `pack footprint`) with the same staging rules a launch applies. repoRoot is the
// explicit --repo-root boundary ("" when none was given). A pack whose manifest reads repo-relative
// sources needs that boundary: it is never searched for upward, so a missing one is refused by
// name, and a root outside it is refused (OQ-RSM2 Option A). Symlinks are never followed out of
// the repository (NC-D61).
func stageAuthoringPack(root, staged, repoRoot string) (*packstage.Result, error) {
	sources := packload.PlanRepoSourcesFromRoot(root)
	if repoRoot == "" {
		if len(sources) > 0 {
			return nil, fmt.Errorf("the pack reads repo-relative sources (%s) but names no repository: "+
				"pass --repo-root <repo-dir> (the repository the pack sits in). A pack is never searched upward for a .git directory",
				strings.Join(sources, ", "))
		}
		return packstage.Stage(packstage.Spec{Root: root, Dest: staged})
	}
	if err := checkRepoRootBoundary(root, repoRoot); err != nil {
		return nil, err
	}
	if abs, err := filepath.Abs(repoRoot); err == nil {
		repoRoot = abs
	}
	return packstage.Stage(packstage.Spec{
		Root: root, Dest: staged, RepoRoot: repoRoot, RepoSources: sources, FollowSymlinks: false,
	})
}

// checkRepoRootBoundary refuses a --repo-root that is not a directory, or a pack directory that does
// not resolve (through its symlinks) to a place inside it.
func checkRepoRootBoundary(root, repoRoot string) error {
	if !isDir(repoRoot) {
		return fmt.Errorf("--repo-root %s is not a directory", repoRoot)
	}
	// filepath.Rel needs both sides absolute: a relative --repo-root (".", "../..") would
	// otherwise fail Rel and read as "outside" even when the pack sits inside it.
	absRepo, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("--repo-root %s: %w", repoRoot, err)
	}
	repo, err := filepath.EvalSymlinks(absRepo)
	if err != nil {
		return fmt.Errorf("--repo-root %s: %w", repoRoot, err)
	}
	absPack, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("pack directory %s: %w", root, err)
	}
	pack, err := filepath.EvalSymlinks(absPack)
	if err != nil {
		return fmt.Errorf("pack directory %s: %w", root, err)
	}
	rel, err := filepath.Rel(repo, pack)
	if err != nil {
		return fmt.Errorf("cannot compare the pack directory %s with --repo-root %s: %w", root, repoRoot, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("the pack directory %s is outside --repo-root %s: a pack's repo-relative sources resolve only inside the repository it names", root, repoRoot)
	}
	return nil
}

// packFootprintLocal stages a local pack directory and prints its footprint. Uses
// the same packstage.Stage → packload.LoadDir path as boot, so the claims match
// what a jail would render. mayAccessHost=true so host-gated claims show up in the
// footprint (the origin gate is what decides whether they are HONORED, and footprint
// exists precisely to show what a pack WANTS before you trust it).
func packFootprintLocal(arg, repoRoot string, pr richtext.Printer, errw io.Writer) int {
	root := strings.TrimPrefix(arg, "file://")
	tmp, err := paths.MkdirTemp("yolo-pack-footprint-")
	if err != nil {
		fmt.Fprintf(errw, "yolo pack footprint: %v\n", err)
		return 1
	}
	defer os.RemoveAll(tmp)

	// <tmp>/<the pack's own directory name>, for the reason packLint stages that way: the
	// loaded pack's Root basename is packload.Pack.StagedSlug, and a temp dir's random
	// name there is a coherent-looking wrong one.
	absRoot := root
	if abs, aerr := filepath.Abs(root); aerr == nil {
		absRoot = abs
	}
	packDirName := filepath.Base(absRoot)
	if _, err := stageAuthoringPack(absRoot, filepath.Join(tmp, packDirName), repoRoot); err != nil {
		fmt.Fprintf(errw, "yolo pack footprint: %v\n", err)
		return 1
	}
	pack, problems := packload.LoadDirStaged(filepath.Join(tmp, packDirName), packDirName)
	if len(problems) > 0 {
		for _, p := range problems {
			pr.Printf("[red]✗[/red] %s", p)
		}
		return 1
	}
	// A PATH ON THIS MACHINE IS A LOCAL PACK, the origin a `file://` entry selecting it resolves to
	// (config.ResolvePack), so the footprint claims the host code a launch runs for it: a doorway's
	// host argv (packload.Pack.MayRunHostHalf; docs/reference/host-notch-services.md HS-D27).
	pack.Local = true
	return reportFootprint([]*packload.Pack{pack}, pr)
}

// reportFootprint prints the per-pack claims for a set of packs, then their
// cross-pack collisions and the review summary.
func reportFootprint(packs []*packload.Pack, pr richtext.Printer) int {
	packload.ResolveSelectedSkillPayloads(packs, packsrc.LaunchStore(paths.PacksDir()), packsrc.SkillResolveOptions{LockPath: packsrc.SkillsLockPath(paths.UserConfigPath())}, false)
	printSourcedSkillProjection(pr, packs)
	// The skills routes come from the SAME resolution the host composition and the jail's staging
	// read (packload.SkillRoutes), so a borrowed destination is printed where it is delivered.
	routes := packload.SkillRoutes(packs)
	for _, p := range packs {
		fp := packload.FootprintOf(p)
		if r, ok := routes[p.Name]; ok {
			fp.Claims = append(fp.Claims, packload.BorrowedSkillClaims(p.Name, r)...)
		}
		pr.Printf("[bold]%s[/bold]", p.Name)
		if len(fp.Claims) == 0 {
			pr.Printf("  [dim](no declared claims)[/dim]")
			continue
		}
		printClaimLines(pr, fp.Claims)
	}
	// A ONE-PACK report cannot see a cross-pack collision, and the most likely one — a
	// surface a shipped pack already owns — is refused at launch. So the single-pack case
	// checks against the packs yolo ships explicitly. The multi-pack case needs no such
	// help: Collisions below sees the whole set.
	if len(packs) == 1 {
		reportShippedSurfaceClash(pr, packs[0])
	}
	printExpectsNotes(pr, packs)

	// Cross-pack collisions across the reported set (the good-citizen check).
	cols := packload.Collisions(packs)
	if len(cols) > 0 {
		pr.Printf("")
		pr.Printf("[bold red]%d collision(s):[/bold red]", len(cols))
		for _, c := range cols {
			pr.Printf("  [red]%s %s[/red] — packs %s: %s",
				string(c.Kind), c.Target, strings.Join(c.Packs, ", "), c.Reason)
		}
		return 1
	}

	// Review summary — the claims a human should look at before trusting the set.
	rw := packload.ReviewWorthy(packs)
	if len(rw) > 0 {
		pr.Printf("")
		pr.Printf("[dim]%d claim(s) worth review: %s[/dim]", len(rw), reviewSummary(rw))
	}
	return 0
}

// reviewSummary renders the one-line "N claims worth review" tail: a compact
// count-by-kind so the reader sees the shape (1 machine-wide state, 1 host read,
// …) without re-listing every claim.
//
// A count-by-kind is the wrong unit for a HOST-EXECUTION claim — "1 loophole" is the least
// interesting true thing that can be said about a pack that runs a daemon as you — so those
// are counted separately and named for what they do, not for their kind. Everything else
// keeps the compact by-kind shape, which is right for reads.
func reviewSummary(claims []packload.Claim) string {
	byKind := map[string]int{}
	var order []string
	execs := 0
	for _, c := range claims {
		if c.RunsHostCode {
			execs++
			continue
		}
		k := string(c.Kind)
		if byKind[k] == 0 {
			order = append(order, k)
		}
		byKind[k]++
	}
	parts := make([]string, 0, len(order)+1)
	if execs > 0 {
		// FIRST, because it outranks every read in the list.
		parts = append(parts, fmt.Sprintf("%d RUNNING CODE ON YOUR MACHINE", execs))
	}
	for _, k := range order {
		parts = append(parts, fmt.Sprintf("%d %s", byKind[k], k))
	}
	return strings.Join(parts, ", ")
}

// packInstall fetches every configured pack and records what it resolved to (C5).
//
// OPTIONAL SINCE 2026-09-25: a launch fetches a never-fetched pack and refreshes a
// branch-following one hourly by itself (run.RefreshConfiguredPacks). What install adds
// is doing it NOW and for EVERY git pack — Force, so a tag or a pinned SHA is fetched
// too — plus the lockfile prune, which a launch never does. `update` is this plus the
// program refresh (packupdate.go).
//
// ONE CODE PATH WITH THE LAUNCH: the fetch, checkout, locks and lockfile record are
// packsrc.Store.Refresh's, so install and a concurrent launch serialise on the same
// per-mirror and lockfile flocks.
func packInstall(out, errw io.Writer, color bool) int {
	return packInstallPins(out, errw, color, false)
}

// packInstallStore is the pack store install and update fetch through. A var only so a test can hand it a git
// that answers for a host with no network; nothing in production assigns it.
var packInstallStore = func() *packsrc.Store { return &packsrc.Store{Dir: paths.PacksDir()} }

// packInstallPins is packInstall with the fork half's mode: repinForks re-resolves every fork's
// pin (`yolo pack update`), and without it install pins only a fork the lock does not pin yet for
// its declared source (pinForks).
func packInstallPins(out, errw io.Writer, color, repinForks bool) int {
	verb := "yolo pack install"
	if repinForks {
		verb = "yolo pack update"
	}
	if refuseLocalClones(errw, verb) {
		return 1
	}
	entries, err := config.LoadPacks(func(msg string) {
		fmt.Fprintf(errw, "Warning: %s\n", msg)
	})
	if err != nil {
		fmt.Fprintf(errw, "yolo pack install: %v\n", err)
		return 1
	}
	pr := richtext.Printer{W: out, Color: color}
	// A pack renamed since its records were written finds them under its new handle before the
	// prune below could drop them as a removed pack's (docs/reference/pack-system.md#pack-identity).
	run.ReconcilePackRecords(entries, func(line string) { fmt.Fprintln(out, line) },
		func(line string) { fmt.Fprintf(errw, "Warning: %s\n", line) })

	// NOTE: no early return for zero entries. Removing the last pack from config must
	// still PRUNE its lockfile entry — returning early here left a stale lock behind,
	// so the pack looked installed forever and `status` reported a pin for content
	// that was no longer being delivered.
	lockPath := packsrc.LockPath(paths.UserConfigPath())
	// Read once up front so a corrupt lockfile refuses before any fetch, as it always has.
	if _, err := packsrc.LoadLock(lockPath); err != nil {
		fmt.Fprintf(errw, "yolo pack install: %v\n", err)
		return 1
	}
	store := packInstallStore()

	rc := 0
	var names []string
	var locals []packsrc.LockEntry
	var git []packsrc.RefreshPack
	unparsed := map[string]bool{}
	for _, e := range entries {
		names = append(names, e.Name)
		// An EMBEDDED pack ships inside the binary: nothing to fetch, no commit to pin.
		// It is still NAMED here so the lockfile prune below does not treat it as
		// removed-from-config and drop a real entry alongside it.
		if e.Embedded() {
			continue
		}
		addr, err := e.PackAddress()
		if err != nil {
			fmt.Fprintf(errw, "yolo pack install: %s: %v\n", e.Name, err)
			unparsed[e.Name] = true
			rc = 1
			continue
		}
		if addr.IsLocal() {
			// A local pack has nothing to fetch and no commit to pin. Recording it
			// anyway keeps `pack ls`/rollback able to see every pack, without
			// inventing a pin it does not have.
			locals = append(locals, packsrc.LockEntry{Name: e.Name, Source: e.Source})
			continue
		}
		git = append(git, e.RefreshSpec(repinForks))
	}

	// NO HOST-ACCESS PROMPT. There was one here — it printed every claim the fetched pack
	// made and asked y/N, recording the answer in the lockfile. OQ-TP9 deleted it as
	// theatre on 2026-09-04 (docs/reference/trust-paths.md): to reach this command with this
	// pack configured you edited `packs` in ~/.config/yolo-jail/config.jsonc as the host
	// user, which is strictly more authority than the prompt withheld, so it refused an
	// actor who had already passed a stronger gate. What a user gets instead is `yolo pack
	// footprint`, which shows the same claims on demand, and the launch banner, which
	// shows what actually crossed.
	var pruned []string
	var outcomes []packsrc.Outcome
	var lockErr error
	longOp(errw, "Fetching packs", func(w io.Writer) bool {
		outcomes, lockErr = store.Refresh(git, packsrc.RefreshOptions{
			Force:    true,
			LockPath: lockPath,
			Waiting:  func(line string) { fmt.Fprintf(w, "%s\n", line) },
			EditLock: func(l *packsrc.Lock) {
				for _, e := range locals {
					l.Set(e)
				}
				// Prune entries for packs that left the config, and SAY SO: a lock entry
				// vanishing means content is about to stop being delivered. An entry an identity
				// still claims (parked, or a pack not selected now) is kept for its return (PN-D15).
				pruned = l.PruneUnclaimed(names, packsrc.ClaimedHandles(packsrc.IdentityIndexPath(paths.UserConfigPath()), names))
			},
		})
		return lockErr == nil
	})
	byName := map[string]packsrc.Outcome{}
	for _, o := range outcomes {
		byName[o.Name] = o
	}
	for _, e := range entries {
		if e.Embedded() || unparsed[e.Name] {
			continue
		}
		if e.IsLocal() {
			pr.Printf("[dim]%s: local, nothing to fetch[/dim]", e.Name)
			continue
		}
		o, ok := byName[e.Name]
		if !ok {
			continue // an address that did not parse, reported above
		}
		if o.Err != nil {
			fmt.Fprintf(errw, "yolo pack install: %s: %v\n", e.Name, o.Err)
			rc = 1
			continue
		}
		if o.FetchErr != nil {
			// The explicit fetch failed, so this is a failed install even though the cached
			// commit stays usable — the user asked for the network and did not get it.
			msg := o.Warning()
			if msg == "" {
				// A clone's working tree runs, so the held-copy warning would be untrue; the failed act is
				// still said, and the local line below says what runs.
				msg = fmt.Sprintf("pack %s: could not fetch %s (%s)", o.Name, o.Ref, packsrc.CheckCause(o.FetchErr.Error()))
			}
			fmt.Fprintf(errw, "yolo pack install: %s\n", msg)
			rc = 1
		}
		// A `local` pack says which copy runs, in the launch's own words and grade (LPC-D5, §8). A working
		// tree is no commit: the pin did not move, so no pin is claimed for it.
		line, loud := o.LocalLine()
		if loud {
			fmt.Fprintf(errw, "Warning: %s\n", line)
		} else if line != "" {
			pr.Printf("%s", line)
		}
		if o.Local != nil && o.Local.Copy == packsrc.CopyWorkingTree {
			continue
		}
		// Report whether the pin MOVED, which is the thing a user actually wants to
		// know from an update — not merely that it succeeded.
		switch {
		case !o.Locked:
			pr.Printf("[green]%s[/green] %s → %s", e.Name, o.Ref, shortSHA(o.Commit))
		case o.Prev != o.Commit:
			pr.Printf("[yellow]%s[/yellow] %s: %s → %s", e.Name, o.Ref,
				shortSHA(o.Prev), shortSHA(o.Commit))
		default:
			pr.Printf("[dim]%s unchanged (%s)[/dim]", e.Name, shortSHA(o.Commit))
		}
	}
	for _, gone := range pruned {
		pr.Printf("[dim]%s removed from config — dropped from the lockfile[/dim]", gone)
	}
	sourced, sourcedRC := configuredSourcedSkillProjection(true, true, pr)
	printSourcedSkillProjection(pr, sourced)
	if sourcedRC != 0 {
		rc = sourcedRC
	}
	// THE BINARIES the selected packs' loopholes declare, after the fetched packs are in the
	// store so their manifests are readable: install is the one step that downloads them, and a
	// launch only reads the cache (packbinaries.go).
	if n := installPackBinaries(pr, errw); n != 0 {
		rc = n
	}
	// THE FORK PINS (docs/reference/forked-programs-as-packs.md FP-D7), after the fetched packs are in
	// the store so a fork pack fetched just now is in the selection: install pins what is not pinned
	// yet, update re-resolves every pin. A launch only reads them.
	if n := pinForks(pr, errw, repinForks); n != 0 {
		rc = n
	}
	if len(entries) == 0 {
		pr.Printf("[dim]No packs configured.[/dim]")
	}
	if lockErr != nil {
		fmt.Fprintf(errw, "yolo pack install: writing lockfile: %v\n", lockErr)
		return 1
	}
	return rc
}

// promptYesNo writes a prompt and reads a single line from stdin, returning true
// only for an explicit yes. A nil stdin (non-interactive, or a test) is a NO — every
// caller's confirmation fails closed.
//
// IT DOES NOT CHECK THAT STDIN IS A TERMINAL, and every remaining caller is an
// apply-side confirmation that accepts a scripted answer by contract. The one caller that
// did need a human — the fetched-pack host-access approval, which wrapped this in a tty
// test so `yes | yolo pack install` could not answer it — is gone (OQ-TP9). If a future
// prompt needs a human rather than an answer, it must bring its own terminal check back:
// this function cannot tell a person from a pipe and does not try.
//
// The reading is tty.Confirm's, default no, so every prompt yolo prints shares one grammar.
func promptYesNo(out io.Writer, stdin io.Reader, prompt string) bool {
	return tty.Confirm(out, stdin, prompt, false)
}

// packStatus reports configured packs against the lockfile, including DRIFT — a
// config address that no longer matches what is locked.
//
// Drift is the whole reason this verb exists. Launch resolves from the store using
// the CONFIG address, and a user who edits `?ref=v1` to `?ref=v2` has a config and a
// lockfile that disagree until the next launch (or install) records the new address.
func packStatus(out, errw io.Writer, color bool) int {
	if refuseLocalClones(errw, "yolo pack status") {
		return 1
	}
	entries, err := config.LoadPacks(nil)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack status: %v\n", err)
		return 1
	}
	lock, err := packsrc.LoadLock(packsrc.LockPath(paths.UserConfigPath()))
	if err != nil {
		fmt.Fprintf(errw, "yolo pack status: %v\n", err)
		return 1
	}
	pr := richtext.Printer{W: out, Color: color}
	if len(entries) == 0 {
		pr.Printf("[dim]No packs configured.[/dim]")
		return printPreparationStatus(out, errw, color, "", false, false)
	}

	sourced, _ := configuredSourcedSkillProjection(false, false, pr)
	printSourcedSkillProjection(pr, sourced)
	configured := map[string]string{}
	for _, e := range entries {
		// EMBEDDED packs are excluded from the drift map deliberately: they have no lock
		// entry to drift from, and including them would make DriftFrom report every
		// builtin as "config changed since install" forever.
		if e.Embedded() {
			continue
		}
		configured[e.Name] = e.Source
	}
	for _, e := range entries {
		if e.Embedded() {
			// Never "not installed": it ships in the binary, so telling the user to run
			// `yolo pack install` would send them to a command that cannot help.
			pr.Printf("%-20s [dim]builtin[/dim]", e.Name)
			continue
		}
		if e.Implicit {
			// Same rule as the builtin above, for the opposite reason: the conventional
			// local pack has no lock entry because nothing FETCHED it — it is a directory
			// the user created, found by convention rather than by a config line. Falling
			// through would print "not installed (run `yolo pack install`)" for a pack the
			// user never installed and cannot install, which is exactly the dead end the
			// builtin case above exists to avoid.
			pr.Printf("%-20s [dim]local (by convention, no install step)[/dim]", e.Name)
			continue
		}
		locked, ok := lock.Get(e.Name)
		rec := localCopyRecord(e)
		switch {
		case !ok && rec != nil && rec.Copy == packsrc.CopyWorkingTree:
			// The lockfile pins only origin's copy (LPC-D14), so a pack that has only ever run a clone has no
			// pin, and "not installed" would be untrue.
			pr.Printf("%-20s [dim]no pin: the lockfile pins only origin's copy[/dim]", e.Name)
		case !ok && e.IsLocal():
			// A launch never records a local pack (nothing is fetched for it), so "the next
			// launch" is no remedy here: install is what writes its entry.
			pr.Printf("[yellow]%-20s not installed[/yellow] [dim](a local pack: nothing fetches "+
				"it, and `yolo pack install` records it in the lockfile)[/dim]", e.Name)
		case !ok:
			pr.Printf("[yellow]%-20s not installed[/yellow] [dim](the next host launch fetches it, "+
				"or run `yolo pack install` to fetch it now)[/dim]", e.Name)
		case locked.Commit == "":
			pr.Printf("%-20s [dim]local[/dim]", e.Name)
		default:
			pr.Printf("%-20s %s [dim]%s[/dim]", e.Name, shortSHA(locked.Commit), locked.Ref)
		}
		printLocalCopyStatus(pr, e)
	}
	drift := lock.DriftFrom(configured)
	for _, d := range drift {
		pr.Printf("[yellow]⚠ %s: config changed since the lock was written[/yellow]", d.Name)
		pr.Printf("    locked: [dim]%s[/dim]", d.LockedSource)
		pr.Printf("    config: [cyan]%s[/cyan]", d.WantedSource)
		pr.Printf("    [dim]%s[/dim]", driftRemedy(d.WantedSource))
	}
	// THE FORK PINS (forks.lock.json, FP-D7): each selected fork's pinned commit, or why it has
	// none. A pin made for a source the fork no longer declares is drift, like a pack's.
	forkHeader, forkLines, forkDrift, err := forkStatusLines()
	if err != nil {
		fmt.Fprintf(errw, "yolo pack status: %v\n", err)
		return 1
	}
	if len(forkLines) > 0 {
		pr.Printf("%s", forkHeader)
		for _, line := range forkLines {
			pr.Printf("%s", line)
		}
	}
	prepRC := printPreparationStatus(out, errw, color, "", false, false)
	if prepRC != 0 {
		return prepRC
	}
	if len(drift) > 0 || forkDrift {
		return 1
	}
	return 0
}

// localCopyRecord is the last launch's decision for a pack with a `local` key, or nil: no key, never decided,
// or a record that cannot be read (status then says so, printLocalCopyStatus).
func localCopyRecord(e config.PackEntry) *packsrc.LocalCopyDecision {
	if e.Local == "" {
		return nil
	}
	rec, err := (&packsrc.Store{Dir: paths.PacksDir()}).LoadLocalCopyRecord(e.Name)
	if err != nil {
		return nil
	}
	return rec
}

// printLocalCopyStatus is `pack status`'s line for a `local` pack (docs/reference/local-pack-clones.md#the-verbs): which
// copy the last launch ran and why, how long ago, and that the next launch decides again. It reads the launch
// record and runs no git, so it is what the last launch saw, not what the clone is now.
func printLocalCopyStatus(pr richtext.Printer, e config.PackEntry) {
	if e.Local == "" {
		return
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	rec, err := store.LoadLocalCopyRecord(e.Name)
	switch {
	case err != nil:
		pr.Printf("    [yellow]copy: %s[/yellow]", err.Error())
	case rec == nil:
		pr.Printf("    [dim]copy: no launch has decided which copy runs yet — the next launch does, or run `yolo pack update`[/dim]")
	case rec.Clone != e.Local:
		pr.Printf("    [dim]copy: the last launch decided for %s, not %s — the next launch decides again[/dim]",
			packsrc.TildePath(rec.Clone, paths.Home()), packsrc.TildePath(e.Local, paths.Home()))
	default:
		pr.Printf("    [dim]copy: %s[/dim]", rec.StatusLine(time.Now()))
	}
}

// driftRemedy is what repairs a lock entry whose source no longer matches the config. A git
// address is fetched and re-recorded by the next host launch's refresh; a local one never is
// (a launch records only the git packs it fetched), so only install rewrites it.
func driftRemedy(wantedSource string) string {
	if a, err := packsrc.Parse(wantedSource); err == nil && !a.IsLocal() {
		return "the next host launch fetches the config address and rewrites the lock entry " +
			"(or run `yolo pack install` to do it now)"
	}
	return "a local pack: run `yolo pack install` to record the config address " +
		"(no launch rewrites a local pack's entry)"
}

// shortSHA abbreviates a commit for display, tolerating a short or empty input rather
// than panicking on a slice bound.
func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// agentPackDest reports whether some pack yolo SHIPS already declares dest as a
// destination for this kind, and names it. self is excluded so a shipped pack linted
// against itself is not told it duplicates itself.
//
// It reads packload.Embedded() — the packs, which are the authority — rather than a list
// of paths maintained beside them. That is the whole point: the paths move (agy's briefing
// and skills both moved off `.gemini/antigravity-cli/` within one week), and a hint that
// lags them tells authors to delete working contributions.
//
// Only EMBEDDED packs count as owners. A destination declared by another of the user's own
// packs is not "already handled" in any durable sense — that pack can be dropped from the
// config tomorrow, whereas an agent pack's destination is the one that arrives with the
// agent itself.
func agentPackDest(kind packdecl.Kind, dest, self string) (string, bool) {
	if dest == "" {
		return "", false
	}
	for _, p := range packload.Embedded() {
		if p.Name == self || p.Decl == nil {
			continue
		}
		for _, s := range p.Decl.Slots() {
			if packdecl.KindMatchesAccepts(kind, s.EffectiveAccepts()) && s.Into == dest {
				return p.Name, true
			}
		}
	}
	return "", false
}

// briefingProducerLines is one `derive:<name> → <agents> (reads access: ...)` line per declared
// briefing producer, read from the manifest only.
func briefingProducerLines(p *packload.Pack) []string {
	var out []string
	for _, c := range packload.BriefingProducers(p) {
		line := "derive:" + c.Derive + " → " + deliveryAudience(c, false)
		if len(c.Reads.Access) > 0 {
			line += " (reads access: " + packload.BriefingReadsSummary(c) + ")"
		}
		out = append(out, line)
	}
	return out
}
