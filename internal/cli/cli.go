// Package cli is the yolo-jail CLI root. It owns the `yolo` entry point: the
// YOLO_INVOCATION_CWD pop+chdir, the hidden `internal` namespace interception,
// the `--`->run argv rewrite, subcommand resolution, and dispatch to the thin
// command handlers. cmd/yolo/main.go is a shim that calls Main.
//
// Contracts:
//   - argv `--`→`run` rewrite over the registry's subcommand set.
//   - a bare `yolo` (or `yolo <flags>` with no subcommand) routes to `run`,
//     which opens an interactive jail shell (Python's invoke_without_command);
//     only an explicit `help`/`--help`/`-h` prints usage.
//   - YOLO_INVOCATION_CWD pop + chdir (the jail shim chdirs to the repo root).
//   - the hidden `internal` namespace is intercepted before RewriteArgv, so it
//     never participates in `--`->run rewrite semantics.
package cli

import (
	"fmt"
	"os"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/crossaudit"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// guestScopeGuard is paths.GuardGuestScope inside a jail alone (config.InJail: the marker the
// macos-user launcher sets on every sandbox process it starts, as a container launch does). On
// the host the variable it reads means nothing, so a YOLO_DARWIN_REAL_HOME left in a host shell
// cannot move the host's own workspace-scope judgment off its real home.
func guestScopeGuard() (restore func()) {
	if !config.InJail() {
		return func() {}
	}
	return paths.GuardGuestScope()
}

// Main is the `yolo` entry point. argv is the full os.Args (argv[0] is the
// program name). It returns the process exit code.
func Main(argv []string) int {
	args := argv[1:]

	// ONE install for every host process that can carry a jail↔host crossing:
	// `yolo run` hosts the fronts for `publishes: "socket"` daemons and each
	// `yolo internal daemon <name>` hosts its own listener, and both are this
	// binary. Here rather than at each listener so a new daemon is audited by
	// existing and no call site can forget.
	//
	// Costs nothing on an invocation that crosses nothing: the sink opens its
	// file on the FIRST crossing, so `yolo --version` and every command below
	// create no log and no directory. Audit-only throughout — see
	// internal/crossaudit.
	crossaudit.Install()

	// Gives back whatever hold this process took on the embedded pack tree — a lease on the
	// shared cache tree, or the per-process fallback tree itself (packload.Embedded states
	// both). Nothing is materialized until a command first reads a pack, so `--version` and
	// most commands never have anything to give back; the defer is here because it is the
	// only point that covers EVERY command, and nothing after Main can read a Pack.Root. The
	// exits that skip a defer release for themselves: `yolo host`'s exec (host.go) and the
	// launcher's signal arm (run.go's onTerminate). A later Embedded() loads again, so a
	// second Main in one process is safe.
	defer packload.ReleaseEmbedded()

	// The one copy-fallback summary of every host floor this process built (hostCopies).
	defer hostCopies.Flush(os.Stderr)

	// In a run-as-you macos-user session HOME is <workspace>/.yolo/home, inside the workspace,
	// so every verb that creates the workspace's .yolo judges scope against the real home the
	// launcher named instead (paths.GuardGuestScope, MMP-D7). Anywhere else it changes nothing.
	defer guestScopeGuard()()

	if cwd := InvocationCWD(); cwd != "" {
		_ = os.Chdir(cwd)
	}

	if len(args) >= 1 && args[0] == "internal" {
		return runInternal(args[1:])
	}

	// `yolo gh` carries another program's stdout and stderr (gh.go), so it is routed here,
	// before the banner, the update notice and the global flags, any of which would put
	// yolo's words into gh's output or take one of gh's own flags.
	if len(args) >= 1 && args[0] == "gh" {
		return runGH(args[1:])
	}
	// `yolo git-remote` likewise (gitremote.go): its stdout is git's remote-helper protocol.
	if len(args) >= 1 && args[0] == "git-remote" {
		return runGitRemote(args[1:])
	}
	// `yolo host-run` too (HX-D15): its host form's terminal shows another program's output.
	if len(args) >= 1 && args[0] == "host-run" {
		return hostRunMain(args[1:])
	}
	// `yolo wait` too (wait.go): an agent reads its output and acts on its exit status.
	if len(args) >= 1 && args[0] == "wait" {
		return waitMain(args[1:])
	}
	// `yolo history` too (history.go): an agent reads its output to answer "what happened".
	if len(args) >= 1 && args[0] == "history" {
		return historyMain(args[1:])
	}
	// `yolo mcp-auth` too (mcpauth.go): an agent reads `header`'s stdout as an HTTP header value.
	if len(args) >= 1 && args[0] == "mcp-auth" {
		return mcpAuthMain(args[1:], os.Getenv, os.Stdout, os.Stderr)
	}

	if len(args) >= 1 && args[0] == "--version" {
		// Resolve the repo root the SAME way run/check do (the shared method), so
		// an unstamped binary describes the yolo-jail repo, never the cwd's repo.
		repoRes, _ := reporoot.Resolve(os.Getenv)
		// The line names the binary's own version beside a YOLO_VERSION override (version.Line).
		fmt.Println(version.Line(repoRes.Root))
		// `--full` adds the build's identity below the one-line version: the commit it was
		// stamped with and the sha256 of the running bytes (internal/version/identity.go).
		// The first line stays the one plain --version prints, since other tools parse it.
		if slices.Contains(args[1:], "--full") {
			for _, line := range version.FullLines() {
				fmt.Println(line)
			}
		}
		return 0
	}

	if len(args) >= 1 && args[0] == "__schema" {
		return emitCLISchemaJSON(os.Stdout, os.Getenv)
	}

	// Top-level help ONLY for an explicit `yolo help` / `yolo --help` / `yolo -h`.
	// A BARE `yolo` (no args) must NOT print help — it drops into an interactive
	// jail shell (the run path defaults an empty command to bash; see
	// run.runContainer). This mirrors the Python CLI's invoke_without_command=True
	// + no_args_is_help=False. `--`->run rewrite still owns `yolo <flags> -- cmd`,
	// so a `--help` after `--` is the inner command's flag, not ours.
	if wantsTopLevelHelp(args) {
		fmt.Print(richtext.Render(usageText(), colorForWriter(os.Stdout)))
		return 0
	}

	// `--user-layer <file>` is GLOBAL and is consumed here, before subcommand resolution,
	// so it reaches run/check/loopholes/pack alike (see userlayer.go for why one place
	// rather than four flag parsers). It must run AFTER the help branch — `yolo --help`
	// answers without touching config — and BEFORE RewriteArgv, so the flag never looks
	// like a leading positional that would make `yolo --user-layer x.jsonc -- bash`
	// resolve as an unknown command.
	args, ok := applyUserLayerFlag(args, os.Stderr)
	if !ok {
		return 1
	}

	// The global verbose flags are consumed in the same window, for the same
	// reason (see verbose.go): before RewriteArgv so they never look like a
	// leading positional, and after help so `yolo --help` answers without
	// side effects.
	args = applyVerboseFlag(args)

	// The front door's one decision (routeArgv): the verb, the setup a launch's `--setup` names,
	// and the argv. A bare `yolo` or `yolo <flags>` (no leading positional) opens an
	// interactive jail shell via `run` (Python's invoke_without_command); a leading positional
	// that isn't a subcommand (a typo'd `yolo chekc`) is an error, so typos don't silently
	// run in the jail. The intended way to run an arbitrary command is `yolo -- <cmd>`.
	sub, args, _ := routeArgv(args)
	if sub == "" {
		// A removed verb is refused naming the one that replaced it (renamedVerbs).
		if refuseRenamedVerb(args, os.Stderr) {
			return 2
		}
		fmt.Fprintf(os.Stderr, "yolo: unknown command %q. Run `yolo docs` to list all commands, or `yolo -- <command>` to run a command in the jail.\n", firstPositional(args))
		return 2
	}

	if !IsNative(sub) {
		fmt.Fprintf(os.Stderr, "yolo: unknown command %q. Run `yolo docs` to list all commands, or `yolo -- <command>` to run a command in the jail.\n", sub)
		return 2
	}
	return dispatchNative(sub, args)
}

// firstPositional returns the first non-flag token before any `--`, or "".
//
// The value of a value-taking flag is NOT a positional: it skips those values, as
// Subcommand does, so `--network host` is a network mode and never the host verb. It is
// also what RewriteArgv asks before prepending "run", which makes it the one answer to
// "did the user name a command before `--`?". It once lacked the skip, and nothing
// noticed until global -p made `yolo -p dev` a spelling a user would type — the front
// door answered `unknown command "dev"` and the run pipeline that implements the flag
// never ran.
func firstPositional(args []string) string {
	for i := 0; i < len(args); i++ {
		if valueTakingFlags[args[i]] {
			i++ // its value, whatever it looks like
			continue
		}
		a := args[i]
		if a == "--" {
			return ""
		}
		if len(a) == 0 || a[0] != '-' {
			return a
		}
	}
	return ""
}

// hasLeadingPositional reports whether args has a non-flag token before any
// `--` — i.e. the user typed something that looks like a subcommand name.
func hasLeadingPositional(args []string) bool { return firstPositional(args) != "" }

// routeDecision reports how Main routes args (after the internal/--version
// interceptions), without executing anything. Pure, for tests. One of:
// "help", "run", "dispatch:<sub>", or "unknown".
func routeDecision(args []string) string {
	if wantsTopLevelHelp(args) {
		return "help"
	}
	sub, _, implicit := routeArgv(args)
	if sub == "" {
		return "unknown"
	}
	if implicit {
		return "run"
	}
	if !IsNative(sub) {
		return "unknown"
	}
	return "dispatch:" + sub
}

// wantsTopLevelHelp reports whether the leading token is an explicit top-level
// help request. A bare `yolo` (no args) is NOT help — it opens a jail shell.
// Only the FIRST token counts, so `yolo run --help` still dispatches to run and
// `yolo -- cmd --help` passes --help through to the inner command.
func wantsTopLevelHelp(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "--help", "-h", "help":
		return true
	}
	return false
}
