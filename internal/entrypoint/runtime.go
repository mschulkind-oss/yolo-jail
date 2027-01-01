package entrypoint

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/listeners"
	"github.com/mschulkind-oss/yolo-jail/internal/logcap"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

// tmpfs on podman, so a PID file here is naturally scoped to this jail and
// evaporates on restart. Package vars so tests can redirect them. Only the
// entrypoint reads/writes this file, so its name tracks the current spawn
// binary (yolo-jaild). legacySupervisorPIDFiles stay readable after a binary
// rename: a running jail can retain its old supervisor across `just install`,
// and starting a second one duplicates every service listener.
var (
	supervisorPIDFile        = "/tmp/yolo-jaild.pid"
	legacySupervisorPIDFiles = []string{"/tmp/yolo-jail-supervisor.pid"}
	procRoot                 = "/proc"
)

// where host-side socat has already created Unix sockets.
var forwardSocketDir = "/tmp/yolo-fwd"

// iptables DNAT rules so published ports reach services bound to 127.0.0.1.
// Reads YOLO_PUBLISHED_PORTS (JSON array of "PORT/PROTO" strings). A failed
// forward is a convenience warning, never a sign-in or launch refusal.
func setupPublishedPortLocalnet(e *Env) {
	raw := e.Getenv("YOLO_PUBLISHED_PORTS")
	if raw == "" {
		return
	}

	decoded, err := jsonx.Decode([]byte(raw))
	if err != nil {
		e.warn("Warning: yolo could not read the jail's published-port settings (" + raw +
			"), so no host port is published into the jail. Check the ports in your config with " +
			"`yolo check` on the host, then launch again.")
		return
	}
	ports, ok := decoded.([]any)
	if !ok {
		// Real input is always a JSON array; a non-list decode has nothing to
		// forward, so treat it as empty.
		return
	}
	if len(ports) == 0 {
		return
	}

	iptablesBin, err := exec.LookPath("iptables")
	if err != nil {
		e.warn("Warning: published-port loopback forwarding is unavailable (iptables missing); run yolo check. For native MCP sign-in, paste the full callback URL into the agent's prompt.")
		return
	}

	for _, entry := range ports {
		s := pyStr(entry)
		parts := strings.SplitN(s, "/", 2)
		port := parts[0]
		proto := "tcp"
		if len(parts) > 1 {
			proto = parts[1]
		}
		cmd := exec.Command(iptablesBin,
			"-t", "nat",
			"-A", "PREROUTING",
			"-p", proto,
			"--dport", port,
			"-j", "DNAT",
			"--to-destination", "127.0.0.1:"+port,
		)
		cmd.Stdout = nil
		cmd.Stderr = nil
		if err := runWithTimeoutSeconds(cmd, 5); err != nil {
			e.warn("Warning: iptables DNAT for port " + port + "/" + proto + ": " + err.Error() + "; run yolo check. For native MCP sign-in, paste the full callback URL into the agent's prompt.")
		}
	}
}

// supervisorIsAlive read pid_file and
// return true iff the PID it names is still a live process. Missing/unreadable/
// corrupt file -> false. Signal 0 is the canonical Unix liveness probe (EPERM
// counts as alive).
func supervisorIsAlive(pidFile string) bool {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return false
	}
	err = syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	if errors.Is(err, syscall.ESRCH) {
		// ProcessLookupError -> not alive.
		return false
	}
	if errors.Is(err, syscall.EPERM) {
		// PermissionError -> PID exists but we can't signal it; still alive.
		return true
	}
	// Any other OSError -> not alive.
	return false
}

func anyJailDaemonSupervisorAlive() bool {
	// The control socket too: a supervisor holding eligible additions answers on it even when the
	// PID file could not be written.
	if supervisorAnswers() {
		return true
	}
	if supervisorIsAlive(supervisorPIDFile) {
		return true
	}
	for _, pidFile := range legacySupervisorPIDFiles {
		if supervisorIsAlive(pidFile) {
			return true
		}
	}
	return false
}

// supervisorAnswers is supervisor.ControlAnswers, a variable so a test never asks the jail it
// runs in.
var supervisorAnswers = supervisor.ControlAnswers

type orphanedJailDaemon struct {
	Name string
	PID  int
}

