package run

import (
	"context"
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/capturegc"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// storefamilies.go connects the housekeeping slot to the store-GC coordinator
// (docs/design/automatic-store-gc.md "Coordinator and family authority"). Each family keeps
// its OWN authority — the existing reaper — and there is no universal liveness oracle: a
// family whose runtime or process query fails declines for itself only (P1).

// housekeepingPassLock is the one nonblocking pass lock of the store (P5), as a
// storegc.PassLock. Busy means another pass is running and is doing this work.
func housekeepingPassLock() storegc.PassLock {
	return storegc.PassLockFunc(func() (func(), bool) {
		pass, ok := openLockFile(HousekeepingPassLockPath())
		if !ok {
			return nil, false
		}
		if err := syscall.Flock(int(pass.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = pass.Close()
			return nil, false
		}
		return func() {
			_ = syscall.Flock(int(pass.Fd()), syscall.LOCK_UN)
			_ = pass.Close()
		}, true
	})
}

// maintainStores runs one coordinator pass over the authorities build returns, under the
// pass lock, handing build the per-deletion guard. A busy pass lock defers cleanly. Nothing
// is written to the terminal: a family that did not finish is noted in housekeeping.log.
func (o *Options) maintainStores(build func(guard prune.Guard) []storegc.Authority) storegc.Report {
	shared, ok := openLockFile(HousekeepingLockPath())
	if !ok {
		return storegc.Report{}
	}
	defer shared.Close()
	coord := storegc.New(o.Now)
	coord.Policy.Budget.Runtime = o.housekeepingBudget()
	rep := coord.Maintain(housekeepingPassLock(), build(deletionGuard(shared)))
	o.recordStoreHealth(rep)
	for _, r := range rep.Results {
		if r.Verdict == storegc.VerdictUnknown || r.Verdict == storegc.VerdictFailed {
			o.housekeepingNote("store maintenance: %s %s: %s", r.Family, r.Verdict, r.Reason)
		}
	}
	return rep
}

// runtimePassFamily wraps a family that is judged by the container runtime's live set and
// polls against the pass budget.
func (o *Options) runtimePassFamily(rt string, fam storegc.Family, fn func(p *storegc.Pass)) storegc.Authority {
	return storegc.FuncAuthority{Of: fam, Fn: func(p *storegc.Pass) storegc.Result {
		if p.Done() {
			return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "pass budget spent"}
		}
		if !prune.LiveYoloContainers(rt, o.pruneRunFunc()).Known {
			return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: "container runtime could not be enumerated"}
		}
		fn(p)
		if p.Done() {
			return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "pass budget spent"}
		}
		return storegc.Result{Verdict: storegc.VerdictDone}
	}}
}

// runtimeFamily wraps a family that is judged by the container runtime's live set. When the
// runtime cannot be enumerated the family retains everything and reports Unknown; the
// families that do not ask the runtime are untouched.
func (o *Options) runtimeFamily(rt string, fam storegc.Family, fn func()) storegc.Authority {
	return o.runtimePassFamily(rt, fam, func(*storegc.Pass) { fn() })
}

// passFamily wraps a family that receives the pass to spend or poll against its budget.
func passFamily(fam storegc.Family, fn func(p *storegc.Pass)) storegc.Authority {
	return storegc.FuncAuthority{Of: fam, Fn: func(p *storegc.Pass) storegc.Result {
		if p.Done() {
			return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "pass budget spent"}
		}
		fn(p)
		if p.Done() {
			return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "pass budget spent"}
		}
		return storegc.Result{Verdict: storegc.VerdictDone}
	}}
}

// plainFamily wraps a family whose reaper does its own tri-state handling.
func plainFamily(fam storegc.Family, fn func()) storegc.Authority {
	return passFamily(fam, func(*storegc.Pass) { fn() })
}

// capturesOverKeyPressure reports whether the host capture store holds more complete entries than
// storegc.DefaultPolicy's high-water key count. An unreadable store is not under pressure: the
// debounced pass and the resume below still see the error.
func capturesOverKeyPressure() bool {
	keys, err := (&capture.Store{Dir: paths.CapturesDir()}).EntryKeys()
	return err == nil && len(keys) > storegc.DefaultPolicy().HighKeys
}

