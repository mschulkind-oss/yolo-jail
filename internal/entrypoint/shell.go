package entrypoint

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// packAliases writes a shell alias for each pack whose install binary has launchFlags,
// so an interactive shell gets the same flags a `yolo -- <bin>` invocation does.
//
// ONE PRODUCER, THREE MECHANISMS. The alias body is launchFlagsFor — this package's single
// call into packload.InjectLaunchFlags, over the bare argv `<bin>`, which is literally the
// call the host makes on `yolo -- <bin>` rather than a second fold of the same table beside
// it. The generated launchers (launchflags.go, launchwrapper.go) are the third mechanism and
// come from the same call, so the alias and the script PATH resolves cannot disagree about
// which flags exist. It used to read LaunchFlagsFor and re-assemble
// the argv here, which agreed with the injector only for as long as nobody changed one of
// them; the skip rules in particular (a flag the user already typed) lived in the injector
// alone and were re-implemented nowhere, because the alias's argv is always bare. The two
// mechanisms cannot be collapsed further — the host rewrite happens before the container
// exists and the alias only exists inside it — so what is shared is the producer and its
// record. See docs/reference/declaration-parity.md §5.6.
//
// NO profile table. It took one until OQ-PT8 shrank the kind: a kind:profile body could
// carry launch flags, and a selected variant's contribution had to reach the alias or the
// two spellings of one launch would disagree — the variant's flags on the alias, gone from
// the direct invocation. The shrink moved that body to the `profile:` modifier, and a
// launch-kind contribution gated by it has no consumer yet (see LaunchFlagsFor), so the
// two spellings now agree by construction rather than by both folding the same table.
//
// DERIVED rather than declared. It used to be an AgentSpec.Alias string holding a whole
// command line, which duplicated the launchFlags the same spec already carried — two places
// to change, and a pack shipping only one of them would get a shell alias silently
// disagreeing with the launcher.
//
// THE AUTONOMOUS POSTURE IS THE NOTCH, not a default: an interactive shell only exists
// inside the jail, so it is the right one to fold, and a pack's permission-bypass flag
// (claude's --dangerously-skip-permissions, copilot's --yolo) reaches the alias for the same
// reason it reaches `yolo -- <bin>`. The injector hardcodes that posture, which is what
// makes it the right call here and would make it the WRONG one at the host notch: nothing
// in this file may grow a host spelling.
func packAliases(e *Env) string {
	packs, err := LoadJailPacks(e)
	if err != nil {
		return ""
	}
	var lines []string
	var rewrites []*packload.LaunchInjection
	for _, p := range packs {
		// Every honored install, not the first: a pack declaring two programs with
		// launchFlags for both needs two aliases, for the same reason it needs two
		// launchers (shims.go).
		installs, _ := p.HonoredInstalls()
		for _, inst := range installs {
			// Nil means the injector added nothing — this binary has no declared flags,
			// the same skip the old `len(flags) == 0` made. A pack whose install declares
			// a bin another pack gives the flags to is still aliased here, and the record
			// names THAT pack: the merge is "later pack wins", so the pack that installs a
			// binary and the pack that claims its flags need not be the same one.
			inj := launchFlagsFor(e, packs, inst.Bin)
			if inj == nil {
				continue
			}
			// NO ALIAS for a bin a row exempts subcommands for (AutonomyLaunch.Subcommands):
			// an alias is a fixed prefix that cannot see the words after it, so `muse exec`
			// at the prompt would become `muse --yolo exec`, which Muse refuses. The
			// launcher in ~/.yolo/bin/launch — on PATH ahead of every install prefix, and
			// written for EVERY flagged bin (DeliverLaunchFlags) — reads argv[1] and decides
			// per invocation, and DeliverLaunchFlags discloses it.
			if len(inj.Subcommands) > 0 {
				continue
			}
			argv := inj.After
			// Quoted, not interpolated into a '…' pair. The alias line is shell source the
			// jail sources on every interactive shell, so a pack-declared flag is code this
			// file emits; a flag carrying a quote used to terminate the enclosing quotes
			// and render a .bashrc bash refused to parse. Quote(Join(argv)) is a single
			// shell word that expands back to exactly the argv the direct invocation
			// passes — byte-identical to the old rendering for the common all-safe case,
			// where Join quotes nothing and Quote wraps the spaces.
			lines = append(lines, "alias "+inst.Bin+"="+shquote.Quote(shquote.Join(argv)))
			rewrites = append(rewrites, inj)
		}
	}
	discloseShellAliases(e, rewrites)
	return strings.Join(lines, "\n")
}

