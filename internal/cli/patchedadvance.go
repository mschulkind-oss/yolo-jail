package cli

// patchedadvance.go is a PATCHED fork's ADVANCE (docs/reference/patched-forks.md §6, §7; PF-D8,
// PF-D10, PF-D20, PF-D23, PF-D25): the act that takes a candidate to a GOOD BUILD — check the
// upstream (throttled), replay the series down the walk's list on the host, build the newest fit in
// the sealed capture jail, and, once that build is admitted, move the good build — and the decision
// of what the jail is handed.
//
// THE TERMS are the design's, defined there: the CHECK reads the upstream for a newer candidate;
// the WALK'S LIST is the entries an advance may build, newest first; the REPLAY makes the series
// commits at its base and picks them onto an entry; the NEWEST FIT is the first entry the series
// replays onto cleanly; the GOOD BUILD is this machine's record of the last build of the fork it
// admitted; a candidate is PENDING when the advance should build it; HELD means what runs is not
// following.
//
// # The ratchet, in one rule
//
// What runs moves only once a build is admitted (P2): a newer upstream that does not apply or
// build leaves the good build in place (PF-D8) — but STOPS the act (PF-D81 for a series that does
// not apply; OQ-PPX3, 2026-10-16, for a build that fails, failedNewerBuild; PD-NF1, the same day,
// for one of yolo's own build steps — the build jail not starting, a lock wait that runs out, an
// error replaying the series — yoloStepFailure and replayFailure): the good build runs in its place
// only under a recovery hatch the user set or an `agent_updates` hold, never on its own, since a
// warning can be missed. An upstream that cannot be reached is no failure: what is here runs, and
// the act says it could not check. The good build SERVES when its series digest and
// recipe are the manifest's and its store entry is there; a user's own edit to the series, `build`
// or `produces` is not held (PF-D23): nothing serves until the edited series builds, at the newest
// fit or, failing that, at its own base.
//
// # The base, when nothing serves (§6.4, PF-D23, PF-D40)
//
// With nothing to serve — a first advance, the user's own edit, the good build's entry gone — the
// series is built at its own base when the followed branch contains it and nothing better runs: the
// list holds nothing newer than the base, nothing on it takes the series, the walk stopped on an
// apply error, or the newest fit failed to build, in this same advance. The fit is tried again at
// every later fresh launch while nothing serves, and on its back-off once the base does.
//
// # Who runs it, and how a Ctrl-C ends it
//
//   - A FRESH JAIL LAUNCH, in its fork-build slot (run's forkDeliveriesFor, through
//     buildForksForLaunch), never on an attach or in a jail. It waits for the advance (PF-D25):
//     with a good build serving, under an INTERRUPT SCOPE (run.InterruptScope), so a Ctrl-C ends
//     the advance — the check's and the walk's git, the build lock's wait, and the build jail,
//     which runs as a child process of its own for that reason (forkbuildchild.go) — and the jail
//     starts on the good build; the build itself is bounded at forkBuildWaitBound. A FIRST
//     advance has nothing to start on, so it runs as a plain fork's build does and a Ctrl-C ends
//     the launch (§7). Every build a jail launch runs is that child, a first advance's included,
//     outside any interrupt scope then, so its output can be kept off the terminal: the launch
//     shows it as one progress line (advanceOptions.report, buildreport.go, PF-D79).
//   - ONE CTRL-C ENDS THE ACT'S WHOLE WAIT (PF-D57): an act that runs several advances — every
//     patched fork, then every patched extension, at a jail launch; the extensions, then the
//     program, at `yolo host`; all of them at `yolo host apply --assert` — shares one act interrupt
//     (advanceOptions.act), and an advance that begins after a Ctrl-C ended an earlier one checks and
//     builds nothing: the good build is handed, or, with nothing serving, nothing is, naming the act
//     that builds it (actStopped).
//   - `yolo capture <bin>` (force): the check forced, the pending candidate built ignoring a
//     back-off, and with none pending the good build's own inputs rebuilt; through the swap.
//   - THE HOST FLOOR'S INSTALL (§9, PF-D14): `yolo host -- <bin>` and `yolo host apply --assert`,
//     through the floor's Advance (internal/cli's hostfloor.go). A launch's advance in every rule
//     above — it waits, interruptibly while a good build serves (PF-D25) — whose lines name `yolo
//     host` and its next launch rather than a jail (advanceOptions.host), and which hands nothing:
//     the floor installs the good build the record names once the advance returns. The floor's own
//     installed copy of the series as it stands serves as a good build does (advanceOptions.installed,
//     PF-D55): it keeps running whatever the advance does, so the advance is interruptible, honors a
//     back-off and never builds the series' base in its place, and a good build that copy already is
//     is not built again for want of its store entry.
//
// # Locks (§6.6, PF-D17)
//
// The build's lock, then the fork's record lock, then the mirror lock, and nothing waits for an
// earlier one while it holds a later one: the check takes the record lock and the mirror's inside
// it (packsrc.CheckPatched); the walk takes the mirror's alone; the build act takes the build lock
// and, inside it, the waiter's re-read and the replay into src/ (the mirror's), and then, still
// inside it but after the build, the move, the failure record, the hand and the reap, under the
// record lock (buildMode.settle). So a waiter that takes the build lock next reads the winner's
// result, and a move's reap sees another advance's admitted build as building until it is settled.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// advanceOptions is who runs an advance, and how.
type advanceOptions struct {
	// bypassCommand is the operation a patch failure's Bypass line names, when the caller is not one
	// patchBypass derives it for: `yolo host apply --assert`, or `yolo host -- <bin>` for a patched
	// extension, whose own key names no bin.
	bypassCommand string
	// platform is the build's platform: the jail's.
	platform string
	// imagePackages is the launch's effective `packages:`, which each sealed build asks for (nil: not carried).
	imagePackages []any
	// parentLaunch is what the launch has proved, for a build's child (forkBuild.parentLaunch).
	parentLaunch func(context.Context) *run.ParentLaunch
	// runtime is the backend the jail runs on ("" when not a launch), for the line a build jail the
	// runtime would not start gets (Apple Container's, §9).
	runtime string
	// workspace is the launch's, whose launch.log a failed build's line names; "" for none.
	workspace string
	out, errw io.Writer
	// backgroundErrw is the real detached-process error stream, used for typed application failures
	// before a later tree lane's ordered host report can flush.
	backgroundErrw io.Writer
	color          bool
	// launch is a fresh jail launch's advance: the check throttled, a back-off honored, the wait
	// interruptible while a good build serves.
	launch bool
	// checkOnly performs the upstream check and candidate replay but deliberately does not start a
	// build child. Apple Container uses it whenever liveness does not prove a build jail safe.
	checkOnly       bool
	checkOnlyReason string
	// force is `yolo capture <bin>`'s: the check forced, a back-off ignored, the good build's own
	// inputs rebuilt when nothing is pending, the build lock not waited for.
	force bool
	// freshCheck is an explicit launch freshness request. It forces a post-registration check but
	// keeps force's rebuild and lock semantics unchanged.
	freshCheck       bool
	freshBoundary    packsrc.CheckStart
	freshBoundaryErr error
	freshIdentity    string
	// hand records what the launch hands its jail (run.ForkBuildRequest.Hand), under the record
	// lock; nil records nothing.
	hand func(bin string, h run.HandedFork) error
	// host is the HOST: the host floor's install act for a patched fork (§9, PF-D14: `yolo host --
	// <bin>`, or `yolo host apply --assert`), or the host's own render of a patched extension
	// (`yolo host apply`, PPX-D11). With launch set, it is a launch's advance in every rule (the check
	// throttled, a back-off honored, the wait interruptible while a good build serves: PF-D25); only
	// its lines differ, naming the host and its next act where a jail's name this jail and the next
	// fresh launch (PF-D50, PPX-D28).
	host bool
	// installed is the host floor's own copy of the program when it is a build of the series as it
	// stands — the copy a failed install keeps (PF-D8) — nil otherwise, and always for a jail, whose
	// program is a store entry, and for a patched extension. While no store entry of the good build
	// serves, it does (PF-D55).
	installed *installedCopy
	// act is the act this launch's advance is one of (run.ActInterrupt, PF-D57): a jail launch's
	// fork-build slot, a `yolo host -- <bin>`, a `yolo host apply --assert`. Its interrupt scope is
	// the act's, and once a Ctrl-C has ended any advance of the act, a later one checks and builds
	// nothing (actStopped). nil for an advance that is an act of its own.
	act *run.ActInterrupt
	// pool, ctx and started are a HOST ACT'S PARALLEL ADVANCE's (treepool.go, XB-D39): the bounds on
	// its checks and builds; the context of the one interrupt scope the whole pool runs under, which
	// this advance reads in place of opening a scope of its own (one per concurrent advance would catch
	// a Ctrl-C in the innermost alone); and the line its build says at once. All nil outside a pool,
	// and at a jail launch, whose pool is slot's.
	pool      *advancePool
	ctx       context.Context
	coalescer *packsrc.CheckCoalescer
	// operationCtx carries ordinary host/Floor work cancellation and values without claiming an
	// externally owned runner lane or suppressing the launch's interrupt scope.
	operationCtx context.Context
	// readOnlyInitialization keeps the Floor's initial authority/recovery read in memory. The later
	// local detached/opaque authority probe remains enabled and retains its own recording policy.
	readOnlyInitialization bool
	started                func()
	// report is a jail launch's build report (buildreport.go, PF-D79): each build's start line
	// carrying what the lines before it said, its build jail always the fork-build-jail child with
	// every stream kept off the terminal, and the move line that build's result line. nil — `yolo
	// capture`, `yolo host` and `yolo host apply` — prints each line as its own and streams the build
	// jail's output.
	report *buildReport
	// slot is this advance's key in a jail launch's build pool (buildpool.go, XB-D10, set with
	// report): the pool's one interrupt scope, which this advance runs under rather than opening its
	// own, its first advance included (PF-D80), the check slot its check waits for, and the build slot
	// its walk and build wait for. nil runs the advance as an act of its own.
	slot *poolItem
	// admitGuard revalidates the scheduler generation and current user-config authorization while
	// serializing successful record publication. Nil preserves foreground and legacy callers.
	admitGuard func(commit func() error) error
	// background is the BACKGROUND ADVANCE's (backgroundadvance.go; docs/design/pi-extension-store-
	// builds.md §7.4, XB-D19), set with launch and a pool's lane: it runs for the next fresh launch,
	// which its lines name; it tries each lock once — the check's record and mirror locks, the walk's
	// mirror lock, the build's lock — and skips the key when one is held (§6.2 rule 5), while its
	// completed build's settle record write waits (rule 1); a stopped build jail is removed by name.
	// sharedOwned marks the detached production lane; requesters must not recurse into it.
	sharedOwned          bool
	sharedForegroundOnly bool
	// sharedAutomatic attaches a scheduler request to the same production lifetime as updates.
	sharedAutomatic              bool
	sharedSubscriptionGeneration uint64
	background                   bool
}

// advanceActScope is the production ActInterrupt scope boundary. The pass-through default keeps
// scope ownership in run.ActInterrupt; its narrow seam lets caller-path tests count entry without
// replacing the signal arm.
var advanceActScope = func(act *run.ActInterrupt, fn func(context.Context)) os.Signal {
	return act.Scope(fn)
}

// installedCopy is a copy of the program that runs outside the capture store: the host floor's
// installed build (advanceOptions.installed).
type installedCopy struct {
	// commit and recipe are what it is a build of: the upstream commit, and the recipe hash with the
	// series digest in it.
	commit, recipe string
	// label is what a line names it: "v1.1.0 (3f2a9c1e) + 2 patches".
	label string
}

// advanceResult is what an advance did.
type advanceResult struct {
	pending *appleBuildPending
	// admissionErr is a transient shared-demand authorization contention that the owning worker retries.
	admissionErr error
	// delivery is what the jail is handed: the good build's store key, or why there is none.
	delivery entrypoint.ForkDelivery
	// built is true when this advance admitted a build (`yolo capture`'s success).
	built bool
	// failed is true when the act's own work failed (`yolo capture`'s exit status): a build, a
	// replay, a check that names nothing, or no fit.
	failed bool
	// bypassed is a foreground explicit skip authorized by a proved compatible serving build.
	bypassed bool
	// operationError is an independently failed current check, retained beside a bypass result.
	operationError string
	// patchFailure is the current classified failure, carried beside any compatible delivery.
	patchFailure *packsrc.PatchFailure
	// patchFailureSaid is true when this advance printed patchFailure's error block itself
	// (reportPatchFailure), so a caller that also reports failures does not print it a second time.
	patchFailureSaid bool
	// continuingSaid is true when this advance printed the bypass's CONTINUING line itself, so a
	// caller that also says what continues (the host floor's preparation) does not say it again.
	continuingSaid bool
	// lost is true when this advance's admitted build lost the swap to a newer check's (§6.1).
	lost bool
	// gone is why this advance's admitted build could not be moved to: it left the store first.
	gone error
	// fellShort is true when the build act came to nothing a later step can use: a failed build,
	// another's failure taken, or a source that could not be put in place (the base follows, PF-D23).
	fellShort bool
	// good is the good build delivery.Key is the entry of, nil when there is none: what a patched
	// extension's per-launch copy and its lines name.
	good *packsrc.GoodBuild
	// What a BACKGROUND ADVANCE's outcome record carries for the next launch's line (XB-D20): from and
	// to, the good build a move left and the one it moved to; failWhat, failErr and retryAt, a failed
	// build's, with its back-off's end; skipped, why a held lock skipped the key; retained, why a build
	// jail not known gone kept its staging and the candidate pending; and problem, a check that could
	// not run or found nothing to build, one line.
	from, to          string
	failWhat, failErr string
	retryAt           time.Time
	skipped           string
	retained          string
	problem           string
}

// freshFailure preserves failure independently of any old-good delivery.
func (r advanceResult) freshError() error {
	if r.pending != nil {
		return r.pending
	}
	return nil
}

func (r advanceResult) freshFailure() string {
	if !r.failed {
		return ""
	}
	for _, reason := range []string{r.operationError, r.problem, r.delivery.Reason, r.failErr} {
		if reason != "" {
			return reason
		}
	}
	if r.patchFailure != nil {
		return r.patchFailure.Error()
	}
	return "the explicit preparation did not complete successfully"
}

// forkDelivery returns the program answer while preserving current-operation evidence even when
// the record callback or a later delivery step failed.
func (r advanceResult) forkDelivery() entrypoint.ForkDelivery {
	delivery := r.delivery
	if r.patchFailure != nil {
		delivery.PatchFailure = r.patchFailure
	}
	return delivery
}

// patchedNow and patchedYoloVersion (patchedfork.go) are the advance's clock and yolo version too.

// patchedAdvanceStore is the pack store an advance checks and replays through: the launch's (its
// fetch budget, and no terminal for git) for a launch, the user's terminal for `yolo capture`.
var patchedAdvanceStore = func(launch bool) *packsrc.Store {
	if launch {
		return packsrc.LaunchStore(paths.PacksDir())
	}
	return patchedForkStore()
}

// advance is one advance's state.
type advance struct {
	f      packload.Fork
	o      advanceOptions
	pr     richtext.Printer
	epr    richtext.Printer // errw's, for the warnings
	packs  *packsrc.Store
	store  *capture.Store
	series *packsrc.Series
	recipe string
	in     packsrc.CheckInputs
	repo   string
	subdir string
	yolo   string
	ctx    context.Context // the effective work context: operation parent, owned lane, or scoped merge
	// serving is the good build the advance started with, when it serves (its store entry).
	serving *capture.Entry
	// legacyGood is an in-memory pre-migration identity whose old receipt still serves a read-only
	// Floor initialization; a normal advance durably re-keys it before this pointer is needed.
	legacyGood *packsrc.GoodBuild
	// installed is the host floor's copy that serves when no store entry does (PF-D55): set only with
	// serving nil, and only when it is a build of the recipe as it stands.
	installed *installedCopy
	rec       *packsrc.CheckRecord
	// seq is the sequence number of the check the walk's list came from.
	seq int64
	// boundHit is set by the child build runner when the build ran past forkBuildWaitBound.
	boundHit                       bool
	patchFailure                   *packsrc.PatchFailure
	failureReported                bool
	backgroundAuthorityUnavailable string
	replayBinding                  *packsrc.ReplaySnapshot
	repairToken                    *backgroundRepairToken
	// replayRecordAuthorized distinguishes a settled walk from a successfully changed, guarded
	// record for its current binding; only the latter may clear an older ApplyErr in finish.
	replayRecordAuthorized bool
	// build began (PF-D44): the walk and the build's replay into src/ share one bound, and the
	// series' base, built after a walk or a build that came to nothing, has one of its own.
	replaySpent time.Duration
	// walked is set once a walk of the list ran to its end, and applyErr is the apply error it, or
	// the build's own replay, ended in (PF-D45): finish records the one, or clears the record's.
	walked   bool
	applyErr *packsrc.ApplyError
	// thenBase is set while a build runs whose failure sends this advance on to the series' base
	// (PF-D23), so its failure's lines say that rather than the steps; ownLock is that build's lock.
	thenBase bool
	ownLock  string
	// why is, with a report, what the line before a build says without one — the upstream moved,
	// the series was edited, the good build is gone, no build yet — for the build's start line.
	why string
	// inFlight is the build under way's share of the report, nil between builds and without a
	// report.
	inFlight *buildRun
	// stopSaid is set once actStopped has said that a Ctrl-C ended this advance, which the pool's
	// interruptedLine then does not say again.
	stopSaid bool
	// problem is a check's failure as its warning said it, one line, which finish carries to the
	// result (advanceResult.problem).
	problem string
	// operationError is a current check's fetch failure, retained separately from a patch bypass.
	operationError string
	// THE WALK-BACK (docs/reference/patched-forks.md §8.6): builds counts the builds this run
	// started, against walkBackBuilds; tried the entries it replayed or built; walkingBack is set while
	// the walk-back replays an older entry, whose conflict is recorded without its own error block;
	// walkBackHold is the hold the build under way records once it is admitted; slotHeld says the
	// pool's build slot is already this advance's.
	builds       int
	tried        map[string]bool
	walkingBack  bool
	walkBackHold *packsrc.WalkBackHold
	slotHeld     bool
}

// walkBackBuilds is the walk-back's budget (OQ-PBR4): at most this many builds per key per run, the
// newest's own and the series' base each counting as one.
const walkBackBuilds = 3

// baseWhy is why an advance builds the series at its own base (§6.4), baseNone when it does not.
type baseWhy int

const (
	baseNone baseWhy = iota
	// baseEmpty: the branch has no version newer than the series' base (PF-D27): nothing is held.
	baseEmpty
	// baseUntagged: the branch carries no version tag the release rule reads at all (PF-D60): the
	// series stays at its base until a tag appears or `follow` changes, which the build's line says.
	baseUntagged
	// baseNoFit: nothing on the walk's list takes the series.
	baseNoFit
	// baseApplyErr: the walk stopped on an apply error before it found a fit.
	baseApplyErr
	// baseBuildFailed: the newest fit's build failed, or could not be put in place.
	baseBuildFailed
)

// replayElapsed is how long a replay begun at start took: a var so a test can stand in for a slow
// one.
var replayElapsed = time.Since

// advancePatchedFork runs f's advance and returns what its jail is handed.
func advancePatchedFork(f packload.Fork, o advanceOptions) advanceResult {
	ctx := o.ctx
	if o.slot != nil {
		ctx = o.slot.context()
		if o.coalescer == nil && o.slot.pool != nil {
			o.coalescer = o.slot.pool.coalescer
		}
	}
	if o.launch && (o.freshCheck || o.sharedAutomatic) && !o.sharedOwned && !o.sharedForegroundOnly {
		a := &advance{f: f, o: o, pr: richtext.Printer{W: o.out, Color: o.color}, epr: richtext.Printer{W: o.errw, Color: o.color}}
		if o.freshBoundaryErr != nil {
			return a.freshRefusal("could not register a fresh check", o.freshBoundaryErr)
		}
		if o.act.Interrupted() {
			return a.freshRefusal("the preparation requester was interrupted", context.Canceled)
		}
		if ctx != nil {
			return a.waitSharedPreparation(ctx)
		}
		var result advanceResult
		sig := advanceActScope(o.act, func(scopeCtx context.Context) {
			workCtx, stopScope, cancelWork := mergeAdvanceOperationContext(o.operationCtx, scopeCtx)
			defer stopScope()
			defer cancelWork()
			result = a.waitSharedPreparation(workCtx)
		})
		if sig != nil {
			return a.freshRefusal("the preparation requester was interrupted", context.Canceled)
		}
		return result
	}
	if o.sharedOwned || o.sharedForegroundOnly {
		o.operationCtx = ctx
	}

	a, early := newAdvance(f, o)
	if early != nil {
		return *early
	}
	if a.o.freshBoundaryErr != nil {
		return a.freshRefusal("could not register a fresh check", a.o.freshBoundaryErr)
	}
	if o.freshCheck {
		identity, err := freshPreparationIdentity(f, o.platform)
		if err != nil || identity != o.freshIdentity {
			if err == nil {
				err = fmt.Errorf("selected source, series or recipe changed after request registration")
			}
			return a.freshRefusal("the selected inputs changed; no preparation was retargeted", err)
		}
	}
	if o.launch && (o.act.Interrupted() || ctx != nil && ctx.Err() != nil) {
		if o.freshCheck {
			return a.freshRefusal("the explicit preparation request was cancelled", context.Canceled)
		}
		return a.actStopped()
	}

	if o.launch && ctx != nil {
		// IN A POOL — a jail launch's build pool (buildpool.go), a host act's parallel advance
		// (treepool.go) — the pool's one interrupt scope is this advance's, so one Ctrl-C ends every
		// key's wait at once, whether or not a good build serves: the jail starts on what serves, or
		// without what nothing does, a first build's included (XB-D10, PF-D57, PF-D80).
		a.ctx = ctx
		a.packs.Ctx = ctx
		res := a.run()
		if ctx.Err() != nil && o.freshCheck {
			return a.freshRefusal("the explicit preparation request was cancelled", ctx.Err())
		}
		if ctx.Err() != nil && !res.built && !a.stopSaid {
			a.interruptedLine()
		}
		return a.withOperationCancellation(res)
	}
	if !o.launch || !a.serves() {
		return a.withOperationCancellation(a.run())
	}
	// A GOOD BUILD SERVES — or the floor's copy does (PF-D55) — so a Ctrl-C ends this advance and the
	// jail, or `yolo host`, starts on it (PF-D25), and the act's later advances begin none (PF-D57).
	var res advanceResult
	sig := advanceActScope(o.act, func(scopeCtx context.Context) {
		workCtx, stopScope, cancelWork := mergeAdvanceOperationContext(o.operationCtx, scopeCtx)
		defer func() {
			stopScope()
			cancelWork()
		}()
		a.ctx = workCtx
		a.packs.Ctx = workCtx
		res = a.withOperationCancellation(a.run())
	})
	if sig != nil && o.freshCheck {
		return a.freshRefusal("the explicit preparation request was cancelled", fmt.Errorf("interrupted by %s", sig))
	}
	if sig != nil && !res.built {
		// Every step that saw the interrupt ended in finish, which handed the good build.
		a.interruptedLine()
	}
	return res
}

