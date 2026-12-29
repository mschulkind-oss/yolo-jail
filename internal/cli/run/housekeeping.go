package run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/clipimage"
	"github.com/mschulkind-oss/yolo-jail/internal/flakebundle"
	"github.com/mschulkind-oss/yolo-jail/internal/logcap"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// housekeeping.go is the POST-LAUNCH SLOT and the lock that serialises it
// (disk-footprint.md "The housekeeping slot", OQ-BF5).
//
// HOUSEKEEPING SLOT — the window in the host `yolo` process AFTER the container
// is running and attached, while the launcher is otherwise waiting on its child.
// It exists structurally: the launcher spawns the runtime and waits, it does not
// exec into it. Work done there never delays the jail, needs no daemon (it dies
// with the launch), and runs on a host process with the host's view of every
// store.
//
// THREE PROPERTIES OF THE SLOT THAT ARE NOT OBVIOUS, and that anything added
// here has to respect:
//
//  1. THE GOROUTINE DIES ON os.Exit. The terminate arm exits the process, so a
//     class can be cut mid-delete. Every pass must therefore be restartable and
//     must stamp its debounce ONLY on completion — a stamp written first turns
//     one interrupted pass into a day of not running.
//  2. STDOUT IS THE CONTAINER'S BY THEN. The pty is attached, so anything the
//     slot prints on stdout lands inside the user's session output. Slot work
//     writes to stderr or not at all.
//  3. IT IS NOT A BACKGROUND JOB. Same process, same lifetime, same YOLO_*
//     environment the launch had.

// housekeepingNote records what the slot did. IT NEVER WRITES TO THE TERMINAL,
// and that is the whole point of the function existing.
//
// THE BUG THIS FIXES. The slot's notices started on stdout, moved to stderr
// when OQ-BF5 put them after the container attaches — and stderr is the SAME
// TERMINAL. A dim line from the launcher's goroutine lands on top of whatever
// the agent's TUI is drawing, so a reclaim overlaid a running session. §5.1
// already said it: "Nothing that needs a TTY runs there — by then the TTY is
// the container's." Both streams are the container's, not just stdout.
//
// The file is <workspace>/.yolo/logs/housekeeping.log, beside boot.log and
// host-perf.log, so the three things a launch does behind the user's back are
// greppable in one place. `yolo stores` and `yolo prune` are the human-facing
// surfaces for this information; a launch is not.
//
// Best-effort: a launch must never fail because housekeeping could not write a
// note about itself.
func (o *Options) housekeepingNote(format string, args ...any) {
	writeHousekeepingNote(paths.OpenWorkspaceLogFile, o.Workspace, o.Now(), fmt.Sprintf(format, args...))
}

// housekeepingLogName is the note file in <workspace>/.yolo/logs.
const housekeepingLogName = "housekeeping.log"

// writeHousekeepingNote appends one timestamped line to workspace's housekeeping.log,
// opened through open: paths.OpenWorkspaceLogFile for a writer that belongs to a live
// launch, paths.OpenExistingWorkspaceLogFile for one that may outlive the workspace (the
// scratch remover). Beneath a root on `.yolo/logs` either way, never by path: the directory is
// jail-writable, and a link left at the name would take the note to the file it names.
//
// The log is bounded at open (internal/logcap), through THE SAME ROOT-SCOPED OPEN as the note:
// one archived generation past the cap, and neither the log nor its archive is ever opened by
// path, so the link-safety above holds for the trim too.
func writeHousekeepingNote(open func(workspace, name string, flag int, perm fs.FileMode) (*os.File, error),
	workspace string, now time.Time, line string) {
	_ = logcap.TrimBeneath(func(name string, flag int, perm fs.FileMode) (*os.File, error) {
		return open(workspace, name, flag, perm)
	}, housekeepingLogName)
	f, err := open(workspace, housekeepingLogName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%s  %s\n", now.UTC().Format(time.RFC3339), line)
}

// housekeepingLockName is the machine-wide lock every housekeeping DELETION and
// every load-and-record step takes.
//
// MACHINE-WIDE, not per workspace: the stores it protects (podman's image store,
// build/roots, the caches) are machine-wide, so two launches in different
// workspaces are exactly the collision it exists to prevent.
//
// HELD ONE DELETION AT A TIME (OQ-PR2 of docs/reference/podman-readiness.md,
// ruled 2026-09-29). It used to be held for the whole pass, and every other
// launch's image re-inspect waited for that pass: 16.1 s at the 2026-09-29 reboot,
// on a host already slow because podman was finishing its post-boot refresh. A
// pass now takes it around each deletion and lets go between deletions, so a
// re-inspect waits at most one deletion.
const housekeepingLockName = "housekeeping.lock"

// HousekeepingLockPath is that lock's path, beside the per-workspace locks.
func HousekeepingLockPath() string {
	return filepath.Join(paths.GlobalStorage(), "locks", housekeepingLockName)
}

// housekeepingPassLockName is the lock a housekeeping PASS holds for its whole
// length, non-blocking, beside the per-deletion one. It is what keeps two passes
// from interleaving now that the shared lock is let go between deletions: a second
// launch's slot finds it held and skips its pass, as it skipped when the shared lock
// was held for the pass. Nothing but a pass takes it, so nothing ever waits on it.
const housekeepingPassLockName = "housekeeping-pass.lock"

// HousekeepingPassLockPath is the pass lock's path, beside the shared one.
func HousekeepingPassLockPath() string {
	return filepath.Join(paths.GlobalStorage(), "locks", housekeepingPassLockName)
}

// withHousekeepingPass runs fn as one housekeeping pass, and SKIPS fn entirely if
// another pass is running.
//
// SKIP RATHER THAN WAIT, deliberately, and for passes this is unchanged. Every
// caller is best-effort housekeeping on a debounce; another launch's pass running
// means the work is already being done, so waiting would buy a duplicate pass at the
// price of a slot. The one thing that must not happen is two passes interleaving,
// and the pass lock, taken non-blocking for the whole pass, prevents it between
// passes of this rule.
//
// fn is handed the per-deletion prune.Guard every class brackets each deletion with:
// it takes the SHARED lock (HousekeepingLockPath), blocking, runs the class's
// recheck, deletes only if the item is still unused, and lets go. Blocking is right
// there: the other holders are a launch's re-inspect-and-record, which is short, and
// a pass from a yolo older than this rule, which knows no pass lock and holds the
// shared lock for its whole pass. Waiting that out keeps the two passes' DELETIONS
// from overlapping, not the passes from interleaving: an old pass that finds the
// shared lock free between this pass's deletions runs whole there, and this pass's
// next deletion rechecks after it (PR-D14). Only an upgrade in progress mixes them.
//
// THE RACE THE SHARED LOCK CLOSES is narrower than "two reapers at once", because
// `rmi` is no longer forced (feddc5e0) and fails on an image with a container. What
// is left is the window between another launch's image inspect and its
// AddLoadedPath: B decides its image is present, A's reap sees no container on it
// yet and no sentinel entry, and removes it — then B's `podman run` fails on an
// image that existed a moment ago. So the LOAD side takes the same lock around its
// re-inspect-and-record, and only that; and since a pass no longer keeps that
// re-inspect out for its whole length, the image class's recheck reads the load
// sentinel B records under the lock (prune.AutoReapOldImagesGuarded).
func (o *Options) withHousekeepingPass(fn func(guard prune.Guard)) {
	release, ok := housekeepingPassLock().TryLock()
	if !ok {
		return // another pass is running: it is doing this work
	}
	defer release()
	shared, ok := openLockFile(HousekeepingLockPath())
	if !ok {
		return
	}
	defer shared.Close()
	fn(deletionGuard(shared))
}

// deletionGuard is the per-deletion bracket over the shared housekeeping lock: take it,
// recheck, delete, let go. A lock that cannot be taken skips the deletion — the safe
// direction for a reaper, and the next pass retries.
func deletionGuard(shared *os.File) prune.Guard {
	return func(recheck func() bool, del func()) bool {
		fd := int(shared.Fd())
		if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
			return false
		}
		// Released with LOCK_UN, the file staying open for the next deletion (flock.go's
		// rule): a child a deletion forks carries the descriptor until its exec, and
		// LOCK_UN on any duplicate releases the lock for all of them.
		defer func() { _ = syscall.Flock(fd, syscall.LOCK_UN) }()
		if recheck != nil && !recheck() {
			return false
		}
		del()
		return true
	}
}

