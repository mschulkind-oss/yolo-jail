---
title: "Implementation plan: concurrent host startup DAG"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task s1, then wire Regions A and B in Task s2 before adding call-site concurrency tests"
depends-on:
  - concurrent-startup-dag.md
tags: [plan, performance, launch, concurrency, dag]
summary: "Four-task implementation hand-off for the decided concurrent host startup DAG, preserving landed DAG primitives while wiring Region A/B, retiring ad-hoc overlaps, and pinning concurrency, cancellation, progress, perf, and warm-attach behavior."
---

# Implementation plan: concurrent host startup DAG

**Design:** [`concurrent-startup-dag.md`](concurrent-startup-dag.md). This plan implements the accepted design's `DAG-D2` through `DAG-D7`; `DAG-D1` and its `progressCoordinator` already landed in commit `58dd42b79`.

**Precedence:** the design governs behavior, the current tree governs exact call sites, and this plan is the first thing to be wrong. Preserve owner rulings [`OQ-ECA1`](early-config-approval.md#OQ-ECA1) and [`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way), in particular the serial placement of `refreshPacks` after early approval and the warm-attach check, and the existing image-housekeeping lock bracket.

## Current state

The reusable scheduler and output coordinator are present in `internal/cli/run/startupdag.go`, `startupdag_test.go`, and `launchprogress.go`. Host launch preparation is not yet wired to them: Region A remains serial, Region B still uses `startImagePrewarm` plus the inline `miseDone` goroutine, and the corresponding call sites and tests still expose the old prewarm identity fields.

Do not recreate the scheduler. Reuse its validation, bounded execution, panic recovery, cancellation, canonical failure/output ordering, and coordinator APIs.

## Map

| Path or group | Task | Change |
| :--- | :--- | :--- |
| `internal/cli/run/startupdag.go`, `startupdag_test.go`, `launchprogress.go` | `s1` | Confirm or narrowly harden the landed DAG-D1/DAG-D5 primitive before call-site wiring. |
| `internal/cli/run/run.go`, `preflight.go`, `buildslot.go`, `imageload.go`, `misestorecutover.go`, `runcmd.go`, `programcapture.go`, `imageprewarm.go` | `s2` | Declare Region A/B nodes, coordinate progress and spans, and retire the ad-hoc overlap code and obsolete `Options` fields. |
| `internal/cli/run/buildslot_test.go`, `imageprewarm_test.go` | `s2` | Rewrite tests around DAG-owned image work and cancellation, deleting prewarm-only assertions. |
| `internal/cli/run/startupdag_launch_test.go`, `hostgapspans_test.go`, `packprep_concurrent_test.go`, `sealnarrowing_test.go`, `warmattachfastpath_test.go` | `s3` | Pin call-site overlap, precedence, output, perf, cancellation, sealed, and warm-attach behavior. |
| `internal/cli/run/` | `s4` | Complete retirement, run the combined targeted verification, and audit for leaks, stale symbols, and changed paths. |

## Traps

- Region A is **not** a place to move `refreshPacks`: `beginEarlyConfigApproval` and `tryFastWarmAttachPacks` still precede it. The accepted Region A is six nodes: the `CFG`/`RG`/`EXCL` branch beside `SETUP`/`NET`/`RT`. `SKEW` runs serially after the region.
- `tryEarlyAttach` takes the launch locks and sweeps orphans, so it runs on the main goroutine after Region A and before `SKEW`, never in a node. `RT` only takes a lock-free look at the running jails, to skip the readiness wait when this workspace's jail is listed.
- `runDAG` must receive immutable node inputs. Merge typed results onto `Options` only on the main goroutine after the region returns.
- `autoLoadImage` remains concurrent and keeps the `LockHousekeeping` call in both its load and confirm paths. Do not simplify the lock model by dropping that bracket.
- Progress is one shared writer contract, not one buffer per goroutine. Route pack refresh status, image-load status, and the fork-build `progress.Panel` through `progressCoordinator`; use its TTY and non-TTY behavior rather than writing ANSI directly.
- Retirement is incomplete if `prewarmImage`, `startImagePrewarm`, `stopImagePrewarm`, `identityMemo`, or `miseDone` remains in code or tests. Comments may document why an old mechanism disappeared, but executable references must go.
- The DAG call-site tests must be genuinely event-driven. A channel barrier proves overlap; sleeps, duration thresholds, and goroutine-count timing do not.

## Tasks

### Task s1: Validate the landed scheduler and progress primitives for Region wiring

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/startupdag.go`, `internal/cli/run/startupdag_test.go`, `internal/cli/run/launchprogress.go`
- **Verify:** `go test -race -timeout 120s ./internal/cli/run -run 'TestStartupDAG'`
- **Criteria:**
  - **c1:** Keep commit `58dd42b79`'s declarative `startupDAG` as the only scheduler primitive: validation rejects duplicate IDs, unknown dependencies, and cycles before workers start; empty, disabled, and single-node graphs remain well-defined (`DAG-D1`).
  - **c2:** Preserve bounded ready-node execution, panic recovery, first-failure sibling cancellation, wait-for-exit cleanup, and lowest-`Order` non-cancellation refusal precedence (`DAG-D1`, `DAG-D3`, `DAG-D4`).
  - **c3:** Preserve canonical per-node output flushing and the mutex-guarded `progressCoordinator`, including TTY redraw, non-TTY milestones, peer rows while `progress.Panel` is active, and persistent writes (`DAG-D5`).
  - **c4:** If this task changes a primitive or coordinator, add an event-driven regression test in its existing test file; otherwise leave the landed implementation unchanged and carry it into s2 without duplicating its behavior.

### Task s2: Wire Region A and Region B and retire ad-hoc host overlaps

- **After:** s1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/run.go`, `internal/cli/run/preflight.go`, `internal/cli/run/buildslot.go`, `internal/cli/run/imageload.go`, `internal/cli/run/misestorecutover.go`, `internal/cli/run/runcmd.go`, `internal/cli/run/programcapture.go`, `internal/cli/run/imageprewarm.go`, `internal/cli/run/buildslot_test.go`, `internal/cli/run/imageprewarm_test.go`
- **Verify:** `go test -race -timeout 120s ./internal/cli/run -run 'TestStartupDAG|TestEarlyAttach|TestTheEarlyAttachGateTakesTheProjectLockFirst|TestAnEarlyAttachSkipsTheEarlyConfigApproval|TestWarmAttachFastPath|TestTheSlot|TestTheImageIdentity|TestALaunchs|TestInterrupted|TestRunPhase1AndPreLockSpansWithoutDuplicates|TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases|TestFreshLaunchOverlapsAutoLoadImageAndMiseStore|TestFreshLaunchHostGapSpans|TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing|TestRunPreservesPerfSpansWithConcurrentPackPrep|TestMappedLaunchUsesResourceGroupPlanBeforePrewarm|TestARememberedImageIsRecordedUnderTheHousekeepingLock'`
- **Criteria:**
  - **c1:** Wire Region A with serial migration/config load and the six DAG nodes `CFG -> RG -> EXCL` and `SETUP -> NET -> RT`; keep the launch-record writes, `tryEarlyAttach`, the `SKEW` steps, `beginEarlyConfigApproval`, `tryFastWarmAttachPacks`, `refreshPacks`, staging, and re-check in their settled serial order, including fallback refresh behavior (`DAG-D2`, `DAG-D3`, [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).
  - **c2:** Preserve early-attach (no readiness probe when this workspace's jail is running), warm-attach, narrowed sealed-build, in-jail, and dry-run fast paths: none starts an unnecessary pack refresh or host probe, and warm attach retains every existing guard, adoption, disclosure, and fallback behavior (`DAG-D2`, `DAG-D6`).
  - **c3:** Wire Region B after the serial approval/workspace-lock gate with peers for `launch.fork_builds`, `launch.resolve_jail_prefix`, `launch.probe_store_prune -> launch.resolve_mise_store`, and `launch.plan_store_packages -> launch.auto_load_image`; run housekeeping/venv refresh and all commit mutations only after Region B succeeds (`DAG-D2`, `DAG-D7`).
  - **c4:** Retire `startImagePrewarm`/`stopImagePrewarm`, the inline `miseDone` handoff, and obsolete prewarm identity/callback state across production code and the scoped tests. Region B's DAG context is the sole owner of their work and first-SIGINT cancellation exits `130` after draining children (`DAG-D4`).
  - **c5:** Preserve the exact eight existing span names `launch.probe.config`, `launch.probe.runtime`, `launch.refresh_configured_packs`, `launch.fork_builds`, `launch.resolve_jail_prefix`, `launch.probe_store_prune`, `launch.resolve_mise_store`, and `launch.auto_load_image`; preserve the additional fresh-launch gap spans, and add explicit parent/lane metadata so concurrent siblings do not mis-nest (`DAG-D6`).
  - **c6:** Route the "Checking fetched packs for updates" line, image-load updates, fork-build `progress.Panel`, and peer Region B rows through the shared `progressCoordinator`; flush persistent disclosures/refusals in canonical order with TTY redraws and concise non-TTY milestones (`DAG-D5`).
  - **c7:** Keep the Region B lock partial order: workspace/PF-D17 before the process-local image memo, then image-load lock above independent housekeeping and image-copy leaves, with housekeeping released before image copy; never mutate shared `Options` from workers (`DAG-D7`).

### Task s3: Pin live Region A/B concurrency, failure ordering, and cancellation

- **After:** s2
- **Seat:** test-write
- **Waits on questions:** none
- **Scope:** `internal/cli/run/startupdag_launch_test.go`, `internal/cli/run/hostgapspans_test.go`, `internal/cli/run/packprep_concurrent_test.go`, `internal/cli/run/sealnarrowing_test.go`, `internal/cli/run/warmattachfastpath_test.go`
- **Verify:** `go test -race -timeout 120s ./internal/cli/run -run 'TestStartupDAG|TestWarmAttachFastPath|TestRunPhase1AndPreLockSpansWithoutDuplicates|TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases|TestFreshLaunchOverlapsAutoLoadImageAndMiseStore|TestFreshLaunchHostGapSpans|TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing|TestRunPreservesPerfSpansWithConcurrentPackPrep'`
- **Criteria:**
  - **c1:** Add `TestStartupDAG...` call-site tests in `startupdag_launch_test.go` using channel barriers to prove Region A's independent probe chains overlap while `refreshPacks` remains behind early approval and warm attach (`DAG-D2`, [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).
  - **c2:** Add `TestStartupDAG...` channel-barrier tests proving Region B overlaps fork builds, jail-prefix resolution, image load, and mise-store resolution, and that no commit action runs before every node succeeds (`DAG-D2`, `DAG-D3`).
  - **c3:** Pin canonical precedence for concurrent Region A/B failures and buffered disclosure/warning order; include a peer failure while live progress or a fork-build panel is active (`DAG-D3`, `DAG-D5`).
  - **c4:** Add `TestStartupDAG...` SIGINT tests proving immediate sibling cancellation, exit `130`, wait-for-exit cleanup, and no orphan goroutine or child process in either region (`DAG-D4`).
  - **c5:** Extend existing span, narrowed-seal, and warm-attach pins as needed so every expected span has one interval with correct parent/lane attribution, while skipped phases are absent and all `TestWarmAttachFastPath` variants retain no-refresh/no-staging, disclosure, skew-refusal, fallback, and non-jail behavior (`DAG-D6`).

### Task s4: Join the slices, remove stale scaffolding, and verify the hand-off

- **After:** s2, s3
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** `internal/cli/run/`, `docs/design/concurrent-startup-dag-plan.md`
- **Verify:** `go test -race -timeout 120s ./internal/cli/run -run 'TestStartupDAG|TestEarlyAttach|TestTheEarlyAttachGateTakesTheProjectLockFirst|TestAnEarlyAttachSkipsTheEarlyConfigApproval|TestWarmAttachFastPath|TestTheSlot|TestTheImageIdentity|TestALaunchs|TestInterrupted|TestRunPhase1AndPreLockSpansWithoutDuplicates|TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases|TestFreshLaunchOverlapsAutoLoadImageAndMiseStore|TestFreshLaunchHostGapSpans|TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing|TestRunPreservesPerfSpansWithConcurrentPackPrep|TestMappedLaunchUsesResourceGroupPlanBeforePrewarm|TestARememberedImageIsRecordedUnderTheHousekeepingLock'`
- **Criteria:**
  - **c1:** `rg -n 'prewarmImage|stopImagePrewarm|startImagePrewarm|miseDone' internal/cli/run` returns no matches; `imageprewarm.go` and `imageprewarm_test.go` are either deleted or contain no production/test references to the retired mechanism.
  - **c2:** The combined targeted race command above passes, including all `TestStartupDAG`, `TestWarmAttachFastPath`, prewarm-retirement/build-slot, image-identity, and interrupted-cancellation tests.
  - **c3:** `git diff --check` passes, and `tillr-item sync --check-plan docs/design/concurrent-startup-dag-plan.md --root . --json` reports no plan findings.
  - **c4:** The final diff contains only files needed for the four tasks, has no generated output or unrelated formatting, and changes no public config keys, CLI flags, or perf-log formats.

## Dependency and delivery order

1. Complete s1 without redesigning the accepted engine.
2. Complete s2 in one build run, as the design's three slices in order: Region A, then Region B and ad-hoc retirement, then perf attribution. Keep the package compiling after each slice.
3. Complete s3 against the real call sites, using channel barriers and the settled serial fast paths as negative controls.
4. Complete s4 with the combined command before committing. Use the landing gate for any broader suite; do not expand this plan to unrelated trunk failures.
