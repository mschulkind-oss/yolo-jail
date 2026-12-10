---
title: "Parallel build progress UI: build hand-off"
date: 2026-12-10
tags: [plan, cli, ux, progress, builds, forks, tty]
summary: "Tree-grounded implementation hand-off for BUI-D1–BUI-D8: tty.Height and Fork.ShortLabel primitives, multi-section height-budgeted progress.Panel with richtext color and non-TTY heartbeats, buildPool/buildReport integration with concise reasons and jailReady-gated inner-jail boilerplate filtering, collapse-on-complete transitions, and full unit test coverage."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t3 in order (tty.Height + Fork.ShortLabel + progress.Panel renderer, buildPool/buildReport wiring with boilerplate filtering and collapse transitions, and full TTY/non-TTY/color/disclosure verification)"
depends-on:
  - parallel-build-progress-ui.md
---

# Parallel build progress UI: build hand-off

**Written against:** `8cf41bb4a4faf06b27b873872c8e036bcd20901b`, 2026-12-10. Planning only; no runtime changed by this document. **Design:** [parallel-build-progress-ui.md](parallel-build-progress-ui.md) (`BUI-D1`–`BUI-D8` settled as designer decisions on 2026-12-10, reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an overtaken plan. Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, someone else's file is dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `internal/tty/tty.go`, `internal/tty/tty_test.go`, `internal/tty/inventory_test.go` | Add `tty.Height(fd uintptr) int` alongside `tty.Width` using `unix.IoctlGetWinsize`; update `colorEmitters` in `inventory_test.go` if a new file in `internal/progress/` emits ANSI cursor-control escapes. |
| `internal/packload/patchedtrees.go`, `internal/packload/patchedtrees_test.go` | Add `func (f Fork) ShortLabel() string` (`f.Bin` for pack-tree programs and extensions, `f.SeriesKey()` for forks, ` (upstream)` suffix when `f.Upstream`, fallback chain on empty `Bin`), keeping `Fork.Label()` untouched. |
| `internal/progress/progress.go`, `internal/progress/tail.go`, `internal/progress/panel.go` (new), `internal/progress/panel_test.go` (new), `internal/progress/tail_test.go` | Add `Config.Height func() int` (default `24` rows); implement `Panel` (fixed-order multi-section live renderer with `budgetTailLines`, ANSI-aware visible-width truncation, `richtext.Render` styling gated on `!cfg.Plain`, `TransientWriter` isolation, immediate collapse on completion, non-TTY concise heartbeats, and `Write`/`Println` persistent passthrough above the live region). |
| `internal/cli/run/launchprogress.go` | Wire `Height: func() int { return tty.Height(os.Stderr.Fd()) }` into `Options.progressConfig()`. |
| `internal/cli/buildpool.go`, `internal/cli/buildpool_test.go` | Switch `buildPool` from single-line `progress.Line` + flat `Line.Tail` to `progress.Panel`; add pool-local `ShortLabel()` collision disambiguation, pre-resolved `reused` item tracking (preserving `BG-D10` silence when zero items check/build), per-item stage/reason/elapsed updates, collapse transitions on completion, Ctrl-C cancelling header, and compact final summary (`Builds: N built, M reused…`). |
| `internal/cli/buildreport.go`, `internal/cli/buildreport_test.go`, `internal/cli/forkbuild.go`, `internal/cli/patchedadvance.go` | Add `buildStart.shortReason` (closed vocabulary per `BUI-D3`) populated by `buildMissShortReason` (`forkbuild.go`) and `advance` (`patchedadvance.go`); gate live-tail forwarding in `buildRun.endLine` on `b.booted` (`captureStreams.jailReady`) so pre-boot inner-jail boilerplate becomes a single subdued status line while `tier3Line` warnings pass through and `.yolo/logs/build-*.log` + `launch.log` remain verbatim; preserve all trust/recipe disclosures and failure tails. |

## Reuse and engineering choices

- **Constraint (`internal/tty/inventory_test.go`):** `TestEveryColorEmitterIsInventoried` checks every non-test `.go` file in `cmd/` and `internal/` for literal ANSI escapes (`\x1b[`). Route all panel colors through `internal/richtext.Render(markup, !cfg.Plain)` (zero new raw SGR color literals); keep cursor-control escapes (`\x1b[2K`, `\x1b[%dA`) in `internal/progress/progress.go`/`tail.go` (already inventoried) or register `internal/progress/panel.go` in `colorEmitters` with its gate justification if it emits cursor escapes directly.
- **Constraint (preserve `progress.Line` for non-pool callers):** Image load, nix build, copier build, and host-phase progress still use `progress.Line` and `Line.Tail`. Keep `progress.Line` and `Line.Tail` intact and add `Panel` beside them in `internal/progress`.
- **Constraint (preserve `Fork.Label()` and disclosures):** `report.begin` disclosures, `.yolo/logs/build-*.log` headers, `launch.log` `[key]` prefixes, and warning/refusal messages must keep using `Fork.Label()` and `buildStart.why` so no trust disclosure ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), `P4`, [`OQ-RO9`](../reference/report-tiers.md#the-tiers)) or existing log/warning assertion regresses.
- **Constraint (`buildPool.mu` → `Panel.mu` lock order):** Never hold `Panel.mu` while calling into `buildPool`; never call `buildPool` methods from `Panel` callbacks (`BUI-D8`).
- **Constraint (`TransientWriter` contract):** Live panel redraws and erasures must go exclusively through `TransientWriter.WriteTransient` so `launch.log` never receives cursor-control escapes or transient tail lines.
- **Constraint (event-driven tests):** Inject `Now` and `Tick` channels in `progress.Config`; never use `time.Sleep` or wall-clock elapsed bounds as pass conditions.

## Traps and gates common to every implementation task

- **Event-driven tests only:** Use fake clocks (`Now`) and explicit `Tick` channels; never sleep.
- **ANSI-aware truncation:** Never truncate a string containing ANSI escapes by raw rune count (which cuts mid-sequence and leaves stray colors or wrong widths). Measure visible width ignoring CSI escapes and reset SGR when truncating styled text, or truncate plain text before styling.
- **Temp-dir hygiene:** Every test runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()`.
- **Nested-jail verification:** Before landing the combined series, build with `just build-dev-bundle` and smoke-test a launch in a throwaway workspace if any runtime build path is exercised.
- **Gates per task:** Write red tests first, run targeted `go test -short -timeout 120s`, run `just format`, and verify `just test-fast` + `just lint-ci` at the end of `t3`.

## Tasks

### Task t1: `tty.Height`, `Fork.ShortLabel()`, and height-budgeted `progress.Panel`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/tty/tty.go`, `internal/tty/tty_test.go`, `internal/tty/inventory_test.go`, `internal/packload/patchedtrees.go`, `internal/packload/patchedtrees_test.go`, `internal/progress/progress.go`, `internal/progress/tail.go`, `internal/progress/panel.go` (new), `internal/progress/panel_test.go` (new), `internal/cli/run/launchprogress.go`
- **Creates:** `internal/progress/panel.go`, `internal/progress/panel_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/tty ./internal/packload ./internal/progress ./internal/cli/run`
- **Criteria:**
  - **c1:** `tty.Height(fd)` returns terminal rows via `TIOCGWINSZ` (or `0` on non-TTY / error) and `Options.progressConfig()` wires `Height` into `progress.Config` (`BUI-D5`).
  - **c2:** `Fork.ShortLabel()` returns `f.Bin` for pack-tree programs and extensions, `f.SeriesKey()` for forks (or `f.Bin` when `Pack == ""` or `Pack == Bin`), appends ` (upstream)` when `f.Upstream`, and falls back safely when `Bin == ""`; `Fork.Label()` is unchanged (`BUI-D1`).
  - **c3:** `progress.Panel` renders fixed-order per-build sections (`waiting`, `checking`, active with unprefixed rolling tail directly beneath each header, and collapsed `✓`/`✗`/`!` single lines on completion), dynamically sizing tail rows via pure `budgetTailLines(termHeight, totalItems, activeCount, maxPerBuild)` with `DefaultMaxTailPerBuild = 6`, `panelHeightMargin = 2`, default height `24`, optional section spacing, and tiny-terminal overflow protection (`BUI-D2`, `BUI-D5`).
  - **c4:** `progress.Panel` styles rows via `internal/richtext.Render(markup, !cfg.Plain)` with ANSI-aware visible-width truncation, plain-vs-color stripped byte parity, `TransientWriter` isolation (zero redraw bytes in persistent log half), concise non-TTY heartbeats (`Live: false`), and `TestEveryColorEmitterIsInventoried` passes (`BUI-D6`).

- **Settled, do not re-open:** `BUI-D1`, `BUI-D2`, `BUI-D5`, `BUI-D6`, `BUI-D8`.
- **Tests first:** Add red unit tests in `internal/packload/patchedtrees_test.go` for `ShortLabel()` across forks, pack-tree programs, extensions, upstream builds, and empty `Bin`; add red unit tests in `internal/progress/panel_test.go` covering `budgetTailLines` across tall/medium/short/tiny terminals, dynamic tail expansion as active builds collapse to `✓`/`✗`, fixed declaration order with zero interleaving, ANSI-aware truncation, `Plain: true` vs colored stripped parity, `TransientWriter` separation, and non-TTY heartbeat/completion rendering.
- **Change:** Add `tty.Height` and wire `Config.Height` in `launchprogress.go`; add `Fork.ShortLabel()`; implement `progress.Panel` and `budgetTailLines` in `internal/progress/panel.go`.
- **Fence:** Do not modify `internal/cli/buildpool.go` or `internal/cli/buildreport.go` yet; keep existing `progress.Line` / `Line.Tail` behavior intact for non-pool callers.
- **Commit:** `feat(progress): add height-budgeted per-build progress panel, tty.Height, and Fork.ShortLabel`

### Task t2: Wire `buildPool` and `buildReport` to `progress.Panel` with short reasons and boot boilerplate filtering

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/cli/buildpool.go`, `internal/cli/buildreport.go`, `internal/cli/forkbuild.go`, `internal/cli/patchedadvance.go`, `internal/cli/buildpool_test.go`, `internal/cli/buildreport_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli`
- **Criteria:**
  - **c1:** `buildPool` uses `progress.Panel` with `ShortLabel()` and pool-local collision disambiguation, tracks pre-resolved `reused` plain-fork/pack-tree hits (staying silent when zero items need checking or building per `BG-D10`), updates stages (`waiting` → `checking` → `booting build jail` → `building` → `capturing` → collapsed `✓`/`✗`/`!`), updates header to `Cancelling in-flight builds…` on first SIGINT, and prints the compact final summary (`Builds: N built, M reused…`) in declaration order (`BUI-D1`, `BUI-D2`, `BUI-D8`).
  - **c2:** `buildStart.shortReason` is populated with the closed-vocabulary short reason (`first build`, `commit changed`, `tree changed`, `recipe changed`, `patch changed`, `patch + recipe changed`, `upstream updated`, `cache missing`, `base build`, `reused`) from `forkbuild.go` and `patchedadvance.go`, while full `buildStart.why` stays in build log headers and disclosures (`BUI-D3`).
  - **c3:** `buildRun.endLine` filters routine inner-jail boot boilerplate (`!b.booted && !tier3Line(text)`) out of the live panel tail (showing at most one subdued pre-boot status line) and transitions to real build output once `b.ready()` (`jailReady`) fires, while still passing `tier3Line` warnings through and writing every raw byte verbatim to `.yolo/logs/build-*.log` and `launch.log` (`BUI-D4`, `BUI-D7`).
  - **c4:** `buildReport.begin` trust/recipe disclosures (`sealDisclosure`, `buildRuns`, log path), `printWarnings`, and `failureLines` remain intact and non-suppressible (`BUI-D7`).

- **Settled, do not re-open:** `BUI-D1`–`BUI-D4`, `BUI-D7`, `BUI-D8`.
- **Tests first:** Update/add red unit tests in `internal/cli/buildpool_test.go` and `internal/cli/buildreport_test.go` covering:
  - pool-local short-name collision disambiguation;
  - pre-boot boilerplate suppressed from the live tail while retained verbatim in `.yolo/logs/build-*.log` and `launch.log`;
  - `tier3Line` boot warnings passing through to the live tail;
  - `jailReady` transition showing real build output directly under the build's own header;
  - collapse transition giving remaining active builds more tail rows and ending with `Builds: N built, M reused`;
  - zero-build warm launch silence;
  - preservation of trust/recipe disclosures and failure tails.
- **Change:** Wire `buildPool` onto `progress.Panel`; add `shortReason` helpers in `forkbuild.go` and `patchedadvance.go`; gate `buildRun.endLine` live-tail writes on `b.booted` with subdued pre-boot status.
- **Fence:** Do not suppress any disclosure or alter `.yolo/logs/build-*.log` format.
- **Commit:** `feat(cli): render parallel launch builds with per-build sections and filtered boot boilerplate`

### Task t3: End-to-end TTY/non-TTY/NO_COLOR/SIGINT pool verification and CI gate

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/cli/buildpool_test.go`, `internal/cli/buildreport_test.go`, `internal/progress/panel_test.go`, `docs/reference/patched-forks.md` (if the example pool transcript needs updating to match the new panel output)
- **Verify:** `just test-fast && just lint-ci`
- **Criteria:**
  - **c1:** Unit tests cover full multi-build scenarios (4+ concurrent builds of mixed fork/program/extension kinds) across TTY colored, TTY `NO_COLOR` (`Plain: true`), and non-TTY (`Live: false`) modes, asserting fixed declaration order, zero interleaving, collapse transitions with dynamic tail growth, short names + reasons + stages + elapsed times, boilerplate filtering, preserved disclosures, verbatim `.yolo/logs/build-*.log`, and SIGINT cancellation feedback (`BUI-D1`–`BUI-D8`).
  - **c2:** Any updated reference example in `docs/reference/patched-forks.md` passes `uvx vantage-check`.
  - **c3:** `just test-fast` and `just lint-ci` pass cleanly with zero TMPDIR leaks.

- **Settled, do not re-open:** `BUI-D1`–`BUI-D8`.
- **Tests first:** Add any missing multi-build matrix tests (4 concurrent builds across TTY color / TTY `NO_COLOR` / non-TTY / tiny height / mixed built + reused + failed) in `internal/cli/buildpool_test.go`.
- **Change:** Fill remaining matrix test coverage, sync any outdated transcript snippet in `docs/reference/patched-forks.md`, run `just format`, `just test-fast`, and `just lint-ci`.
- **Fence:** Do not touch `CHANGELOG.md` or any unrelated package.
- **Commit:** `test(cli): cover parallel build progress panel across TTY, non-TTY, collapse, and height budgets`