// openLockFile opens (creating) a lock file under locks/, false when it cannot.
func openLockFile(path string) (*os.File, bool) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, false
	}
	return f, true
}

// housekeepingSlots is every housekeeping slot this process has running. A launch never waits on
// it: the slot dies at the launch's exit, restartable by design. A test that drives a launch past the
// jail's start waits on it before its cleanup ends (dispatchOptions), because the slot reads HOME as
// it goes and, outliving its test, writes its stamps under the next test's HOME.
var housekeepingSlots sync.WaitGroup

// HousekeepingSlotBudget bounds the post-launch housekeeping slot's wall-clock runtime.
// When exhausted, remaining store classes and walks are deferred for a later launch.
var HousekeepingSlotBudget = 3 * time.Second

func (o *Options) housekeepingBudget() time.Duration {
	if o.HousekeepingBudget != 0 {
		return o.HousekeepingBudget
	}
	return HousekeepingSlotBudget
}

// slotStep returns the runner for one step of a slot pass: it skips the step once the pass's
// budget is spent and, while the step runs, records the pass deadline so the step's own bounded
// walks (capToSlot, capBudgetToSlot) stop at it rather than at their larger standalone budget.
func (o *Options) slotStep(p *storegc.Pass) func(fn func()) {
	return func(fn func()) {
		if p.Done() {
			return
		}
		atomic.StoreInt64(&o.slotDeadlineNanos, p.Deadline().UnixNano())
		defer atomic.StoreInt64(&o.slotDeadlineNanos, 0)
		fn()
	}
}

// capToSlot returns the earlier of d and the running slot step's pass deadline; outside a slot
// step (yolo prune, tests of a single class) it is d.
func (o *Options) capToSlot(d time.Time) time.Time {
	if n := atomic.LoadInt64(&o.slotDeadlineNanos); n != 0 {
		if sd := time.Unix(0, n); sd.Before(d) {
			return sd
		}
	}
	return d
}

// capBudgetToSlot is capToSlot for a walk that takes a duration. It never returns <= 0, which a
// walk reads as "unbounded".
func (o *Options) capBudgetToSlot(b time.Duration) time.Duration {
	d := o.capToSlot(o.Now().Add(b))
	if r := d.Sub(o.Now()); r < b {
		b = r
	}
	if b <= 0 {
		b = time.Nanosecond
	}
	return b
}

// miseMinSlotRemaining is the least slot time worth starting the mise-versions sweep in: the sweep
// has no resume cursor, so a sliver of budget would size almost nothing and, stamped, stand for
// the whole debounce window. Under it the step is deferred, unstamped, to a later launch.
var miseMinSlotRemaining = 500 * time.Millisecond

// slotRemaining is the time left in the running slot step's pass; ok is false outside one.
func (o *Options) slotRemaining() (time.Duration, bool) {
	n := atomic.LoadInt64(&o.slotDeadlineNanos)
	if n == 0 {
		return 0, false
	}
	return time.Unix(0, n).Sub(o.Now()), true
}

// WHAT BOUNDS THE SLOT. The pass deadline (HousekeepingSlotBudget) is polled between every step
// and family (Pass.Done). The two walks that can run long inside one step, the cache measure and
// removal walks and the mise-versions sweep, stop at that deadline too (capToSlot,
// capBudgetToSlot). The remaining steps (embedded pack trees, superseded store outputs, bundle
// generations and the small classes) are each a once-per-debounce-window reaper over a small,
// bounded set of entries, and none has a cursor to resume from; they are left to finish whole,
// so a pass can overrun the budget by one such step. The slot is still never waited on.

// runHousekeeping is the slot's body: every automatic class, in one place, as one
// pass, after the container is up, each deletion under the shared lock.
//
// Each class is debounced on its own stamp, and one ordering inside it is
// load-bearing: the build-state links run before the store outputs, because the
// prefix roots and retired out-links they remove are what keep superseded install
// prefixes out of that class's reach (TestTheSlotRunsTheBuildStateClasses). Also
// load-bearing is that this runs AFTER the
// container is visible (so a reap can never race this launch's own image) and
// that nothing here can fail the launch.
func (o *Options) runHousekeeping(rt string, reclaimConsent reclaimConsent, cname string) {
	if o.Sealed {
		return
	}
	sp := o.Perf.Span("housekeeping.slot")
	defer sp.End()
	if o.HousekeepingSlotHook != nil {
		o.HousekeepingSlotHook()
	}
	run := func() { o.runStorePass(rt, reclaimConsent, cname) }
	registerStoreEventPass(run)
	run()
}

// runStorePass is one coordinator pass over every family, in the slot's load-bearing order.
// Each family is its own authority: a failed runtime query declines the families that ask the
// runtime and no other (storegc.Maintain isolates them).
func (o *Options) runStorePass(rt string, reclaimConsent reclaimConsent, cname string) {
	o.maintainStores(func(guard prune.Guard) []storegc.Authority {
		return []storegc.Authority{
			// The headroom probe leads: it is cheap, and a long walk below can spend the whole slot.
			o.headroomAuthority(rt),
			o.runtimeFamily(rt, storegc.FamilyImages, func() { o.autoReapOldImages(rt, guard) }),
			// Build-state links BEFORE store outputs: a prefix root or a retired out-link is
			// what keeps a superseded install prefix out of that class's reach.
			o.runtimeFamily(rt, storegc.FamilyImageRoots, func() { o.reapBuildStateLinks(rt, guard) }),
			plainFamily(storegc.FamilyEmbeddedTrees, o.reapEmbeddedPackTrees),
			storegc.FuncAuthority{Of: storegc.FamilyPackTrees, Fn: func(*storegc.Pass) storegc.Result { return o.reapPackTrees(guard) }},
			storegc.FuncAuthority{Of: storegc.FamilyClasses, Fn: func(*storegc.Pass) storegc.Result { return o.reapSharedTreeCopies(rt, guard) }},
			storegc.FuncAuthority{Of: storegc.FamilyHostFloor, Fn: func(*storegc.Pass) storegc.Result { return o.reapHostFloor() }},
			storegc.FuncAuthority{Of: storegc.FamilyHostTrees, Fn: func(*storegc.Pass) storegc.Result { return o.reapHostTrees() }},
			storegc.FuncAuthority{Of: storegc.FamilySkillImports, Fn: func(*storegc.Pass) storegc.Result { return o.reapSkillImports(rt, guard) }},
			passFamily(storegc.FamilyClasses, func(p *storegc.Pass) {
				step := o.slotStep(p)
				step(func() { o.reapSupersededStoreOutputs(rt, guard) })
				step(func() { o.measureAndPurgeCache(reclaimConsent, guard) })
				step(func() { o.capSharedCacheSize(guard) })
				step(func() { o.reapHostArchiveBuckets(guard) })
				step(func() { o.reapSealedBuildCache(guard) })
				step(func() { o.reapCopilotPkgVersions(rt, guard) })
				step(func() { o.measureAndPurgeMiseVersions(rt, reclaimConsent, guard) })
				step(func() { o.reapSmallAutomaticClasses(rt, cname, guard) })
				step(func() { o.reapWorkspaceAgentLogs(guard) })
				step(func() { o.reapWorkspacePastes(guard) })
				step(func() { o.reapOrphanCnameState(rt, cname, guard) })
				step(func() { o.reapImageTars(rt, guard) })
			}),
			o.runtimePassFamily(rt, storegc.FamilyGenerations, func(p *storegc.Pass) {
				o.reapFlakeBundleGenerations(rt, guard)
				if !p.Done() {
					o.reapDevBundles(rt, guard)
				}
			}),
			o.capturesAuthority(),
			// Deletes nothing in the slot: it starts the detached remover, which removes each
			// volume only once podman says no container references it (scratchremoval.go).
			plainFamily(storegc.FamilyClasses, func() { o.reapScratchVolumes(rt) }),
		}
	})
}

