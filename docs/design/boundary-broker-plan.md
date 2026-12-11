---
title: "Implementation plan: boundary broker BB-D114 (30-minute watch timeout)"
date: 2026-12-11
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1: implement BB-D114 30-minute WatchCallTimeout for gh run watch and gh pr checks --watch in internal/ghbroker with unit tests and update BB-D114 status in docs/design/boundary-broker.md"
depends-on:
  - boundary-broker.md
tags: [design, broker, github, gh, timeout, plan]
summary: "Tree-grounded implementation plan for BB-D114 in boundary-broker.md: extend the GitHub broker call timeout from 300s (CallTimeout) to 30m (WatchCallTimeout) exclusively for the two standing read-only watch forms (gh run watch and gh pr checks --watch) based on the classifier's parsed canonical Decision."
---

# Implementation plan: boundary broker `BB-D114` (30-minute watch timeout)

**Written against:** `ec8d17517459c14bb9796d80f4128f2fb12a027d`, 2026-12-11. Planning only; no runtime code changed by this document. Earlier slices `p1` (`169502fa8`), `p2` (`1f2835bae`), and `p3` (`f9137d4d5`) landed on `main`; this plan hands off the next unbuilt slice in [`boundary-broker.md`](boundary-broker.md): [`BB-D114`](boundary-broker.md#BB-D114) (30-minute `WatchCallTimeout` for `gh run watch` and `gh pr checks --watch`). Other unbuilt items in [`boundary-broker.md`](boundary-broker.md) (`BB-D18`, `BB-D71` per-user singleton toast-notifier daemon, `BB-D84` `approvals.buttons`, `BB-D87`, and the `yolo notify` ping channel in [`agent-event-watchers.md`](agent-event-watchers.md)) are out of scope here. **Design:** [`boundary-broker.md`](boundary-broker.md).

**Precedence:** The design wins on behavior, the tree wins on cosmetic facts, and this plan is advice and first to be wrong. Never twist code to match an overtaken plan. Do not reopen any settled ruling in [`boundary-broker.md` §15](boundary-broker.md#15-decision-ledger), including [`BB-D114`](boundary-broker.md#BB-D114), [`BB-D2`](boundary-broker.md#BB-D2), and [`BB-D51`](boundary-broker.md#BB-D51). Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, a sibling file is dirty, a fix crosses a task fence, or an out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `internal/ghbroker/classify.go` | Add `Watch bool` to `Decision` (`~line 57`) and set it in `Classify` (`~line 194`) via a small helper over the parsed command `*parsed` exclusively when `Outcome == OutcomeStanding` and `(p.cmd.path == "run watch" || (p.cmd.path == "pr checks" && p.has("watch"))) && !p.has("help")`. |
| `internal/ghbroker/runner.go` | Add `WatchCallTimeout = 30 * time.Minute` beside `CallTimeout = 300 * time.Second` (`~line 39`); add `WatchTimeout time.Duration` to `RunnerOptions` (defaulting to `WatchCallTimeout` in `NewRunner`) and `watchTimeout time.Duration` plus an injectable timer seam `afterFunc func(time.Duration, func()) func() bool` (defaulting to `time.AfterFunc`) on `Runner`; add `RunWithTimeout` / `RunContextWithTimeout` (or `TimeoutFor(d Decision) time.Duration`) so `RunContext` arms the timer with the applied timeout and formats `github-broker: gh ran past %s and was stopped\n` with that applied timeout (`~lines 458-484`). |
| `internal/ghbroker/daemon.go` | In `Broker.Serve` (`~line 892`), pass the timeout selected from `d` (`Watch` → watch timeout, otherwise standard call timeout) into `b.runner` instead of always using `CallTimeout`. |
| `internal/ghbroker/classify_test.go` | Add unit tests pinning `Decision.Watch == true` for `gh run watch` and `gh pr checks --watch`, and `Decision.Watch == false` for `gh pr checks` without `--watch`, `gh run watch --help`, `gh pr checks --watch --help`, other read-only commands, and write commands. |
| `internal/ghbroker/runner_test.go` | Add event-driven unit tests using the injectable `afterFunc` seam (no sleeps, no fragile elapsed-time bounds) pinning `CallTimeout` (`5m0s`), `WatchCallTimeout` (`30m0s`), exit code `ExitTimeout` (124), stderr diagnostic `github-broker: gh ran past <timeout> and was stopped\n`, `OutputCap`, and `Runner.Shutdown` process-group termination. |
| `internal/ghbroker/daemon_test.go` | Add call-site tests through `newBrokerFixture` + `f.serve` pinning that `Broker.Serve` applies `WatchCallTimeout` (`30m0s`) for `gh run watch` and `gh pr checks --watch`, keeps `CallTimeout` (`5m0s`) for `gh pr checks` without `--watch` and other reads, records the audit event via `lastAudit`, and emits the timeout diagnostic naming the applied timeout. |
| `docs/design/boundary-broker.md`, `docs/design/boundary-broker-plan.md` | Mark `BB-D114` built in [`boundary-broker.md`](boundary-broker.md) (status paragraph, [§11](boundary-broker.md#11-the-build-in-the-maintainers-five-steps), and [§15](boundary-broker.md#15-decision-ledger) rows `BB-D2` and `BB-D114`) with pinning test names, and advance `boundary-broker-plan.md` to `stage: BUILT`. |

## Reuse before you write

- **Classifier output:** `Decision` (`internal/ghbroker/classify.go:39`) already carries `Path string`, `ReadsStdin bool`, `Outcome`, and `Set`, computed from `*parsed` inside `Classify` (`classify.go:62-199`). Mirror `ReadsStdin` by adding `Watch bool` populated from `*parsed` (`p.cmd.path` and `p.has("watch")`) so `daemon.go` consumes the classified `Decision` without ever re-parsing raw argv.
- **Grammar entries:** `internal/ghbroker/grammar_gen.go:745` (`"pr checks"`) defines `{long: "watch"}` (no short flag; `-w` is `--web`, which is refused) and `grammar_gen.go:1482` (`"run watch"`) defines `run watch`. Both are already in `readOnly` (`internal/ghbroker/policy.go:156,165`).
- **Runner execution and cleanup:** `Runner.Run` (`internal/ghbroker/runner.go:327`) delegates to `Runner.RunContext` (`runner.go:332`), which already manages process groups (`childProcAttr`), `Runner.Shutdown` (`runner.go:108`), `OutputCap` (`runner.go:40`), and `ExitTimeout` (`runner.go:51,482`). Keep `Runner.Run` and `Runner.RunContext` backward-compatible for all existing callers (including `internal/ghbroker/window.go:555`, which runs writes under `CallTimeout`).
- **Existing test fixtures:** `newRunnerFixture` (`internal/ghbroker/runner_test.go:107`) and `newBrokerFixture` + `f.serve` + `lastAudit` (`internal/ghbroker/daemon_test.go:33-63`) already wire a fake host `gh` and private `HOME` audit log. Reuse them rather than building a second fake-`gh` harness.

## Traps

- **Never re-parse raw argv in `runner.go` or `daemon.go`.** **Constraint (`BB-D114`):** watch status must come from the classifier's parsed canonical `Decision`, never by scanning raw `req.Argv` or `d.Argv` strings (which can contain positional arguments like `--watch` after `--` or flag values).
- **`-w` on `gh pr checks` is `--web`, not `--watch`.** In `grammar_gen.go:755`, `-w` maps to `--web` (refused by `policy.go`), while `--watch` has no short flag. Relying on `p.has("watch")` avoids any flag confusion.
- **`--help` is not a watch call.** `isStandingRead` (`classify.go:215`) admits `--help` for any command; gate `Decision.Watch` with `!p.has("help")` so `gh run watch --help` and `gh pr checks --watch --help` stay on `CallTimeout`.
- **Event-driven timeout tests — no sleeps and no 30-minute waits.** Injecting `afterFunc func(time.Duration, func()) func() bool` (defaulting to `time.AfterFunc` returning `timer.Stop`) lets unit tests inspect the exact `time.Duration` (`30*time.Minute` vs `300*time.Second`) and fire the timeout callback deterministically after the fake `gh` starts, verifying exit 124 and `github-broker: gh ran past 30m0s and was stopped\n` with zero sleeps or wall-clock races.
- **No per-command timeout config key or `YOLO_*` env dial.** **Constraint (`BB-D114`):** `WatchCallTimeout = 30 * time.Minute` is a fixed constant in `internal/ghbroker`; do not add config schema, TOML keys, or environment variables.
- **No `t.Parallel()` and no literal `/tmp`.** Every test uses `t.TempDir()` / `resolvedDir(t)` and leaves nothing in `TMPDIR`.

## Tasks

### Task t1: Implement `BB-D114` 30-minute `WatchCallTimeout` in `internal/ghbroker`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/ghbroker/classify.go`, `internal/ghbroker/runner.go`, `internal/ghbroker/daemon.go`, `internal/ghbroker/classify_test.go`, `internal/ghbroker/runner_test.go`, `internal/ghbroker/daemon_test.go`, `docs/design/boundary-broker.md`, `docs/design/boundary-broker-plan.md`
- **Verify:** `go test -short -timeout 60s ./internal/ghbroker && scripts/vantage-check.sh docs/design/boundary-broker.md docs/design/boundary-broker-plan.md`
- **Criteria:**
  - **c1:** `Decision.Watch` in `internal/ghbroker/classify.go` is `true` exclusively for standing read-only calls to `gh run watch` (canonical path `run watch`) and `gh pr checks --watch` (canonical path `pr checks` with `--watch` present), excluding `--help`, and `false` for `gh pr checks` without `--watch`, all other read-only commands, and all write commands, determined from the classifier's parsed `*parsed` / `Decision` without re-parsing raw argv.
  - **c2:** `internal/ghbroker/runner.go` defines `WatchCallTimeout = 30 * time.Minute` alongside `CallTimeout = 300 * time.Second`, defaults `Runner` to both constants with no per-command timeout config key or env var, and `Broker.Serve` (`internal/ghbroker/daemon.go`) applies `WatchCallTimeout` when `d.Watch` is `true` and `CallTimeout` otherwise (leaving write dispatch in `window.go` on `CallTimeout`).
  - **c3:** On timeout, `Runner` preserves exit code `ExitTimeout` (124), emits `github-broker: gh ran past <timeout> and was stopped\n` naming the applied timeout (`30m0s` for watch calls, `5m0s` for standard calls), preserves audit logging in `Broker.Serve`, preserves the 16 MiB `OutputCap`, and preserves `Runner.Shutdown` process-group termination (`BB-D51`).
  - **c4:** Event-driven unit tests in `internal/ghbroker/classify_test.go`, `internal/ghbroker/runner_test.go`, and `internal/ghbroker/daemon_test.go` cover `gh run watch`, `gh pr checks --watch`, non-watch `gh pr checks`, `--help` forms, write commands, the applied timeout duration, exit code 124, audit logging, and the exact timeout stderr diagnostic naming the applied timeout, with zero `time.Sleep` pass conditions; deleting the `d.Watch` wiring in `daemon.go` fails the `daemon_test.go` tests.
  - **c5:** `docs/design/boundary-broker.md` (status paragraph, [§11](boundary-broker.md#11-the-build-in-the-maintainers-five-steps), and [§15](boundary-broker.md#15-decision-ledger) rows `BB-D2` and `BB-D114`) and `docs/design/boundary-broker-plan.md` (`stage: BUILT`) are updated with pinning test names, and `go test -short -timeout 60s ./internal/ghbroker && scripts/vantage-check.sh docs/design/boundary-broker.md docs/design/boundary-broker-plan.md` passes.
- **Settled, do not re-open:** [`BB-D114`](boundary-broker.md#BB-D114) (from operator request YOLO-JAIL-33, reversible by the owner): 30-minute `WatchCallTimeout` exclusively for `gh run watch` and `gh pr checks --watch`; 300-second `CallTimeout` for every other `gh` call; no per-command timeout config key or schema; watch status from classifier's parsed canonical `Decision`; exit 124 with `github-broker: gh ran past <timeout> and was stopped\n` naming the applied timeout; preserve audit logging, 16 MiB `OutputCap`, and `Runner.Shutdown` (`BB-D51`).
- **Preconditions:** `git status` clean in `internal/ghbroker/` and `docs/design/`; `go test -short -timeout 60s ./internal/ghbroker` passes at base. Stop and report without committing if any named symbol is missing or a red test fails for an unrelated reason.
- **Tests first:** Add failing unit tests in `classify_test.go` (asserting `Decision.Watch` for `run watch`, `pr checks --watch`, `pr checks`, `pr checks --watch --help`, and writes), `runner_test.go` (asserting `WatchCallTimeout == 30*time.Minute` and event-driven timeout diagnostic naming the applied timeout), and `daemon_test.go` (asserting `Broker.Serve` passes `WatchCallTimeout` to the runner for `run watch` and `pr checks --watch`, and `CallTimeout` for `pr checks`, with exit 124, stderr diagnostic, and audit record). Confirm red via `go test -short -timeout 60s ./internal/ghbroker`.
- **Change:** Add `Decision.Watch` in `internal/ghbroker/classify.go`; add `WatchCallTimeout`, `RunnerOptions.WatchTimeout`, injectable `afterFunc`, and timeout-parameterized run method in `internal/ghbroker/runner.go`; select the timeout from `d.Watch` in `internal/ghbroker/daemon.go:892`; update `docs/design/boundary-broker.md` and `docs/design/boundary-broker-plan.md`.
- **Gates:** `go test -short -timeout 60s ./internal/ghbroker`, `scripts/vantage-check.sh docs/design/boundary-broker.md docs/design/boundary-broker-plan.md`, `just format`, and nested-jail smoke verification per `AGENTS.md` (leave whole-tree `just check-ci` to the landing gate).
- **Fences:** Do not touch `internal/config/`, `internal/brokercore/`, `internal/gitbroker/`, `internal/ghbroker/window.go` write timeout behavior, or any other unbuilt item in [`boundary-broker.md`](boundary-broker.md) (`BB-D18`, `BB-D71`, `BB-D84`, `BB-D87`).
- **Commit:** `feat(ghbroker): extend watch call timeout to 30m (BB-D114)`
- **Report:** Paste the red test run, the green gate runs (`go test`, `vantage-check`), and any cosmetic tree adjustment.

## Ships with

- **Unit tests:**
  - `internal/ghbroker/classify_test.go`: `gh run watch 123`, `gh pr checks 42 --watch`, `gh pr checks 42` (non-watch), `gh run watch --help`, `gh pr checks --watch --help`, other standing reads (`gh pr view 42`), and writes (`gh pr comment 42 --body hi`).
  - `internal/ghbroker/runner_test.go`: `WatchCallTimeout` constant value, event-driven timeout firing for both `CallTimeout` (`5m0s`) and `WatchCallTimeout` (`30m0s`) verifying exit 124 and `github-broker: gh ran past <timeout> and was stopped\n`, `OutputCap` intact, and `Runner.Shutdown` intact.
  - `internal/ghbroker/daemon_test.go`: call-site tests through `Broker.Serve` verifying `gh run watch` and `gh pr checks --watch` receive `WatchCallTimeout`, `gh pr checks` receives `CallTimeout`, timeout returns exit 124 with the applied-timeout diagnostic, and `lastAudit` records the call.
- **Docs:** `docs/design/boundary-broker.md` (status paragraph, [§11](boundary-broker.md#11-the-build-in-the-maintainers-five-steps) table, [§15](boundary-broker.md#15-decision-ledger) `BB-D2` and `BB-D114` rows) and `docs/design/boundary-broker-plan.md` (`stage: BUILT`). No reference doc under `docs/reference/` claims a flat 300s `gh` broker timeout (verified against `ec8d17517459`).
- **Config / CLI / generated files:** None. No new config keys, flags, or generated files.
- **Cheap choices (implementer's):** exact helper method name on `Runner` (`RunWithTimeout` vs `RunContextWithTimeout` vs `TimeoutFor`), and exact test function names.
- **Stop and ask:** none — all behavioral questions are settled in [`BB-D114`](boundary-broker.md#BB-D114).

## Don't

- Don't add a per-command timeout config key, TOML schema, or `YOLO_*` environment variable (`BB-D114`).
- Don't inspect raw `req.Argv` or string-match `d.Argv` in `daemon.go` or `runner.go` — use `Decision.Watch` set by `Classify`.
- Don't use `time.Sleep` or wall-clock elapsed bounds to test the 30-minute timeout.
- Don't bundle `BB-D18`, `BB-D71`, `BB-D84`, or `BB-D87` into this slice.
