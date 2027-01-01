package run

// keeper.go is the KEEPER: one small background process per running container jail, spawned by the
// fresh launch before any host service or the container exists, that owns the jail's host services
// and the jail's life, and ends itself once the last session or the container is gone
// (docs/reference/jail-keeper.md, The container keeper). The term is the design's
// (§1.1). Its verb is `yolo internal daemon jail-keeper`, a hidden self-exec subcommand of yolo as
// every host daemon is; the CLI wires it (internal/cli/internal.go).
//
// # Its life
//
//  1. Its first acts: the descriptors it inherited are marked close-on-exec, it moves into a systemd
//     scope of its own where there is one, it takes the jail's LIVENESS LOCK, and it writes the
//     owner-PID file naming itself and its START RECORD (keeperstate.go).
//  2. It refuses a plan it cannot run as disclosed: another build's, a pack set it resolves
//     differently, or one that would start a daemon the launch did not name (checkPlan).
//  3. It starts what the launch disclosed, today's code in today's order: the port forwards, the
//     loophole services and the launch check, the credential view, then the container's main
//     process, whose output it relays to the launch until pid 1's boot is done (keeperframe.go).
//     The ports the launch reserved for the jail's daemons are held until just before that main
//     process (NC-D70).
//     It releases the launch lock the launch handed it once the container is seen running, or, when
//     it ends the jail before ready, once its stop is done (JL-D73).
//  4. It ends on one of three observations, never on a timer (JL-D17): before ready, the launch's
//     lifeline closing or a start that failed; its exclusive take of the SESSION LOCK, which is zero
//     sessions; or the container ending some other way. A SIGTERM or SIGINT ends the jail in order,
//     as the third does (JL-D24). Each runs today's teardown chain (teardownAfterExit) after the stop.
//
// # What it is not
//
// Not a supervisor of the jail: nothing restarts it (JL-D18), and the one thing it restarts is a
// host daemon it spawned that dies mid-session, bounded, through startExternalService's own
// supervision (OQ-HD5, HD-D25 in docs/reference/host-daemon-ownership.md); a port forward or the
// cgroup delegate it started is not restarted. Not a housekeeper: it
// cleans up only what its own jail made (JL-D23); the housekeeping slot stays in the launch
// (JL-D10). And no terminal: its stdio is /dev/null, its output crosses the progress pipe until
// ready and is its log's after, and a SIGHUP, which only a `kill` can send a process with no
// controlling terminal, is ignored.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/launchservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpsignin"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// KeeperVerb is the keeper's member name in the `yolo internal daemon` group.
const KeeperVerb = "jail-keeper"

// KeeperSeams are what the CLI wires into a keeper, as it wires them into a launch: the E3 config
// capture lives in internal/cli, which imports this package. Its warnings go to warn, which is the
// keeper's log: a keeper's stderr is /dev/null.
type KeeperSeams struct {
	CaptureOnTerminate func(workspace, home, runtime string, warn func(string))
	// lifelineGone, when set, runs once the keeper has seen its lifeline end (keeper.lifelineGone
	// closed): a test's in-process keeper uses it to know the keeper has, so what it then asserts
	// about the keeper's end before ready does not race the goroutine that reads the lifeline. The CLI
	// never sets it.
	lifelineGone func()
}

// The keeper's inherited descriptors: exec.Cmd.ExtraFiles puts the first at 3.
const (
	keeperProgressFD = 3
	keeperLifelineFD = 4
	keeperLockFD     = 5
)

// keeperArgv is the keeper's command line; "yolo" is replaced by the launch's pinned yolo at the spawn.
// withLock says the spawn hands it the launch lock as fd 5, and reserved is how many reserved
// ports it hands it after that, one `--reserved-fd` each (keeperspawn.go's startKeeper).
func keeperArgv(planPath string, withLock bool, reserved int) []string {
	argv := []string{"yolo", "internal", "daemon", KeeperVerb, "--plan", planPath,
		"--progress-fd", strconv.Itoa(keeperProgressFD), "--lifeline-fd", strconv.Itoa(keeperLifelineFD)}
	next := keeperLockFD
	if withLock {
		argv = append(argv, "--lock-fd", strconv.Itoa(keeperLockFD))
		next++
	}
	for i := 0; i < reserved; i++ {
		argv = append(argv, "--reserved-fd", strconv.Itoa(next+i))
	}
	return argv
}

// KeeperMain is `yolo internal daemon jail-keeper --plan <file> --progress-fd 3 --lifeline-fd 4
// [--lock-fd 5] [--reserved-fd <n>]...`. Its caller is a fresh container launch (keeperspawn.go),
// never a person.
func KeeperMain(args []string, seams KeeperSeams) int {
	planPath := ""
	fds := map[string]int{}
	var reservedFDs []int
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--plan" && i+1 < len(args):
			planPath = args[i+1]
			i++
		case (a == "--progress-fd" || a == "--lifeline-fd" || a == "--lock-fd" || a == "--reserved-fd") && i+1 < len(args):
			fd, err := strconv.Atoi(args[i+1])
			if err != nil || fd < 3 {
				fmt.Fprintf(os.Stderr, "yolo internal daemon %s: bad %s %q\n", KeeperVerb, a, args[i+1])
				return 2
			}
			if a == "--reserved-fd" {
				reservedFDs = append(reservedFDs, fd)
			} else {
				fds[a] = fd
			}
			i++
		default:
			fmt.Fprintf(os.Stderr, "yolo internal daemon %s: unexpected argument %q\n", KeeperVerb, a)
			return 2
		}
	}
	// A refused argv adopts nothing: an *os.File made for a descriptor this process may not own
	// would close it from its finalizer at some later collection.
	if planPath == "" {
		fmt.Fprintf(os.Stderr, "usage: yolo internal daemon %s --plan <file> --progress-fd <n> --lifeline-fd <n> [--lock-fd <n>] [--reserved-fd <n>]...\n", KeeperVerb)
		return 2
	}
	// FIRST: no child the keeper starts may hold what it inherited (JL-D29). A Go child receives
	// ExtraFiles without close-on-exec, by convention, so socat, the fronted daemons, the runtime
	// client and the scratch remover would otherwise each keep the pipe and the lock alive.
	for _, fd := range fds {
		syscall.CloseOnExec(fd)
	}
	for _, fd := range reservedFDs {
		syscall.CloseOnExec(fd)
	}
	file := func(flag, name string) *os.File {
		if fd, ok := fds[flag]; ok {
			return os.NewFile(uintptr(fd), name)
		}
		return nil
	}
	progress := file("--progress-fd", "keeper-progress")
	lifeline := file("--lifeline-fd", "keeper-lifeline")
	lock := file("--lock-fd", "keeper-launch-lock")
	var reserved []*os.File
	for _, fd := range reservedFDs {
		reserved = append(reserved, os.NewFile(uintptr(fd), "keeper-reserved-port"))
	}
	// SIGHUP and SIGPIPE are received and dropped, SIGINT and SIGTERM end the jail in order: through
	// signal.Notify and never signal.Ignore, whose SIG_IGN every child would inherit (JL-D24, JL-D29).
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGPIPE, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	readPlanStart := time.Now()
	plan, err := readKeeperPlan(planPath)
	readPlanDur := time.Since(readPlanStart)
	if err != nil {
		if progress != nil {
			_ = writeFrame(progress, frameStderr, []byte("yolo could not start this jail's background yolo process: "+err.Error()+". Launch again.\n"))
		}
		return 2
	}
	k := newKeeper(plan, seams, progress, lifeline, lock, signals)
	k.reserved = reserved
	k.o.RecordPreCollector("keeper.read_plan", readPlanDur)
	rc := k.run()
	packload.ReleaseEmbedded()
	return rc
}

// runKeeper runs one keeper to its end. reserved is the jail's reserved ports the launch handed
// over (keeper.releaseReservedPorts). tune, when non-nil, adjusts the keeper's Options once they
// are built: a unit test's fakes, never a production caller.
func runKeeper(plan *keeperPlan, seams KeeperSeams, progress, lifeline, lock *os.File, reserved []*os.File,
	signals <-chan os.Signal, tune func(*Options)) int {
	k := newKeeper(plan, seams, progress, lifeline, lock, signals)
	k.reserved = reserved
	if tune != nil {
		tune(k.o)
	}
	return k.run()
}

// keeper is one keeper's state.
type keeper struct {
	o          *Options
	plan       *keeperPlan
	sink       *keeperSink
	stopResult string // what endJail's stop answered, for confirmGone's give-up summary
	// containerEnded is the channel watchContainer returned once the keeper armed it after ready. It
	// is closed only when the container is confirmed ended (CBT-D15); nil when never armed.
	containerEnded <-chan struct{}
	// goneProbe is the runtime's proven-absent answer confirmGone ends on, handed to the teardown
	// chain so it does not ask again (CBT-D6). The zero value is "not probed".
	goneProbe          containerProbeResult
	harvestFailed      bool
	teardownComplete   bool
	selectedMCPStopped bool

	progress   *os.File
	launchLock *os.File
	// reserved is the jail's RESERVED PORTS (internal/launchservice's reserve.go; NC-D70): the
	// sockets the launch bound to the ports it composed the jail's daemons' clients with, held
	// here while this keeper fronts the host services, each on a port-0 listener the kernel could
	// otherwise hand one of those ports, and closed just before the container starts.
	reserved     []*os.File
	reservedOnce sync.Once
	lockOnce     sync.Once
	// lockMu guards lockKept and lockReleased: the keeper has begun ending its jail before ready,
	// so the launch lock stays held through its stop (keepLaunchLockThroughTheStop), or has already
	// released it once the container was seen running (releaseLaunchLockAtRunning, JL-D90).
	lockMu       sync.Mutex
	lockKept     bool
	lockReleased bool
	signals      <-chan os.Signal
	// lifelineGone closes when the launch's lifeline reads EOF: the launch is gone.
	lifelineGone chan struct{}
	// launchLeftBeforeReady is set when the starting launch's lifeline ended after launch-lock
	// release while another session held the session lock (or the count could not be read; JL-D90).
	// The keeper continues booting for the waiting session(s), watches the session lock during
	// beforeReady (drained), and marks unbegun provisioning abandoned at ready.
	launchLeftBeforeReady bool
	drained               <-chan struct{}
	watchSessionsStarted  bool

	pid      int
	scope    string
	liveness *os.File
	mu       sync.Mutex
	sessions *os.File // the session lock, held exclusively once the keeper drained
	// key is what this keeper holds (keeperKey): its jail's name at a container backend, and the
	// workspace's container name with the notch appended at macos-user. Every file of the keeper's
	// state is named by it.
	key string
	// launched are the doorways and launch-owned services a keeper at macos-user started
	// (holdKey, below), in start order, for its watch and its teardown.
	launched []launchedHeld

	socat   []*forwardProc
	handles []loopholeDaemon
	// live is the doorway a running jail's brokers are started and stopped through, and control the
	// socket it is asked over (keeperlive.go, keepercontrol.go); both nil where there is none.
	live                    *keeperLive
	control                 *keeperControl
	jm                      *jailMain
	createSpan              *perf.Span
	runtimeSpan             *perf.Span
	pid1Span                *perf.Span
	callbackRunCmd          []string
	callbackPreserveRuntime bool
	running                 chan struct{} // closed once the container was seen running, or the wait gave up
	// ending closes at the keeper's last act, so a watch still looking at the runtime stops.
	ending     chan struct{}
	endingOnce sync.Once
	// jailLeft is a container the keeper's stop did not end: the keeper leaves it UNKEPT, its
	// owner-PID file and start record in place, rather than a container nothing owns (endJail).
	jailLeft bool
	// vanished is a container the runtime lost under the keeper (keepervanish.go): its wait failed
	// and the runtime then listed no container of the name. startedAt is when the keeper was built,
	// the bound of "since the jail started" before its start record exists.
	vanished  atomic.Bool
	startedAt time.Time

	// THE RECORD OF WHAT WENT DOWN (keeperwatch.go, JL-D19). recMu guards the three: record is the
	// start record as written, which a death rewrites with its Down list grown; recorded says the
	// keeper holds its jail's name, so the record is its to write; stopping is the keeper's own
	// teardown begun, after which no service's end is a death.
	recMu    sync.Mutex
	record   keeperRecord
	recorded bool
	stopping bool
	// systemdDown is set when a SIGTERM ended the keeper during systemd session shutdown: no
	// runtime CLI call may follow it, the client-exit watch included (endJailOnSystemdShutdown).
	systemdDown bool
}

