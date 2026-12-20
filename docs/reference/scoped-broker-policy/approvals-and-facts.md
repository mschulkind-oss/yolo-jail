---
title: "Scoped broker policy: approvals, facts, and timed caps"
status: accepted
stage: CURRENT
verified: 2026-12-20
verified_commit: 81367a706
covers:
  - internal/brokerstore/
  - internal/callbroker/decision.go
  - internal/callbroker/operationpolicy.go
  - internal/callbroker/operations.go
  - internal/callbroker/negotiation.go
  - internal/callbroker/boundwrite.go
  - internal/callbroker/timed.go
  - internal/cli/approvesources.go
  - internal/cli/approve.go
tags: [brokers, approvals, digests, facts, timed-grants, store]
summary: "Pure bundle decision, single working-set selector, bounded provider fact reads and candidate cells, approval digests, role-based timed caps, and workspace-held exact grants."
---

# Scoped broker policy: approvals, facts, and timed caps

**Status:** Verified 2026-12-20 against `81367a706`.

Every classified call resolves through one pure decision function and is bound into the single host-only request store (`internal/brokerstore`). Reads, writes, withheld-lookup candidates, and non-default execution contexts share the same file-or-spend transaction, exact digest model, and all-or-none timed-entry rules.

## Pure decision and single table selector

`brokerpolicy.Policy.Decide` and `callbroker.decideBundle` evaluate a classified call with zero I/O:

