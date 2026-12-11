---
title: "macos-user nix materialization progress and skip-eval timeout: build hand-off"
date: 2026-12-11
tags: [plan, macos-user, nix, progress, diagnostics]
summary: "Tree-grounded implementation plan for raising and disclosing darwinpkg's skip-eval timeout and surfacing summarized nix build progress on the macos-user progress line (MNP-D1–MNP-D4)."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 (internal/nixstderr, internal/image, internal/darwinpkg) and Task t2 (internal/macosuser, internal/cli)"
depends-on:
  - macos-user-nix-progress.md
---

# macos-user nix materialization progress and skip-eval timeout: build hand-off

**Written against:** `0d7eeeff02dd2661be4568c7b88bd5cc06e2b8e9`, 2026-12-11. Planning only; no
runtime changed by this document. **Design:**
[macos-user-nix-progress.md](macos-user-nix-progress.md) (`MNP-D1`–`MNP-D4` settled as designer
decisions from operator request YOLO-JAIL-42, reversible by the owner). Precedence: the design
wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong.
Never twist code to match an overtaken plan.

## Map

| Path | Change |
| :--- | :--- |
| `internal/nixstderr/nixstderr.go`, `internal/nixstderr/nixstderr_test.go` | Add `Summarize(line string) string` (copying, building, fetching, evaluating, and `[N/M ...]` progress-counter digest) and focused unit tests (`MNP-D3`, `MNP-D4`). |
| `internal/image/image.go` | Delegate `SummarizeNixLine` to `nixstderr.Summarize` so there is one summarizer in the tree (`MNP-D3`). |
| `internal/darwinpkg/materialize.go`, `internal/darwinpkg/materialize_progress_test.go` | Add `DefaultSkipEvalTimeout = 10 * time.Minute`, injectable `skipEvalAfter` timer seam, `MaterializeObserver{OnStatus, OnNotice}`, `MaterializeWithObserver` / `MaterializeFloorAtWithObserver` (keeping existing wrappers forwarding `nil`), explicit timeout disclosure (`MNP-D1`, `MNP-D2`), summarized status callbacks in `streamStderrTail` (`MNP-D3`), and event-driven unit tests (`MNP-D4`). |
| `internal/macosuser/orchestrator.go`, `internal/macosuser/capture.go`, `internal/macosuser/*_test.go` | Thread `*progress.Line` through `Deps.MaterializeDarwin`, pass `build` at both `RunMacosUser` and `materializeForkToolchain`, clear detail before `build.Done("done")`, update existing test stubs, and add call-site progress/disclosure tests (`MNP-D3`, `MNP-D4`). |
| `internal/cli/commands.go`, `internal/cli/capturehost.go`, `internal/cli/capturenextstep_test.go` | Wire `darwinpkg.MaterializeObserver{OnStatus: line.Set, OnNotice: line.Println}` into `macosUserRun` and `materializeDarwinWith` (nil observer when `line == nil`) and pin the CLI wiring in tests (`MNP-D3`, `MNP-D4`). |

## Reuse and engineering choices

- **Single summarizer in `internal/nixstderr`:** `internal/nixstderr` is already a zero-dependency
  leaf imported by both `internal/image` and `internal/darwinpkg`. Moving the regexes and
  precedence logic from `internal/image/image.go` into `nixstderr.Summarize` and having
  `image.SummarizeNixLine` return `nixstderr.Summarize(line)` eliminates duplication without
  introducing any cross-package coupling.
- **Observer struct keeps `internal/darwinpkg` decoupled from `internal/progress`:**
  `MaterializeObserver{OnStatus func(string), OnNotice func(string)}` lets `darwinpkg` emit both
  transient status updates and persistent timeout disclosures while remaining independent of
  `internal/progress`. Existing callers (`Materialize`, `MaterializeAt`, `MaterializeFloorAt`)
  continue to work unchanged by forwarding a `nil` observer, while `MaterializeWithObserver` and
  `MaterializeFloorAtWithObserver` accept `*MaterializeObserver`.
