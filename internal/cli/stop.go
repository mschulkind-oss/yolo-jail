package cli

// stop.go is `yolo stop`: end this workspace's running jail deliberately.
//
// The ordinary lifecycle needs this rarely — a jail lives while any session in it
// does, and the last one to leave tears it down (its keeper does, and --rm sweeps
// the container). `yolo stop` ends every session at once: a wedged session, a
// headless straggler, a jail whose shutdown process is gone. It is also the first half of the recommended replacement
// series — `yolo stop`, then an ordinary `yolo` launch — which is what every
// message that used to recommend the old `--new` flag now names instead
// (--new was removed in 0.9.0, recorded in CHANGELOG.md: its one-command
// replacement hid the kill).

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// stopRuntimeStopTimeoutSeconds is run.TeardownStopTimeoutSeconds, named here because stopJail's
// runner parameter shadows the run package. One grace, whether the keeper or `yolo stop` ends the
// jail.
const stopRuntimeStopTimeoutSeconds = run.TeardownStopTimeoutSeconds

// stopUsage is what `yolo stop --help` prints.
const stopUsage = `Usage: yolo stop [--setup <name>] [--force]

Stop this workspace's running jails: one per setup that runs one here, each
ended on its own technology and named in a "stopped <setup>" line. --setup
stops that one setup's jail alone. A jail an earlier yolo started for this
workspace, before jails were named per setup, is stopped too.

Rarely needed: a jail lives while any session in it does, and quitting the
last one tears it down. This ends every session at once — a wedged session, a
headless straggler, a jail whose shutdown process is gone — and it is the first half of
the recommended replacement series whenever a change cannot reach a running
jail:

    yolo stop && yolo -- <cmd>

Stopping IS the end of that jail's sessions; the next launch starts fresh. It
returns once the jail's teardown is done and its container is confirmed absent,
or fails if the runtime cannot confirm it. Idempotent: with nothing running it
says so and succeeds.

It waits up to about two minutes for the yolo process that shuts the jail down to finish,
streaming its output, and returns once that process is gone. One that outlasts that
wait is reported with its pid, its log and its last line, and the stop fails,
naming yolo stop --force as the escalation.
--force ends the jail now instead: it stops the container without the stop
grace and signals that process (SIGTERM, then SIGKILL), so one that will
not finish does not hold the stop up.

Container runtime commands are bounded at 60 seconds each. After removal it
waits up to 15 seconds for absence; each probe uses only the remaining budget.
A timed-out command may need up to one further second to close its output pipes.
A container that survives, or a runtime that cannot answer, makes the stop fail.

On the macos-user backend there is no container: it ends the workspace's
macos-user sessions and the yolo process that holds their host services, and
removes what such a process left behind if it died. --force is a container-backend
flag; the macos-user stop already signals that process.

A yolo host session runs no jail: it ends when the program it runs exits.

Flags:
  --setup <name>  Stop only this setup's jail (yolo setup list names them).
  -f, --force     End the jail now, without waiting out the jail's shutdown.
  --help, -h      Show this help.

Examples:
  yolo stop                           # release this workspace's jails
  yolo stop --setup seatbelt-self     # release one setup's jail
  yolo stop --force                   # end it now, shutdown process included
  yolo stop && yolo -- claude         # the replacement series, in full`

// runStop runs `yolo stop`.
func runStop(args []string) int {
	if answerHelp("stop", args, os.Stdout) {
		return 0
	}
	// Misuse exits non-zero with the pointer to this command's help (unknownflags.go), as `yolo ps`
	// and `yolo prune` do. Without it a flag this stop does not define was dropped and the command
	// reported its normal status — a request believed answered, and nothing done.
	if refuseUnknownFlags("stop", args, []string{"stop", "--force", "-f", "--setup", "--help", "-h"}, os.Stderr) {
		return 2
	}
	only, ok := stopSetupRequested(args, os.Stderr)
	if !ok {
		return 2
	}
	force := stopForceRequested(args)
	ws, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo stop: resolving the workspace: %v\n", err)
		return 1
	}
	// The timing gate rides the env opt-ins only — stop has no --timing of its
	// own to grow, and the person running it is often already asking "why is
	// everything slow".
	p := run.TimingLogFor(ws, os.Getenv, os.Stderr)
	var rc int
	if only != "" {
		rc = stopOneSetup(os.Stdout, os.Stderr, ws, only, stopExec, p, force)
	} else {
		rc = stopWorkspaceJails(os.Stdout, os.Stderr, ws, detectListingRuntime(ws), stopExec, p, force)
	}
	// D12, stop's small case of it: recording and REPORTING are different
	// questions. The spans are already in <ws>/.yolo/logs/host-perf.log; the table
	// prints only when the user asked for it on THIS invocation, which for stop
	// means the global --verbose / -v. An inherited YOLO_VERBOSE=1 (a shell
	// profile's "always on") records in silence — same rule the run pipeline's
	// timingReporting() states, same reason.
	if p != nil && explicitVerbose() {
		// Not dashed: TestUsageListsEveryParsedFlag reads `---`-prefixed
		// literals in handlers as flags, and a report header is not one.
		fmt.Fprintln(os.Stderr, "yolo stop timing:")
		p.Report(os.Stderr, time.Now())
	}
	return rc
}

