---
title: "Deferred asynchronous queued MCP actions: fire-and-queue, host execution, stored results, and revision-pinned edits"
date: 2026-12-16
status: draft
stage: DESIGN
next: "Rule OQ-QMA1 and OQ-QMA2"
depends-on:
  - generic-mcp-elicitation.md
  - approval-experience/browser-trust-boundary.md
tags: [design, mcp, approvals, broker, queue, async, proxy, browser]
summary: "Extend yolo's host approval queue and generic host MCP proxy with non-blocking deferred outbound MCP actions that wait hours for human review, execute directly on the host on approval, store bounded results for later pickup, and enforce revision-pinned anti-TOCTOU guarantees across agent edits and withdrawals."
vantage:
  status-chip: true
---

# Deferred asynchronous queued MCP actions: fire-and-queue, host execution, stored results, and revision-pinned edits

**Status:** 2026-12-16. Nothing built. Drafted from saved idea words ([`item-idea-bce306e714.txt`](../intake/item-idea-bce306e714.txt)); evidence verified at `2cc84c69a` against [`internal/brokerstore/store.go`](../../internal/brokerstore/store.go), [`internal/brokerstore/elicit.go`](../../internal/brokerstore/elicit.go), [`internal/cli/approve.go`](../../internal/cli/approve.go), [`internal/cli/approvesources.go`](../../internal/cli/approvesources.go), [`internal/approvalqueue/queue.go`](../../internal/approvalqueue/queue.go), and [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go).

> **In short.** An in-jail agent queues an outbound MCP `tools/call` without blocking and receives a handle immediately; hours later, approving that exact revision in `yolo approve` or the browser queue executes the call directly on the host with host credentials and retains the bounded outcome for later pickup.

**Why it matters.** Today a host grant expires after an hour and expects a waiting agent to run the command, while MCP elicitation pauses an in-flight call for five minutes — neither supports fire-and-queue external writes that wait hours for a human.

**The shape.** A core-owned `mcp-queue` source in `internal/brokerstore` stores revision-pinned queued actions and outcomes; a loopback-TLS host doorway (`internal/mcpqueue`) handles agent submit/list/status/edit/withdraw/pickup; `yolo approve` (and the browser mutation path behind it) claims the exact revision under lock and executes the upstream Streamable HTTP MCP call directly on the host.

**Cost.** Pending payloads become mutable while unapproved, which breaks [`browser-trust-boundary.md` §6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding)'s fixed-binding assumption and requires explicit `--revision` and `--digest` verification inside the store lock on every approval; zero vendor or service names enter yolo core.

