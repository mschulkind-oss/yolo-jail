---
title: "Implementation plan: container provisioning subspans"
date: 2026-12-23
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute tasks p1-p5 in order: share the provision-perf contract, emit the four missing timings, wire the container reader, update the reference, then verify the combined packages"
depends-on:
  - container-provision-subspans.md
tags: [container, provisioning, perf, tracing, plan]
summary: "Tree-grounded implementation plan for reading the jail's provision-perf.log into container provisioning subspans: share the bounded parser with macos-user, time the four currently uncovered steps, clear and read the log safely at the container launch boundaries, and document and verify the result."
---

# Implementation plan: container provisioning subspans

**Status:** 2026-12-23. Planning only; no runtime behavior changed by this document. **Design:**
[`container-provision-subspans.md`](container-provision-subspans.md) (`CPS-D1`–`CPS-D5`).
Precedence: the design wins on behavior; the live tree wins on cosmetic facts; this plan is the
first thing to revise if a named seam has moved. Do not reopen the settled decisions or turn the
best-effort timing path into a launch gate.

## Existing foundations — reuse, do not rebuild

| Area | Tree paths | What to reuse |
| :--- | :--- | :--- |
| Timing-file owner | `internal/provision/provision.go` (`ProvisionPerfLog`, `PerfLogEnv`, `TimedStep`, the shared stage steps) | One path and wire format already owned by the package imported by both container and `macos-user` backends. |
| Existing writers | `internal/provision/provision.go`, `internal/entrypoint/shell.go`, `internal/entrypoint/programphaseperf.go` | `mise_install`, `tool_skills`, `bootstrap`, and one `launcher_install` row per program are already emitted best-effort. |
| macos-user reader | `internal/macosuser/provisionperf.go`, called by `runProvisionStage` in `internal/macosuser/orchestrator.go` | Clear-before-run, read-on-success-or-failure, and attribute-bearing child records already demonstrate the handoff. Its parser and phase list move to `internal/provision`. |
| Container reader | `internal/cli/run/jailperf.go` (`jailPerfReader`, `snapshotJailPerf`, `recordBoot`, `recordProvision`) | The fresh-launch snapshot, jail-writable-state confinement, 1 MiB read cap, and first-session completion boundary. |
| Safe workspace-state access | `internal/paths/statefile.go` (`OpenStateDirRoot`, `OpenRegularFileBeneath`) | Refuse linked/non-regular jail input and open it beneath the `.yolo` root without following a leaf link. |
| Timing recorder | `internal/perf/perf.go` (`Log.RecordWith`, `Span.RecordChild`) | Nil-safe completed records carrying bounded attributes. Container step records have no parent; macos-user steps remain children of `macos_user.provision`. |
| Generated script contracts | `internal/cli/run/testdata/final_cmd_bash.txt`, `internal/macosuser/testdata/runas_account_argvs.golden.json` | Exact generated-shell fixtures change when a `provision.Step` gains timing. |
| Slow-step output | `internal/cli/run/launchprogress.go` (`coveredByBootLine`) and the sink in `internal/cli/run/runcmd.go` | The jail has already announced its slow provisioning work; suppress notices for the foreign subspans while retaining the one `container.provision` notice. |

## Scope and fences

- The launcher reads only `<workspace>/.yolo/logs/provision-perf.log`; it does not add lines to
  `.yolo-perf.log` or `startup.log`, and it does not invent another timing source.
- The eight accepted phases are exactly `store_prune`, `mise_install`, `tool_skills`,
  `venv_precreate`, `bootstrap`, `font_cache`, `node_floors`, and `launcher_install`.
- A timing failure is silent and cannot alter a launch's status, prompt, retry, attach behavior,
  or stage ordering. A clear failure only disables step attribution for that launch.
- An attach records no provision steps. A fresh container launch clears before keeper startup and
  reads only after the existing `container.provision` record has been proved.
