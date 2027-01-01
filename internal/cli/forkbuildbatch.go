package cli

// forkbuildbatch.go is the effectful half of batched Go fork-builds. It consumes the planner's
// proven per-program shapes, orders every content lock, runs one sealed build, and admits clean
// independent capture entries without exposing the shared batch-output directory.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// goBatchMember is one already-planned, pending build. ResolvedOut is relative to the source
// root for pack-tree programs and to the capture home for plain source forks.
type goBatchMember struct {
	Build       forkBuild
	Spec        goBuildSpec
	ResolvedOut string
	BatchOutRel string
	MissWhy     string
	AfterLock   func() (*capture.Entry, error, bool)
}

// goBatchResult is declaration-ordered by the caller. Reused is true for a post-lock hit;
// Entry and Err follow the same success/failure shape as a single fork build.
type goBatchResult struct {
	Member goBatchMember
	Entry  *capture.Entry
	Err    error
	Reused bool
}

// forkBuildPlanItem is one resolved build offered to the shared batch planner.
// Eligible=false keeps the item in the plan order as a forced singleton.
type forkBuildPlanItem struct {
	Index    int
	Build    forkBuild
	Eligible bool
}

// forkSetBuildResult is one item's outcome from executeForkBuildSet, in caller order.
type forkSetBuildResult struct {
	Index   int
	Build   forkBuild
	Entry   *capture.Entry
	Reused  bool
	Err     error
	Elapsed time.Duration
}

func defaultGoBuildChecks() goBuildChecks {
	return goBuildChecks{
		HasGoMod:       hasGoModBoundary,
		IsMainPackage:  isMainPackage,
		OutputExcluded: outputTargetExcluded,
	}
}

// planForkBuildUnits is the single planning entry point for launch, `yolo pack build`, and
// `yolo pack upgrade`: it normalizes InputTreeSHA, builds candidates, suppresses non-buildable
// items, and groups compatible Go builds via planGoBuildBatches.
func planForkBuildUnits(items []forkBuildPlanItem, rt string) []goBuildUnit {
	candidates := make([]goBuildCandidate, 0, len(items))
	for _, item := range items {
		b := item.Build.withInputTreeSHA()
		cand := goBuildCandidateFor(item.Index, b, rt)
		if !item.Eligible || b.Fork.IsPrebuilt() ||
			(b.Fork.IsPackTree() && strings.TrimSpace(b.Fork.Build) == "") {
			cand.Parsed = false
		}
		candidates = append(candidates, cand)
	}
	return planGoBuildBatches(candidates, defaultGoBuildChecks())
}

// batchShortName formats a multi-program unit's display label consistently across build and reuse
// (e.g. "tillr (+12)").
func batchShortName(forks []packload.Fork) string {
	switch len(forks) {
	case 0:
		return ""
	case 1:
		return forks[0].ShortLabel()
	default:
		return fmt.Sprintf("%s (+%d)", forks[0].ShortLabel(), len(forks)-1)
	}
}

// executeForkBuildSet plans and runs a set of resolved builds (used by both `yolo pack build` and
// `yolo pack upgrade`), batching compatible Go builds into one sealed jail unless singletonFn is
// injected by a test. Results are returned in the same order as items.
func executeForkBuildSet(
	items []forkBuildPlanItem,
	rt string,
	store *capture.Store,
	mode buildMode,
	singletonFn func(forkBuild, buildMode, io.Writer, io.Writer, bool) (*capture.Entry, error),
	pr richtext.Printer,
	out, errw io.Writer,
	color bool,
) []forkSetBuildResult {
	results := make([]forkSetBuildResult, len(items))
	byIndex := make(map[int]int, len(items))
	normalized := make([]forkBuildPlanItem, len(items))
	for pos, item := range items {
		item.Build = item.Build.withInputTreeSHA()
		normalized[pos] = item
		byIndex[item.Index] = pos
		results[pos] = forkSetBuildResult{Index: item.Index, Build: item.Build}
	}
	if len(items) == 0 {
		return results
	}
	if store == nil {
		store = &capture.Store{Dir: pathsCapturesDir()}
	}
	if mode.runtime == "" {
		mode.runtime = rt
	}
	units := planForkBuildUnits(normalized, rt)
	for _, unit := range units {
		if unit.Batch && singletonFn == nil {
			members := make([]goBatchMember, len(unit.Members))
			for i, cand := range unit.Members {
				pos := byIndex[cand.Index]
				b := normalized[pos].Build
				members[i] = goBatchMember{
					Build: b,
					Spec:  cand.Spec,
					AfterLock: func() (*capture.Entry, error, bool) {
						if mode.force {
							return nil, nil, false
						}
						entry, _, err := b.resolve(store)
						return entry, err, err == nil
					},
				}
			}
			start := time.Now()
			batchResults := buildGoBatch(members, mode, store, pr, out, errw, color)
			elapsed := time.Since(start)
			for i, br := range batchResults {
				pos := byIndex[unit.Members[i].Index]
				results[pos].Entry = br.Entry
				results[pos].Reused = br.Reused
				results[pos].Err = br.Err
				results[pos].Elapsed = elapsed
			}
			continue
		}
		fn := singletonFn
		if fn == nil {
			fn = buildFork
		}
		for _, cand := range unit.Members {
			pos := byIndex[cand.Index]
			b := normalized[pos].Build
			if !mode.force {
				if entry, _, err := b.resolve(store); err == nil {
					results[pos].Entry = entry
					results[pos].Reused = true
					continue
				}
			}
			start := time.Now()
			entry, err := fn(b, mode, out, errw, color)
			results[pos].Entry = entry
			results[pos].Err = err
			results[pos].Elapsed = time.Since(start)
		}
	}
	return results
}

