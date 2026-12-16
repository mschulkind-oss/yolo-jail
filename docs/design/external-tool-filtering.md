---
title: "Fine-grained per-workspace filtering for external Model Context Protocol tools and writes"
date: 2026-12-16
status: draft
stage: DESIGN
next: "Rule OQ-EF1 through OQ-EF5 (matching model, unnamed-tool default posture, list hiding and transport scope, unattended ask handling, and pack-default authority) before writing the companion implementation plan"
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

**Status:** 2026-12-16. Initial design drafted from saved idea
[`item-idea-81b353896c.txt`](../intake/item-idea-81b353896c.txt). Nothing in this document is
built yet; five owner rulings are owed ([OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5)). The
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

**Needs your ruling:** [OQ-EF1](#OQ-EF1) (matching model), [OQ-EF2](#OQ-EF2) (unnamed-tool default posture), [OQ-EF3](#OQ-EF3) (`tools/list` hiding and transport scope), [OQ-EF4](#OQ-EF4) (unattended `ask` handling), and [OQ-EF5](#OQ-EF5) (pack defaults and ceiling boundary).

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

1. **Specificity within a layer:** whichever matching dimensions [OQ-EF1](#OQ-EF1) selects (exact
   names, globs, write class, or a combination), more specific rules take precedence over broader
   ones within the same layer. If multiple globs match at the same specificity, the strictest
   verdict wins (`deny > ask > allow`) so rule ordering never silently weakens a deny.
2. **Fail-closed annotation classification:** whenever write-class rules are active under
   [OQ-EF1](#OQ-EF1) or [OQ-EF2](#OQ-EF2), a tool is classified as `read` only when
   `annotations.readOnlyHint` is explicitly boolean `true`; missing, null, or non-boolean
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

Once [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5) are ruled and built, an operator can verify the
feature by checking five observable outcomes:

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

1. 💬 **OQ-EF1: What should external tool-filter rules match on?**

   Sam grants a workspace a remote tracker server with twenty read tools and ten write tools. Sam
   launches a jail and asks the agent to triage open tickets. Today, all thirty tools open at once,
   while server updates rename tools and read-only hints are self-reported. That forces a choice
   over what Sam writes rules against.

   - **A: Names and write class.** Sam allows, asks, or denies tools by name or wildcard, with a
     read vs. write fallback (unannotated tools act as writes). Renamed tools stay guarded.
   - **B: Names only.** Sam writes exact or wildcard names; hints are ignored. Renamed tools drop
     to the server default.
   - **C: Write class only.** Sam sets read vs. write postures only; individual tools cannot be
     singled out.

   <!-- vantage: question id=OQ-EF1 leaning="A (Names and write class): covers per-tool overrides while keeping renamed tools guarded by the write-class fallback." -->

   _Leaning:_ A (Names and write class): covers per-tool overrides while keeping renamed tools
   guarded by the write-class fallback.

   **Answer:**
   > _(empty, fill in when decided)_

2. 💬 **OQ-EF2: What should unnamed tools on an approved server do by default?**

   Sam approves a remote docs server for a teammate's workspace without writing tool rules yet.
   The teammate launches a jail and starts an editing session. Today, every tool on that server
   runs immediately once the server is granted. That forces a choice over unnamed tools.

   - **A: Allow reads, ask for writes.** Read-only tools run immediately; write or unclassified
     tools pause for Sam's approval. Writes stay guarded at the cost of a first-write prompt.
   - **B: Allow every tool.** Matches today until rules are added. Zero prompts, zero default
     write guard.
   - **C: Deny unnamed tools.** Every tool fails until Sam adds a rule. Strictest default,
     heaviest setup.

   <!-- vantage: question id=OQ-EF2 leaning="A (Allow reads, ask for writes): keeps read tools frictionless after a workspace approves a server while holding mutating or unclassified tools for confirmation." -->

   _Leaning:_ A (Allow reads, ask for writes): keeps read tools frictionless after a workspace
   approves a server while holding mutating or unclassified tools for confirmation.

   **Answer:**
   > _(empty, fill in when decided)_

3. 💬 **OQ-EF3: Should denied tools disappear from the agent's tool list, and should local subprocess servers wait?**

   Sam denies delete tools on an approved remote server and uses a local subprocess server in
   another workspace. Sam starts a jail session. Today, the agent sees every remote tool listed
   and local subprocesses bypass the host. That forces two first-release boundaries.

   - **A: Hide denied remote tools; remote servers only at first.** The agent never sees denied
     tools and wastes no turns; local subprocesses wait.
   - **B: Keep full tool lists; remote servers only at first.** The agent sees denied tools and
     gets a refusal message when calling one.
   - **C: Cover local subprocess servers at first too.** Sam's rules govern local subprocess
     servers alongside remote servers, delaying the first release.

   <!-- vantage: question id=OQ-EF3 leaning="A (Hide denied remote tools; remote servers only at first): stops agents from wasting turns on denied tools without blocking the first release on host-proxying local subprocess servers." -->

   _Leaning:_ A (Hide denied remote tools; remote servers only at first): stops agents from wasting
   turns on denied tools without blocking the first release on host-proxying local subprocess
   servers.

   **Answer:**
   > _(empty, fill in when decided)_

4. 💬 **OQ-EF4: What happens when a held write runs with no human approval screen open?**

   Maya starts an unattended jail run overnight with no desktop notifications or browser approval
   queue open. The agent calls a write tool ruled as ask. Today, no external tool confirmation
   path exists. That leaves a choice between waiting briefly for an approver or refusing
   immediately.

   - **A: Hold briefly and leave a pending request.** The call waits up to 30 seconds, then fails
     naming the pending request and approval command so Maya can still answer later.
   - **B: Refuse immediately.** The agent gets an instant error naming the command to allow the
     tool, with no pending request filed.

   <!-- vantage: question id=OQ-EF4 leaning="A (Hold briefly and leave a pending request): matches the existing broker lifecycle so a human can still answer in yolo approve without hanging unattended runs forever." -->

   _Leaning:_ A (Hold briefly and leave a pending request): matches the existing broker lifecycle
   so a human can still answer in `yolo approve` without hanging unattended runs forever.

   **Answer:**
   > _(empty, fill in when decided)_

5. 💬 **OQ-EF5: May packs ship default tool rules, and may a workspace ask to loosen a default?**

   Maya's team publishes an internal pack for a shared tracker server, and a repository checks in
   workspace tool rules. Maya launches a jail there. Today, no pack or workspace tool rules exist,
   while user config stays the hard ceiling. That leaves a choice on defaults and workspace
   requests.

   - **A: Pack defaults plus gated workspace requests.** Packs ship write holds; a repository can
     ask to allow one write tool at Maya's launch approval prompt within her ceiling.
   - **B: User and workspace rules only.** Packs carry no tool rules, so teams repeat write holds
     per repository.
   - **C: Strict workspace narrowing only.** Repositories only tighten rules; loosening needs a
     host user edit.

   <!-- vantage: question id=OQ-EF5 leaning="A (Pack defaults plus gated workspace requests): lets packs ship safe write holds without letting an untrusted repository silently widen past user approval." -->

   _Leaning:_ A (Pack defaults plus gated workspace requests): lets packs ship safe write holds
   without letting an untrusted repository silently widen past user approval.

   **Answer:**
   > _(empty, fill in when decided)_

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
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