// startMacosUserHousekeeping starts the macos-user arm's housekeeping slot on its own goroutine,
// once per launch, with the consent the arm's offer returned. Like the container's slot it is
// never waited on: it dies at the launch's exit, restartable by design.
//
// NEVER AFTER THE BACKEND RETURNS: the pass can take a minute or two (housekeeping.slot measured
// 62 s and 116 s on a real host), and run there it would hold the user's prompt after the agent
// exited. Its right moment is when the backend's agent starts, once the backend has released the
// workspace lock and finished pre-agent setup (MacosUserArm.OnAgentStart), so the pass never
// competes with staging or provisioning on the launch critical path. It writes nothing to the
// terminal there either. Callers without a MacosUserArm (tests) start it right before dispatch.
func (o *Options) startMacosUserHousekeeping(consent reclaimConsent) {
	housekeepingSlots.Go(func() { safeRun(func() { o.runMacosUserHousekeeping(consent) }) })
}

// runMacosUserHousekeeping is the macos-user arm's slot body: five classes, as one pass under
// the same pass lock and per-deletion guard as the container's (withHousekeepingPass). Each is a
// store this backend writes or shares with container jails on the same Mac; the list below says
// which.
//
// FIVE CLASSES, and which ones is decided BY RUNTIME, not by asking anything:
//
//   - the shared cache's age purge (measureAndPurgeCache, OQ-BF1's offered tier): measured here
//     for the next launch's offer, purged only on consent. A macos-user sandbox keeps its caches
//     in its own account home, so on a Mac running only this backend the measurement is small and
//     no offer appears; a Mac that also runs containers fills the shared cache, and a macos-user
//     launch offers it like any other launch.
//   - retired loophole-state generations (reapRetiredLoopholeState): written by every launch's
//     retirement pass, on every backend.
//   - macos-user's own Copilot self-update store (reapMacosUserCopilotPkgVersions): the
//     container slot's rule, judged by this backend's sessions instead of a container runtime.
//   - other builds' embedded pack trees (reapEmbeddedPackTrees): one per yolo build, on every
//     backend, gated by each tree's lease rather than by a container runtime.
//   - orphaned per-jail state (reapOrphanCnameStateMacosUser): see below.
//
// EVERY OTHER CLASS OF THE CONTAINER SLOT IS LEFT OUT, with no probe and no note, because none of
// their stores grows on this backend and each of their gates asks a container runtime: images,
// superseded store outputs, flake-bundle generations (liveness-gated — a container on the same Mac
// may mount one), agent staging (its sweep needs the container runtime's live set, and a session's
// own staging is kept by prune.SessionStagingNames when a container launch's slot runs), image
// tars (this backend writes none, and a stamp written here would delay a podman keep-0 pass by a
// day), scratch volumes and the build-state links (this backend writes none). The agent-log
// class (reapWorkspaceAgentLogs) is not run here: its allowlist names the podman overlay's
// `.yolo/home` layout, which this backend's workspace sidecar has not been checked against
// (disk-footprint.md's backlog).
//
// The orphaned per-jail state sweep runs here too: macos-user sessions write per-name keeper,
// arrival and session locks, and its known set needs no container runtime
// (reapOrphanCnameStateMacosUser).
func (o *Options) runMacosUserHousekeeping(consent reclaimConsent) {
	sp := o.Perf.Span("housekeeping.slot")
	defer sp.End()
	if o.HousekeepingSlotHook != nil {
		o.HousekeepingSlotHook()
	}
	run := func() {
		o.maintainStores(func(guard prune.Guard) []storegc.Authority {
			return []storegc.Authority{
				// The headroom probe leads, ahead of the cache measure below (see runStorePass).
				o.headroomAuthority("macos-user"),
				passFamily(storegc.FamilyClasses, func(p *storegc.Pass) {
					step := o.slotStep(p)
					step(func() { o.measureAndPurgeCache(consent, guard) })
					step(func() { o.reapRetiredLoopholeState(guard) })
					step(func() { o.reapMacosUserCopilotPkgVersions(guard) })
				}),
				plainFamily(storegc.FamilyEmbeddedTrees, o.reapEmbeddedPackTrees),
				storegc.FuncAuthority{Of: storegc.FamilyPackTrees, Fn: func(*storegc.Pass) storegc.Result { return o.reapPackTrees(guard) }},
				storegc.FuncAuthority{Of: storegc.FamilyClasses, Fn: func(*storegc.Pass) storegc.Result { return o.reapSharedTreeCopies("macos-user", guard) }},
				storegc.FuncAuthority{Of: storegc.FamilyHostFloor, Fn: func(*storegc.Pass) storegc.Result { return o.reapHostFloor() }},
				storegc.FuncAuthority{Of: storegc.FamilyHostTrees, Fn: func(*storegc.Pass) storegc.Result { return o.reapHostTrees() }},
				passFamily(storegc.FamilyClasses, func(p *storegc.Pass) {
					step := o.slotStep(p)
					step(func() { o.reapHostArchiveBuckets(guard) })
					step(func() { o.reapSealedBuildCache(guard) })
					step(func() { o.reapWorkspacePastes(guard) })
					step(func() { o.reapOrphanCnameStateMacosUser(guard) })
				}),
			}
		})
	}
	registerStoreEventPass(run)
	run()
}

// reapWorkspacePastes applies the paste store's retention (7 days, 200 files;
// docs/reference/image-paste.md#the-paste-store) to this launch's workspace.
func (o *Options) reapWorkspacePastes(guard prune.Guard) {
	if o.Workspace == "" {
		return
	}
	var removed int
	var err error
	if guard != nil {
		guard(func() bool { return true }, func() { removed, err = clipimage.Sweep(o.Workspace, o.Now()) })
	} else {
		removed, err = clipimage.Sweep(o.Workspace, o.Now())
	}
	if err == nil && removed > 0 {
		o.housekeepingNote("image paste: removed %d older paste(s) from %s", removed, clipimage.StoreDir(o.Workspace))
	}
}

