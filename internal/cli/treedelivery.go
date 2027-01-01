package cli

// treedelivery.go is run.Options.BuildTrees: a fresh launch's TREE ARM for its PATCHED EXTENSIONS
// (docs/reference/pi-extensions.md §6.1, §8.1, §9; PPX-D7). For each one: its advance — the check,
// the replay down the walk's list and the build of the newest fit, through the one implementation
// patched forks use (patchedadvance.go, keyed by the extension key) — and then a PER-LAUNCH COPY of
// the good build's tree beside the launch's pack tree, which the `files` emitter mounts read-only.
//
// THE COPY IS CHECKED AGAINST THE STORE ENTRY'S COMPLETION MARKER once it ends (§8.1). A move reaps
// every other build of the key at once, marker first (capture.Store.ReapEntry), because no jail
// reads the store for a tree; so a copy another workspace's move cut short is told apart from a
// whole one by the marker alone, even when the copy reported no error. A copy whose marker is gone
// is removed, and the record re-read once, which here is the advance run again: it finds the good
// build the move left, or rebuilds the one that went.
//
// BELOW APPLE CONTAINER'S READ-ONLY FLOOR nothing is checked or built (the request's Build is
// false), and a good build already on this machine is still copied (§11).

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// errTreeEntryGone is a per-launch copy whose store entry was reaped before it began or while it ran.
var errTreeEntryGone = errors.New("its capture store entry was reaped")

// treeAdvance runs a patched extension's advance: a var so a test can stand in for the advance.
var treeAdvance = advancePatchedFork

// treeCopied runs once a per-launch copy of entry key has ended, before its completion marker is
// checked: a seam for a test to reap the entry there, as another workspace's move would.
var treeCopied = func(key string) {}

// treeFailureAfterCopy rereads the owning record through CheckRecord.CurrentPatchFailure. A reaped
// copy does not erase an advance's local evidence: only a newer, successful check bound to this
// owner and these inputs may establish that the retained failure is irrelevant.
func treeFailureAfterCopy(f packload.Fork, previous *packsrc.PatchFailure) (*packsrc.PatchFailure, bool) {
	if previous == nil {
		return nil, false
	}
	series, err := f.ReadSeries()
	if err != nil {
		return nil, false
	}
	inputs, _, _, err := f.CheckWant(series).Inputs()
	if err != nil {
		return nil, false
	}
	record, err := patchedAdvanceStore(true).LoadCheckRecord(f.Key())
	if err != nil {
		return nil, false
	}
	if current := record.CurrentPatchFailure(inputs, series.Digest); current != nil {
		return current, false
	}
	if previous.Owner != f.Key() || record.Owner != f.Key() || record.Read != inputs || record.Check == nil ||
		record.Seq <= previous.Seq || record.Check.Seq != record.Seq || record.Check.FetchErr != "" || record.Check.Problem != "" {
		return previous, false
	}
	assessment := record
	assessment.PatchFailure = previous
	if current := assessment.CurrentPatchFailure(inputs, series.Digest); current != nil {
		return current, false
	}
	return nil, true
}

// deliverTreesForLaunch is run.Options.BuildTrees.
//
// Every extension runs at once in the slot's pool (buildpool.go, XB-D10), which prints on errw; a
// launch with BuildSlot wired runs them there beside the forks.
func deliverTreesForLaunch(req run.TreeBuildRequest, _, errw io.Writer, color bool) map[string]run.TreeDelivery {
	_, trees := runBuildSlot(run.BuildSlotRequest{Trees: &req}, errw, color)
	return trees
}

// treeUpdatesAllowed is whether f may update, from `agent_updates` (XB-D17, XB-D18, LUP-R1): a tree
// its owning agent pack or its contributing pack holds (run.PatchedForkHold) never updates; otherwise
// the owner's own entry, then the contributing pack's, then "*", then a top-level value decides
// (config.PackPolicyDecision). A var so a test can stand a decision in.
var treeUpdatesAllowed = func(f packload.Fork) bool {
	if run.PatchedForkHold(f) != "" {
		return false
	}
	packs := []string{f.Pack}
	if f.Owner != "" {
		packs = []string{f.Owner, f.Pack}
	}
	return config.PackPolicyDecision(config.AgentUpdatesWire(), packs...)
}

