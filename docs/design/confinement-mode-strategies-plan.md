---
title: "Confinement mode strategies: build hand-off"
date: 2026-12-05
tags: [plan, confinement, setups, security, podman, seatbelt, v0.23]
summary: "Tree-grounded hand-off for the four build slices of confinement-mode-strategies.md: the host-yolo-account key census in internal/render (CMS-D2), the rootful Linux podman-self launch disclosure and briefing line (CMS-D3), the checked-in posture-lock test over seven posture surfaces (CMS-D1), and the user-guide strategy summary with its cross-link."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t5 (correct the two stale rootful-ownership claims in settings-per-setup.md); t1–t4 have landed"
depends-on:
  - confinement-mode-strategies.md
---

# Confinement mode strategies: build hand-off

**Design stamped at:** `55196de74b0999ca7461fe28bbc4b53457d42459` (2026-12-05)

**Progress (re-grounded at `e11f5c098237`, 2026-12-05):** t1 landed as `a0334abcb`, t2 as
`05dfdaf44`, t3 as `55e859437`, and t4 as `24ddd79ea`. t4 added the
[what each setup protects](../../userguide/guides/confinement.md#what-each-setup-protects) section
and its link from the settings page, but left the two rootful claims t2 made false. Those are now
[Task t5](#task-t5-correct-the-stale-rootful-ownership-claims), the only work left. At this base,
[`userguide/reference/settings-per-setup.md`](../../userguide/reference/settings-per-setup.md)'s
rootful row of "Who owns the files the agent writes in my repo?" still says "nothing warns you", and
its `own-rootless` footnote still says "the launch does not say so".

**Written against:** `55196de74b0999ca7461fe28bbc4b53457d42459`, 2026-12-05. Planning only; no
runtime changed by this document. **Design:**
[confinement-mode-strategies.md](confinement-mode-strategies.md) (`CMS-D1`–`CMS-D3` settled; all
three are designer decisions from 2026-12-04, reversible by the owner). Precedence: the design wins
on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never
twist code to match an overtaken plan. Stop and report without committing if a named seam
disappears, a proposed red test is not red for the stated reason, someone else's file is dirty, a
fix crosses a task's fence, or an out-of-scope gate fails.

A **posture surface** (a term this plan coins) is one of the seven value sets the design's
[§5 Slice 1](confinement-mode-strategies.md#5-implementation-specification-build-slices) names:
values whose change alters what a setup enforces. The **posture lock** (the design's term) is the
checked-in Go table that pins them.

## Map

| Path | Change |
| :--- | :--- |
| `internal/render/configkeys.go` | Gains `hostYoloAccountConfigKeys`, a census of every live top-level config key under `host-yolo-account` (`CMS-D2`). |
| `internal/render/fieldset.go` | Gains `HostYoloAccountFields()`, the `FieldSet` carrying that census. |
| `internal/render/configkeys_test.go` | Gains `TestHostYoloAccountConfigKeyCensusIsTotal` and its phantom-key and reason siblings. |
| `internal/cli/run/assemble.go`, `internal/cli/run/ctxmounts.go` | The container launch path prints one rootful-podman disclosure when `o.rootfulPodmanHost(rt)` is true (`CMS-D3`). |
| `internal/cli/run/prepare.go`, `internal/cli/run/backendlimits.go` | The briefing's `BackendLimits` gains the matching standing-limit line under the same predicate. |
| `internal/cli/run/` (new test files) | A rootful-disclosure test (t2) and the posture-lock test (t3). |
| `userguide/guides/confinement.md`, `userguide/reference/settings-per-setup.md` | A per-setup boundary and non-goals summary, linked from the settings table (t4); the rootful-ownership row and footnote corrected (t5). |

## Reuse and engineering choices

- **Constraint (census stays four columns):** `CMS-D2` keeps `internal/setupcensus` to its four
  confined setups (`setupcensus.Setups()`, `internal/setupcensus/census.go`). The
  `host-yolo-account` census lives beside `hostConfigKeys` in `internal/render`; do not add
  columns to `settings-per-setup.md`.
- **Constraint (reuse the existing predicate):** `CMS-D3` reuses
  `(*Options).rootfulPodmanHost(rt)` (`internal/cli/run/ctxmounts.go`). It already excludes macOS,
  nested launches and an unparsed `podman info`, so no new rootful probe is written. Its
  `parity: NotApplicable` marker already satisfies `backendparity_test.go`; a new `rt ==` branch
  needs its own marker.
- **Constraint (disclosure is not suppressible):** The rootful line goes through `out.print` like
  `rwMountDisclosure` and the nested-launch warning in `assemble.go`; no flag or env var hides it
  ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), `TestTheLaunchHasNoQuietFlag`).
- **Constraint (one test package):** The posture lock lives in `internal/cli/run`, which already
  imports `internal/setup`, `internal/render`, `internal/setupcensus`, `internal/macosuser` and
  `internal/hostcas`, and can call the unexported `(*Options).podmanNestingArgs`
  (`assemble_parts.go`), `appliedResourceLimits` and `acROBindsFloor` (`backendcaps.go`). No new
  package and no exported test hooks.
- **Advice (lock table shape):** One Go literal per posture surface, keyed so a failure names the
  surface, the setup or key, the locked value and the live value, and ends by pointing at the
  design's [§4](confinement-mode-strategies.md#4-posture-change-control-rule). Each locked row may
  carry a trailing `// why:` comment; a changed row must.
- **Advice (seatbelt IDs):** Extract deny IDs from `macosuser.DenyDefaultProfile` output with the
  same `#seatbelt-test-id:<id>#` pattern `internal/macosuser/seatbeltdenies_test.go` uses, rather
  than reaching into unexported deny tables.

## Traps and gates common to every implementation task

- **Call-site rule:** Every new test fails when its production call site is deleted (AGENTS.md,
  Testing). For t2 that means driving the launch path, not only a helper's return.
- **Event-driven tests:** No sleeps or elapsed-time bounds as pass conditions.
- **Temp-dir hygiene:** `just test-fast` runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()`,
  `testtmp.ChildEnv` and `testtmp.ShortDir()`.
- **Nested-jail blindness:** A nested jail forces `--userns=host`, so it can never show the rootful
  line (the predicate excludes `inContainer()`). t2 is settled by unit tests and, for a live
  witness, a real rootful Linux host; report `podman info --format '{{.Host.Security.Rootless}}'`
  with any live claim.
- **Narrative captures:** If t2's line lands in a captured launch stream, re-record the affected
  `internal/cli/run` narrative fixture with its update flag and review the diff. The base's red
  `TestCheckNarrativeWithOneAgentPack` (`internal/cli/check`) is a trunk failure; do not repair it
  inside these tasks.
- **Gates per task:** targeted `go test -short -timeout 600s <packages>`; `just format`;
  `uvx vantage-check` for docs. Full `just check-ci` runs once at landing.

## Tasks

### Task t1: host-yolo-account config-key census in internal/render (CMS-D2)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/render/configkeys.go`, `internal/render/fieldset.go`, `internal/render/configkeys_test.go`
- **Verify:** `go test -short -timeout 600s ./internal/render -run 'ConfigKeyCensus|HostYoloAccount'`
- **Criteria:**
  - **c1:** `hostYoloAccountConfigKeys` classifies every key in `config.TopLevelConfigKeys()` as `KeyHonored`, `KeyNotApplicable` or `KeyUnbuilt`, each with a one-sentence reason naming its reader or why it is inert under `Unconfined: true` account mode.
  - **c2:** `HostYoloAccountFields()` returns a `FieldSet` whose `ConfigKey` answers from that census; its pack-kind answers match `HostFields()` unless a stated reason differs.
  - **c3:** `TestHostYoloAccountConfigKeyCensusIsTotal` fails naming any unclassified key, mirroring `TestHostConfigKeyCensusIsTotal`; a phantom-key test and an every-entry-has-a-reason test mirror theirs.
  - **c4:** Deleting the census map entry for any live key turns the total test red.
- **Change:** Add the map, the constructor and the three tests.
- **Fence:** No change to `internal/setupcensus`, `settings-per-setup.md` or any launch path; `host-yolo-account` runtime autonomy is out of scope.
- **Commit:** `feat(render): census every config key under host-yolo-account`

### Task t2: Rootful Linux podman-self launch disclosure and briefing line (CMS-D3)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/cli/run/assemble.go`, `internal/cli/run/ctxmounts.go`, `internal/cli/run/prepare.go`, `internal/cli/run/backendlimits.go`, `internal/cli/run/backendlimits_test.go`
- **Creates:** `internal/cli/run/rootfuldisclosure_test.go`
- **Verify:** `go test -short -timeout 600s ./internal/cli/run -run 'Rootful|BackendLimits|Parity'`
- **Criteria:**
  - **c1:** When `o.rootfulPodmanHost(rt)` is true, the container launch prints exactly one line saying podman is rootful on this host, so files created in `/workspace` are owned by host root, host package caches are not aliased, and host-loopback forwarding is unavailable; the line names the next step (rootless podman) per the happy-path principle.
  - **c2:** Under the same predicate the briefing's `BackendLimits` carries a matching line in the agent's voice; the existing `backendLimits` callers keep their output otherwise.
  - **c3:** Tests drive the production launch path with injected `podmanFacts` for rootful (`Rootless=false`: line and briefing entry present), rootless (`Rootless=true`: absent), nested (`inContainer()` true: absent) and unparsed `podman info` (absent).
  - **c4:** Deleting the `out.print` call or the `BackendLimits` append turns a test red.
- **Change:** One disclosure constant or helper beside `rwMountDisclosure`, its print in the assembly path, and the briefing append.
- **Fence:** No refusal and no new hatch (`CMS-D3` rejected option B); no change to `rootfulPodmanHost`'s predicate.
- **Commit:** `feat(run): disclose a rootful podman host at launch and in the briefing`

### Task t3: Checked-in posture-lock test over seven posture surfaces (CMS-D1)

- **Seat:** test-write
- **After:** t1, t2
- **Waits on questions:** none
- **Scope:** `internal/cli/run/`
- **Creates:** `internal/cli/run/posturelock_test.go`
- **Verify:** `go test -short -timeout 600s ./internal/cli/run -run 'PostureLock'`
- **Criteria:**
  - **c1:** The lock pins `setup.Buildable(s, goos, nil)` outcomes for every `setup.BuiltIns()` entry under `linux` and `darwin`.
  - **c2:** It pins `render.ProfileFor(k)` primitives and `AgentAutonomy` for every `render.Kind` (`KindUnset`, `KindJail`, `KindGuest`, `KindHost`, `KindPreview`), plus `JailProfile(true)`, `JailProfile(false)`, `GuestProfileMacOS()`, `GuestProfileLinux()` and `HostProfile()`.
  - **c3:** It pins `render.HostFields()` and `render.HostYoloAccountFields()` dispositions over `packdecl.KnownKinds()` and `config.TopLevelConfigKeys()`.
  - **c4:** It pins the exact `setupcensus` `Disposition` for every `setupcensus.Setups()` entry across config keys, pack kinds and aspects, so `Refused`→`Warned`/`Honored` or `Warned`→`Dropped` fails.
  - **c5:** It pins the `#seatbelt-test-id:` deny-ID set of `macosuser.DenyDefaultProfile` under `TmpPrivate` and `TmpShared`, each with and without `HostSoftware`.
  - **c6:** It pins the security flags (`--security-opt`, `--userns`, `--uidmap`, `--gidmap`, `--cap-add`, `--device`, `--runtime`) `podmanNestingArgs` emits for the standard, NVIDIA GPU and nested branches; the flag names `appliedResourceLimits` emits per backend; and `acROBindsFloor`.
  - **c7:** It pins the `hostcas.Stores` store names and host-relative cache paths.
  - **c8:** Every mismatch message names the surface, the setup or key, the locked and live values, and points at the design's [§4 control rule](confinement-mode-strategies.md#4-posture-change-control-rule); flipping any one locked value turns the test red.
- **Change:** Test file only; lock values are recorded from the tree as built by t1 and t2.
- **Fence:** No production change; if recording a value shows a posture that contradicts the design's [§2](confinement-mode-strategies.md#2-confinement-strategies-by-setup) or [§3](confinement-mode-strategies.md#3-hard-refusals-degraded-fallbacks-and-unsupported-paths), stop and report rather than locking it.
- **Commit:** `test(run): lock every confinement posture surface`

### Task t4: User-guide strategy summary and settings cross-link

- **Seat:** docs
- **After:** t3
- **Waits on questions:** none
- **Scope:** `userguide/guides/confinement.md`, `userguide/reference/settings-per-setup.md`
- **Status:** landed as `24ddd79ea`.
- **Verify:** `uvx vantage-check userguide/guides/confinement.md userguide/reference/settings-per-setup.md` and `go test -short -timeout 600s ./internal/setupcensus ./internal/cli/run -run 'Guide|PostureLock'`
- **Criteria:**
  - **c1:** `confinement.md` gains a short per-setup section stating, for `podman-self`, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account` and `yolo host`, what the setup protects and what it intentionally does not, in learner voice and consistent with the design's [§2](confinement-mode-strategies.md#2-confinement-strategies-by-setup).
  - **c2:** The section mentions the rootful podman disclosure t2 added.
  - **c3:** `settings-per-setup.md` links that section without changing its four-column tables, and `internal/setupcensus/guide_test.go` stays green.
- **Change:** Prose and one link.
- **Fence:** No code change; no design-ID or `docs/design/` path in user-guide prose.
- **Commit:** `docs(userguide): summarize each setup's boundary and non-goals`

### Task t5: Correct the stale rootful-ownership claims

- **Seat:** docs
- **After:** t4
- **Waits on questions:** none
- **Scope:** `userguide/reference/settings-per-setup.md`
- **Verify:** `uvx vantage-check userguide/reference/settings-per-setup.md`, `go test -short -timeout 600s ./internal/setupcensus -run Guide`, and `rg -n 'nothing warns you\. Your editor|launch does not say so' userguide/` printing nothing
- **Criteria:**
  - **c1:** The `podman` / Linux, rootful row of "Who owns the files the agent writes in my repo?" no longer says that nothing warns. It says the files belong to `root`, that the launch prints one line naming rootful podman, and that the editor cannot save them.
  - **c2:** The `[^own-rootless]` footnote no longer says the launch does not say so. It says a rootful podman makes the owner the host's root, that the launch says so in one line, and that rootless podman (podman run as your own user) is the fix.
  - **c3:** The wording agrees with `rootfulPodmanDisclosure` in `internal/cli/run/backendlimits.go`, in learner voice, with no design ID or `docs/design/` path.
  - **c4:** The page's tables keep their four setup columns and rows, and `internal/setupcensus/guide_test.go` stays green.
- **Change:** Two corrected sentences.
- **Fence:** No code change; no other page.
- **Commit:** `docs(userguide): say the launch names a rootful podman host`