// newKeeper builds a keeper and its Options from a plan.
func newKeeper(plan *keeperPlan, seams KeeperSeams, progress, lifeline, lock *os.File,
	signals <-chan os.Signal) *keeper {
	k := &keeper{plan: plan, progress: progress, launchLock: lock, signals: signals,
		lifelineGone: make(chan struct{}), running: make(chan struct{}), ending: make(chan struct{}),
		key: keeperKey(plan.Cname, plan.Notch), startedAt: time.Now()}
	k.sink = &keeperSink{}
	if progress != nil {
		k.sink.pipe = progress
	}
	if lifeline != nil {
		go func() {
			_, _ = io.Copy(io.Discard, lifeline)
			_ = lifeline.Close()
			close(k.lifelineGone)
			if seams.lifelineGone != nil {
				seams.lifelineGone()
			}
		}()
	}
	k.o = keeperOptions(plan, seams, k.sink)
	return k
}

// keeperOptions is a fresh Options built from the plan: the keeper's own, and one more for each host
// broker it starts after the container is up (keeperlivespawn.go), whose approvals differ and whose
// spawn state must not be shared with the keeper's.
func keeperOptions(plan *keeperPlan, seams KeeperSeams, sink *keeperSink) *Options {
	o := NewDefaultOptions()
	o.Workspace = plan.Workspace
	o.accessLaunchID = plan.LaunchID
	o.Network = plan.Network
	o.orbStackPodman = plan.OrbStack
	o.MacosUserMode = plan.MacosUserMode
	o.Color = plan.Color
	color := plan.Color
	o.IsTTYStdout = func() bool { return color }
	o.IsTTYStderr = func() bool { return false }
	// The launcher's stream color (streamColor), not this keeper's own stderr, which is a pipe:
	// its lines are relayed to the launcher's terminal.
	o.streamTTY = func() bool { return color }
	recording := plan.PerfRecording
	o.PerfLoggingConfig = func() bool { return recording }
	// THE PLAN'S GATE ALONE decides recording: the ambient YOLO_TIMING/YOLO_VERBOSE of the
	// keeper's own environment never turn the legacy log or the trace on.
	o.recordingPinned, o.recordingPin = true, recording
	if capture := seams.CaptureOnTerminate; capture != nil {
		o.CaptureOnTerminate = func(workspace, home, rt string) {
			capture(workspace, home, rt, func(msg string) { sink.logf("Warning: %s", msg) })
		}
	}
	o.Stdout = keeperStream{sink, frameStdout}
	o.Stderr = keeperStream{sink, frameStderr}
	fillDefaults(&o)
	o.runtime = plan.Runtime
	o.SetupName = plan.Setup
	o.keeperJailName = plan.Cname
	// The home the launch bound (keeperPlan.Home), for the config capture at teardown; one that is
	// none of the workspace's homes is dropped, and homeDir answers as for a launch.
	if paths.IsWorkspaceHomeState(plan.Workspace, plan.Home) {
		o.homeState = plan.Home
	}
	o.approvedScopes = plan.ApprovedScopes
	o.approvedDefaultRoots = plan.ApprovedDefaultRoots
	o.callBrokerCells = cloneCallBrokerCells(plan.CallBrokerCells)
	o.callBrokerDelivered = cloneDeliveredAsks(plan.CallBrokerDelivered)
	o.approvedHTTPBindings = cloneHTTPBindings(plan.ApprovedHTTPBindings)
	o.privateClientEntrypoints = slices.Clone(plan.PrivateClientEntrypoints)
	o.approvedGrants = plan.ApprovedGrants
	o.approvedRemotes = plan.ApprovedRemotes
	o.approvedLoopholeGrants = plan.ApprovedLoopholeGrants
	o.readWithoutScope = plan.ReadWithoutScope
	// The keeper starts daemons before spawning the jail. The launch already assembled
	// every bind in RunCmd; endpoint environment pairs are the only later insertion.
	// Use that actual argv, not a declaration-only projection, for the producer gate.
	o.launchInputMountArgv = append([]string(nil), plan.RunCmd...)
	if plan.LaunchInputMCP != nil {
		o.launchInputMCP = *plan.LaunchInputMCP
		if plan.LaunchInputMCP.SignIn != nil {
			o.mcpCallbackGeneration = plan.LaunchInputMCP.SignIn.CallbackGeneration
		}
	}
	o.launchInputAllowlists = cloneLaunchInputAllowlists(plan.LaunchInputAllowlists)
	o.mcpCallbackLeases = append([]mcpsignin.CallbackLease(nil), plan.CallbackLeases...)
	o.settingsPrepared = plan.SettingsPrepared
	o.settingsFrozen = plan.Settings
	for _, name := range plan.UnstartedDaemons {
		o.unstartedDaemons = append(o.unstartedDaemons, packload.ProfileServedDaemon{Name: name})
	}
	o.packTree, o.packTreeHeld = plan.PackTree, plan.PackTree != ""
	if len(plan.ScratchVolumes) > 0 {
		o.scratchVolumes = plan.ScratchVolumes
		o.scratchRemovalOnce = &sync.Once{}
	}
	// THE LAUNCH'S SEAL (seal.go, FP-D15): the keeper's Options carry it as the launch's did, so a
	// gate the keeper runs reads the one flag every other crossing site reads. plannedLoopholeNames is
	// one: a sealed keeper plans no host service, and so refuses a plan naming one (checkPlan).
	o.Sealed = plan.Sealed
	o.keeperMode = true
	// The pin the launch resolved: this keeper's own later self-execs run it off Linux, after a stat
	// check (selfExecArgv); on Linux they keep its own inode. A plan with none execs nothing by path.
	if plan.Pin.Path != "" {
		pin := plan.Pin
		o.helperPin = &pin
	}
	// What a held service's supervision names: the fresh launch's command (macosUserCommandName).
	o.keeperCommand = plan.Command
	return &o
}

// releaseLaunchLock lets the launch lock the launch handed over go: once the container is seen
// running, as the launch released it before there was a keeper, or before any unwind, whose
// guarded cleanups take it non-blocking (JL-D31).
func (k *keeper) releaseLaunchLock() {
	k.lockOnce.Do(func() { releaseLock(k.launchLock) })
}

// releaseLaunchLockAtRunning is the start's release, once the container is seen running
// (awaitRunning): a keeper already ending its jail before ready keeps the lock instead, for its stop.
func (k *keeper) releaseLaunchLockAtRunning() {
	k.lockMu.Lock()
	defer k.lockMu.Unlock()
	if !k.lockKept {
		k.releaseLaunchLock()
		k.lockReleased = true
	}
}

// keepLaunchLockThroughTheStop is a keeper beginning to end its jail before ready: from here the
// launch lock it still holds goes only once its stop and the existence probe after it are done
// (endJail), before the teardown chain whose guarded cleanups take it non-blocking (JL-D31). A second launch of the
// workspace queued on it then finds no container, and waits for this keeper (JL-D28), instead of
// finding the container it is about to stop running, attaching to it, and failing as the stop lands.
// It reports whether releaseLaunchLockAtRunning already released the lock (JL-D90).
func (k *keeper) keepLaunchLockThroughTheStop() (released bool) {
	k.lockMu.Lock()
	defer k.lockMu.Unlock()
	if k.lockReleased {
		return true
	}
	k.lockKept = true
	return false
}

// releaseReservedPorts closes the jail's reserved ports, so the container's daemons can bind
// them: once every listener of the keeper's own is bound, immediately before the container's main
// process, or at any end before that. Once.
func (k *keeper) releaseReservedPorts() {
	k.reservedOnce.Do(func() {
		for _, f := range k.reserved {
			_ = f.Close()
		}
	})
}