// stopForceRequested reports whether this invocation asked for the escalated stop. A plain scan:
// --force consumes no value, and --setup's value is a setup name, which never begins with a dash.
func stopForceRequested(args []string) bool {
	return slices.Contains(args, "--force") || slices.Contains(args, "-f")
}

// stopSetupRequested is the setup `yolo stop --setup <name>` names, "" for a stop of every setup;
// the last --setup wins, as at a launch. ok is false, with the refusal printed, when a --setup has
// no value.
func stopSetupRequested(args []string, errw io.Writer) (name string, ok bool) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		fl, isSetup := readValueFlag(args, i, "--setup")
		if !isSetup {
			continue
		}
		if fl.err != nil {
			fmt.Fprintf(errw, "yolo stop: %v (a setup's name; `yolo setup list` names them)\n", fl.err)
			return "", false
		}
		name, i = fl.value, fl.last
	}
	return name, true
}

// stopExec is realStopExec behind a var, so a test can drive runStop against a fake runtime.
var stopExec = realStopExec

// Bound each runtime command, including probes of an unresponsive runtime.
var stopRuntimeCommandTimeout = 60 * time.Second

type stopCommandRunner func(argv []string, timeout time.Duration) (string, bool, int)

// realStopExec runs one runtime command within timeout, capturing stdout for the probes that
// read it. Returns (stdout, ran, exit code); a timeout is not an answered runtime probe.
func realStopExec(argv []string, timeout time.Duration) (string, bool, int) {
	var out strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.WaitDelay = time.Second
	cmd.Stdout = &out
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return out.String(), false, 1
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return out.String(), true, ee.ExitCode()
		}
		return "", false, 1
	}
	return out.String(), true, 0
}

// stopWorkspaceJails is `yolo stop` without --setup (named-setups-plan.md slice 6b): it stops
// every setup's jail in ws, saying `stopped <setup>` for each one it ended.
//
//   - The selected setup's jail first (workspaceSetup, the jail a launch from here would join), on
//     rt, the runtime the selection resolves, always: a stop with nothing running says so.
//   - Then each other setup with state under .yolo/setups (paths.SetupStateNames), by its
//     setup-qualified name, on its own technology (stopOtherSetupJail), when anything of its jail
//     is left (stopSetupJailKnown, run.JailKnown); one with nothing left is not mentioned.
//   - Then a jail an earlier yolo started under the workspace's legacy jail name
//     (runtime.FromWorkspace; SUP-D10), when anything of one is left (stopLegacyJailKnown). A
//     launch refuses while that legacy jail runs and names this stop, so the stop must reach it.
//
// The status is the first failure's, else 0.
func stopWorkspaceJails(stdout, stderr io.Writer, ws, rt string,
	run stopCommandRunner, p *perf.Log, force bool) int {
	selected := workspaceSetup()
	// The selected setup's "No jail running" line is held back, and printed only when no other jail
	// of the workspace was found either: beside a stop that did end one it named a setup that ran
	// nothing (the Mac run of 2026-11-09, W-SU1).
	var noJail string
	rc := stopSetupJailHolding(stdout, stderr, ws, selected, rt, run, p, force, &noJail)
	foundOther := false
	user, problems := userSetupTables()
	for _, name := range paths.SetupStateNames(ws) {
		if name == selected.Name {
			continue
		}
		src, found := stopOtherSetupJail(stdout, stderr, ws, name, user, problems, run, p, force)
		foundOther = foundOther || found
		if rc == 0 {
			rc = src
		}
	}
	if legacy := runtime.FromWorkspace(ws); legacy != stopJailNameFor(ws, selected) {
		lrt, left := rt, stopLegacyJailKnown(legacy)
		if !left {
			lrt, left = stopLeftoverContainerFind(legacy, rt, run)
		}
		if left {
			foundOther = true
			fmt.Fprintf(stdout, "Stopping the jail an earlier yolo started for this workspace (%s).\n", legacy)
			if lrc := stopJail(stdout, stderr, ws, legacy, lrt, run, p, force); rc == 0 {
				rc = lrc
			}
		}
	}
	if noJail != "" && !foundOther {
		fmt.Fprint(stdout, noJail)
	}
	return rc
}

// stopLeftoverContainer finds a container named cname whose runtime nothing of yolo's records:
// under the legacy jail name, an older yolo's jail that exited without its container being removed,
// or whose keeper record and tracking file are gone (review M2), which a launch refuses on; under a
// setup that is no longer defined, the jail whose technology its setup no longer says (review m4).
// It asks rt when rt is a container runtime, then each other container runtime on PATH
// (stopLookPath), and answers the runtime that holds one.
func stopLeftoverContainer(cname, rt string, run stopCommandRunner) (string, bool) {
	var asked []string
	for _, r := range []string{rt, "podman", "container"} {
		if (r != "podman" && r != "container") || slices.Contains(asked, r) {
			continue
		}
		if r != rt {
			if _, err := stopLookPath(r); err != nil {
				continue
			}
		}
		asked = append(asked, r)
		if _, exists, answered := probeJailPresence(r, cname, run, stopRuntimeCommandTimeout); answered && exists {
			return r, true
		}
	}
	return "", false
}

