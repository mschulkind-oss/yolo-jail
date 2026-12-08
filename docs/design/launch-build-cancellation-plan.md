---
title: "Launch build cancellation: build hand-off"
date: 2026-12-08
tags: [plan, signals, interrupts, builds, launch, capture]
summary: "Tree-grounded implementation hand-off for immediate Ctrl-C cancellation of launch program/extension builds and wait loops across internal/cli/run, internal/cli, and internal/capture."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t4 in order (InterruptScope escalation & build-slot exit 130, context-aware build wait loops, sealed build-container teardown, and capture-run signal context + event-driven regression tests)"
depends-on:
  - launch-build-cancellation.md
---

# Launch build cancellation: build hand-off

**Written against:** `d4170e8d18`, 2026-12-08. Planning only; no runtime code changed by this document. **Design:** [launch-build-cancellation.md](launch-build-cancellation.md) (`BC-D1`–`BC-D6`, designer decisions from 2026-12-08 reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an overtaken plan. Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, someone else's file is dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `internal/cli/run/interruptscope.go`, `internal/cli/run/interruptscope_scope_test.go`, `internal/cli/run/patchedfork_test.go` | Add immediate `onInterrupt` hook and second-`SIGINT` (and second-signal) escalation that disarms the scope and reraises to the enclosing arm (`BC-D1`). |
| `internal/cli/run/buildslot.go`, `internal/cli/run/buildslot_test.go`, `internal/cli/run/run.go` | Pure cancellation outcome check (`buildSlotCancellationOutcome`); return explicit interrupted exit status (`130`) from `runForkBuildSlotAndRefusals` (both container and `macos-user` call sites) when any interrupted key lacks a serving good build or `--update` is set, stopping `imageprewarm` and printing a clear cancellation message; preserve `PF-D25` when every interrupted key has a serving good build (`BC-D2`). |
| `internal/cli/buildpool.go`, `internal/cli/buildpool_test.go` | Update live progress line immediately via `onInterrupt` (`"Cancelling in-flight builds…"`), short-circuit unstarted items on `ctx.Err() != nil`, and skip `registerForkPreparation` / `registerTreePreparation` when `act.Interrupted()` (`BC-D1`, `BC-D2`, `BC-D3`). |
| `internal/cli/forkbuild.go`, `internal/cli/packtreebuild.go` | Pass `mode.sourceCheckoutCtx = ctx` in `buildPlainForkForLaunch`; thread `ctx` into `probeForkBuildContainer`, `awaitForkBuildContainerGone`, `stagePackTreeSource`, `copySourceTreeSkipping`, and `forkReplayIntoSource` (`BC-D3`). |
| `internal/cli/forkbuildchild.go`, `internal/cli/forkbuildchild_cancel_linux_test.go`, `internal/cli/run/run.go`, `internal/cli/run/sessionhangup.go` | Sealed-jail post-ready teardown (`opts.Sealed && opts.NeverAttach`) actively stops/removes the single-session build container; parent `runCaptureChild` runs a bounded (`5s`) container-stop fallback on forced termination while preserving `retainUnlessNothingDispatched` (`BC-D4`). |
| `internal/cli/capture.go`, `internal/capture/inner.go`, `internal/capture/supervisor_linux.go`, `internal/capture/supervisor_linux_test.go` | Bind `SIGINT`/`SIGTERM`/`SIGHUP` via `signal.NotifyContext` to `capture.Options.Context` in `runCaptureRun`; verify immediate descendant kill and no partial manifest on signal cancellation (`BC-D5`). |

## Reuse and engineering choices

- **Reuse `launchArms` and `reraiseSignal` (`internal/cli/run/armstack.go`, `interruptscope.go`):** Keep all signal routing on the existing `launchArms` stack. `reraiseSignal` is already a testable package var; second-signal escalation uses the exact same `a.disarm()` + `reraiseSignal(sig)` handoff so `launchGuard` (containers) or `ArmTerminalRestore` (`macos-user`) runs its full teardown and exits `128+sig`.
- **Reuse `run.Options.stopImagePrewarm()` (`internal/cli/run/imageprewarm.go`):** Already idempotent and deferred in `Run`, and calling it explicitly on build-slot cancellation guarantees no `nix eval`/`nix build` lingers while exiting `130`.
- **Reuse `stagingJailName(staging)` and `readForkBuildRuntime(staging)` (`internal/cli/forkbuild.go`):** Parent fallback container stop in `runCaptureChild` already has the exact recorded runtime and container name on disk (`writeForkBuildRuntime`); never guess the container name from the current setup.
- **Keep `probeForkBuildContainer` / `stopForkBuildContainer` as testable package vars:** Matches existing test seams in `internal/cli/forkbuild_test.go` and `forkbuildchild_cancel_linux_test.go` so unit tests verify cancellation and container stop without requiring a real podman daemon.
- **No new `cmd/` binary and no `go.mod` change:** All work stays inside existing packages (`internal/cli/run`, `internal/cli`, `internal/capture`).

## Traps and gates common to every implementation task

- **Preserve `PF-D25` / `PF-D57` / `PF-D80` tests:** Existing tests (`TestTheInterruptScopeEndsItsWorkNotTheLaunch`, `TestAnActInterruptRemembersTheCtrlCThatEndedOneScope`, `patchedactinterrupt_test.go`) verify that Ctrl-C on an optional patched advance with a serving good build continues the launch. Only cancel the launch with `130` when `--update` is set or at least one interrupted key has no serving build (or on second `SIGINT`).
- **Event-driven tests only:** Never use sleeps or elapsed-time bounds as pass conditions. Synchronize on readiness channels/pipes, injected signal hooks, and closed contexts; use timeouts only as generous failure guards against hangs.
- **Temp-dir hygiene:** Every test runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()`, `testtmp.ChildEnv(...)` for custom child environments, and `EvalSymlinks(t.TempDir())` where code resolves symlinks (macOS `/var` → `/private/var`).
- **No `t.Parallel()` in `integration/`, and watch nested-jail blindness:** Real rootless podman container stop behavior cannot be fully proven in a nested `--userns=host` jail alone; unit tests pin all production call sites and process-group/container-stop seams, and nested smoke verifies the live `just build-dev-bundle` launcher from a throwaway workspace.
- **Gates per task:** Write red-first caller-driven tests before fixing; run targeted `go test -short -timeout 120s`; run `just format`; run `just build-dev-bundle` + throwaway nested smoke before landing; leave full `just check-ci` to the landing gate.

## Tasks

### Task t1: Two-tier `InterruptScope` escalation and required-build launch cancellation (`130`)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/cli/run/interruptscope.go`, `internal/cli/run/interruptscope_scope_test.go`, `internal/cli/run/patchedfork_test.go`, `internal/cli/run/buildslot.go`, `internal/cli/run/buildslot_test.go`, `internal/cli/run/run.go`, `internal/cli/buildpool.go`, `internal/cli/buildpool_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli/run ./internal/cli`
- **Criteria:**
  - **c1:** First `SIGINT` inside `InterruptScope` immediately cancels `ctx` and invokes an optional immediate-feedback hook (updating `buildPool`'s live progress line to `"Cancelling in-flight builds…"`).
  - **c2:** A second `SIGINT` arriving while `fn(ctx)` is still unwinding immediately disarms `InterruptScope` and reraises `SIGINT` to the enclosing arm (`reraiseSignal`), never swallowing repeat Ctrl-C.
  - **c3:** `runBuildSlot` skips `registerForkPreparation` and `registerTreePreparation` when `act.Interrupted()` is true.
  - **c4:** `runForkBuildSlotAndRefusals` evaluates the pure cancellation outcome: when `act.Interrupted()` is true and either `--update` is set or any planned key lacks a serving delivery, it stops `imageprewarm`, prints a clear cancellation message naming the interrupted build(s) and `yolo` retry, and causes both container and `macos-user` `Run` paths to exit `130` (never falling through to `refuseMissingBuilds` exit `1` or jail boot); when every interrupted key has a serving good build (and `--update` is false), `PF-D25` continues to hold.
  - **c5:** Event-driven red-first unit tests pin second-`SIGINT` escalation, skipped post-pool registration, exit-`130` cancellation for an interrupted pack-tree program, and `PF-D25` preservation for a served advance.

- **Settled, do not re-open:** `BC-D1`, `BC-D2`, `PF-D25`, `PF-D57`, `PF-D80`.
- **Tests first:** Add red-first tests in `internal/cli/run/interruptscope_scope_test.go`, `internal/cli/run/buildslot_test.go`, and `internal/cli/buildpool_test.go` driving a blocked `fn(ctx)` with two `SIGINT`s, an interrupted pack-tree build returning `130` without `refuseMissingBuilds`, an interrupted served advance continuing under `PF-D25`, and `runBuildSlot` skipping scheduler registration on interrupt.
- **Change:** Extend `InterruptScope` / `ActInterrupt` with immediate callback and second-signal escalation; add pure `buildSlotCancellationOutcome` in `buildslot.go` and propagate exit `130` in `run.go` (container and `macos-user`); guard `registerForkPreparation` / `registerTreePreparation` and update progress line on interrupt in `buildpool.go`.
- **Fence:** Do not modify container teardown or `internal/capture` in this task.
- **Commit:** `fix(run): escalate repeat SIGINT and exit 130 on interrupted required builds`

### Task t2: Context-aware cancellation across all `buildFork` and `buildPool` wait loops

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/cli/forkbuild.go`, `internal/cli/packtreebuild.go`, `internal/cli/buildpool.go`, `internal/cli/forkbuild_test.go`, `internal/cli/buildpool_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli`
- **Criteria:**
  - **c1:** `buildPlainForkForLaunch` sets `mode.sourceCheckoutCtx = ctx` so `checkOutForkSourceWithPolicy` cancels `git fetch`, `git checkout`, and mirror-lock waits immediately on `ctx.Done()`.
  - **c2:** `probeForkBuildContainer` and `awaitForkBuildContainerGone` accept `ctx` and abort immediately when `ctx.Done()` closes instead of sleeping or waiting out `forkBuildGoneWait` (`30s`) / `forkBuildProbeTimeout` (`30s`).
  - **c3:** `stagePackTreeSource`, `copySourceTreeSkipping`, and `forkReplayIntoSource` observe `ctx.Err()` and abort promptly on cancellation.
  - **c4:** Event-driven unit tests prove a cancelled `ctx` aborts `awaitForkBuildContainerGone` and `buildPlainForkForLaunch` source checkout promptly without waiting for timeouts.

- **Settled, do not re-open:** `BC-D3`.
- **Tests first:** Add red-first tests in `internal/cli/forkbuild_test.go` where `probeForkBuildContainer` reports the container present and `ctx` is cancelled mid-poll (asserting immediate return `false`), and where `buildPlainForkForLaunch` cancels a blocked `forkCheckout` / `forkFetchCommit` via `ctx`.
- **Change:** Thread `ctx` through `buildPlainForkForLaunch`, `buildForkUnderLock`, `forkBuildWorkspaceReclaimable`, `awaitForkBuildContainerGone`, `probeForkBuildContainer`, `stagePackTreeSource`, `copySourceTreeSkipping`, and `forkReplayIntoSource`.
- **Fence:** Keep `probeForkBuildContainer` seam backward-compatible or update all test stubs cleanly; do not change container teardown semantics yet.
- **Commit:** `fix(cli): honor build context cancellation in fork checkout and container wait loops`

### Task t3: Clean sealed build-container teardown on child and parent sides

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/cli/run/run.go`, `internal/cli/run/sessionhangup.go`, `internal/cli/forkbuildchild.go`, `internal/cli/forkbuildchild_cancel_linux_test.go`, `internal/cli/run/jailmain_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli/run ./internal/cli`
- **Criteria:**
  - **c1:** Inside a sealed single-session build jail (`opts.Sealed && opts.NeverAttach`), post-ready signal teardown hangs up the build session, kills the exec client, and actively stops/removes the build container within a tight bound (`3s`) instead of leaving it to asynchronous keeper drain.
  - **c2:** In parent `runCaptureChild`, when `ctx.Done()` or `bound` fires and `readForkBuildRuntime(staging)` records a container runtime (`podman` or `container`), a bounded fallback container stop (`5s`, injectable `stopForkBuildContainer` seam) stops/removes `stagingJailName(staging)` after child termination so no orphan build container survives a `SIGKILL`ed child.
  - **c3:** `retainUnlessNothingDispatched` conservatism is preserved: if container stop fails or the container is not confirmed absent, the staging workspace remains retained.
  - **c4:** Event-driven tests in `internal/cli/forkbuildchild_cancel_linux_test.go` and `internal/cli/run/` pin both the sealed-jail teardown call site and the parent fallback container stop on forced cancellation.

- **Settled, do not re-open:** `BC-D4`.
- **Tests first:** Add red-first tests pinning (a) sealed-jail post-ready signal arm calls container stop/remove (failing if `run.go` reverts to `attachTeardown`), and (b) `runCaptureChild` invokes `stopForkBuildContainer` with the recorded runtime and `stagingJailName` when `ctx` cancels a child that ignores `SIGINT`.
- **Change:** Add sealed-jail teardown helper in `internal/cli/run/` wired at `run.go:3162` when `o.Sealed && o.NeverAttach`; add bounded `stopForkBuildContainer` fallback in `internal/cli/forkbuildchild.go`.
- **Fence:** Never change multi-session `attachTeardown` behavior for ordinary user jails.
- **Commit:** `fix(cli): stop sealed build containers cleanly on build cancellation`

### Task t4: Signal-aware `capture-run` context and end-to-end cancellation regression tests

- **Seat:** build
- **After:** t3
- **Waits on questions:** none
- **Scope:** `internal/cli/capture.go`, `internal/cli/capture_test.go`, `internal/capture/inner.go`, `internal/capture/supervisor_linux.go`, `internal/capture/supervisor_linux_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/capture ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** `runCaptureRun` (`internal/cli/capture.go`) wires `signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)` into `capture.Options.Context`.
  - **c2:** Signalling `yolo internal capture-run` with `SIGINT` or `SIGTERM` while a build command or Linux subreaper-supervised installer is running kills the build's process group / escaped descendants promptly, exits non-zero, and writes no manifest.
  - **c3:** Event-driven regression tests in `internal/cli/capture_test.go` and `internal/capture/supervisor_linux_test.go` prove prompt signal cancellation and descendant cleanup, and a throwaway-workspace smoke run of `just build-dev-bundle` passes cleanly.

- **Settled, do not re-open:** `BC-D5`, `BC-D6`.
- **Tests first:** Add red-first subprocess tests in `internal/cli/capture_test.go` starting `yolo internal capture-run` with a build script that spawns a descendant `sleep`, sending `SIGINT`/`SIGTERM` once the descendant is ready (synchronized via pipe/file, no sleep pass condition), and asserting prompt exit, dead descendant, and absent manifest.
- **Change:** Wire `signal.NotifyContext` in `internal/cli/capture.go` into `capture.Options.Context`; verify `internal/capture/inner.go` and `supervisor_linux.go` cancellation paths return promptly without writing partial manifests.
- **Fence:** Do not alter capture manifest format, surface doors, or Landlock confinement rules.
- **Commit:** `fix(capture): cancel capture-run and installer descendants on SIGINT/SIGTERM`