// findOrphanedJailDaemons finds only direct children described by the current
// daemon manifest, raw, or by the eligible additions, any of which a session may
// have had started since boot. It deliberately compares the full command (apart from the
// executable's directory): a process merely using the same TCP port is never
// ours to kill. This runs only after both the current and legacy supervisor PID
// files proved dead, so a matching process has no supervisor left to manage it.
func findOrphanedJailDaemons(raw, additions string) ([]orphanedJailDaemon, error) {
	specs := supervisor.ParseEnv(raw)
	added, _, _ := supervisor.ParseAdditions(additions, specs)
	for _, a := range added {
		specs = append(specs, a.Spec)
	}
	if len(specs) == 0 {
		return nil, nil
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	var found []orphanedJailDaemon
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		argv := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
		for _, spec := range specs {
			if daemonCommandMatches(argv, spec.Cmd) {
				found = append(found, orphanedJailDaemon{Name: spec.Name, PID: pid})
				break
			}
		}
	}
	return found, nil
}

func daemonCommandMatches(argv, wanted []string) bool {
	if len(argv) != len(wanted) || len(argv) == 0 {
		return false
	}
	if filepath.Base(argv[0]) != filepath.Base(wanted[0]) {
		return false
	}
	for i := 1; i < len(argv); i++ {
		if !daemonArgMatches(argv[i], wanted[i]) {
			return false
		}
	}
	return true
}

// daemonArgMatches compares one argument. An eligible addition's `{listen}` is resolved only when
// it starts, to an address no payload records, so there any loopback address matches it.
func daemonArgMatches(arg, wanted string) bool {
	before, after, templated := strings.Cut(wanted, loopholedecl.TokenListen)
	if !templated {
		return arg == wanted
	}
	rest, ok := strings.CutPrefix(arg, before)
	if !ok {
		return false
	}
	address, ok := strings.CutSuffix(rest, after)
	return ok && loopholedecl.ListenAddressProblem(address) == ""
}

var findJailDaemonOrphans = findOrphanedJailDaemons

// refuseOnOrphanedJailDaemons REPORTS an orphaned daemon and refuses the boot. It does
// not kill (docs/reference/wire-bridge.md#oq-pc3).
//
// # Why the detection stays and the SIGKILL went
//
// The detection is precise and worth keeping: it runs only after BOTH the current and
// legacy supervisor PID files proved dead, and daemonCommandMatches compares the full
// argv, so a process merely holding the daemon's port is never a candidate. What went is
// the action — a SIGKILL taken on an INFERENCE about ownership, against a failure nobody
// has observed. "An unsupervised daemon is outside the graceful-shutdown contract" is a
// reason not to WAIT for cooperation; it was never a reason to kill.
//
// # Why this refuses rather than adopting
//
// Adoption was the other permitted action and is NOT taken, for a reason the tree
// imposes: readiness reaches the entrypoint through a pipe the supervisor hands the daemon
// it starts (cmd.ExtraFiles plus paths.JailDaemonReadyFDEnv, in
// startJailDaemonSupervisor). An orphan was started by a supervisor that is gone, so it
// holds no such pipe and cannot report through it. Adopting would mean treating a process
// as serving its declared endpoint on the strength of its argv — the same inference the
// kill was removed for. Establishing it for real needs an endpoint probe that does not
// exist here, so refusing and naming the PID is the honest outcome.
//
// The message carries the PID because that is the one fact that turns this from a mystery
// into a command the operator can type.
func refuseOnOrphanedJailDaemons(e *Env) error {
	orphans, err := findJailDaemonOrphans(e.Getenv("YOLO_JAIL_DAEMONS"), e.Getenv(paths.JailDaemonAdditionsEnv))
	if err != nil {
		return fmt.Errorf("find orphaned in-jail daemons: %w", err)
	}
	if len(orphans) == 0 {
		return nil
	}
	var names []string
	for _, orphan := range orphans {
		e.warn(fmt.Sprintf("yolo: in-jail daemon %s is running as pid %d with no live supervisor",
			orphan.Name, orphan.PID))
		names = append(names, fmt.Sprintf("%s (pid %d)", orphan.Name, orphan.PID))
	}
	return fmt.Errorf("old service processes still hold this jail's ports, and nothing manages them: %s.\n"+
		"yolo does not stop them for you. Check each one with `ps -p <pid> -f`, then stop it with "+
		"`kill <pid>` and start the session again", strings.Join(names, ", "))
}

