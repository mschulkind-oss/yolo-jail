package integration

// preparationworkers_test.go stops, at the end of every test that launched yolo, every detached
// process that launch left running under the test's temp HOME, and waits for each to be gone.
//
// # What a launch leaves behind
//
// A launch on the HOST (YOLO_VERSION unset, which is CI) whose selected packs declare a
// program prepares it through yolo's background preparation (internal/cli's
// preparationscheduler.go and shareddemand.go): it registers the program with the long-lived
// `yolo internal preparation-scheduler`, starting one if none runs, and waits for a detached
// `yolo internal background-advance --shared-demand` worker to answer. Both outlive the launch
// by design, and both run with the launch's environment: in this suite, a temp HOME that
// t.TempDir deletes when the test ends. Inventoried on 2026-10-16 by running
// TestAnUnsatisfiableNodeFloorRefusesTheLaunch with YOLO_VERSION unset and listing every process
// whose environment names the test's temp dir once the launch had returned: the scheduler
// (still alive after the test binary exited, its cwd the deleted workspace) and two
// shared-demand workers, one still finishing after the refusal reached the terminal.
//
// A writer like that, writing through a HOME that is being deleted, recreates a directory under
// t.TempDir's RemoveAll: CI run 38856922948 failed that test with only
// `TempDir RemoveAll cleanup: unlinkat <tempdir>: directory not empty`. A jail never shows it
// (registerOrdinaryPreparations and waitOrdinaryPreparation stay in the foreground when
// config.InJail), which is why it surfaces in CI alone.
//
// # Why not by the locks they hold
//
// This stop used to find the workers through the pid locks under the HOME's background-advance
// directory. CI run 39096056377 failed TestPlainBedrockCarriesOmpThroughTheBridge the same way
// after that stop had named two pids, and a listing of every process under the test's HOME just
// before and after the stop, taken with YOLO_VERSION unset in a jail on 2026-10-18, showed why:
// before it, the scheduler, the shared-demand worker the launch spawned (running a
// `program-capture-jail`, with its keeper, `podman run`, `podman exec`, conmon and
// fuse-overlayfs under it), and a SECOND shared-demand worker for the same key that the
// scheduler had spawned; after it, that second worker, which held no lock at the instant of the
// walk, still running, reparented to pid 1. A lock records a holder only while it is held, so a
// worker between locks, or just spawned, or a child doing the work, is invisible to it.
//
// # How a process is identified as this test's
//
// By HOME, read from the process's environment as homedaemons_test.go does: every process whose
// environment carries HOME=<this test's temp home>. The HOME is unique to the test, so a match
// cannot be another test's process or the machine's. The process's start time ties the listed pid
// to the same process before a signal, rather than trusting the pid alone. Linux reads all three
// (environment, parent, start time) from /proc; darwin, which has no /proc, from the kernel's
// process table (procinfo_darwin_test.go: kern.proc and kern.procargs2). A process first seen while already
// exiting, its environment released between the two HOME reads (CI run 39886931703: a late
// podman), is never confirmed as this test's; it is waited for, never signalled, once the kernel
// proves it exiting, and anything else unconfirmed is refused. One whose environment stops
// naming the HOME between the reads, by exec'ing a program with a new one (CI run 40012293896:
// a podman child becoming its OCI runtime), is no longer this test's: it is waited for briefly,
// never signalled, and never fails the stop (homeDeparted). Two kinds are left out: the test binary's
// own descendants, which are the exec.Cmd children its own cleanups own (a stand-in, a session it
// still holds), and a scratch remover (`internal scratch-rm`), which ends on its own within its
// bound and is WAITED for, never stopped, since stopping it leaks the volumes it was removing.
//
// DARWIN USED TO BE LEFT OUT, and failed the same way: with only /proc to read, a Mac identified
// nothing and stopped nothing, so the scheduler and its workers outlived the test there, and the
// macOS nightly's run 39943557792 failed TestAnUnsatisfiableNodeFloorRefusesTheLaunch with
// `TempDir RemoveAll cleanup: unlinkat <tempdir>/004/.local/share: directory not empty`. The
// proof that runs on a Mac is the stand-in tests below, which startStandIn no longer skips there
// and ci.yml's check-macos job runs under -short.
//
// # The order, and why it repeats
//
// The stop works TOP DOWN, in rounds: each round takes one listing, signals the processes in it
// whose parent is not itself in it (the roots), and waits for them. yolo's own processes go
// first, so a worker gets to tear down the capture jail it runs, through its keeper, before
// anything under that jail is touched; podman's conmon and fuse-overlayfs, reparented to pid 1
// and so roots from the start, are signalled only once no yolo process is left. A child that
// outlives its parent is a root in the next round. The rounds repeat until a listing comes back
// empty, so a process spawned while the stop runs (the scheduler starting a worker as it winds
// down) is stopped too. Ordinarily the stop returns only once nothing under the HOME is alive;
// if its bound expires or a live process cannot be classified safely, it returns an error instead.
// The whole stop is bounded: anything still alive at the bound is reported as an error; only
// targets safely classified for signalling are killed.
//
// The signal is SIGTERM, which every yolo background process takes as a request to wind down
// (internal/cli's backgroundSignals), and SIGKILL only after a grace long enough for a worker
// to end the jail it was running.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// preparationWorkerTermGrace bounds how long a stopped process may take to end what it runs, a
// capture jail included, before it is killed.
const preparationWorkerTermGrace = 30 * time.Second

// homeProcessStopBound bounds the whole stop: several rounds of the grace above, and a scratch
// remover's own minute (detachedWriterWait).
const homeProcessStopBound = 3 * time.Minute

// PF_EXITING is Linux stat field 9 bit 0x4 (include/linux/sched.h).
const linuxPFExiting uint64 = 0x4

// homeProcess is one live process running under the test's HOME.
type homeProcess struct {
	pid, ppid             int
	args                  []string
	argsErr               error
	startTime             string
	statErr               error
	homeErr               error
	lateHomeErr           error
	initialHomeMatched    bool
	homeMatched           bool
	freshHomeBeforeSignal bool
	exiting               bool
}

// yoloVerb is the verb of a yolo self-exec'd process (`<exe> internal <verb> …`), read the way
// homeHostDaemons reads `internal daemon <name>`: the argument after the first `internal`.
func (p homeProcess) yoloVerb() (string, bool) {
	for i := 0; i+1 < len(p.args); i++ {
		if p.args[i] == "internal" {
			return p.args[i+1], true
		}
	}
	return "", false
}

func (p homeProcess) isYolo() bool { _, ok := p.yoloVerb(); return ok }

// exitingIdentity names a retained exiting process for a bound report, saying when its HOME was
// never confirmed (provenExitingStopTarget), so the report does not claim it as this test's.
func (p homeProcess) exitingIdentity() string {
	if p.homeMatched {
		return p.String()
	}
	return p.String() + " (HOME ownership unconfirmed: its environment was already released when first read)"
}

// waitOnly reports a scratch remover, which is waited for and never signalled.
func (p homeProcess) waitOnly() bool { v, _ := p.yoloVerb(); return v == "scratch-rm" }

// String names the process for a log line: "pid <n> (<what>)".
func (p homeProcess) String() string {
	what := ""
	if v, ok := p.yoloVerb(); ok {
		what = "internal " + v
		// A daemon is named by the argument after the verb: a capture jail's keeper is one.
		if i := slices.Index(p.args, "daemon"); v == "daemon" && i >= 0 && i+1 < len(p.args) {
			what += " " + p.args[i+1]
		}
	} else if len(p.args) > 0 {
		what = filepath.Base(p.args[0])
	}
	return fmt.Sprintf("pid %d (%s)", p.pid, what)
}

// processHomeObservation reads pid's HOME from its environment (processEnviron: /proc on Linux,
// kern.procargs2 on darwin) and reports whether it is home.
func processHomeObservation(pid int, home string) (bool, error) {
	env, err := processEnviron(pid)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errHomeObservationUnknown, err)
	}
	if len(env) == 0 {
		return false, fmt.Errorf("%w: %w: pid %d has an empty environment", errHomeOwnershipChanged, errHomeEnvironmentCleared, pid)
	}
	want := "HOME=" + filepath.Clean(home)
	for _, kv := range env {
		if strings.HasPrefix(kv, "HOME=") {
			if "HOME="+filepath.Clean(strings.TrimPrefix(kv, "HOME=")) == want {
				return true, nil
			}
			return false, fmt.Errorf("%w: pid %d now has a different HOME", errHomeOwnershipChanged, pid)
		}
	}
	return false, fmt.Errorf("%w: pid %d no longer has HOME", errHomeOwnershipChanged, pid)
}

// homeProcesses lists the live processes running with HOME=home, other than this test binary
// and its descendants.
func homeProcesses(home string) []homeProcess {
	if home == "" {
		return nil
	}
	pids, err := processPIDs()
	if err != nil {
		return nil
	}
	parent := map[int]int{}
	var mine []int
	for _, pid := range pids {
		parent[pid] = processParent(pid)
		// The HOME read first: it is one kernel read, where processGone execs ps per pid on darwin.
		if pid != os.Getpid() && processRunsWithHome(pid, home) && !processGone(pid) {
			mine = append(mine, pid)
		}
	}
	ownDescendant := func(pid int) bool {
		for seen := 0; pid > 1 && seen < 64; seen++ {
			if pid == os.Getpid() {
				return true
			}
			pid = parent[pid]
		}
		return false
	}
	var out []homeProcess
	for _, pid := range mine {
		if ownDescendant(pid) {
			continue
		}
		args, argsErr := processArgs(pid)
		startTime, statErr := processStartTime(pid)
		matchesHome, homeErr := processHomeObservation(pid, home)
		if homeErr == nil && !matchesHome {
			homeErr = fmt.Errorf("%w: pid %d no longer has HOME=%s", errHomeOwnershipChanged, pid, home)
		}
		verifiedStartTime, verifiedStatErr := processStartTime(pid)
		if statErr == nil && verifiedStatErr != nil {
			statErr = verifiedStatErr
		} else if statErr == nil && startTime != verifiedStartTime {
			statErr = errors.New("process identity changed while reading its HOME and arguments")
		}
		if processGone(pid) {
			continue
		}
		out = append(out, homeProcess{
			pid: pid, ppid: parent[pid], args: args, argsErr: argsErr,
			startTime: startTime, statErr: statErr, homeErr: homeErr,
			initialHomeMatched: true, homeMatched: bracketedHomeMatch(true, matchesHome, homeErr, statErr),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].pid < out[j].pid })
	return out
}

// stopHomeProcesses stops every process left running under home (see the file header for which,
// names the ones it signalled. It returns once a listing finds nothing under home, or with an
// error when a live process cannot be classified or survives the stop bound (killing only targets
// it can safely signal).
func stopHomeProcesses(home string) ([]string, error) {
	return stopHomeProcessesWithin(home, homeProcessStopBound, preparationWorkerTermGrace)
}

func stopHomeProcessesWithin(home string, bound, grace time.Duration) ([]string, error) {
	return stopHomeProcessesWithinWithProbes(home, bound, grace, stopProcessProbes{
		list: homeProcesses, inspect: inspectStopProcess, home: processHomeObservation, kill: syscall.Kill,
	})
}

type stopProcessSnapshot struct {
	gone               bool
	args               []string
	startTime          string
	state              string
	stateFound         bool
	killErr            error
	stateErr           error
	flags              uint64
	flagsFound         bool
	flagsErr           error
	lateStartTime      string
	lateStartTimeFound bool
	lateStartTimeErr   error
	lateHomeErr        error
	exiting            bool
	reads              []string
	observedAt         time.Time
}

var errHomeObservationUnknown = errors.New("HOME observation was unreadable")
var errHomeOwnershipChanged = errors.New("process no longer has the listed HOME")
var errHomeEnvironmentCleared = errors.New("process environment was cleared")

// errHomeDeparted marks a process let go because its HOME left (homeDeparted): never signalled,
// and the home is listed again before the stop may return.
var errHomeDeparted = errors.New("process environment no longer names this HOME")

// homeDepartureWait bounds how long the stop waits for a process whose HOME left its environment
// to end before letting it be.
const homeDepartureWait = 2 * time.Second

// homeDeparted reports a HOME read that found the environment still populated but no longer
// naming this HOME: without HOME, or with a different one. A process does that by exec'ing a
// program with a new environment, keeping its pid and start time. Podman does exactly that, which
// is how CI run 40012293896 met it: it runs its OCI runtime (its `kill` and `delete` among them)
// through utils.ExecCmdWithStdStreams with an environment of XDG_RUNTIME_DIR alone (read in
// podman 5.8.9's libpod/oci_conmon_common.go; CI ran 4.9.3), and Go's os/exec starts a child
// with CLONE_VM|CLONE_VFORK, so until its execve lands the child reads as podman, argv and
// HOME included. The census's first HOME read caught it then, its bracketed second read after.
//
// By the stop's own criterion (the file header: a process is this test's because its
// environment carries the HOME) such a process is no longer provably this test's, so it is
// NEVER signalled: the start-time guard ties a pid to one process, not to this HOME. Nor does it
// fail the stop, which fails only for a process provably under the HOME. It is waited for, up to
// homeDepartureWait, so a departing runtime child is usually gone before the temp dir is
// removed, and the home is listed again, so a process that comes back under the HOME is stopped
// as any other. An emptied environment is not a departure: that is an exiting process, which
// provenExitingStopTarget handles.
func homeDeparted(err error) bool {
	return errors.Is(err, errHomeOwnershipChanged) && !errors.Is(err, errHomeEnvironmentCleared)
}

// awaitHomeDeparture waits, up to homeDepartureWait and the stop's deadline, for a departed
// process (homeDeparted) to end, to become a different process, or to name this HOME again. It
// never signals, and it reports nothing: whichever happens, the next listing decides.
func awaitHomeDeparture(home string, p homeProcess, deadline time.Time, probes stopProcessProbes) {
	until := probes.now().Add(homeDepartureWait)
	if deadline.Before(until) {
		until = deadline
	}
	for {
		snapshot, err := probes.inspect(p.pid)
		if err != nil || snapshot.gone || p.startTime == "" || snapshot.startTime != p.startTime {
			return
		}
		if probes.home != nil {
			if matches, err := probes.home(p.pid, home); err == nil && matches {
				return
			}
		}
		pause := probes.until(until)
		if pause <= 0 {
			return
		}
		if pause > 50*time.Millisecond {
			pause = 50 * time.Millisecond
		}
		probes.sleep(pause)
	}
}

type uncertainHomeObservationError struct {
	err error
}

func (e *uncertainHomeObservationError) Error() string { return e.err.Error() }
func (e *uncertainHomeObservationError) Unwrap() error { return e.err }

type stopProcessProbes struct {
	list    func(string) []homeProcess
	inspect func(int) (stopProcessSnapshot, error)
	home    func(int, string) (bool, error)
	kill    func(int, syscall.Signal) error
	// clock is the stop's source of time. Nil means the real clock; a test supplies a fake so the
	// deadline is driven by events (each pause advances it) instead of by wall time.
	clock *stopClock
}

// stopClock is an injectable clock for the stop loop.
type stopClock struct {
	now   func() time.Time
	sleep func(time.Duration)
}

// fakeStopClock is a deterministic stopClock: time moves only when the stop pauses (sleep) and by
// one microsecond per reading, so a loop that never pauses still reaches its deadline. No test
// outcome depends on how long the machine takes.
type fakeStopClock struct {
	mu    sync.Mutex
	start time.Time
	t     time.Time
}

func newFakeStopClock() *fakeStopClock {
	base := time.Unix(1_700_000_000, 0)
	return &fakeStopClock{start: base, t: base}
}

func (f *fakeStopClock) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t = f.t.Add(time.Microsecond)
	return f.t
}

func (f *fakeStopClock) sleep(d time.Duration) {
	if d <= 0 {
		return
	}
	f.mu.Lock()
	f.t = f.t.Add(d)
	f.mu.Unlock()
}

// elapsed is the fake time that has passed since the clock was made.
func (f *fakeStopClock) elapsed() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t.Sub(f.start)
}

// on returns probes that read this clock.
func (f *fakeStopClock) on(p stopProcessProbes) stopProcessProbes {
	p.clock = &stopClock{now: f.now, sleep: f.sleep}
	return p
}

func (p stopProcessProbes) now() time.Time {
	if p.clock != nil {
		return p.clock.now()
	}
	return time.Now()
}

func (p stopProcessProbes) until(t time.Time) time.Duration { return t.Sub(p.now()) }

func (p stopProcessProbes) sleep(d time.Duration) {
	if p.clock != nil {
		p.clock.sleep(d)
		return
	}
	time.Sleep(d)
}

func inspectStopProcess(pid int) (stopProcessSnapshot, error) {
	var reads []string
	observe := func(name string) processLivenessObservation {
		reads = append(reads, name)
		return observeProcessLiveness(pid)
	}
	result := func(gone bool, args []string, startTime string, live processLivenessObservation) stopProcessSnapshot {
		return stopProcessSnapshot{
			gone: gone, args: args, startTime: startTime,
			state: live.state, stateFound: live.found, killErr: live.killErr, stateErr: live.stateErr,
			flags: live.flags, flagsFound: live.flagsFound, flagsErr: live.flagsErr,
			lateStartTime: live.startTime, lateStartTimeFound: live.startTimeFound, lateStartTimeErr: live.startTimeErr,
			reads: append([]string(nil), reads...), observedAt: time.Now(),
		}
	}

	live := observe("gone-before")
	if live.gone {
		return result(true, nil, "", live), nil
	}
	reads = append(reads, "start-time")
	startTime, err := processStartTime(pid)
	if err != nil {
		live = observe("gone-after-start-error")
		if live.gone {
			return result(true, nil, "", live), nil
		}
		return stopProcessSnapshot{}, fmt.Errorf("read process identity: %w", err)
	}
	reads = append(reads, "cmdline")
	args, err := processArgs(pid)
	if err != nil {
		live = observe("gone-after-argument-error")
		if live.gone {
			return result(true, nil, startTime, live), nil
		}
		return stopProcessSnapshot{}, fmt.Errorf("read process arguments: %w", err)
	}
	live = observe("gone-after")
	if live.gone {
		return result(true, nil, startTime, live), nil
	}
	return result(false, args, startTime, live), nil
}

type provenExitObservation struct {
	exiting     bool
	reason      string
	lateHomeErr error
}

// provenExitingStopTarget recognizes only a process whose same post-argv stat ties PF_EXITING, a
// valid live state, and field-22 starttime to the listed identity. That process is either
// already owned (its bracketed HOME read matched) or one whose bracketed read found its
// environment already released: first seen while exiting, after the kernel dropped its memory, so
// its HOME can no longer be confirmed but it can run no more code under any HOME. Either is only
// WAITED for, never signalled, so an unconfirmed one claims no ownership; anything else whose
// HOME was not confirmed is refused. A late unreadable HOME observation remains visible and is
// retained only through the existing bound.
func provenExitingStopTarget(home string, p homeProcess, snapshot stopProcessSnapshot, probes stopProcessProbes) (provenExitObservation, error) {
	switch {
	case !p.homeMatched && !errors.Is(p.homeErr, errHomeEnvironmentCleared):
		return provenExitObservation{reason: "HOME ownership was not previously confirmed"}, nil
	case p.homeErr != nil && !errors.Is(p.homeErr, errHomeEnvironmentCleared):
		return provenExitObservation{reason: "prior HOME observation was not coherent"}, nil
	case p.statErr != nil || p.startTime == "":
		return provenExitObservation{reason: "listed process identity was unavailable"}, nil
	case snapshot.startTime != p.startTime:
		return provenExitObservation{reason: "pre-argv process identity changed"}, nil
	case snapshot.lateStartTimeErr != nil || !snapshot.lateStartTimeFound:
		return provenExitObservation{reason: "post-argv process starttime is unavailable"}, nil
	case snapshot.lateStartTime != p.startTime:
		return provenExitObservation{reason: "post-argv process identity changed"}, nil
	case len(snapshot.args) != 0:
		return provenExitObservation{reason: "process arguments are no longer empty"}, nil
	case snapshot.stateErr != nil || !snapshot.stateFound || !validLiveLinuxProcessState(snapshot.state):
		return provenExitObservation{reason: "post-argv process state is not a valid live Linux state"}, nil
	case !snapshot.flagsFound || snapshot.flagsErr != nil || snapshot.flags&linuxPFExiting == 0:
		return provenExitObservation{reason: "post-argv Linux stat does not prove PF_EXITING"}, nil
	case probes.home == nil:
		return provenExitObservation{reason: "HOME observation probe is unavailable"}, errors.New("HOME observation probe is unavailable")
	}

	matches, err := probes.home(p.pid, home)
	if err != nil {
		if errors.Is(err, errHomeEnvironmentCleared) && !matches {
			return provenExitObservation{exiting: true}, nil
		}
		if !matches && errors.Is(err, errHomeObservationUnknown) &&
			(errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EACCES)) {
			return provenExitObservation{exiting: true, lateHomeErr: err}, nil
		}
		return provenExitObservation{}, fmt.Errorf("revalidating exiting %s HOME ownership: %w; %s", p, err, exitingHomeObservationDiagnostic(p, snapshot, err))
	}
	if !matches {
		return provenExitObservation{}, fmt.Errorf("revalidating exiting %s: process no longer has HOME=%s", p, home)
	}
	return provenExitObservation{exiting: true}, nil
}

