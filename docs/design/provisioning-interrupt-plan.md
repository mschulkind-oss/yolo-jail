---
title: "Implementation plan: provisioning interrupt reporting (OQ-PLW1 Option B)"
date: 2026-12-07
status: accepted
stage: BUILT
planning-actions: none
next: "None: all tasks built and verified"
depends-on:
  - provisioning-interrupt.md
tags: [provisioning, diagnostics, happy-path, interrupts, logging, plan]
summary: "Tree-grounded implementation plan for OQ-PLW1 Option B in provisioning-interrupt.md: add StageInterruptedStatus (83) and a log-writability append probe to provision.Script, handle StageInterruptedStatus in macosuser.runProvisionStage without blaming permissions or disk space, update the two verbatim script goldens, and verify across provision, macosuser, cli/run, and entrypoint."
---

# Implementation plan: provisioning interrupt reporting (OQ-PLW1 Option B)

**Status:** 2026-12-07. Written against `fbc32399f8ad0702ffbb54dabdfe899262b97280` (with the owner's `OQ-PLW1` Option B ruling recorded on `main` in `2194e0a31`). Built 2026-12-10: `p1` in `aa02abeed`, `p2` in `ce33246a8`, and `p3` verified the combined packages at `720072da2` (evidence in the design doc's [Appendix A](provisioning-interrupt.md#appendix-a-evidence)). **Design:** [`provisioning-interrupt.md`](provisioning-interrupt.md).

**Precedence:** The design wins on behavior, the tree wins on cosmetic facts, and this plan is advice and first to be wrong. Do not reopen the owner's [`OQ-PLW1`](provisioning-interrupt.md#decision-ledger) Option B ruling or the bounded exit-status contract in [`provisioning-interrupt.md` §3](provisioning-interrupt.md#3-behavior-contract). Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, a sibling file is dirty, a fix crosses a task fence, or an out-of-scope gate fails.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Provisioning stage script & bounded statuses | `internal/provision/provision.go` (`StageRefusedStatus` `79`, `StageAbortedStatus` `80`, `StageLogFailedStatus` `81`, `StageYoloMissingStatus` `82`, `RefusedStatus` `78`, `FailedMarker`, `Script`, `logFailure`) | Single shared generator for both container and `macos-user` provisioning stages, plus all bounded exit-status constants |
| Provisioning stage unit & TTY tests | `internal/provision/provision_test.go` (`runStage`, `runStageColor`), `internal/provision/provision_tty_linux_test.go` | Executes generated `Script` through real `bash` with the test `yolo` binary and asserts exit codes, stderr, log contents, and non-prompting behavior |
| Log writer (`log-append`) | `internal/cli/logsink.go` (`runInternalLogAppend`) | Supports `--reset`, `--tee` (32 KiB chunks), and plain append; exits `1` on read/write error, `2` on usage error, or `128+N` on signal |
| `macos-user` provisioning classifier | `internal/macosuser/orchestrator.go` (`runProvisionStage`, `guestBinGoneStop`, `Deps.sayFailed`, `RunMacosUser`) | Classifies bounded `provision.Stage*Status` codes before legacy `FailedMarker` fallback; suppresses duplicate failure lines when `Deps.Ending` is true |
| `macos-user` stage outcome tests | `internal/macosuser/provision_test.go` (`TestScriptOutcomesReachRunProvisionStage`, `assertScriptOutcome`), `internal/macosuser/provisionguestbin_test.go` | End-to-end execution of `provision.Script` through `macosuser.runProvisionStage` with a fake `yolo` logger |
| Container stage runner | `internal/entrypoint/jailmain.go` (`runProvisionStage`, `sessionGate.provision`) | Ignores `SIGINT` while the stage runs and records any non-zero stage status as `outcomeRefused`; needs no code change |
| Verbatim `provision.Script` goldens | `internal/cli/run/testdata/final_cmd_bash.txt` (pinned by `internal/cli/run/command_test.go`, `command_nocolor_test.go`, `provisioningbanner_test.go`) and `internal/macosuser/testdata/runas_account_argvs.golden.json` (pinned by `internal/macosuser/runasgolden_test.go`) | Byte-for-byte golden snapshots embedding `provision.Script` output |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `p1` | `build` | `internal/provision/provision.go`, `internal/provision/provision_test.go`, `internal/provision/provision_tty_linux_test.go` | Add `StageInterruptedStatus = 83`, track marker/probe append failure separately from `_plog`, emit the interrupt message on writable-log writer failure, and cover all Option B branches and TTY non-prompting with tests; do not touch `macosuser`, `entrypoint`, or goldens |
| `p2` | `build` | `internal/macosuser/orchestrator.go`, `internal/macosuser/provision_test.go`, `internal/macosuser/testdata/runas_account_argvs.golden.json`, `internal/cli/run/testdata/final_cmd_bash.txt` | Handle `StageInterruptedStatus` in `macosuser.runProvisionStage`, update `TestScriptOutcomesReachRunProvisionStage` for the Option B `--tee` vs unwritable-log distinction, add interrupt coverage (both `Deps.Ending` false and true), and refresh the two verbatim `Script` goldens; do not alter `entrypoint` or unrelated `macosuser`/`cli/run` behavior |
| `p3` | `verify` | `docs/design/provisioning-interrupt.md`, `docs/design/provisioning-interrupt-plan.md` | Run the combined verification suite across `provision`, `macosuser`, `cli/run`, and `entrypoint`, confirm all observable done conditions hold, and advance the design doc and plan to `stage: BUILT` with commit and test evidence |

## Reuse and traps

- **Separate marker/probe writability from `_plog`.** Today `Script` runs `printf "PROVISIONING FAILED (exit %s)\n" "$_prc" | <appendLog> || _plog=1`, which conflates the `--tee` writer's exit status (`_plog`) with the marker append's exit status. Track the marker append in its own variable (for example `_pmark=0` / `|| _pmark=1`):
  - `_prc == 78` (`RefusedStatus`) still exits `StageRefusedStatus` (`79`) first, regardless of `_plog` or `_pmark`.
  - When `_prc != 0`: if `_pmark != 0`, the log is genuinely unwritable → `logFailure` (`StageLogFailedStatus = 81`); else if `_plog != 0`, the marker append succeeded so the log is writable → print the interrupt message to stderr and exit `StageInterruptedStatus` (`83`) before the `[Y/n]` prompt; else (`_plog == 0 && _pmark == 0`) fall through to the ordinary red failure line and `[Y/n]` prompt.
  - When `_prc == 0 && _plog != 0`: append a non-empty line distinct from `FailedMarker` (e.g., `PROVISIONING INTERRUPTED (writer exit %s)\n`) through `appendLog`. Non-empty is mandatory because a zero-byte write can succeed on a full disk (`ENOSPC`), and distinct from `PROVISIONING FAILED` is mandatory so it does not trip `jailcontent.ReadProvisioningFailed`. If the probe succeeds → print the interrupt message and exit `StageInterruptedStatus` (`83`); if it fails → `logFailure` (`StageLogFailedStatus = 81`).
  - Initial `--reset` failure remains `logFailure` (`StageLogFailedStatus = 81`).
- **Existing `TestScriptOutcomesReachRunProvisionStage` `"tee failure"` fixture trap.** In `internal/macosuser/provision_test.go`, `assertScriptOutcome`'s fake `yolo` logger fails `--tee` when `FAIL_LOG=tee`, but its `*)` branch only fails when `FAIL_LOG=marker`. Under Option B, a `--tee`-only failure whose subsequent probe append succeeds is the **interrupted writer** case (`StageInterruptedStatus = 83`), whereas a genuinely unwritable log during `--tee` fails both `--tee` and the subsequent append (`StageLogFailedStatus = 81`). Update the fixture to test both cases explicitly rather than weakening either assertion.
- **Keep `StageInterruptedStatus` out of the `"never ran"` fallback.** In `internal/macosuser/orchestrator.go`, `runProvisionStage` must handle `rc == provision.StageInterruptedStatus` before the `vetoed` / `"never ran — launching anyway"` check, returning `false` and reporting through `deps.sayFailed` (so `Deps.Ending` still suppresses duplicate output on host `Ctrl-C`, while an interrupt without `Deps.Ending` prints an interrupt stop rather than permissions-and-disk guidance or `"never ran"`).
- **Preserve `guestBinGoneStop` on missing guest `yolo`.** When guest `yolo` is missing (`exit 127`), both `--tee` and the marker/probe append fail with `127`, so `Script` still exits `StageLogFailedStatus` (`81`) and `macosuser.runProvisionStage` still runs `guestBinGoneStop`.
- **Golden bytes and `dquoteEscape`.** Both `internal/cli/run/testdata/final_cmd_bash.txt` and `internal/macosuser/testdata/runas_account_argvs.golden.json` embed `provision.Script` verbatim (and `command_nocolor_test.go` derives its non-color expectation from `final_cmd_bash.txt`). Keep any log path interpolation in `Script` passed through `dquoteEscape` (or omit the path in the interrupt message, which only needs *"Provisioning interrupted — run yolo again to continue."*).
- **No `entrypoint` code changes.** `internal/entrypoint/jailmain.go` already drops `SIGINT` during `runProvisionStage` and records any non-zero stage exit status (including `83`) as `outcomeRefused` in `sessionGate.provision`.

## Tasks

### Task p1: Add `StageInterruptedStatus` and Option B log-writability probe in `internal/provision`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/provision`
- **Criteria:**
  - **c1:** `internal/provision/provision.go` defines `StageInterruptedStatus = 83` (updating the reserved-range comment from `79–82` to `79–83`) and a helper (e.g. `logInterrupted()`) that prints an interrupt message naming `yolo` as the next step (*"Provisioning interrupted — run yolo again to continue."*) to stderr without mentioning `.yolo` permissions or disk space, and exits `StageInterruptedStatus`.
  - **c2:** `provision.Script` implements [`OQ-PLW1`](provisioning-interrupt.md#decision-ledger) Option B:
    - initial `--reset` failure still prints `logFailure` and exits `StageLogFailedStatus` (`81`);
    - when `_prc != 0`: the `FailedMarker` append result is tracked separately from `_plog`; `RefusedStatus` (`78`) still exits `StageRefusedStatus` (`79`) unconditionally; if the marker append failed, `Script` exits `StageLogFailedStatus` (`81`) with `logFailure`; else if `_plog != 0`, `Script` prints the interrupt message and exits `StageInterruptedStatus` (`83`) without reaching the `[Y/n]` prompt;
    - when `_prc == 0 && _plog != 0`: `Script` appends a non-empty line distinct from `FailedMarker` (e.g. `PROVISIONING INTERRUPTED (writer exit %s)\n`) to `startup.log`; if that append succeeds it prints the interrupt message and exits `StageInterruptedStatus` (`83`), and if it fails it prints `logFailure` and exits `StageLogFailedStatus` (`81`).
  - **c3:** Unit tests in `internal/provision/provision_test.go` (and `provision_tty_linux_test.go` for the interactive TTY non-prompting proof) cover:
    - interrupted `--tee` writer with `_prc != 0` (e.g. `141`) and writable log → exits `StageInterruptedStatus` (`83`), stderr reports interrupt and does NOT mention *"Provisioning log could not be written"*, permissions, or disk space, and at a TTY does NOT prompt `[Y/n]` or reach the target;
    - interrupted `--tee` writer with `_prc == 0` and writable log → appends a non-empty line without `FailedMarker`, exits `StageInterruptedStatus` (`83`), and does NOT reach the target;
    - genuinely unwritable log (failed `--reset`, failed marker append when `_prc != 0`, and failed `--tee` + failed probe append when `_prc == 0`) → still prints `logFailure` and exits `StageLogFailedStatus` (`81`);
    - `RefusedStatus` (`78`) with a failing writer/log → still exits `StageRefusedStatus` (`79`).

### Task p2: Handle `StageInterruptedStatus` in `macos-user` and update provisioning goldens

- **Seat:** build
- **After:** p1
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/macosuser ./internal/cli/run`
- **Criteria:**
  - **c1:** `runProvisionStage` in `internal/macosuser/orchestrator.go` handles `rc == provision.StageInterruptedStatus` before the `vetoed` / `"never ran"` fallback: it reports an interrupted stop via `deps.sayFailed` (without naming `.yolo` permissions or disk space, and suppressed when `Deps.Ending` is true) and returns `false` so the agent is not started.
  - **c2:** `internal/macosuser/provision_test.go` updates `TestScriptOutcomesReachRunProvisionStage` / `assertScriptOutcome` to cover both an interrupted `--tee` writer with writable log (`StageInterruptedStatus`, `wantContinue: false`, no permissions/disk guidance) and a genuinely unwritable log during `--tee` (`StageLogFailedStatus`, `wantContinue: false`, permissions/disk guidance), plus a test pinning that `runProvisionStage` on `StageInterruptedStatus` returns `false`, never falls through to `"never ran"`, and respects `Deps.Ending`.
  - **c3:** `internal/macosuser/provisionguestbin_test.go` continues to pass (`guestBinGoneStop` still fires for `StageLogFailedStatus` when staged `yolo` is missing).
  - **c4:** `internal/cli/run/testdata/final_cmd_bash.txt` and `internal/macosuser/testdata/runas_account_argvs.golden.json` are updated to match the new `provision.Script` output, and all tests in `./internal/macosuser` and `./internal/cli/run` pass.

### Task p3: Verify combined packages and advance `provisioning-interrupt` to `stage: BUILT`

- **Seat:** verify
- **After:** p1, p2
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/provision ./internal/macosuser ./internal/cli/run ./internal/entrypoint`
- **Criteria:**
  - **c1:** `go test -short -timeout 120s ./internal/provision ./internal/macosuser ./internal/cli/run ./internal/entrypoint` passes cleanly with `p1` and `p2` combined.
  - **c2:** `docs/design/provisioning-interrupt.md` and `docs/design/provisioning-interrupt-plan.md` are updated to `stage: BUILT` with the commit SHA, date, and test evidence, and `OQ-PLW1`'s Decision Ledger `Built` column is updated from `Not built` to built.
