---
title: "Plan: CLI visual polish — color to guide the eye"
date: 2026-12-08
status: accepted
stage: BUILT
planning-actions: none
next: "Tasks vp1 (669630fb3) and vp2 are built and verified; cli-visual-polish.md is at stage: BUILT"
depends-on:
  - cli-visual-polish.md
tags: [plan, cli, color, polish]
summary: "Tree-grounded implementation plan for the single remaining item in cli-visual-polish.md after the owner's 2026-12-07 ruling on OQ-VP1 (Option A): color the yolo run provisioning progress sub-steps (↳ mise install and ↳ bootstrap) bold cyan under the NO_COLOR gate across container, macos-user, and session reprovisioning callers, update both pinned goldens in that commit, and close out the plan to stage BUILT."
---

# Plan: CLI visual polish — color to guide the eye

**Status:** 2026-12-09 — **BUILT**. Task `vp1` (`669630fb3`, `feat(provision): color provisioning progress sub-steps under NO_COLOR`) landed with the owner's 2026-12-07 ruling on [`OQ-VP1`](cli-visual-polish.md#decision-ledger) Option A (recorded in `355a81b9b`), and Task `vp2` verified the combined packages (`internal/provision`, `internal/cli/run`, `internal/macosuser`, `internal/entrypoint`, `internal/tty`, and `integration`) via `go test -exec true` and targeted `-short` tests (`TestStepAnnounceColorsAndDiffersOnlyByANSI`, `TestBothBackendsComposeParseableScripts`, `TestAnAwkwardWorkspacePathCannotBreakTheScript`, `TestTheConsoleLineHonorsColor`, `TestFirstSessionBytesAreTheGolden`, `TestFinalInternalCmdIsTheGoldenWhenColorIsOn`, `TestTheContainerScriptHonorsNoColor`, `TestProvisioningFailedBannerBindsItsThreeSites`, `TestAccountCrossingArgvsAreByteIdentical`, `TestStageAndAgentShareOneEnvironment`, `TestAFailedMiseInstallStillRunsThisBackendsBootstrap`, `TestTheProvisioningStageHonorsNoColor`, `ToolSkills` tests, `TestASessionWithChangedMiseToolsInstallsThemOnce`, `TestAFailedSessionMiseInstallIsRetriedByTheNextSession`, `TestSessionMiseInstallAnnounceHonorsNoColor`, `TestEveryColorEmitterIsInventoried`, `TestNoPrivateTerminalProbe`, and `TestMacosUserStage*`) and advanced [`cli-visual-polish.md`](cli-visual-polish.md) and this plan to `stage: BUILT`.