// run is the keeper's life. Its status matters only before ready, when the launch reads it: after
// ready nothing waits on the keeper's exit but the lock its death frees.
func (k *keeper) run() int {
	o, p := k.o, k.plan
	// Every end before the container's start lets the jail's reserved ports go too.
	defer k.releaseReservedPorts()
	k.pid = o.Getpid()
	// THE KEEPER'S TRACE LIFETIME closes on every return below: this defer is registered before
	// any init or later defer, so it runs last, after the real cleanup (invocationtrace.go).
	o.InvocationScope = NewInvocationScope()
	defer o.InvocationScope.Finalize()
	o.initPerf(p.Cname)
	o.initKeeperTrace(p)
	o.recordKeeperPreCollectorSpans()
	sp := o.Perf.Span("keeper.move_into_scope")
	scope, line := o.moveKeeperIntoScope(p.Cname, p.ResourceGroupSlice)
	sp.End()
	k.scope = scope

	sp = o.Perf.Span("keeper.await_liveness_lock")
	live, err := awaitLivenessLock(k.stateKey(), keeperLivenessWait)
	sp.End()
	if err != nil {
		o.pr(o.Stderr).printf("[bold red]Refusing to start the jail: the previous jail named %s is still "+
			"shutting down (%v). Run %s, then launch again.[/bold red]",
			k.stateKey(), err, stopRemedy(p.Runtime, p.Cname))
		return k.unwindUnstarted(1)
	}
	k.liveness = live
	defer releaseLock(live)
	if p.Runtime == "macos-user" {
		defer func() {
			for _, cmd := range macosuser.LiveDirsRemoveCommands(p.Cname, p.LaunchID, "") {
				for _, path := range cmd[2:] {
					if err := os.RemoveAll(path); err != nil {
						o.pr(o.Stderr).printf("[yellow]Could not remove %s: %v. Run yolo stop and remove it before relaunching.[/yellow]", path, err)
					}
				}
			}
			forgetLivePackTree(p.Cname, o.packTree)
		}()
		if o.packTree != "" {
			if err := writeLivePackTree(p.Cname, o.packTree); err != nil {
				o.pr(o.Stderr).printf("Cannot record the booted pack tree: %v. Run yolo again.", err)
				return k.unwindUnstarted(1)
			}
			writeLiveLaunchID(p.Cname, p.LaunchID)
		}
	}

	// THE LOG, only now that this keeper holds the name: opening sets the last one aside, and a
	// keeper that refused above could have met a live one, whose log its last session may be
	// streaming.
	sp = o.Perf.Span("keeper.open_log")
	if f, err := openKeeperLog(k.stateKey()); err == nil {
		k.sink.setLog(f)
	}
	sp.End()
	// The log's first line says which build this keeper is (PH-D9): its stdio is /dev/null, so
	// internaldaemon.Run leaves the start line to the keeper.
	k.sink.logOnlyf("%s", strings.TrimSuffix(helperpin.StartLine(time.Now(), KeeperVerb), "\n"))
	k.sink.logOnlyf("%s", line)
	// The owners folder holds the owner-PID file and the start record below, so it is made once
	// here. The owner-PID file is still written before the start record.
	mkErr := os.MkdirAll(ownerPIDDir(), 0o755)
	// The owner-PID file names a CONTAINER's owner, which the orphan reaper reads; a key at
	// macos-user has no container, and its record alone says who holds it.
	if p.Notch == "" {
		sp = o.Perf.Span("keeper.write_owner_pid")
		if mkErr == nil {
			o.putOwnerPID(p.Cname)
		}
		sp.End()
	}
	sp = o.Perf.Span("keeper.stamp_state_identity")
	stateIdentity := k.stampStateIdentity()
	sp.End()
	k.recMu.Lock()
	k.record = keeperRecord{PID: k.pid, Birth: keeperProcessBirth(k.pid), Started: time.Now(),
		Workspace: p.Workspace, Runtime: p.Runtime, LaunchID: p.LaunchID, Home: p.Home, Skeleton: p.Skeleton, PackTree: p.PackTree,
		ScratchVolumes: p.ScratchVolumes, ForwardDir: p.ForwardDir, SocketsDir: p.SocketsDir,
		Scope: k.scope, Log: keeperLogPath(k.stateKey()), MCPTeardownKnown: true,
		MCPTeardownRequired: p.MCPTeardownID != "", MCPTeardownID: p.MCPTeardownID,
		// What the jail is launched with, names only, for every attach to read (ES-D33).
		Grant: p.Grant, PrivateClients: privateClientBins(p.PrivateClientEntrypoints),
		// The identity stamp, before the container exists (keeperrescue.go).
		StateIdentity: stateIdentity}
	if p.Notch != "" {
		k.record.Contract, k.record.Notch, k.record.Build = keeperRosterContract, p.Notch, p.Build
	}
	sp = o.Perf.Span("keeper.write_start_record")
	err = mkErr
	if err == nil {
		err = writeKeeperStartRecord(k.stateKey(), k.record)
	}
	sp.End()
	k.recorded = err == nil
	k.recMu.Unlock()
	if err != nil {
		k.sink.logf("The background yolo process could not write its start record (%v). If it exits, the jail's last session cannot clean up everything it started.", err)
	}
	// A selected producer may never run without a durable current start record:
	// an earlier known-off record would otherwise admit an attach with no outcome ID.
	// A checked private client the attach could not see is an attach that would run its ordinary
	// launcher: without a durable start record naming it, the jail does not start.
	if len(p.PrivateClientEntrypoints) > 0 && err != nil {
		o.pr(o.Stderr).printf("[bold red]Refusing to start the jail: yolo could not record its private HTTP clients for later sessions (%s). Check that you own yolo's state folder and that the disk has space, then launch again.[/bold red]", richtext.Escape(err.Error()))
		return k.unwindUnstarted(1)
	}
	if p.MCPTeardownID != "" && (k.record.Birth == "" || err != nil ||
		p.Notch == "" && !keeperRecordOwnerMatches(p.Cname, k.record)) {
		reason := "the kernel process birth or owner claim is unavailable"
		if err != nil {
			reason = err.Error()
		}
		o.pr(o.Stderr).printf("[bold red]Refusing to start the selected MCP services: yolo cannot verify the start record of the background yolo process (%s). Check that you own yolo's state folder, then launch this jail again. If it still fails, run %s first.[/bold red]", reason, stopRemedy(p.Runtime, p.Cname))
		return k.unwindUnstarted(1)
	}
	k.sink.event(frameStarted, strconv.Itoa(k.pid))

	sp = o.Perf.Span("keeper.check_plan")
	cfg, loopholeSet, _, err := k.checkPlanWithSet()
	sp.End()
	if err != nil {
		o.pr(o.Stderr).printf("[bold red]Refusing this launch's plan: %v.[/bold red]", err)
		return k.unwindUnstarted(1)
	}

	// THE HOST SERVICES, before the container, in today's order (run.go's fresh path until now).
	if len(p.Forwards) > 0 && p.ForwardDir != "" {
		sp := o.Perf.Span("launch.start_port_forwarding")
		k.socat = o.startPortForwards(p.Forwards, p.Cname, p.ForwardDir)
		sp.End()
	}
	// HD-D4'S PER-WORKSPACE SPAWN GUARD, held by a macos-user keeper while it starts the
	// workspace's host services (hostdaemonperjail.go): the keeper's arrival lock serializes the
	// workspace's own macos-user sessions, but `yolo host` of the same workspace starts host
	// services of its own (HostDoorways.Start) and writes the same settings file, so both take the
	// guard. A guard the keeper cannot take refuses the launch before any service starts.
	//
	// The guard is the PROJECT's, keyed by runtime.FromWorkspace as `yolo host` keys it, not by
	// this jail's setup-qualified name (named-setups-plan.md SUP-D39): the settings file both
	// write is not per setup, so two setups' starts must still meet at one guard.
	var guard *workspaceLock
	if p.Notch != "" && !p.Sealed {
		project := yoloruntime.FromWorkspace(p.Workspace)
		sp := o.Perf.Span("keeper.take_host_daemon_spawn_guard")
		g, gerr := o.takeHostDaemonSpawnGuard(project)
		sp.End()
		if gerr != nil {
			o.pr(o.Stderr).print(hostDaemonSpawnGuardRefusal(project, gerr))
			return k.unwindUnstarted(1)
		}
		guard = g
	}
	// THE LIVE BROKER DOORWAY, before any host service (keeperlivespawn.go).
	k.openLiveBrokers()
	var refused *servicesRefusal
	if !p.Sealed { // the seal starts no loophole and registers no credential view (seal.go, FP-D15)
		sp := o.Perf.Span("launch.start_loopholes")
		o.pinnedLoopholeSet = &loopholeSet
		k.handles, refused = o.startPlannedLoopholes(p.Cname, p.Runtime, cfg, p.Payload)
		o.pinnedLoopholeSet = nil
		sp.End()
		o.registerClaudeCredentialView(p.Runtime, p.Cname, cfg)
		if refused == nil && p.LaunchID != "" && (p.Runtime == "podman" || p.Runtime == "macos-user") {
			liveDir := paths.LiveProgramsDir(p.Cname, p.LaunchID)
			liveFilesDir := paths.LiveFilesDir(p.Cname, p.LaunchID)
			packTreeDir := o.packTree
			if p.Runtime == "macos-user" {
				liveDir = macosuser.StagedLiveProgramsDir(p.Cname, p.LaunchID, "")
				liveFilesDir = macosuser.StagedLiveFilesDir(p.Cname, p.LaunchID, "")
				_ = macosuser.EnsureLiveProgramsDir(liveDir)
				_ = macosuser.EnsureLiveFilesDir(liveFilesDir)
			}
			if info, err := os.Stat(liveDir); err == nil && info.IsDir() {
				if h, ok := o.startPackUpgradeDoorway(p.Cname, p.Runtime, cfg, o.packUpgradeSocketsDir(p.Runtime, p.SocketsDir), liveDir, liveFilesDir, packTreeDir); ok {
					k.handles = append(k.handles, h)
				}
			}
		}
	}
	if guard != nil {
		guard.Close()
	}
	// A HOST SERVICE'S STARTUP REFUSAL REFUSES THE LAUNCH, before the container. An older yolo's
	// machine-wide copy no longer does: the launch check names it in one line and the launch goes
	// on (launchcheck.go). The unwind closes this jail's fronts. A key at macos-user is refused the
	// same way, before it holds anything.
	if refused != nil {
		lead := "Refusing this launch"
		if p.Notch != "" {
			lead = "Refusing the macos-user launch"
		}
		o.pr(o.Stderr).print(refused.markup(lead))
		return k.unwindUnstarted(1)
	}
	// A KEY AT macos-user HOLDS NO CONTAINER (§9.9): from here it opens the doorways and starts the
	// launch-owned services, writes its roster, and holds them all until the key's last session
	// leaves (holdKey, below).
	if p.Notch != "" {
		return k.holdKey(cfg)
	}
	// Each of them is watched from here on: one that ends while the jail is up is recorded, for the
	// sessions in it and the arrivals after (keeperwatch.go, JL-D19).
	k.watchServices()

	// THE JAIL'S PORTS GO FREE HERE, and no earlier (NC-D70): every listener of the keeper's own is
	// bound, so none can be handed a port the jail's daemons were composed at, and the container
	// those daemons boot in starts next.
	k.releaseReservedPorts()

	// A LAUNCH ALREADY ENDED STARTS NO CONTAINER. A Ctrl-C right after "keeper: started" closes the
	// lifeline while the host services above start; a container spawned anyway would only be
	// stopped again, by a stop that can come before the runtime has made it.
	if rc, ended := k.endedBeforeTheContainer(); ended {
		return k.unwindUnstarted(rc)
	}

	// THE CONTAINER. The launch's argv, with the services' endpoint pairs inserted before the image,
	// exactly where the fresh path used to insert them.
	runCmd := insertHostServiceEnv(append([]string{}, p.RunCmd...), p.ImageRef, k.handles)
	// EVERY CHECKED PRIVATE CLIENT IS BOUND, or no container starts: without its binding the jail's
	// ordinary launcher would run it (the private route never falls back).
	bindErr := o.uncommittedPrivateClients()
	if bindErr == nil {
		runCmd, bindErr = o.insertPrivateClientEnv(runCmd, p.ImageRef)
	}
	if bindErr != nil {
		o.pr(o.Stderr).printf("[bold red]Refusing to start jail: %s. Repair what the refusal above names, then rerun yolo to reprepare its private HTTP clients.[/bold red]", richtext.Escape(bindErr.Error()))
		return k.unwindUnstarted(1)
	}
	if err := o.checkSpawnLaunchInputMounts(runCmd); err != nil {
		o.pr(o.Stderr).printf("[bold red]Refusing to start jail: %s. Remove the overlapping mount and retry.[/bold red]", err)
		return k.unwindUnstarted(1)
	}
	// THE TRACE CARRIER, last: the keeper's actual joined lifetime context (or the explicit empty one)
	// at the final image position, after every mutation above, and so in the argv a callback retry
	// starts again (traceenv.go).
	runCmd = o.withTraceEnv(runCmd, p.ImageRef, o.keeperLifetimeContext())
	k.callbackRunCmd = runCmd
	k.createSpan = o.Perf.Span("container.create")
	k.runtimeSpan = o.Perf.Span("container.runtime_start")
	// Every exit ends the PID-1 span too; a span's end is once-only, so a ready or ended path that
	// already ended it is unaffected.
	defer func() { k.endCreateSpan(); k.endPid1Span() }()
	jm, err := k.startMCPCallbackAttempt(runCmd)
	if err != nil {
		if !k.retryMCPCallbackFailure(callbackBindConflicts(err.Error(), p.CallbackLeases), "start") {
			k.endCreateSpan()
			reportRuntimeStartError(o.pr(o.Stderr), p.Runtime, err)
			return k.unwindUnstarted(1)
		}
	} else {
		k.jm = jm
		go k.awaitRunning(jm, k.running, len(p.CallbackLeases) > 0)
	}
	k.runtimeSpan.End()
	k.pid1Span = o.Perf.Span("container.pid1_ready")
	o.Perf.Mark("jail_main.spawned")
	k.sink.event(frameSpawned, "")

	// BEFORE READY: the launch's death, a refused boot, or a signal.
	for {
		ready, rc, ended := k.beforeReady()
		if ended {
			k.endPid1Span()
			k.endCreateSpan()
			return rc
		}
		if ready {
			k.endPid1Span()
			k.endCreateSpan()
			k.confirmMCPCallbackPublications()
			break
		}
	}
	select {
	case <-k.running:
	case <-time.After(keeperRunningWait):
	}
	if k.launchLeftBeforeReady {
		k.abandonUnbegunProvisioning()
	}
	k.sink.logOnlyf("The background yolo process (pid %d) keeps %s running until its last session quits.", k.pid, p.Cname)
	mirror, _ := paths.OpenExistingWorkspaceLogFile(p.Workspace, LaunchLogName, os.O_WRONLY|os.O_APPEND, 0)
	var mirrorW io.Writer
	if mirror != nil {
		defer mirror.Close()
		mirrorW = mirror
	}
	// READY, the relay's end and the mirror's start in one hold of the sink's lock, the frame
	// carrying the log's length: the first session's quit replays the log from there, so a line
	// logged after the frame (a host service that dies now) reaches that terminal once (JL-D78).
	k.sink.sayReady(mirrorW)

	// AFTER READY: the three ways in (§9.5).
	drained := k.startWatchSessions()
	ended := k.watchContainer()
	k.containerEnded = ended
	for {
		select {
		case <-drained:
			k.sink.logf("The last session of %s quit. Ending the jail.", p.Cname)
			jailhistory.AppendBestEffort(p.Workspace, jailhistory.Event{
				Launch:  readLiveLaunchID(p.Cname),
				By:      jailhistory.SideHost,
				Kind:    jailhistory.KindJailEnded,
				EndedBy: "keeper",
				Reason:  lastSessionLeftReason,
			})
			k.endJail(lastSessionLeftReason, true)
			return k.finish(0, nil)
		case <-ended:
			k.explainUnrecordedEnd()
			k.sink.logf("%s ended. Shutting down its host services.", p.Cname)
			jailhistory.AppendBestEffort(p.Workspace, jailhistory.Event{
				Launch:  readLiveLaunchID(p.Cname),
				By:      jailhistory.SideHost,
				Kind:    jailhistory.KindJailEnded,
				EndedBy: "container",
				Reason:  "container ended",
			})
			k.endJail("", false)
			return k.finish(0, drained)
		case s := <-k.signals:
			if s == syscall.SIGHUP || s == syscall.SIGPIPE {
				continue
			}
			if s == syscall.SIGTERM && o.systemdSessionShuttingDown() {
				k.sink.logf("Received %v during systemd session shutdown. Stopping host services without calling %s.", s, p.Runtime)
				o.lingerFinalSample("final (keeper signalled)")
				k.endJailOnSystemdShutdown()
				return k.finish(128+int(s.(syscall.Signal)), nil)
			}
			k.sink.logf("Received %v. Ending %s in order.", s, p.Cname)
			jailhistory.AppendBestEffort(p.Workspace, jailhistory.Event{
				Launch:  readLiveLaunchID(p.Cname),
				By:      jailhistory.SideHost,
				Kind:    jailhistory.KindJailEnded,
				EndedBy: "signal",
				Reason:  keeperSignalledReason(k.pid),
			})
			// The Window A probe's last word before anything here can be what hangs, as the fresh
			// launch's terminate arm took it while it held the main process's client.
			o.lingerFinalSample("final (keeper signalled)")
			k.endJail(keeperSignalledReason(k.pid), true)
			return k.finish(128+int(s.(syscall.Signal)), drained)
		}
	}
}

