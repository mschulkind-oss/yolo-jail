package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// holderRecord is the JSON record a launch writes into its workspace lock file once it holds the
// flock. Another yolo that finds the lock taken reads it to name who it is waiting for.
type holderRecord struct {
	PID       int       `json:"pid"`
	Command   string    `json:"command"`
	Phase     string    `json:"phase"`
	TTY       string    `json:"tty"`
	StartedAt time.Time `json:"started_at"`
}

// defaultLockPhase is the phase a holder records until it says otherwise (SetPhase).
const defaultLockPhase = "launching"

// workspaceLock is a held exclusive flock on a lock file (the per-workspace race
// guard). Close releases the lock + closes the fd (idempotent, and safe to call from two
// goroutines at once: runContainer's onStarted releases it on the proxy's goroutine while the
// normal-exit arm may release it on the launch's own).
type workspaceLock struct {
	mu     sync.Mutex
	f      *os.File
	closed bool
	// path is set only on a lock registered as this process's LAUNCH lock (holdLaunchLock), so
	// that Close can take it back out of heldLaunchLocks.
	path string
	// companion is a lock Close releases with this one, and handOff leaves held: the project lock
	// a launch took for the legacy home's decision (holdHomeLock) rides on its launch lock, so
	// every release of the launch lock that is not a hand-over to a keeper lets it go too.
	companion *workspaceLock
	// holder is the record written to the lock file on acquisition; nil on a lock that was
	// handed off or never took the flock (warn-and-proceed), so SetPhase has nothing to update.
	holder *holderRecord
}

// lockNotices are the two console seams acquireWorkspaceLock speaks through.
//
// TWO SEAMS, NOT ONE, and the distinction is the point of the type rather than
// an accident of the signature: a WAIT IS NOT A WARNING. `warn` says the race
// guard is off and this launch may collide with another; `waiting` says the guard
// is doing exactly its job and the caller should expect a pause. Folding the
// second onto the first would have printed "Warning: Waiting for concurrent jail
// launch..." — the call site wraps warn's text in a "Warning:" prefix — telling a
// user that normal, correct serialisation is a problem. They also differ in
// arity over time (a wait has a natural end, a warning does not), so keeping
// them apart leaves room for a "done waiting" note without re-typing warn.
//
// A struct rather than two positional func params because the two have identical
// types: at the call site `warn, waiting` and `waiting, warn` both compile, and
// the failure would be silent and exactly backwards. Either field may be nil.
type lockNotices struct {
	// warn reports that the flock could not be taken at all (race protection
	// disabled) — a degraded launch that still proceeds.
	warn func(string)
	// waiting reports that another process holds the lock and this one is about
	// to block until it is released.
	waiting func(string)
}

// acquireWorkspaceLock opens lockPath and takes an exclusive flock, NON-BLOCKING
// FIRST so that contention is observable.
//
// The blocking-only version of this function was silent: a second `yolo` in the
// same workspace parked on syscall.Flock while the first built the image and
// provisioned the overlay, with no terminal output whatsoever, which reads as a
// hang rather than as the race guard working. So the acquire is now two steps —
// LOCK_NB to learn whether anyone else holds it, then the blocking acquire — and
// the only thing that changes between them is that the user is told why the wait
// is happening (workspace named, so a user with several jails knows WHICH one is
// ahead of them; lock file named, so the wait is traceable to a real path).
//
// A flock ERROR (anything that is not contention) keeps the old behavior
// deliberately: warn, and return the open file anyway so the caller proceeds
// unguarded. A workspace lock is a courtesy against a self-inflicted race, not a
// safety property worth refusing a launch over.
//
// warn/waiting are the two seams (see lockNotices); either may be nil.
//
// THE FILE IS NEVER TRUNCATED BEFORE THE FLOCK IS HELD: opening with O_TRUNC would erase the
// current holder's record while that holder still runs. The holder record is written only after
// the acquire succeeds (writeHolder), so a waiter reads the live holder's details, not a blank.
func acquireWorkspaceLock(lockPath, workspace string, notices lockNotices) (*workspaceLock, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	fd := int(f.Fd())

	taken := false
	err = flockSyscall(fd, syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		taken = true
	} else if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		// EAGAIN and EWOULDBLOCK are the same errno on every platform this builds
		// for; both are named because that equality is a platform fact, not an API
		// promise, and a port that split them must not lose the notice.
		if notices.waiting != nil {
			h, ok := readLockHolder(lockPath)
			notices.waiting(contentionNotice(workspace, lockPath, h, ok, time.Now()))
		}
	}
	// Fall through to the blocking acquire on a non-contention error too: the NB
	// attempt is an INFORMATIONAL probe, and treating an unexpected errno from it
	// as fatal-to-locking would drop a guard the old code still took. Only a
	// failure of the blocking call itself means the lock was not obtained.
	if !taken {
		if err := flockSyscall(fd, syscall.LOCK_EX); err != nil {
			if notices.warn != nil {
				notices.warn("could not acquire workspace lock (" + err.Error() +
					"); race protection disabled")
			}
			return &workspaceLock{f: f}, nil
		}
	}
	l := &workspaceLock{f: f}
	h := newLockHolder(defaultLockPhase)
	if err := l.writeHolder(h); err == nil {
		l.holder = &h
	}
	return l, nil
}