type heldBatchLock struct {
	Path      string
	Lock      *pidlock.Lock
	Waited    bool
	WaitStart time.Time
}

// acquireBatchLocks takes all paths in one total order. Returned locks are sorted; ownership is
// transferred to the caller on success. Any partial acquisition is rolled back in reverse order.
func acquireBatchLocks(ctx context.Context, lockPaths []string, mode pidlock.Mode,
	onWait func(path string, pid int)) ([]heldBatchLock, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	paths := slices.Clone(lockPaths)
	sort.Strings(paths)
	for i := 1; i < len(paths); i++ {
		if paths[i] == paths[i-1] {
			return nil, fmt.Errorf("duplicate batched build lock %s", paths[i])
		}
	}
	mode.Cancel = ctx.Done()
	held := make([]heldBatchLock, 0, len(paths))
	rollback := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i].Lock.Release()
		}
	}
	for _, lockPath := range paths {
		waitStart := time.Now()
		waited := false
		lock, err := pidlock.Acquire(lockPath, mode, func(pid int) {
			waited = true
			if onWait != nil {
				onWait(lockPath, pid)
			}
		})
		if err != nil {
			rollback()
			return nil, fmt.Errorf("acquiring batched build lock %s: %w", lockPath, err)
		}
		held = append(held, heldBatchLock{Path: lockPath, Lock: lock, Waited: waited, WaitStart: waitStart})
	}
	return held, nil
}

func releaseBatchLocks(held []heldBatchLock) {
	for i := len(held) - 1; i >= 0; i-- {
		held[i].Lock.Release()
	}
}