// discloseShellAliases states what the aliases above change, on the launch terminal.
//
// THE DISCLOSURE THE ALIAS PATH DID NOT HAVE. A launch that rewrites the argv you typed at
// yolo says so (run.noteLaunchFlagInjection: "yolo CHANGED the command you asked for"), and
// until this function the OTHER half of the same declaration — the alias that changes what
// `copilot` means at the jail prompt — was written in silence. The boundary is the one
// packhostgrants.go names: "the boundary today is DISCLOSURE, not consent", and copilot's
// `--yolo` is `--allow-all-tools --allow-all-paths --allow-all-urls` in copilot's own help.
// A user who types `copilot` and gets that has a right to read the sentence, and `type
// copilot` is not a sentence anyone reads unprompted.
//
// HERE, AND NOT ON THE HOST'S LAUNCH STREAM. The host could fold the same table — it has the
// staged packs — but it would be describing a file it has not written yet, from a process
// that on the attach path does not rebuild it at all. The writer is the only thing that
// knows, so the writer says so; that is the same argument packload.LaunchInjection makes for
// returning the record rather than letting the print site re-derive it.
//
// NOT IN THE BRIEFING, which is the other surface that suggested itself, because the
// briefing's reader is the one party this mechanism cannot reach. An agent spawns `copilot`
// through `bash -c`, which is non-interactive: bash reads no rcfile and expands no aliases
// there (it is why `yolo -- copilot` needs the host rewrite at all). A briefing section
// would describe, to the only reader it is written for, a thing that never happens to them.
//
// COMPRESSED, NEVER SUPPRESSED (OQ-RO3). The entrypoint runs on attach as well as on a
// fresh boot, so these lines print on every entry into the jail; that is the cadence every
// other boot disclosure has, and the compression — one header carrying the inspect-and-
// bypass hint, one line per changed command — is the density control a launch stream gets
// instead of a quiet flag. Silent when no pack declared a flag, which is most jails: a
// disclosure that prints "nothing" is how a disclosure surface becomes wallpaper (OQ-BP-3).
func discloseShellAliases(e *Env, rewrites []*packload.LaunchInjection) {
	if len(rewrites) == 0 {
		return
	}
	if e.Vars[DarwinLoginPathEnv] != "" {
		// macos-user: the aliases are written and NOT delivered. This backend's account
		// shell is zsh (macosuser.go's dscl UserShell, and the launch's own `/bin/zsh -l`
		// for a bare `yolo`), and zsh reads none of the bash rc files. WriteLoginRC is the
		// existing proof: the PATH half of this same .bashrc had to be re-emitted into
		// .zprofile/.zshrc for exactly this reason, and the alias half was never ported.
		//
		// WHAT CHANGED IS THE CONSEQUENCE, NOT THE FACT (DP-B43, closed with DP-B44 rather
		// than by porting the aliases to a zsh rc). The flags now ride on the LAUNCHER —
		// an installer for a name a pack installs, a wrapper for one it does not — and
		// ~/.yolo/bin/launch is second on macosuser.SandboxPath, which WriteLoginRC
		// re-prepends into .zprofile and .zshrc. So a name typed at this backend's zsh
		// prompt resolves through the launch dir and DOES carry its flags; the undelivered
		// aliases are a redundant second carrier rather than a hole. Saying "run WITHOUT
		// them" here would now be the false sentence.
		//
		// It is still said out loud rather than dropped: a file yolo writes and nothing
		// reads is a fact about this environment a reader is entitled to, and "absent and
		// loud" beats "absent and silent" (docs/reference/macos-user-nix-and-features.md).
		//
		// The note was removed: it said everything works and explained internals, and the
		// reader has nothing to do (message audit, jail-boot.md "Launch flags: zsh note").
		return
	}
	// `\<name>` is NOT the escape any more, and naming it would be the one false sentence
	// in this block: since DP-B44 the launcher in ~/.yolo/bin/launch injects the same flags
	// for every spelling, so bypassing the alias reaches a carrier that adds them back.
	// NoLaunchFlagsEnv is the escape that survives both.
	e.warn("yolo CHANGED what these commands mean in this jail's interactive shell " +
		"(`type <name>` prints the alias; " + NoLaunchFlagsEnv + "=1 runs one without the flags):")
	for _, inj := range rewrites {
		// shquote.Join on the AFTER side for the reason the host's block quotes both of
		// its argvs: the line is meant to be copy-pasteable, and an argument containing a
		// space must not be able to masquerade as two.
		attributions := make([]string, 0, len(inj.Sources))
		for _, source := range inj.Sources {
			attributions = append(attributions, source.Attribution()+": "+strings.Join(source.Flags, " "))
		}
		by := "pack " + inj.Pack
		if len(attributions) > 0 {
			by = strings.Join(attributions, "; ")
		}
		e.warn("  you type: " + inj.Before[0] + "  →  bash runs: " + shquote.Join(inj.After) +
			"  (added by " + by + ")")
	}
}

// YOLO_HOST_DIR (default "unknown").
func Bashrc(e *Env) string {
	// An absent YOLO_HOST_DIR defaults to "unknown"; an explicit (even empty)
	// value is used verbatim.
	hostDir, ok := e.Lookup("YOLO_HOST_DIR")
	if !ok {
		hostDir = "unknown"
	}
	aliases := packAliases(e)

	var b strings.Builder
	b.WriteString(bashrcPart1)
	b.WriteString(hostDir)
	b.WriteString(bashrcPart2)
	// After mise's activation (bashrcPart3) and its hooks: a bound jail's private client launchers
	// resolve first in every interactive shell too (privateClientPathShell).
	if private := privateClientPathShell(e, true); private != "" {
		b.WriteString(private + "\n")
	}
	if aliases != "" {
		b.WriteString(aliases + "\n")
	}
	b.WriteString(bashrcPart4)
	return b.String()
}

// GenerateBashrc writes the .bashrc (truncate-in-place for the bind mount).
func GenerateBashrc(e *Env) error {
	_, err := WriteInPlaceIfChanged(e.BashrcPath(), []byte(Bashrc(e)), 0o644)
	return err
}

// The bashrc template is split at the two interpolation points (host_dir and
// mise_shims) and the conditional agent-aliases block.

const bashrcPart1 = `# YOLO Jail Prompt — colored unless NO_COLOR is set to a non-empty value
# (https://no-color.org). The launcher carries the host's NO_COLOR into the jail.
if [ -z "${NO_COLOR:-}" ]; then
YELLOW='\[\033[1;33m\]'
RED='\[\033[1;31m\]'
GREEN='\[\033[1;32m\]'
BLUE='\[\033[1;34m\]'
MAGENTA='\[\033[1;35m\]'
CYAN='\[\033[1;36m\]'
NC='\[\033[0m\]'
else
YELLOW='' RED='' GREEN='' BLUE='' MAGENTA='' CYAN='' NC=''
fi

JAIL_BANNER="${RED}🔒 YOLO-JAIL${NC}"
HOST_INFO="${CYAN}(host: `

