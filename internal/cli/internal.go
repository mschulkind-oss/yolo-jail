package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcoremcp"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalnotify"
	"github.com/mschulkind-oss/yolo-jail/internal/awsclassify"
	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/circleciclassify"
	"github.com/mschulkind-oss/yolo-jail/internal/claudesecurity"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/flakebundle"
	"github.com/mschulkind-oss/yolo-jail/internal/footer"
	"github.com/mschulkind-oss/yolo-jail/internal/hostmigrate"
	"github.com/mschulkind-oss/yolo-jail/internal/installerbody"
	"github.com/mschulkind-oss/yolo-jail/internal/internaldaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/modelmenu"
	"github.com/mschulkind-oss/yolo-jail/internal/nativehome"
	"github.com/mschulkind-oss/yolo-jail/internal/notty"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthhost"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/selfupdate"
	"github.com/mschulkind-oss/yolo-jail/internal/toolskills"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// runInternal dispatches the hidden `yolo internal <cmd>` family — debugging
// tooling and the in-process host-daemon entry points. This group is
// deliberately kept OUT of the dispatch registry (the documented CLI surface)
// and intercepted before RewriteArgv, so it never participates in `--`->run
// rewrite semantics.
func runInternal(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: yolo internal <agy-usage|approval-notify|approval-notify-guard|background-advance|preparation-scheduler|capture-materialize|capture-run|claude-usage|codex-usage|config-dump|ctx-attach|daemon|darwin-bootstrap|dev-bundle-reap|dev-override-resolve|discard-rm|fork-build-jail|footer|image-copy|installer-check|log-append|macos-user-profile|migrate-host|model-menu|no-terminal|node-floor-launchers|node-floor-satisfied|openai-auth|openai-auth-client|pack-tree-reap|probe-services|store-gc|refresh-programs|refresh-servers|bundle-dir|scratch-rm|tool-skills|update-check|validate-sandbox-tmpdir> [args...]")
		return 2
	}
	switch args[0] {
	case "agy-usage":
		return runAgyUsage(args[1:], os.Stdout, os.Stderr)
	case "dev-override-resolve":
		// The source launcher's resolver for a dev override (devoverride_internal.go).
		return runDevOverrideResolve(args[1:], os.Stdout, os.Stderr)
	case "claude-usage":
		return runClaudeUsage(args[1:], os.Getenv, os.Stdout, os.Stderr)
	case "codex-usage":
		return runCodexUsage(args[1:], os.Getenv, os.Stdout, os.Stderr)
	case "approval-notify":
		return approvalnotify.Main(args[1:])
	case approvalnotify.GuardVerb:
		return approvalnotify.GuardMain(args[1:])
	case agentcoremcp.Verb:
		// The Bedrock pack's AgentCore Web Search MCP signing proxy (docs/reference/mcp-configuration.md, OQ-BR21).
		return agentcoremcp.Main(args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)
	case claudesecurity.Verb:
		// The selected Claude launcher's write-only Keychain compatibility adapter.
		return claudesecurity.Main(args[1:])
	case sandboxTmpdirValidationVerb:
		// The selected program launcher's native TMPDIR-confinement check, called immediately
		// before exec with roots baked from the host-resolved macos-user launch context.
		return runSandboxTmpdirValidation(args[1:])
	case "call-broker-classify":
		// One built-in classifier per call-broker source; the pack's declared argv names it.
		if len(args) >= 2 {
			switch args[1] {
			case "circleci":
				return circleciclassify.Run(args[1:], os.Stdin, os.Stdout, os.Stderr)
			case "aws":
				return awsclassify.Run(args[1:], os.Stdin, os.Stdout, os.Stderr)
			}
		}
		fmt.Fprintln(os.Stderr, "use `yolo internal call-broker-classify <circleci|aws>` as the selected pack declares it")
		return 64
	case run.ProbeEndpointVerb:
		// The in-jail witness of a host broker activated after the jail started (probeendpoint.go).
		return runProbeEndpoint(args[1:], os.Stderr)
	case "call-broker-forward":
		if len(args) < 4 || args[2] != "--" {
			fmt.Fprintln(os.Stderr, "use the selected pack's call broker intercept with its original arguments")
			return 64
		}
		if _, err := os.Stdin.Stat(); err != nil {
			fmt.Fprintln(os.Stderr, "cannot inspect stdin; retry the selected pack command")
			return 64
		}
		return callbroker.ForwardCLI(args[1], "act", args[3:], os.Stdin, os.Stdout, os.Stderr, os.Getenv)
	case "footer":
		// The agent footer's one renderer (docs/reference/agent-footer.md, "The renderer"), run by the
		// status-line command each agent pack writes into its agent's settings. Hidden
		// because its caller is a pack's command string, not a person. It never exits
		// non-zero and never writes to stderr: an agent shows a failing status command's
		// noise, and a footer that errors costs the user the row.
		//
		// hostFooterTables is the host notch's profile read (OQ-FT6): outside a jail, with
		// no selection in the agent's env, the tables come from the user config.
		return footer.Main(args[1:], os.Stdin, os.Stdout, hostFooterTables)
	case entrypoint.PrivateClientExecVerb:
		// The shipped bootstrap of a bound private HTTP client (privateclient.go): the generated
		// launcher, the top-level fresh argv and the attach argv all start it.
		return runPrivateClientExec(args[1:], os.Getenv)
	case programCaptureJailVerb:
		return runProgramCaptureJail(args[1:], os.Stdout, os.Stderr)
	case "program-npm":
		return runProgramNPM(args[1:], os.Stderr)
	case "capture-materialize":
		// Install-capture's second verb (program-delivery.md §6.3), called by the
		// GENERATED NATIVE LAUNCHER before it would download. Hidden for capture-run's
		// reason from the other end: it writes a vendor's files into the home it is
		// pointed at.
		return runCaptureMaterialize(args[1:])
	case capture.InstallerSupervisorVerb:
		return capture.InstallerSupervisorMain(args[1:])
	case "capture-run":
		// The in-jail half of install-capture (program-delivery.md §6.3). Hidden
		// rather than documented: it MOVES an installer's output out of the home it
		// is pointed at, which is correct only inside a throwaway capture jail.
		return runCaptureRun(args[1:])
	case preparationSchedulerVerb:
		return runPreparationSchedulerCommand()
	case backgroundAdvanceVerb:
		// The detached host process a fresh launch starts for the built trees that update for the
		// next launch (backgroundadvance.go; docs/reference/pi-extension-store-builds.md XB-D19). Hidden:
		// its caller is the launch.
		return runBackgroundAdvance(args[1:])
	case forkBuildJailVerb:
		// A fork's build jail as a child of the launch that staged it, so a Ctrl-C ends the build
		// and not the launch (forkbuildchild.go; docs/reference/patched-forks.md PF-D25). Hidden: its
		// caller is a patched fork's advance.
		return runForkBuildJail(args[1:], os.Stdout, os.Stderr)
	case "config-dump":
		return runConfigDump(args[1:])
	case "log-append":
		return runInternalLogAppend(args[1:], os.Stdin)
	case "tool-skills":
		// The provisioning stage's mise tool-skills refresh (toolskills.RunStep): it always
		// exits 0, so the stage that calls it is never stopped by it.
		return toolskills.RunStep(context.Background(), os.Getenv, args[1:], toolskills.Runner{}, os.Stderr)
	case run.ScratchRemoverVerb:
		// The detached remover a podman launch starts after its jail exits, to delete the
		// scratch volumes --rm no longer deletes in the client that held the terminal
		// (internal/cli/run/scratchremoval.go). Hidden: its caller is the launcher.
		return run.ScratchRemoverMain(args[1:])
	case run.DiscardRemoverVerb:
		// The detached remover a jail's teardown starts for the skeleton, pack tree and
		// patched-extension copies it moved aside, so their deletion is off the quit
		// (internal/cli/run/discardremoval.go). Hidden: its caller is the teardown.
		return run.DiscardRemoverMain(args[1:])
	case "daemon":
		return runInternalDaemon(args[1:])
	case "store-gc":
		// The user-level scheduler's entrypoint: one bounded maintenance pass, or the
		// scheduler's own lifecycle (--reconcile, --uninstall). Hidden: its caller is
		// launchd/systemd and the managed host lifecycle.
		return storeGCMain(args[1:], os.Stdout, os.Stderr)
	case nativehome.ExecVerb:
		return runNativeSessionExec(args[1:])
	case "darwin-bootstrap":
		return runDarwinBootstrap(args[1:])
	case "migrate-host":
		return runMigrateHost(args[1:])
	case selfupdate.InternalCheckVerb:
		// The detached background check internal/selfupdate spawns when the
		// cached answer is stale. Hidden because its caller is yolo itself.
		return runInternalUpdateCheck(args[1:])
	case "openai-auth":
		// PROMOTED: this is `yolo openai-auth` now (dispatch.go's registry, help.go's
		// list, subhelp.go's usage table), and the hidden spelling is a RETAINED ALIAS
		// into the very same handler — not a copy of it. args[0] is the verb name in
		// both namespaces, so one body serves both addresses with nothing to keep in
		// sync; see runOpenAIAuth for what it does and why the alias is kept.
		//
		// The pointer line is the whole of the alias's cost. It is written before the
		// work rather than after, the rule the operator's own machine-wide notice
		// follows: a line printed afterwards is a notification about something that
		// already happened.
		fmt.Fprintln(os.Stderr, "yolo internal openai-auth is now `yolo openai-auth` "+
			"(this spelling still works).")
		return runOpenAIAuth(args)
	case "openai-auth-client":
		return openauthclient.Main(args[1:])
	case modelmenu.Verb:
		// A program's MODEL MENU (packdecl.ModelMenu; docs/design/model-lists-and-pickers.md
		// MM-D9, MM-D22), called by the GENERATED AGENT LAUNCHERS before they exec a program
		// whose pack declares one. Hidden: it runs that program and writes into the home it is
		// pointed at, and its caller is the launcher.
		return modelmenu.Run(args[1:], os.Getenv("HOME"), os.Stdout, os.Stderr)
	case "refresh-programs":
		// A fresh launch's install/update-only preparation pass: the current staged selected-pack
		// declarations choose the launchers, and each is run through launcherUpdateEnv without
		// executing the declared program itself.
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "yolo internal refresh-programs takes no arguments; it reads the staged selected pack tree")
			return 2
		}
		return refreshProgramsForFreshRequest()
	case "refresh-servers":
		// Evergreen's transitive refresh is normally called by the generated agent launchers;
		// a fresh `yolo run --update` prelude also calls it with --fresh so preparation fails
		// closed instead of starting the target on an installed fallback.
		return runRefreshServers(args[1:])
	case "node-floor-satisfied":
		// OQ-AR3's predicate, called by the GENERATED BOOTSTRAP SCRIPT before and after it
		// installs. It exists as a subcommand because the resolution is Go (a version compare
		// over the mise store) while the eager slot is a shell stage — and a shell
		// reimplementation of the comparison is the second implementation this repo keeps
		// deleting. Exit 0 = satisfied, 1 = not (with what IS available on stdout, for the
		// refusal to name), 2 = misuse.
		return runNodeFloorSatisfied(args[1:], os.Stdout)
	case "node-floor-launchers":
		// AR-L5 (docs/reference/agent-program-runtimes.md), called by the GENERATED BOOTSTRAP SCRIPT
		// once a Node floor is met: it regenerates the launchers that floor's programs were
		// generated with before the stage installed their interpreter
		// (entrypoint.RegenerateFloorLaunchers). Hidden: it rewrites launchers in the home it is
		// pointed at, and its caller is the bootstrap.
		return runNodeFloorLaunchers(args[1:], os.Stderr)
	case packdecl.InstallerCheckVerb:
		// PS-D4 (docs/reference/provisioner-sets.md): the CHECK step of a `via: installer` remedy
		// at the host, between its download and its `sh` (packdecl.InstallerRemedy). Hidden:
		// its caller is that printed command, and its rule is internal/installerbody's.
		return runInstallerCheck(args[1:], os.Stderr)
	case noTerminalVerb:
		// PS-D1 (docs/reference/provisioner-sets.md), called by the GENERATED LAUNCHERS to run a
		// vendor installer, and every update act under its bound (program-delivery.md §3.5), with
		// no controlling terminal and a /dev/null stdin (internal/notty). Hidden: its caller is the
		// launcher, and a shell has no way to drop its terminal itself.
		return runNoTerminal(args[1:])
	case ctxAttachVerb:
		// The live context-mount injector (docs/reference/live-config-apply.md "The mechanism"), run by the
		// host driver directly or under `podman unshare` (internalctxattach.go).
		return runCtxAttach(args[1:])
	case imageCopyVerb:
		// The launch's podman-on-Linux image copy for `just load` and the integration
		// suite's stale-image fix, so neither spells it in shell (internalimagecopy.go).
		return runImageCopy(args[1:])
	case devBundleReapVerb:
		// The development-bundle sweep matched-bundle.py runs after publishing a bundle
		// (devbundlereap.go). Hidden: its caller is that script.
		return runDevBundleReap(args[1:], os.Stderr, defaultDevBundleReapDeps())
	case "bundle-dir":
		// The flake-bundle paths `just install` stages through, printed so the
		// recipe never recomputes them — the drift that once aimed `rm -rf` at the
		// state dir. See runBundleDir for the three forms.
		return runBundleDir(args[1:])
	case macosuser.SessionGuardVerb:
		// resources.memory on macos-user (internal/macosuser/sessionguard.go): the sampled guard
		// the launch argv runs inside the sandbox, between the env-file reader and the shell that
		// execs the agent. Hidden: its caller is that argv, and it runs the command it is handed.
		return macosuser.SessionGuardMain(args[1:])
	case macosuser.PackTreeReapVerb:
		// The macos-user pack-tree reaper (internal/macosuser/packtreereap.go): a finishing
		// launch whose guest left processes running hands it the guest pack tree and its claim
		// (fd 3), and it removes the tree once they exit. Hidden: its caller is that launch.
		return macosuser.PackTreeReapMain(args[1:])
	case macosUserProfileVerb:
		// The deny-by-default macos-user profile, printed for given inputs
		// (macosuserprofile.go; docs/design/macos-user-model-plan.md slice 10). Hidden: its
		// callers are the prototype's run-checks.sh and a human diffing against profile.sb.
		return runMacosUserProfile(args[1:])
	case macosuser.ProbeServicesVerb:
		// The macos-user launch's host-service witness (internal/macosuser/serviceprobe.go),
		// the container boot's last step run as a confined stage of its own. Hidden: its caller
		// is that stage's argv, inside the sandbox (probeservices.go).
		return runProbeServices(args[1:], os.Environ(), os.Stderr)
	case landlockExecVerb:
		// The HOST CAPTURE's confinement on Linux (capturelandlock_linux.go,
		// docs/reference/host-agent-environment.md HP-D18): with --supervise, this process runs the
		// confinement as a subreaper and kills what it leaves running; otherwise it restricts itself
		// with Landlock and execs the capture driver. Either runs nothing it cannot. Hidden: its caller
		// is `yolo capture` on a machine with no container runtime.
		return runLandlockExec(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "yolo internal: unknown command %q\n", args[0])
		return 2
	}
}

