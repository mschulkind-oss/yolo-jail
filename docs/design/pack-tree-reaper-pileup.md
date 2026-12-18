---
title: "Pack-tree reapers must not keep each other alive or poll at a fixed two seconds"
date: 2026-12-18
status: accepted
stage: DECIDED
next: "Build PTR-D1 and PTR-D2 in internal/macosuser with unit tests, then update the macos-user-provisioning reference cleanup prose and ledger beside JD-13"
tags: [macos-user, pack-tree, reaper, process-table, cpu]
summary: "Analysis of why concurrent macOS seatbelt-self fork-build launches can leave detached pack-tree reapers burning CPU for minutes, and the two designer decisions that fix claim-holder attribution and bound reaper polling: a claim holder never holds another tree, and a reaper's requested poll interval backs off from two seconds to thirty, clamped to remaining time before the thirty-minute bound."
vantage:
  status-chip: true
---

# Pack-tree reapers must not keep each other alive or poll at a fixed two seconds

**Status:** 2026-12-18. Nothing built yet. Evidence read against `864e52643`.

> **In short.** On one macOS `seatbelt-self` launch with fork builds, 14
> `yolo internal pack-tree-reap` processes were alive at once, 1 to 6 minutes old, each at 4 to
> 5% CPU and each watching a different `/Users/Shared/yolo-staged/packs/yolo-fork-*` tree. Two
> changes address the lifetime and CPU bugs found in the code: a process that holds a pack-tree
> claim (a launch or a reaper) is never counted as holding someone else's tree, and a reaper
> never counts its own pid ([`PTR-D1`](#PTR-D1)); and a reaper's requested poll interval backs off
> from two seconds doubling to a thirty-second cap, with each requested sleep clamped to the time
> remaining until the thirty-minute bound, instead of polling every two seconds
> ([`PTR-D2`](#PTR-D2)).

**Terms.** A **pack-tree reaper** is the detached host-user process
`yolo internal pack-tree-reap` that a finishing macos-user launch hands its guest pack tree to
when a sandbox process may still read it, or for asynchronous unseal and removal when no holder is
seen; the reaper removes the tree once no holder remains (the term is coined in the
[macos-user provisioning reference](../reference/macos-user-provisioning.md), decision
[`JD-13`](../reference/macos-user-provisioning.md#JD-13)). A **holder** is a sandbox process
that may read a tree. A **claim** is the exclusive lock on
`<global storage>/locks/macos-user-pack-trees/<tree leaf>.lock` holding the pid of the launch, or
of the reaper it was handed to.

**Needs your ruling:** None. Both decisions are the designer's, made to answer an owner-filed
request (Flapboard `YOLO-JAIL-122-mac-launch-slow-captures-scheduler`); the owner may overturn
either. Every term stated in the [`JD-13`](../reference/macos-user-provisioning.md#JD-13) ledger
row (detached hand-off of the tree and its claim to a host-user reaper, removal once holders exit,
and the 30-minute give-up bound) stays intact; as a designer decision
([§2.3](#23-rejected-alternatives)), this doc also keeps the current one-process-per-hand-off spawn
model rather than introducing a shared reaper, and changes only the shipped holder-attribution rule
and the fixed two-second poll cadence described in the reference's cleanup prose.

## 1. What the code does today

The reaper's whole run is `reapHandedPackTree` in
[`packtreereap.go`](../../internal/macosuser/packtreereap.go). A launch or native capture/fork build
starts one per handed tree from `handOffPackTree` or `handOffPackTreeRemoval`, both called from
`finishPackTree` in [`packtreeproof.go`](../../internal/macosuser/packtreeproof.go). `finishPackTree`
has two production callers: launch teardown in
[`orchestrator.go`](../../internal/macosuser/orchestrator.go) and capture/fork-build teardown
(`runCaptureSteps`) in [`capture.go`](../../internal/macosuser/capture.go).

Ordinary launches in `orchestrator.go` set
`packTree.cached = cacheContentKeyedPackTrees && isContentKeyedPackTree(opts.HostPackRoot)`, so
when a tree is owned (`u.owned && u.root != ""`), cached, and a guest consumer was dispatched
(`u.consumerDispatched`), `finishPackTree` returns early and leaves the content-keyed tree cached
across exits. Native fork builds (`runCaptureSteps` in `capture.go`) leave `packTree.cached` false
(each stages under a per-build `yolo-fork-*` tree derived from `ForkBuildStagingRoot`,
`<captureRoot>/fork-<id>`), so an owned, consumer-dispatched fork-build tree does not take the
cached early return. Instead, `finishPackTree` inspects holders (`checkPackTreeHolders` when
`canHandOffPackTree` is true, or `awaitNoPackTreeHolders` otherwise) and branches on the result:

- If `!u.owned || u.root == ""`, `finishPackTree` returns without handing off or removing a tree
  (still closing its claim via `defer u.claim.close()`).
- If `!u.consumerDispatched`, it removes the tree synchronously with `removeSealedTree`.
- If process inspection returns an error, it prints a kept line naming `yolo prune --apply` and
  returns without handing off or removing the tree.
- If `len(holders) > 0` (which can include sibling fork-build guests when concurrent fork builds
  run inside the same host `yolo` process, because `checkPackTreeHolders` passes
  `self = os.Getpid()` and `packTreeHolders` counts descendants of `self` as `ours`), it calls
  `handOffPackTree`; if hand-off is unavailable, lacks a pinned `SelfExe`, or fails to start, it
  keeps the tree for `yolo prune --apply`.
- If `len(holders) == 0`, it tries `handOffPackTreeRemoval` for asynchronous unseal and removal;
  if removal-only hand-off is unavailable or fails, `finishPackTree` falls back to synchronous
  `removeSealedTree`.

Once a detached reaper starts, `reapHandedPackTree` loops:

1. If the tree is already gone (`os.Lstat` reports `os.ErrNotExist`), log `already gone` and exit.
   The request's "exit when the fork-build target is already gone" is therefore already built.
2. Read the machine's process table (`guestProcessesReal`). In the run-as-you mode (`ModeSelf`),
   which `seatbelt-self` selects, that read calls `kern.proc.all` and then reads `kern.procargs2`
   for every non-zombie process owned by the host user (except `os.Getpid()`) to look for the
   sandbox marker ([`guestprocs.go`](../../internal/macosuser/guestprocs.go),
   [`guestprocs_darwin.go`](../../internal/macosuser/guestprocs_darwin.go)). When `kern.procargs2`
   fails or returns an empty environment — which macOS 26 returns for platform binaries — a process
   that is still alive (`unix.Kill(pid, 0) != unix.ESRCH`) is conservatively classified as
   `Sandbox: true`.
3. Compute holders with `packTreeHolders(procs, 0, others, r.anchor)`, passing the pids in every
   live claim except `os.Getpid()` as `others`.
4. Remove the tree when no holder remains; give up if `!r.now().Before(deadline)` (`deadline` is
   start plus `packTreeReapBound`, 30 minutes); otherwise sleep `packTreeReapPoll` (2 seconds) and
   repeat.

Repeatedly running step 2 across fourteen concurrent reapers — each scanning `kern.proc.all` and
calling `kern.procargs2` for every eligible host-user process after a fixed two-second sleep
whenever holders remain — is a plausible source of sustained CPU cost in `ModeSelf`. The tree does
not contain a CPU profile from the reported Mac run, so the exact per-poll cost and its share of
the reported 4–5% CPU per reaper are not measured here.

How long a reaper stays alive is decided by steps 1–4. One concrete bug lives in step 3:
`packTreeHolders` treats a sandbox process as another launch's when one of its ANCESTORS is a pid in
`others`, starting that walk at `p.PPID`, and never checks `others[p.PID]` itself. If a claim holder
(another launch or a detached `Setsid` reaper reparented to pid 1) is classified as `Sandbox: true`
— for example in `ModeSelf`, if its `kern.procargs2` environment cannot be read or is empty while
alive, or if it carries a sandbox marker inherited from its environment (`startPackTreeReaperReal`
sets no `cmd.Env`) — has no ancestor in `others`, and started at or after a tree's `anchor`, then
`packTreeHolders` counts that claim holder as a holder of the tree.

That mutual-retention path is a **conditional hypothesis**, not an invariant and not proven from
source alone to be the cause of the reported Mac run: each launch or fork build records its own
`anchor` (`time.Now().Add(-packTreeAnchorSlack)`) before its own hand-off with no guaranteed
ordering relative to another tree's anchor, so a reaper started before another tree's anchor is
excluded by start time, and a reaper can end independently via the `already gone` branch, a
process-table read error, or `packTreeReapBound`. Other processes can also keep multiple concurrent
`ModeSelf` reapers alive at once — real detached sandbox processes started at or after `anchor` with
no claimed ancestor, or host-user processes whose `kern.procargs2` environment is empty or
unreadable while alive (such as macOS 26 platform binaries). [`PTR-D1`](#PTR-D1) is warranted
regardless, because `packTreeHolders` already excludes descendants whose ancestor walk reaches an
entry in `others` before `self` and has no reason to count a claim holder in `others` (or `self`
itself) as a holder; [`PTR-D2`](#PTR-D2) reduces the polling frequency of every waiting reaper
regardless of what is holding it.

## 2. Decisions

### 2.1 A claim holder never holds another tree (`PTR-D1`)

`packTreeHolders` skips a process `p` before the ancestor walk when `others[p.PID]` is true or
when `self > 0 && p.PID == self` is true, so a claim holder in `others` is excluded on the same
terms as its descendants (while descendants of `self` still count as `ours`). In
`reapHandedPackTree`, `os.Getpid()` remains removed from `others` (so an in-process unit test does
not treat descendants of the test process as `elsewhere`), and any holder entry whose
`PID == os.Getpid()` is excluded so a reaper never counts itself as a holder of its own tree even
under an injected process table. The launch path (`checkPackTreeHolders`, `awaitNoPackTreeHolders`)
and `yolo prune --apply` (`reapPackTrees`, which passes `claims.pids`) get the `packTreeHolders`
rule automatically because they share the function.

This is safe because a claim holder is a yolo launcher or a reaper: a launcher reads only its own
tree and a reaper only unseals and removes its own. Descendants attributed to another claim (those
whose ancestor walk reaches an entry in `others` before `self`) are already excluded today, while
descendants reaching `self` still count as `ours`, and a detached reaper removes its own pid from
`others` and passes `self = 0` so its own descendants are not excluded on account of its claim
either. The holder proof stays as strong as before for every process that is not a claim holder.

### 2.2 The reaper's poll backs off and never schedules a sleep past its bound (`PTR-D2`)

The reaper's requested poll interval starts at `packTreeReapPoll` (2 seconds) and doubles after each
unsuccessful check up to a new package variable `packTreeReapPollMax` (30 seconds): 2, 4, 8, 16,
30, 30 … seconds. Both sit beside `packTreeReapBound` (30 minutes) as package variables so tests
can shorten them.

On each iteration where holders remain, the loop reads `now := r.now()` once. If
`!now.Before(deadline)`, it logs `kept` and exits immediately without sleeping. Otherwise it
computes `remaining := deadline.Sub(now)` and calls `r.sleep(min(wait, remaining))`, then doubles
`wait` capped at `packTreeReapPollMax` (when `packTreeReapPollMax > 0`; if `packTreeReapPollMax > 0`
and the initial `packTreeReapPoll > packTreeReapPollMax`, the initial `wait` is also capped at
`packTreeReapPollMax`).

This clamp bounds only the **requested sleep duration** passed to `r.sleep`; it does not bound
process-table inspection time or OS timer and scheduler wake delay:

- With an injected clock and zero inspection cost over 30 minutes (1800 seconds), the loop requests
  sleeps of 2, 4, 8, 16, and fifty-nine 30-second intervals (sum 1800 seconds: 63 sleeps and 64
  checks, down from 900 sleeps and 901 checks at a fixed 2 seconds).
- With non-zero inspection wall time, there are two end-of-bound cases: if an inspection itself
  finishes at or after `deadline`, `!now.Before(deadline)` triggers immediately and there is no
  final clamped sleep; if an inspection finishes before `deadline` with `deadline.Sub(now) < wait`,
  the clamp shortens that requested sleep to `deadline.Sub(now)` so a 30-second requested interval
  is not scheduled past `deadline` (actual wake and final exit still include OS scheduling delay and
  the final check's inspection time).
- Existing tests that shorten `packTreeReapBound` and `packTreeReapPoll` without lowering
  `packTreeReapPollMax` stay within `packTreeReapBound`, and `packTreeReapBound <= 0` exits without
  sleeping.

At steady state, once the last holder has exited, a subsequent poll observes zero holders and removes
the tree. End-to-end exit latency after the last holder leaves consists of any in-progress
inspection whose stale snapshot still included that holder, up to one requested sleep (capped at 30
seconds) plus OS scheduler wake delay, the post-exit inspection, and `removeSealedTree` duration.
The launch's own settle wait (`packTreeSettlePoll` and `packTreeSettleBound`) is unchanged.

### 2.3 Rejected alternatives

- **One shared reaper for every handed tree.** The claim passes to the reaper as an inherited
  flock descriptor (fd 3). Handing a later launch's claim to a reaper that is already running would
  need a socket passing descriptors (`SCM_RIGHTS`), an election for the single reaper, and a
  handoff race against that reaper's exit. All of that would only save processes that, after
  `PTR-D1` and `PTR-D2`, request a process-table read about twice a minute at steady state. The
  request names bounded non-busy polling as one acceptable form of coalescing.
- **Waking on process exit (kqueue `EVFILT_PROC`).** It cannot see a NEW holder starting, and the
  second account's processes are not necessarily watchable by the host user, so polling would still
  be needed.
- **Stripping the sandbox marker from the reaper's environment.** It closes only the case
  `PTR-D1` already closes, and only for markers yolo knows about; an unreadable environment would
  still count as marked.
- **A shorter `packTreeReapBound`.** It would leave more trees to `yolo prune --apply` without
  changing what a reaper costs while it waits.

## 3. What the build changes

- [`packtreeproof.go`](../../internal/macosuser/packtreeproof.go): `packTreeHolders` checks
  `others[p.PID]` and `(self > 0 && p.PID == self)` before the ancestor walk (skipping `p` while
  still counting descendants of `self` as `ours`).
- [`packtreereap.go`](../../internal/macosuser/packtreereap.go): add `packTreeReapPollMax = 30 * time.Second`;
  in `reapHandedPackTree`, keep removing `os.Getpid()` from `others`, exclude any holder with
  `PID == os.Getpid()`, grow `wait` per [`PTR-D2`](#PTR-D2), and clamp each requested `r.sleep`
  duration to `deadline.Sub(now)`.
- Tests in [`packtreereap_test.go`](../../internal/macosuser/packtreereap_test.go) and
  [`packtreeproof_test.go`](../../internal/macosuser/packtreeproof_test.go), each failing before the
  change:
  - a `reapHandedPackTree` run whose fake table holds only another claim's pid (and one whose fake
    table holds the reaper's own pid) as a sandbox process (`PPID: 1`, started after the anchor)
    removes the tree on its first check without sleeping;
  - a `reapHandedPackTree` run with a lasting holder records the doubling requested sleep sequence
    `2s, 4s, 8s, 16s, 30s, ...` through the injected `sleep`, and when remaining time before
    `deadline` is shorter than `wait` (before `now` reaches `deadline`), clamps that requested sleep
    to `deadline.Sub(now)` and gives up once `!r.now().Before(deadline)`;
  - `packTreeHolders` cells: a process whose own pid is in `others`, and a process whose own pid
    equals `self` (`self > 0`), are not holders even when `Sandbox: true` and started after
    `anchor`, while a descendant of `self` still is.
- [`macos-user-provisioning.md`](../reference/macos-user-provisioning.md): in the same commit as
  the code, the cleanup section's holder definition ("its ancestors include another launch that holds
  a claim") is updated to distinguish a process's own pid exclusion from ancestor attribution —
  stating that a process is excluded when it is itself a claim holder (another claim's pid, the
  current launcher's own pid, or the reaper's own pid) or when its ancestors reach another claim's
  pid before reaching the current launcher (keeping descendants of the current launcher — and of a
  detached reaper, which removes its own pid from `others` and passes `self = 0` — unexcluded on
  account of that claim) — "every two seconds" becomes the deadline-clamped backoff, and a ledger
  row records `PTR-D1` and `PTR-D2` beside `JD-13`. Until the code lands, the reference stays as it
  is, because it describes shipped behavior.

## 4. Verification

The unit tests above run on Linux with injected tables, clocks, and `sleep` hooks; they are what
verifies claim-holder exclusion ([`PTR-D1`](#PTR-D1)) and the exact requested poll schedule and
`deadline.Sub(now)` clamp ([`PTR-D2`](#PTR-D2)). A nested jail cannot run macos-user, so end-to-end
observation on a Mac is a post-land check for the owner's Mac agent: run one `seatbelt-self` launch
with fork builds, and inspect `pgrep -fl 'yolo internal pack-tree-reap'`,
`ps -o pid,ppid,etime,%cpu,command`, and `macos-user-pack-tree-reap.log` while it runs and after it
ends. Those commands observe reaper presence, parent, age (`etime`), CPU usage (`%cpu`), and
terminal log outcomes (`removed`, `already gone`, failure, or `kept` at `packTreeReapBound`); they
do not observe individual poll events or requested sleep durations, because `reapHandedPackTree`
calls `r.sleep` without logging each poll. What to check on the Mac: whether reapers exit once
their holders are gone (logging `removed` or `already gone` to `macos-user-pack-tree-reap.log`) and
whether waiting reapers show lower `%cpu` in `ps` than the 4–5% per process reported before this
change.

Neither decision adds interim holder logging, so do not try to infer a still-running reaper's
current holders from existing output at an interim checkpoint such as two minutes after launch exit:

- `macos-user-pack-tree-reap.log` records a reaper only when it finishes (`already gone`,
  `removed`, a failed removal or process-table read, or `kept` at `packTreeReapBound`, which names
  up to three holders observed on that final read); it writes nothing while a reaper is still
  polling.
- The dim line printed by `handOffPackTree` names up to three holders sampled at hand-off time (a
  historical sample, not a live holder witness), and `handOffPackTreeRemoval` prints no hand-off
  line at all.
- A reaper still alive after a hand-off holder exits may still be held by another holder (whether or
  not it was among the three named at hand-off), may be mid-inspection on a stale snapshot or
  mid-sleep after its last holder exited, or may be executing `removeSealedTree`.

If any reaper remains alive all the way to `packTreeReapBound`, its `kept` line in
`macos-user-pack-tree-reap.log` names up to three holders from its final read. Reapers held by real
running sandbox processes are `JD-13` working as designed; reapers held by non-sandbox host
processes or another false-holder class are a separate follow-up to file.

## 5. Decision Ledger

Both rows are the **designer's decisions**, made in answer to an owner-filed request; neither is
an owner ruling, and the owner may overturn either.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="PTR-D1"></a>`PTR-D1` | **Designer's decision (reversible by owner):** a process whose own pid is in `others` or equals `self` (`self > 0`) is never counted as a holder (while descendants reaching `self` still count as `ours`), and a reaper never counts its own pid (`os.Getpid()`, while keeping `os.Getpid()` out of `others` and passing `self = 0`); one rule in `packTreeHolders` shared by the launch, the reaper and prune, plus reaper self-exclusion in `reapHandedPackTree`. | 2026-12-18 | [§2.1](#21-a-claim-holder-never-holds-another-tree-ptr-d1) | No |
| <a id="PTR-D2"></a>`PTR-D2` | **Designer's decision (reversible by owner):** the reaper's requested poll interval starts at 2 seconds and doubles to a 30-second cap (`packTreeReapPollMax`), with each requested sleep clamped to `deadline.Sub(now)` so no sleep is scheduled past `packTreeReapBound`; the detached hand-off, inherited claim and 30-minute give-up bound of `JD-13` stay, and the current one-process-per-hand-off spawn model is kept. One shared reaper, process-exit notification and a shorter bound are rejected. | 2026-12-18 | [§2.2](#22-the-reapers-poll-backs-off-and-never-schedules-a-sleep-past-its-bound-ptr-d2) | No |
