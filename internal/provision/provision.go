// Package provision produces the jail's PROVISIONING STAGE and owns the one literal
// that reports its failure.
//
// THE STAGE is the imperative provisioning step a launch runs INSIDE the jail, after the
// package floor exists and before the agent starts: the store prune, `mise install`, and
// the generated bootstrap script that npm-installs MCP tools and installs — or refuses the
// launch over — a Node floor a selected pack declares (RefusedStatus). The word is
// docs/reference/macos-user-provisioning.md's; it is not a config key and it names nothing a
// user types.
//
// WHY IT IS A PACKAGE OF ITS OWN. Two backends run the stage and they cannot see each
// other: the container composes it into the `bash -c` its argv hands podman
// (internal/cli/run), and macos-user runs it as a separate confined process
// (internal/macosuser), which imports internal/cli/run in neither direction and must not.
// A second copy of these bytes is a second answer to "what does provisioning do" — and the
// half of it that matters most, the FailedMarker below, already has a reader in a third
// package.
//
// ⚠ THE MARKER IS A CROSS-PROCESS CONTRACT WITH THREE READERS, only one of which is Go.
// jailcontent.ReadProvisioningFailed greps the startup log for it to decide whether the
// briefing shows its banner; the built-in diagnosing-the-jail skill tells every agent to
// look for exactly this string; and a human reads it in the log. It is defined HERE, once,
// beside the producer that writes it, so a rename is a compile error in the reader rather
// than a jail that reports itself healthy after a failed provision.
package provision

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// FailedMarker is the literal the stage writes to the startup log when provisioning
// exits non-zero, and the literal jailcontent.ReadProvisioningFailed greps for. See the
// package comment for the three readers.
const FailedMarker = "PROVISIONING FAILED"

// RefusedStatus is the ONE exit status a provisioning step uses to REFUSE the launch, and
// the input status Script translates to StageRefusedStatus — non-interactively, at a terminal,
// with nobody asked. Every other non-zero status keeps degrading exactly as it did.
//
// It exists for docs/reference/agent-program-runtimes.md's OQ-AR3: a selected pack declares a
// program whose Node floor nothing satisfies, even after the stage tried to install one, and
// the ruling is that "the jail does not start" — with no escape hatch. Before this status the
// bootstrap's refusal was an ordinary `exit 1`, which Script degraded like any other failed
// step, so the target command ran anyway, which is the unready jail the ruling forbids.
//
// 78 is sysexits.h's EX_CONFIG ("something was found in an unconfigured or misconfigured
// state"). The value only has to be one that no OTHER step produces by accident, since a
// collision would turn an ordinary failure into a refusal. None of the steps does: `mise
// install` exits 1 on failure, the venv step always exits 0, and the bootstrap's own npm run
// has its status captured rather than returned. A signal death is 128+N, never 78.
//
// ⚠ BAKED, NEVER SPELLED: the bootstrap template (entrypoint.BootstrapScript) renders this
// constant into its `exit`, so the producer and the one consumer that tests for it cannot
// disagree about the number.
const RefusedStatus = 78

// Script's bounded outcomes are separate from setup/exec-layer statuses. Both backends
// stop on these: macos-user checks them before its legacy log-marker classification,
// and the container stops on every non-zero wrapper status. Ordinary setup failures
// accepted by the user (or run without a terminal) still return zero.
// 79–83 are reserved here, outside sysexits (64–78) and signal statuses (128+N).
const (
	StageRefusedStatus   = 79 // setup refused; independent of whether its marker was writable
	StageAbortedStatus   = 80 // the human explicitly declined to continue
	StageLogFailedStatus = 81 // logging failed; permission to continue cannot be inferred
	// StageYoloMissingStatus: the stage's PATH reaches no `yolo`, so nothing could be logged.
	// Only a backend that checks for it before the first log write exits with it (macos-user's
	// guest-bin check, macosuser.guestBinCheck); Script itself never does.
	StageYoloMissingStatus = 82
	StageInterruptedStatus = 83 // log writer stopped while the log remained writable
)

// StartupLogName is the provisioning log's file name, in the workspace's logs directory, and
// the name `yolo internal log-append` takes for it.
const StartupLogName = "startup.log"