func (a *advance) freshRefusal(problem string, cause error) advanceResult {
	if isSharedDemandStateLockHeld(cause) {
		return advanceResult{admissionErr: cause}
	}
	if cause != nil {
		problem += ": " + oneLineErr(cause)
	}
	spelling := "`yolo --update -- <command>`"
	if a.o.host {
		spelling = "`yolo host --update -- <command>`"
	}
	reason := fmt.Sprintf("%s could not be prepared freshly (%s) — retry with %s",
		a.f.Label(), problem, spelling)
	a.warn("%s", reason)
	return advanceResult{delivery: entrypoint.ForkDelivery{Reason: reason}, failed: true, problem: problem}
}

// withOperationCancellation retains cancellation evidence beside whatever the advance handed.
func (a *advance) withOperationCancellation(result advanceResult) advanceResult {
	if a.o.operationCtx == nil || a.o.operationCtx.Err() == nil {
		return result
	}
	message := a.o.operationCtx.Err().Error()
	if !strings.Contains(result.operationError, message) {
		if result.operationError == "" {
			result.operationError = message
		} else {
			result.operationError += "; " + message
		}
	}
	return result
}

// mergeAdvanceOperationContext retains the operation parent's values and deadline while forwarding
// scope cancellation. Stop and cancel are returned separately so cleanup can prevent a late scope
// callback from reaching work after its operation has returned.
func mergeAdvanceOperationContext(parent, scope context.Context) (context.Context, func() bool, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	workCtx, cancel := context.WithCancel(parent)
	stop := func() bool { return true }
	if scope != nil {
		stop = context.AfterFunc(scope, cancel)
		if scope.Err() != nil {
			cancel()
		}
	}
	return workCtx, stop, cancel
}

// interruptedLine says that a Ctrl-C ended this advance, and what the jail starts on: the good
// build, or — in a pool, whose scope a first advance runs under too (PF-D80) — nothing, until the
// next fresh launch builds it.
func (a *advance) interruptedLine() {
	f := a.f
	if a.o.slot.refused() {
		// The launch refuses for another program's patch series, and its ERROR block says so once;
		// a "not built" warning per skipped program would only repeat it.
		return
	}
	if a.serves() {
		a.pr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("%s: the update was interrupted — %s "+
			"%s; %s tries again", f.Label(), a.startsOn(), a.servingName(), a.next())))
		return
	}
	a.warn("%s: not built — a Ctrl-C ended %s's wait for its patched builds, and %s; %s builds it, or "+
		"`yolo capture %s` now", f.Label(), a.waiter(), a.hasNo(), a.next(), f.CaptureArg())
}

// actStopped ends an advance that an earlier advance's Ctrl-C in the same act stopped before it began
// (PF-D57): no check, no replay and no build, since the user asked once to stop waiting for the act.
// What serves is handed, as the interrupted advance hands its own; with nothing serving, nothing is,
// and the reason names the act that builds it — a first build would be a new wait, of up to
// forkBuildWaitBound, that the user had just declined.
func (a *advance) actStopped() advanceResult {
	f := a.f
	a.stopSaid = true
	if !(a.serves() && (run.PatchedForkHold(f) != "" || a.walkBackHolds())) {
		// A held serving build runs whatever is recorded (docs/reference/patched-forks.md §3.4, §8.6).
		failure := a.deliveryPatchFailure(false)
		if failure.State == "unavailable" {
			return a.unavailableDetachedAuthority(failure)
		}
		if failure.State == "failure" && failure.Failure != nil {
			return a.patchFailureResult(failure.Failure)
		}
	}
	if a.serves() {
		a.dim("%s: not checked — a Ctrl-C ended %s's wait for its patched builds; %s %s, and %s checks it",
			f.Label(), a.waiter(), a.startsOn(), a.servingName(), a.next())
		return a.finish(nil, forkBuild{}, 0, nil, "")
	}
	a.warn("%s: not built — a Ctrl-C ended %s's wait for its patched builds, and %s; %s builds it, or "+
		"`yolo capture %s` now", f.Label(), a.waiter(), a.hasNo(), a.next(), f.CaptureArg())
	r := a.finish(nil, forkBuild{}, 0, nil, fmt.Sprintf("%s was not built: a Ctrl-C ended the wait for its "+
		"patched builds — %s builds it, or `yolo capture %s` now", f.Label(), a.next(), f.CaptureArg()))
	r.failed = true
	return r
}

// newAdvance reads what f's advance starts from — its series, its recipe, its check record (or one
// recovered from the store) and the good build that serves — or, when the series cannot be read,
// the advance's whole result.
func newAdvance(f packload.Fork, o advanceOptions) (*advance, *advanceResult) {
	a := &advance{f: f, o: o, pr: richtext.Printer{W: o.out, Color: o.color}, epr: richtext.Printer{W: o.errw, Color: o.color},
		packs: patchedAdvanceStore(o.launch), store: &capture.Store{Dir: paths.CapturesDir()},
		yolo: patchedYoloVersion(), ctx: context.Background(), repo: mustRepo(f.Source), subdir: subdirOf(f.Source)}
	if o.background {
		// A BACKGROUND HOLDER NEVER WAITS (§6.2 rule 5): its check and walk try each lock once.
		bg := *a.packs
		bg.NoWait = true
		a.packs = &bg
	}
	if o.operationCtx != nil {
		// Ordinary operation context is evidence/cancellation, not ownership. Give this advance its own
		// shallow Store copy before loadOrRecover consumes the context, preserving every store policy.
		a.ctx = o.operationCtx
		if a.packs != nil {
			local := *a.packs
			local.Ctx = o.operationCtx
			a.packs = &local
		}
	}
	// A PATCH BRANCH NO CHECK HAS RESOLVED YET (docs/reference/patched-forks.md §3.5) reads as the unresolved
	// patch branch: its check fetches and resolves it, and the advance takes the resolved series once that
	// check has run (patchBranchResolved). Until then it stands for nothing a build carries.
	series, err := f.ReadSeriesFrom(a.packs)
	if packsrc.IsPatchBranchRecordError(err) {
		// A RECORD THAT CANNOT BE READ is recovered by loadOrRecover and started over by the check.
		series, err = packsrc.UnresolvedPatchBranchSeries(f.PatchBranch, f.PatchBranchDir), nil
	}
	if err != nil {
		// THE SERIES CANNOT BE READ (§8.1): nothing serves under PF-D23, since the manifest's recipe
		// is not known, and the reason names the file and its fix.
		a.warn("%s: %v", f.Label(), err)
		r := a.handReason(fmt.Sprintf("%s's patch series cannot be read (%v)", f.Label(), err))
		return nil, &r
	}
	a.series = series
	a.recipe = forkBuild{Fork: f, Series: series}.recipe()
	a.in, _, _, _ = f.CheckWant(series).Inputs()
	a.rec = a.loadOrRecover()
	if a.rec != nil && a.rec.PatchFailure != nil &&
		(a.rec.PatchFailure.Series != a.series.Digest || a.rec.PatchFailure.Inputs != a.in) {
		if !o.readOnlyInitialization {
			_ = a.packs.WithCheckRecord(f.Key(), nil, func(r *packsrc.CheckRecord, _ error, _ func() error) (bool, error) {
				if r.PatchFailure != nil && (r.PatchFailure.Series != a.series.Digest || r.PatchFailure.Inputs != a.in) {
					r.PatchFailure = nil
					return true, nil
				}
				return false, nil
			})
		}
		a.rec.PatchFailure = nil
	}
	if a.rec != nil && a.rec.Good != nil && a.rec.Good.Series == a.series.Digest && a.rec.Good.Recipe == a.recipe {
		a.serving = a.exactGood(a.rec.Good)
	}
	if a.serving == nil && o.installed != nil && o.installed.recipe == a.recipe {
		// THE FLOOR'S COPY SERVES (PF-D55): no store entry of the good build does, and the floor holds
		// a build of the series as it stands, which keeps running whatever this advance does.
		a.installed = o.installed
	}
	return a, nil
}

// records is the store used ONLY to settle a completed build's move or failure under its build
// lock. That compare-and-swap may wait (§6.2 rule 1); initialization, replay records and all other
// background work use a.packs and skip a busy lock (§6.2 rule 5).
func (a *advance) records() *packsrc.Store {
	if !a.packs.NoWait && (a.ctx == nil || a.ctx.Err() == nil) {
		return a.packs
	}
	s := *a.packs
	s.NoWait = false
	if a.ctx != nil && a.ctx.Err() != nil {
		s.Ctx = nil
	}
	return &s
}

func (a *advance) replaySnapshot() (packsrc.ReplaySnapshot, error) {
	return a.rec.ReplaySnapshot(a.in, a.series.Digest)
}

func (a *advance) recordReplay(snapshot packsrc.ReplaySnapshot, walk packsrc.WalkResult) packsrc.RecordReplayResult {
	a.replayRecordAuthorized = false
	result := a.packs.RecordReplay(snapshot, a.yolo, walk, patchedNow())
	if result.Err != nil && !errors.Is(result.Err, packsrc.ErrStaleReplay) {
		a.warn("%s: recording the replay: %v", a.f.Label(), result.Err)
	}
	if errors.Is(result.Err, packsrc.ErrStaleReplay) {
		fresh, err := a.packs.LoadCheckRecord(a.f.Key())
		if err != nil {
			a.patchFailure = nil
			result.Err = errors.Join(result.Err,
				fmt.Errorf("another yolo changed this fork's build record while this check ran, and the new record could not be read: %w", err), result.Failure)
			return result
		}
		a.rec = fresh
		if current := fresh.CurrentPatchFailure(a.in, a.series.Digest); current != nil {
			a.patchFailure = current
			result.Failure = current
			result.Err = nil
		} else {
			a.patchFailure = nil
			result.Failure = nil
		}
		return result
	}
	if result.Failure != nil {
		a.patchFailure = result.Failure
	}
	if result.Recorded && result.Err == nil {
		if fresh, err := a.packs.LoadCheckRecord(a.f.Key()); err == nil && fresh.Seq == snapshot.Seq && fresh.Read == snapshot.Inputs {
			a.rec = fresh
			a.patchFailure = fresh.CurrentPatchFailure(a.in, a.series.Digest)
			if next, err := a.replaySnapshot(); err == nil {
				a.replayBinding = &next
				a.replayRecordAuthorized = reflect.DeepEqual(fresh.PatchFailure, snapshot.Failure) &&
					reflect.DeepEqual(fresh.ApplyErr, snapshot.ApplyErr)
			}
		}
		if err := recordBackgroundPatchRepair(a.ctx, a.repairToken, a.packs, snapshot, a.yolo, walk, result, a.o.background); err != nil {
			a.warn("%s: the clean retry was saved, but yolo could not match it to the earlier patch failure (%v). The next launch checks again",
				a.f.Label(), err)
		}
	}
	return result
}

// deliveryPatchFailure consumes classified authority and, only when requested, locally retries one
// selected opaque legacy apply diagnosis. It never infers failure from legacy text.
// sourceReplay is the options for b's source replay, under the walk's bound snapshot. When ANOTHER
// YOLO PROCESS CHANGED THE CHECK AUTHORITY while the build waited for its lock or the source was
// replayed, recordSourceReplay has already reread the record into a.rec, and Rebind binds a fresh
// snapshot of it so replayIntoSource replays again, as walk does: nothing stale is trusted.
func (a *advance) sourceReplay(b forkBuild) sourceReplayOptions {
	snapshot := *a.replayBinding
	return sourceReplayOptions{Snapshot: &snapshot,
		Record: func(w packsrc.WalkResult) packsrc.RecordReplayResult {
			if replayRecordHook != nil {
				replayRecordHook()
			}
			return a.recordSourceReplay(snapshot, w)
		},
		Rebind: func() error {
			// What the build replays must still be an entry of the reread check, under the same series.
			if a.rec == nil || a.rec.Check == nil || a.series == nil || !onList(a.rec.Check.List, b.Entry.Commit) {
				return packsrc.ErrStaleReplay
			}
			next, err := a.replaySnapshot()
			if err != nil {
				return fmt.Errorf("rebinding the source replay to its reread check: %w", err)
			}
			snapshot = next
			a.replayBinding = &next
			return nil
		}}
}

func (a *advance) recordSourceReplay(snapshot packsrc.ReplaySnapshot, walk packsrc.WalkResult) packsrc.RecordReplayResult {
	if a.replayBinding == nil || !reflect.DeepEqual(*a.replayBinding, snapshot) {
		a.replayRecordAuthorized = false
	}
	result := a.packs.RecordReplay(snapshot, a.yolo, walk, patchedNow())
	if result.Err != nil {
		a.replayRecordAuthorized = false
	}
	if result.Recorded && result.Err == nil {
		fresh, err := a.packs.LoadCheckRecord(a.f.Key())
		if err != nil || fresh.Seq != snapshot.Seq || fresh.Read != snapshot.Inputs || fresh.Check == nil ||
			fresh.Check.Seq != snapshot.Seq || !reflect.DeepEqual(fresh.PatchFailure, snapshot.Failure) ||
			!reflect.DeepEqual(fresh.ApplyErr, snapshot.ApplyErr) {
			a.replayRecordAuthorized = false
		} else {
			a.replayRecordAuthorized = true
		}
		if err := recordBackgroundPatchRepair(a.ctx, a.repairToken, a.packs, snapshot, a.yolo, walk, result, a.o.background); err != nil {
			a.warn("%s: its clean source replay was recorded, but the matching detached failure evidence could not be resolved (%v) — that evidence remains unresolved, and the next launch checks it again",
				a.f.Label(), err)
		}
	}
	if result.Err != nil && !errors.Is(result.Err, packsrc.ErrStaleReplay) {
		a.warn("%s: recording the source replay: %v", a.f.Label(), result.Err)
	}
	if errors.Is(result.Err, packsrc.ErrStaleReplay) {
		fresh, err := a.packs.LoadCheckRecord(a.f.Key())
		if err != nil {
			result.Err = errors.Join(result.Err,
				fmt.Errorf("another yolo changed this fork's build record while this check ran, and the new record could not be read: %w", err), result.Failure)
			return result
		}
		a.rec = fresh
		if current := fresh.CurrentPatchFailure(a.in, a.series.Digest); current != nil {
			result.Failure = current
			result.Err = nil
		} else {
			result.Failure = nil
		}
	}
	return result
}

func (a *advance) deliveryPatchFailure(probe bool) packsrc.LegacyReplayResult {
	result := packsrc.LegacyReplayResult{State: "not-needed"}
	if a.rec == nil || a.series == nil {
		return result
	}
	if failure, fresh, handled := a.backgroundPatchFailureFromOutcome(); handled {
		if a.backgroundAuthorityUnavailable != "" {
			result.State, result.Diagnostic = "unavailable", a.backgroundAuthorityUnavailable
			return result
		}
		if fresh != nil {
			a.rec = fresh
		}
		if failure != nil {
			result.State, result.Failure = "failure", failure
			return result
		}
	} else if failure := a.rec.CurrentPatchFailure(a.in, a.series.Digest); failure != nil {
		result.State, result.Failure = "failure", failure
		return result
	}
	if failure := a.failedNewerBuild(); failure != nil {
		result.State, result.Failure = "failure", failure
		return result
	}
	if !probe || a.rec.ApplyErrAtLastCheck() == nil {
		return result
	}
	snapshot, err := a.replaySnapshot()
	if err != nil {
		result.State, result.Diagnostic = "unavailable", err.Error()
		return result
	}
	candidates := a.rec.Candidates(a.in)
	pending := a.pendingOf(candidates, false)
	var target packsrc.ListEntry
	if len(pending) > 0 {
		target = pending[0]
	} else if a.baseFallback() {
		target = a.baseEntry()
	} else {
		result.State, result.Diagnostic = "unavailable", "no selected pending target is available for local replay"
		return result
	}
	result = a.packs.ReclassifyLegacyApplyError(snapshot, a.series, target, a.yolo,
		packsrc.LegacyReplayOptions{Now: patchedNow()})
	if errors.Is(result.Err, packsrc.ErrStaleReplay) {
		fresh, readErr := a.packs.LoadCheckRecord(a.f.Key())
		if readErr != nil {
			result.State, result.Failure = "unavailable", nil
			result.Diagnostic = fmt.Sprintf("another yolo changed this fork's build record while this check ran, and the new record could not be read: %v", readErr)
			return result
		}
		a.rec = fresh
		if failure := fresh.CurrentPatchFailure(a.in, a.series.Digest); failure != nil {
			result.State, result.Failure, result.Err = "failure", failure, nil
		} else {
			result.State, result.Failure, result.Err = "stale", nil, packsrc.ErrStaleReplay
		}
		return result
	}
	if result.State == "failure" && result.Failure != nil {
		a.patchFailure = result.Failure
	}
	if result.Recorded {
		if fresh, readErr := a.packs.LoadCheckRecord(a.f.Key()); readErr == nil {
			a.rec = fresh
		}
	}
	if result.Diagnostic != "" {
		a.warn("%s: could not classify its earlier replay error locally: %s", a.f.Label(), result.Diagnostic)
	}
	return result
}

// backgroundPatchFailureFromSaid remains the typed failure accessor; delivery uses the richer result
// below so a resolved artifact also refreshes an older in-memory CheckRecord.
func (a *advance) backgroundPatchFailureFromSaid() *packsrc.PatchFailure {
	failure, _, _ := a.backgroundPatchFailureFromOutcome()
	return failure
}

// backgroundPatchFailureFromOutcome reads classified evidence from the current generation's .json,
// .said or key-owned claim only after fresh CheckRecord authority has been read. A current typed
// failure wins before any detached candidate or its repair marker.
func (a *advance) backgroundPatchFailureFromOutcome() (*packsrc.PatchFailure, *packsrc.CheckRecord, bool) {
	if a.o.background || a.packs == nil || a.series == nil {
		return nil, nil, false
	}
	a.backgroundAuthorityUnavailable = ""
	fresh, err := a.packs.LoadCheckRecord(a.f.Key())
	missingRecord := errors.Is(err, packsrc.ErrNoCheckRecord)
	if err != nil && !missingRecord {
		a.backgroundAuthorityUnavailable = err.Error()
		return nil, nil, true
	}
	if fresh != nil && fresh.Owner != a.f.Key() {
		a.backgroundAuthorityUnavailable = "the current CheckRecord belongs to another key"
		return nil, nil, true
	}
	if fresh != nil && fresh.Read == a.in {
		if current := fresh.CurrentPatchFailure(a.in, a.series.Digest); current != nil {
			return current, fresh, true
		}
	}
	var candidate *backgroundOutcomeFile
	var current *packsrc.PatchFailure
	err = withBackgroundArtifact(a.f.Key(), backgroundArtifactWait(a.ctx), "recovery.read", func() error {
		fresh, err = a.packs.LoadCheckRecord(a.f.Key())
		if errors.Is(err, packsrc.ErrNoCheckRecord) {
			fresh, err = nil, nil
		}
		if err != nil {
			return err
		}
		if fresh != nil && fresh.Owner != a.f.Key() {
			return errors.New("the current CheckRecord belongs to another key")
		}
		if fresh != nil && fresh.Read == a.in {
			current = fresh.CurrentPatchFailure(a.in, a.series.Digest)
			if current != nil {
				return nil
			}
		}
		files, err := backgroundOutcomeFilesUnlocked(a.f.Key())
		if err != nil {
			return err
		}
		candidate = latestBackgroundPatchFailure(files)
		if candidate != nil && fresh == nil {
			return errors.New("a detached typed failure has no current CheckRecord for relevance validation")
		}
		return nil
	})
	if err != nil {
		a.backgroundAuthorityUnavailable = err.Error()
		return nil, nil, true
	}
	if current != nil {
		return current, fresh, true
	}
	if candidate == nil {
		if fresh == nil {
			if missingRecord {
				return nil, nil, false
			}
			a.backgroundAuthorityUnavailable = "the current CheckRecord disappeared during detached recovery"
			return nil, nil, true
		}
		return nil, fresh, true
	}
	if candidate.Outcome.Generation == 0 {
		a.backgroundAuthorityUnavailable = "detached patch-failure evidence has no allocated generation"
		return nil, fresh, true
	}
	if fresh.Read != a.in {
		return nil, fresh, true
	}
	if current := fresh.CurrentPatchFailure(a.in, a.series.Digest); current != nil {
		return current, fresh, true
	}
	failure := cloneBackgroundPatchFailure(candidate.Outcome.PatchFailure, candidate.Outcome.Log)
	if failure.Owner != a.f.Key() || failure.Seq <= 0 || failure.Target.Commit == "" || failure.Kind == "" ||
		failure.Inputs != a.in || failure.Series != a.series.Digest || fresh.Seq < failure.Seq ||
		fresh.Check == nil || fresh.Check.Seq != fresh.Seq {
		return nil, fresh, true
	}
	if backgroundResolutionCurrent(candidate.Outcome, failure, fresh, a.in, a.series.Digest) {
		return nil, fresh, true
	}
	// Candidate relevance is evaluated on a copy: replaySnapshot and RecordReplay must retain only
	// the CheckRecord's original disk authority, never a detached observation.
	candidateRecord := *fresh
	candidateRecord.PatchFailure = failure
	return candidateRecord.CurrentPatchFailure(a.in, a.series.Digest), fresh, true
}

func (a *advance) patchFailureText(pf *packsrc.PatchFailure) string {
	var report strings.Builder
	writePatchFailure(&report, pf, a.f, a.patchBypass(), "")
	return report.String()
}