// reapRetiredLoopholeState is the retired loophole-state class on its own debounce stamp, for the
// slot that has no container runtime to ask (runMacosUserHousekeeping). The container slot reaps
// the same archive inside reapSmallAutomaticClasses, whose staging sweep needs the runtime's live
// set; this class needs none — a retired generation belongs to a pack no launch selects any more,
// and the keep is by age order (prune.PruneRetiredLoopholeStateGuarded).
func (o *Options) reapRetiredLoopholeState(guard prune.Guard) {
	if o.inJail() {
		return
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce(LoopholeStateHousekeepingClass)
	if !due {
		return
	}
	_, gens, _ := prune.PruneRetiredLoopholeStateGuarded(filepath.Join(paths.GlobalStorage(), "state"),
		hostArchiveKeepInSlot, true, guard)
	done()
	if gens > 0 {
		o.housekeepingNote("loophole state: reclaimed %d retired generation(s), keeping the newest %d",
			gens, hostArchiveKeepInSlot)
	}
}

// measureAndPurgeCache is the offered tier's SLOT half (§5.3, "measure late,
// offer early"): it walks the host cache, stamps what it found for the NEXT
// launch to offer on, and purges only if this launch already has consent.
//
// The walk lives here and never in front of a launch — §2.1 measured 369k files
// in this class. It is bounded by cacheWalkBudget, and a class that exceeds it
// reports what it summed so far as partial, which the offer then says out loud
// rather than presenting a short count as the whole truth.
func (o *Options) measureAndPurgeCache(consent reclaimConsent, guard prune.Guard) {
	if o.inJail() {
		return // the host cache is the host's to sweep
	}
	// The walk is the expensive thing in this whole design, so it is the one
	// most in need of the per-class debounce. A STANDING yes is not exempt: there
	// is nothing new to reclaim an hour after the last one. A yes given at THIS
	// launch's prompt is — it was given against a measurement the debounce is
	// about to hide (reclaimConsent).
	consented := consent.has(cachePurgeClass)
	due, done := o.classDebounce(CacheHousekeepingClass)
	if !due && !consent.freshFor(cachePurgeClass) {
		return
	}
	gs := paths.GlobalStorage()
	cacheRoot := filepath.Join(gs, "cache")
	subdirs := prune.CachePurgeDefaultSubdirs

	// DRY-RUN FIRST, always: the measurement is what the next launch offers on,
	// and it must exist whether or not this launch may delete anything.
	//
	// Each walk stops at cacheWalkBudget (CI-D7) and RESUMES where it stopped
	// (prune.CachePurgeProgress): a pass that restarted at the first subdir spent
	// its whole budget in uv and never reached the subdirs after it. The
	// measurement adds up over its cycle and is recorded partial until a pass
	// finishes the cycle.
	//
	// WHICH CYCLE STAMPS THE DEBOUNCE: without consent, the measurement's; with
	// consent, the removal's (or, when there was nothing to remove, the
	// measurement's). Requiring both to finish on one pass could alternate for
	// ever, each walk finishing on the pass the other was cut.
	progressPath := filepath.Join(paths.BuildDir(), prune.CachePurgeProgressName)
	progress := prune.LoadCachePurgeProgress(progressPath)
	measured := prune.PurgeCacheByAgeFrom(cacheRoot, subdirs, nil, cacheAgeDays, false, o.Now(), nil,
		o.capToSlot(cacheWalkDeadline("measure")), progress.Measure)
	bytes, files, measuredAll := progress.AddMeasurement(measured)
	RecordOfferMeasurement(cachePurgeClass, offerMeasurement{
		Bytes:   bytes,
		Detail:  fmtCachePurgeDetail(files),
		When:    o.Now(),
		Partial: !measuredAll,
	})
	if !measuredAll {
		o.housekeepingNote("cache: measurement %s; %s so far", measured.Describe(), prune.FmtBytes(bytes))
	}
	complete := measuredAll
	if consented && (bytes > 0 || !progress.Apply.IsStart()) {
		applied := prune.PurgeCacheByAgeFrom(cacheRoot, subdirs, nil, cacheAgeDays, true, o.Now(), guard,
			o.capToSlot(cacheWalkDeadline("apply")), progress.Apply)
		progress.Apply = applied.Next
		// A removal that failed leaves the class due, so the note's "the next launch retries" is
		// true; the cursor still moves on, and the next cycle reaches the leftover again.
		complete = !applied.Partial && len(applied.Failed) == 0
		if applied.Bytes > 0 {
			o.housekeepingNote("cache: reclaimed %s older than %d days, as agreed",
				prune.FmtBytes(applied.Bytes), int(cacheAgeDays))
		}
		for _, f := range applied.Failed {
			o.housekeepingNote("cache: could not finish removing %s; check its permissions, then the next "+
				"launch retries, or run `yolo prune --apply`", f)
		}
		if applied.Partial {
			o.housekeepingNote("cache: removal stopped at its time budget: %s; the next launch continues, "+
				"or run `yolo prune --apply`", applied.Describe())
		}
	}
	prune.SaveCachePurgeProgress(progressPath, progress)
	if complete {
		done()
	}
}

// capSharedCacheSize is the OQ-GSM2 byte cap on the allowlisted shared cache/: built in and
// automatic (no config key, OQ-DF4), debounced on its own stamp, run by the launch slot and by
// `yolo internal store-gc`. Host-only, like the cache purge it sits beside.
func (o *Options) capSharedCacheSize(guard prune.Guard) {
	if o.inJail() {
		return
	}
	due, done := o.classDebounce(CacheSizeHousekeepingClass)
	if !due {
		return
	}
	res := prune.PurgeCacheToSize(filepath.Join(paths.GlobalStorage(), "cache"), prune.CachePurgeDefaultSubdirs,
		nil, prune.CacheSizeHighBytes, prune.CacheSizeTargetBytes, true, guard,
		o.capToSlot(cacheWalkDeadline("size")))
	if res.Evicted && res.Files > 0 {
		o.housekeepingNote("cache: over the %s cap, reclaimed %s oldest-first across %d file(s)",
			prune.FmtBytes(prune.CacheSizeHighBytes), prune.FmtBytes(res.Bytes), res.Files)
	}
	for _, f := range res.Failed {
		o.housekeepingNote("cache: could not finish removing %s; check its permissions, then the next pass retries", f)
	}
	if res.Partial {
		o.housekeepingNote("cache: size pass stopped at its time budget; the next pass continues")
		return
	}
	done()
}

// cacheAgeDays is §5.3's unchanged 30-day rule.
const cacheAgeDays = 30

// cacheWalkBudget is §5.3's 60 s, for each of the slot's two cache passes: past it,
// the figure is reported as partial rather than as a total that happens to be
// short, and the deletions stop. A var only so a test can make it already past.
var cacheWalkBudget = prune.CachePurgeBudget

// cacheWalkDeadline is when the named cache walk ("measure" or "apply") of this pass stops: a seam
// so a test can cut one walk and not the other.
var cacheWalkDeadline = func(walk string) time.Time { return time.Now().Add(cacheWalkBudget) }

func fmtCachePurgeDetail(files int) string {
	if files == 1 {
		return "1 file"
	}
	return strconv.Itoa(files) + " files"
}

// measureAndPurgeMiseVersions is the second offered class's slot half
// (disk-footprint.md OQ-DF4, ruled 2026-10-05): it judges the shared mise
// tool store against every jail's use record (internal/miseuse), stamps what it
// found for the next launch to offer on, and removes the versions no jail has used
// for 30 days only if this launch has consent — the cache class's shape, reused.
//
// HOST-ONLY, AND LINUX-ONLY: a jail cannot see the host's running jails, so it can
// never tell a running jail that has not recorded its use from no jail at all, and
// a Mac's jails do not use the state dir's store. And it honors
// the automatic reapers' opt-out, which the integration suite sets: its launches
// share this machine's build dir, where this class's measurement and stamp live,
// with a tool store of their own.
//
// A PASS THAT CANNOT JUDGE records nothing to offer: a decline (the records
// cannot answer) leaves the debounce unstamped so the next launch asks again, and
// a pass that is still waiting for the record to cover a whole window is a
// complete pass with nothing in it. Either way, on consent, it still FINISHES what
// an interrupted removal left (DF-D8): that needs no judgement, and a pass with no
// new candidate finishes it too, so a failed delete never waits for one.
func (o *Options) measureAndPurgeMiseVersions(rt string, consent reclaimConsent, guard prune.Guard) {
	if o.inJail() {
		return
	}
	// A Mac's jails keep the store in a volume inside the container VM (miseStoreVolume), or in
	// the sandbox account on macos-user: the state dir's mise/ here is not the store they use.
	if o.IsMacOS {
		return
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce("mise-versions")
	if !due && !consent.freshFor(miseVersionsClass) {
		return
	}
	miseStorePath := o.resolvedMiseStore
	if miseStorePath == "" {
		res, merr := storage.ResolveMiseStore(storage.MiseStoreResolveOptions{
			InJail:     false,
			Enroll:     false,
			ProbeMount: o.MiseStoreMountProbe,
		})
		if merr != nil {
			RecordOfferMeasurement(miseVersionsClass, offerMeasurement{
				When:   o.Now(),
				Detail: "declined: " + merr.Error(),
			})
			return
		}
		miseStorePath = res.Path
	}
	if left, inSlot := o.slotRemaining(); inSlot && left < miseMinSlotRemaining {
		return // not stamped: a later launch measures with a usable budget
	}
	var live runtime.LiveSet
	if rt != "" {
		live = prune.LiveYoloContainers(rt, o.pruneRunFunc())
	}
	sweep := prune.FindUnusedMiseVersions(miseStorePath, live, o.Now(), o.capBudgetToSlot(cacheWalkBudget))
	nothing := offerMeasurement{When: o.Now()}
	switch {
	case sweep.Declined != "":
		nothing.Detail = "declined: " + sweep.Declined
		RecordOfferMeasurement(miseVersionsClass, nothing)
		o.housekeepingNote("tool versions: declined — %s", sweep.Declined)
		// not stamped: the next launch retries
	case sweep.Waiting != "":
		nothing.Detail = sweep.Waiting
		RecordOfferMeasurement(miseVersionsClass, nothing)
		done()
	default:
		RecordOfferMeasurement(miseVersionsClass, offerMeasurement{
			Bytes:   sweep.Bytes + sweep.LeftoverBytes,
			Detail:  fmtMiseVersionsDetail(sweep.Candidates, sweep.Leftovers()),
			When:    o.Now(),
			Partial: sweep.Partial,
		})
		done()
	}
	if !consent.has(miseVersionsClass) || (len(sweep.Candidates) == 0 && sweep.Leftovers() == 0) {
		return
	}
	sweep = prune.PruneUnusedMiseVersionsGuarded(sweep, o.Now(), guard)
	if len(sweep.Removed) > 0 {
		o.housekeepingNote("tool versions: reclaimed %s in %d version(s) no jail used for 30 days, as agreed",
			prune.FmtBytes(sweep.RemovedBytes), len(sweep.Removed))
	}
	for _, v := range sweep.Failed {
		o.housekeepingNote("tool versions: could not remove %s: %s", v.Display(), v.Err)
	}
}

// fmtMiseVersionsDetail names the largest few versions an offer covers, so a user
// deciding sees which tools a yes would make them download again, and says when it
// also covers what interrupted removals left.
func fmtMiseVersionsDetail(cands []prune.MiseVersion, leftovers int) string {
	const named = 3
	parts := make([]string, 0, named+1)
	for i, v := range cands {
		if i == named {
			parts = append(parts, fmt.Sprintf("+%d more", len(cands)-named))
			break
		}
		parts = append(parts, v.Display())
	}
	noun := "versions"
	if len(cands) == 1 {
		noun = "version"
	}
	detail := fmt.Sprintf("%d %s", len(cands), noun)
	if len(parts) > 0 {
		detail += ": " + strings.Join(parts, ", ")
	}
	if leftovers > 0 {
		detail += fmt.Sprintf(", and %d interrupted removal(s) to finish", leftovers)
	}
	return detail
}

// lockHousekeepingFn is the load path's half of OQ-BF5's lock: it hands
// image.AutoLoadImage a way to take the SAME machine-wide lock the slot takes,
// so an inspect-and-record can never interleave with a reap.
//
// It BLOCKS where the slot skips, and the asymmetry is the point. The slot is
// best-effort work on a debounce — if someone else holds the lock, the work is
// already happening and skipping costs nothing. A launch cannot skip: it needs
// the window closed or its `podman run` may fail on an image removed underneath
// it. The wait is bounded by ONE DELETION of another launch's pass, which holds the
// lock around each deletion and lets go between them (OQ-PR2 of
// docs/reference/podman-readiness.md). It used to be the whole pass —
// housekeeping.slot measured 62 s and 116 s on the maintainer's host, and 16.1 s at
// the 2026-09-29 reboot — and a pass from a yolo older than that rule still holds
// it that long. So a launch that has to wait SAYS so, and shows for how long, rather
// than sitting silent between the nix build and "Image load needed".
//
// nil in-jail: nothing inside a jail reaps the host's images, so there is
// nothing to serialise against and the lock file is not even on a shared
// filesystem there.
func (o *Options) lockHousekeepingFn() func() func() {
	if o.inJail() {
		return nil
	}
	return func() func() {
		path := HousekeepingLockPath()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return func() {}
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return func() {}
		}
		fd := int(f.Fd())
		if ferr := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); ferr != nil {
			if !errors.Is(ferr, syscall.EWOULDBLOCK) && !errors.Is(ferr, syscall.EAGAIN) {
				_ = f.Close()
				return func() {}
			}
			o.pr(o.Stderr).printf("[dim]Waiting for another launch's housekeeping pass "+
				"to finish (lock %s)...[/dim]", filepath.Base(path))
			waited := o.withStderrProgress("Waiting for the housekeeping lock", func() bool {
				return syscall.Flock(fd, syscall.LOCK_EX) == nil
			})
			if !waited {
				_ = f.Close()
				return func() {}
			}
		}
		return func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		}
	}
}