// openaiAuthUsage is openaiauthhost's own help, REFERENCED rather than copied.
//
// One string, both doors: this package registers it as the subcommand's usage, and
// that package prints the same text from its own unknown-subcommand path. A copy
// here would be a second list of the verb's subcommands, so a fourth could be added
// in one place and missed in the other.
const openaiAuthUsage = openaiauthhost.OperatorUsage

// runOpenAIAuth is `yolo openai-auth {status,import,logout}`: the HOST OPERATOR's
// verbs for the machine-wide OpenAI grant. It resolves the daemon's PRIVATE socket
// (starting the daemon if it is not up), states what a mutation is about to do, and
// then delegates to the one wire client — openaiauthhost/operator.go carries both
// halves of why that indirection exists.
//
// args is the rewritten argv[1:], so args[0] is the verb name, exactly as it is when
// runInternal hands the same slice over for the hidden spelling.
//
// WHY IT IS PUBLIC. It was `yolo internal openai-auth` until this row: `logout`
// deletes a credential for every workspace, every jail and the host user at once,
// and a destructive, machine-wide operation is not something to discover in a
// namespace whose whole point is that nothing advertises it.
//
// WHY THE HIDDEN SPELLING IS KEPT. The same call `yolo broker` got when `host-daemon`
// generalized, on a weaker version of the same argument: nothing in this tree invokes
// it (`rg -n "internal openai-auth" docs internal packs` finds prose only), but the
// verb manages CREDENTIALS, and the failure mode of deleting a spelling someone
// scripted while it was the only one is a credential operation that silently stops
// running. An alias that is one `case` arm and a pointer line costs less than that.
// It is an ALIAS and not a second path: both names enter here.
//
// Help is answered HERE rather than by the operator, so `--help` is a request and
// nothing else — no socket resolved, no daemon spawned, no state directory created.
// That is the property TestEveryRegisteredCommandAnswersHelp asserts by running each
// probe with an empty cwd and an empty $HOME and requiring both to stay empty.
func runOpenAIAuth(args []string) int {
	if answerHelp("openai-auth", args, os.Stdout) {
		return 0
	}
	// A BARE `yolo openai-auth` is answered here, with the text registered above,
	// because the operator's own usage still spells itself `yolo internal
	// openai-auth` — and the first thing a user does with a newly public verb is
	// type it with no subcommand, which is precisely where being told the wrong
	// address costs the most. Misuse, not a request: stderr, exit 2.
	//
	// ⚠ It is NOT the whole of that seam. An unknown SUBCOMMAND still reaches the
	// operator and still answers in the hidden spelling. Catching that here would
	// mean restating {status, import, logout} in this file — a second copy of the
	// verb set, which is the drift rather than the fix. The one real repair is to
	// export the operator's usage from internal/openaiauthhost and register THAT
	// text above, so there is one string; it lives in a file this change does not
	// own. Until then the misuse text names a spelling that still works.
	if len(args) <= 1 {
		fmt.Fprintln(os.Stderr, openaiAuthUsage)
		return 2
	}
	return openaiauthhost.RunOperator(args[1:], os.Stdout, os.Stderr)
}

