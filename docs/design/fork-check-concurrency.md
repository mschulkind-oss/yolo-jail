---
title: "Unserializing concurrent fork preparation checks within a launch"
date: 2026-12-08
status: accepted
stage: DECIDED
tags: [performance, patched-forks, concurrency, caching, v0.22]
summary: "Eliminates the shared-mirror lock staircase and redundant per-branch fetches across concurrent preparation.check calls within a launch by decoupling single-mirror fetches from cross-mirror read locks and coalescing repository fetches per launch, while preserving every fresh-launch upstream probe (LPC-D6), lock order (PF-D17), and trust/pin invariant. Designer decisions FCC-D1–FCC-D5 (reversible by the owner)."
next: "Add a runBuildSlot call-site test for buildPool.coalescer (FCC-D5 follow-up gap) and graduate to docs/reference/patched-forks.md when convenient"
vantage:
  status-chip: true
---

# Unserializing concurrent fork preparation checks within a launch

**Status:** 2026-12-16 (verified against `9f0307b76`). Runtime built in `4f23853a3` and `18903f15d`: `CheckCoalescer` (`internal/packsrc/checkcoalesce.go`), repo-keyed `patchBranchFetches` (`internal/packsrc/patchbranchcopy.go`), single-mirror fetch decoupling with shared read flocks `rlockMirror` / `rlockMirrors` (`internal/packsrc/patchcheck.go`, `internal/packsrc/patchbranch.go`, `internal/packsrc/refresh.go`), and `buildPool.coalescer` / `runTreesInParallelPrepared` (`treeLane.coalescer`) / `advanceOptions.coalescer` / `advancePatchedFork` / `(*advance).run` wiring (`internal/cli/buildpool.go`, `internal/cli/treepool.go`, `internal/cli/patchedadvance.go`) exist at HEAD. [FCC-D5](#FCC-D5) is partly owed: `packsrc` concurrency tests and CLI coalescing through `runTreesInParallelPrepared` landed, but a `runBuildSlot` call-site test for `buildPool.coalescer` is still owed, so the doc stays open until it lands. The `file:line` citations and pre-build helper names (such as `patchBranchFetch`) in [§1](#1-what-exists-today-and-where-serialization-actually-lives) describe the pre-build audit at `d4170e8d1` and may have moved or been renamed. Every design choice ([FCC-D1](#FCC-D1)–[FCC-D5](#FCC-D5)) is a designer decision (derived from the operator request, reversible by the owner) constrained by standing owner rulings [LPC-D1](../reference/local-pack-clones.md#LPC-D1) / [LPC-D6](../reference/local-pack-clones.md#LPC-D6) and [PF-D17](../reference/patched-forks.md#66-locks-and-their-order).

> **In short.** `preparation.check` already runs up to eight forks in parallel with per-owner and per-repository locks; the cold-launch staircase comes from holding shared patch-branch mirror locks across redundant per-branch full fetches. Decoupling single-mirror fetches from cross-mirror read locks and coalescing repository fetches per launch removes the serialization without violating the every-launch upstream probe rule.

**Why it matters.** Host traces across 10 workspaces showed `launch.fork_builds` taking 16.83 s median, with 7 concurrent `preparation.check` goroutines finishing in a ~1.0 s staircase (~6–7 s serialized behind a shared repository mirror lock).

**The shape.** One launch-scoped `CheckCoalescer` (singleflight per store and repository) plus a split in `findCandidates` that fetches each mirror under its own lock alone before taking `lockMirrors(all)` in sorted order for local read/merge-base work.

**Cost.** Adds an optional coalescer parameter to `CheckOptions` and a narrow lock-split in `findCandidates`; cross-launch check-verdict caching is explicitly foreclosed by [LPC-D1](../reference/local-pack-clones.md#LPC-D1) / [LPC-D6](../reference/local-pack-clones.md#LPC-D6).

**Start at [§2](#2-what-the-design-changes):** the two-part mechanism. Everything else follows from it.

**Needs your ruling:** None. [FCC-D1](#FCC-D1)–[FCC-D5](#FCC-D5) are designer decisions reversible by the owner; standing rulings leave no open policy question.

**Reads with:** [`fork-check-concurrency-plan.md`](fork-check-concurrency-plan.md#tasks) (companion build hand-off), [`patched-forks.md`](../reference/patched-forks.md#42-the-check-at-every-fresh-launch) ([fresh-launch check](../reference/patched-forks.md#42-the-check-at-every-fresh-launch) and [lock order](../reference/patched-forks.md#66-locks-and-their-order)), [`local-pack-clones.md`](../reference/local-pack-clones.md#LPC-D6) (LPC-D1, LPC-D3, LPC-D6).

---

## 1. What exists today, and where serialization actually lives

Audited at `d4170e8d1`, there is **no global lock** serializing `preparation.check` across distinct repositories:

- `internal/cli/buildpool.go` runs up to `run.SlotChecks` (8) concurrent `preparation.check` goroutines.
- `internal/packsrc/checkrecord.go` locks per owner (`locks/check-<owner-slug>.lock`), and `internal/packsrc/checkstart.go` locks per owner (`locks/check-start-<owner-slug>.lock`).
- `internal/packsrc/refresh.go` and `internal/packsrc/patchbranch.go` lock per repository (`locks/<repo-slug>.lock` via `Store.lockMirror` / `Store.lockMirrors`).
- `internal/packsrc/patchcheck.go:353` already isolates the upstream probe to `lockMirrors([]string{a.Repo})` before acquiring `lockMirrors(all)` (`sharedpatchrepo_test.go` pins this).

The remaining serialization across concurrent `preparation.check` calls lives in three concrete spots when multiple patched forks or extensions share a repository (typically a dotfiles or shared patch-branch repository, or a shared upstream monorepo):

1. **Per-ref cache key misses across sibling branches (`internal/packsrc/patchbranchcopy.go:134`).** `fetchMirror` (`internal/packsrc/store.go:646-650`) fetches **every** branch (`+refs/heads/*:refs/heads/*`), **every** tag (`+refs/tags/*:refs/tags/*`), and (when `remoteTracking` is true) **every** remote-tracking ref (`+refs/remotes/*:refs/remotes/*`) in one repository-wide fetch. Yet `patchBranchFetch` keys `patchBranchFetches` on `(s.Dir, a.Repo, a.Ref)`. When 7 forks name 7 distinct patch branches (`patch/a` … `patch/g`) in one shared repository, every key misses.
2. **Unconditional full fetches per fork (`internal/packsrc/patchbranchcopy.go:146`, `internal/packsrc/patchbranch.go:304,328`).** `patchBranchFetch` unconditionally forces `mode.always = true` (`fetchMirror` + `tagSnapshot` + `restoreTags` + `autoGC`). Worse, `resolvePatchBranch` passes `acrossCalls = false` for the patch-branch repository itself (`c.Repo`), so N forks sharing a patch-branch URL or local checkout run N full fetches of `c.Repo` and (for a local checkout with a remote) N full network fetches of `plan.url`, up to 2N sequential `git fetch` runs.
3. **Cross-mirror lock held across network I/O (`internal/packsrc/patchcheck.go:383-427`).** `findCandidates` acquires `lockMirrors(all)` (upstream + patch-branch + checkout-remote mirrors together) and holds all of them across both `patchBranchFetch` calls before running local read-only git commands (`classifyRefAnd`, `pickCopy`, `newScratchOf` / `merge-base`, `isAncestor`, `versionsContaining`).

### Standing rulings that bound the solution

- **No cross-launch check-verdict caching ([LPC-D1](../reference/local-pack-clones.md#LPC-D1), [LPC-D6](../reference/local-pack-clones.md#LPC-D6), [§4.2](../reference/patched-forks.md#42-the-check-at-every-fresh-launch)).** The owner ruled on 2026-11-23: *"I'm thinking we skip the hour. We drop the hourly throttle entirely. There doesn't seem to be a good reason for it."* *"We want the updates when the updates come out as long as the check is not expensive."* Every fresh launch must probe its upstream and patch-branch repositories with no cross-launch TTL or verdict cache that skips the probe. Reusing recorded replay/build verdicts once the probe confirms refs have not moved is already implemented and remains intact.
- **Strict lock hierarchy ([PF-D17](../reference/patched-forks.md#66-locks-and-their-order)).** Lock order is **build lock → record lock → mirror lock** (with multiple mirror locks acquired in sorted repository order via `lockMirrors`). Nothing may acquire an earlier lock while holding a later one.
- **Tag preservation ([PF-D4](../reference/patched-forks.md#PF-D4)).** Every fetch keeps `keepTags: true` (`tagSnapshot` + `restoreTags`); a patched fork never follows a re-pointed tag.
- **Event-driven tests only (`AGENTS.md`, owner ruling 2026-11-06).** *"let's make tests event drive, not based on fragile timeouts. whenever possible."* The 5–15 s/launch host trace figure is motivation, never a test pass condition.

## 2. What the design changes

*Every decision below ([FCC-D1](#FCC-D1)–[FCC-D5](#FCC-D5)) is a designer decision (reversible by the owner).*

### 2.1 Launch-scoped repository fetch coalescer ([FCC-D1](#FCC-D1))

Introduce a `CheckCoalescer` in `internal/packsrc` created once per launch pool (`buildPool` in `internal/cli/buildpool.go`, and `runTreesInParallelPrepared` alongside `advancePool` in `internal/cli/treepool.go`) and passed through `CheckOptions.Coalescer`. A `CheckCoalescer` lives strictly for that one pool run and is discarded when the pool exits; it never persists across launches.

- **Patch-branch repository coalescing key:** `(store.Dir, repo, remoteTracking)`, **not** `a.Ref`. Because `fetchMirror` fetches all branches, tags, and (when `remoteTracking` is true) remote-tracking refs for the repository, one fetch per launch satisfies every fork naming any branch of that repository. Both the patch-branch repo (`c.Repo`, local checkout or remote URL) and a local checkout's remote (`plan.url`) participate in the launch coalescer.
- **Upstream repository coalescing key:** `(store.Dir, a.Repo, a.Ref, force, probeTags)`. When two forks in the same launch follow the same upstream repo and ref with compatible flags (e.g., two extensions from one monorepo both following `main`), their upstream `fetchStep` (`ls-remote` + conditional `fetchMirror`) coalesces into one probe/fetch. Distinct refs on the same upstream repo still probe their own ref. A non-forced probe never satisfies a `Force: true` call.
- **Singleflight concurrency and cancellation:**
  - The first caller for a key becomes the **leader** and runs the fetch under the coalescer's parent context (the launch's `ActInterrupt` Ctrl-C context) bounded by the applicable fetch budget (`PackCheckDeadline` for held-copy upstream probes, `LaunchFetchTimeout` for unheld mirrors, `b.share()` for checkout remotes).
  - Subsequent callers arriving while the leader is in flight wait on `<-call.done`, selecting against their own `waiterCtx.Done()`.
  - If an individual waiter's context cancels (e.g. a per-check deadline or test cancellation), that waiter returns immediately with its context error without aborting the shared fetch for other active waiters. If **all** waiters on a key cancel (active waiter count drops to zero), the coalescer cancels the leader's fetch context so no orphan `git` subprocess lingers.
  - Once `call.done` closes, subsequent callers in the same launch immediately reuse the completed result (including its `fetched` flag and any `fetchErr` / `probeErr`) without re-locking or re-fetching the mirror.
- **Degenerate and bypass inputs:**
  - `CheckOptions.Coalescer == nil` (single-key callers and unit tests outside a pool): runs uncoalesced except for the legacy `patchBranchFetches` fallback below.
  - `Store.NoWait == true` (background advance, `XB-D19`): never blocks on an in-flight coalescer call; runs its non-blocking lock-try path directly so background advance preserves its skip-if-busy rule.
  - `FreshAfter != nil` / `Force == true`: a pool's `CheckCoalescer` is created after `FreshAfter` registration at pool start, so every coalesced fetch started after the freshness boundary and satisfies `FreshAfter` and `Force`.

### 2.2 Decouple single-mirror fetches from cross-mirror read locks ([FCC-D2](#FCC-D2))

Split `findCandidates` (`internal/packsrc/patchcheck.go`) and `resolvePatchBranch` (`internal/packsrc/patchbranch.go`) into two explicit phases:

1. **Fetch phase (single-mirror locks only, coalesced per launch):**
   - **Upstream mirror (`a.Repo`):** acquire `lockMirror(a.Repo)` alone → run `fetchStep` (via `CheckCoalescer` when present) → release `lockMirror(a.Repo)`.
   - **Patch-branch mirror (`patchBranch.Repo`, when `patchBranch != nil`):** acquire `lockMirror(patchBranch.Repo)` alone → run `patchBranchFetchWait` (`internal/packsrc/patchbranchcopy.go`, via `CheckCoalescer`, `remoteTracking: true`, `keepTags: true`) → release `lockMirror(patchBranch.Repo)`.
   - **Checkout remote mirror (`plan.url`, when `plan != nil && plan.remote != ""`):** acquire `lockMirror(plan.url)` alone → run `patchBranchFetchWait` (`internal/packsrc/patchbranchcopy.go`, via `CheckCoalescer`, `remoteTracking: false`, `keepTags: true`, budget `b.share()`) → release `lockMirror(plan.url)`.
   - No mirror lock is ever held while acquiring another mirror lock or while waiting on a coalescer call for another repository. Lock order `build → record → mirror` ([PF-D17](../reference/patched-forks.md#66-locks-and-their-order)) holds strictly: every single-mirror lock is acquired inside `WithCheckRecord` and released before the next single-mirror lock or `lockMirrors(all)` / `rlockMirrors(all)`.
2. **Read and merge-base phase (sorted `lockMirrors(all)` / `rlockMirrors(all)`, local git only):**
   - Acquire mirror locks in sorted repository order (`rlockMirrors` shared flocks in the built implementation) **only** for local read-only operations: `classifyRefAnd`, `resolvePatchBranchRef` / `pickCopy` (including `recordSeenTip` / `aheadBehind`), `newScratchOf` + `git merge-base`, `ensureBase` (for series without patch branches), `isAncestor`, and `versionsContaining`.
   - As `findCandidates` (`internal/packsrc/patchcheck.go`) already establishes for the upstream mirror, re-reading refs under sorted mirror locks sees any concurrent fetch cleanly and guarantees a mutually consistent view across all mirrors involved in the merge-base check.

```mermaid
sequenceDiagram
  participant F1 as Fork 1 (patch/a)
  participant F2 as Fork 2 (patch/b)
  participant C as CheckCoalescer (launch)
  participant M as Shared patch-repo mirror

  par Upstream probes (independent mirrors)
    F1->>F1: lock(up1) -> ls-remote -> unlock
    F2->>F2: lock(up2) -> ls-remote -> unlock
  end
  F1->>C: fetch(patch-repo, remoteTracking=true)
  F2->>C: fetch(patch-repo, remoteTracking=true)
  Note over C,M: Singleflight leader (F1) locks M once and fetches all refs
  C->>M: lock(M) -> fetchMirror -> unlock(M)
  C-->>F1: result (fetched once)
  C-->>F2: result (reused, 0 extra git fetches)
  par Local reads (fast, milliseconds)
    F1->>F1: lockMirrors(up1, M) -> rev-parse + merge-base -> unlock
    F2->>F2: lockMirrors(up2, M) -> rev-parse + merge-base -> unlock
  end
```

### 2.3 Repository-keyed `patchBranchFetches` for non-pool callers ([FCC-D3](#FCC-D3))

For callers that invoke `CheckPatched` sequentially without a `CheckCoalescer` (such as standalone tests or one-off CLI paths), fix the process-level `patchBranchFetches` key in `internal/packsrc/patchbranchcopy.go` from `(s.Dir, a.Repo, a.Ref)` to `(s.Dir, a.Repo, mode.remoteTracking)`.

- Preserves `TestEachRemoteIsFetchedOncePerCommand` (`internal/packsrc/patchbranchcheckout_test.go`) and extends it to distinct branches of the same shared remote repository.
- When `CheckOptions.Coalescer != nil`, the launch-scoped `CheckCoalescer` owns coalescing instead of the 1-minute process-global `patchBranchFetches` map, so a second launch or test in the same process never inherits a stale 1-minute entry from an earlier launch.
- Local checkout fetches (`acrossCalls == false`) continue to never populate `patchBranchFetches` when `Coalescer == nil`, so sequential commands without a coalescer still see fresh local commits immediately.

### 2.4 Lock-wait disclosure and failure paths ([FCC-D4](#FCC-D4))

- **Sibling in-launch coalescer wait vs. external process lock wait:** waiting on `<-call.done` inside `CheckCoalescer` is an in-process wait on a sibling key's single fetch, never an external flock contention. It must never emit `"Another yolo process held the mirror's lock"` (`LockWaitNext`). Only an actual OS flock wait inside the leader invokes `waiting`.
- **Fetch failure propagation:** if the coalesced fetch of a shared patch-branch repository or checkout remote fails, every fork sharing that coalesced call receives the same `fetchErr` and degrades identically to today: the held mirror copy answers with `FetchErr` / `Verified = false` recorded on each owner's check record, and a mirror that has never been fetched reports the fetch error as `Problem`.
- **Upstream `LockWaitTimeout`:** when a held-copy upstream mirror's lock wait hits `PackCheckDeadline`, `CheckResult.Unchecked` is returned and the attempt stamp is rolled back, unchanged from today.
- **In-launch observability:** existing `preparation.check` spans (`(*poolItem).check` in `internal/cli/buildpool.go`) and `check_wait` / `check` spans (`(*advance).run` in `internal/cli/patchedadvance.go`) remain intact, with no new quiet mode or suppressed disclosure.

### 2.5 Verification strategy: event-driven, call-site pinned ([FCC-D5](#FCC-D5))

Per `AGENTS.md`, no test may assert a wall-clock duration or use a sleep as a pass condition. Verification pins the behavior deterministically:

1. **Fetch call-count pinning (`internal/packsrc`):** N concurrent `CheckPatched` calls sharing a `CheckCoalescer` and one patch-branch repository (with N distinct patch branches `patch/a` … `patch/g`, both local-checkout-with-remote and remote-URL forms) execute exactly **1** fetch of the local checkout mirror and **1** fetch of the remote mirror, and every owner resolves its own branch commit and merge base accurately.
2. **Parallelism barrier pinning (`internal/packsrc`):** using a gated git shim (matching `gatedProbeGit` in `sharedpatchrepo_test.go`), prove that (a) an upstream probe on fork B runs concurrently with a blocked shared patch-branch fetch started by fork A, and (b) cancelling waiter B's context unblocks B without aborting leader A's shared fetch, while cancelling all waiters cancels the leader.
3. **Fresh-launch probe pinning (`internal/packsrc`):** two consecutive launches with separate `CheckCoalescer` instances each execute their own fresh upstream and patch-branch probes (proving LPC-D6 is never violated by cross-launch caching).
4. **Call-site pinning (`internal/cli`):** running multiple patched forks/extensions sharing a patch-branch repository through `runBuildSlot` (the production launch pool call site) executes exactly 1 fetch of the shared patch-branch remote and emits one `preparation.check` span pair per key, failing if the `CheckCoalescer` wiring in `buildPool`, `advancePatchedFork`, or `(*advance).run` is removed.
5. **Lock-order & `NoWait` pinning (`internal/packsrc`):** verify `Store.NoWait` never blocks on a coalesced call and `TestEachRemoteIsFetchedOncePerCommand` passes for both same-branch and distinct-branch owners.

## 3. Forbidden behavior

- **Never cache check verdicts across launches** to skip a fresh launch's upstream or patch-branch probe ([LPC-D1](../reference/local-pack-clones.md#LPC-D1), [LPC-D6](../reference/local-pack-clones.md#LPC-D6)).
- **Never invert lock order** (`build → record → mirror`, [PF-D17](../reference/patched-forks.md#66-locks-and-their-order)) or hold one mirror lock while acquiring another outside sorted `lockMirrors`.
- **Never skip `keepTags: true`** (`tagSnapshot` / `restoreTags`, [PF-D4](../reference/patched-forks.md#PF-D4)) on any coalesced fetch.
- **Never block a `Store.NoWait` caller** on an in-flight coalescer call.
- **Never use wall-clock elapsed-time assertions or sleeps** as test pass conditions.

## 4. Observable outcomes (what done looks like)

- On a launch with N patched forks/extensions sharing a patch-branch repository (local checkout with remote, or remote URL), git fetches the shared patch-branch mirror once and its remote once instead of N times, and distinct upstream probes run concurrently without waiting on the shared patch-branch fetch.
- On a second fresh launch, every upstream and patch-branch repository is probed afresh (zero cross-launch verdict caching).
- `yolo trace show` on a multi-fork launch shows `preparation.check` spans overlapping rather than forming a sequential staircase behind the shared patch-branch mirror.
- All trust, pin, tag-restoration, two-copy (`PF-D99`), lock-order (`PF-D17`), and launch-disclosure invariants remain unchanged.

## 5. Decision Ledger

*All `FCC-D*` entries below are designer decisions (2026-12-08, derived from the operator request) and are reversible by the owner. Standing owner rulings are cited by their existing authority IDs.*

| ID | Decision | Rationale / authority | Date | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="FCC-D1"></a>FCC-D1 | **Designer decision:** Add a launch-scoped `CheckCoalescer` (passed via `CheckOptions.Coalescer`, owned by `buildPool` / `runTreesInParallelPrepared` for one run and discarded on exit) that singleflights patch-branch repository fetches by `(store.Dir, repo, remoteTracking)` (dropping `a.Ref`) and upstream fetches by `(store.Dir, repo, ref, force, probeTags)`. Waiters select on `<-call.done` vs. their own context; leader cancels only on pool context cancellation or zero active waiters. | Eliminates redundant N-way fetches within one launch without violating [LPC-D1](../reference/local-pack-clones.md#LPC-D1) / [LPC-D6](../reference/local-pack-clones.md#LPC-D6) (every fresh launch still probes afresh). | 2026-12-08 | Built (`4f23853a3`, `18903f15d`). Patch-branch and checkout-remote fetches coalesce via `CheckCoalescer`; upstream `fetchStep` stays per-key under its single-mirror lock `lockMirrors([]string{a.Repo})` (cross-process upstream coalescing is tracked in [`host-launch-coalescing.md` §2.1](host-launch-coalescing.md#21-host-wide-singleflight-and-short-ttl-coalescing-for-preparationcheck-hlc-d1)). |
| <a id="FCC-D2"></a>FCC-D2 | **Designer decision:** Split `findCandidates` / `resolvePatchBranch` into a single-mirror fetch phase (acquiring at most one mirror lock at a time, via `CheckCoalescer`) followed by a sorted `lockMirrors(all)` local read/merge-base phase. | Removes cross-mirror lock contention during network I/O while strictly preserving [PF-D17](../reference/patched-forks.md#66-locks-and-their-order) (`build → record → mirror`) and mutually consistent ref/merge-base reads. | 2026-12-08 | Built (`18903f15d`). Local read/merge-base phase uses shared flocks (`rlockMirrors` / `syscall.LOCK_SH` in `internal/packsrc/refresh.go` and `internal/packsrc/patchbranch.go`) rather than exclusive `lockMirrors`. |
| <a id="FCC-D3"></a>FCC-D3 | **Designer decision:** Key the fallback process-level `patchBranchFetches` map on `(s.Dir, a.Repo, mode.remoteTracking)` (dropping `a.Ref`) for callers with `Coalescer == nil`; bypass `patchBranchFetches` when `Coalescer != nil`. | Fixes the per-ref cache miss for sequential non-pool callers (`TestEachRemoteIsFetchedOncePerCommand`) while keeping pooled launches isolated from the 1-minute process-global TTL. | 2026-12-08 | Built (`4f23853a3`). |
| <a id="FCC-D4"></a>FCC-D4 | **Designer decision:** `Store.NoWait` callers bypass coalescer blocking; in-launch coalescer waits never report external-process lock contention (`LockWaitNext`); coalesced fetch errors propagate to all sharing callers with existing held-copy degradation. | Preserves background advance's skip-if-busy rule (`XB-D19`), truthful lock-wait diagnostics, and [PF-D99](../reference/patched-forks.md#PF-D99) degraded copy selection. | 2026-12-08 | Built (`4f23853a3`, `18903f15d`). |
| <a id="FCC-D5"></a>FCC-D5 | **Designer decision:** Verify unserialization and deduplication via deterministic event-driven concurrency barriers, fetch call-count assertions, and production call-site tests through `runBuildSlot`, never wall-clock or sleep bounds. | Implements the owner's 2026-11-06 testing ruling (`AGENTS.md`) and call-site pinning rule. | 2026-12-08 | Partial (`4f23853a3`, `18903f15d`): event-driven singleflight, cancellation, bypass, and shared-mirror concurrency tests landed in `internal/packsrc/checkcoalesce_test.go`, repo-keyed `TestEachRemoteIsFetchedOncePerCommand` in `internal/packsrc/patchbranchcheckout_test.go`, and CLI coalescing through `runTreesInParallelPrepared` in `internal/cli/treepool_test.go` (`TestRunTreesInParallelPreparedCoalescesSharedPatchRepoFetches`). Follow-up gap: no test yet exercises `buildPool.coalescer` through `runBuildSlot` (`internal/cli/buildpool.go`) or asserts per-key `preparation.check` span pairs alongside shared patch-repo fetch coalescing. |