// HousekeepingStampPath is the debounce stamp of the housekeeping class named class
// (classDebounce): one file per class under BuildDir(), holding the Unix time its last
// completed pass ran.
func HousekeepingStampPath(class string) string {
	return filepath.Join(paths.BuildDir(), "last-"+class+"-reap")
}

// LoopholeStateHousekeepingClass is the macos-user slot's retired loophole-state class
// (reapRetiredLoopholeState), by its debounce name.
const LoopholeStateHousekeepingClass = "loophole-state"

// CacheHousekeepingClass is the shared cache's offered-tier measurement and purge
// (measureAndPurgeCache), by its debounce name.
const CacheHousekeepingClass = "cache"

// CacheSizeHousekeepingClass debounces capSharedCacheSize on its own stamp.
const CacheSizeHousekeepingClass = "cache-size"

// classDebounce is §5.3's "at most once per 24 h PER STORE CLASS", generalised
// from the image reap's single `last-image-reap` stamp exactly as the design
// says it should be: one stamp per class under BuildDir().
//
// WITHOUT THIS THE SLOT IS A PER-LAUNCH WALK. The cache class alone was measured
// at 369k files; running it on every launch is the cost §5.3's budget and
// debounce exist to bound, and it would show up as a launch that got slower for
// no visible reason.
//
// STAMP ON COMPLETION, never before: the slot's goroutine dies when the
// terminate arm calls os.Exit, so a pass can be cut mid-flight. A stamp written
// first turns one interrupted pass into a day of not running.
//
// ⚠ THE STAMP IS THE MACHINE'S, wherever the store it debounces is. The integration suite's
// run store keeps its own state/ (and so its own retired loophole-state archive) but links the
// machine's build/, so a developer's own launch earlier that day leaves a test's slot not due
// ("Housekeeping debounce stamps" in docs/reference/macos-user-suite-on-a-developer-mac.md): a test whose subject is a class's
// pass owns that class's stamp for its launch (HousekeepingStampPath).
func (o *Options) classDebounce(class string) (due bool, done func()) {
	stamp := HousekeepingStampPath(class)
	if !prune.DueForAutoImageReap(stamp, prune.AutoReapInterval, o.Now()) {
		return false, func() {}
	}
	return true, func() {
		// NOR WHILE A SIGNAL ENDS THE PROCESS. The arm stops every nix and refuses any started
		// after, so a pass finishing in its teardown had each `nix store delete` refused and did
		// nothing; it ran to its end, but it did not complete
		// (TestAPassASignalCutsShortLeavesItsClassDue).
		if _, ending := signalEndingTheProcess(); ending {
			return
		}
		// MkdirAll first: prune.RecordAutoImageReap discards its write error on
		// purpose (a failed stamp only means the next launch retries), which is
		// the safe direction but silently NEVER debounces on a machine whose
		// build dir does not exist yet — caught by
		// TestEachClassDebouncesSeparately on a fresh HOME.
		_ = os.MkdirAll(filepath.Dir(stamp), 0o755)
		prune.RecordAutoImageReap(stamp, o.Now())
	}
}