// buildGoBatch runs members through one batch only while at least two remain after all under-lock
// rechecks and staged-source guards. Results retain caller declaration order.
func buildGoBatch(members []goBatchMember, mode buildMode, store *capture.Store,
	pr richtext.Printer, out, errw io.Writer, color bool) []goBatchResult {
	members = slices.Clone(members)
	for i := range members {
		members[i].Build = members[i].Build.withInputTreeSHA()
	}
	results := make([]goBatchResult, len(members))
	for i := range members {
		results[i].Member = members[i]
	}
	if len(members) == 0 {
		return results
	}
	if store == nil {
		store = &capture.Store{Dir: pathsCapturesDir()}
	}
	ctx := mode.admitCtx
	if ctx == nil {
		ctx = context.Background()
	}
	mode.admitCtx = ctx
	mode.lock.Cancel = ctx.Done()

	lockByPath := make(map[string]int, len(members))
	lockPaths := make([]string, 0, len(members))
	for i, member := range members {
		lockPath := member.Build.lockPath()
		if _, exists := lockByPath[lockPath]; exists {
			err := fmt.Errorf("duplicate batched build lock %s", lockPath)
			setAllBatchErrors(results, err)
			return results
		}
		lockByPath[lockPath] = i
		lockPaths = append(lockPaths, lockPath)
	}
	held, err := acquireBatchLocks(ctx, lockPaths, mode.lock, func(lockPath string, pid int) {
		i := lockByPath[lockPath]
		if mode.run != nil {
			mode.run.phase(fmt.Sprintf("waiting for pid %d's build of %s, at most %s", pid,
				members[i].Build.Fork.Bin, forkBuildWaitBound))
		} else {
			pr.Printf("[dim]waiting for pid %d, which is building %s (at most %s)[/dim]",
				pid, members[i].Build.Fork.Bin, forkBuildWaitBound)
		}
	})
	if err != nil {
		setAllBatchErrors(results, err)
		return results
	}
	byPath := make(map[string]*heldBatchLock, len(held))
	for i := range held {
		byPath[held[i].Path] = &held[i]
	}
	defer releaseBatchLocks(held)

	remaining := make([]int, 0, len(members))
	for i, member := range members {
		lk := byPath[member.Build.lockPath()]
		var entry *capture.Entry
		var err error
		done := false
		if !mode.force {
			if member.AfterLock != nil {
				entry, err, done = member.AfterLock()
			} else if member.Build.Fork.IsPackTree() {
				entry, err, done = packTreeAfterLock(member.Build, store, lk.Waited, lk.WaitStart)
			} else {
				entry, _, err = member.Build.resolve(store)
				done = err == nil
			}
		}
		if done {
			if err == nil && entry != nil {
				recordBuildLedger(member.Build, true, time.Now())
			}
			results[i].Entry, results[i].Err, results[i].Reused = entry, err, err == nil && entry != nil
			lk.Lock.Release()
			lk.Lock = nil
			continue
		}
		remaining = append(remaining, i)
	}
	if len(remaining) == 0 {
		return results
	}
	if len(remaining) == 1 {
		buildOneBatchMember(remaining[0], members, results, mode, store, pr, out, errw, color, byPath)
		return results
	}

	batchID := goBatchID(members, remaining, mode.runtime)
	stagingID := "fork-batch-" + batchID
	first := members[remaining[0]].Build
	prepared, err := prepareForkBuildWorkspace(ctx, store, first, mode, stagingID)
	if err != nil {
		setBatchIndexesError(results, remaining, err)
		for _, i := range remaining {
			recordBatchOutcome(members[i], mode, err)
		}
		return results
	}
	mode.retainWorkspace = prepared.retainWorkspace
	defer func() {
		if prepared.releaseWorkspace != nil {
			prepared.releaseWorkspace()
		}
	}()
	defer cleanupPreparedBatchWorkspace(ctx, prepared, mode)

	batch := forkBuild{Fork: syntheticBatchFork(members[remaining[0]].Build.Fork,
		renderBatchGoBuildScript(members[remaining[0]].Spec.ModuleRoot,
			members[remaining[0]].Spec.Env, members[remaining[0]].Spec.Flags, batchPackages(members, remaining),
			members[remaining[0]].Build.Fork.PackCommit)),
		Commit: first.Commit, Platform: first.Platform, batchID: batchID,
		// The members share one launch, so the batch's child is told what a lone member's would be.
		parentImagePackages: first.parentImagePackages, parentLaunch: first.parentLaunch}

	src := filepath.Join(prepared.staging, forkSourceLeaf)
	if first.Fork.IsPackTree() {
		err = stagePackTreeSource(ctx, first.Fork, first.Commit, src)
	} else if mode.sourceCheckoutCtx != nil || mode.sourceCheckoutNoWait {
		err = checkOutForkSourceWithPolicy(first.Fork.Source, first.Commit, src, mode.sourceCheckoutCtx, mode.sourceCheckoutNoWait)
	} else {
		err = checkOutForkSource(first.Fork.Source, first.Commit, src)
	}
	if err != nil {
		err = forkSourceError{err}
		setBatchIndexesError(results, remaining, err)
		for _, i := range remaining {
			recordBatchOutcome(members[i], mode, err)
		}
		return results
	}

	guarded := remaining[:0]
	for _, i := range remaining {
		member := members[i]
		resolvedOut, ok := batchMemberOutputTarget(member, src)
		if ok && hasGoModBoundary(src, member.Spec.ModuleRoot, member.Spec.Pkg) &&
			isMainPackage(src, member.Spec.ModuleRoot, member.Spec.Pkg) {
			member.ResolvedOut = resolvedOut
			members[i] = member
			guarded = append(guarded, i)
			continue
		}
		// A staged-tree mismatch only dissolves this member. Its ordinary build still sees exactly
		// the same source and preserves wrappers, archives, dry runs and directory output semantics.
		buildOneBatchMember(i, members, results, mode, store, pr, out, errw, color, byPath)
	}
	remaining = guarded
	if len(remaining) == 0 {
		return results
	}
	if len(remaining) == 1 {
		buildOneBatchMember(remaining[0], members, results, mode, store, pr, out, errw, color, byPath)
		return results
	}

	// The workspace identity was fixed before post-staging guards could dissolve members. Keep it
	// stable for the jail lifecycle while rendering only the surviving packages.
	survivingSpecs := make([]goBuildSpec, len(remaining))
	for k, idx := range remaining {
		survivingSpecs[k] = members[idx].Spec
	}
	invocations, outRels := planGoBatchInvocations(survivingSpecs)
	if len(invocations) == 1 && !invocations[0].SingleFile {
		for _, idx := range remaining {
			members[idx].BatchOutRel = path.Join(".local/lib/yolo-go-batch", members[idx].Spec.OutBase)
		}
		batch.Fork.Build = renderBatchGoBuildScript(invocations[0].ModuleRoot,
			invocations[0].Env, invocations[0].Flags, invocations[0].Pkgs,
			members[remaining[0]].Build.Fork.PackCommit)
	} else {
		for k, idx := range remaining {
			members[idx].BatchOutRel = outRels[k]
		}
		batch.Fork.Build = renderMultiGoBatchScript(invocations, members[remaining[0]].Build.Fork.PackCommit)
	}

	if mode.runtime != "macos-user" {
		if err := prepareContainerForkBuildHome(prepared.staging, batch.id()); err != nil {
			err = fmt.Errorf("fork build: %w", err)
			setBatchIndexesError(results, remaining, err)
			for _, i := range remaining {
				recordBatchOutcome(members[i], mode, err)
			}
			return results
		}
	}

	streams, tail, captured := batchCaptureStreams(mode, out, errw)
	mode.run.phase(buildJailPhase)
	runJail := mode.runJail
	if runJail == nil {
		runJail = func(staging string, b forkBuild, s captureStreams) int {
			return forkBuildRunJail(staging, b, s, color, captureAct{runtime: mode.runtime})
		}
	}
	workspace := forkBuildWorkspace(mode.runtime, batch.batchID)
	if prepared.releaseWorkspace != nil {
		prepared.releaseWorkspace()
		prepared.releaseWorkspace = nil
		prepared.workspaceLaunchHeld = false
	}
	releaseHostSlot, slotOK := holdHostBuildSlot(first.Fork, mode, pr)
	if !slotOK {
		releaseHostSlot()
		err := ctx.Err()
		if err == nil {
			err = context.Canceled
		}
		setBatchIndexesError(results, remaining, err)
		for _, i := range remaining {
			recordBatchOutcome(members[i], mode, err)
		}
		return results
	}
	rc := runJail(prepared.staging, batch, streams)
	releaseHostSlot()
	*streams.lifetimeReturned = forkBuildRunReturned(prepared.staging)
	if !*streams.lifetimeReturned {
		if _, runtimeErr := readForkBuildRuntime(prepared.staging); runtimeErr == nil {
			*mode.retainWorkspace = true
		}
	}
	batchErr := classifyBatchJailResult(prepared, mode, rc, tail)
	if ctx.Err() != nil {
		batchErr = ctx.Err()
	}
	if batchErr == nil && !*streams.lifetimeReturned {
		batchErr = fmt.Errorf("yolo could not confirm the batched build finished cleanly")
	}
	if batchErr == nil {
		if _, runtimeErr := readForkBuildRuntime(prepared.staging); runtimeErr != nil {
			batchErr = fmt.Errorf("yolo could not confirm which runtime ran the batched build: %w", runtimeErr)
		}
	}
	if batchErr == nil {
		release, safe := forkBuildWorkspaceReclaimable(ctx, prepared.staging,
			stagingJailNameOr(prepared.staging, prepared.cname))
		if !safe {
			*mode.retainWorkspace = true
			batchErr = forkBuildRetained{fmt.Sprintf("the batched build finished, but capture jail %s is not yet known gone; yolo did not use its output and kept %s",
				stagingJailNameOr(prepared.staging, prepared.cname), prepared.staging)}
		} else {
			prepared.releaseWorkspace = release
			prepared.workspaceLaunchHeld = true
		}
	}
	if batchErr != nil {
		output := captured.String()
		for _, i := range remaining {
			attributed := attributeBatchFailure(members[i], members, remaining, output, batchErr, mode)
			results[i].Err = attributed
			recordBatchOutcome(members[i], mode, attributed)
		}
		return results
	}

	batchOut := filepath.Join(prepared.staging, captureOutLeaf)
	batchManifest, err := capture.ReadManifest(batchOut)
	if err != nil {
		batchErr = fmt.Errorf("reading the batched capture manifest: %w", err)
		setBatchIndexesError(results, remaining, batchErr)
		for _, i := range remaining {
			recordBatchOutcome(members[i], mode, batchErr)
		}
		return results
	}
	toolchain, err := os.ReadFile(filepath.Join(prepared.staging, forkToolchainLeaf))
	if err != nil {
		batchErr = fmt.Errorf("reading the batched build toolchain: %w", err)
		setBatchIndexesError(results, remaining, batchErr)
		for _, i := range remaining {
			recordBatchOutcome(members[i], mode, batchErr)
		}
		return results
	}
	for _, i := range remaining {
		entry, memberErr := admitBatchMember(ctx, store, prepared.staging, src, batchManifest,
			strings.TrimSpace(string(toolchain)), batchID, workspace, members[i], mode)
		results[i].Entry, results[i].Err = entry, memberErr
		recordBatchOutcome(members[i], mode, memberErr)
	}
	return results
}