- **Fallback disclosure channel:** When `skippedNames` times out and `obs == nil || obs.OnNotice == nil`,
  `materializeWithArgv` writes the disclosure line to `errStderr` (which defaults to `os.Stderr`).
  No caller can silently swallow a timeout.
- **Event-driven timeout testing:** Inject `skipEvalAfter` (defaulting to `time.After`) in
  `internal/darwinpkg` and drive it with a channel closed immediately once the fake `nix` child
  writes a readiness sentinel file — zero `time.Sleep`, zero tight wall-clock races.
- **Existing `progress.Line` seams:** `internal/macosuser` tests already use
  `progress.Config{Immediate: true}` and `progress.Config{Now: ..., Tick: ...}` to drive
  heartbeats and live ticks deterministically. Reuse those exact seams to pin
  `Building the sandbox's tools with nix… Fetching ... (Ns)` and timeout disclosure lines at both
  `RunMacosUser` and `materializeForkToolchain`.

## Traps and gates

- **Do not write `packages.floor.json` on timeout:** `skippedNames` must still return `nil` (not
  `[]string{}`) when timed out so `if err == nil && keyed && pkgs.Skipped != nil` in `Materialize`
  withholds `recordFloor`.
- **Do not confuse `nixchildren` signal stop with timeout:** Check `nixchildren` / `cmd.Wait`
  completion on `<-done` cleanly; only the `<-skipEvalAfter(timeout)` branch sets `timedOut = true`.
- **Keep raw error tails intact:** Suppressing raw-line passthrough to `errStderr` when
  `obs.OnStatus != nil` must NOT drop the 30-line `tail` returned by `nixstderr.Read`, which
  `*MaterializeError` uses on non-zero exit.
- **No `t.Parallel()` or TMPDIR leaks:** Every test uses `t.TempDir()` (never literal `/tmp`) and
  restores any swapped package-level seam (`skipEvalAfter`, `forkToolchainMaterialize`) via
  `t.Cleanup`.
- **No new config keys or `YOLO_*` dials:** Do not add a config field or environment variable for
  the skip-eval timeout.
- **Gates:** Run targeted tests with `-timeout`:
  `go test -short -timeout 120s ./internal/nixstderr ./internal/image ./internal/darwinpkg ./internal/macosuser ./internal/cli`,
  `just format`, and nested smoke (`just build-dev-bundle` + throwaway workspace) for `internal/`
  changes; leave whole-tree `just check-ci` to the landing gate.

## Tasks

### Task t1: Shared nix stderr summarizer, generous skip-eval guard, and observer in `darwinpkg`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/nixstderr/nixstderr.go`, `internal/nixstderr/nixstderr_test.go`,
  `internal/image/image.go`, `internal/darwinpkg/materialize.go`,
  `internal/darwinpkg/materialize_progress_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/nixstderr ./internal/image ./internal/darwinpkg`
- **Criteria:**
  - **c1:** `nixstderr.Summarize` handles `copying path`, `building ...drv`, `fetching`,
    `evaluating`, and `[N/M built|copied|fetched...]` lines, `image.SummarizeNixLine` delegates to
    it, and `internal/image`'s existing `TestSummarizeNixLine` passes unchanged.
  - **c2:** `DefaultSkipEvalTimeout = 10 * time.Minute` replaces the hardcoded 120s timeout in
    `skippedNames`, backed by an injectable `skipEvalAfter` timer seam with no new config key or
    `YOLO_*` env var.
  - **c3:** When `skippedNames` times out, `materializeWithArgv` emits one actionable disclosure
    line (naming the timeout, the lost `<system>`-unavailable package skip list, and the concrete
    next step) through `obs.OnNotice` when non-nil or `errStderr` otherwise, leaves `pkgs.Skipped`
    as `nil` so `packages.floor.json` is not written, and does not emit the disclosure when the
    eval fails fast or is stopped by `nixchildren`.
  - **c4:** `materializeWithArgv` reports `"checking package availability"` before `skippedNames`
    and summarized `nixstderr.Summarize` lines from `streamStderrTail` through `obs.OnStatus`
    (suppressing raw passthrough to `errStderr` when `obs.OnStatus != nil` while preserving the
    30-line raw tail on non-zero exit).
  - **c5:** Event-driven unit tests in `internal/nixstderr/nixstderr_test.go` and
    `internal/darwinpkg/materialize_progress_test.go` pin all of c1–c4 with zero sleeps, and
    `go test -short -timeout 120s ./internal/nixstderr ./internal/image ./internal/darwinpkg`
    passes.
