---
title: "Implementation plan: remaining declaration-parity work (DP-I16 and DP-B39)"
date: 2026-12-07
status: accepted
stage: BUILT
planning-actions: none
next: "Tasks d1–d3 are built and verified on Linux; run the remaining Mac-only witnesses in declaration-parity.md §11 step 7 and graduate declaration-parity.md into docs/reference/"
depends-on:
  - declaration-parity.md
tags: [confinement, notches, backends, macos-user, parity, plan]
summary: "Tree-grounded implementation plan for the remaining Linux-buildable work in declaration-parity.md: updating the macos-user resources.pids_limit setupcensus notice per DP-I16 to name kern.maxprocperuid and podman-self, closing DP-B39 and stale OQ-DP10 doc references, and graduating declaration-parity.md to stage: BUILT while recording the remaining Mac-only hardware witnesses."
---

# Implementation plan: remaining declaration-parity work (DP-I16 and DP-B39)

**Status:** 2026-12-07 — **BUILT**. Tasks `d1` (`ea7330c69`), `d2` (`50faa6330`), and `d3` (verification and graduation to `stage: BUILT`) have landed and are verified on Linux across `internal/setupcensus`, `internal/macosuser`, `internal/cli`, and `internal/cli/run`. Hardware-only Mac witnesses in [`declaration-parity.md` §11 step 7](declaration-parity.md#11-what-i-would-build-in-order) remain for macOS CI / developer Mac sessions. Written against `95767957c45bcafcd646b7260a221615ba37844d`. **Design:** [declaration-parity.md](declaration-parity.md).

**Precedence:** The design wins on behavior, the tree wins on cosmetic facts, and this plan is advice and first to be wrong. Do not reopen settled rulings [`OQ-DP1`](declaration-parity.md#decision-ledger)–[`OQ-DP9`](declaration-parity.md#decision-ledger) or designer decision [`DP-I16`](declaration-parity.md#DP-I16) ([`OQ-DP10`](declaration-parity.md#OQ-DP10)). Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, a sibling file is dirty, a fix crosses a task fence, or an out-of-scope gate fails.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Setup census & `Warned` notice store | `internal/setupcensus/configkeys.go` (`resources` → `Aspects["pids_limit"]`), `internal/setupcensus/census.go` (`Notice`, `Warning`), `internal/setupcensus/census_test.go`, `internal/setupcensus/guide_test.go` | Single source of truth for per-setup dispositions, `Warned` notice text (`Says`, `Then`, `By`), and automated checking against `userguide/reference/settings-per-setup.md` |
| `macos-user` resource disposition printer | `internal/macosuser/orchestrator.go` (`printResourceDispositions`, `unenforcedResourceKeys`), `internal/macosuser/setupcensus_test.go`, `internal/macosuser/iopriority_test.go` | Runtime caller that prints `setupcensus.Warning(setupcensus.MacosUser, "resources.pids_limit").Line(...)` in launches and dry runs, plus call-site-pinning dry-run tests |
| Resource limit calculation & posture lock | `internal/cli/run/backendcaps.go` (`appliedResourceLimits`, `limitBackendDefault`), `internal/cli/run/posturelock_test.go` | Authoritative Apple Container host-derived `cpus` (half host CPUs, min 2) and `memory` defaults, plus posture-lock table pinning `resources.pids_limit` as `Warned` on `macos-user` |
| CLI config reference & pinning tests | `internal/cli/config_ref.txt` (`machine.resources`), `internal/cli/` | User-facing `yolo config-ref` documentation for `machine.resources.{memory,cpus,pids_limit,io}` |
| Reference & userguide parity docs | `userguide/reference/settings-per-setup.md`, `docs/reference/backend-parity.md`, `docs/reference/macos-user-nix-and-features.md` | Per-setup capability grid (checked by `internal/setupcensus/guide_test.go`) and reference docs currently citing `OQ-DP10` as open |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `d1` | `build` | `internal/setupcensus/configkeys.go`, `internal/setupcensus/census_test.go` (or targeted test file), `internal/macosuser/setupcensus_test.go`, `internal/macosuser/iopriority_test.go` | Update the `macos-user` `resources.pids_limit` `Notice` per `DP-I16` and pin its content and dry-run call site; do not alter its `Warned` disposition, `Notice.Line` formatting, or unrelated keys |
| `d2` | `docs` | `userguide/reference/settings-per-setup.md`, `internal/cli/config_ref.txt`, `docs/reference/backend-parity.md`, `docs/reference/macos-user-nix-and-features.md` | Docs-only updates for `DP-I16` (replacing stale "open question" / `OQ-DP10` references) and `DP-B39` (Apple Container `cpus`/`memory` defaults in `config_ref.txt`); no runtime Go edits |
| `d3` | `verify` | `docs/design/declaration-parity.md`, `docs/design/declaration-parity-plan.md` | Verify combined Linux-testable suites and graduate both design docs to `stage: BUILT`, keeping Mac-only witnesses (`§11` step 7) explicitly recorded as awaiting macOS hardware/CI |

## Reuse and traps

- **Preserve `Notice.Line` headline shape.** `TestMacosUserResourcesLineNamesOnlyWhatIsIgnored` (`internal/macosuser/iopriority_test.go`) asserts `strings.Contains(line, "— pids_limit.")` and `"— cpus, pids_limit."`, which `Notice.Line(keys)` builds from `Says`. Keep `Says` as `"resources are NOT enforced on macos-user"` (or equivalent compatible headline) and place the `kern.maxprocperuid` and `podman-self` explanation in `Then`.
- **Accuracy across both Seatbelt setups.** The old notice body claimed *"the agent runs with your user's own limits"*, which is inaccurate for `seatbelt-yolo-account` (where the agent runs as `_yolojail`). Per [`DP-I16`](declaration-parity.md#DP-I16), `Then` must state macOS's per-UID kernel cap (`kern.maxprocperuid`) accurately for both setups: under `seatbelt-yolo-account` a runaway workload exhausts `_yolojail`'s per-UID slots rather than the human's, whereas under `seatbelt-self` the sandbox runs as the invoking user and shares that user's per-UID cap; and name `podman-self` as the next step for a kernel-enforced per-jail PID cap (Apple Container drops `resources.pids_limit`).
- **Keep `guide_test.go` vocabulary intact.** `internal/setupcensus/guide_test.go` parses the `macos-user` cell of `machine.resources.pids_limit` in `userguide/reference/settings-per-setup.md` and requires it to contain `absent, warns` (matching `setupcensus.Warned`). Updating *"an open question"* to summarize `DP-I16` must keep `absent, warns`.
- **Out of scope here.** The directory-shaped delivery half of `DP-D15` is owned by [`docs/reference/context-mounts.md`](../reference/context-mounts.md). Hardware-only Mac witnesses in [`declaration-parity.md` §11 step 7](declaration-parity.md#11-what-i-would-build-in-order) (`TestMacosUserMemoryGuard`, `TestMacosUserRelaysPortRemaps`, Apple Container `DP-L15`, and the `DP-I15` real `~/.aws` check) cannot run on Linux and remain tracked for macOS CI / developer Mac sessions rather than blocking `stage: BUILT`.

## Tasks

### Task d1: Update `resources.pids_limit` `macos-user` setupcensus notice per `DP-I16`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/setupcensus ./internal/macosuser`
- **Criteria:**
  - **c1:** `internal/setupcensus/configkeys.go` updates `resources` → `Aspects["pids_limit"].MacosUser.Notice` so its text names `kern.maxprocperuid`, accurately distinguishes `seatbelt-yolo-account` (`_yolojail`'s per-UID slots) from `seatbelt-self` (the invoking user's per-UID cap), removes the inaccurate *"the agent runs with your user's own limits"* claim, and names `podman-self` as the next step for a kernel-enforced per-jail PID cap ([`DP-I16`](declaration-parity.md#DP-I16)).
  - **c2:** `resources.pids_limit` keeps its `Warned` disposition on `setupcensus.MacosUser` (`By: "macosuser.printResourceDispositions"`), and `Notice.Line` output continues to satisfy `TestMacosUserResourcesLineNamesOnlyWhatIsIgnored` and `TestTheOrchestratorPrintsTheCensusLines`.
  - **c3:** Unit tests in `internal/setupcensus/` and `internal/macosuser/` pin that the `resources.pids_limit` notice names `kern.maxprocperuid` and `podman-self` (and distinguishes `seatbelt-yolo-account` from `seatbelt-self`) and that `RunMacosUser`'s dry-run call site (`printResourceDispositions`) emits those words.

### Task d2: Update user-facing and reference docs for `DP-I16` and `DP-B39`

- **Seat:** docs
- **After:** d1
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/setupcensus ./internal/cli`
- **Criteria:**
  - **c1:** `userguide/reference/settings-per-setup.md` updates the `machine.resources.pids_limit` `macos-user` cell (replacing *"an open question"* while keeping `absent, warns` so `internal/setupcensus/guide_test.go` passes) and its `[^mures]` footnote to reflect [`DP-I16`](declaration-parity.md#DP-I16) (`kern.maxprocperuid` across `seatbelt-yolo-account` vs `seatbelt-self`, and `podman-self` for a kernel-enforced per-jail PID cap).
  - **c2:** `internal/cli/config_ref.txt` updates `machine.resources` so `pids_limit` on `macos-user` names `kern.maxprocperuid` and `podman-self` ([`DP-I16`](declaration-parity.md#DP-I16)), and fixes [`DP-B39`](declaration-parity.md#55-doc-drift-the-same-failure-in-a-different-file) so `cpus` (and `memory`) accurately state Apple Container's host-derived defaults (half host CPUs, min 2, for `cpus`; host-derived memory default for `memory`) matching `appliedResourceLimits` in `internal/cli/run/backendcaps.go`.
  - **c3:** `docs/reference/backend-parity.md` and `docs/reference/macos-user-nix-and-features.md` update their `OQ-DP10` references to cite settled decision [`DP-I16`](declaration-parity.md#DP-I16) (naming `kern.maxprocperuid` and `podman-self`).

### Task d3: Verify Linux-testable suites and graduate `declaration-parity` to `stage: BUILT`

- **Seat:** verify
- **After:** d1, d2
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/setupcensus ./internal/macosuser ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** Targeted tests across `internal/setupcensus`, `internal/macosuser`, `internal/cli`, and `internal/cli/run` pass with `d1` and `d2` combined (including `guide_test.go`, `setupcensus_test.go`, `iopriority_test.go`, and `posturelock_test.go`).
  - **c2:** `docs/design/declaration-parity.md` is updated to `stage: BUILT`, its `Status:` header, [`DP-B39`](declaration-parity.md#55-doc-drift-the-same-failure-in-a-different-file) row, and [`DP-I16`](declaration-parity.md#DP-I16) Decision Ledger row record the landed build, and its `next:` names only the remaining Mac-only witnesses in [`§11` step 7](declaration-parity.md#11-what-i-would-build-in-order) plus eventual graduation into `docs/reference/`.
  - **c3:** `docs/design/declaration-parity-plan.md` is updated to `stage: BUILT` with `Status:` recording Tasks `d1`–`d3` landed.