func pathsCapturesDir() string { return captureStoreDefaultDir() }

// captureStoreDefaultDir is a variable seam only to keep forkbuildbatch independent of its future
// call site's already-selected store. Production callers are expected to pass the store explicitly.
var captureStoreDefaultDir = func() string { return paths.CapturesDir() }

func buildOneBatchMember(i int, members []goBatchMember, results []goBatchResult, mode buildMode,
	store *capture.Store, pr richtext.Printer, out, errw io.Writer, color bool, locks map[string]*heldBatchLock) {
	member := members[i]
	entry, err := buildForkUnderLock(member.Build, batchSingleMode(member, mode), store, pr, out, errw, color)
	results[i].Entry, results[i].Err = entry, err
	recordBatchOutcome(member, mode, err)
	if lk := locks[member.Build.lockPath()]; lk != nil && lk.Lock != nil {
		lk.Lock.Release()
		lk.Lock = nil
	}
}

func batchSingleMode(member goBatchMember, mode buildMode) buildMode {
	mode.afterLock = member.AfterLock
	return mode
}

func recordBatchOutcome(member goBatchMember, mode buildMode, err error) {
	if member.Build.Fork.IsPackTree() {
		recordPackTreeOutcome(member.Build, mode, err)
	}
}

func setAllBatchErrors(results []goBatchResult, err error) {
	for i := range results {
		if results[i].Entry == nil {
			results[i].Err = err
		}
	}
}