// reapSupersededStoreOutputs is OQ-BF3 on the launch path: delete yolo's own
// unrooted install-prefix and Go-build outputs by name.
//
// AUTOMATIC ONLY BECAUSE OQ-BF4 LANDED. The ruling made this conditional on
// every running jail's prefix having a durable root, and the reason is exact:
// before that, "unrooted" did not mean "unused", it meant "we have not been
// recording" — and deleting on that basis takes pid1's binary out from under a
// live jail. It reads the roots BF4 writes.
//
// Host-only. In-jail /nix/store is a read-only bind of the host's and the
// gcroots dir is unmounted, so a jail cannot tell rooted from unrooted and must
// not guess; the same refusal RunNixStoreGC already has.
func (o *Options) reapSupersededStoreOutputs(rt string, guard prune.Guard) {
	if o.inJail() {
		return
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce("store-outputs")
	if !due {
		return
	}
	buildDir := paths.BuildDir()
	rootDirs := []string{
		filepath.Join(buildDir, "roots"),
		filepath.Join(buildDir, "prefix-roots"),
	}
	run := o.pruneRunFunc()
	// ASK THE RUNTIME FIRST, and decline entirely if it cannot answer. A prefix a
	// live jail is executing from is not superseded, whether or not anything
	// rooted it — see SupersededStoreOutputs' inUse guard for the upgrade window
	// this closes. "No running jails" and "I cannot tell" must not be the same
	// answer when the action is deleting a store path.
	live := prune.LiveYoloContainers(rt, run)
	inUseSources, srcKnown, _ := prune.LivePrefixSources(rt, live, prune.PrefixBinMountDest, run)
	if !srcKnown {
		return // not stamped: the next launch retries
	}
	inUse := map[string]bool{}
	for src := range inUseSources {
		if sp := prune.PrefixStorePathOf(src); sp != "" {
			inUse[sp] = true
		}
	}
	candidates := prune.SupersededStoreOutputs("/nix/store", rootDirs, inUse, prune.StoreOutputGrace, o.Now())
	if len(candidates) == 0 {
		done()
		return
	}
	removed := prune.DeleteSupersededStoreOutputsGuarded(candidates, true, run, guard, rootDirs)
	done()
	if len(removed) > 0 {
		o.housekeepingNote("store outputs: reclaimed %d superseded path(s)", len(removed))
	}
}

// reapSmallAutomaticClasses is §5.2's fourth automatic row — agent staging
// orphans and retired loophole state. Kilobytes to hundreds of MB, tri-state
// gated already, and listed in the mapping as "in the slot" for both the first
// pass and the steady state.
//
// SMALL IS WHY THEY ARE HERE, not why they are optional. 443 dirs / 36.5 MiB and
// 6 generations / 1.9 MiB were measured; the reason to reclaim them
// automatically is that they have complete evidence and a trivial regeneration,
// which is P3, and the reason they were never reclaimed is the same one that let
// 404 GiB accrue — nothing ran the reaper.
//
// The captures class runs through capturesAuthority() in runStorePass (and in
// runMacosUserHousekeeping), sharing prune.DefaultCaptureRecords / o.CaptureRecords.
func (o *Options) reapSmallAutomaticClasses(rt, launchingCname string, guard prune.Guard) {
	if o.inJail() {
		return
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce("small-classes")
	if !due {
		return
	}
	run := o.pruneRunFunc()
	live := prune.LiveYoloContainers(rt, run)
	if !live.Known {
		// Tri-state, unchanged: a staging dir belonging to a jail we cannot see
		// is not an orphan. Not stamped — the next launch retries.
		return
	}
	// THE KNOWN SET IS live ∪ tracked ∪ THIS LAUNCH ∪ SESSIONS, and each term earned
	// its place by something breaking without it.
	//
	// TRACKED was in PruneOrphanAgentStaging's contract from the start — "a name is
	// an orphan only when it is neither live nor tracked" — and `yolo prune`'s call
	// site honored it while THIS one did not, so the automatic sweep was strictly
	// more destructive than the manual one. A stopped-but-tracked jail lost the
	// briefing its next start would have reused.
	//
	// ⚠ THIS LAUNCH'S OWN NAME, because the sweep ran inside the launch that had
	// just staged into that directory. stagePacks writes its pack tree under
	// AGENTS_DIR/<cname> early (run.go), the container is not created until the very end, and this slot
	// sits between them — so the jail was neither live nor tracked at exactly the
	// moment its own staging was judged an orphan. Measured 2026-09-09 on a real
	// host: `Error: statfs …/agents/yolo-yolo-jail-887995ca/packs: no such file or
	// directory`, after auto-capture held the slot open long enough for the window
	// to matter.
	//
	// ⚠ THE LAUNCHING NAME IS NOT THE WHOLE PROTECTION, and must not be read as it.
	// It only ever covers the sweep that runs INSIDE the launch it belongs to, and the
	// launch that failed was not that: AUTO-CAPTURE runs a full Run of its own per
	// installer program (internal/cli.runCaptureJail), so the sweep that judged
	// 887995ca an orphan was passed the CAPTURE jail's cname, from a launch whose slot
	// legitimately knew nothing about the outer one. The cross-launch half is
	// stagePacks stamping AGENTS_DIR/<cname>'s own mtime (touchAgentStagingDir), which
	// arms the age floor below for every sweeper in every process.
	//
	// The age floor did not save it and could not, BEFORE that stamp existed: it reads
	// AGENTS_DIR/<cname>'s mtime, and staging creates the `packs` CHILD, which on a
	// relaunch leaves the parent's mtime at whatever a previous session left.
	// Directories on that host carried mtimes weeks old with a freshly staged `packs`
	// inside.
	//
	// ⚠ The slot's own header comment claims it "runs late enough that this launch's
	// own container is visible". That is true of the IMAGE and false of the
	// container, which is created after every housekeeping class has run. Do not
	// restore a version of this that relies on it.
	//
	// ⚠ AND EVERY HOST-SERVICES SESSION'S, the fourth term (prune.SessionStagingNames). A
	// macos-user session has no container, so neither the live set nor a tracking file names it,
	// and its staging is in use for as long as its sandbox runs: on a Mac running that backend
	// beside this one, this sweep would read a live session's staging as an orphan once it was an
	// hour old (INFERRED from the code; the human check is such a session beside a container
	// launch).
	// The sessions are listed the way the live set is asked, tri-state: a listing that cannot run
	// declines the sweep, unstamped.
	sessionNames, sessionsKnown := prune.SessionStagingNames(paths.AgentsDir(), paths.HostServicesBase(o.IsMacOS))
	if !sessionsKnown {
		return
	}
	known := prune.TrackedContainerNames(paths.ContainerDir())
	for name := range live.Names {
		known[name] = struct{}{}
	}
	for name := range sessionNames {
		known[name] = struct{}{}
	}
	if launchingCname != "" {
		known[launchingCname] = struct{}{}
	}
	// Each removal under the shared lock (guard), rechecking that the dir is still past the
	// age floor and still untracked (prune.PruneOrphanAgentStagingGuarded).
	_, dirs, _ := prune.PruneOrphanAgentStagingGuarded(paths.AgentsDir(), known, live.Known,
		time.Hour, true, o.Now(), guard, paths.ContainerDir())
	mountSources, mountsKnown := prune.LiveMountSourceSet(rt, live, run)
	_, subdirs, _ := prune.PruneStaleAgentSubdirsGuarded(paths.AgentsDir(), known, mountSources,
		live.Known, sessionsKnown, mountsKnown, time.Hour, true, o.Now(), guard)
	_, gens, _ := prune.PruneRetiredLoopholeStateGuarded(filepath.Join(paths.GlobalStorage(), "state"),
		hostArchiveKeepInSlot, true, guard)
	done()
	if dirs+subdirs+gens > 0 {
		o.housekeepingNote("small classes: reclaimed %d agent staging dir(s), %d stale subdir(s), %d loophole state generation(s)",
			dirs, subdirs, gens)
	}
}

// reapFlakeBundleGenerations collects the staged flake-bundle generations no
// running jail is mounting.
//
// It is the collector the generations design owes: `just install` no longer
// rewrites the bundle in place (which deleted a running jail's binaries — see
// internal/flakebundle), it stages a new generation and swaps a symlink, so the
// old ones accumulate instead. One generation is ~200 MB of binaries.
//
// SAME TRI-STATE AS EVERY OTHER REAP HERE, and for the sharpest version of the
// reason: the thing being deleted is the directory some jail's pid1 is executing
// out of. LivePrefixSources asks the runtime which directory each live container
// mounts at /opt/yolo-jail/bin; if it cannot answer, this declines and does not
// stamp, so the next launch retries.
//
// Host-only. In-jail, the state dir is the jail's own and holds no generations a
// host install staged.
func (o *Options) reapFlakeBundleGenerations(rt string, guard prune.Guard) {
	if o.inJail() {
		return
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce("bundle-generations")
	if !due {
		return
	}
	run := o.pruneRunFunc()
	live := prune.LiveYoloContainers(rt, run)
	sources, known, _ := prune.LivePrefixSources(rt, live, prune.PrefixBinMountDest, run)
	if !known {
		return // not stamped: the next launch retries
	}
	removed := flakebundle.ReapGuardedKeep(paths.FlakeBundleDir(), sources, known, true, o.Now(), prune.ProcessExes, flakebundle.FlakeBundleKeep, guard)
	done()
	if len(removed) > 0 {
		o.housekeepingNote("flake bundle: reclaimed %d superseded generation(s)", len(removed))
	}
}

// reapDevBundles collects the development bundles `just dev` published that nothing uses any
// more (prune.PruneDevBundles: the newest prune.DevBundleKeep, anything a running jail mounts and
// anything a live process executes out of are kept).
//
// NOT host-only, unlike the flake-bundle class: a developer running `just dev` inside a jail
// publishes into the jail's own state dir, and a nested launch's slot runs in that jail, whose
// runtime and process table are the ones that can say what is in use. Declines, unstamped, when
// either cannot be asked.
func (o *Options) reapDevBundles(rt string, guard prune.Guard) {
	if o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	if !prune.DevBundleOSCanAnswer() {
		// An OS whose sweep can never remove a bundle (macOS): skip outright rather than ask the
		// runtime on every launch for an answer that cannot change. `yolo prune` names the by-hand
		// removal there.
		return
	}
	due, done := o.classDebounce("dev-bundles")
	if !due {
		return
	}
	run := o.pruneRunFunc()
	live := prune.LiveYoloContainers(rt, run)
	ev := prune.DevBundleEvidence(rt, live, run, prune.DevBundleProcStarts)
	r := prune.PruneDevBundles(prune.DevBundlesDirUnder(paths.GlobalStorage()), prune.DevBundleKeep, ev,
		true, o.Now(), guard)
	if r.Unknown != "" || r.Declined != "" {
		return // not stamped: the next launch retries
	}
	done()
	if n := r.RemovedCount(); n > 0 {
		o.housekeepingNote("dev bundles: reclaimed %d unused development bundle(s), %s", n, prune.FmtBytes(r.Bytes))
	}
}

// hostArchiveKeepInSlot mirrors `yolo prune`'s hostArchiveKeep. Spelled here
// rather than exported from prune because it is that command's flag default, and
// the slot must not silently change what a manual prune keeps.
const hostArchiveKeepInSlot = 3

// reapImageTars is §5.2's second automatic row, and the one I first left out of
// the slot: image tars on a streaming runtime.
//
// It is automatic on the same footing as the rest — evidence complete (the
// runtime streams, so a tar is one-shot), regeneration is a build — and the
// number comes from the runtime, not from here: prune.ResolveImageCacheKeep is
// 0 on podman since OQ-BF6 and 3 on Apple Container, which cannot stream.
//
// ZERO RETAINED IS NOT ZERO READABLE. This bounds what is KEPT; the offline
// fallback still loads whatever tar exists (image.newestTars). A change that
// "finished" this by removing the reader would break the safety net OQ-DF1
// deliberately kept.
func (o *Options) reapImageTars(rt string, guard prune.Guard) {
	if o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce("image-tars")
	if !due {
		return
	}
	keep := prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, rt)
	bytes, files := prune.PruneImageCacheGuarded(filepath.Join(paths.GlobalStorage(), "cache", "images"), keep, true, guard)
	// An interrupted archive delivery's directory (image-delivery/) is the same
	// kind of bytes, reclaimed on the same debounce.
	db, dn := prune.PruneImageDeliveryGuarded(paths.ImageDeliveryDir(), true, guard)
	bytes, files = bytes+db, files+dn
	done()
	if files > 0 {
		o.housekeepingNote("image tars: reclaimed %s (this runtime streams, so it keeps %d)",
			prune.FmtBytes(bytes), keep)
	}
}

func (o *Options) reapPackTrees(guard prune.Guard) storegc.Result {
	if o.inJail() {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "in-jail"}
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "opted out"}
	}
	due, done := o.classDebounce("pack-trees")
	if !due {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "debounced"}
	}
	res := prune.PrunePackTrees(paths.PacksDir(), packsrc.LockPath(paths.UserConfigPath()), o.Now(), true, guard)
	if res.Declined != "" {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: res.Declined}
	}
	done()
	if n := res.RemovedCount(); n > 0 {
		o.housekeepingNote("pack trees: reclaimed %s across %d tree(s)", prune.FmtBytes(res.Bytes), n)
	}
	return storegc.Result{Verdict: storegc.VerdictDone}
}

