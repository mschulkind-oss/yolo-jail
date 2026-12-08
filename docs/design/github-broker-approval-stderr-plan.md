---
title: "GitHub broker approval stderr: build hand-off"
date: 2026-12-08
tags: [plan, github, broker, approvals, stderr]
summary: "Tree-grounded implementation plan for deferring pre-wait policy notices and emitting an interactive-approval confirmation on stderr in internal/ghbroker/window.go (GBA-D1–GBA-D3)."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 in internal/ghbroker/window.go and internal/ghbroker/window_test.go"
depends-on:
  - github-broker-approval-stderr.md
---

# GitHub broker approval stderr: build hand-off

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-08. Planning only; no
runtime changed by this document. **Design:**
[github-broker-approval-stderr.md](github-broker-approval-stderr.md) (`GBA-D1`–`GBA-D3` settled
as designer decisions from operator request YOLO-JAIL-15 part 3, reversible by the owner).
Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and
is first to be wrong. Never twist code to match an overtaken plan.

## Map

| Path | Change |
| :--- | :--- |
| `internal/ghbroker/window.go` | Defer emitting `assessment.message` in `windowWithScope` until a non-running return (`GBA-D1`); emit the one-line approval confirmation through `stderr` when interactive approval succeeds with `code == 0 && msg == ""` in `windowWithScope` and `holdAndRunRead` (`GBA-D2`); preserve all non-approved exit codes and `stderr` messages (`GBA-D3`). |
| `internal/ghbroker/window_test.go` | Add focused, event-driven regression tests covering approved-in-wait-window (exact grant, `--for` timed grant, non-zero `gh` exit, and scoped read), timed-out wait (`ExitTempFail` 75), and human-denied wait (`ExitNoPerm` 77), verifying `stderr`, `stdout`, exit code, and audit `ev.Reason`. |

## Reuse and engineering choices

- **Single emission seam in `windowWithScope`:** Keep `preWaitNotice := ""` (set from
  `assessment.message` when `assessment.Verdict == "asks"`) and a small local helper
  `emitPreWaitNotice := func() { if preWaitNotice != "" { stderr([]byte(preWaitNotice)) } }` called
  only on the non-running returns (filing failure, `b.delivery.Request` error, `b.waitStatus`
  error, `status.State != "allowed"`, and `allowedUncoveredMessage`). That guarantees no non-running
  branch forgets to emit the notice and no running branch can accidentally emit it.
- **Single confirmation helper:** Add one small package-private helper (e.g.
  `emitApprovedSuccess(stderr func([]byte), id string)`) emitting
  `"github-broker: request " + id + " was approved by the human; command ran and succeeded (exit 0).\n"`,
  called from `windowWithScope` (exact-grant `run` and `--for` `coveredWrite` paths) and
  `holdAndRunRead` (exact-grant `runRead` and `decideRead` paths) when `code == 0 && msg == ""`.
- **Do not touch `internal/ghbroker/cells.go`:** `cellStopMessage`'s `"To allow it once, answer the
  request that follows"` wording is accurate whenever `pendingMessage` follows on timeout or denial;
  deferring `assessment.message` removes it from approved runs without breaking any existing
  `cellresolution_test.go` or `cells_test.go` assertions.
- **Keep audit `ev.Reason` clean:** Emit the confirmation through the `stderr` callback rather than
  returning it as `msg`, because `internal/ghbroker/daemon.go:814-817` and `:851-854` copy the first
  line of `msg` into `ev.Reason`.
- **Event-driven test fixtures:** Reuse `windowFixture`, `workingSetBroker`, `withCells`, and
  `fakeDelivery` (approving or denying inside `fakeDelivery.Request`, which runs synchronously right
  before `b.waitStatus` polls) so tests are deterministic with zero sleeps.

## Traps and gates

- **No exit-code drift (`GBA-D3`):** Do not change denied (`ExitNoPerm` 77) or timed-out
  (`ExitTempFail` 75) exit codes to `64`, and do not introduce a separate non-interactive mode.
