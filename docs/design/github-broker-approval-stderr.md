---
title: "GitHub broker: clear stderr when interactive approval succeeds"
date: 2026-12-08
status: accepted
stage: DECIDED
next: "Implement GBA-D1–GBA-D3 from docs/design/github-broker-approval-stderr-plan.md in internal/ghbroker/window.go and internal/ghbroker/window_test.go"
depends-on:
  - github-write-scopes.md
  - boundary-broker.md
tags: [design, github, gh, broker, approvals, stderr, ux]
summary: "When a gh write triggers interactive approval and the human approves it during the initial wait window, github-broker currently writes the pre-wait policy notice ('needs the human's approval here... To allow it once, answer the request that follows') to stderr before waiting and emits no confirmation after gh exits 0, misleading agents into retrying approved calls. Defer the pre-wait policy notice until a non-running outcome (GBA-D1), emit a clear one-line stderr confirmation naming the approved request when interactive approval succeeds with exit 0 (GBA-D2), and preserve all non-approved refusal/timeout stderr and exit codes unchanged (GBA-D3)."
vantage:
  status-chip: true
---

# GitHub broker: clear stderr when interactive approval succeeds

**Status:** 2026-12-08 — `DECIDED` (zero open questions). Ready to build from
[the companion plan](github-broker-approval-stderr-plan.md). Decisions `GBA-D1`–`GBA-D3` are
designer decisions carrying out operator request YOLO-JAIL-15 (part 3), reversible by the owner.

**Needs your ruling:** None.

> **In short.** `github-broker` currently prints its pre-wait policy stop (`"needs the human's
> approval here... To allow it once, answer the request that follows"`) to `stderr` *before*
> waiting for the human's answer, and prints nothing to `stderr` when the human approves the
> request during the wait window and `gh` exits `0`. Agents reading `stderr` + exit `0` mistake
> the approved call for a refusal and retry it (for example, posting duplicate PR reviews).
> Deferring that pre-wait notice so it prints only on non-running outcomes and printing a one-line
> confirmation when interactive approval succeeds with exit `0` removes the contradiction while
> leaving every refusal, denial, and timeout path byte-for-byte unchanged.

## 1. Problem and root cause

In `internal/ghbroker/window.go`, `Broker.windowWithScope` evaluates a windowed `gh` write with
`b.evaluateWrite(...)` and, when `assessment.Verdict == "asks"`, writes `assessment.message`
directly to `stderr` at `window.go:144-146` **before** calling `SpendExactOrFileContext` and
`b.waitStatus(parentCtx, jail, q.ID)`.

`assessment.message` is populated by:

- `cellStopMessage` (`internal/ghbroker/cells.go:192-206`), whose wording explicitly assumes that
  the pending-request menu will follow on `stderr`:
  `"github-broker: <action> needs the human's approval here: ... To allow it once, answer the request that follows. ..."`,
- merged/closed/unreadable working-set state notices (`internal/ghbroker/evaluate.go:415,421,428`),
  and
- repository-level grant miss explanations captured from `approveRunCovered`, `runsCovered`,
  `releasesCovered`, and `projectsCovered` (`internal/ghbroker/evaluate.go:137,161,184,204`).

When the wait times out (`b.waitStatus` returns an error), `windowWithScope` returns
`(ExitTempFail, pendingMessage(...))` and `daemon.go` writes `pendingMessage(...)` to `stderr`
immediately after `assessment.message`. In that case, `"answer the request that follows"` is
accurate because the request ID and `yolo approve <id>` menu do follow.

When the human approves the request during the initial wait window (`holdBudget`, 30 s), however:

1. `b.waitStatus` returns `status.State == "allowed"`.
2. `windowWithScope` dispatches `gh` via `ConsumeExactDispatchContext` (or `b.coveredWrite` when
   answered with `--for`).
3. `gh` succeeds with exit `0` (often with empty `stdout`, e.g. `gh pr review --approve`), and
   `windowWithScope` returns `(0, "")`.
4. `daemon.go` writes nothing more to `stderr`.

The caller observes exit `0` paired with `stderr` ending in `"needs the human's approval here... To
allow it once, answer the request that follows."` — no request follows, and nothing confirms that
the approval already landed and the command already ran.