// patchBypass is what this advance's error block offers: the hatch list (recoveryHatches) — none
// when the patch-failure bypass is set and the run continues past the failure, which the one
// Continuing line then says (patchFailureResult).
func (a *advance) patchBypass() packsrc.PatchBypass {
	if a.continuesPastFailure() {
		return packsrc.PatchBypass{Key: a.f.Key()}
	}
	return packsrc.PatchBypass{Command: a.bypassCommand(), Key: a.f.Key(), Hatches: a.recoveryHatches()}
}

// continuesPastFailure reports whether the patch-failure bypass covers this act and a build serves
// for it to run in the failed series' place.
func (a *advance) continuesPastFailure() bool {
	return allowPatchFailures(a.f) && !a.o.freshCheck && !a.o.background && a.serves()
}

// bypassCommand is the act every hatch is put in front of: the caller's own (`yolo host apply
// --assert`), `yolo capture <arg>`, `yolo host -- <bin>`, or a jail launch's `yolo`.
func (a *advance) bypassCommand() string {
	switch {
	case a.o.bypassCommand != "":
		return a.o.bypassCommand
	case a.o.force:
		return "yolo capture " + shquote.Quote(a.f.CaptureArg())
	}
	return patchFailureCommand(a.f.Bin, a.o.host)
}

// recoveryHatches is THE ONE AUTHORITY FOR A REFUSAL'S HATCH LIST (docs/reference/patched-forks.md
// §8.7, PBR-D5): every hatch that would get this act running past what stopped it, in the order a
// refusal lists them, each naming this key and this act's command. The advance hands it on the
// delivery, and the launch's refusal prints it as is.
func (a *advance) recoveryHatches() []patchrecovery.Hatch {
	f := a.f
	cmd, key := a.bypassCommand(), f.Key()
	jailLaunch := a.o.launch && !a.o.host && !a.o.force && !a.o.background
	var out []patchrecovery.Hatch
	add := func(env, value, label string) {
		out = append(out, patchrecovery.Hatch{Env: env, Value: value, Command: cmd, Label: label})
	}
	if f.Upstream {
		// AN UPSTREAM BUILD THAT FAILED (§6.5): no series to bypass or walk back, so only the hatches
		// that start without the build remain, each naming the fork's own key.
		if f.IsTree() && f.Owner != "" {
			add(patchrecovery.SkipExtensionsEnv, f.SeriesKey(), "start "+f.Owner+" without it")
		}
		if !f.IsTree() && jailLaunch && !a.serves() {
			add(patchrecovery.AllowMissingProgramsEnv, "1", "start without it")
		}
		return out
	}
	switch {
	case a.serves():
		add(patchrecovery.AllowPatchFailuresEnv, key, "run "+a.servingLine())
		if jailLaunch && a.patchFailure != nil && a.patchFailure.Kind == packsrc.PatchFailureBuild {
			// A FAILED NEWER BUILD (OQ-PPX3): cached-good recovery runs the good build too, at a fresh
			// jail launch, with no check or build at all.
			if label := a.cachedGoodLabel(); label != "" {
				add(patchrecovery.UseCachedGoodEnv, key, "run the last good build "+label)
			}
		}
	case jailLaunch:
		if label := a.cachedGoodLabel(); label != "" {
			add(patchrecovery.UseCachedGoodEnv, key, "run the older build "+label)
		}
	}
	if a.walkBackWouldTry() {
		add(patchrecovery.AllowOlderUpstreamEnv, key, "build on an older release")
	}
	if a.series != nil && a.series.Replays() && !upstreamBuildBackingOff(f) {
		add(patchrecovery.SkipPatchesEnv, key, "run upstream without the patches")
	}
	if f.IsTree() && f.Owner != "" {
		add(patchrecovery.SkipExtensionsEnv, key, "start "+f.Owner+" without it")
	}
	if !f.IsTree() && jailLaunch && !a.serves() {
		add(patchrecovery.AllowMissingProgramsEnv, "1", "start without it")
	}
	return withoutTriedHatches(out, recoverySubject(f))
}

// withoutTriedHatches drops from hatches every scoped hatch whose variable already covers sub: this
// act read it, and it did not get the act running, so listing it again offers what already failed.
func withoutTriedHatches(hatches []patchrecovery.Hatch, sub patchrecovery.Subject) []patchrecovery.Hatch {
	return slices.DeleteFunc(hatches, func(h patchrecovery.Hatch) bool {
		return slices.Contains(patchrecovery.Scoped, h.Env) && patchrecovery.Read(os.Getenv, h.Env).Covers(sub)
	})
}

// withRecovery sets r's delivery's hatch list when r hands nothing or carries a patch failure.
func (a *advance) withRecovery(r advanceResult) advanceResult {
	if r.delivery.Key == "" || r.delivery.PatchFailure != nil || a.patchFailure != nil {
		r.delivery.Recovery = a.recoveryHatches()
	}
	return r
}

// cachedGoodLabel names the older recorded good build cached-good recovery (PF-D82) would run for a
// patched fork with no build of its current recipe to serve, "" when there is none it could run.
func (a *advance) cachedGoodLabel() string {
	if a.rec == nil || a.rec.Good == nil {
		return ""
	}
	if _, _, why := validateCachedGood(a.f, a.o.platform, a.rec.Good); why != "" {
		return ""
	}
	return run.WithGood(run.GoodBuildLabel(a.rec.Good), a.rec.Good)
}

// launchSaysPatchFailure reports whether a jail launch says this advance's patch failure itself
// (internal/cli/run's patchfailures.go, PF-D81): an advance in a jail launch's build slot hands the
// typed failure and prints neither its error block nor the bypass's CONTINUING line, so the launch
// prints them once, together, right after the slot and before its refusal, where no build's progress
// follows them.
func (a *advance) launchSaysPatchFailure() bool {
	return a.o.slot != nil && !a.o.host && !a.o.background
}

// launchRefusesForFailure reports whether the jail launch refuses for this advance's patch failure
// (run's patchfailures.go): a fork always does (a build to run, or a missing build). A patched
// extension does not when it has a fallback (XB-D7) or when no selected agent pack loads it.
func (a *advance) launchRefusesForFailure() bool {
	if !a.f.IsTree() {
		return true
	}
	return a.f.Fallback == "" && a.f.Owner != "" && a.f.ListedInJail
}

// failFastOnRecordedPatchFailure stops the pool's unstarted builds before this key takes a slot when
// its check record already holds a patch failure for the current inputs and the launch refuses for it:
// the failure is known without a walk, so no unrelated key waiting ahead of the walk builds first.
func (a *advance) failFastOnRecordedPatchFailure() {
	if a.rec == nil || a.series == nil || !a.launchSaysPatchFailure() || !a.launchRefusesForFailure() {
		return
	}
	if a.rec.CurrentPatchFailure(a.in, a.series.Digest) != nil {
		a.o.slot.pool.failFast()
	}
}

func (a *advance) reportPatchFailure(pf *packsrc.PatchFailure, text string) {
	if pf != nil && a.launchSaysPatchFailure() && a.launchRefusesForFailure() {
		a.o.slot.pool.failFast() // the launch refuses: start no unrelated build
	}
	if pf == nil || a.failureReported || a.launchSaysPatchFailure() {
		return
	}
	if a.o.slot != nil {
		_, _ = io.WriteString(a.o.slot.pool.writer(), text)
	} else {
		w := a.o.errw
		if a.o.background && a.o.backgroundErrw != nil {
			w = a.o.backgroundErrw
		}
		_, _ = io.WriteString(w, text)
	}
	if a.o.report != nil {
		for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			a.o.report.logLine(a.f.Key(), line)
		}
	}
	a.failureReported = true
}

func (a *advance) patchFailureResult(pf *packsrc.PatchFailure) advanceResult {
	a.patchFailure = pf
	text := a.patchFailureText(pf)
	a.reportPatchFailure(pf, text)
	if a.continuesPastFailure() {
		r := a.finish(nil, forkBuild{}, 0, nil, "")
		if a.serving != nil && r.delivery.Key == "" {
			r.failed = true
			r.patchFailure = pf
			r.delivery.PatchFailure = pf
			if r.delivery.Reason == "" {
				r.delivery.Reason = pf.Error()
			}
			return r
		}
		if r.delivery.Key != "" {
			r.bypassed = true
			if !a.launchSaysPatchFailure() {
				a.dim("Continuing with %s (%s)", a.servingLine(), allowPatchFailuresEnv)
				r.continuingSaid = true
			}
		} else if a.installed != nil {
			a.dim("Continuing with %s (%s)", a.installed.label, allowPatchFailuresEnv)
			r.bypassed, r.continuingSaid = true, true
		}
		return r
	}
	r := a.finish(nil, forkBuild{}, 0, nil, pf.Error())
	r.failed = true
	return r
}

func (a *advance) unavailableDetachedAuthority(result packsrc.LegacyReplayResult) advanceResult {
	message := fmt.Sprintf("yolo could not read the record of the earlier patch failure (%s), so it did not treat the patches as clean. The next launch checks again", result.Diagnostic)
	a.warn("%s: %s", a.f.Label(), message)
	out := advanceResult{failed: true, problem: message, operationError: message, good: a.goodBuild(),
		delivery: entrypoint.ForkDelivery{Reason: message}}
	if a.serving != nil {
		out.delivery.Key = a.serving.Key
	}
	return a.withRecovery(out)
}

// for it, and the next background advance tries again.
func (a *advance) skip(err error) advanceResult {
	why := oneLineErr(err)
	a.dim("%s: skipped — %s; %s tries again", a.f.Label(), why, a.next())
	return advanceResult{skipped: why}
}

// lockHeldSkip reports whether err is a held lock a background advance skips its key for: a NoWait
// store's (packsrc.ErrLockHeld), or the build's own lock (errForkBuildLocked).
func (a *advance) lockHeldSkip(err error) bool {
	return a.o.background && (errors.Is(err, packsrc.ErrLockHeld) || errors.Is(err, errForkBuildLocked))
}

// serves reports whether something runs while this advance does not move: the good build's store
// entry, or the floor's installed copy (PF-D55).
func (a *advance) serves() bool { return a.serving != nil || a.installed != nil }

// patchBranchResolved takes a PATCH BRANCH's series as the check just recorded it (docs/reference/patched-forks.md
// §3.5), and reports whether that moved it: a branch that moved, or one the advance started without
// (packsrc.UnresolvedPatchBranchSeries). The recipe follows the patch branch's commit, and what serves is again
// only a build of that recipe, as for an edited series (PF-D23). False for a patch series, and when
// the record names nothing newer than the advance read.
func (a *advance) patchBranchResolved() bool {
	if a.f.PatchBranch == "" || a.rec == nil {
		return false
	}
	s, err := packsrc.PatchBranchSeriesWithIdentity(a.f.PatchBranch, a.f.PatchBranchDir,
		a.f.PatchBranchRepoIdentity, a.f.Source, a.rec)
	if err != nil || s.Digest == a.series.Digest {
		return false
	}
	a.series = s
	a.recipe = forkBuild{Fork: a.f, Series: s}.recipe()
	a.serving, a.installed = nil, nil
	if a.rec.Good != nil && a.rec.Good.Series == a.series.Digest && a.rec.Good.Recipe == a.recipe {
		a.serving = a.exactGood(a.rec.Good)
	}
	if a.serving == nil && a.o.installed != nil && a.o.installed.recipe == a.recipe {
		a.installed = a.o.installed
	}
	return true
}

// installedIsGood reports whether the floor's copy that serves is the good build itself, whose store
// entry is then not built again for it (PF-D55).
func (a *advance) installedIsGood() bool {
	g := a.goodBuild()
	return a.installed != nil && g != nil && a.installed.commit == g.Commit && a.installed.recipe == g.Recipe
}

// servingLine is what runs while this advance does not move, as the lines name it: the good build,
// "<label> + N patches", or the floor's copy's label.
func (a *advance) servingLine() string {
	if a.serving == nil && a.installed != nil {
		return a.installed.label
	}
	return a.goodLine()
}

// servingName is servingLine with what it is: "the good build <…>", or "the installed <…>" for a
// floor copy the good build has moved past.
func (a *advance) servingName() string {
	if a.serving == nil && a.installed != nil && !a.installedIsGood() {
		return "the installed " + a.installed.label
	}
	return "the good build " + a.servingLine()
}

// wantsBackground reports whether a next-launch key this launch handed its good build needs the
// background advance (XB-D19): never while `agent_updates` holds it; when its check is due; or when
// its last check found a candidate still pending — by the advance's own early exits: no fetch that
// failed, no problem, no apply error at that check, and a pending entry left once conflicts and a
// back-off are passed over. It runs no git, as the launch it serves runs none.
func (a *advance) wantsBackground() bool {
	if run.PatchedForkHold(a.f) != "" {
		return false
	}
	if due, _ := packsrc.CheckDue(a.rec, a.in, patchedNow(), 0); due {
		return true
	}
	return a.pendingBuild()
}

// pendingBuild excludes a due check: Apple foreground work consumes recorded candidates only.
func (a *advance) pendingBuild() bool {
	c := a.rec.Check
	if c == nil || c.FetchErr != "" || c.Problem != "" || a.rec.ApplyErrAtLastCheck() != nil {
		return false
	}
	return len(a.pendingOf(a.rec.Candidates(a.in), false)) > 0
}

// patchedCheckStart opens a launch's own deadline for this fork's upstream check (packsrc.PackCheckDeadline,
// LPC-D3, LPC-D6). A var only so a test can hand the check a context it controls; nothing in production assigns it.
var patchedCheckStart = packsrc.NewPackCheck

// checkFailedLine is the one warning for an upstream check that gave no answer while a build runs
// (docs/reference/local-pack-clones.md#deadline-failure-and-what-runs): the cause as the check recorded it, what runs, and the next step.
func checkFailedLine(label, ref, fetchErr, runs, next string) string {
	origin := "its upstream"
	if ref != "" {
		origin = "origin " + ref
	}
	return fmt.Sprintf("%s: could not check %s (%s) — %s. %s", label, origin, packsrc.CheckCause(fetchErr), runs, next)
}

// interrupted reports whether the interrupt scope's Ctrl-C has ended this advance.
func (a *advance) interrupted() bool { return a.ctx.Err() != nil }

// checkSlot runs fn, the advance's check, under a check slot of its pool — a jail launch's build pool
// (slot) or a host act's parallel advance (pool) — and at once outside one. It reports false only
// when a Ctrl-C ended a jail launch's wait for a slot before fn ran; a host act's ended wait is seen
// by interrupted, as one during the check is.
func (a *advance) checkSlot(fn func()) bool {
	if a.o.slot != nil {
		return a.o.slot.check(fn)
	}
	a.o.pool.check(a.ctx, fn)
	return true
}

func (a *advance) warn(format string, args ...any) {
	a.epr.Printf("[yellow]⚠ %s[/yellow]", richtext.Escape(fmt.Sprintf(format, args...)))
}

func (a *advance) say(format string, args ...any) {
	a.pr.Printf("%s", richtext.Escape(fmt.Sprintf(format, args...)))
}

func (a *advance) dim(format string, args ...any) {
	a.pr.Printf("[dim]%s[/dim]", richtext.Escape(fmt.Sprintf(format, args...)))
}

// sayUnlessReport is say for a line a jail launch's report folds into the next build's start line.
func (a *advance) sayUnlessReport(format string, args ...any) {
	if a.o.report == nil {
		a.say(format, args...)
	}
}

// goodLine is the good build as the lines name what keeps running: "<label> + N patches".
func (a *advance) goodLine() string {
	g := a.rec.Good
	return run.WithGood(run.GoodBuildLabel(g), g)
}