// reapStagedPackTrees reclaims the configured-pack snapshots in staged-packs/ that no process
// holds a lease on (prune.PruneStagedPackTrees: a held or unprobeable lease keeps its tree, and
// a final tree with no lease file at all is kept). Debounced like the other pack-tree classes.
func (o *Options) reapStagedPackTrees() storegc.Result {
	if o.inJail() {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "in-jail"}
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "opted out"}
	}
	due, done := o.classDebounce("staged-packs")
	if !due {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "debounced"}
	}
	res := prune.PruneStagedPackTrees(packload.StagedPacksDir(), true, o.Now())
	if res.Declined != "" {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: res.Declined}
	}
	done()
	if n := res.RemovedCount(); n > 0 {
		o.housekeepingNote("staged pack trees: reclaimed %s in %d tree(s)", prune.FmtBytes(res.Bytes), n)
	}
	return storegc.Result{Verdict: storegc.VerdictDone}
}

func (o *Options) reapHostFloor() storegc.Result {
	if o.inJail() {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "in-jail"}
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "opted out"}
	}
	due, done := o.classDebounce("host-floor")
	if !due {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "debounced"}
	}
	// Deselected entries first: a declined selection (an incomplete pack set) retains everything
	// and is this family's Unknown, never a reclaim (automatic-store-gc.md P1).
	removals, derr := prune.PruneHostFloorDeselected(paths.HostFloorDir(), true)
	if derr != nil {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: derr.Error()}
	}
	bytes, items, _, err := prune.PruneHostFloorLeased(paths.HostFloorDir(), true)
	if err != nil {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: err.Error()}
	}
	done()
	if len(removals) > 0 {
		o.housekeepingNote("host floor: removed %d deselected program entr(y/ies)", len(removals))
	}
	if items > 0 {
		o.housekeepingNote("host floor: reclaimed %s across %d superseded version(s)", prune.FmtBytes(bytes), items)
	}
	return storegc.Result{Verdict: storegc.VerdictDone}
}