func setBatchIndexesError(results []goBatchResult, indexes []int, err error) {
	for _, i := range indexes {
		results[i].Err = err
	}
}

func batchPackages(members []goBatchMember, indexes []int) []string {
	pkgs := make([]string, 0, len(indexes))
	for _, i := range indexes {
		pkgs = append(pkgs, members[i].Spec.Pkg)
	}
	return pkgs
}

func syntheticBatchFork(first packload.Fork, build string) packload.Fork {
	return packload.Fork{
		Pack: first.Pack, Base: first.Base, Bin: first.Bin, Build: build,
		PackBases: slices.Clone(first.PackBases), NodeFloor: first.NodeFloor,
	}
}

func goBatchID(members []goBatchMember, indexes []int, runtime string) string {
	ids := make([]string, 0, len(indexes))
	for _, i := range indexes {
		ids = append(ids, members[i].Build.id())
	}
	sort.Strings(ids)
	parts := []string{goBatchIDKey(members[indexes[0]], runtime), strings.Join(ids, "\x1f")}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:16]
}

func goBatchIDKey(member goBatchMember, runtime string) string {
	b := member.Build
	return strings.Join([]string{b.Fork.Pack, b.buildSource(), b.Commit, b.Platform, runtime,
		strings.Join(sealPacks(b.Fork), "\x1f"), b.Fork.NodeFloor, member.Spec.ModuleRoot,
		strings.Join(member.Spec.Env, "\x1f"), strings.Join(member.Spec.Flags, "\x1f")}, "\x00")
}

func batchMemberOutputTarget(member goBatchMember, src string) (string, bool) {
	var excluded func(string) bool
	kind := goBuildKindPlainSource
	if member.Build.Fork.IsPackTree() {
		kind = goBuildKindPackTree
		excluded = func(rel string) bool { return outputTargetExcluded(src, rel) }
	}
	return validateBatchOutputTarget(member.Spec, kind, member.Build.Fork.Produces, excluded)
}