func validLiveLinuxProcessState(state string) bool {
	return len(state) == 1 && strings.ContainsRune("RSDTtKWPIN", rune(state[0]))
}

func validateStopTarget(home string, p homeProcess, probes stopProcessProbes) (stopProcessSnapshot, bool, error) {
	snapshot, err := probes.inspect(p.pid)
	return validateStopTargetObservation(home, p, snapshot, err, probes)
}

func validateStopTargetObservation(home string, p homeProcess, snapshot stopProcessSnapshot, inspectErr error, probes stopProcessProbes) (stopProcessSnapshot, bool, error) {
	if inspectErr != nil {
		return stopProcessSnapshot{}, false, fmt.Errorf("revalidating %s before signalling: %w", p, inspectErr)
	}
	if snapshot.gone {
		return snapshot, false, nil
	}
	if p.homeErr != nil && !errors.Is(p.homeErr, errHomeEnvironmentCleared) {
		if errors.Is(p.homeErr, errHomeObservationUnknown) {
			return stopProcessSnapshot{}, false, fmt.Errorf("revalidating %s before signalling: %w", p, &uncertainHomeObservationError{err: p.homeErr})
		}
		return stopProcessSnapshot{}, false, fmt.Errorf("revalidating %s before signalling: %w", p, p.homeErr)
	}
	if p.statErr != nil || p.startTime == "" {
		if p.statErr != nil {
			return stopProcessSnapshot{}, false, fmt.Errorf("revalidating %s before signalling: original process identity was unreadable: %w", p, p.statErr)
		}
		return stopProcessSnapshot{}, false, fmt.Errorf("revalidating %s before signalling: original process identity was empty", p)
	}
	if snapshot.startTime != p.startTime {
		return stopProcessSnapshot{}, false, fmt.Errorf("revalidating %s before signalling: pid now names a different process", p)
	}
	// Listed with its environment read empty but now reading arguments under the same starttime:
	// not an exiting process (one never reads arguments again) but one caught mid-exec, whose
	// argv and environment read empty until the new image's are in place (CI run 41417994575's
	// catatonit). Its HOME was never confirmed, so it is re-observed as an uncertain candidate
	// (reobserveUncertainHome), stopped only once a fresh HOME read names this home.
	if !p.exiting && errors.Is(p.homeErr, errHomeEnvironmentCleared) && len(snapshot.args) > 0 {
		return stopProcessSnapshot{}, false, fmt.Errorf("revalidating %s before signalling: its arguments returned after an empty environment read: %w",
			p, &uncertainHomeObservationError{err: p.homeErr})
	}
	if p.exiting || p.homeErr != nil {
		proof, err := provenExitingStopTarget(home, p, snapshot, probes)
		if err != nil {
			return stopProcessSnapshot{}, false, err
		}
		if !proof.exiting {
			return stopProcessSnapshot{}, false, fmt.Errorf("revalidating exiting process identity for %s: %s", p, proof.reason)
		}
		snapshot.exiting = true
		snapshot.lateHomeErr = proof.lateHomeErr
	}
	return snapshot, true, nil
}

func reobserveUncertainHome(home string, p homeProcess, deadline time.Time, probes stopProcessProbes) (homeProcess, bool, error) {
	for {
		if probes.now().After(deadline) {
			return homeProcess{}, false, fmt.Errorf("revalidating %s: HOME classification remained unreadable through the stop bound", p)
		}
		latest := probes.list(home)
		var listed *homeProcess
		for i := range latest {
			if latest[i].pid == p.pid {
				listed = &latest[i]
				break
			}
		}
		snapshot, err := probes.inspect(p.pid)
		if err != nil {
			return homeProcess{}, false, fmt.Errorf("revalidating %s after an uncertain HOME observation: %w", p, err)
		}
		if snapshot.gone {
			return homeProcess{}, false, nil
		}
		if listed != nil {
			if listed.statErr != nil {
				return homeProcess{}, false, fmt.Errorf("revalidating %s: current process identity was unreadable: %w", p, listed.statErr)
			}
			if listed.startTime != "" && listed.startTime != p.startTime {
				return homeProcess{}, false, fmt.Errorf("revalidating %s: pid now names a different process", p)
			}
			if homeDeparted(listed.homeErr) {
				awaitHomeDeparture(home, p, deadline, probes)
				return homeProcess{}, false, fmt.Errorf("revalidating %s: %w: %w", p, errHomeDeparted, listed.homeErr)
			}
			if listed.homeErr != nil && !errors.Is(listed.homeErr, errHomeObservationUnknown) {
				return homeProcess{}, false, fmt.Errorf("revalidating %s HOME ownership: %w", p, listed.homeErr)
			}
		}
		if p.statErr != nil || p.startTime == "" {
			return homeProcess{}, false, fmt.Errorf("revalidating %s: original process identity was unreadable or empty", p)
		}
		if snapshot.startTime != p.startTime {
			return homeProcess{}, false, fmt.Errorf("revalidating %s: pid now names a different process", p)
		}
		if len(snapshot.args) == 0 {
			// A process caught exiting reads with an empty argv for a moment; wait for it within
			// the stop bound, as the signalling path does, and fail closed only past it.
			if probes.now().Before(deadline) {
				pause := probes.until(deadline)
				if pause > 50*time.Millisecond {
					pause = 50 * time.Millisecond
				}
				probes.sleep(pause)
				continue
			}
			original := fmt.Errorf("revalidating %s: live process has no classifiable arguments", p)
			return homeProcess{}, false, fmt.Errorf("%w; %s", original, emptyArgStopDiagnostic(p, snapshot))
		}
		if probes.home == nil {
			return homeProcess{}, false, fmt.Errorf("revalidating %s: HOME observation probe is unavailable", p)
		}
		matches, err := probes.home(p.pid, home)
		if homeDeparted(err) || (err == nil && !matches) {
			awaitHomeDeparture(home, p, deadline, probes)
			return homeProcess{}, false, fmt.Errorf("revalidating %s: %w: no longer has HOME=%s", p, errHomeDeparted, home)
		}
		if err != nil && !errors.Is(err, errHomeObservationUnknown) {
			return homeProcess{}, false, fmt.Errorf("revalidating %s HOME ownership: %w", p, err)
		}
		if err == nil && matches {
			p.args = snapshot.args
			p.argsErr = nil
			p.homeErr = nil
			if listed != nil {
				p.ppid = listed.ppid
			}
			return p, true, nil
		}
		remaining := probes.until(deadline)
		if remaining <= 0 {
			continue
		}
		if remaining > 50*time.Millisecond {
			remaining = 50 * time.Millisecond
		}
		probes.sleep(remaining)
	}
}

// reobserveTransientEmptyArguments handles the bounded interval where a previously classifiable
// HOME-owned process has empty argv on revalidation. It never signals an empty or
// unreadable argv: the same start time and a fresh matching HOME observation are required before
// the refreshed arguments can return to the ordinary stop classification.
func reobserveTransientEmptyArguments(home string, p homeProcess, snapshot stopProcessSnapshot, deadline time.Time, probes stopProcessProbes) (refreshed homeProcess, observed stopProcessSnapshot, live, ownershipDeparted, retried bool, err error) {
	if p.argsErr != nil || len(p.args) == 0 || p.statErr != nil || p.startTime == "" ||
		!p.homeMatched || p.homeErr != nil || p.lateHomeErr != nil || probes.home == nil {
		return p, snapshot, true, false, false, nil
	}
	retried = true
	for {
		if snapshot.gone {
			return p, snapshot, false, false, true, nil
		}
		if snapshot.startTime != p.startTime {
			return p, snapshot, false, false, true, fmt.Errorf("revalidating %s while argv was empty: pid now names a different process", p)
		}
		if len(snapshot.args) == 0 {
			proof, err := provenExitingStopTarget(home, p, snapshot, probes)
			if err != nil {
				return p, snapshot, false, false, true, err
			}
			if proof.exiting {
				p.exiting = true
				p.lateHomeErr = proof.lateHomeErr
				snapshot.exiting = true
				snapshot.lateHomeErr = proof.lateHomeErr
				return p, snapshot, true, false, true, nil
			}
		}
		matches, homeErr := probes.home(p.pid, home)
		if homeDeparted(homeErr) || (homeErr == nil && !matches) {
			awaitHomeDeparture(home, p, deadline, probes)
			return p, snapshot, false, true, true, nil
		}
		if homeErr != nil && !errors.Is(homeErr, errHomeObservationUnknown) && !errors.Is(homeErr, errHomeEnvironmentCleared) {
			return p, snapshot, false, false, true, fmt.Errorf("revalidating %s HOME ownership while argv was empty: %w", p, homeErr)
		}
		if homeErr == nil && matches && len(snapshot.args) > 0 {
			p.args = append([]string(nil), snapshot.args...)
			p.argsErr = nil
			p.homeErr = nil
			p.homeMatched = true
			return p, snapshot, true, false, true, nil
		}
		if !probes.now().Before(deadline) {
			if homeErr != nil {
				return p, snapshot, false, false, true, fmt.Errorf("revalidating %s while argv was empty: HOME ownership remained unreadable through the stop bound: %w", p, homeErr)
			}
			original := fmt.Errorf("revalidating %s before signalling: live process has no classifiable arguments", p)
			return p, snapshot, false, false, true, fmt.Errorf("%w; %s", original, emptyArgStopDiagnostic(p, snapshot))
		}
		pause := probes.until(deadline)
		if pause > 50*time.Millisecond {
			pause = 50 * time.Millisecond
		}
		probes.sleep(pause)
		snapshot, err = probes.inspect(p.pid)
		if err != nil {
			return p, snapshot, false, false, true, fmt.Errorf("revalidating %s while waiting for classifiable arguments: %w", p, err)
		}
	}
}

func stopDiagnosticErrorClass(err error) string {
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, errProcessStatFlagsUnavailable):
		return "unsupported"
	case errors.Is(err, os.ErrPermission):
		return "permission"
	case errors.Is(err, os.ErrNotExist):
		return "not-found"
	case errors.Is(err, syscall.ESRCH):
		return "no-such-process"
	case errors.Is(err, errHomeObservationUnknown):
		return "home-unreadable"
	case errors.Is(err, errHomeOwnershipChanged):
		return "home-changed"
	default:
		return "other"
	}
}

func stopDiagnosticState(snapshot stopProcessSnapshot) string {
	if snapshot.stateErr != nil {
		return "unreadable"
	}
	if !snapshot.stateFound {
		return "not-found"
	}
	if snapshot.state == "" {
		return "empty"
	}
	for _, r := range snapshot.state {
		if !(r >= 'A' && r <= 'Z') && !(r >= 'a' && r <= 'z') && r != '+' && r != '-' {
			return "other"
		}
	}
	return snapshot.state
}

func exitingHomeObservationDiagnostic(p homeProcess, snapshot stopProcessSnapshot, homeErr error) string {
	start := func(value string) string {
		if value == "" || len(value) > 20 {
			return "unavailable"
		}
		for _, r := range value {
			if r < '0' || r > '9' {
				return "invalid"
			}
		}
		return value
	}
	state := "unavailable"
	switch {
	case snapshot.stateErr != nil:
		state = "unreadable"
	case !snapshot.stateFound:
		state = "not-found"
	case snapshot.state == "":
		state = "empty"
	case len(snapshot.state) != 1:
		state = "other"
	default:
		r := rune(snapshot.state[0])
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '+' || r == '-' {
			state = snapshot.state
		} else {
			state = "other"
		}
	}
	flags := "unavailable"
	flagsError := stopDiagnosticErrorClass(snapshot.flagsErr)
	if !snapshot.flagsFound && snapshot.flagsErr == nil {
		flagsError = "unavailable"
	}
	pfExiting := "unknown"
	if snapshot.flagsFound && snapshot.flagsErr == nil {
		flags = strconv.FormatUint(snapshot.flags, 10)
		if snapshot.flags&linuxPFExiting != 0 {
			pfExiting = "true"
		} else {
			pfExiting = "false"
		}
	}
	return fmt.Sprintf("exiting-home-observation{pid=%d,expected-start=%s,listed-start=%s,held=%t,before-start=%s,after-start=%s,home-owned-before=%t,home-error=%s,state=%s,state-error=%s,flags=%s,flags-error=%s,pf-exiting=%s}",
		p.pid, start(p.startTime), start(p.startTime), p.exiting, start(snapshot.startTime), start(snapshot.lateStartTime),
		p.homeMatched, stopDiagnosticErrorClass(homeErr), state, stopDiagnosticErrorClass(snapshot.stateErr), flags, flagsError, pfExiting)
}

func emptyArgStopDiagnostic(p homeProcess, snapshot stopProcessSnapshot) string {
	homeClass := "matched"
	if p.homeErr != nil {
		homeClass = stopDiagnosticErrorClass(p.homeErr)
	}
	reads := snapshot.reads
	if len(reads) > 8 {
		reads = reads[:8]
	}
	readOrder := strings.Join(reads, ",")
	if readOrder == "" {
		readOrder = "unavailable"
	}
	observedAt := "unknown"
	if !snapshot.observedAt.IsZero() {
		observedAt = snapshot.observedAt.UTC().Format(time.RFC3339Nano)
	}
	flags := "unavailable"
	flagsError := "unavailable"
	if snapshot.flagsErr != nil {
		flagsError = stopDiagnosticErrorClass(snapshot.flagsErr)
	}
	if snapshot.flagsFound {
		flags = strconv.FormatUint(snapshot.flags, 10)
		flagsError = "none"
	}
	return fmt.Sprintf("empty-argv-observation{pid=%d,start=%s,home=%s,listed-args=%d,listed-args-error=%s,args=%d,args-error=%s,state=%s,state-error=%s,flags=%s,flags-error=%s,kill-error=%s,reads=%s,observed=%s}",
		p.pid, p.startTime, homeClass, len(p.args), stopDiagnosticErrorClass(p.argsErr),
		len(snapshot.args), stopDiagnosticErrorClass(nil), stopDiagnosticState(snapshot),
		stopDiagnosticErrorClass(snapshot.stateErr), flags, flagsError,
		stopDiagnosticErrorClass(snapshot.killErr), readOrder, observedAt)
}

// coherentOwnedStopSnapshot accepts a fresh, live, non-empty argv tied to the original pid's
// field-22 starttime. It is only one part of the HOME bracket; callers must not promote it alone.
func coherentOwnedStopSnapshot(p homeProcess, snapshot stopProcessSnapshot, wantArgs []string) error {
	switch {
	case snapshot.gone:
		return errors.New("process disappeared during ownership revalidation")
	case snapshot.startTime != p.startTime || snapshot.startTime == "":
		return errors.New("pid now names a different process")
	case snapshot.lateStartTimeErr != nil || !snapshot.lateStartTimeFound || snapshot.lateStartTime != p.startTime:
		return errors.New("post-argv process identity is unavailable or changed")
	case snapshot.stateErr != nil || !snapshot.stateFound || !validLiveLinuxProcessState(snapshot.state):
		return errors.New("process state is not a valid live state")
	case len(snapshot.args) == 0:
		return errors.New("process arguments are empty")
	case wantArgs != nil && !slices.Equal(snapshot.args, wantArgs):
		return errors.New("process arguments changed during ownership revalidation")
	case snapshot.flagsFound && snapshot.flagsErr == nil && snapshot.flags&linuxPFExiting != 0:
		return errors.New("process is entering exit")
	default:
		return nil
	}
}

// reobserveClearedHome waits only within the existing stop deadline for a candidate whose first
// HOME matched but whose bracketed HOME read cleared. Empty HOME/argv are never exit evidence; a
// live candidate is promoted only by matching identity/argv inspections around a fresh HOME read.
// A kernel-proven exiting identity is wait-only until independent disappearance or Z-state.
func reobserveClearedHome(home string, p homeProcess, deadline time.Time, probes stopProcessProbes) (refreshed homeProcess, live, departed bool, err error) {
	if p.statErr != nil {
		return p, false, false, fmt.Errorf("revalidating %s: original process identity was unreadable: %w", p, p.statErr)
	}
	if p.startTime == "" {
		return p, false, false, fmt.Errorf("revalidating %s: original process identity was empty", p)
	}
	if probes.list == nil || probes.inspect == nil || probes.home == nil {
		return p, false, false, errors.New("revalidating cleared-HOME process: probes are unavailable")
	}
	var lastObservation error = errHomeEnvironmentCleared
	exitingObserved := false
	for {
		if !probes.now().Before(deadline) {
			if exitingObserved {
				return p, false, false, fmt.Errorf("revalidating %s: same-starttime PF_EXITING process remains live through the stop bound; it was not signalled", p)
			}
			return p, false, false, fmt.Errorf("revalidating %s: HOME classification remained unconfirmed through the stop bound: %w", p, lastObservation)
		}
		for _, listed := range probes.list(home) {
			if listed.pid != p.pid {
				continue
			}
			if listed.statErr != nil {
				return p, false, false, fmt.Errorf("revalidating %s: current listed process identity was unreadable: %w", p, listed.statErr)
			}
			if listed.startTime == "" {
				return p, false, false, fmt.Errorf("revalidating %s: current listed process identity was empty", p)
			}
			if listed.startTime != p.startTime {
				return p, false, false, fmt.Errorf("revalidating %s: pid now names a different process", p)
			}
			if homeDeparted(listed.homeErr) || (listed.homeErr == nil && !listed.homeMatched) {
				awaitHomeDeparture(home, p, deadline, probes)
				return p, false, true, nil
			}
		}

		before, inspectErr := probes.inspect(p.pid)
		if inspectErr != nil {
			lastObservation = inspectErr
		} else if before.gone || (before.stateFound && before.state == "Z") {
			return p, false, false, nil
		} else if before.startTime != p.startTime || before.startTime == "" {
			return p, false, false, fmt.Errorf("revalidating %s: pid now names a different process", p)
		} else if !before.gone && before.lateStartTimeFound && before.lateStartTime == p.startTime &&
			before.stateErr == nil && before.stateFound && validLiveLinuxProcessState(before.state) &&
			before.flagsErr == nil && before.flagsFound && before.flags&linuxPFExiting != 0 && len(before.args) == 0 {
			exitingObserved = true
		}
		if exitingObserved {
			// Once same-starttime PF_EXITING is observed with empty argv this candidate remains
			// wait-only, even if a later read is odd. Do not infer disappearance from an empty census.
			pause := probes.until(deadline)
			if pause > 10*time.Millisecond {
				pause = 10 * time.Millisecond
			}
			probes.sleep(pause)
			continue
		}
		if inspectErr == nil && !before.gone && len(before.args) > 0 {
			if bracketErr := coherentOwnedStopSnapshot(p, before, nil); bracketErr != nil {
				if strings.Contains(bracketErr.Error(), "different process") {
					return p, false, false, fmt.Errorf("revalidating %s: %w", p, bracketErr)
				}
				lastObservation = bracketErr
			} else {
				matches, homeErr := probes.home(p.pid, home)
				if homeDeparted(homeErr) || (homeErr == nil && !matches) {
					awaitHomeDeparture(home, p, deadline, probes)
					return p, false, true, nil
				}
				if homeErr != nil {
					lastObservation = homeErr
				} else {
					after, afterErr := probes.inspect(p.pid)
					if afterErr != nil {
						lastObservation = afterErr
					} else if after.gone || (after.stateFound && after.state == "Z") {
						return p, false, false, nil
					} else if after.startTime != p.startTime || after.startTime == "" {
						return p, false, false, fmt.Errorf("revalidating %s after fresh HOME: pid now names a different process", p)
					} else if bracketErr := coherentOwnedStopSnapshot(p, after, before.args); bracketErr != nil {
						lastObservation = bracketErr
					} else {
						p.args = append([]string(nil), after.args...)
						p.argsErr = nil
						p.homeErr = nil
						p.homeMatched = true
						p.freshHomeBeforeSignal = true
						return p, true, false, nil
					}
				}
			}
		}
		pause := probes.until(deadline)
		if pause > 10*time.Millisecond {
			pause = 10 * time.Millisecond
		}
		probes.sleep(pause)
	}
}

// validateFreshHomeBeforeSignal repeats the complete same-identity argv/HOME bracket immediately
// before signalling a candidate promoted from a cleared HOME read.
func validateFreshHomeBeforeSignal(home string, p homeProcess, probes stopProcessProbes) (snapshot stopProcessSnapshot, live, departed bool, err error) {
	before, err := probes.inspect(p.pid)
	if err != nil {
		return stopProcessSnapshot{}, false, false, fmt.Errorf("revalidating %s immediately before signalling: %w", p, err)
	}
	if before.gone || (before.stateFound && before.state == "Z") {
		return before, false, false, nil
	}
	if err := coherentOwnedStopSnapshot(p, before, p.args); err != nil {
		return stopProcessSnapshot{}, false, false, fmt.Errorf("revalidating %s immediately before signalling: %w", p, err)
	}
	matches, homeErr := probes.home(p.pid, home)
	if homeDeparted(homeErr) || (homeErr == nil && !matches) {
		return stopProcessSnapshot{}, false, true, nil
	}
	if homeErr != nil {
		return stopProcessSnapshot{}, false, false, fmt.Errorf("revalidating %s HOME immediately before signalling: %w", p, homeErr)
	}
	after, err := probes.inspect(p.pid)
	if err != nil {
		return stopProcessSnapshot{}, false, false, fmt.Errorf("revalidating %s after final HOME read: %w", p, err)
	}
	if after.gone || (after.stateFound && after.state == "Z") {
		return after, false, false, nil
	}
	if err := coherentOwnedStopSnapshot(p, after, before.args); err != nil {
		return stopProcessSnapshot{}, false, false, fmt.Errorf("revalidating %s after final HOME read: %w", p, err)
	}
	return after, true, false, nil
}