// startJailDaemonSupervisor starts `yolo-jaild supervise` as a detached child, once,
// guarded by a tmpfs PID file so repeated `podman exec yolo-entrypoint` calls don't
// stack supervisors. Absent/empty YOLO_JAIL_DAEMONS and no eligible additions
// (paths.JailDaemonAdditionsEnv) mean nothing to do.
// The supervisor is the baked-in Go binary (cmd/yolo-jaild) invoked with the
// `supervise` subcommand, resolved on PATH from the image /bin. It reads
// YOLO_JAIL_DAEMONS from the inherited environment — no argv, no PYTHONPATH.
//
// Every way the readiness wait ends without a REQUIRED service reporting ready returns a
// *requiredServiceError, which the boot step (startJailDaemons) refuses on or, under the
// reachability hatch, lets through (OQ-R8). Every other error is a plain one the hatch
// does not reach: the orphan refusal and its lookup.
//
// ONLY THE JAIL'S OWN BOOT STARTS A SUPERVISOR FOR ELIGIBLE ADDITIONS. sessionPass says this is a
// session's pass instead (bootRun.sessionPass): a supervisor it started would be in that session's
// process tree and end with it, taking every other session's added daemons along. So a session's
// pass starts none for additions alone, and one it must start for the boot daemons is not told of
// them, which leaves the jail unable to add a daemon rather than adding one with the wrong life.
func startJailDaemonSupervisor(e *Env, sessionPass bool) error {
	boot := strings.TrimSpace(e.Getenv("YOLO_JAIL_DAEMONS")) != ""
	added, _, _ := supervisor.ParseAdditions(e.Getenv(paths.JailDaemonAdditionsEnv), nil)
	if !boot && len(added) == 0 {
		return nil
	}
	if anyJailDaemonSupervisorAlive() {
		e.note("yolo: reusing the live in-jail daemon supervisor; it owns existing service listeners")
		return nil
	}
	if err := refuseOnOrphanedJailDaemons(e); err != nil {
		return err
	}
	if !boot && sessionPass {
		return nil
	}
	readyNames := strings.Fields(strings.ReplaceAll(e.Getenv(paths.JailDaemonReadyNamesEnv), ",", " "))
	ready := map[string]bool{}
	for _, name := range readyNames {
		ready[name] = true
	}
	bin, err := exec.LookPath("yolo-jaild")
	if err != nil {
		if len(ready) == 0 {
			// Preserve the established best-effort behavior for daemon groups
			// with no endpoint readiness dependency.
			return nil
		}
		return &requiredServiceError{names: readyNames, logs: jailDaemonLogsPhrase(e.Home, readyNames),
			cause: "the in-jail daemon supervisor, yolo-jaild, is not on PATH (" + err.Error() +
				"), so nothing started it"}
	}
	cmd := exec.Command(bin, "supervise")
	cmd.Env = os.Environ()
	if sessionPass {
		cmd.Env = slices.DeleteFunc(cmd.Env, func(kv string) bool {
			return strings.HasPrefix(kv, paths.JailDaemonAdditionsEnv+"=")
		})
	}
	var readyRead, readyWrite *os.File
	if len(ready) > 0 {
		readyRead, readyWrite, err = os.Pipe()
		if err != nil {
			return &requiredServiceError{names: readyNames, logs: jailDaemonLogsPhrase(e.Home, readyNames),
				cause: "the boot could not create the pipe its readiness is reported on: " + err.Error()}
		}
		cmd.ExtraFiles = []*os.File{readyWrite}
		cmd.Env = append(cmd.Env, paths.JailDaemonReadyFDEnv+"=3")
	}
	// stdout/stderr DEVNULL, close_fds default. start_new_session=False: stay in
	// the same process group as PID 1 (Go's default — no Setsid).
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		if readyRead != nil {
			// Closing our own never-written pipe ends: the only error either can
			// report is EBADF on a double close, which this branch cannot reach, and
			// the error we are about to return is the one that matters.
			_ = readyRead.Close()
			_ = readyWrite.Close()
		}
		if len(ready) == 0 {
			return nil
		}
		return &requiredServiceError{names: readyNames, logs: jailDaemonLogsPhrase(e.Home, readyNames),
			cause: "the in-jail daemon supervisor could not be started: " + err.Error()}
	}
	if readyWrite != nil {
		// Dropping our copy of the write end is what makes the scanner below see EOF
		// when the child dies. A close error here can only be EBADF (we opened it and
		// have not closed it), and the readiness wait reports the consequence anyway:
		// a write end nobody closed shows up as a hang, not as a lost error.
		_ = readyWrite.Close()
	}
	// The PID file is the ONLY guard against a second supervisor, and this file's
	// header states the consequence of losing it: "starting a second one duplicates
	// every service listener". A silent loss therefore degrades the next
	// `podman exec` into a jail whose services are bound twice, so say so — the
	// write still does not gate the boot, because the supervisor this launch started
	// is already running and refusing now would be strictly worse.
	if err := os.WriteFile(supervisorPIDFile, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644); err != nil {
		e.warn("Warning: could not record the in-jail daemon supervisor's pid at " +
			supervisorPIDFile + ": " + err.Error() + "; a later re-entry into this " +
			"container cannot see that a supervisor is already running and may start a " +
			"second one, duplicating every service listener")
	}
	// Reap the child asynchronously so it doesn't linger as a zombie if it
	// exits while PID 1 is still alive; a background Wait keeps the supervisor
	// detached without blocking boot.
	//
	// The Wait error is dropped and must stay dropped: it arrives whenever the
	// supervisor exits, which is normally long after execBash has replaced this
	// process — and before that, after Main closed boot.log, so e.Stderr is a
	// MultiWriter over a closed file. Reporting from here would be a write race on a
	// sink that no longer exists, against a reader who has already been handed the
	// terminal. The readiness pipe above is the in-band channel for the failures a
	// boot CAN act on.
	go func() { _ = cmd.Wait() }()
	if readyRead == nil {
		return nil
	}
	// EACH REQUIRED DAEMON IS A SPAN OF THE TRACE from the supervisor's start to its readiness
	// answer (docs/design/startup-tracing.md §5.6), written by this process so a span's start and
	// end share a pid. One that never answers keeps an open start, which the summary reports as
	// "did not end". The supervisor writes each spawn's own span beside these.
	for _, name := range readyNames {
		e.trace.Start(daemonReadySpan(name))
	}
	defer readyRead.Close()
	// ONE PROGRESS LINE, NAMING WHAT IT WAITS FOR, and nothing else on a wait that ends at once
	// (docs/reference/report-tiers.md, progress lines: a step that ends within two seconds
	// prints nothing; WB-D20 in docs/reference/wire-bridge.md). The wait has no bound of its
	// own (a daemon reports ready or failed, or the supervisor exits), so it shows how long it
	// has waited and how many are ready. It used to announce itself and print the daemons'
	// log paths on every launch, ready at once or not; the paths now ride the progress detail,
	// which only a wait past its grace shows, and every refusal below, which is the one place a
	// fast failure says anything.
	logs := jailDaemonLogsPhrase(e.Home, readyNames)
	wait := e.progress("Waiting for in-jail services (" + strings.Join(readyNames, ", ") + ")")
	result := "failed"
	defer func() { wait.Done(result) }()
	total := len(ready)
	// failed maps each required service that reported `failed` to its reason. A failure does NOT
	// end the wait: the others are still starting, and returning at once would name the failed
	// one alone, so under the hatch the witness would probe the rest before they published and
	// report them a second time, as unpublished (R-D1, R-D3). The wait hears every one out.
	failed := map[string]string{}
	scanner := bufio.NewScanner(readyRead)
	for len(ready) > 0 {
		wait.Set(fmt.Sprintf("%d of %d ready; %s", total-len(ready)-len(failed), total, logs))
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return notStartedError(e.Home, failed, waitingFor(ready),
					"reading its readiness failed: "+err.Error())
			}
			return notStartedError(e.Home, failed, waitingFor(ready),
				"the in-jail daemon supervisor exited before it reported ready")
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && failed[fields[1]] != "" {
			// A service already reported failed says so again (a restart): its answer stands.
			continue
		}
		if len(fields) < 2 || (fields[0] != "ready" && fields[0] != "failed") || !ready[fields[1]] {
			return notStartedError(e.Home, failed, waitingFor(ready),
				fmt.Sprintf("the supervisor reported %q, which is not a readiness answer this "+
					"boot waits for", scanner.Text()))
		}
		delete(ready, fields[1])
		e.trace.End(daemonReadySpan(fields[1]))
		if fields[0] == "failed" {
			e.trace.Mark(daemonReadySpan(fields[1]) + ".failed")
			// The daemon's own reason, verbatim: it alone knows the cause and the next step
			// (a held port, a missing key; wirebridged's servePlan).
			reason := "it reported no reason"
			if len(fields) > 2 {
				reason = strings.Join(fields[2:], " ")
			}
			failed[fields[1]] = reason
			continue
		}
		e.note("yolo: required in-jail service ready: " + fields[1])
	}
	if len(failed) > 0 {
		wait.Set(fmt.Sprintf("%d of %d ready; %s", total-len(failed), total, logs))
		return notStartedError(e.Home, failed, nil, "")
	}
	// The verdict line of a slow wait that ended well says nothing of the logs.
	wait.Set(fmt.Sprintf("%d of %d ready", total, total))
	result = "done"
	return nil
}

