---
title: "Deferred asynchronous queued MCP actions: fire-and-queue, host execution, stored results, and revision-pinned edits"
date: 2026-12-16
status: accepted
stage: DECIDED
next: "Author companion implementation plan and cut ordered build items"
depends-on:
  - generic-mcp-elicitation.md
  - approval-experience/browser-trust-boundary.md
  - external-tool-filtering.md
tags: [design, mcp, approvals, broker, queue, async, proxy, browser]
summary: "Extend yolo's host approval queue and generic host MCP proxy with non-blocking deferred outbound MCP actions that wait hours for human review, execute directly on the host on approval, store bounded results for later pickup, and enforce revision-pinned anti-TOCTOU guarantees across agent edits and withdrawals."
vantage:
  status-chip: true
---

# Deferred asynchronous queued MCP actions: fire-and-queue, host execution, stored results, and revision-pinned edits

**Status:** 2026-12-23. Decided (owner ruled [`OQ-QMA1`](#OQ-QMA1) and [`OQ-QMA2`](#OQ-QMA2) on 2026-12-18; audited and reconciled with [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md) [`GME-D11`](generic-mcp-elicitation.md#GME-D11), [`browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md) [`BT-D1`](approval-experience/browser-trust-boundary.md#BT-D1), and [`external-tool-filtering.md`](external-tool-filtering.md) [`EF-D6`](external-tool-filtering.md#EF-D6)–[`EF-D7`](external-tool-filtering.md#EF-D7)); nothing in this design (`internal/mcpqueue`, `mcp-queue` store source, `queued_mcp_action` fields) is built yet. Drafted from saved idea words ([`item-idea-bce306e714.txt`](../intake/item-idea-bce306e714.txt)); prerequisites verified at `8d35bea9a` against [`internal/brokerstore/store.go`](../../internal/brokerstore/store.go), [`internal/brokerstore/elicit.go`](../../internal/brokerstore/elicit.go), [`internal/brokerstore/watch.go`](../../internal/brokerstore/watch.go), [`internal/mcpproxy/proxy.go`](../../internal/mcpproxy/proxy.go) (standalone, zero launch-path callers yet), [`internal/cli/approve.go`](../../internal/cli/approve.go), [`internal/cli/approvesources.go`](../../internal/cli/approvesources.go), [`internal/approvalnotify/notifier.go`](../../internal/approvalnotify/notifier.go), [`internal/approvalqueue/server/decision.go`](../../internal/approvalqueue/server/decision.go), [`internal/approvalqueue/decider/decider.go`](../../internal/approvalqueue/decider/decider.go), and [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go).

> **In short.** An in-jail agent queues an outbound MCP `tools/call` without blocking and receives a handle immediately; hours later, approving that exact revision in `yolo approve` or the browser queue executes the call directly on the host with host credentials and retains the bounded outcome for later pickup.

**Why it matters.** Today a host grant expires after an hour and expects a waiting agent to run the command, while MCP elicitation pauses an in-flight call for five minutes — neither supports fire-and-queue external writes that wait hours for a human.

**The shape.** A core-owned `mcp-queue` source in `internal/brokerstore` stores revision-pinned queued actions and outcomes; a loopback-TLS host doorway (`internal/mcpqueue`) handles agent submit/list/status/edit/withdraw/pickup; `yolo approve` (and the browser mutation path behind it) claims the exact revision under lock and executes the upstream Streamable HTTP MCP call directly on the host.

**Cost.** Pending payloads become mutable while unapproved, which breaks [`browser-trust-boundary.md` §6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding)'s fixed-binding assumption and requires explicit `--revision` and `--digest` verification inside the store lock on every approval; zero vendor or service names enter yolo core.

**Start at [§2](#2-architecture-and-trust-boundaries)** — the trust boundary, pure/effectful split, and one-writer table. The state machine and anti-TOCTOU proof in [§3](#3-store-model-state-machine-and-revision-pinned-anti-toctou) follow directly.

**Needs your ruling:** None. Every owner question is settled ([Decision Ledger](#9-decision-ledger)); [`QMA-D1`](#QMA-D1)–[`QMA-D10`](#QMA-D10) are designer decisions reversible by the owner.

**Reads with:** [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md) (shared `brokerstore` request extensions, `internal/mcpproxy` host mediation, and [`GME-D11`](generic-mcp-elicitation.md#GME-D11) browser queue slice separation), [`approval-experience/browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md) (loopback token auth, `textContent`-only rendering, [`BT-D1`](approval-experience/browser-trust-boundary.md#BT-D1), and browser `view_digest` mutation gate), [`external-tool-filtering.md`](external-tool-filtering.md) (per-workspace MCP tool ceilings, [`EF-D6`](external-tool-filtering.md#EF-D6)–[`EF-D7`](external-tool-filtering.md#EF-D7) layer resolution, and policy verdicts), and [`loophole-protocol.md`](../reference/loophole-protocol.md) (cert-pinned loopback-TLS and host-asserted identity).

---

## 1. Problem, terms, and non-goals

Yolo's host approval pipeline already mediates two distinct request families in [`internal/brokerstore/store.go`](../../internal/brokerstore/store.go) and [`internal/brokerstore/elicit.go`](../../internal/brokerstore/elicit.go), and neither fits long-lived asynchronous outbound MCP writes:

- **Host capability grants (`host_grant`)** authorize the *jail* to execute a command (`"allowed is not executed"`, [`approval-experience/README.md` §2.2](approval-experience/README.md#22-authority-facts-every-surface-must-preserve)). Pending grants expire after `PendingLife = 1h` and assume an active jail retrying or waiting on the result.
- **MCP elicitations (`elicitation_form`, `elicitation_url`)** pause an *already-in-flight* synchronous call for `ElicitationLife = 5m` while the human enters structured fields or opens an `https://` URL, returning `{ action, content? }` without executing a fresh upstream call ([`generic-mcp-elicitation.md` §3.3](generic-mcp-elicitation.md#33-store-model-result-envelope-and-state-machine)).

When an agent wants to draft an outbound external write — posting a team-chat message, updating an issue, or publishing a comment — blocking for hours wastes sessions and forces polling loops, while approving without direct host execution fails as soon as the agent moves on. Deferred queued MCP actions close that gap with a third, vendor-neutral request family ([`QMA-D1`](#QMA-D1)).

### Defined terms

- **Queued MCP action** *(coined here)* — a self-contained outbound MCP `tools/call` invocation (`server`, `tool`, canonical JSON object `arguments`, optional plain-text `summary`) filed in `internal/brokerstore` for asynchronous human review and direct host execution. It is *not* a `brokerstore.Grant` and *not* a synchronous `elicitation_*` prompt.
- **Revision** *(coined here)* — a strictly monotonic positive integer (`1, 2, …`) on a queued MCP action that advances on every agent payload edit. It is *not* a store schema version; it identifies the exact payload snapshot a human inspected.
- **Arguments digest** *(coined here)* — a lowercase hex `sha256` hash over the decimal byte-length-delimited UTF-8 preimage `<len(server)>:<server>\n<len(tool)>:<tool>\n<len(canonical_arguments_json)>:<canonical_arguments_json>`, recomputed on filing and on every edit. Canonical JSON serializes object keys sorted lexicographically by UTF-8 byte order with no insignificant whitespace, rejects duplicate object keys fail-closed at parse time, and normalizes numbers losslessly from raw RFC 8259 decimal tokens (never via IEEE-754 `float64`): `-0` normalizes to `0`; any non-zero exact decimal value `±m * 10^e` (with trailing zero digits stripped from integer mantissa `m` and base-10 order of magnitude `p = e + digits(m) - 1`) rejects `|p| > 1000` with `400 Bad Request` before filing or editing, emits exact plain decimal digits without exponent when `-6 <= p <= 20` (covering all exact 64-bit integers verbatim without rounding), and emits normalized lowercase scientific notation (`d(.d+)?e[+-]exp`) otherwise. The exact stored canonical bytes are hashed, displayed for approval without `float64`/JS `Number` decoding, and sent verbatim upstream.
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
 │   MCP Streamable HTTP (host policy `queue`) ─────┼────►│    • enforces user/workspace tool ceiling     │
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
- **Effectful host shell:** acquires `internal/brokerlock` (`flock`) transactions in `internal/brokerstore`, reads host user-scope config, workspace policy layers, host approval records, and credentials (`internal/mcpauth` / fenced `token_file`), executes Streamable HTTP MCP calls (`internal/mcpqueue/exec`), appends `internal/brokeraudit` entries, drives desktop toasts (`internal/approvalnotify`), and dispatches host `yolo approve` subprocesses from `internal/approvalqueue`.

### One-writer ownership

| State | Sole writer | Why no second writer exists |
| :--- | :--- | :--- |
| Queued action records, revisions, execution claims, outcomes (`broker/mcp-queue/requests/*.json`) | `internal/brokerstore` under `broker/mcp-queue/.lock` | Every submit, edit, withdraw, approve/claim, outcome write, deny, and lazy expiry runs inside the exclusive file lock and commits by temp-file + `fsync` + atomic `rename`. |
| Upstream MCP `tools/call` execution | `internal/mcpqueue/exec`, invoked by host `yolo approve` after claiming `pending -> executing` | Single-claim lock guarantees at most one host process executes a given queued action. |
| Browser queue actions (`internal/approvalqueue`) | None (presenter + authenticated `POST /api/decision` dispatcher via `internal/approvalqueue/decider`) | Revalidates `view_digest` against `yolo approve --json`, reads `(revision, arguments_digest)` from the verified snapshot, and invokes host `yolo approve <id> --revision=<N> --digest=<sha256>` (or `--deny [--note=<text>]`) with `YOLO_REQUEST_ID` cleared; never touches store files directly. |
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

**Store lifecycle and watch-event invariants (`internal/brokerstore`):**

- **Multi-hour expiry (`Request.Expires()`):** Unlike elicitations (which [`internal/brokerstore/store.go`](../../internal/brokerstore/store.go) caps at `PendingLife = 1h`), `Request.Expires()` for `Kind == "queued_mcp_action"` returns `q.Filed.Add(q.MCPAction.ActionTTL)` bounded to `[60s, 72h]` (default `24h`), never truncated to `1h`.
- **Survival across jail exit (`Store.End()`):** Because [`OQ-QMA2`](#OQ-QMA2) makes queued MCP actions workspace-owned, `Store.End()` (called when a jail/broker lifetime stops) leaves `pending` `queued_mcp_action` records untouched rather than canceling them with `ReasonBrokerStopped`.
- **Additive `brokerstore.Diff` watch events:** Filing emits `request-filed`; pending payload edits (`pending -> pending` with `Revision` incremented) and execution claims (`pending -> executing`) emit an additive schema-1 `request-updated` event carrying the updated `RequestView`; terminal transitions (`executed`, `failed`, `outcome_unknown`, `denied`, `withdrawn`) emit `request-decided`; and lazy expiry emits `request-expired`. Keeping `request-decided` strictly terminal preserves existing watch consumers while letting `approvalnotify` and `approvalqueue` reflect edits and live `executing` transitions immediately.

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
| `pending -> pending` (`edit`) | `State == "pending"`, `q.Workspace == caller.Workspace`, `EditCount < 64`, optional `expected_revision == q.Revision`, valid canonicalizable JSON object `<= 64 KiB` (no duplicate keys or unsupported numbers) | `409 Conflict` (not pending / revision mismatch / edit limit) or `400 Bad Request`; record untouched |
| `pending -> withdrawn` | `State == "pending"`, `q.Workspace == caller.Workspace` | Idempotent `200` if already `withdrawn`; `409 Conflict` if `executing` or any other terminal state |
| `pending -> denied` | `State == "pending"`, `DenialNote <= 500` runes | `ErrAlreadyDecided` (CLI exit `3`) |
| `pending -> expired` | `State == "pending"` and `now >= q.Filed + q.MCPAction.ActionTTL` | Lazy transition on every store read/write transaction before any decision |
| `pending -> executing` (`claim`) | `State == "pending"`, `q.Revision == expectedRevision`, `q.ArgumentsDigest == expectedDigest`, live host workspace grant + current effective tool-filter verdict across all layers (`U`, `P`, `W`, ceiling) is not `deny` | `ErrRevisionChanged` (exit `3` naming current revision), `ErrAlreadyDecided` (exit `3`), or `ErrRefusedByPolicy` (exit `5`) |
| `executing -> executed / failed / outcome_unknown` | `State == "executing"` and `q.ActionOutcome.ExecutorPID == callerPID` (or lease expired / PID dead for crash recovery) | Refused if already finalized |

### Closing the mutable-payload anti-TOCTOU gap

> [!WARNING]
> [`browser-trust-boundary.md` §6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) notes that the residual race between the browser queue's step-4 re-read and step-5 `yolo approve` subprocess is safe for `host_grant` *only* because a host grant's binding is immutable after filing. Because an agent can edit a pending queued MCP action, relying on browser-side `view_digest` alone would leave a millisecond TOCTOU window where an agent mutates arguments right after step 4 and before step 5.

This design closes that window structurally at the single-writer lock ([`QMA-D4`](#QMA-D4)):

1. **Browser display binding (`view_digest`):** `internal/approvalqueue` computes `view_digest` over `kind`, `state`, `source`, `authority`, `workspace`, `jail`, `expires`, `revision`, `server`, `tool`, `arguments_digest`, and `summary`. Any edit between display and click fails step 4 with HTTP `409 Conflict` and returns the fresh snapshot without launching `yolo approve`.
2. **Store-lock revision and digest pin:** The browser queue passes `--revision=<N> --digest=<sha256>` to `yolo approve <id>`, and interactive CLI `yolo approve <id>` captures `(q.Revision, q.ArgumentsDigest)` from the exact snapshot it printed before prompting the human. `brokerstore.ClaimQueuedAction` verifies both inside the exclusive `.lock` transaction before claiming `pending -> executing`. Non-interactive `yolo approve <id>` for a `queued_mcp_action` refuses to run without `--revision` and `--digest` (exit `2`).
3. **Single canonical byte sequence end to end:** Filing and editing store the losslessly canonicalized UTF-8 JSON bytes in `MCPAction.Arguments` and hash those exact bytes into `ArgumentsDigest`. Approval surfaces display those exact canonical arguments without decoding numbers through binary floating point (`float64` or JS `Number`), and the host executor embeds the exact stored `MCPAction.Arguments` bytes verbatim into the upstream `tools/call` payload.
4. **Mutex against late edits:** The moment `ClaimQueuedAction` commits `State = "executing"`, any racing agent `edit` or `withdraw` sees `State != "pending"` under `.lock` and fails atomically with `409 Conflict`.

---

## 4. Host-side execution and result retention

### Immediate direct execution on approval

When the human approves a queued MCP action via `yolo approve` (directly or via `yolo approve --web`), the host executes the call immediately with zero agent involvement ([`QMA-D5`](#QMA-D5)):

1. **Atomic claim under `.lock`:** `ClaimQueuedAction` validates `pending`, `(revision, arguments_digest)`, and current host authorization — verifying that `Workspace` is still granted `Server` and evaluating the tool's **current effective tool-filter verdict across all policy layers** (`U` user scope, `P` pack defaults, `W` workspace rules including any post-filing workspace-level `deny` tightening, and user ceiling, per [`external-tool-filtering.md` §4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7) and [`QMA-D9`](#QMA-D9)) is not `deny` (failing closed with `ErrRefusedByPolicy`, exit `5`, if `deny` or if policy layers cannot be resolved cleanly). On success it writes `State = "executing"`, `ClaimedAt = now`, `ExecutorPID = os.Getpid()`, `ExecutedRevision = q.Revision`, `Decided = now`, `Via = ViaHost`, and releases `.lock`. No network I/O ever occurs while holding `.lock`.
2. **Host credential and transport resolution:** `internal/mcpqueue/exec` resolves the configured remote MCP server URL, header policy, and fresh host-only credentials (`auth_service` OAuth access token via `internal/mcpauth` with automatic host-side refresh, or fenced `token_file`, reusing [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)'s header sanitization and redirect-disabled transport).
3. **Fresh short-lived Streamable HTTP MCP call:** Because hours may have elapsed since filing (and any original jail `Mcp-Session-Id` may have expired), the executor opens a fresh Streamable HTTP MCP session on the host: `initialize` → `notifications/initialized` → `tools/call` `{ name: q.MCPAction.Tool, arguments: <exact stored canonical q.MCPAction.Arguments raw bytes> }` (embedding the exact canonical `json.RawMessage` shown for approval verbatim, without re-decoding or re-encoding numbers through binary floating point), followed by best-effort session teardown (`DELETE` with `Mcp-Session-Id`).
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

**Settled submission, policy, and lifecycle rules ([`OQ-QMA1`](#OQ-QMA1), [`OQ-QMA2`](#OQ-QMA2), [`QMA-D9`](#QMA-D9)):**

- **Host policy queueing plus one queue control surface ([`OQ-QMA1`](#OQ-QMA1)):** `internal/mcpproxy` intercepts ordinary `tools/call` requests for tools whose host policy verdict is `queue`, files them through the exact same `brokerstore` API with `Provenance: "mcp_proxy"`, and immediately returns an MCP tool result containing `{ status: "queued", request_id, revision, arguments_digest, expires_at }`, while the single generic doorway/`yolo mcp-queue` CLI handles explicit submission, status, result pickup, edits, and withdrawals.
- **Policy strictness lattice and explicit-submit eligibility ([`QMA-D9`](#QMA-D9)):** Adding `queue` to [`external-tool-filtering.md`](external-tool-filtering.md)'s pure rule evaluator places it in the total strictness order **`deny > queue > ask > allow`** across [`external-tool-filtering.md` §4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7)'s four-step layer resolution (`U`, `P`, `W`, ceiling) and equal-specificity glob ties. `queue` is stricter than `ask` because it is strictly one-shot, revision-pinned, and never mints a timed grant: a workspace may tighten `allow` or `ask` to `queue` immediately without a launch-gate loosening, a user-scope `queue` ceiling cannot be loosened to `ask` or `allow`, and in strict mode ([`OQ-EF2`](external-tool-filtering.md#OQ-EF2), [`EF-D6`](external-tool-filtering.md#EF-D6)) an effective `queue` rule satisfies explicit config (while unmatched tools still fail closed to `deny`). `internal/mcpproxy` auto-queues only tools whose effective verdict is `queue` (`allow` runs immediately, `ask` uses the synchronous broker lifecycle per [`OQ-EF4`](external-tool-filtering.md#OQ-EF4), `deny` refuses); explicit `yolo mcp-queue submit` is permitted for any granted server whose tool's effective verdict is `queue`, `ask`, or `allow` (voluntary deferral strictly tightens safety) and refused `403` when `deny`. Approval-time claim re-evaluates both the workspace's [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) server grant and the current effective tool-filter verdict across all policy layers (user scope, pack defaults, and workspace rules, including any workspace-level `deny` added after filing, per [§4](#4-host-side-execution-and-result-retention)), refusing (`ErrRefusedByPolicy`, exit `5`) if the grant was revoked or the effective verdict is now `deny`.
- **Workspace-owned survival across jail exit ([`OQ-QMA2`](#OQ-QMA2)):** Pending queued actions survive originating jail exit until their multi-hour TTL expires; approving re-checks workspace server authorization on the host before executing, and any later jail in the same workspace can list, edit, withdraw, and pick up terminal outcomes for 7 days.

---

## 6. Approval surfaces: CLI, desktop notifications, and browser queue

### `yolo approve` CLI

- **Distinct listing section:** `yolo approve` displays pending queued actions under `[QUEUED MCP ACTION · mcp:<server>]` — visually disjoint from `[HOST GRANT]` and `[EXTERNAL PROMPT]` — showing request ID, `rev N`, workspace, server, tool, sanitized agent summary, full pretty-printed canonical JSON arguments (indented directly from the stored canonical raw bytes without `float64` decoding, `termsafe.Visible`-sanitized, never elided), and remaining TTL.
- **Explicit approve-and-execute confirmation:** `yolo approve <id>` prints a non-suppressible provenance banner stating that approving will **immediately execute this MCP tool call on the host** and grants **no reusable host capability**, displays `(rev N, digest <short>)`, and prompts `[a]pprove and execute / [d]eny / [c]ancel`.
  - Non-interactive approval requires `--revision=<N> --digest=<sha256>`.
  - `--deny [--note=<text>]` records `State = "denied"` with optional human feedback (`<= 500` runes).
  - `--for` is refused (exit `2`): queued MCP actions are exact one-shot host executions, never timed grants.
  - On execution completion, `yolo approve` prints the outcome status (`Executed`, `Failed`, or `Outcome unknown`) and a concise sanitized summary, plus the exit code (`0` for `executed`; non-zero with clear next step if claim failed or execution errored).
- **Additive `schema: 1` JSON:** `yolo approve --json` and `--watch --json` preserve `schema: 1` and add `kind: "queued_mcp_action"`, `revision`, `mcp_action`, `action_outcome`, and `answers` (`["approve-execute", "deny"]` while `pending` under `core` authority, `["deny"]` while `pending` under `deny-only` / `unknown` authority, and absent once `executing` or terminal, matching `requestAnswersForStore` in [`internal/cli/approve.go`](../../internal/cli/approve.go)).

### Desktop notifications (`internal/approvalnotify`)

- Uses a distinct summary prefix `Queued MCP action (<server>: <tool>)` and offers `Open in approval UI` / `Deny` — never blind one-click Approve from a toast, because the operator must inspect the full arguments and revision first.
- Dismisses or refreshes the notification when `brokerstore.Watch` reports an edit (`request-updated` with new revision), execution claim (`request-updated`), withdrawal/decision (`request-decided`), or expiry (`request-expired`).

### Browser approval queue (`internal/approvalqueue`)

Browser support follows the same two-slice discipline as [`generic-mcp-elicitation.md` §3.4](generic-mcp-elicitation.md#34-surface-rendering-and-trust-boundary-framing) ([`GME-D11`](generic-mcp-elicitation.md#GME-D11)) and [`browser-trust-boundary.md` §1](approval-experience/browser-trust-boundary.md#1-scope-and-verdict), [§5](approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering), [§6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding), and [§7](approval-experience/browser-trust-boundary.md#7-test-plan) ([`BT-D1`](approval-experience/browser-trust-boundary.md#BT-D1)) ([`QMA-D10`](#QMA-D10)):

- **Display / read-only slice (safe projection and rendering):** `internal/approvalqueue/model` projects `queued_mcp_action` fields through `RequestView`, `Reduce`, `Published`, and `ViewDigest`, pre-formatting the pretty-printed canonical JSON arguments string on the host directly from the stored canonical raw bytes (e.g., lossless token indentation + `model.Visible`) so the browser never parses argument numbers through JavaScript `Number` (IEEE-754 `float64`). `internal/approvalqueue/web` renders a visually distinct `Queued MCP Action` card displaying server badge, tool name, `rev N`, clearly labeled untrusted agent summary, that pre-formatted canonical JSON arguments text, and the terminal command (`yolo approve <id> --revision=<N> --digest=<sha256>`). Every DOM node is built strictly via `document.createElement`, `textContent`, `model.Visible` sanitization, and literal class names — zero `innerHTML`, zero `setAttribute`, zero request-derived `<a href>`, preserving [`browser-trust-boundary.md` §5](approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering) T7–T8 and all static guards in [`internal/approvalqueue/web/web_test.go`](../../internal/approvalqueue/web/web_test.go).
- **Mutation slice (reusing `POST /api/decision`, behind the T14–T21 mutation gate):** Interactive browser Approve/Deny controls wire into the shared `POST /api/decision` route ([`internal/approvalqueue/server/decision.go`](../../internal/approvalqueue/server/decision.go)) and `decider.Runner` ([`internal/approvalqueue/decider/decider.go`](../../internal/approvalqueue/decider/decider.go)) — adding **zero new POST routes** — only once [`browser-trust-boundary.md` §7](approval-experience/browser-trust-boundary.md#7-test-plan)'s mutation gate (T14–T21, including real-jail T21) passes under [`BT-D1`](approval-experience/browser-trust-boundary.md#BT-D1) (one click in the authenticated tab, no per-Allow WebAuthn).
- **Revision-bound dispatch on `POST /api/decision`:**
  - Accepts `action: "approve-execute"` (valid only for `pending` `queued_mcp_action` under `core` authority; `"allow-once"` is refused for `queued_mcp_action` and `"approve-execute"` is refused for `host_grant`) or `action: "deny"` (with optional `note <= 500` runes, valid for both `core` and `deny-only`).
  - Enforces the exact [`browser-trust-boundary.md` §5](approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering) and [§6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) request contract implemented in [`internal/approvalqueue/server/server.go`](../../internal/approvalqueue/server/server.go): `Authorization: Bearer <token>`, exact `Host`, required exact `Origin` on every `POST`, `Sec-Fetch-Site` `same-origin` **when present** (an absent header is admitted, as on every `/api/` route), `form-action 'none'` CSP (submitted via `fetch`), single-use `nonce`, and `view_digest` staleness check (which binds `revision` and `arguments_digest`, returning HTTP `409 Conflict` with the fresh view on drift).
  - After step-4 revalidation succeeds, the server extracts `(Revision, ArgumentsDigest)` from the verified `yolo approve --json` snapshot and invokes `yolo approve <id> --revision=<N> --digest=<sha256>` (for `approve-execute`) or `yolo approve <id> --deny [--note=<text>]` (for `deny`) via `decider.Runner` with `YOLO_REQUEST_ID` cleared and `DefaultTimeout = 30s` (bounding the `25s` upstream execution timeout). Exit codes map faithfully with zero retries, and SSE reflects `executing -> executed | failed | outcome_unknown` live.

---

## 7. Bounds, degenerate inputs, existing state, and forbidden behavior

### Defaults and hard limits

| Parameter | Default / limit | On violation |
| :--- | :--- | :--- |
| Pending action TTL (`ttl_seconds`) | Default `24h`; allowed range `[60s, 72h]` | `400` if negative, non-integer, `< 60s`, or `> 72h` (naming the `[60s, 72h]` range); `0` or omitted uses `24h` |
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

- **Empty, absent, or invalid `arguments`:** Empty or absent `arguments` normalize to `{}` before canonicalization and digesting. Non-object JSON (`[]`, `"text"`, `123`, `null`), duplicate object keys, malformed or non-finite numbers, and numbers with base-10 order of magnitude `|p| > 1000` are rejected with `400 Bad Request` before filing or editing.
- **Duplicate submissions:** Two identical `submit` calls create two distinct `r-` request IDs (never silently deduplicated, so intentional repeated writes are not lost; the agent can withdraw duplicates).
- **Concurrent approve + approve (CLI vs. browser):** Serialized by `broker/mcp-queue/.lock`; first caller claims `pending -> executing`, loser receives `ErrAlreadyDecided` (exit `3`), and upstream executes at most once.
- **Concurrent edit + approve:** Serialized by `.lock`. If edit commits first, approve's `(expectedRevision, expectedDigest)` mismatches and refuses with `ErrRevisionChanged` (exit `3`) without executing. If approve claims first, edit sees `State == "executing"` and receives `409 Conflict`.
- **Existing store records:** Pre-existing `brokerstore` records (`Kind == ""` or `elicitation_*`) decode and behave identically without migration.

### Forbidden behavior

- Never mint a `brokerstore.Grant` when approving a queued MCP action.
- Never execute an approved queued action without verifying `expectedRevision` and `expectedDigest` inside `broker/mcp-queue/.lock`.
- Never decode, round, or re-serialize `MCPAction.Arguments` numbers through binary floating point (`float64` or JavaScript `Number`) between filing, digesting, approval display, and upstream `tools/call` transmission.
- Never automatically retry an `executing` action after a post-send timeout, EOF, or executor crash.
- Never allow submitting or executing a queued action for a server not granted to the caller's workspace or a tool whose current effective tool-filter verdict across all policy layers (user, pack, and workspace) is `deny`.
- Never extend `ExpiresAt` when an agent edits a pending action.
- Never persist or return host OAuth tokens, bearer secrets, or upstream auth headers in `Request` or `ActionOutcome`.
- Never introduce vendor or service names into yolo core packages.

---

## 8. What done looks like

An operator verifies the shipped system end to end against a local synthetic Streamable HTTP MCP server:

1. **Non-blocking fire-and-queue:** Submitting an outbound MCP tool call from inside a jail returns `{ id: "r-...", status: "queued", revision: 1, expires_at }` immediately without blocking, and the item appears in `yolo approve` and `yolo approve --web` under a distinct queued-action section.
2. **Multi-hour persistence and direct host execution:** Approving the queued action hours later (using an injected clock in tests, with zero in-jail polling) executes the exact `tools/call` once directly from the host with host-injected auth and prints the execution outcome without creating any `brokerstore.Grant`.
3. **Stored result pickup:** The agent later queries `yolo mcp-queue result <id>` and receives the stored upstream response payload (or structured error / human denial note), while a jail in another workspace receives `404`.
4. **Anti-TOCTOU edit, withdraw, and lossless numeric pinning:** Editing a pending action advances `revision` (`1 -> 2`) and `arguments_digest`; any approval attempt pinned to revision `1` (whether via CLI or browser `view_digest`) fails with `409` / exit `3` without calling upstream, and withdrawing a pending action removes it from the queue and prevents later execution. Filing two actions with distinct large integers above `2^53` (such as `{"id": 9007199254740992}` and `{"id": 9007199254740993}`) yields distinct `arguments_digest` values, displays the exact unrounded integer in both `yolo approve` and `yolo approve --web`, and transmits the exact canonical `MCPAction.Arguments` bytes verbatim upstream; payloads with duplicate keys or unsupported exponents (`|p| > 1000`) fail with `400` before filing or editing.
5. **Post-filing effective-policy `deny` enforcement:** Filing a valid queued action and then adding a workspace-level `deny` rule for that tool before approval causes claim-time policy re-evaluation to refuse (`ErrRefusedByPolicy`, exit `5`) without executing upstream.
6. **Vendor-neutral core:** Searching every new and modified core package finds zero vendor or service names.

---

## 9. Decision Ledger

The `QMA-D1`–`QMA-D10` rows below are designer decisions grounded in the saved idea words and yolo-jail's standing rulings (reversible by the owner); [`OQ-QMA1`](#OQ-QMA1) and [`OQ-QMA2`](#OQ-QMA2) are settled owner rulings.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="QMA-D1"></a>`QMA-D1` | *Designer decision (reversible by the owner).* Keep yolo core 100% vendor-neutral with zero vendor or service names across `brokerstore`, `mcpqueue`, `mcpproxy`, `approvalqueue`, `approvalnotify`, and `internal/cli`. | 2026-12-16 | [§1](#1-problem-terms-and-non-goals) | No |
| <a id="QMA-D2"></a>`QMA-D2` | *Designer decision (reversible by the owner).* Separate pure queued-action validation, canonical hashing, state-machine guards, and outcome truncation (`internal/mcpqueue/model`) from effectful store locking, credential lookup, and Streamable HTTP execution (`internal/brokerstore`, `internal/mcpqueue/exec`). | 2026-12-16 | [§2](#2-architecture-and-trust-boundaries) | No |
| <a id="QMA-D3"></a>`QMA-D3` | *Designer decision (reversible by the owner).* Store queued MCP actions in a core-owned `mcp-queue` source under `paths.BrokerSourceDir("mcp-queue")` using additive `schema: 1` `brokerstore.Request` fields (`kind: "queued_mcp_action"`, `MCPAction`, `ActionOutcome`), never minting a `brokerstore.Grant`, and degrading to `unknown` (`deny-only`) if user config cannot be resolved. | 2026-12-16 | [§3](#3-store-model-state-machine-and-revision-pinned-anti-toctou) | No |
| <a id="QMA-D4"></a>`QMA-D4` | *Designer decision (reversible by the owner).* Close the mutable-payload anti-TOCTOU window structurally by canonicalizing `arguments` losslessly in exact base-10 decimal form (never via `float64` / JS `Number`, rejecting duplicate keys and `|p| > 1000` with `400`), binding `revision` and `arguments_digest` in both browser `view_digest` and `yolo approve --revision=<N> --digest=<sha256>` verified inside `broker/mcp-queue/.lock` before `pending -> executing`, displaying and transmitting the exact stored canonical bytes verbatim upstream, and advancing `revision` on agent edits without extending `ExpiresAt`. | 2026-12-16 | [§1](#1-problem-terms-and-non-goals), [§3](#3-store-model-state-machine-and-revision-pinned-anti-toctou), [§4](#4-host-side-execution-and-result-retention) | No |
| <a id="QMA-D5"></a>`QMA-D5` | *Designer decision (reversible by the owner).* Execute approved queued actions directly on the host via a fresh short-lived Streamable HTTP MCP session (omitting `capabilities.elicitation` to avoid chained prompts), releasing `.lock` during network I/O and recording `outcome_unknown` without auto-retry on ambiguous post-send failures or dead executor leases (`ExecutionLease = 2m`). | 2026-12-16 | [§4](#4-host-side-execution-and-result-retention) | No |
| <a id="QMA-D6"></a>`QMA-D6` | *Designer decision (reversible by the owner).* Enforce explicit default bounds with units: `24h` default TTL (`[60s, 72h]`), `32` pending actions and `20/min` (burst `8`) per workspace, `64 KiB` max arguments, `64` max edits, `25s` default execution timeout (`60s` CLI max), `256 KiB` bounded outcome with UTF-8 truncation marker, and `7d` terminal outcome retention. | 2026-12-16 | [§4](#4-host-side-execution-and-result-retention), [§7](#7-bounds-degenerate-inputs-existing-state-and-forbidden-behavior) | No |
| <a id="QMA-D7"></a>`QMA-D7` | *Designer decision (reversible by the owner).* Expose workspace-scoped agent queue management (`submit`, `list`, `status`/`result`, `edit`, `withdraw`) through `yolo internal daemon mcp-queue-broker` over cert-pinned loopback-TLS (`internal/svcendpoint` + `internal/launchservice`) with host-asserted `ConnectionIdentity` and an in-jail `yolo mcp-queue` CLI client. | 2026-12-16 | [§5](#5-in-jail-submission-edit-withdraw-and-result-pickup) | No |
| <a id="QMA-D8"></a>`QMA-D8` | *Designer decision (reversible by the owner).* Keep payload editing agent-side only in v1 (humans approve exact revisions or deny with an optional `<= 500`-rune note) and keep result pickup pull-based over the doorway while emitting `brokerstore` watch events for future watcher integration. | 2026-12-16 | [§1](#1-problem-terms-and-non-goals), [§6](#6-approval-surfaces-cli-desktop-notifications-and-browser-queue) | No |
| <a id="QMA-D9"></a>`QMA-D9` | *Designer decision (reversible by the owner).* Order the `queue` tool-filter verdict as `deny > queue > ask > allow` inside [`external-tool-filtering.md` §4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7)'s four-step resolution and tie-breaking, counting an effective `queue` rule as explicit config in strict mode; `internal/mcpproxy` auto-queues only `queue`-ruled tools while `yolo mcp-queue submit` accepts `queue`, `ask`, or `allow` tools and refuses `deny`, and approval-time claim re-evaluates the current effective verdict across all policy layers (`U`, `P`, `W`, ceiling), refusing if a workspace-level or higher-layer `deny` took effect after filing. | 2026-12-23 | [§4](#4-host-side-execution-and-result-retention), [§5](#5-in-jail-submission-edit-withdraw-and-result-pickup) | No |
| <a id="QMA-D10"></a>`QMA-D10` | *Designer decision (reversible by the owner).* Align browser queued-action support with [`GME-D11`](generic-mcp-elicitation.md#GME-D11) and [`BT-D1`](approval-experience/browser-trust-boundary.md#BT-D1): separate read-only card projection/rendering (passing `web_test.go` static guards with terminal `--revision`/`--digest` command) from interactive mutation; reuse the shared `POST /api/decision` route (zero new POST routes) with `action: "approve-execute"` (disjoint from `host_grant`'s `"allow-once"`) or `"deny"`, enforcing exact `Host`, required exact `Origin`, `Sec-Fetch-Site` `same-origin` when present, `nonce`, and `view_digest`, and dispatching `yolo approve <id> --revision=<N> --digest=<sha256>` from the revalidated snapshot once T14–T21 pass. | 2026-12-23 | [§6](#6-approval-surfaces-cli-desktop-notifications-and-browser-queue) | No |
| <a id="OQ-QMA1"></a>[`OQ-QMA1`](#OQ-QMA1) | **Owner ruling (Option A):** Host policy queueing (`queue` verdict in `internal/mcpproxy` returning `{ status: "queued", request_id, revision, arguments_digest, expires_at }`) plus one generic queue control surface (`yolo mcp-queue` doorway/CLI) for explicit submission, status, result pickup, edits, and withdrawals. | 2026-12-18 | [§5](#5-in-jail-submission-edit-withdraw-and-result-pickup) | No |
| <a id="OQ-QMA2"></a>[`OQ-QMA2`](#OQ-QMA2) | **Owner ruling (Option A):** Pending queued MCP actions survive originating jail exit as workspace-owned records until TTL expiry, re-checking workspace server authorization on the host at approval time and retaining terminal outcomes for 7 days for any later jail in that workspace. | 2026-12-18 | [§5](#5-in-jail-submission-edit-withdraw-and-result-pickup) | No |

---

## 10. Queue hand-off

### Route deferred MCP action rulings into build items

Agents inside a jail currently have no way to submit an outbound remote tool write for multi-hour human review without blocking or losing the action when they move on. The owner has ruled on both product and lifecycle questions — host policy queueing alongside one generic queue control surface ([`OQ-QMA1`](#OQ-QMA1)) and workspace-owned survival across originating jail exit ([`OQ-QMA2`](#OQ-QMA2)) — and those rulings plus designer decisions [`QMA-D1`](#QMA-D1)–[`QMA-D10`](#QMA-D10) are compacted into this specification. What remains is authoring a companion implementation plan with concrete, ordered build items and updating the roadmap entry to link it.

**Outcomes:**

- Confirm the owner's two rulings are compacted into the settled deferred queued MCP actions design and that it is marked ready to plan (done in the body and ledger as of 2026-12-18, reconciled against current dependencies on 2026-12-23).
- Author a companion implementation plan with ordered build items covering the approval store state machine, host executor, loopback doorway and in-jail command, approval surfaces, and anti-TOCTOU tests.
- Update the roadmap entry to point at the settled design and its companion build plan.

**Agent Details:**

- **Ref:** [this design](#deferred-asynchronous-queued-mcp-actions-fire-and-queue-host-execution-stored-results-and-revision-pinned-edits) ([OQ-QMA1](#OQ-QMA1), [OQ-QMA2](#OQ-QMA2), [`QMA-D1`](#QMA-D1)–[`QMA-D10`](#QMA-D10)), [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md), [`approval-experience/browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md), [`external-tool-filtering.md`](external-tool-filtering.md), and [`item-idea-bce306e714.txt`](../intake/item-idea-bce306e714.txt).
- **Where:** `docs/design/deferred-queued-mcp-actions.md`, `docs/design/deferred-queued-mcp-actions-plan.md`, `docs/plans/roadmap.md`.
- **Verify:**

```bash
uvx vantage-check check --strict docs/design/deferred-queued-mcp-actions.md docs/design/deferred-queued-mcp-actions-plan.md docs/plans/roadmap.md
uvx vantage-check index
```

<!-- tillr: item id="item-design-deferred-queued-mcp-actions" seat="design" paths="docs/design/deferred-queued-mcp-actions.md,docs/design/deferred-queued-mcp-actions-plan.md,docs/plans/roadmap.md" from="item-idea-bce306e714" prose="2" -->

- **c1:** Compact the owner's rulings on [OQ-QMA1](#OQ-QMA1) and [OQ-QMA2](#OQ-QMA2) into the normative body and [Decision Ledger](#9-decision-ledger) of [`deferred-queued-mcp-actions.md`](deferred-queued-mcp-actions.md), remove the answered question scaffolds, and set frontmatter `status: accepted` and `stage: DECIDED`.
- **c2:** Author the new companion implementation plan beside this design (named in the directive fence above) with ordered build items covering the `mcp-queue` store state machine and anti-TOCTOU revision pinning, direct host Streamable HTTP execution and bounded outcome retention, loopback-TLS doorway and `yolo mcp-queue` CLI, approval CLI/notification/browser UI integration, and call-site/vendor-neutrality tests.
- **c3:** Update [`roadmap.md`](../plans/roadmap.md) so the deferred queued MCP actions entry links the settled design and companion plan, and verify `uvx vantage-check --strict` passes with zero errors and zero open questions remaining on the design.
