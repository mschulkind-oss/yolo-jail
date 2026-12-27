---
title: "Generic MCP Form and URL Elicitation Across Host Approvals and MCP Proxies"
date: 2026-12-09
status: accepted
stage: DECIDED
next: "Build item-gme-broker-schema, then item-gme-browser-ui, item-gme-mcp-proxy, and item-gme-client-doorway"
tags: [design, mcp, approvals, broker, elicitation, browser, proxy]
summary: "Extend yolo's host approval broker, CLI, notifications, and browser UI with constrained typed-form and URL elicitation under strict trust-boundary framing, and pair it with a generic host-side MCP proxy for server-initiated elicitation/create plus an opt-in doorway for in-jail clients."
vantage:
  status-chip: true
---

# Generic MCP Form and URL Elicitation Across Host Approvals and MCP Proxies

**Status:** 2026-12-09. Nothing built. Drafted from saved idea words ([`item-idea-5223bdbc7c.txt`](../intake/item-idea-5223bdbc7c.txt)); zero open questions remain under the standing rules.

> **In short.** Extend yolo's existing host approval queue with constrained typed forms and URL handoffs under strict trust-boundary framing, then let a generic host-side MCP proxy answer server-initiated `elicitation/create` requests directly on the host — outside the jail's reach — alongside an opt-in doorway for in-jail clients.

**Why it matters.** Today yolo's approval queue only handles binary host capability grants (`allow` / `deny`), and MCP elicitation inside a jail either fails on agents that do not implement it or lets an in-jail agent observe, spoof, or auto-accept write confirmations.

**The shape.** Layer 1 adds schema-validated form and URL elicitation to `internal/brokerstore`, `yolo approve`, desktop notifications, and `internal/approvalqueue`; Layer 2 adds a host-side Streamable HTTP/SSE MCP proxy (`internal/mcpproxy`) and an opt-in in-jail elicitation doorway (`internal/elicitbroker`).

**Cost.** Adds a constrained JSON Schema validator, new interactive form controls in the CLI and browser UI, and a JSON-RPC mediation layer on the host; zero vendor or service names enter yolo core.