// refreshStopListing revalidates one listing. needsRelist reports that a process left the
// listing during revalidation, by changing HOME or disappearing after argv retry, so the caller
// lists again before it may return.
func refreshStopListing(home string, procs []homeProcess, deadline time.Time, probes stopProcessProbes) (current []homeProcess, needsRelist bool, err error) {
	for _, p := range procs {
		if p.initialHomeMatched && !p.homeMatched && errors.Is(p.homeErr, errHomeEnvironmentCleared) && !p.exiting {
			refreshed, live, departed, err := reobserveClearedHome(home, p, deadline, probes)
			if err != nil {
				return nil, false, err
			}
			if departed || !live {
				needsRelist = true
				continue
			}
			current = append(current, refreshed)
			continue
		}
		if homeDeparted(p.homeErr) {
			awaitHomeDeparture(home, p, deadline, probes)
			needsRelist = true
			continue
		}
		snapshot, live, err := validateStopTarget(home, p, probes)
		var uncertain *uncertainHomeObservationError
		if err != nil && errors.As(err, &uncertain) {
			var refreshed homeProcess
			var stillLive bool
			refreshed, stillLive, err = reobserveUncertainHome(home, p, deadline, probes)
			if errors.Is(err, errHomeDeparted) {
				needsRelist = true
				continue
			}
			if err == nil && stillLive {
				p = refreshed
				snapshot, live = stopProcessSnapshot{args: p.args, startTime: p.startTime}, true
			}
		}
		if err != nil {
			if p.argsErr != nil {
				return nil, false, fmt.Errorf("revalidating %s after its initial argument read failed: %w; revalidation: %v", p, p.argsErr, err)
			}
			return nil, false, err
		}
		if snapshot.lateHomeErr != nil && p.lateHomeErr == nil {
			p.lateHomeErr = snapshot.lateHomeErr
		}
		if !live {
			continue
		}
		if len(snapshot.args) == 0 {
			if !snapshot.exiting {
				proof, err := provenExitingStopTarget(home, p, snapshot, probes)
				if err != nil {
					return nil, false, err
				}
				snapshot.exiting = proof.exiting
				snapshot.lateHomeErr = proof.lateHomeErr
			}
			if snapshot.exiting && !probes.now().Before(deadline) {
				snapshot.exiting = false
			}
			if snapshot.exiting {
				p.exiting = true
				if p.lateHomeErr == nil && snapshot.lateHomeErr != nil {
					p.lateHomeErr = snapshot.lateHomeErr
				}
				current = append(current, p)
				continue
			}
			refreshed, observed, stillLive, ownershipDeparted, retried, err := reobserveTransientEmptyArguments(home, p, snapshot, deadline, probes)
			if err != nil {
				return nil, false, err
			}
			if ownershipDeparted {
				needsRelist = true
				continue
			}
			if retried {
				if !stillLive {
					needsRelist = true
					continue
				}
				p, snapshot = refreshed, observed
				if p.exiting || snapshot.exiting {
					p.exiting = true
					current = append(current, p)
					continue
				}
			}
			if len(snapshot.args) == 0 {
				original := fmt.Errorf("revalidating %s before signalling: live process has no classifiable arguments", p)
				return nil, false, fmt.Errorf("%w; %s", original, emptyArgStopDiagnostic(p, snapshot))
			}
		}
		p.args = snapshot.args
		p.argsErr = nil
		current = append(current, p)
	}
	return current, needsRelist, nil
}

// deadline bounds the wait for a target that reads no arguments at the moment of signalling.
func signalStopTarget(home string, p homeProcess, signal syscall.Signal, deadline time.Time, probes stopProcessProbes) (bool, error) {
	var snapshot stopProcessSnapshot
	var live, departed bool
	var err error
	if p.freshHomeBeforeSignal {
		snapshot, live, departed, err = validateFreshHomeBeforeSignal(home, p, probes)
		if err != nil || !live || departed {
			return false, err
		}
	} else {
		snapshot, live, err = validateStopTarget(home, p, probes)
		if err != nil || !live {
			return false, err
		}
	}
	// Classified with arguments, now reading none: usually a process caught exiting (CI run
	// 41149159622, TestYoloDirectCommand's podman). Its identity cannot be confirmed, so it is
	// not signalled; it is watched until it is gone or reads its arguments again, and fails
	// closed past the deadline.
	for len(snapshot.args) == 0 {
		if !probes.now().Before(deadline) {
			return false, fmt.Errorf("signalling %s with %s: live process has no readable arguments", p, signal)
		}
		pause := probes.until(deadline)
		if pause > 10*time.Millisecond {
			pause = 10 * time.Millisecond
		}
		probes.sleep(pause)
		snapshot, live, err = validateStopTarget(home, p, probes)
		if err != nil || !live {
			return false, err
		}
	}
	if (homeProcess{args: snapshot.args}).waitOnly() {
		return false, nil
	}
	if err := probes.kill(p.pid, signal); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return false, nil
		}
		return false, fmt.Errorf("signalling %s with %s: %w", p, signal, err)
	}
	return true, nil
}

func waitStopTargetGone(home string, p homeProcess, deadline time.Time, probes stopProcessProbes) (bool, error) {
	for {
		_, live, err := validateStopTarget(home, p, probes)
		if err != nil || !live {
			return !live && err == nil, err
		}
		if probes.now().After(deadline) {
			return false, nil
		}
		probes.sleep(50 * time.Millisecond)
	}
}

type exitAdoptionDisposition uint8

const (
	exitAdoptionNotApplicable exitAdoptionDisposition = iota
	exitAdoptionAdopted
	exitAdoptionGone
	exitAdoptionFailed
)

type exitAdoptionResult struct {
	disposition exitAdoptionDisposition
	observed    bool
	snapshot    stopProcessSnapshot
	err         error
}

// freshOwnedProcessAfterExitProof attempts adoption only when the retained proof is otherwise
// complete and its readable stat lacks PF_EXITING. Once that attempt begins, failures are fatal;
// they must not be replaced by a later observation through the ordinary retained-proof path.
func freshOwnedProcessAfterExitProof(home string, exiting homeProcess, listed []homeProcess, probes stopProcessProbes) exitAdoptionResult {
	notApplicable := func() exitAdoptionResult { return exitAdoptionResult{disposition: exitAdoptionNotApplicable} }
	if exiting.statErr != nil || exiting.startTime == "" || exiting.lateHomeErr != nil || probes.home == nil ||
		(!exiting.homeMatched && !errors.Is(exiting.homeErr, errHomeEnvironmentCleared)) ||
		(exiting.homeErr != nil && !errors.Is(exiting.homeErr, errHomeEnvironmentCleared)) {
		return notApplicable()
	}
	var current *homeProcess
	for i := range listed {
		if listed[i].pid != exiting.pid {
			continue
		}
		if current != nil {
			return notApplicable()
		}
		current = &listed[i]
	}
	if current == nil || current.exiting || current.statErr != nil || current.argsErr != nil ||
		current.startTime != exiting.startTime || current.homeErr != nil || current.lateHomeErr != nil ||
		!current.homeMatched || len(current.args) == 0 {
		return notApplicable()
	}

	legacy, inspectErr := probes.inspect(exiting.pid)
	if inspectErr != nil {
		return exitAdoptionResult{
			disposition: exitAdoptionFailed,
			err:         fmt.Errorf("revalidating %s before signalling: %w", exiting, inspectErr),
		}
	}
	if legacy.gone {
		return exitAdoptionResult{disposition: exitAdoptionGone}
	}
	if legacy.startTime != exiting.startTime || legacy.lateStartTimeErr != nil || !legacy.lateStartTimeFound ||
		legacy.lateStartTime != exiting.startTime || len(legacy.args) != 0 ||
		legacy.stateErr != nil || !legacy.stateFound || !validLiveLinuxProcessState(legacy.state) ||
		legacy.flagsErr != nil || !legacy.flagsFound || legacy.flags&linuxPFExiting != 0 {
		return exitAdoptionResult{disposition: exitAdoptionNotApplicable, observed: true, snapshot: legacy}
	}

	adoptionFailure := func(phase string, err error) exitAdoptionResult {
		return exitAdoptionResult{
			disposition: exitAdoptionFailed,
			err:         fmt.Errorf("revalidating exiting process identity for %s during fresh HOME adoption (%s): %w", exiting, phase, err),
		}
	}
	validateAdoptionSnapshot := func(snapshot stopProcessSnapshot) error {
		switch {
		case snapshot.startTime == "":
			return errors.New("current process identity is unavailable")
		case snapshot.startTime != exiting.startTime:
			return errors.New("pid now names a different process")
		case snapshot.lateStartTimeErr != nil || !snapshot.lateStartTimeFound:
			return errors.New("post-argv process starttime is unavailable")
		case snapshot.lateStartTime != exiting.startTime:
			return errors.New("post-argv process identity changed")
		case snapshot.stateErr != nil || !snapshot.stateFound || !validLiveLinuxProcessState(snapshot.state):
			return errors.New("current process state is not a valid live state")
		case snapshot.flagsErr != nil || !snapshot.flagsFound:
			return errors.New("current process flags are unavailable")
		case snapshot.flags&linuxPFExiting != 0:
			return errors.New("current stat still proves PF_EXITING")
		case len(snapshot.args) == 0:
			return errors.New("current process arguments are unavailable")
		case !slices.Equal(snapshot.args, current.args):
			return errors.New("current arguments differ from the fresh HOME listing")
		default:
			return nil
		}
	}

	before, err := probes.inspect(exiting.pid)
	if err != nil {
		return adoptionFailure("pre-HOME identity inspection", err)
	}
	if before.gone {
		return exitAdoptionResult{disposition: exitAdoptionGone}
	}
	if err := validateAdoptionSnapshot(before); err != nil {
		return adoptionFailure("pre-HOME identity inspection", err)
	}
	matches, err := probes.home(exiting.pid, home)
	if err != nil {
		return adoptionFailure("fresh HOME observation", err)
	}
	if !matches {
		return adoptionFailure("fresh HOME observation", fmt.Errorf("process no longer has HOME=%s", home))
	}
	after, err := probes.inspect(exiting.pid)
	if err != nil {
		return adoptionFailure("post-HOME identity inspection", err)
	}
	if after.gone {
		return exitAdoptionResult{disposition: exitAdoptionGone}
	}
	if err := validateAdoptionSnapshot(after); err != nil {
		return adoptionFailure("post-HOME identity inspection", err)
	}
	return exitAdoptionResult{disposition: exitAdoptionAdopted}
}

func stopHomeProcessesWithinWithProbes(home string, bound, grace time.Duration, probes stopProcessProbes) ([]string, error) {

	var stopped []string
	var exiting []homeProcess
	relistedPastBound := false
	deadline := probes.now().Add(bound)
	for {
		listed := probes.list(home)
		var retained []homeProcess
		heldPIDs := map[int]bool{}
		relistAfterGone := false
		for _, p := range exiting {
			adoption := freshOwnedProcessAfterExitProof(home, p, listed, probes)
			switch adoption.disposition {
			case exitAdoptionAdopted:
				continue
			case exitAdoptionGone:
				relistAfterGone = true
				heldPIDs[p.pid] = true
				continue
			case exitAdoptionFailed:
				return stopped, adoption.err
			case exitAdoptionNotApplicable:
			default:
				return stopped, fmt.Errorf("revalidating exiting process identity for %s: unknown HOME adoption result", p)
			}

			var snapshot stopProcessSnapshot
			var live bool
			var err error
			if adoption.observed {
				snapshot, live, err = validateStopTargetObservation(home, p, adoption.snapshot, nil, probes)
			} else {
				snapshot, live, err = validateStopTarget(home, p, probes)
			}
			if err != nil {
				return stopped, err
			}
			if !live {
				relistAfterGone = true
				heldPIDs[p.pid] = true
				continue
			}
			if !snapshot.exiting {
				return stopped, fmt.Errorf("revalidating exiting process identity for %s: PF_EXITING evidence was lost", p)
			}
			if snapshot.lateHomeErr != nil && p.lateHomeErr == nil {
				p.lateHomeErr = snapshot.lateHomeErr
			}
			for _, observed := range listed {
				if observed.pid != p.pid {
					continue
				}
				if observed.statErr != nil {
					return stopped, fmt.Errorf("revalidating exiting %s listed identity: %w", p, observed.statErr)
				}
				if observed.startTime != "" && observed.startTime != p.startTime {
					return stopped, fmt.Errorf("revalidating exiting %s: pid now names a different process", p)
				}
				if observed.homeErr != nil && !(errors.Is(observed.homeErr, errHomeObservationUnknown) &&
					(errors.Is(observed.homeErr, syscall.ESRCH) || errors.Is(observed.homeErr, syscall.EACCES))) {
					return stopped, fmt.Errorf("revalidating exiting %s listed HOME ownership: %w", p, observed.homeErr)
				}
			}
			retained = append(retained, p)
			heldPIDs[p.pid] = true
		}
		if len(heldPIDs) > 0 {
			current := listed[:0]
			for _, p := range listed {
				if !heldPIDs[p.pid] {
					current = append(current, p)
				}
			}
			listed = current
		}
		if len(listed) == 0 && len(retained) == 0 {
			exiting = exiting[:0]
			if relistAfterGone && !relistedPastBound {
				relistedPastBound = !probes.now().Before(deadline)
				continue
			}
			return stopped, nil
		}

		procs, needsRelist, err := refreshStopListing(home, listed, deadline, probes)
		if err != nil {
			return stopped, err
		}
		var targets []homeProcess
		exitingByPID := make(map[int]homeProcess, len(retained)+len(procs))
		for _, p := range retained {
			exitingByPID[p.pid] = p
		}
		for _, p := range procs {
			if p.exiting {
				exitingByPID[p.pid] = p
			} else {
				targets = append(targets, p)
			}
		}
		exiting = exiting[:0]
		for _, p := range exitingByPID {
			exiting = append(exiting, p)
		}
		sort.Slice(exiting, func(i, j int) bool { return exiting[i].pid < exiting[j].pid })
		procs = targets

		if len(procs) == 0 {
			if len(exiting) == 0 {
				// A process left the revalidated listing: inspect the HOME again, so another one
				// spawned before that departure is stopped or reported, including one past the bound.
				if (needsRelist || relistAfterGone) && !relistedPastBound {
					relistedPastBound = !probes.now().Before(deadline)
					continue
				}
				return stopped, nil
			}
			if !probes.now().Before(deadline) {
				boundErr := fmt.Errorf("known exiting process identity %s is still live after the stop bound %s; it was not signalled", exiting[0].exitingIdentity(), bound)
				if exiting[0].lateHomeErr != nil {
					return stopped, fmt.Errorf("%w: last HOME observation: %w", boundErr, exiting[0].lateHomeErr)
				}
				return stopped, boundErr
			}
			pause := probes.until(deadline)
			if pause > 10*time.Millisecond {
				pause = 10 * time.Millisecond
			}
			probes.sleep(pause)
			continue
		}

		if probes.now().After(deadline) {
			var left, notSignalled, failures []string
			var signalled []homeProcess
			var retainedHOMEErrors []error
			for _, p := range procs {
				sent, err := signalStopTarget(home, p, syscall.SIGKILL, probes.now(), probes)
				if err != nil {
					failures = append(failures, err.Error())
				} else if sent {
					left = append(left, p.String())
					signalled = append(signalled, p)
				} else {
					_, live, err := validateStopTarget(home, p, probes)
					if err != nil {
						failures = append(failures, err.Error())
					} else if live {
						notSignalled = append(notSignalled, p.String())
					}
				}
			}
			for _, p := range signalled {
				if _, err := waitStopTargetGone(home, p, probes.now().Add(2*time.Second), probes); err != nil {
					failures = append(failures, err.Error())
				}
			}
			for _, p := range exiting {
				failures = append(failures, fmt.Sprintf("known exiting process identity %s is still live and was not signalled", p.exitingIdentity()))
				if p.lateHomeErr != nil {
					retainedHOMEErrors = append(retainedHOMEErrors, fmt.Errorf("last HOME observation for %s: %w", p, p.lateHomeErr))
				}
			}
			if len(left) > 0 || len(notSignalled) > 0 || len(failures) > 0 {
				message := fmt.Sprintf("still running under %s %s after the stop began", home, bound)
				if len(left) > 0 {
					message += ", and killed: " + strings.Join(left, ", ")
				}
				if len(notSignalled) > 0 {
					message += "; still alive, not signalled: " + strings.Join(notSignalled, ", ")
				}
				if len(failures) > 0 {
					message += "; " + strings.Join(failures, "; ")
				}
				boundErrors := append([]error{errors.New(message)}, retainedHOMEErrors...)
				return stopped, errors.Join(boundErrors...)
			}
			return stopped, nil
		}
		targets = stopRound(procs)
		if len(targets) == 0 {
			// Only scratch removers are left: they end on their own.
			probes.sleep(50 * time.Millisecond)
			continue
		}
		var signalled []homeProcess
		for _, p := range targets {
			sent, err := signalStopTarget(home, p, syscall.SIGTERM, deadline, probes)
			if err != nil {
				return stopped, err
			}
			if sent {
				stopped = append(stopped, p.String())
				signalled = append(signalled, p)
			}
		}
		roundEnd := probes.now().Add(grace)
		for _, p := range signalled {
			if _, err := waitStopTargetGone(home, p, roundEnd, probes); err != nil {
				return stopped, err
			}
		}
		for _, p := range signalled {
			_, live, err := validateStopTarget(home, p, probes)
			if err != nil {
				return stopped, err
			}
			if live {
				if _, err := signalStopTarget(home, p, syscall.SIGKILL, deadline, probes); err != nil {
					return stopped, err
				}
				if _, err := waitStopTargetGone(home, p, probes.now().Add(2*time.Second), probes); err != nil {
					return stopped, err
				}
			}
		}
	}
}

// stopRound picks one round's targets from a listing: its roots (no parent in the listing),
// yolo's own processes first, and never a scratch remover.
func stopRound(procs []homeProcess) []homeProcess {
	in := map[int]bool{}
	for _, p := range procs {
		in[p.pid] = true
	}
	var yolo, other []homeProcess
	for _, p := range procs {
		if p.waitOnly() || in[p.ppid] {
			continue
		}
		if p.isYolo() {
			yolo = append(yolo, p)
		} else {
			other = append(other, p)
		}
	}
	if len(yolo) > 0 {
		return yolo
	}
	return other
}

// --- the tests ---

// standInScript is a stand-in's body: it sleeps until a SIGTERM, which it takes as a real
// process does, ending its own child with it before exiting.
const standInScript = `trap '[ -n "$!" ] && { kill "$!"; wait "$!"; }; exit 143' TERM; sleep 600 & wait`

// startStandIn starts `sh -c script args...` with argv[0] argv0 and HOME=home (plus env),
// DETACHED — the shell that starts it exits at once, so it is no child of this test binary, as a
// real worker is not once the launch that spawned it has returned — and returns its pid once
// its environment shows that HOME. The test's end stops it if the code under test did not.
// Every `sh` it and its script start is envVisibleShellDir's, and every `sleep` is this test
// binary (standInPath): macOS 26 hides a platform binary's environment, so a `/bin/sh` or
// `/bin/sleep` stand-in never shows its HOME there.
func startStandIn(t *testing.T, home string, env []string, argv0, script string, args ...string) int {
	t.Helper()
	// set -m starts the stand-in as the leader of a process group of its own, so stopStandIn can
	// end its sleep too even when the code under test SIGKILLed the shell, which a TERM trap
	// cannot answer (a leaked `sleep 600` failed the TMPDIR leak gate, 2026-11-24).
	outer := `set -m; a0=$1; s=$2; shift 2; (exec -a "$a0" sh -c "$s" "$@" </dev/null >/dev/null 2>&1) & echo $!`
	base := []string{"HOME=" + home, "PATH=" + standInPath(t)}
	out, err := runEnvCommand(append(base, env...),
		append([]string{"bash", "-c", outer, "_", argv0, script}, args...)...)
	if err != nil {
		t.Fatalf("starting the stand-in %s %v: %v", argv0, args, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		t.Fatalf("the stand-in %s %v printed no pid: %q", argv0, args, out)
	}
	t.Cleanup(func() { stopStandIn(pid) })
	for deadline := time.Now().Add(10 * time.Second); !processRunsWithHome(pid, home) || !standInShows(pid, argv0); {
		if time.Now().After(deadline) {
			t.Fatalf("the stand-in %s %v (pid %d) never showed HOME=%s", argv0, args, pid, home)
		}
		time.Sleep(time.Millisecond)
	}
	return pid
}

// standInShows reports that pid's argv[0] is argv0 yet, so the exec has landed.
func standInShows(pid int, argv0 string) bool {
	args, err := processArgs(pid)
	return err == nil && len(args) > 0 && args[0] == argv0
}

// stopStandIn ends a stand-in the code under test left alive: SIGTERM, so it takes its sleep
// with it, then SIGKILL. Last, whether or not the shell was still alive, it kills the stand-in's
// process group (startStandIn's set -m), so a sleep whose shell died without its trap goes too.
func stopStandIn(pid int) {
	if pid <= 0 {
		return
	}
	defer func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }()
	if processGone(pid) {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if !awaitProcessGone(pid, 5*time.Second) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		awaitProcessGone(pid, 5*time.Second)
	}
}