// run is the advance proper, from the check to the hand.
func (a *advance) run() advanceResult {
	f := a.f
	good := a.goodBuild()
	edited := good != nil && (good.Recipe != a.recipe || good.Series != a.series.Digest)
	hold := run.PatchedForkHold(f)

	var list []packsrc.ListEntry
	a.seq = a.rec.Seq
	// THE NO-VERSION NOTE IS SAID ONCE (PF-D60): not again by a check that finds what the last check
	// of the same inputs found.
	notedBefore := a.rec.Check != nil && a.rec.Check.NoVersion != "" && a.rec.Read == a.in
	// THE GIT A CONFLICT IS KEYED BY is asked whenever a check ran, which is every fresh launch
	// (PF-D41, LPC-D6): a recorded conflict still holds for the same inputs and candidate, and a git
	// upgrade is replayed at once. A check the record's settled ref skips runs no git at all.
	exactGit := false
	held := hold != "" && good != nil && !a.o.force && !a.o.freshCheck
	if held {
		// HELD BY agent_updates (PF-D19; A HOLD HOLDS, docs/reference/patched-forks.md §3.4): no
		// check, and prior state has no bearing — a failure recorded for another version, the
		// background's included, never refuses. A serving good build is what runs; a change to the
		// series or the recipe is built at the good build's commit, and only a failure there refuses.
		if !a.serves() {
			if pf := a.failureAtGood(good); pf != nil {
				return a.patchFailureResult(pf)
			}
			list = []packsrc.ListEntry{goodEntry(good)}
		}
	} else {
		var cachedFailure packsrc.LegacyReplayResult
		if !a.walkBackHolds() {
			if cachedFailure = a.deliveryPatchFailure(false); cachedFailure.State == "unavailable" {
				return a.unavailableDetachedAuthority(cachedFailure)
			}
		}
		// Under a CHECK SLOT of the pool (XB-D10): a Ctrl-C while it waits for one ends it unchecked, as
		// one during the check does.
		var res packsrc.CheckResult
		// TIMED (hostactperf.go): the wait for a check slot, then the check itself — the upstream's fetch
		// and the record and mirror locks it takes.
		slotWait := advanceSpan(f, "check_wait")
		checked := a.checkSlot(func() {
			slotWait.End()
			defer advanceSpan(f, "check").End()
			// EVERY FRESH LAUNCH CHECKS (LPC-D6): one probe of the upstream, a fetch only when it moved, no
			// throttle for a failed fetch to wait out. A launch's check has a deadline of its own, which
			// opens here and not at the slot wait; one that does not finish runs the good build with the
			// warning below. An explicit act (force, a fresh check) and the background advance keep the
			// store's own budget.
			var deadline *packsrc.PackCheck
			if a.o.launch && !a.o.force && !a.o.freshCheck {
				var cancelDeadline context.CancelFunc
				deadline, cancelDeadline = patchedCheckStart()
				defer cancelDeadline()
				// A Ctrl-C ends the check's git at once, not at its deadline: the phase's context
				// also ends with the advance's.
				if a.ctx != nil {
					phaseCtx, cancelPhase := context.WithCancel(deadline.Ctx)
					defer cancelPhase()
					stopWatch := context.AfterFunc(a.ctx, cancelPhase)
					defer stopWatch()
					deadline = &packsrc.PackCheck{Ctx: phaseCtx, Limit: deadline.Limit}
				}
			}
			var throttle time.Duration
			if a.o.launch && !a.o.force && !a.o.freshCheck {
				throttle = packsrc.LaunchCheckPolicy().Throttle
			}
			res = a.packs.CheckPatched(f.CheckWant(a.series), packsrc.CheckOptions{Force: a.o.force, Throttle: throttle, Check: deadline,
				Coalescer: a.o.coalescer,
				CoalesceObserve: func(outcome string) {
					if a.o.slot != nil {
						a.o.slot.noteCoalesce(outcome)
					}
				},
				CoalesceLockObserve: func(wait time.Duration) {
					if a.o.slot != nil {
						a.o.slot.noteCoalesceLock(wait)
					}
				},
				FreshAfter: a.freshCheckBoundary(), InputIdentity: a.o.freshIdentity, StartGuard: a.o.admitGuard, Now: patchedNow,
				Begin: func() (func(string), func()) {
					if a.o.slot != nil {
						// IN A JAIL LAUNCH'S POOL THE CHECK IS ITS LINE'S "checking N" (buildpool.go), and a
						// wait for a lock another key or launch holds is said there, beside the key, and kept
						// in launch.log (PF-D79).
						return func(line string) {
							a.o.report.logLine(f.Key(), line)
							a.o.slot.setNote(line, true)
						}, func() { a.o.slot.setNote("", false) }
					}
					a.dim("checking %s's upstream %s", f.Label(), f.Source)
					return func(line string) { a.dim("%s", line) }, func() {}
				}})
		})
		slotWait.End()
		if !checked {
			// A CTRL-C ENDED THE POOL'S WAIT before a check slot was free: nothing was asked.
			return a.actStopped()
		}
		if a.interrupted() {
			// A CTRL-C ENDED THE CHECK, whose fetch it cut short: no fetch failed, so the stamp the
			// attempt wrote goes, and the next launch checks again rather than an hour later (§6.2:
			// an advance a Ctrl-C ended leaves the candidate pending).
			checkCleanup := *a.packs
			checkCleanup.Ctx = nil
			_ = checkCleanup.WithCheckRecord(f.Key(), nil, func(r *packsrc.CheckRecord, _ error, _ func() error) (bool, error) {
				r.CheckedAt = 0
				return true, nil
			})
			if a.o.freshCheck {
				return a.freshRefusal("the fresh upstream check was interrupted", a.ctx.Err())
			}
			return a.finish(nil, forkBuild{}, 0, nil, "")
		}
		if res.Err != nil {
			if a.o.freshCheck {
				return a.freshRefusal("the fresh upstream check could not run", res.Err)
			}
			if !a.walkBackHolds() {
				failure := a.deliveryPatchFailure(false)
				if failure.State == "unavailable" {
					return a.unavailableDetachedAuthority(failure)
				}
				if failure.State == "failure" && failure.Failure != nil {
					return a.patchFailureResult(failure.Failure)
				}
			}
			if a.lockHeldSkip(res.Err) {
				return a.skip(res.Err)
			}
			a.warn("%s: could not check its upstream: %v", f.Label(), res.Err)
			a.problem = "could not check its upstream: " + oneLineErr(res.Err)
			return a.serveOr(fmt.Sprintf("%s's upstream could not be checked (%v)", f.Label(), res.Err))
		}
		if res.Unchecked != "" {
			// THE LAUNCH'S DEADLINE ENDED ON THE MIRROR LOCK: nothing was asked of the upstream and the record
			// still holds the last check's list, so what runs is what the held copy answers
			// (docs/reference/local-pack-clones.md#deadline-failure-and-what-runs). Never a refusal while something serves.
			a.rec = res.Record
			a.seq = a.rec.Seq
			a.warn("%s", checkFailedLine(f.Label(), a.in.Ref, res.Unchecked, a.runsNow(), packsrc.LockWaitNext))
			a.problem = "could not check its upstream: " + res.Unchecked
			return a.serveOr(fmt.Sprintf("%s's upstream could not be checked (%s)", f.Label(), res.Unchecked))
		}
		if a.o.freshCheck {
			if res.Record == nil || !res.Record.Fresh.Qualifies(a.o.freshBoundary, a.o.freshIdentity) || res.Record.Check == nil || res.Record.Check.FetchErr != "" ||
				res.Record.Check.Problem != "" {
				problem := "the fresh upstream check did not complete successfully"
				if res.Record != nil && res.Record.Check != nil {
					if res.Record.Check.FetchErr != "" {
						problem = "the fresh upstream check failed: " + res.Record.Check.FetchErr
					} else if res.Record.Check.Problem != "" {
						problem = "the fresh upstream check was refused: " + res.Record.Check.Problem
					}
				}
				return a.freshRefusal(problem, nil)
			}
		}
		a.rec = res.Record
		if res.Ran {
			// A LOCAL CHECKOUT'S PATCH BRANCH says which copy answered and how fresh it is (§3.5).
			if line, loud := patchBranchProvenance(f.Label(), a.rec.PatchBranch); loud {
				a.warn("%s", line)
			} else if line != "" {
				a.dim("%s", line)
			}
		}
		if a.patchBranchResolved() {
			// A MOVED OR NEWLY RESOLVED PATCH BRANCH is an edit of what is applied, as an edited series is.
			edited = good != nil && (good.Recipe != a.recipe || good.Series != a.series.Digest)
		}
		found := a.rec.Check
		a.seq = found.Seq
		if res.Ran && found.FetchErr != "" {
			// UPSTREAM UNREACHABLE IS NOT A FAILURE (PD-NF1): yolo cannot know a newer version exists, so
			// what is here runs, and this line says it could not check. At the host it is no operation
			// error either, which the floor would refuse on; `yolo capture`, an explicit check, keeps it.
			if !a.o.host || a.o.force {
				a.operationError = found.FetchErr
			}
			a.warn("%s", checkFailedLine(f.Label(), a.in.Ref, found.FetchErr, a.runsNow(), packsrc.NetworkNext))
		}
		if a.walkBackHolds() && !a.o.force {
			// THE WALK-BACK HOLDS (docs/reference/patched-forks.md §8.6): the newest entry is still the one the
			// series did not take, so the walked-back good build runs, held, and nothing is built or
			// refused until a check lists something newer.
			return a.finish(nil, forkBuild{}, 0, nil, "")
		}
		// A RECORDED FAILURE FOLLOWS UPSTREAM'S NEWEST (§6.2): it is current only while its target is the
		// newest candidate not passed over (CheckRecord.CurrentPatchFailure), so a newer release the
		// check listed is walked below as if there were no record.
		cachedFailure = a.deliveryPatchFailure(false)
		if cachedFailure.State == "unavailable" {
			return a.unavailableDetachedAuthority(cachedFailure)
		}
		if cachedFailure.State == "failure" && cachedFailure.Failure != nil {
			if !res.Ran || cachedFailure.Failure.Kind == packsrc.PatchFailureBuild {
				// A FAILED NEWER BUILD (OQ-PPX3) is still the newest after this check and still backing
				// off: no replay would change it, and the next advance past its back-off builds it again.
				return a.failedOrWalkBack(cachedFailure.Failure, edited)
			}
			target := cachedFailure.Failure.Target
			selected := false
			if cachedFailure.Failure.Kind == "base" {
				selected = a.baseFallback() && target.Commit == a.series.Base
			} else if found != nil {
				for _, e := range found.List {
					if e.Commit == target.Commit {
						target, selected = e, true
						break
					}
				}
			}
			if !selected {
				return a.patchFailureResult(cachedFailure.Failure)
			}
			if cachedFailure.Failure.Kind == "base" {
				target = a.baseEntry()
			}
			retry := a.walk([]packsrc.ListEntry{target}, false)
			if a.interrupted() {
				return a.finish(nil, forkBuild{}, 0, nil, "")
			}
			if errors.Is(retry.Err, packsrc.ErrStaleReplay) {
				return a.serveOr("another yolo changed this fork's build record; the next launch reads it again before building")
			}
			if a.patchFailure != nil {
				return a.failedOrWalkBack(a.patchFailure, edited)
			}
			failure := a.deliveryPatchFailure(false)
			if failure.State == "unavailable" {
				return a.unavailableDetachedAuthority(failure)
			}
			if failure.State == "failure" && failure.Failure != nil {
				return a.failedOrWalkBack(failure.Failure, edited)
			}
		}
		if !res.Ran {
			legacy := a.deliveryPatchFailure(true)
			if legacy.State == "unavailable" {
				// THE APPLY ERROR THE LAST CHECK MET, still unclassified by a local replay, STOPS THE ACT
				// (PD-NF1, superseding PF-D45's serving): it is a newer candidate yolo could not replay.
				if pf := a.replayFailure(); pf != nil {
					return a.patchFailureResult(pf)
				}
				return a.unavailableDetachedAuthority(legacy)
			}
			if legacy.State == "failure" && legacy.Failure != nil {
				return a.failedOrWalkBack(legacy.Failure, edited)
			}
		}
		found = a.rec.Check
		a.seq = found.Seq
		exactGit = res.Ran
		if res.Ran && found.FetchErr != "" {
			a.problem = "could not check its upstream: " + found.FetchErr
		}
		if found.Problem != "" {
			if res.Ran {
				a.warn("%s: %s — %s", f.Label(), found.Problem, a.runsNow())
				a.problem = found.Problem
			}
			if found.FetchErr != "" {
				// THE UPSTREAM WAS NOT ASKED: no verdict about what it holds, and the next run with nothing
				// built to run fetches again (every launch checks), so the refusal's "tries again" holds.
				return a.serveOr(fmt.Sprintf("%s's upstream could not be fetched (%s)", f.Label(), found.Problem))
			}
			return a.serveOr(fmt.Sprintf("%s's upstream names nothing to build (%s)", f.Label(), found.Problem))
		}
		list = a.rec.Candidates(a.in)
		if res.Ran && found.NoVersion != "" && !notedBefore {
			// A RELEASE RULE OVER A BRANCH WITH NO VERSION TAG (PF-D60), said once: where the fork stays.
			// With no good build the series' base is built, and that build's line says it (baseClause).
			switch {
			case a.serves():
				a.warn("%s: %s", f.Label(), found.NoVersionLine(a.servingName()))
			case good != nil:
				a.warn("%s: %s", f.Label(), found.NoVersionLine("upstream "+goodEntry(good).Label()))
			}
		}
		if a.serves() && found.FetchErr != "" {
			// PENDING, AND THE LAST FETCH FAILED (§6.2): no advance until a check fetches — the build
			// needs the network too, and its failure would start a back-off for no reason.
			return a.finish(nil, forkBuild{}, 0, nil, "")
		}
		if a.serves() && !res.Ran && !a.o.force && a.rec.ApplyErrAtLastCheck() != nil {
			// THE LAST WALK OF THIS CHECK'S LIST ENDED IN AN APPLY ERROR (§6.2's row): the next check
			// retries it — never every launch inside the hour, each paying the walk — and meanwhile
			// every act that would run the good build STOPS on it (PD-NF1, superseding PF-D45's
			// serving), unless a hatch or a hold runs the good build. The background advance and a
			// shared lane, which run no program, carry the held suffix.
			if pf := a.replayFailure(); pf != nil {
				return a.patchFailureResult(pf)
			}
			return a.finish(nil, forkBuild{}, 0, nil, "")
		}
	}
	if a.serving == nil && good != nil && !onList(list, good.Commit) && !a.installedIsGood() {
		// THE EDIT, OR THE GOOD BUILD'S ENTRY GONE (§6.1's series and recipe rows, §8.1): with nothing
		// newer that fits, the candidate is the good build's own commit, with the series and recipe
		// as they stand — unless the floor's copy that serves is that build (PF-D55), which needs no
		// store entry to run.
		list = append(list, goodEntry(good))
	}
	listed := len(list) > 0
	if pending := a.pendingOf(list, exactGit); a.o.force && a.serving != nil && len(pending) == 0 {
		// `yolo capture` WITH NOTHING PENDING rebuilds the good build's own inputs, as it force-
		// rebuilds a plain fork (§8.3).
		list = []packsrc.ListEntry{goodEntry(good)}
	} else {
		list = pending
	}
	base := baseNone
	if len(list) == 0 {
		if a.serves() {
			return a.finish(nil, forkBuild{}, 0, nil, "") // nothing pending: the good build runs, no build
		}
		if !a.baseFallback() {
			return a.noFit(edited, "")
		}
		// NOTHING TO WALK, AND NOTHING SERVES (§6.4): the branch has no version newer than the
		// series' base (PF-D27, no hold), or every entry on it is a recorded conflict.
		base = baseNoFit
		if !listed {
			base = baseEmpty
			if c := a.rec.Check; c != nil && c.NoVersion != "" {
				base = baseUntagged
			}
		}
		list = []packsrc.ListEntry{a.baseEntry()}
	}
	// WHY A BUILD MAY FOLLOW: its own line without a report, the build's start line's clause with one.
	switch {
	case a.serves() && good != nil && list[0].Commit != good.Commit:
		a.why = ", upstream moved past the good build " + run.GoodBuildLabel(good)
		a.sayUnlessReport("%s: upstream moved — %s is newer than the good build %s; %s", f.Label(),
			list[0].Label(), run.GoodBuildLabel(good), a.replaying("replaying the series"))
	case edited:
		why, line := a.editedReason(good)
		a.why = why
		a.sayUnlessReport("%s", line)
	case good != nil && a.serving == nil:
		a.why = ", the good build " + run.GoodBuildLabel(good) + " being gone from the capture store"
		a.sayUnlessReport("%s: the good build %s is gone from the capture store; building it again", f.Label(),
			run.GoodBuildLabel(good))
	case good == nil:
		a.why = ", the first build of it on this machine"
		a.sayUnlessReport("%s: no build of it on this machine yet; %s", f.Label(),
			a.replaying(a.applyingIts()))
	}
	// A BUILD SLOT OF THE POOL (XB-D10), for the walk, the replay and the build, which are CPU's: taken
	// as soon as this key's own check named something to walk, never after another key's check.
	a.failFastOnRecordedPatchFailure()
	release, ok := a.o.slot.build()
	if !ok {
		return a.finish(nil, forkBuild{}, 0, nil, "") // a Ctrl-C or a patch refusal ended the wait for one: interruptedLine says which
	}
	defer release()
	a.slotHeld = true
	w := a.walk(list, base == baseNone)
	a.o.slot.settle() // the walk found this key's applicability; the barrier may open (XB-D66)
	if a.interrupted() {
		return a.finish(nil, forkBuild{}, 0, nil, "")
	}
	if errors.Is(w.Err, packsrc.ErrStaleReplay) {
		return a.serveOr("another yolo changed this fork's build record; the next launch reads it again before building")
	}
	if held && w.PatchFailure() == nil {
		// Under a hold only this walk's own verdict at the good build's commit counts: the record's
		// failure for another version, which the replay's record leaves here, has no bearing (§6.3).
		a.patchFailure = nil
	}
	if a.patchFailure != nil {
		return a.failedOrWalkBack(a.patchFailure, edited)
	}
	if a.lockHeldSkip(w.Err) {
		return a.skip(w.Err)
	}
	if w.Fit < 0 && w.Base == nil && w.Err == nil && base == baseNone && !a.serves() && a.baseFallback() {
		// THE FIRST ADVANCE'S FALLBACK, and any state with nothing to serve (§6.4): nothing on the list
		// takes the series, or the walk stopped on an apply error before it found what does, so it is
		// built at its own base, where it applies by construction — with a replay bound of its own,
		// since a walk the bound stopped has none left (PF-D44).
		if err := a.walkErr(w); err != nil {
			a.warn("%s: could not replay the series: %v — building it at its base %s meanwhile; the next "+
				"check retries the rest, or `yolo pack update` now", f.Label(), err, shortSHA(a.series.Base))
			base = baseApplyErr
		} else {
			// With a report, the base build's start line carries this (baseClause).
			a.sayUnlessReport("%s: no version on the list takes the series, so it is built at its base %s and held there",
				f.Label(), shortSHA(a.series.Base))
			base = baseNoFit
		}
		a.replaySpent = 0
		if w = a.walk([]packsrc.ListEntry{a.baseEntry()}, false); a.interrupted() {
			return a.finish(nil, forkBuild{}, 0, nil, "")
		}
		if a.patchFailure != nil {
			return a.patchFailureResult(a.patchFailure)
		}
		if a.lockHeldSkip(w.Err) {
			return a.skip(w.Err)
		}
	}
	switch {
	case w.Base != nil:
		a.warn("%s: %s", f.Label(), w.Base.Error())
		return a.serveOr(fmt.Sprintf("%s's series does not apply at its own base (%s)", f.Label(), w.Base.Error()))
	case w.Fit < 0:
		// AN APPLY ERROR WHILE A GOOD BUILD SERVES STOPS THE ACT (PD-NF1, superseding PF-D45's serving):
		// the entry the walk stopped at is a newer candidate yolo could not replay. The record keeps the
		// error (finish), so every act inside this check's window stops on it too (replayFailure).
		target := list[0]
		if n := len(w.Results); n > 0 {
			target = w.Results[n-1].Entry
		}
		var old *packsrc.GitTooOldError
		if errors.As(w.Err, &old) {
			if pf := a.yoloStepFailure(target, packsrc.BuildCauseReplay, fmt.Sprintf("%s, and this host's git is %s",
				old.Need(), old.Have)); pf != nil {
				return a.patchFailureResult(pf)
			}
			return a.gitTooOld(old)
		}
		if err := a.walkErr(w); err != nil {
			if pf := a.yoloStepFailure(target, packsrc.BuildCauseReplay, oneLineErr(err)); pf != nil {
				return a.patchFailureResult(pf)
			}
			a.warn("%s: could not replay the series: %v — %s; %s", f.Label(), err, a.runsNow(), a.retryStep())
			return a.serveOr(fmt.Sprintf("%s's series could not be replayed on the host (%v)", f.Label(), err))
		}
		return a.noFit(edited, w.Results[0].Entry.Label())
	}
	fit := w.Results[w.Fit]
	if a.o.checkOnly {
		reason := a.o.checkOnlyReason
		if reason == "" {
			reason = "Apple Container liveness is unknown"
		}
		return a.deferAppleCandidate(fit.Entry, reason)
	}
	r := a.build(forkBuild{Fork: f, Commit: fit.Entry.Commit, Platform: a.o.platform, Series: a.series,
		Entry: a.entryWithVersion(fit.Entry)}, base, edited)
	if r.built || !r.fellShort || a.interrupted() {
		return r
	}
	// A NEWER BUILD THAT FAILED WHILE A GOOD BUILD SERVES STOPS THE ACT (OQ-PPX3): its own build, or
	// another launch's this one waited for. The good build runs only under a hatch; nil while nothing
	// serves, where the series' base or the missing-build refusal follows as before.
	pf := a.failedNewerBuild()
	if pf != nil && pf.Target.Commit != fit.Entry.Commit {
		pf = nil
	}
	if r.failErr != "" || pf != nil {
		// THE NEWEST FIT DID NOT BUILD: the walk-back tries older releases when it is asked for, and
		// with nothing it builds stops on pf as it would have.
		if wr, ok := a.walkBack(fit.Entry, packsrc.OutcomeBuildFailed, pf, edited); ok {
			return wr
		}
	}
	if pf != nil {
		stopped := a.patchFailureResult(pf)
		stopped.fellShort = true
		stopped.failWhat, stopped.failErr, stopped.retryAt = r.failWhat, r.failErr, r.retryAt
		return stopped
	}
	return r
}

// failedOrWalkBack ends an advance whose newest candidate does not take the series, or whose build
// failed (a PatchFailureBuild): the walk-back, when YOLO_ALLOW_OLDER_UPSTREAM asks for it and finds
// an older release that builds, else the refusal.
func (a *advance) failedOrWalkBack(pf *packsrc.PatchFailure, edited bool) advanceResult {
	kind := packsrc.OutcomeConflict
	if pf.Kind == packsrc.PatchFailureBuild {
		kind = packsrc.OutcomeBuildFailed
	}
	if r, ok := a.walkBack(pf.Target, kind, pf, edited); ok {
		return r
	}
	return a.patchFailureResult(pf)
}

// walkBackOn reports whether this run may WALK BACK (docs/reference/patched-forks.md §8.6,
// OQ-PBR2): YOLO_ALLOW_OLDER_UPSTREAM covers this key, the act is a foreground one — never the
// background advance or a shared lane, which read no hatch — and the followed ref is a branch, not a
// tag or commit the user named.
func movingReleaseRef(kind string) bool { return kind == "branch" || kind == "release" }

func (a *advance) walkBackOn() bool {
	if a.f.Upstream || a.o.background || a.o.sharedOwned || a.o.checkOnly || a.rec == nil || a.rec.Check == nil ||
		!movingReleaseRef(a.rec.Check.RefKind) {
		return false
	}
	return patchrecovery.Read(os.Getenv, patchrecovery.AllowOlderUpstreamEnv).Covers(recoverySubject(a.f))
}

// walkBackAsked reports, with no git, whether YOLO_ALLOW_OLDER_UPSTREAM asks f's foreground act to
// walk back past pf: the variable covers f, pf is not the series' own failure at its base, and the
// last check followed a branch. A host act's offline read then leaves pf to the advance, whose
// walk-back decides whether it still stops the act.
// holdPassesOver reports whether an `agent_updates` hold makes recorded failure pf no bearing on f
// while good is its good build (A HOLD HOLDS, docs/reference/patched-forks.md §3.4): a held launch
// runs good, so only a failure at good's own commit, or the series' own at its base, can stop it
// (advance.failureAtGood). The host floor asks this as the advance's held branch does.
func holdPassesOver(f packload.Fork, good *packsrc.GoodBuild, pf *packsrc.PatchFailure) bool {
	return pf != nil && good != nil && run.PatchedForkHold(f) != "" && pf.Kind != "base" &&
		pf.Target.Commit != good.Commit
}

func walkBackAsked(f packload.Fork, pf *packsrc.PatchFailure) bool {
	if pf == nil || pf.Kind == "base" || pf.Cause != "" ||
		!patchrecovery.Read(os.Getenv, patchrecovery.AllowOlderUpstreamEnv).Covers(recoverySubject(f)) {
		return false
	}
	rec, err := (&packsrc.Store{Dir: paths.PacksDir()}).LoadCheckRecord(f.Key())
	return err == nil && rec.Check != nil && movingReleaseRef(rec.Check.RefKind)
}

// walkBackList is what a walk-back would try now, newest first: the walk's list — with a build of
// the series as it stands serving, only what is newer than it — passing over recorded conflicts,
// failed builds still backing off, the failure in hand and what this run already tried; then, with
// nothing serving, the series' base.
func (a *advance) walkBackList() []packsrc.ListEntry {
	if a.rec == nil || !a.rec.Answers(a.in) || a.series == nil {
		return nil
	}
	from := a.rec.Check.List
	if a.serves() {
		from = a.rec.Candidates(a.in)
	}
	skip := func(commit string) bool {
		return a.tried[commit] || a.conflicted(commit, "") || a.backingOff(commit) ||
			a.patchFailure != nil && a.patchFailure.Target.Commit == commit
	}
	var out []packsrc.ListEntry
	for _, e := range from {
		if !skip(e.Commit) {
			out = append(out, e)
		}
	}
	if !a.serves() && a.baseFallback() && !onList(from, a.series.Base) && !skip(a.series.Base) {
		out = append(out, a.baseEntry())
	}
	return out
}

// walkBackWouldTry reports whether YOLO_ALLOW_OLDER_UPSTREAM would get this act an older build: the
// act reads it, the ref is a branch, the failure is not the series' own at its base, and the
// walk-back has something left to try.
func (a *advance) walkBackWouldTry() bool {
	if a.f.Upstream || a.o.background || a.o.sharedOwned || a.rec == nil || a.rec.Check == nil || !movingReleaseRef(a.rec.Check.RefKind) ||
		a.patchFailure != nil && (a.patchFailure.Kind == "base" || a.patchFailure.Cause != "") {
		return false
	}
	return len(a.walkBackList()) > 0
}

// walkBackHolds reports whether the record's walk-back hold still holds and its good build serves.
func (a *advance) walkBackHolds() bool {
	return a.serves() && a.rec != nil && a.rec.Good != nil && a.rec.Good.Series == a.series.Digest &&
		a.rec.Good.Recipe == a.recipe && a.rec.WalkBackHolds(a.in, a.series.Digest) != nil
}

// failureAtGood is, under an `agent_updates` hold with nothing serving, a recorded failure that stops
// the build at the good build's commit: one at that commit, or the series' own at its base. A failure
// recorded for any other version has no bearing on a held launch (§6.3).
func (a *advance) failureAtGood(good *packsrc.GoodBuild) *packsrc.PatchFailure {
	if a.rec == nil {
		return nil
	}
	if pf := a.rec.PatchFailure; pf != nil && pf.Owner == a.f.Key() && pf.Inputs == a.in && pf.Series == a.series.Digest &&
		(pf.Kind == "base" || pf.Target.Commit == good.Commit) {
		copy := *pf
		copy.Paths = append([]string(nil), pf.Paths...)
		return &copy
	}
	if pf := a.rec.CurrentPatchFailure(a.in, a.series.Digest); pf != nil && pf.Target.Commit == good.Commit {
		return pf
	}
	return nil
}

