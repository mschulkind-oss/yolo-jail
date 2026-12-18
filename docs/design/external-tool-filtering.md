---
title: "Fine-grained per-workspace filtering for external Model Context Protocol tools and writes"
date: 2026-12-16
status: draft
stage: DESIGN
next: "Rule OQ-EF2 through OQ-EF5 (unmatched-tool baseline posture, list hiding and transport scope, unattended ask handling, and pack-default authority) before writing the companion implementation plan"
tags: [design, mcp, permissions, service-grants, coworker]
summary: "How a workspace narrows external Model Context Protocol tools and writes on top of OQ-GS2 default-off service grants using generic allow, ask, and deny rules under a user-scope ceiling, without hardcoding vendor or service names in core, and the five owner rulings required before build."
vantage:
  status-chip: true
depends-on:
  - generalized-service-sign-in.md#OQ-GS2
  - generic-mcp-elicitation.md
  - scoped-broker-policy.md
---

# Fine-grained per-workspace filtering for external Model Context Protocol tools and writes

**Status:** 2026-12-18. Initial design drafted from saved idea
[`item-idea-81b353896c.txt`](../intake/item-idea-81b353896c.txt). Nothing in this document is
built yet; [OQ-EF1](#OQ-EF1) is ruled (2026-12-18: Option A, names and write class) and four owner
rulings remain ([OQ-EF2](#OQ-EF2) through [OQ-EF5](#OQ-EF5)). The
underlying default-off `[auth_services.*]` grant layer from
[`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) is shipped in `ReadAuthServices`
(`internal/config/authservices.go`), `ResolveAuthServiceGrants`
(`internal/config/authservicegrants.go`), and `onceServersAndWithheldOf`
(`internal/cli/run/mcpauthshare.go`), while the generic host-side proxy for the
[Model Context Protocol (MCP)](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)
(`internal/mcpproxy` in
[`generic-mcp-elicitation.md` §4](generic-mcp-elicitation.md#4-layer-2a-host-side-mcp-proxy-elicitationcreate-mediation))
remains unbuilt.

> **In short.** Approving an external Model Context Protocol (MCP) service for a workspace
> currently opens every tool that server exposes, including destructive writes. Per-workspace
> `allow`, `ask`, and `deny` rules evaluated on the host under a user-scope ceiling let workspaces
> keep read tools open while holding or refusing writes, without yolo core naming any vendor or
> service.

**Why it matters.** A teammate who approves a shared issue tracker or docs server for one
workspace receives every tool on that server, from searching pages to deleting records. Today the
only choice is granting the whole service or withholding it entirely. Teams adopting yolo need
per-workspace read and write separation that holds for any service a user or pack attaches,
including internal tools yolo has never seen.

**The shape.** One pure (side-effect-free) rule evaluator shared by host-side MCP message
mediation and `yolo config check`, enforced on the host side where the service grant already sits,
bounded by a user-scope ceiling, and wired into the existing approval store
(`internal/brokerstore`) so verdicts and waits follow one lifecycle.

**Cost.** Adds a generic tool-filter evaluator, host-side `tools/call` (and optionally
`tools/list`) mediation inside the planned host MCP proxy, and user and workspace config tables
plus editing verbs. Shipping only `allow` and `deny` would skip approval waits, but cannot hold a
write for human confirmation, which is the workflow the idea asks for.

**Non-goals.** This design does not widen any service grant: a filter only narrows what
[`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) approved. It does not filter agent-bundled
third-party connectors riding on an inference login (owned by
[`agent-bundled-connector-filtering.md`](agent-bundled-connector-filtering.md#filtering-agent-bundled-third-party-connectors-that-piggyback-on-provider-inference-auth)),
and it does not replace route and method ceilings on declarative HTTP proxies or classified cells
on HTTP pack operation brokers ([§3](#3-consumer-scope-and-where-this-gap-lives)).

**Start at [§3](#3-consumer-scope-and-where-this-gap-lives)** for which
[`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) consumers this covers and why the gap is
specific to MCP tools. [§4](#4-architecture-pure-evaluator-effectful-host-shell-and-failure-modes)
sets the pure and effectful split and failure behavior, and [§6](#6-open-questions) holds the five
owner rulings.

**Needs your ruling:** [OQ-EF2](#OQ-EF2) (baseline posture for unmatched tools), [OQ-EF3](#OQ-EF3) (`tools/list` hiding and transport scope), [OQ-EF4](#OQ-EF4) (unattended `ask` handling), and [OQ-EF5](#OQ-EF5) (pack defaults and ceiling boundary). ([OQ-EF1](#OQ-EF1) is settled: rules match on exact tool names, globs, and write class.)

**Reads with:**
[`generalized-service-sign-in.md`](generalized-service-sign-in.md#generalized-host-side-service-sign-in-register-once-at-user-scope-grant-per-jail)
(default-off per-workspace `[auth_services.*]` grants and consumer bindings),
[`generic-mcp-elicitation.md`](generic-mcp-elicitation.md#generic-mcp-form-and-url-elicitation-across-host-approvals-and-mcp-proxies)
(planned host-side MCP proxy `internal/mcpproxy` and Layer-1 approval broker),
[`scoped-broker-policy.md`](scoped-broker-policy.md#scoped-broker-policy-one-allow--ask--deny-contract-with-resource-scopes-for-every-operation-broker)
(shared `run`, `ask`, and `refuse` policy model, ceiling vs. request layers, and `30s` hold
lifecycle),
[`agent-bundled-connector-filtering.md`](agent-bundled-connector-filtering.md#filtering-agent-bundled-third-party-connectors-that-piggyback-on-provider-inference-auth)
(separate inference-auth connector boundary),
[`mcp-configuration.md`](../reference/mcp-configuration.md#mcp-and-lsp-configuration--one-table-projected-per-tool)
(canonical `mcp_servers` composition),
[`loophole-grants.md`](../reference/loophole-grants.md#loophole-grants-a-selected-pack-runs-its-loophole-and-grants-nothing)
(ceiling, request, and gate model), and
[`config/editing.md`](../reference/config/editing.md#yolos-own-config-the-commands-that-write-it-and-what-a-write-does)
(verb-driven config edits).

---

## 1. Vocabulary

Borrowed project terms keep their definitions from
[`generalized-service-sign-in.md` §2](generalized-service-sign-in.md#2-vocabulary) (**service
grant**), [`loophole-grants.md` §1](../reference/loophole-grants.md#1-the-verdict-in-four-words)
(**ceiling**, **request**, **gate**),
[`scoped-broker-policy.md` §1](scoped-broker-policy.md#1-terms) (**operation broker**, **cell**,
**decision**), and
[`agent-bundled-connector-filtering.md` §1](agent-bundled-connector-filtering.md#1-the-gap--bundled-connectors-bypass-mcp_servers)
(**agent-bundled third-party connector**).

Standard protocol terms used here:

- **Model Context Protocol (MCP):** the open protocol for agent-to-tool servers defined by the
  [MCP Tools specification](https://modelcontextprotocol.io/specification/2025-11-25/server/tools),
  carried as [JSON-RPC 2.0](https://www.jsonrpc.org/specification) messages (`tools/list` to
  discover tools, `tools/call` to invoke one).
- **Streamable HTTP** and **Server-Sent Events (SSE):** the remote network transports defined by
  the [MCP Transports specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports).
- **Standard input/output (`stdio`):** the local subprocess MCP transport where an agent spawns a
  server process directly.
- **`annotations.readOnlyHint`:** an optional boolean metadata field on an MCP tool descriptor
  declaring that the tool does not modify external state
  ([MCP Tools specification](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)).
- **Glob:** a wildcard pattern (such as `read_*` or `delete_*`) matched against an MCP tool name.

Two terms are coined here:

- **Tool-filter policy** *(coined here)*: a per-server table of `allow`, `ask`, and `deny` rules
  evaluated on the host to narrow which tools an agent may call on an already-granted MCP server.
  It is **not** a service grant and can never admit an ungranted server.
- **Write class** *(coined here)*: a binary classification (`read` vs. `write`) derived from a
  tool's `annotations.readOnlyHint`, where only an explicit boolean `true` counts as `read` and
  missing, null, or non-boolean annotations fail closed as `write`. It is **not** a verified
  provider capability guarantee because the upstream MCP server supplies the annotation.

## 2. Settled constraints

These boundaries come from standing owner rulings, accepted sibling designs, and designer
decisions recorded in [§7](#7-decision-ledger). Every open question in [§6](#6-open-questions)
operates inside them.

- **Default-off service grants stay default-off**
  ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), owner ruling, 2026-12-09). External service
  auth requires explicit per-workspace approval resolved by `ResolveAuthServiceGrants`
  (`AuthServiceCeiling`, `AuthServiceGrantResult`) in `internal/config/authservicegrants.go`. Tool
  filtering sits strictly above an approved grant and can only narrow access.
- **Zero vendor or service names in yolo core**
  ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), owner ruling, 2026-12-09;
  [`GME-D10`](generic-mcp-elicitation.md#GME-D10), designer decision, 2026-12-09). Core matches
  solely on opaque server names from config, tool names reported by the MCP server, and standard
  MCP tool annotations. Core never branches on a vendor, product, or service name.
- **Host-side enforcement is the trust boundary** ([`EF-D5`](#EF-D5), designer decision,
  2026-12-16, reversible by the owner; aligned with [`GME-D5`](generic-mcp-elicitation.md#GME-D5),
  designer decision, 2026-12-09). Anything rendered inside a jail's agent config can be bypassed by
  a direct call or an edited file, so `allow`, `ask`, and `deny` decisions are enforced on the host
  outside the jail boundary.
- **User scope is the ceiling** ([`EF-D1`](#EF-D1), designer decision, 2026-12-16, reversible by
  the owner; following
  [`loophole-grants.md` §4.2](../reference/loophole-grants.md#42-the-approval-in-two-layers) and
  [`scoped-broker-policy.md` §3.3](scoped-broker-policy.md#33-how-the-two-layers-combine),
  accepted 2026-11-17). Untrusted workspace config (`yolo-jail.toml` and `yolo-jail.local.toml`,
  defined by `WorkspaceConfigTOMLName` and `WorkspaceLocalConfigTOMLName` in
  `internal/paths/paths.go`) may never silently widen beyond the user's host-scope ceiling; when
  both layers supply a rule, the stricter verdict wins (`deny > ask > allow`).
- **One verdict vocabulary and approval lifecycle** ([`EF-D4`](#EF-D4), designer decision,
  2026-12-16, reversible by the owner; reusing
  [`scoped-broker-policy.md` §1](scoped-broker-policy.md#1-terms) and
  [§6](scoped-broker-policy.md#6-one-lifecycle-for-every-broker-proposed), accepted 2026-11-17).
  Filter verdicts `allow`, `ask`, and `deny` map onto the broker decisions `run`, `ask`, and
  `refuse`, reusing `internal/brokerstore` for pending requests, one-use or timed approvals, and
  the `30s` hold window.
- **Every stop names the next step**
  ([`happy-path-principle.md`](../reference/happy-path-principle.md#the-happy-path-principle-every-stop-leads-back-to-the-happy-path),
  standing repository principle verified 2026-10-01). A denied or timed-out tool call always
  returns the exact verb (`yolo allow`, `yolo request`, or `yolo approve`) that changes the
  outcome, never a bare refusal.

## 3. Consumer scope and where this gap lives

The [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) grant layer is shipped in the tree today
with host-only registration (`ReadAuthServices` and `AuthServiceConfig` in
`internal/config/authservices.go`), `yolo auth login` and `status` (`internal/cli/auth.go`), and
per-workspace grants (`ResolveAuthServiceGrants` and `ApprovalAuthServicesPath` in
`internal/config/authservicegrants.go`). Across the consumer surfaces that share external service
auth, only MCP tool calls lack fine-grained per-workspace filtering today:

| Consumer surface | Live code today | Fine-grained control today | In scope here? |
| :--- | :--- | :--- | :--- |
| **Remote MCP servers** (Streamable HTTP and SSE under `mcp_servers`) | `onceServersAndWithheldOf` in `internal/cli/run/mcpauthshare.go` withholds ungranted `auth_service`-bound servers; host proxy `internal/mcpproxy` is designed in [`generic-mcp-elicitation.md` §4](generic-mcp-elicitation.md#4-layer-2a-host-side-mcp-proxy-elicitationcreate-mediation) (`GME-D5`), not yet built | All-or-nothing per server (`"off"` or granted). Ordinary `sign_in = "once"` servers without an explicit `auth_service` binding are not yet gated through `AuthServiceGrantResult` in `mcpauthshare.go` | **Yes (primary v1 target)** |
| **Local `stdio` MCP servers** (in-jail subprocesses under `mcp_servers`) | Spawned inside the jail from derived agent config; no host JSON-RPC boundary | Whole-server `"off"` only | **Ruled in [OQ-EF3](#OQ-EF3)** |
| **Declarative HTTP proxies** (`[http_proxy.<name>]`) | `PackFreeHTTPProxySpec` and `PackFreeHTTPProxyStanding` in `internal/config/httpproxy.go`, served by `internal/httpauthproxy/` | Already has user-ceiling and workspace-narrowing (`[requests.http_proxy.<name>]`) `allowed_routes` and `allowed_methods` | **No ([`EF-D2`](#EF-D2))**: HTTP route and method ceilings already own this surface |
| **HTTP pack operation brokers** (`pack-brokers-http`) | `internal/callbroker/` | Already has classified `read` and `write` cells and scoped ceilings ([`scoped-broker-policy.md` §3](scoped-broker-policy.md#3-the-policy-model-proposed)) | **No ([`EF-D2`](#EF-D2))**: operation brokers already own this surface |
| **Agent-bundled third-party connectors** (riding on inference login) | Bypasses `mcp_servers` | None yet | **No**: owned by [`agent-bundled-connector-filtering.md`](agent-bundled-connector-filtering.md#filtering-agent-bundled-third-party-connectors-that-piggyback-on-provider-inference-auth) |

Two properties of MCP make tool filtering distinct from HTTP routes or command-line classifiers:
every MCP tool carries a server-defined `name`, and MCP servers may attach
`annotations.readOnlyHint` to declare whether a tool mutates external state. Neither signal is
sufficient on its own (server updates rename tools, and annotations are self-reported), which is
why [OQ-EF1](#OQ-EF1) leaves the matching model open for the owner.

## 4. Architecture: pure evaluator, effectful host shell, and failure modes

### 4.1 Pure evaluation separated from effectful mediation ([`EF-D3`](#EF-D3))

Policy evaluation is a pure, side-effect-free function taking the frozen policy layers and one
tool descriptor and returning a verdict (`allow`, `ask`, or `deny`) plus the winning rule source
([`EF-D3`](#EF-D3), designer decision, 2026-12-16, reversible by the owner):

```text
Evaluate(policyLayers, toolName, annotations) -> (Verdict, MatchedRule)
```

Three structural invariants hold regardless of how the open questions are ruled:

1. **Matching dimensions and specificity within a layer ([OQ-EF1](#OQ-EF1)):** Rules match on exact
   tool names, globs, and write class (`read` vs. `write`), with exact names taking precedence over
   globs and globs taking precedence over write-class fallbacks within the same layer. If multiple
   globs match at the same specificity, the strictest verdict wins (`deny > ask > allow`) so rule
   ordering never silently weakens a deny.
2. **Fail-closed annotation classification ([OQ-EF1](#OQ-EF1)):** A tool is classified as `read`
   only when `annotations.readOnlyHint` is explicitly boolean `true`; missing, null, or non-boolean
   annotations fail closed as `write`.
3. **Ceiling across layers:** the user ceiling bounds the resolved verdict. A workspace rule may
   tighten `allow` to `ask` or `deny` (or `ask` to `deny`), and may never exceed the user's
   ceiling ([`EF-D1`](#EF-D1)). Whether packs may contribute a default layer and whether a
   workspace may request loosening a default through the host approval gate remain open in
   [OQ-EF5](#OQ-EF5).

The unnamed-tool default posture remains open in [OQ-EF2](#OQ-EF2), and whether the same pure
function also filters `tools/list` responses (and whether v1 includes `stdio` servers) remains
open in [OQ-EF3](#OQ-EF3). Sharing one pure function between live proxy mediation and
`yolo config check` guarantees that validated and enforced verdicts cannot diverge.

### 4.2 Effectful shell and one-writer ownership ([`EF-D4`](#EF-D4))

Every stateful component has one writer ([`EF-D4`](#EF-D4), designer decision, 2026-12-16,
reversible by the owner):

| State or effect | Single owner | Boundary |
| :--- | :--- | :--- |
| Live `tools/call` (and optional `tools/list` per [OQ-EF3](#OQ-EF3)) JSON-RPC interception | Planned host MCP proxy (`internal/mcpproxy`, composed with `internal/httpauthproxy/` per [`GME-D5`](generic-mcp-elicitation.md#GME-D5)) | Host only; jail never holds upstream bearer token or bypasses the proxy ([`EF-D5`](#EF-D5)) |
| Pending `ask` requests, one-use or timed approvals, and wait lifecycle (unattended behavior per [OQ-EF4](#OQ-EF4)) | `internal/brokerstore` (reusing [`scoped-broker-policy.md` §5](scoped-broker-policy.md#5-approvals-what-is-bound-what-is-reused) and [§6](scoped-broker-policy.md#6-one-lifecycle-for-every-broker-proposed)) | Host only; answered via `yolo approve`, desktop notification, or browser queue |
| User-scope ceiling config | Host-only `yolo allow` (extended for tool-filter rules per [`config/editing.md`](../reference/config/editing.md#the-commands)) | `~/.config/yolo-jail/config.toml`; refused inside a jail |
| Workspace-scope filter rules | `yolo request` (extended for tool-filter rules) | `yolo-jail.toml` and `yolo-jail.local.toml`; untrusted until gated |
| Per-workspace host approval records | Host config-change gate writing under `paths.ApprovalsDir()` (alongside `ApprovalAuthServicesPath`) | Host only, mode `0600`; never mounted into any jail |

### 4.3 Degenerate inputs, failure paths, concurrency, and forbidden behavior

- **Empty or absent rule table:** Legal; every tool on the granted service falls through cleanly
  to the default posture ruled in [OQ-EF2](#OQ-EF2).
- **Malformed globs, unknown verdicts, or duplicate exact tool keys:** Refused at config load and
  `yolo config check` before launch, naming the offending key and the valid verb.
- **Mid-session tool renames or dynamic tool registration:** `Evaluate` runs live on every
  `tools/call` using the tool name and latest known annotations from the host proxy's `tools/list`
  snapshot. If the agent invokes a tool name the proxy never saw in `tools/list`, its annotations
  are absent and fail closed as `write`.
- **Approval store unwritable, proxy metadata missing, or broker timeout:** Always fail closed by
  returning a JSON-RPC tool refusal naming the cause and next-step verb. Never degrade to `allow`.
- **Concurrent calls to an `ask`-ruled tool:** Each call checks `internal/brokerstore` for an
  active timed approval; if none covers it, each call files under the broker's existing per-jail
  cap of three pending requests
  ([`scoped-broker-policy.md` §5](scoped-broker-policy.md#5-approvals-what-is-bound-what-is-reused)),
  refusing excess concurrent asks explicitly rather than flooding the human. Unattended `ask`
  behavior when no human UI listener is attached is decided in [OQ-EF4](#OQ-EF4).
- **Forbidden behavior:** Core must never name a vendor or service, never read or trust an in-jail
  copy of the filter policy, never cache a pre-filter `allow` across a tool rename, and never
  silently allow a call when no approver can answer.

## 5. What done looks like

Once [OQ-EF2](#OQ-EF2) through [OQ-EF5](#OQ-EF5) are ruled and the design is built, an operator can
verify the feature by checking five observable outcomes:

1. **Read and write split without vendor code:** Attaching any remote MCP server (including a
   local test server with invented tool names) lets a workspace run allowed read tools while
   holding or refusing write tools per its rules, with zero service names in core.
2. **Host-side enforcement holds under direct calls:** Even if an in-jail client invokes a denied
   tool name directly over JSON-RPC without calling `tools/list`, the host MCP proxy refuses it
   and returns an error naming the rule and the `yolo allow` or `yolo request` command.
3. **Ceiling cannot be bypassed by repository config:** A `yolo-jail.toml` rule that attempts to
   widen beyond the user's host ceiling is flagged by `yolo config check` and never takes effect at
   the proxy.
4. **Approvals reuse the existing surfaces:** An `ask`-ruled write pauses or files on the host per
   [OQ-EF4](#OQ-EF4), surfaces in `yolo approve` (and desktop or browser notification surfaces
   when attached), and either completes in place when approved or returns a clear refusal naming
   the pending request or next step.
5. **Launch disclosure stays truthful:** Launch output and `yolo config check` report the active
   tool-filter posture for each granted MCP server.

## 6. Open questions

1. 💬 <a id="OQ-EF2"></a>**OQ-EF2: When an operator approves an MCP server without naming every tool — or the server later ships a new or renamed tool — what baseline posture should yolo apply to unmatched tools?**

   Tools end up unmatched by explicit name rules in two concrete ways:

   - **At server approval time:** Sam intentionally approves a remote docs MCP server for a
     workspace (`yolo allow` / launch gate) so the agent can use it, and chooses not to write an
     exhaustive per-tool allowlist up front.
   - **Later, on an upstream server update:** The remote server adds a brand-new tool (or renames
     an existing one) in `tools/list` without notifying Sam, so none of Sam's existing name or glob
     rules match it. Under [OQ-EF1](#OQ-EF1), yolo classifies that unmatched tool as `read` only if
     the server explicitly sets `annotations.readOnlyHint = true`; otherwise yolo treats it as
     `write` (including any tool whose hint is missing).

   Decide the baseline posture yolo applies whenever a tool on an approved server matches no
   explicit name or glob rule:

   - **A: Allow `read`, ask for `write`.** Sam can approve a server and let the agent run
     read-only tools immediately, while yolo holds any mutating or unannotated tool (including
     newly added upstream tools) for Sam's confirmation.
   - **B: Allow every unmatched tool.** Approving a server opens all of its tools immediately —
     matching today's behavior — until Sam intentionally writes `ask` or `deny` rules to narrow it.
   - **C: Deny every unmatched tool.** Approving a server opens zero tools until Sam explicitly
     writes rules allowing the tools or write classes Sam wants.

   <!-- vantage: question id=OQ-EF2 leaning="A (Allow read, ask for write): lets an operator approve a server and get read tools immediately while holding mutating or newly added unannotated tools for confirmation." -->

   _Leaning:_ A (Allow `read`, ask for `write`): lets an operator approve a server and get read
   tools immediately while holding mutating or newly added unannotated tools for confirmation.

   **Answer:**
   > _(empty, fill in when decided)_

2. 💬 <a id="OQ-EF3"></a>**OQ-EF3: When an operator denies specific tools on an MCP server, should yolo also hide them from `tools/list`, and should v1 cover only remote servers or also local `stdio` subprocesses?**

   Sam intentionally denies destructive tools (`delete_*`) on an approved remote MCP server, and
   also configures a local `stdio` MCP subprocess in another workspace. The host proxy already
   blocks any denied `tools/call` on remote servers; now choose two v1 boundaries:

   - Whether the host proxy strips denied tools out of `tools/list` before the agent sees them, or
     leaves them visible so the agent discovers the deny only if it tries to call one.
   - Whether v1 ships host-side filtering for remote Streamable HTTP / SSE servers first (where the
     host proxy already terminates the connection), or delays v1 until yolo also proxies local
     `stdio` subprocesses on the host.

   - **A: Hide denied remote tools from `tools/list`; ship remote servers first.** The agent never
     sees denied tools and wastes no turns calling them; `stdio` subprocess mediation waits for a
     follow-up slice.
   - **B: Leave `tools/list` untouched; ship remote servers first.** The agent sees the full server
     catalog and receives a refusal message if it calls a denied tool; `stdio` waits for a
     follow-up slice.
   - **C: Hide denied tools and cover local `stdio` subprocesses in v1.** Sam writes one set of
     rules covering both remote and local `stdio` servers from day one, delaying v1 until host-side
     `stdio` proxying is built.

   <!-- vantage: question id=OQ-EF3 leaning="A (Hide denied remote tools from tools/list; ship remote servers first): stops agents from wasting turns on denied tools without blocking v1 on host-proxying local stdio subprocesses." -->

   _Leaning:_ A (Hide denied remote tools from `tools/list`; ship remote servers first): stops
   agents from wasting turns on denied tools without blocking v1 on host-proxying local `stdio`
   subprocesses.

   **Answer:**
   > _(empty, fill in when decided)_

3. 💬 <a id="OQ-EF4"></a>**OQ-EF4: When an operator runs an unattended jail and the agent calls an `ask`-ruled tool with no human approval UI attached, should yolo wait briefly and file a pending request or refuse immediately?**

   Maya intentionally launches an unattended overnight jail while her desktop notifications and
   browser approval queue are closed, and the agent invokes a tool Maya ruled as `ask`. Choose how
   the host MCP proxy should handle that call when no live approver is connected:

   - **A: Hold briefly (up to 30 seconds) and leave a pending request in `yolo approve`.** Matches
     yolo's existing broker lifecycle ([`scoped-broker-policy.md`](scoped-broker-policy.md)): if no human answers within 30
     seconds, the tool call returns an error naming the pending request ID and approval command so
     Maya can still approve it later.
   - **B: Refuse immediately with no pending request.** When no approval UI is attached, the proxy
     fails the call right away with the `yolo allow` command so the agent does not pause for 30
     seconds and no stale requests accumulate overnight.

   <!-- vantage: question id=OQ-EF4 leaning="A (Hold briefly and leave a pending request in yolo approve): matches the existing broker lifecycle so a human can still answer later without hanging unattended runs forever." -->

   _Leaning:_ A (Hold briefly and leave a pending request in `yolo approve`): matches the existing
   broker lifecycle so a human can still answer later without hanging unattended runs forever.

   **Answer:**
   > _(empty, fill in when decided)_

4. 💬 <a id="OQ-EF5"></a>**OQ-EF5: Should packs be allowed to ship default tool-filter rules, and should a repository's `yolo-jail.toml` be allowed to request loosening a pack default at the launch approval gate?**

   Maya's team publishes an internal pack that connects a shared issue-tracker MCP server and wants
   the pack to ship safe default write holds for every team member. Meanwhile, one repository wants
   to check in a `yolo-jail.toml` requesting that a single low-risk write tool (`add_comment`) run
   without prompts — still strictly within Maya's user-scope ceiling. Choose who may declare tool
   rules and how workspace rules interact with pack defaults:

   - **A: Packs may ship defaults, and repositories may request loosening at the launch gate.**
     Packs ship safe write holds; a repository can request allowing a specific tool, which takes
     effect only if it stays within Maya's user ceiling and Maya approves it at launch.
   - **B: User and workspace rules only (no pack defaults).** Packs never declare tool filters;
     every user or repository writes its own write holds.
   - **C: Packs may ship defaults, and repositories may only tighten them.** A repository can narrow
     a pack default (`allow -> ask -> deny`), while loosening any pack default requires a host
     `yolo allow` edit by Maya.

   <!-- vantage: question id=OQ-EF5 leaning="A (Packs may ship defaults, and repositories may request loosening at the launch gate): lets teams ship safe defaults in packs while requiring explicit host approval within the user ceiling before any repository widens them." -->

   _Leaning:_ A (Packs may ship defaults, and repositories may request loosening at the launch
   gate): lets teams ship safe defaults in packs while requiring explicit host approval within the
   user ceiling before any repository widens them.

   **Answer:**
   > _(empty, fill in when decided)_

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-EF1"></a>[`OQ-EF1`](#OQ-EF1) | **Owner ruling:** Option A — external tool-filter rules match on exact tool names, globs, and write class (`read` vs. `write`), with exact names taking precedence over globs and globs over write-class fallbacks, and unannotated tools failing closed as `write`. | 2026-12-18 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3) | Unbuilt (awaits [OQ-EF2](#OQ-EF2) through [OQ-EF5](#OQ-EF5)) |
| <a id="EF-D1"></a>`EF-D1` | *Designer decision (reversible by the owner).* User scope is the hard ceiling for external tool filters: workspace rules may tighten verdicts (`allow -> ask -> deny`) and never silently widen beyond the user ceiling; when layers specify conflicting verdicts, the stricter verdict wins (`deny > ask > allow`). | 2026-12-16 | [§2](#2-settled-constraints), [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3) | Unbuilt (awaits [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5)) |
| <a id="EF-D2"></a>`EF-D2` | *Designer decision (reversible by the owner).* Declarative `[http_proxy.<name>]` loopholes (covered by route and method ceilings) and `pack-brokers-http` operation brokers (covered by `callbroker` cells) stay outside MCP tool filtering; this design governs MCP `tools/list` and `tools/call` mediation only. | 2026-12-16 | [§3](#3-consumer-scope-and-where-this-gap-lives) | Unbuilt (awaits [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5)) |
| <a id="EF-D3"></a>`EF-D3` | *Designer decision (reversible by the owner).* One pure, side-effect-free rule evaluator drives `tools/call` gating, optional `tools/list` filtering, and `yolo config check`; overlapping globs at one layer resolve to the strictest verdict, and whenever write-class rules are active, missing or non-boolean `readOnlyHint` annotations fail closed as `write`. | 2026-12-16 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3), [§4.3](#43-degenerate-inputs-failure-paths-concurrency-and-forbidden-behavior) | Unbuilt (awaits [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5)) |
| <a id="EF-D4"></a>`EF-D4` | *Designer decision (reversible by the owner).* State ownership stays single-writer: the planned host MCP proxy owns JSON-RPC mediation, `internal/brokerstore` owns pending asks and approvals, host-only `yolo allow` owns user ceilings, `yolo request` owns workspace rules, and `paths.ApprovalsDir()` owns host gate records. | 2026-12-16 | [§2](#2-settled-constraints), [§4.2](#42-effectful-shell-and-one-writer-ownership-ef-d4) | Unbuilt (awaits [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5)) |
| <a id="EF-D5"></a>`EF-D5` | *Designer decision (reversible by the owner).* Enforcement of `allow`, `ask`, and `deny` decisions lives strictly on the host outside the jail trust boundary; rendered in-jail agent config is never treated as an enforcement mechanism. | 2026-12-16 | [§2](#2-settled-constraints), [§4.2](#42-effectful-shell-and-one-writer-ownership-ef-d4) | Unbuilt (awaits [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5)) |

## 8. Queue hand-off

### Route external-tool filtering rulings into a build plan

Approving an external Model Context Protocol service for a workspace currently opens every tool on
that server at once, leaving teams with no way to allow read tools while holding or blocking
destructive writes. Because five policy and trust-boundary choices (what rules match on, the
default posture for unnamed tools, host proxy list hiding and transport scope, unattended ask
handling, and pack-default authority) belong to the owner, implementation tasks cannot be cut yet.
Once the owner rules on those five open questions, a follow-up design pass must compact the
rulings into the normative design and produce a concrete companion implementation plan so builders
never guess.

**Outcomes:**

- Compact the owner's five rulings into the settled external-tool filtering specification and mark
  it ready to plan.
- Author a companion implementation plan with ordered tasks covering rule evaluation, host proxy
  enforcement, approval waits, and config verbs.
- Update the roadmap entry to link the settled design and its build plan.

**Agent Details:**

- **Ref:**
  [this design](#fine-grained-per-workspace-filtering-for-external-model-context-protocol-tools-and-writes)
  ([OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5), [`EF-D1`](#EF-D1) through [`EF-D5`](#EF-D5)),
  [`generalized-service-sign-in.md`](generalized-service-sign-in.md#generalized-host-side-service-sign-in-register-once-at-user-scope-grant-per-jail),
  [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md#generic-mcp-form-and-url-elicitation-across-host-approvals-and-mcp-proxies),
  and [`item-idea-81b353896c.txt`](../intake/item-idea-81b353896c.txt).
- **Where:**
  [this design document](#fine-grained-per-workspace-filtering-for-external-model-context-protocol-tools-and-writes),
  [the roadmap](../plans/roadmap.md#v022-remaining-v0221-follow-ups-post-v0220--wave-1), and a new
  companion implementation plan written beside this design (named in the directive fence below).
- **Verify:**

```bash
uvx vantage-check check --strict docs/design/external-tool-filtering.md docs/design/external-tool-filtering-plan.md docs/plans/roadmap.md
uvx vantage-check index --format json
sh ~/.pi/agent/skills/design-doc/references/status-lines.sh docs/design/external-tool-filtering.md docs/design/external-tool-filtering-plan.md
```

<!-- tillr: item id="item-design-external-tool-filtering" seat="design" paths="docs/design/external-tool-filtering.md,docs/design/external-tool-filtering-plan.md,docs/plans/roadmap.md" from="item-idea-81b353896c" prose="2" -->

- **c1:** Compact the owner's rulings on [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5) into the normative body and [Decision Ledger](#7-decision-ledger) of [this design document](#fine-grained-per-workspace-filtering-for-external-model-context-protocol-tools-and-writes), remove the answered question scaffolds, and set frontmatter `status: accepted` and `stage: DECIDED`.
- **c2:** Author the new companion implementation plan beside this design with ordered build tasks covering the pure rule evaluator, host MCP proxy enforcement and `ask` lifecycle, user and workspace config schema and editing verbs, and call-site regression tests.
- **c3:** Update [the roadmap](../plans/roadmap.md#v022-remaining-v0221-follow-ups-post-v0220--wave-1) so the external-tool filtering entry links the settled design and companion plan, and verify `vantage-check` passes with zero errors and reports zero open questions on the design document.