// newLockHolder is the record this process writes for a lock it has just taken.
func newLockHolder(phase string) holderRecord {
	return holderRecord{
		PID:       os.Getpid(),
		Command:   strings.Join(os.Args, " "),
		Phase:     phase,
		TTY:       holderTTY(),
		StartedAt: time.Now().UTC(),
	}
}

// holderTTY names the terminal this process talks to, for the contention notice: the device
// path where the OS exposes it, "a terminal" where it does not, and "none" when stdin is not one.
func holderTTY() string {
	if !tty.IsTerminal(os.Stdin.Fd()) {
		return "none"
	}
	if target, err := os.Readlink("/proc/self/fd/0"); err == nil && strings.HasPrefix(target, "/dev/") {
		return target
	}
	return "a terminal"
}

// writeHolder replaces the lock file's contents with h. Only ever called while the flock is held.
func (l *workspaceLock) writeHolder(h holderRecord) error {
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	_, err = l.f.WriteAt(data, 0)
	return err
}

// SetPhase records what this holder is doing now (for example "waiting for approval prompt") so a
// waiting yolo can say so. It does nothing on a lock that is closed or was never taken.
func (l *workspaceLock) SetPhase(phase string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.holder == nil {
		return
	}
	h := *l.holder
	h.Phase = phase
	if err := l.writeHolder(h); err == nil {
		l.holder = &h
	}
}

// readLockHolder reads the holder record in lockPath. ok is false when there is none yet, which is
// the window between a holder's acquire and its first write, or a file a yolo did not write.
func readLockHolder(lockPath string) (holderRecord, bool) {
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return holderRecord{}, false
	}
	var h holderRecord
	if err := json.Unmarshal(data, &h); err != nil || h.PID == 0 {
		return holderRecord{}, false
	}
	return h, true
}

// contentionNotice is the Happy-Path waiting notice: who holds the lock, for how long, and the one
// thing to do about it. The first line keeps the wording a waiting user is told by name.
func contentionNotice(workspace, lockPath string, h holderRecord, ok bool, now time.Time) string {
	head := fmt.Sprintf("Waiting for concurrent jail launch in workspace %s (lock %s)...",
		workspace, filepath.Base(lockPath))
	return head + "\n" + holderDetail(h, ok, now)
}

// holderDetail is the indented account of a lock holder: who it is, what it is doing, for how
// long, and the next step. ok is false when the holder has not recorded itself yet.
func holderDetail(h holderRecord, ok bool, now time.Time) string {
	if !ok {
		return "  The holder has not recorded its details yet. Run `yolo stop` in this " +
			"workspace to see it, or wait; the launch continues when it finishes."
	}
	age := now.Sub(h.StartedAt).Round(time.Second)
	if age < 0 {
		age = 0
	}
	phase := h.Phase
	if phase == "" {
		phase = "unknown"
	}
	tty := h.TTY
	if tty == "" {
		tty = "none"
	}
	return fmt.Sprintf("  Holder: pid %d, command %s\n  Phase: %s; TTY: %s; running for %s\n"+
		"  Next: switch to that terminal to approve or cancel it there, or run `kill %d` to end it.",
		h.PID, richtext.Escape(h.Command), richtext.Escape(phase), richtext.Escape(tty),
		age, h.PID)
}