// walkBack is THE WALK-BACK (§6.4): newest, the entry that did not take the series (kind
// OutcomeConflict, its failure pf) or did not build (OutcomeBuildFailed), stays recorded as it is,
// and the run tries older releases newest first — replaying each, passing a conflict over, building
// each clean one — until one is admitted, within walkBackBuilds. The admitted build becomes the good
// build with a walk-back hold naming newest, and its disclosure line is said. ok is false when the
// walk-back does not act: not asked for, a failure of the series at its own base, or nothing left to
// try, so the caller's own end stands.
func (a *advance) walkBack(newest packsrc.ListEntry, kind string, pf *packsrc.PatchFailure, edited bool) (advanceResult, bool) {
	// NOT PAST ONE OF YOLO'S OWN STEPS (pf.Cause, PD-NF1): an older release meets the same jail, lock,
	// runtime or git, and a walk-back hold would pin it past a cause that clears by itself.
	if !a.walkBackOn() || pf != nil && (pf.Kind == "base" || pf.Cause != "") {
		return advanceResult{}, false
	}
	if a.tried == nil {
		a.tried = map[string]bool{}
	}
	a.tried[newest.Commit] = true
	if len(a.walkBackList()) == 0 || a.builds >= walkBackBuilds {
		return advanceResult{}, false
	}
	if !a.slotHeld {
		release, ok := a.o.slot.build()
		if !ok {
			return a.finish(nil, forkBuild{}, 0, nil, ""), true
		}
		a.slotHeld = true
		defer func() { release(); a.slotHeld = false }()
	}
	var last *advanceResult
	for a.builds < walkBackBuilds {
		list := a.walkBackList()
		if len(list) == 0 {
			break
		}
		e := list[0]
		a.tried[e.Commit] = true
		a.replaySpent = 0 // each older entry's replay has a bound of its own, as the base's does
		a.patchFailure = nil
		a.walkingBack = true
		w := a.walk([]packsrc.ListEntry{e}, false)
		a.walkingBack = false
		if a.interrupted() {
			return a.finish(nil, forkBuild{}, 0, nil, ""), true
		}
		if errors.Is(w.Err, packsrc.ErrStaleReplay) {
			return a.serveOr("another yolo changed this fork's build record; the next launch reads it again before building"), true
		}
		// The record's own current failure (the newest's) is what recordReplay leaves in a.patchFailure;
		// this entry's verdict is the walk's.
		a.patchFailure = nil
		if w.PatchFailure() != nil {
			continue // recorded as a conflict of its own; the walk-back goes on
		}
		if w.Base != nil || w.Fit < 0 {
			break
		}
		a.walkBackHold = &packsrc.WalkBackHold{Newest: newest, Kind: kind, Good: e.Commit, Series: a.series.Digest}
		r := a.build(forkBuild{Fork: a.f, Commit: e.Commit, Platform: a.o.platform, Series: a.series,
			Entry: a.entryWithVersion(w.Results[w.Fit].Entry)}, baseNone, edited)
		a.walkBackHold = nil
		if r.built {
			hold := packsrc.WalkBackHold{Newest: newest, Kind: kind}
			a.say("%s: walked back to %s; %s", a.f.Label(), e.ShortLabel(), hold.Line())
			return r, true
		}
		last = &r
		if a.interrupted() || r.failErr == "" {
			return r, true
		}
	}
	a.patchFailure = pf
	switch {
	case pf != nil:
		return a.patchFailureResult(pf), true
	case last != nil:
		return a.withRecovery(*last), true
	}
	return advanceResult{}, false
}

func (a *advance) deferAppleCandidate(candidate packsrc.ListEntry, reason string) advanceResult {
	next := "when `container ls` shows no running yolo jail, retry a fresh launch to build the pending candidate"
	if strings.Contains(reason, "unknown") || strings.Contains(reason, "could not") || strings.Contains(reason, "unrecognized") {
		next = "repair the Apple Container listing; verify `container ls` shows no running yolo jail, then retry a fresh launch"
	}
	why := fmt.Sprintf("%s checked candidate %s and left it pending because %s — %s", a.f.Label(),
		candidate.Label(), reason, next)
	a.warn("%s: %s", a.f.Label(), why)
	if a.o.freshCheck {
		result := a.freshRefusal("Apple Container cannot admit the freshly checked candidate while its build is deferred",
			fmt.Errorf("%s; the new build stays pending and a normal launch keeps using the previous good build", why))
		result.pending = &appleBuildPending{Reason: reason, Capture: a.f.CaptureArg()}
		return result
	}
	return a.serveOr(why)
}

// gitTooOld ends an advance whose walk refused this host's git as too old for the replay (PF-D58).
// Every replay, the series' base included, meets the same git, so the next step is updating it: the
// line says so in place of a retry, and so does the reason the jail is handed. With a good build
// serving, the walk's apply error holds a re-walk to the next check, which the line names after the
// update.
func (a *advance) gitTooOld(e *packsrc.GitTooOldError) advanceResult {
	f := a.f
	next := "update git, and " + a.next() + " builds it"
	if a.serves() {
		next = "update git, then " + a.retryStep()
	}
	a.warn("%s: %s, and this host's git is %s — %s; %s", f.Label(), e.Need(), e.Have, a.runsNow(), next)
	why := fmt.Sprintf("%s's series could not be replayed on the host (%s, and "+
		"the host's git is %s) — update git on the host, and %s builds it", f.Label(), e.Need(), e.Have, a.next())
	a.problem = oneLineErr(errors.New(why))
	r := a.finish(nil, forkBuild{}, 0, nil, why)
	r.failed = true
	return r
}

// baseEntry is the series' base as an entry of the walk's list: the list's own entry for it when the
// last check listed it (its version tag), else the commit alone.
func (a *advance) baseEntry() packsrc.ListEntry {
	if c := a.rec.Check; c != nil {
		for _, e := range c.List {
			if e.Commit == a.series.Base {
				return e
			}
		}
	}
	return packsrc.ListEntry{Commit: a.series.Base}
}

// goodBuild is the record's good build, nil for none.
func (a *advance) goodBuild() *packsrc.GoodBuild {
	if a.rec == nil {
		return nil
	}
	return a.rec.Good
}

// runsNow says what this launch runs while the advance does not move: the good build, or nothing.
func (a *advance) runsNow() string {
	if a.serves() {
		return "still running " + a.servingLine()
	}
	return a.hasNo()
}

// THE NOTCH'S WORDS (PF-D50, PPX-D28): what this advance's lines call the place the program or the
// extension runs, and the act that tries again — a jail and its next fresh launch; `yolo host` and
// its next launch of the program, whose floor installs what a patched fork's advance leaves; or the
// host and its next `yolo host apply --assert`, whose acting posture is where a patched extension's
// host advance runs (advanceOptions.host). A jail's `yolo capture` speaks as a jail launch, whose
// build serves the next one.

// hostTree reports whether this advance is a patched extension's at the host's render.
func (a *advance) hostTree() bool { return a.o.host && a.f.IsTree() }

// runner is what runs the build this advance readies: "this jail", "`yolo host`" for a patched
// fork at the host floor, or "the host" for a patched extension at the host's render.
func (a *advance) runner() string {
	switch {
	case a.hostTree():
		return "the host"
	case a.o.host:
		return "`yolo host`"
	case a.o.background:
		return "the next fresh launch"
	}
	return "this jail"
}

// hasNo says the program or the extension is missing where it runs.
func (a *advance) hasNo() string {
	if a.o.host && !a.f.IsTree() {
		return "the programs yolo installs on the host do not include " + a.f.Bin
	}
	if a.o.background {
		return "this machine has no build of " + a.f.Thing()
	}
	return a.runner() + " has no " + a.f.Thing()
}

// startsOn is how a launch that stops waiting goes on, followed by what serves: "this jail starts
// on", "`yolo host` starts <bin> on", or "the host keeps", where no jail is starting.
func (a *advance) startsOn() string {
	switch {
	case a.hostTree():
		return "the host keeps"
	case a.o.host:
		return "`yolo host` starts " + a.f.Bin + " on"
	case a.o.background:
		return "the next fresh launch starts on"
	}
	return "this jail starts on"
}

// waiter is what waits for a build while something serves: "this launch", "`yolo host`", or "yolo"
// at the host's render, where no launch is waiting.
func (a *advance) waiter() string {
	switch {
	case a.hostTree():
		return "yolo"
	case a.o.host:
		return "`yolo host`"
	case a.o.background:
		return "the background update"
	}
	return "this launch"
}

// ctrlCStarts is what a Ctrl-C during the build does, followed by what serves: "starts this jail
// on", "starts <bin> on", or "keeps the host on".
func (a *advance) ctrlCStarts() string {
	switch {
	case a.hostTree():
		return "keeps the host on"
	case a.o.host:
		return "starts " + a.f.Bin + " on"
	}
	return "starts this jail on"
}

// next is the act that tries again: the next fresh launch, the next `yolo host -- <bin>`, or the
// next `yolo host apply --assert`.
func (a *advance) next() string {
	switch {
	case a.hostTree():
		if config.HostManagementMode() != config.HostManagementOwn {
			// Under "none" that apply writes nothing (hostApplyStep).
			return "the next `yolo host apply --assert` once `" + config.HostManagementOwnCommand + "` has run"
		}
		return "the next `yolo host apply --assert`"
	case a.o.host:
		return "the next `yolo host -- " + a.f.Bin + "`"
	case a.o.background:
		return "the next background update"
	}
	return "the next fresh launch"
}

// later is next without its article, for a retry after a back-off: "a fresh launch", "`yolo host --
// <bin>`", or "`yolo host apply --assert`".
func (a *advance) later() string {
	switch {
	case a.hostTree():
		if config.HostManagementMode() != config.HostManagementOwn {
			return "`yolo host apply --assert` once `" + config.HostManagementOwnCommand + "` has run"
		}
		return "`yolo host apply --assert`"
	case a.o.host:
		return "`yolo host -- " + a.f.Bin + "`"
	case a.o.background:
		return "the next background update"
	}
	return "a fresh launch"
}

// retryStep is when an apply error is replayed again (PF-D45): at the next check while the good build
// serves, at the next fresh launch while nothing does; and `yolo pack update` at once.
func (a *advance) retryStep() string {
	if a.serves() {
		return "the next check, in an hour, retries it, or `yolo pack update` now"
	}
	return a.next() + " retries it, or `yolo pack update` now"
}

// serveOr ends an advance that builds nothing: the good build when it serves, else why's reason.
func (a *advance) serveOr(why string) advanceResult {
	if a.problem == "" {
		// Successful last-good delivery clears its no-build reason; retain the act's failure
		// independently so the background outcome and next-launch report keep the real cause.
		a.problem = oneLineErr(errors.New(why))
	}
	r := a.finish(nil, forkBuild{}, 0, nil, why+" — "+a.next()+" tries again")
	r.failed = true
	return r
}

// noFit ends an advance whose list nothing on it takes: held at the good build, or nothing.
func (a *advance) noFit(edited bool, newest string) advanceResult {
	why := fmt.Sprintf("no upstream version %s follows takes its patch series", a.f.Label())
	if newest != "" {
		why = fmt.Sprintf("upstream %s does not take %s's patch series", newest, a.f.Label())
	}
	if !a.serves() {
		next := "`yolo pack status` prints the git commands that rebase the series onto the upstream it does not fit"
		if edited {
			next += "; reverting the edit brings back the good build " + run.GoodBuildLabel(a.rec.Good)
		}
		r := a.finish(nil, forkBuild{}, 0, nil, why+" — "+next)
		r.failed = true
		if !a.leaveToLaunch(&r) {
			a.warn("%s: nothing to build — %s; %s", a.f.Label(), a.hasNo(), next)
		}
		return r
	}
	a.problem = oneLineErr(errors.New(why))
	r := a.finish(nil, forkBuild{}, 0, nil, "")
	r.failed = true
	return r
}

// baseFallback reports whether nothing serving may fall back to the series' base: the followed ref
// is a branch that contains it (§6.4). A tag or a commit hold gets none, since the user named it.
func (a *advance) baseFallback() bool {
	c := a.rec.Check
	return c != nil && movingReleaseRef(c.RefKind) && c.BaseOnBranch
}

// pendingOf is the walk's list as the advance walks it (§6.1, §6.2): every entry with a conflict
// recorded for the series, this yolo and this git passed over, never replayed again; and, when a
// good build serves at a launch, nothing at all once the first entry left is a failed build still
// backing off. A later entry backing off is passed over too.
func (a *advance) pendingOf(list []packsrc.ListEntry, exactGit bool) []packsrc.ListEntry {
	if len(list) == 0 {
		return nil
	}
	gitVer := ""
	if exactGit {
		gitVer, _ = a.packs.GitVersion()
	}
	backoff := a.o.launch && a.serves() && !a.o.freshCheck
	var out []packsrc.ListEntry
	for _, e := range list {
		if a.conflicted(e.Commit, gitVer) {
			continue
		}
		if backoff && a.backingOff(e.Commit) {
			if len(out) == 0 {
				return nil // the first entry the walk reaches is backing off: nothing is pending
			}
			continue
		}
		out = append(out, e)
	}
	return out
}

// conflicted reports whether a conflict is recorded for commit under the series as it stands and
// this yolo, and under gitVer — or under any git when gitVer is "" (pendingOf).
func (a *advance) conflicted(commit, gitVer string) bool {
	for _, o := range a.rec.Outcomes {
		if o.Kind == packsrc.OutcomeConflict && o.Commit == commit && o.Series == a.series.Digest &&
			o.Yolo == a.yolo && (gitVer == "" || o.Git == gitVer) {
			return true
		}
	}
	return false
}

// backingOff reports whether a build of commit with the series and recipe as they stand failed
// under this yolo and is still inside OQ-PD26's back-off: a day, doubling to a week.
func (a *advance) backingOff(commit string) bool {
	o := a.buildFailure(commit)
	return o != nil && patchedNow().Before(autoCaptureRetryAt(capture.AutoFailure{Failures: o.Count,
		Last: time.Unix(o.At, 0)}))
}

// buildFailure is the failed-build outcome recorded for commit under the series, the recipe and
// this yolo, or nil. Another candidate (another commit, series or recipe) or another yolo is a new
// key, so it resets the back-off.
func (a *advance) buildFailure(commit string) *packsrc.EntryOutcome {
	if a.rec == nil {
		return nil
	}
	for i := range a.rec.Outcomes {
		o := &a.rec.Outcomes[i]
		if o.Kind == packsrc.OutcomeBuildFailed && o.Commit == commit && o.Series == a.series.Digest &&
			o.Recipe == a.recipe && o.Yolo == a.yolo {
			return o
		}
	}
	return nil
}

// failedNewerBuild is this advance's FAILED NEWER BUILD (buildFailureOf, OQ-PPX3): a recorded
// failure of the newest candidate's build, still backing off, while a build of the series as it
// stands serves. A foreground act stops on it as on a patch failure (patchFailureResult), so the
// older build runs only under a hatch or a hold. nil for the acts that build regardless — `yolo
// capture` and a fresh preparation — and for the background advance and a shared lane, which
// record and report a failure but serve no launch.
func (a *advance) failedNewerBuild() *packsrc.PatchFailure {
	if !a.stopsOnNewerFailure() {
		return nil
	}
	return buildFailureOf(a.f, a.rec, a.in, a.series, a.recipe, a.o.workspace)
}

// stopsOnNewerFailure reports whether this act STOPS when a newer candidate's build comes to nothing
// while a good build of the series as it stands serves (OQ-PPX3; PD-NF1 for yolo's own build steps,
// the maintainer's ruling of 2026-10-16: docs/reference/program-delivery/rulings.md): a foreground act that would
// run the program — a jail launch, `yolo host -- <bin>`, `yolo host apply` — so the older build runs
// only under a recovery hatch or an `agent_updates` hold, never on its own. Not `yolo capture` or a
// fresh preparation, which fail on their own terms; not the background advance or a shared lane,
// which record what failed for the next launch to stop on; not an upstream build (YOLO_SKIP_PATCHES),
// itself a hatch.
func (a *advance) stopsOnNewerFailure() bool {
	return !a.o.background && !a.o.sharedOwned && !a.o.force && !a.o.freshCheck && a.series != nil && a.serves() &&
		!a.f.Upstream && run.PatchedForkHold(a.f) == ""
}

// replayFailure is this advance's APPLY ERROR read from its record as what stops the act
// (replayFailureOf, PD-NF1), nil for an act that does not stop on it (stopsOnNewerFailure).
func (a *advance) replayFailure() *packsrc.PatchFailure {
	if !a.stopsOnNewerFailure() {
		return nil
	}
	return replayFailureOf(a.f, a.rec, a.in, a.series, a.recipe)
}

// yoloStepFailure is PD-NF1's stop for a newer candidate, target, whose build one of YOLO'S OWN
// STEPS kept from running or finishing (cause, a packsrc.BuildCause; detail what it said): as a
// PatchFailure of Kind packsrc.PatchFailureBuild, which patchFailureResult refuses with the one
// error block, naming the repair for that step and the hatches. nil when this act does not stop on
// it (stopsOnNewerFailure), during the walk-back, whose older builds it tries in turn, and while the
// series' base is built next (thenBase, with nothing serving). Never written to the record: the
// causes a later launch must stop on as well are recorded where they are met (a build jail that did
// not start, as a failed build; an apply error, as CheckRecord.ApplyErr).
func (a *advance) yoloStepFailure(target packsrc.ListEntry, cause, detail string) *packsrc.PatchFailure {
	if a.walkBackHold != nil || a.thenBase || !a.stopsOnNewerFailure() {
		return nil
	}
	return &packsrc.PatchFailure{Owner: a.f.Key(), Inputs: a.in, Series: a.series.Digest, Target: target,
		Kind: packsrc.PatchFailureBuild, Cause: cause, Detail: detail, Seq: a.seq,
		Retry: "yolo capture " + shquote.Quote(a.f.CaptureArg())}
}

// recordsYoloStep reports whether a build of a newer candidate that yolo's own step kept from running
// is recorded as that candidate's failed build (PD-NF1): while a good build serves, whatever the act,
// so the background advance's and `yolo capture`'s stop the next launch too; never during the
// walk-back or before the series' base, nor for an upstream build, whose back-off is its own.
func (a *advance) recordsYoloStep() bool {
	return a.serves() && a.series != nil && !a.thenBase && a.walkBackHold == nil && !a.f.Upstream
}

// walk replays the series down list and records each outcome, and says each conflict and each
// member already upstream once, on the launch that found it. ofList marks a walk of the check's list
// (not the series' base alone), whose apply error finish records (PF-D45). It takes what is left of
// the replay's bound (PF-D44).
func (a *advance) walk(list []packsrc.ListEntry, ofList bool) packsrc.WalkResult {
	w := a.walkOnce(list, ofList)
	for reread := 0; reread < maxReplayRereads && errors.Is(w.Err, packsrc.ErrStaleReplay) && !a.interrupted(); reread++ {
		// ANOTHER YOLO PROCESS CHANGED THE CHECK AUTHORITY between this walk's read and its write (several
		// launches of one fork at once). recordReplay has already reread the record into a.rec, so the walk
		// binds a fresh snapshot of it and replays again: nothing stale is trusted, and the launch proceeds
		// on the other process's result instead of stopping for a relaunch.
		a.patchFailure = nil
		w = a.walkOnce(list, ofList)
	}
	return w
}

// maxReplayRereads bounds how many times a walk rereads changed check authority before it stops.
const maxReplayRereads = 3

// replayRecordHook is a test seam called after a walk's replay and before its record is written.
var replayRecordHook func()

func (a *advance) walkOnce(list []packsrc.ListEntry, ofList bool) packsrc.WalkResult {
	defer advanceSpan(a.f, "replay").End() // the series replayed onto each candidate on the list
	a.replayRecordAuthorized = false
	start := time.Now()
	snapshot, err := a.replaySnapshot()
	if err != nil {
		return packsrc.WalkResult{Fit: -1, Err: fmt.Errorf("binding replay to its original check: %w", err)}
	}
	a.replayBinding = &snapshot
	if a.repairToken, err = observeBackgroundRepairToken(a.f.Key(), a.packs, snapshot, list, a.ctx, a.o.background); err != nil {
		if !a.o.background {
			return packsrc.WalkResult{Fit: -1, Err: fmt.Errorf("reading detached failure evidence before replay: %w", err)}
		}
		a.repairToken = nil
		a.warn("%s: could not observe detached failure evidence before this replay (%v); it remains unresolved for a later advance",
			a.f.Label(), err)
	}
	w := a.packs.WalkSeries(a.repo, a.subdir, a.series, list, packsrc.WalkOptions{Snapshot: &snapshot,
		Spent: a.replaySpent, StopOnPatchFailure: true})
	a.replaySpent += replayElapsed(start)
	if pf := w.PatchFailure(); pf != nil {
		pf.Owner, pf.Inputs, pf.Series, pf.Seq = a.f.Key(), a.in, a.series.Digest, snapshot.Seq
		if pf.Log == "" && a.o.workspace != "" {
			pf.Log = paths.WorkspaceLogPath(a.o.workspace, run.LaunchLogName)
		}
		a.patchFailure = pf
		// A walk-back's older conflict is recorded, and the newest's block is the one said — and only
		// once the walk-back has run out: one that succeeds says its disclosure line alone, and one that
		// runs out says the block with the hatch list as it then stands (patchFailureResult).
		if !a.walkingBack && (pf.Kind == "base" || !a.walkBackOn()) {
			a.reportPatchFailure(pf, a.patchFailureText(pf))
		}
	}
	if a.interrupted() || a.lockHeldSkip(w.Err) {
		return w // a held mirror lock replayed nothing: nothing is recorded, and the key is skipped
	}
	if ofList {
		a.walked, a.applyErr = true, nil
		if err := a.walkErr(w); w.Fit < 0 && w.Base == nil && err != nil {
			a.applyErr = &packsrc.ApplyError{Seq: snapshot.Seq, Error: oneLineErr(err)}
		}
	}
	if replayRecordHook != nil {
		replayRecordHook()
	}
	recorded := a.recordReplay(snapshot, w)
	if errors.Is(recorded.Err, packsrc.ErrStaleReplay) {
		w.Err, w.Fit = recorded.Err, -1
		return w
	}
	if a.patchFailure != nil {
		return w
	}
	var fit *packsrc.ReplayResult
	if w.Fit >= 0 {
		fit = &w.Results[w.Fit]
	}
	for _, r := range w.Results {
		switch {
		case r.Conflict != nil:
			paths := strings.Join(r.Conflict.Paths, ", ")
			if paths == "" {
				paths = "(no path named)"
			}
			a.pr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("%s: upstream %s does not take the patch series —",
				a.f.Label(), r.Entry.Label())))
			a.dim("  %s conflicts in %s", r.Conflict.Member, paths)
			a.dim("  %s", a.heldLine(fit))
			for _, l := range a.f.RebaseRecipe().Repair(r.Entry, packsrc.RecipeLead, "  ") {
				a.dim("%s", l)
			}
		case r.Clean:
			for _, m := range r.Upstream {
				a.dim("  %s is already in upstream %s; drop it from %s", m, r.Entry.Label(), a.series.Dir)
			}
			for _, m := range r.Empty {
				a.dim("  %s was empty when written and makes no change of its own; drop it from %s", m, a.series.Dir)
			}
		}
	}
	return w
}

