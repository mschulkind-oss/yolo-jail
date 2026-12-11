---
title: "Seatbelt MachPortRendezvousServer grant for Playwright headless Chromium: build hand-off"
date: 2026-12-11
tags: [plan, macos-user, seatbelt, chromium, playwright, tcb]
summary: "Single-task implementation hand-off to add ChromiumMachRendezvousAllowID in internal/macosuser/seatbeltdeny.go, pin DenyDefaultProfile and BuildRunPlanWithStages in internal/macosuser/seatbeltdeny_test.go, and record MMP-D38 and Mac witness W-CH1 in docs/design/macos-user-model-plan.md."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 to add ChromiumMachRendezvousAllowID in internal/macosuser/seatbeltdeny.go, pin it in internal/macosuser/seatbeltdeny_test.go, and record MMP-D38 and Mac witness W-CH1 in docs/design/macos-user-model-plan.md"
depends-on:
  - seatbelt-chromium-mach-rendezvous.md
  - macos-user-model-plan.md
vantage:
  status-chip: true
---

# Seatbelt `MachPortRendezvousServer` grant for Playwright headless Chromium: build hand-off

**Written against:** `e978456af02c4b9e37602fe6a6bf333431bf612a`, 2026-12-11. Planning only; no
runtime changed by this document. **Design:**
[seatbelt-chromium-mach-rendezvous.md](seatbelt-chromium-mach-rendezvous.md) (`CMR-D1`–`CMR-D3`
settled as designer decisions from an operator request, reversible by the owner). Precedence: the
design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be
wrong. Never twist code to match an overtaken plan.

## Map