func (o *Options) reapHostTrees() storegc.Result {
	if o.inJail() {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "in-jail"}
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "opted out"}
	}
	due, done := o.classDebounce("host-trees")
	if !due {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "debounced"}
	}
	bytes, items, _, err := prune.PruneHostTreesLeased(
		paths.HostTreesDir(),
		filepath.Join(paths.GlobalStorage(), "host-skills-manifest.json"),
		true,
	)
	if err != nil {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: err.Error()}
	}
	done()
	if items > 0 {
		o.housekeepingNote("host trees: reclaimed %s across %d superseded build(s)", prune.FmtBytes(bytes), items)
	}
	return storegc.Result{Verdict: storegc.VerdictDone}
}

func (o *Options) reapSkillImports(rt string, guard prune.Guard) storegc.Result {
	if o.inJail() {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "in-jail"}
	}
	if o.Getenv(autoReapOptOutEnv) != "" {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "opted out"}
	}
	due, done := o.classDebounce("skill-imports")
	if !due {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "debounced"}
	}
	run := o.pruneRunFunc()
	live := prune.LiveYoloContainers(rt, run)
	sessionNames, sessionsKnown := prune.SessionStagingNames(paths.AgentsDir(), paths.HostServicesBase(o.IsMacOS))
	liveKnown := live.Known && sessionsKnown
	if !liveKnown {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: "container runtime or sessions could not be enumerated"}
	}
	known := prune.TrackedContainerNames(paths.ContainerDir())
	for name := range live.Names {
		known[name] = struct{}{}
	}
	for name := range sessionNames {
		known[name] = struct{}{}
	}
	res := prune.PruneSkillImports(
		filepath.Join(paths.GlobalStorage(), "skill-imports"),
		known,
		liveKnown,
		paths.ContainerDir(),
		o.Now(),
		true,
		guard,
	)
	if res.Declined != "" {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: res.Declined}
	}
	done()
	if n := res.RemovedCount(); n > 0 || res.Compacted > 0 {
		o.housekeepingNote("skill imports: reclaimed %s across %d orphan partition(s), compacted %d store(s)",
			prune.FmtBytes(res.Bytes), n, res.Compacted)
	}
	return storegc.Result{Verdict: storegc.VerdictDone}
}

// reapSharedTreeCopies reclaims superseded and unleased verified patched-extension tree copies
// under the machine-wide root (paths.SharedTreeCopyRoot; STC-D1..D5). Per extension the newest valid
// copy is kept, and so is any copy a launch leases or a live podman container mounts.
//
// Podman's live mounts are read whenever rt is podman or podman is installed beside another
// backend. A podman that cannot answer declines the sweep (storegc.VerdictUnknown) rather than
// reading its unknown mounts as empty. With no podman installed, no podman container can mount a
// copy, so the mount set is known to be empty. A no-op inside a jail.
func (o *Options) reapSharedTreeCopies(rt string, guard prune.Guard) storegc.Result {
	if o.inJail() {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "in-jail"}
	}
	root := paths.SharedTreeCopyRoot()
	if root == "" {
		return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "no home"}
	}
	mountSources := map[string]bool{}
	if rt == "podman" || o.podmanInstalled() { // parity: NotApplicable — podman's liveness question is only asked where podman can hold a copy's mount; Apple Container and macos-user keep no podman mounts, so the reaper asks nothing there
		run := o.pruneRunFunc()
		srcs, ok := prune.LiveMountSourceSet("podman", prune.LiveYoloContainers("podman", run), run)
		if !ok {
			return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: "podman could not report its live mounts"}
		}
		mountSources = srcs
	}
	rep := prune.PruneSharedTreeCopies(root, mountSources, true, true, o.Now(), guard)
	if rep.Declined {
		return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: "shared tree-copy root could not be read"}
	}
	if rep.Removed > 0 {
		o.housekeepingNote("shared tree copies: reclaimed %s across %d copy(ies)", prune.FmtBytes(rep.Bytes), rep.Removed)
	}
	return storegc.Result{Verdict: storegc.VerdictDone}
}

// podmanInstalled reports whether podman is on PATH, through the injected LookPath when set.
func (o *Options) podmanInstalled() bool {
	if o.LookPath != nil {
		_, ok := o.LookPath("podman")
		return ok
	}
	_, err := exec.LookPath("podman")
	return err == nil
}

func (o *Options) reapHostArchiveBuckets(guard prune.Guard) {
	if o.inJail() || o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce("host-archive")
	if !due {
		return
	}
	var bytes int64
	var removed int
	run := func() {
		bytes, removed, _ = prune.PruneHostArchiveBuckets(
			filepath.Join(paths.GlobalStorage(), "archive"),
			hostArchiveKeepInSlot,
			true,
		)
	}
	if guard != nil {
		guard(func() bool { return true }, run)
	} else {
		run()
	}
	done()
	if removed > 0 {
		o.housekeepingNote("host archive: reclaimed %s across %d stamped generation(s)", prune.FmtBytes(bytes), removed)
	}
}

func (o *Options) reapSealedBuildCache(guard prune.Guard) {
	if o.inJail() || o.Getenv(autoReapOptOutEnv) != "" {
		return
	}
	due, done := o.classDebounce("sealed-build-cache")
	if !due {
		return
	}
	now := o.Now()
	res := prune.PurgeSealedBuildCache(
		paths.SealedBuildCacheDir(),
		30,
		true,
		now,
		guard,
		now.Add(prune.CachePurgeBudget),
	)
	done()
	if res.Files > 0 {
		o.housekeepingNote("sealed build cache: reclaimed %s across %d file(s)", prune.FmtBytes(res.Bytes), res.Files)
	}
}
