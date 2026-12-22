---
title: "Fine-grained per-workspace filtering for external Model Context Protocol tools and writes"
date: 2026-12-16
status: accepted
stage: DECIDED
next: "Build from the companion plan (docs/design/external-tool-filtering-plan.md), starting with Task 1, the pure evaluator"
tags: [design, mcp, permissions, service-grants, coworker]
summary: "How a workspace narrows external Model Context Protocol tools and writes on top of OQ-GS2 default-off service grants using generic allow, ask, and deny rules under a user-scope ceiling, without hardcoding vendor or service names in core; all five owner rulings (OQ-EF1 through OQ-EF5) are settled."
vantage:
  status-chip: true
depends-on:
  - generalized-service-sign-in.md#OQ-GS2
  - generic-mcp-elicitation.md
  - ../reference/scoped-broker-policy/README.md
---

# Fine-grained per-workspace filtering for external Model Context Protocol tools and writes

**Status:** 2026-12-22. All five owner rulings ([OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5)) are
settled, and designer decisions [`EF-D6`](#EF-D6) and [`EF-D7`](#EF-D7) fix the unmatched-tool
verdict and the layer resolution order the plan builds on
([§4.4](#44-layer-resolution-order-ef-d6-ef-d7)); nothing in this document is built yet. The build
hand-off is the companion [implementation plan](external-tool-filtering-plan.md), which also fixes
the config key spellings this document leaves to it. The
underlying default-off `[auth_services.*]` and `sign_in = "once"` grant layer from
[`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) is shipped in `ReadAuthServices`
(`internal/config/authservices.go`), `ResolveAuthServiceGrants`
(`internal/config/authservicegrants.go`), `ResolveMCPServerGrants`
(`internal/config/mcpservergrants.go`), and `onceServersAndWithheldOf`
(`internal/cli/run/mcpauthshare.go`). The generic host-side proxy package for the
[Model Context Protocol (MCP)](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)
(`internal/mcpproxy` from
[`generic-mcp-elicitation.md` §4](generic-mcp-elicitation.md#4-layer-2a-host-side-mcp-proxy-elicitationcreate-mediation))
is implemented as a standalone package (`internal/mcpproxy/proxy.go`,
`internal/mcpproxy/proto/proto.go`) with zero launch-path callers yet; tool-filter enforcement,
mandatory launch routing into `internal/mcpproxy`, and retirement of direct jail credential
delivery are assigned in the companion [implementation plan](external-tool-filtering-plan.md).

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
sets the pure and effectful split and failure behavior, and [§6](#6-decision-ledger) holds the five
owner rulings and designer decisions.

**Needs your ruling:** None. Every owner question is settled in the
[Decision Ledger](#6-decision-ledger).

**Reads with:**
[`generalized-service-sign-in.md`](generalized-service-sign-in.md#generalized-host-side-service-sign-in-register-once-at-user-scope-grant-per-jail)
(default-off per-workspace `[auth_services.*]` grants and consumer bindings),
[`generic-mcp-elicitation.md`](generic-mcp-elicitation.md#generic-mcp-form-and-url-elicitation-across-host-approvals-and-mcp-proxies)
(planned host-side MCP proxy `internal/mcpproxy` and Layer-1 approval broker),
[Scoped broker policy](../reference/scoped-broker-policy/README.md)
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
[Scoped broker policy: vocabulary](../reference/scoped-broker-policy/README.md#vocabulary) (**operation broker**, **cell**,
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
decisions recorded in [§6](#6-decision-ledger).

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
  [Scoped broker policy: combining ceiling and ask](../reference/scoped-broker-policy/policy-and-scopes.md#combining-ceiling-and-ask),
  accepted 2026-11-17). Untrusted workspace config (`yolo-jail.toml` and `yolo-jail.local.toml`,
  defined by `WorkspaceConfigTOMLName` and `WorkspaceLocalConfigTOMLName` in
  `internal/paths/paths.go`) may never silently widen beyond the user's host-scope ceiling; when
  both layers supply a rule, the stricter verdict wins (`deny > ask > allow`). A workspace
  rule loosens only once the host launch approval gate admits it, and never past a matching user
  rule: for a pack default by the owner's [OQ-EF5](#OQ-EF5) ruling, and for the baseline by
  designer decision [`EF-D7`](#EF-D7) ([§4.4](#44-layer-resolution-order-ef-d6-ef-d7)).
- **One verdict vocabulary and approval lifecycle** ([`EF-D4`](#EF-D4), designer decision,
  2026-12-16, reversible by the owner; reusing
  [Scoped broker policy: vocabulary](../reference/scoped-broker-policy/README.md#vocabulary) and
  [lifecycle](../reference/scoped-broker-policy/lifecycle-and-routing.md#unified-broker-lifecycle-and-budgets), accepted 2026-11-17).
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
| **Remote MCP servers** (Streamable HTTP and SSE under `mcp_servers`) | `onceServersAndWithheldOf` in `internal/cli/run/mcpauthshare.go` withholds ungranted `auth_service`-bound and `sign_in = "once"` servers; host proxy `internal/mcpproxy` ([`generic-mcp-elicitation.md` §4](generic-mcp-elicitation.md#4-layer-2a-host-side-mcp-proxy-elicitationcreate-mediation), `GME-D5`) exists standalone with zero launch-path callers yet | All-or-nothing per server (`"off"` or granted); jails still connect directly upstream until launch routing into `internal/mcpproxy` lands | **Yes (primary v1 target)** |
| **Local `stdio` MCP servers** (in-jail subprocesses under `mcp_servers`) | Spawned inside the jail from derived agent config; no host JSON-RPC boundary | Whole-server `"off"` only | **Ruled in [OQ-EF3](#OQ-EF3)** |
| **Declarative HTTP proxies** (`[http_proxy.<name>]`) | `PackFreeHTTPProxySpec` and `PackFreeHTTPProxyStanding` in `internal/config/httpproxy.go`, served by `internal/httpauthproxy/` | Already has user-ceiling and workspace-narrowing (`[requests.http_proxy.<name>]`) `allowed_routes` and `allowed_methods` | **No ([`EF-D2`](#EF-D2))**: HTTP route and method ceilings already own this surface |
| **HTTP pack operation brokers** (`pack-brokers-http`) | `internal/callbroker/` | Already has classified `read` and `write` cells and scoped ceilings ([Scoped broker policy: policy model](../reference/scoped-broker-policy/policy-and-scopes.md)) | **No ([`EF-D2`](#EF-D2))**: operation brokers already own this surface |
| **Agent-bundled third-party connectors** (riding on inference login) | Bypasses `mcp_servers` | None yet | **No**: owned by [`agent-bundled-connector-filtering.md`](agent-bundled-connector-filtering.md#filtering-agent-bundled-third-party-connectors-that-piggyback-on-provider-inference-auth) |

Two properties of MCP make tool filtering distinct from HTTP routes or command-line classifiers:
every MCP tool carries a server-defined `name`, and MCP servers may attach
`annotations.readOnlyHint` to declare whether a tool mutates external state. Neither signal is
sufficient on its own (server updates rename tools, and annotations are self-reported), which is
why the [OQ-EF1](#OQ-EF1) ruling matches on both, with a missing annotation failing closed as
`write`.

## 4. Architecture: pure evaluator, effectful host shell, and failure modes

### 4.1 Pure evaluation separated from effectful mediation ([`EF-D3`](#EF-D3))

Policy evaluation is a pure, side-effect-free function taking the frozen policy layers and one
tool descriptor and returning a verdict (`allow`, `ask`, or `deny`) plus the winning rule source
([`EF-D3`](#EF-D3), designer decision, 2026-12-16, reversible by the owner):

```text
Evaluate(policyLayers, toolName, annotations) -> (Verdict, MatchedRule)
```

Five structural invariants, fixed by the owner rulings and the designer decisions in
[§4.4](#44-layer-resolution-order-ef-d6-ef-d7), govern the evaluator:

1. **Matching dimensions and specificity within a layer ([OQ-EF1](#OQ-EF1)):** Rules match on exact
   tool names, globs, and write class (`read` vs. `write`), with exact names taking precedence over
   globs and globs taking precedence over write-class fallbacks within the same layer. If multiple
   globs match at the same specificity, the strictest verdict wins (`deny > ask > allow`) so rule
   ordering never silently weakens a deny.
2. **Fail-closed annotation classification ([OQ-EF1](#OQ-EF1)):** A tool is classified as `read`
   only when `annotations.readOnlyHint` is explicitly boolean `true`; missing, null, or non-boolean
   annotations fail closed as `write`.
3. **Ceiling across layers and pack defaults ([`EF-D1`](#EF-D1), [OQ-EF5](#OQ-EF5)):** The user
   ceiling bounds the resolved verdict. Packs may ship default tool-filter rules (such as write
   holds), and a workspace's `yolo-jail.toml` may tighten any rule or request loosening a pack
   default at the host launch approval gate, strictly within the user's host ceiling. Designer
   decision [`EF-D7`](#EF-D7) extends the same gate to loosening the baseline and gives the exact
   order in [§4.4](#44-layer-resolution-order-ef-d6-ef-d7).
4. **Unmatched-tool baseline and opt-in strict mode ([OQ-EF2](#OQ-EF2)):** By default, tools on an
   approved server that no effective config rule governs (no matching user rule, and no workspace
   rule that applies) allow `read` (`readOnlyHint = true`) and
   require explicit configuration/approval for `write` and unannotated tools, which the evaluator
   expresses as an `ask` baseline ([`EF-D6`](#EF-D6)). A config option lets an operator disable
   this read-only escape hatch (strict mode) so every unmatched tool, including read-only ones, is
   refused (`deny`) until an effective config rule names it. A pack default is not config, and
   an unadmitted workspace loosening proposal is not yet effective
   ([§4.4](#44-layer-resolution-order-ef-d6-ef-d7)).
5. **List preservation and transport scope ([OQ-EF3](#OQ-EF3)):** By default, the host proxy leaves
   `tools/list` untouched (no rewriting of tool catalogs or descriptions) and enforces rules on
   `tools/call`; an opt-in config option lets an operator strip denied tools from `tools/list`. First
   release covers remote Streamable HTTP / SSE servers, with local `stdio` subprocess mediation
   deferred to a follow-up slice.

Sharing one pure function between live proxy mediation and `yolo config check` guarantees that
validated and enforced verdicts cannot diverge.

### 4.2 Effectful shell and one-writer ownership ([`EF-D4`](#EF-D4))

Every stateful component has one writer ([`EF-D4`](#EF-D4), designer decision, 2026-12-16,
reversible by the owner):

| State or effect | Single owner | Boundary |
| :--- | :--- | :--- |
| Live `tools/call` (and opt-in `tools/list` stripping per [OQ-EF3](#OQ-EF3)) JSON-RPC interception | Host MCP proxy (`internal/mcpproxy`, served behind `svcendpoint` and the loopback HTTP/SSE adapter per [`GME-D5`](generic-mcp-elicitation.md#GME-D5); launch wiring assigned in the companion plan) | Host only; jail never holds upstream bearer token or bypasses the proxy ([`EF-D5`](#EF-D5)) |
| Pending `ask` requests, one-use or timed approvals, and wait lifecycle (reusing the standard broker lifecycle per [OQ-EF4](#OQ-EF4)) | `internal/brokerstore` (reusing [Scoped broker policy: approvals](../reference/scoped-broker-policy/approvals-and-facts.md) and [lifecycle](../reference/scoped-broker-policy/lifecycle-and-routing.md#unified-broker-lifecycle-and-budgets)) | Host only; answered via `yolo approve`, desktop notification, or browser queue |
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
  ([Scoped broker policy: approvals](../reference/scoped-broker-policy/approvals-and-facts.md#current-values)),
  refusing excess concurrent asks explicitly rather than flooding the human. Unattended `ask` calls
  follow the exact same broker lifecycle with no separate path ([OQ-EF4](#OQ-EF4)).
- **Forbidden behavior:** Core must never name a vendor or service, never read or trust an in-jail
  copy of the filter policy, never cache a pre-filter `allow` across a tool rename, and never
  silently allow a call when no approver can answer.

### 4.4 Layer resolution order ([`EF-D6`](#EF-D6), [`EF-D7`](#EF-D7))

The owner rulings leave two points a build plan would otherwise guess: the verdict for a tool no
config rule names, and how the layers combine. Both are settled here as designer decisions
(2026-12-18) that the owner may overturn.

**Effective config rules, and the fallback.** The [OQ-EF2](#OQ-EF2) ruling sets a default for
"unmatched" tools, and says that writes, and in strict mode every tool, "require explicit config".
The design reads *explicit config* as a rule the operator wrote, and separates two roles:

- An **effective config rule** is a rule that actually governs the call. A matching user-scope rule
  (`~/.config/yolo-jail/config.toml`, host only) is always effective, because user scope is
  trusted. A matching workspace rule (`yolo-jail.toml` or `yolo-jail.local.toml`) is untrusted, so
  it is only a **proposal** until it applies: it becomes effective when it tightens the floor `F`,
  or when the host launch approval gate has admitted it as a loosening (step 3 below). An
  unadmitted loosening proposal is not effective config. A pack default is not operator config at
  all and can only tighten ([OQ-EF5](#OQ-EF5)).
- The **fallback** ([`EF-D6`](#EF-D6)), which this document also calls the baseline, is the
  [OQ-EF2](#OQ-EF2) default by write class. It plays
  two parts in the algorithm. With no matching user rule, it is the start `S` against which the
  floor `F` is built and every workspace proposal is compared (steps 1–3). And it is the verdict
  that governs a call (tightened by any pack default) whenever no effective config rule applies.
  Comparing a proposal against the fallback does not make the proposal effective, so the fallback
  still governs when that proposal is unadmitted.

**The fallback follows the two halves of the [OQ-EF2](#OQ-EF2) ruling ([`EF-D6`](#EF-D6)).**

- **Default mode:** a `read` tool gets `allow`, and a `write` or unannotated tool gets `ask`. The
  call files a pending request through `internal/brokerstore` (the approval half), and an effective
  config rule settles it ahead of time (the config half).
- **Strict mode:** every tool, `read` included, gets `deny`. An approval would let a tool run
  without the config rule the ruling requires, so strict mode offers no `ask`. The refusal names
  both ways to add an effective rule: `yolo allow` for a user-scope rule, or `yolo request` for a
  workspace rule that the host launch approval gate then admits.

**One resolution order ([`EF-D7`](#EF-D7)).** For one tool call, `Evaluate` first picks the winning
rule inside each layer by the [OQ-EF1](#OQ-EF1) specificity (exact name, then glob, then write
class; strictest verdict at a tie). Call the winners `U` (user scope), `P` (the stricter of every
matching pack default) and `W` (workspace). It then works in four steps:

1. **Start `S`.** If `U` matches, `S` is `U`: a user rule is an effective config rule from a
   trusted scope, so it replaces the fallback. Otherwise `S` is the [`EF-D6`](#EF-D6) fallback,
   whatever any workspace rule proposes.
2. **Floor `F`.** `F` is the stricter of `S` and `P` when a pack default matches, else `S`. A pack
   default only ever tightens, and a user rule never loosens a pack default, because the
   [`EF-D1`](#EF-D1) stricter-wins rule holds between those two layers. A pack that could loosen
   would be a widening path that skips the host gate, because a workspace may select shipped packs
   ([`workspace-packs.md`](../reference/workspace-packs.md)).
3. **Workspace rule `W`, compared against `F`:**
   - `W` stricter than `F` is a tightening and applies at once.
   - `W` looser than `F` is a loosening request. It applies only after the host launch approval
     gate admits it and records it under `paths.ApprovalsDir()`. An unadmitted request has no
     effect: the result stays `F`, and launch output and `yolo config check` name the pending
     request and the step that admits it.
   - `W` equal to `F`, or no matching `W`, leaves `F`.
4. **Ceiling.** If `U` matches, the final verdict is the stricter of the step 3 result and `U`
   ([`EF-D1`](#EF-D1)), so an admitted request never passes a user rule. With no matching user rule,
   user scope adds nothing beyond the [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) grant. An
   absent ceiling does not mean `deny` here, unlike operation brokers
   ([Scoped broker policy: combining ceiling and ask](../reference/scoped-broker-policy/policy-and-scopes.md#combining-ceiling-and-ask)),
   because that reading would contradict the [OQ-EF2](#OQ-EF2) ruling that unmatched reads are
   allowed by default.

**Who authorized each loosening.** Only two things make a verdict looser than the baseline or a
pack default, and they have different authors:

- A workspace request admitted at the host gate may loosen a **pack default**. This is the owner's
  [OQ-EF5](#OQ-EF5) ruling.
- A workspace request admitted at the host gate may loosen the **baseline**, and a matching user
  rule replaces the baseline outright. Both are this design's [`EF-D7`](#EF-D7), a designer
  decision the owner may overturn. It follows from the [OQ-EF2](#OQ-EF2) words "explicit config"
  (an operator rule is what settles a write) and from [`EF-D1`](#EF-D1) (an untrusted workspace
  rule never widens without the host gate).

A workspace rule is judged against `F` alone, so it is a tightening or a loosening request, never
both, and no user rule can make an unadmitted request take effect. Worked cases for the plan's
evaluator tests. The baseline column is the [`EF-D6`](#EF-D6) fallback, which is `S` when no
user rule matches. A row's final verdict comes from the fallback exactly when it has no matching
`U` and its `W` is absent or unadmitted:

| Baseline | `P` (pack) | `U` (user) | `W` (workspace) | Admitted? | `F` | Final |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `ask` (write) | `deny` | none | `ask` | no | `deny` | `deny` (an unadmitted request has no effect) |
| `ask` (write) | `deny` | none | `ask` | yes | `deny` | `ask` |
| `ask` (write) | `deny` | `allow` | `ask` | no | `deny` | `deny` (a user rule never loosens a pack default) |
| `ask` (write) | `deny` | `allow` | `ask` | yes | `deny` | `ask` |
| `ask` (write) | none | `allow` | none | not applicable | `allow` | `allow` (a user rule replaces the baseline) |
| `ask` (write) | none | `ask` | `allow` | yes | `ask` | `ask` (capped by `U`) |
| `allow` (read) | none | `deny` | none | not applicable | `deny` | `deny` |
| `deny` (strict, read) | none | none | `allow` | no | `deny` | `deny` (the refusal names `yolo allow` and `yolo request`) |
| `deny` (strict, read) | none | none | `allow` | yes | `deny` | `allow` |
| `deny` (strict, read) | none | `allow` | none | not applicable | `allow` | `allow` (a user rule is the explicit config strict mode asks for) |

The two switches the rulings add combine the same way. Strict mode ([OQ-EF2](#OQ-EF2)) is on when
either scope turns it on, and a workspace cannot turn off a user-scope strict mode. `tools/list`
hiding ([OQ-EF3](#OQ-EF3)) is on when either scope turns it on, because it only changes what the
agent is shown, never what `tools/call` permits. Key spellings belong to the companion plan,
following the existing `yolo config-ref` conventions and reachable through `yolo allow` (user
scope) and `yolo request` (workspace scope).

## 5. What done looks like

Once the settled design is built, an operator can verify the feature by checking five observable
outcomes:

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

## 6. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-EF1"></a>[`OQ-EF1`](#OQ-EF1) | **Owner ruling:** Option A — external tool-filter rules match on exact tool names, globs, and write class (`read` vs. `write`), with exact names taking precedence over globs and globs over write-class fallbacks, and unannotated tools failing closed as `write`. | 2026-12-18 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3) | Unbuilt |
| <a id="OQ-EF2"></a>[`OQ-EF2`](#OQ-EF2) | **Owner ruling:** By default, unmatched tools on an approved server allow `read` (`readOnlyHint = true`) and require explicit config/approval for `write` and unannotated tools; provide a config option to disable that read-only escape hatch so every tool (including read-only ones) requires explicit config rules. | 2026-12-18 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3), [§4.3](#43-degenerate-inputs-failure-paths-concurrency-and-forbidden-behavior) | Unbuilt |
| <a id="OQ-EF3"></a>[`OQ-EF3`](#OQ-EF3) | **Owner ruling:** Leave `tools/list` untouched by default (do not rewrite tool catalogs or descriptions; enforce on `tools/call` for remote servers first in v1), and provide an opt-in config option to hide/remove denied tools from `tools/list`. | 2026-12-18 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3), [§4.2](#42-effectful-shell-and-one-writer-ownership-ef-d4) | Unbuilt |
| <a id="OQ-EF4"></a>[`OQ-EF4`](#OQ-EF4) | **Owner ruling:** Reuse the exact same established broker lifecycle ([Scoped broker policy: approvals](../reference/scoped-broker-policy/approvals-and-facts.md) and [lifecycle](../reference/scoped-broker-policy/lifecycle-and-routing.md#unified-broker-lifecycle-and-budgets): hold briefly and leave a pending request in `yolo approve`) with no separate unattended path. | 2026-12-18 | [§4.2](#42-effectful-shell-and-one-writer-ownership-ef-d4), [§4.3](#43-degenerate-inputs-failure-paths-concurrency-and-forbidden-behavior) | Unbuilt |
| <a id="OQ-EF5"></a>[`OQ-EF5`](#OQ-EF5) | **Owner ruling:** Option A — packs may ship default tool-filter rules (such as write holds), and repositories may request loosening a pack default at the host launch approval gate, strictly within the user's host ceiling. | 2026-12-18 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3) | Unbuilt |
| <a id="EF-D1"></a>`EF-D1` | *Designer decision (reversible by the owner).* User scope is the hard ceiling for external tool filters: workspace rules may tighten verdicts (`allow -> ask -> deny`) and never silently widen beyond the user ceiling; when layers specify conflicting verdicts, the stricter verdict wins (`deny > ask > allow`). An admitted workspace request may loosen a pack default (the owner's [OQ-EF5](#OQ-EF5) ruling) or the baseline (designer decision [`EF-D7`](#EF-D7)), never past a matching user rule. | 2026-12-16 | [§2](#2-settled-constraints), [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3) | Unbuilt |
| <a id="EF-D2"></a>`EF-D2` | *Designer decision (reversible by the owner).* Declarative `[http_proxy.<name>]` loopholes (covered by route and method ceilings) and `pack-brokers-http` operation brokers (covered by `callbroker` cells) stay outside MCP tool filtering; this design governs MCP `tools/list` and `tools/call` mediation only. | 2026-12-16 | [§3](#3-consumer-scope-and-where-this-gap-lives) | Unbuilt |
| <a id="EF-D3"></a>`EF-D3` | *Designer decision (reversible by the owner).* One pure, side-effect-free rule evaluator drives `tools/call` gating, opt-in `tools/list` filtering, and `yolo config check`; overlapping globs at one layer resolve to the strictest verdict, and missing or non-boolean `readOnlyHint` annotations fail closed as `write`. | 2026-12-16 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3), [§4.3](#43-degenerate-inputs-failure-paths-concurrency-and-forbidden-behavior) | Unbuilt |
| <a id="EF-D4"></a>`EF-D4` | *Designer decision (reversible by the owner).* State ownership stays single-writer: the planned host MCP proxy owns JSON-RPC mediation, `internal/brokerstore` owns pending asks and approvals, host-only `yolo allow` owns user ceilings, `yolo request` owns workspace rules, and `paths.ApprovalsDir()` owns host gate records. | 2026-12-16 | [§2](#2-settled-constraints), [§4.2](#42-effectful-shell-and-one-writer-ownership-ef-d4) | Unbuilt |
| <a id="EF-D5"></a>`EF-D5` | *Designer decision (reversible by the owner).* Enforcement of `allow`, `ask`, and `deny` decisions lives strictly on the host outside the jail trust boundary; rendered in-jail agent config is never treated as an enforcement mechanism. | 2026-12-16 | [§2](#2-settled-constraints), [§4.2](#42-effectful-shell-and-one-writer-ownership-ef-d4) | Unbuilt |
| <a id="EF-D6"></a>`EF-D6` | *Designer decision (reversible by the owner).* The [OQ-EF2](#OQ-EF2) fallback is `allow` for `read` and `ask` for `write` or unannotated tools in default mode, and `deny` for every tool in strict mode, with a refusal naming `yolo allow` and `yolo request`, because an approval would let a tool run without the config rule the ruling requires. The fallback governs a call whenever no effective config rule applies: no matching user rule, and no workspace rule that tightens or has been admitted at the host gate (a pack default is not config). With no matching user rule it is also the start against which workspace proposals are compared, which does not make an unadmitted proposal effective. | 2026-12-18 | [§4.1](#41-pure-evaluation-separated-from-effectful-mediation-ef-d3), [§4.4](#44-layer-resolution-order-ef-d6-ef-d7) | Unbuilt |
| <a id="EF-D7"></a>`EF-D7` | *Designer decision (reversible by the owner).* Layers resolve in four steps: start `S` is a matching user rule, else the baseline; floor `F` is the stricter of `S` and any matching pack default (a user rule never loosens a pack default); a workspace rule judged against `F` applies at once if stricter and only once the host launch approval gate admits it if looser (an unadmitted request has no effect); the result is capped by any matching user rule. The owner's [OQ-EF5](#OQ-EF5) ruling authorizes gated loosening of a pack default; extending the gate to loosening the baseline, and letting a user rule replace the baseline, are this decision's. An absent user rule adds nothing beyond the [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) grant. Strict mode and `tools/list` hiding are on when either scope enables them. | 2026-12-18 | [§4.4](#44-layer-resolution-order-ef-d6-ef-d7) | Unbuilt |

## 7. Queue hand-off

### Route external-tool filtering rulings into a build plan

Approving an external Model Context Protocol service for a workspace currently opens every tool on
that server at once, leaving teams with no way to allow read tools while holding or blocking
destructive writes. The owner has ruled on all five policy and trust-boundary choices (what
rules match on, the default posture for unnamed tools, host proxy list hiding and transport scope,
unattended ask handling, and pack-default authority), recorded as [OQ-EF1](#OQ-EF1) through
[OQ-EF5](#OQ-EF5) in the [Decision Ledger](#6-decision-ledger), and designer decisions
[`EF-D6`](#EF-D6) and [`EF-D7`](#EF-D7) fix the unmatched-tool verdict and the layer resolution
order ([§4.4](#44-layer-resolution-order-ef-d6-ef-d7)). Nothing remains for the owner; the work left
is a concrete companion implementation plan so builders never guess, and a truthful roadmap entry.

**Outcomes:**

- Confirm the owner's five rulings are compacted into the settled external-tool filtering
  specification and that it is marked ready to plan (done in the body and ledger as of 2026-12-18).
- Author a companion implementation plan with ordered tasks covering rule evaluation, host proxy
  enforcement, approval waits, and config verbs.
- Update the roadmap entry to link the settled design and its build plan.

**Agent Details:**

- **Ref:**
  [this design](#fine-grained-per-workspace-filtering-for-external-model-context-protocol-tools-and-writes)
  ([OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5), [`EF-D1`](#EF-D1) through [`EF-D7`](#EF-D7)),
  [`generalized-service-sign-in.md`](generalized-service-sign-in.md#generalized-host-side-service-sign-in-register-once-at-user-scope-grant-per-jail),
  [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md#generic-mcp-form-and-url-elicitation-across-host-approvals-and-mcp-proxies),
  and [`item-idea-81b353896c.txt`](../intake/item-idea-81b353896c.txt).
- **Where:**
  [this design document](#fine-grained-per-workspace-filtering-for-external-model-context-protocol-tools-and-writes),
  [the roadmap](../plans/roadmap.md#v0260--later-ranked-backlog-and-external-witnesses), and a new
  companion implementation plan written beside this design (named in the directive fence below).
- **Verify:**

```bash
uvx vantage-check check --strict docs/design/external-tool-filtering.md docs/design/external-tool-filtering-plan.md docs/plans/roadmap.md
uvx vantage-check index --format json
sh ~/.pi/agent/skills/design-doc/references/status-lines.sh docs/design/external-tool-filtering.md docs/design/external-tool-filtering-plan.md
```

<!-- tillr: item id="item-design-external-tool-filtering" seat="design" paths="docs/design/external-tool-filtering.md,docs/design/external-tool-filtering-plan.md,docs/plans/roadmap.md" from="item-idea-81b353896c" prose="2" -->

- **c1:** Compact the owner's rulings on [OQ-EF1](#OQ-EF1) through [OQ-EF5](#OQ-EF5) into the normative body and [Decision Ledger](#6-decision-ledger) of [this design document](#fine-grained-per-workspace-filtering-for-external-model-context-protocol-tools-and-writes), remove the answered question scaffolds, and set frontmatter `status: accepted` and `stage: DECIDED`.
- **c2:** Author the new companion implementation plan beside this design with ordered build tasks covering the pure rule evaluator (including the [§4.4](#44-layer-resolution-order-ef-d6-ef-d7) resolution order, strict mode, and opt-in `tools/list` hiding), host MCP proxy enforcement and `ask` lifecycle, pack manifest default rules, user and workspace config schema and editing verbs, and call-site regression tests.
- **c3:** Update [the roadmap](../plans/roadmap.md#v0260--later-ranked-backlog-and-external-witnesses) so the external-tool filtering entry links the settled design and companion plan, and verify `vantage-check` passes with zero errors and reports zero open questions on the design document.