**Design:** [`cli-visual-polish.md`](cli-visual-polish.md) (ruled
[`OQ-VP1`](cli-visual-polish.md#decision-ledger) Option A: turn `↳ mise install` and
`↳ bootstrap` bold cyan under the same `NO_COLOR` gate `⚡ Executing` already takes, and update
both pinned goldens in that commit).

**Precedence.** The design wins on behavior. The tree wins on cosmetic facts. This file is advice
and is the first thing to be wrong. Do not reopen [`OQ-VP1`](cli-visual-polish.md#decision-ledger)
Option A. **Stop and report, do not commit**, when: a red test does not fail as the task predicts;
a named file is dirty with someone else's work; a named symbol is gone; the fix needs a file
outside the task's fence; or a gate fails outside the task's scope.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Provisioning steps & wrapper | `internal/provision/provision.go` (`StepAnnounceMiseInstall`, `StepAnnounceBootstrap`, `Stage`, `StageBypassingShims`, `SetupBypassingShims`, `Script`), `internal/provision/provision_test.go` | Shared step definitions and `Script(logPath, setup, color)` which already uses double-quoted `printf` with `\033[1;31m` / `\033[0m` gated on `color bool` |
| Container launch script & golden | `internal/cli/run/command.go` (`setupScript`, `provisionScript`, `scriptSGR`, `scriptColor`, `buildProvisionStage`), `internal/cli/run/command_test.go`, `internal/cli/run/command_nocolor_test.go`, `internal/cli/run/testdata/final_cmd_bash.txt` | `o.scriptColor()` (`!tty.NoColor(o.Getenv)`) already drives `provisioningLine`, `provisionScript`, and `⚡ Executing` (`\033[1;36m` … `\033[0m`) |
| macOS-user provisioning stage & golden | `internal/macosuser/provision.go` (`ProvisionSetup`, `ProvisionScript`), `internal/macosuser/provision_test.go`, `internal/macosuser/provision_toolskills_test.go`, `internal/macosuser/runasgolden_test.go`, `internal/macosuser/testdata/runas_account_argvs.golden.json` | `ProvisionScript(workspace, bootstrapScript, color)` already receives `color` from `!tty.NoColor` over the sandbox env; `YOLO_UPDATE_RUNAS_GOLDEN=1` regenerates the golden in `TestAccountCrossingArgvsAreByteIdentical` |
| Session mise reprovisioning | `internal/entrypoint/misereprovision.go` (`reprovisionMise`), `internal/entrypoint/misereprovision_test.go` | Runs `provision.SetupBypassingShims(provision.StepAnnounceMiseInstall, ...)` using `e *Env` (same `e.Getenv` that `internal/entrypoint/boot.go` passes to `!tty.NoColor(e.Getenv)`) |
| Color-emitter inventory | `internal/tty/inventory_test.go` (`colorEmitters`, `TestEveryColorEmitterIsInventoried`) | Already inventories `internal/provision/provision.go` as governed by the caller's `NoColor` decision |
| macOS-user stage announce contract tests | `integration/macosuserprovision_test.go` (`macosUserStageAnnounceSteps`, `macosUserAnnounceText`, `TestMacosUserStageAnnounceTextIsWhatTheStageEchoes`, `TestMacosUserStageSubsetIsWhatItemSevenReads`) | Short-mode tests (run in `just test-fast`) pinning how runbook item 7 extracts announce text from `macosuser.ProvisionSetup` |

## Map and fences

| Task | Seat | Paths | Scope |
| :--- | :--- | :--- | :--- |
| `vp1` | `build` | `internal/provision/provision.go`, `internal/provision/provision_test.go`, `internal/cli/run/command.go`, `internal/cli/run/command_nocolor_test.go`, `internal/cli/run/testdata/final_cmd_bash.txt`, `internal/macosuser/provision.go`, `internal/macosuser/provision_test.go`, `internal/macosuser/provision_toolskills_test.go`, `internal/macosuser/testdata/runas_account_argvs.golden.json`, `internal/entrypoint/misereprovision.go`, `internal/entrypoint/misereprovision_test.go`, `internal/tty/inventory_test.go`, `integration/macosuserprovision_test.go` | Make `StepAnnounceMiseInstall` and `StepAnnounceBootstrap` color-aware (`printf "\033[1;36m  ↳ …\033[0m\n" >&2` when `color=true`, `printf "  ↳ …\n" >&2` when `color=false`); thread `color` through `run.setupScript`, `macosuser.ProvisionSetup`, and `entrypoint.reprovisionMise`; update both pinned goldens, `inventory_test.go`'s description, and the announce-extraction tests in `integration/macosuserprovision_test.go` in one commit |
| `vp2` | `verify` | `docs/plans/cli-visual-polish.md`, `docs/plans/cli-visual-polish-plan.md` | Verify combined packages pass under `go test -short`; check off the Group B run progress sub-steps item, mark `OQ-VP1` `Built: yes` in the Decision Ledger, and advance both docs to `stage: BUILT` with commit and test evidence |

## Traps

- **Single quotes inside `StageBypassingShims` / `SetupBypassingShims` break the shell.** The
  container wraps the stage body in `YOLO_BYPASS_SHIMS=1 sh -c '…'`. Every quote inside
  `StepAnnounceMiseInstall` and `StepAnnounceBootstrap` MUST be a double quote (`printf "…\n" >&2`),
  never a single quote.
- **Use `printf`, not `echo`, for BOTH `color=true` and `color=false`.** POSIX `sh` (`dash`)
  `echo` does not portably interpret `\033`; `printf "\033[1;36m  ↳ mise install\033[0m\n" >&2`
  works identically in `sh` and `bash`. Using `printf "  ↳ mise install\n" >&2` (rather than
  keeping `echo`) for `color=false` is ALSO required by
  `TestFinalInternalCmdIsTheGoldenWhenColorIsOn` (`internal/cli/run/command_nocolor_test.go`),
  which strips `\033[1;36m`, `\033[1;31m`, `\033[2m`, and `\033[0m` from the `color=true` golden
  and asserts exact byte equality with the `NO_COLOR=1` output.
- **Bold cyan is `\033[1;36m` … `\033[0m`.** Matches `⚡ Executing` in `internal/cli/run/command.go`
  and the escape list already in `TestFinalInternalCmdIsTheGoldenWhenColorIsOn`.
- **`integration/macosuserprovision_test.go` runs under `-short` (`just test-fast`).**
  `TestMacosUserStageSubsetIsWhatItemSevenReads` currently filters announce steps with
  `strings.HasPrefix(step, "echo \"")`, and `macosUserAnnounceText` extracts the quoted string
  assuming `echo "..."`. Update both for the `printf` announce shape (stripping ANSI escapes and
  trailing `\n` when extracting the plain log text, or inspecting the plain `color=false` form),
  while keeping the plain substrings `"  ↳ mise install"` and `"  ↳ bootstrap"` intact so runbook
  item 7's `startup.log` substring checks continue to match both colored and uncolored logs.
- **Keep `internal/entrypoint/misereprovision.go` aligned.** `reprovisionMise` also emits
  `StepAnnounceMiseInstall`; pass `!tty.NoColor(e.Getenv)` (matching `executingLine` in
  `internal/entrypoint/boot.go`) so a session-time mise install honors `NO_COLOR` consistently.
- **Regenerate `runas_account_argvs.golden.json` with the existing helper.** Run
  `YOLO_UPDATE_RUNAS_GOLDEN=1 go test ./internal/macosuser -run '^TestAccountCrossingArgvsAreByteIdentical$'`
  and inspect the diff to verify ONLY `plan/ProvisionArgv` moved, and only at the two announce
  lines.

## Tasks

### Task vp1: Color provisioning progress sub-steps under `NO_COLOR` and update both goldens

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/provision ./internal/cli/run ./internal/macosuser ./internal/entrypoint ./internal/tty ./integration`
- **Criteria:**
  - **c1:** In `internal/provision/provision.go`, `StepAnnounceMiseInstall(color bool) string` and `StepAnnounceBootstrap(color bool) string` emit double-quoted `printf "\033[1;36m  ↳ mise install\033[0m\n" >&2` / `printf "\033[1;36m  ↳ bootstrap\033[0m\n" >&2` when `color` is true and `printf "  ↳ mise install\n" >&2` / `printf "  ↳ bootstrap\n" >&2` when `color` is false (no single quotes, so `StageBypassingShims` / `SetupBypassingShims` stay valid POSIX `sh`). `internal/provision/provision_test.go` exercises both `color=true` and `color=false` through `bash -n` and asserts ANSI-only difference.
  - **c2:** `internal/cli/run/command.go` turns `setupScript` into `setupScript(color bool) string`, passes `color` from `provisionScript(color)` (driven by `o.scriptColor()`, i.e. `!tty.NoColor(o.Getenv)`), and updates `internal/cli/run/testdata/final_cmd_bash.txt` so `TestFirstSessionBytesAreTheGolden` and `TestFinalInternalCmdIsTheGoldenWhenColorIsOn` pass; `TestTheContainerScriptHonorsNoColor` asserts that both `  ↳ mise install` and `  ↳ bootstrap` appear in stderr with ANSI when `NO_COLOR=""` and without ANSI when `NO_COLOR=1`.
  - **c3:** `internal/macosuser/provision.go` threads `color bool` from `ProvisionScript` into `ProvisionSetup` (or `ProvisionSetup(bootstrapScript string, color bool)`), updates `internal/macosuser/provision_test.go` and `internal/macosuser/provision_toolskills_test.go`, and regenerates `internal/macosuser/testdata/runas_account_argvs.golden.json` so `TestAccountCrossingArgvsAreByteIdentical` passes with only `plan/ProvisionArgv`'s two announce lines changed.
  - **c4:** `internal/entrypoint/misereprovision.go` passes `!tty.NoColor(e.Getenv)` to `provision.StepAnnounceMiseInstall`, and `internal/entrypoint/misereprovision_test.go` covers both unset and set `NO_COLOR`.
  - **c5:** `internal/tty/inventory_test.go` updates `colorEmitters["internal/provision/provision.go"]` to note both the failure line and the announce lines, and `integration/macosuserprovision_test.go` updates `macosUserStageAnnounceSteps`, `macosUserAnnounceText`, and `TestMacosUserStageSubsetIsWhatItemSevenReads` for the `printf` announce shape so `go test -short ./integration` passes.

### Task vp2: Verify combined packages and advance `cli-visual-polish` to `stage: BUILT`

- **Seat:** verify
- **After:** vp1
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/provision ./internal/cli/run ./internal/macosuser ./internal/entrypoint ./internal/tty ./integration`
- **Criteria:**
  - **c1:** `go test -short -timeout 120s ./internal/provision ./internal/cli/run ./internal/macosuser ./internal/entrypoint ./internal/tty ./integration` passes cleanly with `vp1` applied.
  - **c2:** `docs/plans/cli-visual-polish.md` checks off the Group B `yolo run` progress sub-steps item, updates the `OQ-VP1` row in the Decision Ledger to `Built: yes`, and advances frontmatter to `stage: BUILT` with commit and test evidence.
  - **c3:** This plan (`docs/plans/cli-visual-polish-plan.md`) is updated to `stage: BUILT` with commit and test evidence.