// runBundleDir is the `yolo internal bundle-dir` family: the three paths a
// from-source `just install` needs, each printed by the binary that resolves it
// rather than recomputed by the recipe.
//
//	(no args)         the STABLE path reporoot.Resolve consults, and what a
//	                  launch mounts through. Unchanged, and still the answer for
//	                  anything that just wants to find the bundle.
//	--stage           a fresh, empty GENERATION directory to stage into.
//	--activate <dir>  point the stable path at that generation, atomically.
//
// Why an install is three steps rather than one `rm -rf` + restage: a launch
// mounts <bundle>/bin/linux-<arch> into the jail, a bind mount pins an inode,
// and rewriting that directory in place therefore deletes the binaries out from
// under every RUNNING jail. See internal/flakebundle.
func runBundleDir(args []string) int {
	stable := paths.FlakeBundleDir()
	switch {
	case len(args) == 0:
		fmt.Println(stable)
		return 0
	case args[0] == "--stage":
		dir, err := flakebundle.StageDir(stable, time.Now(), os.Getpid())
		if err != nil {
			fmt.Fprintln(os.Stderr, "yolo internal bundle-dir:", err)
			return 1
		}
		fmt.Println(dir)
		return 0
	case args[0] == "--activate" && len(args) == 2:
		migrated, err := flakebundle.Activate(stable, args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "yolo internal bundle-dir:", err)
			return 1
		}
		// The migration is announced because it is a one-time, invisible move of
		// a directory that running jails are mounting, and a human who sees an
		// unexplained flake-bundles/legacy-* later deserves to have been told.
		if migrated != "" {
			fmt.Fprintf(os.Stderr, "Preserved the previous bundle as %s "+
				"(jails running right now are still mounting it).\n", migrated)
		}
		return 0
	default:
		fmt.Fprintln(os.Stderr, "usage: yolo internal bundle-dir [--stage | --activate <dir>]")
		return 2
	}
}