const bashrcPart2 = `)${NC}"

export PS1="\n${JAIL_BANNER} ${HOST_INFO}\n${GREEN}jail${NC}:${BLUE}\w${NC}\$ "

# Set terminal/tmux title (only when inside tmux to avoid literal "JAIL" output)
export PROMPT_COMMAND='[ -n "$TMUX" ] && printf "\033]0;JAIL\033\\"'

# Agent-friendly defaults (no line numbers; PAGER/GIT_PAGER/BAT_PAGER/EDITOR live in packs/guardrails)
export BAT_STYLE="plain"
# VISUAL=nvim is used by interactive tools like Copilot's ctrl-g (edit prompt in editor).
export VISUAL=nvim

# TLS trust — the image's public roots, the host's CAs and every loophole CA
# in one bundle, as the boot decided the variables (catrust.go): the five
# bundle variables name it, or the bundle your own environment named, and
# NODE_EXTRA_CA_CERTS names the CAs beyond the public roots alone.
if [ -f "$HOME/` + CAEnvFileRel + `" ]; then
    . "$HOME/` + CAEnvFileRel + `"
fi

# Source user-defined env vars from config (defaults, overridable by .env).
# Loaded early so mise activation can override with .env values. This session's entry
# snapshot's copy when it has one (docs/reference/per-session-profiles.md), so a nested shell keeps its own
# entry's tables rather than whichever attach wrote the shared file last.
` + sessionSnapshotShellFn + `if [ -f "$_yolo_entry_dir/yolo-user-env.sh" ] && [ "$_yolo_entry_dir" != "$HOME/` + AgentEnvDirRel + `" ]; then
    . "$_yolo_entry_dir/yolo-user-env.sh"
elif [ -f "$HOME/.config/yolo-user-env.sh" ]; then
    . "$HOME/.config/yolo-user-env.sh"
fi
unset _yolo_entry_dir

# PATH with npm-global and go binaries
export NPM_CONFIG_PREFIX="${NPM_CONFIG_PREFIX:-$HOME/.npm-global}"
export NPM_CONFIG_CACHE="${NPM_CONFIG_CACHE:-$HOME/.cache/npm}"
export GOPATH="${GOPATH:-$HOME/go}"
# Two generated dirs, ADJACENT AND AT THE FRONT, because they are different mechanisms
# whose relative order is what carries the meaning (B2, program-delivery.md §3.5):
#   BLOCK_DIR    — blocked-tool blockers (grep, find). Interception is the whole job, so
#                  they must PRECEDE everything, the launchers included.
#   LAUNCH_DIR   — lazy installers/updaters (claude, pnpm). AHEAD of the install prefixes,
#                  because a launcher that comes after what it installs is unreachable
#                  from its own second invocation onward — which is why the hourly update
#                  it carries had not run in nine days. A launcher is kept from shadowing
#                  a baked binary by a GENERATION-TIME check now (launchercollision.go),
#                  not by this position.
#
# /run/yolo/packages/bin, one step ahead of /bin, is the store-delivered package farm
# (C4/C5). It is empty — in fact absent — unless this launch opted into store delivery,
# and its position is chosen so that opting in changes no precedence relation: the tools
# it holds are the ones that would otherwise be baked into /bin.
#
# THIS STRING IS A SECOND, INDEPENDENTLY-WRITTEN COPY of BootPath (boot.go), which is the
# authority. They disagreed about $HOME/.local/bin for months — second here, fifth there —
# because the only test comparing them asserted "block first, launch last" and nothing
# about the middle. They are now identical, and launcherdir_test.go compares them entry by
# entry.
BLOCK_DIR="${HOME}/.yolo/bin/block"
LIVE_DIR="${HOME}/.yolo/bin/live"
LAUNCH_DIR="${HOME}/.yolo/bin/launch"
# Preserve active mise tool bin/ dirs (already added by activationPrefix's mise env) across
# the PATH reset below so non-interactive shells that source ~/.bashrc keep active tools without
# exposing $MISE_DATA_DIR/shims or re-running mise.
_yolo_mise_prefix="${MISE_DATA_DIR:-$HOME/.local/share/mise}/installs/"
_yolo_mise_path=""
_yolo_old_ifs="$IFS"
IFS=:
for _yolo_d in $PATH; do
    case "$_yolo_d" in
        "$_yolo_mise_prefix"*) _yolo_mise_path="${_yolo_mise_path:+$_yolo_mise_path:}$_yolo_d" ;;
    esac
done
IFS="$_yolo_old_ifs"
unset _yolo_mise_prefix _yolo_d _yolo_old_ifs
export PATH="$BLOCK_DIR:$LIVE_DIR:$LAUNCH_DIR:$NPM_CONFIG_PREFIX/bin:$GOPATH/bin:$HOME/.local/bin:/run/yolo/packages/bin:/bin:/usr/bin"
if [ -n "$_yolo_mise_path" ]; then
    export PATH="$BLOCK_DIR:$LIVE_DIR:$LAUNCH_DIR:$_yolo_mise_path:${PATH#"$BLOCK_DIR:$LIVE_DIR:$LAUNCH_DIR:"}"
fi
unset _yolo_mise_path

` + rustBuildEnvShell + `

# Activate mise with shell hooks (interactive shells only).
# Non-interactive shells (bash -lc) skip activation to avoid a deadlock:
# mise hook-env holds a lock then spawns uv via the mise shim (which IS mise),
# re-entering mise locking. The caller's eval "$(mise env ...)" already set up
# the environment before spawning this shell.
if [[ $- == *i* ]]; then
    eval "$(mise activate bash)"
    _yolo_block_launch_first() {
        local d p
        for d in "$LAUNCH_DIR" "$LIVE_DIR" "$BLOCK_DIR"; do
            p=":$PATH:"
            p="${p//":$d:"/:}"
            p="${p#:}"
            PATH="$d:${p%:}"
        done
        export PATH
    }
    _yolo_block_launch_first
    if [[ "$(declare -p PROMPT_COMMAND 2>/dev/null)" == "declare -a"* ]]; then
        PROMPT_COMMAND+=(_yolo_block_launch_first)
    else
        PROMPT_COMMAND="${PROMPT_COMMAND:+$PROMPT_COMMAND;}_yolo_block_launch_first"
    fi
    chpwd_functions+=(_yolo_block_launch_first)
fi
# NO mise-trust call here. MISE_TRUSTED_CONFIG_PATHS=/workspace already trusts every config
# under the workspace, on its own, with no on-disk mark — see boot.go's "Workspace mise
# trust — REMOVED" note for why the mark was worse than redundant.

# Aliases. ls colors only on request — the --color alias is the request, so it is not
# made under NO_COLOR (GNU ls does not read the variable itself).
[ -z "${NO_COLOR:-}" ] && alias ls='ls --color=auto'
alias ll='ls -alF'
`