| Path | Change |
| :--- | :--- |
| `internal/macosuser/seatbeltdeny.go` | Add exported `ChromiumMachRendezvousAllowID = "chromium-mach-rendezvous-allow"` and helper `chromiumMachRendezvousAllow()`, called unconditionally in `DenyDefaultProfile` right after `posixSemAllow()` and before `networkBlocks(...)` / `closingDenies(hostHome)` ([CMR-D1](seatbelt-chromium-mach-rendezvous.md#CMR-D1), [CMR-D2](seatbelt-chromium-mach-rendezvous.md#CMR-D2)). |
| `internal/macosuser/seatbeltdeny_test.go` | Add unit tests pinning the exact `(allow mach-register mach-lookup ...)` block across minimal, full, and empty `ProfileParams`, placement before `closingDenies` (`service-deny` and `library-keychains-deny`), absence of any bare `(allow mach-register)` or unexpected `mach-register` allow anywhere else in the profile, and production call-site coverage through `BuildRunPlanWithStages` ([CMR-D3](seatbelt-chromium-mach-rendezvous.md#CMR-D3)). |
| `docs/design/macos-user-model-plan.md` | Add implementation decision row `MMP-D38` in [Implementation decisions](macos-user-model-plan.md#implementation-decisions) and numbered Mac witness `W-CH1` under [Mac checks](macos-user-model-plan.md#mac-checks) ([CMR-D3](seatbelt-chromium-mach-rendezvous.md#CMR-D3)). |

## Reuse and traps

- **Mirror `posixSemAllow` (`MMP-D37`)**: follow the same exported test-ID constant, ASCII-only
  rendered SBPL comments, and `;; #seatbelt-test-id:chromium-mach-rendezvous-allow#` marker
  convention in `internal/macosuser/seatbeltdeny.go`, placed immediately after `posixSemAllow()`
  and before `networkBlocks(...)` / `closingDenies(hostHome)`.
- **No mode branching and no new config knob (`CMR-D1`)**: do not inspect `ProfileParams.RunAsUser`
  or add any opt-in config key; `TestDenyDefaultProfileRulesDoNotDependOnTheRunAsUser` pins
  mode-invariance across `seatbelt-self` and `seatbelt-yolo-account`.
- **Exact three prefixes only (`CMR-D2`)**: emit only
  `org.chromium.Chromium.MachPortRendezvousServer.`,
  `com.google.Chrome.MachPortRendezvousServer.`, and
  `com.google.Chrome.for.Testing.MachPortRendezvousServer.` via `global-name-prefix`. Do not add
  other browser channels or any bare `(allow mach-register)`.
- **TCB operating principles**: `internal/macosuser/seatbeltdeny.go` is under `/internal/macosuser/`
  in `.github/CODEOWNERS`. The implementation commit must carry a `TCB-Audit:` trailer naming the
  invariant and test run, and the tests must pin the production call site `BuildRunPlanWithStages`
  in addition to `DenyDefaultProfile` directly.
- **Real-Mac verification never gates Linux landing**: witness `W-CH1` in
  `docs/design/macos-user-model-plan.md` runs on `main` after landing per
  `.pi/skills/mac-handoff/SKILL.md`.
- **No `CHANGELOG.md` edit**: the changelog is written at release time.

## Tasks

### Task t1: Add bounded Chromium `MachPortRendezvousServer` Seatbelt grant, unit tests, and Mac witness `W-CH1`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/macosuser/seatbeltdeny.go`, `internal/macosuser/seatbeltdeny_test.go`, `docs/design/macos-user-model-plan.md`
- **Verify:** `go test -short -timeout 120s ./internal/macosuser && uvx vantage-check docs/design/macos-user-model-plan.md`
- **Criteria:**
  - **c1:** `internal/macosuser/seatbeltdeny.go` defines
    `const ChromiumMachRendezvousAllowID = "chromium-mach-rendezvous-allow"` and renders
    `chromiumMachRendezvousAllow()` unconditionally inside `DenyDefaultProfile` after
    `posixSemAllow()` and before `networkBlocks(...)` / `closingDenies(hostHome)` with ASCII-only
    comments (stating the shared Mach bootstrap namespace honest non-claim), the
    `;; #seatbelt-test-id:chromium-mach-rendezvous-allow#` marker, and the exact
    `(allow mach-register mach-lookup ...)` rule naming only the three `global-name-prefix`
    entries from `CMR-D2`.
  - **c2:** `internal/macosuser/seatbeltdeny_test.go` pins the exact block with all three
    `global-name-prefix` entries across minimal, full, and empty `ProfileParams`, placement before
    `closingDenies` (`service-deny` and `library-keychains-deny`), absence of any bare
    `(allow mach-register)` or unexpected `mach-register` allow anywhere else in the rendered
    profile, and production call-site coverage through `BuildRunPlanWithStages`, while keeping
    `TestDenyDefaultProfileRulesDoNotDependOnTheRunAsUser`,
    `TestDenyDefaultProfileClosingBlockFollowsEveryAllow`, and
    `TestDenyDefaultProfileParensBalance` green.
  - **c3:** `docs/design/macos-user-model-plan.md` records `MMP-D38` in
    `## Implementation decisions` and numbered witness `W-CH1` under `## Mac checks` (covering
    `seatbelt-self` headless Chromium launch, negative `mach-register` check outside the three
    prefixes, outputs to report back, and post-landing execution on `main`), and passes
    `uvx vantage-check docs/design/macos-user-model-plan.md`.
  - **c4:** `go test -short -timeout 120s ./internal/macosuser` passes and the commit carries a
    `TCB-Audit:` trailer naming the invariant and test run.
- **Settled, do not re-open:** `CMR-D1`, `CMR-D2`, `CMR-D3`.
- **Tests first:** Add red-first unit tests in `internal/macosuser/seatbeltdeny_test.go` covering
  both `DenyDefaultProfile` and `BuildRunPlanWithStages` before implementing
  `chromiumMachRendezvousAllow()` in `internal/macosuser/seatbeltdeny.go`.
- **Change:** Implement `ChromiumMachRendezvousAllowID` and `chromiumMachRendezvousAllow()` in
  `internal/macosuser/seatbeltdeny.go`, wire it into `DenyDefaultProfile`, verify unit tests green,
  and add `MMP-D38` and `W-CH1` to `docs/design/macos-user-model-plan.md`.
- **Fence:** Do not add any config key, do not branch on `ProfileParams.RunAsUser` or self vs.
  account mode, do not widen `mach-register` beyond the three prefixes in `CMR-D2`, and do not edit
  `CHANGELOG.md`.
- **Commit:** `feat(macosuser): allow Chromium MachPortRendezvousServer prefixes in Seatbelt profile` (with `TCB-Audit:` trailer)