// daemonReadySpan is the jail-half span over one required in-jail daemon's start, ended by its
// readiness answer.
func daemonReadySpan(name string) string { return "daemon." + name }

// jailDaemonLogsPhrase names the supervisor's log file for each of names, under home:
// "daemon log: <path>", or "daemon logs: <path>, <path>" for several.
func jailDaemonLogsPhrase(home string, names []string) string {
	logPaths := make([]string, 0, len(names))
	for _, name := range names {
		logPaths = append(logPaths, filepath.Join(home, filepath.FromSlash(paths.JailDaemonLogsRel()), name+".log"))
	}
	label := "daemon log: "
	if len(logPaths) > 1 {
		label = "daemon logs: "
	}
	return label + strings.Join(logPaths, ", ")
}

// portInUse check if a TCP port is already bound
// on localhost by attempting to bind it.
//
// THIS PROBE CANNOT NAME A HOLDER, and that is not a defect in it — a successful
// bind is the authoritative answer to "is the port free", which no socket table can
// give (a table is a snapshot; the bind is the thing itself). What it cannot give is
// WHO, because the answer arrives as an errno. [portHolderNamer] is the other
// instrument, consulted only when this one says no.
func portInUse(port int) bool {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return true
	}
	// The probe's whole answer is the successful Listen above; the close only gives
	// the port back. A failure to close cannot change the answer, and the caller
	// would learn of it as a bind failure on the very next line.
	_ = ln.Close()
	return false
}