// runEnvCommand runs argv with env added to this process's environment and returns its stdout.
func runEnvCommand(env []string, argv ...string) (string, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), fmt.Errorf("%v: %s", err, exit.Stderr)
	}
	return string(out), err
}

func TestHomeProcessesMarksInitialHOMEObservation(t *testing.T) {
	home := t.TempDir()
	pid := startStandIn(t, home, nil, "sh", standInScript, "internal", "preparation-scheduler")

	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		for _, p := range homeProcesses(home) {
			if p.pid == pid {
				if !p.initialHomeMatched {
					t.Fatalf("live census candidate %s did not preserve its initial HOME match", p)
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("live census did not list stand-in process %d under HOME=%s", pid, home)
}

// Every process under this home is stopped, holding a lock or not, yolo's own first; one under
// another home, and this test binary's own child under this home, are left alone.
func TestStopHomeProcessesStopsEveryoneUnderTheHome(t *testing.T) {
	mine, theirs := t.TempDir(), t.TempDir()
	scheduler := startStandIn(t, mine, nil, "sh", standInScript, "internal", "preparation-scheduler")
	worker := startStandIn(t, mine, nil, "sh", standInScript, "internal", "background-advance", "--shared-demand")
	conmon := startStandIn(t, mine, nil, "conmon", standInScript)
	other := startStandIn(t, theirs, nil, "sh", standInScript, "internal", "preparation-scheduler")
	child := fakeHostDaemonProcess(t, "the test's own child", mine).Process.Pid

	stopped, err := stopHomeProcessesWithin(mine, 30*time.Second, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		fmt.Sprintf("pid %d (internal preparation-scheduler)", scheduler),
		fmt.Sprintf("pid %d (internal background-advance)", worker),
	}
	if worker < scheduler {
		want[0], want[1] = want[1], want[0]
	}
	want = append(want, fmt.Sprintf("pid %d (conmon)", conmon))
	if fmt.Sprint(stopped) != fmt.Sprint(want) {
		t.Errorf("stopped = %v, want %v: yolo's own processes, then conmon once they were gone", stopped, want)
	}
	for _, pid := range []int{scheduler, worker, conmon} {
		if !processGone(pid) {
			t.Errorf("process %d running under %s is still alive", pid, mine)
		}
	}
	if left := homeProcesses(mine); len(left) > 0 {
		t.Errorf("the stop returned with processes still under the home: %v", left)
	}
	if processGone(other) {
		t.Errorf("a process running under ANOTHER home (%s) was stopped", theirs)
	}
	if processGone(child) {
		t.Error("this test binary's own child, which its own cleanup owns, was stopped")
	}
	if stopped, err := stopHomeProcesses(filepath.Join(mine, "absent")); err != nil || len(stopped) != 0 {
		t.Errorf("a home nothing runs under: stopped %v (%v), want nothing", stopped, err)
	}
}

// A scratch remover is waited for and never signalled: stopping it would leak the volumes it is
// removing. This one ignores SIGTERM, so a signal would show as a stop that took its grace.
func TestStopHomeProcessesWaitsForAScratchRemover(t *testing.T) {
	home := t.TempDir()
	syncDir := t.TempDir()
	readyFIFO := filepath.Join(syncDir, "ready.fifo")
	releaseFIFO := filepath.Join(syncDir, "release.fifo")
	if err := syscall.Mkfifo(readyFIFO, 0o600); err != nil {
		t.Fatalf("mkfifo ready: %v", err)
	}
	if err := syscall.Mkfifo(releaseFIFO, 0o600); err != nil {
		t.Fatalf("mkfifo release: %v", err)
	}

	remover := startStandIn(t, home,
		[]string{"READY_FIFO=" + readyFIFO, "RELEASE_FIFO=" + releaseFIFO},
		"sh", `trap '' TERM; : > "$READY_FIFO"; : < "$RELEASE_FIFO"`, "internal", "scratch-rm")

	readyRead, err := os.Open(readyFIFO)
	if err != nil {
		t.Fatalf("open ready fifo: %v", err)
	}
	_ = readyRead.Close()

	observedRounds := 0
	waited := make(chan struct{})
	stopDone := make(chan struct{})
	var once sync.Once
	go func() {
		select {
		case <-waited:
			if f, err := os.OpenFile(releaseFIFO, os.O_WRONLY, 0); err == nil {
				_ = f.Close()
			}
		case <-stopDone:
		}
	}()

	probes := stopProcessProbes{
		list: func(h string) []homeProcess {
			listed := homeProcesses(h)
			for _, p := range listed {
				if p.pid == remover {
					observedRounds++
					if observedRounds >= 2 {
						once.Do(func() { close(waited) })
					}
					break
				}
			}
			return listed
		},
		inspect: inspectStopProcess,
		home:    processHomeObservation,
		kill:    syscall.Kill,
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, 30*time.Second, 5*time.Second, probes)
	close(stopDone)
	select {
	case <-waited:
	default:
		t.Fatalf("stop returned before observing the live scratch remover across a wait round (observedRounds=%d, stopped=%v, err=%v)", observedRounds, stopped, err)
	}
	if err != nil || len(stopped) != 0 {
		t.Errorf("stopped %v (%v), want the remover waited for and nothing signalled", stopped, err)
	}
	if !awaitProcessGone(remover, 5*time.Second) {
		t.Error("the stop returned while the scratch remover was still running")
	}
}

func TestStopHomeProcessesRetriesOnlyUncertainHomeObservation(t *testing.T) {
	const home = "/test/home"
	base := homeProcess{pid: 27182, ppid: 1, args: []string{"/bin/worker"}, startTime: "417"}
	unknown := base
	// This is the lister state after its first HOME read matched and its second read was
	// unreadable; homeProcesses keeps that PID and its start identity for stop-time reobservation.
	unknown.homeErr = fmt.Errorf("could not reverify HOME=%s: %w", home, errHomeObservationUnknown)

	t.Run("coherent current listing resumes worker stop", func(t *testing.T) {
		listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{unknown}
				}
				if listCalls == 2 {
					return []homeProcess{base}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				if killCalls > 0 {
					return stopProcessSnapshot{gone: true}, nil
				}
				return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
			},
			home: func(int, string) (bool, error) { homeCalls++; return true, nil },
			kill: func(int, syscall.Signal) error {
				if homeCalls == 0 {
					t.Error("worker was signalled before a coherent HOME observation")
				}
				killCalls++
				return nil
			},
		}
		stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
		if err != nil || len(stopped) != 1 || killCalls != 1 || inspectCalls < 3 || homeCalls != 1 {
			t.Fatalf("stop = %v, %v (lists %d, inspections %d, HOME observations %d, signals %d); want resumed worker stopped after coherent re-observation", stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
		}
	})

	t.Run("coherent current snapshot resumes remover wait", func(t *testing.T) {
		remover := homeProcess{pid: base.pid, ppid: base.ppid, args: []string{"yolo", "internal", "scratch-rm"}, startTime: base.startTime}
		removerUnknown := remover
		removerUnknown.homeErr = fmt.Errorf("could not reverify HOME=%s: %w", home, errHomeObservationUnknown)
		listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{removerUnknown}
				}
				if listCalls == 2 || listCalls == 3 {
					return []homeProcess{remover}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				return stopProcessSnapshot{args: remover.args, startTime: remover.startTime}, nil
			},
			home: func(int, string) (bool, error) { homeCalls++; return true, nil },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		fake := newFakeStopClock()
		stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, fake.on(probes))
		if err != nil || len(stopped) != 0 || killCalls != 0 || homeCalls != 1 || inspectCalls < 3 || fake.elapsed() < 40*time.Millisecond {
			t.Fatalf("stop = %v, %v (lists %d, inspections %d, HOME observations %d, signals %d); want remover waited without signal after coherent re-observation", stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
		}
	})

	t.Run("empty census does not prove uncertain pid gone", func(t *testing.T) {
		listCalls, inspectCalls, killCalls := 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{unknown}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
			},
			home: func(int, string) (bool, error) { return false, errHomeObservationUnknown },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		fake := newFakeStopClock()
		stopped, err := stopHomeProcessesWithinWithProbes(home, 30*time.Millisecond, 0, fake.on(probes))
		if err == nil || !strings.Contains(err.Error(), "HOME") || len(stopped) != 0 || killCalls != 0 {
			t.Fatalf("stop = %v, %v; want bounded HOME-classification error and no signal", stopped, err)
		}
		if elapsed := fake.elapsed(); elapsed < 20*time.Millisecond || inspectCalls < 2 || listCalls < 2 {
			t.Fatalf("uncertain pid was not explicitly re-observed through the bound (elapsed %s, lists %d, inspections %d)", elapsed, listCalls, inspectCalls)
		}
	})

	t.Run("explicitly gone uncertain pid succeeds", func(t *testing.T) {
		listCalls, inspectCalls, killCalls := 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{unknown}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				if inspectCalls == 1 {
					return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
				}
				return stopProcessSnapshot{gone: true}, nil
			},
			home: func(int, string) (bool, error) { return false, errHomeObservationUnknown },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
		if err != nil || len(stopped) != 0 || killCalls != 0 || inspectCalls != 2 || listCalls < 2 {
			t.Fatalf("stop = %v, %v (lists %d, inspections %d); want success only after explicit re-observation confirms gone", stopped, err, listCalls, inspectCalls)
		}
	})

	t.Run("pid reuse during HOME retry remains an error", func(t *testing.T) {
		listCalls, killCalls, homeCalls := 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{unknown}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: base.args, startTime: "418"}, nil
			},
			home: func(int, string) (bool, error) { homeCalls++; return true, nil },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		_, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
		if err == nil || listCalls < 2 || homeCalls != 0 || killCalls != 0 {
			t.Fatalf("stop error %v, lists %d, HOME observations %d, signals %d; want PID-reuse error before HOME retry or signal", err, listCalls, homeCalls, killCalls)
		}
	})

	t.Run("HOME departing during the retry is never signalled", func(t *testing.T) {
		departure := fmt.Errorf("%w: pid %d no longer has HOME", errHomeOwnershipChanged, base.pid)
		listCalls, killCalls := 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{unknown}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
			},
			home: func(int, string) (bool, error) { return false, departure },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		_, err := stopHomeProcessesWithinWithProbes(home, 100*time.Millisecond, 0, newFakeStopClock().on(probes))
		if err != nil || listCalls < 3 || killCalls != 0 {
			t.Fatalf("stop error %v, lists %d, signals %d; want it let go unsignalled and the home re-listed", err, listCalls, killCalls)
		}
	})

	t.Run("confirmed ownership change is never signalled", func(t *testing.T) {
		changed := base
		changed.homeErr = errHomeOwnershipChanged
		listCalls, killCalls := 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{changed}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
			},
			home: func(int, string) (bool, error) { return false, errHomeOwnershipChanged },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		_, err := stopHomeProcessesWithinWithProbes(home, 100*time.Millisecond, 0, newFakeStopClock().on(probes))
		if err != nil || listCalls != 2 || killCalls != 0 {
			t.Fatalf("stop error %v, lists %d, signals %d; want it let go unsignalled and the home re-listed", err, listCalls, killCalls)
		}
	})
}

// A process whose environment lost this HOME between the census's two reads is no longer this
// test's by the stop's own criterion, so it is never signalled, and it fails the stop only if a
// later listing finds it under the HOME again and it survives. CI run 40012293896 failed
// TestPackTreeProgramBuildFailureRefusesOnlyIt's cleanup with exactly this listing: pid 85307
// "(podman)", whose second HOME read found an environment without HOME (homeDeparted).
func TestStopHomeProcessesLetsAProcessWhoseHOMELeftGoUnsignalled(t *testing.T) {
	const home = "/test/home"
	const pid = 85307
	const startTime = "3141592"
	for _, departure := range []error{
		fmt.Errorf("%w: pid %d no longer has HOME", errHomeOwnershipChanged, pid),
		fmt.Errorf("%w: pid %d now has a different HOME", errHomeOwnershipChanged, pid),
	} {
		listed := homeProcess{pid: pid, ppid: 4000, args: []string{"podman"}, startTime: startTime, homeErr: departure}
		runtime := stopProcessSnapshot{args: []string{"crun", "state", "abc"}, startTime: startTime}

		t.Run(departure.Error()+"/gone after its exec", func(t *testing.T) {
			listCalls, inspectCalls, killCalls := 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					if inspectCalls == 1 {
						return runtime, nil
					}
					return stopProcessSnapshot{gone: true}, nil
				},
				home: func(int, string) (bool, error) { return false, departure },
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if err != nil || len(stopped) != 0 || killCalls != 0 || inspectCalls != 2 || listCalls != 2 {
				t.Fatalf("stop=%v, %v (lists=%d inspections=%d signals=%d); want it waited for until gone, never signalled, and the home re-listed",
					stopped, err, listCalls, inspectCalls, killCalls)
			}
		})

		t.Run(departure.Error()+"/still live without the HOME", func(t *testing.T) {
			listCalls, killCalls := 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) { return runtime, nil },
				home:    func(int, string) (bool, error) { return false, departure },
				kill:    func(int, syscall.Signal) error { killCalls++; return nil },
			}
			fake := newFakeStopClock()
			stopped, err := stopHomeProcessesWithinWithProbes(home, 200*time.Millisecond, 0, fake.on(probes))
			if err != nil || len(stopped) != 0 || killCalls != 0 || listCalls != 2 {
				t.Fatalf("stop=%v, %v (lists=%d signals=%d); want it let go unsignalled once no listing names it", stopped, err, listCalls, killCalls)
			}
			if elapsed := fake.elapsed(); elapsed < 150*time.Millisecond || elapsed > 2*time.Second {
				t.Fatalf("the stop returned after %s; want it to wait for the departed process up to the stop bound, and no longer", elapsed)
			}
		})

		t.Run(departure.Error()+"/back under the HOME is an ordinary target", func(t *testing.T) {
			back := listed
			back.homeErr, back.homeMatched = nil, true
			listCalls, homeCalls, killCalls := 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					switch listCalls {
					case 1:
						return []homeProcess{listed}
					case 2:
						return []homeProcess{back}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					if killCalls > 0 {
						return stopProcessSnapshot{gone: true}, nil
					}
					return stopProcessSnapshot{args: listed.args, startTime: startTime}, nil
				},
				home: func(int, string) (bool, error) {
					homeCalls++
					if homeCalls == 1 {
						return false, departure
					}
					return true, nil
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if err != nil || len(stopped) != 1 || killCalls != 1 {
				t.Fatalf("stop=%v, %v (lists=%d signals=%d); want it stopped once a listing confirms it under the HOME again", stopped, err, listCalls, killCalls)
			}
		})
	}
}

func TestInspectStopProcessRecordsReadOrderForLiveProcess(t *testing.T) {
	cmd := exec.Command("sleep", "4987")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start live probe process: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	// Start can return before the kernel has published the new command line. Wait only for this
	// owned fixture to be ready; the cleanup inspector itself remains a single immediate read.
	const fixtureReadyBound = 5 * time.Second
	deadline := time.Now().Add(fixtureReadyBound)
	for !processHasArgs(cmd.Process.Pid, "sleep", "4987") {
		if time.Now().After(deadline) {
			t.Fatalf("sleep fixture did not publish its command line within %s", fixtureReadyBound)
		}
		time.Sleep(10 * time.Millisecond)
	}

	snapshot, err := inspectStopProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("inspect live process: %v", err)
	}
	if snapshot.gone || snapshot.startTime == "" || len(snapshot.args) == 0 || !snapshot.stateFound {
		t.Fatalf("live-process snapshot = %+v, want identity, arguments, and state", snapshot)
	}
	if goruntime.GOOS == "linux" && (!snapshot.flagsFound || snapshot.flagsErr != nil) {
		t.Fatalf("live-process snapshot flags = %d, found %v, err %v; want numeric stat field 9 from the post-argv observation",
			snapshot.flags, snapshot.flagsFound, snapshot.flagsErr)
	}
	if goruntime.GOOS == "linux" && (!snapshot.lateStartTimeFound || snapshot.lateStartTimeErr != nil || snapshot.lateStartTime != snapshot.startTime) {
		t.Fatalf("live-process late starttime = %q, found %v, err %v; want the same identity from the post-argv stat", snapshot.lateStartTime, snapshot.lateStartTimeFound, snapshot.lateStartTimeErr)
	}
	if got, want := strings.Join(snapshot.reads, ","), "gone-before,start-time,cmdline,gone-after"; got != want {
		t.Errorf("probe read order = %q, want %q", got, want)
	}
	if snapshot.observedAt.IsZero() {
		t.Error("live-process snapshot has no observation time")
	}
}

func exitingStopSnapshot(startTime string) stopProcessSnapshot {
	return stopProcessSnapshot{
		startTime: startTime, state: "R", stateFound: true,
		flags: linuxPFExiting, flagsFound: true,
		lateStartTime: startTime, lateStartTimeFound: true,
	}
}

// The first HOME read only finds candidates; ownership requires the bracketed read to match
// between equal starttimes, so a PID reuse cannot inherit the earlier process's HOME.
func bracketedHomeMatch(initialMatch, bracketedMatch bool, homeErr, statErr error) bool {
	return initialMatch && bracketedMatch && homeErr == nil && statErr == nil
}

