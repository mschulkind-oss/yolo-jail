---
title: "Implementation plan: boundary broker remaining slices (macOS notifier, BB-D113 Option B audit events, legacy windowed-set retirement)"
date: 2026-12-08
status: accepted
stage: BUILT
planning-actions: none
next: "None for p1–p3 (landed on main); BB-D114 (30-minute watch timeout) is tracked in boundary-broker.md"
depends-on:
  - boundary-broker.md
tags: [design, broker, notifications, audit, approvals, macos, plan]
summary: "Tree-grounded implementation plan for the three remaining unbuilt slices in boundary-broker.md: (1) macOS terminal-notifier ≥ 3.0 integration in internal/approvalnotify with Homebrew formula dependency in tools/release-wiring/update-homebrew.sh and a yolo check warning row on macOS (OQ-BB4, BB-D35, BB-D36, BB-D71); (2) audit-completeness events for grant ends, revokes, expiries, and working-set changes in internal/brokeraudit and internal/brokerstore (BB-D113 Option B); and (3) retiring legacy windowed-set, max_window/admit, and --for session leftovers in internal/config, internal/brokerstore, and internal/cli (BB-D76, BB-D79, BB-D83)."
---

# Implementation plan: boundary broker remaining slices

**Status:** 2026-12-10. Tasks `p1` (`169502fa8`), `p2` (`1f2835bae`), and `p3` (`f9137d4d5`) landed on `main`, and [`boundary-broker.md`](boundary-broker.md) has been updated to match `7ebac43d8`. Remaining unbuilt work in [`boundary-broker.md`](boundary-broker.md) includes [`BB-D114`](boundary-broker.md#BB-D114) (30-minute watch timeout for `gh run watch` and `gh pr checks --watch`), [`BB-D18`](boundary-broker.md#BB-D18), [`BB-D71`](boundary-broker.md#BB-D71) (per-user singleton toast-notifier daemon), [`BB-D84`](boundary-broker.md#BB-D84) (`approvals.buttons`), [`BB-D87`](boundary-broker.md#BB-D87), and the `yolo notify` ping channel tracked in [`agent-event-watchers.md`](agent-event-watchers.md). **Design:** [`boundary-broker.md`](boundary-broker.md).

**Precedence:** The design wins on behavior, the tree wins on cosmetic facts, and this plan is advice and first to be wrong. Do not reopen any settled ruling in [`boundary-broker.md` §15](boundary-broker.md#15-decision-ledger), including [`OQ-BB4`](boundary-broker.md#15-decision-ledger), `BB-D35`, `BB-D36`, `BB-D76`–`BB-D83`, `BB-D113`, and [`OQ-BB23`](boundary-broker.md#OQ-BB23). Note that `yolo notify` ping delivery replacing background `wait` belongs to [`agent-event-watchers.md`](agent-event-watchers.md) and is out of scope here. Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, a sibling file is dirty, a fix crosses a task fence, or an out-of-scope gate fails.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Opt-in host notifier (`approval-notify`) | `internal/approvalnotify/main.go`, `notifier.go`, `bus.go`, `guard.go`, `internal/cli/internal.go` (`approval-notify`, `approval-notify-guard`), `internal/cli/internalapprovalnotify_test.go` | Hidden host-only `yolo internal approval-notify` entry point reading `brokerstore.EventView` JSON on stdin and invoking `yolo approve` via `Decision`; currently gated to `goos == "linux"` and D-Bus |
| Homebrew formula generator & tests | `tools/release-wiring/update-homebrew.sh`, `.github/workflows/release.yml`, `tools/release-wiring/releasewiring_test.go` (`TestHomebrewFormulaHeredocNeverExecutesLiteralYoloForNormalOrBackfill`, `TestReleasePushesTheFormulaTheDocsInstall`) | Generates `yolo-jail.rb` during `release.yml` (`publish` and `homebrew-only` jobs) and pins formula contents in Go tests |
| Host readiness checks (`yolo check`) | `internal/cli/check/brokeredscope.go`, `internal/cli/check/brokeredaccept_test.go` | Detects selected brokered packs on the active setup and reports broker scope/config readiness rows |
| Host broker audit log & CLI reader | `internal/brokeraudit/brokeraudit.go` (`Event`, `Log.Append`, `Log.AppendContext`, `Log.RequiredContext`), `internal/brokercore/audit.go`, `internal/cli/audit.go`, `internal/cli/audit_test.go`, `internal/cli/audit_display_test.go` | Single locked JSONL audit log (`~/.local/share/yolo-jail/broker/audit.jsonl`, 0600, rotated at 8 MiB × 4 archives) with service-neutral `Event` schema and `yolo audit --event/--service/--workspace/--grant` reader |
| Request, grant, and working-set store | `internal/brokerstore/store.go` (`Decide`, `DecideWorking`, `Revoke`, `End`, `audit`), `working.go` (`AddWorking`, `EndWorking`, `RevokeIn`), `workingresource.go` (`EndWorkingResource`), `watch.go` (`EventGrantUsed`, `EventGrantEnded`) | Locked file-backed store with 7-day retention for decided requests, ended grants, and ended working-set entries; already emits `request`, `decision`, `grant-used`, and lifetime `grant-ended` audit lines |
| Legacy windowed-set & `--for session` config/CLI | `internal/config/brokered.go` (`brokeredSetMaxWindowKey`, `brokeredSetAdmitKey`, `MaxWindow`, `"session"` bound), `internal/brokerstore/store.go` (`sessionLimit`, `Policy.Session`, `Window`, `MaxWindow`, `Uses`), `internal/cli/approve.go` (`--for <duration\|session>`) | Remaining windowed-set and `--for session` machinery that `BB-D76`, `BB-D79`, and `BB-D83` retired (git pushes and pack calls already refuse `--for session` in `internal/cli/approve.go`) |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `p1` | `build` | `internal/approvalnotify/`, `tools/release-wiring/update-homebrew.sh`, `tools/release-wiring/releasewiring_test.go`, `internal/cli/check/` | Add macOS `terminal-notifier` ≥ 3.0 backend to `approvalnotify`, add conditional `depends_on "terminal-notifier"` (`on_macos` / `on_arm` / `on_sonoma :or_newer`) to `update-homebrew.sh` with formula test coverage, and add the macOS `yolo check` warning row when a brokered pack is selected without `terminal-notifier` ≥ 3.0; do not alter Linux D-Bus behavior or touch `brokeraudit`/`brokerstore` |
| `p2` | `build` | `internal/brokeraudit/brokeraudit.go`, `internal/brokercore/audit.go`, `internal/brokerstore/store.go`, `internal/brokerstore/working.go`, `internal/brokerstore/workingresource.go`, `internal/cli/audit.go`, plus unit tests | Emit synced audit events for grant ends (revoke, expiry, use exhaustion) and working-set additions/removals/revocations (`BB-D113` Option B), and ensure `yolo audit` displays and filters them cleanly; do not change `yolo approve --json --ended` schema or touch `approvalnotify` |
| `p3` | `build` | `internal/config/brokered.go`, `internal/brokerstore/store.go`, `internal/cli/approve.go`, plus unit tests in `internal/config/`, `internal/brokerstore/`, `internal/cli/` | Retire legacy windowed-set config fields (`max_window`, `admit`, `window`, `uses`) with clear refusal/migration guidance where appropriate and remove `--for session` from `yolo approve` and `brokerstore` (`BB-D76`, `BB-D79`, `BB-D83`); preserve exact Allow-once, timed `--for <duration>`, working-set, and `github-write-scopes` cell-table behavior |
| `p4` | `verify` | `docs/design/boundary-broker.md`, `docs/design/boundary-broker-plan.md` | Run combined verification across `approvalnotify`, `brokeraudit`, `brokercore`, `brokerstore`, `config`, `cli`, `cli/check`, and `tools/release-wiring`, confirm every `BB-D35`/`BB-D36`/`BB-D76`–`BB-D83`/`BB-D113` done condition holds, and update design and plan stage/evidence |

## Reuse and traps

- **Event-driven tests against fake `terminal-notifier`, never real GUI or sleeps.** [`boundary-broker.md` §11.6](boundary-broker.md#116-testing-constraints) requires testing the macOS notifier against a fake `terminal-notifier` script/binary that prints a chosen action (`@CLOSED`, `@TIMEOUT`, exit 3, exit 4, version < 3.0, or an action button label) with no `time.Sleep` pass conditions. Keep the `terminal-notifier` runner testable on Linux as well as darwin (inject `goos`, `lookPath`, and command runner in `approvalnotify`).
- **Homebrew formula nesting (`BB-D35`).** `depends_on "terminal-notifier"` must sit inside `on_macos`, `on_arm`, and `on_sonoma :or_newer` in `tools/release-wiring/update-homebrew.sh` so Linux Homebrew, Intel Macs, and Apple-silicon Macs before macOS 14 never pull a source build requiring full Xcode. Keep the existing `releasewiring_test.go` checks green and add a test asserting that exact nesting.
- **Alerts-style first-notification marker (`BB-D36`).** Key the one-time Alerts-style hint marker under `paths.BrokerDir()` (`internal/paths/paths.go`) by the notifier's bundle identifier so a future signed helper app prompts once more. Never treat `@TIMEOUT`, body click, or empty-stdout exit as Allow; re-show at most once per request before falling back to the no-notifier path.
- **Audit-completeness durability (`BB-D113` Option B).** Every grant end (`revoke`, `expired`, `used`) and working-set lifecycle transition (`working-added`, `working-ended`, or the existing `brokeraudit` naming convention) must append under the store's audit path without breaking the existing `request` / `decision` / `grant-used` / `grant-ended` tests (`internal/ghbroker/window_test.go`, `internal/ghbroker/daemon_test.go`, `internal/brokercore/core_test.go`, `internal/cli/ghbrokerapproval_test.go`). Keep records masked/bounded per `RH-D6` and verify `yolo audit --event` and `--workspace` filtering.
- **No silent regressions on `github-write-scopes` or `git-broker` when retiring windowed sets (`p3`).** Before removing `max_window`, `admit`, or `sessionLimit`, grep all call sites across `internal/ghbroker`, `internal/gitbroker`, `internal/callbroker`, `internal/brokerstore`, `internal/config`, and `internal/cli` so exact Allow-once, timed `--for <duration>` (including cell-scoped GitHub timed grants from `a5b25682c`), and working-set entries stay untouched.

## Tasks

### Task p1: macOS `terminal-notifier` integration, Homebrew formula dependency, and `yolo check` row

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/approvalnotify ./internal/cli/check ./tools/release-wiring`
- **Criteria:**
  - **c1:** `internal/approvalnotify` dispatches `goos == "darwin"` to a `terminal-notifier` ≥ 3.0 backend implementing [`OQ-BB4`](boundary-broker.md#15-decision-ledger), `BB-D36`, and `BB-D71` (keeping `goos == "linux"` on D-Bus and refusing in-jail execution): resolves `terminal-notifier` once, treats version < 3.0 as absent, passes request choices as `-action` values with no `-timeout`, maps `@CLOSED` to Deny, treats `@TIMEOUT` / unexpected output / non-3/4 empty exit as non-Allow (re-showing at most once per request before falling back), handles exit 3/4 cleanly as no-notifier fallback, and persists the one-time Alerts-style hint marker under `paths.BrokerDir()` keyed by the notifier's bundle ID.
  - **c2:** Deterministic unit tests in `internal/approvalnotify` drive a fake `terminal-notifier` binary across action click, `@CLOSED`, `@TIMEOUT` re-show once then fallback, exit 3/4, version < 3.0, and one-time Alerts marker without `time.Sleep` pass conditions.
  - **c3:** `tools/release-wiring/update-homebrew.sh` adds `depends_on "terminal-notifier"` nested inside `on_macos` / `on_arm` / `on_sonoma :or_newer` (`BB-D35`), pinned by a test in `tools/release-wiring/releasewiring_test.go`.
  - **c4:** On `darwin`, when any brokered pack is selected and `terminal-notifier` ≥ 3.0 is absent from `PATH`, `yolo check` emits a warning row naming `brew install terminal-notifier`, noting the full-Xcode source build on Intel or macOS < 14, and stating that requests wait for `yolo approve` (and emits nothing when no brokered pack is selected or on non-darwin hosts), pinned by unit tests in `internal/cli/check/`.

### Task p2: Audit-completeness events for grant ends, revokes, expiries, and working-set changes (`BB-D113` Option B)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/brokeraudit ./internal/brokercore ./internal/brokerstore ./internal/ghbroker ./internal/cli`
- **Criteria:**
  - **c1:** `internal/brokeraudit/brokeraudit.go`, `internal/brokercore/audit.go`, `internal/brokerstore/store.go`, `internal/brokerstore/working.go`, and `internal/brokerstore/workingresource.go` emit lifecycle audit events for grant ends (explicit `Revoke`, clock expiry observed at prune/check, and use exhaustion) and working-set transitions (`AddWorking` / `DecideWorking`, `EndWorking`, `EndWorkingResource`, `RevokeIn`), carrying `service`, `workspace`, grant/working-set `id`, and end `reason` (`BB-D113` Option B).
  - **c2:** Each lifecycle transition emits its audit event at most once (no duplicate `grant-ended` lines on repeated prune or inspect calls), while preserving existing `request`, `decision`, and `grant-used` audit invariants.
  - **c3:** `internal/cli/audit.go` renders the new lifecycle event kinds readably and filters them via `--event`, `--service`, `--workspace`, and `--grant`, with unit tests in `internal/brokerstore/` and `internal/cli/`.

### Task p3: Retire legacy windowed-set and `--for session` leftovers (`BB-D76`, `BB-D79`, `BB-D83`)

- **Seat:** build
- **After:** p2
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/config ./internal/brokerstore ./internal/ghbroker ./internal/gitbroker ./internal/callbroker ./internal/cli`
- **Criteria:**
  - **c1:** `internal/cli/approve.go` and `internal/brokerstore/store.go` remove `"session"` / `sessionLimit` acceptance from `yolo approve --for` and `brokerstore.Store.Decide`, updating `approveUsage` and `ErrInvalidDuration` to accept positive durations only and refusing `--for session` with next-step guidance (`yolo approve <id> --for 15m`) (`BB-D83`).
  - **c2:** `internal/config/brokered.go` removes or explicitly refuses legacy windowed-set config keys (`max_window`, `admit`, `window`, `uses`) with clear next-step guidance pointing to the current TOML `[allow.<source>]` / `[requests.<source>]` model (`BB-D76`, `BB-D79`), with affected config and store tests updated.
  - **c3:** Exact Allow-once, timed `--for <duration>` (including GitHub cell-scoped timed grants and git ref-scoped timed grants), and working-set grants remain green across `./internal/config`, `./internal/brokerstore`, `./internal/ghbroker`, `./internal/gitbroker`, `./internal/callbroker`, and `./internal/cli`.

### Task p4: Combined verification and stage advancement

- **Seat:** verify
- **After:** p1, p2, p3
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/approvalnotify ./internal/brokeraudit ./internal/brokercore ./internal/brokerstore ./internal/config ./internal/ghbroker ./internal/gitbroker ./internal/callbroker ./internal/cli ./internal/cli/check ./tools/release-wiring && scripts/vantage-check.sh docs/design/boundary-broker.md docs/design/boundary-broker-plan.md`
- **Criteria:**
  - **c1:** The combined verification command passes cleanly with `p1`, `p2`, and `p3` integrated, confirming every done condition for `BB-D35`, `BB-D36`, `BB-D71`, `BB-D76`–`BB-D83`, and `BB-D113`.
  - **c2:** `docs/design/boundary-broker.md` (status paragraph, [§11](boundary-broker.md#11-the-build-in-the-maintainers-five-steps) build-status table, and Decision Ledger rows [`OQ-BB4`](boundary-broker.md#15-decision-ledger), `BB-D35`, `BB-D36`, `BB-D71`, `BB-D76`–`BB-D83`, `BB-D113`) and `docs/design/boundary-broker-plan.md` are updated with commit SHAs and pinning test names and advanced to `stage: BUILT` (noting that `yolo notify` ping delivery remains tracked in `docs/design/agent-event-watchers.md`).