// portHolderNamer answers "what holds port N" for a boot that had to skip a port
// forward. It returns a namer rather than a function over a fresh snapshot for two
// reasons:
//
//   - ONE /proc SWEEP for the whole loop, however many ports are held. Attribution
//     walks every readable /proc/<pid>/fd, so a per-port snapshot would repeat that
//     walk N times on a boot's failure path — the unbounded shape internal/listeners
//     was built to avoid.
//   - The sweep happens only if a port is actually held. A healthy boot skips
//     nothing and reads /proc not at all.
//
// The second return says whether the holder looks like a forward this same boot
// path already established, which decides the REGISTER: a re-entered container
// whose socats are still up is working as designed, while anything else holding the
// port means the forward the user configured is simply not there.
func portHolderNamer(e *Env) func(port int) (who string, alreadyForwarded bool) {
	var (
		taken bool
		snap  listeners.Snapshot
	)
	return func(port int) (string, bool) {
		if !taken {
			snap = listeners.CollectFrom(listeners.DirSource(procRoot), listeners.Options{})
			taken = true
		}
		found := snap.OnPort(port)
		if len(found) == 0 {
			// COULD NOT ASK vs NOTHING THERE. The bind already failed, so "nothing
			// holds it" here is not a contradiction to explain away — it is a real
			// and reportable state (a socket in another state, a SO_REUSEADDR race).
			// Reporting an unreadable table as that state is the mistake.
			if snap.Availability() != listeners.Complete {
				return "what holds it could not be determined: " +
					listeners.DescribeGaps(snap), false
			}
			return "no LISTEN socket on that port appears in this namespace's socket tables, " +
				"so the refusal is not a listener here — a socket in another state or a " +
				"SO_REUSEADDR race are what is left", false
		}
		mine := false
		parts := make([]string, 0, len(found))
		for _, l := range found {
			parts = append(parts, l.Local()+" "+listeners.DescribeOwners(l, snap)+
				" ["+string(l.Kind)+"]")
			for _, o := range l.Owners {
				// The argv this boot path spawns, matched on the listen spec rather
				// than on the binary name: `socat` holding some OTHER port's forward
				// cannot be the reason this one was skipped, and a name-only match
				// would call it one.
				if strings.Contains(o.Cmdline, "TCP-LISTEN:"+strconv.Itoa(port)) {
					mine = true
				}
			}
		}
		return strings.Join(parts, "; "), mine
	}
}

