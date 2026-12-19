---
title: "Fork preparation check concurrency: build hand-off"
date: 2026-12-08
tags: [plan, performance, patched-forks, concurrency, v0.22]
summary: "Tree-grounded implementation hand-off for unserializing and coalescing concurrent preparation.check calls within a launch: launch-scoped CheckCoalescer, repo-keyed patchBranchFetches, single-mirror fetch decoupling in findCandidates/resolvePatchBranch, and buildPool/advancePool wiring with event-driven tests."
status: accepted
stage: DECIDED
planning-actions: none
next: "None for runtime (tasks t1–t3 landed in 4f23853a3 and 18903f15d); follow-up test gaps: Task t2 c3 CheckPatched-level tests in internal/packsrc and Task t3 runBuildSlot call-site test for buildPool.coalescer"
depends-on:
  - fork-check-concurrency.md
---

# Fork preparation check concurrency: build hand-off

**Status:** 2026-12-19: tasks `t1` (`4f23853a3`) and `t2`–`t3` (`18903f15d`) runtime changes have landed. The hand-off is not closed: Task `t2` `c3`'s five `CheckPatched`-level event-driven tests in `internal/packsrc` and Task `t3`'s `runBuildSlot` call-site test for `buildPool.coalescer` are still owed, so the doc stays open until they land. **Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-08 (Task `t2` reconciled against trunk `18903f15d` on 2026-12-19). **Design:** [fork-check-concurrency.md](fork-check-concurrency.md#5-decision-ledger) (`FCC-D1`–`FCC-D5`, designer decisions reversible by the owner, constrained by owner rulings [LPC-D1](../reference/local-pack-clones.md#LPC-D1) / [LPC-D6](../reference/local-pack-clones.md#LPC-D6) and [PF-D17](../reference/patched-forks.md#66-locks-and-their-order)). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an overtaken plan.

## Map

| Path | Change |
| :--- | :--- |
| `internal/packsrc/checkcoalesce.go` (new) | Launch-scoped `CheckCoalescer` with refcount-aware singleflight for patch-branch and checkout-remote repository fetches `(store.Dir, repo, remoteTracking)`, honoring pool context cancellation, per-waiter context cancellation, and `Store.NoWait` bypass. (Upstream `a.Repo` `fetchStep` stays per-key under `lockStore.lockMirrors([]string{a.Repo}, waiting)`; cross-process upstream coalescing is tracked in [`host-launch-coalescing.md` §2.1](host-launch-coalescing.md#21-host-wide-singleflight-and-short-ttl-coalescing-for-preparationcheck-hlc-d1) `HLC-D1`.) |
| `internal/packsrc/patchbranchcopy.go` | Key fallback `patchBranchFetches` on `(s.Dir, a.Repo, mode.remoteTracking)` instead of including `a.Ref`; bypass `patchBranchFetches` when a `CheckCoalescer` is supplied. |
| `internal/packsrc/patchcheck.go`, `internal/packsrc/patchbranch.go` | Add `Coalescer *CheckCoalescer` to `CheckOptions`; keep upstream `a.Repo` `fetchStep` per-key under `lockStore.lockMirrors([]string{a.Repo}, waiting)`, run patch-branch and checkout-remote fetches under single-mirror locks via `patchBranchFetchWait` with `CheckCoalescer`, and use sorted shared flocks `rlockMirrors` (`syscall.LOCK_SH`) for local read/merge-base operations. |
| `internal/packsrc/checkcoalesce_test.go`, `internal/packsrc/patchcheck_test.go`, `internal/packsrc/sharedpatchrepo_test.go`, `internal/packsrc/patchbranchcheckout_test.go` | Event-driven unit tests for N-branch shared-repo fetch deduplication (checkout + remote + URL), upstream-vs-patch-repo concurrency barrier, per-waiter vs. all-waiter cancellation, fresh-launch probe enforcement (`LPC-D6`), `Store.NoWait` non-blocking behavior, coalesced fetch-error propagation, and repo-keyed `patchBranchFetches`. |
| `internal/cli/buildpool.go`, `internal/cli/treepool.go`, `internal/cli/patchedadvance.go` | Create one `packsrc.NewCheckCoalescer(ctx)` per `buildPool` / `runTreesUnder` (`advancePool`) run (discarded when the pool finishes) and pass it via `CheckOptions.Coalescer` in `advancePatchedFork` / `(*advance).run`. |
| `internal/cli/treedelivery_timing_test.go` (or dedicated `internal/cli/buildpool_coalesce_test.go`) | Production call-site test through `runBuildSlot` pinning that concurrent patched forks/extensions sharing a patch-branch repository execute 1 shared remote fetch, resolve each branch accurately, and emit one `preparation.check` span pair per key. |

## Reuse and engineering choices

- **Reuse `fetchMirror` and `fetchStep` unchanged:** `internal/packsrc/store.go:646-650` already fetches `+refs/heads/*:refs/heads/*`, `+refs/tags/*:refs/tags/*`, and (when `remoteTracking` is true) `+refs/remotes/*:refs/remotes/*`. Coalescing at the repository level requires zero changes to `fetchMirror`'s refspecs or `keepTags` (`PF-D4`) handling.
- **Reuse `gatedProbeGit` pattern:** `internal/packsrc/sharedpatchrepo_test.go:25` already implements a FIFO-gated git shim for deterministic, event-driven concurrency tests with zero sleeps. Extend or mirror that helper to gate `fetch` calls on a shared patch-branch repo and count fetch invocations.
- **Pure separation of singleflight state from git I/O:** Keep `CheckCoalescer` in its own small file (`internal/packsrc/checkcoalesce.go`) taking a `fn func(context.Context) (T, error)` callback so refcount cancellation, waiter unblocking, result reuse, and `NoWait` bypass can be unit-tested directly without git subprocesses in addition to the git-backed tests.
- **Lock ordering invariant (`PF-D17`):** Every mirror lock remains acquired inside `WithCheckRecord` (never before, never reversed). Single-mirror fetches lock only one mirror at a time and release it before acquiring any other mirror lock or calling sorted `rlockMirrors`.

## Traps and gates common to every task

- **Event-driven tests only:** Never use `time.Sleep` or elapsed-time bounds as pass conditions (`AGENTS.md`, 2026-11-06 owner ruling). Use channels, FIFOs, barriers, and fetch-counter files.
- **No cross-launch caching (`LPC-D6`):** Never cache check verdicts across `buildPool` runs or skip fresh-launch probes. `CheckCoalescer` is strictly per-pool and never stored on `Store` or in a global map.
- **Temp-dir hygiene:** Every test runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()` and `EvalSymlinks` where paths are compared after symlink resolution.
- **Call-site pinning:** Every new behavior must have a test that fails if the production wiring in `buildpool.go` / `patchedadvance.go` / `patchcheck.go` is deleted.
- **Targeted verification:** Run `go test -short -timeout 120s ./internal/packsrc ./internal/cli` (and `-race` on the new concurrency tests), `just format`, and nested-jail verification via `just build-dev-bundle` from a throwaway workspace before landing. Leave full `just check-ci` to the landing gate.

## Tasks

### Task t1: Launch-scoped `CheckCoalescer` and repo-keyed `patchBranchFetches`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/packsrc/checkcoalesce.go` (new), `internal/packsrc/checkcoalesce_test.go` (new), `internal/packsrc/patchbranchcopy.go`, `internal/packsrc/patchbranchcheckout_test.go`
- **Verify:** `go test -short -race -timeout 120s -run 'TestCheckCoalescer|TestEachRemoteIsFetchedOncePerCommand' ./internal/packsrc`
- **Criteria:**
  - **c1:** `CheckCoalescer` singleflights in-flight calls by key, reuses completed results for the lifetime of that coalescer instance, unblocks an individual cancelled waiter without cancelling the leader while other waiters remain active, and cancels the leader when all waiters cancel or the coalescer's parent context cancels.
  - **c2:** `patchBranchFetches` keys on `(s.Dir, a.Repo, mode.remoteTracking)` (dropping `a.Ref`) when `Coalescer == nil`, and is bypassed when `Coalescer != nil`.
  - **c3:** Event-driven tests (including `-race`) prove singleflight deduplication, waiter-vs-leader cancellation semantics, and `TestEachRemoteIsFetchedOncePerCommand` passing for two owners naming distinct branches of the same shared remote.

- **Settled, do not re-open:** `FCC-D1`, `FCC-D3`, `FCC-D4`, `LPC-D6`.
- **Tests first:** Add unit tests in `internal/packsrc/checkcoalesce_test.go` (pure barrier-driven singleflight tests) and extend `TestEachRemoteIsFetchedOncePerCommand` in `internal/packsrc/patchbranchcheckout_test.go` with two owners naming distinct patch branches (`patch/a`, `patch/b`) in one shared remote.
- **Change:** Implement `CheckCoalescer` in `internal/packsrc/checkcoalesce.go` and update `patchBranchFetch` in `internal/packsrc/patchbranchcopy.go`.
- **Fence:** Do not modify `findCandidates`, `resolvePatchBranch`, or `internal/cli` in this task.
- **Commit:** `feat(packsrc): add launch-scoped CheckCoalescer and repo-keyed patchBranchFetches`

### Task t2: Decouple single-mirror fetches from cross-mirror read locks in `findCandidates` / `resolvePatchBranch`

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/packsrc/checkcoalesce_test.go`, `internal/packsrc/sharedpatchrepo_test.go`, `internal/packsrc/patchcheck_test.go` (plus `internal/packsrc/patchcheck.go`, `internal/packsrc/patchbranch.go`, `internal/packsrc/patchbranchcopy.go` only if tests expose a defect; runtime already landed in `18903f15d`)
- **Verify:** `go test -short -race -timeout 120s -run 'TestAForkDoesNotWait|TestCheckPatched|TestSharedPatchRepo|TestCheckCoalescer|TestPatchBranchFetch|TestANoWait' ./internal/packsrc`
- **Criteria:**
  - **c1:** `CheckOptions.Coalescer` (`internal/packsrc/patchcheck.go`) is accepted by `CheckPatched` and threaded into `findCandidates` and `resolvePatchBranch` (already landed in `18903f15d`; keep intact).
  - **c2:** `findCandidates` and `resolvePatchBranch` keep upstream `a.Repo` `fetchStep` per-key under its single-mirror lock `lockStore.lockMirrors([]string{a.Repo}, waiting)` (not via `CheckCoalescer`; preserving `PackCheckDeadline` for held upstreams and `LockWaitTimeout` rollback — cross-process upstream coalescing is tracked separately in [`host-launch-coalescing.md` §2.1](host-launch-coalescing.md#21-host-wide-singleflight-and-short-ttl-coalescing-for-preparationcheck-hlc-d1) `HLC-D1`), release the upstream lock before `resolvePatchBranch`, fetch `c.Repo` (`patchBranch.Repo`) and checkout remote `p.url` (when `p != nil && p.remote != ""` in `resolvePatchBranch`, passed as `plan` from `findCandidates`) under each single mirror's lock alone via `patchBranchFetchWait` with `CheckCoalescer` (preserving `Store.NoWait` bypass, `keepTags: true`, and `fb, cancel := b.share()` for checkout remotes — noting that `patchBranchFetchWait` carries `fb.ctx`'s deadline on the uncoalesced path and replaces `fb.ctx` with the coalescer's shared leader context while retaining `fb.d` when coalesced), and acquire sorted shared flocks `rlockMirrors` for local read/merge-base operations only — `rlockMirrors(mirrorsOf(upstream, &c, p), waiting)` in `resolvePatchBranch`, and `rlockMirrors([]string{a.Repo}, waiting)` in `findCandidates` only for the remaining branch walk when a patch branch is present (tags, commits, and unchanged branch results return before re-locking, while the no-patch-branch path retains its original exclusive upstream lock) (already landed in `18903f15d`; keep intact and do not route upstream `a.Repo` through `CheckCoalescer` or revert `rlockMirrors` to exclusive `lockMirrors`).
  - **c3:** Event-driven `CheckPatched`-level tests in `internal/packsrc` (FIFOs/channels/barriers only, never sleeps or elapsed-time bounds) pin all five invariants beyond the existing bare-repo `TestCheckPatchedCoalescesSharedPatchBranchFetchAndAvoidsMirrorLockContention`, unit `TestCheckCoalescer*`, `TestPatchBranchFetchBypassesProcessMapWhenCoalescerSet`, and upstream-gated `TestAForkDoesNotWaitOnAnotherForksUpstreamProbeThroughASharedPatchRepository`:
    - N concurrent `CheckPatched` calls sharing a `CheckCoalescer` and one **local-checkout** patch-branch repository with a remote (`p != nil && p.remote != ""` in `resolvePatchBranch`, passed as `plan` from `findCandidates`, with N distinct branches) run **1** checkout fetch (`c.Repo`) and **1** remote fetch (`p.url`) total, with each owner resolving its own branch accurately. Because the `c.Repo` call passes `acrossCalls == false`, the 1 checkout fetch pins `coalescer` forwarding there; because the `p.url` call passes `acrossCalls == true` and could otherwise hit the process-level `patchBranchFetches` fallback after the first caller finishes, pin `coalescer` forwarding at the `p.url` call site by gating the in-flight `p.url` fetch with a FIFO barrier so concurrent waiters attach through `CheckCoalescer` without contending on `lockMirror(p.url, waiting)` and by pairing with the within-window second-launch control below.
    - A second `CheckPatched` launch with a new `CheckCoalescer` run within `patchBranchFetchReuse` (`time.Minute`) under a controlled `CheckOptions.Now` clock probes afresh (`LPC-D6`: **2** checkout fetches and **2** remote fetches across two launches, bypassing `patchBranchFetches` — which fails if `coalescer` is dropped from the `acrossCalls == true` checkout-remote `patchBranchFetchWait` call in `resolvePatchBranch`, since a `nil` coalescer reuses `patchBranchFetches` and leaves the remote fetch count at 1).
    - An upstream probe (`ls-remote`) on fork B proceeds concurrently while fork A's shared patch-branch fetch is blocked on a FIFO barrier (proving the patch-branch fetch holds only the patch-branch mirror lock and does not block unrelated upstream probes).
    - Coalesced fetch errors propagate cleanly to all sharing `CheckPatched` callers with held-copy degradation matching `resolvePatchBranch`: for a non-lock failed `c.Repo` fetch, each sharing caller whose ref resolves from the held mirror copy records check-level `CheckFound.FetchErr` (with `CheckFound.Problem == ""`) and each caller whose mirror has never been fetched records both `CheckFound.FetchErr` and `CheckFound.Problem` (noting that `resolvePatchBranch` resolves each caller's own ref after the shared fetch, so an invalid `refOther` branch returns `Problem` with an empty `fetchErr` rather than populating `CheckFound.FetchErr`), while for a non-lock failure fetching the checkout remote (`p.url`), each sharing caller whose held copy resolves records `PatchBranchResolved.FetchErr` and `Verified == false` without setting check-level `CheckFound.FetchErr` or `CheckFound.Problem`.
    - `Store.NoWait` never blocks on an in-flight `CheckCoalescer` call: with a leader blocked inside `patchBranchFetchWait` holding the patch-branch mirror lock, a concurrent `Store.NoWait` `CheckPatched` sharing the same `CheckCoalescer` returns `ErrLockHeld` (`res.Ran == false`, `errors.Is(res.Err, ErrLockHeld)`) without waiting on `<-call.done` (would fail if `&& !s.NoWait` in `internal/packsrc/patchbranchcopy.go` were removed).

- **Settled, do not re-open:** `FCC-D1`, `FCC-D2`, `FCC-D4`, `FCC-D5`, `PF-D4`, `PF-D17`, `PF-D99`, `LPC-D3`, `LPC-D6`.
- **Tests first:** The runtime for `c1` and `c2` is already on trunk (`18903f15d`). Add the five missing `CheckPatched`-level event-driven tests for `c3` in `internal/packsrc/checkcoalesce_test.go` and/or `internal/packsrc/sharedpatchrepo_test.go`, and verify each pins its production call site.
- **Change:** Test-only unless a `c3` test uncovers a defect in `patchcheck.go`, `patchbranch.go`, or `patchbranchcopy.go`. Do **not** route upstream `a.Repo` `fetchStep` through `CheckCoalescer` and do **not** replace `rlockMirrors` with exclusive `lockMirrors`.
- **Fence:** Do not touch `internal/cli` yet; keep all existing `internal/packsrc` tests passing.
- **Commit:** `test(packsrc): pin CheckPatched coalescing, error propagation, and NoWait bypass`

### Task t3: Wire `CheckCoalescer` into `buildPool` / `advancePool` and pin production call sites

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/cli/buildpool.go`, `internal/cli/treepool.go`, `internal/cli/patchedadvance.go`, `internal/cli/treedelivery_timing_test.go` (or `internal/cli/buildpool_coalesce_test.go`)
- **Verify:** `go test -short -race -timeout 120s -run 'TestTreeDeliveryTiming|TestBuildPool|TestSharedPatch' ./internal/cli`
- **Criteria:**
  - **c1:** `buildPool` (`internal/cli/buildpool.go`) and `advancePool` (`internal/cli/treepool.go`) each create one `packsrc.NewCheckCoalescer(ctx)` per pool run and pass it through `patchedAdvance` into `CheckPatched` via `CheckOptions.Coalescer` (never persisted across launches).
  - **c2:** A production call-site test through `runBuildSlot` with multiple patched forks/extensions sharing a patch-branch repository (distinct branches) verifies that the shared patch-branch remote is fetched exactly once per `runBuildSlot` call, twice across two consecutive `runBuildSlot` calls (`LPC-D6`), each owner resolves its own branch accurately, and each key records its `preparation.check` span pair.
  - **c3:** Deleting the `CheckOptions.Coalescer` wiring in `patchedadvance.go` or `buildpool.go` causes the call-site test to fail.

- **Settled, do not re-open:** `FCC-D1`, `FCC-D5`, `LPC-D6`.
- **Tests first:** Write the `runBuildSlot` multi-key shared-patch-repo test first (red before wiring `CheckCoalescer` into `buildPool`/`patchedAdvance`).
- **Change:** Instantiate `packsrc.NewCheckCoalescer` on `buildPool` and `advancePool` under the pool's interrupt context and pass it in `patchedAdvance`'s `CheckOptions`.
- **Fence:** Do not alter launch disclosure messages, `preparation.check` span names, or `runFlags`; do not add any cross-launch cache.
- **Commit:** `feat(cli): coalesce concurrent fork preparation checks per launch pool`
