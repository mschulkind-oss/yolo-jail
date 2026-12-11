---
title: "macos-user nix materialization: skip-eval timeout disclosure, generous guard, and live build progress"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Execute Tasks t1–t2 from docs/design/macos-user-nix-progress-plan.md across internal/nixstderr, internal/darwinpkg, internal/macosuser, and internal/cli"
depends-on:
  - macos-user-model.md
tags: [design, macos-user, nix, progress, diagnostics, ux]
summary: "Replace the tight 120s silent kill in darwinpkg's unavailable-packages nix eval with a generous 10m failure guard (MNP-D1) and an explicit, actionable timeout disclosure line (MNP-D2), share one nix stderr summarizer in internal/nixstderr to surface live fetching/copying/building progress on the macos-user progress line alongside the elapsed tick (MNP-D3), and pin both behaviors at their production call sites with event-driven unit tests (MNP-D4)."
vantage:
  status-chip: true
---

# macos-user nix materialization: skip-eval timeout disclosure, generous guard, and live build progress

**Status:** 2026-12-11 — zero open questions. Evidence verified against `0d7eeeff02dd`. Ready to
build from [the companion plan](macos-user-nix-progress-plan.md). Decisions
[`MNP-D1`](#MNP-D1)–[`MNP-D4`](#MNP-D4) are designer decisions carrying out operator request
YOLO-JAIL-42, reversible by the owner.

> **In short.** On `macos-user` launches and fork builds, `darwinpkg`'s unavailable-packages
> `nix eval` currently kills itself silently at a hard 120-second timer, and the subsequent
> multi-minute `nix build` prints only opaque `Building the sandbox's tools with nix… (Ns)`
> ticks while streaming raw nix stderr straight to `os.Stderr` outside the progress line. Raising
> the eval guard to a generous 10 minutes, disclosing any timeout with what was lost and the next
> step, and feeding summarized nix stderr activity into the active `progress.Line` makes cold
> macOS nix builds honest and legible without changing any config schema or adding environment
> dials.

**Why it matters.** On a loaded Mac with a cold eval cache (observed on `seatbelt-self`), a
120-second eval timeout silently drops the darwin-unavailable package skip list — so a Linux-only
or misspelled package is no longer caught up front — and then leaves the operator staring at
opaque `(Ns)` ticks for six minutes with no indication of what nix is fetching or building.

**The shape.** One shared nix-stderr summarizer in [`internal/nixstderr/nixstderr.go`](../../internal/nixstderr/nixstderr.go),
one `MaterializeObserver` callback pair (`OnStatus`, `OnNotice`) on
[`internal/darwinpkg/materialize.go`](../../internal/darwinpkg/materialize.go), and `*progress.Line`
threading through `macosuser.Deps.MaterializeDarwin` at both `RunMacosUser` and
`materializeForkToolchain`.

**Start at [§2](#2-behavior-specification)** — the four behavioral contracts.

**Needs your ruling:** None.

**Reads with:** [`macos-user-nix-progress-plan.md`](macos-user-nix-progress-plan.md) (the
tree-grounded build hand-off),
[`happy-path-principle.md`](../reference/happy-path-principle.md) (every stop or degraded step
names its next step),
[`macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md) (how native nix
materialization works on `macos-user`).

---

## 1. Problem and root cause

Two defects sit on the same `darwinpkg` ↔ `macosuser` materialization path:

1. **Silent 120-second kill in `skippedNames`.** In
   [`internal/darwinpkg/materialize.go`](../../internal/darwinpkg/materialize.go#L251-L278),
   `skippedNames` runs `nix eval --impure --json .#yoloUnavailablePackages.<system>` and kills
   the child at a hard `time.After(120 * time.Second)`, returning `nil` with no log or terminal
   output. `materializeWithArgv` proceeds directly to `nix build`. While
   [`internal/darwinpkg/materialize.go`](../../internal/darwinpkg/materialize.go#L88-L92) already
   refuses to write `packages.floor.json` when `pkgs.Skipped == nil`, the operator is never told
   that the unavailable-packages check timed out, that darwin-unavailable or misspelled packages
   will no longer be diagnosed up front, or what to do if the subsequent build fails.
2. **Opaque progress ticks during `nix build`.** Both `RunMacosUser`
   ([`internal/macosuser/orchestrator.go`](../../internal/macosuser/orchestrator.go#L1142-L1150))
   and `materializeForkToolchain`
   ([`internal/macosuser/capture.go`](../../internal/macosuser/capture.go#L2089-L2096)) start a
   `*progress.Line` (`Building the sandbox's tools with nix…`) and then call
   `deps.MaterializeDarwin(opts.RepoRoot, pkgs)` without passing the progress line. The CLI
   wiring in [`internal/cli/commands.go`](../../internal/cli/commands.go#L1752) and
   [`internal/cli/capturehost.go`](../../internal/cli/capturehost.go#L1098) passes `os.Stderr` to
   `darwinpkg.Materialize` / `darwinpkg.MaterializeFloorAt`, which dumps raw stderr lines to
   `os.Stderr` and never calls `build.Set(...)` or `build.Println(...)`. Consequently, `deps.Out`
   (and `<workspace>/.yolo/logs/launch.log`) records only opaque
   `Building the sandbox's tools with nix… (Ns)` heartbeats.

Meanwhile, [`internal/image/image.go`](../../internal/image/image.go#L120-L139) already
implements `SummarizeNixLine` for container image builds, and
[`internal/progress/progress.go`](../../internal/progress/progress.go#L180-L210) already provides
`Line.Set(detail)` (rendered as `<label>… <detail> (<Ns>)` in both live and line-oriented modes)
and `Line.Println(s)` (which writes one persistent line without tearing the live progress row).

## 2. Behavior specification

### 2.1 Generous failure guard for `skippedNames` (`MNP-D1`)

Replace the tight hardcoded `120 * time.Second` timeout in `skippedNames` with a generous
failure guard:

- **Default budget:** `DefaultSkipEvalTimeout = 10 * time.Minute` (600 seconds), exported as a
  named constant in `internal/darwinpkg`.
- **No new config key or `YOLO_*` dial:** Per standing convention-over-configuration and
  environment-dial rulings, no user config key or `YOLO_*` environment variable is added.
- **Injectable timer seam:** `skippedNames` waits on a package-level timer function
  (`skipEvalAfter func(time.Duration) <-chan time.Time`, defaulting to `time.After`) so unit
  tests trigger timeout deterministically via a closed channel with zero sleeps or short
  wall-clock races.
- **Signal distinction:** Stopping the eval via `nixchildren` (SIGINT/SIGTERM ending the launch)
  is not a timeout and must not emit the timeout disclosure.
- **Floor-cache invariant preserved:** On timeout, `skippedNames` still returns `nil` (never an
  empty non-nil slice `[]string{}`), so `Materialize` continues to withhold `recordFloor` and
  never freezes a timed-out skip-list miss into `packages.floor.json`.

### 2.2 Actionable timeout disclosure (`MNP-D2`)

When `skippedNames`'s failure guard fires, it reports `timedOut = true` to `materializeWithArgv`
(distinct from a start error, non-zero exit, or `nixchildren` stop). Before starting `nix build`,
`materializeWithArgv` emits one explicit, actionable disclosure line conforming to
[`happy-path-principle.md`](../reference/happy-path-principle.md):

- **What happened and what was lost:** State that the `<system>` unavailable-package check
  (`nix eval`) timed out after `<duration>` and the build is continuing without the skip list, so
  packages unavailable on `<system>` or misspelled in `packages` will not be caught before the
  build and may fail `nix build` instead.
- **Concrete next step:** Tell the user that if the build fails on a Linux-only or misspelled
  package, check configured packages with `yolo config why packages` and mark Linux-only entries
  in `packages` (with `"platforms" = ["linux"]`) or re-run once nix's eval cache is warm.
- **Delivery channel and non-suppression:**
  - When a `MaterializeObserver` with a non-nil `OnNotice` callback is supplied (the `macos-user`
    launch and fork-build path, wired to `build.Println`), emit the disclosure through `OnNotice`
    so it lands on the launch stream (`deps.Out` + `.yolo/logs/launch.log`) without tearing a
    live progress line.
  - When no `OnNotice` callback is supplied (`obs == nil || obs.OnNotice == nil`), write the
    disclosure line to `errStderr` (which defaults to `os.Stderr`) so no caller can silently
    swallow a timeout.
  - The disclosure is never suppressed (no quiet flag, no `YOLO_NO_*` gate).

### 2.3 Shared nix stderr summarizer and live build progress (`MNP-D3`)

Surface live nix build activity alongside the elapsed tick on `macos-user` launches and fork
builds using one shared summarizer:

- **Single summarizer in `internal/nixstderr`:** Move the pure line-summarizing logic from
  [`internal/image/image.go`](../../internal/image/image.go#L116-L139) into
  `nixstderr.Summarize(line string) string` in
  [`internal/nixstderr/nixstderr.go`](../../internal/nixstderr/nixstderr.go), and have
  `image.SummarizeNixLine` delegate directly to `nixstderr.Summarize`.
  - Precedence: `copying path '/nix/store/<hash>-<name>'` → `"Fetching <name>"`;
    `building '/nix/store/<hash>-<name>.drv'` → `"Building <name>"`;
    `fetching ...` lines (e.g., `fetching '/nix/store/<hash>-<name>'`, `fetching path '...'`, or
    `fetching '<url>'`) → `"Fetching <target>"`;
    lines containing `"evaluating"` (case-insensitive) → `"Evaluating flake..."`;
    leading `[N/M built|copied|fetched...]` progress counters → trimmed counter line;
    everything else → `""`.
  - All existing `image.TestSummarizeNixLine` cases keep their exact outputs.
- **Observer contract in `internal/darwinpkg`:** Introduce `MaterializeObserver`:
  - `OnStatus func(detail string)` — receives the latest short human-readable activity string.
  - `OnNotice func(line string)` — receives persistent non-fatal disclosures (such as the
    skip-eval timeout line).
  - `internal/darwinpkg` does not import `internal/progress` or `internal/image`.
  - Before `skippedNames` runs, `materializeWithArgv` reports `"checking package availability"`
    via `OnStatus`.
  - During `nix build`, `streamStderrTail` passes every non-blank line through `nixstderr.Read`.
    When `OnStatus != nil`, each non-empty `nixstderr.Summarize(clean)` calls `OnStatus(summary)`
    and raw-line passthrough to `errStderr` is suppressed so raw nix output does not tear or
    interleave with the `progress.Line`. The 30-line raw stderr tail is still retained and
    returned in `*MaterializeError` if `nix build` exits non-zero.
  - When `OnStatus == nil` (callers without a progress line, such as `hostfloor` or direct
    `darwinpkg` callers), `streamStderrTail` retains its existing raw streaming to `errStderr`.
- **Progress-line wiring at `macos-user` call sites:**
  - Extend `macosuser.Deps.MaterializeDarwin` to receive the active `*progress.Line`:
    `func(repoRoot string, packages []any, line *progress.Line) (*Darwin, bool, error)`.
  - Both `RunMacosUser` (`internal/macosuser/orchestrator.go`) and `materializeForkToolchain`
    (`internal/macosuser/capture.go`) pass their `build` (`*progress.Line`) into
    `deps.MaterializeDarwin`.
  - The real CLI adapters in `internal/cli/commands.go` (`macosUserRun`) and
    `internal/cli/capturehost.go` (`materializeDarwinWith`) wire
    `darwinpkg.MaterializeObserver{OnStatus: build.Set, OnNotice: build.Println}` when `line != nil`
    (and `nil` observer when `line == nil`).
  - On a successful build (`ok == true`), clear the transient detail (`build.Set("")`) right
    before `build.Done("done")` so the completed line reads
    `Building the sandbox's tools with nix: done (<elapsed>)` rather than leaving the last
    `Fetching ...` detail stuck on the `done` line. On failure (`ok == false`), leave the last
    detail intact so `Building the sandbox's tools with nix: failed — <last activity> (<elapsed>)`
    shows where the build stopped.
  - Both live TTY (`Live: true`) and line-oriented heartbeat (`Live: false`, including
    `.yolo/logs/launch.log`) modes automatically display `<label>… <detail> (<Ns>)` through
    `progress.Line.Set`.

### 2.4 Call-site pinning and event-driven unit tests (`MNP-D4`)

Targeted unit tests must pin every new behavior at its production call site with zero sleeps:

1. **`internal/nixstderr`:** Unit tests for `Summarize` covering `copying path`, `building ...drv`,
   `fetching`, `evaluating`, `[N/M built, ...]` counters, precedence, and unrelated noise;
   `internal/image`'s existing `TestSummarizeNixLine` remains green unchanged.
2. **`internal/darwinpkg`:**
   - Event-driven `skippedNames` timeout test (using an injected `skipEvalAfter` channel and a
     fake `nix` script that blocks until killed) verifying that:
     - the child is killed cleanly,
     - `OnNotice` receives the actionable disclosure naming the timeout, the lost skip list, and
       the next step,
     - `errStderr` receives the same disclosure when `OnNotice` is nil,
     - `pkgs.Skipped` is `nil` and `packages.floor.json` is not written.
   - Signal-stop test (`nixchildren`) verifying that an eval stopped by a launch signal does not
     emit a timeout disclosure.
   - Fake `nix build` stderr test verifying that `OnStatus` receives `"checking package availability"`
     followed by summarized `"Fetching ..."`, `"Building ..."`, and `"[N/M ...]"` updates while
     suppressing raw passthrough to `errStderr`, and that a non-zero exit still returns the raw
     stderr tail in `*MaterializeError`.
3. **`internal/macosuser` and `internal/cli`:**
   - Call-site tests for `RunMacosUser` (`orchestrator.go`) and `materializeForkToolchain`
     (`capture.go`) verifying that the active `*progress.Line` is handed to
     `Deps.MaterializeDarwin`, so `line.Set("Fetching ...")` appears alongside the elapsed tick on
     `deps.Out` (`Building the sandbox's tools with nix… Fetching ... (Ns)`), `line.Println(...)`
     emits a timeout disclosure cleanly onto `deps.Out`, and `build.Done("done")` clears the
     transient detail.
   - CLI wiring test confirming `macosUserRun` / `materializeDarwinWith` wire `build.Set` and
     `build.Println` into `darwinpkg`'s observer.

## 3. Edge cases and failure modes

- **Cached floor hit (`floorcache.go`):** When `Materialize` hits `cachedFloor`, neither
  `skippedNames` nor `nix build` runs, so neither `OnStatus` nor `OnNotice` fires, and
  `build.Done("done")` closes cleanly (silently if under `DefaultGrace`).
- **`nix` missing on PATH or eval exits non-zero quickly:** `skippedNames` returns `(nil, false)`
  — not a timeout, so no timeout disclosure is emitted; `nix build` immediately fails with its
  normal `*MaterializeError` (`"nix command not found on PATH"` or the 30-line stderr tail).
- **Nil `progress.Line`:** All methods on `(*progress.Line)(nil)` are documented no-ops, and
  passing a nil `line` to the CLI adapter passes a `nil` `MaterializeObserver` (falling back to
  `errStderr` for timeout disclosures).
- **Oversized nix stderr lines (> 1 MiB):** Handled identically to before because
  `streamStderrTail` continues reading through `nixstderr.Read`.
- **Concurrency:** `progress.Line.Set` and `progress.Line.Println` are already mutex-synchronized;
  `skippedNames` and `streamStderrTail` run sequentially inside one `materializeWithArgv` call.

## 4. What done looks like

1. A cold `macos-user` launch or fork build whose `nix build` runs for several minutes prints
   live summarized nix activity alongside the elapsed tick (e.g.,
   `Building the sandbox's tools with nix… Fetching ripgrep-14.1.1 (15s)` /
   `Building the sandbox's tools with nix… Building foo-1.0 (30s)`) on the launch stream instead
   of bare `Building the sandbox's tools with nix… (Ns)` ticks.
2. If the unavailable-packages `nix eval` exceeds the 10-minute guard, the launch prints an
   explicit disclosure line explaining that the eval timed out, that it is continuing without the
   darwin-unavailable package skip list, and the concrete next step if the build fails; it does
   not freeze the miss into `packages.floor.json`.
3. `go test -short ./internal/nixstderr ./internal/image ./internal/darwinpkg ./internal/macosuser ./internal/cli`
   passes with zero sleeps and zero TMPDIR leaks.

## 5. Decision Ledger

| ID | Decision | Date | Section | Status |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MNP-D1"></a>[`MNP-D1`](#5-decision-ledger) | *Designer decision (from operator request YOLO-JAIL-42; reversible by the owner).* Raise `skippedNames`'s hardcoded `120 * time.Second` timeout to a generous failure guard `DefaultSkipEvalTimeout = 10 * time.Minute` behind an injectable package-level timer seam (`skipEvalAfter`) for event-driven tests, with no new config key or `YOLO_*` environment dial. Keep `Skipped == nil` on timeout so `floorcache.go` never freezes a timed-out miss, and never treat a `nixchildren` signal stop as a timeout. | 2026-12-11 | [§2.1](#21-generous-failure-guard-for-skippednames-mnp-d1) | decided; ready to build |
| <a id="MNP-D2"></a>[`MNP-D2`](#5-decision-ledger) | *Designer decision (from operator request YOLO-JAIL-42; reversible by the owner).* When `skippedNames`'s guard fires, emit one non-suppressible, actionable disclosure line per `happy-path-principle.md` naming the timeout, the lost `<system>`-unavailable package skip list, and the concrete next step (`yolo config why packages` / marking Linux-only entries / re-running once nix's eval cache is warm). Route through `MaterializeObserver.OnNotice` (`build.Println` on `macos-user`) and fall back to `errStderr` when `OnNotice` is nil. | 2026-12-11 | [§2.2](#22-actionable-timeout-disclosure-mnp-d2) | decided; ready to build |
| <a id="MNP-D3"></a>[`MNP-D3`](#5-decision-ledger) | *Designer decision (from operator request YOLO-JAIL-42; reversible by the owner).* Extract `SummarizeNixLine` into `nixstderr.Summarize` (delegated from `image.SummarizeNixLine`, adding `fetching` line support while keeping existing cases exact), add `MaterializeObserver{OnStatus, OnNotice}` to `internal/darwinpkg`, pass the active `*progress.Line` through `macosuser.Deps.MaterializeDarwin` at both `RunMacosUser` and `materializeForkToolchain` wired to `build.Set` / `build.Println`, suppress raw stderr passthrough when `OnStatus` is active (retaining the 30-line error tail), and clear detail before `build.Done("done")`. | 2026-12-11 | [§2.3](#23-shared-nix-stderr-summarizer-and-live-build-progress-mnp-d3) | decided; ready to build |
| <a id="MNP-D4"></a>[`MNP-D4`](#5-decision-ledger) | *Designer decision (from operator request YOLO-JAIL-42; reversible by the owner).* Add event-driven unit tests across `internal/nixstderr`, `internal/darwinpkg`, `internal/macosuser`, and `internal/cli` pinning `Summarize`, timeout disclosure (both observer and fallback), floor-cache non-recording, signal-stop non-disclosure, live `OnStatus` updates, and the `RunMacosUser` + `materializeForkToolchain` production call sites. | 2026-12-11 | [§2.4](#24-call-site-pinning-and-event-driven-unit-tests-mnp-d4) | decided; ready to build |
