---
title: "User-defined remote MCP servers belong behind one workspace opt-in and approval gate"
date: 2026-12-26
status: draft
stage: DESIGN
next: "Rule OQ-MCO1, OQ-MCO2, OQ-MCO3, and OQ-MCO4 — remote gating scope, global always eligibility, unified mcp_servers opt-in for auth_service-bound servers, and approved non-header agent behavior wait on the owner"
depends-on:
  - generalized-service-sign-in.md
  - mcp-auth-sharing.md
tags: [design, mcp, approvals, config, auth, packs]
summary: "Couples user-level remote MCP server config projection to per-workspace opt-in and human approval so unapproved jails receive neither server config nor auth routes, fixes HEAD's auth_service/header-route and live-revocation gaps, and files four owner rulings on classification scope, global always eligibility, opt-in namespace unification, and approved non-header agent behavior."
vantage:
  status-chip: true
---

# User-defined remote MCP servers belong behind one workspace opt-in and approval gate

**Status:** 2026-12-26. Nothing built. Evidence verified at `c7782dcf6`. Intake saved at [`item-idea-136f52b076.txt`](../intake/item-idea-136f52b076.txt).

> **In short.** Today `yolo` withholds host-brokered MCP auth tokens from unapproved jails while still projecting every user-level remote MCP server into every jail's agent config. Coupling config projection and broker auth admission behind one pure launch filter turns both into a single all-or-nothing capability grant across every agent pack.

**Why it matters.** Unrelated personal and open-source jails receive work MCP servers in their rendered `mcp.json` files and nag `needs sign-in` on every startup, while config delivery and auth authority drift apart across two disconnected code paths.

**The shape.** One pure launch planner derives both the jail's delivered `YOLO_MCP_SERVERS` table and the broker's `share.Once` set from the same approved workspace grants, reusing the standing `yolo request` / `yolo allow` / workspace approval gate flow.

**Cost.** Existing user-level remote MCP entries stop appearing in jails automatically; each workspace must request or declare a covered server and receive explicit human approval before it is projected.

