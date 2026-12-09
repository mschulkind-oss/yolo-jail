---
title: "Implementation plan: host-service readiness timeout ceiling"
date: 2026-12-09
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 (widen serviceReadyTimeoutDefault to 30s and pin ceiling + fast crash exit in internal/cli/run) and Task t2 (update current-values tables in docs/reference/)"
depends-on:
  - host-service-readiness-timeout.md
tags: [plan, loopholes, host-services, startup, reliability]
summary: "Two-task build hand-off to widen serviceReadyTimeoutDefault from 5s to 30s with unit tests in internal/cli/run and update the four reference-doc current-values tables."
---

# Implementation plan: host-service readiness timeout ceiling

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-09. Planning only; no
runtime code changed by this document. **Design:**
[`host-service-readiness-timeout.md`](host-service-readiness-timeout.md) (`SR-D1` settled as a
designer decision from an operator request, reversible by the owner).

Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and
is the first thing to be wrong. Stop and report without committing if a named symbol is gone, a
task fence has unrelated work, or a gate fails outside scope.

## Map

| Path | Change |
| :--- | :--- |
| `internal/cli/run/loopholesruntime.go` | Raise `serviceReadyTimeoutDefault` from `5 * time.Second` to `30 * time.Second` (line 1114); update the adjacent stale "five-second default" comment on `mcpAuthReadinessBudget` (line 1134). |
| `internal/cli/run/runcmd.go` | Update the stale `5s` / "five real seconds" doc comment on `Options.ServiceReadyTimeout` (lines 591–595) to `30s`. |
| `internal/cli/run/hostservices_test.go` | Update the stale "production 5s" comment in `TestExternalServiceWaitsForCompleteEndpoint` (line 191); keep `TestExternalServiceReportsCrashImmediately` intact; add unit test(s) pinning the widened `serviceReadyTimeoutDefault` ceiling (`30 * time.Second`, below `mcpAuthReadinessBudget`) through `(*Options).serviceReadyTimeout()` / `serviceReadyTimeoutFor(...)` and verifying fast exit-on-crash returns well before the widened ceiling. |
| `docs/reference/claude-oauth-interposition.md`, `docs/reference/loophole-transport.md`, `docs/reference/loophole-protocol.md`, `docs/reference/host-service-startup-diagnostics.md` | Update the `serviceReadyTimeoutDefault` row in each current-values table from `5s` to `30s`. |

## Reuse and traps

- **Already implemented — do not duplicate:** early non-zero daemon exit handling is already live
  in `waitServiceReadyUntilWithTimeout` (`internal/cli/run/loopholesruntime.go:1185-1193`, driven by
  `go func() { _ = cmd.Wait(); close(exited) }()` at line 1642) and already pinned by
  `TestExternalServiceReportsCrashImmediately` (`internal/cli/run/hostservices_test.go:315-343`).
- **Do not touch out-of-scope constants:** keep `mcpAuthReadinessBudget` (`45 * time.Second`) and
  `serviceTermGraceDefault` (`5 * time.Second`) unchanged.
- **Do not widen scope:** concurrent daemon startup (`00a5fc243`) and event-driven readiness
  (`fd2117667`) are not on HEAD and are out of scope.
- **Keep unit tests fast and leak-free:** do not let any unit test sleep for 30 real seconds.
  `TestExternalServiceWaitsForCompleteEndpoint` (`hostservices_test.go:199`) tries `time.Second`
  first and only falls back to `serviceReadyTimeoutDefault` if `sh` starts slowly; keep that
  fast-path intact. Any new ceiling test should assert `o.serviceReadyTimeout()` /
  `o.serviceReadyTimeoutFor(hd)` directly (zero sleep) and keep `TestExternalServiceReportsCrashImmediately`
  proving that crash exit returns far below `serviceReadyTimeoutDefault`.
- **Temp-dir hygiene:** run tests under `umask 022 && python3 scripts/tmp-leak-gate.py`.

## Tasks