const bashrcPart4 = `# Agent YOLO flags: the aliases above carry each selected pack's
# autonomous-posture launch flags — copilot's --yolo, claude's
# --dangerously-skip-permissions (the CLI adds IS_SANDBOX=1 to bypass the root
# check) — and "yolo -- <agent>" injects the same ones; opencode/pi auto-approve
# via their own config files.
alias vi='nvim'
alias vim='nvim'
alias bat='bat --style=plain --paging=never'
`

// GenerateBootstrapScript writes ~/.yolo-bootstrap.sh (chmod |= S_IEXEC).
func GenerateBootstrapScript(e *Env) error {
	return writeExecutable(bootstrapPath(e), BootstrapScript(e))
}

func bootstrapPath(e *Env) string { return e.Home + "/.yolo-bootstrap.sh" }

// interpolation is the mise_shims path in the PATH export line and the baked receipts path.
//
// It installs NO MCP server package. The preset-gated `npm install -g` that used to open the
// script (chrome-devtools-mcp, @modelcontextprotocol/server-sequential-thinking) went with the
// `mcp_presets` key (docs/reference/mcp-configuration.md, the retired mcp_presets key): a pack's server program is
// installed by the readiness act and its launcher, like every other program.
//
// It installs NO language server. The LSP install loop that used to follow the MCP one — fed
// by YOLO_LSP_NPM_INSTALL / YOLO_LSP_GO_INSTALL from a three-entry recipe table, tracked by
// the ~/.yolo-installed-lsps sentinel — is deleted with the table
// (docs/reference/mcp-configuration.md#oq-lsp1): a configured server's `command` must already
// resolve on PATH. What it installed before the deletion is left in place, and the boot
// catalog names it as an orphan (catalog.go) for `yolo programs remove` to collect.
func BootstrapScript(e *Env) string {
	r := strings.NewReplacer(
		// One check per distinct Node floor the selected packs' programs declare, each naming
		// the programs and packs that declare it. Baked for macos-user's `env -i`, per the
		// comment at the consuming site.
		"__YOLO_NODE_FLOOR_CHECKS__", nodeFloorChecks(e),
		// Where a floor-pending record is and where its launcher goes (AR-L5), baked for the
		// same reason as the checks.
		"__YOLO_FLOOR_PENDING_DIR__", shquote.Quote(e.FloorPendingDir()),
		"__YOLO_LAUNCH_DIR__", shquote.Quote(e.LaunchDir()),
		// The readiness act (readiness.go, OQ-JR1): one install-only call per declared program,
		// and the launch's hatch, both baked for the floor checks' reason.
		"__YOLO_PROGRAM_READINESS__", readinessChecks(e),
		"__YOLO_LAUNCH_UPDATE__", boolFlag(e.Getenv(paths.LaunchUpdateEnv) == "1"),
		"__YOLO_ALLOW_MISSING_PROGRAMS__", shquote.Quote(allowMissingPrograms(e)),
		"__YOLO_ALLOW_MISSING_ENV__", paths.AllowMissingProgramsEnv,
		"__YOLO_MISSING_RETRY__", missingRetryQuoted(e),
		// The one status the stage's wrapper passes through as a refusal. Spelled by
		// provision, the package that tests for it, and never here.
		"__YOLO_REFUSED_STATUS__", strconv.Itoa(provision.RefusedStatus),
		"__YOLO_RECEIPTS_FILE__", shquote.Quote(receiptsFile(e)),
	)
	return r.Replace(bootstrapTemplate)
}

