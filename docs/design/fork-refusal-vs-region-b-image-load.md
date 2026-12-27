---
title: "Fork-build refusal before the image step vs. concurrent Region B startup DAG"
date: 2026-12-27
status: draft
stage: DESIGN
next: "Owner ruling on OQ-FR1"
tags: [design, launch, concurrency, dag, patched-forks]
summary: "Commit e082ac073 moved the fork-build slot (FORK) into Region B's concurrent startupDAG beside PLAN -> IMG (DAG-D2), contradicting PF-D77 and PF-D84's rule that fork patch/build failures refuse before the image step. That contradiction leaves TestAPatchFailureWithABuildToRunRefusesTheLaunch red on trunk 0135b4977 and blocks unrelated changes whose affected test set includes internal/cli/run."
vantage:
  status-chip: true
---

# Fork-build refusal before the image step vs. concurrent Region B startup DAG

**Status:** 2026-12-27. Draft opened to record a verified contradiction on trunk `0135b4977` between
standing patched-fork refusal rulings ([`PF-D77`](../reference/patched-forks.md#PF-D77),
[`PF-D84`](../reference/patched-forks.md#PF-D84)) and the landed Region B concurrent startup DAG
([`DAG-D2`](concurrent-startup-dag.md#DAG-D2), `e082ac073`). Nothing in this document is built yet.

> **In short.** On trunk `0135b4977`, `TestAPatchFailureWithABuildToRunRefusesTheLaunch` in
> `internal/cli/run/patchfailures_test.go` fails because `e082ac073` moved
> `runForkBuildSlotAndRefusals` into Region B's concurrent `regionDAG` (`FORK`) alongside
> `PLAN -> IMG` (`autoLoadImage`) without adding `FORK` to `IMG`'s dependencies. The test pins
> [`PF-D77`](../reference/patched-forks.md#PF-D77) and [`PF-D84`](../reference/patched-forks.md#PF-D84)'s
> requirement that a fork patch failure refuses **before the image step**, whereas
> [`DAG-D2`](concurrent-startup-dag.md#DAG-D2) intentionally runs `FORK` and `IMG` in parallel and
> cancels `IMG`'s context on fork refusal. Reconciling those two contracts requires an owner ruling
> ([OQ-FR1](#OQ-FR1)).

**Why it matters.** Because `internal/cli/run` imports `internal/prune` (and most other internal
packages), a red test in `internal/cli/run` fails `go-affected` (`runAffectedCmd` in
`tools/devgate/affected.go`) for unrelated work such as Podman image-reaping fixes in
`internal/prune/probes.go`. When an unchanged base commit touches no Go files, `selectAffected` in
`tools/devgate/affected.go` returns `mode == "skip"` and `runAffectedCmd` exits `0`, so diff-gated
base replay does not surface the trunk failure either.

**Cost.** Settling [OQ-FR1](#OQ-FR1) decides a single targeted follow-up in `internal/cli/run/` and
its matching reference/design prose (`docs/reference/patched-forks.md` or
`docs/design/concurrent-startup-dag.md`). No user-facing config keys, CLI flags, or recovery
hatches change.

**Needs your ruling:** [OQ-FR1](#OQ-FR1).

**Reads with:** [`patched-forks.md`](../reference/patched-forks.md#PF-D77)
([`PF-D77`](../reference/patched-forks.md#PF-D77), [`PF-D81`](../reference/patched-forks.md#PF-D81),
[`PF-D84`](../reference/patched-forks.md#PF-D84)),
[`pi-extensions.md`](../reference/pi-extensions.md#OQ-PPX3)
([`OQ-PPX3`](../reference/pi-extensions.md#OQ-PPX3)), and
[`concurrent-startup-dag.md`](concurrent-startup-dag.md#DAG-D2)
([`DAG-D2`](concurrent-startup-dag.md#DAG-D2) and Slice 2).

---

## 1. The verified contradiction on trunk `0135b4977`

Two settled documents in the tree make opposing claims about when a fresh container launch may
enter the image-load step (`autoLoadImage`):

1. **Before-image refusal ([`PF-D77`](../reference/patched-forks.md#PF-D77), [`PF-D81`](../reference/patched-forks.md#PF-D81), [`PF-D84`](../reference/patched-forks.md#PF-D84), [`OQ-PPX3`](../reference/pi-extensions.md#OQ-PPX3)):**
   - Maintainer ruling [`PF-D77`](../reference/patched-forks.md#PF-D77) (paired with
     [`OQ-PPX3`](../reference/pi-extensions.md#OQ-PPX3), *"if a build fails, of course that's
     fatal"*) states that a fresh jail launch refuses before booting, *"decided at the fork-build
     slot before the image step, naming the ways back."*
   - [`PF-D84`](../reference/patched-forks.md#PF-D84) states: *"A jail launch prints every
     patch-failure block as soon as the build slot ends, before the image step, and refuses."*
   - Both `TestAPatchFailureWithABuildToRunRefusesTheLaunch` and
     `TestAFailedNewerBuildRefusesTheLaunch` in `internal/cli/run/patchfailures_test.go` pin that
     contract directly against `Run`: they inject `servingForkWithFailure` (or a failed newer build)
     and an `o.autoLoad` hook setting `imaged = true`, and fail the test if `argv != nil || imaged`.

2. **Concurrent `FORK` and `PLAN -> IMG` ([`DAG-D2`](concurrent-startup-dag.md#DAG-D2), Slice 2, landed in `e082ac073`):**
   - [`DAG-D2`](concurrent-startup-dag.md#DAG-D2) (a designer's decision, open to owner overturn)
     replaced the ad-hoc image prewarm helper retired in `e082ac073` by moving `runForkBuildSlotAndRefusals` into
     Region B's `regionDAG` (instantiated in `internal/cli/run/run.go` from `startupDAG`, declared
     in `internal/cli/run/startupdag.go`) as node `FORK` (`Order: 0`, no `Deps`) beside `PLAN`
     (`Order: 2`) -> `IMG` (`Order: 3`, `Deps: []string{"PLAN"}`).
   - In `internal/cli/run/run.go`, `IMG` invokes `v.autoLoadImage` with `v.imageContext = ctx` so
     that a `FORK` refusal cancels `IMG`'s context instead of waiting for `FORK` to succeed before
     `IMG` starts.
   - Because `PLAN -> IMG` runs concurrently with `FORK`, `IMG` can reach `o.autoLoad` and set
     `imaged = true` before `FORK` finishes refusing and cancels `ctx`. The container is still never
     started (`argv == nil`), and the patch-failure error block is still printed, so the refusal
     still stops the launch — but `imaged` is `true`, failing
     `internal/cli/run/patchfailures_test.go`.

Verified directly on clean `HEAD` `0135b4977`:

```text
$ go test -v -run TestAPatchFailureWithABuildToRunRefusesTheLaunch ./internal/cli/run
patchfailures_test.go:66: args ["tool"]: the launch went on to the image (true) or the container (false):
--- FAIL: TestAPatchFailureWithABuildToRunRefusesTheLaunch
```

## 2. Secondary effect on unrelated `internal/prune` changes

The Podman image-reaping audit in `internal/prune/probes.go` (`PruneOldImages`, `pruneOldImages`)
does not touch fork builds or Region B startup scheduling, and its standing retention rulings
([`OQ-DF3`](../reference/disk-footprint.md#why-its-this-way),
[`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way),
[`OQ-LS3`](../reference/image-retention.md#why-its-this-way)) have no open conflict. Because
`internal/cli/run` imports `internal/prune`, `runAffectedCmd` in `tools/devgate/affected.go` runs
`./internal/cli/run` whenever `internal/prune/probes.go` changes and hits the pre-existing
`TestAPatchFailureWithABuildToRunRefusesTheLaunch` failure above. Answering [OQ-FR1](#OQ-FR1) alone
does not change runtime code or gate-replay behavior: it settles which contract governs so a
separate follow-up build change can reconcile `internal/cli/run/run.go` or
`internal/cli/run/patchfailures_test.go` and clear that test failure on trunk. The separate
`go-affected` base-replay skip (`selectAffected` returning `mode == "skip"` and `runAffectedCmd`
exiting `0` in `tools/devgate/affected.go` when no Go files changed between `base` and `head`) —
which prevented trunk-obstacle replay from reproducing the failure on untouched base `0135b4977` —
is outside [OQ-FR1](#OQ-FR1) and is not changed by any of its options, nor does fixing this test
establish that no other unrelated failure exists in `./internal/cli/run`.

## 3. Open questions

1. 💬 **OQ-FR1: On a fresh container launch, may Region B's `IMG` node (`autoLoadImage`) start concurrently with `FORK` (`runForkBuildSlotAndRefusals`) and stop via context cancellation on a fork refusal, or must fork patch/build refusals complete before `IMG` starts?**

   Standing rulings [`PF-D77`](../reference/patched-forks.md#PF-D77) and
   [`PF-D84`](../reference/patched-forks.md#PF-D84) require fork patch-failure and failed-build
   refusals to happen before the image step, which `TestAPatchFailureWithABuildToRunRefusesTheLaunch`
   and `TestAFailedNewerBuildRefusesTheLaunch` in `internal/cli/run/patchfailures_test.go` assert
   via `if argv != nil || imaged`. Designer decision [`DAG-D2`](concurrent-startup-dag.md#DAG-D2)
   Slice 2 (landed in `e082ac073`) runs `FORK` and `PLAN -> IMG` concurrently in `regionDAG`
   (`internal/cli/run/run.go`) and cancels `IMG`'s context when `FORK` refuses, which makes those
   tests fail on trunk `0135b4977`.

   - **Option A — Keep `FORK` and `IMG` concurrent (`DAG-D2`) and amend `PF-D77`/`PF-D84` to "cancel `IMG` and refuse before booting".**
     Keep `regionDAG`'s current edges (`FORK` parallel with `PLAN -> IMG`) so slow fork builds and
     image loads overlap on the critical path. Amend [`PF-D77`](../reference/patched-forks.md#PF-D77)
     and [`PF-D84`](../reference/patched-forks.md#PF-D84) so the invariant is that a fork refusal
     cancels `IMG`'s context, prints the refusal block, and never starts the container, and update
     `TestAPatchFailureWithABuildToRunRefusesTheLaunch` and `TestAFailedNewerBuildRefusesTheLaunch`
     in `internal/cli/run/patchfailures_test.go` to assert container refusal and context
     cancellation rather than `!imaged`.
   - **Option B — Restore strict before-image refusal (`PF-D77`/`PF-D84`) by making `IMG` wait on `FORK`.**
     Add `"FORK"` to `IMG`'s `Deps` in `internal/cli/run/run.go` (`Deps: []string{"PLAN", "FORK"}`)
     and amend [`DAG-D2`](concurrent-startup-dag.md#DAG-D2) Slice 2 accordingly. Keeps
     `patchfailures_test.go` and [`PF-D84`](../reference/patched-forks.md#PF-D84) unchanged and
     guarantees zero image-load work on any fork refusal, at the cost of serializing image loads
     behind `launch.fork_builds` (1.2 to 26.9 s in [`concurrent-startup-dag.md`](concurrent-startup-dag.md)).
   - **Option C — Split fast refusal checks ahead of Region B while keeping slow builds concurrent.**
     Refuse already-recorded patch/build failures and missing-build conditions serially in the
     Serial Gate before `regionDAG` starts, while keeping live fork builds in `FORK` parallel with
     `PLAN -> IMG`. Preserves `!imaged` for recorded failures and overlap for fresh builds, at the
     cost of splitting `runForkBuildSlotAndRefusals` (`internal/cli/run/buildslot.go`) into a
     pre-check and a build phase.

   <!-- vantage: question id=OQ-FR1 leaning="Option A — keep FORK and PLAN -> IMG concurrent under DAG-D2, cancel IMG on fork refusal, and update PF-D84 and patchfailures_test.go so the invariant is cancellation plus zero container start rather than !imaged." -->

   _Leaning:_ Option A — keep `FORK` and `PLAN -> IMG` concurrent under
   [`DAG-D2`](concurrent-startup-dag.md#DAG-D2), cancel `IMG` on fork refusal, and update
   [`PF-D84`](../reference/patched-forks.md#PF-D84) and `internal/cli/run/patchfailures_test.go` so
   the invariant is cancellation plus zero container start rather than `!imaged`.

   **Answer:**
   > _(empty — fill in when decided)_

## 4. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="FR-D1"></a>**FR-D1** | *Designer decision (2026-12-27; reversible by the owner).* Record the trunk `0135b4977` contradiction between [`PF-D77`](../reference/patched-forks.md#PF-D77)/[`PF-D84`](../reference/patched-forks.md#PF-D84) and [`DAG-D2`](concurrent-startup-dag.md#DAG-D2) Slice 2 (`e082ac073`) as [OQ-FR1](#OQ-FR1) without altering the unrelated Podman image-reaping request (`internal/prune/probes.go`). **Rejected alternative:** silently weakening `patchfailures_test.go` or `DAG-D2` without an owner ruling on the contradicted maintainer rule [`PF-D77`](../reference/patched-forks.md#PF-D77). | 2026-12-27 | [§1](#1-the-verified-contradiction-on-trunk-0135b4977), [§3](#3-open-questions) | Not built (awaits [OQ-FR1](#OQ-FR1)) |