// StartupLog is the provisioning log for one workspace: <workspace>/.yolo/logs/startup.log
// (paths.WorkspaceLogPath). A jail an older yolo started still writes <workspace>/.yolo/startup.log;
// every reader of this path runs in the jail that wrote it, so none needs the old one.
//
// ONE function, and the parameter is why it is one. The container's jail sees the
// workspace at the fixed /workspace bind and this was a constant rooted there; macos-user
// has no bind and the real path is the only path there is. The reader
// (jailcontent.ReadProvisioningFailed) has always resolved it from the HOST's workspace,
// so the constant and the reader agreed only because the container's bind made the two
// paths name one file. Spelling it as a function of the workspace is what makes that
// agreement structural instead of coincidental.
func StartupLog(workspace string) string {
	return paths.WorkspaceLogPath(workspace, StartupLogName)
}

// ProvisionPerfLogName is the stage's timing file, beside StartupLog. Script exports its path as
// PerfLogEnv for the steps and the bootstrap; each appends `<phase>\t<program>\t<duration_ms>\t<rc>`
// lines (phase: mise_install, tool_skills, bootstrap, launcher_install; program: "-" for a
// stage-wide step, the bin for a launcher_install). Best effort: a write error never fails a step.
const ProvisionPerfLogName = "provision-perf.log"

// PerfLogEnv names the variable carrying the timing file's path into the stage.
const PerfLogEnv = "YOLO_PROVISION_PERF_LOG"

// ProvisionPerfLog is the timing file for one workspace.
func ProvisionPerfLog(workspace string) string {
	return paths.WorkspaceLogPath(workspace, ProvisionPerfLogName)
}

// TimedStep wraps a stage step so it appends its timing line when PerfLogEnv is set, and is the
// step unchanged otherwise: same commands, same exit status (RefusedStatus survives). Whole-second
// resolution from date(1), because the container's stage is POSIX `sh` and macOS's is bash 3.2; no
// single quote, so it still fits `sh -c '…'`. It is ONE brace group, so the `&&` joins of Setup
// still bind to the whole step.
func TimedStep(phase, program, step string) string {
	return `{ _yt=0; [ -z "${` + PerfLogEnv + `:-}" ] || _yt=$(date +%s); { ` + step + `; }; _yrc=$?; ` +
		`if [ -n "${` + PerfLogEnv + `:-}" ]; then { printf "` + phase + `\t` + program +
		`\t%s\t%s\n" "$((($(date +%s) - _yt) * 1000))" "$_yrc"; } 2>/dev/null >> "$` + PerfLogEnv + `" || :; fi; ` +
		`(exit "$_yrc"); }`
}

// startupLogWorkspace is the workspace StartupLog was given: the log is three levels below it
// (.yolo/logs/startup.log). TestStartupLogWorkspaceInvertsStartupLog pins the two together.
func startupLogWorkspace(logPath string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(logPath)))
}

// The STEPS of the stage, each a complete shell command. Setup joins them with `&&`, so
// each is also the point at which the stage stops: a failing step skips the rest and the
// wrapper records it.
//
// ⚠ THE BOOTSTRAP IS THE LAST STEP ON BOTH BACKENDS, because it is the one step that can
// exit RefusedStatus, and a refusal must not cost the steps that follow it. The container
// used to run the venv step AFTER it, so a refused floor would also have skipped venv
// creation — a step that has nothing to do with Node.
//
// AND NO STEP BEFORE IT GATES IT (docs/reference/agent-program-runtimes.md AR-L4). A failed
// `mise install` (offline, or a broken workspace mise.toml) used to skip the bootstrap through
// the `&&` join, so no Node floor was checked and the launch degraded like any failed stage:
// a workspace's own file silencing a refusal OQ-AR3 ruled has no escape hatch. Stage runs the
// bootstrap whatever the steps before it did, and those steps stay joined with `&&` among
// themselves, so on the container a failed `mise install` still skips the venv step.
//
// They are constants rather than a rendered script because the two backends take
// DIFFERENT SUBSETS, and a subset is only legible if the members have names. What each
// backend takes, and why, is stated at its own composition site.
// Per-step notes, each step named where it is defined below.
//
// StepPruneStore removes mise `installs/<tool>/<alias>` symlinks left dangling by a
// nix GC. Gated on YOLO_STORE_PRUNE_OK, which the container's launcher sets only
// when it has proved no other jail is live (run.storePruneEnv) — so the step is
// inert without that proof, which is the state of every backend that cannot produce
// one.
// StepMiseInstall shows mise's own progress exactly when there is something to
// install. `--quiet` silenced it unconditionally, so a first boot's toolchain
// downloads — minutes — ran under nothing but the announce line above; without
// `--quiet`, a warm launch would print "mise all tools are installed" every time.
// So the step asks first (`mise ls --missing`, ~16 ms measured warm) and installs
// verbosely only when a line comes back. mise's progress through the stage's pipe
// is line-oriented ("mise jq@1.7.1 [1/2] download …", "✓ installed"), so it reads
// the same in startup.log as on the terminal. The install's own status is the
// step's status on both branches; a `mise ls` that fails prints nothing and takes
// the quiet branch, which is the old step unchanged.
// StepRunBootstrap execs the generated bootstrap script at the path the container
// BINDS it to. macos-user has no bind and names the real file instead — see
// StepRunBootstrapAt.
// StepRunVenvPrecreate is CONTAINER-ONLY, and not by omission: its body is
// Linux-absolute (it tests /workspace/mise.toml and shells out to /bin/python3,
// entrypoint.venvPrecreateScript), so on a Mac it would find neither and exit 0 on
// every launch — a step that reports success without ever having run.