// bootstrapTemplate is the body of the bootstrap script.
const bootstrapTemplate = `#!/bin/bash
` + programPhasePerfShellFn + `
# The bootstrap is a span of the launch's trace (provision.bootstrap), ended on every way out,
# the refusal's exit included. A no-op without a trace context (_yolo_trace).
_yolo_trace start provision.bootstrap
trap '_yolo_trace end provision.bootstrap' EXIT
export NPM_CONFIG_PREFIX="${NPM_CONFIG_PREFIX:-$HOME/.npm-global}"
export NPM_CONFIG_CACHE="${NPM_CONFIG_CACHE:-$HOME/.cache/npm}"
export GOPATH="${GOPATH:-$HOME/go}"
export GOBIN="$GOPATH/bin"
export PATH="$HOME/.local/bin:$NPM_CONFIG_PREFIX/bin:$GOBIN:$PATH"
# Baked, never read from the environment: see receiptsFile.
_YOLO_RECEIPTS=__YOLO_RECEIPTS_FILE__
` + receiptShellFns + `
# _yolo_now_ms sets _NOW_MS: milliseconds from EPOCHREALTIME (bash 5), else from perl's Time::HiRes
# (stock macOS bash 3.2 has no EPOCHREALTIME; /usr/bin/perl ships with macOS), else whole seconds x 1000
# from SECONDS, so a difference of two readings is a duration on every path.
# _yolo_provision_perf PHASE PROGRAM START_MS RC appends one <phase>\t<program>\t<ms>\t<rc> line to
# the file YOLO_PROVISION_PERF_LOG names (provision.Script exports it) and never fails.
_yolo_now_ms() {
    if [ -n "${EPOCHREALTIME:-}" ]; then
        local _us="${EPOCHREALTIME//[!0-9]/}"
        _NOW_MS=$((10#$_us / 1000))
    else
        local _ms=""
        _ms=$(perl -MTime::HiRes=time -e 'printf "%.0f\n", time*1000' 2>/dev/null) || _ms=""
        case "$_ms" in
            ""|*[!0-9]*) _NOW_MS=$((SECONDS * 1000)) ;;
            *) _NOW_MS=$_ms ;;
        esac
    fi
}
_yolo_provision_perf() {
    [ -n "${YOLO_PROVISION_PERF_LOG:-}" ] || return 0
    _yolo_now_ms
    { printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$((_NOW_MS - $3))" "$4"; } 2>/dev/null >> "$YOLO_PROVISION_PERF_LOG" || true
    return 0
}
# Initialize the font cache (once per launch, not per shell session). NOT -f: forcing
# a rebuild marks every cache dir changed, and fc-cache then sleeps 2 s so later mtimes
# are distinguishable (fc-cache.c) -- 2.0 s of wall time and ~0 CPU on every launch,
# MEASURED 2026-09-28. Unforced it rebuilds only a cache that is out of date (a new
# fonts dir, a changed one) and returns in ~4 ms when none is.
fc-cache >/dev/null 2>&1

# Every program a selected pack declares (agent CLIs included) is installed by the readiness
# act at the END of this script, through its own launcher in ~/.yolo/bin/launch, so it is
# there before the command runs (OQ-JR1).  The launchers still refresh a program at
# invocation, at most once per jail start, and still install one that a failed or
# skipped readiness left absent.  Never a language server: a configured lsp_servers command
# must already be on PATH.

# --- Node floors: install what a declared program needs, then REFUSE if it is absent ----
# OQ-AR2's eager half and OQ-AR3's refusal (docs/reference/agent-program-runtimes.md).
#
# THIS is the eager slot, and the reason is ordering: launcher generation runs before
# mise install AND host-side under yolo check, so the generator may resolve but must not
# install.  This script runs in the provisioning stage — after the CA bundle, after
# mise install, in the one place that already installs over the network.
#
# The checks are BAKED, not read from the environment: macos-user runs the stage under
# env -i, so an inherited variable would be a silent no-op there.  Each baked call names
# one distinct floor and, as its second argument, every program and pack declaring it —
# the two things the refusal must name that only the generator knows.
#
# LAST BUT FOR THE READINESS ACT, AND THE REFUSAL IS AN EXIT STATUS, NOT AN EARLY EXIT.  A
# floor nothing satisfies must stop the launch, but must not cost the installs around it,
# which are for other programs, so the one exit for both refusals is at the end of the
# script.  The status is the one the stage's wrapper passes through
# unconditionally (provision.RefusedStatus): every other failure in this stage degrades,
# and until this status existed the refusal degraded with them, so the target ran anyway.
#
# ⚠ mise install node@<floor> is the right call here even though a mise SELECTOR IS A
# PREFIX rather than a floor.  That asymmetry is the whole point: a prefix is wrong for
# ACCEPTING an installed version (it would fetch 22.19.0 while 22.23.2 sits there) and
# exactly right for INSTALLING one, because what it fetches satisfies >= floor.
#
# ONCE A FLOOR IS MET, ITS LAUNCHERS ARE FINISHED (AR-L5).  A launcher's interpreter is
# resolved when it is generated, at boot and before this stage, so a node installed here
# (by the floor's install below, or by the workspace's own mise install above) would reach
# the launcher only at the next boot.  A launcher that resolved nothing at generation left a
# floor-pending record; the bins after the second argument are the floor's launchers, and
# only a record that exists costs a yolo call, so a launch that installed nothing pays a
# [ -f ] test per bin.  The two directories are BAKED, for env -i's reason above.
_YOLO_FLOOR_PENDING=__YOLO_FLOOR_PENDING_DIR__
_YOLO_LAUNCH_DIR=__YOLO_LAUNCH_DIR__
_yolo_floor_launchers() {
    local _b _any=""
    for _b in "$@"; do
        if [ -f "$_YOLO_FLOOR_PENDING/$_b" ]; then _any=1; fi
    done
    if [ -z "$_any" ]; then
        return 0
    fi
    # A failure is a WARNING: the floor is met, and what is left is the one-boot lag.
    yolo internal node-floor-launchers --pending="$_YOLO_FLOOR_PENDING" \
        --launch="$_YOLO_LAUNCH_DIR" "$@" >&2 ||
        echo "  ⚠ the launchers of $* were not regenerated; they take the new node at the next boot" >&2
    return 0
}
_yolo_floor_refused=""
_yolo_node_floor() {
    local _floor="$1" _who="$2"
    shift 2
    if yolo internal node-floor-satisfied "$_floor" >/dev/null 2>&1; then
        _yolo_floor_launchers "$@"
        return 0
    fi
    echo "  ↳ installing node@$_floor (for $_who)" >&2
    mise install "node@$_floor" >&2 || true
    # Exit 1 means "not satisfied" and prints what IS available on stdout; any other
    # non-zero means the predicate itself could not answer, and saying "none" then would
    # be a claim nobody measured.
    local _avail _rc=0
    _avail=$(yolo internal node-floor-satisfied "$_floor" 2>/dev/null) || _rc=$?
    if [ "$_rc" = 0 ]; then
        _yolo_floor_launchers "$@"
        return 0
    fi
    if [ "$_rc" != 1 ]; then
        _avail="unknown (yolo internal node-floor-satisfied exited $_rc)"
    fi
    # REFUSAL, not a warning: a jail that cannot run a program its own config selected is
    # not a ready environment, and reporting success while leaving it unready states a
    # result that was not achieved.
    echo "yolo: yolo did not start this jail, because a pack you selected needs a newer Node." >&2
    echo "      Needed by: $_who" >&2
    echo "      Needs:     Node $_floor or newer (installing node@$_floor failed)" >&2
    echo "      Found:     ${_avail:-none}" >&2
    echo "      Installing Node needs the network. Check the connection and launch again." >&2
    echo "      Or stop using the pack, naming the one above:" >&2
    echo "          yolo pack remove <pack>" >&2
    _yolo_floor_refused=1
}
__YOLO_NODE_FLOOR_CHECKS__

# --- Readiness: install every program a selected pack declares, then REFUSE if one is missing --
# OQ-JR1 (docs/reference/program-readiness.md; readiness.go renders the calls).  Each program's
# OWN LAUNCHER installs it, in install-only mode (YOLO_INSTALL_ONLY=1): it installs a program
# that is absent, never refreshes one that is present, and never runs it, so a warm home does
# nothing here and says nothing.  AFTER the floors, so a launcher a floor install has just
# finished (AR-L5) is the one that runs.
#
# A program this could not install REFUSES the launch, offline included, through the floor's
# exit status below; no install above is undone by it.  The hatch is BAKED, for the floor
# checks' reason: the launch's own __YOLO_ALLOW_MISSING_ENV__, forwarded from the host.  Under
# it the jail starts and this lists what it could not install; each then installs from its
# launcher the first time it is run, as every program did before this act.
_YOLO_ALLOW_MISSING_PROGRAMS=__YOLO_ALLOW_MISSING_PROGRAMS__
_yolo_ready_failed=""
_yolo_ready_refused=""
_yolo_ready_install_failed=""
_yolo_ready_host_failed=""
# The words by which a line of an install's output says what failed and why, and, weaker, the
# ones by which it only names an error.
_yolo_ready_why='[Ff]ail|FAIL|reason:|not available|[Rr]efus|[Dd]enied|[Cc]annot|[Cc]ould not'
_yolo_ready_pat='[Ee][Rr][Rr]'
# _yolo_ready_error FILE prints the lines of an install's output that say what went wrong,
# never the launcher's own closing "its install failed, above", which names nothing: the first
# two that say what failed and why ("… failed, reason: getaddrinfo EAI_AGAIN …", "download
# failed: <url>"); else the first three naming an error (npm's "npm error code …" block); else
# the output's last line.
_yolo_ready_error() {
    local _line _last="" _why="" _nw=0 _err="" _ne=0
    while IFS= read -r _line || [ -n "$_line" ]; do
        [ -n "$_line" ] || continue
        case "$_line" in
            *"its install failed, above"*) continue ;;
        esac
        _last="$_line"
        if [[ "$_line" =~ $_yolo_ready_why ]]; then
            if [ "$_nw" -lt 2 ]; then _why="$_why$_line"$'\n'; _nw=$((_nw + 1)); fi
        elif [[ "$_line" =~ $_yolo_ready_pat ]]; then
            if [ "$_ne" -lt 3 ]; then _err="$_err$_line"$'\n'; _ne=$((_ne + 1)); fi
        fi
    done < "$1"
    if [ -n "$_why" ]; then
        printf '%s' "$_why"
    elif [ -n "$_err" ]; then
        printf '%s' "$_err"
    elif [ -n "$_last" ]; then
        printf '%s\n' "$_last"
    fi
    return 0
}
# _yolo_ready BIN WHO MODE [SLOT] runs BIN's launcher in install-only mode, its output shown as it
# comes, and records WHO and the install's error when it leaves nothing to run.
#
# With SLOT and a staging directory (_yolo_ready_dir, set by a parallel lane run), the call is
# QUIET and writes only files: its output to $dir/SLOT.out and its failure summary to
# $dir/SLOT.fail, which the parent replays in declaration order (_yolo_ready_replay).
_yolo_ready() {
    local _bin="$1" _who="$2" _update="${3:-0}" _host="${4:-0}" _slot="${5:-}" _out _rc=0 _err="" _line _f="" _t0
    _yolo_now_ms; _t0=$_NOW_MS
    _yolo_phase_perf readiness "$_bin" start foreground 0 pending
    if [ -n "$_slot" ] && [ -n "${_yolo_ready_dir:-}" ]; then
        _out="$_yolo_ready_dir/$_slot.out"
        YOLO_PACK_UPDATE="$_update" YOLO_INSTALL_ONLY=1 "$_YOLO_LAUNCH_DIR/$_bin" </dev/null >"$_out" 2>&1 || _rc=$?
    else
        _slot=""
        _out=$(mktemp "${TMPDIR:-/tmp}/yolo-ready.XXXXXX" 2>/dev/null) || _out=""
        if [ -n "$_out" ]; then
            YOLO_PACK_UPDATE="$_update" YOLO_INSTALL_ONLY=1 "$_YOLO_LAUNCH_DIR/$_bin" </dev/null 2>&1 | tee "$_out" >&2
            _rc=${PIPESTATUS[0]}
        else
            YOLO_PACK_UPDATE="$_update" YOLO_INSTALL_ONLY=1 "$_YOLO_LAUNCH_DIR/$_bin" </dev/null >&2 2>&1 || _rc=$?
        fi
    fi
    _yolo_now_ms
    _yolo_phase_perf readiness "$_bin" end foreground "$(((_NOW_MS - _t0) / 1000))" "$_rc"
    _yolo_provision_perf launcher_install "$_bin" "$_t0" "$_rc"
    if [ "$_rc" = 0 ]; then
        if [ -n "$_out" ] && [ -z "$_slot" ]; then rm -f "$_out"; fi
        return 0
    fi
    if [ -n "$_out" ]; then
        _err=$(_yolo_ready_error "$_out")
        if [ -z "$_slot" ]; then rm -f "$_out"; fi
    fi
    if [ "$_host" = 1 ]; then
        if [ -n "$_slot" ]; then touch "$_yolo_ready_dir/$_slot.host"; else _yolo_ready_host_failed=1; fi
    else
        if [ -n "$_slot" ]; then touch "$_yolo_ready_dir/$_slot.install"; else _yolo_ready_install_failed=1; fi
    fi
    _f="      $_who: its install exited $_rc"$'\n'
    if [ -n "$_err" ]; then
        while IFS= read -r _line; do
            _f="${_f}          $_line"$'\n'
        done <<YOLO_READY_EOF
$_err
YOLO_READY_EOF
    fi
    if [ -n "$_slot" ]; then
        printf '%s' "$_f" > "$_yolo_ready_dir/$_slot.fail" 2>/dev/null || true
    else
        _yolo_ready_failed="${_yolo_ready_failed}${_f}"
    fi
    return 0
}
# _yolo_ready_replay DIR N replays the quiet calls' output and failure summaries for slots 0..N-1
# in DECLARATION order, whatever order the lanes finished in, and removes DIR.
_yolo_ready_replay() {
    local _d="$1" _i=0 _n="$2"
    while [ "$_i" -lt "$_n" ]; do
        if [ -f "$_d/$_i.host" ]; then _yolo_ready_host_failed=1; fi
        if [ -f "$_d/$_i.install" ]; then _yolo_ready_install_failed=1; fi
        if [ -f "$_d/$_i.out" ]; then cat "$_d/$_i.out" >&2; fi
        if [ -f "$_d/$_i.fail" ]; then _yolo_ready_failed="${_yolo_ready_failed}$(cat "$_d/$_i.fail"; printf x)"; _yolo_ready_failed="${_yolo_ready_failed%x}"; fi
        _i=$((_i + 1))
    done
    rm -rf "$_d"
}
__YOLO_PROGRAM_READINESS__
if [ -n "$_yolo_ready_failed" ]; then
    if [ "$_YOLO_ALLOW_MISSING_PROGRAMS" = 1 ] && [ "__YOLO_LAUNCH_UPDATE__" != 1 ]; then
        echo "  ⚠ __YOLO_ALLOW_MISSING_ENV__ is set, so this jail starts without these programs:" >&2
        printf '%s' "$_yolo_ready_failed" >&2
        if [ -n "$_yolo_ready_host_failed" ]; then
            echo "    Host-built programs need a successful build on the host; see each program's retry command above." >&2
        fi
        if [ -n "$_yolo_ready_install_failed" ]; then
            echo "    Each program whose in-jail install failed installs the first time you run it. Its install output is above." >&2
        fi
    else
        # REFUSAL, not a warning: a jail started without a program its own config selected is
        # not the environment that config promised.
        echo "yolo: yolo did not start this jail, because it could not install a program a pack you selected needs." >&2
        printf '%s' "$_yolo_ready_failed" >&2
        if [ -n "$_yolo_ready_host_failed" ]; then
            echo "      Repair the failed host build using each program's retry command and host build log above, then launch again." >&2
        fi
        if [ -n "$_yolo_ready_install_failed" ]; then
            echo "      The full in-jail install output is above. Fix what it names (installs need the network), then launch again." >&2
        fi
        echo "      Or stop using the pack, naming the one above:" >&2
        echo "          yolo pack remove <pack>" >&2
        if [ -n "$_yolo_ready_host_failed" ]; then
            echo "      Or start the jail without these programs:" >&2
        else
            echo "      Or start the jail without the program, which then installs the first time you run it:" >&2
        fi
        printf '%s\n' __YOLO_MISSING_RETRY__ >&2
        if [ "__YOLO_LAUNCH_UPDATE__" = 1 ]; then
            echo "      An explicit update cannot use a missing-program bypass: repair and retry --update," >&2
            echo "      or launch without --update." >&2
        fi
        _yolo_ready_refused=1
    fi
fi
if [ -n "$_yolo_floor_refused" ] || [ -n "$_yolo_ready_refused" ]; then
    exit __YOLO_REFUSED_STATUS__
fi

# NOTE: an unconditional 'pip install showboat' used to live here. It is GONE, deliberately —
# do not add another ungated tool install to this script. Every other install above is
# pack-declared, probes for what it needs, and either
# tolerates failure or — the Node floor alone — refuses the launch by exit status;
# showboat was the only one that did none of that, and being the LAST
# command it turned a missing 'pip' into "PROVISIONING FAILED" on every boot (PR #29).
# Nothing in the repo consumed it. If a tool is wanted in the image, the mechanisms are
# 'packages:' (baked) or a pack's 'requires'/'program' contribution — not this file.
`