// probeWorkspaceLockHolder asks, without blocking and without creating the file, whether lockPath is
// held right now. When it is, it returns the holder's record (ok as readLockHolder). A probe that
// takes the flock releases it at once.
func probeWorkspaceLockHolder(lockPath string) (h holderRecord, held, ok bool) {
	f, err := os.Open(lockPath)
	if err != nil {
		return holderRecord{}, false, false
	}
	defer f.Close()
	fd := int(f.Fd())
	if err := flockSyscall(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			h, ok = readLockHolder(lockPath)
			return h, true, ok
		}
		return holderRecord{}, false, false
	}
	_ = flockSyscall(fd, syscall.LOCK_UN)
	return holderRecord{}, false, false
}

// ProbeLaunchLockHolder is yolo stop's look at a workspace with no running jail: when a launch or an
// apply holds cname's workspace lock, it returns the lines that name the holder (PID, command,
// phase, TTY, age, next step) and true. A parked approval prompt in another terminal shows here.
func ProbeLaunchLockHolder(cname string) (string, bool) {
	h, held, ok := probeWorkspaceLockHolder(launchLockPath(cname))
	if !held {
		return "", false
	}
	return "A launch or apply holds this workspace's lock (" + filepath.Base(launchLockPath(cname)) +
		"):\n" + holderDetail(h, ok, time.Now()), true
}

// flockSyscall is syscall.Flock behind a package var so the error path above —
// the one that degrades a launch instead of failing it — is reachable from a
// test. Nothing but a test ever reassigns it.
var flockSyscall = syscall.Flock

// Close releases the flock and closes the fd. Idempotent (guarded here for the
// multiple teardown paths).
//
// THE UNLOCK IS EXPLICIT, and closing the fd is not a substitute for it. A flock belongs
// to the open file DESCRIPTION, and a child this process forks while the lock is held
// carries a duplicate of the descriptor until its exec closes it (O_CLOEXEC acts only at
// exec). The launch forks all the time on other goroutines — the housekeeping slot's podman
// calls, onStarted's poll — so a close-only release left the lock held by a child for as
// long as that child took to reach exec, and a non-blocking take right behind it failed.
// That is how forgetGoneContainer, which takes this lock microseconds after stopLoopholes
// releases it, left a gone jail's tracking file and skeleton behind on a slow CI runner
// (run 36486674316). LOCK_UN on any duplicate releases the lock for all of them.
func (l *workspaceLock) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	// The companion goes with this release, and with no other: a lock handed off keeps it, and
	// a Close after the hand-off is not a release. Its mutex is taken under this one's; a
	// companion never takes the mutex of the lock it rides on, so the order is fixed.
	if c := l.companion; c != nil {
		l.companion = nil
		defer c.Close()
	}
	l.closed = true
	if l.path != "" {
		heldLaunchLocks.forget(l.path, l)
	}
	// Discarded: an fd whose flock failed to take has nothing to release, and the close
	// below is the fallback either way.
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
}

// ride makes l release with launch: Close of launch releases l too. A nil or closed launch, or
// a closed l, changes nothing.
func (l *workspaceLock) ride(launch *workspaceLock) {
	if l == nil || launch == nil || l.isClosed() {
		return
	}
	launch.mu.Lock()
	defer launch.mu.Unlock()
	if !launch.closed {
		launch.companion = l
	}
}