func cleanupPreparedBatchWorkspace(ctx context.Context, prepared *preparedForkBuildWorkspace, mode buildMode) {
	if prepared == nil || mode.retainWorkspace == nil || *mode.retainWorkspace {
		return
	}
	cname := stagingJailNameOr(prepared.staging, prepared.cname)
	if !prepared.workspaceLaunchHeld {
		release, safe := forkBuildWorkspaceReclaimable(ctx, prepared.staging, cname)
		if !safe {
			*mode.retainWorkspace = true
			return
		}
		prepared.releaseWorkspace = release
		prepared.workspaceLaunchHeld = true
	}
	cleanupForkBuildWorkspace(prepared.staging, cname)
}

// batchCaptureStreams tees every possible build output into an attribution buffer without
// changing the existing destinations. The jail tail is still available for not-started errors.
func batchCaptureStreams(mode buildMode, out, errw io.Writer) (captureStreams, *jailTail, *batchOutputBuffer) {
	streams := captureStreams{out: out, errw: errw, jailOut: mode.jailStdout, sessionOut: mode.jailStdout,
		cleanupUnconfirmed: mode.retainWorkspace, lifetimeReturned: new(bool), runtime: mode.runtime}
	if mode.run != nil {
		streams = mode.run.streams()
		streams.cleanupUnconfirmed, streams.lifetimeReturned = mode.retainWorkspace, new(bool)
	}
	captured := &batchOutputBuffer{}
	streams.out = io.MultiWriter(nonNilWriter(streams.out), captured)
	streams.errw = io.MultiWriter(nonNilWriter(streams.errw), captured)
	streams.jailOut = io.MultiWriter(nonNilWriter(streams.jailOut), captured)
	streams.jailErr = io.MultiWriter(nonNilWriter(streams.jailErr), captured)
	streams.sessionOut = io.MultiWriter(nonNilWriter(streams.sessionOut), captured)
	streams.sessionErr = io.MultiWriter(nonNilWriter(streams.sessionErr), captured)
	tail := &jailTail{}
	return tail.tee(streams), tail, captured
}

type batchOutputBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *batchOutputBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *batchOutputBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func nonNilWriter(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

func classifyBatchJailResult(prepared *preparedForkBuildWorkspace, mode buildMode, rc int, tail *jailTail) error {
	if rc == 0 {
		return nil
	}
	exit := captureJailExit{rc: rc}
	if _, err := os.ReadFile(filepath.Join(prepared.staging, forkToolchainLeaf)); err != nil {
		return forkBuildNotStarted{exit: exit, said: tail.said(), boot: entrypoint.ReadBootRefusal(prepared.staging)}
	}
	line := -1
	if status, ok := capture.ReadInstallerStatus(filepath.Join(prepared.staging, capture.InstallerStatusLeaf)); ok {
		line = status
	}
	return newForkBuildLineFailed(exit, line, true, buildRuntimeOf(mode, prepared.staging), tail.recent())
}

func attributeBatchFailure(member goBatchMember, members []goBatchMember, indexes []int, output string,
	cause error, mode buildMode) error {
	headers := parseGoBuildFailurePackages(output)
	mine, siblings := []string{}, []string{}
	for _, header := range headers {
		matched := ""
		for _, i := range indexes {
			candidate := strings.TrimPrefix(members[i].Spec.Pkg, "./")
			if header == candidate || strings.HasSuffix(header, "/"+candidate) {
				matched = members[i].Spec.Pkg
				break
			}
		}
		if matched == "" {
			continue
		}
		if membersForBuild(member, matched) {
			mine = append(mine, matched)
		} else {
			siblings = append(siblings, matched)
		}
	}
	var detail string
	switch {
	case len(mine) > 0:
		detail = fmt.Sprintf("%s (%s) failed to compile in the batched Go build", member.Build.Fork.Bin, member.Spec.Pkg)
	case len(siblings) > 0:
		detail = fmt.Sprintf("%s was not stored because sibling package(s) %s failed in the same batched Go build",
			member.Build.Fork.Bin, strings.Join(siblings, ", "))
	default:
		detail = fmt.Sprintf("the batched Go build for %s failed", member.Build.Fork.Pack)
	}
	retry := fmt.Sprintf("`yolo capture %s`", member.Build.Fork.Bin)
	if member.Build.Fork.IsPackTree() {
		retry = packTreeRetry(member.Build.Fork)
	}
	log := mode.run.logFile()
	return fmt.Errorf("%s: %w; retry with %s%s%s", detail, cause, retry, withBuildLog(log),
		member.Build.Fork.PrebuiltOptInClause(member.Build.Platform))
}

func membersForBuild(member goBatchMember, matchedPkg string) bool {
	return matchedPkg == member.Spec.Pkg
}

func admitBatchMember(ctx context.Context, store *capture.Store, batchStaging, src string,
	batchManifest *capture.Manifest, toolchain, batchID, workspace string,
	member goBatchMember, mode buildMode) (*capture.Entry, error) {
	started := time.Now()
	stagingID := "fork-batch-member-" + batchID + "-" + member.Build.id()
	memberStaging, err := store.Stage(stagingID)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(memberStaging)
	out := filepath.Join(memberStaging, captureOutLeaf)
	memberTree := capture.TreeDir(out)
	if err := os.MkdirAll(memberTree, 0o755); err != nil {
		return nil, err
	}
	outputRoot := filepath.Join(batchStaging, captureOutLeaf, "tree")
	outRel := member.BatchOutRel
	if outRel == "" {
		outRel = path.Join(".local/lib/yolo-go-batch", member.Spec.OutBase)
	}
	binary, err := openRegularNoFollow(outputRoot, outRel)
	if err != nil {
		return nil, fmt.Errorf("opening batched output for %s: %w", member.Build.Fork.Bin, err)
	}
	defer binary.Close()

	f := member.Build.Fork
	if f.IsPackTree() {
		programDir := filepath.Join(memberTree, filepath.FromSlash(packdecl.PackTreeProgramDir(f.Bin)))
		if err := copySourceTreeSkipping(ctx, src, programDir, packload.PackTreeDigestSkip(), batchStaging); err != nil {
			return nil, err
		}
		if err := writeBinaryNoFollow(programDir, member.ResolvedOut, binary, 0o755); err != nil {
			return nil, err
		}
		if err := confinePackTreeRun(programDir, f); err != nil {
			return nil, err
		}
		link := filepath.Join(memberTree, filepath.FromSlash(packdecl.PackTreeProgramLink(f.Bin)))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			return nil, err
		}
		if err := os.Symlink(packdecl.PackTreeLinkTarget(f.Bin, f.Run), link); err != nil {
			return nil, err
		}
	} else {
		if err := writeBinaryNoFollow(memberTree, member.ResolvedOut, binary, 0o755); err != nil {
			return nil, err
		}
	}

	manifest, err := capture.ManifestForTree(memberTree, batchManifest.Home, member.Build.Platform)
	if err != nil {
		return nil, err
	}
	manifest.Surfaces, manifest.Excluded = slices.Clone(batchManifest.Surfaces), slices.Clone(batchManifest.Excluded)
	if f.IsPackTree() {
		if why := packTreeAdmitProblem(manifest, f, workspace); why != "" {
			return nil, fmt.Errorf("%s — nothing was stored", why)
		}
	} else if why := missingProduces(manifest, f.Produces); why != "" {
		return nil, fmt.Errorf("%s — nothing was stored", why)
	} else if why := linksIntoTheBuild(manifest, workspace); why != "" {
		return nil, fmt.Errorf("%s — nothing was stored", why)
	}
	if err := capture.WriteManifest(out, manifest); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entry, err := store.AdmitEntryGuarded(ctx, out, mode.admitGuard)
	if err != nil {
		return nil, err
	}
	receipt := entrypoint.BuildReceipt{
		Bin: f.Bin, Source: member.Build.buildSource(), Key: entry.Key, Digest: capture.DigestHash(entry.Digest),
		Bytes: manifest.TotalBytes(), Path: entry.Root, Platform: manifest.Platform, Revision: member.Build.effectiveCacheRevision(),
		Recipe: member.Build.recipe(), Toolchain: toolchain, Act: entrypoint.ReceiptActRecord, Time: time.Now(),
	}
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), receipt.Line()); err != nil {
		return nil, fmt.Errorf("saving the build record: %w", err)
	}
	recordBuildLedger(member.Build, false, started)
	return entry, nil
}

