package run

// buildslot.go is THE FORK-BUILD SLOT as one act (docs/reference/pi-extension-store-builds.md §5.2,
// XB-D10): a fresh launch hands every key its slot serves — each plain fork's missing build, each
// patched fork's advance, each patched extension's advance and copy — to the build act at once
// (Options.BuildSlot), whose pool runs them together, and starts the image's own build beside it
// (imageprewarm.go), which nothing the slot does feeds.
//
// The slot's two halves stay the triggers they were: forkBuildPlan and treeBuildPlan decide each
// key's reason, or that the act readies it, and finishForkDeliveries and finishTreeDeliveries merge
// the act's answers. Only the act's call is one call, so one pool and one interrupt scope cover both
// halves: a Ctrl-C in any build ends every wait of the slot (PF-D57), and the keys print in
// declaration order, the forks' before the extensions', as the two halves always did (PPX-D13).

import (
	goruntime "runtime" // stdlib; this package's `runtime` is yolo's own (run.go)
	"sort"
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// BuildSlotRequest is the fork-build slot's whole act (Options.BuildSlot): the fork builds' request
// and the tree arm's, either nil when its half has nothing for the act, and how many checks and
// sealed build jails the act runs at once.
type BuildSlotRequest struct {
	// Perf is the launch collector; nil keeps preparation phase timing disabled.
	Perf *perf.Log
	// Parent is the launch's waiting span (launch.fork_builds), if any.
	Parent *perf.Span
	Forks  *ForkBuildRequest
	Trees  *TreeBuildRequest
	// MaxChecks and MaxBuilds bound the pool (SlotChecks, SlotBuildJails); 0 takes those.
	MaxChecks, MaxBuilds int
}

// SlotChecks is how many upstream checks a launch's fork-build slot runs at once (XB-D10): a check
// is network-bound and cheap (§5.2, MEASURED in the research pass).
const SlotChecks = 8

// SlotBuildJails is how many sealed build jails a launch's fork-build slot runs at once on rt
// (XB-D10): min(4, max(1, CPUs/2)), a build being CPU-bound and 4 being pi's own
// GIT_UPDATE_CONCURRENCY; and one on Apple Container, where a capture jail cannot start beside a
// running jail (INFERRED, program-delivery.md OQ-PD25) and a second build jail is one.
func SlotBuildJails(rt string) int {
	return SlotBuildJailsOn(rt, goruntime.NumCPU())
}

// SlotBuildJailsOn is SlotBuildJails on a machine of cpus CPUs: the one statement of the rule, which
// a caller that reads its CPU count through a seam of its own (cli's pools) applies to that count.
//
// One on Apple Container (BuildJailsSideBySide); macos-user builds isolate per-build staging
// trees, profiles, env files, pack trees, and scratch TMPDIR by BuildID, and safely share
// BuildCacheDir, so darwin builds run in parallel up to min(4, max(1, cpus/2)) (YOLO-JAIL-72).
func SlotBuildJailsOn(rt string, cpus int) int {
	if !BuildJailsSideBySide(rt) {
		return 1
	}
	return min(4, max(1, cpus/2))
}

// handedForksMu guards Options.handedForks, which every advance of the slot's pool appends to at
// once through ForkBuildRequest.Hand.
var handedForksMu sync.Mutex

// runForkBuildSlot is the slot: both halves planned, one call of the act for every key they ready,
// and both answered and recorded. With no BuildSlot (a caller that injects the halves alone) each
// half calls its own act, the forks' first.
//
// BOTH HALVES RUN ON EVERY BACKEND, macos-user's included (docs/reference/patched-forks.md PF-D97,
// docs/reference/pi-extensions.md §11): there a fork and a patched extension are each built for the
// sandbox's darwin platform (jailPlatform), and a delivered extension's per-launch copy reaches the
// sandbox home through the home overlay (buildMacosHomeOverlayWith) rather than a mount.
func (o *Options) runForkBuildSlot(cfg *jsonx.OrderedMap, rt, repoRoot string, parent *perf.Span) (plannedForks []packload.ForkPin, plannedTrees []packload.Fork) {
	// Every pack-tree program delivered from a prebuilt artifact is said, once the slot has answered.
	defer o.notePrebuiltDeliveries()
	// And every one built, or reused, from the user's checkout (programoverrides.go, OQ-BG3).
	defer o.noteCheckoutDeliveries()
	// The launch's own packages, which every sealed build it plans asks its image for. This is read
	// before planStorePackages (run.go), so an opt-in YOLO_STORE_PACKAGES, which sets the image's
	// lean store, is not known here: a sealed build then keeps the non-store image, a divergence.
	o.launchImagePackages = config.EffectivePackages(cfg, config.PlatformLinux)
	if o.BuildSlot == nil {
		forks, fReq := o.forkBuildPlan(rt)
		if forks != nil {
			if fReq != nil {
				if o.BuildForks != nil {
					forks = o.finishForkDeliveries(forks, fReq, o.BuildForks(*fReq))
				}
				plannedForks = fReq.Pins
			}
			o.recordHandedForks(forks)
			o.forkDelivered = forks
		}
		trees, tReq := o.treeBuildPlan(rt)
		if trees != nil {
			if tReq != nil {
				if o.BuildTrees != nil {
					trees = o.finishTreeDeliveries(trees, o.BuildTrees(*tReq))
				}
				plannedTrees = tReq.Trees
			}
			o.recordHandedTrees(trees)
			o.treeDelivered = trees
		}
		return plannedForks, plannedTrees
	}
	forks, fReq := o.forkBuildPlan(rt)
	trees, tReq := o.treeBuildPlan(rt)
	if fReq != nil || tReq != nil {
		// THE IMAGE'S OWN BUILD, BESIDE THE POOL: nothing the slot does feeds it, so it starts now
		// rather than once the slowest key has ended.
		o.startImagePrewarm(cfg, rt, repoRoot)
		fAns, tAns := o.BuildSlot(BuildSlotRequest{Forks: fReq, Trees: tReq, Perf: o.Perf, Parent: parent, MaxChecks: SlotChecks,
			MaxBuilds: SlotBuildJails(rt)})
		if fReq != nil {
			o.finishForkDeliveries(forks, fReq, fAns)
			plannedForks = fReq.Pins
		}
		if tReq != nil {
			o.finishTreeDeliveries(trees, tAns)
			plannedTrees = tReq.Trees
		}
	}
	if forks != nil {
		o.recordHandedForks(forks)
	}
	if trees != nil {
		o.recordHandedTrees(trees)
	}
	o.forkDelivered, o.treeDelivered = forks, trees
	return plannedForks, plannedTrees
}

// runForkBuildSlotAndRefusals is a fresh launch's whole fork-build slot, both arms' one sequence
// (the container path's runContainer and the macos-user arm, PF-D97): the recovery hatches' scope
// said once, the slot run, then cancellation (130) or the refusals the slot's answers decide — a
// failed fresh preparation, a patch failure (patchfailures.go; PF-D81, PF-D83) and a missing
// patched build (missingbuilds.go; PPX-D40, PF-D77) — with the fallback lines between them. Returns
// 0 when the launch proceeds, 130 when interrupted without a serving build (or under --update), or
// 1 when the launch refuses, having said why.
func (o *Options) runForkBuildSlotAndRefusals(cfg *jsonx.OrderedMap, rt, repoRoot string) int {
	forkSpan := o.Perf.Span("launch.fork_builds")
	o.noteRecoveryHatches(rt, false) // recoveryscope.go: what each set recovery hatch reaches, once
	plannedForks, plannedTrees := o.runForkBuildSlot(cfg, rt, repoRoot, forkSpan)
	if o.patchedAct.Interrupted() {
		if missing := o.interruptedBuilds(plannedForks, plannedTrees); o.Update || len(missing) > 0 {
			o.stopImagePrewarm()
			if len(missing) == 0 {
				missing = plannedBuildLabels(plannedForks, plannedTrees)
			}
			retry := "yolo"
			if o.Update {
				retry = "yolo --update"
			}
			o.pr(o.Stderr).printf("[yellow]Cancelled:[/yellow] build interrupted for %s. Run `%s` to retry.",
				richtext.Escape(strings.Join(missing, ", ")), retry)
			forkSpan.End()
			return 130
		}
	}
	// A PATCH SERIES THAT DOES NOT APPLY IS FATAL: its error block first, before any line about what
	// the slot delivered, then the refusal when an intact older build would otherwise run in silence;
	// YOLO_ALLOW_PATCH_FAILURES=1 runs that build for this launch.
	if o.refuseFreshPreparation() || o.refusePatchFailures(rt) {
		forkSpan.End()
		return 1
	}
	o.noteTreeDeliveries(rt)
	forkSpan.End()
	// A MISSING PATCHED BUILD IS FATAL, whatever the command, naming each cause once and the ways
	// back; YOLO_ALLOW_MISSING_PROGRAMS=1 goes on without them.
	if o.refuseMissingBuilds(rt) {
		return 1
	}
	return 0
}

func (o *Options) interruptedBuilds(forks []packload.ForkPin, trees []packload.Fork) []string {
	var missing []string
	for _, p := range forks {
		if d := o.forkDelivered[p.Fork.Bin]; d.Key == "" {
			missing = append(missing, p.Fork.Label())
		}
	}
	for _, f := range trees {
		if d := o.treeDelivered[f.Key()]; d.Dir == "" {
			missing = append(missing, f.Label())
		}
	}
	return missing
}

func plannedBuildLabels(forks []packload.ForkPin, trees []packload.Fork) []string {
	labels := make([]string, 0, len(forks)+len(trees))
	for _, p := range forks {
		labels = append(labels, p.Fork.Label())
	}
	for _, f := range trees {
		labels = append(labels, f.Label())
	}
	return labels
}

// refuseFreshPreparation runs before the ordinary patch/missing-build hatches.
func (o *Options) refuseFreshPreparation() bool {
	if !o.Update {
		return false
	}
	failures := map[string]string{}
	for key, d := range o.forkDelivered {
		if d.FreshFailure != "" {
			failures[key] = d.FreshFailure
		}
	}
	for key, d := range o.treeDelivered {
		if d.FreshFailure != "" {
			failures[key] = d.FreshFailure
		}
	}
	keys := make([]string, 0, len(failures))
	for key := range failures {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		o.pr(o.Stderr).printf("Refusing --update: fresh preparation of %s failed: %s. Repair the named problem and retry, or launch without --update to use ordinary recovery.", key, failures[key])
	}
	return len(keys) > 0
}