### Task t1: Widen `serviceReadyTimeoutDefault` to 30s and pin ceiling and fast crash exit

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/cli/run/loopholesruntime.go`, `internal/cli/run/runcmd.go`, `internal/cli/run/hostservices_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli/run && just lint-ci`
- **Criteria:**
  - **c1:** `serviceReadyTimeoutDefault` in `internal/cli/run/loopholesruntime.go` is `30 * time.Second`, strictly below `mcpAuthReadinessBudget` (`45 * time.Second`), and stale `5s` comments on `mcpAuthReadinessBudget` (`loopholesruntime.go`), `Options.ServiceReadyTimeout` (`runcmd.go`), and `TestExternalServiceWaitsForCompleteEndpoint` (`hostservices_test.go`) are updated to `30s`.
  - **c2:** Existing early non-zero daemon exit handling in `waitServiceReadyUntilWithTimeout` and `TestExternalServiceReportsCrashImmediately` remain intact without re-implementation.
  - **c3:** Unit tests in `internal/cli/run/hostservices_test.go` pin the widened default readiness ceiling via `(*Options).serviceReadyTimeout()` and `(*Options).serviceReadyTimeoutFor(...)` (confirming `30 * time.Second` for ordinary daemons and `mcpAuthReadinessBudget` for detached `mcp-auth-share`) and verify fast crash-exit reporting returns well before `serviceReadyTimeoutDefault`.
  - **c4:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli/run` and `just lint-ci` pass with zero TMPDIR leaks.

- **Settled, do not re-open:** `SR-D1` (30-second ceiling, no new config knob, no scope expansion to concurrent startup or event-driven readiness).
- **Tests first:** Add a unit test in `internal/cli/run/hostservices_test.go` asserting that a zero-value `Options` yields `30 * time.Second` from `serviceReadyTimeout()` and `serviceReadyTimeoutFor(&loopholes.HostDaemon{})` (and `< mcpAuthReadinessBudget`), confirm it fails against the current `5 * time.Second`, then apply the constant change.
- **Change:** Update `serviceReadyTimeoutDefault` to `30 * time.Second` in `internal/cli/run/loopholesruntime.go`, update the three adjacent stale `5s` comments, and add the unit test pinning the widened ceiling alongside `TestExternalServiceReportsCrashImmediately`.
- **Fence:** Do not edit `docs/reference/` (handled in `t2`), do not add config keys or env vars, and do not change `serviceTermGraceDefault` or `mcpAuthReadinessBudget`.
- **Commit:** `fix(run): widen serviceReadyTimeoutDefault from 5s to 30s`

### Task t2: Update `serviceReadyTimeoutDefault` current-values rows in reference docs

- **Seat:** docs
- **After:** t1
- **Waits on questions:** none
- **Scope:** `docs/reference/claude-oauth-interposition.md`, `docs/reference/loophole-transport.md`, `docs/reference/loophole-protocol.md`, `docs/reference/host-service-startup-diagnostics.md`
- **Verify:** `uvx vantage-check docs/reference/claude-oauth-interposition.md docs/reference/loophole-transport.md docs/reference/loophole-protocol.md docs/reference/host-service-startup-diagnostics.md`
- **Criteria:**
  - **c1:** Each of the four reference docs updates its `serviceReadyTimeoutDefault` current-values row from `5s` to `30s` without altering unrelated prose.
  - **c2:** `uvx vantage-check` passes on all four modified Markdown files.

- **Settled, do not re-open:** `SR-D1`.
- **Change:** Update the `serviceReadyTimeoutDefault` table cell from `5s` to `30s` in `docs/reference/claude-oauth-interposition.md`, `docs/reference/loophole-transport.md`, `docs/reference/loophole-protocol.md`, and `docs/reference/host-service-startup-diagnostics.md`.
- **Fence:** Documentation only; no Go code changes and no `CHANGELOG.md` edit.
- **Commit:** `docs(reference): update serviceReadyTimeoutDefault tables from 5s to 30s`