// handOff ends this process's hold on the lock WITHOUT releasing the lock: a child it spawned holds a
// duplicate of the descriptor, and the lock is that child's from here (a fresh launch's keeper,
// docs/reference/jail-keeper.md JL-D31). Close would unlock every duplicate, the
// child's included, which is exactly what must not happen. Idempotent with Close.
func (l *workspaceLock) handOff() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	if l.path != "" {
		heldLaunchLocks.forget(l.path, l)
	}
	_ = l.f.Close()
}

// AcquireWorkspaceLockFor is the exported front door: take the per-workspace launch lock
// and return the release, which is idempotent and never nil.
//
// It exists for ONE caller outside this package — the macos-user backend, whose
// provisioning stage writes the same per-workspace npm prefix and mise store a
// concurrent launch's stage would (docs/reference/macos-user-provisioning.md,
// "The workspace lock"). That backend has no attach, so two launches on one workspace really do
// run two stages; the container serialises the same window with the same lock and then
// attaches instead.
//
// THE CALL MOVES, THE IMPLEMENTATION DOES NOT. internal/macosuser cannot import this
// package (this one imports it), so the backend takes the lock through a Deps seam the
// front door wires to this function. A second flock implementation over there would be
// the third hand-rolled copy in the tree and the one nothing compares to the others.
//
// The failure mode is the same one acquireWorkspaceLock already chose: a lock that cannot
// be taken WARNS and returns a no-op release, because a workspace lock is a courtesy
// against a self-inflicted race and not a safety property worth refusing a launch over.
//
// A LOCK THIS PROCESS ALREADY HOLDS IS HANDED OVER, NOT TAKEN AGAIN. The launch takes this
// same lock before it writes the workspace's shared content staging (holdLaunchLock), so by the
// time the backend asks for it the process holds it — and a second flock on a second descriptor
// of the same file waits on the first one, which in one process is a wait for ever. The backend
// gets the held lock's release instead, and calling it at its own release point (before the
// agent starts) is what ends the launch's window there.
func AcquireWorkspaceLockFor(workspace, cname string, warn, waiting func(string)) func() {
	if held := heldLaunchLocks.lookup(launchLockPath(cname)); held != nil {
		return held.Close
	}
	lockDir := filepath.Join(paths.GlobalStorage(), "locks")
	_ = os.MkdirAll(lockDir, 0o755)
	lock, err := acquireWorkspaceLock(launchLockPath(cname), workspace,
		lockNotices{warn: warn, waiting: waiting})
	if err != nil {
		if warn != nil {
			warn("could not open the workspace lock (" + err.Error() +
				"); concurrent launches in this workspace are not serialised")
		}
		return func() {}
	}
	return lock.Close
}

// launchLockPath is the per-workspace launch lock's file, <global storage>/locks/<cname>.lock:
// the one file every acquisition of it names.
func launchLockPath(cname string) string {
	return filepath.Join(paths.GlobalStorage(), "locks", cname+".lock")
}

// heldLaunchLocks is every per-workspace launch lock THIS PROCESS holds, by lock-file path —
// the record AcquireWorkspaceLockFor consults to hand a held lock over instead of waiting on
// it. Only holdLaunchLock registers and Close forgets, so an entry is exactly a lock whose
// flock this process holds right now.
var heldLaunchLocks = &launchLockRegistry{m: map[string]*workspaceLock{}}

type launchLockRegistry struct {
	mu sync.Mutex
	m  map[string]*workspaceLock
}

func (r *launchLockRegistry) hold(path string, l *workspaceLock) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[path] = l
}

func (r *launchLockRegistry) lookup(path string) *workspaceLock {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.m[path]
}

// forget removes path's entry only while it still names l, so a late Close of an earlier
// holder cannot drop the entry of the holder after it.
func (r *launchLockRegistry) forget(path string, l *workspaceLock) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m[path] == l {
		delete(r.m, path)
	}
}

// TryWorkspaceLaunchLockFor takes the per-workspace launch lock without waiting and returns its
// release and whether it was acquired. A false result means a launch may own the workspace, or the
// lock could not be checked; callers that protect reusable state must treat both as unknown.
func TryWorkspaceLaunchLockFor(cname string) (func(), bool) {
	lock, ok := tryWorkspaceLock(cname)
	if !ok {
		return func() {}, false
	}
	return lock.Close, true
}