// stopLookPath is exec.LookPath behind a var, for the tests: which other container runtime the
// stop asks for a container whose runtime nothing records.
var stopLookPath = exec.LookPath

// stopLeftoverContainerFind is stopLeftoverContainer behind a var, for the tests whose runtime
// answers every name alike and so would find a container that is not there.
var stopLeftoverContainerFind = stopLeftoverContainer

// stopOneSetup is `yolo stop --setup <name>` (named-setups-plan.md slice 6b): the jail of that one
// setup in ws, on its own technology, whatever is selected. A name that is not a built-in or one
// of the user's setups is refused with the launch's own message (exit 2, as a misused flag).
func stopOneSetup(stdout, stderr io.Writer, ws, name string,
	run stopCommandRunner, p *perf.Log, force bool) int {
	user, problems := userSetupTables()
	s, err := setupLookup(name, user, problems)
	if err != nil {
		fmt.Fprintf(stderr, "yolo stop: %v\n", err)
		return 2
	}
	return stopSetupJail(stdout, stderr, ws, s, s.Backend(), run, p, force)
}

// stopOtherSetupJail stops the jail of setup name, one that has state in ws but is not the
// selected one, when anything of that jail is left. Its technology is the setup's; a setup that
// is no longer defined is answered by the runtime its keeper recorded launching it on, else by the
// container runtime that holds a container of its name (stopLeftoverContainerFind), and, with
// neither, its jail is reported with the one command that lets the stop reach it. found reports
// whether anything of that jail was left, so the stop asked about it.
func stopOtherSetupJail(stdout, stderr io.Writer, ws, name string, user map[string]setup.Setup,
	problems []string, run stopCommandRunner, p *perf.Log, force bool) (int, bool) {
	cname := runtime.JailName(ws, name)
	if !stopSetupJailKnown(cname) {
		return 0, false
	}
	s, err := setupLookup(name, user, problems)
	if err == nil {
		return stopSetupJail(stdout, stderr, ws, s, s.Backend(), run, p, force), true
	}
	rt := ""
	if _, known := launchedRuntime(cname); !known {
		found, ok := stopLeftoverContainerFind(cname, "", run)
		if !ok {
			fmt.Fprintf(stderr, "yolo stop: something of setup %s's jail (%s) is left in this workspace, but %s "+
				"is not defined any more, so which technology runs it is not known (%v). Define it again from the "+
				"built-in setup it ran on, then run `yolo stop` again:\n    yolo setup new %s --from %s\n"+
				"The built-in setups that run a jail are %s.\n",
				name, cname, name, err, name, setup.Default(goruntime.GOOS).Name, strings.Join(jailSetupNames(), ", "))
			return 1, true
		}
		rt = found
	}
	rc, ended := stopJailEnded(stdout, stderr, ws, cname, rt, run, p, force)
	if ended {
		fmt.Fprintf(stdout, "stopped %s\n", name)
	}
	return rc, true
}

// jailSetupNames is the built-in setups that run a jail (every kind but host), by name.
func jailSetupNames() []string {
	var names []string
	for _, s := range setup.BuiltIns() {
		if s.Kind() != setup.KindHost {
			names = append(names, s.Name)
		}
	}
	return names
}

// stopSetupJail stops the jail of setup s in ws, on rt, and says `stopped <setup>` when it ended
// one. A host setup runs no jail: a `yolo host` session is the program it runs, which ends when
// that program exits, so the stop says so for the one asked about by name and stops nothing.
func stopSetupJail(stdout, stderr io.Writer, ws string, s setup.Setup, rt string,
	run stopCommandRunner, p *perf.Log, force bool) int {
	return stopSetupJailHolding(stdout, stderr, ws, s, rt, run, p, force, nil)
}

// stopSetupJailHolding is stopSetupJail, holding back the "No jail running" line as
// stopJailEndedHolding does.
func stopSetupJailHolding(stdout, stderr io.Writer, ws string, s setup.Setup, rt string,
	run stopCommandRunner, p *perf.Log, force bool, noJail *string) int {
	if s.Kind() == setup.KindHost && s.RunAs != setup.RunAsYoloAccount {
		fmt.Fprintf(stdout, "%s runs no jail to stop: a `yolo host` session ends when the program it runs "+
			"exits; end that program in its terminal.\n", s.Name)
		return 0
	}
	if rt == "" && s.RunAs == setup.RunAsYoloAccount {
		rt = "macos-user"
	}
	rc, ended := stopJailEndedHolding(stdout, stderr, ws, stopJailNameFor(ws, s), rt, run, p, force, noJail)
	if ended {
		fmt.Fprintf(stdout, "stopped %s\n", s.Name)
	}
	return rc
}