// StepMiseInstall and StepRunBootstrap are the timed steps (TimedStep): vars because they are
// computed, constants to every reader. StepMiseInstall shows mise's own progress exactly when there
// is something to install. `--quiet` silenced it unconditionally, so a first boot's toolchain
// downloads — minutes — ran under nothing but the announce line; without `--quiet`, a warm launch
// would print "mise all tools are installed" every time. So the step asks first (`mise ls
// --missing`, ~16 ms measured warm) and installs verbosely only when a line comes back. The
// install's own status is the step's status on both branches; a `mise ls` that fails prints
// nothing and takes the quiet branch. StepRunBootstrap execs the generated bootstrap at the path
// the container BINDS it to (macos-user names the real file: StepRunBootstrapAt).
//
// StepPruneStore and StepRunVenvPrecreate are timed too (phases "prune" and "venv"), so the
// provisioning stage's subphases each leave a line in the perf file beside mise_install and
// bootstrap, and none of the stage's time goes unattributed.
var (
	StepPruneStore = TimedStep("prune", "-", `if [ "${YOLO_STORE_PRUNE_OK:-0}" = "1" ]; then `+
		`for _p in "$MISE_DATA_DIR"/installs/*/*; do `+
		`if [ -L "$_p" ] && [ ! -e "$_p" ]; then `+
		`rm -f -- "$_p" && echo "  ↳ pruned dangling store symlink: $_p" >&2; `+
		`fi; done; fi`)
	StepMiseInstall = TimedStep("mise_install", "-",
		"if mise ls --missing 2>/dev/null | read -r _; then mise install; else mise install --quiet; fi")
	StepRunBootstrap     = TimedStep("bootstrap", "-", "~/.yolo-bootstrap.sh >&2")
	StepRunVenvPrecreate = TimedStep("venv", "-", "~/.yolo-venv-precreate.sh >&2")
)

// StepAnnounceMiseInstall / StepAnnounceBootstrap are the progress lines. They are
// steps rather than decoration because they are also what a tee'd startup.log shows
// a reader as the last thing that started.
//
// `color` is the caller's NO_COLOR decision (tty.NoColor), matching Script. Double-quoted
// with no single quotes so StageBypassingShims / SetupBypassingShims (`sh -c '…'`) stay
// valid POSIX sh.
func StepAnnounceMiseInstall(color bool) string {
	return stepAnnounce("  ↳ mise install", color)
}

func StepAnnounceBootstrap(color bool) string {
	return stepAnnounce("  ↳ bootstrap", color)
}

func stepAnnounce(label string, color bool) string {
	if color {
		return `printf "\033[1;36m` + label + `\033[0m\n" >&2`
	}
	return `printf "` + label + `\n" >&2`
}

// StepRunBootstrapAt is StepRunBootstrap for a backend that names the script by absolute
// path instead of reaching it through a bind at ~/.yolo-bootstrap.sh.
func StepRunBootstrapAt(path string) string {
	return TimedStep("bootstrap", "-", shquote.Quote(path)+" >&2")
}

// Setup joins steps with `&&` — the stage body, without any shim bypass.
func Setup(steps ...string) string { return strings.Join(steps, " && ") }