- **No sleeps in tests:** Approve/deny via `fakeDelivery.Request` or injected `waitTimers`, never
  via `time.Sleep`.
- **Existing tests stay green:** `cellresolution_test.go`, `cells_test.go`, `window_test.go`,
  `scopedread_test.go`, `workingset_test.go`, and `dispatch_transaction_test.go` must all pass
  without weakening assertions.
- **Gates:** Run `go test -short -timeout 120s ./internal/ghbroker`, `just format`, and nested
  smoke (`just build-dev-bundle` + throwaway workspace) for `internal/` changes; leave whole-tree
  `just check-ci` to the landing gate.

## Tasks

### Task t1: Defer pre-wait policy notice and emit interactive-approval confirmation on exit 0

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/ghbroker/window.go`, `internal/ghbroker/window_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/ghbroker`
- **Criteria:**
  - **c1:** In `windowWithScope`, `assessment.message` is not written to `stderr` before
    `SpendExactOrFileContext` and `b.waitStatus`; when the command is dispatched (approved during
    wait via exact grant or `--for` `coveredWrite`, or covered by a racing pre-existing grant),
    `assessment.message` is never written to `stderr`.
  - **c2:** When interactive approval succeeds during `b.waitStatus` (`status.State == "allowed"`)
    and the dispatched command exits `0` with `msg == ""` (in both `windowWithScope` and
    `holdAndRunRead`), `stderr` receives
    `github-broker: request <id> was approved by the human; command ran and succeeded (exit 0).\n`,
    while `stdout` and the audit event's `Reason` (`""`) remain unchanged.
  - **c3:** When the human approves during wait but `gh` exits non-zero, or when post-approval
    execution fails at the broker boundary (`refusedAfterSpend`, `ghExitAuth`, or audit error),
    neither `assessment.message` nor the exit-0 confirmation line is emitted.
  - **c4:** Every non-approved path preserves its exact existing `stderr` wording (including
    `assessment.message` when non-empty) and exact existing exit codes (`ExitTempFail` 75 on wait
    timeout / pending limit / delivery failure, `ExitNoPerm` 77 on denial / policy refusal /
    delivery unavailable / allowed-but-uncovered, `ExitUnavailable` 69 on broker/audit/auth
    unavailability, and `ExitUsage` 64 where already returned).
  - **c5:** Focused event-driven regression tests in `internal/ghbroker/window_test.go` pin the
    approved-in-wait-window cell-stop path (exit 0, `--for` timed grant, and non-zero `gh` exit),
    the approved-in-wait-window scoped-read path, the timed-out path, and the denied path, and
    `go test -short -timeout 120s ./internal/ghbroker` passes.
- **Settled, do not re-open:** `GBA-D1`, `GBA-D2`, `GBA-D3`.
- **Tests first:** Add red-first regression tests in `internal/ghbroker/window_test.go` exercising a
  cell-gated write (`gh pr review <n> --approve` where `cellStopMessage` populates
  `assessment.message`) approved in `fakeDelivery.Request` during the wait window, asserting exit
  `0`, presence of the confirmation line on `stderr`, and absence of `"needs the human's approval
  here"` and `"answer the request that follows"` — plus sibling cases for `--for` approval,
  non-zero `gh` exit after approval, timeout (`ExitTempFail` 75 with `assessment.message` +
  `pendingMessage`), and denial (`ExitNoPerm` 77 with `assessment.message` + denial notice).
- **Change:** Update `windowWithScope` and `holdAndRunRead` in `internal/ghbroker/window.go` to
  defer `assessment.message` emission to non-running returns and emit the confirmation line on
  approved exit-0 completion.
- **Fence:** Do not modify `internal/ghbroker/cells.go`, `internal/gitbroker/`,
  `internal/approvalwait/`, or any exit-code constants.
- **Commit:** `fix(ghbroker): clarify stderr when interactive approval succeeds`
