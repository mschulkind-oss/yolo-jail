---
title: "Host-service readiness timeout ceiling"
date: 2026-12-09
status: accepted
stage: DECIDED
next: "Execute Task t1 (widen serviceReadyTimeoutDefault to 30s with unit tests in internal/cli/run) and Task t2 (update current-values tables in docs/reference/) in host-service-readiness-timeout-plan.md, then graduate into docs/reference/loophole-protocol.md"
tags: [loopholes, host-services, startup, reliability, timeout]
summary: "Widens the default spawned host-service readiness deadline (serviceReadyTimeoutDefault) from 5s to 30s so host daemons are not falsely SIGKILLed under host CPU/I/O contention, while preserving immediate failure on early non-zero daemon exit and adding zero happy-path latency."
vantage:
  status-chip: true
---

# Host-service readiness timeout ceiling

**Status:** 2026-12-09 (audited at `d4170e8d1`).
Design accepted (`SR-D1` is a designer decision from an operator request, reversible by the owner).
Companion build plan: [`host-service-readiness-timeout-plan.md`](host-service-readiness-timeout-plan.md).

**Needs your ruling:** None. Every decision is settled in the [Decision Ledger](#decision-ledger);
[SR-D1](#SR-D1) is a designer decision from an operator request that the owner may overturn.

> **In short.** Under host CPU or I/O contention, spawning Go host daemons can push startup and
> initialization past the current 5-second `serviceReadyTimeoutDefault`, causing the launcher to
> `SIGKILL` healthy daemons before they bind their endpoint. Raising `serviceReadyTimeoutDefault`
> from `5s` to `30s` ([SR-D1](#SR-D1)) gives slow host starts headroom below the 45-second MCP auth
> budget without adding any latency to the happy path, while existing early-exit detection
> continues to fail fast when a daemon crashes.

## 1. Problem and observed failure

In real host trace `8e0fab768e485babe7239095e19473e5` (`goldfish`, `754d7eab9007`, 2026-12-08),
host CPU and I/O contention pushed Go host-daemon startup and initialization past 5 seconds:
`mcp-auth-broker` (which carries a 45-second budget via `mcpAuthReadinessBudget`) took 6.51 seconds
between `helper start:` and `service.startup`. Meanwhile, nine other host services (`journal`,
`host-processes`, `git-broker`, `serial`, `github-broker`, `aws-auth`, `openai-auth-broker`,
`copilot-auth-broker`, `claude-oauth-broker`) logged `helper start:` and were `SIGKILL`ed 4.99
seconds later by `serviceReadyTimeoutDefault = 5s`, leading to a hard launch refusal.

A 5-second ceiling is too tight for cold or contended host starts, especially when multiple Go
binaries initialize concurrently on a busy host.

## 2. Current behavior on HEAD

Audited at `d4170e8d1`:

- **Default readiness deadline:** `const serviceReadyTimeoutDefault = 5 * time.Second` at
  `internal/cli/run/loopholesruntime.go:1114`, returned by `(*Options).serviceReadyTimeout()`
  unless overridden by the test-only seam `Options.ServiceReadyTimeout`
  (`internal/cli/run/runcmd.go:591`).
- **MCP auth exception:** `var mcpAuthReadinessBudget = 45 * time.Second` at
  `internal/cli/run/loopholesruntime.go:1135`, returned by `serviceReadyTimeoutFor(hd)` for
  detached `mcp-auth-share` daemons.
- **Polling loop:** `waitServiceReadyUntilWithTimeout`
  (`internal/cli/run/loopholesruntime.go:1157-1215`) polls `reachable()` on the real wall clock
  every `servicePollInterval = 50 * time.Millisecond` (`loopholesruntime.go:1123`) and returns `""`
  immediately as soon as `reachable()` succeeds.
- **Early non-zero exit handling (already implemented):** `startExternalService` spawns
  `go func() { _ = cmd.Wait(); close(exited) }()` (`loopholesruntime.go:1642`). When `exited`
  closes before readiness, `waitServiceReadyUntilWithTimeout` (`loopholesruntime.go:1185-1193`)
  re-checks `reachable()` once and, if `cmd.ProcessState` is non-zero, returns
  `"exited at startup (" + st.String() + ")"` immediately without waiting for the deadline. This
  behavior is already pinned by `TestExternalServiceReportsCrashImmediately`
  (`internal/cli/run/hostservices_test.go:315-343`).
- **Startup refusal handling (already implemented):** when the opt-in startup-reason channel
  delivers an accepted refusal record, `refused` closes and ends the wait immediately
  (`loopholesruntime.go:1178-1184`).

Note: concurrent daemon startup (`00a5fc243`) and event-driven readiness (`fd2117667`) referenced
in the original trace report are not ancestors of `d4170e8d1`. Even with 50 ms polling, widening
`serviceReadyTimeoutDefault` adds zero latency on the happy path because the loop returns on the
first poll where `reachable()` is true.

## 3. Decision: widen the default readiness ceiling to 30 seconds (`SR-D1`)

*Designer decision from an operator request (2026-12-09, reversible by the owner).*

### 3.1 Normative behavior

- **Default ceiling:** `serviceReadyTimeoutDefault` is **`30 * time.Second`** (30 seconds). This
  sits at the top of the operator-requested 20s–30s range, leaves a 4.6x margin over the observed
  6.51s contended startup, and stays strictly below `mcpAuthReadinessBudget` (`45 * time.Second`).
- **Happy path:** unchanged — `waitServiceReadyUntilWithTimeout` returns immediately as soon as
  `reachable()` is true, adding zero latency to healthy starts.
- **Failure paths (all unchanged in semantics):**
  - **Non-zero early exit:** returns immediately with `"exited at startup (<status>)"` without
    waiting out the 30-second ceiling.
  - **Startup-reason refusal:** returns `serviceRefusedStartup` immediately without waiting out
    the 30-second ceiling.
  - **Clean exit (status 0) without reachability:** continues polling until the 30-second deadline
    (allowing a daemon that forks/hands off to publish its endpoint), then reports the timeout.
  - **Unresponsive daemon:** at the 30-second deadline, reports
    `"did not become reachable within 30s"`, terminates the daemon's process group (`SIGKILL`),
    and emits the existing non-suppressible warning naming the loophole, awaited path, and log
    file.
- **No new configuration knob:** `serviceReadyTimeoutDefault` stays a code constant, not a
  user-facing config key or environment variable. `Options.ServiceReadyTimeout` remains a
  test-only seam so unit tests never pay real multi-second waits.
- **Per-daemon independence:** each spawned daemon receives its own absolute `readyDeadline`
  computed from `time.Now().Add(readyWait)`. There is no shared readiness lock or cross-daemon
  budget.
- **Existing state:** no persisted files, config schemas, or IPC formats change.

### 3.2 Forbidden behavior

- Do not re-implement or weaken `waitServiceReadyUntilWithTimeout`'s early non-zero exit path or
  startup-reason refusal path.
- Do not switch the readiness deadline from the real wall clock (`time.Now()`) to the injectable
  logical clock (`Options.Now`), which tests freeze and would turn timeouts into hangs.
- Do not add sleep-based elapsed-time pass budgets to unit tests; pin the widened constant and
  fast crash-exit behavior without fragile timing assumptions.

### 3.3 Observable outcomes (what done looks like)

1. A spawned host service that takes longer than 5 seconds (and up to 30 seconds) to bind its
   endpoint under host load succeeds instead of being `SIGKILL`ed at 5 seconds.
2. A spawned host service that exits non-zero at startup fails immediately with its exit status
   and log path, well before the 30-second ceiling.
3. A spawned host service that never becomes reachable warns with `"did not become reachable
   within 30s"` (or the injected test timeout) and kills its process group.
4. Adjacent code comments and current-values tables in `docs/reference/` reflect `30s` instead of
   the stale `5s`.

## 4. Non-goals

- **Event-driven readiness (`fd2117667`)** and **concurrent host-daemon startup (`00a5fc243`)**:
  not on HEAD and out of scope for this change.
- **`mcpAuthReadinessBudget` (`45s`)** and **`serviceTermGraceDefault` (`5s`)**: unchanged.
- **User-configurable timeout knob**: not needed; a 30-second ceiling covers contended host starts
  without adding config surface.

---

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SR-D1"></a>**SR-D1** | *Designer decision from an operator request (2026-12-09, reversible by the owner).* **Widen `serviceReadyTimeoutDefault` from `5 * time.Second` to `30 * time.Second` with no new config knob, keeping existing early non-zero exit handling intact.** Fits the requested 20s–30s range, stays below `mcpAuthReadinessBudget` (45s), adds zero happy-path latency, and prevents false `SIGKILL`s under host CPU/I/O contention. Rejected alternatives: keeping 5s (fails under observed 6.51s contended startup); choosing 20s (narrower margin under heavy contention with identical zero happy-path cost); adding a user config/env knob (unnecessary config surface for an internal startup ceiling); re-implementing early-exit handling (already live in `waitServiceReadyUntilWithTimeout` and pinned by `TestExternalServiceReportsCrashImmediately`). | 2026-12-09 | [§3](#3-decision-widen-the-default-readiness-ceiling-to-30-seconds-sr-d1) | — |

---

## Open Questions

None. Every decision is settled in the [Decision Ledger](#decision-ledger) as a designer decision
from an operator request that the owner may overturn.