// runDarwinBootstrap is the self-exec target the macos-user launch stages and
// runs AS the sandbox user (J2 §3): `sudo --user=_yolojail … /var/yolo-jail/yolo
// internal darwin-bootstrap`. It replaces the old generated-Python bootstrap
// that imported the deleted src/ tree. It self-sets JAIL_HOME/HOME (sudo without
// --set-home is not a reliable HOME source), builds an *entrypoint.Env pointed
// at the sandbox home + real workspace, and runs the native generation entry.
//
// Inputs arrive as env vars the launcher bakes into the `env -i K=V…` argv
// (matching how the launch env already crosses into the sandbox): the git
// identity + YOLO_* generator contract ride through verbatim; the darwin extras are
// YOLO_DARWIN_WORKSPACE, YOLO_DARWIN_HOME_SIDECAR and
// YOLO_DARWIN_LOGIN_PATH — the last two read off the Env rather than passed as options,
// because the layout is derived from the staged packs and the login rc files now re-prepend
// the variable itself instead of a value baked at generation time. YOLO_DARWIN_ENV_FILE names
// the session env file, which the bootstrap reads into its Env and never into this process's
// environment (entrypoint's hydrate_session_env step). The bootstrap writes
// <workspace>/.yolo/logs/boot.log as the container boot does.
func runDarwinBootstrap(args []string) int {
	sessionID := ""
	if len(args) == 2 && args[0] == nativehome.SessionFlag {
		sessionID = args[1]
		if !nativehome.ValidID(sessionID) {
			fmt.Fprintln(os.Stderr, "invalid native session identity; retry yolo")
			return 2
		}
		args = nil
	}
	sealed, err := parseDarwinBootstrapArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "yolo internal darwin-bootstrap:", err)
		return 2
	}
	// ONLY AS THE SANDBOX'S USER. An account-mode launch and a capture run this through
	// `sudo --user=_yolojail`; a human hand-running it would generate the sandbox layout into
	// their OWN home, and the scope check below guards the account's home, not theirs. A
	// run-as-you launch runs it as you, and is admitted only into the workspace's own HOME
	// (darwinBootstrapSelfHomeRefusal), never into the home the identity check reads.
	if err := darwinBootstrapIdentityRefusal(); err != nil {
		fmt.Fprintln(os.Stderr, "yolo internal darwin-bootstrap:", err)
		return 1
	}
	if err := darwinBootstrapSelfHomeRefusal(); err != nil {
		fmt.Fprintln(os.Stderr, "yolo internal darwin-bootstrap:", err)
		return 1
	}
	// Every creator of <workspace>/.yolo in this process (the boot log, the boot refusal record)
	// judges by the same boundary as the check below, not by the rebound HOME's layout.
	defer paths.GuardScopeUnder(darwinBootstrapBoundaryHome())()

	home := firstNonEmptyEnv("JAIL_HOME", "HOME")
	if home == "" {
		home = macosuser.SandboxHome()
	}
	// Rebind HOME/JAIL_HOME before Env resolves its home-derived paths.
	os.Setenv("JAIL_HOME", home)
	os.Setenv("HOME", home)

	// The env→Env translation lives in ONE place (entrypoint.DarwinEnvFrom) so a test
	// can exercise the real thing rather than assembling an Env by hand — which was a
	// second implementation of this contract, and drifted on its first outing.
	e := entrypoint.DarwinEnvFrom(envMap(os.Environ()), home)
	e.Stderr = os.Stderr

	// THE ONE HOST-SIDE GENERATION THAT IS NOT BEHIND THE LAUNCH GUARD. Everything
	// RunDarwinBootstrap goes on to create — the home overlay under <ws>/.yolo/home, the
	// prism sidecars, the adoption archive, the staged bootstrap script — is a bare mkdir
	// under a workspace this process is TOLD about, and unlike every other host-side
	// creator it does not run inside run.Run. A LAUNCH cannot arrive here with a bad
	// workspace (the macos-user backend is a seam inside run.Run, downstream of the
	// workspace-scope guard), so what this covers is a hand-run of the hidden self-exec
	// target. Asked off e.Workspace rather than the env var directly: one spelling of
	// "which workspace is this", the same one the generators below act on.
	//
	// ⚠ IT CHECKS THE SANDBOX IDENTITY'S ROOTS, NOT THE INVOKING HUMAN'S, and it cannot do
	// otherwise. `sudo --user=_yolojail` without --set-home is an unreliable HOME source —
	// the reason this function rebinds HOME above. Refusing to plant a .yolo inside the
	// SANDBOX ACCOUNT's own home or state dir is what this can honestly promise. The human's
	// home is the launch guard's promise, upstream, where their HOME is what paths resolves.
	//
	// THE ACCOUNT'S HOME, NOT THE HOME THIS RUN WAS HANDED (darwinBootstrapScopeHome): an install
	// capture or fork build hands the bootstrap a throwaway staging home INSIDE the staging tree
	// it names as the workspace (macosuser.CaptureStagingHome), so checking HOME refused every
	// capture. And its ~/.config and ~/.local are this workspace's own sidecar by design, which is
	// why the roots below the home are compared lexically (paths.WorkspaceScopeBreachUnder).
	if breach := darwinBootstrapScopeBreach(e.WorkspaceDir()); breach != nil {
		fmt.Fprintln(os.Stderr, "yolo internal darwin-bootstrap:", breach)
		return 1
	}

	opts := entrypoint.DarwinBootstrapOptions{
		// The boot log's version line, from this binary's own stamp. NEVER relayed as
		// YOLO_VERSION: that variable is the jail marker, and this process is not in one.
		Version:   version.Baked(),
		SessionID: sessionID,
		// The macos-user build act's bootstrap, told so on its argv (PPX-D48).
		Sealed: sealed,
	}
	if err := entrypoint.RunDarwinBootstrap(e, opts); err != nil {
		// A12: do NOT print "ok" over a failed bootstrap.
		fmt.Fprintln(os.Stderr, "yolo-jail macos-user bootstrap:", err)
		return 1
	}
	fmt.Println("yolo-jail macos-user bootstrap ok")
	return 0
}