func TestBracketedHomeMatchRequiresTheIdentityBracket(t *testing.T) {
	cleared := fmt.Errorf("%w: environment was cleared", errHomeEnvironmentCleared)
	cases := []struct {
		name           string
		initialMatch   bool
		bracketedMatch bool
		homeErr        error
		statErr        error
		want           bool
	}{
		{name: "coherent match", initialMatch: true, bracketedMatch: true, want: true},
		{name: "initial match then cleared bracket", initialMatch: true, homeErr: cleared},
		{name: "initial match then mismatched bracket", initialMatch: true, statErr: errors.New("starttime changed")},
		{name: "initial match then unreadable bracket", initialMatch: true, homeErr: errHomeObservationUnknown},
		{name: "no initial match", bracketedMatch: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := bracketedHomeMatch(tc.initialMatch, tc.bracketedMatch, tc.homeErr, tc.statErr); got != tc.want {
				t.Fatalf("bracketedHomeMatch() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidLiveLinuxProcessStateExcludesDeadStates(t *testing.T) {
	for _, tc := range []struct {
		state string
		want  bool
	}{
		{state: "R", want: true},
		{state: "S", want: true},
		{state: "D", want: true},
		{state: "T", want: true},
		{state: "t", want: true},
		{state: "Z", want: false},
		{state: "X", want: false},
		{state: "x", want: false},
		{state: "?", want: false},
		{state: "", want: false},
		{state: "RR", want: false},
	} {
		t.Run(tc.state, func(t *testing.T) {
			if got := validLiveLinuxProcessState(tc.state); got != tc.want {
				t.Fatalf("validLiveLinuxProcessState(%q) = %v, want %v", tc.state, got, tc.want)
			}
		})
	}
}

// CI run 39886931703: a podman spawned late in the stop was listed by its first HOME read, then
// released its memory before the bracketed read, which found an empty environment. It was still
// exiting, not yet a zombie, and the stop refused it as unconfirmed. Kernel-proven exiting, it is
// waited for until gone and never signalled.
func TestStopHomeProcessesWaitsForAnUnconfirmedHomeFirstSeenExiting(t *testing.T) {
	const home = "/test/home"
	const startTime = "876542"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	listed := homeProcess{
		pid: 5150, ppid: 1, args: []string{"/bin/podman"}, startTime: startTime,
		homeErr:     cleared,
		homeMatched: bracketedHomeMatch(true, false, cleared, nil),
	}
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{listed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			if inspectCalls == 3 {
				return stopProcessSnapshot{gone: true}, nil
			}
			return exitingStopSnapshot(startTime), nil
		},
		home: func(int, string) (bool, error) { homeCalls++; return false, cleared },
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}
	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	// The retained PID's gone observation needs one fresh census after the previous list,
	// so a child that appeared in between cannot be missed.
	if err != nil || len(stopped) != 0 || killCalls != 0 || listCalls != 4 || inspectCalls != 3 || homeCalls != 2 {
		t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want the exiting process waited for until gone, then a fresh census, without signal",
			stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
	}
}

func TestStopHomeProcessesFindsChildAfterUnconfirmedExitingIdentityGone(t *testing.T) {
	const home = "/test/home"
	const parentPID = 5150
	const childPID = 5162
	const parentStart = "876542"
	const childStart = "876555"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{pid: parentPID, ppid: 1, args: []string{"/bin/podman"}, startTime: parentStart, homeErr: cleared}
	child := homeProcess{pid: childPID, ppid: parentPID, args: []string{"/bin/late-child"}, startTime: childStart, homeMatched: true}
	listCalls, parentInspections, childInspections, homeCalls := 0, 0, 0, 0
	var signals []syscall.Signal
	var signalledPIDs []int
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			switch listCalls {
			case 1:
				return []homeProcess{unconfirmed}
			case 4:
				return []homeProcess{child}
			default:
				return nil
			}
		},
		inspect: func(pid int) (stopProcessSnapshot, error) {
			switch pid {
			case parentPID:
				parentInspections++
				if parentInspections < 3 {
					return exitingStopSnapshot(parentStart), nil
				}
				return stopProcessSnapshot{gone: true}, nil
			case childPID:
				childInspections++
				if childInspections < 3 {
					return stopProcessSnapshot{
						args: slices.Clone(child.args), startTime: childStart,
						state: "S", stateFound: true, flagsFound: true,
						lateStartTime: childStart, lateStartTimeFound: true,
					}, nil
				}
				return stopProcessSnapshot{gone: true}, nil
			default:
				return stopProcessSnapshot{}, fmt.Errorf("unexpected pid inspection %d", pid)
			}
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			return false, cleared
		},
		kill: func(pid int, signal syscall.Signal) error {
			signalledPIDs = append(signalledPIDs, pid)
			signals = append(signals, signal)
			return nil
		},
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	wantStopped := []string{fmt.Sprintf("pid %d (late-child)", childPID)}
	if err != nil || fmt.Sprint(stopped) != fmt.Sprint(wantStopped) ||
		listCalls != 5 || parentInspections != 3 || childInspections != 4 || homeCalls != 2 {
		t.Fatalf("stop=%v, %v (lists=%d parent inspections=%d child inspections=%d HOME=%d signals=%v); want the fourth census child stopped and final empty census",
			stopped, err, listCalls, parentInspections, childInspections, homeCalls, signalledPIDs)
	}
	if !slices.Equal(signalledPIDs, []int{childPID}) || !slices.Equal(signals, []syscall.Signal{syscall.SIGTERM}) {
		t.Fatalf("signalled pids=%v signals=%v; want only the fresh child with SIGTERM, never the unconfirmed parent", signalledPIDs, signals)
	}
}

// Waiting for an unconfirmed exiting process stays bounded, and the bound report says its HOME
// was never confirmed rather than claiming it as this test's.
func TestStopHomeProcessesReportsUnconfirmedExitingHomeAtBound(t *testing.T) {
	const home = "/test/home"
	const startTime = "876540"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	listed := homeProcess{
		pid: 5149, ppid: 1, args: []string{"/bin/podman"}, startTime: startTime,
		homeErr: cleared, homeMatched: bracketedHomeMatch(true, false, cleared, nil),
	}
	listCalls, killCalls := 0, 0
	probes := stopProcessProbes{
		// An emptied environment fails the census's first HOME read, so the process is listed once.
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{listed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) { return exitingStopSnapshot(startTime), nil },
		home:    func(int, string) (bool, error) { return false, cleared },
		kill:    func(int, syscall.Signal) error { killCalls++; return nil },
	}
	stopped, err := stopHomeProcessesWithinWithProbes(home, 30*time.Millisecond, 0, newFakeStopClock().on(probes))
	if err == nil || !strings.Contains(err.Error(), "still live") || !strings.Contains(err.Error(), "HOME ownership unconfirmed") ||
		len(stopped) != 0 || killCalls != 0 {
		t.Fatalf("stop=%v, %v, signals=%d; want a bounded failure naming the unconfirmed HOME, without signal", stopped, err, killCalls)
	}
}

// The production stop (stopHomeProcessesWithin) builds its probes without a clock, so it reads the
// real one; only a test supplies a fake.
func TestStopProcessProbesWithoutAClockReadTheRealOne(t *testing.T) {
	probes := stopProcessProbes{}
	before := time.Now()
	got := probes.now()
	if got.Before(before) || got.Sub(before) > time.Hour {
		t.Fatalf("now() = %s, want the wall clock near %s", got, before)
	}
	if d := probes.until(before.Add(time.Hour)); d < 59*time.Minute || d > time.Hour {
		t.Fatalf("until(+1h) = %s, want about an hour on the real clock", d)
	}
}

// A process first matched this HOME, then its bracketed HOME read cleared while argv was empty.
// That transient is not exit proof: keep the original PID/starttime, and signal only after argv
// and HOME are coherently re-observed and the same proof is repeated immediately before SIGTERM.
func TestStopHomeProcessesReobservesClearedHOMEAcrossExecTransition(t *testing.T) {
	const home = "/test/home"
	const pid = 5148
	const startTime = "171147003"
	cleared := fmt.Errorf("%w: environment was cleared", errHomeEnvironmentCleared)
	listed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/podman"}, startTime: startTime,
		homeErr: cleared, homeMatched: false, initialHomeMatched: true,
	}
	args := []string{"/bin/podman", "info", "--format", "json"}
	live := func(argv []string) stopProcessSnapshot {
		return stopProcessSnapshot{
			args: argv, startTime: startTime, state: "R", stateFound: true,
			flagsFound: true, lateStartTime: startTime, lateStartTimeFound: true,
		}
	}
	var events []string
	var signals []syscall.Signal
	inspections := []stopProcessSnapshot{
		live(nil), live(nil), // two live, empty-argv, non-PF_EXITING observations
		live(args), live(args), // fresh HOME bracket: before and after
		live(args), live(args), // final pre-signal HOME/identity bracket
		{gone: true}, // post-signal wait
	}
	inspectCalls, homeCalls, listCalls := 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				events = append(events, "initial-HOME-match", "bracket-HOME-cleared", "initial-list")
				return []homeProcess{listed}
			}
			return nil // Empty subsequent HOME censuses are not disappearance proof.
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			if len(signals) > 0 {
				events = append(events, "inspect-gone-after-signal")
				return stopProcessSnapshot{gone: true}, nil
			}
			if inspectCalls >= len(inspections) {
				return stopProcessSnapshot{}, fmt.Errorf("unexpected inspection %d", inspectCalls+1)
			}
			snapshot := inspections[inspectCalls]
			inspectCalls++
			if len(snapshot.args) == 0 && !snapshot.gone {
				events = append(events, "inspect-empty-non-exiting")
			} else if !snapshot.gone {
				events = append(events, "inspect-podman-argv")
			}
			return snapshot, nil
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			events = append(events, fmt.Sprintf("home-match-%d", homeCalls))
			return true, nil
		},
		kill: func(_ int, signal syscall.Signal) error {
			if signal != syscall.SIGTERM {
				return fmt.Errorf("unexpected signal %s", signal)
			}
			events = append(events, "SIGTERM")
			signals = append(signals, signal)
			return nil
		},
	}
	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if err != nil || fmt.Sprint(stopped) != fmt.Sprint([]string{"pid 5148 (podman)"}) || !slices.Equal(signals, []syscall.Signal{syscall.SIGTERM}) {
		t.Fatalf("stop=%v, err=%v, signals=%v, events=%v; want one SIGTERM only after renewed HOME proof", stopped, err, signals, events)
	}
	if inspectCalls != 6 || homeCalls != 2 || listCalls < 3 {
		t.Fatalf("inspections=%d HOME observations=%d events=%v; want empty-argv retries, two HOME brackets and post-signal wait", inspectCalls, homeCalls, events)
	}
	if got, want := strings.Join(events, ","), "initial-HOME-match,bracket-HOME-cleared,initial-list,inspect-empty-non-exiting,inspect-empty-non-exiting,inspect-podman-argv,home-match-1,inspect-podman-argv,inspect-podman-argv,home-match-2,inspect-podman-argv,SIGTERM,inspect-gone-after-signal,inspect-gone-after-signal"; got != want {
		t.Fatalf("probe order=%q, want %q", got, want)
	}
}

func TestStopHomeProcessesClearedHOMEOutcomesRemainFailClosed(t *testing.T) {
	const home = "/test/home"
	const pid = 5151
	const startTime = "876543"
	cleared := fmt.Errorf("%w: environment was cleared", errHomeEnvironmentCleared)
	listed := homeProcess{pid: pid, ppid: 1, args: []string{"/bin/podman"}, startTime: startTime, homeErr: cleared, initialHomeMatched: true}
	liveEmpty := stopProcessSnapshot{
		startTime: startTime, state: "R", stateFound: true, flagsFound: true,
		lateStartTime: startTime, lateStartTimeFound: true,
	}

	for _, tc := range []struct {
		name      string
		snapshot  stopProcessSnapshot
		wantErr   string
		wantLists int
	}{
		{name: "independently gone triggers fresh census", snapshot: stopProcessSnapshot{gone: true}, wantLists: 3},
		{name: "zombie triggers fresh census", snapshot: stopProcessSnapshot{startTime: startTime, state: "Z", stateFound: true}, wantLists: 3},
		{name: "changed starttime is never adopted", snapshot: stopProcessSnapshot{startTime: "999999", state: "R", stateFound: true}, wantErr: "different process", wantLists: 2},
		{name: "same starttime PF_EXITING remains wait only", snapshot: exitingStopSnapshot(startTime), wantErr: "PF_EXITING process remains live"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, killCalls := 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) { return tc.snapshot, nil },
				home:    func(int, string) (bool, error) { return false, cleared },
				kill:    func(int, syscall.Signal) error { killCalls++; return nil },
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, 25*time.Millisecond, 0, newFakeStopClock().on(probes))
			if len(stopped) != 0 || killCalls != 0 {
				t.Fatalf("stop=%v err=%v signals=%d; cleared candidate must never be signalled", stopped, err, killCalls)
			}
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("stop=%v err=%v; want error containing %q", stopped, err, tc.wantErr)
			}
			if tc.wantLists > 0 && listCalls != tc.wantLists {
				t.Fatalf("censuses=%d; want %d", listCalls, tc.wantLists)
			}
		})
	}

	t.Run("populated foreign HOME from relisted census waits through original bound", func(t *testing.T) {
		foreign := listed
		foreign.homeErr = fmt.Errorf("%w: now has another HOME", errHomeOwnershipChanged)
		listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{listed}
				}
				if listCalls == 2 {
					return []homeProcess{foreign}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) { inspectCalls++; return liveEmpty, nil },
			home: func(int, string) (bool, error) {
				homeCalls++
				return false, foreign.homeErr
			},
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		fake := newFakeStopClock()
		stopped, err := stopHomeProcessesWithinWithProbes(home, 40*time.Millisecond, 0, fake.on(probes))
		elapsed := fake.elapsed()
		if err != nil || len(stopped) != 0 || killCalls != 0 || listCalls < 3 {
			t.Fatalf("stop=%v err=%v censuses=%d signals=%d; populated foreign HOME must depart without adoption", stopped, err, listCalls, killCalls)
		}
		if elapsed < 30*time.Millisecond || elapsed > 500*time.Millisecond || inspectCalls < 2 || homeCalls < 2 {
			t.Fatalf("elapsed=%s inspections=%d HOME=%d; held-live foreign process must wait only through the original stop deadline", elapsed, inspectCalls, homeCalls)
		}
	})

	t.Run("populated foreign HOME from fresh observation waits through original bound", func(t *testing.T) {
		foreignErr := fmt.Errorf("%w: now has another HOME", errHomeOwnershipChanged)
		valid := stopProcessSnapshot{
			args: []string{"/bin/podman", "info"}, startTime: startTime, state: "R", stateFound: true,
			lateStartTime: startTime, lateStartTimeFound: true,
		}
		listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{listed}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) { inspectCalls++; return valid, nil },
			home: func(int, string) (bool, error) {
				homeCalls++
				return false, foreignErr
			},
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		fake := newFakeStopClock()
		stopped, err := stopHomeProcessesWithinWithProbes(home, 40*time.Millisecond, 0, fake.on(probes))
		elapsed := fake.elapsed()
		if err != nil || len(stopped) != 0 || killCalls != 0 || listCalls < 3 {
			t.Fatalf("stop=%v err=%v censuses=%d signals=%d; populated foreign HOME must depart without adoption", stopped, err, listCalls, killCalls)
		}
		if elapsed < 30*time.Millisecond || elapsed > 500*time.Millisecond || inspectCalls < 3 || homeCalls < 2 {
			t.Fatalf("elapsed=%s inspections=%d HOME=%d; held-live foreign process must wait only through the original stop deadline", elapsed, inspectCalls, homeCalls)
		}
	})

	for _, tc := range []struct {
		name     string
		snapshot stopProcessSnapshot
		homeErr  error
		want     string
	}{
		{name: "persistent unknown HOME", snapshot: stopProcessSnapshot{args: []string{"/bin/podman"}, startTime: startTime, state: "R", stateFound: true, lateStartTime: startTime, lateStartTimeFound: true}, homeErr: fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EACCES), want: "HOME classification remained unconfirmed through the stop bound"},
		{name: "unclassifiable live process", snapshot: stopProcessSnapshot{args: []string{"/bin/podman"}, startTime: startTime}, homeErr: nil, want: "HOME classification remained unconfirmed through the stop bound"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) { inspectCalls++; return tc.snapshot, nil },
				home:    func(int, string) (bool, error) { homeCalls++; return false, tc.homeErr },
				kill:    func(int, syscall.Signal) error { killCalls++; return nil },
			}
			fake := newFakeStopClock()
			stopped, err := stopHomeProcessesWithinWithProbes(home, 25*time.Millisecond, 0, fake.on(probes))
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(stopped) != 0 || killCalls != 0 || fake.elapsed() < 20*time.Millisecond {
				t.Fatalf("stop=%v err=%v elapsed=%s inspections=%d HOME=%d signals=%d; want bounded fail-closed refusal", stopped, err, fake.elapsed(), inspectCalls, homeCalls, killCalls)
			}
			if inspectCalls < 2 || listCalls < 2 || tc.homeErr != nil && homeCalls < 1 {
				t.Fatalf("inspections=%d censuses=%d HOME=%d; want repeated same-identity re-observation", inspectCalls, listCalls, homeCalls)
			}
		})
	}
}

func TestStopHomeProcessesDoesNotSignalWhenFinalClearedHOMEProofChanges(t *testing.T) {
	const home = "/test/home"
	const pid = 5152
	const startTime = "876544"
	cleared := fmt.Errorf("%w: environment was cleared", errHomeEnvironmentCleared)
	listed := homeProcess{pid: pid, ppid: 1, args: []string{"/bin/podman"}, startTime: startTime, homeErr: cleared, initialHomeMatched: true}
	args := []string{"/bin/podman", "info"}
	snapshot := func(start string, argv ...string) stopProcessSnapshot {
		return stopProcessSnapshot{args: argv, startTime: start, state: "R", stateFound: true, flagsFound: true, lateStartTime: start, lateStartTimeFound: true}
	}
	for _, tc := range []struct {
		name         string
		finalBefore  stopProcessSnapshot
		finalAfter   stopProcessSnapshot
		finalHomeErr error
		wantErr      string
	}{
		{name: "final HOME became foreign", finalBefore: snapshot(startTime, args...), finalAfter: snapshot(startTime, args...), finalHomeErr: fmt.Errorf("%w: now has another HOME", errHomeOwnershipChanged)},
		{name: "identity changed before final HOME", finalBefore: snapshot("999999", args...), wantErr: "different process"},
		{name: "identity changed after final HOME", finalBefore: snapshot(startTime, args...), finalAfter: snapshot("999999", args...), wantErr: "different process"},
		{name: "argv changed after final HOME", finalBefore: snapshot(startTime, args...), finalAfter: snapshot(startTime, "/bin/podman", "exec"), wantErr: "arguments changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			inspections := []stopProcessSnapshot{snapshot(startTime, args...), snapshot(startTime, args...), tc.finalBefore, tc.finalAfter}
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					if inspectCalls >= len(inspections) {
						return stopProcessSnapshot{gone: true}, nil
					}
					v := inspections[inspectCalls]
					inspectCalls++
					return v, nil
				},
				home: func(int, string) (bool, error) {
					homeCalls++
					if homeCalls == 1 {
						return true, nil
					}
					if tc.finalHomeErr != nil {
						return false, tc.finalHomeErr
					}
					return true, nil
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if len(stopped) != 0 || killCalls != 0 {
				t.Fatalf("stop=%v err=%v HOME=%d inspections=%d signals=%d; final proof change must not signal", stopped, err, homeCalls, inspectCalls, killCalls)
			}
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("stop=%v err=%v; want error containing %q", stopped, err, tc.wantErr)
			}
			if homeCalls < 1 || inspectCalls < 3 {
				t.Fatalf("HOME=%d inspections=%d; want fresh promotion and final pre-signal proof", homeCalls, inspectCalls)
			}
		})
	}
}

// An unconfirmed HOME is never signalled. A still-live candidate waits only through the original
// bounded stop interval unless it becomes independently gone/Z or has a coherent matching HOME
// and argv bracket; a changed starttime is refused and never adopted.
func TestStopHomeProcessesRefusesUnconfirmedHomeWithoutExitProof(t *testing.T) {
	const home = "/test/home"
	const startTime = "876542"
	cleared := fmt.Errorf("%w: environment was cleared", errHomeEnvironmentCleared)
	notExiting := exitingStopSnapshot(startTime)
	notExiting.flags = 0
	withArgs := exitingStopSnapshot(startTime)
	withArgs.args = []string{"/bin/worker"}
	listed := homeProcess{pid: 5150, ppid: 1, args: []string{"/bin/worker"}, startTime: startTime, homeErr: cleared, initialHomeMatched: true}
	moved := listed
	moved.statErr = errors.New("process identity changed while reading its HOME and arguments")
	for _, tc := range []struct {
		name        string
		listed      homeProcess
		snapshot    stopProcessSnapshot
		want        string
		wantBounded bool
	}{
		{name: "cleared environment without PF_EXITING", listed: listed, snapshot: notExiting, want: "HOME classification remained unconfirmed through the stop bound", wantBounded: true},
		{name: "cleared environment with arguments", listed: listed, snapshot: withArgs, want: "HOME classification remained unconfirmed through the stop bound", wantBounded: true},
		{name: "starttime moved across the HOME bracket", listed: moved, snapshot: exitingStopSnapshot(startTime), want: "original process identity was unreadable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			killCalls, inspectCalls := 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess { return []homeProcess{tc.listed} },
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					return tc.snapshot, nil
				},
				home: func(int, string) (bool, error) { return false, cleared },
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			fake := newFakeStopClock()
			stopped, err := stopHomeProcessesWithinWithProbes(home, 25*time.Millisecond, 0, fake.on(probes))
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(stopped) != 0 || killCalls != 0 {
				t.Fatalf("stop=%v, %v, inspections=%d, signals=%d; want refusal containing %q without signal", stopped, err, inspectCalls, killCalls, tc.want)
			}
			if tc.wantBounded && (fake.elapsed() < 20*time.Millisecond || inspectCalls < 2) {
				t.Fatalf("refusal returned before bounded re-observation (elapsed=%s inspections=%d): %v", fake.elapsed(), inspectCalls, err)
			}
		})
	}
}

// CI run 41417994575: the census listed a catatonit whose argv and environment both read empty
// (a process mid-exec reads so too, not only one exiting), and the stop then found its arguments
// back under the same starttime and failed, as if an exit proof had been contradicted. Such a
// process was never proven exiting: its HOME is read again, and it is stopped only if that read
// names this HOME, and let go unsignalled if it does not.
func TestStopHomeProcessesReobservesAProcessWhoseArgumentsReturn(t *testing.T) {
	const home = "/test/home"
	const pid = 21000
	const startTime = "2718281"
	cleared := fmt.Errorf("%w: pid %d has an empty environment", errHomeEnvironmentCleared, pid)
	listed := homeProcess{
		pid: pid, ppid: 20980, startTime: startTime,
		homeErr: fmt.Errorf("%w: %w", errHomeOwnershipChanged, cleared),
	}
	args := []string{"catatonit", "-P"}
	live := stopProcessSnapshot{
		args: args, startTime: startTime, state: "S", stateFound: true, flagsFound: true,
		lateStartTime: startTime, lateStartTimeFound: true,
	}
	for _, tc := range []struct {
		name        string
		homeMatches bool
		homeErr     error
		wantStopped []string
	}{
		{name: "under this HOME is stopped", homeMatches: true, wantStopped: []string{"pid 21000 (catatonit)"}},
		{name: "without this HOME is let go", homeErr: fmt.Errorf("%w: pid %d no longer has HOME", errHomeOwnershipChanged, pid)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls := 0, 0, 0
			var signals []syscall.Signal
			gone := false
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					if gone || !tc.homeMatches {
						return nil
					}
					return []homeProcess{{pid: pid, ppid: listed.ppid, args: args, startTime: startTime, homeMatched: true}}
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					// A departed process is waited for briefly; it ends during that wait.
					if gone || (!tc.homeMatches && inspectCalls > 2) {
						return stopProcessSnapshot{gone: true}, nil
					}
					return live, nil
				},
				home: func(int, string) (bool, error) { homeCalls++; return tc.homeMatches, tc.homeErr },
				kill: func(_ int, signal syscall.Signal) error {
					signals = append(signals, signal)
					gone = true
					return nil
				},
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, time.Second, probes)
			if err != nil || fmt.Sprint(stopped) != fmt.Sprint(tc.wantStopped) || homeCalls == 0 {
				t.Fatalf("stop=%v, %v (lists=%d HOME=%d signals=%v); want its HOME read again and the process stopped only if it names this HOME",
					stopped, err, listCalls, homeCalls, signals)
			}
			wantSignals := []syscall.Signal(nil)
			if tc.homeMatches {
				wantSignals = []syscall.Signal{syscall.SIGTERM}
			}
			if !slices.Equal(signals, wantSignals) {
				t.Fatalf("signals=%v; want %v", signals, wantSignals)
			}
		})
	}
}

