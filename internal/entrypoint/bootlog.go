package entrypoint

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// bootlog.go persists what the entrypoint says at boot, because until now it said
// it exactly once, to a terminal, and nowhere else.
//
// # The gap it closes
//
// Every warning and notice the boot path emits — the reachability witness, the
// host-loopback disposition, config-render notices, a generator that failed — goes
// to e.Stderr, which is os.Stderr, which is the LAUNCH TERMINAL. Nothing captured
// it. The provisioning log that does exist (`.yolo/logs/startup.log`, written by a shell
// `tee` in internal/cli/run/command.go) covers a strictly later phase: mise and
// bootstrap, long after the generators have finished. So an agent inside the jail —
// the reader most likely to be debugging the jail — could not see a single line of
// its own boot, and neither could anyone who had since closed the terminal.
//
// # Why the workspace, and not somewhere in the container
//
// `<workspace>/.yolo/` is on the BIND-MOUNTED host filesystem, which is the only
// property that matters here: the log survives the container. That is what makes it
// readable after a boot that REFUSED — the state OQ-R2's flip is about to make
// reachable, where there is no jail left to read anything from. An in-jail-only log
// would be missing in exactly the case it was written for. `.yolo/` is already the
// established home for per-boot state (`config-boot.json`) and is gitignored, so a
// boot log cannot be committed by accident.
//
// # Why it is never fatal
//
// A logger that can stop a boot is a worse bug than the blindness it fixes. Every
// failure here degrades to plain stderr: no workspace, a read-only mount, a
// full disk. The boot does not learn that the log failed, because there is nothing
// it could usefully do about it.
//
// # What it deliberately does not do
//
// It does not capture the two direct `os.Stderr` writes that remain in boot.go: the
// "⚡ Executing" banner, which is the handover line rather than a diagnostic, and
// anything a spawned subprocess writes to its own inherited stderr. Routing those
// would mean re-plumbing child processes for no diagnostic gain.

// bootLogName is the per-boot entrypoint log, a sibling of the provisioning log it
// deliberately does not merge with: this one is the ENTRYPOINT's own output and is
// complete before `startup.log`'s first line exists.
const bootLogName = "boot.log"

// BootLogPath is <workspace>/.yolo/logs/boot.log, for a host-side message that sends its reader
// there: the macos-user launcher's "bootstrap failed" line, whose bootstrap, this launch's own,
// writes this log from outside any container. A reader that may meet a jail an older yolo started
// asks paths.FindWorkspaceLog instead, which also finds the log directly under `.yolo`.
func BootLogPath(workspace string) string {
	return paths.WorkspaceLogPath(workspace, bootLogName)
}

// bootPerfName is the macos-user bootstrap's step timings (writeBootPerf), a sibling of the boot
// log: one line per boot step, the seconds since the bootstrap started and the step's name, which
// the host launcher reads back into its own perf log as macos_user.bootstrap.<step>
// (docs/reference/perf-logging.md). The container boot keeps ~/.yolo-perf.log instead.
const bootPerfName = BootPerfName

// BootPerfName is the boot-perf log's file name, in the workspace's logs directory.
const BootPerfName = "boot-perf.log"

// BootPerfPath is <workspace>/.yolo/logs/boot-perf.log, the file the macos-user bootstrap writes
// its step timings to and the launcher reads them from.
func BootPerfPath(workspace string) string {
	return paths.WorkspaceLogPath(workspace, bootPerfName)
}