// parseDarwinBootstrapArgs reads the bootstrap's argv: nothing for a launch's or an installer
// capture's, macosuser.DarwinBootstrapSealedFlag for the sealed build act's (PPX-D48). Anything else
// is refused, since only yolo writes this argv.
func parseDarwinBootstrapArgs(args []string) (sealed bool, err error) {
	for _, a := range args {
		if a != macosuser.DarwinBootstrapSealedFlag {
			return false, fmt.Errorf("unexpected argument %q (usage: yolo internal darwin-bootstrap [%s])",
				a, macosuser.DarwinBootstrapSealedFlag)
		}
		sealed = true
	}
	return sealed, nil
}

// darwinBootstrapScopeHome is the sandbox account's home, whose boundary runDarwinBootstrap
// guards in the account mode. A var so a test can stand a temporary directory in for
// /Users/_yolojail.
var darwinBootstrapScopeHome = macosuser.SandboxHome

// darwinBootstrapRealHome is the run-as-you session's real home, paths.GuestRealHome: the
// launcher's YOLO_DARWIN_REAL_HOME when it names a directory this process's euid owns, else "".
// A var so a test can name one.
var darwinBootstrapRealHome = paths.GuestRealHome

// darwinBootstrapBoundaryHome is the home whose boundary this process judges workspace scope by,
// and whose owner the identity check requires it to run as (MMP-D7): a run-as-you session's real
// home when the launcher named one, else the sandbox account's.
func darwinBootstrapBoundaryHome() string {
	if h := darwinBootstrapRealHome(); h != "" {
		return h
	}
	return darwinBootstrapScopeHome()
}