// SetupBypassingShims wraps Setup in `YOLO_BYPASS_SHIMS=1 sh -c '…'`.
//
// The bypass is not optional: the bootstrap script uses `find` and `grep`, and a jail that
// selects the guardrails pack blocks both with a shim that exits 127. The container needs
// the wrapper because its stage is one clause of a much longer `bash -c` whose other
// clauses (the agent!) must NOT bypass anything. A backend that runs the stage as its own
// process sets the variable in that process's environment instead and calls Setup — which
// is also what lets it embed an absolute path without nesting quotes inside `sh -c '…'`.
func SetupBypassingShims(steps ...string) string {
	return bypassingShims(Setup(steps...))
}

// bypassingShims is the container's `YOLO_BYPASS_SHIMS=1 sh -c '…'` wrapping of a stage body,
// which must carry no single quote (SetupBypassingShims says why the wrapper exists).
func bypassingShims(body string) string { return "YOLO_BYPASS_SHIMS=1 sh -c '" + body + "'" }

// Stage is the stage body both backends run: steps joined with `&&` as Setup joins them, then
// bootstrap (itself joined with `&&`: the announce line and the script), which runs WHETHER OR
// NOT the steps succeeded (AR-L4, the comment above the step constants).
//
// ITS STATUS IS THE ONE THE WRAPPER NEEDS, in this order: RefusedStatus when the bootstrap
// refused, so a refusal is never lost to an earlier failure; otherwise the steps' status when
// they failed, so a failed `mise install` still degrades exactly as it did (Script records it and
// continues); otherwise the bootstrap's own. The refusal status is rendered from the constant, so
// this body and Script cannot disagree about the number.
//
// Every quote in it is a double quote, so the container can still wrap it in `sh -c '…'`
// (StageBypassingShims); `exit` then ends that `sh`, and on macos-user the subshell Script puts
// the body in.
func Stage(steps, bootstrap []string) string {
	refused := strconv.Itoa(RefusedStatus)
	return "{ " + Setup(steps...) + "; }; _ys=$?; " +
		"{ " + Setup(bootstrap...) + "; }; _yb=$?; " +
		`if [ "$_yb" -eq ` + refused + ` ]; then exit "$_yb"; fi; ` +
		`if [ "$_ys" -ne 0 ]; then exit "$_ys"; fi; ` +
		`exit "$_yb"`
}

// StageBypassingShims wraps Stage the way SetupBypassingShims wraps Setup: the container's form.
func StageBypassingShims(steps, bootstrap []string) string {
	return bypassingShims(Stage(steps, bootstrap))
}

// Script wraps a setup body with the tee-to-log, the FailedMarker record, the red console
// line and the continue/abort prompt. `logPath` is StartupLog for the workspace being
// provisioned; `setup` is a Setup/SetupBypassingShims result.
//
// `color` decides whether the console line is red, and it is the CALLER'S decision
// because this script cannot make it well: it runs in a process whose stream the
// launcher never probes, and in an environment the backend composes. Each caller passes
// the NO_COLOR half of the one gate (tty.NoColor) over the launch environment — the
// line was never terminal-gated — and color=false drops exactly the two escape pairs,
// leaving every other byte, the log's included, as it is. The container's golden pins
// the color=true bytes.
//
// It is bash, not sh: ${PIPESTATUS[0]} is how the exit status of the stage survives the
// pipe into tee, and a plain `sh` would report tee's.
//
// Script reports explicit bounded outcomes for a refusal, a human veto, or logging
// failure. The marker remains diagnostic and supports older producers, but is not the
// authority for these outcomes: an unwritable log must never turn a veto into permission.
// Refusal wins over logging failure and is tested before the prompt. Other logging
// failures stop conservatively, even when the setup itself succeeded.
//
// ⚠ THE TTY TEST IS THE ONLY LIVE HALF OF THE PROMPT'S GATE. `${YOLO_PROVISION_PROMPT:-1}`
// beside it has NO WRITER: the container's launcher emits every `-e` by name and never this
// one, the image bakes it nowhere, and macos-user runs the stage under `env -i` behind a
// closed allowlist (macosuser.SandboxArgvEnvProblems) that excludes it — so it reads its
// default on every backend and `[ -t 0 ]` decides alone. Recorded rather than reworded
// because the clause reads like a supported knob and is not one: whoever needs it should
// wire a writer, and whoever does not should delete the clause (the container's golden
// moves with it).
func Script(logPath, setup string, color bool) string {
	return ScriptWithDisplayLog(logPath, logPath, setup, color)
}