`holdAndRunRead` (`internal/ghbroker/window.go:294-391`) does not emit a pre-wait
`assessment.message`, and neither `internal/gitbroker` nor `internal/approvalwait` writes
`"answer the request that follows"` before waiting.

## 2. Behavior specification

### 2.1 Defer the pre-wait policy notice (`GBA-D1`)

`windowWithScope` must not write `assessment.message` to `stderr` before filing the request and
waiting for an answer. Instead, `assessment.message` is held in memory and emitted to `stderr`
immediately before returning on every outcome where the command does not run:

- filing fails (pending limit, lapsed allow, denial cooldown, or store error),
- notification delivery fails (`b.delivery.Request` returns an error),
- the wait window times out or the caller disconnects (`b.waitStatus` returns an error),
- the request leaves `pending` in any state other than `"allowed"` (denied, expired, etc.), or
- the request was `"allowed"` but no grant or working-set entry still covers the command
  (`allowedUncoveredMessage`).

When the command **is** dispatched — either because a racing grant covered it during
`SpendExactOrFileContext` or because the human approved the request during `b.waitStatus` —
`assessment.message` is never written to `stderr`.

Working-set state cleanup (`assessment.endMerged` / `assessment.endClosed`) is unchanged and
continues to run before filing.

### 2.2 Emit a confirmation on interactive approval success (`GBA-D2`)

When a call waited in `b.waitStatus` (in `windowWithScope` or `holdAndRunRead`), received
`status.State == "allowed"`, dispatched the underlying `gh` command (via exact grant,
`coveredWrite` after a `--for` answer, or scoped read `decideRead`), and the command exited `0`
with no broker error message (`code == 0 && msg == ""`), the broker emits one plain-language line
to `stderr`:

```text
github-broker: request <id> was approved by the human; command ran and succeeded (exit 0).
```

Delivery constraints:

- Write the line directly through the `stderr` callback, **not** through the `(code, msg)` return
  value. In `internal/ghbroker/daemon.go:814-817` and `:851-854`, a non-empty `msg` populates
  `ev.Reason` on the audit event; keeping `msg == ""` preserves clean `"ran"` audit records.
- Do not touch `stdout`.
- Do not emit the confirmation line when:
  - the command ran unasked (standing grant, `working_set`/`all` `true` cell, or pre-existing
    grant spent without waiting in `b.waitStatus`),
  - the human approved the request but `gh` itself exited non-zero (let `gh`'s own `stderr` and
    exit code report the failure without adding a contradictory success line), or
  - post-approval execution failed at the broker boundary (`refusedAfterSpend`, `ghExitAuth`, or
    required audit failure, where `msg != ""`).

### 2.3 Preserve non-approved UX and exit codes (`GBA-D3`)

Every non-approved path keeps its exact existing `stderr` wording (including `assessment.message`
followed by `pendingMessage` on timeout) and its exact existing exit code:

| Outcome | Exit code | `stderr` behavior |
| :--- | :--- | :--- |
| Human denied, policy-refused (`false` cell, fact limit), delivery unavailable, lapsed allow, denial cooldown, or allowed-but-uncovered | `ExitNoPerm` (`77`) | Unchanged (`assessment.message`, if any, followed by the existing refusal message) |
| Initial wait window timed out (`b.waitStatus` error), pending limit reached, or notification delivery failed | `ExitTempFail` (`75`) | Unchanged (`assessment.message`, if any, followed by `pendingMessage` or filing/delivery message) |
| Broker, store, or required audit unavailable, or host `gh` login failure (`ghExitAuth`) | `ExitUnavailable` (`69`) | Unchanged |
| Command syntax error, unknown flag, out-of-scope repository, or classifier refusal (`daemon.go:791-803`) | `ExitUsage` (`64`) | Unchanged |

No denied or timed-out exit code is changed to `64`, and no separate non-interactive mode is
introduced.

## 3. Edge cases and failure modes

- **Empty `assessment.message`:** Deferring is a no-op; on interactive approval + exit `0`, the
  confirmation line still emits.