func TestStopHomeProcessesDoesNotPromoteInitiallyUnreadableHOMEToOwnership(t *testing.T) {
	const home = "/test/home"
	const startTime = "876541"
	for _, errno := range []syscall.Errno{syscall.EACCES, syscall.ESRCH} {
		t.Run(errno.Error(), func(t *testing.T) {
			listed := homeProcess{
				pid: 5150, ppid: 1, args: []string{"/bin/worker"}, startTime: startTime,
				homeErr: fmt.Errorf("%w: %w", errHomeObservationUnknown, errno),
			}
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess { listCalls++; return []homeProcess{listed} },
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					return exitingStopSnapshot(startTime), nil
				},
				home: func(int, string) (bool, error) { homeCalls++; return false, nil },
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, 0, 0, newFakeStopClock().on(probes))
			if err == nil || !strings.Contains(err.Error(), "HOME classification remained unreadable") || len(stopped) != 0 || listCalls != 1 || inspectCalls != 1 || homeCalls != 0 || killCalls != 0 {
				t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want initially unreadable %v refused without adopting ownership or signalling",
					stopped, err, listCalls, inspectCalls, homeCalls, killCalls, errno)
			}
		})
	}
}

func TestStopHomeProcessesRetainsLateHOMEObservationUntilExplicitGone(t *testing.T) {
	const home = "/test/home"
	const pid = 5150
	const startTime = "876542"
	listed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeMatched: true}
	for _, errno := range []syscall.Errno{syscall.EACCES, syscall.ESRCH} {
		t.Run(errno.Error(), func(t *testing.T) {
			lateHomeErr := fmt.Errorf("%w: %w", errHomeObservationUnknown, errno)
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls <= 2 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					if inspectCalls == 3 {
						return stopProcessSnapshot{gone: true}, nil
					}
					return exitingStopSnapshot(startTime), nil
				},
				home: func(int, string) (bool, error) {
					homeCalls++
					return false, lateHomeErr
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			// The post-gone census catches a child that appears after the previous listing.
			if err != nil || len(stopped) != 0 || listCalls != 4 || inspectCalls != 3 || homeCalls != 2 || killCalls != 0 {
				t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want late %v retained only until independent gone, without signal",
					stopped, err, listCalls, inspectCalls, homeCalls, killCalls, errno)
			}
		})
	}
}

func TestStopHomeProcessesRetainsLateEACCESUntilOriginalBound(t *testing.T) {
	const home = "/test/home"
	const startTime = "876540"
	const bound = 30 * time.Millisecond
	listed := homeProcess{pid: 5149, ppid: 1, startTime: startTime, homeMatched: true}
	firstHomeErr := fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EACCES)
	laterHomeErr := fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.ESRCH)
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{listed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			return exitingStopSnapshot(startTime), nil
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			if homeCalls == 1 {
				return false, firstHomeErr
			}
			return false, laterHomeErr
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}
	fake := newFakeStopClock()
	stopped, err := stopHomeProcessesWithinWithProbes(home, bound, 0, fake.on(probes))
	elapsed := fake.elapsed()
	if err == nil || !errors.Is(err, errHomeObservationUnknown) || !errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ESRCH) ||
		!strings.Contains(err.Error(), "after the stop bound") || len(stopped) != 0 || killCalls != 0 {
		t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want original bound with both HOME causes and no signal",
			stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
	}
	if elapsed < bound || elapsed > time.Second || inspectCalls < 2 || listCalls < 2 || homeCalls < 2 {
		t.Fatalf("elapsed=%s (lists=%d inspections=%d HOME=%d); want held identity rechecked through the original %s bound",
			elapsed, listCalls, inspectCalls, homeCalls, bound)
	}
}

func TestStopHomeProcessesRetainsLateHOMEObservationUntilGoneOrBound(t *testing.T) {
	const home = "/test/home"
	const startTime = "876540"
	listed := homeProcess{pid: 5149, ppid: 1, startTime: startTime, homeMatched: true}
	lateHomeErr := fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.ESRCH)

	t.Run("explicit gone succeeds without signal", func(t *testing.T) {
		listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{listed}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				if inspectCalls == 3 {
					return stopProcessSnapshot{gone: true}, nil
				}
				return exitingStopSnapshot(startTime), nil
			},
			home: func(int, string) (bool, error) { homeCalls++; return false, lateHomeErr },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
		// The post-gone census catches a child that appears after the previous listing.
		if err != nil || len(stopped) != 0 || listCalls != 4 || inspectCalls != 3 || homeCalls != 2 || killCalls != 0 {
			t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want explicit absence after held reinspection, no signal",
				stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
		}
	})

	t.Run("same-PID unreadable census preserves held proof without adopting listing", func(t *testing.T) {
		for _, errno := range []syscall.Errno{syscall.EACCES, syscall.ESRCH} {
			t.Run(errno.Error(), func(t *testing.T) {
				listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
				unreadable := homeProcess{
					pid: listed.pid, ppid: listed.ppid, startTime: startTime,
					homeErr: fmt.Errorf("%w: %w", errHomeObservationUnknown, errno),
				}
				probes := stopProcessProbes{
					list: func(string) []homeProcess {
						listCalls++
						if listCalls == 1 {
							return []homeProcess{listed}
						}
						if listCalls == 2 {
							return []homeProcess{unreadable}
						}
						return nil
					},
					inspect: func(int) (stopProcessSnapshot, error) {
						inspectCalls++
						if inspectCalls == 3 {
							return stopProcessSnapshot{gone: true}, nil
						}
						return exitingStopSnapshot(startTime), nil
					},
					home: func(int, string) (bool, error) { homeCalls++; return false, lateHomeErr },
					kill: func(int, syscall.Signal) error { killCalls++; return nil },
				}
				stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
				// The post-gone census catches a child that appears after the previous listing.
				if err != nil || len(stopped) != 0 || listCalls != 4 || inspectCalls != 3 || homeCalls != 2 || killCalls != 0 {
					t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want held proof survive unreadable %v census until independent gone, without adopting or signalling",
						stopped, err, listCalls, inspectCalls, homeCalls, killCalls, errno)
				}
			})
		}
	})

	t.Run("omitted census preserves ESRCH through original bound visibly", func(t *testing.T) {
		listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{listed}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				return exitingStopSnapshot(startTime), nil
			},
			home: func(int, string) (bool, error) { homeCalls++; return false, lateHomeErr },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		stopped, err := stopHomeProcessesWithinWithProbes(home, 30*time.Millisecond, 0, newFakeStopClock().on(probes))
		if err == nil || !errors.Is(err, errHomeObservationUnknown) || !errors.Is(err, syscall.ESRCH) ||
			!strings.Contains(err.Error(), "after the stop bound") || len(stopped) != 0 || listCalls < 2 || inspectCalls < 2 || homeCalls < 2 || killCalls != 0 {
			t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want visible ESRCH and original bound, no signal",
				stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
		}
	})
}

func TestStopHomeProcessesMixedBoundRetainsFirstLateHOMEEACCES(t *testing.T) {
	const home = "/test/home"
	const heldPID = 5151
	const ordinaryPID = 5152
	const heldStart = "876543"
	const ordinaryStart = "876544"
	const bound = 40 * time.Millisecond

	held := homeProcess{pid: heldPID, ppid: 1, args: []string{"/bin/worker"}, startTime: heldStart, homeMatched: true}
	ordinary := homeProcess{pid: ordinaryPID, ppid: 1, args: []string{"/bin/worker"}, startTime: ordinaryStart, homeMatched: true}
	lateHomeErr := fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EACCES)
	fake := newFakeStopClock()
	ordinaryReadAfterBound := fake.now().Add(bound + 20*time.Millisecond)
	var events []string
	var signals []struct {
		pid int
		sig syscall.Signal
	}
	var heldInspects, ordinaryInspects, heldHomeReads int
	ordinaryGone := false
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			events = append(events, "list")
			return []homeProcess{held, ordinary}
		},
		inspect: func(pid int) (stopProcessSnapshot, error) {
			if pid == heldPID {
				heldInspects++
				events = append(events, "inspect-held")
				return exitingStopSnapshot(heldStart), nil
			}
			if pid != ordinaryPID {
				t.Fatalf("unexpected inspected PID %d", pid)
			}
			ordinaryInspects++
			events = append(events, "inspect-ordinary")
			if ordinaryGone {
				return stopProcessSnapshot{gone: true}, nil
			}
			if ordinaryInspects == 1 {
				if pause := ordinaryReadAfterBound.Sub(fake.now()); pause > 0 {
					fake.sleep(pause)
				}
			}
			return stopProcessSnapshot{args: ordinary.args, startTime: ordinaryStart}, nil
		},
		home: func(pid int, _ string) (bool, error) {
			if pid == heldPID {
				heldHomeReads++
				events = append(events, "home-held")
				return false, lateHomeErr
			}
			if pid != ordinaryPID {
				t.Fatalf("unexpected HOME PID %d", pid)
			}
			events = append(events, "home-ordinary")
			return true, nil
		},
		kill: func(pid int, sig syscall.Signal) error {
			events = append(events, fmt.Sprintf("signal-%d-%s", pid, sig))
			signals = append(signals, struct {
				pid int
				sig syscall.Signal
			}{pid: pid, sig: sig})
			if pid == ordinaryPID && sig == syscall.SIGKILL {
				ordinaryGone = true
			}
			return nil
		},
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, bound, 0, fake.on(probes))
	elapsed := fake.elapsed()
	if err == nil || !errors.Is(err, errHomeObservationUnknown) || !errors.Is(err, syscall.EACCES) {
		t.Fatalf("stop=%v, %v; want mixed-bound error preserving both late HOME causes", stopped, err)
	}
	if !strings.Contains(err.Error(), "after the stop began") || !strings.Contains(err.Error(), bound.String()) {
		t.Fatalf("mixed-bound error %v does not expose the original %s bound", err, bound)
	}
	if elapsed < bound || elapsed > 2*time.Second || heldInspects != 1 || heldHomeReads != 1 || ordinaryInspects != 3 {
		t.Fatalf("elapsed=%s, held inspections=%d HOME reads=%d, ordinary inspections=%d; want one refresh-proof EACCES, original bound, ordinary SIGKILL then gone recheck",
			elapsed, heldInspects, heldHomeReads, ordinaryInspects)
	}
	if len(events) < 4 || events[1] != "inspect-held" || events[2] != "home-held" || events[3] != "inspect-ordinary" {
		t.Fatalf("probe order=%v; want held late-EACCES proof before ordinary-target refresh", events)
	}
	if len(signals) != 1 || signals[0].pid != ordinaryPID || signals[0].sig != syscall.SIGKILL {
		t.Fatalf("signals=%v; want only the ordinary target's existing bound-time SIGKILL and no signal to held PID %d", signals, heldPID)
	}
}

func TestStopHomeProcessesRetainedListingCannotChangeHeldIdentity(t *testing.T) {
	const home = "/test/home"
	const startTime = "876539"
	base := homeProcess{pid: 5148, ppid: 1, startTime: startTime, homeMatched: true}
	for _, tc := range []struct {
		name   string
		mutate func(*homeProcess)
	}{
		{name: "start time drift", mutate: func(p *homeProcess) { p.startTime = "876538" }},
		{name: "positive HOME change", mutate: func(p *homeProcess) { p.homeErr = errHomeOwnershipChanged }},
		{name: "HOME I/O error", mutate: func(p *homeProcess) { p.homeErr = fmt.Errorf("%w: disk I/O", errHomeObservationUnknown) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{base}
					}
					changed := base
					tc.mutate(&changed)
					return []homeProcess{changed}
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					return exitingStopSnapshot(startTime), nil
				},
				home: func(int, string) (bool, error) {
					homeCalls++
					return false, fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.ESRCH)
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if err == nil || len(stopped) != 0 || listCalls != 2 || inspectCalls != 2 || homeCalls != 2 || killCalls != 0 {
				t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want strict refusal of contradictory/unreadable listing, no signal",
					stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
			}
		})
	}
}

func TestStopHomeProcessesRetainsKernelProvenExitingIdentity(t *testing.T) {
	const home = "/test/home"
	const pid = 5151
	const startTime = "876543"
	listed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeMatched: true}
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{listed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			if inspectCalls == 3 {
				return stopProcessSnapshot{gone: true}, nil
			}
			return exitingStopSnapshot(startTime), nil
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			return false, fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if err != nil || len(stopped) != 0 || killCalls != 0 {
		t.Fatalf("stop = %v, %v, signals=%d; want held identity retained until explicit gone without signal", stopped, err, killCalls)
	}
	// The post-gone census catches a child that appears after the previous listing.
	if listCalls != 4 || inspectCalls != 3 || homeCalls != 2 {
		t.Errorf("lists=%d inspections=%d HOME observations=%d; want census omission to trigger identity checks through explicit gone", listCalls, inspectCalls, homeCalls)
	}
}

func TestStopHomeProcessesReportsExitingIdentityAtBound(t *testing.T) {
	const home = "/test/home"
	const pid = 5152
	const startTime = "876544"
	listed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeMatched: true}
	listCalls, inspectCalls, killCalls := 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{listed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			return exitingStopSnapshot(startTime), nil
		},
		home: func(int, string) (bool, error) {
			return false, fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}
	fake := newFakeStopClock()
	stopped, err := stopHomeProcessesWithinWithProbes(home, 30*time.Millisecond, 0, fake.on(probes))
	elapsed := fake.elapsed()
	if err == nil || !strings.Contains(err.Error(), "exiting") || !strings.Contains(err.Error(), "still live") {
		t.Fatalf("stop = %v, %v; want visible bounded exiting-process failure", stopped, err)
	}
	if len(stopped) != 0 || killCalls != 0 || inspectCalls < 2 || listCalls < 2 {
		t.Errorf("stop = %v, %v (lists %d inspections %d signals %d); want retained identity, no signal, and bounded reinspection", stopped, err, listCalls, inspectCalls, killCalls)
	}
	if elapsed < 30*time.Millisecond || elapsed > time.Second {
		t.Errorf("bounded wait took %s; want about 30ms and under 1s", elapsed)
	}
}

func TestStopHomeProcessesDoesNotClassifyUncertainExitEvidence(t *testing.T) {
	const home = "/test/home"
	const startTime = "876545"
	base := homeProcess{pid: 5153, ppid: 1, startTime: startTime, homeMatched: true}
	cases := []struct {
		name     string
		snapshot stopProcessSnapshot
		home     func(int, string) (bool, error)
	}{
		{name: "late stat belongs to reused pid", snapshot: func() stopProcessSnapshot { s := exitingStopSnapshot(startTime); s.lateStartTime = "876546"; return s }(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "late stat missing", snapshot: func() stopProcessSnapshot {
			s := exitingStopSnapshot(startTime)
			s.lateStartTimeFound = false
			return s
		}(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "late stat malformed", snapshot: func() stopProcessSnapshot {
			s := exitingStopSnapshot(startTime)
			s.lateStartTimeErr = errors.New("malformed stat")
			return s
		}(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "flags unavailable", snapshot: func() stopProcessSnapshot {
			s := exitingStopSnapshot(startTime)
			s.flagsFound = false
			s.flagsErr = errors.New("malformed flags")
			return s
		}(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "flags unsupported platform", snapshot: func() stopProcessSnapshot {
			s := exitingStopSnapshot(startTime)
			s.flagsFound = false
			s.flagsErr = errProcessStatFlagsUnavailable
			return s
		}(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "flags clear", snapshot: func() stopProcessSnapshot { s := exitingStopSnapshot(startTime); s.flags = 0; return s }(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "PF-clear late EACCES is not retained", snapshot: func() stopProcessSnapshot { s := exitingStopSnapshot(startTime); s.flags = 0; return s }(), home: func(int, string) (bool, error) {
			return false, fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EACCES)
		}},
		{name: "invalid process state", snapshot: func() stopProcessSnapshot { s := exitingStopSnapshot(startTime); s.state = "?"; return s }(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "dead exited state", snapshot: func() stopProcessSnapshot { s := exitingStopSnapshot(startTime); s.state = "X"; return s }(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "dead exited lowercase state", snapshot: func() stopProcessSnapshot { s := exitingStopSnapshot(startTime); s.state = "x"; return s }(), home: func(int, string) (bool, error) { return true, nil }},
		{name: "HOME changed", snapshot: exitingStopSnapshot(startTime), home: func(int, string) (bool, error) { return false, errHomeOwnershipChanged }},
		{name: "HOME read error", snapshot: exitingStopSnapshot(startTime), home: func(int, string) (bool, error) { return false, errors.New("environ I/O error") }},
		{name: "HOME EIO remains strict", snapshot: exitingStopSnapshot(startTime), home: func(int, string) (bool, error) {
			return false, fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EIO)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, killCalls := 0, 0, 0
			probes := stopProcessProbes{
				list:    func(string) []homeProcess { listCalls++; return []homeProcess{base} },
				inspect: func(int) (stopProcessSnapshot, error) { inspectCalls++; return tc.snapshot, nil },
				home:    tc.home,
				kill:    func(int, syscall.Signal) error { killCalls++; return nil },
			}
			_, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if err == nil || inspectCalls != 1 || listCalls != 1 || killCalls != 0 {
				t.Fatalf("stop error=%v, lists=%d inspections=%d signals=%d; want one fatal observation and no signal", err, listCalls, inspectCalls, killCalls)
			}
		})
	}
}

func TestStopHomeProcessesReclassifiesExitingProcessOnlyAfterFreshPositiveHOME(t *testing.T) {
	const home = "/test/home"
	const pid = 5155
	const startTime = "876548"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{
		pid: pid, ppid: 1, startTime: startTime,
		homeErr:     cleared,
		homeMatched: false,
	}
	confirmed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/worker", "--owned"}, startTime: startTime,
		homeMatched: true,
	}
	live := func() stopProcessSnapshot {
		return stopProcessSnapshot{
			args: slices.Clone(confirmed.args), startTime: startTime,
			state: "S", stateFound: true, flagsFound: true,
			lateStartTime: startTime, lateStartTimeFound: true,
		}
	}
	var events []string
	listCalls, inspectCalls, homeCalls := 0, 0, 0
	var signals []syscall.Signal
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			events = append(events, fmt.Sprintf("list-%d", listCalls))
			switch listCalls {
			case 1:
				return []homeProcess{unconfirmed}
			case 2:
				return []homeProcess{confirmed}
			default:
				return nil
			}
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			events = append(events, fmt.Sprintf("inspect-%d", inspectCalls))
			if inspectCalls == 1 {
				return exitingStopSnapshot(startTime), nil
			}
			if inspectCalls == 2 {
				s := exitingStopSnapshot(startTime)
				s.flags = 0
				return s, nil
			}
			if inspectCalls >= 7 {
				return stopProcessSnapshot{gone: true}, nil
			}
			return live(), nil
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			events = append(events, fmt.Sprintf("home-%d", homeCalls))
			if homeCalls == 1 {
				return false, cleared
			}
			return true, nil
		},
		kill: func(gotPID int, signal syscall.Signal) error {
			if gotPID != pid {
				t.Errorf("signalled pid %d, want %d", gotPID, pid)
			}
			events = append(events, "signal")
			signals = append(signals, signal)
			return nil
		},
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if err != nil || len(stopped) != 1 || listCalls != 3 || inspectCalls != 8 || homeCalls != 2 {
		t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d); want one safely reclassified target, completed gone check, and fresh census",
			stopped, err, listCalls, inspectCalls, homeCalls)
	}
	if !slices.Equal(signals, []syscall.Signal{syscall.SIGTERM}) {
		t.Fatalf("signals=%v; want ordinary SIGTERM only", signals)
	}
	wantBracket := []string{"inspect-3", "home-2", "inspect-4"}
	if !slices.Contains(events, "home-2") {
		t.Fatalf("events=%v; want a fresh HOME observation", events)
	}
	for i := 0; i+len(wantBracket) <= len(events); i++ {
		if slices.Equal(events[i:i+len(wantBracket)], wantBracket) {
			return
		}
	}
	t.Fatalf("events=%v; want the fresh HOME read bracketed by two identity inspections %v", events, wantBracket)
}

func TestStopHomeProcessesFreshPromotionKeepsScratchRemoverWaitOnly(t *testing.T) {
	const home = "/test/home"
	const pid = 5157
	const startTime = "876550"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeErr: cleared}
	confirmed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/opt/yolo/bin/yolo", "internal", "scratch-rm"}, startTime: startTime,
		homeMatched: true,
	}
	live := func() stopProcessSnapshot {
		return stopProcessSnapshot{
			args: slices.Clone(confirmed.args), startTime: startTime,
			state: "S", stateFound: true, flagsFound: true,
			lateStartTime: startTime, lateStartTimeFound: true,
		}
	}
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			switch listCalls {
			case 1:
				return []homeProcess{unconfirmed}
			case 2:
				return []homeProcess{confirmed}
			default:
				return nil
			}
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			if inspectCalls == 1 {
				return exitingStopSnapshot(startTime), nil
			}
			if inspectCalls == 2 {
				s := exitingStopSnapshot(startTime)
				s.flags = 0
				return s, nil
			}
			return live(), nil
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			if homeCalls == 1 {
				return false, cleared
			}
			return true, nil
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if err != nil || len(stopped) != 0 || killCalls != 0 || listCalls != 3 || inspectCalls != 5 || homeCalls != 2 {
		t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want a fresh census and no signal to the scratch remover",
			stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
	}
}