// start container-side socat (TCP-LISTEN on localhost -> host service) for each
// port in YOLO_FORWARD_HOST_PORTS (JSON array). Unix-socket mode (Linux) or TCP
// gateway mode (macOS, via YOLO_FWD_HOST_GATEWAY). Skips already-bound ports.
func startContainerPortForwarding(e *Env) {
	raw := e.Getenv("YOLO_FORWARD_HOST_PORTS")
	if raw == "" {
		return
	}

	decoded, err := jsonx.Decode([]byte(raw))
	if err != nil {
		e.warn("Warning: yolo could not read the jail's forwarded-port settings (" + raw +
			"), so no host port is forwarded. Check the ports in your config with " +
			"`yolo check` on the host, then launch again.")
		return
	}
	ports, ok := decoded.([]any)
	if !ok {
		return
	}
	if len(ports) == 0 {
		return
	}

	hostGateway := e.Getenv("YOLO_FWD_HOST_GATEWAY")

	logPath := filepath.Join(e.Home, ".yolo-socat.log")
	logFile, err := logcap.Open(logPath, 0o644)
	if err != nil {
		// Without a log sink we can't fork socat safely, so bail.
		return
	}
	// Keep logFile open for the lifetime of the spawned socats (they inherit the
	// fd). We intentionally do NOT close it — the forked children write to it.

	// Built before the loop so every skipped port shares one /proc snapshot, and
	// never consulted at all on a boot that skips nothing.
	whoHolds := portHolderNamer(e)

	for _, entry := range ports {
		localPort, hostPort, ok := forwardEntryPorts(entry)
		if !ok {
			e.warn("Warning: yolo could not read the forwarded-port entry " + pyStr(entry) +
				", so that port is not forwarded. Check the ports in your config with " +
				"`yolo check` on the host, then launch again.")
			continue
		}

		if portInUse(localPort) {
			// A SKIPPED FORWARD WAS THE ONE SILENT BRANCH IN THIS LOOP — its four
			// siblings (an invalid entry, a missing socket, a missing socat, a failed
			// spawn) all warn, and this one dropped a forward the user configured with
			// no line anywhere. It is also the branch that produced the
			// 127.0.0.1:8214 collision: the holder was a socat THIS function spawned
			// on an earlier entry into the container, one /proc read away, and neither
			// side's log had asked.
			//
			// TWO REGISTERS, because the two cases need opposite reactions. A forward
			// already up is a re-entered container working as designed, and a warning
			// there would be the cried-wolf line that teaches a reader to skip this
			// text. Anything else holding the port means the forward is NOT there, and
			// the symptom is a connection refused hours later in an unrelated place.
			who, alreadyForwarded := whoHolds(localPort)
			label := "local port " + strconv.Itoa(localPort) + " -> host " + strconv.Itoa(hostPort)
			if alreadyForwarded {
				e.note("yolo: forward " + label + " is already established: " + who)
			} else {
				e.warn("Warning: not forwarding " + label + ": the jail's 127.0.0.1:" +
					strconv.Itoa(localPort) + " is already taken, so this forward will " +
					"not exist in this jail and reaching that host port from here will " +
					"be refused — " + who)
			}
			continue
		}

		target, sockPath := containerForwardTarget(hostGateway, forwardSocketDir, localPort, hostPort)
		if sockPath != "" && !pathExists(sockPath) {
			e.warn("Warning: socket " + sockPath + " not found for port " + strconv.Itoa(localPort))
			continue
		}

		cmd := exec.Command("socat",
			"TCP-LISTEN:"+strconv.Itoa(localPort)+",bind=127.0.0.1,fork,reuseaddr",
			target,
		)
		cmd.Stdout = nil
		cmd.Stderr = logFile
		if err := cmd.Start(); err != nil {
			// A missing socat binary is fatal to forwarding: close the log and
			// return. Any other error warns and continues to the next port.
			if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
				e.warn("Warning: socat is not installed in this jail, so yolo cannot forward host ports. " +
					"Add it with `yolo config add install.nix socat` and launch again.")
				// Nothing was written to this log, so a close error has no buffered
				// bytes to lose and nothing left to report about; the warning above is
				// the finding.
				_ = logFile.Close()
				return
			}
			e.warn("Warning: failed to forward port " + strconv.Itoa(localPort) + ": " + err.Error())
			continue
		}
		// Reap asynchronously; the socat runs for the jail's lifetime. Its Wait error
		// is dropped for the same reason the supervisor's is: it arrives after the
		// boot has handed over, when e.Stderr is a MultiWriter over a closed boot.log.
		// The forward's own diagnostics go to the log file this socat inherited
		// (~/.yolo-socat.log), which outlives the boot and is the right reader for a
		// forward that dies hours in.
		go func() { _ = cmd.Wait() }()
	}
}