**Start at [§2](#2-proposed-architecture-one-pure-filter-one-approval-gate-and-one-writer-boundaries)** — the unified pure filter and approval boundary. Everything else falls out of it.

**Needs your ruling:** [OQ-MCO1](#OQ-MCO1), [OQ-MCO2](#OQ-MCO2), [OQ-MCO3](#OQ-MCO3), [OQ-MCO4](#OQ-MCO4).

**Reads with:** [`generalized-service-sign-in.md`](generalized-service-sign-in.md) (owner ruling [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) on default-off workspace grants), [`mcp-auth-sharing.md`](mcp-auth-sharing.md) (header routing and [`OQ-MA8`](mcp-auth-sharing.md#decision-ledger) / [`OQ-MA9`](mcp-auth-sharing.md#decision-ledger)), [`workspace-mcp-sources.md`](workspace-mcp-sources.md) (native repository MCP files stay untouched).

---

## 1. What exists today — and why config delivery and auth grants come apart

On 2026-12-26, the owner ruled (quoted verbatim from [`item-idea-136f52b076.txt`](../intake/item-idea-136f52b076.txt)):

> User-defined remote/authenticated MCP servers (e.g. `atlassian`, `hs-observability-preprod`, `hs-observability-prod`, `slack`) must follow Option 2: define once in user config, opt-in per workspace with explicit human approval, and deliver server config + auth all-or-nothing.

The saved ruling requires each workspace to request or declare a covered user-defined server and receive explicit human approval before that server is projected into the jail. Half of that architecture already exists on `HEAD` (`c7782dcf6`) from [`generalized-service-sign-in.md`](generalized-service-sign-in.md) ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) and `GS-D5`). What breaks today is that **server config delivery** and **shared auth admission** run as two disconnected pipelines.

### 1.1 The two-path split on `HEAD`

1. **Path 1 — Unconditional server config projection:**
   - [`mcpcompose.go`](../../internal/packload/mcpcompose.go#L101-L141) (`ComposeMCPServers`) overlays user and workspace `mcp_servers` on top of selected packs' `[[mcp]]` declarations without consulting any grant or approval record.
   - Container launches (`jailMCPServers` in [`assemble.go`](../../internal/cli/run/assemble.go#L1592-L1595) via [`sessioninputs.go`](../../internal/cli/run/sessioninputs.go#L54-L68)) and `macos-user` launches ([`runplan.go`](../../internal/macosuser/runplan.go#L1014-L1026)) serialize that entire composed table into `YOLO_MCP_SERVERS`.
   - Every consumer pack — Pi ([`packs/pi/derive.lua`](../../packs/pi/derive.lua#L1990-L2061)), Claude ([`packs/claude/derive.lua`](../../packs/claude/derive.lua#L763-L800)), Codex ([`packs/codex/derive.lua`](../../packs/codex/derive.lua#L407-L439)), OpenCode ([`packs/opencode/derive.lua`](../../packs/opencode/derive.lua#L603-L623)), Copilot ([`packs/copilot/derive.lua`](../../packs/copilot/derive.lua#L17-L31)), and AGY ([`packs/agy/derive.lua`](../../packs/agy/derive.lua#L23-L37)) — projects every entry in `ctx.mcp_servers` into the agent's own config file.
2. **Path 2 — Default-off auth withholding (disconnected from Path 1):**
   - [`mcpauthshare.go`](../../internal/cli/run/mcpauthshare.go#L249-L313) (`onceServersAndWithheldOf`) checks `GrantedAuthServices` (for `auth_service`-bound servers) and `GrantedMCPServers` (for plain `sign_in = "once"` servers) and excludes ungranted servers from the broker's `share.Once` set.
   - Its withheld lists (`WithheldAuthServices`, `WithheldMCPServers`) feed only stderr notices in [`mcpauthnotice.go`](../../internal/cli/run/mcpauthnotice.go#L51-L56) and read-only status output in [`mcpauthstatus.go`](../../internal/cli/mcpauthstatus.go#L97). They never remove a server from `YOLO_MCP_SERVERS`.
   - Inside the jail, `mcpOneSignIn` ([`derive.go`](../../internal/agentcfg/luahook/derive.go#L1275-L1295)) asks `mcpsignin.HeaderRoute` ([`headerroute.go`](../../internal/mcpsignin/headerroute.go#L6-L38)) whether the server belongs to this launch's `share.Once`. For an ungranted server, `HeaderRoute` rejects the header command, prints a native-plain warning, and leaves the server in `ctx.mcp_servers`.
   - `pi_mcp_servers` then writes a plain remote OAuth entry into `~/.pi/agent/mcp.json` and `~/.config/mcp/mcp.json`. Pi starts up in an unrelated repo and prints `MCP servers need attention: <server>: needs sign-in` on every boot.

### 1.2 Five adjacent gaps on `HEAD` that undermine all-or-nothing delivery

Closing only the `YOLO_MCP_SERVERS` leak leaves five concrete defects in the current tree:

- **Plain remote user servers bypass grants completely:** A user server with only `url = "https://..."` (default `sign_in = "per_agent"`, no `auth_service`) is never checked by `onceServersAndWithheldOf` and is refused by `mcpServerGrantable` ([`mcpservers_verbs.go`](../../internal/cli/mcpservers_verbs.go#L30-L56)). Modern MCP servers use dynamic OAuth discovery from a bare URL, so they still leak and trigger `needs sign-in` unless covered by [`OQ-MCO1`](#OQ-MCO1).
- **Inherited `always` ceiling bypasses workspace opt-in and human approval:** [`mcpservergrants.go`](../../internal/config/mcpservergrants.go#L43-L81) and [`mcpservers_verbs.go`](../../internal/cli/mcpservers_verbs.go#L18-L21) inherit `[allow.mcp_servers].always` from `auth_services`, which grants listed servers to every workspace without a workspace request or per-workspace approval. Whether any global `always` bypass should be retired for covered servers or restricted strictly to public, unauthenticated remote servers is filed in [`OQ-MCO2`](#OQ-MCO2).
- **`auth_service`-bound servers lose header routing unless `sign_in = "once"` is repeated:** `freezeDeliveredMCPSignIn` ([`managedmcpsignin.go`](../../internal/cli/run/managedmcpsignin.go#L160-L161)) passes `GrantedMCPServers` into its temporary `LaunchInputContext` but omits `GrantedAuthServices`; `ComposeMCPServers` strips `auth_service`; and `mcpOneSignIn` ([`derive.go`](../../internal/agentcfg/luahook/derive.go#L1278)) skips any server whose `sign_in` is not `"once"`. An approved `auth_service` server without `sign_in = "once"` therefore never receives a `!yolo mcp-auth header` or `headersHelper` route.
- **Unrelated jails get launch-stream withholding spam:** [`mcpauthnotice.go`](../../internal/cli/run/mcpauthnotice.go#L51-L56) prints a default-off warning on every launch for every ungranted user server, even when the workspace never asked for it.
- **Revocation, persistence, and non-interactive gate reporting are asymmetric:** [`header.go`](../../internal/mcpauthdaemon/header.go#L85-L128) re-verifies live grants on every header request for `auth_service` servers (`LiveAuthServiceGrant`) but not for plain `sign_in = "once"` servers; `WriteApprovedMCPServers` ([`mcpservergrants.go`](../../internal/config/mcpservergrants.go#L164-L187)) uses non-atomic `os.WriteFile` and `ReadApprovedMCPServers` skips the schema-version fail-closed check that `ReadApprovedAuthServices` enforces; and non-interactive `ReportAccepted` ([`snapshot.go`](../../internal/config/snapshot.go#L744-L750)) omits `authGrants.changed` and `mcpGrants.changed`.

### 1.3 Vocabulary

- **Gated user-level server** *(coined here)*: A `mcp_servers.<name>` entry whose computed scope in [`mcpscope.go`](../../internal/packload/mcpscope.go#L18-L63) is `"user"` (exact name and sign-in identity match user-only composition) and whose entry kind falls under the default-off workspace opt-in rule settled by [`OQ-MCO1`](#OQ-MCO1). It explicitly excludes workspace-authored servers, pack-contributed `[[mcp]]` servers, and non-gated local stdio servers.
- **All-or-nothing delivery** *(coined here)*: The invariant that for any gated user-level server on a jail launch, rendered agent configuration (`mcp.json`, `.claude.json`, `config.toml`, etc.) and host-brokered auth admission (`share.Once` and header/store delivery) are decided from one shared grant outcome — an unapproved jail receives neither, and an approved jail receives both (subject to [`OQ-MCO4`](#OQ-MCO4) on agents/backends without a brokered route).
- **Standing workspace grant**: The three-part authority chain defined in [`loophole-grants.md`](../reference/loophole-grants.md) and [`config/editing.md`](../reference/config/editing.md): user ceiling (`allow.*`), workspace ask (`requests.*`), and human gate approval persisted in host-only records under `$HOME/.local/share/yolo-jail/approvals/`. Distinct from per-operation runtime `yolo approve` requests (`r-...`).
- **Header route** and **usable record**: Defined in [`managed-mcp-sign-in.md`](../reference/managed-mcp-sign-in.md) and updated by [`OQ-HMA1`](host-mcp-auth-delivery.md#7-decision-ledger) (a live canonical record holding a refresh token counts as usable).

### 1.4 Non-Goals — what this design does NOT change

- **Workspace-authored `[mcp_servers.<name>]` entries (`MCO-D2`):** A workspace's own TOML server declaration (or identity-changing override of a user server) is already classified as `workspace`-scoped by `MCPServerScopes`, gated by the workspace config-change approval gate, and barred from receiving user-scope shared host tokens. It remains permitted ([`project-config.md`](../reference/config/project-config.md)).
- **Vendor-native workspace MCP files (`MCO-D2`):** `.mcp.json`, `.vscode/mcp.json`, and similar repository-native files remain under vendor merge order with collision disclosures as settled by [`workspace-mcp-sources.md`](workspace-mcp-sources.md).
- **Pack-contributed `[[mcp]]` servers:** Entries such as `chrome-devtools` or `agentcore-web-search` come from selected packs and continue to be controlled by pack selection, `requires_env`, `platform`, `provides`, and `off`.
- **Unconfined host runs (`yolo host`, `MCO-D3`):** `yolo host` renders to the user's real `$HOME` and runs unconfined with full host user authority ([`hostinputs.go`](../../internal/cli/hostinputs.go#L208-L221)). Gating an actor that already holds host authority would be security theatre; `yolo host` stays user-scope.
- **Per-operation runtime broker approvals (`MCO-D1`):** `yolo approve` answers individual `r-...` runtime broker requests and deliberately retired `--add`/`--remember` ([`approve.go`](../../internal/cli/approve.go#L67-L72)). Standing MCP server access is never approved through `yolo approve`.

---

## 2. Proposed architecture: one pure filter, one approval gate, and one-writer boundaries

The fix is structural: stop letting config composition and broker sharing ask the grant question separately. One pure planning function owns the decision for a jail launch and emits both outputs together, projecting a covered user-level server only when the workspace has requested or declared it and the human has explicitly approved it (with any narrower global-delivery exception strictly bounded by [`OQ-MCO2`](#OQ-MCO2)).

```mermaid
flowchart TD
    inputs["User config + Workspace config + Selected packs + Gate-approved grant sets"]
    planner["Pure planner: PlanLaunchMCP (core)"]
    inputs --> planner
    planner -->|"delivered"| env["YOLO_MCP_SERVERS (container channel / macos-user env)"]
    planner -->|"admittedOnce"| share["mcp-auth-broker share.Once + frozen MCPSignIn facts"]
    planner -->|"withheldRequested"| notice["Launch stderr notice (actionable remedy)"]
    planner -->|"withheldUnrequested"| inspect["Read-only inspection only (yolo mcp-auth status / yolo access)"]
    env --> ctx["Core Lua DeriveCtx boundary"]
    share --> ctx
    ctx --> packs["All agent packs (pi, claude, codex, opencode, copilot, agy)"]
```

### 2.1 Pure planning vs. effectful shell

**Pure planner (`PlanLaunchMCP` in core):** Takes immutable launch inputs — user-only composed MCP table, effective composed MCP table, computed `MCPScopes`, the gate's in-memory approved grant sets, and the workspace's raw `[requests]` lists — and returns four deterministic values with zero filesystem or network I/O:

1. **`delivered` (`*jsonx.OrderedMap`):** The effective MCP table minus every gated user-level server that does not hold an approved workspace grant (and, if [`OQ-MCO4`](#OQ-MCO4) chooses Option A or B, minus approved host-brokered servers for an agent/backend that cannot consume the brokered route). Ungranted servers are omitted cleanly rather than rewritten to `"off"`.
2. **`admittedOnce` (`[]mcpauth.OnceServer`):** The exact subset of granted user-scope servers in `delivered` that use host-managed auth (`sign_in = "once"` or `auth_service != ""`), carrying each server's verified identity hash and optional `AuthService` name.
3. **`withheldRequested`:** Gated user-level servers that the workspace explicitly listed in `[requests]` but that were not granted (distinguishing `pending` host gate approval from `denied` by user ceiling).
4. **`withheldUnrequested`:** Gated user-level servers defined in user config that the workspace did not request (empty on launches with no gated user servers).

**Structural invariants enforced by the planner:**
- Every entry in `admittedOnce` is guaranteed to exist in `delivered` with the same name and identity.
- No ungranted gated user-level server ever appears in `delivered` or `admittedOnce`.
- Both `freezeDeliveredMCPSignIn` and `mcpShareFromPacks` consume `admittedOnce` directly — eliminating the `GrantedAuthServices` mismatch in [`managedmcpsignin.go`](../../internal/cli/run/managedmcpsignin.go#L160-L161).
- `mcpOneSignIn` in [`derive.go`](../../internal/agentcfg/luahook/derive.go#L1275-L1295) keys off the launch's frozen `ctx.MCPSignIn` decisions (covering both `sign_in = "once"` and `auth_service`-bound servers) rather than testing `cfg["sign_in"] == "once"` alone, so an `auth_service`-bound server receives its header command without duplicating `sign_in = "once"`.

**Effectful shell:**
- **Container launches** serialize `plan.delivered` into `YOLO_MCP_SERVERS` on the per-entry session channel and `plan.admittedOnce` into the broker launch input.
- **`macos-user` launches** serialize `plan.delivered` into `bootstrapEnv["YOLO_MCP_SERVERS"]` using the exact same planner.
- **Host broker (`mcp-auth-broker`)** serves only `share.Once` (`plan.admittedOnce`) and enforces live re-resolution before every token issuance for **both** `auth_service` (`LiveAuthServiceGrant`) and plain `sign_in = "once"` (`LiveMCPServerGrant`).

### 2.2 Approval surface and one-writer rules

- **Standing verb alignment (`MCO-D1`, *designer decision; reversible by the owner*):** No `service_grants` key exists in `HEAD`. Standing workspace opt-in reuses the settled three-verb grammar from [`config/editing.md`](../reference/config/editing.md) so every covered server requires both a workspace request and explicit human approval:
  1. **Workspace ask (in-jail or host):** `yolo request mcp_servers <name>` (or `yolo request auth_services <svc>`, depending on [`OQ-MCO3`](#OQ-MCO3)), writing `<workspace>/.yolo.toml` (or `--local`).
  2. **User ceiling (host-only):** `yolo allow mcp_servers <on_request|never> <name>`, writing `~/.config/yolo-jail/config.toml` (or the declaring user config file) and offering the workspace approval gate. Whether `HEAD`'s inherited `always` ceiling level is retired for covered servers or permitted under narrow eligibility rules for public, unauthenticated remote servers is held open in [`OQ-MCO2`](#OQ-MCO2) rather than assumed as an exception.
  3. **Human approval gate (host-only):** Fresh launch (`PrepareWorkspaceApproval`, including early config approval) or `yolo config apply` presents the human-readable grant diff and persists approval only on explicit confirmation (`[y/N]` interactively or `--accept-config-changes` on the host).
- **One writer per approval record:** `RecordApproval` ([`snapshot.go`](../../internal/config/snapshot.go#L595-L614)) is the sole writer of `<cname>.mcp-servers.json` and `<cname>.auth-services.json`, persisting both before updating the config snapshot. Both writers use atomic temp-file + sync + rename at mode `0600`, and both readers enforce `"version": 1` fail-closed.
- **In-memory launch hand-off:** As with scope grants ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L1099-L1137)), the launch planner receives the gate's in-memory approved grant set rather than re-reading disk during boot, preventing TOCTOU races between approval and launch.

### 2.3 Parity across all agent packs

- **Config-withholding parity is automatic and pack-agnostic:** Because `PlanLaunchMCP` filters `YOLO_MCP_SERVERS` in core before any Lua derive runs, every shipped pack (`pi`, `claude`, `codex`, `opencode`, `copilot`, `agy`) and every third-party pack stops projecting ungranted gated user-level servers with zero pack Lua edits.
- **Auth-route parity by agent capability:**
  - **Pi (`bare` header form):** Receives `Authorization = "!yolo mcp-auth header <name>"` with no `oauth` block on both `~/.pi/agent/mcp.json` and `~/.config/mcp/mcp.json`.
  - **Claude (`json` header form):** Receives `headersHelper = "yolo mcp-auth header <name> --format json"` with no `oauth` block in `~/.claude.json` (while preserving [`OQ-MA9`](mcp-auth-sharing.md#decision-ledger) plain-entry bootstrap when Claude is the native adoption source and no host record exists yet).
  - **Codex, OpenCode, Copilot, AGY:** Today none of these packs declare `mcp_header_form` (Codex supports broker-managed file-store replicas on Linux podman when `mcp_sign_in_store = "file"`). Their behavior in an **approved** workspace when no brokered route is available is filed as [`OQ-MCO4`](#OQ-MCO4).

### 2.4 Launch notices and sign-in guidance isolation

`MCO-D4` (*designer decision; reversible by the owner*): Launch output must distinguish unrelated workspaces from opted-in workspaces so unapproved jails stay quiet while approved jails surface actionable sign-in guidance.

| Server state for this workspace | Delivered in `YOLO_MCP_SERVERS`? | Admitted to broker `share.Once`? | Launch stderr output | Read-only inspection (`yolo mcp-auth status` / `yolo access`) |
| :--- | :--- | :--- | :--- | :--- |
| **Unrequested** (user defines covered server; workspace did not request or declare it) | No | No | None (silent omission) | Listed as `withheld (not requested)` |
| **Requested, pending gate or denied by ceiling** | No | No | One line naming the server and exact host verb (`yolo allow ...` / `yolo config apply`) | Listed as `pending approval` or `denied by ceiling` |
| **Approved, host sign-in ready** | Yes (with brokered auth route) | Yes | Existing one-sign-in / adoption disclosure | Listed as `ready` |
| **Approved, host sign-in missing or expired** | Yes (with brokered auth route) | Yes | Sign-in guidance (`MCP sign-in: ...`) printed **only** in this approved jail | Listed as `needs sign-in` with next step |

---

## 3. Edge cases, failure modes, existing state, and forbidden behavior

### 3.1 Degenerate inputs

- **Empty user `mcp_servers` or absent `[allow.mcp_servers]`:** Default-off; `delivered` contains only non-gated entries (pack `[[mcp]]`, local stdio per [`OQ-MCO1`](#OQ-MCO1), and workspace-authored entries) and `admittedOnce` is empty.
- **Duplicate names in `[requests]` or `[allow]`:** Deduplicated deterministically in sorted order before grant resolution and display.
- **Server present in both user and workspace config:**
  - If the workspace entry has the exact same sign-in identity (`url`, `transport`, `headers`, `oauth.client_id`), `MCPServerScopes` marks it `"user"` and it goes through the gated opt-in rule.
  - If the workspace changes any identity field, `MCPServerScopes` marks it `"workspace"`: it triggers the workspace config-change approval gate as workspace config and is never admitted to `share.Once` (preventing a malicious repo from redirecting the user's host token to an attacker URL).
- **Workspace disables a server with `mcp_servers.<name> = "off"`:** Removal wins over any user-level server declaration, prior workspace approval, or any global-delivery exception if permitted under [`OQ-MCO2`](#OQ-MCO2) (consistent with [`OQ-RC7`](../reference/config/rulings.md#L110)).

### 3.2 Failure paths

- **Corrupt, unreadable, or unsupported-version approval record:** Fails closed. `PrepareWorkspaceApproval` refuses the launch and names `yolo config apply` to re-approve; live `broker.header` refuses token issuance with exit 1 and zero token bytes on stdout.
- **Approved jail with missing or expired host token:** `yolo mcp-auth header <name>` attempts bounded renewal on an expired refreshable token (existing 5 s broker wait within the 8 s CLI budget from [`OQ-HMA1`](host-mcp-auth-delivery.md#7-decision-ledger)). If still unavailable, it exits 1 with a token-free sign-in next step; it never fabricates an `Authorization` header.
- **Broker unreachable inside an approved jail:** `yolo mcp-auth header <name>` exits 1 with an actionable refusal naming the missing/unreachable broker endpoint.
- **Ceiling conflict (`never` vs. `on_request`, or `always` if retained under [`OQ-MCO2`](#OQ-MCO2)):** `never` always dominates (`resolveGrantSet` in [`authservicegrants.go`](../../internal/config/authservicegrants.go#L165-L206)).

### 3.3 Concurrency, ordering, and live `yolo config apply`

- **Parallel jails for different workspaces:** Isolated by distinct per-workspace approval files (`<container-name>.*`) and distinct per-launch frozen broker shares; granting a server to workspace A never exposes config or tokens to workspace B.
- **Concurrent approval write and live broker read:** Atomic temp-file + sync + rename ensures a running broker re-reading `<cname>.mcp-servers.json` or `<cname>.auth-services.json` observes either the complete prior record or the complete new record, never a partial write.
- **Live `yolo config apply` on a running jail (`MCO-D5`, *designer decision; reversible by the owner*):**
  - **Granting a new MCP server** persists the approval record immediately and reports honestly that injecting the new server into `YOLO_MCP_SERVERS` and the broker's frozen `share.Once` requires a jail relaunch (hot-reloading `YOLO_MCP_SERVERS` and broker `share.Once` stays out of scope here, aligned with [`zero-restart-live-operation.md`](zero-restart-live-operation.md)).
  - **Revoking an existing MCP server grant** (removing from `[allow.*]`, removing from `[requests]`, or re-approving a reduced set) takes effect on the **very next** `yolo mcp-auth header <name>` call via live re-resolution (`LiveAuthServiceGrant` / `LiveMCPServerGrant`), even before the jail restarts.

### 3.4 Defaults, triggers, and existing state

- **Defaults:** `[allow.mcp_servers]` and `[allow.auth_services]` default to empty (zero gated servers granted to any jail). Every timeout reuses the existing bounded header budgets (5 s renewal wait, 8 s CLI cap).
- **Triggers:** `PlanLaunchMCP` runs once per fresh jail launch (container or `macos-user`). Live revocation checks run on every `broker.header` call. Approval comparison runs at launch gate and `yolo config apply`.
- **State that already exists on upgrade:**
  - Existing unrelated jails whose rendered configs (`~/.pi/agent/mcp.json`, `~/.config/mcp/mcp.json`, `~/.claude.json`, `~/.codex/config.toml`, etc.) already contain previously projected user remote MCP servers drop those stale entries automatically on the next boot: `in_full` tables (`claude`, `codex`, `opencode`, `copilot`, `agy`) regenerate without them, and Pi's stateful-capture surfaces (`CO13`, [`packs/pi/derive.lua`](../../packs/pi/derive.lua#L2030-L2038)) prune previously yolo-rendered keys that disappear from `YOLO_MCP_SERVERS` while preserving user-added servers in those files.
  - Existing `<cname>.mcp-servers.json` files already serialize `"version": 1` ([`mcpservergrants.go`](../../internal/config/mcpservergrants.go#L180)), so adding fail-closed version checking migrates cleanly with zero file rewrite needed.
  - Existing user configs with remote servers under `[mcp_servers.*]` that have no `[allow.mcp_servers]` or `[requests].mcp_servers` entries stop projecting into jails immediately; [`OQ-MCO1`](#OQ-MCO1) settles which entry kinds are covered and [`OQ-MCO2`](#OQ-MCO2) settles how any existing `[allow.mcp_servers].always` entries are handled.

### 3.5 Forbidden behavior

- Never project an ungranted covered user-level server into any agent's config file, and never bypass per-workspace opt-in and human approval for a covered server outside the exact scope ruled in [`OQ-MCO2`](#OQ-MCO2).
- Never print withholding nags on launch for gated user servers that a workspace did not request.
- Never admit a server to `share.Once` without projecting it into `delivered` (or vice versa on unapproved jails).
- Never issue a broker header token after a server's grant has been revoked in user config, workspace config, or the host approval record.
- Never gate unconfined `yolo host` launches as workspace jail security theatre.
- Never require pack Lua scripts to read host approval files or implement their own grant checks.

---

## 4. What done looks like

An operator can verify the entire feature directly from real launches and CLI verbs:

1. **Clean unrelated jail:** Define work remote MCP servers (`atlassian`, `slack`, `hs-observability-preprod`) in `~/.config/yolo-jail/config.toml` and launch an unrelated repo (`tillr` or `yolo-jail`) with Pi, Claude, or Codex. Neither `~/.pi/agent/mcp.json`, `~/.config/mcp/mcp.json`, `~/.claude.json`, nor `~/.codex/config.toml` contains those servers; Pi prints zero `needs sign-in` warnings; launch stderr prints zero withholding spam; `yolo mcp-auth header atlassian` inside the jail refuses with exit 2.
2. **Explicit opt-in and human approval:** In a work repo, run `yolo request mcp_servers atlassian`, allow it on the host (`yolo allow mcp_servers on_request atlassian`), approve at the launch gate (or `yolo config apply`), and launch. Both Pi (`~/.pi/agent/mcp.json` and `~/.config/mcp/mcp.json`) and Claude (`~/.claude.json`) receive the server entry **and** its brokered header route (`!yolo mcp-auth header atlassian` / `headersHelper`), and `yolo mcp-auth header atlassian` issues a live `Bearer` token.
3. **Isolated sign-in guidance:** When the host sign-in for an approved server is missing or expired, only the approved work jail prints sign-in guidance on launch and from `yolo mcp-auth header`; unrelated jails remain completely silent.
4. **Immediate revocation and stale-entry cleanup:** Revoking the grant on the host causes the very next `yolo mcp-auth header` call in a running jail to fail closed without leaking a token, and relaunching drops the previously rendered server from Pi's stateful `mcp.json` files without disturbing user-added servers.
5. **Visible state:** `yolo mcp-auth status` and `yolo access` truthfully distinguish `ready`, `needs sign-in`, `pending approval`, `denied by ceiling`, and `withheld (not requested)`.

---

## 5. Open questions

1. 💬 **OQ-MCO1: Should default-off workspace opt-in and human approval cover every user-level remote (`url`) MCP server, or only ones declaring host-managed auth?**

   Maya defines four work servers in `~/.config/yolo-jail/config.toml` — `atlassian`, `slack`, `hs-observability-preprod`, and `hs-observability-prod` — alongside a local stdio tool (`chrome-devtools`). She launches a personal repo with `yolo run`. Today, even a bare `url = "https://mcp.atlassian.com/v1/mcp"` (default `sign_in = "per_agent"`) triggers OAuth discovery in Pi and prints `needs sign-in` on every startup, because modern remote MCP servers authenticate without an explicit `sign_in = "once"` or `auth_service` field.

   - **A — Cover all user-level remote (`url`) servers; keep local stdio (`command`) and pack `[[mcp]]` servers projected.** Every user-level remote server requires each workspace to request or declare it and receive explicit human approval before projection; bare-URL OAuth work servers stop leaking into unrelated jails immediately.
   - **B — Cover only remote servers with `sign_in = "once"` or `auth_service`.** Existing plain `per_agent` remote URLs keep projecting into every jail without migration, while host-brokered servers require workspace opt-in and human approval — leaving bare-URL OAuth work servers leaking into personal repos and nagging `needs sign-in` until the user adds `sign_in = "once"`.
   - **C — Cover every user-level `[mcp_servers.*]` entry (both remote and local stdio), keeping only pack `[[mcp]]` entries projected by default.** One uniform opt-in and human approval rule for user config, at the cost of requiring per-workspace opt-in even for benign local stdio helpers.

   <!-- vantage: question id=OQ-MCO1 leaning="A (Cover all user-level remote url servers) — catches bare-URL OAuth work servers without heuristics, leaves local stdio and pack servers untouched, and requires per-workspace opt-in and human approval for every covered remote server." -->

   _Leaning:_ A (Cover all user-level remote `url` servers) — catches bare-URL OAuth work servers without heuristics, leaves local stdio and pack servers untouched, and requires per-workspace opt-in and human approval for every covered remote server.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-MCO2: Should any covered remote server be eligible for a global `always` bypass (`[allow.mcp_servers].always`), or must every covered server require per-workspace opt-in and human approval?**

   Maya defines a public documentation MCP server (`url = "https://docs.example.com/mcp"`) alongside her authenticated work servers (`atlassian`, `slack`, `hs-observability-prod`) in `~/.config/yolo-jail/config.toml`. On `HEAD`, `[allow.mcp_servers]` inherits an `always` tier from `auth_services` (`resolveGrantSet` in [`authservicegrants.go`](../../internal/config/authservicegrants.go#L165-L206)) that grants listed servers to every jail without a workspace request or human approval. Meanwhile, the 2026-12-26 ruling (`MCO-R1`) requires every workspace to request or declare a covered server and receive explicit human approval before projection — and a bare remote `url` with no TOML auth fields can still trigger dynamic OAuth discovery — leaving a policy choice on whether global delivery should exist at all for covered remote servers and, if so, which entries qualify.

   - **A — No global `always` bypass for covered remote servers.** Every covered remote server requires per-workspace opt-in (`[requests].mcp_servers`) and explicit human approval. Retire `always` on `[allow.mcp_servers]` for covered servers (leaving `on_request` and `never`, with an explicit migration refusal if a user config lists a covered server in `always`).
   - **B — Allow `[allow.mcp_servers].always` strictly for public, unauthenticated remote servers.** Permit global delivery only when the user-level entry has no `auth_service`, no `sign_in = "once"`, no `oauth` block, and no `headers`, and refuse `always` for any host-authenticated or header-bearing server so work/authenticated servers always require workspace opt-in and human approval. (Because static TOML inspection cannot detect dynamic OAuth on a bare URL, the user explicitly vouches that an `always` entry is public and unauthenticated.)
   - **C — Retain `HEAD`'s `[allow.mcp_servers].always` tier for any user-defined server.** Keep `always` as an explicit host-side global override even for authenticated remote servers, while keeping default-off (`on_request` + human approval) for every server not listed in `always`.

   <!-- vantage: question id=OQ-MCO2 leaning="A (No global always bypass for covered remote servers) — strictly honors MCO-R1's per-workspace opt-in and human approval rule without fragile static guesses about whether a bare remote URL is truly unauthenticated; Option B is the bounded fallback if global delivery for public docs servers is desired." -->

   _Leaning:_ A (No global `always` bypass for covered remote servers) — strictly honors `MCO-R1`'s per-workspace opt-in and human approval rule without fragile static guesses about whether a bare remote URL is truly unauthenticated; Option B is the bounded fallback if global delivery for public docs servers is desired.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-MCO3: Should workspaces opt into `auth_service`-bound MCP servers by server name (`mcp_servers`) or keep the separate `auth_services` namespace?**

   Maya binds both `hs-observability-preprod` and `hs-observability-prod` in user config to one host OAuth registration (`auth_service = "hs-okta"`), while `atlassian` uses `sign_in = "once"`. She wants a staging repo to get only `hs-observability-preprod` and runs `yolo request mcp_servers hs-observability-preprod`. Today `yolo` refuses that command (because `GS-D5` split `auth_service`-bound servers into `auth_services`) and tells her to request `auth_services hs-okta` — which couples the repo to her private host credential name and projects `hs-observability-prod` too.

   - **A — Unified `mcp_servers` opt-in for all gated MCP servers.** Workspaces always run `yolo request mcp_servers <server>` and humans allow/approve per server (`yolo allow mcp_servers on_request <server>`). Approving an `auth_service`-bound server grants only that server's access to its bound credential (while `[allow.auth_services].never` stays a hard host kill-switch). `[requests].auth_services` remains for non-MCP consumers (`[http_proxy]`, `pack-brokers-http`).
   - **B — Require both grants for `auth_service`-bound MCP servers.** A workspace must hold both a `mcp_servers` server grant and an `auth_services` credential grant. Maximum separation, at the cost of double `yolo request` and `yolo allow` commands per bound server.
   - **C — Keep `GS-D5`'s split unchanged.** Workspaces opt into `auth_service`-bound MCP servers solely via `yolo request auth_services <service>`, projecting every user MCP server bound to that service. Zero change to `GS-D5`, but `preprod` and `prod` sharing one `auth_service` cannot be granted separately.

   <!-- vantage: question id=OQ-MCO3 leaning="A (Unified mcp_servers opt-in) — workspaces ask for the MCP server they want without knowing host auth wiring, and preprod/prod servers sharing one auth_service stay independently grantable." -->

   _Leaning:_ A (Unified `mcp_servers` opt-in) — workspaces ask for the MCP server they want without knowing host auth wiring, and `preprod`/`prod` servers sharing one `auth_service` stay independently grantable.

   **Answer:**
   > _(empty — fill in when decided)_

4. 💬 **OQ-MCO4: In an approved workspace, what should happen on an agent or backend that cannot consume host-brokered auth?**

   Maya approves `atlassian` (`sign_in = "once"`) and `slack` (`auth_service = "slack"`) for a work repo, then launches `opencode` (which has no header-helper or store-adapter route) or launches `pi` on `macos-user` (where the Linux `mcp-auth-broker` does not run). Two owner rulings collide here: [`OQ-MA8`](mcp-auth-sharing.md#decision-ledger) (2026-11-03) says an agent unable to consume shared sign-in should still receive the plain server config and sign in itself with a disclosure; the 2026-12-26 ruling requires all-or-nothing config + brokered auth delivery (and `auth_service` confidential clients cannot sign in natively without the host client secret anyway).

   - **A — Strict all-or-nothing per `(server, agent, backend)` for host-brokered servers, superseding [`OQ-MA8`](mcp-auth-sharing.md#decision-ledger).** When an agent or backend lacks a brokered auth route (except Claude's [`OQ-MA9`](mcp-auth-sharing.md#decision-ledger) native source bootstrap when no host record exists yet), omit the server from that agent's config and print one clear launch disclosure naming why. Plain `per_agent` remote servers (if gated under [OQ-MCO1](#OQ-MCO1) Option A) still project once approved because they have no brokered route.
   - **B — Omit only `auth_service`-bound servers when no brokered route exists; keep [`OQ-MA8`](mcp-auth-sharing.md#decision-ledger) plain-entry fallback for `sign_in = "once"` public-client servers.** Confidential clients never render broken entries, while public-client `once` servers remain usable via per-jail login on non-header agents.
   - **C — Keep [`OQ-MA8`](mcp-auth-sharing.md#decision-ledger) unconditionally on approved workspaces.** Always render approved server config across every pack and rely on launch disclosures when the agent cannot consume the brokered route.

   <!-- vantage: question id=OQ-MCO4 leaning="A (Strict all-or-nothing for host-brokered servers) — avoids broken needs-sign-in entries on agents and backends that cannot consume brokered auth, while preserving Claude's OQ-MA9 native source bootstrap." -->

   _Leaning:_ A (Strict all-or-nothing for host-brokered servers) — avoids broken `needs sign-in` entries on agents and backends that cannot consume brokered auth, while preserving Claude's [`OQ-MA9`](mcp-auth-sharing.md#decision-ledger) native source bootstrap.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 6. Decision Ledger

`MCO-R1` records the owner's 2026-12-26 ruling verbatim from [`item-idea-136f52b076.txt`](../intake/item-idea-136f52b076.txt). `MCO-D1`–`MCO-D5` are designer decisions (reversible by the owner).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MCO-R1"></a>`MCO-R1` | **Owner ruling:** "User-defined remote/authenticated MCP servers (e.g. `atlassian`, `hs-observability-preprod`, `hs-observability-prod`, `slack`) must follow Option 2: define once in user config, opt-in per workspace with explicit human approval, and deliver server config + auth all-or-nothing." | 2026-12-26 | [§1](#1-what-exists-today--and-why-config-delivery-and-auth-grants-come-apart) | — |
| <a id="MCO-D1"></a>`MCO-D1` | *Designer decision (reversible by the owner).* Standing MCP server opt-in reuses the existing `yolo request` + `yolo allow` + workspace approval gate (`yolo config apply` / launch gate) flow rather than `yolo approve` (which stays per-operation runtime broker approval); no new `service_grants` key is coined. | 2026-12-26 | [§2.2](#22-approval-surface-and-one-writer-rules) | — |
| <a id="MCO-D2"></a>`MCO-D2` | *Designer decision (reversible by the owner).* Workspace-authored `[mcp_servers.<name>]` declarations (including identity-changing overrides, already gated by workspace config approval and barred from user shared tokens) and vendor-native workspace MCP files (`.mcp.json`, `.vscode/mcp.json`) remain outside user-server opt-in gating. | 2026-12-26 | [§1.4](#14-non-goals--what-this-design-does-not-change) | — |
| <a id="MCO-D3"></a>`MCO-D3` | *Designer decision (reversible by the owner).* Unconfined host runs (`yolo host`) stay user-scope without workspace jail gating, because the host user already holds host authority (no security theatre). | 2026-12-26 | [§1.4](#14-non-goals--what-this-design-does-not-change) | — |
| <a id="MCO-D4"></a>`MCO-D4` | *Designer decision (reversible by the owner).* Unrequested gated user-level servers are silently omitted from unrelated jail launch stderr (discoverable via `yolo mcp-auth status` / `yolo access`); requested-but-unapproved servers emit an actionable remedy line; missing/expired host sign-in guidance prints only in approved jails. | 2026-12-26 | [§2.4](#24-launch-notices-and-sign-in-guidance-isolation) | — |
| <a id="MCO-D5"></a>`MCO-D5` | *Designer decision (reversible by the owner).* Live `yolo config apply` persists new MCP server approvals and reports honestly that projecting a newly approved server into a running jail requires relaunch, while revoking a grant takes effect immediately on the next broker header call via live re-resolution for both `auth_service` and plain `sign_in = "once"` servers. | 2026-12-26 | [§3.3](#33-concurrency-ordering-and-live-yolo-config-apply) | — |

---

## 7. Queue hand-off

Runtime build items wait on the owner's rulings for [OQ-MCO1](#OQ-MCO1), [OQ-MCO2](#OQ-MCO2), [OQ-MCO3](#OQ-MCO3), and [OQ-MCO4](#OQ-MCO4) because all four shape which servers are covered, whether any global always-on exception exists, which grant namespace authorizes bound servers, and what core delivers to approved workspaces on non-header agents. The single design-seat item below stands in for the saved idea until those rulings land.

### Route workspace MCP opt-in rulings into build items

When the owner defines work MCP servers in user configuration, every unrelated jail currently receives those servers in its agent configuration without holding an auth grant, causing startup sign-in nags and decoupling config projection from broker authorization. Four product and policy boundaries remain open for the owner to settle: whether default-off gating covers every user-level remote server or only host-managed ones, whether any covered server may bypass per-workspace opt-in through a global always-on exception, whether bound servers unify under the server opt-in namespace, and how approved workspaces behave on agent packs or backends that cannot consume a brokered auth route. Once the owner rules on those four questions, the design seat must fold the rulings into the normative specification, author the companion implementation plan, and cut the work into bounded build items covering core launch filtering, approval and live-revocation hardening, pack parity, and noise isolation.

**Outcomes:**
- Record and compact the owner's rulings on all four open questions into the specification body and Decision Ledger, and advance the design document to accepted and decided.
- Author the companion implementation plan against the live tree with bounded slices covering core all-or-nothing projection, approval and live-revocation parity, and launch-notice isolation.
- Emit build-seat work items that trace back to this saved idea, cover every requirement in the plan, and route the updated design and plan from the roadmap.

**Agent Details:**
- **Ref:** [`docs/design/workspace-mcp-opt-in.md`](./workspace-mcp-opt-in.md) ([`OQ-MCO1`](#OQ-MCO1), [`OQ-MCO2`](#OQ-MCO2), [`OQ-MCO3`](#OQ-MCO3), [`OQ-MCO4`](#OQ-MCO4)), [`docs/intake/item-idea-136f52b076.txt`](../intake/item-idea-136f52b076.txt)
- **Where:** `docs/design/workspace-mcp-opt-in.md`, `docs/design/workspace-mcp-opt-in-plan.md`, `docs/plans/roadmap.md`, `docs/reference/mcp-configuration.md`, `docs/reference/managed-mcp-sign-in.md`
- **Verify:** `uvx vantage-check check --strict docs/design/workspace-mcp-opt-in.md docs/design/workspace-mcp-opt-in-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero unresolved questions or stage conflicts.

<!-- tillr: item id="item-design-workspace-mcp-opt-in" seat="design" paths="docs/design/workspace-mcp-opt-in.md,docs/design/workspace-mcp-opt-in-plan.md,docs/plans/roadmap.md,docs/reference/mcp-configuration.md,docs/reference/managed-mcp-sign-in.md" from="item-idea-136f52b076" prose="2" -->

- **c1:** [`OQ-MCO1`](#OQ-MCO1), [`OQ-MCO2`](#OQ-MCO2), [`OQ-MCO3`](#OQ-MCO3), and [`OQ-MCO4`](#OQ-MCO4) are settled with the owner's rulings woven into the normative body of [`workspace-mcp-opt-in.md`](./workspace-mcp-opt-in.md) (first-time state, zero review residue), compacted into [§6](#6-decision-ledger), and frontmatter updated to `status: accepted` and `stage: DECIDED`.
- **c2:** `docs/design/workspace-mcp-opt-in-plan.md` is authored against the live tree with bounded, ordered build slices covering the unified pure `PlanLaunchMCP` filter coupling `YOLO_MCP_SERVERS` and `share.Once` across container and `macos-user` launches; enforcing the settled [`OQ-MCO1`](#OQ-MCO1)/[`OQ-MCO2`](#OQ-MCO2) gating and global-exception rules; fixing `freezeDeliveredMCPSignIn` (`GrantedAuthServices`) and `mcpOneSignIn` (`auth_service` header routing); hardening CLI opt-in verbs, atomic versioned `.mcp-servers.json` persistence, non-interactive `ReportAccepted`, and live `LiveMCPServerGrant` revocation; isolating launch notices and sign-in guidance; and proving cross-pack parity and Pi stateful-capture cleanup.
- **c3:** Build-seat `tillr: item` blocks carrying `from="item-idea-136f52b076"` are emitted for every piece of work in the plan, written to the tillr prose style guide with explicit paths and verification criteria pinning production call sites, or any excluded work is explicitly marked non-goal with rationale.
- **c4:** `docs/plans/roadmap.md` links both the settled design doc and its companion implementation plan, and `uvx vantage-check check --strict` + `uvx vantage-check index` pass with zero errors and zero stage conflicts.