// forkUpdatesAllowed is whether a patched FORK f may update, from `agent_updates` (XB-D18): a fork its
// own pack or its base holds (run.PatchedForkHold, HoldPacks = [f.Pack, f.Base]) never updates;
// otherwise its OWN pack's entry decides, since a fork of a program has no owning agent pack, so
// f.Base's `agent_updates` holds the fork but never decides its update. A var so a test can stand a
// decision in.
var forkUpdatesAllowed = func(f packload.Fork) bool {
	if run.PatchedForkHold(f) != "" {
		return false
	}
	return config.PackPolicyDecision(config.AgentUpdatesWire(), f.Pack)
}

// runtimeName is a runtime as a line names it.
func runtimeName(rt string) string {
	switch rt {
	case "container":
		return "Apple Container"
	case "":
		return "this runtime"
	}
	return rt
}

// deliverTree is one built tree's delivery, the pool's key it: what serves, then its per-launch copy,
// with the one re-read a reaped entry gets. An allowed tree (treeUpdatesAllowed) advances synchronously
// at this launch (LUP-R1): it probes and builds in front, so launch #1 never serves stale code. A key
// with no build here and no fallback builds in front; a key with a good build is still advanced here.
func deliverTree(f packload.Fork, req run.TreeBuildRequest, report *buildReport, it *poolItem,
	color bool) (delivery run.TreeDelivery) {
	var recovery []patchrecovery.Hatch // the advance's hatch list (advance.recoveryHatches)
	defer func() {
		if delivery.Dir == "" || delivery.PatchFailure != nil {
			delivery.Recovery = recovery
		}
		if req.FreshUpdate && delivery.Dir == "" && delivery.FreshFailure == "" {
			delivery.FreshFailure = delivery.Reason
		}
	}()
	errw := it.stream()
	pr := richtext.Printer{W: errw, Color: color}
	if req.FreshUpdate {
		noteSkipPatchesFresh(errw, color, f)
	}
	if req.FreshUpdate && !req.Build {
		return run.TreeDelivery{Reason: fmt.Sprintf("%s cannot be freshly built on this runtime because it has no way to build here. Start a new jail with yolo", f.Label())}
	}
	// YOLO_SKIP_PATCHES (skippatches.go): adv is the upstream build, advanced at this launch whatever
	// the timing, its copy made where the extension's own would be; nothing of the series is read or
	// written — not even its background outcome's notice. --update prepares the series alone.
	adv, skip := f, !req.FreshUpdate && skipsPatches(f)
	if skip {
		adv = f.UpstreamBuild()
	}
	if !skip {
		// THE LAST BACKGROUND ADVANCE'S OUTCOME, said once at whichever launch reads it first (XB-D20).
		noteBackgroundOutcome(f, pr)
	}
	after := req.FreshBoundary[f.Key()]
	boundaryErr := req.FreshBoundaryErr[f.Key()]
	o := advanceOptions{platform: req.Platform, runtime: req.Runtime, workspace: req.Workspace, out: errw,
		errw: errw, color: color, launch: true, act: req.Interrupt, report: report, slot: it,
		imagePackages: req.ImagePackages, parentLaunch: req.ParentLaunch, freshCheck: req.FreshUpdate && f.IsTree(), freshBoundary: after, freshBoundaryErr: boundaryErr,
		freshIdentity: req.FreshIdentity[f.Key()]}
	var patchFailure *packsrc.PatchFailure
	for attempt := 0; ; attempt++ {
		var r advanceResult
		if !req.Build {
			r = servingTree(adv, o, req.BuildFloor)
		} else {
			switch {
			case !skip && currentPatchFailure(f) != nil:
				r = treeAdvance(f, o)
			default:
				r = treeAdvance(adv, o)
			}
		}
		recovery = r.delivery.Recovery
		if req.FreshUpdate && r.failed {
			return run.TreeDelivery{FreshFailure: r.freshFailure(), FreshError: r.freshError(), Reason: r.freshFailure(), PatchFailure: r.patchFailure}
		}
		if r.delivery.PatchFailure != nil {
			patchFailure = r.delivery.PatchFailure
		}
		if attempt > 0 && req.Build && patchFailure != nil {
			if current, cleared := treeFailureAfterCopy(f, patchFailure); current != nil {
				patchFailure = current
			} else if cleared {
				patchFailure = nil
			}
		}
		if r.delivery.Key == "" {
			return run.TreeDelivery{Reason: r.delivery.Reason, Cause: r.delivery.Cause, Unsaid: r.delivery.Unsaid,
				PatchFailure: patchFailure}
		}
		if req.CopyRoot == "" {
			return run.TreeDelivery{Reason: f.Label() + " has a build on this machine, and this launch staged no pack " +
				"tree to copy it beside — a fresh launch delivers it", PatchFailure: patchFailure}
		}
		span := report.preparationSpanFor("preparation.copy_install", f.Key(),
			perf.Attr{Key: "target", Value: packdecl.TreeReservedDir(f.Bin)},
			perf.Attr{Key: "reuse", Value: strconv.FormatBool(req.ReuseCopies)},
		)
		dir, stats, err := copyTreeForLaunchStats(f, r.delivery.Key, req.CopyRoot, req.ReuseCopies, errw)
		report.preparationOutcome("preparation.copy_install", f.Key(), err)
		span.EndWith(
			perf.Attr{Key: "mode", Value: stats.mode},
			perf.Attr{Key: "files", Value: strconv.Itoa(stats.files)},
			perf.Attr{Key: "bytes", Value: strconv.FormatInt(stats.bytes, 10)},
		)
		switch {
		case err == nil:
			d := run.TreeDelivery{Dir: dir, Entry: r.delivery.Key, PatchFailure: patchFailure}
			if g := r.good; g != nil {
				d.Commit, d.Tag, d.Patches, d.Series = g.Commit, g.Tag, g.Patches, g.Series
			}
			if skip {
				sayUpstreamBuild(errw, color, "", "running", f, r.good)
			}
			return d
		case errors.Is(err, errTreeEntryGone) && attempt == 0:
			// THE ONE RE-READ (§8.1): another launch's move reaped the entry before or during the copy.
			pr.Printf("[dim]%s[/dim]", richtext.Escape(fmt.Sprintf("%s: the build %s was reaped while this launch "+
				"copied it, so yolo is reading the check record again", f.Label(), r.delivery.Key)))
			continue
		case errors.Is(err, errTreeEntryGone):
			return run.TreeDelivery{Reason: f.Label() + "'s build was reaped twice while this launch copied it. " +
				"The next fresh launch delivers the good build", PatchFailure: patchFailure}
		default:
			// THE COPY FAILED (a full disk, say): nothing for this launch, and the store is untouched.
			pr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("⚠ %s: could not copy its build %s for "+
				"this jail: %v — the store is untouched; free the space and launch again", f.Label(),
				r.delivery.Key, err)))
			return run.TreeDelivery{Reason: fmt.Sprintf("%s's build could not be copied for this jail (%v)", f.Label(), err),
				PatchFailure: patchFailure}
		}
	}
}

