---
title: "Unserializing concurrent fork preparation checks within a launch"
date: 2026-12-08
status: accepted
stage: DECIDED
tags: [performance, patched-forks, concurrency, caching, v0.22]
summary: "Eliminates the shared-mirror lock staircase and redundant per-branch fetches across concurrent preparation.check calls within a launch by decoupling single-mirror fetches from cross-mirror read locks and coalescing repository fetches per launch, while preserving every fresh-launch upstream probe (LPC-D6), lock order (PF-D17), and trust/pin invariant. Designer decisions FCC-D1–FCC-D5 (reversible by the owner)."
next: "Complete remaining FCC-D5 tests (CheckPatched-level coalescing/NoWait/concurrency tests in internal/packsrc and runBuildSlot call-site test for buildPool.coalescer) and graduate to docs/reference/patched-forks.md when convenient"
vantage:
  status-chip: true
---

# Unserializing concurrent fork preparation checks within a launch

**Status:** 2026-12-19 (reconciled against trunk). Runtime built in `4f23853a3` and `18903f15d`: `CheckCoalescer` (`internal/packsrc/checkcoalesce.go`), repo-keyed `patchBranchFetches` (`internal/packsrc/patchbranchcopy.go`), single-mirror fetch decoupling with shared read flocks `rlockMirror` / `rlockMirrors` (`internal/packsrc/patchcheck.go`, `internal/packsrc/patchbranch.go`, `internal/packsrc/refresh.go`), and `buildPool.coalescer` / `runTreesInParallelPrepared` (`treeLane.coalescer`) / `advanceOptions.coalescer` / `advancePatchedFork` / `(*advance).run` wiring (`internal/cli/buildpool.go`, `internal/cli/treepool.go`, `internal/cli/patchedadvance.go`) exist at HEAD. [FCC-D5](#FCC-D5) is partly owed: unit `CheckCoalescer` tests, bare-repo coalescing (`TestCheckPatchedCoalescesSharedPatchBranchFetchAndAvoidsMirrorLockContention`), and CLI coalescing through `runTreesInParallelPrepared` landed, but five `CheckPatched`-level event-driven tests in `internal/packsrc` (Task `t2` `c3`: local-checkout + remote 1+1 fetch count, second-launch `CheckPatched` fresh probe, fork B upstream probe concurrent with blocked fork A patch-branch fetch, `CheckPatched` coalesced fetch-error propagation, and `Store.NoWait` bypass against an in-flight coalescer) and a `runBuildSlot` call-site test for `buildPool.coalescer` (Task `t3`) are still owed, so the doc stays open until they land. The `file:line` citations and pre-build helper names (such as `patchBranchFetch`) in [§1](#1-what-exists-today-and-where-serialization-actually-lives) describe the pre-build audit at `d4170e8d1` and may have moved or been renamed. Every design choice ([FCC-D1](#FCC-D1)–[FCC-D5](#FCC-D5)) is a designer decision (derived from the operator request, reversible by the owner) constrained by standing owner rulings [LPC-D1](../reference/local-pack-clones.md#LPC-D1) / [LPC-D6](../reference/local-pack-clones.md#LPC-D6) and [PF-D17](../reference/patched-forks.md#66-locks-and-their-order).

> **In short.** `preparation.check` already runs up to eight forks in parallel with per-owner and per-repository locks; the cold-launch staircase comes from holding shared patch-branch mirror locks across redundant per-branch full fetches. Decoupling single-mirror fetches from cross-mirror read locks and coalescing repository fetches per launch removes the serialization without violating the every-launch upstream probe rule.

**Why it matters.** Host traces across 10 workspaces showed `launch.fork_builds` taking 16.83 s median, with 7 concurrent `preparation.check` goroutines finishing in a ~1.0 s staircase (~6–7 s serialized behind a shared repository mirror lock).

**The shape.** One launch-scoped `CheckCoalescer` (singleflight per store and patch-branch / checkout-remote repository) plus a split in `findCandidates` / `resolvePatchBranch` that fetches each mirror under its own lock alone before taking `rlockMirrors` (shared flocks in sorted order) for local read/merge-base work.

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

- **Patch-branch and checkout-remote coalescing key:** `(store.Dir, repo, remoteTracking)`, **not** `a.Ref`. Because `fetchMirror` fetches all branches, tags, and (when `remoteTracking` is true) remote-tracking refs for the repository, one fetch per launch satisfies every fork naming any branch of that repository. Both the patch-branch repo (`c.Repo`, local checkout or remote URL, `remoteTracking: true`) and a local checkout's remote (`p.url` in `resolvePatchBranch`, `remoteTracking: false`) participate in the launch coalescer through `(*Store).patchBranchFetchWait`.
- **Upstream repository fetches (`a.Repo`) stay per-key:** `findCandidates` does **not** route upstream `a.Repo` `fetchStep` through `CheckCoalescer`. Each fork runs its upstream `fetchStep` directly under its own single-mirror lock `lockStore.lockMirrors([]string{a.Repo}, waiting)`, preserving held-copy `PackCheckDeadline` vs. `LaunchFetchTimeout`, `LockWaitTimeout` rollback to `CheckResult.Unchecked`, and `step.before` unchanged-mirror classification reuse. Cross-process and same-host upstream `(repo, ref)` coalescing is tracked separately in [`host-launch-coalescing.md` §2.1](host-launch-coalescing.md#21-host-wide-singleflight-and-short-ttl-coalescing-for-preparationcheck-hlc-d1) (`HLC-D1`).
- **Singleflight concurrency and cancellation:**
  - The first caller for a key becomes the **leader** and runs `lockMirror` + `fetchStep` under the coalescer's shared leader context (`context.WithCancel(c.parent)`, where `c.parent` is the launch pool's interrupt context). Inside `patchBranchFetchWait`, the production caller supplies `s.parentCtx()` as the waiter context to `coalesceDo` and sets `cs.Ctx = ctx` and `fb.ctx = ctx` to that shared leader context, retaining only the duration field `fb.d` from `b` (the caller's `b.ctx` / `b.share()` context deadline is carried on the uncoalesced `coalescer == nil || s.NoWait` path, not into the shared leader fetch).
  - Subsequent callers arriving while the leader is in flight wait on `<-call.done`, selecting against their own `waiterCtx.Done()`.
  - If an individual waiter's context cancels (e.g. a per-check deadline or test cancellation), that waiter returns immediately with its context error without aborting the shared fetch for other active waiters. If **all** waiters on a key cancel (active waiter count drops to zero), the coalescer cancels the leader's fetch context so no orphan `git` subprocess lingers.
  - Once `call.done` closes, subsequent callers in the same launch immediately reuse the completed result (for `patchBranchFetchWait`, the returned error — `step.fetchErr` or any lock error — alongside a `struct{}` value from `coalesceDo`) without re-locking or re-fetching the mirror.
- **Degenerate and bypass inputs:**
  - `CheckOptions.Coalescer == nil` (single-key callers and unit tests outside a pool): runs uncoalesced except for the legacy `patchBranchFetches` fallback below.
  - `Store.NoWait == true` (background advance, `XB-D19`): never blocks on an in-flight coalescer call; runs its non-blocking lock-try path directly so background advance preserves its skip-if-busy rule.
  - `FreshAfter != nil` / `Force == true`: a pool's `CheckCoalescer` is created after `FreshAfter` registration at pool start, so every coalesced fetch started after the freshness boundary and satisfies `FreshAfter` and `Force`.

### 2.2 Decouple single-mirror fetches from cross-mirror read locks ([FCC-D2](#FCC-D2))

Split `findCandidates` (`internal/packsrc/patchcheck.go`) and `resolvePatchBranch` (`internal/packsrc/patchbranch.go`) into two explicit phases:

1. **Fetch phase (single-mirror locks only; patch-branch and checkout-remote fetches coalesced per launch):**
   - **Upstream mirror (`a.Repo`):** acquire `lockStore.lockMirrors([]string{a.Repo}, waiting)` alone → run `fetchStep` directly (per-key, not via `CheckCoalescer`, preserving `PackCheckDeadline` for held upstreams and `LockWaitTimeout` rollback) and classify `a.Ref` → release `lockStore.lockMirrors([]string{a.Repo}, waiting)` before calling `resolvePatchBranch` (or hold it through `ensureBase` and local reads when `patchBranch == nil`).
   - **Patch-branch mirror (`c.Repo` in `resolvePatchBranch`, passed as `*patchBranch` from `findCandidates` when `patchBranch != nil`):** `resolvePatchBranch` runs `patchBranchFetchWait` (`internal/packsrc/patchbranchcopy.go`, via `CheckCoalescer` when non-nil and `!s.NoWait`, `remoteTracking: true`, `keepTags: true`), which acquires `lockMirror(c.Repo, waiting)` alone and releases it as soon as the fetch completes.
   - **Checkout remote mirror (`p.url`, when `p != nil && p.remote != ""` in `resolvePatchBranch`, passed as `plan` from `findCandidates`):** `resolvePatchBranch` derives `fb, cancel := b.share()` and calls `patchBranchFetchWait` (`internal/packsrc/patchbranchcopy.go`, via `CheckCoalescer` when non-nil and `!s.NoWait`, `remoteTracking: false`, `keepTags: true`), which acquires `lockMirror(p.url, waiting)` alone and releases it as soon as the fetch completes (using `fb`'s `b.share()` context deadline on the uncoalesced path, and replacing `fb.ctx` with the coalescer's shared leader context while retaining `fb.d` when coalesced).
   - During the fetch phase, no mirror lock is ever held while acquiring another mirror lock or while waiting on a coalescer call for another repository; multi-mirror acquisition occurs only in the read/merge-base phase via sorted `rlockMirrors`. Lock order `build → record → mirror` ([PF-D17](../reference/patched-forks.md#66-locks-and-their-order)) holds strictly: every single-mirror lock is acquired inside `WithCheckRecord` and released before the next single-mirror lock or sorted `rlockMirrors`.
2. **Read and merge-base phase (sorted `rlockMirrors` shared flocks, local git only):**
   - Acquire shared mirror flocks (`rlockMirrors` / `syscall.LOCK_SH` in `internal/packsrc/refresh.go` and `internal/packsrc/patchbranch.go`) in sorted repository order **only** for local read-only operations: `resolvePatchBranch` takes `rlockMirrors(mirrorsOf(upstream, &c, p), waiting)` for `resolvePatchBranchRef` / `pickCopy` (including `recordSeenTip` / `aheadBehind`) and `newScratchOf` + `git merge-base`, and `findCandidates` takes `rlockMirrors([]string{a.Repo}, waiting)` after `resolvePatchBranch` only when the remaining branch walk runs for `isAncestor` and `versionsContaining` (tags, commits, and unchanged branch results return before re-locking, while `patchBranch == nil` keeps its original exclusive upstream lock for `ensureBase`, `versionsContainingOnBranch`, and `versionsContaining`).
   - Shared flocks let concurrent local read/merge-base inspections proceed in parallel while still excluding concurrent exclusive `lockMirror` writers during local inspection (because `findCandidates` releases the upstream mirror lock before calling `resolvePatchBranch` and passes the previously captured upstream `tip`, `rlockMirrors` excludes concurrent mirror writers while reading the patch-branch ref and running `merge-base` against that `tip` rather than sampling both refs from a single locked snapshot).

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
  par Local reads (fast, shared flocks)
    F1->>F1: rlock(up1, M) -> rev-parse + merge-base -> unlock
    F2->>F2: rlock(up2, M) -> rev-parse + merge-base -> unlock
  end
```

### 2.3 Repository-keyed `patchBranchFetches` for non-pool callers ([FCC-D3](#FCC-D3))

For callers that invoke `CheckPatched` sequentially without a `CheckCoalescer` (such as standalone tests or one-off CLI paths), fix the process-level `patchBranchFetches` key in `internal/packsrc/patchbranchcopy.go` from `(s.Dir, a.Repo, a.Ref)` to `(s.Dir, a.Repo, mode.remoteTracking)`.

- Preserves `TestEachRemoteIsFetchedOncePerCommand` (`internal/packsrc/patchbranchcheckout_test.go`) and extends it to distinct branches of the same shared remote repository.
- When `CheckOptions.Coalescer != nil`, the launch-scoped `CheckCoalescer` owns coalescing instead of the 1-minute process-global `patchBranchFetches` map, so a second launch or test in the same process never inherits a stale 1-minute entry from an earlier launch.
- Local checkout fetches (`acrossCalls == false`) continue to never populate `patchBranchFetches` when `Coalescer == nil`, so sequential commands without a coalescer still see fresh local commits immediately.

### 2.4 Lock-wait disclosure and failure paths ([FCC-D4](#FCC-D4))

- **Sibling in-launch coalescer wait vs. external process lock wait:** waiting on `<-call.done` inside `CheckCoalescer` is an in-process wait on a sibling key's single fetch, never an external flock contention. It must never emit `"Another yolo process held the mirror's lock"` (`LockWaitNext`). Only an actual OS flock wait inside the leader invokes `waiting`.
- **Fetch failure propagation:** if the coalesced fetch of a shared patch-branch repository (`c.Repo`) or checkout remote (`p.url`) fails, every fork sharing that coalesced call receives the same error from `patchBranchFetchWait` and then resolves its own ref identically to today: for a non-lock `c.Repo` fetch error, callers whose ref resolves from a held mirror copy record check-level `CheckFound.FetchErr` (with `CheckFound.Problem == ""`), callers whose mirror has never been fetched record both `CheckFound.FetchErr` and `CheckFound.Problem` (whereas an invalid ref kind such as `refOther` returns `CheckFound.Problem` with an empty `fetchErr` and does not propagate the `c.Repo` fetch error to `CheckFound.FetchErr`); for a non-lock checkout-remote (`p.url`) fetch error, callers whose held copy resolves record `PatchBranchResolved.FetchErr` with `Verified = false` without setting check-level `CheckFound.FetchErr` or `CheckFound.Problem`. An `ErrLockHeld` error (under `Store.NoWait`) rolls back `r.CheckedAt` and returns `res.Ran == false` with `res.Err` wrapping `ErrLockHeld`.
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
- **Never invert lock order** (`build → record → mirror`, [PF-D17](../reference/patched-forks.md#66-locks-and-their-order)) or hold one mirror lock while acquiring another outside sorted `lockMirrors` / `rlockMirrors`.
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
| <a id="FCC-D1"></a>FCC-D1 | **Designer decision:** Add a launch-scoped `CheckCoalescer` (passed via `CheckOptions.Coalescer`, owned by `buildPool` / `runTreesInParallelPrepared` for one run and discarded on exit) that singleflights patch-branch and checkout-remote repository fetches by `(store.Dir, repo, remoteTracking)` (dropping `a.Ref`). Upstream `a.Repo` `fetchStep` stays per-key under its single-mirror lock `lockStore.lockMirrors([]string{a.Repo}, waiting)` (cross-process upstream coalescing is tracked in [`host-launch-coalescing.md` §2.1](host-launch-coalescing.md#21-host-wide-singleflight-and-short-ttl-coalescing-for-preparationcheck-hlc-d1)). Waiters select on `<-call.done` vs. their own context; leader cancels only on pool context cancellation or zero active waiters. | Eliminates redundant N-way patch-branch fetches within one launch without violating [LPC-D1](../reference/local-pack-clones.md#LPC-D1) / [LPC-D6](../reference/local-pack-clones.md#LPC-D6) (every fresh launch still probes afresh) while keeping held-copy upstream deadlines and `LockWaitTimeout` rollback untouched. | 2026-12-08 (reconciled 2026-12-19) | Built (`4f23853a3`, `18903f15d`). |
| <a id="FCC-D2"></a>FCC-D2 | **Designer decision:** Split `findCandidates` / `resolvePatchBranch` into a single-mirror fetch phase (upstream `a.Repo` per-key under `lockStore.lockMirrors([]string{a.Repo}, waiting)`, then patch-branch and checkout-remote fetches under single-mirror locks via `CheckCoalescer`) followed by a sorted shared-flock `rlockMirrors` (`syscall.LOCK_SH`) local read/merge-base phase. | Removes cross-mirror lock contention during network I/O and local reads while strictly preserving [PF-D17](../reference/patched-forks.md#66-locks-and-their-order) (`build → record → mirror`) and excluding concurrent exclusive mirror writers during local ref/merge-base reads. | 2026-12-08 (reconciled 2026-12-19) | Built (`18903f15d`). |
| <a id="FCC-D3"></a>FCC-D3 | **Designer decision:** Key the fallback process-level `patchBranchFetches` map on `(s.Dir, a.Repo, mode.remoteTracking)` (dropping `a.Ref`) for callers with `Coalescer == nil`; bypass `patchBranchFetches` when `Coalescer != nil`. | Fixes the per-ref cache miss for sequential non-pool callers (`TestEachRemoteIsFetchedOncePerCommand`) while keeping pooled launches isolated from the 1-minute process-global TTL. | 2026-12-08 | Built (`4f23853a3`). |
| <a id="FCC-D4"></a>FCC-D4 | **Designer decision:** `Store.NoWait` callers bypass coalescer blocking; in-launch coalescer waits never report external-process lock contention (`LockWaitNext`); coalesced fetch errors propagate to all sharing callers with existing held-copy degradation. | Preserves background advance's skip-if-busy rule (`XB-D19`), truthful lock-wait diagnostics, and [PF-D99](../reference/patched-forks.md#PF-D99) degraded copy selection. | 2026-12-08 | Built (`4f23853a3`, `18903f15d`). |
| <a id="FCC-D5"></a>FCC-D5 | **Designer decision:** Verify unserialization and deduplication via deterministic event-driven concurrency barriers, fetch call-count assertions, and production call-site tests through `runBuildSlot`, never wall-clock or sleep bounds. | Implements the owner's 2026-11-06 testing ruling (`AGENTS.md`) and call-site pinning rule. | 2026-12-08 | Partial (`4f23853a3`, `18903f15d`): unit `CheckCoalescer` singleflight/cancellation tests, `TestPatchBranchFetchBypassesProcessMapWhenCoalescerSet`, and bare-repo `TestCheckPatchedCoalescesSharedPatchBranchFetchAndAvoidsMirrorLockContention` landed in `internal/packsrc/checkcoalesce_test.go`, repo-keyed `TestEachRemoteIsFetchedOncePerCommand` in `internal/packsrc/patchbranchcheckout_test.go`, and CLI coalescing through `runTreesInParallelPrepared` in `internal/cli/treepool_test.go` (`TestRunTreesInParallelPreparedCoalescesSharedPatchRepoFetches`). Follow-up gaps: (1) five `CheckPatched`-level tests in `internal/packsrc` (Task `t2` `c3`: local-checkout + remote 1+1 fetch deduplication, second-launch `CheckPatched` fresh probe, fork B upstream probe concurrent with blocked fork A patch-branch fetch, `CheckPatched` coalesced fetch-error propagation, and `Store.NoWait` bypass against an in-flight `CheckCoalescer` call), and (2) a `runBuildSlot` call-site test for `buildPool.coalescer` (`internal/cli/buildpool.go`) asserting per-key `preparation.check` span pairs alongside shared patch-repo fetch coalescing (Task `t3`). |