func TestStopHomeProcessesRelistsAfterCandidateGoneDuringAdoption(t *testing.T) {
	const home = "/test/home"
	const pid = 5160
	const startTime = "876553"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeErr: cleared}
	confirmed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/worker", "--owned"}, startTime: startTime,
		homeMatched: true,
	}
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{unconfirmed}
			}
			if listCalls == 2 {
				return []homeProcess{confirmed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			if inspectCalls == 1 {
				return exitingStopSnapshot(startTime), nil
			}
			return stopProcessSnapshot{gone: true}, nil
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			return false, cleared
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if err != nil || len(stopped) != 0 || listCalls != 3 || inspectCalls != 2 || homeCalls != 1 || killCalls != 0 {
		t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want a fresh HOME census after the retained identity disappears",
			stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
	}
}

func TestStopHomeProcessesDoesNotPromoteRetainedExitWithoutFreshPositiveHOME(t *testing.T) {

	const home = "/test/home"
	const pid = 5156
	const startTime = "876549"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeErr: cleared}
	confirmed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/worker", "--owned"}, startTime: startTime,
		homeMatched: true,
	}
	live := func(args []string) stopProcessSnapshot {
		return stopProcessSnapshot{
			args: slices.Clone(args), startTime: startTime,
			state: "S", stateFound: true, flagsFound: true,
			lateStartTime: startTime, lateStartTimeFound: true,
		}
	}
	cases := []struct {
		name           string
		listed         []homeProcess
		initialHomeErr error
		promotionReady bool
		inspect        func(int) (stopProcessSnapshot, error)
		home           func(int, string) (bool, error)
	}{
		{
			name:    "no fresh census entry",
			listed:  nil,
			inspect: func(int) (stopProcessSnapshot, error) { return live(confirmed.args), nil },
			home:    func(int, string) (bool, error) { return false, errHomeOwnershipChanged },
		},
		{
			name:    "fresh census does not confirm HOME",
			listed:  []homeProcess{{pid: pid, ppid: 1, args: slices.Clone(confirmed.args), startTime: startTime, homeErr: errHomeOwnershipChanged}},
			inspect: func(int) (stopProcessSnapshot, error) { return live(confirmed.args), nil },
			home:    func(int, string) (bool, error) { return false, errHomeOwnershipChanged },
		},
		{
			name:           "fresh HOME probe finds foreign HOME",
			listed:         []homeProcess{confirmed},
			promotionReady: true,
			inspect:        func(int) (stopProcessSnapshot, error) { return live(confirmed.args), nil },
			home:           func(int, string) (bool, error) { return false, errHomeOwnershipChanged },
		},
		{
			name:           "fresh HOME probe is unreadable",
			listed:         []homeProcess{confirmed},
			promotionReady: true,
			inspect:        func(int) (stopProcessSnapshot, error) { return live(confirmed.args), nil },
			home: func(int, string) (bool, error) {
				return false, fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EACCES)
			},
		},
		{
			name:           "inherited late HOME error",
			listed:         []homeProcess{confirmed},
			initialHomeErr: fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EACCES),
			inspect:        func(int) (stopProcessSnapshot, error) { return live(confirmed.args), nil },
			home:           func(int, string) (bool, error) { return true, nil },
		},
		{
			name:           "current PF_EXITING remains set",
			listed:         []homeProcess{confirmed},
			promotionReady: true,
			inspect: func(int) (stopProcessSnapshot, error) {
				s := live(confirmed.args)
				s.flags = linuxPFExiting
				return s, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
		},
		{
			name:   "fresh census identity differs",
			listed: []homeProcess{{pid: pid, ppid: 1, args: slices.Clone(confirmed.args), startTime: "replacement", homeMatched: true}},
			inspect: func(int) (stopProcessSnapshot, error) {
				s := live(confirmed.args)
				s.startTime, s.lateStartTime = "replacement", "replacement"
				return s, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
		},
		{
			name:           "identity changes after fresh HOME list",
			listed:         []homeProcess{confirmed},
			promotionReady: true,
			inspect: func(call int) (stopProcessSnapshot, error) {
				s := live(confirmed.args)
				if call > 1 {
					s.startTime, s.lateStartTime = "replacement", "replacement"
				}
				return s, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
		},
		{
			name:           "current flags missing",
			listed:         []homeProcess{confirmed},
			promotionReady: true,
			inspect: func(int) (stopProcessSnapshot, error) {
				s := live(confirmed.args)
				s.flagsFound = false
				s.flagsErr = errors.New("flags unreadable")
				return s, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
		},
		{
			name:           "current flags unreadable",
			listed:         []homeProcess{confirmed},
			promotionReady: true,
			inspect: func(int) (stopProcessSnapshot, error) {
				s := live(confirmed.args)
				s.flagsErr = syscall.EACCES
				return s, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
		},
		{
			name:    "current arguments empty",
			listed:  []homeProcess{{pid: pid, ppid: 1, startTime: startTime, homeMatched: true}},
			inspect: func(int) (stopProcessSnapshot, error) { return live(nil), nil },
			home:    func(int, string) (bool, error) { return true, nil },
		},
		{
			name:    "fresh arguments unreadable",
			listed:  []homeProcess{{pid: pid, ppid: 1, argsErr: syscall.EACCES, startTime: startTime, homeMatched: true}},
			inspect: func(int) (stopProcessSnapshot, error) { return stopProcessSnapshot{}, syscall.EACCES },
			home:    func(int, string) (bool, error) { return true, nil },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{unconfirmed}
					}
					if listCalls == 2 {
						return tc.listed
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					if inspectCalls == 1 {
						return exitingStopSnapshot(startTime), nil
					}
					if tc.promotionReady && inspectCalls == 2 {
						s := exitingStopSnapshot(startTime)
						s.flags = 0
						return s, nil
					}
					if tc.promotionReady {
						return tc.inspect(inspectCalls - 2)
					}
					return tc.inspect(1)
				},
				home: func(int, string) (bool, error) {
					homeCalls++
					if homeCalls == 1 {
						if tc.initialHomeErr != nil {
							return false, tc.initialHomeErr
						}
						return false, cleared
					}
					return tc.home(homeCalls-1, home)
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			_, err := stopHomeProcessesWithinWithProbes(home, 100*time.Millisecond, 0, newFakeStopClock().on(probes))
			if err == nil || killCalls != 0 {
				t.Fatalf("stop error=%v, lists=%d inspections=%d HOME=%d signals=%d; want fail-closed refusal with no signal",
					err, listCalls, inspectCalls, homeCalls, killCalls)
			}
		})
	}
}

func TestStopHomeProcessesPreservesFailedAdoptionInspection(t *testing.T) {
	const home = "/test/home"
	const pid = 5158
	const startTime = "876551"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeErr: cleared}
	confirmed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/worker", "--owned"}, startTime: startTime,
		homeMatched: true,
	}
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{unconfirmed}
			}
			if listCalls == 2 {
				return []homeProcess{confirmed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			switch inspectCalls {
			case 1:
				return exitingStopSnapshot(startTime), nil
			case 2:
				return stopProcessSnapshot{}, syscall.EIO
			default:
				return stopProcessSnapshot{gone: true}, nil
			}
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			return false, cleared
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if !errors.Is(err, syscall.EIO) || len(stopped) != 0 || inspectCalls != 2 || homeCalls != 1 || killCalls != 0 {
		t.Fatalf("stop=%v, %v (inspections=%d HOME=%d signals=%d); want the first adoption EIO preserved without retry or signal",
			stopped, err, inspectCalls, homeCalls, killCalls)
	}
}

func TestStopHomeProcessesDoesNotReplaceInvalidLegacyAdoptionEvidence(t *testing.T) {
	const home = "/test/home"
	const pid = 5161
	const startTime = "876554"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeErr: cleared}
	confirmed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/worker", "--owned"}, startTime: startTime,
		homeMatched: true,
	}
	cases := []struct {
		name   string
		mutate func(*stopProcessSnapshot)
	}{
		{name: "flags unreadable", mutate: func(s *stopProcessSnapshot) { s.flagsFound = false; s.flagsErr = syscall.EACCES }},
		{name: "invalid state", mutate: func(s *stopProcessSnapshot) { s.state = "?" }},
		{name: "starttime changed", mutate: func(s *stopProcessSnapshot) { s.startTime = "replacement" }},
		{name: "post-argv identity unavailable", mutate: func(s *stopProcessSnapshot) { s.lateStartTimeFound = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			legacy := exitingStopSnapshot(startTime)
			legacy.flags = 0
			tc.mutate(&legacy)
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{unconfirmed}
					}
					if listCalls == 2 {
						return []homeProcess{confirmed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					switch inspectCalls {
					case 1, 3:
						return exitingStopSnapshot(startTime), nil
					case 2:
						return legacy, nil
					default:
						return stopProcessSnapshot{gone: true}, nil
					}
				},
				home: func(int, string) (bool, error) {
					homeCalls++
					return false, cleared
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}

			stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if err == nil || len(stopped) != 0 || inspectCalls != 2 || homeCalls != 1 || killCalls != 0 {
				t.Fatalf("stop=%v, %v (inspections=%d HOME=%d signals=%d); want the first invalid legacy proof to fail before the later valid proof",
					stopped, err, inspectCalls, homeCalls, killCalls)
			}
		})
	}
}

func TestStopHomeProcessesPreservesFailedAdoptionHOMEObservation(t *testing.T) {

	const home = "/test/home"
	const pid = 5159
	const startTime = "876552"
	cleared := fmt.Errorf("%w: environment disappeared during exit", errHomeEnvironmentCleared)
	unconfirmed := homeProcess{pid: pid, ppid: 1, startTime: startTime, homeErr: cleared}
	confirmed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/worker", "--owned"}, startTime: startTime,
		homeMatched: true,
	}
	live := func() stopProcessSnapshot {
		return stopProcessSnapshot{
			args: slices.Clone(confirmed.args), startTime: startTime,
			state: "S", stateFound: true, flagsFound: true,
			lateStartTime: startTime, lateStartTimeFound: true,
		}
	}
	legacyProofWithoutPF := exitingStopSnapshot(startTime)
	legacyProofWithoutPF.flags = 0
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{unconfirmed}
			}
			if listCalls == 2 {
				return []homeProcess{confirmed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			switch inspectCalls {
			case 1:
				return exitingStopSnapshot(startTime), nil
			case 2:
				return legacyProofWithoutPF, nil
			case 3:
				return live(), nil
			case 4:
				return exitingStopSnapshot(startTime), nil
			default:
				return stopProcessSnapshot{gone: true}, nil
			}
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			if homeCalls == 1 {
				return false, cleared
			}
			if homeCalls == 2 {
				return false, errHomeOwnershipChanged
			}
			return false, cleared
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if !errors.Is(err, errHomeOwnershipChanged) || len(stopped) != 0 || inspectCalls != 3 || homeCalls != 2 || killCalls != 0 {
		t.Fatalf("stop=%v, %v (inspections=%d HOME=%d signals=%d); want the failed adoption HOME observation preserved before later valid exit proof",
			stopped, err, inspectCalls, homeCalls, killCalls)
	}
}

func TestStopHomeProcessesRetainedExitMustKeepKernelEvidence(t *testing.T) {

	const home = "/test/home"
	const startTime = "876547"
	listed := homeProcess{pid: 5154, ppid: 1, startTime: startTime, homeMatched: true}
	for _, tc := range []struct {
		name   string
		mutate func(*stopProcessSnapshot)
	}{
		{name: "flags disappear", mutate: func(s *stopProcessSnapshot) { s.flags = 0 }},
		{name: "late identity unavailable", mutate: func(s *stopProcessSnapshot) {
			s.lateStartTimeFound = false
			s.lateStartTimeErr = errors.New("missing starttime")
		}},
		{name: "late identity changes", mutate: func(s *stopProcessSnapshot) { s.lateStartTime = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					s := exitingStopSnapshot(startTime)
					if inspectCalls > 1 {
						tc.mutate(&s)
					}
					return s, nil
				},
				home: func(int, string) (bool, error) { homeCalls++; return false, errHomeEnvironmentCleared },
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			_, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if err == nil || !strings.Contains(err.Error(), "exiting process identity") || killCalls != 0 || inspectCalls != 2 {
				t.Fatalf("stop error=%v (inspections=%d HOME=%d signals=%d); want fail-closed held-identity error", err, inspectCalls, homeCalls, killCalls)
			}
		})
	}
}

func TestStopHomeProcessesZeroBoundKeepsLiveEmptyFatal(t *testing.T) {
	const home = "/test/home"
	const startTime = "876548"
	listed := homeProcess{pid: 5155, ppid: 1, startTime: startTime, homeMatched: true}
	listCalls, inspectCalls, killCalls := 0, 0, 0
	probes := stopProcessProbes{
		list:    func(string) []homeProcess { listCalls++; return []homeProcess{listed} },
		inspect: func(int) (stopProcessSnapshot, error) { inspectCalls++; return exitingStopSnapshot(startTime), nil },
		home:    func(int, string) (bool, error) { return true, nil },
		kill:    func(int, syscall.Signal) error { killCalls++; return nil },
	}
	stopped, err := stopHomeProcessesWithinWithProbes(home, 0, 0, newFakeStopClock().on(probes))
	if err == nil || !strings.Contains(err.Error(), "live process has no classifiable arguments") ||
		!strings.Contains(err.Error(), "flags=4") || len(stopped) != 0 || listCalls != 1 || inspectCalls != 1 || killCalls != 0 {
		t.Fatalf("stop=%v, %v (lists=%d inspections=%d signals=%d); want one original fatal observation and no signal", stopped, err, listCalls, inspectCalls, killCalls)
	}
}

func TestStopHomeProcessesRetainedExitRejectsHOMEChangeAndReadError(t *testing.T) {
	const home = "/test/home"
	const startTime = "876549"
	listed := homeProcess{pid: 5156, ppid: 1, startTime: startTime, homeMatched: true}
	for _, tc := range []struct {
		name   string
		second error
	}{
		{name: "HOME changed", second: errHomeOwnershipChanged},
		{name: "HOME read failed", second: errors.New("environ I/O error")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) { inspectCalls++; return exitingStopSnapshot(startTime), nil },
				home: func(int, string) (bool, error) {
					homeCalls++
					if homeCalls == 1 {
						return false, errHomeEnvironmentCleared
					}
					return false, tc.second
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			_, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
			if err == nil || inspectCalls != 2 || homeCalls != 2 || killCalls != 0 {
				t.Fatalf("stop error=%v (lists=%d inspections=%d HOME=%d signals=%d); want fatal held-identity HOME failure", err, listCalls, inspectCalls, homeCalls, killCalls)
			}
		})
	}
}

func TestStopHomeProcessesLiveEmptyArgumentsIncludesBoundedDiagnostic(t *testing.T) {
	const home = "/private/test-home"
	const pid = 4242
	const startTime = "987654"
	listCalls, inspectCalls, killCalls := 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			return []homeProcess{{pid: pid, startTime: startTime}}
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			return stopProcessSnapshot{
				startTime: startTime, state: "R", stateFound: true, flags: 4, flagsFound: true,
				reads: []string{"gone-before", "start-time", "cmdline", "gone-after"}, observedAt: time.Now(),
			}, nil
		},
		home: func(int, string) (bool, error) { return true, nil },
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if err == nil || !strings.Contains(err.Error(), "live process has no classifiable arguments") {
		t.Fatalf("stop error = %v, want the original live-empty fatal error", err)
	}
	for _, evidence := range []string{
		"empty-argv-observation{", "pid=4242", "start=987654", "home=matched",
		"args=0", "state=R", "flags=4", "flags-error=none",
		"reads=gone-before,start-time,cmdline,gone-after", "observed=",
	} {
		if !strings.Contains(err.Error(), evidence) {
			t.Errorf("diagnostic does not contain %q: %v", evidence, err)
		}
	}
	if strings.Contains(err.Error(), home) || strings.Contains(err.Error(), "argument-content") {
		t.Errorf("diagnostic exposed HOME or argument contents: %v", err)
	}
	if len(stopped) != 0 || listCalls != 1 || inspectCalls != 1 || killCalls != 0 {
		t.Errorf("stop = %v, %v (lists %d, inspections %d, signals %d); want original fail-closed decision and no signal",
			stopped, err, listCalls, inspectCalls, killCalls)
	}
}

func TestStopHomeProcessesReobservesTransientEmptyArguments(t *testing.T) {
	const home = "/test/home"
	const pid = 61001
	const startTime = "987650"
	listed := homeProcess{
		pid: pid, ppid: 1,
		args:      []string{"/usr/bin/env", "-i", "HOME=" + home, "PATH=/bin", "/bin/sh", "-c", "worker"},
		startTime: startTime, homeMatched: true,
	}
	liveEmpty := stopProcessSnapshot{
		startTime: startTime, state: "R", stateFound: true,
		flags: 1 << 22, flagsFound: true,
	}
	classified := liveEmpty
	classified.args = append([]string(nil), listed.args...)

	t.Run("listed arguments reappear for the same live HOME-owned process", func(t *testing.T) {
		listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{listed}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				switch inspectCalls {
				case 1: // The observed listed-argv -> empty-argv/live-R transition.
					return liveEmpty, nil
				case 2:
					if killCalls != 0 {
						t.Fatal("signalled before arguments became classifiable")
					}
					return classified, nil
				case 3:
					return classified, nil // final identity/argv validation before SIGTERM
				default:
					return stopProcessSnapshot{gone: true}, nil
				}
			},
			home: func(int, string) (bool, error) { homeCalls++; return true, nil },
			kill: func(gotPID int, signal syscall.Signal) error {
				killCalls++
				if gotPID != pid || signal != syscall.SIGTERM {
					t.Errorf("signal (%d, %v), want (%d, SIGTERM)", gotPID, signal, pid)
				}
				return nil
			},
		}

		stopped, err := stopHomeProcessesWithinWithProbes(home, 500*time.Millisecond, 0, newFakeStopClock().on(probes))
		if err != nil || len(stopped) != 1 || killCalls != 1 || listCalls != 2 || inspectCalls < 4 || homeCalls == 0 {
			t.Fatalf("stop=%v, %v (lists=%d inspections=%d HOME=%d signals=%d); want same-identity reclassification then one bounded SIGTERM and confirmed exit",
				stopped, err, listCalls, inspectCalls, homeCalls, killCalls)
		}
	})

	t.Run("gone pid", func(t *testing.T) {
		killCalls := 0
		probes := stopProcessProbes{
			list:    func(string) []homeProcess { return []homeProcess{listed} },
			inspect: func(int) (stopProcessSnapshot, error) { return stopProcessSnapshot{gone: true}, nil },
			kill:    func(int, syscall.Signal) error { killCalls++; return nil },
		}
		if _, err := stopHomeProcessesWithinWithProbes(home, 0, 0, newFakeStopClock().on(probes)); err != nil || killCalls != 0 {
			t.Fatalf("stop error=%v, signals=%d; gone pid must not be signalled", err, killCalls)
		}
	})

	t.Run("reused pid", func(t *testing.T) {
		killCalls := 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess { return []homeProcess{listed} },
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: classified.args, startTime: "replacement"}, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		if _, err := stopHomeProcessesWithinWithProbes(home, 0, 0, newFakeStopClock().on(probes)); err == nil || !strings.Contains(err.Error(), "different process") || killCalls != 0 {
			t.Fatalf("stop error=%v, signals=%d; pid reuse must remain fail-closed", err, killCalls)
		}
	})

	t.Run("foreign HOME", func(t *testing.T) {
		listCalls, inspectCalls, killCalls := 0, 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess {
				listCalls++
				if listCalls == 1 {
					return []homeProcess{listed}
				}
				return nil
			},
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				if inspectCalls == 1 {
					return liveEmpty, nil
				}
				return stopProcessSnapshot{gone: true}, nil
			},
			home: func(int, string) (bool, error) { return false, errHomeOwnershipChanged },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		if _, err := stopHomeProcessesWithinWithProbes(home, 100*time.Millisecond, 0, newFakeStopClock().on(probes)); err != nil || killCalls != 0 || listCalls != 2 || inspectCalls != 2 {
			t.Fatalf("stop error=%v (lists=%d inspections=%d signals=%d); foreign HOME must be released and relisted, never signalled", err, listCalls, inspectCalls, killCalls)
		}
	})

	t.Run("persistent empty argv", func(t *testing.T) {
		inspectCalls, killCalls := 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess { return []homeProcess{listed} },
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				return liveEmpty, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		fake := newFakeStopClock()
		_, err := stopHomeProcessesWithinWithProbes(home, 40*time.Millisecond, 0, fake.on(probes))
		if err == nil || !strings.Contains(err.Error(), "no classifiable arguments") || inspectCalls < 2 || killCalls != 0 || fake.elapsed() > time.Second {
			t.Fatalf("stop error=%v (inspections=%d signals=%d elapsed=%s); persistent empty argv must fail closed within the supplied bound", err, inspectCalls, killCalls, fake.elapsed())
		}
	})

	t.Run("unreadable argv", func(t *testing.T) {
		killCalls := 0
		probes := stopProcessProbes{
			list:    func(string) []homeProcess { return []homeProcess{listed} },
			inspect: func(int) (stopProcessSnapshot, error) { return stopProcessSnapshot{}, os.ErrPermission },
			home:    func(int, string) (bool, error) { return true, nil },
			kill:    func(int, syscall.Signal) error { killCalls++; return nil },
		}
		if _, err := stopHomeProcessesWithinWithProbes(home, 0, 0, newFakeStopClock().on(probes)); err == nil || !errors.Is(err, os.ErrPermission) || killCalls != 0 {
			t.Fatalf("stop error=%v, signals=%d; unreadable argv must remain fail-closed", err, killCalls)
		}
	})

	t.Run("unsupported exit evidence", func(t *testing.T) {
		unsupported := liveEmpty
		unsupported.state = "?"
		unsupported.flagsFound = false
		unsupported.flagsErr = errProcessStatFlagsUnavailable
		inspectCalls, killCalls := 0, 0
		probes := stopProcessProbes{
			list: func(string) []homeProcess { return []homeProcess{listed} },
			inspect: func(int) (stopProcessSnapshot, error) {
				inspectCalls++
				return unsupported, nil
			},
			home: func(int, string) (bool, error) { return true, nil },
			kill: func(int, syscall.Signal) error { killCalls++; return nil },
		}
		_, err := stopHomeProcessesWithinWithProbes(home, 40*time.Millisecond, 0, newFakeStopClock().on(probes))
		if err == nil || !strings.Contains(err.Error(), "no classifiable arguments") || inspectCalls < 2 || killCalls != 0 {
			t.Fatalf("stop error=%v (inspections=%d signals=%d); unsupported process state/flags must not prove exit or permit signalling", err, inspectCalls, killCalls)
		}
	})
}

