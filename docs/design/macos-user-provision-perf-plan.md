---
title: "Implementation plan: macos-user provisioning performance (YOLO-JAIL-49)"
date: 2026-12-11
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute task t4 (combined five-package verification); tasks t1–t3 landed"
depends-on:
  - macos-user-provision-perf.md
tags: [macos-user, provisioning, perf, tracing, readiness, plan]
summary: "Tree-grounded implementation plan for macos-user-provision-perf.md: add attribute-bearing foreign child spans in internal/perf, instrument provision steps and parallelize conflict-free _yolo_ready lanes in internal/provision and internal/entrypoint (keeping golden fixtures green), wire guest/host provision perf handoff and fail-closed no-op fast path in internal/macosuser, and run combined targeted package verification."
---

# Implementation plan: macos-user provisioning performance (YOLO-JAIL-49)

**Status:** 2026-12-11: tasks `t1` (`78557f970`), `t2` (`1936e3346`), and `t3` (`e37ddd152`) have landed; `t4` (combined five-package verification) is pending. **Design:** [`macos-user-provision-perf.md`](macos-user-provision-perf.md).

**Precedence:** The design wins on behavior, the tree wins on cosmetic facts, and this plan is
advice. Do not reopen the settled decisions [`MPP-D1`](macos-user-provision-perf.md#MPP-D1)–[`MPP-D6`](macos-user-provision-perf.md#MPP-D6)
or standing rulings [AR-L3](../reference/agent-program-runtimes.md#ar-l3),
[AR-L4](../reference/agent-program-runtimes.md#ar-l4),
[AR-L5](../reference/agent-program-runtimes.md#ar-l5), and
[JR-D2](../reference/program-readiness.md#JR-D2).

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Host timing & trace collector | `internal/perf/perf.go` (`Log`, `Span`, `Record`, `Span.Child`, `Attr`, `boundAttrs`), `internal/perf/trace.go` (`traceLine`, `TraceSink`) | Nil-safe, best-effort span recorder with JSONL trace sink already supporting `Parent`, `Dur`, `Attrs`, and `k: "record"` |
| Guest-to-host boot perf pattern | `internal/macosuser/bootperf.go` (`clearBootPerf`, `recordBootPerf`, `parseBootPerf`) | Existing pattern for clearing, reading, and recording guest-produced perf logs on both success and failure |
| `macos-user` provision orchestration | `internal/macosuser/orchestrator.go` (`RunMacosUser`, `runProvisionStage`, `programReadinessStageFor`, `launchSteps`), `internal/macosuser/provision.go` (`ProvisionNeeded`, `ProvisionSetup`, `ProvisionScript`, `ProgramReadinessStage`, `FloorStage`), `internal/macosuser/runplan.go` (`BuildRunPlanWithStages`) | Stage admission predicate, confined argv assembly, and step spanning |
| Shared provision step constants | `internal/provision/provision.go` (`Stage`, `Script`, `StepMiseInstall`, `StepRunBootstrapAt`), `internal/provision/toolskills.go` (`StepToolSkills`) | Single shared provision script generator for container and `macos-user` |
| Readiness & launcher generation | `internal/entrypoint/readiness.go` (`declaredReadyPrograms`, `readinessChecks`, `MissingProgramReadiness`, `programRealBin`), `internal/entrypoint/shell.go` (`_yolo_ready`, `BootstrapScript`), `internal/entrypoint/shims.go` (shared `$NPM_CONFIG_PREFIX/.yolo-update.lock` and `$HOME/.local/.yolo-update.lock`) | Program readiness checks, install-only launcher invocation, and prefix lock model |
| Pack install schema | `internal/packdecl/packdecl.go` (`type Install struct`) | Canonical delivery fields (`Kind`, `Bin`, `Package`, `Flags`, `NodeFloor`, `InstallerURL`, `VersionsDir`, `InstallerEnv`, `Formula`, `BrewPath`, `Source`, `Build`, `Produces`, `Patches`, `Follow`, `PatchBranch`, `PackFrom`, `PackRun`, `Prebuilt`, `ForkedBy`) |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `t1` | `build` | `internal/perf/perf.go`, `internal/perf/trace.go`, `internal/perf/perf_test.go`, `internal/perf/trace_test.go` | Add `Log.RecordWith` and `Span.RecordChild` with bounded `Attrs` and explicit `Parent`, and pin them in unit tests |
| `t2` | `build` | `internal/provision/provision.go`, `internal/provision/toolskills.go`, `internal/entrypoint/shell.go`, `internal/entrypoint/readiness.go`, `internal/entrypoint/readiness_test.go`, `internal/provision/provision_test.go`, `internal/cli/run/testdata/final_cmd_bash.txt`, `internal/macosuser/testdata/runas_account_argvs.golden.json` | Emit provision-perf timing lines for `mise_install`, `tool_skills`, `bootstrap`, and `_yolo_ready`, partition `readinessChecks` into conflict-free parallel lanes (bash 3.2 compatible, event-driven tests), and refresh the `provision.Script` golden fixtures in `internal/cli/run` and `internal/macosuser` |
| `t3` | `build` | `internal/macosuser/orchestrator.go`, `internal/macosuser/provision.go`, `internal/macosuser/runplan.go`, `internal/macosuser/provisionperf.go`, `internal/macosuser/provisionstate.go`, `internal/macosuser/provision_test.go`, `internal/macosuser/testdata/runas_account_argvs.golden.json` | Wire `clearProvisionPerf`/`recordProvisionPerf`, host-side `readiness_probe`/`program_probe` spans, and the fail-closed `provision-state.json` no-op fast path; refresh `runas_account_argvs.golden.json` if `ProvisionSetup` changed; pin spans and fast path at production call sites |
| `t4` | `verify` | `internal/perf`, `internal/provision`, `internal/entrypoint`, `internal/macosuser`, `internal/cli/run` | Run the combined hermetic targeted Go test suite across all five touched packages under `tmp-leak-gate.py` |

## Reuse and traps

- **Preserve golden files when `provision.Script` or `ProvisionSetup` changes.** `internal/cli/run/testdata/final_cmd_bash.txt` and `internal/macosuser/testdata/runas_account_argvs.golden.json` pin exact generated shell bytes. `t2` owns refreshing both when `provision.Script` changes; `t3` refreshes `runas_account_argvs.golden.json` again if `ProvisionSetup` changes.
- **Bash 3.2 on macOS.** Never use `wait -n`, associative arrays (`declare -A`), or `EPOCHREALTIME` without a `SECONDS` fallback in generated bootstrap or provision scripts.
- **Event-driven tests only.** For parallel lane execution in `t2`, prove concurrency with a file-based barrier (two lanes each create a marker file and wait for the other's marker before finishing, with a generous hang-guard timeout) — never a sleep or wall-clock race.
- **TMPDIR leak gate.** Run every `go test` under `umask 022 && python3 scripts/tmp-leak-gate.py`.
- **Do not run `uvx vantage-check` directly.** Whenever a doc is edited, run `scripts/vantage-check.sh` as a separate non-hermetic check (it invokes `uvx vantage-check@latest`, which requires network access, and isolates `O_NONBLOCK` from `go test`).

## Tasks

### Task t1: Add attribute-bearing recorded child spans in `internal/perf`

- **Seat:** build
- **After:** none
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 60s ./internal/perf`
- **Criteria:**
  - **c1:** `Log.RecordWith(name string, dur time.Duration, attrs ...Attr)` and `Span.RecordChild(name string, dur time.Duration, attrs ...Attr)` emit `Event{Kind: KindEnd, Recorded: true, Parent: ..., Attrs: boundAttrs(attrs)}` and are nil-safe/no-op when disabled.
  - **c2:** `TraceSink` serializes `parent`, `dur`, and `attrs` on `k: "record"` lines while enforcing `MaxAttrs` and `MaxAttrValueBytes`.
  - **c3:** Unit tests in `internal/perf` pin `RecordWith`, `RecordChild`, nil-safety, and JSONL trace serialization.

### Task t2: Instrument provision steps, parallelize conflict-free `_yolo_ready` lanes, and update script goldens

- **Seat:** build
- **After:** t1
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/provision ./internal/entrypoint ./internal/macosuser ./internal/cli/run`
- **Criteria:**
  - **c1:** Provision stage steps (`mise_install`, `tool_skills`, `bootstrap`) and `_yolo_ready` (`launcher_install` with `program=<bin>`) append `<phase>\t<program>\t<duration_ms>\t<rc>` lines to `<workspace>/.yolo/logs/provision-perf.log` (best-effort, bash 3.2 compatible, never failing the stage on write error).
  - **c2:** `readinessChecks` partitions declared ready programs into conflict-free lanes (`npm` serialized within lane, `native` serialized within lane, `source`/`brew` independent lanes), runs distinct lanes concurrently (capped at 4; `YOLO_SERIAL_PROVISION=1` forces serial), replays outputs and failure summaries in deterministic declaration order, and preserves [AR-L4](../reference/agent-program-runtimes.md#ar-l4), [AR-L5](../reference/agent-program-runtimes.md#ar-l5), and [JR-D4](../reference/program-readiness.md#JR-D4).
  - **c3:** Unit tests in `internal/entrypoint/readiness_test.go` and `internal/provision/provision_test.go` pin per-program perf emission, conflict-free lane partitioning, concurrent execution across distinct lanes (event-driven barrier), serialization within a shared-prefix lane, and deterministic refusal aggregation.
  - **c4:** `internal/cli/run/testdata/final_cmd_bash.txt` and `internal/macosuser/testdata/runas_account_argvs.golden.json` are refreshed for the updated `provision.Script` output so `./internal/cli/run` and `./internal/macosuser` stay green.

### Task t3: Wire `macos_user.provision` child spans and fail-closed no-op fast path

- **Seat:** build
- **After:** t2
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/macosuser ./internal/cli/run`
- **Criteria:**
  - **c1:** `RunMacosUser` / `runProvisionStage` clears and reads `<workspace>/.yolo/logs/provision-perf.log` (`clearProvisionPerf` / `recordProvisionPerf`) and emits child spans (`macos_user.provision.mise_install`, `macos_user.provision.tool_skills`, `macos_user.provision.bootstrap`, `macos_user.provision.launcher_install` with `program=<bin>`) under `macos_user.provision`, plus host-side `macos_user.provision.readiness_probe` and `macos_user.provision.program_probe` (`program=<bin>`).
  - **c2:** Host-side no-op fast path computes the deterministic `inputs_digest` (covering merged `mise_tools`, workspace mise files, all delivery-affecting `packdecl.Install` fields, declared Node floors, and effective prefixes), verifies `<workspace>/.yolo/provision-state.json` and on-disk program snapshots, skips `ProvisionArgv` (with `skipped=true`, `reason=noop_fast_path`) when proven current, fails closed on any mismatch or `YOLO_LAUNCH_UPDATE=1`, and writes the stamp atomically after an exit-0 stage run.
  - **c3:** Targeted unit tests in `internal/macosuser` pin per-program child span emission and the no-op fast path (hit, miss on mutated `mise_tools`, miss on mutated `packdecl.Install`, miss on deleted binary, miss on `YOLO_LAUNCH_UPDATE=1`, miss on corrupt stamp) at the production call sites (`BuildRunPlanWithStages`, `RunMacosUser`, `runProvisionStage`), and golden fixtures stay green.

### Task t4: Verify combined packages

- **Seat:** verify
- **After:** t1, t2, t3
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/perf ./internal/provision ./internal/entrypoint ./internal/macosuser ./internal/cli/run`
- **Non-hermetic doc check (only if docs were edited; requires network for `uvx vantage-check@latest`):** `scripts/vantage-check.sh docs/design/macos-user-provision-perf.md docs/design/macos-user-provision-perf-plan.md`
- **Criteria:**
  - **c1:** All five targeted package suites (`perf`, `provision`, `entrypoint`, `macosuser`, `cli/run`) pass under `-short` and `tmp-leak-gate.py`.