- The parser is shared, but the backends keep their present parent relationship: macos-user uses
  a child of `macos_user.provision`; container uses top-level recorded spans with no parent.
- This plan does not optimize provisioning, split individual `mise` tools, time bootstrap
  subcommands beyond the accepted phases, or add a flag, config key, or environment variable.

## Reuse and traps

- **Pin callers, not just helpers.** Parser tests alone cannot prove the launcher reads or clears
  the file. Drive the complete `jailPerfReader`/`Run` handoff for the container path and the
  generated `BootstrapScript` for in-jail writers.
- **Do not trust the jail file.** Clear through an `os.Root` on `<workspace>/.yolo`, treating a
  missing file as cleared and removing a leaf link rather than its target. Open the read as a
  regular, no-follow file beneath the same root. Read no more than the last 1 MiB, drop a partial
  or malformed line, and never let a read/parse error affect launch control flow.
- **A stale line is worse than a missing span.** If the pre-boot clear fails, the reader must carry
  no readable step path for that launch. If the stage's total is not recorded, do not record any
  step even if a file was written.
- **Keep one parser and phase list.** Remove the private phase map, parser, and parsed-line shape
  from `internal/macosuser/provisionperf.go` rather than maintaining a container copy. The shared
  parser must enforce the complete schema, not only tab count.