// darwinBootstrapSelfHomeRefusal is the run-as-you bootstrap's own guard, nil in the account
// mode: run as you, it may generate only into the workspace's HOME, one of its homes, which
// the launcher names three ways (HOME, the sidecar, the workspace). A hand-run with HOME at your
// real home is refused before anything is created, which is what the account mode's identity
// check promised and the run-as-you identity (you) cannot.
//
// A RUN-AS-YOU CAPTURE OR FORK BUILD is the one other shape it admits (MMP-D22): no sidecar, the
// honest "this home is not a workspace's", and HOME the staging home of the staging tree it names
// as the workspace (macosuser.CaptureStagingHome), which is neither your real home nor holds it.
func darwinBootstrapSelfHomeRefusal() error {
	real := darwinBootstrapRealHome()
	if real == "" {
		return nil
	}
	home := firstNonEmptyEnv("JAIL_HOME", "HOME")
	sidecar := os.Getenv(entrypoint.DarwinHomeSidecarEnv)
	ws := os.Getenv("YOLO_DARWIN_WORKSPACE")
	if sidecar == "" && ws != "" && home != "" && filepath.IsAbs(ws) &&
		filepath.Clean(home) == macosuser.CaptureStagingHome(filepath.Clean(ws)) {
		if paths.WorkspaceScopeBreachUnder(home, real) != nil {
			return fmt.Errorf("refusing to generate into %s: as you, a capture's staging home may be "+
				"neither your home %s, nor hold it, nor sit in yolo's own directories — run `yolo capture` "+
				"instead", home, real)
		}
		return nil
	}
	// The workspace's HOME is the selected setup's (<workspace>/.yolo/setups/<setup>/home), or the
	// legacy <workspace>/.yolo/home while that is still the setup's (named-setups.md §9, SUP-D21):
	// either is one of the workspace's homes, and the sidecar must name the same one.
	want := ""
	if ws != "" && sidecar != "" && paths.IsWorkspaceHomeState(ws, sidecar) {
		want = filepath.Clean(sidecar)
	}
	if home == "" || want == "" || filepath.Clean(home) != want {
		if home == "" {
			home = "an unnamed HOME"
		}
		if want == "" {
			want = "<workspace>/.yolo/setups/<setup>/home"
		}
		return fmt.Errorf("refusing to generate into %s: as you, this command writes only into the "+
			"workspace's own home (%s), which a macos-user launch names for you — run `yolo` in the "+
			"workspace instead", home, want)
	}
	return nil
}

// darwinBootstrapEuid is os.Geteuid, a var so a test can stand in another identity.
var darwinBootstrapEuid = os.Geteuid

// darwinBootstrapIdentityRefusal refuses unless this process runs as the account that owns the
// boundary home (darwinBootstrapBoundaryHome): the sandbox account's in the account mode, yours
// in the run-as-you mode, so a run-as-you session needs no /Users/_yolojail at all. The uid is
// read off the home itself, because os/user falls back to $HOME in this cgo-free build. A home
// that cannot be read is refused too.
func darwinBootstrapIdentityRefusal() error {
	home := darwinBootstrapBoundaryHome()
	fi, err := os.Stat(home)
	if err != nil {
		return fmt.Errorf("cannot read the sandbox account's home %s (%v); this command runs only "+
			"as that account, inside a macos-user launch — run `yolo` in the workspace instead", home, err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot tell who owns the sandbox account's home %s; run `yolo` in the "+
			"workspace instead", home)
	}
	if euid := darwinBootstrapEuid(); uint32(euid) != st.Uid {
		return fmt.Errorf("refusing to run as uid %d: this command runs only as the sandbox account "+
			"that owns %s (uid %d), which a macos-user launch does for you — run `yolo` in the "+
			"workspace instead", euid, home, st.Uid)
	}
	return nil
}