// capturesAuthority resumes any interrupted capture retirements and, once per day (debounced
// via the "captures" stamp and honoring YOLO_NO_AUTO_IMAGE_REAP), reaps superseded capture
// entries under the GC-D3 policy via capturegc.ExecuteWithFree (storegc.PlanPass with DefaultPolicy),
// protected by every key a jail was handed (HandedForkKeys). Host-only: in-jail
// the store is a read-only bind.
func (o *Options) capturesAuthority() storegc.Authority {
	return storegc.FuncAuthority{Of: storegc.FamilyCaptures, Fn: func(p *storegc.Pass) storegc.Result {
		if o.inJail() {
			return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "in-jail"}
		}
		if p.Done() {
			return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "pass budget spent"}
		}
		if o.Getenv(autoReapOptOutEnv) == "" {
			// Key pressure bypasses the 24h debounce: a store over the high-water key count is
			// reaped now. done is a no-op when the debounce is not due, so a pressure pass never
			// restamps it.
			due, done := o.classDebounce("captures")
			if due || capturesOverKeyPressure() {
				store := &capture.Store{Dir: paths.CapturesDir()}
				rep, err := capturegc.ExecuteWithFree(store, storegc.DefaultPolicy(), o.Now(), HandedForkKeys, o.captureFreeSpace)
				p.Spend(1, false)
				if err != nil {
					return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: err.Error()}
				}
				if len(rep.Retired) > 0 {
					o.housekeepingNote("captures: reclaimed %s across %d retired entry(ies)",
						prune.FmtBytes(rep.Bytes), len(rep.Retired))
				}
				if rep.Plan.Deferred > 0 && len(rep.Retired) > 0 {
					// Backlog left behind by the retirement-start budget. "pass budget spent" is the
					// signal runStoreGCPassWithRuntime turns into a one-minute continuation. The 24h
					// stamp stays unwritten so that continuation and the hourly recurrence run again.
					// Requiring progress (Retired > 0) keeps a pass whose budget went to declined
					// retirements from re-running every minute.
					return storegc.Result{Verdict: storegc.VerdictSkipped, Reason: "pass budget spent"}
				}
				done()
				return storegc.Result{Verdict: storegc.VerdictDone}
			}
		}
		store := &capture.Store{Dir: paths.CapturesDir()}
		keys, err := store.ResumeRetirements(context.Background(), capture.RetireOptions{
			Budget: 512, ProtectedKeys: HandedForkKeys,
		})
		p.Spend(1, false)
		if err != nil {
			return storegc.Result{Verdict: storegc.VerdictUnknown, Reason: err.Error()}
		}
		if len(keys) > 0 {
			o.housekeepingNote("captures: continued %d interrupted retirement(s)", len(keys))
		}
		return storegc.Result{Verdict: storegc.VerdictDone}
	}}
}

// storeEvents is the producer-event coalescer: publication and reference release request a
// pass within storegc.CoalesceWindow, and events inside the window join that request.
var storeEvents = &storegc.Coalescer{Run: func() {
	if f := storeEventRunner.Load(); f != nil {
		(*f)()
	}
}}

// storeEventRunner is the pass the coalesced request runs: the most recent launch slot's.
var storeEventRunner atomic.Pointer[func()]

// RequestStoreMaintenance is the producer hook: a publication or a reference release asks for
// a pass without waiting for one. It reports whether it started a new coalescing window.
func RequestStoreMaintenance(ev storegc.Event) bool { return storeEvents.Notify(ev) }

// registerStoreEventPass makes fn the pass producer events run. It is replaced by each launch's
// slot and never blocks the launch.
func registerStoreEventPass(fn func()) { storeEventRunner.Store(&fn) }

// NoteLaunchExit is the launch-exit opportunity: it requests a pass only with known-gone
// consumer evidence, never as the sole release witness.
func NoteLaunchExit(knownGone bool) bool { return storeEvents.NotifyLaunchExit(knownGone) }

// RunStoreGCPass is the unified host coordinator pass for `yolo internal store-gc` (BGC-D7).
// The caller already holds the nonblocking pass lock (HousekeepingPassLockPath); this
// function acquires the per-deletion guard, runs every bounded family authority in
// load-bearing order with per-family isolation, polls cancelled and p.Done() between
// families, and records store health.
func RunStoreGCPass(p *storegc.Pass, cancelled func() bool) (storegc.PassResult, error) {
	o := &Options{
		Now:     time.Now,
		Getenv:  os.Getenv,
		Exec:    realExec,
		IsMacOS: paths.IsMacOS,
	}
	rt := runtime.ResolveRuntime("", "", paths.IsMacOS, func(bin string) bool {
		_, err := exec.LookPath(bin)
		return err == nil
	})
	return o.runStoreGCPassWithRuntime(rt, p, cancelled)
}