// stopJailNameFor is run.JailNameFor, outside the functions whose runner parameter is named run.
// probeLaunchLockHolder is run.ProbeLaunchLockHolder for a caller whose parameter is named run.
func probeLaunchLockHolder(cname string) (string, bool) { return run.ProbeLaunchLockHolder(cname) }

func stopJailNameFor(ws string, s setup.Setup) string { return run.JailNameFor(ws, s) }

// stopLegacyJailKnown and stopSetupJailKnown are run.JailKnown behind vars, for the tests: is
// anything left of the legacy jail, or of a setup's jail other than the selected one.
var (
	stopLegacyJailKnown = run.JailKnown
	stopSetupJailKnown  = run.JailKnown
)

// stopMacosUserJailKnown is run.JailKnown behind a var, for the tests: whether a macos-user stop
// has a jail to end, asked before it ends one, so it can say it stopped it.
var stopMacosUserJailKnown = run.JailKnown

// stopJail is stop's testable core, for the jail named cname (jailname.go's name: the selected
// setup's, or the legacy name of a jail an older yolo started). A RUNNING container is stopped gracefully
// (the runtime's own TERM-then-KILL discipline; the launcher's --rm removes
// the container as it exits, so the next launch is fresh by construction). A
// absent container is SUCCESS: stop is idempotent. A stopped leftover must be
// removed and absence verified, so it cannot block the next launch.
//
// rt is the runtime the config and YOLO_RUNTIME resolve. The one the jail's keeper recorded
// launching it on goes ahead of it (launchedRuntime, JL-D79): a jail launched with
// YOLO_RUNTIME=container in a workspace whose default is podman runs where podman cannot see it.
//
// p is the optional timing collector; a nil p makes every span a no-op, which
// is the everyday off state. force is `yolo stop --force`: the container stop drops
// its grace and the keeper's teardown is not waited out (finishStop signals instead).
func stopJail(stdout, stderr io.Writer, ws, cname, rt string,
	run stopCommandRunner, p *perf.Log, force bool) int {
	rc, _ := stopJailEnded(stdout, stderr, ws, cname, rt, run, p, force)
	return rc
}

// stopJailEnded is stopJail, also saying whether it ended a jail: one running, ending, or a
// leftover container of the name, or (macos-user) a jail of which anything was left
// (stopMacosUserJailKnown). A stop that found nothing, or failed, ended none. `yolo stop` says
// `stopped <setup>` for each one ended (stopSetupJail).
func stopJailEnded(stdout, stderr io.Writer, ws, cname, rt string,
	run stopCommandRunner, p *perf.Log, force bool) (int, bool) {
	return stopJailEndedHolding(stdout, stderr, ws, cname, rt, run, p, force, nil)
}