// forwardEntryPorts resolves a port-forward entry into the port the JAIL listens
// on and the HOST port it reaches. A forward_host_ports string is
// "<local>:<host>" — jail side FIRST, the opposite order from `network.ports`
// (podman's "<host>:<container>"). An int, or a string with no colon, is the same
// port on both sides. Anything else is invalid (warn + skip).
//
// jsonx.Decode of a JSON array yields string / float64 / bool / nil / jsonInt
// elements — JSON integers decode to jsonInt, JSON floats to float64 (which hits
// the warn branch). INVARIANT: a bare non-numeric string is a hard error —
// mustAtoiPort panics so boot aborts before the exec rather than starting bash
// with a broken forward. That is also what catches a publish-style
// "ip:host:container" string that got past `yolo check`.
func forwardEntryPorts(entry any) (local, host int, ok bool) {
	if isJSONInt(entry) {
		p := mustAtoiPort(pyStr(entry))
		return p, p, true
	}
	if v, ok := entry.(string); ok {
		if strings.Contains(v, ":") {
			parts := strings.SplitN(v, ":", 2)
			return mustAtoiPort(parts[0]), mustAtoiPort(parts[1]), true
		}
		p := mustAtoiPort(v)
		return p, p, true
	}
	return 0, 0, false
}

// containerForwardTarget returns the socat destination for one forwarded port,
// plus the Unix socket that must exist first ("" when there is none).
//
// It takes BOTH ports because the two backends need different ones, and the bug
// this function exists to make unrepresentable was a caller reaching for the
// wrong one:
//
//   - TCP-gateway mode (macOS podman, hostGateway set) has no host-side socat, so
//     nothing has applied the remap yet — it must dial the HOST port.
//   - Unix-socket mode (Linux podman, Apple Container) connects to the host-side
//     socat, which already targets the host port and named its socket after the
//     LOCAL port. Re-applying the remap here would look for a socket nobody made.
func containerForwardTarget(hostGateway, socketDir string, localPort, hostPort int) (target, sockPath string) {
	if hostGateway != "" {
		return "TCP:" + hostGateway + ":" + strconv.Itoa(hostPort), ""
	}
	sockPath = filepath.Join(socketDir, "port-"+strconv.Itoa(localPort)+".sock")
	return "UNIX-CONNECT:" + sockPath, sockPath
}

// mustAtoiPort parses a valid integer; garbage panics, aborting boot rather
// than proceeding with an invalid forward.
func mustAtoiPort(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		// A non-numeric port literal aborts the entrypoint.
		panic("invalid literal for int(): " + strconv.Quote(s))
	}
	return n
}

// runWithTimeoutSeconds runs cmd, killing it after `secs` seconds. A timeout
// returns an error so callers can warn.
func runWithTimeoutSeconds(cmd *exec.Cmd, secs int) error {
	return runWithTimeout(cmd, time.Duration(secs)*time.Second)
}

// runWithTimeout is the same bound expressed as a Duration, which is what
// runBoundedStep needs so a test can hand it a bound short enough to reach the
// timeout branch. Seconds remain the spelling at the call sites, because seconds
// are what the bounds are chosen in.
func runWithTimeout(cmd *exec.Cmd, limit time.Duration) error {
	// A group-leading command is ended with its group when this entrypoint is interrupted (the
	// signal arm below), so a mise the boot was waiting on does not outlive the boot. Armed before
	// Start, so a signal that lands as the child forks is held for the select rather than lost.
	var sigs chan os.Signal
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
		sigs = make(chan os.Signal, 1)
		signal.Notify(sigs, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
		defer signal.Stop(sigs)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case sig := <-sigs:
		// The group ends first (its own TERM, a bounded wait, then KILL), then the signal is
		// re-raised so the process ends by it exactly as it did before this arm.
		procgroup.End(cmd.Process.Pid)
		<-done
		signal.Stop(sigs)
		reraiseSignal(sig)
		return errInterrupted
	case <-time.After(limit):
		// Kill's error is deliberately dropped: the only failure it can report is
		// that the process already exited (ESRCH), and the `<-done` below is the
		// authority on that either way — it cannot return until Wait has reaped the
		// child, killed or not. Reporting ESRCH here would announce a race we just
		// won.
		procgroup.KillTree(cmd)
		<-done
		return errTimeout
	}
}