// deliverPatchedFork is the fork half of deliverTree (LUP-R1): a patched fork whose updates are allowed
// (forkUpdatesAllowed) advances synchronously at this launch, probing and building in front, so launch #1
// runs the fresh build. A skip-patches launch advances the upstream build instead.
func deliverPatchedFork(f packload.Fork, req run.ForkBuildRequest, report *buildReport, it *poolItem,
	color bool) entrypoint.ForkDelivery {
	errw := it.stream()
	pr := richtext.Printer{W: errw, Color: color}
	o := advanceOptions{platform: req.Platform, runtime: req.Runtime, workspace: req.Workspace, out: errw,
		errw: errw, color: color, launch: true, hand: req.Hand, act: req.Interrupt, report: report, slot: it,
		imagePackages: req.ImagePackages, parentLaunch: req.ParentLaunch}
	if skipsPatches(f) {
		// YOLO_SKIP_PATCHES (skippatches.go): the upstream build, advanced at this launch, and nothing of
		// the series read or written — not even its background outcome's notice.
		return advanceUpstreamBuild(f, o).forkDelivery()
	}
	// THE LAST BACKGROUND ADVANCE'S OUTCOME, said once at whichever launch reads it first (XB-D20).
	noteBackgroundOutcome(f, pr)
	return advancePatchedFork(f, o).forkDelivery()
}

// servingTree is what serves f with no check and no build: the good build, when its series and
// recipe are the manifest's and its entry is in the store, or why there is none (floor names why
// this launch builds nothing).
func servingTree(f packload.Fork, o advanceOptions, floor string) advanceResult {
	r, _ := servingTreeOf(f, o, floor, false)
	return r
}