// stopJailEndedHolding is stopJailEnded, except that with a non-nil noJail the "No jail running"
// line for a stop that found nothing is not printed: *noJail is set to it instead, for
// stopWorkspaceJails to print only when no other jail of the workspace was found either.
func stopJailEndedHolding(stdout, stderr io.Writer, ws, cname, rt string,
	run stopCommandRunner, p *perf.Log, force bool, noJail *string) (int, bool) {
	launched, known := launchedRuntime(cname)
	if known && launched != rt {
		if rt != "" {
			fmt.Fprintf(stdout, "This workspace's jail was launched on %s, so this stop asks %s, not %s.\n",
				launched, launched, rt)
		}
		rt = launched
	}
	if rt == "" {
		fmt.Fprintln(stderr, "yolo stop: neither podman nor Apple's `container` is on PATH, so there is no jail to stop. Run `yolo check` to see what is missing.")
		return 1, false
	}
	if rt == "macos-user" {
		// NO CONTAINER, AND STILL SOMETHING TO STOP (docs/reference/jail-keeper.md
		// JL-D44): the workspace's macos-user keeper and every session of it, the remedy a refused
		// arrival at an unkept key names. It signals them, streams the keeper's teardown, and removes
		// what a dead keeper left. --force is a container-backend flag: this path already signals its
		// keeper (StopMacosUser).
		was := stopMacosUserJailKnown(cname)
		rc := stopMacosUser(stdout, stderr, ws, cname)
		return rc, rc == 0 && was
	}

	// Is anything actually running? `stop` on a non-existent container errors,
	// and an erroring stop would make the stop-then-launch series fail on its
	// first, idempotent half.
	sp := p.Span("stop.inspect")
	running, ran, rc := probeJailRunning(rt, cname, run)
	sp.End()
	if !ran {
		fmt.Fprintf(stderr, "yolo stop: the %s runtime did not complete: `%s` is not on PATH, would not "+
			"start, or timed out. Check that the runtime is installed and responsive, then run `yolo stop` again.\n", rt, rt)
		return 1, false
	}
	if rt == "container" && rc != 0 { // parity: HonoredBy — `container ls` is AC's answer, and a failed one is "could not ask", where podman's failed inspect is "no such container"
		fmt.Fprintf(stderr, "yolo stop: `container ls` failed (rc %d), so whether this workspace's jail "+
			"(%s) is running is not known. `container ls` shows why; `container stop %s` stops the jail.\n",
			rc, cname, cname)
		return 1, false
	}
	// The keeper's log as it stands before the stop, so the teardown streamed below is the one this
	// stop causes (run.FinishStop).
	logFrom := keeperLogOffset(cname)
	if !running {
		// A jail whose container is gone and whose keeper is still ending it: the stop waits for that
		// teardown, as it waits for the one it causes, so the next launch finds it done.
		if keeperAlive(cname) {
			fmt.Fprintf(stdout, "This workspace's jail (%s) is already ending.\n", cname)
			if frc := finishStop(stdout, stderr, ws, cname, rt, logFrom, stopCapture(stderr), force); frc != 0 {
				return frc, false
			}
			// A keeper that drained cleanly has proven the container gone (CBT-D8).
			if !force && keeperDrainedClean(cname) {
				return 0, true
			}
			// The keeper's teardown is done; the container may still be there (see stopContainerGone).
			grc := stopContainerGone(stdout, stderr, rt, cname, run, p, force)
			return grc, grc == 0
		}
		// A container of this name that EXISTS but is not running is not "no jail": it holds the
		// name, so the next launch's create is refused (the wedge of a --rm container whose runtime
		// never removed it). End it, or report that it would not go.
		state, exists, answered := probeJailExists(rt, cname, run)
		switch {
		case !answered:
			stopCouldNotAsk(stderr, rt, cname)
			return 1, false
		case exists:
			lrc := endLeftoverJail(stdout, stderr, rt, cname, state, force, run, p)
			return lrc, lrc == 0
		}
		// A launch or apply parked on this workspace's lock (an approval prompt left open in another
		// terminal) holds no container, so the stop would otherwise say nothing about it. The probe
		// does not wait, and it is printed here rather than held back, because it is a fact of its own.
		if holder, held := probeLaunchLockHolder(cname); held {
			fmt.Fprintln(stdout, holder)
		}
		line := fmt.Sprintf("No jail running for this workspace (%s).\n", cname)
		if noJail != nil {
			*noJail = line
		} else {
			fmt.Fprint(stdout, line)
		}
		return 0, false
	}

	// Why, for every session the stop ends, recorded before it (recordYoloStop): each prints it
	// once its own session is cut short.
	recordYoloStop(cname)
	sp = p.Span("stop.stop_container")
	// The keeper stops a container with the same grace this does (run.TeardownStopTimeoutSeconds):
	// whatever ends a jail, the runtime gives it the same moment to exit before SIGKILL. Apple
	// Container's `container stop` takes no grace, so only podman gets the flag. --force gives the
	// runtime no grace at all: the jail ends now, and the keeper is signalled in finishStop.
	stopGrace := stopRuntimeStopTimeoutSeconds
	if force {
		stopGrace = 0
	}
	stopArgv := []string{rt, "stop", cname}
	if rt != "container" {
		stopArgv = []string{rt, "stop", "-t", strconv.Itoa(stopGrace), cname}
	}
	_, ran, rc = run(stopArgv, stopRuntimeCommandTimeout)
	sp.End()
	if !ran {
		if force && rt == "podman" {
			if stopContainerGone(stdout, stderr, rt, cname, run, p, true) != 0 {
				return 1, false
			}
		} else {
			fmt.Fprintf(stderr, "yolo stop: `%s stop %s` failed (rc %d); any message the runtime printed above "+
				"says why. `yolo stop` again retries it.\n", rt, cname, rc)
			return 1, false
		}
	}
	if rc != 0 {
		// A NON-ZERO EXIT IS NOT BY ITSELF A FAILED STOP (JL-D82). Podman's SIGKILL/--rm path
		// commonly exits 125 with the container already gone; judged on the exit status alone this
		// would skip the keeper's teardown and report a jail that in fact ended. Judge it the way the
		// keeper does: by the existence PROBE. Only a container the runtime still reports running is
		// a failed stop; one it cannot answer for is not proof of anything (JL-P3: "could not ask" is
		// never "gone"), and is reported as the failure it may be.
		if !probeJailGoneAfterStop(rt, cname, run) {
			// An explicit Podman --force stop that remains unresolved gets one force-removal
			// attempt. Its post-removal guard may recover only a fully identified exec monitor;
			// confirmed typed absence remains the only success condition.
			if force && rt == "podman" {
				if stopContainerGone(stdout, stderr, rt, cname, run, p, true) != 0 {
					return 1, false
				}
			} else {
				fmt.Fprintf(stderr, "yolo stop: `%s stop %s` failed (rc %d); any message the runtime printed "+
					"above says why. `yolo stop` again retries it.\n", rt, cname, rc)
				return 1, false
			}
		}
	}
	// THE TEARDOWN, before the stop returns (docs/reference/jail-keeper.md JL-D25):
	// the jail's keeper runs it and this streams it, and a jail whose keeper died gets it from here
	// (JL-D30). Returning at the runtime's stop would let the next launch, or a `yolo config diff`,
	// meet a teardown still running.
	sp = p.Span("stop.keeper_teardown")
	// Whether a live keeper holds this jail BEFORE finishStop: only that keeper's clean drain proves
	// the container gone (CBT-D8). A forced stop, an unkept jail and a jail with no keeper keep the
	// trailing probe.
	keeperHeld := !force && keeperAlive(cname)
	frc := finishStop(stdout, stderr, ws, cname, rt, logFrom, stopCapture(stderr), force)
	sp.End()
	if frc != 0 {
		return frc, false
	}
	// The runtime's stop and the keeper's teardown can each return cleanly while a container of the
	// name is still there, so neither is proof the jail ended. Judge the stop by the container's
	// EXISTENCE before saying so (stopContainerGone), except after a live keeper's clean drain: its
	// confirmGone already asked, and a keeper that could not prove it leaves its start record (CBT-D8).
	if keeperHeld && keeperDrainedClean(cname) {
		fmt.Fprintf(stdout, "Stopped %s. The next yolo launch starts fresh.\n", cname)
		return 0, true
	}
	if rc := stopContainerGone(stdout, stderr, rt, cname, run, p, force); rc != 0 {
		return rc, false
	}
	fmt.Fprintf(stdout, "Stopped %s. The next yolo launch starts fresh.\n", cname)
	return 0, true
}