func (o *Options) runStoreGCPassWithRuntime(rt string, p *storegc.Pass, cancelled func() bool) (storegc.PassResult, error) {
	shared, ok := openLockFile(HousekeepingLockPath())
	if !ok {
		return storegc.PassResult{Reclaimable: true}, nil
	}
	defer shared.Close()
	guard := deletionGuard(shared)

	var auths []storegc.Authority
	if rt != "" && rt != "macos-user" { // parity: NotApplicable — macos-user has no container images or nix image GC roots
		auths = append(auths,
			o.runtimeFamily(rt, storegc.FamilyImages, func() { o.autoReapOldImages(rt, guard) }),
			o.runtimeFamily(rt, storegc.FamilyImageRoots, func() { o.reapBuildStateLinks(rt, guard) }),
		)
	}
	auths = append(auths,
		plainFamily(storegc.FamilyEmbeddedTrees, o.reapEmbeddedPackTrees),
		storegc.FuncAuthority{Of: storegc.FamilyPackTrees, Fn: func(*storegc.Pass) storegc.Result { return o.reapPackTrees(guard) }},
		storegc.FuncAuthority{Of: storegc.FamilyClasses, Fn: func(*storegc.Pass) storegc.Result { return o.reapSharedTreeCopies(rt, guard) }},
		storegc.FuncAuthority{Of: storegc.FamilyStagedPacks, Fn: func(*storegc.Pass) storegc.Result { return o.reapStagedPackTrees() }},
		storegc.FuncAuthority{Of: storegc.FamilyHostFloor, Fn: func(*storegc.Pass) storegc.Result { return o.reapHostFloor() }},
		storegc.FuncAuthority{Of: storegc.FamilyHostTrees, Fn: func(*storegc.Pass) storegc.Result { return o.reapHostTrees() }},
	)
	if rt != "" && rt != "macos-user" { // parity: NotApplicable — macos-user does not stage container skill-import trees
		auths = append(auths,
			storegc.FuncAuthority{Of: storegc.FamilySkillImports, Fn: func(*storegc.Pass) storegc.Result { return o.reapSkillImports(rt, guard) }},
		)
	}
	auths = append(auths,
		passFamily(storegc.FamilyClasses, func(cp *storegc.Pass) {
			step := o.slotStep(cp)
			step(func() { o.capSharedCacheSize(guard) })
			if rt != "" && rt != "macos-user" { // parity: NotApplicable — macos-user has no container store outputs
				step(func() { o.reapSupersededStoreOutputs(rt, guard) })
			}
			step(func() { o.reapSealedBuildCache(guard) })
			step(func() { o.reapHostArchiveBuckets(guard) })
			if rt != "" && rt != "macos-user" { // parity: NotApplicable — container-only classes (copilot pkg, staging, image tars) are skipped on macos-user
				step(func() { o.reapCopilotPkgVersions(rt, guard) })
				step(func() { o.reapSmallAutomaticClasses(rt, "", guard) })
				step(func() { o.reapOrphanCnameState(rt, "", guard) })
				step(func() { o.reapImageTars(rt, guard) })
			} else if o.IsMacOS {
				step(func() { o.reapMacosUserCopilotPkgVersions(guard) })
				step(func() { o.reapOrphanCnameStateMacosUser(guard) })
			}
		}),
	)
	if rt != "" && rt != "macos-user" { // parity: NotApplicable — macos-user does not mount flake-bundle or dev-bundle generations
		auths = append(auths,
			o.runtimePassFamily(rt, storegc.FamilyGenerations, func(gp *storegc.Pass) {
				o.reapFlakeBundleGenerations(rt, guard)
				if !gp.Done() {
					o.reapDevBundles(rt, guard)
				}
			}),
		)
	}
	auths = append(auths, o.capturesAuthority())
	if rt != "" && rt != "macos-user" { // parity: NotApplicable — macos-user creates no container scratch volumes
		auths = append(auths, plainFamily(storegc.FamilyClasses, func() { o.reapScratchVolumes(rt) }))
	}

	var rep storegc.Report
	var out storegc.PassResult
	for _, a := range auths {
		if cancelled != nil && cancelled() {
			break
		}
		if p != nil && p.Done() {
			rep.Results = append(rep.Results, storegc.Result{
				Family:  a.Family(),
				Verdict: storegc.VerdictSkipped,
				Reason:  "pass budget spent",
			})
			out.Reclaimable = true
			continue
		}
		r := runStoreGCFamilyIsolated(a, p)
		rep.Results = append(rep.Results, r)
		if r.Verdict == storegc.VerdictUnknown {
			out.Unresolved = true
		}
		if r.Verdict == storegc.VerdictSkipped && r.Reason == "pass budget spent" {
			out.Reclaimable = true
		}
	}
	o.recordStoreHealth(rep)
	return out, nil
}

func runStoreGCFamilyIsolated(a storegc.Authority, pass *storegc.Pass) (res storegc.Result) {
	defer func() {
		if r := recover(); r != nil {
			res = storegc.Result{Family: a.Family(), Verdict: storegc.VerdictFailed, Reason: fmt.Sprintf("panic: %v", r)}
		}
	}()
	res = a.Run(pass)
	res.Family = a.Family()
	return res
}
