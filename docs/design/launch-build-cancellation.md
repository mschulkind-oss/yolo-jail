---
title: "Immediate Ctrl-C cancellation of launch program/extension builds and wait loops"
date: 2026-12-08
tags: [signals, interrupts, builds, launch, capture, design]
summary: "Ensure SIGINT/SIGTERM during launch program/extension builds cancels every wait loop immediately, stops in-flight build containers cleanly, supports second-Ctrl-C escalation instead of swallowing interrupts, and exits promptly with status 130 and a clear cancellation message when any required build is interrupted."
status: accepted
stage: DECIDED
next: "Execute Tasks t1–t4 in docs/design/launch-build-cancellation-plan.md (InterruptScope escalation & required-build exit 130, context-aware build wait loops, sealed build-container teardown, and capture-run signal context with event-driven regression tests)"
---

# Immediate Ctrl-C cancellation of launch program/extension builds and wait loops

**Status:** 2026-12-08 (audited against `d4170e8d18`). Nothing built. Decisions [BC-D1](#BC-D1)–[BC-D6](#BC-D6) are designer decisions (2026-12-08, reversible by the owner) grounded in the live hang report (`yolo --timing` stuck at `Waiting for this launch's builds… building program mschulkind-oss/flapboard/flapboard`, 4 of 8 done, where Ctrl-C could not interrupt the process) and standing rulings [`PF-D25`](../reference/patched-forks.md#PF-D25), [`PF-D57`](../reference/patched-forks.md#PF-D57), [`PF-D80`](../reference/patched-forks.md#PF-D80), and [`JL-D75`](../reference/jail-keeper.md#JL-D75).

> **In short.** Pressing Ctrl-C during `Waiting for this launch's builds…` must immediately cancel every in-flight build and wait loop, stop any spawned build containers cleanly, and exit promptly with status `130` whenever a required build is interrupted — never silently swallow repeat Ctrl-C or strand orphan build containers.

**Why it matters.** Today a launch blocked in a context-blind wait or a slow build-container teardown swallows every `SIGINT` after the first, shows no cancellation feedback, leaves podman build containers running behind a `Setsid` keeper, and either hangs or falls through to a `missing builds` refusal (exit `1`) instead of an immediate user cancellation (`130`).

**The shape.** Two-tier `InterruptScope` escalation (`BC-D1`), required-vs-served cancellation exit in `runForkBuildSlotAndRefusals` (`BC-D2`), end-to-end `context.Context` plumbing through every build wait loop (`BC-D3`), sealed-jail container teardown on both child and parent sides (`BC-D4`), and signal-driven context inside `yolo internal capture-run` (`BC-D5`).

**Cost.** Adds bounded fallback container stop on forced child termination and a small sealed-jail teardown path; preserves `PF-D25`'s "Ctrl-C skips an optional update when a good build already serves" rule only when every interrupted key has a serving build.

**Start at [§1. Root-cause audit](#1-root-cause-audit)** — the five concrete defects found in the current tree.

**Needs your ruling:** None. Every decision is settled ([Decision Ledger](#decision-ledger)); [BC-D1](#BC-D1)–[BC-D6](#BC-D6) are designer decisions that the owner may overturn.

**Reads with:** [`launch-build-cancellation-plan.md`](launch-build-cancellation-plan.md) (the tree-grounded companion build plan), [`patched-forks.md`](../reference/patched-forks.md#PF-D25) (`PF-D25`, `PF-D57`, `PF-D80`), [`jail-keeper.md`](../reference/jail-keeper.md#JL-D75) (`JL-D75`), [`provisioning-interrupt.md`](provisioning-interrupt.md) (sibling interrupt UX design for in-jail provisioning).

---

## 1. Root-cause audit

Audited at `d4170e8d18` across `internal/cli/run`, `internal/cli`, and `internal/capture`:

1. **`InterruptScope` swallows repeat `SIGINT` forever (`internal/cli/run/interruptscope.go:13, 32-50`).**
   `buildPool.run()` runs under `run.InterruptScope`, which pushes `armInterruptScope` onto `launchArms` (`armstack.go`). On `SIGINT`, it calls `cancel()` on the scope's context and explicitly ignores every subsequent signal (*"A second signal changes nothing"*). It prints no immediate feedback while waiting for `fn(ctx)` to return, and never reraises `SIGINT` to the enclosing arm (`launchGuard` on containers, `ArmTerminalRestore` on `macos-user`). If any goroutine inside `buildPool` blocks in a wait that does not observe `ctx.Done()`, the process is completely uninterruptible by Ctrl-C.
2. **Context-blind wait loops inside `buildPool` and `buildFork` (`internal/cli/forkbuild.go`, `internal/cli/buildpool.go`, `internal/cli/packtreebuild.go`).**
   - `buildPlainForkForLaunch` (`forkbuild.go:1357`) calls `buildFork` without setting `mode.sourceCheckoutCtx = ctx`, so `checkOutForkSource` (`forkbuild.go:1076, 1542`) constructs `packsrc.Store` with `Ctx: nil` — blocking in `git fetch`, `git checkout`, or mirror `pidlock` waits with zero cancellation.
   - `probeForkBuildContainer` (`forkbuild.go:965`) and `awaitForkBuildContainerGone` (`forkbuild.go:219-230`) accept no `context.Context`: `awaitForkBuildContainerGone` loops `time.Sleep(250ms)` for up to `forkBuildGoneWait` (`30s`) calling a `30s`-timeout runtime probe even after `ctx` is cancelled.
   - `stagePackTreeSource` (`packtreebuild.go:86`) and `copySourceTreeSkipping` (`forkbuild.go:1620`) do not check `ctx.Err()` across directory/file walks.
   - `runBuildSlot` (`buildpool.go:559, 567`) unconditionally runs `registerForkPreparation` and `registerTreePreparation` after `pool.run()` returns, without checking `act.Interrupted()` — risking a fresh lock wait on `state.lock` after the user already pressed Ctrl-C.
3. **Orphan podman build containers on cancellation (`internal/cli/forkbuildchild.go`, `internal/cli/run/run.go`, `internal/cli/run/sessionhangup.go`).**
   - `runCaptureChild` (`forkbuildchild.go:195`) spawns `yolo internal fork-build-jail` in its own process group (`Setpgid: true`). Inside that child, `run.Run` spawns `jail-keeper` with `Setsid: true` (`keeperspawn.go:95`) and `podman exec` with `Setpgid: true` (`jailmain.go:164`) — both **outside** `-cmd.Process.Pid`.
   - Once the build container crosses `ready`, `run.go:3162` retargets the child's signal arm to `o.attachTeardown(rt, cname, sessionID)`, which only hangs up the exec session and explicitly never stops the container (`sessionhangup.go:84`).
   - If the child takes longer than `forkBuildChildGrace` (`5s`), `runCaptureChild` sends `SIGKILL` to `-cmd.Process.Pid` (`forkbuildchild.go:249`). Neither `jail-keeper` nor `podman exec` is in that group, so the podman build container can keep compiling in the background while `retainUnlessNothingDispatched` retains the staging workspace and blocks the next launch.
4. **No signal-driven context inside `yolo internal capture-run` (`internal/cli/capture.go:98`, `internal/capture/inner.go`, `internal/capture/supervisor_linux.go`).**
   - `runCaptureRun` calls `capture.Run(capture.Options{...})` with `Context: nil` (defaulting to `context.Background()`). When `hangUpAttachSession` sends `SIGHUP`/`SIGTERM` to `capture-run` inside the build container, the driver exits without running `cmd.Cancel` or `endProcessGroup` (leaving the build command's own `Setpgid` process group alive until container stop) and without gracefully closing the Linux subreaper's `lifetimeW` pipe (`supervisor_linux.go:188`).
5. **Interrupted required builds fall through to exit `1` or continue launching (`internal/cli/run/buildslot.go:115-130`).**
   - When Ctrl-C interrupts a required build with no serving good build (such as a pack-tree program `program mschulkind-oss/flapboard/flapboard`, an uncached plain fork, a first-time patched build, or `--update`), `runForkBuildSlotAndRefusals` treats the result like a build failure (`refuseMissingBuilds` / `refuseFreshPreparation`, exit `1`) or continues into image load and jail boot (for a plain fork), instead of treating it as a clean Ctrl-C cancellation (`130`).

---

## 2. Architecture and behavior contract

### 2.1 Pure decision vs. effectful shell

- **Pure decision (`buildSlotCancellationOutcome` in `internal/cli/run/buildslot.go`):** given `(actInterrupted bool, freshUpdate bool, forkDeliveries, treeDeliveries, requiredKeys)`, decide whether the interrupted slot may proceed on serving good builds (`PF-D25`) or must cancel the launch (`exit 130`) naming the interrupted build labels.
- **Effectful shell:**
  - `InterruptScope` (`internal/cli/run/interruptscope.go`) manages the innermost signal arm, immediate cancellation callback, and second-signal escalation.
  - `buildPool` (`internal/cli/buildpool.go`) propagates `ctx` to every key, updates the live progress line immediately on cancellation, and skips post-pool registration when interrupted.
  - `runCaptureChild` (`internal/cli/forkbuildchild.go`) and sealed-jail teardown (`internal/cli/run/`) stop the child process group and its single-session build container cleanly within bounded time.
  - `runCaptureRun` (`internal/cli/capture.go`) and `internal/capture` bind `SIGINT`/`SIGTERM`/`SIGHUP` to `capture.Options.Context` so in-container build descendants die immediately.

### 2.2 Two-tier `InterruptScope` escalation (`BC-D1`)

- **First `SIGINT`:**
  1. Immediately cancels the scope's `ctx`.
  2. Fires an optional `onInterrupt(sig os.Signal)` callback synchronously on the signal handler goroutine (non-blocking — e.g. updating `buildPool`'s progress line to `"Cancelling in-flight builds…"` so the terminal acknowledges Ctrl-C at once).
  3. Lets `fn(ctx)` unwind cleanly (stopping build children, killing containers, flushing completed results).
- **Second `SIGINT` while `fn(ctx)` is still unwinding (or any `SIGHUP`/`SIGTERM` followed by a second signal):**
  1. Disarms `armInterruptScope` immediately and reraises the signal to the enclosing arm (`launchGuard` on container launches, `ArmTerminalRestore` on `macos-user`), terminating the process promptly at `128+sig` with terminal restore and launch-guard cleanup instead of hanging forever.
- **`SIGHUP` / `SIGTERM`:** cancels `ctx` on arrival; once `fn(ctx)` returns (or immediately on a second signal), disarms and reraises to the enclosing arm, preserving existing hangup/termination semantics.

### 2.3 Required-build cancellation vs. `PF-D25` optional advance skip (`BC-D2`)

- **Post-pool registration skipped on interrupt:** when `act.Interrupted()` is true, `runBuildSlot` skips `registerForkPreparation` and `registerTreePreparation` completely.
- **Launch cancellation rule in `runForkBuildSlotAndRefusals`:**
  - When `o.actInterrupt().Interrupted()` is true:
    - If `--update` (`o.Update`) is set, OR **any** key planned for the slot ended without a serving delivery (`Key == ""` for a fork/pack-tree program; `Dir == ""` for a required tree extension without fallback):
      1. Stop any in-flight image prewarm (`o.stopImagePrewarm()`).
      2. Print one clear, actionable cancellation line to `o.Stderr` naming the interrupted build(s) and the next step (e.g. `Cancelled launch builds (<labels>). Completed builds were kept; run yolo again to retry.`).
      3. Return an explicit interrupted status (`130`, `128 + int(syscall.SIGINT)`) to `Run` (both container and `macos-user` arms) so `Run` releases its launch lock, runs deferred cleanup and terminal restore, and exits `130` — never printing `refuseMissingBuilds` (exit `1`) and never continuing to `resolveJailPrefix` / `autoLoadImage` / jail boot.
    - If **every** planned key has a serving good build (and `--update` is not set): preserve [`PF-D25`](../reference/patched-forks.md#PF-D25) / [`PF-D57`](../reference/patched-forks.md#PF-D57) / [`PF-D80`](../reference/patched-forks.md#PF-D80) — the launch continues on the serving good builds.
- **Already-completed builds preserved:** if 4 of 8 builds finished and were admitted into the capture store before Ctrl-C, those 4 entries remain intact and are reused immediately on the next `yolo` run. Unstarted queued builds never start.

### 2.4 Context-aware wait loops (`BC-D3`)

Every blocking helper reachable from `buildPool` takes and observes `ctx`:

| Helper | Current behavior | Required behavior |
| :--- | :--- | :--- |
| `buildPlainForkForLaunch` → `buildFork` | `mode.sourceCheckoutCtx` unset (`nil`) | Set `mode.sourceCheckoutCtx = ctx` so `checkOutForkSourceWithPolicy` cancels `git fetch`, `git checkout`, and mirror-lock waits immediately. |
| `probeForkBuildContainer` | Fixed `30s` timeout, no `ctx` | Accept `ctx` and derive bounded timeout from `ctx` (`context.WithTimeout(ctx, forkBuildProbeTimeout)`). |
| `awaitForkBuildContainerGone` | `time.Sleep(250ms)` loop up to `30s`, no `ctx` | Accept `ctx`; `select` on `<-ctx.Done()` between polls and return `false` immediately on cancellation. |
| `stagePackTreeSource` / `copySourceTreeSkipping` | Unchecked file walk | Check `ctx.Err()` per entry so large pack-tree copies abort immediately. |
| `forkReplayIntoSource` | Uses `mode.packs` (may lack `Ctx`) | Ensure `mode.packs.Ctx` is bound to `ctx` before replay. |
| `buildPool.runUnder` | Spawns goroutines for all items | Short-circuit unstarted items when `ctx.Err() != nil`; update progress line immediately on `onInterrupt`. |

### 2.5 Sealed build-jail and container teardown (`BC-D4`)

A `fork-build-jail` child always runs with `opts.Sealed == true && opts.NeverAttach == true`: it is a single-session, throwaway build container that no other session can ever attach to.

1. **In-child sealed teardown (`internal/cli/run`):**
   - When `opts.Sealed && opts.NeverAttach` is true and the container has crossed `ready`, `run.go` retargets the child's signal arm to a **sealed-jail teardown** instead of multi-session `attachTeardown`:
     - Hangs up the build session (`hangUpAttachSession`, bounded at `2s`).
     - Terminates the exec client (`h.Terminate()`).
     - Actively stops/removes the single-session container (`stopContainer` / `<rt> rm -f <cname>` with a `3s` bound) so the build container dies synchronously instead of waiting for asynchronous keeper drain.
2. **Parent fallback container stop (`internal/cli/forkbuildchild.go`):**
   - When `ctx.Done()` (or `bound`) triggers in `runCaptureChild`:
     1. Send `SIGINT` to `-cmd.Process.Pid` and wait up to `forkBuildChildGrace` (`5s`).
     2. If the child has not exited within `forkBuildChildGrace`, send `SIGKILL` to `-cmd.Process.Pid` and wait for `done` (bounded by `forkBuildChildDrain = 5s`).
     3. Whenever cancellation/timeout occurred and `readForkBuildRuntime(staging)` names a container runtime (`podman` or `container`), invoke a bounded fallback stop (`stopForkBuildContainer`, default `5s` timeout: `<rt> rm -f <cname>` for the recorded `stagingJailName(staging)`) if the container is still present.
     4. Preserve `retainUnlessNothingDispatched`: only allow staging workspace cleanup if the container is confirmed absent; if stop fails or runtime is unreachable, retain the workspace conservatively.

### 2.6 Signal-aware `capture-run` inside the build container (`BC-D5`)

- `runCaptureRun` (`internal/cli/capture.go`) creates `ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)` (with `defer stop()`) and passes `Context: ctx` into `capture.Options`.
- When signalled inside the container:
  - `capture.driver.install` (`internal/capture/inner.go`) cancels the build command's `Setpgid` process group via `cmd.Cancel` (`SIGKILL` to `-pid`) and `endProcessGroup`, killing compiler children immediately.
  - `capture.driver.installArtifacts` (`internal/capture/supervisor_linux.go`) closes `lifetimeW`, triggering `InstallerSupervisorMain`'s subreaper `killSupervisorChildren()` loop bounded by `supervisorCancelWait` (`4s`).
  - No partial manifest or output is written on cancellation.

---

## 3. Edge cases, failure modes, and invariants

- **Empty pool (0 keys):** `buildPool.run()` returns immediately without pushing an `InterruptScope`.
- **Partial completion (e.g. 4 of 8 done):** Completed entries already admitted to the capture store stay valid; in-flight keys are cancelled and never admitted; unstarted keys never acquire a build slot or start a container.
- **Unresponsive container runtime during fallback stop:** Fallback stop times out at `5s`; `retainUnlessNothingDispatched` keeps the staging dir fenced (never deletes an unknown-state workspace), and the launch still exits promptly with `130`.
- **Concurrent `imageprewarm`:** `o.stopImagePrewarm()` cancels the prewarm context and joins its goroutine before `Run` returns `130`, leaving no orphan `nix eval`/`nix build` process.
- **Forbidden behaviors:**
  - Never swallow a second `SIGINT` during `InterruptScope`.
  - Never leave a running podman build container behind after Ctrl-C when the runtime is reachable.
  - Never delete a staging workspace whose build container is not confirmed gone.
  - Never admit partial build output after cancellation.
  - Never run `registerForkPreparation` / `registerTreePreparation` after `act.Interrupted()`.
  - Never print `refuseMissingBuilds` (exit `1`) when the user cancelled a required build with Ctrl-C.

---

## 4. What done looks like

1. Pressing Ctrl-C while `yolo --timing` displays `Waiting for this launch's builds… building program <pack>/<bin>` immediately updates the progress line to show cancellation, cancels all in-flight build contexts and wait loops, stops/kills every in-flight build container cleanly, skips remaining queued builds and post-pool registration, prints a clear cancellation message naming the interrupted build(s) and `yolo` retry, restores the terminal, and exits promptly with status `130`.
2. Pressing Ctrl-C a second time while cancellation is unwinding immediately escalates to the enclosing signal arm and exits `130` — never hanging.
3. Pressing Ctrl-C during an optional patched-fork/extension advance where every interrupted key already has a serving good build (and `--update` is not set) still cancels the advance promptly and proceeds on the serving good builds (`PF-D25`).
4. Event-driven regression tests across `internal/cli/run`, `internal/cli`, and `internal/capture` pin every production call site without sleep-based pass conditions.

---

## Decision Ledger

| ID | Decision | Date | Source / Status |
| :--- | :--- | :--- | :--- |
| <a id="BC-D1"></a>BC-D1 | **Two-tier `InterruptScope` escalation:** first `SIGINT` cancels `ctx` and fires an immediate-status hook; a second `SIGINT` while unwinding immediately disarms the scope and reraises to the enclosing arm (`launchGuard` / `ArmTerminalRestore`) so repeat Ctrl-C is never swallowed. | 2026-12-08 | *Designer decision (reversible by the owner)* |
| <a id="BC-D2"></a>BC-D2 | **Cancel the launch (`130`) when any interrupted build lacks a serving good build (or `--update` is set); preserve `PF-D25` only when every interrupted key has a serving good build:** skip post-pool scheduler registration on interrupt, stop `imageprewarm`, print a clear cancellation message, and exit `130` instead of falling through to `refuseMissingBuilds` (`1`) or continuing without the program. | 2026-12-08 | *Designer decision (reversible by the owner; preserves [`PF-D25`](../reference/patched-forks.md#PF-D25) where applicable; reversible to unconditional launch cancel on first Ctrl-C by flipping one predicate)* |
| <a id="BC-D3"></a>BC-D3 | **End-to-end `context.Context` plumbing through every build wait loop:** `buildPlainForkForLaunch` sets `mode.sourceCheckoutCtx = ctx`; `probeForkBuildContainer`, `awaitForkBuildContainerGone`, `stagePackTreeSource`, `copySourceTreeSkipping`, and `forkReplayIntoSource` observe `ctx.Done()` immediately. | 2026-12-08 | *Designer decision (reversible by the owner)* |
| <a id="BC-D4"></a>BC-D4 | **Clean, bounded sealed build-container teardown on both sides:** inside `fork-build-jail` (`Sealed && NeverAttach`), post-ready signal teardown actively stops/removes the single-session container; in parent `runCaptureChild`, forced `SIGKILL` fallback issues a bounded (`5s`) container stop for the recorded `stagingJailName` while preserving `retainUnlessNothingDispatched` safety. | 2026-12-08 | *Designer decision (reversible by the owner)* |
| <a id="BC-D5"></a>BC-D5 | **Signal-aware context in `yolo internal capture-run`:** bind `SIGINT`/`SIGTERM`/`SIGHUP` via `signal.NotifyContext` to `capture.Options.Context` so `internal/capture/inner.go` and `supervisor_linux.go` kill compiler descendants immediately and never write a partial manifest. | 2026-12-08 | *Designer decision (reversible by the owner)* |
| <a id="BC-D6"></a>BC-D6 | **Event-driven call-site regression tests:** pin `InterruptScope` escalation, `runForkBuildSlotAndRefusals` `130` vs `PF-D25` routing, context-cancelled wait loops, build-container stop fallback, and `capture-run` signal cancellation with zero sleep-based pass conditions. | 2026-12-08 | *Designer decision (reversible by the owner)* |