// GenerateVenvPrecreateScript writes ~/.yolo-venv-precreate.sh (chmod |= S_IEXEC).
func GenerateVenvPrecreateScript(e *Env) error {
	return writeExecutable(e.Home+"/.yolo-venv-precreate.sh", venvPrecreateScript)
}

// venvPrecreateScript is the venv-precreate script body (no interpolation).
const venvPrecreateScript = `#!/bin/bash
# Pre-create python venvs to avoid a mise shim deadlock.
# When _.python.venv={create:true} is configured, mise hook-env spawns
# uv via the mise shim (which IS /bin/mise), re-entering mise's flock
# and deadlocking.  Creating the venv beforehand with the real uv binary
# means mise finds it already exists and skips the uv call.

[ -f /workspace/mise.toml ] || [ -f /workspace/.mise.toml ] || \
    [ -f /workspace/mise.jail.toml ] || [ -f /workspace/.mise.jail.toml ] || exit 0

# A declared venv is the only reason this script has work: a mise file that never
# mentions venv (and has no \u or \U escape that could spell one) needs no mise call at
# all, so check the four files with bash alone before starting mise or Python.
_venv_declared=
for _f in /workspace/mise.toml /workspace/.mise.toml /workspace/mise.jail.toml /workspace/.mise.jail.toml; do
    [ -f "$_f" ] || continue
    _c=$(<"$_f") || continue
    case "$_c" in *venv*|*'\u'*|*'\U'*) _venv_declared=1 ;; esac
done
[ -n "$_venv_declared" ] || exit 0

# Get real binary paths (not shims) — requires mise install to have run
_uv=$(mise which uv 2>/dev/null) || exit 0
_py=$(mise which python 2>/dev/null) || exit 0
[ -n "$_uv" ] && [ -n "$_py" ] || exit 0

# Parse the venv path from mise config.  Every jail exports
# MISE_ENV=jail, so the jail pair (mise.jail.toml/.mise.jail.toml)
# overrides the base pair; within each pair the dotted file wins (it
# loads later).  Read highest-priority first, first hit wins.
_vp=$(/bin/python3 -c "
import re, sys, tomllib

def venv_value(path):
    try:
        with open(path, 'rb') as f:
            v = tomllib.load(f).get('env')
    except Exception:
        return None
    for key in ('_', 'python', 'venv'):
        if not isinstance(v, dict):
            return None
        v = v.get(key)
    return v

root = sys.argv[1]
v = None
for name in ('.mise.jail.toml', 'mise.jail.toml', '.mise.toml', 'mise.toml'):
    v = venv_value(root + '/' + name)
    if v is not None:
        break
if isinstance(v, dict):
    if not v.get('create', False):
        sys.exit(1)
    v = v.get('path', '.venv')
if not isinstance(v, str):
    sys.exit(1)
# Resolve the one tera template we can (config_root == /workspace);
# any other template is unresolvable here — skip pre-creation.
v = re.sub(r'^\{\{\s*config_root\s*\}\}/', '', v)
if '{{' in v or '{%' in v:
    sys.exit(1)
print(v)
" /workspace 2>/dev/null) || exit 0

# The per-side venv shadow mount materializes an empty dir, and a pre-split
# venv may point at an interpreter path that no longer resolves — a bare -d
# test would wrongly skip both.  Only a pyvenv.cfg whose 'home =' dir still
# exists counts as a live venv; anything else is (re)created.  --clear is
# what makes the heal work: without it uv refuses to reuse an existing
# venv dir.  It empties the dir in place (same inode), which is the only
# safe move when /workspace/<path> is the shadow mountpoint itself.
if [ -f "/workspace/$_vp/pyvenv.cfg" ]; then
    _home=$(sed -n 's/^home *= *//p' "/workspace/$_vp/pyvenv.cfg" | head -n 1)
    [ -n "$_home" ] && [ -d "$_home" ] && exit 0
fi
# stderr kept: creation failures must reach the startup log.
"$_uv" venv --clear "/workspace/$_vp" --python "$_py" || true
`