// waitForConcurrentLaunch checks whether another process already holds cname's
// workspace launch lock before this launch runs pack refresh, pack staging, or
// fork-build checks. When contended, it prints the waiting notice immediately and
// blocks until the in-progress launch releases the lock, then drops its own hold
// so container launches can immediately take the warm-attach fast path and
// macos-user launches do not compete with the active launch's overlay build.
//
// When the lock is uncontended, this returns immediately without emitting spans
// or holding the lock across staging (preserving TestStagingTakesNoLaunchLock).
func (o *Options) waitForConcurrentLaunch(cname string) {
	if o.launchLock != nil && !o.launchLock.isClosed() {
		return
	}
	path := launchLockPath(cname)
	if heldLaunchLocks.lookup(path) != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	out := o.pr(o.Stderr)
	liveOut := o.pr(o.liveStderr())
	var waitSp *perf.Span
	lock, err := acquireWorkspaceLock(path, o.Workspace, lockNotices{
		warn: func(msg string) { out.printf("[dim]Warning: %s[/dim]", msg) },
		waiting: func(msg string) {
			o.launchLockWaited = true
			waitSp = o.Perf.Span("launch.wait_concurrent_launch")
			liveOut.printf("[bold cyan]%s[/bold cyan]", msg)
		},
	})
	if waitSp != nil {
		waitSp.End()
	}
	if err == nil {
		lock.Close()
	}
}

// holdLaunchLock takes the per-workspace launch lock for this launch, unless it already holds
// it.
//
// THE WINDOW IS WHAT THE WORKSPACE'S LAUNCHES STILL SHARE. Two launches of one workspace share
// one AGENTS_DIR/<cname>: the skills and briefing staging a podman jail binds, and on macos-user
// the home-overlay and /ctx trees its sandbox copies. On podman and Apple Container they also
// share one container name, so the attach-or-create decision has to be made by one launch at a
// time. Each launch writes the shared staging and then READS IT BACK — the container binds it,
// or the sandbox's stage copies it — so a second launch rewriting it in between would hand the
// first one the second's content.
//
// THE PACK TREE IS NOT IN THE WINDOW ANY MORE. The lock used to open before pack staging,
// because staging rewrote one shared tree that the other launch's host daemons and copies were
// still reading: the first macOS run of TestMacosUserTwoConcurrentLaunchesOfOneWorkspace
// measured `unlinkat …/packs/_official/claude: directory not empty` in one launch and "loophole
// module dir … is not a directory" in the other
// (docs/reference/pack-system.md#concurrent-launches-of-one-workspace). Each launch now stages a
// tree of its own that no other launch knows the name of (packtree.go, OQ-PK2 (c)), so staging,
// and on macos-user the host-daemon start that reads from it, run outside the lock.
//
// So the lock opens, and is released, per backend:
//
//   - podman and Apple Container: at the top of runContainer, before the orphan sweep and the
//     attach decision. A fresh launch releases it once the container is running (onStarted),
//     or at any return before that. An attach releases it once its contract gate has passed
//     and it has refreshed the skills and briefing staging, before the exec
//     (attachExisting); a gate that restarts the jail keeps it into the fresh launch.
//   - macos-user: in Run's native arm, before refreshJailBriefings writes the staging its
//     overlay and context trees are built from, and released by the orchestrator before the
//     agent starts. It asks for this lock through AcquireWorkspaceLockFor, which hands the held
//     one over.
//   - every other return: Run's deferred releaseLaunchLock.
//
// A second launch of the workspace therefore WAITS, with the "Waiting for concurrent jail
// launch" notice, instead of rewriting the staging under the first. That is the ruled behavior:
// a launch's result never depends on another's, and it waits for what it needs
// (docs/reference/pi-extension-store-builds.md OQ-2).
//
// The degraded mode is acquireWorkspaceLock's: a lock file that cannot be opened warns and
// leaves this launch unserialised, because a workspace lock is a courtesy and not a reason to
// refuse a launch.
func (o *Options) holdLaunchLock(cname string) {
	if o.launchLock != nil && !o.launchLock.isClosed() {
		return
	}
	out := o.pr(o.Stderr)
	liveOut := o.pr(o.liveStderr())
	sp := o.Perf.Span("launch.acquire_workspace_lock")
	defer sp.End()
	path := launchLockPath(cname)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	lock, err := acquireWorkspaceLock(path, o.Workspace, lockNotices{
		warn: func(msg string) { out.printf("[dim]Warning: %s[/dim]", msg) },
		waiting: func(msg string) {
			o.launchLockWaited = true
			liveOut.printf("[bold cyan]%s[/bold cyan]", msg)
		},
	})
	if err != nil {
		out.printf("[dim]Warning: could not open the workspace lock (%s); concurrent launches "+
			"in this workspace are not serialised[/dim]", err.Error())
		o.launchLock = nil
		return
	}
	lock.path = path
	heldLaunchLocks.hold(path, lock)
	o.launchLock = lock
	// The project lock this launch holds for the legacy home's decision goes with this one
	// (holdHomeLock).
	o.homeLock.ride(lock)
}