1. **Admission first:** unknown grammar or any resource chain not ending at an approved root refuses immediately and is never requestable.
2. **Per-operation decision:** each read and write operation is judged independently by the governing ceiling and ask ([Policy model and scope matching](policy-and-scopes.md#combining-ceiling-and-ask)). For writes, one selector (`brokerpolicy.SelectWriteTable`) chooses `working_set` when a live, non-`call:` entry of the same workspace and source matches the resource or an ancestor, else `all` (or `review_requested` where native GitHub declares it). The identical selector runs at prediction, filing, approval, late coverage, and spend on the working entries held under the source lock.
3. **Timed coverage:** a live timed entry matching the operation's cell, full resource chain, role, and context digest turns `ask` into `run`; it never overrides `refuse` and never counts as working-set membership.
4. **Strictest bundle verdict:** any `refuse` refuses the whole call without filing; else any `ask` files one request for the whole call; else the call runs.
5. **Predictions (`yolo access`, `yolo config why`):** stop after step 4 and never file, spend, dispatch, or perform a fact read that is not already `run`.

## Fact reads and candidate cells

Some calls require a provider fact (such as GitHub item type/run actor or a generic declared lookup) before the final cell is known. Fact reads are governed as ordinary reads on a scope known beforehand, capped at a fixed per-invocation limit (`maxLookupFacts` / `maxFactReads`); exceeding the cap refuses the call. Facts are held only in a call-local session and never cached across retries or relaunches.

When a required fact read is not `run`, the adapter or `/2` classifier reports the finite **candidate cells** the write could resolve to, and pre-fact decisions are evaluated across the candidates (including live timed entries):

| Candidate decisions | Fact read `run` | Fact read `ask` | Fact read `refuse` |
| :--- | :--- | :--- | :--- |
| All `refuse` | Refuse; no fact read | Refuse; no request | Refuse; no request |
| All `run` | Read as normal; runs | Runs; no fact read | Runs; no fact read |
| All `ask`, or mixed `run`/`ask` (none `refuse`) | Read; decided on real cell | Asks; no fact read before or after answer | Asks; no fact read ever |
| Some `refuse`, some not | Read; decided on real cell | Asks for fact read + non-refused candidates together; no fact read before answer | **Refuse;** no request, naming both lines |

- **No refused candidate is reachable:** no exact or timed answer allows a write to run while a candidate is `refuse` and its disambiguating fact remains unread. A refused fact read is never forced by any approval.
- **Spend on first fact (fourth row, `Once`):** answering once authorizes the needed fact reads on the bound scope and then the bound argv in one spend, consumed when the first fact read is sent with no refund. If the fact reveals a refused candidate, the write is not dispatched and the call refuses naming the refusing line.
- **Grants needing a fact value** (default branch, run actor, job's run, live open state of a working-set item) cover nothing while that fact read is not `run`; the write falls back to its uncovered decision without reading the provider.
- **Source differences:** generic CLI brokers exercise every row through `/2` withheld lookups (`callbroker/negotiation.go`); HTTP fronts refuse ancestry-withholding lookups; native GitHub reaches only built rights (withheld-fact working-set writes fall back to non-member `ask`, and differing-candidate rows stay adapter-boundary tests). Request text never carries provider-fetched data, and audit records list unresolved candidates.

## Request binding, digests, and revalidation

`brokerstore.Request` extends the shipped write-only record with optional `CallReads`, `ContextName`, `ContextDigest`, and per-write `Role` / `Candidates`.

- **Backward-compatible digests (`brokerstore.CommandDigest`):** ordered reads, candidate bindings, and non-default context identities append domain-separated sections **only when present**. A default-context write-only call hashes byte-identically to pre-revision digests, so legacy stored answers stay valid without ever gaining read or routed coverage.
- **Query identity:** canonical argv is always in the digest, so an exact answer (`Allow once`) to a query (such as AWS Cost Explorer) covers only that canonical query, while a timed answer (`--for`) covers the cell on its full resource chain in that context for the duration.
- **Bounded revalidation under the source lock:** before approval (`yolo approve`) and before spend/dispatch, the broker re-checks live authority, current scope roots, current user config (ceiling and route), canonical classification (passing only the recorded stdin digest, never retained bytes), working-set table selection via the locked callback view (`q.WorkingState()`), and context identity — bounded by the caller's execution context rather than `context.Background()`.

> [!WARNING]
> Never call locking store methods (`Inspect`, `Working`) from inside a `Revalidate` or `SpendExactOrFileContext` callback: the transaction already holds the source lock. Read membership and time exclusively from the locked callback view.

## Role-based timed caps

Each entry a timed answer (`yolo approve <id> --for D`) would write has a role that fixes its cap (`brokerstore.OperationEntries`):

| Entry role | Generic `[call_broker]` source | Native source (`git`, `github`) |
| :--- | :--- | :--- |
| Known write (`RoleKnownWrite`) | Cell's `max_for`, else `TimedGrantDefault` | Shipped native write maximum (`git` push, `github` max) |
| Read cell (`RoleRead`) | Read cell's `max_for`, else `TimedGrantDefault` | Manifest `read_max_for` (TOML-only), else `TimedGrantDefault` |
| Withheld-fact write / candidate (`RoleWithheldWrite`) | Candidate cell's `max_for`, else `TimedGrantDefault` | `min(TimedGrantDefault, shipped native write maximum)` |

One timed answer has **one duration, one shared expiry, and one limit** — the minimum cap across every entry it would write (every asking read, asking write, and non-refused candidate). Durations above the limit are refused before writing anything, naming the limiting cell and role; nothing is clamped. Commits are all-or-none (`DecideWorking` rolls back partial entries). Timed entries use the existing `call:<cell>` kind family with role and non-default context embedded in the merge key (`OperationResourceKey`), so routed and default-context entries never satisfy or extend each other, and stored entries keep their original expiry even if a cap later changes.

## Workspace-held exact answers and concurrency

An unspent exact answer belongs to the **workspace and source**, not a single broker PID. A later launch of the same source in the same workspace may spend it by rebinding a temporary copy of the stored request to the invoking launch (`Jail`, `Start`, `LaunchID`) and revalidating both stored intent and current call under current authority; the stored record's filing history is never overwritten. Pending requests of an ended launch are closed by `Store.End` and cannot be approved.

Decide, file, spend, and dispatch execute under the one source lock (`FileIfStillAsksWithCoverageContext`, `SpendExactOrFileContext`). Simultaneous retries spend an exact grant at most once; concurrent allow/deny races let the first answer stand; withdrawal before dispatch blocks without spending; withdrawal after possible transmission never refunds or retries.

## What approvals do not do

Approvals never bypass root admission or a refusing rule (`never` / `false`), never authorize `--add` or `--remember`, never read or verify host profile contents, and never accept consent from hook stdout, browser views, or agent-writable `.yolo/approvals` wake hints.

## Current values

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Shared timed grant default | `15m` | `brokerstore.TimedGrantDefault` (`internal/brokerstore`) |
| Exact grant default window / uses | `15m` / `1` use | `callbroker.oncePolicy` (`internal/callbroker`) |
| Pending request lifetime | `1h` | `brokerstore.PendingLife` (`internal/brokerstore`) |
| Pending request cap per jail | `3` | `brokerstore.PendingLimitError` (`internal/brokerstore`) |
| Deny / expiry refile cooldown | `10m` | `brokerstore.filingLimit` (`internal/brokerstore`) |
| Denial note cap | `500` runes | `brokerstore.MaxDenialNoteRunes` (`internal/brokerstore`) |
| Fact / lookup cap per invocation | `4` facts; `3` lookup rounds | `callbroker.maxLookupFacts`, `maxLookupRounds`; `ghbroker.maxFactReads` |
| Store operation / chain bounds | `<= 128` ops, `<= 32` chain items/op, `<= 64` candidates, `<= 65536` chain bytes | `brokerstore.ValidateOperationBinding` (`internal/brokerstore`) |
| `yolo approve` exit codes | `0` done, `1` store, `2` usage, `3` decided, `4` unknown ID, `5` policy, `6` unconfirmed | `internal/cli/approve.go` |

## Where the code lives

| Component | Package and anchors |
| :--- | :--- |
| Request/grant store, digests, timed keys, locked working view | `internal/brokerstore` (`Store`, `CommandDigest`, `OperationResourceKey`, `OperationEntries`, `DecideWorking`) |
| Generic bundle decision, candidate groups, withheld-lookup negotiation | `internal/callbroker` (`decideBundle`, `timedCovers`, `boundwrite.go`, `negotiation.go`, `timed.go`) |
| Host `yolo approve` discovery, revalidation, summaries, and limits | `internal/cli` (`ApprovalAuthority`, `operationSummaryLines`, `approve.go`) |
