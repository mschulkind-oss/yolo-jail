---
title: "Provision launcher installs that share an install prefix: keep them serial, or change how they run"
date: 2026-12-18
status: draft
stage: DESIGN
next: "Owner ruling on OQ-SPL1"
tags: [provisioning, readiness, launchers, perf, macos-user]
summary: "The request to parallelize independent launcher_install steps is already built (MPP-D6). The serial time left in provision sits in the npm and native lanes, whose programs share one install prefix and one non-blocking update lock. Shortening those lanes means changing MPP-D6 or the launcher lock contract, which needs an owner ruling."
design-audit:
  content-sha256: "60d2fa2b3d4780666c89d95e2b67d40845bdf96627f2048a542d524aaff6193a"
  open-oqs:
    - OQ-SPL1
---

# Provision launcher installs that share an install prefix: keep them serial, or change how they run

**Status:** 2026-12-18. Draft prompted by an operator request (Flapboard
`YOLO-JAIL-122-mac-launch-slow-captures-scheduler`). Nothing in this document is built. Facts were checked
against the trunk at `933ab27b3`.

> **In short.** The request asks yolo to run *independent* `launcher_install` steps in provision at the
> same time. yolo already does that: since `1936e3346`, program readiness runs in lanes, up to four at
> once ([MPP-D6](macos-user-provision-perf.md#MPP-D6)). The 14 steps the Mac trace shows running one
> after another are the steps yolo keeps serial on purpose. Every npm program installs into one shared
> prefix, and every native program into another, each guarded by one non-blocking update lock. Making
> those steps overlap changes a design decision and a launcher rule, so it is a question for the owner.

**Why it matters.** The operator measured `provision` at 34.7 s on a `seatbelt-self` launch, across 14
`launcher_install` steps of about 6.7 s each. Without a change to how the shared-prefix lanes run, that
time stays.

**Cost.** Each option other than A changes the generated launcher scripts or the lane rule. Those are
rendered on every backend, so the change reaches container jails as well as `macos-user`.

**Needs your ruling:** [OQ-SPL1](#OQ-SPL1).

**Reads with:** [`macos-user-provision-perf.md`](macos-user-provision-perf.md#42-conflict-free-lane-partitioning)
(the lane design and [MPP-D6](macos-user-provision-perf.md#MPP-D6)),
[`no-fallback.md`](../reference/program-delivery/no-fallback.md#exceptions-and-adjacent-rules-pd-nf4pd-nf8)
(a busy update lock is not a failure, [PD-NF5](../reference/program-delivery/rulings.md#PD-NF5)), and
[`launcher-update-per-jail-start.md`](../reference/launcher-update-per-jail-start.md#LU-D1) (a launcher
checks for an update once per jail start).

---

## 1. What is already built

Terms used here:

- **Readiness act:** the part of the generated bootstrap script that runs each selected pack's program
  launcher in install-only mode before the agent starts. Each call is one `launcher_install` step in
  the provision timings.
- **Lane:** a group of readiness calls that must run one after another because they share an install
  prefix. Different lanes may run at the same time.
- **Install prefix:** the directory a program installs into. All npm programs share
  `$NPM_CONFIG_PREFIX`; all native programs share `$HOME/.local`.

The tree already does what the request's second step asks for independent steps:

- `readinessChecks` in `internal/entrypoint/readiness.go` builds one `_yolo_ready` call per program.
  `readyLanes` groups them: one lane for all npm programs, one for all native programs, and one lane
  each for every source or brew program.
- `parallelReadinessChecks` runs the lanes as background jobs, at most `maxReadyLanes` (4) at a time.
  It uses no `wait -n`, so it works under the stock macOS `/bin/bash` 3.2.
- Each call writes its output and failure summary to its own slot in a staging directory.
  `_yolo_ready_replay` in `internal/entrypoint/shell.go` replays them in declaration order, so output
  and refusals read the same as a serial run. `YOLO_SERIAL_PROVISION=1` forces the serial order.
- `readinessChecks` is the only caller. It feeds `BootstrapScript`, which both the container entrypoint
  and `macos-user` provisioning run, so both paths share the lane behavior.
- Tests in `internal/entrypoint/readiness_test.go` pin it: `TestReadyLanesPartitionByInstallPrefix`,
  `TestDistinctReadinessLanesRunConcurrently`, `TestAProgramsLaneSerializesProgramsSharingAPrefix`,
  `TestParallelReadinessAggregatesFailuresInDeclarationOrder`, and
  `TestReadinessLanesHonorTheSerialSwitchAndTheCap`.

The `launcher_install` step name in the operator's trace comes from the same commit that added lanes
(`1936e3346`; the phase list is in `internal/provision/provision.go`). So the trace was taken on a build
that already had lanes, and the steps it shows as serial were serial by design.

## 2. Why the remaining steps are serial

Each npm launcher takes `$NPM_CONFIG_PREFIX/.yolo-update.lock`, and each native launcher takes
`$HOME/.local/.yolo-update.lock`, through `_take_lock` in `internal/entrypoint/shims.go`. The lock is
non-blocking. A launcher that cannot take it does not wait: it prints "another update is in progress"
and runs the installed copy ([PD-NF5](../reference/program-delivery/rulings.md#PD-NF5)).

If two npm launchers ran at once, the second would skip its update, or its cold install, instead of
waiting. That is why [MPP-D6](macos-user-provision-perf.md#MPP-D6) keeps each shared-prefix lane serial
and rejects both running every program at once and switching to a blocking lock. MPP-D6 is a designer
decision the owner may overturn; PD-NF5 is an implementation decision under the owner's
[PD-NF1](../reference/program-delivery/rulings.md#PD-NF1) ruling.

## 3. What is not known

The tree does not say what the 6.7 s per step is spent on. It could be a cold `npm install`, the
once-per-jail-start update check ([LU-D1](../reference/launcher-update-per-jail-start.md#LU-D1)), or
launcher start-up under `sandbox-exec`. The `launcher_install` timing line records the program, its
duration and its exit status, but not which lane it ran in or which branch the launcher took. Which
option below pays off depends on that answer.

## 4. Open questions

1. 💬 **OQ-SPL1: Should yolo shorten the npm and native lanes that still run serially in provision, and if so, how?**

   On the operator's `seatbelt-self` launch, 14 `launcher_install` steps took 34.7 s in a row. They are
   the programs that share an install prefix, which [MPP-D6](macos-user-provision-perf.md#MPP-D6)
   keeps serial so that no launcher loses the non-blocking update lock.

   - **Option A — Keep MPP-D6 and close the request as built.** Add only the missing measurement: the
     `launcher_install` line also records the lane and the branch the launcher took (cold install,
     update check, or nothing due). The next slow trace then shows where the time goes. No launcher
     behavior changes.
   - **Option B — Split the check from the install.** Within a shared-prefix lane, run every
     launcher's update check at the same time without the lock. Then run only the installs that are
     due, one at a time, under the lock. PD-NF5 and the lock stay as they are for installs. This saves
     time only when most of the 6.7 s is the check. It needs a new check-only launcher mode on every
     backend.
   - **Option C — One install call per prefix.** The npm lane passes every due package to a single
     `npm install -g` while holding the lock once. This saves npm's start-up cost per package. One
     failing package then fails the whole batch, so per-program failure reporting
     ([PD-NF1](../reference/program-delivery/rulings.md#PD-NF1)) needs a retry or split step.
   - **Option D — One install prefix per program.** Each npm or native program gets its own prefix and
     lock, so every program becomes its own lane and the cap of 4 governs. This is the largest change:
     PATH, receipts, disk use and existing homes all move.

   <!-- vantage: question id=OQ-SPL1 leaning="Option A — keep MPP-D6 and add lane and branch attributes to launcher_install, because the tree cannot tell yet whether B, C or D would save the 6.7 s per step." -->

   _Leaning:_ Option A — keep MPP-D6 and add lane and branch attributes to `launcher_install`, because
   the tree cannot tell yet whether B, C or D would save the 6.7 s per step.

   **Answer:**
   > _(empty — fill in when decided)_

## 5. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
|---|---|---|---|---|
| <a id="SPL-D1"></a>**SPL-D1** | *Designer decision (2026-12-18, from the operator's request; reversible by the owner).* The request's "independent `launcher_install` steps" are the lanes [MPP-D6](macos-user-provision-perf.md#MPP-D6) already runs at the same time, so nothing new is built for them. The serial npm and native lanes are not independent and wait on [OQ-SPL1](#OQ-SPL1). **Rejected alternative:** treating every program as independent, which reopens the lock collision MPP-D6 rejected. | 2026-12-18 | [§1](#1-what-is-already-built), [§2](#2-why-the-remaining-steps-are-serial) | Not built (no build owed) |
