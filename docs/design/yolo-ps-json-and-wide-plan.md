---
title: "Implementation plan: untruncated command lines and JSON output for yolo-ps"
date: 2026-12-10
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t3 in order (daemon wire/wide/json support in internal/hostprocesses, CLI flags in cmd/yolo-ps, and design-ledger/doc updates)"
depends-on:
  - yolo-ps-json-and-wide.md
tags: [plan, loopholes, host-processes, yolo-ps, cli, json, protocol]
summary: "Three-task build hand-off implementing --format json and --wide / -w across internal/hostprocesses (GNU procps and BSD ps) and cmd/yolo-ps per YP-D1–YP-D4, with unit and black-box tests."
---

# Implementation plan: untruncated command lines and JSON output for yolo-ps

**Written against:** `2ad4ae8110591f8881cdee9f2aaf40c60dd23ec4`, 2026-12-10. Planning only; no
runtime code changed by this document. **Design:**
[`yolo-ps-json-and-wide.md`](yolo-ps-json-and-wide.md) (`YP-D1`–`YP-D4`, designer decisions from
consumer request YOLO-JAIL-7, reversible by the owner).

Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and
is the first thing to be wrong. Stop and report without committing if a named symbol is gone, a
task fence has unrelated work, or a gate fails outside scope.

## Map

| Path | Change |
| :--- | :--- |
| `internal/hostprocesses/hostprocesses.go` | Parse optional `"format"` (`"table"` or `"json"`, default `"table"`) and `"wide"` (`bool`, default `false`) in `BuildHandler`, rejecting invalid types/values with stderr naming valid values and exit `2` (`YP-D2`). Thread `format` and `wide` into `handleList`, `handleListBSD`, `handlePid`, and `handleTree`. In table `--wide` mode, pass `-ww` (adding `"-ww"` to `ExecAllowlisted` allowlists) and move any `args` / `args=...` / `command` column to the last position of `ps -o` (`YP-D4`). |
| `internal/hostprocesses/tree.go` | Support `wide` in `handleTree` (pass `-ww` without mutating frozen `gnuTreeArgv` when `wide == false`) and `handleTreeBSD` (pass `-ww` to the second `ps -o pid=,args= -p <pids>` query). Export or share tree selection helpers for JSON tree mode (`YP-D4`). |
| `internal/hostprocesses/json.go` | New file implementing `--format json` (`YP-D3`, `YP-D4`): canonical `ps -o` keyword-to-JSON-key mapping (`pid`, `ppid`, `comm`, `args`, `elapsed`, `cpu_pct`, `mem_pct`, `rss_kb`) narrowed by `settings.fields` (header suffixes stripped) in `list`/`pid` modes and fixed (`pid`, `ppid`, `comm`, `args`) in `tree` mode; bounded multi-query `ps` collection for GNU procps and BSD `ps` preserving `bsdSnapshot` forged-row protection and 15-byte `listName` matching; vanished-PID omission (`list`/`tree`) or not-found (`pid`); JSON encoding with `SetEscapeHTML(false)`. |
| `internal/hostprocesses/hostprocesses_test.go`, `internal/hostprocesses/blackbox_test.go` | Add unit tests for field-mapping / `settings.fields` narrowing, `args`-last reordering, and `format`/`wide` decoding; add black-box tests (GNU and BSD dialects) for `--wide` and `--format json` across `list`, `pid`, and `tree`, spaces in `comm`/`args`, HTML characters in `args`, narrowed `settings.fields`, vanished PIDs, BSD forged-row protection in JSON mode, empty matches, and invalid `format`/`wide` exit `2`. |
| `cmd/yolo-ps/main.go`, `cmd/yolo-ps/main_test.go` | Add `--format <table\|json>` (default `"table"`) and `--wide` / `-w` (default `false`) in `runArgs`, validating `--format` locally before dialing (actionable stderr + exit `2`, `YP-D1`). Extend `buildRequest` to emit `"format"` and `"wide"` only when non-default (`YP-D2`). Add unit tests pinning unchanged default wire bodies, new wire bodies, `--wide` + `--format json` no-op composition, and local `--format` validation. |
| `docs/design/yolo-ps-json-and-wide.md`, `docs/reference/loophole-protocol.md`, `userguide/guides/loopholes.md` | Mark `YP-D1`–`YP-D4` as built in the design ledger and document `--format json` and `--wide` / `-w` in the loophole protocol/user guide docs where `yolo-ps` is described. |

## Reuse and traps