- **Preserve stage semantics.** `TimedStep` already captures the wrapped command's status and
  returns it. Use that wrapper (or the bootstrap's equivalent millisecond helper) around the
  store prune, venv precreate, font cache, and all Node floor checks without changing which step
  runs or what status reaches the stage wrapper.
- **Node floors are one phase.** Start once before the generated floor checks and emit one
  `node_floors` line even when there are no checks. Its status is 1 only when a floor remains
  unmet; otherwise it is 0. The bootstrap's final refusal status remains `RefusedStatus`.
- **Refresh generated fixtures deliberately.** `setupScript` exactness is pinned by
  `final_cmd_bash.txt`; macos-user's generated argv is pinned separately. A writer task is not done
  if either golden drifts unnoticed.
- **Use the current package-scoped leak gate.** `Justfile`'s `test-fast` recipe runs
  `go run -mod=vendor ./tools/devgate packages run --leak-gate --batch-size 40 ...`. To scope it to
  these four affected packages, put the runner options first, the `go test` command before `--`,
  and the exact package list after `--`. Set `--batch-size 4` for that handoff run: devgate then
  executes one batch while still validating each requested package against the tree's Git-visible
  Go files. Run the event-driven/call-site tests with `t.TempDir` and the existing temp helpers;
  no sleeps or elapsed-time pass bounds are needed.

## Task map

| Task | Seat | Primary paths | Result |
| :--- | :--- | :--- | :--- |
| `p1` | build | `internal/provision/provision.go`, `internal/provision/provision_test.go`, `internal/macosuser/provisionperf.go`, `internal/macosuser/provisionperf_test.go` | Own and share the complete bounded provision-perf schema; migrate macos-user without changing its spans. |
| `p2` | build | `internal/provision/provision.go`, `internal/entrypoint/shell.go`, `internal/entrypoint/nodefloorrefusal_test.go`, `internal/provision/provision_test.go`, generated goldens | Emit the four missing phase rows while preserving status and ordering. |
| `p3` | build | `internal/cli/run/jailperf.go`, `internal/cli/run/run.go`, `internal/cli/run/launchprogress.go`, `internal/cli/run/jailperf_test.go`, `internal/cli/run/phaseprogress_test.go` | Clear, safely read, and attribute the container file at fresh-launch boundaries; keep terminal notices unchanged. |
| `p4` | docs | `docs/reference/perf-logging.md`, companion plan/design | Reconcile the public timing reference with the accepted design and implementation. |
| `p5` | verify | affected Go packages, companion plan/design | Run combined targeted verification and the companion-doc check. |

## Tasks

### Task p1: Share the provision-perf schema and bounded parser

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `internal/provision` owns the accepted phase list, the parsed timing-line type, the 80-line limit, and a parser for the existing four-field tab format. Exactly four fields are required; `duration_ms` is an unadorned decimal integer from 0 through 24 hours; `rc` is an unadorned whole-number exit status representable by the type; and CRLF is accepted without making `\r` part of a field.
  - **c2:** The program field is exactly `-` for the seven stage-wide phases. For `launcher_install` it is 1–64 bytes from letters, digits, `.`, `_`, `+`, `@`, and `-`; the parsed representation distinguishes no program from a named program without exposing an invalid sentinel.
  - **c3:** Unknown phases and all malformed, negative, out-of-range, overlong, or program/phase-mismatched rows are dropped. Only the first 80 valid rows are returned, preserving file order and preserving valid duplicates (one `launcher_install` record per program invocation).
  - **c4:** `internal/macosuser/provisionperf.go` uses the shared parser/list for `macos_user.provision.<phase>` records and its existing phase/program/rc attributes. Deleting the shared parser call breaks a production call-site test, and tests still prove stale-file clearing and recording on refusal.
- **Verify:** `go test -short -timeout 120s ./internal/provision ./internal/macosuser`
- **Fence:** Do not change writer bytes or the container launch path in this task.

### Task p2: Emit timings for store prune, venv precreate, font cache, and Node floors

- **After:** p1
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `provision.StepPruneStore` and `provision.StepRunVenvPrecreate` are wrapped with the existing whole-second `TimedStep` convention as phases `store_prune` and `venv_precreate`, with program `-`. Their original command status is preserved, including a failure that skips later `&&` steps.
  - **c2:** `entrypoint.BootstrapScript` times `fc-cache` as `font_cache` and one aggregate pass over all generated Node-floor checks as `node_floors`, using the bootstrap's existing millisecond clock. A write failure is ignored; no timing environment means no row. `font_cache` preserves the command's status for its row without changing the bootstrap's previous failure policy.
  - **c3:** `node_floors` emits exactly one row, including when no program declares a floor. It records 0 when all floors are satisfied or no floor is needed and 1 when at least one remains unmet; the bootstrap still exits `provision.RefusedStatus` on that refusal. A skipped step after an earlier stage failure emits no row because its shell command did not run.
  - **c4:** Generated-script tests execute the production stage/bootstrap call sites and pin all four rows and their statuses. `internal/entrypoint/nodefloorrefusal_test.go` covers no-floor, already-met, installed, and unmet floor cases; `internal/provision/provision_test.go` covers store-prune and venv status preservation.
  - **c5:** `internal/cli/run/testdata/final_cmd_bash.txt` and any affected `internal/macosuser/testdata/runas_account_argvs.golden.json` bytes are refreshed intentionally; the existing exact-byte tests pass.
- **Verify:** `go test -short -timeout 120s ./internal/provision ./internal/entrypoint ./internal/macosuser ./internal/cli/run`
- **Fence:** Do not read the new rows in this task; p3 owns host attribution.

### Task p3: Clear and read container provisioning timings at the fresh-launch boundary

- **After:** p1, p2
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** When timing is enabled for a fresh podman or Apple Container launch, `snapshotJailPerf` clears `provision-perf.log` beneath `<workspace>/.yolo/logs` before `startKeeper`. A missing leaf counts as cleared; a clear error makes step reading unavailable for that launch. The operation removes a leaf symlink rather than its target and never follows an escaping path.
  - **c2:** `recordProvision` keeps recording the existing `container.provision` total first. Only after that record succeeds does it safely open the already-cleared provision log, read at most the last `jailPerfReadCap` bytes, parse with `internal/provision`, and emit valid rows in file order as `container.provision.<phase>` on success and failure alike. More than 80 valid rows are bounded by the shared parser.
  - **c3:** Every container row carries `phase` and `rc`; only `launcher_install` carries `program`. The records use `Log.RecordWith`, have no parent, and enter the host perf log and trace sink through the ordinary collector. A missing, linked, non-regular, unreadable, oversized-prefix, stale, or malformed input records no false row and never changes the launch result.
  - **c4:** The call remains on the post-`endSession` fresh-launch path (before the timing report), while attach and timing-disabled paths do nothing. A test that deletes either the clear in `snapshotJailPerf` or the read in `recordProvision` fails a whole-launch/caller-driven test; separate cases cover two launches of one workspace, a pre-existing file, clear failure, a link before clear, a jail-created link after clear, and a refusal/failure after partial provisioning.
  - **c5:** Slow terminal output still names only an unchanged `container.provision took ...` notice. `container.provision.<phase>` records remain in `--timing`, the host perf log, and the launch trace, but the slow-span sink suppresses their duplicate notices.
- **Verify:** `go test -short -timeout 120s ./internal/cli/run`
- **Fence:** Do not alter attach, keeper readiness, session status, teardown, or terminal reporting beyond suppressing duplicate subspan notices.

### Task p4: Reconcile the performance-logging reference

- **After:** p3
- **Seat:** docs
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `docs/reference/perf-logging.md` lists all eight `container.provision.<phase>` records, their `phase`/`rc`/conditional `program` attributes, the `provision-perf.log` source, the pre-boot clear, the first-session-end read, the 1 MiB/80-row bounds, and macos-user's shared parser plus `font_cache` and `node_floors` spans. It states that the step records are excluded from terminal slow-step output and cannot affect the launch.
  - **c2:** Reference wording remains accurate for the unchanged `container.provision` total and its post-`endSession` timing, for attach doing no provision read, and for the trace's no-parent container records versus macos-user child records.
  - **c3:** This plan remains a plan: no design decision is reopened, `status: accepted`, `stage: DECIDED`, `planning-actions: none`, and `depends-on` continues to name [`container-provision-subspans.md`](container-provision-subspans.md) until implementation lands.
- **Verify:** Read the updated reference against the accepted design and implementation.
- **Fence:** No reference or plan edit may silently expand scope to performance work or a new timing configuration surface.

### Task p5: Verify the combined delivery

- **After:** p4
- **Seat:** verify
- **Waits on questions:** none
- **Criteria:**
  - **c1:** The four affected package suites pass together under the `Justfile`-current temp-dir leak gate. Put devgate's `--leak-gate` and `--batch-size 4` options before the `go test` command, then place the exact `internal` package list after `--`, so one scoped batch is checked against Git-visible Go-file selection.
  - **c2:** Run the companion-doc check separately because it may require network; do not treat a network/tooling failure as a reason to change unrelated code.
  - **c3:** A passing combined run covers the shared parser and writers, the macos-user consumer, and the container caller/read path; a failure is attributed to the smallest named task rather than weakening its criteria.
- **Verify:** `umask 022 && go run -mod=vendor ./tools/devgate packages run --leak-gate --batch-size 4 go test -mod=vendor -short -trimpath -timeout=3h -- ./internal/provision ./internal/entrypoint ./internal/macosuser ./internal/cli/run`
- **Doc check:** `scripts/vantage-check.sh docs/design/container-provision-subspans.md docs/design/container-provision-subspans-plan.md docs/reference/perf-logging.md`
- **Fence:** Do not replace the scoped devgate command with `scripts/tmp-leak-gate.py`; that script is not present in this tree.

## Completion evidence

The delivered implementation is complete when a fresh timing-enabled container launch records the
existing total plus the steps its own stage wrote, a second launch cannot inherit the first one's
rows, a refusal still contributes completed work, malicious or stale state contributes no false
record, macos-user consumes the same parser, and the `--timing`/host-log/trace surfaces gain the
spans without adding terminal lines. The accepted design remains the behavioral authority for
all eight phase names and the rules in `CPS-D1`–`CPS-D5`.