// ScriptWithDisplayLog writes inside the jail but names the host-visible log on stderr.
func ScriptWithDisplayLog(logPath, displayLog, setup string, color bool) string {
	// Only generated shell opens this in-jail path; the host renderer never does.
	appendLog := "yolo internal log-append " + shquote.Quote(startupLogWorkspace(logPath)) + " " + StartupLogName
	refused := strconv.Itoa(RefusedStatus)
	red, reset := `\033[1;31m`, `\033[0m`
	if !color {
		red, reset = "", ""
	}
	return "" +
		`printf "=== yolo provisioning %s ===\n" "$(date "+%Y-%m-%dT%H:%M:%S%z")" ` +
		"| " + appendLog + " --reset || { " + logFailure(displayLog) + "; }; " +
		"(export " + PerfLogEnv + "=" + shquote.Quote(filepath.Join(filepath.Dir(logPath), ProvisionPerfLogName)) +
		"; " + setup + ") 2>&1 | " + appendLog + " --tee >&2; " +
		`_pstatus=("${PIPESTATUS[@]}"); _prc="${_pstatus[0]}"; _plog="${_pstatus[1]}"; ` +
		`if [ "$_prc" -ne 0 ]; then ` +
		`_pmark=0; printf "` + FailedMarker + ` (exit %s)\n" "$_prc" | ` + appendLog + ` || _pmark=1; ` +
		`if [ "$_prc" -eq ` + refused + ` ]; then ` +
		`printf "` + red + `✗ Provisioning refused the launch (exit %s): the reason is above — log: %s` +
		reset + `\n" "$_prc" ` + shquote.Quote(displayLog) + ` >&2; ` +
		"exit " + strconv.Itoa(StageRefusedStatus) + "; fi; " +
		`if [ "$_pmark" -ne 0 ]; then ` + logFailure(displayLog) + "; fi; " +
		`if [ "$_plog" -ne 0 ]; then ` + logInterrupted() + "; fi; " +
		`printf "` + red + `✗ Provisioning failed (exit %s) — log: %s` +
		reset + `\n" "$_prc" ` + shquote.Quote(displayLog) + ` >&2; ` +
		`if [ -t 0 ] && [ "${YOLO_PROVISION_PROMPT:-1}" != "0" ]; then ` +
		`printf "Provisioning failed — continue anyway? [Y/n] " >&2; ` +
		`read -r _ans; case "$_ans" in [nN]*) exit ` + strconv.Itoa(StageAbortedStatus) + ";; esac; " +
		"fi; fi; " +
		`if [ "$_plog" -ne 0 ]; then ` +
		`if printf "PROVISIONING INTERRUPTED (writer exit %s)\n" "$_plog" | ` + appendLog + `; then ` +
		logInterrupted() + `; else ` + logFailure(displayLog) + `; fi; fi`
}

// logInterrupted reports that provisioning was interrupted while the log remained writable,
// naming `yolo` as the next step without blaming permissions or disk space.
func logInterrupted() string {
	return `printf "Provisioning interrupted — run yolo again to continue.\n" >&2; exit ` +
		strconv.Itoa(StageInterruptedStatus)
}

// logFailure uses stderr because the log is precisely what cannot be trusted here.
func logFailure(logPath string) string {
	return `printf "Provisioning log could not be written: ` + dquoteEscape(logPath) +
		` — repair workspace .yolo permissions or free disk space, then retry yolo.\n" >&2; exit ` +
		strconv.Itoa(StageLogFailedStatus)
}

// dquoteEscape escapes the four characters that are still live inside a DOUBLE-quoted
// shell string, so a path can be embedded in one.
//
// It exists for the console line in Script, which carries the log path inside printf's
// FORMAT STRING rather than as an argument — the shape the container has emitted since
// this script was written, and the shape its golden pins. A workspace path is arbitrary
// on macos-user (the container's is the fixed /workspace bind), so a `$` in it would be
// expanded and a `"` would end the string early. Every safe path — /workspace's included
// — passes through unchanged, which is what lets the container's bytes stay identical.
func dquoteEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")
	return r.Replace(s)
}

// SkippedStep is the step a launch runs in place of StepMiseInstall or StepRunBootstrap when its
// warm record proves the step's outcome again (entrypoint/provisioncache.go, CBT-D11). It keeps
// the phase's perf line and does nothing else, so the stage's shape and the perf log are the same.
func SkippedStep(phase string) string { return TimedStep(phase, "-", ":") }