// darwinBootstrapScopeBreach is runDarwinBootstrap's refusal: why this workspace may not take a
// .yolo, judged against the sandbox account's boundary, or nil.
func darwinBootstrapScopeBreach(workspace string) *paths.ScopeBreach {
	return paths.WorkspaceScopeBreachUnder(workspace, darwinBootstrapBoundaryHome())
}

// firstNonEmptyEnv returns the first environment variable in keys with a
// non-empty value, or "".
func firstNonEmptyEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// runInternalDaemon dispatches the hidden `yolo internal daemon <name>` group,
// callable in-process so a single yolo binary can serve as each one. The table is
// internaldaemon.Run, in a package of its own so a test binary that a launch self-execs
// as one of these daemons dispatches through the same list (that package says why).
func runInternalDaemon(args []string) int {
	return internaldaemon.Run(args)
}

// runJailKeeper is `yolo internal daemon jail-keeper`: a container jail's keeper
// (internal/cli/run/keeper.go), wired with what this package wires into a launch, since the E3
// config capture it runs at the jail's end lives here.
func runJailKeeper(args []string) int {
	return run.KeeperMain(args, run.KeeperSeams{CaptureOnTerminate: captureOnTerminateIn})
}

func init() {
	internaldaemon.JailKeeper = runJailKeeper
	internaldaemon.PackUpgrade = runPackUpgradeDaemon
}

// runMigrateHost retires host-side artifacts left by the pre-Go (Python)
// distribution, so `go install ./cmd/yolo` can land its binary. The Justfile
// `install` recipe runs it through `go run` immediately before `go install` —
// it cannot live in the installed binary's startup path, because the whole
// point is to unblock the install that produces that binary.
//
// Flags: --gobin=DIR (default: $GOBIN, else $GOPATH/bin); --name=LAUNCHER, the
// name the install writes in GOBIN (default yolo; any other leaves GOBIN/yolo alone).
func runMigrateHost(args []string) int {
	gobin, launcher := "", ""
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--gobin="):
			gobin = strings.TrimPrefix(a, "--gobin=")
		case strings.HasPrefix(a, "--name="):
			launcher = strings.TrimPrefix(a, "--name=")
		case len(a) > 0 && a[0] == '-':
			fmt.Fprintf(os.Stderr, "migrate-host: unknown flag %q\n", a)
			return 2
		default:
			fmt.Fprintf(os.Stderr, "migrate-host: unexpected argument %q\n", a)
			return 2
		}
	}

	if gobin == "" {
		resolved, err := hostmigrate.DefaultGOBIN()
		if err != nil {
			fmt.Fprintln(os.Stderr, "migrate-host:", err)
			return 1
		}
		gobin = resolved
	}

	m := hostmigrate.New(gobin)
	m.Launcher = launcher
	if _, err := m.Preflight(); err != nil {
		fmt.Fprintf(os.Stderr, "\nyolo-jail: cannot install over an existing file.\n  %v\n", err)
		return 1
	}
	return 0
}

// runConfigDump loads + merges the config for a workspace (default: cwd) via
// internal/config and prints the merged config as canonical snapshot JSON,
// followed by the validation errors/warnings. Used for differential testing
// and for eyeballing the merged shape.
//
// Flags: --strict (raise on malformed config), positional workspace dir.
func runConfigDump(args []string) int {
	strict := false
	workspace := ""
	for _, a := range args {
		switch {
		case a == "--strict":
			strict = true
		case len(a) > 0 && a[0] == '-':
			fmt.Fprintf(os.Stderr, "config-dump: unknown flag %q\n", a)
			return 2
		default:
			workspace = a
		}
	}
	if workspace == "" {
		if wd, err := os.Getwd(); err == nil {
			workspace = wd
		}
	}

	cfg, src, err := config.LoadConfigWithSources(workspace, strict, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config-dump:", err)
		return 1
	}
	// A REAL resolver, like check.go's sectionMergedConfig and the launch
	// preflight: with nil the known-loophole set is empty, so every name reads as
	// uninstalled and the enable-uninstalled rule fires a fatal for a config
	// both other callers accept. An oracle that disagrees with the thing it is an
	// oracle for is worse than no oracle.
	errs, warns := config.ValidateConfig(cfg, workspace, loopholes.NewResolver())
	// Located as the launch and `yolo check` locate them, for the same reason as the resolver.
	errs, warns = src.Annotate(errs), src.Annotate(warns)

	out := jsonx.NewOrderedMap()
	out.Set("config", config.RedactPrivateEnvValues(cfg))
	out.Set("errors", strAny(errs))
	out.Set("warnings", strAny(warns))
	snap, err := config.SnapshotJSON(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config-dump:", err)
		return 1
	}
	fmt.Println(snap)
	if len(errs) > 0 {
		return 1
	}
	return 0
}

func strAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// envMap turns os.Environ()'s KEY=VALUE slice into the map the entrypoint Env
// constructors take.
func envMap(environ []string) map[string]string {
	out := make(map[string]string, len(environ))
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// runNodeFloorSatisfied answers "is a Node meeting this floor available?" for the bootstrap's eager
// install and its refusal (docs/reference/agent-program-runtimes.md, OQ-AR2/OQ-AR3).
//
// Silent when satisfied. When NOT, it prints one line on stdout — the interpreters the resolution
// can see (entrypoint.DescribeAvailableNodes) — because OQ-AR3's refusal must name what is
// available and the bootstrap has no other way to learn it without re-implementing the store walk
// in shell. The bootstrap's first probe discards both streams; only its post-install probe keeps
// stdout, and only to quote it in the refusal. The floor is validated before it is used: a floor
// the comparison cannot handle exits 2 rather than reporting "not satisfied", because answering a
// malformed question with "no" would send the bootstrap into an install it cannot complete.
func runNodeFloorSatisfied(args []string, stdout io.Writer) int {
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "usage: yolo internal node-floor-satisfied <node-version>")
		return 2
	}
	if !packdecl.ValidNodeFloor(args[0]) {
		fmt.Fprintf(os.Stderr, "yolo internal node-floor-satisfied: %q is not a comparable Node version\n", args[0])
		return 2
	}
	if entrypoint.ResolveNodeForFloor(args[0]) == "" {
		fmt.Fprintln(stdout, entrypoint.DescribeAvailableNodes())
		return 1
	}
	return 0
}

// runInstallerCheck is `yolo internal installer-check <url> <file>`: silent with exit 0 when
// file, downloaded from url, is a script (internal/installerbody), and otherwise the launcher's
// refusal naming the URL, on errw, with exit 1, so the remedy's `&&` runs nothing. 2 for misuse or
// a file it cannot read.
func runInstallerCheck(args []string, errw io.Writer) int {
	if len(args) != 2 || args[0] == "" || args[1] == "" {
		fmt.Fprintln(errw, "usage: yolo internal "+packdecl.InstallerCheckVerb+" <url> <file>")
		return 2
	}
	url, path := args[0], args[1]
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(errw, "yolo internal %s: %v\n", packdecl.InstallerCheckVerb, err)
		return 2
	}
	defer f.Close()
	kind, err := installerbody.Classify(f)
	if err != nil {
		fmt.Fprintf(errw, "yolo internal %s: %v\n", packdecl.InstallerCheckVerb, err)
		return 2
	}
	if kind == installerbody.Script {
		return 0
	}
	fmt.Fprintf(errw, "  ⚠ installer URL is not a shell script — %s\n    %s\n    %s\n",
		installerbody.Why(kind), url, installerbody.Advice(kind))
	return 1
}

// noTerminalVerb is `yolo internal no-terminal [--timeout=SECONDS] [--kill-after=SECONDS] --
// <command> [args...]` (and its `--detach --log=FILE` form), the name the generated launchers
// call, spelled once in entrypoint (NoTerminalVerb) so the two cannot drift.
const noTerminalVerb = entrypoint.NoTerminalVerb

// runNoTerminal runs args after `--` with no controlling terminal and a /dev/null stdin, its
// stdout and stderr this process's, under the bound its flags give, and exits with its status
// (notty.Main: 128+N for a death by signal N, 124 for a run its --timeout ended, 127 for a command
// that could not start, 2 for misuse). A command stopped by a signal this verb forwarded to it ends
// the verb by that signal instead (notty.WrapperExit), so a Ctrl-C at an installer still stops the
// launcher that ran it. With `--detach --log=FILE` it starts the command in a session of its own,
// its output appended to FILE, and exits 0 without waiting: a launcher's background pre-launch
// refresh (docs/reference/program-delivery/rulings.md OQ-PD31).
func runNoTerminal(args []string) int { return notty.Main(noTerminalVerb, args) }

// runNodeFloorLaunchers is `yolo internal node-floor-launchers --pending=<dir> --launch=<dir>
// <bin>...`: the bootstrap's regeneration of the launchers of a floor it has just seen met (AR-L5;
// entrypoint.RegenerateFloorLaunchers does the work). Both directories are the bootstrap's baked
// values, never derived here, because macos-user runs the stage under `env -i`. Exit 0 when every
// record was finished or had nothing to finish, 1 when one could not be, naming it, and 2 on misuse.
func runNodeFloorLaunchers(args []string, out io.Writer) int {
	const usage = "usage: yolo internal node-floor-launchers --pending=<dir> --launch=<dir> <bin>..."
	var pending, launch string
	var bins []string
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--pending="):
			pending = strings.TrimPrefix(a, "--pending=")
		case strings.HasPrefix(a, "--launch="):
			launch = strings.TrimPrefix(a, "--launch=")
		case strings.HasPrefix(a, "--"):
			fmt.Fprintln(os.Stderr, usage)
			return 2
		default:
			bins = append(bins, a)
		}
	}
	if pending == "" || launch == "" || len(bins) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if err := entrypoint.RegenerateFloorLaunchers(pending, launch, bins, out); err != nil {
		fmt.Fprintf(os.Stderr, "yolo internal node-floor-launchers: %v\n", err)
		return 1
	}
	return 0
}

// runNativeSessionExec runs inside the existing account/Seatbelt boundary. It changes
// no HOME or credentials: only bootstrap-published identity/declared relocations.
func runNativeSessionExec(args []string) int {
	if len(args) < 3 || (args[1] != "launch" && args[1] != "provision") {
		fmt.Fprintln(os.Stderr, "invalid native session exec; retry yolo")
		return 2
	}
	lease, err := nativehome.Enter(args[0], args[1] == "launch")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot enter native session:", err, "— repair the private session path and retry yolo")
		return 1
	}
	defer lease.Close()
	if err = syscall.Exec(args[2], args[2:], os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "cannot execute native session:", err, "— check the command path and retry yolo")
		return 1
	}
	return 0
}