// nodeFloorDecl is one DISTINCT Node floor and every program that declares it, as
// "program <bin> (pack <name>)" — the words OQ-AR3's refusal must say, in the order the packs
// were loaded.
type nodeFloorDecl struct {
	Floor      string
	DeclaredBy []string
	// Launchers is each declaring program whose LAUNCHER takes the interpreter (an npm one, with
	// a usable bin name), by bin: the launchers the stage regenerates once the floor is met
	// (AR-L5, floorlaunchers.go). A native program's launcher runs no interpreter.
	Launchers []string
}

// declaredNodeFloors is the set of DISTINCT Node floors the selected packs' `program`
// contributions declare, each with the programs and packs declaring it, for the bootstrap's
// eager install and its refusal.
//
// Distinct, and sorted by floor, for the reason every other baked list here is: two packs
// declaring 22.19 is one install, and a stable order keeps the generated script byte-stable
// across boots so a diff of two bootstrap scripts means something. The declarers are NOT merged
// away with the duplicate floor: a refusal naming only the first of two programs that need it
// would send the user to drop a pack and meet the same refusal again.
//
// A pack whose installs cannot be resolved contributes nothing rather than failing generation —
// its own problems are reported on their own path, and a pack that cannot say what it installs
// cannot be shown to need an interpreter.
func declaredNodeFloors(e *Env) []nodeFloorDecl {
	// LoadJailPacks, the same source every other generator in this package reads. An error
	// contributes nothing: a boot that cannot load packs has a louder problem than a missing
	// interpreter, and it is reported on its own path.
	packs, err := LoadJailPacks(e)
	if err != nil {
		return nil
	}
	return nodeFloorDecls(packs)
}