- **Preserve frozen contracts when defaults are used.** `TestTreeTimeoutStderrGolden`
  (`internal/hostprocesses/tree_timeout_test.go`) pins the exact bytes of `gnuTreeArgv` inside the
  15-second timeout stderr; never mutate `gnuTreeArgv` in place when `wide == true` (construct a
  separate slice with `-ww`). `TestRequestBodyCarriesTheModeAndNothingElse`
  (`cmd/yolo-ps/main_test.go`) pins exact wire JSON for default list/tree/pid requests; omit
  `"format"` when `"table"` and `"wide"` when `false`.
- **Keep `ExecAllowlisted` exact in `handleList`, `handleListBSD`, and `handlePid`.** When adding
  `"-ww"` to `argv`, also include `"-ww"` in the `allow` set (and in `handlePid`, keep
  `positions` covering `0..len(argv)-1`).
- **Keep `bsdSnapshot` forged-row protection intact in JSON mode.** BSD JSON `list` and `tree`
  must still go through `bsdSnapshot` (`bsdListSnapshotArgv` / `bsdTreeSnapshotArgv`) so newline
  injection in `ucomm` cannot forge PIDs; do not bypass `bsdSnapshot` with a direct `ps` call.
- **GNU `list` JSON `comm` fallback for test fakes.** In production Linux, reading
  `/proc/<pid>/comm` via `linuxComm` gives the exact task name, but black-box tests run a fake
  `ps` with synthetic PIDs that do not exist in `/proc`. Fall back to `ps -ww -o pid=,comm= -p <pids>`
  when `linuxComm` returns `found == false` (or in `list` JSON mode when `/proc/<pid>/comm` is
  absent), as specified in `YP-D4`.
- **Shared per-request deadline.** All multi-query `ps` calls in a JSON request must share one
  `context.WithTimeout` (`psDeadlineSeconds` = 30s for `list`/`pid`, `treeDeadlineSeconds` = 15s
  for `tree`).
- **No `jail_id` regression and no `CHANGELOG.md` edit.** `cmd/yolo-ps` must still never read
  `$YOLO_JAIL_ID` or `$HOSTNAME`. Changelogs are written at release time only.
- **Temp-dir hygiene:** run Go tests under `umask 022 && python3 scripts/tmp-leak-gate.py`.

## Tasks

### Task t1: Wire protocol, `--wide` table mode, and `--format json` collection (`internal/hostprocesses`)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/hostprocesses/hostprocesses.go`, `internal/hostprocesses/tree.go`, `internal/hostprocesses/json.go`, `internal/hostprocesses/hostprocesses_test.go`, `internal/hostprocesses/blackbox_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/hostprocesses`
- **Criteria:**
  - **c1:** `BuildHandler` accepts optional `"format"` (absent/`null`/`""` → `"table"`, `"table"`, or `"json"`) and optional `"wide"` (absent/`null` → `false`, or boolean), rejecting invalid values or non-string/non-boolean types with stderr naming the valid values and exit `2` (`YP-D2`).
  - **c2:** Table mode with `wide: true` passes `-ww` to `ps` (with `"-ww"` in `ExecAllowlisted` allowlists) and moves any `args` / `args=...` / `command` column to the end of `ps -o` in `list` (GNU and BSD) and `pid`, and passes `-ww` in `tree` (GNU and BSD) without mutating frozen `gnuTreeArgv` (`YP-D4`).
  - **c3:** `--format json` emits canonical snake_case keys (`pid`, `ppid`, `comm`, `args`, `elapsed`, `cpu_pct`, `mem_pct`, `rss_kb`) encoded with `SetEscapeHTML(false)`, narrowed by `settings.fields` (header suffixes stripped, unknown custom keywords omitted) in `list`/`pid` modes and fixed (`pid`, `ppid`, `comm`, `args`) in `tree` mode (`YP-D3`).
  - **c4:** JSON mode uses bounded multi-query `ps` collection under the shared per-request deadline across GNU procps and BSD `ps`, preserving BSD forged-row protection (`bsdSnapshot`), 15-byte `listName` matching, vanished-PID omission (`list`/`tree`) or not-found (`pid`), and mode exit codes (`list` no-match `[]\n` exit `1`, `tree` no-match `[]\n` exit `0`, `pid` absent exit `1`, ungranted exit `64`) (`YP-D3`, `YP-D4`).
  - **c5:** Unit tests in `hostprocesses_test.go` and black-box tests in `blackbox_test.go` cover GNU and BSD dialects for `--wide`, `--format json`, spaces in `comm`/`args`, HTML characters in `args`, narrowed `settings.fields`, vanished PIDs, forged rows, invalid `format`/`wide` exit `2`, and unchanged default table behavior; `go test -short ./internal/hostprocesses` passes under `tmp-leak-gate.py`.