// finishStop is run.FinishStop behind a var, so a test can pin that the stop reaches it.
var finishStop = run.FinishStop

// stopMacosUser is run.StopMacosUser behind a var, so a test can pin that a macos-user stop reaches
// it.
var stopMacosUser = run.StopMacosUser

// probeJailRunning asks rt whether cname is running. ran is false when the runtime could not provide a
// trustworthy running state, and rc is the runtime's exit status. Podman's typed inspect prevents a
// same-named volume from being mistaken for a container. If inspect fails, the typed existence probe
// distinguishes a missing container from one whose running state is unknown. Apple Container's
// `container inspect` takes no --format, so `container ls` answers whether the jail is running.
func probeJailRunning(rt, cname string, run stopCommandRunner) (running, ran bool, rc int) {
	if rt == "container" { // parity: HonoredBy — `container ls` lists the running containers, the question podman's template inspect answers
		out, ran, rc := run([]string{"container", "ls"}, stopRuntimeCommandTimeout)
		_, live := runtime.ParseContainerLsLive(out)[cname]
		return ran && rc == 0 && live, ran, rc
	}
	state, ran, rc := run([]string{rt, "inspect", "--type", "container", "--format", "{{.State.Running}}", cname}, stopRuntimeCommandTimeout)
	if !ran || rc != 0 {
		_, exists, answered := probeJailPresence(rt, cname, run, stopRuntimeCommandTimeout)
		if answered && !exists {
			return false, true, 0
		}
		return false, false, rc
	}
	switch strings.TrimSpace(state) {
	case "true":
		return true, true, 0
	case "false":
		return false, true, 0
	default:
		return false, false, rc
	}
}

// stopJailGoneWait and stopJailGonePoll are probeJailGoneAfterStop's bound and poll: the session
// attach's own (run.JailGoneWait, run.JailGonePoll), held here as vars so a test need not wait
// them out.
var (
	stopJailGoneWait = run.JailGoneWait()
	stopJailGonePoll = run.JailGonePoll()
)

// probeJailGoneAfterStop answers, for a stop whose runtime stop returned non-zero, whether cname's
// jail is gone: run.JailGoneAfterItsEnd over this file's own runtime runner. A runtime that could
// not be run, or (Apple Container) could not answer, is "could not ask" and never "gone" (JL-P3),
// as the pre-stop probe reads it, so the caller reports the possible failure it is. Apple
// Container's `container ls` also keeps listing a jail for a moment after its stop returns
// (JL-D83), which the bounded wait covers; podman's one answer stands, so it is asked once.
func probeJailGoneAfterStop(rt, cname string, runCmd stopCommandRunner) bool {
	return run.JailGoneWithin(rt, stopJailGoneWait, stopJailGonePoll, func() (running, answered bool) {
		running, ran, rc := probeJailRunning(rt, cname, runCmd)
		if !ran || (rt == "container" && rc != 0) { // parity: HonoredBy — a failed `container ls` is "could not ask", where podman's failed inspect is "no such container"
			return false, false
		}
		return running, true
	})
}

// probeJailExists asks rt whether a container of cname's name exists in ANY state, and in which
// state: the gate that stops `yolo stop` calling a container that exists but is not running "no
// jail". The state is the runtime's own word ("exited", "created", "stopped"). answered is false
// when the runtime could not be asked; exists is true only when it answered and the container is
// there. Podman container exists distinguishes absence (1) from runtime failure;
// Apple Container's `container ls` lists running ONLY, so existence is its `--all` listing, whose
// STATE column names the state.
func probeJailExists(rt, cname string, run stopCommandRunner) (state string, exists, answered bool) {
	state, exists, answered = probeJailPresence(rt, cname, run, stopRuntimeCommandTimeout)
	if rt == "container" || !answered || !exists {
		return state, exists, answered
	}
	out, ran, rc := run([]string{rt, "inspect", "--type", "container", "--format", "{{.State.Status}}", cname}, stopRuntimeCommandTimeout)
	if !ran || rc != 0 || strings.TrimSpace(out) == "" {
		return "unknown", true, true
	}
	return strings.TrimSpace(out), true, true
}