// keeperLivenessWait bounds a new keeper's wait for its liveness lock (awaitLivenessLock).
var keeperLivenessWait = 2 * time.Second

// awaitLivenessLock is a new keeper's take of its liveness lock, which waits out a hold of an
// instant, up to bound. A probe's instant can no longer be met (holdLivenessLock's gate), but a
// reaper's take can be let go at once (the orphan reap finding its owner alive, lifecycle.go), and
// an older yolo's probe or the orphan sweep takes the lock without the gate. The fresh launch that spawned this keeper found no
// keeper under the launch lock and handed that lock over, so no keeper can have started for the name
// since, and a hold met here is one of those instants. A take that failed at once refused the launch
// as though the previous jail's keeper were still running. A hold that outlasts the bound is still
// refused (errKeeperAlive): two launches with no launch lock between them (holdLaunchLock's
// warning) can each spawn one.
func awaitLivenessLock(cname string, bound time.Duration) (*os.File, error) {
	deadline := time.Now().Add(bound)
	for {
		f, err := holdLivenessLock(cname)
		if !errors.Is(err, errKeeperAlive) || !time.Now().Before(deadline) {
			return f, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// keeperRunningWait bounds the ready path's wait for awaitRunning, which is itself bounded.
var keeperRunningWait = 30 * time.Second

// keeperStartSettleWait bounds how long a keeper ending its jail before ready waits for the container
// its main process's client is starting to come up (awaitStartSettled). A var so a test need not
// wait it out.
var keeperStartSettleWait = 30 * time.Second

// beforeReady is one turn of the wait before ready: ready once pid 1's boot is done, or ended, with
// the status the launch reads, once the keeper has ended the jail. Neither is a turn that dropped a
// SIGHUP or a SIGPIPE, or a turn where the starting launch left after launch-lock release while
// another session held the session lock (JL-D90).
func (k *keeper) beforeReady() (ready bool, rc int, ended bool) {
	o, p, jm := k.o, k.plan, k.jm
	lifeline := k.lifelineGone
	if k.launchLeftBeforeReady {
		lifeline = nil
	}
	select {
	case <-jm.ready:
		return true, 0, false
	case <-jm.exited:
		if jm.awaitReady() {
			return true, 0, false
		}
		<-k.running // settle this attempt's observer before replacing it
		if jm.startup != nil && k.retryMCPCallbackFailure(jm.startup.conflicts(p.CallbackLeases), "before-ready") {
			return false, 0, false
		}
		// A main process whose client exits first never booted: a refusal, or a runtime that would
		// not start it. Its status is the launch's, as the container's always was.
		select {
		case <-k.running:
		case <-time.After(keeperRunningWait):
		}
		k.releaseLaunchLock()
		// And a container still running under a client that died (killed, or a Mac's remote client
		// that lost its machine) is the keeper's to stop, as it stops whatever else it started
		// (§9.5 item 1): its hold never ends by itself. A refused boot's container went with it, so
		// that ordinary case stops nothing; one the runtime cannot answer for is stopped anyway.
		id, known := o.probeRunningContainer(p.Cname, p.Runtime, trackingProbeTimeout)
		k.endJail(bootClientGoneReason(k.pid), !known || id != "")
		return false, k.finish(jm.exitCode, k.drained), true
	case <-lifeline:
		released := k.keepLaunchLockThroughTheStop()
		if k.launchLock != nil && !released {
			o.pr(o.Stderr).printf("The launch that started %s exited before its jail was ready. Ending the jail.", p.Cname)
			k.awaitStartSettled()
			k.endJail(launchGoneReason(k.pid), true)
			return false, k.finish(1, nil), true
		}
		// The launch lock was already released (or never held), so another tab may have joined and
		// taken the session lock (JL-D90). Probe with LOCK_EX|LOCK_NB: if free, hold it through the
		// stop so concurrent arrivals see drain; if held shared or unopenable (JL-P3), keep booting
		// for the waiting session(s) and watch the session lock.
		if lock, ok := tryExclusiveSessionLock(p.Cname); ok {
			k.mu.Lock()
			k.sessions = lock.f
			k.mu.Unlock()
			o.pr(o.Stderr).printf("The launch that started %s exited before its jail was ready. Ending the jail.", p.Cname)
			k.awaitStartSettled()
			k.endJail(launchGoneReason(k.pid), true)
			return false, k.finish(1, nil), true
		}
		k.launchLeftBeforeReady = true
		if f, err := openSessionLock(p.Cname); err != nil {
			k.sink.logf("The launch that started %s exited before its jail was ready, and yolo could not read the session count (%v). Continuing.", p.Cname, err)
		} else {
			_ = f.Close()
			k.sink.logf("The launch that started %s exited before its jail was ready. Continuing for its other sessions.", p.Cname)
		}
		k.startWatchSessions()
		return false, 0, false
	case <-k.drained:
		k.sink.logf("The last session of %s quit before its jail was ready. Ending the jail.", p.Cname)
		k.awaitStartSettled()
		k.endJail(lastSessionLeftReason, true)
		return false, k.finish(0, nil), true
	case s := <-k.signals:
		if s == syscall.SIGHUP || s == syscall.SIGPIPE {
			return false, 0, false
		}
		if s == syscall.SIGTERM && o.systemdSessionShuttingDown() {
			k.sink.logf("Received %v during systemd session shutdown. Stopping host services without calling %s.", s, p.Runtime)
			k.endJailOnSystemdShutdown()
			return false, k.finish(128+int(s.(syscall.Signal)), nil), true
		}
		k.keepLaunchLockThroughTheStop()
		k.awaitStartSettled()
		k.endJail(keeperSignalledReason(k.pid), true)
		return false, k.finish(128+int(s.(syscall.Signal)), k.drained), true
	}
}

// endedBeforeTheContainer reports whether the jail ended before its container was started: the
// launch's lifeline is closed, or the keeper was sent a signal that ends its jail. It says so and
// gives the status the keeper ends with, which is what beforeReady would have. It never waits, and
// drops a SIGHUP or a SIGPIPE as every other turn does.
func (k *keeper) endedBeforeTheContainer() (int, bool) {
	o, p := k.o, k.plan
	for {
		select {
		case <-k.lifelineGone:
			o.pr(o.Stderr).printf("The launch that started %s exited before its container started. "+
				"Ending its host services.", p.Cname)
			return 1, true
		case s := <-k.signals:
			if s == syscall.SIGHUP || s == syscall.SIGPIPE {
				continue
			}
			o.pr(o.Stderr).printf("Received %v before %s's container started. Ending its host services.", s, p.Cname)
			return 128 + int(s.(syscall.Signal)), true
		default:
			return 0, false
		}
	}
}

// keeperClientKillWait bounds awaitStartSettled's wait for a client it killed to be reaped.
const keeperClientKillWait = 5 * time.Second

// awaitStartSettled is a keeper ending its jail before ready while the main process's client may
// still be starting the container. It waits until the container is seen running, which the stop
// after it then ends, or until the client has exited, after which the runtime makes nothing more.
// A stop sent sooner could come before the runtime had made the container: it found nothing, the
// existence probe after it said no container, and the container the runtime finished starting a
// moment later ran on with no keeper and no record of one. Past keeperStartSettleWait the keeper
// ends the client itself, so the stop and the probe answer for a start that can no longer change.
func (k *keeper) awaitStartSettled() {
	o, p, jm := k.o, k.plan, k.jm
	deadline := time.Now().Add(keeperStartSettleWait)
	for {
		select {
		case <-jm.exited:
			return
		default:
		}
		if id, known := o.probeRunningContainer(p.Cname, p.Runtime, trackingProbeTimeout); known && id != "" {
			return
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-jm.exited:
			return
		case <-time.After(restartPollInterval):
		}
	}
	k.sink.logf("%s did not come up within %s of its start. Ending its runtime client before the stop.",
		p.Cname, keeperStartSettleWait)
	_ = jm.cmd.Process.Kill()
	select {
	case <-jm.exited:
	case <-time.After(keeperClientKillWait):
	}
}

// checkPlan refuses a plan this keeper cannot run as the launch disclosed it (JL-D20, JL-D35,
// JL-D68): one of another build, whose pack tree resolves to another pack set here, that would
// start a daemon the launch did not name, or that names one this keeper would not start. It
// resolves the packs itself, from the launch's staged tree, and points the process-wide loophole
// records at them, which is where the loophole set the spawn walks reads.
func (k *keeper) checkPlan() (*jsonx.OrderedMap, error) {
	cfg, _, _, err := k.checkPlanWithSet()
	return cfg, err
}

func (k *keeper) checkPlanWithSet() (*jsonx.OrderedMap, loopholes.Set, func(string) bool, error) {
	o, p := k.o, k.plan
	if p.Build != keeperBuildStamp() {
		return nil, loopholes.Set{}, nil, fmt.Errorf("the launch was made by yolo %s, and the background yolo process is yolo %s", p.Build, keeperBuildStamp())
	}
	spDecode := o.Perf.Span("keeper.check_plan.decode_config")
	cfg, err := p.config()
	spDecode.End()
	if err != nil {
		return nil, loopholes.Set{}, nil, err
	}
	if p.PackTree != "" {
		spTree := o.Perf.Span("keeper.check_plan.load_pack_tree")
		err := k.adoptPlanPackTree()
		spTree.End()
		if err != nil {
			return nil, loopholes.Set{}, nil, err
		}
	}
	// A SEALED PLAN HOLDS THE CONTAINER AND NOTHING ELSE (FP-D15): the keeper plans no service for it
	// (plannedLoopholeNames under the seal), and a forward is a host service's reach (FP-D11).
	if p.Sealed && len(p.Forwards) > 0 {
		return nil, loopholes.Set{}, nil, fmt.Errorf("it is sealed, and forwards %d host %s into the jail", len(p.Forwards),
			plural(len(p.Forwards), "port", "ports"))
	}
	spVerify := o.Perf.Span("keeper.check_plan.verify_services")
	planned, set, allow := o.plannedLoopholeSet(p.Runtime, cfg)
	for _, name := range planned {
		if !slices.Contains(p.Services, name) {
			spVerify.End()
			return nil, loopholes.Set{}, nil, fmt.Errorf("it would start the host service %q, which the launch did not disclose", name)
		}
	}
	// EXACTLY THAT PLAN, the other way round too: a service the launch disclosed and this keeper
	// would not start is a terminal told something runs that never does, and a keeper whose packs
	// did not resolve as the launch's did (adoptKeeperPackRecords above) would otherwise start a
	// jail short of every pack's services and say nothing.
	for _, name := range p.Services {
		if !slices.Contains(planned, name) {
			spVerify.End()
			return nil, loopholes.Set{}, nil, fmt.Errorf("the launch disclosed the host service %q, which the background yolo process would not start", name)
		}
	}
	spVerify.End()
	return cfg, set, allow, nil
}

// awaitRunning is the fresh path's onStarted, in the keeper: it waits (bounded) for the container to
// be seen running, releases the launch lock, tells the launch, and arms the Window A probe on the
// main process's client, which is this process's child now (JL-D62).
func (k *keeper) awaitRunning(jm *jailMain, running chan struct{}, optional bool) {
	o, p := k.o, k.plan
	defer close(running)
	ctrID := ""
	for i := 0; i < lockReleasePollAttempts; i++ {
		if id, known := o.probeRunningContainer(p.Cname, p.Runtime, attachProbeTimeout); known && id != "" {
			ctrID = id
			break
		}
		select {
		case <-jm.exited:
			i = lockReleasePollAttempts
		case <-time.After(time.Duration(lockReleasePollIntervalSeconds * float64(time.Second))):
		}
	}
	if ctrID == "" && optional {
		return // failed optional attempt retains the launch lock for safe retry
	}
	k.releaseLaunchLockAtRunning()
	k.sink.event(frameRunning, "")
	o.startLingerProbe(p.Runtime, p.Cname, ctrID, jm.cmd.Process)
}

// startWatchSessions starts watchSessions at most once and returns the shared drained channel
// (nil when uncounted or unopenable). Reusing the channel lets beforeReady watch for an early
// drain under JL-D90 without ever spawning a second session-lock waiter after ready.
func (k *keeper) startWatchSessions() <-chan struct{} {
	if !k.watchSessionsStarted {
		k.watchSessionsStarted = true
		k.drained = k.watchSessions()
	}
	return k.drained
}

// abandonProvisioningTimeout bounds the keeper's one-shot exec telling the jail that the starting
// launch left before ready while another session was waiting (JL-D90).
const abandonProvisioningTimeout = 5 * time.Second

// abandonProvisioningCmd is the exec that marks the first session's provisioning abandoned without
// running a boot pass (entrypoint.AbandonProvisioningArg, JL-D90).
func abandonProvisioningCmd(rt, cname string) []string {
	argv := append([]string{rt, "exec"}, yoloruntime.DetachKeysArgs(rt)...)
	return append(argv, cname, JailEntrypointPath, entrypoint.AbandonProvisioningArg)
}

// abandonUnbegunProvisioning tells the jail that the starting launch left before ready so a
// waiting tab takes over provisioning at once instead of waiting claimWaitLimit (JL-D90).
// Best-effort: failure or timeout is logged and claimWaitLimit remains the fallback.
func (k *keeper) abandonUnbegunProvisioning() {
	o, p := k.o, k.plan
	res := o.Exec(abandonProvisioningCmd(p.Runtime, p.Cname), "", nil, abandonProvisioningTimeout)
	if !res.Ran || res.Timeout || res.RC != 0 {
		k.sink.logf("yolo could not mark the unfinished setup of %s as abandoned (%s), so waiting sessions wait until their own timeout.",
			p.Cname, describeExec("exec", res))
	}
}

// watchSessions blocks, on its own goroutine, on the session lock taken exclusively, and closes the
// returned channel once it holds it: zero sessions. A lock it cannot open is never zero (JL-D3,
// JL-P3): the channel is nil, which never fires, and the jail ends only when its container does.
func (k *keeper) watchSessions() <-chan struct{} {
	// What the keeper ends with when the count cannot say: its container at a container backend, and
	// at macos-user, which has none, only `yolo stop` or a signal.
	endsWith := "this jail ends only when its container does"
	if k.plan.Notch != "" {
		endsWith = "this workspace's macOS sandbox host services end only when the background yolo process receives a signal"
	}
	if k.plan.Uncounted {
		k.sink.logf("The launch that started %s could not register its first session, so yolo cannot tell when the last session quits. %s. Run %s to end it.",
			k.stateKey(), capitalize(endsWith), stopRemedy(k.plan.Runtime, k.plan.Cname))
		return nil
	}
	f, err := openSessionLock(k.stateKey())
	if err != nil {
		k.sink.logf("yolo cannot open the session lock (%v), so %s. Run `yolo stop` to end it.", err, endsWith)
		return nil
	}
	drained := make(chan struct{})
	go func() {
		for {
			// A BLOCKING TAKE INTERRUPTED BY A SIGNAL (EINTR) IS RETRIED, not read as a lock that
			// cannot be taken: read as a failure it left this goroutine with `drained` never closed,
			// so the keeper could never end its jail on the count again for the jail's whole life
			// (JL-P3, JL-D3). Any other error keeps the cautious behavior: no drain, the jail ends
			// only when its container does.
			err := flockSyscall(int(f.Fd()), syscall.LOCK_EX)
			if err == nil {
				break
			}
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			k.sink.logf("yolo cannot take the session lock (%v), so %s.", err, endsWith)
			_ = f.Close()
			return
		}
		k.mu.Lock()
		k.sessions = f
		k.mu.Unlock()
		close(drained)
	}()
	return drained
}

// watchContainer closes the returned channel once the container has ended some other way: on podman
// `podman wait` answered, or failed with the runtime then listing no container of the name
// (keepervanish.go), or the main process's client exited and the runtime then says no container
// of the name runs, whichever comes first (§9.5 item 3: "It confirms with the same probe").
//
// THE CLIENT'S EXIT IS NOT THE CONTAINER'S END. The container is conmon's, not the client's: a client
// that was killed, or a Mac's remote client that lost its podman machine, exits while the container
// runs on with sessions in it. Read as the end, it had the keeper take the jail's host services down
// under those sessions and then leave, with the jail's records gone, so the container, whose main
// process is a hold that never ends by itself, ran on with no owner and was entered by the next
// arrival with no word of why. So the exit is confirmed by a bounded probe, and a probe that finds
// the container still running, or cannot say ("could not ask" is never "gone", JL-P3), leaves the
// keeper holding: it logs that once and looks again every keeperClientGonePoll, since the one
// observation that needed no poll is gone with the client.
func (k *keeper) watchContainer() <-chan struct{} {
	p := k.plan
	ended := make(chan struct{})
	var once sync.Once
	done := func() { once.Do(func() { close(ended) }) }
	go func() {
		<-k.jm.exited
		k.awaitNotRunning(done)
	}()
	if p.Runtime == "podman" { // parity: HonoredBy — Apple Container has no wait verb; its client's exit and the running probe above are its observation (keepervanish.go)
		// A wait that answers is the container's exit; one that fails on a container the runtime
		// no longer lists is the jail lost under its keeper (keepervanish.go).
		go k.awaitPodmanWait(done)
	}
	return ended
}

// keeperClientGonePoll is how often a keeper whose main-process client exited under a running
// container asks the runtime again whether it still runs (watchContainer). A var so a test need not
// wait it out.
var keeperClientGonePoll = 5 * time.Second

// awaitNotRunning is the confirmation of a client's exit: done once a bounded probe answers that no
// container of the name runs, and never while it runs or the runtime cannot say. It returns at the
// keeper's end, whatever it found.
func (k *keeper) awaitNotRunning(done func()) {
	o, p := k.o, k.plan
	said := false
	for {
		// During systemd session shutdown the keeper makes no runtime CLI call after its SIGTERM
		// (endJailOnSystemdShutdown), so the client's exit confirms nothing here.
		k.recMu.Lock()
		down := k.systemdDown
		k.recMu.Unlock()
		if down {
			return
		}
		id, known := o.probeRunningContainer(p.Cname, p.Runtime, trackingProbeTimeout)
		if known && id == "" {
			done()
			return
		}
		if !said {
			said = true
			// The same holders a session's stays-up line names (sessionLockHolders): who is still in
			// the jail at the moment the keeper decides to hold it. Empty when the host cannot name
			// them, which is not "none" (JL-P3).
			facts := sessionLockHolderFacts(p.Cname)
			if known {
				k.sink.logf("The main process's runtime client exited while %s still runs. Keeping the jail and its host services until it ends%s.", p.Cname, facts)
			} else {
				k.sink.logf("The main process's runtime client exited, and %s could not say whether %s still runs. Keeping the jail and its host services, and asking again%s.", p.Runtime, p.Cname, facts)
			}
		}
		select {
		case <-k.ending:
			return
		case <-time.After(keeperClientGonePoll):
		}
	}
}

// endJailOnSystemdShutdown tears down host-only state (port forwards, host services, config
// capture, owner PID) when SIGTERM arrives during systemd user session shutdown, without
// invoking podman/runtime CLI commands. Systemd is already tearing down libcontainer-*.scope
// and podman-pause; calling podman here would spawn a fresh catatonit pause process inside
// the keeper's dying .scope and contend on the podman DB across N concurrent keepers.
func (k *keeper) endJailOnSystemdShutdown() {
	o, p := k.o, k.plan
	k.recMu.Lock()
	k.systemdDown = true
	k.recMu.Unlock()
	k.beginStopping()
	early := o.startEarlyProcessStop(k.socat, p.ForwardDir, k.handles)
	liveDone := k.closeLiveBrokers()
	k.releaseLaunchLock()
	if early != nil {
		k.harvestFailed = early.wait()
	}
	<-liveDone
	o.captureConfigOnTerminate(p.Runtime)
	clearOwnerPIDIf(p.Cname, k.pid)
	k.teardownComplete = true
}

// endJail stops the container when stop is set, recording reason first, confirms it is gone,
// removing a stopped leftover (JL-D9), and runs today's teardown chain.
//
// A CONTAINER ITS STOP DID NOT END is left UNKEPT, never unowned: the chain takes down what the
// keeper runs, and leaves what the container holds (the guarded cleanups back off a container that
// exists), and the keeper puts back the owner-PID file the chain removes and keeps its start record
// (finish). Those two are how every reader tells a jail whose keeper is gone: an arrival is refused
// and pointed at `yolo stop` (JL-D13), its last session or `yolo stop` reaps it (JL-D30), and the
// orphan sweep reaps it once no session is in it (JL-D7). Without them nothing could prove the
// jail's owner dead, and its hold would keep it running for good.
func (k *keeper) endJail(reason string, stop bool) {
	o, p := k.o, k.plan
	// From here every service's end is this keeper's own act (keeperwatch.go).
	k.beginStopping()
	stopping := stop && k.jm != nil && !k.callbackPreserveRuntime
	if stopping {
		// THE RESCUE, while the container still holds the homes' binds: a `.yolo` moved under the
		// running jail leaves them reachable only through it (keeperrescue.go, SD-D13).
		k.rescueIfMoved()
	}
	// THE PROCESS STOP RUNS BESIDE THE CONTAINER'S (CBT-D7): the port forwards and the host services'
	// processes hold no file the container does, so they go down while the runtime stops the jail and
	// confirmGone waits. Everything that needs the container GONE (the sockets dir, tracking, the once
	// pass, the config capture, the scratch removal, Window A) waits for confirmGone below. A jail
	// confirmGone leaves unkept has its processes down already and keeps all the rest (JL-D65).
	early := o.startEarlyProcessStop(k.socat, p.ForwardDir, k.handles)
	liveDone := k.closeLiveBrokers()
	if stopping && k.containerConfirmedEnded() {
		// THE CONTAINER ALREADY ENDED (CBT-D15): there is nothing to stop. It records no stop reason,
		// as the main loop's end by itself does, so explainUnrecordedEnd decides that, and confirmGone
		// still runs below.
		k.sink.logf("%s had already ended, so no stop was run.", p.Cname)
		k.explainUnrecordedEnd()
		stopping = false
	}
	if stopping {
		sp := o.Perf.Span("keeper.stop_jail")
		k.stopResult = describeExec("stop", o.stopJail(p.Cname, p.Runtime, reason))
		sp.End()
	}
	k.jailLeft = k.callbackPreserveRuntime
	if !k.callbackPreserveRuntime {
		k.jailLeft = !k.confirmGone()
	}
	// THE ONE-SIGN-IN TIER'S EXIT PASS (mcpauthboundary.go, ID-19), on a backend whose launch
	// started no broker: the container is gone, so no agent of this jail writes Claude's store
	// any more, and a sign-in made in it is taken over now rather than at the next launch. A
	// jail still there is not ended, so it gets none.
	if !k.jailLeft && onceTierMode(p.Runtime) == onceModeBoundary && o.launchInputMCP.Proven {
		if packs, err := loadPackTree(o.packTree); err == nil {
			o.runOnceBoundary(p.Runtime, p.Cname, onceAtExit, packs)
		} else {
			k.sink.logf("The one-sign-in exit pass did not run, because the pack tree could not be read (%v). The next launch takes any new sign-in over.", err)
		}
	}
	// The launch lock goes before the chain, whose guarded cleanups take it non-blocking (JL-D31): a
	// keeper ending its jail before ready kept it through the stop (keepLaunchLockThroughTheStop).
	k.releaseLaunchLock()
	rc := 0
	if k.jm != nil {
		select {
		case <-k.jm.exited:
			rc = k.jm.exitCode
		default:
		}
	}
	kx := teardownKeeperExtras{early: early, windowABound: keeperWindowAEventsTimeout}
	if !k.jailLeft {
		kx.gone = k.goneProbe
	}
	k.harvestFailed = o.teardownChain(k.socat, p.ForwardDir, k.handles, p.SocketsDir, p.Cname, p.Runtime, p.Skeleton, rc, kx)
	<-liveDone
	if !k.jailLeft {
		k.removeLiveBrokersDir()
	}
	k.teardownComplete = true
	// Only a ready handle returned by the actual spawn, whose final stop and
	// status check both ran, has a final harvest to observe. A planned ID alone
	// survives skipped input preflights and cannot certify an empty teardown.
	for _, h := range k.handles {
		if h.name == selectedMCPHostService && h.startupOutcome.Kind == hostservice.StartupKindReady &&
			h.finalStopObserved != nil && *h.finalStopObserved {
			k.selectedMCPStopped = true
		}
	}
	if k.jailLeft {
		o.writeOwnerPID(p.Cname)
	}
}

// containerConfirmedEnded looks once, without waiting, at the channel watchContainer returned: closed
// means the container is confirmed ended. Open, or never armed, is not confirmation (CBT-D15).
func (k *keeper) containerConfirmedEnded() bool {
	if k.containerEnded == nil {
		return false
	}
	select {
	case <-k.containerEnded:
		return true
	default:
		return false
	}
}

// keeperGoneAttempts bounds confirmGone's wait for the container to be gone, restartPollInterval
// apart. A var so a test need not wait it out.
var keeperGoneAttempts = restartPollAttempts

// keeperGoneFirstDelay is the wait after confirmGone's first look; each next one doubles, up to
// restartPollInterval.
const keeperGoneFirstDelay = 50 * time.Millisecond

// keeperGoneSleep is confirmGone's wait between looks; a var so a test records the backoff instead
// of waiting it out.
var keeperGoneSleep = time.Sleep

// confirmGone waits, bounded, for the tri-state existence probe to answer that no container of the
// name exists, and removes a stopped leftover it finds: a `--rm` removal fails while a headless exec
// was live at the stop (MEASURED in nested podman, §4.4). It never removes a running container. It
// reports whether the container is gone.
//
// THE LEFTOVER GOES THE MOMENT IT IS SEEN STOPPED, BY FORCE (JL-D82). A container still there once
// the runtime says it is not running is one whose removal failed, or is finishing, and waiting
// changes neither. The failure MEASURED in nested podman is an exec session podman still counts as
// live, one whose client was killed while podman was starting it: podman cannot take a handle on
// its process (`openByHandleAt ... operation not permitted`), a plain `rm` fails on that every time,
// and `rm --force` removes the container and still exits 125. So the removal is judged by the
// existence probe, never by its status, and tried once. The keeper used to poll its whole bound
// first, about 16 s that its last session's quit and `yolo stop` stream, then try a plain `rm` and
// leave the jail unkept, its container holding the scratch volumes their detached remover then
// waited a minute for.
func (k *keeper) confirmGone() bool {
	o, p := k.o, k.plan
	forced := false
	var seen goneObservations
	rmResult := ""
	// A fast `--rm` cleanup finishes within tens of milliseconds, so the first looks come quickly
	// (50 ms, 100 ms) and settle at restartPollInterval (CBT-D6). The attempt count still bounds the
	// wait at about keeperGoneAttempts * restartPollInterval.
	delay := keeperGoneFirstDelay
	for i := 0; i < keeperGoneAttempts; i++ {
		// ONE listing answers absent, running, stopped and unknown (CBT-D6): the two `ps` runs this
		// used to make back to back contended for podman's database lock.
		state := o.probeContainerState(p.Cname, p.Runtime, trackingProbeTimeout)
		if state == containerStateAbsent {
			k.goneProbe = containerProbeResult{probed: true, id: "", known: true}
			return true
		}
		seen.add(state.String())
		if !forced && state == containerStateStopped {
			forced = true
			res, gone := o.forceRemoveStoppedContainerResult(p.Cname, p.Runtime)
			rmResult = describeExec("rm --force", res)
			if gone {
				k.sink.logf("Removed the stopped container %s that --rm left behind.", p.Cname)
				k.goneProbe = containerProbeResult{probed: true, id: "", known: true}
				return true
			}
		}
		keeperGoneSleep(min(delay, restartPollInterval))
		delay = min(delay*2, restartPollInterval)
	}
	k.sink.logf("What yolo saw of %s over %d probes: %s", p.Cname, keeperGoneAttempts, seen.String())
	stopSeen, rmSeen := k.stopResult, rmResult
	if stopSeen == "" {
		stopSeen = "stop: not run by the background yolo process"
	}
	if rmSeen == "" {
		rmSeen = "rm --force: not run (the runtime never said the container was stopped)"
	}
	k.sink.logf("The commands yolo ran were: %s, and %s.", stopSeen, rmSeen)
	k.sink.logf("%s is still there after its stop, so yolo leaves it running without a background yolo process. Its host services folder and records stay, and a new session is refused. Run %s to end it.", p.Cname, stopRemedy(p.Runtime, p.Cname))
	return false
}

// keeperSessionsWait bounds the keeper's wait, after the container ended, for the sessions whose
// exec ended to drop their locks. A session still holding on after it is logged and left: its stale
// lock can only keep the next jail up longer, never end it sooner (JL-P3).
var keeperSessionsWait = 30 * time.Second

// finish is the keeper's last act: it takes the session lock exclusively once its sessions have let
// it go, when drained is still pending (JL-D28 (2)), kills a main process client that outlived its
// container (the chain never waits on it, so Window A stays off every terminal), removes the start
// record it wrote, and lets the session lock go. The liveness lock goes last, with run's return.
func (k *keeper) finish(rc int, drained <-chan struct{}) int {
	p := k.plan
	if drained != nil {
		select {
		case <-drained:
		case <-time.After(keeperSessionsWait):
			k.sink.logf("A session of %s still holds the session lock after %s. Leaving it.", p.Cname, keeperSessionsWait)
		}
	}
	k.endingOnce.Do(func() { close(k.ending) })
	if k.jm != nil {
		select {
		case <-k.jm.exited:
		default:
			k.o.Perf.Mark("shutdown.window_a_cut.keeper")
			_ = k.jm.cmd.Process.Kill()
		}
	}
	if !k.jailLeft {
		removeKeeperRecord(k.stateKey(), k.pid)
	}
	if k.harvestFailed {
		k.sink.logf("FINAL_HOST_SERVICE_HARVEST_FAILED: a host service did not confirm its final save. Check the host service failure above, repair its workspace store or lock, then launch again.")
		if rc == 0 {
			rc = 1
		}
	}
	if p.MCPTeardownID != "" {
		// A signal or failed main-process client changes the keeper's exit status,
		// not the observed host-service harvest. Conversely, a still-present (or
		// unobservable) jail may write its credential stores again after teardown:
		// no final success can be certified for that generation.
		outcome := ""
		switch {
		case k.harvestFailed:
			outcome = "failed"
		case k.teardownComplete && !k.jailLeft && k.selectedMCPStopped:
			outcome = "ok"
		}
		if outcome == "" {
			if !k.selectedMCPNeverStarted() {
				k.sink.logf("yolo could not confirm the final save of the selected MCP services. Check their host service log and repair the workspace store or lock before you launch again. If the jail remains, run %s to end it.", stopRemedy(p.Runtime, p.Cname))
			}
		} else if err := writeMCPTeardownOutcomeFor(k.stateKey(), p.MCPTeardownID, outcome, p.Workspace, p.Runtime); err != nil {
			k.sink.logf("yolo could not confirm the shutdown of the selected MCP services (%v). Check the host service state, then launch again.", err)
			if rc == 0 {
				rc = 1
			}
		}
	}
	k.sink.logf("The background yolo process is done.")
	k.mu.Lock()
	releaseLock(k.sessions)
	k.sessions = nil
	k.mu.Unlock()
	return rc
}

// selectedMCPNeverStarted reports whether the selected MCP host service attempted
// startup in this keeper and failed before reaching readiness, so no final save
// could have occurred.
func (k *keeper) selectedMCPNeverStarted() bool {
	if k.o == nil {
		return false
	}
	for _, h := range k.handles {
		if h.name == selectedMCPHostService && h.startupOutcome.Kind == hostservice.StartupKindReady {
			return false
		}
	}
	for _, out := range k.o.startupOutcomes {
		if out.Service == selectedMCPHostService && out.Kind != hostservice.StartupKindReady {
			return true
		}
	}
	return false
}

// unwindUnstarted is a keeper that ends before its container exists: it releases the launch lock,
// stops what it started and removes the records the launch handed it, as the fresh path's
// runtime-not-found branch did (JL-D31: release the lock, then clean up).
func (k *keeper) unwindUnstarted(rc int) int {
	o, p := k.o, k.plan
	if p.Notch != "" {
		return k.unwindKey(rc)
	}
	k.beginStopping()
	<-k.closeLiveBrokers()
	k.removeLiveBrokersDir()
	k.releaseLaunchLock()
	cleanupPortForwarding(k.socat, p.ForwardDir)
	discardUnheldSkeleton(p.Cname, p.Skeleton)
	forgetLivePackTree(p.Cname, p.PackTree)
	discardPackTree(p.Cname, p.PackTree)
	if o.stopLoopholes(k.handles, p.SocketsDir, p.Cname, p.Runtime) && rc == 0 {
		rc = 1
	}
	o.forgetGoneContainer(p.Cname, p.Runtime, p.Skeleton)
	if k.liveness != nil {
		clearOwnerPIDIf(p.Cname, k.pid)
		if k.recorded {
			removeKeeperRecord(k.stateKey(), k.pid)
		}
	}
	return rc
}

// plannedLoopholeNames are the host services a container launch starts, by name, sorted: every
// enabled loophole the backend allows whose host daemon the spawn would run, and the in-process
// cgroup delegate when its record turns it on. The launch discloses them in its keeper line and
// carries them in the plan; the keeper refuses to start one that is not among them (checkPlan). One
// function for both, over the same set the spawn walks (startLoopholesMatching), so they cannot
// disagree except when the two processes' packs do.
//
// NONE UNDER THE SEAL (seal.go, FP-D15), in the launch and in its keeper alike, since both carry the
// launch's Options.Sealed: a fork's build starts no host service, and a sealed plan naming one is
// refused rather than started or silently skipped.
func (o *Options) hostLoopholeSet(cfg *jsonx.OrderedMap) loopholes.Set {
	if o.pinnedLoopholeSet != nil {
		return *o.pinnedLoopholeSet
	}
	return loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).WithPackFreeHTTPProxies(cfg, o.Workspace)
}

func (o *Options) plannedLoopholeNames(rt string, cfg *jsonx.OrderedMap) []string {
	if o.Sealed {
		return nil
	}
	return o.hostServiceNames(rt, cfg)
}

// plannedLoopholeNamesFrom is plannedLoopholeNames given the launch's host service plan
// (hostServiceNames), computed once per launch and handed to its disclosure as well. Sealed, it
// plans none whatever it is handed, as plannedLoopholeNames does.
func (o *Options) plannedLoopholeNamesFrom(starting []string) []string {
	if o.Sealed {
		return nil
	}
	return starting
}

func (o *Options) plannedLoopholeSet(rt string, cfg *jsonx.OrderedMap) ([]string, loopholes.Set, func(string) bool) {
	if o.Sealed {
		return nil, loopholes.Set{}, nil
	}
	set := o.hostLoopholeSet(cfg)
	allow := o.loopholeAllow(rt, cfg)
	return o.hostServiceNamesFrom(set, allow, rt, cfg), set, allow
}

// hostServiceNames is plannedLoopholeNames less the seal: the spawn's own selection by name, over
// the set and backend filter startLoopholes walks. It is what the exec disclosure names
// (discloseLoopholes): a pack's daemon whose loophole is switched off is declared, but not started,
// so the disclosure leaves it out. Seal-blind on purpose, as startLoopholes is, so a disclosure
// can never name less than that spawn starts.
func (o *Options) hostServiceNames(rt string, cfg *jsonx.OrderedMap) []string {
	return o.hostServiceNamesFrom(o.hostLoopholeSet(cfg), o.loopholeAllow(rt, cfg), rt, cfg)
}

func (o *Options) hostServiceNamesFrom(set loopholes.Set, allow func(string) bool, rt string, cfg *jsonx.OrderedMap) []string {
	var names []string
	if allow(paths.BuiltinCgroupLoopholeName) && cgroupDelegateBackend(rt) && o.cgroupDelegateHonored(set) {
		names = append(names, paths.BuiltinCgroupLoopholeName)
	}
	var discovered []*loopholes.Loophole
	for _, lp := range set.Enabled() {
		if allow(lp.Name) && !o.skippedForZeroGrants(lp, rt, cfg) && !skippedForUnsetSettings(lp, cfg) {
			discovered = append(discovered, lp)
		}
	}
	order, _ := hostDaemonOrder(set, discovered, cfg, allow)
	names = append(names, order...)
	sort.Strings(names)
	return slices.Compact(names)
}

// Why the keeper stops a jail, for the sessions it ends (stopreason.go).
const lastSessionLeftReason = "its last session ended"

func keeperSignalledReason(pid int) string {
	return fmt.Sprintf("the yolo process that kept it running (pid %d) received a signal and ended it in order", pid)
}

func bootClientGoneReason(pid int) string {
	return fmt.Sprintf("the runtime client that started it exited before its boot was done, so the yolo process that kept it running (pid %d) ended it", pid)
}

func launchGoneReason(pid int) string {
	return fmt.Sprintf("the launch that started it exited before it was ready, so the yolo process that kept it running (pid %d) ended it", pid)
}

// THE KEEPER AT macos-user (docs/reference/jail-keeper.md JL-D37 to JL-D45).
// One per KEY: the workspace's container name with its notch appended (keeperKey). It holds what
// every macos-user session of the workspace uses outside the sandbox, which the arm used to start
// once per session: the fronts and fronted daemons (run, above, through startPlannedLoopholes, into
// the one host-services dir of the key), the credential view's registration, the doorways and the
// launch-owned services. What runs as the sandbox account stays each session's: a keeper has no
// terminal to authenticate sudo against (JL-D38). It has no container, so it ends on two of §9.5's
// observations: before ready its lifeline's EOF or a failed start, and after ready its exclusive
// take of the key's session lock; a SIGTERM or SIGINT ends it in order (§9.9.6).

// holdKey is a keeper at macos-user from its host services' start to its end: it opens the plan's
// doorways and starts its launch-owned services, each handed the reserved socket its clients were
// composed at, writes the ROSTER a joining launch composes from, says ready, and holds everything
// until the key's last session leaves.
func (k *keeper) holdKey(cfg *jsonx.OrderedMap) int {
	o, p := k.o, k.plan
	// THE CREDENTIAL SERVICE IS FAIL-CLOSED, as the arm's own start is (run.go): a launch whose OpenAI
	// loophole is active and whose broker did not start hands its agent a subscription it cannot
	// refresh, silently.
	if !p.Sealed && openAIAuthLoopholeActive(cfg) && !startedLoophole(k.handles, openAIAuthBrokerName) {
		o.pr(o.Stderr).print(openAIServiceRefusal())
		return k.unwindKey(1)
	}
	// What the sessions are told: each service's endpoint file, at its host path (run.go's arm says
	// why the host path), which the doorways forward through too.
	endpoints := map[string]string{}
	launchEnv := jsonx.NewOrderedMap()
	for _, h := range k.handles {
		endpoints[hostServiceLaunchEnvVar(h)] = h.hostPath
		launchEnv.Set(hostServiceLaunchEnvVar(h), h.hostPath)
	}
	k.recMu.Lock()
	if o.servicesSession != nil {
		k.record.SocketsDir = o.servicesSession.dir
	}
	_ = writeKeeperRecord(k.stateKey(), k.record)
	k.recMu.Unlock()

	refuse := func(err error) int {
		o.pr(o.Stderr).printf("[bold red]Refusing the macos-user launch: %s[/bold red]", err.Error())
		return k.unwindKey(1)
	}
	var doorways []*launchservice.Plan
	for _, h := range p.Doorways {
		doorways = append(doorways, h.plan())
	}
	sp := o.Perf.Span("launch.start_doorways")
	// THE KEEPER'S OWN OpenAI DAEMON's private socket (HD-R1), for the doorways and the
	// launch-owned services, which reach it host to host.
	openAISocket := openAIHostSocket(k.handles)
	_, started, err := o.startMacosUserDoorways(doorways, launchEnv, openAISocket, k.adoptReservedFor)
	sp.End()
	if err != nil {
		return refuse(err)
	}
	k.launched = append(k.launched, started...)
	var starts []serviceStart
	for _, h := range p.LaunchServices {
		starts = append(starts, serviceStart{plan: h.plan(), input: h.Input, pointedAt: h.PointedAt, worker: h.Worker})
	}
	sp = o.Perf.Span("launch.start_services")
	_, started, err = o.startMacosUserServicesWithCopilot(starts, openAISocket, copilotHostSocket(k.handles), k.adoptReservedFor)
	sp.End()
	if err != nil {
		return refuse(err)
	}
	k.launched = append(k.launched, started...)
	// Each of them is watched from here on (keeperwatch.go, JL-D71), and the reserved ports none of
	// them took go now.
	k.watchServices()
	k.releaseReservedPorts()
	if rc, ended := k.endedBeforeReady(); ended {
		return k.unwindKey(rc)
	}

	// THE ROSTER (JL-D38, JL-D45): what the keeper started, where, behind which tokens, so a
	// joining launch composes against it and starts nothing of its own. Written whole before the
	// arrival lock goes, so no joiner reads a roster short of a service.
	k.recMu.Lock()
	k.record.Ready = true
	k.record.Services = p.Services
	k.record.Endpoints = endpoints
	k.record.CallerTokens = p.CallerTokens
	k.record.ServedAddresses = p.ServedAddresses
	k.record.Doorways, k.record.LaunchServices = nil, nil
	for _, h := range p.Doorways {
		k.record.Doorways = append(k.record.Doorways, h.rostered())
	}
	for _, h := range p.LaunchServices {
		k.record.LaunchServices = append(k.record.LaunchServices, h.rostered())
	}
	err = writeKeeperRecord(k.stateKey(), k.record)
	k.recMu.Unlock()
	if err != nil {
		return refuse(fmt.Errorf("the background yolo process could not write the record that every session of this workspace "+
			"reads its host services from (%v)", err))
	}
	k.sink.logOnlyf("The background yolo process (pid %d) keeps %s running until its last session quits.", k.pid, k.stateKey())
	mirror, _ := paths.OpenExistingWorkspaceLogFile(p.Workspace, LaunchLogName, os.O_WRONLY|os.O_APPEND, 0)
	var mirrorW io.Writer
	if mirror != nil {
		defer mirror.Close()
		mirrorW = mirror
	}
	// READY: the arrival lock goes, as the container keeper lets the launch lock go once its jail
	// runs (JL-D31), and the frame ends the relay (JL-D78).
	k.releaseLaunchLock()
	k.sink.sayReady(mirrorW)

	drained := k.watchSessions()
	for {
		select {
		case <-drained:
			k.sink.logf("The last macOS sandbox session of this workspace quit. Ending its host services.")
			k.endKey()
			return k.finishKey(0, nil)
		case s := <-k.signals:
			if s == syscall.SIGHUP || s == syscall.SIGPIPE {
				continue
			}
			k.sink.logf("Received %v. Ending this workspace's macOS sandbox host services in order.", s)
			k.endKey()
			return k.finishKey(128+int(s.(syscall.Signal)), drained)
		}
	}
}

// adoptReservedFor hands plan the reserved socket of each of its served addresses the launch handed
// this keeper (keeperPlan.ReservedAddrs), just before its start, so the service listens on the
// socket its clients were composed at and its Running holds it for the service's life (HS-D28). A
// socket adopted here is no longer this keeper's to release.
func (k *keeper) adoptReservedFor(plan *launchservice.Plan) {
	for _, addr := range plan.Moved {
		for i, a := range k.plan.ReservedAddrs {
			if a != addr || i >= len(k.reserved) || k.reserved[i] == nil {
				continue
			}
			plan.Hold(addr, launchservice.AdoptReserved(addr, k.reserved[i]))
			k.reserved[i] = nil
		}
	}
}

// endedBeforeReady reports whether the launch that spawned this keeper is gone, or a signal that ends
// a key arrived, while its services started; it never waits, and drops a SIGHUP or a SIGPIPE.
func (k *keeper) endedBeforeReady() (int, bool) {
	for {
		select {
		case <-k.lifelineGone:
			k.o.pr(k.o.Stderr).print("The launch that started this workspace's macOS sandbox host " +
				"services exited before they were ready. Ending them.")
			return 1, true
		case s := <-k.signals:
			if s == syscall.SIGHUP || s == syscall.SIGPIPE {
				continue
			}
			k.o.pr(k.o.Stderr).printf("Received %v before this workspace's macOS sandbox host services "+
				"were ready. Ending them.", s)
			return 128 + int(s.(syscall.Signal)), true
		default:
			return 0, false
		}
	}
}

// endKey is a keeper at macos-user ending what it holds: its roster marked ending first, so no
// arrival joins services being stopped, then each doorway and service in reverse order of start, and
// the fronts with the host-services dir last (endServicesSession), which takes no workspace lock: the
// keeper's exclusive session lock and its liveness lock already keep every arrival out (§9.9.3).
func (k *keeper) endKey() {
	o := k.o
	k.beginStopping()
	k.recMu.Lock()
	k.record.Ending = true
	_ = writeKeeperRecord(k.stateKey(), k.record)
	k.recMu.Unlock()
	// Nothing is mounted here, so nothing is copied: a moved `.yolo` took the homes with it, and
	// the line names the move back (keeperrescue.go).
	k.noteMovedAtNotch()
	for i := len(k.launched) - 1; i >= 0; i-- {
		sp := o.Perf.Span("shutdown.stop_held")
		k.launched[i].r.Stop()
		sp.End()
	}
	sp := o.Perf.Span("shutdown.stop_loopholes")
	o.endServicesSession(k.handles)
	sp.End()
}

// finishKey is a keeper at macos-user's last act: it waits, when drained is still pending, for the
// sessions a signal is ending to let the session lock go (bounded, as finish waits), then removes
// the pack tree the launch handed it, its roster and the grant record, and lets the session lock go.
// The liveness lock goes last, with run's return.
func (k *keeper) finishKey(rc int, drained <-chan struct{}) int {
	p := k.plan
	if drained != nil {
		select {
		case <-drained:
		case <-time.After(keeperSessionsWait):
			k.sink.logf("A macOS sandbox session of this workspace still holds the session lock after %s. Leaving it.", keeperSessionsWait)
		}
	}
	k.endingOnce.Do(func() { close(k.ending) })
	discardPackTree(p.Cname, p.PackTree)
	removeKeeperRecord(k.stateKey(), k.pid)
	_ = os.Remove(keeperGrantedPath(k.stateKey()))
	k.sink.logf("The background yolo process is done.")
	k.mu.Lock()
	releaseLock(k.sessions)
	k.sessions = nil
	k.mu.Unlock()
	return rc
}

// unwindKey is a keeper at macos-user that ends before ready: it lets the arrival lock go, stops what
// it started, and removes the pack tree, the services dir and its roster, so the launch that spawned
// it, which reports its status, leaves nothing of it behind.
func (k *keeper) unwindKey(rc int) int {
	o, p := k.o, k.plan
	k.beginStopping()
	k.releaseLaunchLock()
	for i := len(k.launched) - 1; i >= 0; i-- {
		k.launched[i].r.Stop()
	}
	o.endServicesSession(k.handles)
	discardPackTree(p.Cname, p.PackTree)
	if k.liveness != nil && k.recorded {
		removeKeeperRecord(k.stateKey(), k.pid)
	}
	return rc
}

// stateKey is the key every file of this keeper's state is named by: its key, or for a keeper a
// test built by hand with none, the one its plan names (keeperKey).
func (k *keeper) stateKey() string {
	if k.key != "" {
		return k.key
	}
	return keeperKey(k.plan.Cname, k.plan.Notch)
}