// heldLine is the conflict message's third line (§8.2): what runs while the newest does not fit.
func (a *advance) heldLine(fit *packsrc.ReplayResult) string {
	switch {
	case fit != nil:
		return "building the newest fit, " + fit.Entry.Label() + ", instead"
	case a.serves():
		return "still running " + a.servingLine()
	case a.baseFallback():
		return "nothing runs yet: building the series at its base " + shortSHA(a.series.Base)
	}
	return "nothing runs: nothing on the list takes the series"
}

// walkErr is a walk's apply error, nil when every entry it reached was settled.
func (a *advance) walkErr(w packsrc.WalkResult) error {
	if w.Err != nil {
		return w.Err
	}
	if len(w.Results) == 0 {
		return errors.New("nothing was replayed")
	}
	return w.Results[len(w.Results)-1].Err
}

// entryWithVersion is e with the version the good build records: its own, or for an untagged
// branch tip the newest version on the last check's list, all of which the tip contains (GoodBuild's
// "the newest version its commit contains"), so a later list is cut above it.
func (a *advance) entryWithVersion(e packsrc.ListEntry) packsrc.ListEntry {
	if e.Version != "" || !e.Tip || a.rec.Check == nil {
		return e
	}
	for _, v := range a.rec.Check.List {
		if !v.Tip && v.Version != "" {
			e.Version = v.Version
			return e
		}
	}
	return e
}

// buildFailedLines are a failed build's lines (§8.1): the error, where its output is, and the
// next steps — or, when the series' base is built next (thenBase), that.
func (a *advance) buildFailedLines(b forkBuild, err error, retryAt time.Time) {
	f := a.f
	what := run.WithSeries(b.Entry.Label(), b.Series)
	if pf := a.failedNewerBuild(); pf != nil && pf.Target.Commit == b.Commit && !a.thenBase {
		// IT STOPS THE ACT (OQ-PPX3): the error block that follows names the repair and the hatches,
		// and nothing runs the good build in its place unless one of them is set.
		a.warn("%s: the build of %s failed: %v", f.Label(), what, err)
		if !a.printRunFailure() && a.o.workspace != "" {
			a.dim("  its output is above, and in %s", paths.WorkspaceLogPath(a.o.workspace, run.LaunchLogName))
		}
		return
	}
	tail := a.runsNow()
	switch {
	case a.thenBase:
		tail = a.baseNext()
	case a.o.background && a.serves():
		// The next fresh launch stops on it until a build of it succeeds (OQ-PPX3), and says the ways on.
		tail = "the next fresh launch stops on it until a build of it succeeds"
	}
	a.warn("%s: the build of %s failed: %v — %s", f.Label(), what, err, tail)
	if !a.printRunFailure() && a.o.workspace != "" {
		a.dim("  its output is above, and in %s", paths.WorkspaceLogPath(a.o.workspace, run.LaunchLogName))
	}
	switch {
	case a.thenBase:
	case a.serves():
		a.dim("  `yolo capture %s` retries it now; %s retries it after %s", f.CaptureArg(), a.later(),
			retryAt.Local().Format("2006-01-02 15:04"))
		a.dim("  to stay on the running version: `agent_updates` off for pack %s, or a tag `?ref=` in a manifest you own", f.Pack)
	default:
		a.dim("  %s tries again, or `yolo capture %s` now", a.next(), f.CaptureArg())
		if g := a.goodBuild(); g != nil && g.Recipe != a.recipe {
			a.dim("  reverting the edit to the series or the build brings back the good build %s", run.GoodBuildLabel(g))
		}
	}
}

// baseNext is what a failed build's line says follows it when the series' base is built next.
func (a *advance) baseNext() string {
	return a.hasNo() + " from it, so the series is built at its base " +
		a.baseEntry().Label() + " instead"
}

// build runs the build act for b and settles its outcome under the build's lock (settle): the
// move, a recorded failure, or nothing recorded, and then the hand. With nothing serving, a fit
// whose build fails or cannot be put in place sends the advance on to the series' base (PF-D23).
func (a *advance) build(b forkBuild, base baseWhy, edited bool) advanceResult {
	f := a.f
	if b.parentImagePackages == nil {
		b.parentImagePackages = a.o.imagePackages
	}
	b.parentLaunch = a.o.parentLaunch
	// ONE CAUSE, ONCE (buildcauses.go): a build jail sealed as an earlier one of this act was, whose
	// own config was refused, would be refused the same way, so it is not started.
	if refused := a.o.report.refusedSeal(f); refused != nil {
		a.o.report.skipLine(f, refused, a.o.errw)
		// WITH A GOOD BUILD SERVING, IT STOPS THE ACT (PD-NF1): nothing ran for this key, so nothing is
		// recorded, and the next launch tries again.
		if pf := a.yoloStepFailure(b.Entry, packsrc.BuildCauseJail, "its build jail was not started: it would be set up "+
			"the same way as "+refused.label+"'s build jail, which yolo refused to start at this launch"); pf != nil {
			a.holdStopped(refused.cause)
			return a.patchFailureResult(pf)
		}
		return a.notStarted(refused.cause)
	}
	wait := ""
	switch {
	case a.serves() && a.o.launch && !a.o.background:
		runs := "the good build " + run.GoodBuildLabel(a.rec.Good)
		if a.serving == nil {
			runs = a.servingName()
		}
		wait = fmt.Sprintf("%s waits for it, at most %s, and a Ctrl-C %s %s instead", a.waiter(), forkBuildWaitBound,
			a.ctrlCStarts(), runs)
		a.sayUnlessReport("%s: %s; building it — %s", f.Label(), a.takes(b.Entry), wait)
	case base == baseNone:
		a.sayUnlessReport("%s: %s; building it", f.Label(), a.takes(b.Entry))
	}
	a.builds++
	if a.tried == nil {
		a.tried = map[string]bool{}
	}
	a.tried[b.Commit] = true
	// Under the walk-back the series' base is one of the older entries it tries (walkBack), not the
	// next step after the newest fit.
	a.thenBase = base == baseNone && !a.serves() && a.baseFallback() && b.Commit != a.series.Base && !a.walkBackOn()
	startFail := a.buildFailure(b.Commit)
	startGood := a.goodBuild()
	a.boundHit, a.ownLock = false, b.lockPath()
	var preRunErr error
	mode := buildMode{force: a.o.force, packs: a.packs, lock: pidlock.NoWait, replaySpent: a.replaySpent,
		runtime: a.o.runtime, admitCtx: a.ctx, preRunErr: &preRunErr, admitGuard: a.capturePublicationGuard()}
	if a.replayBinding != nil {
		mode.sourceReplay = a.sourceReplay(b)
	}
	if a.o.report != nil {
		// THE BUILD'S START LINE (PF-D79): what the lines above say without a report, before the build
		// line runs — what is built, why, the wait, the log and the build's disclosures.
		why := a.why
		if base != baseNone {
			why = a.baseClause(base)
		}
		what := run.WithSeries(b.Entry.Label(), b.Series)
		if b.Series.Len() > 0 {
			what += " (series " + b.Series.ShortDigest() + ")"
		}
		a.inFlight = a.o.report.begin(buildStart{fork: f, why: why, wait: wait, what: what, line: b.buildLine()}, a.o.slot)
		mode.run = a.inFlight
	}
	if a.o.host {
		// AT THE HOST the build jail's own stdout is this process's stderr (hostJailStdout): a
		// `yolo host` launch's stdout is the agent's. A child's build jail writes to the child's own
		// streams, the writers runForkBuildChild hands it. And it is KEPT, in the build's own log
		// (buildJailOutput): the raw stream reaches no launch log, so without it a host build's output
		// was in no file at all.
		mode.jailStdout = hostJailStdout()
		mode.keepJailOutput = true
	}
	if a.o.launch {
		mode.lock = pidlock.Mode{Wait: true, Bound: forkBuildLockBound, Cancel: a.ctx.Done()}
		if a.o.background {
			mode.lock = pidlock.NoWait // a held build lock skips the key (§6.2 rule 5)
		}
		mode.afterLock = func() (*capture.Entry, error, bool) { return a.afterLock(b, startGood, startFail) }
		// A CHILD whenever a Ctrl-C must end the build and not the launch: a good build serves
		// (PF-D25), or the advance is one of a pool's (XB-D10), whose builds run side by side — two
		// in-process build jails would share this process's signal arms and pack-record scope; and at
		// every jail launch, so its output can be kept off the terminal (PF-D79). In a pool a.ctx is
		// the pool's one interrupt scope's, which a first advance's runs under too (PF-D80).
		if a.serves() || a.o.ctx != nil || a.o.report != nil {
			mode.runJail = func(staging string, b forkBuild, s captureStreams) int {
				rc, bound := forkBuildChild(a.ctx, forkBuildWaitBound, staging, b, s, a.o.color)
				a.boundHit = bound
				if (a.o.background || a.o.sharedOwned) && a.ctx.Err() != nil {
					// A SIGTERM OR SIGHUP STOPPED THE BACKGROUND ADVANCE (XB-D19): its build child's group
					// is gone, and nothing stops a build jail when the yolo that started it dies, so it is
					// removed by name before the build's staging is looked at.
					a.removeBuildJailOf(staging)
				}
				return rc
			}
		}
	}
	if a.o.runtime == "container" {
		nextRunJail := mode.runJail
		mode.runJail = func(staging string, b forkBuild, s captureStreams) int {
			capabilitySpan := advanceSpan(f, "build_capability")
			canBuild, reason := appleContainerBuildCapability(a.ctx)
			capabilitySpan.End()
			if !canBuild {
				preRunErr = appleBuildDeferred{reason: reason}
				return 130
			}
			if nextRunJail != nil {
				return nextRunJail(staging, b, s)
			}
			return forkBuildRunJail(staging, b, s, a.o.color, captureAct{runtime: a.o.runtime})
		}
	}
	if jail := mode.runJail; jail != nil && a.o.pool != nil {
		// Under a BUILD SLOT (XB-D10), saying at once that it started; a Ctrl-C while it waits for one
		// ends it unbuilt, as one during the build does (130, read by settle as the interrupt).
		mode.runJail = func(staging string, b forkBuild, s captureStreams) int {
			rc := 130
			slotWait := advanceSpan(f, "build_slot_wait")
			defer slotWait.End()
			a.o.pool.build(a.ctx, func() {
				slotWait.End()
				if a.o.started != nil {
					a.o.started()
				}
				rc = jail(staging, b, s)
			})
			return rc
		}
	}
	var settled *advanceResult
	mode.settle = func(entry *capture.Entry, err error) {
		if isAppleBuildPending(err) {
			return // Admission deferred without a child; leave failure/backoff settlement alone.
		}
		a.endRun(err)
		r := a.settle(b, entry, err, base, edited)
		settled = &r
	}
	_, err := buildFork(b, mode, a.o.out, a.o.errw, a.o.color)
	var pending *appleBuildPending
	var deferred appleBuildDeferred
	if errors.As(err, &pending) || errors.As(err, &deferred) {
		if a.inFlight != nil {
			a.inFlight.fail("deferred")
			a.inFlight = nil
		}
		reason := deferred.reason
		if pending != nil {
			reason = pending.Reason
		}
		// A NEWER CANDIDATE APPLE CONTAINER WILL NOT BUILD NOW STOPS THE ACT while a good build serves
		// (PD-NF1): nothing ran, so nothing is recorded, and the next launch asks the runtime again.
		if pf := a.yoloStepFailure(b.Entry, packsrc.BuildCauseRuntime, reason); pf != nil {
			return a.patchFailureResult(pf)
		}
		return a.deferAppleCandidate(b.Entry, reason)
	}
	r := advanceResult{}
	if settled != nil {
		r = *settled
	} else {
		a.endRun(err)
		r = a.settle(b, nil, err, base, edited) // the lock was never taken
	}
	a.inFlight.fail("done") // a no-op once the result line is written, which every path above writes
	a.inFlight = nil
	if !a.thenBase || !r.fellShort || a.interrupted() {
		return r
	}
	// THE SERIES' BASE, IN THIS SAME ADVANCE (PF-D23, §8.1): nothing serves and the newest fit came
	// to nothing, so the base is tried before the program goes, with a replay bound of its own.
	a.thenBase = false
	a.replaySpent = 0
	w := a.walk([]packsrc.ListEntry{a.baseEntry()}, false)
	if errors.Is(w.Err, packsrc.ErrStaleReplay) {
		return a.serveOr("another yolo changed this fork's build record; the next launch reads it again before building")
	}
	switch {
	case a.interrupted():
		return a.finish(nil, forkBuild{}, 0, nil, "")
	case a.patchFailure != nil:
		return a.patchFailureResult(a.patchFailure)
	case a.lockHeldSkip(w.Err):
		return a.skip(w.Err)
	case w.Base != nil:
		a.warn("%s: %s", f.Label(), w.Base.Error())
		return a.serveOr(fmt.Sprintf("%s's series does not apply at its own base (%s)", f.Label(), w.Base.Error()))
	case w.Fit < 0:
		err := a.walkErr(w)
		a.warn("%s: could not replay the series at its base: %v — %s", f.Label(), err, a.runsNow())
		return a.serveOr(fmt.Sprintf("%s's series could not be replayed on the host (%v)", f.Label(), err))
	}
	res := a.build(forkBuild{Fork: f, Commit: a.series.Base, Platform: a.o.platform, Series: a.series,
		Entry: w.Results[w.Fit].Entry}, baseBuildFailed, edited)
	res.failed = true // what was asked for did not build, whatever the base did
	return res
}

// endRun closes the build's progress line on a build that came to nothing, with what ended it, so
// the lines settle prints for it follow it whole. An admitted build's result line is its move line
// (moved), so a nil err leaves the line to it.
func (a *advance) endRun(err error) {
	if a.inFlight == nil || err == nil {
		return
	}
	var waited waiterFailure
	var lockTimeout forkLockTimeout
	var source forkSourceError
	switch {
	case a.interrupted() || errors.Is(err, pidlock.ErrCanceled):
		a.inFlight.fail("interrupted")
	case a.boundHit:
		a.inFlight.fail("stopped at the " + forkBuildWaitBound.String() + " bound")
	case errors.As(err, &waited):
		a.inFlight.fail("another launch's build of it failed")
	case errors.As(err, &lockTimeout), errors.Is(err, errForkBuildLocked):
		a.inFlight.fail("another build of it holds its lock")
	case errors.Is(err, errForkBuildNotStarted):
		var ns forkBuildNotStarted
		errors.As(err, &ns)
		a.inFlight.failSaying(err.Error(), ns.buildCause(sealPacks(a.f)).Lines)
	case errors.As(err, &source):
		a.inFlight.fail("its source could not be put in place")
	default:
		a.inFlight.fail("failed")
	}
}

// printRunFailure prints, under a failed build's line, its last lines and where its whole output
// is (buildRun.failureLines), and reports whether there was a run to print.
func (a *advance) printRunFailure() bool {
	if a.inFlight == nil {
		return false
	}
	for _, l := range a.inFlight.failureLines() {
		a.pr.Print(l)
	}
	return true
}

// settle is the build act's result, settled while the build's lock is held (buildMode.settle,
// §6.6): the move of an admitted build; the record of a build line that failed or ran past the
// bound; and for everything else, which records nothing, its line. It hands the jail what runs.
func (a *advance) settle(b forkBuild, entry *capture.Entry, err error, base baseWhy, edited bool) advanceResult {
	f := a.f
	if a.o.freshCheck && isSharedDemandStateLockHeld(err) {
		return a.freshRefusal("the build could not be authorized for publication yet", err)
	}
	if err == nil {
		return a.moved(b, entry, base, edited)
	}
	if a.lockHeldSkip(err) && !a.interrupted() {
		return a.skip(err)
	}
	if a.interrupted() || errors.Is(err, pidlock.ErrCanceled) {
		return a.finish(nil, forkBuild{}, 0, nil, "the advance was interrupted — "+a.next()+" builds it")
	}
	var patchFailure *packsrc.PatchFailure
	if errors.Is(err, packsrc.ErrStaleReplay) {
		a.warn("%s: another yolo changed this fork's build record while its build source was being prepared; %s", f.Label(), a.runsNow())
		return a.serveOr(fmt.Sprintf("another yolo changed %s's build record before its source could be built", f.Label()))
	}
	if errors.As(err, &patchFailure) {
		patchFailure.Owner, patchFailure.Inputs, patchFailure.Series, patchFailure.Seq = a.f.Key(), a.in, a.series.Digest, a.seq
		a.patchFailure = patchFailure
		a.reportPatchFailure(patchFailure, a.patchFailureText(patchFailure))
		return a.patchFailureResult(patchFailure)
	}
	if a.boundHit {
		// STOPPED AT THE BOUND (PF-D38, §8.1): a failed build, with its back-off, whether or not the
		// build line had started — a jail still booting at the bound (its own image build, say) took
		// as long as one that hung, and the next launch must not wait the whole bound again.
		return a.buildFailed(b, fmt.Errorf("it ran past the %s bound and was stopped", forkBuildWaitBound))
	}
	var waited waiterFailure
	var lockTimeout forkLockTimeout
	var source forkSourceError
	switch {
	case errors.As(err, &waited):
		// ANOTHER LAUNCH'S BUILD OF THIS CANDIDATE FAILED while this one waited (§6.6): its result is
		// this one's, recorded already, and nothing is rebuilt.
		tail := a.runsNow()
		if a.thenBase {
			tail = a.baseNext()
		} else if a.serves() && !a.o.background && !a.o.sharedOwned && !a.o.force && !a.o.freshCheck {
			// It stops this act (OQ-PPX3): the error block run() says next names the ways on.
			tail = "the error below names the ways on"
		}
		a.warn("%s: another launch's build of %s failed while this one waited: %s — %s", f.Label(),
			b.Entry.Label(), waited.msg, tail)
		r := a.serveOrUnlessBase(fmt.Sprintf("%s's build of %s failed on the host (%s)", f.Label(), b.Entry.Label(), waited.msg))
		r.fellShort = true
		return r
	case errors.As(err, &lockTimeout):
		// THE WAIT RAN OUT (PD-NF1): with a good build serving, the act stops, the error block naming
		// the pid. Nothing is recorded — that build's own result is — and the next launch waits again.
		if pf := a.yoloStepFailure(b.Entry, packsrc.BuildCauseLock, oneLineErr(err)); pf != nil {
			return a.patchFailureResult(pf)
		}
		a.warn("%s: %v — %s; the next launch takes that build's result, and if that pid has hung, "+
			"stopping it lets the next launch build", f.Label(), err, a.runsNow())
		return a.serveOr(fmt.Sprintf("%s: %v", f.Label(), err))
	case errors.Is(err, errForkBuildLocked):
		// THE LOCK THAT IS NOT WAITED FOR is `yolo capture`'s and the background advance's alone (every
		// launch and `yolo host` wait, bounded, above): another build of this candidate is running and
		// records its own result, so this is no failure of it (PD-NF1). `yolo capture` fails on it with
		// the step that waits; the background skips the key (lockHeldSkip, above).
		a.warn("%s: %v", f.Label(), err)
		a.dim("  %s", captureWaitStep(f.CaptureArg()))
		return a.serveOr(fmt.Sprintf("%s: %v", f.Label(), err))
	case errors.Is(err, errForkBuildWorkspaceRetained):
		// A PREVIOUS OR THIS BUILD'S JAIL IS NOT YET KNOWN GONE: no verdict on the commit, so nothing
		// is recorded, no back-off starts, and the next launch tries again (patched-forks.md §7.1). With
		// a good build serving, this act stops on it (PD-NF1).
		if pf := a.yoloStepFailure(b.Entry, packsrc.BuildCauseWorkspace, oneLineErr(err)); pf != nil {
			r := a.patchFailureResult(pf)
			r.retained = run.WithSeries(b.Entry.Label(), b.Series) + " pending — " + oneLineErr(err)
			return r
		}
		a.warn("%s: %v — %s", f.Label(), err, a.runsNow())
		r := a.serveOr(fmt.Sprintf("%s: %v", f.Label(), err))
		r.retained = run.WithSeries(b.Entry.Label(), b.Series) + " pending — " + oneLineErr(err)
		return r
	case errors.Is(err, errForkBuildNotStarted):
		// THE BUILD JAIL STOPPED BEFORE ITS BUILD LINE RAN. What stopped it is the jail's to say, and
		// the error relays what it said (forkBuildNotStarted, PPX-D39, PPX-D42): a launch pre-flight's
		// refusal, a runtime that would not start it, or a boot that failed, whose record names each
		// failed generator's pack and file. WHILE A GOOD BUILD SERVES IT IS THE CANDIDATE'S FAILED BUILD
		// (PD-NF1, superseding PF-D21): recorded with its cause and the back-off, so this act stops and
		// so does every act inside the back-off — the background advance's next launch included — until
		// `yolo capture` builds it or the back-off ends. With nothing serving, nothing is recorded and
		// the launch's missing-build refusal says the cause, as before.
		var ns forkBuildNotStarted
		errors.As(err, &ns)
		cause := ns.buildCause(sealPacks(f))
		if a.inFlight != nil && a.inFlight.logPath != "" {
			cause.Log = a.inFlight.logPath
		}
		if ns.configRefused(f) {
			a.o.report.noteRefused(f, cause)
		}
		recorded := a.recordsYoloStep()
		if recorded {
			a.recordOnly(&packsrc.EntryOutcome{Commit: b.Commit, Kind: packsrc.OutcomeBuildFailed, Series: a.series.Digest,
				Yolo: a.yolo, Recipe: a.recipe, Error: oneLineErr(err), Count: 1, At: patchedNow().Unix(),
				Cause: packsrc.BuildCauseJail})
		}
		pf := a.yoloStepFailure(b.Entry, packsrc.BuildCauseJail, oneLineErr(err))
		retry := a.retryNotStarted()
		if recorded {
			retry = "`yolo capture " + a.f.CaptureArg() + "` builds it"
		}
		if a.o.report == nil {
			// AN ACT OF ITS OWN (`yolo capture`, `yolo host`) says it here, the cause on lines of its own.
			tail := a.runsNow()
			switch {
			case pf != nil:
				tail = "the error below names the ways on"
			case recorded && a.o.background:
				tail = "the next fresh launch stops on it until a build of it succeeds"
			}
			a.warn("%s: %v — %s", f.Label(), err, tail)
			for _, l := range notStartedLines(err, sealPacks(f), "  ", retry) {
				a.epr.Print(richtext.Escape(l))
			}
			if a.o.runtime == "container" {
				a.dim("  On Apple Container a capture jail cannot start beside a running jail: if that is what "+
					"stopped it, `yolo capture %s` builds it once the other jails stop", f.CaptureArg())
			}
		}
		if pf != nil {
			if cause.Log != "" {
				pf.Log = cause.Log
			}
			a.holdStopped(cause)
			return a.patchFailureResult(pf)
		}
		return a.notStarted(cause)
	case errors.As(err, &source):
		// AN APPLY ERROR in the build's own replay: nothing recorded against the entry, and the next
		// check retries it (PF-D45).
		a.applyErr = &packsrc.ApplyError{Seq: a.seq, Error: oneLineErr(err)}
		// With a good build serving it stops the act (PD-NF1, superseding PF-D45's serving); finish
		// records the error, which stops the acts after it until the next check.
		if pf := a.yoloStepFailure(b.Entry, packsrc.BuildCauseReplay, oneLineErr(err)); pf != nil {
			return a.patchFailureResult(pf)
		}
		tail := a.runsNow() + "; " + a.retryStep()
		if a.thenBase {
			tail = a.baseNext()
		}
		a.warn("%s: %v — %s", f.Label(), err, tail)
		r := a.serveOrUnlessBase(fmt.Sprintf("%s's series could not be put in place on the host (%v)", f.Label(), err))
		r.fellShort = true
		return r
	}
	// THE BUILD LINE RAN AND FAILED: recorded, with the back-off.
	return a.buildFailed(b, err)
}