- **Settled, do not re-open:** `YP-D2`, `YP-D3`, `YP-D4`.
- **Tests first:** Add failing unit tests in `hostprocesses_test.go` (field mapping, `args`-last reordering) and black-box tests in `blackbox_test.go` (GNU + BSD `--wide` and `--format json` across `list`/`pid`/`tree`, invalid `format`/`wide` exit `2`) before implementing the handler changes.
- **Change:** Add `format`/`wide` decoding in `BuildHandler`, wide-table argv helpers in `hostprocesses.go` and `tree.go`, and the multi-query JSON collector and encoder in `internal/hostprocesses/json.go`.
- **Fence:** Do not edit `cmd/yolo-ps/` (handled in `t2`) or `docs/` (handled in `t3`).
- **Commit:** `feat(hostprocesses): support wide table and JSON output in host-processes daemon`

### Task t2: Add `--format` and `--wide` / `-w` CLI flags to `cmd/yolo-ps`

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `cmd/yolo-ps/main.go`, `cmd/yolo-ps/main_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./cmd/yolo-ps ./internal/hostprocesses`
- **Criteria:**
  - **c1:** `runArgs` in `cmd/yolo-ps/main.go` accepts `--format <table|json>` (default `"table"`) and `--wide` / `-w` (default `false`), composing with default list, `--pid`, and `-t`/`--tree` (`YP-D1`).
  - **c2:** An invalid `--format` value fails locally before dialing the daemon, printing an error to stderr that names the accepted values (`"table"` or `"json"`) and next step, and exits `2` (`YP-D1`).
  - **c3:** `buildRequest` omits `"format"` when `"table"` and omits `"wide"` when `false`, keeping default wire bodies byte-identical to today; when non-default it emits `"format": "json"` and/or `"wide": true` (and accepts `--wide` / `-w` with `--format json` as a harmless no-op) (`YP-D1`, `YP-D2`).
  - **c4:** Unit tests in `cmd/yolo-ps/main_test.go` keep `TestRequestBodyCarriesTheModeAndNothingElse` and `TestRequestReadsNoIdentityFromTheEnvironment` green, and add tests for `--format json`, `--wide`, `-w`, combined flags, and invalid `--format` exit `2` without dialing; tests pass under `tmp-leak-gate.py`.

- **Settled, do not re-open:** `YP-D1`, `YP-D2`.
- **Tests first:** Add failing tests in `cmd/yolo-ps/main_test.go` for `buildRequest` with `format`/`wide` and `runArgs` rejecting invalid `--format` before dialing.
- **Change:** Add `--format`, `--wide`, and `-w` flags in `runArgs`, local `--format` validation, and optional `"format"`/`"wide"` fields in `buildRequest`.
- **Fence:** Do not edit `internal/hostprocesses/` or `docs/`.
- **Commit:** `feat(yolo-ps): add --format json and --wide / -w flags`

### Task t3: Update design ledger and `yolo-ps` reference/user docs

- **Seat:** docs
- **After:** t2
- **Waits on questions:** none
- **Scope:** `docs/design/yolo-ps-json-and-wide.md`, `docs/reference/loophole-protocol.md`, `userguide/guides/loopholes.md`
- **Verify:** `uvx vantage-check docs/design/yolo-ps-json-and-wide.md docs/reference/loophole-protocol.md userguide/guides/loopholes.md`
- **Criteria:**
  - **c1:** `docs/design/yolo-ps-json-and-wide.md` updates its status line and marks `YP-D1`–`YP-D4` as `Yes` in the Decision Ledger.
  - **c2:** `docs/reference/loophole-protocol.md` and `userguide/guides/loopholes.md` document `--format json` and `--wide` / `-w` (and the optional `format` / `wide` v1 request keys) concisely without altering unrelated prose.
  - **c3:** `uvx vantage-check` passes on all modified Markdown files, and `CHANGELOG.md` is untouched.

- **Settled, do not re-open:** `YP-D1`–`YP-D4`.
- **Change:** Update the built status in `docs/design/yolo-ps-json-and-wide.md` and add concise notes on `--format json` / `--wide` (`-w`) to `docs/reference/loophole-protocol.md` and `userguide/guides/loopholes.md`.
- **Fence:** Documentation only; no Go code edits and no `CHANGELOG.md` edit.
- **Commit:** `docs(host-processes): document yolo-ps --format json and --wide flags`