func TestStopHomeProcessesRelistsAfterTransientArgvTargetExits(t *testing.T) {
	const home = "/test/home"
	const parentPID = 61010
	const childPID = 61011
	const parentStart = "987660"
	const childStart = "987661"
	parent := homeProcess{
		pid: parentPID, ppid: 1,
		args:      []string{"/usr/bin/env", "-i", "HOME=" + home, "PATH=/bin", "/bin/sh", "-c", "worker"},
		startTime: parentStart, homeMatched: true,
	}
	child := homeProcess{pid: childPID, ppid: parentPID, args: []string{"/bin/child-writer"}, startTime: childStart, homeMatched: true}
	empty := stopProcessSnapshot{startTime: parentStart, state: "R", stateFound: true, flags: 1 << 22, flagsFound: true}
	childLive := stopProcessSnapshot{args: append([]string(nil), child.args...), startTime: childStart, state: "S", stateFound: true, observedAt: time.Now()}
	listCalls, parentInspections, childInspections := 0, 0, 0
	var signals []int
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			switch listCalls {
			case 1:
				return []homeProcess{parent}
			case 2:
				return []homeProcess{child} // spawned under the same HOME before parent exit
			default:
				return nil
			}
		},
		inspect: func(pid int) (stopProcessSnapshot, error) {
			switch pid {
			case parentPID:
				parentInspections++
				if parentInspections == 1 {
					return empty, nil
				}
				return stopProcessSnapshot{gone: true}, nil
			case childPID:
				childInspections++
				if childInspections < 3 {
					return childLive, nil
				}
				return stopProcessSnapshot{gone: true}, nil
			default:
				return stopProcessSnapshot{}, fmt.Errorf("unexpected pid %d", pid)
			}
		},
		home: func(int, string) (bool, error) { return true, nil },
		kill: func(pid int, signal syscall.Signal) error {
			signals = append(signals, pid)
			if signal != syscall.SIGTERM {
				t.Errorf("signal=%v, want SIGTERM", signal)
			}
			return nil
		},
	}

	stopped, err := stopHomeProcessesWithinWithProbes(home, 500*time.Millisecond, 0, newFakeStopClock().on(probes))
	if err != nil || len(stopped) != 1 || stopped[0] != child.String() || len(signals) != 1 || signals[0] != childPID || listCalls != 3 || parentInspections != 2 || childInspections < 3 {
		t.Fatalf("stop=%v, %v (lists=%d parent-inspections=%d child-inspections=%d signals=%v); retry-time parent exit must force a fresh census that stops and confirms the spawned same-HOME child",
			stopped, err, listCalls, parentInspections, childInspections, signals)
	}
}

func TestStopHomeProcessesRetainsRefreshedExitProof(t *testing.T) {
	const home = "/test/home"
	const pid = 61012
	const startTime = "987662"
	listed := homeProcess{pid: pid, ppid: 1, args: []string{"/bin/worker"}, startTime: startTime, homeMatched: true}
	initialEmpty := stopProcessSnapshot{startTime: startTime, state: "R", stateFound: true, flags: 1 << 22, flagsFound: true}
	fullExitProof := func(start string) stopProcessSnapshot {
		s := exitingStopSnapshot(start)
		s.observedAt = time.Now()
		return s
	}
	tests := []struct {
		name          string
		bound         time.Duration
		snapshot      func() stopProcessSnapshot
		home          func(int) (bool, error)
		goneAfterExit bool
		wantErr       string
		wantInspectAt int
	}{
		{
			name:     "refreshed complete proof waits through explicit gone",
			bound:    500 * time.Millisecond,
			snapshot: func() stopProcessSnapshot { return fullExitProof(startTime) },
			home: func(call int) (bool, error) {
				if call == 1 {
					return true, nil
				}
				return false, errHomeEnvironmentCleared
			},
			goneAfterExit: true,
			wantInspectAt: 3,
		},
		{
			name:     "retained proof stays within original bound",
			bound:    80 * time.Millisecond,
			snapshot: func() stopProcessSnapshot { return fullExitProof(startTime) },
			home: func(call int) (bool, error) {
				if call == 1 {
					return true, nil
				}
				return false, errHomeEnvironmentCleared
			},
			wantErr:       "exiting process identity",
			wantInspectAt: 3,
		},
		{
			name:  "refreshed proof without PF_EXITING is rejected",
			bound: 40 * time.Millisecond,
			snapshot: func() stopProcessSnapshot {
				s := fullExitProof(startTime)
				s.flags = 0
				return s
			},
			home: func(call int) (bool, error) {
				if call == 1 {
					return true, nil
				}
				return false, errHomeEnvironmentCleared
			},
			wantErr: "HOME ownership",
		},
		{
			name:     "refreshed proof with reused birth is rejected",
			bound:    40 * time.Millisecond,
			snapshot: func() stopProcessSnapshot { return fullExitProof("replacement") },
			home:     func(int) (bool, error) { return true, nil },
			wantErr:  "different process",
		},
		{
			name:     "refreshed proof with foreign HOME is rejected",
			bound:    40 * time.Millisecond,
			snapshot: func() stopProcessSnapshot { return fullExitProof(startTime) },
			home: func(call int) (bool, error) {
				if call == 1 {
					return true, nil
				}
				return false, errHomeOwnershipChanged
			},
			wantErr: "HOME ownership",
		},
		{
			name:     "refreshed proof with unreadable HOME is rejected",
			bound:    40 * time.Millisecond,
			snapshot: func() stopProcessSnapshot { return fullExitProof(startTime) },
			home: func(call int) (bool, error) {
				if call == 1 {
					return true, nil
				}
				return false, fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EIO)
			},
			wantErr: "HOME ownership",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					if inspectCalls == 1 {
						return initialEmpty, nil
					}
					if tc.goneAfterExit && inspectCalls == tc.wantInspectAt {
						return stopProcessSnapshot{gone: true}, nil
					}
					return tc.snapshot(), nil
				},
				home: func(int, string) (bool, error) {
					homeCalls++
					return tc.home(homeCalls)
				},
				kill: func(int, syscall.Signal) error { killCalls++; return nil },
			}
			fake := newFakeStopClock()
			_, err := stopHomeProcessesWithinWithProbes(home, tc.bound, 0, fake.on(probes))
			if tc.wantErr == "" {
				if err != nil || killCalls != 0 || inspectCalls < tc.wantInspectAt || homeCalls < 2 {
					t.Fatalf("stop error=%v (lists=%d inspections=%d HOME=%d signals=%d); refreshed complete proof must be retained without signalling until gone",
						err, listCalls, inspectCalls, homeCalls, killCalls)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || killCalls != 0 || inspectCalls < 2 {
				t.Fatalf("stop error=%v (lists=%d inspections=%d HOME=%d signals=%d); incomplete/reused/foreign/unreadable refreshed proof must remain fail-closed",
					err, listCalls, inspectCalls, homeCalls, killCalls)
			}
			elapsed := fake.elapsed()
			if strings.Contains(tc.name, "original bound") && (elapsed < tc.bound || elapsed > time.Second) {
				t.Fatalf("retained identity returned after %s outside original bound %s..1s", elapsed, tc.bound)
			}
		})
	}
}

func TestStopHomeProcessesRevalidatesBeforeSignalling(t *testing.T) {
	const home = "/test/home"
	base := homeProcess{pid: 27182, ppid: 1, args: []string{"/bin/worker"}, startTime: "417"}
	cases := []struct {
		name             string
		listed           homeProcess
		inspect          func(int) (stopProcessSnapshot, error)
		killErr          error
		wantErr          bool
		wantSignal       bool
		zeroBound        bool
		wantInspectCalls int
	}{
		{
			name:    "gone after empty-argv listing",
			listed:  homeProcess{pid: base.pid, ppid: base.ppid, startTime: base.startTime},
			inspect: func(int) (stopProcessSnapshot, error) { return stopProcessSnapshot{gone: true}, nil },
		},
		{
			name:   "known scratch remover now has empty live argv",
			listed: homeProcess{pid: base.pid, ppid: base.ppid, args: []string{"yolo", "internal", "scratch-rm"}, startTime: base.startTime},
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{startTime: base.startTime}, nil
			},
			wantErr:          true,
			zeroBound:        true,
			wantInspectCalls: 1,
		},
		{
			name:   "expired bound with live scratch remover",
			listed: homeProcess{pid: base.pid, ppid: base.ppid, args: []string{"yolo", "internal", "scratch-rm"}, startTime: base.startTime},
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: []string{"yolo", "internal", "scratch-rm"}, startTime: base.startTime}, nil
			},
			wantErr:   true,
			zeroBound: true,
		},
		{
			name:    "empty argv while still live",
			listed:  homeProcess{pid: base.pid, ppid: base.ppid, startTime: base.startTime},
			inspect: func(int) (stopProcessSnapshot, error) { return stopProcessSnapshot{startTime: base.startTime}, nil },
			wantErr: true,
		},
		{
			name:   "gone at final signal validation",
			listed: base,
			inspect: func(call int) (stopProcessSnapshot, error) {
				if call == 1 {
					return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
				}
				return stopProcessSnapshot{gone: true}, nil
			},
		},
		{
			name:   "empty argv at final signal validation",
			listed: base,
			inspect: func(call int) (stopProcessSnapshot, error) {
				if call == 1 {
					return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
				}
				return stopProcessSnapshot{startTime: base.startTime}, nil
			},
			wantErr: true,
		},
		{
			name:    "unreadable live identity",
			listed:  base,
			inspect: func(int) (stopProcessSnapshot, error) { return stopProcessSnapshot{}, errors.New("permission denied") },
			wantErr: true,
		},
		{
			name:   "pid reused",
			listed: base,
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: []string{"/bin/other"}, startTime: "418"}, nil
			},
			wantErr: true,
		},
		{
			name:   "signal permission error",
			listed: base,
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
			},
			killErr:    syscall.EPERM,
			wantErr:    true,
			wantSignal: true,
		},
		{
			name:   "gone at signal delivery",
			listed: base,
			inspect: func(int) (stopProcessSnapshot, error) {
				return stopProcessSnapshot{args: base.args, startTime: base.startTime}, nil
			},
			killErr:    syscall.ESRCH,
			wantSignal: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listCalls, inspectCalls, killCalls := 0, 0, 0
			probes := stopProcessProbes{
				list: func(string) []homeProcess {
					listCalls++
					if listCalls == 1 {
						return []homeProcess{tc.listed}
					}
					return nil
				},
				inspect: func(int) (stopProcessSnapshot, error) {
					inspectCalls++
					return tc.inspect(inspectCalls)
				},
				kill: func(int, syscall.Signal) error {
					killCalls++
					return tc.killErr
				},
			}
			bound := time.Second
			if tc.zeroBound {
				bound = 0
			}
			stopped, err := stopHomeProcessesWithinWithProbes(home, bound, 0, newFakeStopClock().on(probes))
			if (err != nil) != tc.wantErr {
				t.Fatalf("stop error = %v, wantErr %v", err, tc.wantErr)
			}
			if (killCalls > 0) != tc.wantSignal {
				t.Errorf("signal attempts = %d, wantSignal %v", killCalls, tc.wantSignal)
			}
			if tc.wantInspectCalls > 0 && inspectCalls != tc.wantInspectCalls {
				t.Errorf("inspection calls = %d, want %d (reject current argv during listing refresh)", inspectCalls, tc.wantInspectCalls)
			}
			if len(stopped) != 0 {
				t.Errorf("reported stopped %v, want none", stopped)
			}
		})
	}
}

// A process spawned WHILE the stop runs is stopped too, since the stop repeats until a listing is
// empty: this stand-in scheduler starts a worker as it winds down, detached, as a real one can.
func TestStopHomeProcessesStopsWhatIsSpawnedDuringTheStop(t *testing.T) {
	home := t.TempDir()
	pidDir := t.TempDir()
	pidFile := filepath.Join(pidDir, "late.pid")
	readyFile := filepath.Join(pidDir, "scheduler-ready")
	scheduler := startStandIn(t, home,
		[]string{"LATE_PID=" + pidFile, "READY_FILE=" + readyFile, "WORKER=" + standInScript},
		"sh", `trap '(sh -c "$WORKER" internal background-advance </dev/null >/dev/null 2>&1 & echo $! > "$LATE_PID"); kill $!; exit 143' TERM; : > "$READY_FILE"; sleep 600 & wait`,
		"internal", "preparation-scheduler")
	t.Cleanup(func() {
		stopStandIn(scheduler)
		if raw, err := os.ReadFile(pidFile); err == nil {
			late, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
			stopStandIn(late)
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(readyFile); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatalf("stat scheduler readiness marker: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stand-in scheduler did not install its stop handler within 10s")
		}
		time.Sleep(time.Millisecond)
	}

	stopped, err := stopHomeProcessesWithin(home, 30*time.Second, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the stand-in scheduler spawned no worker as it wound down (%v); stopped %v", err, stopped)
	}
	late, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	want := []string{
		fmt.Sprintf("pid %d (internal preparation-scheduler)", scheduler),
		fmt.Sprintf("pid %d (internal background-advance)", late),
	}
	// Each stand-in runs `sleep 600 &` as a child that carries the same HOME. Whether the census
	// lists that sleep before the stand-in's own TERM trap kills it is a race, and stopping it is
	// correct either way (it is under the home), so the pin is on the stand-ins, not on sleeps.
	var named []string
	for _, s := range stopped {
		if !strings.HasSuffix(s, " (sleep)") {
			named = append(named, s)
		}
	}
	if fmt.Sprint(named) != fmt.Sprint(want) {
		t.Errorf("stopped = %v, want %v (plus any sleep children)", stopped, want)
	}
	if !processGone(late) {
		t.Errorf("the worker spawned during the stop (pid %d) outlived it", late)
	}
	if left := homeProcesses(home); len(left) > 0 {
		t.Errorf("the stop returned with processes still under the home: %v", left)
	}
}

// THE CALL SITE, BY BEHAVIOR: a runCommand launch's cleanup stops a preparation worker left
// running under the launch's HOME, holding no lock. The launch is `yolo --version`, since what is
// pinned is the harness's stop and not the spawn. Delete the stopHomeProcesses call from
// awaitDetachedWriters and the stand-in outlives the subtest.
func TestALaunchesCleanupStopsItsHomesPreparationWorkers(t *testing.T) {
	requireJail(t)
	ws := t.TempDir()
	worker := startStandIn(t, os.Getenv("HOME"), nil, "sh", standInScript,
		"internal", "background-advance", "--shared-demand")
	t.Run("launch", func(t *testing.T) {
		if res := runYoloCLI(t, ws, "--version"); res.rc != 0 {
			t.Fatalf("yolo --version: rc=%d\n%s", res.rc, res.combined())
		}
	})
	if !processGone(worker) {
		t.Error("a preparation worker running under the launch's HOME outlived the launch's " +
			"cleanup: awaitDetachedWriters no longer calls stopHomeProcesses")
	}
}

// A process whose HOME was unreadable and which is caught exiting reads with an empty argv for a
// moment; the re-observation waits for it within the stop bound instead of failing at once (CI
// run 41144239138, TestPinnedNpmProgramInstallsTheDeclaredVersion's cleanup).
func TestStopHomeProcessesWaitsOutAnEmptyArgvUnderUncertainHOME(t *testing.T) {
	const home = "/test/home"
	const startTime = "876560"
	listed := homeProcess{
		pid: 5160, ppid: 1, args: []string{"/bin/worker"}, startTime: startTime,
		homeErr: fmt.Errorf("%w: %w", errHomeObservationUnknown, syscall.EACCES),
	}
	inspectCalls, killCalls := 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			if inspectCalls >= 3 {
				return nil
			}
			return []homeProcess{listed}
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			if inspectCalls >= 3 {
				return stopProcessSnapshot{gone: true}, nil
			}
			return stopProcessSnapshot{startTime: startTime}, nil
		},
		home: func(int, string) (bool, error) { return true, nil },
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}
	stopped, err := stopHomeProcessesWithinWithProbes(home, 2*time.Second, 0, newFakeStopClock().on(probes))
	if err != nil || len(stopped) != 0 || killCalls != 0 || inspectCalls < 3 {
		t.Fatalf("stop=%v, %v (inspections=%d signals=%d); want the exiting process waited out, unsignalled", stopped, err, inspectCalls, killCalls)
	}
}

// A previously classified HOME-owned process may read with both argv and its environment empty
// while exiting. The same identity is observed once more until disappearance, and is never signalled.
func TestStopHomeProcessesWaitsForOwnedEmptyArgvWithClearedHOMEToDisappear(t *testing.T) {
	const home = "/test/home"
	const pid = 5162
	const startTime = "876562"
	cleared := fmt.Errorf("%w: process environment was cleared", errHomeEnvironmentCleared)
	listed := homeProcess{
		pid: pid, ppid: 1, args: []string{"/bin/worker"}, startTime: startTime, homeMatched: true,
	}
	liveEmpty := stopProcessSnapshot{
		startTime: startTime, state: "R", stateFound: true, flagsFound: true,
		lateStartTime: startTime, lateStartTimeFound: true,
	}
	listCalls, inspectCalls, homeCalls, killCalls := 0, 0, 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess {
			listCalls++
			if listCalls == 1 {
				return []homeProcess{listed}
			}
			return nil
		},
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			if inspectCalls == 1 {
				return liveEmpty, nil
			}
			return stopProcessSnapshot{gone: true}, nil
		},
		home: func(int, string) (bool, error) {
			homeCalls++
			return false, cleared
		},
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}
	stopped, err := stopHomeProcessesWithinWithProbes(home, time.Second, 0, probes)
	if err != nil || len(stopped) != 0 || killCalls != 0 {
		t.Fatalf("stop=%v, err=%v, signals=%d; want successful unsignalled wait for disappearance", stopped, err, killCalls)
	}
	if listCalls < 2 || inspectCalls != 2 || homeCalls != 1 {
		t.Fatalf("censuses=%d inspections=%d HOME observations=%d; want one owned empty-argv observation, then disappearance and a fresh census", listCalls, inspectCalls, homeCalls)
	}
}

// A target classified with arguments that reads none at the moment of signalling is watched, not
// signalled, until it is gone, within the deadline (CI run 41149159622); one that stays argumentless
// past it is still an error ("empty argv at final signal validation").
func TestSignalStopTargetWaitsOutAnArgumentlessExitingTarget(t *testing.T) {
	const startTime = "876561"
	p := homeProcess{pid: 5161, ppid: 1, args: []string{"podman"}, startTime: startTime, homeMatched: true}
	inspectCalls, killCalls := 0, 0
	probes := stopProcessProbes{
		list: func(string) []homeProcess { return []homeProcess{p} },
		inspect: func(int) (stopProcessSnapshot, error) {
			inspectCalls++
			if inspectCalls >= 3 {
				return stopProcessSnapshot{gone: true}, nil
			}
			return stopProcessSnapshot{startTime: startTime}, nil
		},
		home: func(int, string) (bool, error) { return true, nil },
		kill: func(int, syscall.Signal) error { killCalls++; return nil },
	}
	sent, err := signalStopTarget("/test/home", p, syscall.SIGTERM, time.Now().Add(2*time.Second), probes)
	if sent || err != nil || killCalls != 0 || inspectCalls < 3 {
		t.Fatalf("signal=%v, %v (inspections=%d signals=%d); want the exiting target waited out, unsignalled", sent, err, inspectCalls, killCalls)
	}
}