// notStarted ends an advance whose build jail stopped before its build line, or would have, with
// cause: the good build when it serves, held by the cause, which a jail launch's report says once
// per cause when its act ends (buildReport.hold); otherwise nothing, the cause carried to the
// launch, whose refusal or warning says it once (internal/cli/run's missingbuilds.go). The reason
// names no key, so a jail's gate says it once for every extension that shares it.
func (a *advance) notStarted(cause *entrypoint.BuildCause) advanceResult {
	why := "its build jail exited before its build line ran on the host"
	if cause != nil && len(cause.Lines) > 0 {
		why = "its build jail refused to start on the host"
	}
	r := a.serveOr(why)
	if r.problem == "" {
		r.problem = why
	}
	switch {
	case r.delivery.Key == "" && r.delivery.Reason != "":
		r.delivery.Cause = cause
		a.leaveToLaunch(&r)
	case a.serves() && cause != nil:
		a.o.report.hold(a.f, a.runsNow(), a.retryNotStarted(), a.o.runtime, cause)
	}
	return r
}

// holdStopped is buildReport.hold for a newer build whose jail did not start and which STOPS this act
// (PD-NF1): its cause is said once per cause when the act's builds end, beside every key it stopped,
// and the error block names the ways on. Under the patch-failure bypass, which runs the good build
// in its place, the group says what still runs instead.
func (a *advance) holdStopped(cause *entrypoint.BuildCause) {
	runs := ""
	if a.continuesPastFailure() {
		runs = a.runsNow()
	}
	a.o.report.hold(a.f, runs, "`yolo capture "+a.f.CaptureArg()+"` builds it", a.o.runtime, cause)
}

// buildLog is the path of this act's build's own log, "" when it keeps none.
func (a *advance) buildLog() string {
	if a.inFlight == nil {
		return ""
	}
	return a.inFlight.logPath
}

// retryNotStarted is what builds a build whose jail stopped before its build line, once its cause
// is fixed: its capture, and the act that tries again.
func (a *advance) retryNotStarted() string {
	return "`yolo capture " + a.f.CaptureArg() + "` builds it; " + a.next() + " tries too"
}

// buildFailed records b's failed build — counted against the failures the record holds for its key
// (OQ-PD26's back-off) — and says it. Under the build's lock (settle), so a launch that waited on
// it reads the failure before it can take the lock (§6.6).
func (a *advance) buildFailed(b forkBuild, err error) advanceResult {
	f := a.f
	now := patchedNow()
	o := &packsrc.EntryOutcome{Commit: b.Commit, Kind: packsrc.OutcomeBuildFailed, Series: a.series.Digest,
		Yolo: a.yolo, Recipe: a.recipe, Error: oneLineErr(err), Count: 1, At: now.Unix()}
	var r advanceResult
	if a.thenBase {
		// The base is built next, and its own settle hands the jail what runs.
		a.recordOnly(o)
	} else {
		next := a.next() + " tries again, or `yolo capture " + f.CaptureArg() + "` now"
		if g := a.goodBuild(); a.o.report != nil && g != nil && g.Recipe != a.recipe {
			// What buildFailedLines would say beside it, for the launch that says this reason instead.
			next = "reverting the edit to the series or the build brings back the good build " +
				run.GoodBuildLabel(g) + "; " + next
		}
		r = a.finish(nil, forkBuild{}, 0, o, fmt.Sprintf("%s's build of %s failed on the host (%s%s) — %s",
			f.Label(), b.Entry.Label(), oneLineErr(err), withBuildLog(a.buildLog()), next))
	}
	if a.leaveToLaunch(&r) {
		// The launch says the cause (missingbuilds.go); the build's own output is the act's to show.
		a.printRunFailure()
	} else {
		a.buildFailedLines(b, err, autoCaptureRetryAt(capture.AutoFailure{Failures: o.Count, Last: now}))
	}
	r.failed, r.fellShort = true, true
	r.failWhat, r.failErr = run.WithSeries(b.Entry.Label(), b.Series), oneLineErr(err)
	r.retryAt = autoCaptureRetryAt(capture.AutoFailure{Failures: o.Count, Last: now})
	return r
}

// leaveToLaunch reports whether r, an advance's end, leaves its reason to the launch: a jail
// launch's act whose advance hands the jail nothing, so the launch's refusal or warning
// (internal/cli/run's missingbuilds.go) says the reason, once, and the act prints no line of its own
// for it. It marks r so (ForkDelivery.Unsaid).
func (a *advance) leaveToLaunch(r *advanceResult) bool {
	if a.o.report == nil || r.delivery.Key != "" || r.delivery.Reason == "" {
		return false
	}
	r.delivery.Unsaid = true
	return true
}

// recordOnly writes a failed build's outcome, counted against the record's, and nothing else.
func (a *advance) recordOnly(o *packsrc.EntryOutcome) {
	err := a.records().WithCheckRecord(a.f.Key(), nil, func(r *packsrc.CheckRecord, _ error, _ func() error) (bool, error) {
		setFailure(r, o)
		a.rec = r
		return true, nil
	})
	if err != nil {
		a.warn("%s: could not update its check record: %v", a.f.Label(), err)
	}
}

// setFailure sets o on r, its count one more than the failures r holds for its key (commit,
// series, recipe, yolo).
func setFailure(r *packsrc.CheckRecord, o *packsrc.EntryOutcome) {
	for _, prev := range r.Outcomes {
		if prev.Kind == o.Kind && prev.Commit == o.Commit && prev.Series == o.Series && prev.Recipe == o.Recipe &&
			prev.Yolo == o.Yolo {
			o.Count = prev.Count + 1
		}
	}
	r.SetOutcome(*o)
}

// serveOrUnlessBase is serveOr, unless the series' base is built next (thenBase): then nothing is
// handed yet, since the base's own settle hands the jail what runs.
func (a *advance) serveOrUnlessBase(why string) advanceResult {
	if a.thenBase {
		return advanceResult{failed: true}
	}
	return a.serveOr(why)
}

// waiterFailure is a launch that waited for another's build of the same candidate and found it
// failed: its result, which this launch takes rather than building again (§6.6).
type waiterFailure struct{ msg string }

func (e waiterFailure) Error() string { return e.msg }

// afterLock is a launch's re-read once it holds the build lock (§6.6): the build already admitted
// (a hit, by the exact lookup), a failure recorded for this candidate since the advance began, or a
// move to it recorded meanwhile ends the advance with that result.
func (a *advance) afterLock(b forkBuild, startGood *packsrc.GoodBuild, startFail *packsrc.EntryOutcome) (*capture.Entry, error, bool) {
	if a.o.force {
		return nil, nil, false
	}
	if entry := a.exact(b.Commit); entry != nil {
		return entry, nil, true
	}
	rec, err := a.packs.LoadCheckRecord(a.f.Key())
	if err != nil {
		return nil, nil, false
	}
	a.rec.Outcomes = rec.Outcomes
	if now := a.buildFailure(b.Commit); now != nil && (startFail == nil || now.At != startFail.At || now.Count != startFail.Count) {
		return nil, waiterFailure{now.Error}, true
	}
	return nil, nil, false
}

// moved settles an admitted build: the move under the record lock, and its disclosure, which no
// flag hides (OQ-RO3).
func (a *advance) moved(b forkBuild, entry *capture.Entry, base baseWhy, edited bool) advanceResult {
	prev := a.goodBuild()
	r := a.finish(entry, b, a.seq, nil, "")
	if r.admissionErr != nil || r.failed {
		if a.inFlight != nil {
			line := "final admission refused"
			if r.admissionErr != nil {
				line = "final admission deferred for retry"
			}
			a.inFlight.fail(line)
			a.inFlight = nil
		}
		return r
	}
	if r.gone != nil {
		// THE BUILD WENT BEFORE IT COULD BE HANDED: never moved to (§6.7, "never moves the good build
		// to a build this machine has not admitted"), and the jail runs what the record names.
		a.inFlight.fail("left the capture store before it was handed")
		a.warn("%s: the build of %s left the capture store before this launch could hand it (%v) — %s; %s "+
			"builds it again", a.f.Label(), b.Entry.Label(), r.gone, a.handedNow(r), a.next())
		r.failed = true
		return r
	}
	r.built = true
	r.to = run.WithSeries(b.Entry.Label(), b.Series)
	if prev != nil {
		r.from = run.GoodBuildLabel(prev)
	}
	if r.lost {
		lost := richtext.Escape(fmt.Sprintf("%s: another launch moved the good build meanwhile, from a newer "+
			"check; %s runs that one, and this build is reaped", a.f.Label(), a.runner()))
		a.result(lost)
		return r
	}
	// THE MOVE LINE (PF-D8), the disclosure of what now runs, which no flag hides (OQ-RO3): with a
	// report, the build's result line, with the store's key, paths and size folded in.
	what := run.WithSeries(b.Entry.Label(), b.Series)
	var line string
	switch {
	case prev == nil:
		line = "built " + a.f.Label() + ": " + what + "; " + a.runner() + " runs it" + a.baseClause(base)
	case prev.Entry == entry.Key:
		line = "rebuilt " + a.f.Label() + ": " + what + "; " + a.runner() + " runs it" + a.baseClause(base)
	case edited:
		line = "updated " + a.f.Label() + ": " + run.GoodBuildLabel(prev) + " → " + b.Entry.Label() +
			a.editedSeries(b) + "; " + a.runner() + " runs the new build" + a.baseClause(base)
	default:
		count := ""
		if b.Series.Replays() {
			count = ", " + run.SeriesWhat(b.Series)
		}
		line = "updated " + a.f.Label() + ": " + run.GoodBuildLabel(prev) + " → " + b.Entry.Label() + count + "; " +
			a.runner() + " runs the new build" + a.baseClause(base)
	}
	a.result("[bold]" + richtext.Escape(line) + "[/bold]")
	return r
}

// unmodified reports whether this advance is an UNMODIFIED EXTENSION's: an empty series, which every
// entry of the walk's list fits, so nothing is replayed and nothing is held at a base
// (docs/reference/pi-extension-store-builds.md §4.2).
func (a *advance) unmodified() bool { return a.series != nil && !a.series.Replays() }

// replaying is what the advance does next with the upstream: patched, the replay its lines name;
// unmodified, a build of the upstream as it is.
func (a *advance) replaying(patched string) string {
	if a.unmodified() {
		return "building its upstream"
	}
	return patched
}

// takes is the line that names the entry the advance builds: "<entry> takes the series", or for an
// unmodified extension the entry alone, which nothing needs to take.
func (a *advance) takes(e packsrc.ListEntry) string {
	if a.unmodified() {
		return "upstream " + e.Label()
	}
	return e.Label() + " takes the series"
}

// applyingIts is the first build's account of what it applies: "replaying its N patches", or
// "merging its patch branch <ref>@<commit>" (docs/reference/patched-forks.md §3.5).
func (a *advance) applyingIts() string {
	if a.series.PatchBranch != nil {
		return "merging its " + run.SeriesWhat(a.series)
	}
	return "replaying its " + run.PatchCount(a.series.Len())
}

// patchBranchLabel is a patch branch's label for the good build's record, "" for a patch series.
func patchBranchLabel(s *packsrc.Series) string {
	if s == nil || s.PatchBranch == nil {
		return ""
	}
	return s.PatchBranch.Label()
}

// editedReason names the exact field that changed since good (series digest or patch-branch commit,
// and/or build recipe) for both buildReport start lines (why) and plain lines (line).
func (a *advance) editedReason(good *packsrc.GoodBuild) (why, line string) {
	label := run.GoodBuildLabel(good)
	if good.Series != a.series.Digest {
		kind := "patch series digest"
		oldID := shortSHA(good.Series)
		if good.PatchBranch != "" {
			oldID = good.PatchBranch
		}
		newID := shortSHA(a.series.Digest)
		if a.series.PatchBranch != nil {
			kind = "patch branch commit"
			if a.series.PatchBranch.Commit != "" {
				newID = a.series.PatchBranch.Label()
			}
		}
		recipeAtOldSeries := forkBuild{Fork: a.f, Series: &packsrc.Series{Digest: good.Series}}.recipe()
		var what string
		if recipeAtOldSeries != "" && good.Recipe != recipeAtOldSeries {
			what = fmt.Sprintf("its %s (%s -> %s) and build recipe (%s -> %s) changed",
				kind, oldID, newID, shortSHA(good.Recipe), shortSHA(a.recipe))
		} else {
			what = fmt.Sprintf("its %s changed (%s -> %s)", kind, oldID, newID)
		}
		why = fmt.Sprintf(", %s since the good build %s", what, label)
		line = fmt.Sprintf("%s: %s since the good build %s; %s", a.f.Label(), what, label,
			a.replaying("replaying the edited series"))
		return why, line
	}
	what := fmt.Sprintf("its build recipe changed (%s -> %s)", shortSHA(good.Recipe), shortSHA(a.recipe))
	why = fmt.Sprintf(", %s since the good build %s", what, label)
	if a.unmodified() {
		line = fmt.Sprintf("%s: %s since the good build %s; building it again", a.f.Label(), what, label)
	} else {
		line = fmt.Sprintf("%s: %s since the good build %s; replaying the series", a.f.Label(), what, label)
	}
	return why, line
}

// editedSeries is the move line's account of an edited recipe: the series' count and digest for a
// patched build, the patch branch's commit for a patch branch, nothing for an unmodified one, whose series cannot
// change.
func (a *advance) editedSeries(b forkBuild) string {
	if b.Series.PatchBranch != nil {
		return ", the patch branch " + b.Series.PatchBranch.Label()
	}
	if b.Series.Len() == 0 {
		return ", the edited build"
	}
	return ", the edited series (" + run.PatchCount(b.Series.Len()) + ", series " + b.Series.ShortDigest() + ")"
}

// result is a build's result line, in markup: the run's, among its key's lines with its time, with a
// report; a line of its own without one.
func (a *advance) result(markup string) {
	if a.inFlight != nil {
		a.inFlight.done(markup)
		return
	}
	a.pr.Print(markup)
}

// baseClause is the move line's last clause for a build at the series' base: why it is there, and
// whether that holds anything (PF-D27: a branch with nothing newer holds nothing).
func (a *advance) baseClause(base baseWhy) string {
	switch base {
	case baseEmpty:
		return " — no version of the branch is newer than the series' base"
	case baseUntagged:
		return " — " + a.rec.Check.NoVersionLine("the series' base")
	case baseNoFit:
		return " — held at the series' base, which no version of the branch takes the series past"
	case baseApplyErr:
		return " — held at the series' base until the series replays at a newer version; the next check retries"
	case baseBuildFailed:
		return " — held at the series' base, since the newest version the series takes did not build"
	}
	return ""
}

// handedNow says what the jail was handed by r: the good build, or nothing.
func (a *advance) handedNow(r advanceResult) string {
	switch {
	case r.delivery.Key != "" && a.rec.Good != nil:
		return a.runner() + " runs " + a.goodLine()
	case a.installed != nil:
		return a.runner() + " runs " + a.servingLine()
	}
	return a.hasNo()
}

// capturePublicationGuard protects the actual CAS write as well as Good settlement.
// It takes the record transaction only here; finish already owns it and must not
// reenter that lock. Unknown owned-child teardown is refused before this guard.
func (a *advance) capturePublicationGuard() func(func() error) error {
	if !a.o.freshCheck {
		return a.o.admitGuard
	}
	return func(commit func() error) error {
		return a.packs.WithCheckRecord(a.f.Key(), nil, func(r *packsrc.CheckRecord, readErr error, _ func() error) (bool, error) {
			if readErr != nil {
				return false, readErr
			}
			return false, a.withPublicationAuthority(r, commit)
		})
	}
}

func (a *advance) withPublicationAuthority(r *packsrc.CheckRecord, commit func() error) error {
	guard := func() error {
		if a.o.admitGuard != nil {
			return a.o.admitGuard(commit)
		}
		return commit()
	}
	if a.o.freshCheck {
		identity, err := freshPreparationIdentity(a.f, a.o.platform)
		if err != nil {
			return fmt.Errorf("fresh preparation inputs could not be revalidated before publication: %w", err)
		}
		if identity != a.o.freshIdentity {
			return errPreparationAdmissionStale
		}
		return a.packs.WithFreshAuthority(a.f.Key(), a.o.freshBoundary, r.Fresh, a.o.freshIdentity, guard)
	}
	return guard()
}

// freshCheckBoundary is nil for ordinary historical checks. Explicit requests
// carry the epoch as well as the sequence minted by the short start ledger.
func (a *advance) freshCheckBoundary() *packsrc.CheckStart {
	if !a.o.freshCheck {
		return nil
	}
	return &a.o.freshBoundary
}

// finish is the advance's last act, under the fork's record lock (§6.1, §6.6) — and, after a build,
// under its build lock too (settle): the move of an admitted build, a compare-and-swap that prefers
// the newer check, and only to a build still in the store; a failure's outcome; the walk's apply
// error; the hand of the good build as the record now names it (or why when it does not serve); and
// the reap of what the move leaves behind. reason is what the jail is handed when nothing serves.
func (a *advance) finish(built *capture.Entry, b forkBuild, seq int64, failure *packsrc.EntryOutcome, reason string) advanceResult {
	f := a.f
	defer advanceSpan(f, "finish").End() // the record's writes, the hand, the reap
	var res advanceResult
	var moved, lost bool
	packs := a.packs
	if built != nil || failure != nil || a.ctx != nil && a.ctx.Err() != nil {
		packs = a.records() // a completed build's settle may wait; cancellation still records the serving hand
	}
	err := packs.WithCheckRecord(f.Key(), nil, func(r *packsrc.CheckRecord, _ error, save func() error) (bool, error) {
		if a.o.freshCheck {
			identity, err := freshPreparationIdentity(f, a.o.platform)
			if err != nil {
				return false, fmt.Errorf("fresh preparation inputs could not be revalidated before admission: %w", err)
			}
			if identity != a.o.freshIdentity {
				return false, errPreparationAdmissionStale
			}
		}
		settle := func() (bool, error) {
			changed := false
			if built != nil {
				_, gone := a.store.Resolve(built.Key)
				switch {
				case gone != nil:
					res.gone = gone
				case r.Good != nil && seq < r.Good.Seq:
					lost = true
				default:
					read := r.Read
					r.Good = &packsrc.GoodBuild{Commit: b.Commit, Tag: b.Entry.Tag, Version: b.Entry.Version,
						Series: b.Series.Digest, Recipe: b.recipe(), Tree: a.builtTree(built), Patches: b.Series.Len(), PatchBranch: patchBranchLabel(b.Series),
						Seq: seq, Read: &read, Entry: built.Key, At: patchedNow().Unix()}
					dropBuildFailure(r, b.Commit)
					// The walk-back's hold rides with the build it admitted; any other admitted build
					// clears it (§6.4).
					r.WalkBack = nil
					if h := a.walkBackHold; h != nil {
						hold := *h
						r.WalkBack = &hold
					}
					moved, changed = true, true
				}
			}
			if failure != nil {
				setFailure(r, failure)
				changed = true
			}
			if a.patchFailure != nil && a.patchFailure.Kind != packsrc.PatchFailureBuild {
				// A failed newer build is read from the outcomes (failedNewerBuild), never kept as a patch failure.
				if snapshot := a.replayBinding; snapshot != nil && r.Seq == snapshot.Seq && r.Read == snapshot.Inputs &&
					r.Seq == a.seq && r.Read == a.in && reflect.DeepEqual(r.PatchFailure, snapshot.Failure) &&
					reflect.DeepEqual(r.ApplyErr, snapshot.ApplyErr) {
					r.PatchFailure = a.patchFailure
					changed = true
				}
			}
			if snapshot := a.replayBinding; snapshot != nil && r.Seq == snapshot.Seq && r.Read == snapshot.Inputs &&
				r.Seq == a.seq && r.Read == a.in && reflect.DeepEqual(r.PatchFailure, snapshot.Failure) &&
				reflect.DeepEqual(r.ApplyErr, snapshot.ApplyErr) {
				switch {
				case a.applyErr != nil:
					r.ApplyErr, changed = a.applyErr, true
				case a.walked && a.replayRecordAuthorized && r.ApplyErr != nil:
					// The opaque diagnosis belongs to an older check, but may be cleared only after
					// RecordReplay changed this exact guarded authority successfully.
					r.ApplyErr, changed = nil, true
				}
			}
			a.rec = r
			h := run.HandedFork{Fork: f.Key()}
			if g := r.Good; g != nil && g.Series == a.series.Digest && g.Recipe == a.recipe {
				if e := a.exactGood(g); e != nil {
					h.Key, h.Commit, h.Tag, h.Patches, h.Series = e.Key, g.Commit, g.Tag, g.Patches, g.Series
					good := *g
					res.good = &good
				}
			}
			if h.Key == "" {
				h.Reason = reason
				if h.Reason == "" {
					h.Reason = f.Label() + " has no build on this machine yet — " + a.next() + " builds it"
				}
			}
			res.delivery = entrypoint.ForkDelivery{Key: h.Key, Reason: h.Reason, PatchFailure: a.patchFailure}
			res.patchFailure = a.patchFailure
			if a.o.hand != nil {
				if err := a.o.hand(f.Bin, h); err != nil && h.Key != "" {
					a.warn("%s: could not record what this launch hands its jail (%v) — until it is recorded, "+
						"another launch's move of this fork may remove the build before this jail first runs %s; "+
						"if %s then cannot start, a fresh launch delivers the good build", f.Label(), err, f.Thing(), f.Thing())
				}
			}
			// THE REAP (PF-D20), after the hand, so this launch's own build is in the records it reads.
			switch {
			case moved:
				a.reapOthers(r.Good.Entry)
			case lost && built.Key != r.Good.Entry:
				a.reapOne(built.Key)
			}
			return changed, nil
		}
		if !a.o.freshCheck && (built == nil || a.o.admitGuard == nil) {
			return settle()
		}
		err := a.withPublicationAuthority(r, func() error {
			changed, err := settle()
			if err != nil || !changed {
				return err
			}
			return save()
		})
		if err != nil {
			res, moved, lost = advanceResult{}, false, false
			return false, err
		}
		return false, nil
	})
	if err != nil {
		if a.o.freshCheck {
			return a.freshRefusal("the selected inputs changed or the request was cancelled before final admission", err)
		}
		if errors.Is(err, errPreparationAdmissionStale) {
			return a.skip(err)
		}
		if a.lockHeldSkip(err) {
			return a.skip(err)
		}
		a.warn("%s: could not update its check record: %v", f.Label(), err)
		if res.delivery.Key == "" && res.delivery.Reason == "" {
			res.delivery.Reason = fmt.Sprintf("%s's check record could not be updated (%v)", f.Label(), err)
		}
	}
	res.lost = lost
	res.problem = a.problem
	res.operationError = a.operationError
	res.patchFailure = a.patchFailure
	res.patchFailureSaid = a.patchFailure != nil && a.failureReported
	if res.delivery.Key == "" && a.serving != nil && a.rec != nil && a.rec.Good != nil &&
		a.rec.Good.Entry == a.serving.Key {
		if current := a.exactGood(a.rec.Good); current != nil && current.Key == a.serving.Key {
			res.delivery.Key = current.Key
			res.delivery.PatchFailure = a.patchFailure
		}
	}
	if a.patchFailure != nil {
		res.delivery.PatchFailure = a.patchFailure
		// WHAT A JAIL LAUNCH'S BYPASS WOULD RUN (PF-D83), for the launch's error block: the build it
		// hands, or, for a fork with none of its current recipe, the older one cached-good recovery runs.
		if res.delivery.Key != "" {
			res.delivery.Runs = a.handedLabel(res.good)
		} else {
			res.delivery.CachedGood = a.cachedGoodLabel()
		}
	}
	return a.withRecovery(res)
}