**Start at [§2](#2-architecture-and-trust-boundaries)** — the trust boundary, pure/effectful split, and one-writer table. The state machine and anti-TOCTOU proof in [§3](#3-store-model-state-machine-and-revision-pinned-anti-toctou) follow directly.

**Needs your ruling:** [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2).

**Reads with:** [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md) (shared `brokerstore` request extensions and `internal/mcpproxy` host mediation), [`approval-experience/browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md) (loopback token auth, `textContent`-only rendering, and browser `view_digest` mutation gate), [`external-tool-filtering.md`](external-tool-filtering.md) (per-workspace MCP tool ceilings and policy verdicts), and [`loophole-protocol.md`](../reference/loophole-protocol.md) (cert-pinned loopback-TLS and host-asserted identity).

---

## 1. Problem, terms, and non-goals

Yolo's host approval pipeline already mediates two distinct request families in [`internal/brokerstore/store.go`](../../internal/brokerstore/store.go) and [`internal/brokerstore/elicit.go`](../../internal/brokerstore/elicit.go), and neither fits long-lived asynchronous outbound MCP writes:

- **Host capability grants (`host_grant`)** authorize the *jail* to execute a command (`"allowed is not executed"`, [`approval-experience/README.md` §2.2](approval-experience/README.md#22-authority-facts-every-surface-must-preserve)). Pending grants expire after `PendingLife = 1h` and assume an active jail retrying or waiting on the result.
- **MCP elicitations (`elicitation_form`, `elicitation_url`)** pause an *already-in-flight* synchronous call for `ElicitationLife = 5m` while the human enters structured fields or opens an `https://` URL, returning `{ action, content? }` without executing a fresh upstream call ([`generic-mcp-elicitation.md` §3.3](generic-mcp-elicitation.md#33-store-model-result-envelope-and-state-machine)).

When an agent wants to draft an outbound external write — posting a team-chat message, updating an issue, or publishing a comment — blocking for hours wastes sessions and forces polling loops, while approving without direct host execution fails as soon as the agent moves on. Deferred queued MCP actions close that gap with a third, vendor-neutral request family ([`QMA-D1`](#QMA-D1)).

### Defined terms

- **Queued MCP action** *(coined here)* — a self-contained outbound MCP `tools/call` invocation (`server`, `tool`, canonical JSON object `arguments`, optional plain-text `summary`) filed in `internal/brokerstore` for asynchronous human review and direct host execution. It is *not* a `brokerstore.Grant` and *not* a synchronous `elicitation_*` prompt.
- **Revision** *(coined here)* — a strictly monotonic positive integer (`1, 2, …`) on a queued MCP action that advances on every agent payload edit. It is *not* a store schema version; it identifies the exact payload snapshot a human inspected.
- **Arguments digest** *(coined here)* — a lowercase hex `sha256` hash over canonical length-delimited `{server, tool, canonical_arguments_json}` recomputed on filing and on every edit.
- **View digest** — the per-request display hash defined in [`browser-trust-boundary.md` §2](approval-experience/browser-trust-boundary.md#2-threat-model) and revalidated before browser mutation in [`browser-trust-boundary.md` §6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding).
- **Action outcome** *(coined here)* — the bounded host-recorded terminal result of a queued MCP action (`executed`, `failed`, `outcome_unknown`, `denied`, `withdrawn`, or `expired`), persisted on the host keyed by request ID so the workspace's agent can read it later.

### Non-goals

- **Zero vendor-specific core logic ([`QMA-D1`](#QMA-D1)).** No chat, tracker, or SaaS vendor names, payload formatters, or service-specific branches exist in yolo core packages (`brokerstore`, `mcpqueue`, `mcpproxy`, `approvalqueue`, `approvalnotify`, or `internal/cli`).
- **No host-side human payload editing in v1 ([`QMA-D8`](#QMA-D8)).** Only the agent edits a pending payload; the human approves and executes the exact revision shown, denies with an optional feedback note (up to 500 runes), or leaves the item pending.
- **No silent auto-retry of non-idempotent external writes.** If an upstream MCP `tools/call` fails ambiguously after transmission or the executor dies mid-flight, the host records `outcome_unknown` and never re-sends the write.
- **No push notifications into running agents in v1.** Agents retrieve status and outcomes on demand by request ID or workspace list. `brokerstore` watch events emit every queued-action state transition so future push delivery via [`agent-event-watchers.md`](agent-event-watchers.md) layers on without store changes.
- **No local stdio MCP subprocess mediation in v1.** Execution targets host-configured remote Streamable HTTP MCP servers whose credentials live exclusively on the host.

---

## 2. Architecture and trust boundaries

```text
                       IN-JAIL (UNTRUSTED)                      HOST TRUST BOUNDARY
 ┌──────────────────────────────────────────────────┐     ┌───────────────────────────────────────────────┐
 │ Coding Agent (Claude / Pi / Codex / Copilot)     │     │                                               │
 │                                                  │     │  Host MCP Proxy (internal/mcpproxy)           │
 │   MCP Streamable HTTP (if OQ-QMA1 picks A) ──────┼────►│    • enforces user/workspace tool ceiling     │
 │                                                  │     │    • queues `queue`-ruled tools immediately   │
 │   In-jail CLI (`yolo mcp-queue ...`) / client    │     │                       │                       │
 │   cert-pinned loopback-TLS + 256-bit token ──────┼────►│  Queue Doorway (internal/mcpqueue)            │
 │     submit / list / status / edit / withdraw     │     │  behind svcendpoint + launchservice           │
 │                                                  │     │    • host-asserted ConnectionIdentity         │
 │                                                  │     │    • workspace isolation + rate/pending caps  │
 │                                                  │     │                       │                       │
 │                                                  │     │                       ▼                       │
 │                                                  │     │  Approval Store (internal/brokerstore)        │
 │                                                  │     │  core source: broker/mcp-queue/ (.lock)       │
 │                                                  │     │    • kind: queued_mcp_action                  │
 │                                                  │     │    • revision + arguments_digest pin          │
 │                                                  │     │    • bounded ActionOutcome (7d retention)     │
 │                                                  │     │           │                       │           │
 │                                                  │     │           ▼                       ▼           │
 │                                                  │     │   yolo approve CLI       approvalnotify /     │
 │                                                  │     │   (claims rev+digest,    approvalqueue (web)  │
 │                                                  │     │    executes upstream     (view_digest +       │
 │                                                  │     │    via mcpqueue/exec)     dispatches CLI)     │
 └──────────────────────────────────────────────────┘     └───────────────────────────────────────────────┘
```

### Pure decision layer vs. effectful shell

Every state mutation separates pure validation and planning from effectful host I/O ([`QMA-D2`](#QMA-D2)):

- **Pure decision layer (`internal/mcpqueue/model` and pure helpers in `internal/brokerstore`):** validates tool names, JSON object arguments, UTF-8 summary strings, and TTL bounds; canonicalizes JSON arguments and computes `arguments_digest`; enforces state-machine transitions and revision-pinning predicates; evaluates workspace server grant and tool-policy eligibility (refusing any `deny`-ed tool); computes bounded UTF-8-safe outcome truncation; and builds `view_digest` inputs. Zero filesystem, network, or clock I/O.
- **Effectful host shell:** acquires `internal/brokerlock` (`flock`) transactions in `internal/brokerstore`, reads host user-scope config and credentials (`internal/mcpauth` / fenced `token_file`), executes Streamable HTTP MCP calls (`internal/mcpqueue/exec`), appends `internal/brokeraudit` entries, drives desktop toasts (`internal/approvalnotify`), and dispatches host `yolo approve` subprocesses from `internal/approvalqueue`.

### One-writer ownership

| State | Sole writer | Why no second writer exists |
| :--- | :--- | :--- |
| Queued action records, revisions, execution claims, outcomes (`broker/mcp-queue/requests/*.json`) | `internal/brokerstore` under `broker/mcp-queue/.lock` | Every submit, edit, withdraw, approve/claim, outcome write, deny, and lazy expiry runs inside the exclusive file lock and commits by temp-file + `fsync` + atomic `rename`. |
| Upstream MCP `tools/call` execution | `internal/mcpqueue/exec`, invoked by host `yolo approve` after claiming `pending -> executing` | Single-claim lock guarantees at most one host process executes a given queued action. |
| Browser queue actions (`internal/approvalqueue`) | None (read-only presenter + authenticated dispatcher) | Revalidates `view_digest` against `yolo approve --json` and invokes host `yolo approve <id> --revision=<N> --digest=<sha256>` with `YOLO_REQUEST_ID` cleared; never touches store files directly. |
| Broker audit log (`broker/audit.jsonl`) | `internal/brokeraudit` via `brokerstore` audit hooks | Append-only record of every file, edit, withdraw, claim, outcome, deny, and expiry event. |

---

## 3. Store model, state machine, and revision-pinned anti-TOCTOU

### Core-owned store source and additive `Request` fields

Queued MCP actions live in a dedicated core-owned approval source `mcp-queue` at `paths.BrokerSourceDir("mcp-queue")` ([`QMA-D3`](#QMA-D3)). [`internal/cli/approvesources.go`](../../internal/cli/approvesources.go) registers `mcp-queue` as a core-owned source with a live host workspace/server authorization revalidator; whenever user-scope config cannot be resolved cleanly, `mcp-queue` degrades to `ApprovalStatus = "unknown"` (`deny-only`), matching the existing fail-closed discipline for `git` and `github`.

Additive, backward-compatible fields on `brokerstore.Request` (`schema: 1`, `ID` shape `r-<32 hex>`):

- `Kind`: `"queued_mcp_action"` (absent `""` remains `"host_grant"`).
- `Provenance`: `"mcp_proxy"` or `"jail_client"` (host-asserted, never decoded from jail headers).
- `OriginLabel`: host-asserted configured MCP server name.
- `MCPAction`: pointer to `{ Server, Tool, Arguments (canonical json.RawMessage), ArgumentsDigest, Summary, Revision (int >= 1), EditCount, UpdatedAt, ActionTTL }`.
- `ActionOutcome`: pointer to `{ ClaimedAt, ExecutorPID, ExecutedRevision, FinishedAt, Status, UpstreamHTTPStatus, MCPResult (json.RawMessage), MCPError (string), Truncated (bool), OriginalBytes (int) }`.

### State machine

```mermaid
stateDiagram-v2
    [*] --> pending : submit (rev=1)
    pending --> pending : edit (rev=rev+1, new digest, TTL unchanged)
    pending --> withdrawn : withdraw by workspace
    pending --> denied : human deny (optional note)
    pending --> expired : now >= ExpiresAt (lazy)
    pending --> executing : human approve (rev & digest match under .lock)
    executing --> executed : upstream JSON-RPC result
    executing --> failed : pre-send config/auth/transport or protocol error
    executing --> outcome_unknown : post-send timeout/EOF or dead executor lease
```

| Transition | Guard checked inside `broker/mcp-queue/.lock` | On guard failure |
| :--- | :--- | :--- |
| `pending -> pending` (`edit`) | `State == "pending"`, `q.Workspace == caller.Workspace`, `EditCount < 64`, optional `expected_revision == q.Revision`, valid JSON object `<= 64 KiB` | `409 Conflict` (not pending / revision mismatch / edit limit) or `400 Bad Request`; record untouched |
| `pending -> withdrawn` | `State == "pending"`, `q.Workspace == caller.Workspace` | Idempotent `200` if already `withdrawn`; `409 Conflict` if `executing` or any other terminal state |
| `pending -> denied` | `State == "pending"`, `DenialNote <= 500` runes | `ErrAlreadyDecided` (CLI exit `3`) |
| `pending -> expired` | `State == "pending"` and `now >= q.Filed + q.MCPAction.ActionTTL` | Lazy transition on every store read/write transaction before any decision |
| `pending -> executing` (`claim`) | `State == "pending"`, `q.Revision == expectedRevision`, `q.ArgumentsDigest == expectedDigest`, live host workspace grant + non-`deny` tool check | `ErrRevisionChanged` (exit `3` naming current revision), `ErrAlreadyDecided` (exit `3`), or `ErrRefusedByPolicy` (exit `5`) |
| `executing -> executed / failed / outcome_unknown` | `State == "executing"` and `q.ActionOutcome.ExecutorPID == callerPID` (or lease expired / PID dead for crash recovery) | Refused if already finalized |

### Closing the mutable-payload anti-TOCTOU gap

> [!WARNING]
> [`browser-trust-boundary.md` §6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) notes that the residual race between the browser queue's step-4 re-read and step-5 `yolo approve` subprocess is safe for `host_grant` *only* because a host grant's binding is immutable after filing. Because an agent can edit a pending queued MCP action, relying on browser-side `view_digest` alone would leave a millisecond TOCTOU window where an agent mutates arguments right after step 4 and before step 5.

This design closes that window structurally at the single-writer lock ([`QMA-D4`](#QMA-D4)):

1. **Browser display binding (`view_digest`):** `internal/approvalqueue` computes `view_digest` over `kind`, `state`, `source`, `authority`, `workspace`, `jail`, `expires`, `revision`, `server`, `tool`, `arguments_digest`, and `summary`. Any edit between display and click fails step 4 with HTTP `409 Conflict` and returns the fresh snapshot without launching `yolo approve`.
2. **Store-lock revision and digest pin:** The browser queue passes `--revision=<N> --digest=<sha256>` to `yolo approve <id>`, and interactive CLI `yolo approve <id>` captures `(q.Revision, q.ArgumentsDigest)` from the exact snapshot it printed before prompting the human. `brokerstore.ClaimQueuedAction` verifies both inside the exclusive `.lock` transaction before claiming `pending -> executing`. Non-interactive `yolo approve <id>` for a `queued_mcp_action` refuses to run without `--revision` and `--digest` (exit `2`).
3. **Mutex against late edits:** The moment `ClaimQueuedAction` commits `State = "executing"`, any racing agent `edit` or `withdraw` sees `State != "pending"` under `.lock` and fails atomically with `409 Conflict`.

---

## 4. Host-side execution and result retention

### Immediate direct execution on approval

When the human approves a queued MCP action via `yolo approve` (directly or via `yolo approve --web`), the host executes the call immediately with zero agent involvement ([`QMA-D5`](#QMA-D5)):

1. **Atomic claim under `.lock`:** `ClaimQueuedAction` validates `pending`, `(revision, arguments_digest)`, and current host authorization (`Workspace` still granted `Server`, `Tool` not `deny`-ed in user-scope policy), writes `State = "executing"`, `ClaimedAt = now`, `ExecutorPID = os.Getpid()`, `ExecutedRevision = q.Revision`, `Decided = now`, `Via = ViaHost`, and releases `.lock`. No network I/O ever occurs while holding `.lock`.
2. **Host credential and transport resolution:** `internal/mcpqueue/exec` resolves the configured remote MCP server URL, header policy, and fresh host-only credentials (`auth_service` OAuth access token via `internal/mcpauth` with automatic host-side refresh, or fenced `token_file`, reusing [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)'s header sanitization and redirect-disabled transport).
3. **Fresh short-lived Streamable HTTP MCP call:** Because hours may have elapsed since filing (and any original jail `Mcp-Session-Id` may have expired), the executor opens a fresh Streamable HTTP MCP session on the host: `initialize` → `notifications/initialized` → `tools/call` `{ name: q.MCPAction.Tool, arguments: q.MCPAction.Arguments }`, followed by best-effort session teardown (`DELETE` with `Mcp-Session-Id`).
   - **No chained elicitation:** The host executor deliberately omits `capabilities.elicitation` during `initialize` so an already-approved host execution never hangs trying to file a second interactive prompt; an upstream server that strictly requires interactive elicitation returns a JSON-RPC error, which is captured truthfully as `failed`.
   - **Timeout:** Default upstream execution timeout is `25s`, fitting inside [`browser-trust-boundary.md` §6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding)'s 30-second subprocess limit; CLI callers may pass `--timeout` up to `60s`.
4. **Outcome persistence under `.lock`:** Re-acquire `.lock`, record `FinishedAt = now`, `UpstreamHTTPStatus`, and the bounded response, transition `executing -> executed | failed | outcome_unknown`, and append a `brokeraudit` entry.

### Crash recovery and non-idempotent safety

- **Pre-send failure** (revoked credential, invalid host config, DNS/TLS connect failure before HTTP request transmission, or upstream JSON-RPC error response): transitions to `failed` with a clear sanitized `MCPError`.
- **Ambiguous post-send failure** (timeout or EOF after the `tools/call` request body was written): transitions to `outcome_unknown` so neither the human nor the agent assumes the external write did not happen.
- **Executor killed (`SIGKILL` / host reboot) while `executing`:** On any subsequent store transaction, if `State == "executing"` and either `now - ClaimedAt > ExecutionLease (2m)` or the host confirms `ExecutorPID` is no longer alive (same host boot), the store lazily transitions the record to `outcome_unknown` with reason `executor_interrupted`. It **never** reverts to `pending` and **never** auto-retries.

### Bounded result retention

- **Payload bound:** Stored `MCPResult` JSON is capped at `256 KiB` ([`QMA-D6`](#QMA-D6)). If an upstream server returns more than `256 KiB`, the pure outcome builder stores a valid UTF-8 truncated text excerpt alongside `Truncated: true` and `OriginalBytes`, preserving `Status: "executed"` and any structured metadata header. Host auth tokens and upstream HTTP `Set-Cookie`/`Authorization` headers are never persisted.
- **Retention horizon:** Terminal queued actions (`executed`, `failed`, `outcome_unknown`, `denied`, `withdrawn`, `expired`) remain readable for `7 days` after `FinishedAt`/`Decided`, matching `brokerstore`'s existing 7-day history horizon ([`internal/brokerstore/watch.go`](../../internal/brokerstore/watch.go)), and are removed by normal store pruning afterward.

---

## 5. In-jail submission, edit, withdraw, and result pickup

### Opt-in loopback-TLS doorway and in-jail CLI

A host daemon `yolo internal daemon mcp-queue-broker` (`internal/mcpqueue`) exposes a workspace-scoped HTTP API behind `internal/svcendpoint` cert-pinned loopback-TLS + 256-bit per-launch caller token (and `internal/launchservice` doorway on `yolo host` and `macos-user`), using host-asserted `ConnectionIdentity` (`Workspace`, `Jail`, `Start`, `Launch`) ([`QMA-D7`](#QMA-D7)). The in-jail `yolo mcp-queue` CLI subcommand (`submit`, `list`, `status`, `result`, `edit`, `withdraw`, all supporting `--json`) talks only to that doorway.

| Endpoint | CLI verb | Behavior | Error / boundary contract |
| :--- | :--- | :--- | :--- |
| `POST /v1/actions` | `yolo mcp-queue submit` | Validates `{ server, tool, arguments?, summary?, ttl_seconds? }`, verifies `Workspace` is granted `Server` and `Tool` is not `deny`-ed, files `pending` (`revision: 1`), returns `201` with `{ id, status: "queued", revision, arguments_digest, expires_at }`. | `400` malformed/oversized, `403` unauthorized server or denied tool, `429` cap/rate limit |
| `GET /v1/actions` | `yolo mcp-queue list` | Lists queued actions where `q.Workspace == caller.Workspace` (optional `?status=pending\|terminal`, max 100 newest first). | Never returns another workspace's records |
| `GET /v1/actions/<id>` | `yolo mcp-queue status` / `result` | Returns full metadata, `revision`, `arguments_digest`, `denial_note` (if denied), and stored `outcome` (if terminal) for `<id>` in `caller.Workspace`. | `404` if unknown or owned by another workspace |
| `PUT /v1/actions/<id>` | `yolo mcp-queue edit` | Replaces `{ arguments, summary? }` (with optional `expected_revision`) while `pending`; increments `revision`, recomputes `arguments_digest`, leaves `expires_at` unchanged. | `400` malformed/oversized, `404` wrong workspace, `409` not pending / revision mismatch / `>= 64` edits |
| `DELETE /v1/actions/<id>` | `yolo mcp-queue withdraw` | Transitions `pending -> withdrawn` (`caller_withdrawn`). | `200` if transitioned or already `withdrawn`, `404` wrong workspace, `409` if `executing` or other terminal state |

**Interaction with [`OQ-QMA1`](#OQ-QMA1) and [`OQ-QMA2`](#OQ-QMA2):**

- If [`OQ-QMA1`](#OQ-QMA1) settles on **Option A** (policy-driven interception plus control surface), `internal/mcpproxy` also intercepts ordinary `tools/call` requests for tools whose policy verdict is `queue`, files them through the exact same `brokerstore` API with `Provenance: "mcp_proxy"`, and immediately returns an MCP tool result containing `{ status: "queued", request_id, revision, arguments_digest, expires_at }`. Under **Option B**, only the explicit doorway/CLI submits queued actions and `internal/mcpproxy` never rewrites ordinary `tools/call` responses.
- If [`OQ-QMA2`](#OQ-QMA2) settles on **Option A** (workspace-owned survival), a restarted jail in the same workspace can still list, edit, withdraw, and pick up outcomes of actions queued by an earlier launch. Under **Option B**, jail teardown cancels all `pending` queued actions filed by that launch with `ReasonBrokerStopped`, while terminal outcomes from already-executed actions remain readable for 7 days within the workspace.

---

## 6. Approval surfaces: CLI, desktop notifications, and browser queue

### `yolo approve` CLI

- **Distinct listing section:** `yolo approve` displays pending queued actions under `[QUEUED MCP ACTION · mcp:<server>]` — visually disjoint from `[HOST GRANT]` and `[EXTERNAL PROMPT]` — showing request ID, `rev N`, workspace, server, tool, sanitized agent summary, full pretty-printed canonical JSON arguments (`termsafe.Visible`-sanitized, never elided), and remaining TTL.
- **Explicit approve-and-execute confirmation:** `yolo approve <id>` prints a non-suppressible provenance banner stating that approving will **immediately execute this MCP tool call on the host** and grants **no reusable host capability**, displays `(rev N, digest <short>)`, and prompts `[a]pprove and execute / [d]eny / [c]ancel`.
  - Non-interactive approval requires `--revision=<N> --digest=<sha256>`.
  - `--deny [--note=<text>]` records `State = "denied"` with optional human feedback (`<= 500` runes).
  - `--for` is refused (exit `2`): queued MCP actions are exact one-shot host executions, never timed grants.
  - On execution completion, `yolo approve` prints the outcome status (`Executed`, `Failed`, or `Outcome unknown`) and a concise sanitized summary, plus the exit code (`0` for `executed`; non-zero with clear next step if claim failed or execution errored).
- **Additive `schema: 1` JSON:** `yolo approve --json` and `--watch --json` preserve `schema: 1` and add `kind: "queued_mcp_action"`, `revision`, `mcp_action`, `action_outcome`, and `answers: ["approve-execute", "deny"]` (while `pending` under `core` authority).

### Desktop notifications (`internal/approvalnotify`)

- Uses a distinct summary prefix `Queued MCP action (<server>: <tool>)` and offers `Open in approval UI` / `Deny` — never blind one-click Approve from a toast, because the operator must inspect the full arguments and revision first.
- Dismisses or refreshes the notification when `brokerstore.Watch` reports an edit (new revision), withdrawal, expiry, or decision.

### Browser approval queue (`internal/approvalqueue`)

- **Separate card & safe rendering:** `internal/approvalqueue/model` projects queued-action fields through `Reduce` and `Publish` into a distinct `Queued MCP Action` card displaying server badge, tool name, `rev N`, clearly labeled agent summary, and full pretty-printed arguments rendered strictly via `document.createElement` and `textContent` with `Visible` sanitization — zero `innerHTML`, zero request-derived `<a href>`, preserving [`browser-trust-boundary.md` §5](approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering) T7 and T8.
- **Mutation gate dependency:** Browser Approve/Deny controls wire into `POST /api/decision` *only* after the [`browser-trust-boundary.md` §7](approval-experience/browser-trust-boundary.md#7-test-plan) mutation gate (T14–T21) passes.
- **Revision-bound dispatch:** `POST /api/decision` verifies Bearer token, exact `Host`/`Origin`, `Sec-Fetch-Site: same-origin`, `nonce`, and `view_digest` (which binds `revision` and `arguments_digest`), then invokes `yolo approve <id> --revision=<N> --digest=<sha256>` (or `--deny --note=<text>`) with `YOLO_REQUEST_ID` cleared. Any edit race returns HTTP `409 Conflict` with the fresh view; SSE reflects `executing -> executed | failed | outcome_unknown` live.

---

## 7. Bounds, degenerate inputs, existing state, and forbidden behavior

### Defaults and hard limits

| Parameter | Default / limit | On violation |
| :--- | :--- | :--- |
| Pending action TTL (`ttl_seconds`) | Default `24h`; allowed range `[60s, 72h]` | `400` if negative/non-integer; values `< 60s` rejected `400`; values `> 72h` clamped or rejected `400` (reject `> 72h` explicitly with max named) |
| Max pending queued actions per workspace | `32` pending actions | `429 Too Many Requests` naming current pending count and `yolo mcp-queue withdraw` |
| Doorway submit + edit rate limit | `20 requests/min` per workspace (burst `8`) | `429 Too Many Requests` |
| Max serialized `arguments` size | `64 KiB` (must be JSON object `{...}`) | `400 Bad Request` |
| Max `summary` length | `512` UTF-8 bytes (optional) | `400 Bad Request` |
| Max `tool` name length | `128` ASCII printable bytes (non-empty) | `400 Bad Request` |
| Max agent edits per action | `64` edits (`Revision <= 65`) | `409 Conflict` advising withdraw and fresh submit |
| Host upstream execution timeout | `25s` default (`--timeout` CLI ceiling `60s`) | Transition `executing -> outcome_unknown` (if request sent) or `failed` |
| Crashed-executor lease (`ExecutionLease`) | `2m` | Lazy transition `executing -> outcome_unknown` (`executor_interrupted`) |
| Max stored `ActionOutcome` payload | `256 KiB` | UTF-8-safe truncation with `Truncated: true` and `OriginalBytes` |
| Terminal outcome retention | `7 days` after `FinishedAt` / `Decided` | Pruned by normal `brokerstore` retention sweep |

### Degenerate inputs and concurrency

- **Empty or absent `arguments`:** Normalized to `{}` before canonicalization and digesting. Non-object JSON (`[]`, `"text"`, `123`, `null`) is rejected with `400`.
- **Duplicate submissions:** Two identical `submit` calls create two distinct `r-` request IDs (never silently deduplicated, so intentional repeated writes are not lost; the agent can withdraw duplicates).
- **Concurrent approve + approve (CLI vs. browser):** Serialized by `broker/mcp-queue/.lock`; first caller claims `pending -> executing`, loser receives `ErrAlreadyDecided` (exit `3`), and upstream executes at most once.
- **Concurrent edit + approve:** Serialized by `.lock`. If edit commits first, approve's `(expectedRevision, expectedDigest)` mismatches and refuses with `ErrRevisionChanged` (exit `3`) without executing. If approve claims first, edit sees `State == "executing"` and receives `409 Conflict`.
- **Existing store records:** Pre-existing `brokerstore` records (`Kind == ""` or `elicitation_*`) decode and behave identically without migration.

### Forbidden behavior

- Never mint a `brokerstore.Grant` when approving a queued MCP action.
- Never execute an approved queued action without verifying `expectedRevision` and `expectedDigest` inside `broker/mcp-queue/.lock`.
- Never automatically retry an `executing` action after a post-send timeout, EOF, or executor crash.
- Never allow submitting or executing a queued action for a server not granted to the caller's workspace or a tool marked `deny` by user-scope policy.
- Never extend `ExpiresAt` when an agent edits a pending action.
- Never persist or return host OAuth tokens, bearer secrets, or upstream auth headers in `Request` or `ActionOutcome`.
- Never introduce vendor or service names into yolo core packages.

---

## 8. What done looks like

An operator verifies the shipped system end to end against a local synthetic Streamable HTTP MCP server:

1. **Non-blocking fire-and-queue:** Submitting an outbound MCP tool call from inside a jail returns `{ id: "r-...", status: "queued", revision: 1, expires_at }` immediately without blocking, and the item appears in `yolo approve` and `yolo approve --web` under a distinct queued-action section.
2. **Multi-hour persistence and direct host execution:** Approving the queued action hours later (using an injected clock in tests, with zero in-jail polling) executes the exact `tools/call` once directly from the host with host-injected auth and prints the execution outcome without creating any `brokerstore.Grant`.
3. **Stored result pickup:** The agent later queries `yolo mcp-queue result <id>` and receives the stored upstream response payload (or structured error / human denial note), while a jail in another workspace receives `404`.
4. **Anti-TOCTOU edit and withdraw:** Editing a pending action advances `revision` (`1 -> 2`) and `arguments_digest`; any approval attempt pinned to revision `1` (whether via CLI or browser `view_digest`) fails with `409` / exit `3` without calling upstream, and withdrawing a pending action removes it from the queue and prevents later execution.
5. **Vendor-neutral core:** Searching every new and modified core package finds zero vendor or service names.

---

## 9. Open questions

1. 💬 **OQ-QMA1: How should an in-jail agent trigger a deferred queued MCP action?**

   Maya grants her workspace a remote team-chat MCP server and wants outbound messages held for hours until she reviews them. Her agent finishes a task and wants to post an update. Today, calling an MCP tool either runs immediately or blocks for a short synchronous confirmation, with no multi-hour deferred path. That forces a choice over how an agent submits queued actions and manages them afterward.

   - **A — Host policy queueing plus one queue control surface.** Maya can set tools to `queue` so ordinary MCP calls return `{ status: "queued", request_id, revision }` immediately, while one generic doorway/CLI handles status, results, edits, withdrawals, and explicit submission. Agents need no retraining, at the cost of adding a `queue` policy verdict and returning a synthetic queued envelope instead of the upstream tool's output schema.
   - **B — Explicit queue submission only.** Normal MCP tool calls stay synchronous or denied; the agent explicitly calls the generic queue CLI/doorway to submit, inspect, edit, withdraw, or read results. Upstream tool schemas stay untouched, at the cost of agents having to know to use the queue surface.
   - **C — Inject queue tools into every proxied MCP server.** The host proxy appends queue-control tools to each server's tool list. Agents stay purely in MCP, at the cost of polluting every server's namespace with duplicate tools.

   **Engineering effort & agent coverage:**

   | Option | Engineering effort | Agent coverage |
   | :--- | :--- | :--- |
   | **A** (Host policy `queue` + `yolo mcp-queue` CLI) | **Medium** — adds `queue` verdict to `internal/mcpproxy` policy + synthetic `{status: "queued", request_id, revision}` MCP tool-result envelope, plus the shared `mcp-queue` doorway/CLI (which B also needs). | **All agents automatically for submission** (Claude Code, Pi, Copilot, Codex, OpenCode — any client speaking MCP through yolo's host MCP proxy, with zero agent-specific code or retraining); any agent with shell access uses `yolo mcp-queue` to check results, edit, or withdraw. |
   | **B** (Explicit `yolo mcp-queue` CLI only) | **Small** — no `mcpproxy` policy/envelope interception; builds only the `mcp-queue` broker/CLI, store, and host executor. | **Shell-capable agents only, opt-in** (Claude Code, Pi, Copilot, Codex, OpenCode when prompted/briefed to run `yolo mcp-queue submit`); agents that call MCP tools directly cannot be transparently deferred by host policy — they either execute synchronously or get denied. |
   | **C** (Inject synthetic queue tools into every proxied MCP server) | **Medium-high** — rewrites `tools/list` responses, handles name collisions across servers, and intercepts synthetic `tools/call` routing inside `internal/mcpproxy` in addition to the queue backend. | **All MCP-capable agents** (Claude Code, Pi, Copilot, Codex, OpenCode), including hypothetical non-shell MCP clients, at the cost of multiplying every server's tool catalog by 4–5 synthetic tools and still needing a `queue` policy verdict if host-enforced deferral on normal writes is wanted. |

   <!-- vantage: question id=OQ-QMA1 leaning="A (Host policy queueing plus one queue control surface) — lets host policy enforce deferred review on writes automatically while keeping management in one clean surface." -->

   _Leaning:_ A (Host policy queueing plus one queue control surface) — lets host policy enforce deferred review on writes automatically while keeping management in one clean surface.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-QMA2: Should pending queued MCP actions stay approvable after their originating jail exits?**

   Sam's agent finishes a 20-minute run, queues two outbound MCP writes for review, and its jail exits at noon. Sam opens `yolo approve` at 3:00 PM on the host. Today, yolo cancels every pending host-grant request the moment its jail stops (`ReasonBrokerStopped`), because a stopped jail cannot run the granted command. Because queued MCP actions execute directly on the host instead of inside the jail, that forces a lifecycle choice.

   - **A — Survive jail exit (workspace-owned).** Pending queued actions stay approvable until their multi-hour TTL expires, even after the originating jail stops. Approving re-checks workspace server authorization, runs the call on the host, and keeps the outcome for 7 days for any later jail in that workspace.
   - **B — Cancel on jail exit (launch-owned).** Stopping the jail cancels all unapproved queued actions from that launch so finished sessions never leave drafts behind. Multi-hour queues work only while the jail stays running.

   <!-- vantage: question id=OQ-QMA2 leaning="A (Survive jail exit, workspace-owned) — matches the multi-hour async workflow and workspace-owned grants while re-checking workspace authorization at approval time." -->

   _Leaning:_ A (Survive jail exit, workspace-owned) — matches the multi-hour async workflow and workspace-owned grants while re-checking workspace authorization at approval time.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 10. Decision ledger

All eight decisions below (`QMA-D1`–`QMA-D8`) are designer decisions grounded in the saved idea words and yolo-jail's standing rulings; the owner may overturn any of them. [OQ-QMA1](#OQ-QMA1) and [OQ-QMA2](#OQ-QMA2) remain open for owner ruling.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="QMA-D1"></a>`QMA-D1` | *Designer decision (reversible by the owner).* Keep yolo core 100% vendor-neutral with zero vendor or service names across `brokerstore`, `mcpqueue`, `mcpproxy`, `approvalqueue`, `approvalnotify`, and `internal/cli`. | 2026-12-16 | [§1](#1-problem-terms-and-non-goals) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |
| <a id="QMA-D2"></a>`QMA-D2` | *Designer decision (reversible by the owner).* Separate pure queued-action validation, canonical hashing, state-machine guards, and outcome truncation (`internal/mcpqueue/model`) from effectful store locking, credential lookup, and Streamable HTTP execution (`internal/brokerstore`, `internal/mcpqueue/exec`). | 2026-12-16 | [§2](#2-architecture-and-trust-boundaries) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |
| <a id="QMA-D3"></a>`QMA-D3` | *Designer decision (reversible by the owner).* Store queued MCP actions in a core-owned `mcp-queue` source under `paths.BrokerSourceDir("mcp-queue")` using additive `schema: 1` `brokerstore.Request` fields (`kind: "queued_mcp_action"`, `MCPAction`, `ActionOutcome`), never minting a `brokerstore.Grant`, and degrading to `unknown` (`deny-only`) if user config cannot be resolved. | 2026-12-16 | [§3](#3-store-model-state-machine-and-revision-pinned-anti-toctou) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |
| <a id="QMA-D4"></a>`QMA-D4` | *Designer decision (reversible by the owner).* Close the mutable-payload anti-TOCTOU window structurally by binding `revision` and `arguments_digest` in both browser `view_digest` and `yolo approve --revision=<N> --digest=<sha256>`, verified inside `broker/mcp-queue/.lock` before `pending -> executing`; agent edits increment `revision` without extending `ExpiresAt`. | 2026-12-16 | [§3](#3-store-model-state-machine-and-revision-pinned-anti-toctou) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |
| <a id="QMA-D5"></a>`QMA-D5` | *Designer decision (reversible by the owner).* Execute approved queued actions directly on the host via a fresh short-lived Streamable HTTP MCP session (omitting `capabilities.elicitation` to avoid chained prompts), releasing `.lock` during network I/O and recording `outcome_unknown` without auto-retry on ambiguous post-send failures or dead executor leases (`ExecutionLease = 2m`). | 2026-12-16 | [§4](#4-host-side-execution-and-result-retention) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |
| <a id="QMA-D6"></a>`QMA-D6` | *Designer decision (reversible by the owner).* Enforce explicit default bounds with units: `24h` default TTL (`[60s, 72h]`), `32` pending actions and `20/min` (burst `8`) per workspace, `64 KiB` max arguments, `64` max edits, `25s` default execution timeout (`60s` CLI max), `256 KiB` bounded outcome with UTF-8 truncation marker, and `7d` terminal outcome retention. | 2026-12-16 | [§4](#4-host-side-execution-and-result-retention), [§7](#7-bounds-degenerate-inputs-existing-state-and-forbidden-behavior) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |
| <a id="QMA-D7"></a>`QMA-D7` | *Designer decision (reversible by the owner).* Expose workspace-scoped agent queue management (`submit`, `list`, `status`/`result`, `edit`, `withdraw`) through `yolo internal daemon mcp-queue-broker` over cert-pinned loopback-TLS (`internal/svcendpoint` + `internal/launchservice`) with host-asserted `ConnectionIdentity` and an in-jail `yolo mcp-queue` CLI client. | 2026-12-16 | [§5](#5-in-jail-submission-edit-withdraw-and-result-pickup) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |
| <a id="QMA-D8"></a>`QMA-D8` | *Designer decision (reversible by the owner).* Keep payload editing agent-side only in v1 (humans approve exact revisions or deny with an optional `<= 500`-rune note) and keep result pickup pull-based over the doorway while emitting `brokerstore` watch events for future watcher integration. | 2026-12-16 | [§1](#1-problem-terms-and-non-goals), [§6](#6-approval-surfaces-cli-desktop-notifications-and-browser-queue) | — (awaits [OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2)) |

---

## 11. Queue hand-off

### Route deferred MCP action rulings into build items

Agents inside a jail currently have no way to submit an outbound remote tool write for multi-hour human review without blocking or losing the action when they move on. Because two product and lifecycle choices belong to the owner — whether host policy transparently intercepts ordinary tool calls into the queue alongside a control surface, and whether pending queued actions survive after their originating jail exits — implementation slices cannot be cut yet. Once the owner rules on those two questions, a follow-up design pass must compact the rulings into the normative specification and produce a companion implementation plan with concrete, ordered build items.

**Outcomes:**

- Compact the owner's two rulings into the settled deferred queued MCP actions design and mark it ready to plan.
- Author a companion implementation plan with ordered build items covering the approval store state machine, host executor, loopback doorway and in-jail command, approval surfaces, and anti-TOCTOU tests.
- Update the roadmap entry to point at the settled design and its companion build plan.

**Agent Details:**

- **Ref:** [this design](#deferred-asynchronous-queued-mcp-actions-fire-and-queue-host-execution-stored-results-and-revision-pinned-edits) ([OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2), [`QMA-D1`](#QMA-D1)–[`QMA-D8`](#QMA-D8)), [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md), [`approval-experience/browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md), and [`item-idea-bce306e714.txt`](../intake/item-idea-bce306e714.txt).
- **Where:** `docs/design/deferred-queued-mcp-actions.md`, `docs/design/deferred-queued-mcp-actions-plan.md`, `docs/plans/roadmap.md`.
- **Verify:**

```bash
uvx vantage-check check --strict docs/design/deferred-queued-mcp-actions.md docs/design/deferred-queued-mcp-actions-plan.md docs/plans/roadmap.md
uvx vantage-check index
```

<!-- tillr: item id="item-design-deferred-queued-mcp-actions" seat="design" paths="docs/design/deferred-queued-mcp-actions.md,docs/design/deferred-queued-mcp-actions-plan.md,docs/plans/roadmap.md" from="item-idea-bce306e714" prose="2" -->

- **c1:** Compact the owner's rulings on [OQ-QMA1](#OQ-QMA1) and [OQ-QMA2](#OQ-QMA2) into the normative body and [Decision Ledger](#10-decision-ledger) of [`deferred-queued-mcp-actions.md`](deferred-queued-mcp-actions.md), remove the answered question scaffolds, and set frontmatter `status: accepted` and `stage: DECIDED`.
- **c2:** Author the new companion implementation plan beside this design (named in the directive fence above) with ordered build items covering the `mcp-queue` store state machine and anti-TOCTOU revision pinning, direct host Streamable HTTP execution and bounded outcome retention, loopback-TLS doorway and `yolo mcp-queue` CLI, approval CLI/notification/browser UI integration, and call-site/vendor-neutrality tests.
- **c3:** Update [`roadmap.md`](../plans/roadmap.md) so the deferred queued MCP actions entry links the settled design and companion plan, and verify `uvx vantage-check --strict` passes with zero errors and zero open questions remaining on the design.