- **Interactive approval via `--for <duration>`:** `ConsumeExactDispatchContext` returns `ok == false`
  and `windowWithScope` falls through to `b.coveredWrite(...)`. `assessment.message` stays
  suppressed, and when `coveredWrite` returns `code == 0 && msg == ""`, the confirmation line
  emits.
- **Interactive approval followed by `b.afterWrite` notice (e.g., `gh pr create`):** `afterWrite`
  already emits a `github-broker: ...` note to `stderr` on exit `0`; emitting the approval
  confirmation line cleanly before or after it produces two consistent `github-broker:` lines with
  no refusal phrasing.
- **Interactive approval followed by non-zero `gh` exit:** `assessment.message` stays suppressed
  (the human approved the call; `gh` itself failed), and the exit-0 confirmation is not emitted.
- **Racing grant spent in `SpendExactOrFileContext` after `assessment.Verdict == "asks"`:**
  `assessment.message` is suppressed because the command ran; no interactive-wait confirmation is
  emitted because no request was waited on.
- **Concurrency:** `assessment.message` is local to one `windowWithScope` invocation; no shared
  mutable state is introduced.

## 4. What done looks like

1. Running a cell-gated `gh` write (such as `gh pr review <n> --approve` when
   `working_set.approve_prs` is not granted) and approving it on the host during the initial wait
   window exits `0`, prints `github-broker: request <id> was approved by the human; command ran and
   succeeded (exit 0).` on `stderr`, and does **not** print `"needs the human's approval here"` or
   `"answer the request that follows"` on `stderr`.
2. The same command when timed out during the wait window exits `75` (`ExitTempFail`) and prints
   both the pre-wait policy notice and `pendingMessage(...)` on `stderr`, unchanged from before.
3. The same command when denied by the human during the wait window exits `77` (`ExitNoPerm`) and
   prints both the pre-wait policy notice and `"Request <id> is denied, so nothing ran..."` on
   `stderr`, unchanged from before.
4. `stdout` of `gh` and the `ev.Reason` field of `"ran"` audit events are unchanged.

## 5. Decision Ledger

| ID | Decision | Date | Section | Status |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GBA-D1"></a>[`GBA-D1`](#5-decision-ledger) | *Designer decision (from operator request YOLO-JAIL-15 part 3; reversible by the owner).* Defer `assessment.message` in `windowWithScope` instead of writing it to `stderr` before `SpendExactOrFileContext` and `b.waitStatus`. Emit it immediately before returning on every non-running outcome (filing failure, delivery failure, wait timeout, denial/non-allowed state, or allowed-but-uncovered), and suppress it whenever the command is dispatched. | 2026-12-08 | [§2.1](#21-defer-the-pre-wait-policy-notice-gba-d1) | decided; ready to build |
| <a id="GBA-D2"></a>[`GBA-D2`](#5-decision-ledger) | *Designer decision (from operator request YOLO-JAIL-15 part 3; reversible by the owner).* When a call waited in `b.waitStatus` (`windowWithScope` or `holdAndRunRead`), received `status.State == "allowed"`, and dispatched `gh` to exit `0` with `msg == ""`, write `github-broker: request <id> was approved by the human; command ran and succeeded (exit 0).\n` via the `stderr` callback (keeping returned `msg == ""` so audit `ev.Reason` stays empty and `stdout` stays untouched). Do not emit on non-zero `gh` exit, broker errors, or unasked runs. | 2026-12-08 | [§2.2](#22-emit-a-confirmation-on-interactive-approval-success-gba-d2) | decided; ready to build |
| <a id="GBA-D3"></a>[`GBA-D3`](#5-decision-ledger) | *Designer decision (from operator request YOLO-JAIL-15 part 3 and amendment; reversible by the owner).* Preserve all non-approved refusal/timeout `stderr` UX and exit codes unchanged (`ExitNoPerm` 77 for denials/policy refusals/unavailable delivery, `ExitTempFail` 75 for wait timeouts/pending limits/delivery errors, `ExitUnavailable` 69 for unavailable broker/audit/auth, and `ExitUsage` 64 where already returned). Do not change denied or timed-out exit codes to `64` and do not add a separate non-interactive mode. | 2026-12-08 | [§2.3](#23-preserve-non-approved-ux-and-exit-codes-gba-d3) | decided; ready to build |