// handedLabel names the build a delivery hands, "<label> + N patches", as the lines do.
func (a *advance) handedLabel(g *packsrc.GoodBuild) string {
	if g == nil {
		g = a.goodBuild()
	}
	if g == nil {
		return a.servingLine()
	}
	return run.WithGood(run.GoodBuildLabel(g), g)
}

// handReason hands the jail reason with no record touched (a series that cannot be read).
func (a *advance) handReason(reason string) advanceResult {
	h := run.HandedFork{Fork: a.f.Key(), Reason: reason}
	if a.o.hand != nil {
		_ = a.o.hand(a.f.Bin, h)
	}
	return advanceResult{delivery: entrypoint.ForkDelivery{Reason: reason}, failed: true}
}

// dropBuildFailure removes commit's failed-build outcomes once a build of it is admitted.
func dropBuildFailure(r *packsrc.CheckRecord, commit string) {
	var kept []packsrc.EntryOutcome
	for _, o := range r.Outcomes {
		if o.Kind == packsrc.OutcomeBuildFailed && o.Commit == commit {
			continue
		}
		kept = append(kept, o)
	}
	r.Outcomes = kept
}

// builtTree is the patched tree an admitted build's receipt records.
func (a *advance) builtTree(e *capture.Entry) string {
	recs, _ := capturerecords.Read(e.Root)
	for i := len(recs) - 1; i >= 0; i-- {
		if recs[i].Fork == a.f.Key() && recs[i].Tree != "" {
			return recs[i].Tree
		}
	}
	return ""
}

// exactGood is the store entry of good build g, by the exact lookup, or nil.
func (a *advance) exactGood(g *packsrc.GoodBuild) *capture.Entry {
	if entry := a.exact(g.Commit); entry != nil {
		return entry
	}
	legacy := a.legacyGood
	if !a.o.readOnlyInitialization || legacy == nil || legacy.Commit != g.Commit {
		return nil
	}
	entry, _, err := resolvePatchedBuild(a.store, a.f.Key(), a.f.Bin, a.o.platform, patchedBuildSource(a.f.Source),
		legacy.Commit, legacy.Recipe)
	if err != nil {
		return nil
	}
	return entry
}

// exact is THE EXACT LOOKUP (§6.3): the newest admitted build of this fork key for this platform
// at commit, from the fork's repository and subdirectory, under the recipe as it stands — never the
// newest build of the fork compared afterwards.
func (a *advance) exact(commit string) *capture.Entry {
	entry, _, err := resolvePatchedBuild(a.store, a.f.Key(), a.f.Bin, a.o.platform, patchedBuildSource(a.f.Source),
		commit, a.recipe)
	if err != nil {
		return nil
	}
	return entry
}

// reapOthers reaps every other build of this fork for this platform that no running jail was
// handed, once the good build moved to keep (PF-D20). A delivery record that cannot be read keeps
// every build, and so does an entry any other program's record names, and one whose build's lock is
// held: another advance admitted it and has not settled it yet, and its own swap, or its own reap
// when it loses, decides it (PF-D46).
func (a *advance) reapOthers(keep string) {
	handed, err := a.handedKeys()
	if err != nil {
		a.dim("%s: kept every earlier build, since what running jails were handed cannot be read (%v)", a.f.Label(), err)
		return
	}
	// An earlier move's retirement that was interrupted resumes through the same protocol.
	_, _ = a.store.ResumeRetirements(context.Background(), capture.RetireOptions{ProtectedKeys: a.handedKeys})
	scan, err := capture.Scan(a.store, capturerecords.Read)
	if err != nil {
		return
	}
	for _, e := range scan {
		if e.Key == keep || handed[e.Key] || !a.onlyThisFork(e.Records) || a.building(e.Records) {
			continue
		}
		_, _ = a.store.RetireEntry(context.Background(), e.Key, capture.RetireOptions{
			ProtectedKeys: a.handedKeys,
		})
	}
}

// handedKeys are the builds of this key a move keeps for the running jails (PF-D20): for a fork,
// every key a launch recorded handing a jail, since a jail materializes its program at its first
// run. A PATCHED EXTENSION's jails each hold a copy made at the launch and read no store entry, so
// a move reaps every other build of it at once (PPX-D7): a copy a launch was making when the move
// reaped its entry fails its completion-marker check and is made again.
func (a *advance) handedKeys() (map[string]bool, error) {
	if a.f.IsTree() {
		return map[string]bool{}, nil
	}
	return run.HandedForkKeys()
}

// building reports whether a record of an entry names a build whose lock another holds right now
// (patchedBuildID, from the receipt's fork, source, revision, recipe and platform). This advance's
// own build lock is not another's.
func (a *advance) building(recs []capture.Record) bool {
	for _, r := range recs {
		lock := forkBuildLockPath(contentBuildID(r.Bin, r.Source, r.Revision, r.Recipe, r.Platform))
		if lock != a.ownLock && pidlock.Held(lock) {
			return true
		}
	}
	return false
}

// reapOne reaps a build that lost the swap, unless a running jail was handed it.
func (a *advance) reapOne(key string) {
	handed, err := a.handedKeys()
	if err != nil || handed[key] {
		return
	}
	scan, err := capture.Scan(a.store, capturerecords.Read)
	if err != nil {
		return
	}
	for _, e := range scan {
		if e.Key == key && a.onlyThisFork(e.Records) {
			_, _ = a.store.RetireEntry(context.Background(), key, capture.RetireOptions{
				ProtectedKeys: a.handedKeys,
			})
		}
	}
}

// onlyThisFork reports whether every record of an entry is a build of this fork for this platform:
// an entry whose bytes another program's record also names (identical output) is never reaped here.
func (a *advance) onlyThisFork(recs []capture.Record) bool {
	if len(recs) == 0 {
		return false
	}
	for _, r := range recs {
		if r.Fork != a.f.Key() || r.Platform != a.o.platform {
			return false
		}
	}
	return true
}

// loadOrRecover is the check record, or one recovered from the store when it is gone or cannot be
// read (§6.2): the newest admitted build of this fork key for this platform whose recipe is the
// manifest's becomes the good build. Losing the record costs a lookup, not a rebuild.
func (a *advance) loadOrRecover() *packsrc.CheckRecord {
	var rec *packsrc.CheckRecord
	var err error
	if a.o.readOnlyInitialization {
		rec, err = a.packs.LoadCheckRecord(a.f.Key())
	} else {
		rec, err = run.LoadPatchedRecord(a.packs, a.f, a.series)
	}
	if err == nil && rec.Good != nil {
		if a.o.readOnlyInitialization {
			return a.rekeyLegacyGoodInMemory(rec)
		}
		return rec
	}
	g := a.recoverGood()
	if g == nil {
		if rec == nil {
			rec = &packsrc.CheckRecord{Schema: packsrc.CheckRecordSchema, Owner: a.f.Key()}
		}
		return rec
	}
	if a.o.readOnlyInitialization {
		if rec == nil {
			rec = &packsrc.CheckRecord{Schema: packsrc.CheckRecordSchema, Owner: a.f.Key()}
		}
		rec.Good = g
		why := "it had none"
		if err != nil && !errors.Is(err, packsrc.ErrNoCheckRecord) {
			why = "it could not be read: " + err.Error()
		} else if errors.Is(err, packsrc.ErrNoCheckRecord) {
			why = "it was gone"
		}
		a.dim("%s: recovered its good build %s from the capture store for this read (%s)", a.f.Label(),
			run.GoodBuildLabel(g), why)
		return a.rekeyLegacyGoodInMemory(rec)
	}
	var out *packsrc.CheckRecord
	err = a.packs.WithCheckRecord(a.f.Key(), nil, func(r *packsrc.CheckRecord, _ error, _ func() error) (bool, error) {
		out = r
		if r.Good != nil {
			return false, nil
		}
		r.Good = g
		return true, nil
	})
	if a.lockHeldSkip(err) {
		// Recovery is initialization, not a completed build's settle. Leave it to the next launch;
		// the check's own NoWait attempt will skip the key too while this lock stays busy.
		return &packsrc.CheckRecord{Schema: packsrc.CheckRecordSchema, Owner: a.f.Key()}
	}
	if out == nil {
		out = &packsrc.CheckRecord{Schema: packsrc.CheckRecordSchema, Owner: a.f.Key(), Good: g}
	}
	why := "it had none"
	if err != nil && !errors.Is(err, packsrc.ErrNoCheckRecord) {
		why = "it could not be read: " + err.Error()
	} else if errors.Is(err, packsrc.ErrNoCheckRecord) {
		why = "it was gone"
	}
	a.dim("%s: recovered its good build %s from the capture store into its check record (%s)", a.f.Label(),
		run.GoodBuildLabel(out.Good), why)
	// A BUILD RECEIPTED UNDER THE SERIES' LEGACY DIGEST is recovered as that, and re-keyed (PF-D62).
	return run.RekeyLegacyGood(a.packs, a.f, a.series, out)
}

// rekeyLegacyGoodInMemory applies the same legacy digest migration to this private read's record
// without writing either the record or the capture receipt. A serving lookup can still use the old
// receipt through exactGood below; a later ordinary advance performs the durable migration.
func (a *advance) rekeyLegacyGoodInMemory(rec *packsrc.CheckRecord) *packsrc.CheckRecord {
	if rec == nil || rec.Good == nil || a.series.LegacyDigest == "" || a.series.LegacyDigest == a.series.Digest {
		return rec
	}
	oldRecipe := run.PatchedRecipe(a.f, a.series.LegacyDigest)
	if rec.Good.Series != a.series.LegacyDigest || rec.Good.Recipe != oldRecipe {
		return rec
	}
	legacy := *rec.Good
	a.legacyGood = &legacy
	rec.RekeySeries(a.series.LegacyDigest, oldRecipe, a.series.Digest, a.recipe)
	return rec
}

// recoverGood is the good build the capture store holds for this fork as the manifest asks for it,
// or nil: the newest admitted build of the fork key for this platform under the recipe as it stands,
// else under the recipe the series' LEGACY digest gives, a build of these very files admitted before
// PF-D61, which loadOrRecover then re-keys (PF-D62).
func (a *advance) recoverGood() *packsrc.GoodBuild {
	if g := recoverGoodBuild(a.store, a.f.Key(), a.o.platform, a.recipe, a.series.Len()); g != nil {
		return g
	}
	return recoverGoodBuild(a.store, a.f.Key(), a.o.platform, run.PatchedRecipe(a.f, a.series.LegacyDigest),
		a.series.Len())
}

// recoverGoodBuild is recoverGood's lookup, which writes nothing: the newest admitted build of fork
// for platform under recipe, as a good build of patches members, or nil. The host floor's offline
// read (floorPatchedState) asks it too, so a machine whose check record is gone and which cannot
// build still installs the build its store holds.
func recoverGoodBuild(store *capture.Store, fork, platform, recipe string, patches int) *packsrc.GoodBuild {
	g, ob := recoverGoodBuildGuarded(store, fork, platform, recipe, patches)
	if ob != nil {
		_ = ob.Release()
	}
	return g
}

func recoverGoodBuildGuarded(store *capture.Store, fork, platform, recipe string, patches int) (*packsrc.GoodBuild, *capture.Obligation) {
	scan, err := capture.Scan(store, capturerecords.Read)
	if err != nil {
		return nil, nil
	}
	var best *capture.Record
	bestKey := ""
	for _, e := range scan {
		for i := range e.Records {
			r := &e.Records[i]
			if r.Fork != fork || r.Platform != platform || r.Recipe != recipe {
				continue
			}
			if best == nil || r.Time.After(best.Time) || (r.Time.Equal(best.Time) && e.Key > bestKey) {
				best, bestKey = r, e.Key
			}
		}
	}
	if best == nil {
		return nil, nil
	}
	ob, err := store.BeginRead(context.Background(), bestKey, "recover-good-build")
	if err != nil {
		return nil, nil
	}
	_ = store.RecordVerifiedUse(context.Background(), bestKey)
	return &packsrc.GoodBuild{Commit: best.Revision, Tag: best.Tag, Version: best.Version, Series: best.Series,
		Recipe: best.Recipe, Tree: best.Tree, Patches: patches, Entry: bestKey, At: best.Time.Unix()}, ob
}

// resolvePatchedBuild is THE EXACT LOOKUP of a patched build (§6.3, PF-D7): among every admitted
// build whose record names fork for (bin, platform), from source (the repository and subdirectory,
// patchedBuildSource) at commit under recipe, the newest — never the newest build of the fork
// compared afterwards, which two forks of one upstream, a `yolo capture` of a candidate and a swap
// a launch lost would each move.
func resolvePatchedBuild(store *capture.Store, fork, bin, platform, source, commit, recipe string) (*capture.Entry, *capture.Record, error) {
	entry, rec, ob, err := resolvePatchedBuildGuarded(store, fork, bin, platform, source, commit, recipe)
	if ob != nil {
		_ = ob.Release()
	}
	return entry, rec, err
}

func resolvePatchedBuildGuarded(store *capture.Store, fork, bin, platform, source, commit, recipe string) (*capture.Entry, *capture.Record, *capture.Obligation, error) {
	if recipe == "" {
		return nil, nil, nil, fmt.Errorf("no build of fork %s is asked for with no series read", fork)
	}
	scan, err := capture.Scan(store, capturerecords.Read)
	if err != nil {
		return nil, nil, nil, err
	}
	var best, shared *capture.Record
	bestKey, sharedKey := "", ""
	for _, e := range scan {
		for i := range e.Records {
			r := &e.Records[i]
			if r.Fork != fork && r.Source != "" && r.Recipe != "" && r.Bin == bin && r.Platform == platform &&
				r.Source == source && r.Revision == commit && r.Recipe == recipe {
				// Content-identical, built under another fork: adoptable when no exact match exists.
				if shared == nil || r.Time.After(shared.Time) || (r.Time.Equal(shared.Time) && e.Key > sharedKey) {
					shared, sharedKey = r, e.Key
				}
				continue
			}
			if r.Fork != fork || r.Bin != bin || r.Platform != platform || r.Source != source ||
				r.Revision != commit || r.Recipe != recipe {
				continue
			}
			if best == nil || r.Time.After(best.Time) || (r.Time.Equal(best.Time) && e.Key > bestKey) {
				best, bestKey = r, e.Key
			}
		}
	}
	adopted := false
	if best == nil && shared != nil {
		best, bestKey, adopted = shared, sharedKey, true
	}
	if best == nil {
		return nil, nil, nil, fmt.Errorf("nothing in %s records a build of fork %s at %s", store.Dir, fork, shortSHA(commit))
	}
	ob, err := store.BeginRead(context.Background(), bestKey, "resolve-patched-build")
	if err != nil {
		return nil, nil, nil, err
	}
	entry, err := store.Resolve(bestKey)
	if err != nil {
		_ = ob.Release()
		return nil, nil, nil, err
	}
	if adopted {
		// Record the adopting fork's receipt on the shared entry, so onlyThisFork sees both forks
		// and a move of either keeps the entry (FBD-D1), and the next launch takes the exact path.
		receipt := entrypoint.BuildReceipt{
			Bin: best.Bin, Source: best.Source, Key: entry.Key, Digest: best.Digest, Path: entry.Root,
			Platform: best.Platform, Revision: best.Revision, Recipe: best.Recipe,
			Fork: fork, Series: best.Series, PatchBranch: best.PatchBranch, Tree: best.Tree,
			Tag: best.Tag, Version: best.Version, Act: entrypoint.ReceiptActRecord, Time: time.Now(),
		}
		if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), receipt.Line()); err != nil {
			_ = ob.Release()
			return nil, nil, nil, fmt.Errorf("recording fork %s's use of build %s: %w", fork, entry.Key, err)
		}
		rec := *best
		rec.Fork, rec.Time = fork, receipt.Time
		best = &rec
	}
	_ = store.RecordVerifiedUse(context.Background(), entry.Key)
	return entry, best, ob, nil
}

// goodEntry is a good build as a list entry: its commit, tag and version.
func goodEntry(g *packsrc.GoodBuild) packsrc.ListEntry {
	return packsrc.ListEntry{Commit: g.Commit, Tag: g.Tag, Version: g.Version}
}

// onList reports whether commit is an entry of list.
func onList(list []packsrc.ListEntry, commit string) bool {
	for _, e := range list {
		if e.Commit == commit {
			return true
		}
	}
	return false
}

type sourceReplayOptions struct {
	Snapshot *packsrc.ReplaySnapshot
	Record   func(packsrc.WalkResult) packsrc.RecordReplayResult
	// Rebind, when set, rebinds Snapshot to the reread check authority after a stale record, so the
	// replay runs again (at most maxReplayRereads times); an error stops it.
	Rebind func() error
}

// replayIntoSource replays b's series onto b.Entry in a scratch repository outside the build's
// workspace (§5.1, PF-D18), under the mirror's lock, and copies the patched source subdirectory into
// dst with the copy that never follows a link; it returns the PATCHED TREE (§5.3). packs nil is the
// launch's store. It is the fit's second replay, under the build's lock (which is keyed on the fit,
// so only after the walk found it), and takes what the walk left of the replay's bound (spent,
// PF-D44).
func replayIntoSource(packs *packsrc.Store, b forkBuild, dst string, spent time.Duration, options sourceReplayOptions) (string, error) {
	if packs == nil {
		packs = packsrc.LaunchStore(paths.PacksDir())
	}
	if packs.Ctx != nil {
		if err := packs.Ctx.Err(); err != nil {
			return "", err
		}
	}
	repo := packsrc.CheckRepo(b.Fork.Source)
	if repo == "" {
		return "", fmt.Errorf("%s names no upstream to check out", b.Fork.Source)
	}
	var w packsrc.WalkResult
	var record packsrc.RecordReplayResult
	for reread := 0; ; reread++ {
		if packs.Ctx != nil {
			if err := packs.Ctx.Err(); err != nil {
				return "", err
			}
		}
		w = packs.WalkSeries(repo, subdirOf(b.Fork.Source), b.Series, []packsrc.ListEntry{b.Entry}, packsrc.WalkOptions{
			Snapshot: options.Snapshot, Spent: spent, StopOnPatchFailure: true,
			OnFit: func(tree string) error { return copySourceTree(packs.Ctx, tree, dst) }})
		record = packsrc.RecordReplayResult{}
		if options.Record != nil {
			record = options.Record(w)
		}
		if !errors.Is(record.Err, packsrc.ErrStaleReplay) || options.Rebind == nil || reread >= maxReplayRereads {
			break
		}
		// The check authority changed under this replay: nothing it produced is trusted. Drop the copied
		// source, rebind to the reread record and replay again.
		if err := options.Rebind(); err != nil {
			return "", errors.Join(record.Err, err)
		}
		if err := os.RemoveAll(dst); err != nil {
			return "", err
		}
	}
	if errors.Is(record.Err, packsrc.ErrStaleReplay) {
		return "", record.Err
	}
	if record.Failure != nil && w.PatchFailure() == nil {
		return "", record.Failure
	}
	if failure := w.PatchFailure(); failure != nil {
		if record.Failure != nil {
			failure = record.Failure
		}
		if record.Err != nil {
			return "", errors.Join(failure, fmt.Errorf("recording patch application failure: %w", record.Err))
		}
		return "", failure
	}
	if record.Err != nil {
		return "", record.Err
	}
	switch {
	case w.Base != nil:
		return "", w.Base
	case w.Err != nil:
		return "", w.Err
	case len(w.Results) == 0:
		return "", errors.New("nothing was replayed")
	}
	r := w.Results[0]
	switch {
	case r.Err != nil:
		return "", r.Err
	case r.Conflict != nil:
		return "", fmt.Errorf("%s conflicts in %s", r.Conflict.Member, strings.Join(r.Conflict.Paths, ", "))
	case !r.Clean:
		return "", errors.New("the series did not replay")
	}
	return r.Tree, nil
}

// oneLineErr is err's first line.
func oneLineErr(err error) string {
	s := strings.TrimSpace(err.Error())
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