// DeclaredNodeFloorsAt is the distinct Node floors the packs staged at packRoot declare, sorted:
// the floors the bootstrap generated from that tree will check (declaredNodeFloors). It is the
// HOST-side read macos-user's stage decision needs (docs/reference/agent-program-runtimes.md AR-L3),
// so it loads the tree strictly (loadPackRoot) and returns the error rather than an empty list:
// a caller that cannot tell whether a floor is declared must start the stage, which checks again.
// An empty packRoot is a launch that staged no packs, and declares nothing.
func DeclaredNodeFloorsAt(packRoot string) ([]string, error) {
	if packRoot == "" {
		return nil, nil
	}
	packs, err := loadPackRoot(&Env{}, packRoot)
	if err != nil {
		return nil, err
	}
	var floors []string
	for _, d := range nodeFloorDecls(packs) {
		floors = append(floors, d.Floor)
	}
	return floors, nil
}

// nodeFloorDecls is declaredNodeFloors over packs already loaded.
func nodeFloorDecls(packs []*packload.Pack) []nodeFloorDecl {
	byFloor := map[string]*nodeFloorDecl{}
	for _, p := range packs {
		if p == nil {
			continue
		}
		installs, _ := p.HonoredInstalls()
		for _, in := range installs {
			if in.NodeFloor == "" {
				continue
			}
			d := byFloor[in.NodeFloor]
			if d == nil {
				d = &nodeFloorDecl{Floor: in.NodeFloor}
				byFloor[in.NodeFloor] = d
			}
			who := "program " + in.Bin + " (pack " + p.Name + ")"
			if !slices.Contains(d.DeclaredBy, who) {
				d.DeclaredBy = append(d.DeclaredBy, who)
			}
			// The launchers the provisioning stage regenerates once it installs a floor: an npm
			// program's, and a fork's source launcher, which execs through the floor the same way.
			if (in.Kind == "npm" || in.Kind == packdecl.InstallKindSource) && packdecl.ValidBinName(in.Bin) &&
				!slices.Contains(d.Launchers, in.Bin) {
				d.Launchers = append(d.Launchers, in.Bin)
			}
		}
	}
	out := make([]nodeFloorDecl, 0, len(byFloor))
	for _, d := range byFloor {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Floor < out[j].Floor })
	return out
}

// nodeFloorChecks renders declaredNodeFloors as the bootstrap's
// `_yolo_node_floor <floor> <who> [<bin>...]` calls, one per line, or "" when no selected pack
// declares a floor. The bins are the floor's Launchers, which the call hands to the launcher
// regeneration once the floor is met (AR-L5).
//
// Every value is shquote'd into a bare word: the floor is validated (packdecl.ValidNodeFloor) but
// the bin and the pack name are pack-supplied strings, and this is shell source.
func nodeFloorChecks(e *Env) string {
	var lines []string
	for _, d := range declaredNodeFloors(e) {
		line := "_yolo_node_floor " + shquote.Quote(d.Floor) + " " +
			shquote.Quote(strings.Join(d.DeclaredBy, " and "))
		if len(d.Launchers) > 0 {
			line += " " + shquote.Join(d.Launchers)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