- **Settled, do not re-open:** `MNP-D1`, `MNP-D2`, `MNP-D3`, `MNP-D4`.
- **Tests first:** Add unit tests for `nixstderr.Summarize` and an event-driven fake-`nix` timeout
  + build-progress test in `internal/darwinpkg/materialize_progress_test.go` before implementing
  the changes.
- **Change:** Extract `Summarize` into `internal/nixstderr`, wire `image.SummarizeNixLine` to it,
  and update `internal/darwinpkg/materialize.go` with `DefaultSkipEvalTimeout`, `skipEvalAfter`,
  `MaterializeObserver`, `MaterializeWithObserver`, `MaterializeFloorAtWithObserver`, timeout
  disclosure, and summarized stderr status reporting.
- **Fence:** Do not modify `internal/macosuser/` or `internal/cli/` in this task; keep existing
  `darwinpkg.Materialize`, `MaterializeAt`, and `MaterializeFloorAt` signatures backward-compatible.
- **Commit:** `feat(darwinpkg): disclose skip-eval timeout, raise guard, and summarize nix stderr`

### Task t2: Thread `*progress.Line` through `macosuser` and `cli` materialization call sites

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/macosuser/orchestrator.go`, `internal/macosuser/capture.go`,
  `internal/macosuser/*_test.go`, `internal/cli/commands.go`, `internal/cli/capturehost.go`,
  `internal/cli/capturenextstep_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/macosuser ./internal/cli`
- **Criteria:**
  - **c1:** `macosuser.Deps.MaterializeDarwin` accepts `line *progress.Line`, and both
    `RunMacosUser` (`internal/macosuser/orchestrator.go`) and `materializeForkToolchain`
    (`internal/macosuser/capture.go`) pass their active `build` `*progress.Line` into it, clearing
    detail (`build.Set("")`) right before `build.Done("done")` while preserving the last detail on
    `build.Done("failed")`.
  - **c2:** `macosUserRun` (`internal/cli/commands.go`) and `materializeDarwinWith`
    (`internal/cli/capturehost.go`) pass
    `&darwinpkg.MaterializeObserver{OnStatus: line.Set, OnNotice: line.Println}` (or `nil` when
    `line == nil`) to `darwinpkg.MaterializeWithObserver` /
    `darwinpkg.MaterializeFloorAtWithObserver`.
  - **c3:** Event-driven call-site unit tests in `internal/macosuser` and `internal/cli` verify
    that `line.Set("Fetching ...")` surfaces alongside the elapsed tick on `deps.Out`
    (`Building the sandbox's tools with nix… Fetching ... (Ns)`), `line.Println(...)` emits the
    timeout disclosure cleanly onto `deps.Out`, `build.Done("done")` clears the transient detail,
    and deleting the wiring at either call site fails the test.
  - **c4:** All existing `internal/macosuser` and `internal/cli` tests compile and pass under
    `go test -short -timeout 120s ./internal/macosuser ./internal/cli`.
- **Settled, do not re-open:** `MNP-D3`, `MNP-D4`.
- **Tests first:** Add call-site tests in `internal/macosuser` (covering `RunMacosUser` and
  `materializeForkToolchain`) and `internal/cli` pinning `*progress.Line` forwarding and observer
  wiring.
- **Change:** Update `Deps.MaterializeDarwin` signature and its two production call sites, update
  the `internal/macosuser/*_test.go` stub signatures, and wire `MaterializeObserver` in
  `internal/cli/commands.go` and `internal/cli/capturehost.go`.
- **Fence:** Do not change `deps.Progress.Live` defaults or touch non-darwin container image build
  paths.
- **Commit:** `feat(macosuser): surface live nix build progress and skip-eval timeout disclosures`