// probeJailPresence spends one command on existence only. Podman state diagnostics must not
// hold up absence polling; Apple Container's listing already includes state.
func probeJailPresence(rt, cname string, run stopCommandRunner, timeout time.Duration) (state string, exists, answered bool) {
	if rt == "container" { // parity: HonoredBy — `container ls` lists running containers only; `--all` is the existence question `podman ps -a` answers
		out, ran, rc := run([]string{"container", "ls", "--all"}, timeout)
		if !ran || rc != 0 {
			return "", false, false
		}
		for _, line := range strings.Split(out, "\n") {
			parts := strings.Fields(line)
			if len(parts) == 0 || parts[0] != cname {
				continue
			}
			if len(parts) > 4 {
				return parts[4], true, true
			}
			return "present", true, true
		}
		return "", false, true
	}
	_, ran, rc := run([]string{rt, "container", "exists", cname}, timeout)
	if !ran || (rc != 0 && rc != 1) {
		return "", false, false
	}
	if rc == 1 {
		return "", false, true
	}
	return "present", true, true
}

// endLeftoverJail ends a container of the jail's name that EXISTS but is not running, so it cannot
// hold the name against the next launch. force escalates to the runtime's forceful removal
// (`rm --force`), which is what a container whose process the OCI runtime cannot kill needs. The
// removal is judged by the existence probe, never by its own exit status (JL-D82); a container it
// cannot remove is reported as the failure it is, with the next step named.
func endLeftoverJail(stdout, stderr io.Writer, rt, cname, state string, force bool,
	run stopCommandRunner, p *perf.Log) int {
	fmt.Fprintf(stdout, "The jail container of this workspace (%s) exists in state %q and would block "+
		"the next launch; ending it.\n", cname, state)
	sp := p.Span("stop.remove_leftover")
	argv := []string{rt, "rm", cname}
	if force {
		argv = []string{rt, "rm", "--force", cname}
	}
	_, ran, rc := run(argv, stopRuntimeCommandTimeout)
	sp.End()
	attemptExecMonitorRecoveryAfterRemoval(rt, cname, force, run)
	gone, now := waitForJailContainerGone(rt, cname, run)
	if gone {
		fmt.Fprintf(stdout, "Ended the leftover container %s. The next yolo launch starts fresh.\n", cname)
		return 0
	}
	if !ran {
		fmt.Fprintf(stderr, "yolo stop: `%s rm %s` could not be run, so the container that would block "+
			"the next launch may still be there. %s\n", rt, cname, leftoverRemoveHint(rt, cname))
		return 1
	}
	if now == "" {
		fmt.Fprintf(stderr, "yolo stop: `%s rm %s` ran (rc %d), but whether the container is gone could "+
			"not be asked. %s\n", rt, cname, rc, leftoverRemoveHint(rt, cname))
		return 1
	}
	fmt.Fprintf(stderr, "yolo stop: %s's container is still there in state %q after `%s rm %s` "+
		"(rc %d), so the next launch would be refused. %s\n", cname, now, rt, cname, rc,
		leftoverRemoveHint(rt, cname))
	return 1
}

// leftoverRemoveHint names the runtime-owned recovery step; no host process is signalled.
func leftoverRemoveHint(rt, cname string) string {
	if rt == "container" {
		return fmt.Sprintf("Run `container rm --force %s`; if it still fails, restart Apple Container and retry.", cname)
	}
	return fmt.Sprintf("Run `podman rm -f %s`; if it still fails, ask the runtime administrator to diagnose the container before retrying `yolo stop`.", cname)
}

// stopGonePoll and stopGoneWait bound stopContainerGone's looks for the container to disappear,
// after runtime-owned removal. Vars so a test need not
// wait them out.
var (
	stopGonePoll = 100 * time.Millisecond
	stopGoneWait = 15 * time.Second
)

// stopContainerGone verifies absence before success. Runtime stop and keeper teardown
// returning cleanly do not prove that the container's name has been released.
func stopContainerGone(stdout, stderr io.Writer, rt, cname string,
	run stopCommandRunner, p *perf.Log, explicitForce bool) int {
	_, exists, answered := probeJailPresence(rt, cname, run, stopRuntimeCommandTimeout)
	if answered && !exists {
		return 0
	}
	if !answered {
		stopCouldNotAsk(stderr, rt, cname)
		return 1
	}
	sp := p.Span("stop.remove_container")
	forceRemoveJailContainer(rt, cname, run)
	sp.End()
	attemptExecMonitorRecoveryAfterRemoval(rt, cname, explicitForce, run)
	gone, leftover := waitForJailContainerGone(rt, cname, run)
	if gone {
		return 0
	}
	if leftover == "" {
		stopCouldNotAsk(stderr, rt, cname)
		return 1
	}
	stopStillThere(stderr, rt, cname, leftover)
	return 1
}