// servingTreeOf is servingTree with the advance it read, nil when the series could not be read.
func servingTreeOf(f packload.Fork, o advanceOptions, floor string, probeLegacy bool) (advanceResult, *advance) {
	defer o.report.preparationSpan("preparation.admitted_read").End()
	a, early := newAdvance(f, o)
	if early != nil {
		return *early, nil
	}
	patch := a.deliveryPatchFailure(probeLegacy)
	if patch.State != "failure" {
		// AN APPLY ERROR THE LAST CHECK MET — the background advance's included — stops this read as a
		// failed newer build does (PD-NF1, superseding PF-D45's serving), until the next check.
		if pf := a.replayFailure(); pf != nil {
			patch.State, patch.Failure = "failure", pf
		}
	}
	if patch.State == "unavailable" {
		return a.unavailableDetachedAuthority(patch), a
	}
	if patch.State == "failure" && patch.Failure != nil {
		a.patchFailure = patch.Failure
		a.reportPatchFailure(patch.Failure, a.patchFailureText(patch.Failure))
		// THE HATCH LIST, the advance's one authority (recoveryHatches), minus the walk-back: this read
		// builds nothing, so YOLO_ALLOW_OLDER_UPSTREAM would not get it running.
		var recovery []patchrecovery.Hatch
		for _, h := range a.recoveryHatches() {
			if h.Env != patchrecovery.AllowOlderUpstreamEnv {
				recovery = append(recovery, h)
			}
		}
		delivery := entrypoint.ForkDelivery{PatchFailure: patch.Failure, Recovery: recovery}
		result := advanceResult{delivery: delivery, patchFailure: patch.Failure, failed: true}
		if a.serving != nil {
			delivery.Key = a.serving.Key
			result.good = a.goodBuild()
		} else {
			delivery.Reason = patch.Failure.Error()
		}
		result.delivery = delivery
		return result, a
	}
	if a.serving == nil {
		why := f.Label() + " has no build on this machine"
		if floor != "" {
			why += ", and this runtime builds none (" + floor + ")"
		}
		return advanceResult{delivery: entrypoint.ForkDelivery{Reason: why}}, a
	}
	good := *a.rec.Good
	return advanceResult{delivery: entrypoint.ForkDelivery{Key: a.serving.Key}, good: &good}, a
}

// copyTreeForLaunch copies f's built tree out of entry key into its per-launch directory under
// copyRoot — reflink or copy, never a hardlink (capture.CopyTree) — and checks the entry's
// completion marker once the copy ends: gone, the copy is removed and errTreeEntryGone returned.
//
// reuse is the request's ReuseCopies: copyRoot is then a stable root, and the copy is
// reusableTreeCopy's, made once per build and handed as it is to a later launch of the same build.
func copyTreeForLaunch(f packload.Fork, key, copyRoot string, reuse bool, errw io.Writer) (string, error) {
	dir, _, err := copyTreeForLaunchStats(f, key, copyRoot, reuse, errw)
	return dir, err
}

func copyTreeForLaunchStats(f packload.Fork, key, copyRoot string, reuse bool, errw io.Writer) (string, treeCopyStats, error) {
	if reuse {
		return reusableTreeCopy(f, key, copyRoot, errw)
	}
	store := &capture.Store{Dir: paths.CapturesDir()}
	dest := run.PatchedTreeCopyDir(copyRoot, f.Key())
	_ = os.RemoveAll(dest)
	entry, err := store.Resolve(key)
	if err != nil {
		return "", treeCopyStats{mode: "reaped"}, errTreeEntryGone
	}
	res, cerr := capture.CopyTree(capture.CopyTreeOptions{Entry: entry, Prefix: packdecl.TreeReservedDir(f.Bin),
		Dest: dest, Stderr: errw})
	treeCopied(key)
	if _, err := store.Resolve(key); err != nil {
		_ = os.RemoveAll(dest)
		stats := treeCopyStats{mode: "reaped"}
		if res != nil {
			stats.files, stats.bytes = res.Files, res.Bytes
		}
		return "", stats, errTreeEntryGone
	}
	if cerr != nil {
		_ = os.RemoveAll(dest)
		return "", treeCopyStats{mode: "error"}, cerr
	}
	stats := treeCopyStats{mode: res.Mechanism(), files: res.Files, bytes: res.Bytes}
	return dest, stats, nil
}