// releaseLaunchLock ends this launch's hold on the workspace launch lock. Idempotent, and a
// no-op for a launch that holds none.
//
// The early gate's sweep and its attach answer were read under this lock, so they go with it
// (earlyattach.go): once another launch may have run, the launch loop asks the runtime again
// rather than reusing an answer that may be false.
func (o *Options) releaseLaunchLock() {
	o.launchLock.Close()
	o.earlyReap = nil
	o.earlyAttach = nil
}

// holdHomeLock takes the PROJECT lock, the launch lock file of the legacy jail name
// (legacyJailName), for a launch that decides about the legacy home (selectHome;
// named-setups-plan.md SUP-D36). Every launch of the project that might move or bind that home
// takes it, whatever its setup, and so did every launch of an older yolo, whose jail name it was.
//
// It is released with the launch lock this launch takes next (workspaceLock.ride): when the jail
// is up, or at the launch's end. A launch that hands its launch lock to a keeper releases it
// (releaseHomeLock) the moment the keeper says it started, which is after the keeper holds the
// jail's liveness lock, so a peer that takes the lock next sees that keeper; it must not wait for
// ready, which only this process can relay (a stopped or hung launch would hold every other
// launch of the workspace). Run releases it at every return.
//
// The order is always this lock, then the launch lock. A launch whose jail name IS the legacy
// name (a caller that resolved no setup) takes its launch lock instead: one process cannot take
// one lock file twice.
func (o *Options) holdHomeLock() {
	legacy := o.legacyJailName()
	if o.jailName() == legacy {
		o.holdLaunchLock(legacy)
		return
	}
	if o.homeLock != nil && !o.homeLock.isClosed() {
		return
	}
	out := o.pr(o.Stderr)
	liveOut := o.pr(o.liveStderr())
	path := launchLockPath(legacy)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	lock, err := acquireWorkspaceLock(path, o.Workspace, lockNotices{
		warn: func(msg string) { out.printf("[dim]Warning: %s[/dim]", msg) },
		// A launch that waited for the project lock waited for another launch of the workspace as
		// surely as one that waited for its launch lock: if it then finds the jail, that is a raced
		// attach (attachExisting), not a plain one.
		waiting: func(msg string) {
			o.launchLockWaited = true
			liveOut.printf("[bold cyan]%s[/bold cyan]", msg)
		},
	})
	if err != nil {
		out.printf("[dim]Warning: could not open the workspace lock (%s); concurrent launches "+
			"in this workspace are not serialised[/dim]", err.Error())
		return
	}
	lock.path = path
	o.homeLock = lock
	o.homeLock.ride(o.launchLock)
}

// releaseHomeLock ends this launch's hold on the project lock (holdHomeLock). Idempotent, and a
// no-op for a launch that holds none.
func (o *Options) releaseHomeLock() {
	o.homeLock.Close()
}

// isClosed reports whether Close has run.
func (l *workspaceLock) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}