// writeBootPerf writes p's marks to the workspace's boot-perf.log, beneath a root on `.yolo` like
// the boot log, so a link at the name is never written through. A sink: every error is dropped,
// and a missing file costs the launcher's breakdown and nothing else.
func writeBootPerf(e *Env, p *perfLog) {
	if p == nil || len(p.entries) == 0 {
		return
	}
	f, err := paths.OpenWorkspaceLogFile(e.WorkspaceDir(), bootPerfName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	var b strings.Builder
	for _, m := range p.entries {
		fmt.Fprintf(&b, "%.6f\t%s\n", m.elapsed, m.label)
	}
	_, _ = f.WriteString(b.String())
	_ = f.Close()
}

// bootLogPrevName holds the PREVIOUS boot's log. One boot of history is what makes
// "it worked last time" answerable, and it is the difference between diagnosing a
// failed launch and diagnosing it twice: the natural reaction to a broken jail is to
// launch it again, which without this would overwrite the only evidence.
const bootLogPrevName = "boot.log.prev"

// bootSessionLogName is the boot pass of a SESSION of a jail whose main process is a hold
// (jailmain.go), the first session's included, and bootSessionLogPrevName the pass before it.
// boot.log stays the MAIN PROCESS'S alone: its boot is the one that started the jail's daemons
// and ran the reachability witness, which is what boot.log's reader is after. A session's pass
// that rotated boot.log would push that boot into boot.log.prev on every launch, and the
// previous launch's log, a refused one included, out of both after a single relaunch: exactly
// the evidence bootLogPrevName exists to keep.
const (
	bootSessionLogName     = "boot.session.log"
	bootSessionLogPrevName = "boot.session.log.prev"
)

// bootLog is the open per-boot log. A nil *bootLog is valid and does nothing, which
// is what every failure path returns.
type bootLog struct {
	f          *os.File
	workspace  string
	launchID   string
	isMainBoot bool
}

// attachPassLog is attachBootLog for this invocation's boot pass. The container's main process,
// and any invocation in a jail whose main process is not a hold (one launched before the hold
// existed), write boot.log as a boot always has. A session of a hold jail writes the session
// log instead (bootSessionLogName), and the FIRST session's pass goes to that log alone: the
// main process's boot printed every one of the same lines on this same terminal a moment ago,
// relayed by the launcher, and a second copy of each would read as a second boot.
func attachPassLog(e *Env, mode entryMode, holdSession bool, stderr io.Writer) *bootLog {
	if !holdSession {
		return attachBootLog(e, stderr)
	}
	if mode == modeFirstSession {
		stderr = io.Discard
	}
	return attachBootLogAs(e, stderr, bootSessionLogName, bootSessionLogPrevName)
}

// attachBootLog rotates the previous log aside, opens a fresh one, and INSTALLS the
// tee on e.Stderr itself.
//
// It sets e.Stderr rather than returning a writer for the caller to install, because
// the returned-writer shape had a silent failure mode with no test that could catch
// it: a caller that opened the log and then forgot to wire it produced a complete,
// correct-looking, permanently EMPTY log, and every test here still passed (they set
// e.Stderr themselves). Making the wiring unskippable is cheaper than a test that
// watches for someone skipping it. e.Stderr is ALWAYS left usable — on any failure
// it stays the stderr passed in, and the returned *bootLog is nil, which every
// method accepts.
func attachBootLog(e *Env, stderr io.Writer) *bootLog {
	return attachBootLogAs(e, stderr, bootLogName, bootLogPrevName)
}

// attachBootLogAs is attachBootLog writing the log named name, rotating the previous one to
// prevName.
func attachBootLogAs(e *Env, stderr io.Writer, name, prevName string) *bootLog {
	e.Stderr = stderr

	// The JAIL half of the same ensure the host launcher does (paths.EnsureWorkspaceStateDir,
	// inside paths.OpenWorkspaceLogsRoot): the launcher always gets here first, so this matters
	// only when the two halves are skewed — a host `yolo` older than the mounted entrypoint, which
	// AGENTS.md records as the default state of a machine between `just install`s. Both spellings
	// of "create <ws>/.yolo" going through one function is also what keeps the directory's name
	// written down once.
	//
	// BENEATH A ROOT ON `.yolo/logs`, never by plain path (paths/statefile.go states the rule).
	// `.yolo` is writable by the agent, and on macos-user this writer is the sandbox account
	// running OUTSIDE its Seatbelt profile (RunDarwinBootstrap), so a link the agent left at
	// either name would aim a writer the profile otherwise confines at a file of the agent's
	// choosing. A linked `.yolo` or `logs` is refused, and the boot keeps plain stderr; a link at
	// a name is renamed aside or replaced, never written through.
	r, err := paths.OpenWorkspaceLogsRoot(e.WorkspaceDir())
	if err != nil {
		return nil
	}
	defer r.Close()
	// Rotate rather than truncate. Ignore the error: a missing previous log is the
	// normal first-boot case, and a rotation that fails must not cost us the new log.
	_ = r.Rename(name, prevName)

	f, err := paths.OpenStateFileBeneath(r, name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil
	}
	bl := &bootLog{
		f:          f,
		workspace:  e.WorkspaceDir(),
		launchID:   e.Getenv(paths.LaunchIDEnv),
		isMainBoot: name == bootLogName,
	}
	bl.writeHeader(e)
	if bl.isMainBoot {
		jailhistory.AppendBestEffort(bl.workspace, jailhistory.Event{
			Launch: bl.launchID,
			By:     jailhistory.SideJail,
			Kind:   jailhistory.KindBootStarted,
		})
	}
	e.Stderr = io.MultiWriter(stderr, f)
	// The log-only sink is the FILE, deliberately: a check reporting that it ran and
	// found nothing is what makes this log answer "did it happen?" rather than only
	// "what went wrong?", and it is noise on a terminal. See Env.LogOnly.
	e.LogOnly = f
	return bl
}

// writeHeader records what the boot WAS, so a log read later is self-describing.
// The version answers the first question anyone asks of a jail that misbehaves —
// "is this even running the code I think it is?" — which is otherwise answerable
// only by reading an env var inside a jail that may not exist any more.
func (bl *bootLog) writeHeader(e *Env) {
	if bl == nil {
		return
	}
	fmt.Fprintf(bl.f, "=== yolo entrypoint %s ===\n", time.Now().Format("2006-01-02T15:04:05-0700"))
	for _, k := range bootLogFacts {
		if v := e.Getenv(k); v != "" {
			fmt.Fprintf(bl.f, "  %s=%s\n", k, v)
		}
	}
	// Name the absent ones too. "yolo decided nothing about host loopback" is a
	// FACT with consequences (it is the value that can never escalate a service
	// failure), and an omitted line reads as "not recorded" rather than "empty".
	var absent []string
	for _, k := range bootLogFacts {
		if e.Getenv(k) == "" {
			absent = append(absent, k)
		}
	}
	if len(absent) > 0 {
		sort.Strings(absent)
		fmt.Fprintf(bl.f, "  (unset: %s)\n", strings.Join(absent, " "))
	}
}

// bootLogFacts are the launch-shaping decisions made OUTSIDE the jail, which is
// precisely why they are worth recording inside it: from in here they are
// unknowable, and each one changes how a later line in this same log should be read.
var bootLogFacts = []string{
	"YOLO_VERSION",
	"YOLO_RUNTIME",
	"YOLO_HOST_LOOPBACK",
	paths.LaunchIDEnv,
	paths.JailBackendEnv,
	paths.HostOSEnv,
	paths.JailDiagEnv,
	"YOLO_ALLOW_UNREACHABLE_SERVICES",
	"YOLO_ALLOW_STALE_IMAGE",
	paths.HoldOnRefusalEnv,
	paths.AllowMissingProgramsEnv,
	paths.NoProgramReadinessEnv,
}

// finish records how the boot ENDED. Without it the log's last line is ambiguous in
// the one case that matters: a refused boot and a boot that was killed mid-generator
// both end with whatever happened to be printed last.
func (bl *bootLog) finish(err error) {
	if bl == nil {
		return
	}
	if err != nil {
		fmt.Fprintf(bl.f, "=== BOOT REFUSED: %v ===\n", err)
		if bl.isMainBoot {
			jailhistory.AppendBestEffort(bl.workspace, jailhistory.Event{
				Launch: bl.launchID,
				By:     jailhistory.SideJail,
				Kind:   jailhistory.KindBootRefused,
				Reason: err.Error(),
			})
		}
	} else {
		fmt.Fprintln(bl.f, "=== boot complete, handing over ===")
		if bl.isMainBoot {
			jailhistory.AppendBestEffort(bl.workspace, jailhistory.Event{
				Launch: bl.launchID,
				By:     jailhistory.SideJail,
				Kind:   jailhistory.KindBootReady,
			})
		}
	}
	// Discarded for the structural reason stated in "Why it is never fatal" above: this
	// is the log's own close, so the only channel that could carry the error is the one
	// being closed. A lost final flush shows up as a boot.log missing its last line,
	// which is self-evident to its reader.
	_ = bl.f.Close()
}