// reraiseSignal sends sig to this process, once its catch is withdrawn, so the signal's default
// action ends it as it did before runWithTimeout caught it. A variable so a test can observe the
// re-raise without ending the test binary.
var reraiseSignal = func(sig os.Signal) {
	if s, ok := sig.(syscall.Signal); ok {
		_ = syscall.Kill(os.Getpid(), s)
	}
}

// errInterrupted is a bounded command the entrypoint's interrupt ended with its group.
var errInterrupted = errors.New("interrupted")

var errTimeout = errors.New("timeout")

// boundedStepSlowNotice is the elapsed time past which a bounded step that
// SUCCEEDED is still worth the terminal's attention. A wait the user paid for is
// a fact about their launch whether or not it ended in an error, and a boot that
// stalls for seconds and then says nothing is the shape that gets reported as "it
// just hangs": the time is charged to the user and the reason to nobody. A var,
// not a const, so a test can reach the branch without sleeping for it.
var boundedStepSlowNotice = 2 * time.Second

// boundedStepNow is runBoundedStep's clock, a variable only so a test can time a step
// below the millisecond the notice prints at, which no real command reliably is.
var boundedStepNow = time.Now

// runBoundedStep runs one bounded boot subprocess and REPORTS WHAT HAPPENED. It is
// the answer to this package's densest silent-decision shape: a `_ =
// runWithTimeoutSeconds(cmd, 30)` spends up to thirty seconds of the user's launch
// and then discards the only record that it did.
//
// Three dispositions, and each is a different reader:
//
//   - TIMEOUT -> warn. The worst outcome available, because the step did not happen
//     AND the boot got slower, so it must name what was waited on and how long.
//   - FAILURE -> warn. The step did not happen; the command said why.
//   - SUCCESS -> note (boot.log only), which is what makes the log answer "did it
//     happen?" rather than only "what went wrong?" — unless it was SLOW, in which
//     case the terminal gets it too.
//
// Callers keep the best-effort POLARITY they had: nothing here refuses a boot. What
// changes is that the degradation is visible. The returned error is nil only on success, so a
// caller that must act on the outcome (the ld_cache family) can.
func runBoundedStep(e *Env, what string, limit time.Duration, cmd *exec.Cmd) error {
	start := boundedStepNow()
	err := runWithTimeout(cmd, limit)
	took := boundedStepNow().Sub(start)
	// Compared unrounded, printed rounded: rounding first turned a sub-half-millisecond
	// step into 0s, so on a fast machine the slow-notice branch could never fire (CI run
	// 36201802094 failed TestBoundedStepNoticesASuccessThatTookRealTime that way).
	elapsed := took.Round(time.Millisecond)
	switch {
	case errors.Is(err, errTimeout):
		e.warn(fmt.Sprintf("Warning: %s timed out after %s and was killed; "+
			"it did not complete, and the boot continues without it", what, limit))
	case err != nil:
		e.warn(fmt.Sprintf("Warning: %s failed after %s: %v; "+
			"the boot continues without it", what, elapsed, err))
	case took >= boundedStepSlowNotice:
		e.warn(fmt.Sprintf("Note: %s took %s (the limit is %s).", what, elapsed, limit))
	default:
		e.note(fmt.Sprintf("%s: ok in %s", what, elapsed))
	}
	return err
}

// envWith returns environ with key set to val (appended or overriding). Mirrors
// {**os.environ, key: val}: a later assignment wins.
func envWith(environ []string, key, val string) []string {
	out := make([]string, 0, len(environ)+1)
	prefix := key + "="
	replaced := false
	for _, kv := range environ {
		if strings.HasPrefix(kv, prefix) {
			out = append(out, prefix+val)
			replaced = true
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}
