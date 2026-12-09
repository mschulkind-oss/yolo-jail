---
title: "Filtering agent-bundled third-party connectors that piggyback on provider inference auth"
date: 2026-12-09
status: in-review
stage: DESIGN
next: "Rule OQ-CF1 through OQ-CF3 — default posture, enforcement boundary, and config surface wait on the owner before vendor measurement and build planning"
tags: [design, connectors, mcp, providers, claude, credentials, security]
summary: "Subscription provider logins (such as Claude's claude.ai OAuth token) carry both model inference and account-linked third-party connectors, so a workspace that enables inference auth silently inherits every external service connector on the user's account. Captures the problem boundary, the honest difference between cooperative agent-side filtering and hard token/proxy enforcement, what must be measured against vendor agents before building, and three owner decisions (OQ-CF1 to OQ-CF3) needed to settle the design."
vantage:
  status-chip: true
design-audit:
  content-sha256: "3e39a3b06ef0c96672a1f623667d85b5b64fa63ee0c36210947b1ef90aa89d60"
  open-oqs:
    - OQ-CF1
    - OQ-CF2
    - OQ-CF3
---

# Filtering agent-bundled third-party connectors that piggyback on provider inference auth

**Status:** 2026-12-09 — initial design drafted from saved idea
[`item-idea-f9fc6f0a21.txt`](../intake/item-idea-f9fc6f0a21.txt). Nothing built; three rulings owed
([OQ-CF1](#OQ-CF1) to [OQ-CF3](#OQ-CF3)). Vendor connector controls are unmeasured against live
agent binaries.

> **In short.** Enabling a provider's subscription login for model inference should not silently
> hand every workspace access to third-party services linked to the user's account. Filtering
> those agent-bundled connectors requires choosing both the default posture and whether cooperative
> agent-side controls are enough or a hard boundary outside the jail is required.

**Why it matters.** Today yolo-jail governs declared `mcp_servers` and `mcp-auth` per workspace,
but account-linked connectors discovered through a subscription login bypass both tables
completely.

**The shape.** A connector-filtering policy (default-off or opt-out, coarse or per-connector)
projected through each agent pack's config/env or enforced outside the jail by credential scope or
a host proxy — with the posture, boundary, and config surface held for owner ruling.

**Cost.** Cooperative filtering is cheap and works across every setup, but does not stop a
compromised in-jail process holding a full-scope token; hard enforcement requires either
inference-only tokens (all-or-nothing, losing Remote Control and per-connector filtering) or
HTTP/TLS interposition (reopening the proxy surface
[`claude-login-without-interception.md`](claude-login-without-interception.md) retires).

**Start at [§2](#2-two-enforcement-tiers--and-an-honest-boundary)** — the trust-boundary split that
shapes every other decision.

**Needs your ruling:** [OQ-CF1](#OQ-CF1) (default posture), [OQ-CF2](#OQ-CF2) (cooperative vs.
hard boundary), [OQ-CF3](#OQ-CF3) (config surface and v1 filtering granularity).

**Reads with:** [`mcp-configuration.md`](../reference/mcp-configuration.md) (how canonical
`mcp_servers` are filtered and projected per pack),
[`claude-login-without-interception.md`](claude-login-without-interception.md) (Claude's
credential view and why `setup-token` is inference-only at
[F9](claude-login-without-interception.md#F9)),
[`misguided-agent-principle.md`](../reference/misguided-agent-principle.md) (cooperative controls
vs. confinement boundaries), and
[`workspace-packs.md`](../reference/workspace-packs.md) (how workspace configs narrow but never
silently widen user ceilings).

---

## 1. The gap — bundled connectors bypass `mcp_servers`

**Agent-bundled third-party connector** *(coined here)*: an external service integration (such as a
claude.ai remote MCP connector for Slack, Notion, Linear, or Google Drive) that an agent discovers
and authenticates automatically through its provider's subscription login rather than through an
entry in yolo's `mcp_servers` table.

yolo-jail already gives workspaces explicit control over declared tools and services:

- `mcp_servers` composes user, pack, and workspace MCP declarations and lets a workspace turn any
  server `"off"` ([`mcp-configuration.md`](../reference/mcp-configuration.md)).
- `mcp-auth` shares remote MCP sign-ins per server rather than exposing a whole credential store
  ([`mcp-auth-sharing.md`](mcp-auth-sharing.md)).
- `workspace_packs` and loopholes enforce a user-scope ceiling so a workspace cannot silently grant
  itself host authority ([`workspace-packs.md`](../reference/workspace-packs.md)).

Account-linked connectors sit outside all three. When a workspace selects `claude` (and therefore
`claude-auth`), the jail receives the subscription's OAuth access token — either via the shared
credential file or via the credential view in
[`claude-login-without-interception.md`](claude-login-without-interception.md). Because that
token carries full account scopes rather than `user:inference` alone
([F9](claude-login-without-interception.md#F9)), Claude Code automatically fetches and exposes
every connector enabled on the user's claude.ai account. A workspace configured with zero
`mcp_servers` and inference-only intent still gains live access to external third-party services.

Claude Code is the concrete case today, but the pattern is general: any agent whose subscription
login bundles account-level third-party connectors creates the same coupling between inference auth
and external service access.

## 2. Two enforcement tiers — and an honest boundary

Three mechanisms can filter or suppress bundled connectors. They differ sharply in what they
actually enforce and what they cost:

| Tier | Mechanism | Granularity | Works on all setups? | What it enforces | What it costs |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **1. Cooperative** | Agent pack `derive.lua` emits vendor env vars or settings that disable or filter bundled connectors | Whatever the agent supports (all-off and/or per-connector allow/deny lists) | Yes (Podman, Apple Container, `seatbelt-self`, `seatbelt-yolo-account`, `yolo host`) | **Misguided-agent / workspace hygiene only** ([`misguided-agent-principle.md`](../reference/misguided-agent-principle.md)): stops the agent from loading or calling disallowed connectors during normal operation | Does **not** stop a compromised in-jail process from reading the full-scope OAuth token and calling connector APIs directly; depends on vendor knobs staying stable |
| **2a. Inference-only token** | Deliver a narrow-scope token (such as `claude setup-token`'s `user:inference` scope, [F9](claude-login-without-interception.md#F9)) instead of a full subscription token | All-or-nothing only (no per-connector filtering) | Yes | **Hard provider-side boundary**: the token itself cannot fetch claude.ai connectors | Drops Remote Control and profile scope; org policies may forbid long-lived setup tokens; `CLAUDE_CODE_OAUTH_TOKEN` vetoes file rotation ([F8](claude-login-without-interception.md#F8)) and requires annual re-enrollment |
| **2b. Host-side proxy** | Intercept provider/connector HTTPS traffic at a host broker and filter connector discovery or calls | Per-connector allowlist/denylist | Needs CA + proxy plumbing on every backend | **Hard host-side boundary** without losing other subscription features | Reintroduces TLS/HTTP interposition on `claude.ai` / `api.anthropic.com` — the exact surface [`claude-login-without-interception.md`](claude-login-without-interception.md) is deleting — and couples yolo to undocumented wire formats |

Under **[CF-D1](#CF-D1)** (*designer's decision; the owner may overturn this*), whichever tier and
config shape the owner selects, **user scope is the ceiling**: a workspace config may narrow
(disable or further restrict) bundled connectors on its own, while widening beyond the user's
policy requires host-side user approval just like `workspace_packs` and loophole grants.

## 3. What must be measured before building

None of the vendor-side connector controls have been measured yet. Once the owner rules
[OQ-CF1](#OQ-CF1) through [OQ-CF3](#OQ-CF3), the design settlement pass must verify against real
agent binaries or vendor documentation (without starting interactive agent sessions or making API
calls in automated tests):

1. **Claude Code's native knobs:** which environment variables or settings keys suppress claude.ai
   connectors (all-off vs. per-connector allow/deny lists), whether they work under both the
   shared credential file and `YOLO_CLAUDE_CREDENTIAL_VIEW=1`, and whether they also affect
   claude.ai-synced plugins (`~/.claude/plugins/synced/`).
2. **Connector naming stability:** if fine-grained filtering is required, whether Claude Code
   exposes stable connector identifiers that a user can write in config without guessing internal
   hashes.
3. **Other shipped agents:** whether `codex`, `copilot`, `pi`, `opencode`, or `agy` currently
   bundle third-party connectors on their subscription logins, or whether Claude is the sole
   consumer in v1.

## 4. Open questions

1. 💬 **OQ-CF1: What should the default posture be for agent-bundled third-party connectors?**

   <!-- vantage: question id=OQ-CF1 leaning="Default-off in confined jails (opt-in per user or workspace), unchanged at yolo host — matches yolo's explicit-grant posture for jails without surprising unconfined host sessions." -->

   When a workspace enables a provider's subscription login (such as `claude-auth`), should
   account-linked third-party connectors default to **off** in confined jails (requiring explicit
   user or workspace opt-in), default to **off everywhere** including `yolo host`, or keep the
   vendor's **default-on** behavior until a user or workspace opts out?

   _Leaning:_ Default-off in confined jails (opt-in per user or workspace), unchanged at
   `yolo host` — matches yolo's explicit-grant posture for jails without surprising unconfined
   host sessions.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-CF2: Is cooperative agent-side filtering enough for v1, or must yolo enforce a hard boundary?**

   <!-- vantage: question id=OQ-CF2 leaning="Cooperative agent-side filtering in v1, documented honestly as a misguided-agent hygiene control rather than a cryptographic boundary." -->

   A cooperative filter (rendered settings/env vars the agent honors) works across every setup
   with no proxy or CA, but a compromised in-jail process holding the full subscription token
   could still call provider APIs directly. Hard enforcement requires either inference-only
   tokens (all-or-nothing, losing per-connector filtering and Remote Control) or a host-side TLS
   proxy (reopening interposition). Which boundary should v1 target?

   _Leaning:_ Cooperative agent-side filtering in v1, documented honestly as a misguided-agent
   hygiene control rather than a cryptographic boundary.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-CF3: Should connector filtering be a canonical core config key or per-agent, and what granularity does v1 need?**

   <!-- vantage: question id=OQ-CF3 leaning="A small canonical core config key projected by each agent pack that supports it, shipping coarse on/off plus per-connector allow/deny only where the vendor exposes stable filtering." -->

   Should yolo expose one provider-agnostic config surface (for example a canonical connector
   policy projected by each pack's `derive.lua`, following the `mcp_servers` pattern) or a
   Claude-specific setting until a second agent has bundled connectors? And if Claude Code only
   exposes a coarse on/off toggle without per-connector filtering, is shipping coarse-only v1
   acceptable?

   _Leaning:_ A small canonical core config key projected by each agent pack that supports it,
   shipping coarse on/off plus per-connector allow/deny only where the vendor exposes stable
   filtering.

   **Answer:**
   > _(empty — fill in when decided)_

## 5. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CF-D1"></a>CF-D1 | *Designer's decision (reversible by the owner).* User scope is the ceiling for bundled-connector policy: a workspace may narrow (disable or further restrict) connectors on its own, and may never silently widen beyond user-scope policy without host approval. | 2026-12-09 | [§2](#2-two-enforcement-tiers--and-an-honest-boundary) | — (awaits [OQ-CF1](#OQ-CF1)–[OQ-CF3](#OQ-CF3)) |

## 6. Next work — settle this design and cut build items

### Route connector-filtering rulings into vendor measurements and build items

Workspaces that enable a provider's subscription login for model inference currently inherit every
third-party connector linked to the user's account, bypassing yolo's per-workspace MCP controls.
Because the default posture, trust-boundary tier, and config surface are all product calls that
only the owner can settle, this design cannot be cut into implementation tasks yet. Once the
owner rules on the three open questions above, a follow-up design pass must compact those rulings
into the body, measure the real vendor controls against the live agent packs, and split the
settled design into concrete build items in a companion implementation plan.

<!-- tillr: item id="item-agent-bundled-connector-filtering-design" paths="docs/design/agent-bundled-connector-filtering.md,docs/design/agent-bundled-connector-filtering-plan.md" seat="design" from="item-idea-f9fc6f0a21" prose="2" -->

- **c1:** All three open questions ([`OQ-CF1`](#OQ-CF1), [`OQ-CF2`](#OQ-CF2), [`OQ-CF3`](#OQ-CF3)) are compacted into the body and Decision Ledger of `docs/design/agent-bundled-connector-filtering.md`, and the document frontmatter is updated to `status: accepted` and `stage: DECIDED`.
- **c2:** Vendor connector-filtering knobs and naming stability for Claude Code (and any other affected shipped agent packs) are measured and recorded in the design with explicit evidence tags (`MEASURED` / `SOURCED` / `UNMEASURED`).
- **c3:** A companion implementation plan (`docs/design/agent-bundled-connector-filtering-plan.md`) is written with concrete, ordered build tasks covering config schema, validation, pack projection, launch disclosure, and tests.
- **c4:** `uvx vantage-check` passes cleanly on the updated design document, companion plan, and roadmap.

**Outcomes:**
- Compact the owner's rulings on default posture, enforcement boundary, and config granularity into the normative design.
- Measure and document the exact vendor connector controls available in shipped agent packs so builders never guess.
- Produce a ready-to-build companion plan with ordered implementation slices and verification checks.

**Agent Details:**
- **Ref:** `docs/design/agent-bundled-connector-filtering.md` ([`OQ-CF1`](#OQ-CF1)–[`OQ-CF3`](#OQ-CF3), [`CF-D1`](#CF-D1))
- **Where:** `docs/design/agent-bundled-connector-filtering.md`, `docs/design/agent-bundled-connector-filtering-plan.md`, `docs/plans/roadmap.md`
- **Verify:** `uvx vantage-check docs/design/agent-bundled-connector-filtering.md docs/design/agent-bundled-connector-filtering-plan.md docs/plans/roadmap.md` exits 0 with zero unanswered questions remaining.