func confinePackTreeRun(programDir string, f packload.Fork) error {
	runPath := filepath.Join(programDir, filepath.FromSlash(f.Run))
	realDir, err := filepath.EvalSymlinks(programDir)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(runPath)
	if err != nil {
		return fmt.Errorf("pack %s's %s/%s (its `run`) resolves to nothing: %w", f.Pack, f.SourceSaid(), f.Run, err)
	}
	if resolved != realDir && !strings.HasPrefix(resolved, realDir+string(filepath.Separator)) {
		return fmt.Errorf("pack %s's %s/%s (its `run`) resolves outside the program directory", f.Pack, f.SourceSaid(), f.Run)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("pack %s's %s/%s (its `run`) is not a file", f.Pack, f.SourceSaid(), f.Run)
	}
	return os.Chmod(resolved, info.Mode().Perm()|0o111)
}

// openRegularNoFollow opens relSlash below rootDir without following any path component.
func openRegularNoFollow(rootDir, relSlash string) (*os.File, error) {
	rel, parts, err := localPathParts(relSlash)
	if err != nil {
		return nil, err
	}
	rootFD, err := unix.Open(rootDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("opening confined root %s: %w", rootDir, err)
	}
	dirFD := rootFD
	defer func() {
		if dirFD >= 0 {
			_ = unix.Close(dirFD)
		}
	}()
	for _, part := range parts[:len(parts)-1] {
		next, openErr := unix.Openat(dirFD, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if openErr != nil {
			return nil, fmt.Errorf("opening confined component %s of %s: %w", part, rel, openErr)
		}
		if err := unix.Close(dirFD); err != nil {
			_ = unix.Close(next)
			return nil, err
		}
		dirFD = next
	}
	fd, err := unix.Openat(dirFD, parts[len(parts)-1],
		unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("opening confined file %s: %w", rel, err)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("confined output %s is not a regular file", rel)
	}
	return os.NewFile(uintptr(fd), filepath.Join(rootDir, filepath.FromSlash(rel))), nil
}

// writeBinaryNoFollow writes srcFile below rootDir and never follows an output component. Existing
// regular files are replaced, while symlinks, directories, devices and other special nodes refuse.
func writeBinaryNoFollow(rootDir, relSlash string, srcFile *os.File, perm fs.FileMode) error {
	if srcFile == nil {
		return errors.New("nil source binary")
	}
	rel, parts, err := localPathParts(relSlash)
	if err != nil {
		return err
	}
	rootFD, err := unix.Open(rootDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("opening confined destination root %s: %w", rootDir, err)
	}
	dirFD := rootFD
	defer func() {
		if dirFD >= 0 {
			_ = unix.Close(dirFD)
		}
	}()
	for _, part := range parts[:len(parts)-1] {
		var stat unix.Stat_t
		err := unix.Fstatat(dirFD, part, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) {
			if err := unix.Mkdirat(dirFD, part, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
				return err
			}
			err = unix.Fstatat(dirFD, part, &stat, unix.AT_SYMLINK_NOFOLLOW)
		}
		if err != nil {
			return err
		}
		if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFDIR {
			return fmt.Errorf("refusing non-directory output parent %s in %s", part, rel)
		}
		next, openErr := unix.Openat(dirFD, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if openErr != nil {
			return openErr
		}
		if err := unix.Close(dirFD); err != nil {
			_ = unix.Close(next)
			return err
		}
		dirFD = next
	}
	leaf := parts[len(parts)-1]
	var stat unix.Stat_t
	err = unix.Fstatat(dirFD, leaf, &stat, unix.AT_SYMLINK_NOFOLLOW)
	switch {
	case err == nil:
		if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG {
			return fmt.Errorf("refusing non-regular output destination %s", rel)
		}
		if err := unix.Unlinkat(dirFD, leaf, 0); err != nil {
			return err
		}
	case !errors.Is(err, unix.ENOENT):
		return err
	}
	fd, err := unix.Openat(dirFD, leaf,
		unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC,
		uint32(perm.Perm()))
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), filepath.Join(rootDir, filepath.FromSlash(rel)))
	_, copyErr := io.Copy(file, srcFile)
	if copyErr == nil {
		copyErr = file.Chmod(perm.Perm())
	}
	closeErr := file.Close()
	if copyErr != nil {
		_ = unix.Unlinkat(dirFD, leaf, 0)
		return copyErr
	}
	return closeErr
}

func localPathParts(relSlash string) (string, []string, error) {
	rel := path.Clean(relSlash)
	local := filepath.FromSlash(rel)
	if rel == "." || filepath.IsAbs(local) || !filepath.IsLocal(local) {
		return "", nil, fmt.Errorf("output path %q is not a local relative path", relSlash)
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", nil, fmt.Errorf("output path %q is not confined", relSlash)
		}
	}
	return rel, parts, nil
}