**Start at [§2](#2-architecture-and-trust-boundaries)** — the two-layer split and trust model. The rest falls out of it.

**Needs your ruling:** None.

**Reads with:** [`approval-experience/README.md`](approval-experience/README.md) (umbrella approval UI and broker rules), [`approval-experience/browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md) (loopback-safe token auth, `textContent`-only rendering, and browser mutation gate), [`loophole-protocol.md`](../reference/loophole-protocol.md) (cert-pinned loopback-TLS and host-asserted identity), and [`host-notch-services.md`](../reference/host-notch-services.md) (launch-owned doorway lifecycle).

---

## 1. Problem and motivation

The [Model Context Protocol (MCP) Elicitation specification](https://modelcontextprotocol.io/specification/2025-11-25/client/elicitation) lets an MCP server pause a tool call and ask the human for structured input (`mode: "form"` with a flat JSON Schema) or an out-of-band browser action (`mode: "url"`). Two gaps block safe use of elicitation inside yolo jails:

1. **Agents inside a jail are inconsistent and untrusted.** Some coding agents (Pi, Claude Code, Codex, Copilot) do not implement MCP elicitation at all, and every agent inside a jail sits *inside* the confinement boundary. If an upstream MCP server sends a write-confirmation `elicitation/create` request into the jail, a prompt-injected or misbehaving agent could auto-accept it, rewrite the prompt text, or forge a human response.
2. **Host approvals are currently binary.** Yolo already has a host-side approval pipeline — `internal/brokerstore`, `yolo approve`, Linux/macOS desktop notifications (`internal/approvalnotify`), and the loopback-hardened browser approval queue (`internal/approvalqueue`) — but every request is a binary host capability grant (`once`, `for`, `deny`). There is no way to collect typed form values or hand off an `https://` URL, nor any structural boundary separating an untrusted external prompt from a yolo host capability grant.

This design closes both gaps with two generic, composable layers and zero vendor or service names anywhere in yolo core ([GME-D10](#GME-D10)).

---

## 2. Architecture and trust boundaries

```text
                        IN-JAIL (UNTRUSTED)                      HOST TRUST BOUNDARY
  ┌──────────────────────────────────────────────┐     ┌───────────────────────────────────────────┐
  │ Coding Agent (Pi / Claude / Codex / Copilot) │     │                                           │
  │                                              │     │  Layer 2a: Host MCP Proxy                 │
  │   MCP Streamable HTTP / SSE ─────────────────┼────►│  (internal/mcpproxy + httpauthproxy)      │
  │                                              │     │    • injects capabilities.elicitation     │
  │                                              │     │    • intercepts server elicitation/create │
  │                                              │     │    • NEVER forwards elicitation to jail   │
  │                                              │     │    • POSTs human answer directly upstream │
  │                                              │     │                    │                      │
  │   In-jail client (e.g. Pi extension)         │     │  Layer 2b: Elicitation Doorway (opt-in)   │
  │   cert-pinned loopback-TLS + 256-bit token ──┼────►│  (internal/elicitbroker + svcendpoint)    │
  │                                              │     │    • provenance = "jail_client"           │
  │                                              │     │    • concurrency cap + rate limit         │
  └──────────────────────────────────────────────┘     │    • returns {action, content} to caller  │
                                                       │                    │                      │
                                                       │                    ▼                      │
                                                       │  Layer 1: Host Approval Broker            │
                                                       │  (internal/brokerstore)                   │
                                                       │    • kind: host_grant | elicitation_form  │
                                                       │            | elicitation_url              │
                                                       │    • constrained schema & URL validation  │
                                                       │    • single-writer lock & expiry          │
                                                       │           │              │                │
                                                       │           ▼              ▼                │
                                                       │   yolo approve    approvalnotify /        │
                                                       │   (CLI prompts)   approvalqueue (browser) │
                                                       └───────────────────────────────────────────┘
```

### Three distinct trust classes

Every record in `internal/brokerstore` carries a host-asserted **request kind** and **provenance** set exclusively by the host-side filing component — never decoded from jail input ([GME-D2](#GME-D2)):

| Kind | Provenance | Who authored the prompt | Where the human's answer goes | Grants a yolo host capability? |
| :--- | :--- | :--- | :--- | :--- |
| `host_grant` | `broker` (default for legacy records) | Yolo host classifier | Host broker grant store | **Yes** |
| `elicitation_form` | `mcp_proxy` | Host-configured upstream MCP server | Directly to upstream MCP server (never to the jail) | **No** |
| `elicitation_form` | `jail_client` | Untrusted process inside the jail | Returned to the in-jail caller | **No** |
| `elicitation_url` | `mcp_proxy` | Host-configured upstream MCP server | `{ action }` to upstream server; URL opened on host only | **No** |
| `elicitation_url` | `jail_client` (disabled by default) | Untrusted process inside the jail | `{ action }` to in-jail caller; URL opened on host only | **No** |

**Core invariant:** No elicitation answer ever creates a `brokerstore.Grant` or authorizes a host capability. Elicitation requests and host capability grants are structurally and visually disjoint across every surface (`yolo approve`, desktop notifications, and the browser approval UI).

---

## 3. Layer 1: Approval broker typed-form and URL elicitation

### 3.1 Constrained `form_schema` grammar and secret prohibition

A pure validator (`ValidateFormSchema`) checks every incoming `form_schema` before any request is persisted ([GME-D1](#GME-D1), [GME-D3](#GME-D3)).

**Allowed schema shape** (matching the MCP flat-object elicitation subset):

- Top level MUST be `type: "object"` with a non-empty `properties` map and optional `required` array of property names (every name in `required` MUST exist in `properties`).
- `additionalProperties` MUST be absent or `false`; `additionalProperties: true` is rejected.
- Each property MUST be a primitive or flat enum:
  - `type: "string"`: optional `title`, `description`, `default`, `minLength`, `maxLength`, `format` in `{ "email", "uri", "date", "date-time" }`, or `enum` (array of unique non-empty strings) with optional parallel `enumNames` (same length) or `oneOf` containing only `{ const: string, title: string }` entries.
  - `type: "number"` or `type: "integer"`: optional `title`, `description`, `default`, `minimum`, `maximum`.
  - `type: "boolean"`: optional `title`, `description`, `default`.
  - `type: "array"` (multi-select enum only): `items` MUST be `{ type: "string", enum: [...] }` (or `anyOf` of `{ const, title }`) with optional `minItems`, `maxItems`, `default`.

**Rejected schema constructs (fail closed):**

- Nested `object` properties, arbitrary arrays, `$ref`, `$defs`, `patternProperties`, `allOf`, `not`, `if`/`then`/`else`, or `oneOf`/`anyOf` outside string enum label lists.
- **Secret-bearing fields ([GME-D3](#GME-D3)):** Any property with `format: "password"`, `writeOnly: true`, or `x-sensitive: true` is rejected outright with a clear validation error naming URL mode or host-side auth as the replacement. The UI MUST NEVER render `<input type="password">` for form-mode elicitation; rendering a masked password field would invite users to type secrets into a channel whose values return to the requesting server or jail.

**Hard bounds (defaults, not user-tunable):**

| Bound | Limit | On violation |
| :--- | :--- | :--- |
| Serialized `form_schema` size | `64 KiB` | Reject before filing |
| Property count | `1` to `32` fields | Reject (0 fields or >32 fields) |
| Property key length | `1` to `64` UTF-8 bytes (`^[a-zA-Z0-9_.-]+$`) | Reject |
| Prompt `message` length | `1` to `4096` UTF-8 bytes | Reject |
| Enum option count per field | `1` to `64` options | Reject |
| Submitted string field value | `<= 4096` UTF-8 bytes | Reject on submit |
| Total serialized `content` size | `<= 64 KiB` | Reject on submit |

**Degenerate inputs:** An empty `properties` object, a `required` field missing from `properties`, `minLength > maxLength`, `minimum > maximum`, a `default` that violates its own field constraints, or `enumNames` whose length differs from `enum` are all rejected by the pure validator before any store write.

### 3.2 URL-mode handoff validation

A URL-mode elicitation carries `url` (required) and `elicitation_id` (optional opaque server correlation ID, `<= 128` ASCII printable bytes).

- Pure validator `ValidateElicitationURL` parses `url` strictly: scheme MUST be `https`, host MUST be non-empty, userinfo (`user:pass@`) is rejected, control/whitespace characters are rejected, and total length MUST be `<= 2048` bytes.
- `http:`, `javascript:`, `data:`, `file:`, `blob:`, and relative URLs are unconditionally rejected.
- URL-mode responses NEVER carry `content`; they return only `{ action: "accept" | "decline" | "cancel" }`.

### 3.3 Store model, result envelope, and state machine

`internal/brokerstore` remains the single writer for request records under its existing file lock (`internal/brokerlock`). Additive, backward-compatible fields on `brokerstore.Request` ([GME-D2](#GME-D2)):

- `Kind`: `""` (treated as `"host_grant"` for all pre-existing schema-1 records), `"elicitation_form"`, or `"elicitation_url"`.
- `Provenance`: `""` (legacy `"broker"`), `"mcp_proxy"`, or `"jail_client"`.
- `OriginLabel`: host-asserted caller label (e.g., configured MCP server name for `mcp_proxy`, or `"in-jail client"` for `jail_client`), never free-form jail text.
- `ElicitMessage`: the caller's prompt text (treated as untrusted data; rendered via `Visible` sanitization).
- `FormSchema`: raw canonical JSON of the validated schema (present only for `elicitation_form`).
- `ElicitURL`: validated `https://` URL (present only for `elicitation_url`).
- `ElicitID`: optional correlation ID.
- `ElicitResult`: pointer to `{ Action string, Content map[string]any }` populated atomically when decided.

**Result envelope and state transitions:**

- Valid actions: `"accept"`, `"decline"`, `"cancel"`.
- For `"accept"` on `elicitation_form`, `Content` MUST be present and MUST pass pure `ValidateFormContent(schema, content)` (exact type checks, required fields present, no unknown keys, bounds enforced). On failure, the store rejects the decision and leaves the request `pending` so the human can fix the input.
- For `"accept"` on `elicitation_url`, `Content` MUST be nil/omitted.
- For `"decline"` and `"cancel"`, `Content` MUST be nil/omitted.
- **Caller cancellation:** If the waiting caller cancels (upstream `notifications/cancelled`, HTTP disconnect, or `DELETE /v1/elicit/<id>`), the host caller calls `store.CancelElicitation(id, ReasonCallerCancelled)`. If the request is still `pending`, it transitions atomically to `canceled` and wakes any watchers/notifiers so stale prompts disappear. If already decided, cancellation is a no-op.
- **Expiry:** Elicitation requests default to a `5m` pending TTL (shorter than `PendingLife = 1h` for host grants, because an upstream MCP tool call or client waits synchronously; configurable by caller up to `PendingLife`, never exceeding `1h`). Expired elicitations resolve as `{ action: "cancel" }` to the caller.
- **Concurrency:** First decision wins under the store lock. A concurrent CLI and browser submission returns `ErrAlreadyDecided` (exit code 3) to the loser, matching `browser-trust-boundary.md` T14.
- **Existing state:** Pre-existing `brokerstore` files and `approvalqueue` schema-1 consumers continue working unchanged; absent `kind` decodes as `host_grant`.

### 3.4 Surface rendering and trust-boundary framing

#### `yolo approve` CLI

- List output (`yolo approve` / `yolo approve --json`) groups or clearly tags elicitation requests separately from host capability grants (e.g., `[EXTERNAL PROMPT · mcp:<server>]` or `[IN-JAIL PROMPT · <workspace>]` vs. `[HOST GRANT]`).
- Answering an elicitation (`yolo approve <id>`):
  - Prints a non-suppressible provenance header stating who asked, that no yolo host capability is being granted, and (for form mode) *"Do not enter passwords, tokens, or secrets — values return to the requester."*
  - For `elicitation_form`, walks each field in deterministic order (sorted by key or schema order) with simple interactive prompts (default value shown, enum choices numbered, boolean `[y/N]`, numeric/string validation with re-prompt on error), followed by a summary confirmation (`accept` / `decline` / `cancel`). Also supports non-interactive flags `--accept-json '<json>'`, `--decline`, `--cancel` for scripting and tests.
  - For `elicitation_url`, prints the parsed `https://` origin and full URL as plain text (sanitized via `Visible`), offers `[o]pen in browser / [a]ccept / [d]ecline / [c]ancel`, and invokes `systemOpen` only on explicit `o`.

#### Desktop notifications (`internal/approvalnotify`)

- Elicitation notifications use a distinct summary prefix (`External prompt (<origin>)` or `In-jail prompt (<workspace>)`) rather than `Approval request`, and offer `Open in approval UI` / `Decline` (never one-click `Accept` on a form or URL prompt, because the human must inspect the fields or URL first).

#### Browser approval UI (`internal/approvalqueue`)

Browser support follows the same two-slice posture as [`browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md#1-scope-and-verdict) and [`approval-experience/README.md` §5.2](approval-experience/README.md#52-read-only-first-mutation-only-behind-a-tested-host-user-boundary) ([GME-D11](#GME-D11)):

- **Strict visual and structural separation:** Pending and history cards render in distinct containers with distinct badges and borders (`Host Capability Grant` vs. `External MCP Prompt` vs. `In-Jail Client Prompt`), with the untrusted prompt message clearly labeled as caller-supplied text and a persistent warning banner on form cards forbidding secrets.
- **Real HTML form controls, zero unsafe DOM:** Built purely with `document.createElement` and `textContent` (all labels, descriptions, enum titles, and messages sanitized via `model.Visible` — zero `innerHTML`, zero inline scripts, zero `setAttribute`, literal class names only, preserving [`browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md#7-test-plan) T7 and T8 and `internal/approvalqueue/web/web_test.go`):
  - `string` → `<input type="text">` (or `<select>` for `enum` / `oneOf`), never `<input type="password">`.
  - `number` / `integer` → `<input type="number">` with `min`/`max` and `step="1"` for integers.
  - `boolean` → `<input type="checkbox">`.
  - multi-select `array` → `<fieldset>` of `<input type="checkbox">` options.
- **Read-only slice (current queue posture — `item-gme-browser-ui`):** While `internal/approvalqueue` remains strictly read-only ([`browser-trust-boundary.md` §8](approval-experience/browser-trust-boundary.md#8-the-read-only-slice-requirements), pinned by `TestNoMutationRouteExistsAndNoCookieIsEverSet` in `internal/approvalqueue/server/server_test.go`), elicitation adds **zero** mutation or host-action POST routes (no `POST /api/elicit`, no `POST /api/elicit-open`, and no subprocess dispatch to `yolo approve <id>`). Form controls render disabled/read-only to preview the schema fields, URL-mode cards render the parsed `https://` **origin** badge and full **URL** as plain selectable `textContent` with a pure client-side **Copy URL** button (clipboard write, zero `<a href>`), and each pending elicitation card displays the exact terminal command (`yolo approve <id>`) for answering.
- **Mutation slice (deferred behind the browser mutation gate — [GME-D4](#GME-D4), [GME-D11](#GME-D11)):** Neither `POST /api/elicit` nor `POST /api/elicit-open` is exempt from [`browser-trust-boundary.md` §1](approval-experience/browser-trust-boundary.md#1-scope-and-verdict)'s mutation gate: `POST /api/elicit` submits a decision through `yolo approve` whose answer returns to an upstream MCP server or in-jail client (the write-confirmation boundary in [§2](#2-architecture-and-trust-boundaries)), and `POST /api/elicit-open` invokes host-side `systemOpen`. Both routes and their interactive submit/open buttons wait until the browser queue's shared mutation infrastructure (`POST /api/decision`, `view_digest`, single-use `nonce`, subprocess dispatch, and mutation gate tests T14–T21 under [BT-D1](approval-experience/browser-trust-boundary.md#BT-D1), scheduled in [`browser-trust-boundary-plan.md`](approval-experience/browser-trust-boundary-plan.md#task-bt5-decision-backend--view-digest-nonces-post-apidecision-and-unit-tests-t14t20) `bt5`–`bt7` and [`README-plan.md`](approval-experience/README-plan.md#task-2-browser-mutation-backend-post-apidecision-and-unitreal-store-gate-tests-t14t20) Tasks 2–5) is built and verified. When that mutation follow-up lands:
  - **URL-mode host open (`POST /api/elicit-open`):** Preserves [`browser-trust-boundary.md` §5](approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering)'s zero-request-derived-links invariant (T8) by adding an explicit **Open URL on Host** button posting `{ id, view_digest }` to `POST /api/elicit-open`, which enforces the same Bearer, exact `Host`, required exact `Origin`, `Sec-Fetch-Site`-`same-origin`-when-present, and `view_digest` contract as `POST /api/elicit`, re-validates `https://` on the host server, and invokes `systemOpen` with zero request-derived `href` attributes ever entering the DOM.
  - **Submission route (`POST /api/elicit`):** Uses the exact same defense-in-depth contract as `POST /api/decision` in [`approval-experience/browser-trust-boundary.md` §6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) under [BT-D1](approval-experience/browser-trust-boundary.md#BT-D1) (one click in the authenticated tab) — `Authorization: Bearer <token>`, exact `Host`, `Origin` exact and required on every `POST`, `Sec-Fetch-Site` `same-origin` when present (an absent header is admitted, as on every data route per [§5](approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering)), `form-action 'none'` CSP (submitted via `fetch`, never native form POST), `view_digest` staleness check (409 on drift), idempotency `nonce`, `yolo approve` host subprocess dispatch with `YOLO_REQUEST_ID` cleared, and T14–T21 gate coverage (extending T21's real-jail forged-header 401 check to `/api/elicit` and `/api/elicit-open`).

---

## 4. Layer 2a: Host-side MCP proxy `elicitation/create` mediation

### 4.1 Transport and composition

A new generic package `internal/mcpproxy` mediates remote **MCP Streamable HTTP** (POST JSON-RPC + `text/event-stream` SSE responses and server-initiated streams) on the host, composing cleanly with `internal/httpauthproxy` (auth injection and route/method ceilings) and with per-workspace grants / tool filtering as those land ([GME-D5](#GME-D5)).

- Pure protocol layer (`internal/mcpproxy/proto`): parses JSON-RPC 2.0 envelopes, rewrites `initialize` capabilities, identifies server-initiated `elicitation/create` requests and `notifications/cancelled`, validates params, and constructs JSON-RPC responses. Zero I/O.
- Effectful proxy shell (`internal/mcpproxy/proxy`): proxies HTTP/SSE streams between the jail-facing endpoint and the upstream MCP server, tracks active `Mcp-Session-Id` headers and in-flight elicitation request IDs, files requests into `internal/brokerstore`, and POSTs human responses directly upstream.

### 4.2 Handshake and interception flow

1. **`initialize` capability advertisement ([GME-D6](#GME-D6)):** When the in-jail agent sends `initialize`, the host proxy merges `capabilities.elicitation.form: {}` (and `capabilities.elicitation.url: {}` when URL mode is enabled for that server; default enabled for `mcp_proxy`) into `params.capabilities` before forwarding upstream — regardless of whether the in-jail agent natively advertised elicitation.
2. **Server-initiated `elicitation/create` interception ([GME-D7](#GME-D7)):**
   - When the upstream MCP server emits a JSON-RPC request with `method: "elicitation/create"` on an SSE response stream or standalone SSE GET stream, the host proxy **intercepts and removes it from the stream** — the frame is **NEVER forwarded to the in-jail agent**.
   - The proxy runs pure validation on `params` (`mode`, `message`, `requestedSchema` or `url`). If invalid, oversized, or secret-bearing (`format: "password"` / `writeOnly: true`), the proxy immediately POSTs a JSON-RPC error (`-32602 Invalid params`) back to the upstream server without disturbing the human.
   - If valid, the proxy files an elicitation request in `internal/brokerstore` with `Provenance: "mcp_proxy"`, `OriginLabel: <configured-server-name>`, and the host-asserted `Jail`, `Workspace`, and `Launch` identity from `internal/svcendpoint`.
   - The proxy blocks waiting for the store decision (or `notifications/cancelled` from upstream, or stream/context cancellation, or the 5-minute TTL).
   - On human decision, the proxy re-validates `content` against `requestedSchema` (defense in depth) and POSTs the JSON-RPC result `{ jsonrpc: "2.0", id: <server-req-id>, result: { action, content? } }` directly to the upstream MCP endpoint with the session's `Mcp-Session-Id` header and host-injected auth headers.
3. **Failure paths:**
   - Upstream POST of the elicitation response fails (non-2xx / network error): retry up to 2 times on 5xx/transport error with 250ms/750ms backoff; if still failing, log the failure to the proxy diagnostic stream and fail closed (do not silently drop or fabricate an error to the jail).
   - Upstream sends `notifications/cancelled` for the elicitation's JSON-RPC `id`, or the client closes the in-flight HTTP request: immediately call `store.CancelElicitation(reqID, ReasonCallerCancelled)` so the prompt disappears from CLI, notifications, and browser UI.
   - Multiple concurrent `elicitation/create` requests on one session: keyed independently by upstream JSON-RPC `id`; each runs its own wait goroutine, capped at `8` concurrent in-flight elicitations per session (excess rejected with `-32000 Too many pending elicitations`).

**Forbidden behaviors:**
- Never forward an intercepted `elicitation/create` frame to the in-jail agent.
- Never allow an in-jail agent to inject or spoof a JSON-RPC response matching a host-intercepted elicitation `id` (the proxy tracks intercepted IDs in a host-side map and rejects any jail-originated JSON-RPC response carrying one).
- Never accept `mcp_proxy` server names or workspace identities from jail HTTP headers; always derive them from host config and `httpauthproxy.ConnectionIdentity` (populated from `svcendpoint.Preamble`).

---

## 5. Layer 2b: Generic host-side elicitation doorway for in-jail clients

In-jail clients (such as Pi extensions or agents talking to local/stdio MCP servers) that want to delegate elicitation to yolo's host approval UI connect through an **opt-in** host-side doorway (`internal/elicitbroker`), built on yolo's standard loophole / host-notch transport ([`loophole-protocol.md`](../reference/loophole-protocol.md), [`host-notch-services.md`](../reference/host-notch-services.md)) ([GME-D8](#GME-D8)):

- **Opt-in pack and loophole activation (settled):** Nothing is active by default. The doorway ships as a new official opt-in pack to create, **`elicitation-doorway`** (new manifest `packs/elicitation-doorway/pack.toml`, embedded in `packs/embed.go` with `selected_by_default` omitted / `false`), contributing one loophole **`elicitation-broker`** (`[[loophole]] from = "loopholes/elicitation-broker"`, new manifest to create at `packs/elicitation-doorway/loopholes/elicitation-broker/loophole.toml`). The doorway activates only when the user explicitly selects the pack (for example `yolo pack add elicitation-doorway` or listing `"elicitation-doorway"` in `packs`). Because `elicitation-doorway` is a shipped official pack (`(*packload.Pack).MayRunHostHalf()` returns `true`), `launchservice.LoopholePacks(packs)["elicitation-broker"]` resolves to `"elicitation-doorway"` and `launchservice.AdmitDoorway` admits its host-side doorway argv when selected (and refuses when no selected pack ships `elicitation-broker`).
- **Host daemon, transport, and identity:**
  - The new loophole manifest to create at `packs/elicitation-doorway/loopholes/elicitation-broker/loophole.toml` declares `name = "elicitation-broker"`, `version = 1`, `transport = "loopback-tls"`, `lifecycle = "spawned"`, and:
    - `[host_daemon]`: `cmd = ["yolo", "internal", "daemon", "elicitation-broker", "--socket", "{socket}"]`, `publishes = "socket"` (`preamble` stays at its default `true` and `request_end` at its default `"framed"`). `internal/internaldaemon/internaldaemon.go` dispatches `"elicitation-broker"` to `elicitbroker.Main`.
    - Because `publishes = "socket"`, yolo's loophole runtime spawns one `elicitation-broker` per jail (appending `--workspace <o.Workspace>` on the host side, matching `http-auth-proxy` in `internal/cli/run/loopholesruntime.go`), binds a per-jail `svcendpoint.ServeFrontWithOptions` cert-pinned loopback-TLS front over `{socket}`, and publishes the mode-`0600` endpoint file (`<host:port> <base64(cert DER)> <256-bit transport token>\n`) at `/run/yolo-services/elicitation-broker.endpoint` with `YOLO_SERVICE_ELICITATION_BROKER_ENDPOINT=/run/yolo-services/elicitation-broker.endpoint`.
    - `elicitbroker` reads `svcendpoint.ReadPreamble` on every accepted connection (following `internal/httpauthproxy/daemon.go`'s `preambleListener`/`preambleConn` pattern) to derive host-asserted `JailID` and `Service` (`ConnectionIdentity`), pairs that with host-supplied `--workspace` and a fresh per-daemon-lifetime `Start` ID minted at startup, and refuses connections with an absent preamble `JailID`. It never reads jail, workspace, start, provenance, or origin identity from jail HTTP headers or request bodies.
- **In-jail client discovery (endpoint, cert pin, and 256-bit token):**
  - **Ordinary HTTP clients (primary path — `[jail_daemon]` doorway + `[[env]]`):** Because standard HTTP clients (`fetch`, `curl`, SDKs) do not speak `svcendpoint`'s pre-HTTP token frame, the new loophole manifest to create at `packs/elicitation-doorway/loopholes/elicitation-broker/loophole.toml` reuses yolo's generic HTTP-over-`svcendpoint` loopback adapter (`internal/httpauthproxy/adapter.go`):
    - `[jail_daemon]`: `cmd = ["yolo-jaild", "http-auth-proxy", "--listen", "{listen}", "--loophole", "elicitation-broker", "--caller-token"]`, `listen = "127.0.0.1:1462"`, `restart = "on-failure"`, `caller_token = true`, `host_cmd = ["yolo", "internal", "daemon", "http-auth-proxy-adapter", "--listen", "{listen}", "--loophole", "elicitation-broker", "--caller-token"]`.
    - On container jails with a private network namespace, the in-jail supervisor runs `yolo-jaild http-auth-proxy` on `127.0.0.1:1462`; on shared-loopback containers (`network.mode = "host"`, nested podman), the launcher overrides `{listen}` with a reserved ephemeral loopback port. On `macos-user` (`planMacosUserDoorways`) and `yolo host --` (`PlanHostDoorwaysFor`, opening admitted `elicitation-broker` when selected and `opens` is true while leaving ungated `openai-auth-broker` excluded), the launch runs `host_cmd` (`http-auth-proxy-adapter`) outside the sandbox on a launch-reserved loopback port via `internal/launchservice` (`AdmitDoorway` + `PlanAt` + `Start`).
    - The adapter requires `Authorization: Bearer <token>` matching this launch's minted 256-bit caller token (`YOLO_SERVICE_ELICITATION_BROKER_TOKEN`, constant-time compare, `401` on missing/invalid, stripped before forwarding) and forwards HTTP requests over `svcendpoint.Dial` using `$YOLO_SERVICE_ELICITATION_BROKER_ENDPOINT` (which reads the endpoint file fresh per dial, verifies the pinned DER cert for `yolo-host-service`, and sends the 256-bit transport token frame).
    - The new pack manifest to create at `packs/elicitation-doorway/pack.toml` declares an `[[env]]` contribution with `served_by = "elicitation-broker"` and `vars.YOLO_ELICITATION_URL = "http://{listen}"` (and deliberately does **not** use `{caller_token}` in `[[env]]`, because `internal/packdecl/contributes.go` requires a `profile` or `platform` gate for `{caller_token}` whereas `{listen}` requires only `served_by`). Because `[jail_daemon]` sets `caller_token = true` and no `[[env]]` contribution scopes the token with `{caller_token}`, `packload.ScopedCallerTokenDaemons(packs)` excludes `"elicitation-broker"`, so the launcher mints and exports the canonical 256-bit caller token `$YOLO_SERVICE_ELICITATION_BROKER_TOKEN` (`paths.ServiceCallerTokenEnv("elicitation-broker")`) directly as an unscoped caller token: in the mode-`0600` shared channel on container jails (`internal/cli/run/userenv.go`), via `guestSharedCallerTokens` on `macos-user` (`internal/cli/run/macosuserguestdaemons.go`), and exported to the launched host agent on `yolo host --` from `HostDoorways.CallerTokens()` (for opened unscoped doorways). Clients read `$YOLO_ELICITATION_URL` as their base URL and send `Authorization: Bearer $YOLO_SERVICE_ELICITATION_BROKER_TOKEN`. On `yolo host env` and `yolo host apply` (no launch-owned lifetime), the doorway does not start, `CredentialScope` withholds `YOLO_ELICITATION_URL`, and no caller token is minted or exported.
  - **Direct `svcendpoint` clients (transport-native path):** In-jail clients that natively implement `svcendpoint.Dial` (e.g., Go clients using `internal/svcendpoint`) can read `$YOLO_SERVICE_ELICITATION_BROKER_ENDPOINT` (`/run/yolo-services/elicitation-broker.endpoint`, mode `0600`, `<host:port> <base64(cert DER)> <256-bit transport token>`) fresh on every dial and speak HTTP/1.1 directly over the authenticated stream.
- **API:**
  - `POST /v1/elicit` — body `{ mode: "form" | "url", message: string, form_schema?: object, url?: string, elicitation_id?: string, timeout_seconds?: int }`. Blocks until decided, cancelled, or expired; returns HTTP `200` with `{ action: "accept" | "decline" | "cancel", content?: { ... } }`, `400` on schema/URL validation failure, `403` on URL mode when disabled, or `429` on concurrency/rate-limit breach. Client disconnect cancels the pending request immediately.
  - `DELETE /v1/elicit/<id>` — cancels a pending elicitation filed by the same jail (`ConnectionIdentity.JailID` checked), matching by brokerstore request ID or caller-supplied `elicitation_id`.
- **Untrusted `jail_client` hardening ([GME-D9](#GME-D9)):**
  - Every request is tagged `Provenance: "jail_client"` and `OriginLabel: "in-jail client"` — never masquerading as a host grant or a configured remote MCP server.
  - **Concurrency cap & rate limit:** Max `4` concurrent pending elicitations per jail and token bucket of `10` requests/minute (burst `4`), preventing a runaway or hostile in-jail agent from flooding desktop notifications or the browser queue.
  - **URL mode disabled by default for `jail_client`:** Because an in-jail agent is untrusted, `mode: "url"` on the doorway is refused (`403`) unless explicitly enabled in user-scope config (`allow_jail_client_url = true`, registered in `internal/config/workspacescope.go` `WorkspaceUserScopeOnlyKey`, `internal/config/config.go`, `internal/config/schema.go`, and `internal/cli/config_ref.txt`). Workspace-scope config can never enable it. Form mode is enabled when the doorway is opted in, with secret fields strictly forbidden ([GME-D3](#GME-D3)).

---

## 6. Threat model and invariants

| Threat | Mitigation | Residual / non-claim |
| :--- | :--- | :--- |
| Prompt-injected agent auto-accepts or spoofs an MCP write confirmation | Host MCP proxy intercepts `elicitation/create` on the host, never forwards it into the jail, rejects jail responses matching intercepted IDs, and POSTs human answers directly upstream | Applies only to MCP servers routed through yolo's host proxy; direct in-jail MCP connections remain inside the jail boundary |
| Untrusted prompt tricks human into thinking they are approving a yolo host grant (or vice versa) | Host-asserted `Kind` and `Provenance`, structurally separate cards/badges/banners in CLI, notifications, and browser UI; elicitation never mints a `brokerstore.Grant` | UI cannot force a human to read the banner |
| Caller harvests passwords/API keys via form-mode elicitation | Schema validator rejects `format: "password"`, `writeOnly: true`, `x-sensitive: true`; UI never renders `<input type="password">` and displays a persistent non-secret warning | Cannot semantically detect a user typing a secret into a plain text field labeled "notes" |
| XSS, link injection, or local-file opening via elicitation schema or URL | `textContent`-only DOM rendering (`Visible` sanitization), strict CSP (`form-action 'none'`), zero `<a href>` from request data, `https://`-only URL validator, explicit host-side `Open URL` click | A user who chooses to open an external `https://` URL is trusting that external site |
| Runaway in-jail client spams desktop notifications or approval queue | `jail_client` doorway is opt-in, capped at 4 concurrent pending prompts and 10/min rate limit, and rejects oversized schemas (`>64 KiB` / `>32` fields) | Same-user host processes share host authority (consistent with `browser-trust-boundary.md`) |
| Vendor lock-in or service-specific branching in core | Zero vendor/service names in `brokerstore`, `approvalqueue`, `approvalnotify`, `mcpproxy`, `elicitbroker`, or CLI messages ([GME-D10](#GME-D10)) | Packs may name services in pack-local config outside core |

---

## 7. What done looks like

An operator verifies the finished system by observable behavior:

1. **Form and URL elicitation on the host:** Filing a form elicitation renders typed controls in `yolo approve --web` (read-only preview with terminal `yolo approve <id>` guidance while the browser queue is in its read-only slice, and interactive submission once the browser mutation gate lands per [GME-D11](#GME-D11)) and interactive prompts in `yolo approve` inside a clearly marked non-grant prompt card, rejects schemas with `format: "password"` or nested objects, and returns `{ action, content }` to the waiting caller without creating any host grant.
2. **Host-mediated MCP write confirmation across agents:** Connecting any agent (without native elicitation support) through the host MCP proxy to a test MCP server that emits `elicitation/create` causes the prompt to appear in `yolo approve` / desktop notification / browser UI with the upstream server's name, never reaches the in-jail agent, and delivers the human's answer directly to the upstream server.
3. **In-jail client doorway:** Enabling the opt-in doorway lets an in-jail client call `POST /v1/elicit`, see the prompt labeled as an in-jail client prompt, enforce the 4-concurrent / 10-per-minute limits, and receive `{ action, content }` back (or `{ action: "cancel" }` on cancel/timeout).
4. **Generic core:** Searching all new and modified core packages finds zero vendor or service names.

---

## 8. Decision ledger

All eleven decisions below (`GME-D1`–`GME-D11`) are designer decisions grounded in the saved idea words, standing yolo-jail rulings, and the MCP Elicitation specification; the owner may overturn any of them. No open questions remain.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GME-D1"></a>`GME-D1` | *Designer decision (reversible by the owner).* Restrict `form_schema` to flat JSON objects of strings, numbers, integers, booleans, and flat string enums (single/multi-select) with hard bounds (max 32 fields, 64 KiB schema/content, 4 KiB per string); reject nested objects, arbitrary arrays, and `$ref` fail-closed. | 2026-12-09 | [§3.1](#31-constrained-form_schema-grammar-and-secret-prohibition) | — |
| <a id="GME-D2"></a>`GME-D2` | *Designer decision (reversible by the owner).* Add host-asserted `Kind` (`host_grant`, `elicitation_form`, `elicitation_url`), `Provenance` (`broker`, `mcp_proxy`, `jail_client`), and `ElicitResult` (`{ action, content? }`) as backward-compatible fields on `brokerstore.Request`; elicitations never mint a `brokerstore.Grant` and default to a 5-minute TTL. | 2026-12-09 | [§2](#2-architecture-and-trust-boundaries), [§3.3](#33-store-model-result-envelope-and-state-machine) | — |
| <a id="GME-D3"></a>`GME-D3` | *Designer decision (reversible by the owner).* Forbid secrets in form-mode fields by rejecting `format: "password"`, `writeOnly: true`, and `x-sensitive: true`, never rendering `<input type="password">`, and displaying a persistent non-secret warning banner on every form elicitation. | 2026-12-09 | [§3.1](#31-constrained-form_schema-grammar-and-secret-prohibition), [§3.4](#34-surface-rendering-and-trust-boundary-framing) | — |
| <a id="GME-D4"></a>`GME-D4` | *Designer decision (reversible by the owner).* Preserve [`browser-trust-boundary.md` §5](approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering)'s zero-request-derived-links invariant by rendering `elicitation_url` (`https://`-only) as plain `textContent` origin + URL with pure client-side Copy URL in the read-only queue slice and an explicit host-side `POST /api/elicit-open` action calling `systemOpen` once the browser mutation slice lands ([GME-D11](#GME-D11)), never a DOM `<a href>`. | 2026-12-09 | [§3.2](#32-url-mode-handoff-validation), [§3.4](#34-surface-rendering-and-trust-boundary-framing) | — |
| <a id="GME-D5"></a>`GME-D5` | *Designer decision (reversible by the owner).* Implement host-side MCP Streamable HTTP/SSE mediation in a generic `internal/mcpproxy` package (pure JSON-RPC protocol layer + effectful proxy shell) composing with `internal/httpauthproxy` and `internal/brokerstore`. | 2026-12-09 | [§4.1](#41-transport-and-composition) | — |
| <a id="GME-D6"></a>`GME-D6` | *Designer decision (reversible by the owner).* Inject `capabilities.elicitation.form` (and `url` when enabled for that server) during `initialize` on the host proxy so server-initiated write confirmations work across every agent regardless of native client support. | 2026-12-09 | [§4.2](#42-handshake-and-interception-flow) | — |
| <a id="GME-D7"></a>`GME-D7` | *Designer decision (reversible by the owner).* Intercept upstream `elicitation/create` requests entirely on the host (never forwarding them into the jail), block jail-spoofed responses matching intercepted IDs, cancel pending store entries on `notifications/cancelled` or disconnect, and POST human answers directly upstream. | 2026-12-09 | [§4.2](#42-handshake-and-interception-flow) | — |
| <a id="GME-D8"></a>`GME-D8` | *Designer decision (reversible by the owner; clarified 2026-12-27).* Ship the opt-in generic host-side elicitation doorway as a new official pack to create, `elicitation-doorway` (new `packs/elicitation-doorway/pack.toml`, `selected_by_default` omitted), contributing loophole `elicitation-broker` (new `packs/elicitation-doorway/loopholes/elicitation-broker/loophole.toml`, `transport = "loopback-tls"`, `publishes = "socket"`, `preamble = true`): host daemon `yolo internal daemon elicitation-broker` (new package `internal/elicitbroker` to create, dispatched in `internal/internaldaemon`) fronted by `internal/svcendpoint` (`/run/yolo-services/elicitation-broker.endpoint`, `$YOLO_SERVICE_ELICITATION_BROKER_ENDPOINT`), paired with yolo's generic loopback HTTP doorway adapter (`yolo-jaild http-auth-proxy` in containers; `yolo internal daemon http-auth-proxy-adapter` on `macos-user` and `yolo host --` via `launchservice.AdmitDoorway` in `internal/launchservice`, `listen = "127.0.0.1:1462"`, `caller_token = true`) and `[[env]]` (`served_by = "elicitation-broker"`, `vars.YOLO_ELICITATION_URL = "http://{listen}"`, no `{caller_token}`), delivering `$YOLO_ELICITATION_URL` and the unscoped 256-bit caller token `$YOLO_SERVICE_ELICITATION_BROKER_TOKEN`. Never active by default. | 2026-12-09 | [§5](#5-layer-2b-generic-host-side-elicitation-doorway-for-in-jail-clients) | — |
| <a id="GME-D9"></a>`GME-D9` | *Designer decision (reversible by the owner; clarified 2026-12-27).* Harden untrusted `jail_client` doorway requests with host-asserted `JailID` from `svcendpoint.ReadPreamble`, host-supplied `--workspace`, a fresh per-daemon `Start` ID, distinct UI labeling (`provenance: "jail_client"`, `origin_label: "in-jail client"`), a per-jail cap of 4 concurrent pending prompts and 10/min rate limit (burst 4), and URL mode disabled (`403`) by default unless user-scope-only `allow_jail_client_url = true` (`WorkspaceUserScopeOnlyKey`) is set. | 2026-12-09 | [§5](#5-layer-2b-generic-host-side-elicitation-doorway-for-in-jail-clients) | — |
| <a id="GME-D10"></a>`GME-D10` | *Designer decision (reversible by the owner).* Keep yolo core 100% generic with zero vendor or service names across broker, approval UI, notifications, MCP proxy, and elicitation doorway packages. | 2026-12-09 | [§1](#1-problem-and-motivation), [§6](#6-threat-model-and-invariants) | — |
| <a id="GME-D11"></a>`GME-D11` | *Designer decision (2026-12-18, reversible by the owner).* Neither `POST /api/elicit` nor `POST /api/elicit-open` is exempt from [`browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md#1-scope-and-verdict)'s mutation gate. Scope `item-gme-browser-ui` to the read-only browser queue slice (model projection, trust-boundary card separation, disabled HTML form preview, plain `textContent` URL + client-side Copy URL, terminal `yolo approve <id>` command, zero new POST routes, preserving `TestNoMutationRouteExistsAndNoCookieIsEverSet` and [`browser-trust-boundary.md` §8](approval-experience/browser-trust-boundary.md#8-the-read-only-slice-requirements)). Defer interactive browser submission (`POST /api/elicit`) and host URL opening (`POST /api/elicit-open`) to a post-mutation-gate follow-up reusing the shared `POST /api/decision` / `view_digest` / `nonce` / T14–T21 infrastructure once [`browser-trust-boundary-plan.md`](approval-experience/browser-trust-boundary-plan.md#task-bt5-decision-backend--view-digest-nonces-post-apidecision-and-unit-tests-t14t20) `bt5`–`bt7` ([`README-plan.md`](approval-experience/README-plan.md#task-2-browser-mutation-backend-post-apidecision-and-unitreal-store-gate-tests-t14t20) Tasks 2–5) land. | 2026-12-18 | [§3.4](#34-surface-rendering-and-trust-boundary-framing), [§9](#9-build-items) ([browser queue item](#add-typed-form-and-url-elicitation-to-the-browser-queue)) | — |

---

## 9. Build items

### Add typed-form and URL elicitation to the approval broker

Yolo's host approval store, command-line approval tool, and desktop notifier currently only understand binary host capability grants. To support structured prompts and URL handoffs without weakening host trust boundaries, the broker layer needs to validate constrained flat form schemas and HTTPS-only URLs, store host-asserted provenance alongside every prompt, forbid secret-bearing form fields, and let operators answer or cancel elicitations cleanly from the terminal while desktop notifications clearly distinguish external prompts from host grants.

**Outcomes:**

- Validate constrained flat form schemas and HTTPS-only URLs on the host, rejecting nested objects, oversized payloads, and secret-bearing fields before filing.
- Record host-asserted request kinds, provenance, caller cancellation, and structured `{ action, content }` results without ever creating a host capability grant.
- Render clear trust-boundary banners and interactive typed-field or URL prompts in the approval CLI and desktop notifications.

**Agent Details:**

- **Ref:** [`docs/design/generic-mcp-elicitation.md`](generic-mcp-elicitation.md) ([§3.1](#31-constrained-form_schema-grammar-and-secret-prohibition)–[§3.4](#34-surface-rendering-and-trust-boundary-framing), [GME-D1](#GME-D1)–[GME-D3](#GME-D3), [GME-D10](#GME-D10)).
- **Where:** `internal/brokerstore/`, `internal/cli/` (`approve.go`), `internal/approvalnotify/`. This item is code-only and scoped strictly to those Go packages — it does not edit `docs/design/generic-mcp-elicitation.md`, so frontmatter `next:`, `**Status:**` ("Nothing built."), and the `GME-D1`, `GME-D2`, and `GME-D3` Decision Ledger `Built` rows (`—`) intentionally remain pre-landing on the code-only candidate branch (including when the item marker is retired during candidate preparation) and update in a post-landing doc commit once on trunk (not a `stale-built-status` defect on the build branch).
- **Verify:** Unit tests covering valid/invalid `form_schema` (strings, numbers, integers, booleans, enums, nested objects, `$ref`, `format: "password"`, `writeOnly: true`, bounds), `https://`-only URL validation, backward-compatible decoding of legacy schema-1 `host_grant` requests, concurrent decision/cancellation races, interactive and `--accept-json`/`--decline`/`--cancel` CLI flows, desktop notification formatting, and a zero-vendor-names check.

<!-- tillr: item id="item-gme-broker-schema" paths="internal/brokerstore/,internal/cli/,internal/approvalnotify/" from="item-idea-5223bdbc7c" prose="2" -->

- **c1:** `internal/brokerstore` validates constrained flat `form_schema` (strings, numbers, integers, booleans, single/multi-select enums) and `https://`-only URLs, rejecting nested objects, `$ref`, oversized inputs, and secret fields (`format: "password"`, `writeOnly: true`, `x-sensitive: true`) fail-closed.
- **c2:** `brokerstore.Request` stores host-asserted `Kind`, `Provenance`, `OriginLabel`, elicitation payload, and `{ action, content? }` result with a 5-minute default TTL and caller cancellation, preserving full backward compatibility with existing `host_grant` records and never minting a `Grant`.
- **c3:** `yolo approve` visually separates elicitation prompts from host capability grants, displays a non-secret warning banner, supports interactive typed-field prompts plus `--accept-json`, `--decline`, and `--cancel`, and emits elicitation fields in `--json` output.
- **c4:** `internal/approvalnotify` formats elicitation toasts distinctly from host capability grants without one-click form acceptance.
- **c5:** `go test -short ./internal/brokerstore/... ./internal/cli/... ./internal/approvalnotify/...` passes with zero vendor or service names in core.

### Add typed-form and URL elicitation to the browser queue

Operators who keep the local browser approval queue open need to inspect typed-form and URL elicitations clearly in the browser without blending untrusted prompts into yolo host capability grants or weakening the read-only loopback trust boundary. Because `internal/approvalqueue` is currently in its read-only slice ([`browser-trust-boundary.md` §8](approval-experience/browser-trust-boundary.md#8-the-read-only-slice-requirements), with no `POST /api/decision` route until the mutation slice and T14–T21 gate land per [GME-D11](#GME-D11)), this item delivers read-only elicitation projection and trust-boundary rendering: visually separate cards, safe `textContent`-only disabled HTML form controls previewing the schema fields, zero `<input type="password">` or request-derived `<a href>` elements, a pure client-side Copy URL button, and terminal `yolo approve <id>` guidance, while adding zero mutation or host-action POST routes. Interactive `POST /api/elicit` and `POST /api/elicit-open` wait for the post-mutation-gate follow-up once `browser-trust-boundary.md`'s mutation slice lands.

**Outcomes:**

- Project `brokerstore` schema-1 elicitation fields through the queue reducer and published model with `model.Visible` sanitization, without breaking existing `host_grant` cards or history entries.
- Render visually separate trust-boundary cards for host capability grants, external MCP prompts, and in-jail client prompts, with safe `textContent`-only disabled HTML controls previewing form fields, a persistent non-secret warning banner, plain selectable URL + client-side Copy URL, and terminal `yolo approve <id>` instructions.
- Preserve the strictly read-only server boundary (`TestNoMutationRouteExistsAndNoCookieIsEverSet` unchanged, zero new POST routes, zero `<input type="password">`, and zero request-derived `<a href>`).

**Agent Details:**

- **Ref:** [`docs/design/generic-mcp-elicitation.md`](generic-mcp-elicitation.md) ([§3.4](#34-surface-rendering-and-trust-boundary-framing), [GME-D3](#GME-D3), [GME-D4](#GME-D4), [GME-D11](#GME-D11)), [`docs/design/approval-experience/browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md#8-the-read-only-slice-requirements).
- **Where:** `internal/approvalqueue/` (`model/`, `web/`, and existing read-only server tests in `server/`). This item is code-only and scoped strictly to `internal/approvalqueue/`; it does not add `POST /api/elicit`, `POST /api/elicit-open`, or any subprocess invocation of `yolo approve <id>`.
- **Verify:** Unit and hostile-fixture rendering tests covering `RequestView` / `Reduce` / `Published` projection and `model.Visible` sanitization of adversarial `origin_label`, `elicit_message`, `form_schema` titles/descriptions/enum labels, and `elicit_url`; `web_test.go` static guards (`TestAppJSUsesNoMarkupOrNavigationSink`, `TestClassNamesAreLiteralsOnly`, `TestHistoryRequestsUseThePendingCardAndTheirOwnRevealKeys`) plus DOM checks asserting zero `innerHTML`, zero `<input type="password">`, and zero request-derived `<a href>`; and `TestNoMutationRouteExistsAndNoCookieIsEverSet` unchanged.

<!-- tillr: item id="item-gme-browser-ui" paths="internal/approvalqueue/" blocked_by="item-gme-broker-schema" from="item-idea-5223bdbc7c" prose="2" -->

- **c1:** `internal/approvalqueue/model` projects the `brokerstore` schema-1 elicitation fields (`kind`, `provenance`, `origin_label`, `elicit_message`, `form_schema`, `elicit_url`, `elicit_id`, `elicit_result`) through `RequestView`, `Reduce`, and `Published` (`PendingOut`), sanitizing all caller-supplied text via `model.Visible` without breaking existing `host_grant` cards or history entries.
- **c2:** The embedded web UI (`internal/approvalqueue/web`) renders visually distinct trust-boundary cards separating `host_grant` (`Host Capability Grant`), `mcp_proxy` (`External MCP Prompt`), and `jail_client` (`In-Jail Client Prompt`), displaying caller-supplied prompt text in a labeled box, a persistent non-secret warning banner on `elicitation_form` cards, disabled/read-only HTML controls (`text`, `number`, `checkbox`, `select`) previewing `form_schema` fields with zero `<input type="password">`, `textContent`-only rendering passing all `web_test.go` static guards, and the terminal `yolo approve <id>` command.
- **c3:** `elicitation_url` cards display the parsed `https://` origin badge and full URL as plain selectable `textContent` with a pure client-side Copy URL button (clipboard write) and the terminal `yolo approve <id>` command, introducing zero request-derived `<a href>` elements and zero host-side `systemOpen` / `POST /api/elicit-open` calls.
- **c4:** `internal/approvalqueue/server` remains strictly read-only per [`browser-trust-boundary.md` §8](approval-experience/browser-trust-boundary.md#8-the-read-only-slice-requirements): zero mutation or host-action POST routes (`POST /api/elicit`, `POST /api/elicit-open`, etc.) are added, and `TestNoMutationRouteExistsAndNoCookieIsEverSet` continues to pass unchanged (interactive browser submission and host URL opening are deferred behind the browser mutation gate per [GME-D11](#GME-D11)).
- **c5:** `go test -short ./internal/approvalqueue/...` passes, including hostile-fixture rendering tests for adversarial elicitation labels, schema metadata, messages, and URLs plus the unchanged read-only server guards.

### Add host MCP proxy mediation for server elicitations

When a remote MCP server asks for human confirmation before performing a write, forwarding that prompt into the jail either breaks agents that lack elicitation support or lets an untrusted in-jail agent auto-accept or spoof the answer. By mediating Streamable HTTP and SSE MCP traffic on the host, yolo can advertise elicitation capability on the host's behalf, intercept server-initiated prompts before they ever enter the jail, route them to the host approval broker, and send the human's validated answer straight back to the upstream server.

**Outcomes:**

- Advertise host elicitation capability during MCP initialization so write confirmations work identically across Pi, Claude, Codex, and Copilot.
- Intercept server-initiated `elicitation/create` requests on the host without forwarding them into the jail, and deliver human answers directly upstream.
- Cancel pending host prompts when the upstream server cancels or the session disconnects, and block any jail-forged response matching an intercepted ID.

**Agent Details:**

- **Ref:** [`docs/design/generic-mcp-elicitation.md`](generic-mcp-elicitation.md) ([§4](#4-layer-2a-host-side-mcp-proxy-elicitationcreate-mediation), [GME-D5](#GME-D5)–[GME-D7](#GME-D7), [GME-D10](#GME-D10)).
- **Where:** `internal/mcpproxy/`, `internal/httpauthproxy/`, `internal/config/`.
- **Verify:** Unit tests for pure JSON-RPC `initialize` capability injection, `elicitation/create` extraction, invalid/secret schema `-32602` rejection, and spoofed-ID blocking; end-to-end tests with a local synthetic Streamable HTTP/SSE MCP server proving accept, decline, cancel, upstream `notifications/cancelled`, and concurrent elicitations with zero frames leaked to the client stream and zero vendor names in core.



### Add a host elicitation doorway for in-jail clients

Some in-jail clients — such as agent extensions or agents connected to local tools — still want to delegate structured user prompts to yolo's host approval UI rather than relying on fragile terminal prompts. Exposing an opt-in generic elicitation doorway over yolo's cert-pinned loopback-TLS transport lets those clients file form prompts while enforcing strict untrusted-caller limits, rate caps, and distinct in-jail provenance labeling.

**Outcomes:**

- Expose an opt-in host elicitation daemon over cert-pinned loopback-TLS with host-asserted jail identity, remaining inactive by default.
- Enforce per-jail concurrency and rate limits, forbid secret form fields, and keep URL mode disabled by default for untrusted in-jail callers.
- Support caller-side cancellation and verify zero vendor or service names across all elicitation core packages.

**Agent Details:**

- **Ref:** [`docs/design/generic-mcp-elicitation.md`](generic-mcp-elicitation.md) ([§5](#5-layer-2b-generic-host-side-elicitation-doorway-for-in-jail-clients), [GME-D8](#GME-D8)–[GME-D10](#GME-D10)).
- **Where:** `internal/elicitbroker/` (new package to create), `internal/internaldaemon/`, `internal/cli/`, `internal/launchservice/`, `internal/config/`, `packs/elicitation-doorway/` (new pack to create), and `packs/embed.go`.
- **Verify:** Unit and loopback-TLS tests covering `POST /v1/elicit` (accept/decline/cancel/timeout), `DELETE /v1/elicit/<id>` identity-scoped cancellation, 4-concurrent cap and 10/min rate-limit `429` enforcement, default-off `403` for `jail_client` URL mode (and user-scope-only `allow_jail_client_url` opt-in), new `packs/elicitation-doorway` pack to create + `elicitation-broker` opt-in activation and `YOLO_ELICITATION_URL` / `YOLO_SERVICE_ELICITATION_BROKER_TOKEN` / `YOLO_SERVICE_ELICITATION_BROKER_ENDPOINT` delivery (nothing active by default), and a repo-scoped test asserting zero vendor/service names in elicitation core packages.

<!-- tillr: item id="item-gme-client-doorway" paths="internal/elicitbroker/,internal/cli/,internal/launchservice/,internal/config/,packs/" blocked_by="item-gme-broker-schema" from="item-idea-5223bdbc7c" prose="2" -->

- **c1:** `yolo internal daemon elicitation-broker` (new package `internal/elicitbroker` to create, dispatched in `internal/internaldaemon`) serves `POST /v1/elicit` and `DELETE /v1/elicit/<id>` behind `internal/svcendpoint` cert-pinned loopback-TLS (`/run/yolo-services/elicitation-broker.endpoint`, `$YOLO_SERVICE_ELICITATION_BROKER_ENDPOINT`) and yolo's generic loopback HTTP doorway adapter (`yolo-jaild http-auth-proxy` in containers; `yolo internal daemon http-auth-proxy-adapter` on `macos-user` and `yolo host --` via `launchservice.AdmitDoorway` in `internal/launchservice`) delivering `$YOLO_ELICITATION_URL` (`http://{listen}`) and the unscoped 256-bit caller token `$YOLO_SERVICE_ELICITATION_BROKER_TOKEN`; it is inactive unless the new shipped opt-in pack `elicitation-doorway` (`loophole = "elicitation-broker"`) is selected.
- **c2:** Every doorway request is tagged `provenance: "jail_client"` and `origin_label: "in-jail client"` from host-asserted `ConnectionIdentity`, and enforces a cap of 4 concurrent pending elicitations and 10 requests/minute (burst 4) per jail, returning HTTP `429` on excess.
- **c3:** `mode: "url"` from `jail_client` returns HTTP `403` by default unless explicitly opted in at user scope, and form-mode secret fields are rejected with HTTP `400`.
- **c4:** `DELETE /v1/elicit/<id>` cancels only pending elicitations belonging to the caller's jail identity and cleans up CLI/notification/browser state.
- **c5:** `go test -short ./internal/elicitbroker/... ./internal/cli/... ./internal/launchservice/...` passes, including an automated test pinning zero vendor or service names across core elicitation packages.