// attemptExecMonitorRecoveryAfterRemoval tries only after an explicit user force request leaves a
// local Podman container present or unobservable after removal. Internal `rm --force` during an
// ordinary stop does not grant host-process signaling authority; the helper itself rechecks all
// runtime, process, and child identities before its pidfd signal.
func attemptExecMonitorRecoveryAfterRemoval(rt, cname string, explicitForce bool, run stopCommandRunner) {
	if !explicitForce || rt != "podman" {
		return
	}
	_, exists, answered := probeJailPresence(rt, cname, run, stopRuntimeCommandTimeout)
	if !answered || exists {
		stopExecMonitorRecovery(rt, cname, run)
	}
}

// forceRemoveJailContainer removes cname's container by force, running or not: this is `yolo stop`,
// which was already asked to end this jail, so a leftover that still runs is removed rather than
// left. Its own status is not the answer; waitForJailContainerGone judges the removal.
func forceRemoveJailContainer(rt, cname string, run stopCommandRunner) {
	run([]string{rt, "rm", "--force", cname}, stopRuntimeCommandTimeout)
}

// waitForJailContainerGone waits, within stopGoneWait, for the runtime to answer that no container
// of cname's name exists, reporting presence (or the last Apple Container state). Each command
// is capped to the remaining budget, plus realStopExec's pipe-closing WaitDelay. A runtime that
// cannot be asked is never "gone" (JL-P3).
func waitForJailContainerGone(rt, cname string,
	run stopCommandRunner) (gone bool, state string) {
	deadline := time.Now().Add(stopGoneWait)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false, state
		}
		s, exists, answered := probeJailPresence(rt, cname, run, min(remaining, stopRuntimeCommandTimeout))
		if answered && !exists {
			return true, ""
		}
		if !answered {
			return false, ""
		}
		state = s
		if remaining = time.Until(deadline); remaining <= 0 {
			return false, state
		}
		time.Sleep(min(stopGonePoll, remaining))
	}
}

// stopCouldNotAsk reports a stop that cannot prove the jail gone because the runtime would not
// answer the existence probe. "Could not ask" is never "gone" (JL-P3), so the stop is not a
// success; it names the runtime's own listing and the retry.
func stopCouldNotAsk(stderr io.Writer, rt, cname string) {
	listing := rt + " ps -a"
	if rt == "container" {
		listing = "container ls --all"
	}
	fmt.Fprintf(stderr, "yolo stop: whether this workspace's jail container %s is gone could not be "+
		"asked (`%s` did not answer), so this stop cannot say it ended the jail. `%s` shows it; "+
		"`yolo stop` again retries.\n", cname, rt, listing)
}

// stopStillThere reports a stop that could not end a container of the jail's name, naming its exact
// state and the next step that clears the wedge.
func stopStillThere(stderr io.Writer, rt, cname, state string) {
	if state == "" {
		state = "unknown"
	}
	fmt.Fprintf(stderr, "yolo stop: this workspace's jail container %s is still there in state %q "+
		"after `yolo stop` tried to end it, so the next launch would be refused by its name. %s\n",
		cname, state, leftoverRemoveHint(rt, cname))
}

// launchedRuntime is the runtime the jail named cname was launched on, from its keepers' start
// records (run.LaunchedRuntime): a container runtime, or macos-user; ok is false when no record
// names one of them.
func launchedRuntime(cname string) (string, bool) {
	rt, ok := run.LaunchedRuntime(cname)
	if !ok || !slices.Contains(paths.AllRuntimes, rt) {
		return "", false
	}
	return rt, true
}

// stopCapture is the E3 config capture `yolo stop` hands the reap of an unkept jail, as a launch is
// handed it (commands.go).
func stopCapture(stderr io.Writer) func(workspace, home, rt string) {
	return func(workspace, home, rt string) {
		captureOnTerminateIn(workspace, home, rt, func(msg string) { fmt.Fprintln(stderr, "Warning: "+msg) })
	}
}

// recordYoloStop records, for the sessions a stop of cname's jail ends, that `yolo stop` ended it
// (run.RecordJailStop). Outside stopJail because that function's runner parameter is named run.
func recordYoloStop(cname string) {
	run.RecordJailStop(cname, run.YoloStopReason(os.Getpid()))
}

// keeperLogOffset and keeperAlive are run.KeeperLogOffset and run.KeeperAlive, outside stopJail for
// recordYoloStop's reason.
func keeperLogOffset(cname string) int64 { return run.KeeperLogOffset(cname) }

var keeperAlive = run.KeeperAlive

// keeperDrainedClean is run.KeeperDrainedClean behind a var, so a test can pin that a clean drain
// skips the trailing existence probe and nothing else does.
var keeperDrainedClean = run.KeeperDrainedClean
