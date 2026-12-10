---
title: "Pack-free, workspace-scoped HTTP auth proxies in user config"
date: 2026-12-09
status: in-review
stage: DESIGN
next: "Rule OQ-PFHP1 (workspace scoping and gate model) and OQ-PFHP2 (TOML namespace), then compact rulings and cut build items"
tags: [design, loopholes, http-proxy, config, workspace-scoping]
summary: "Let users declare workspace-scoped [http_proxy.<name>] entries directly in ~/.config/yolo-jail/config.toml, reusing internal/httpauthproxy/ and its host-fenced token boundary without authoring a custom pack."
vantage:
  status-chip: true
design-audit:
  content-sha256: "0cc6149de15b66d4efa11d2b7b6f26b2fee48197bd28054b5c31c37840a85364"
  open-oqs:
    - OQ-PFHP1
    - OQ-PFHP2
---

# Pack-free, workspace-scoped HTTP auth proxies in user config

**Status:** 2026-12-09. Nothing built. Evidence verified against `07be44c8a`.

> **In short.** Users should be able to declare a workspace-scoped HTTP/SSE auth proxy directly in `~/.config/yolo-jail/config.toml` and reuse `internal/httpauthproxy/`'s host-fenced token boundary without authoring a custom pack.

**Why it matters.** Giving a single workspace such as `explainers` access to a local authenticated service (such as LiteLLM `/v1/audio/speech`) today requires creating a custom pack directory (`pack.toml`, `loophole.toml`, `[settings.*]`, `[[grants]]`, `[[env]]`), selecting it in `packs = [...]`, and configuring `[allow.<pack>]`, even when no CLI, binary, or skill is involved.

**The shape.** User-scope `[http_proxy.<name>]` declarations in `~/.config/yolo-jail/config.toml` synthesize core-owned `http-auth-proxy` loopholes on the host, reuse the existing `svcendpoint` socket front and `yolo-jaild http-auth-proxy` adapter, export an optional loopback URL environment variable into granted jails, and start nothing in non-matching workspaces.

**Cost.** Adds a user-scope `[http_proxy.<name>]` config table outside `packs = [...]`, introduces workspace-scoped admission for config-declared HTTP proxies, and adds validation and disclosure checks across `yolo config check`, `yolo check`, and launch.

**Start at [§2](#2-proposed-shape)** — the config contract, workspace scoping, and runtime lifecycle.

**Needs your ruling:** [OQ-PFHP1](#OQ-PFHP1), [OQ-PFHP2](#OQ-PFHP2).

**Reads with:** [`pack-free-http-proxy-plan.md`](pack-free-http-proxy-plan.md) (the companion plan seed — incomplete while [OQ-PFHP1](#OQ-PFHP1) and [OQ-PFHP2](#OQ-PFHP2) are open), [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) (the shipped declarative `[http_proxy]` contract, [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4)), [`loophole-grants.md`](../reference/loophole-grants.md) (two-layer grant approval and [`LG-D12`](../reference/loophole-grants.md#LG-D12)), [`user-config.md`](../reference/config/user-config.md) (user config conventions and `packs` as the switch), and [`item-idea-fc49db877b.txt`](../intake/item-idea-fc49db877b.txt) (the verbatim saved idea).

---

## 1. Problem and current state

The declarative HTTP/SSE auth-proxy loophole (`internal/httpauthproxy/`, graduated into [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) under [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4)) already separates the three actors cleanly:

1. **The jailed agent** talks to a loopback adapter (`yolo-jaild http-auth-proxy`) and never sees the real bearer token, cannot spoof host-injected headers, and cannot redirect the upstream destination.
2. **The workspace config** (`yolo-jail.toml`) cannot choose `url` or `token_file`; it can only request access or narrower route/method subsets within the user-scope ceiling (`internal/config/validate_httpproxy.go`).
3. **The user config** (`~/.config/yolo-jail/config.toml`) owns `url`, `token_file` (host-only fenced file: `O_NOFOLLOW`, host UID, regular file, mode `0600`, `<= 8 KiB`), and optional `allowed_routes` / `allowed_methods`.

Today, however, `[http_proxy]` can only be declared inside a pack's `loophole.toml`. Wiring a one-off local or remote authenticated HTTP endpoint for a single workspace forces the user to scaffold a local pack (`pack.toml` + `loopholes/<name>/loophole.toml`), add `"local/<name>"` to `packs = [...]`, and then configure `[allow.<name>]`. That pack ceremony makes sense when shipping a CLI, skills, or custom host daemon; it is pure boilerplate when the user only wants a host-fenced bearer-token proxy for one local service in one workspace.

## 2. Proposed shape

### 2.1 Core-owned config declarations (`PFHP-D1`)

A **pack-free HTTP proxy** *(coined here: a declarative HTTP/SSE auth proxy defined directly in user config without a pack manifest, executed exclusively by core's `yolo internal daemon http-auth-proxy` and `yolo-jaild http-auth-proxy`)* lives under `[http_proxy.<name>]` in `~/.config/yolo-jail/config.toml` (and `config.d/*.toml`).

It is strictly **user-scope only** (`PFHP-D1`):

- Writing `[http_proxy]` or `[http_proxy.<name>]` in `yolo-jail.toml` or `yolo-jail.local.toml` is a config validation error naming `~/.config/yolo-jail/config.toml` and `yolo config set`.
- `http_proxy` is stripped from inherited in-jail config snapshots (the same inheritance exclusion used for `workspace_sets` and `resource_groups` in [`inherit.go`](../../internal/config/inherit.go)) so host paths (`token_file`, workspace paths) never leak into a jail's view of config.
- Unlike legacy JSONC `loopholes.<name>` entries, a pack-free `[http_proxy.<name>]` carries **no** arbitrary shell `command`: core always runs `CoreHTTPAuthProxyHostDaemon()` (`yolo internal daemon http-auth-proxy`) behind `svcendpoint`'s `publishes = "socket"` authenticated loopback-TLS front.

### 2.2 Fields and trust boundary (`PFHP-D2`–`PFHP-D5`)

Every field reuses the exact validators already built in `internal/httpauthproxy/` and `internal/loopholedecl/`:

| Field | Required | Meaning and validation |
| :--- | :--- | :--- |
| `url` | Yes | Upstream base URL; validated with `httpauthproxy.ValidateUpstreamURL` (plain `http://` on host loopback `127.0.0.1`, `[::1]`, `localhost` only; `https://` required for all non-loopback targets, per [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)). |
| `token_file` | Yes | Host path to a host-owned, non-symlink regular file (`O_NOFOLLOW`), mode `0600`, `<= 8 KiB`; validated with `httpauthproxy.ValidateTokenFilePath` and read strictly on the host via `internal/httpauthproxy/fencedfile.go`. Never enters the jail or logs. |
| `listen` | Yes (`PFHP-D4`) | Jail-side loopback `host:port` (for example `127.0.0.1:8320`); validated with `loopholedecl.ListenAddressProblem`. Duplicate `listen` addresses among proxies active in the same launch are refused before container startup. |
| `env` | No | Optional environment variable name (string, or list of valid `^[A-Za-z_][A-Za-z0-9_]*$` names) exported into granted jails as `http://<listen>` (with no trailing slash). Omitted when no env export is needed. |
| `allowed_routes` | No | Optional route pattern ceiling (`httpauthproxy.ValidateRoutePatterns`, for example `["/v1/audio/speech"]`). Omitted or `["*"]` is treated as a coarse ceiling and disclosed loudly at launch ([`OQ-HP2`](../reference/loophole-system.md#oq-hp2)). |
| `allowed_methods` | No | Optional HTTP method ceiling (`httpauthproxy.ValidateHTTPMethods`, for example `["POST"]`). Omitted is treated as a coarse ceiling and disclosed loudly at launch. |
| `caller_token` | No (default `false`) | When `true`, the jail-side adapter demands the launch's per-launch caller token (`YOLO_SERVICE_<SLUG>_TOKEN`), matching pack `[http_proxy].caller_token`. |
| `strip_headers` | No | Additional request header names stripped before forwarding (on top of `Authorization`, `Proxy-*`, `Yolo-*`, hop-by-hop headers, and `inject_headers`), validated with the same rules as `loopholedecl.HTTPProxy`. |
| `inject_headers` | No | Mapping of `Header-Name = "value"` injected on every forwarded request (literals or host-derived tokens such as `{actor}`, `{workspace_name}`), validated with the same rules as `loopholedecl.HTTPProxy`. |
| Workspace scope fields | Pending [OQ-PFHP1](#OQ-PFHP1) & [OQ-PFHP2](#OQ-PFHP2) | Controls which workspaces may use this proxy (see [§2.3](#23-workspace-scoping-and-zero-footprint-isolation-pfhp-d6) and [§5](#5-open-questions)). |

Additional constraints:

- **Explicit loopback `listen` address (`PFHP-D4`).** Every `[http_proxy.<name>]` declares an explicit jail-side loopback `host:port` (validated with `loopholedecl.ListenAddressProblem`), and duplicate `listen` addresses among proxies active in the same launch are refused before container startup. Rejected alternatives: auto-assigning ephemeral loopback ports (makes the jail-side URL non-deterministic across restarts for callers that do not read `env`) and silently sharing one port across proxies (requires path-prefix multiplexing and risks cross-service routing ambiguity).
- **Canonical host paths for workspace targeting (`PFHP-D3`).** Whenever user config names workspaces (for example `workspaces = ["~/code/explainers"]`), entries must be absolute host paths (supporting leading `~` expansion on the host) canonicalized the same way `workspace_sets` ([`workspacesets.go`](../../internal/config/workspacesets.go)) and `resource_groups.workspaces` ([`resourcegroups.go`](../../internal/config/resourcegroups.go)) match workspaces. Bare directory names (such as `"explainers"`) and relative paths are refused with a message naming the absolute/`~` form, so an unrelated directory sharing the basename cannot match.
- **Identifier grammar and collision refusal (`PFHP-D5`).** `<name>` must match `^[a-z0-9][a-z0-9_-]*$` so service env slugs, socket paths, and settings snapshot names stay safe and deterministic. A pack-free `[http_proxy.<name>]` that collides with any selected pack's loophole name is refused by `yolo config check` and launch, naming both definitions.

### 2.3 Workspace scoping and zero-footprint isolation (`PFHP-D6`)

Pack-free HTTP proxies exist specifically so a single workspace (such as `explainers`) can reach a host-fenced local service while every other workspace gets nothing.

- **Default deny:** A `[http_proxy.<name>]` entry with no workspace access configured is valid and dormant — it grants access to **no** workspace.
- **Zero footprint in non-granted jails (`PFHP-D6`):** Unlike a pack loophole whose daemon runs in every jail and returns a refusal without a grant ([`loophole-grants.md` §4.1](../reference/loophole-grants.md#41-one-rule-for-every-loophole)), a pack-free HTTP proxy that does **not** cover the launching workspace starts **no** host daemon, writes **no** settings snapshot, publishes **no** `.endpoint`, starts **no** jail-side adapter, and exports **no** `env` variable. Other jails cannot observe that the proxy even exists in user config.
- **Private snapshot and non-suppressible disclosure:** For a workspace that *is* granted access, launch writes the private `0600` host-only settings snapshot (`publishLoopholeSettings`), emits the non-suppressible launch disclosure line naming the proxy, target URL, route/method ceilings, and exported env vars (`discloseHTTPProxySettings`), and runs the host proxy + jail-side adapter (or host-side `http-auth-proxy-adapter` on `yolo host` / non-VM setups).
- **Example (illustrative, pending [OQ-PFHP1](#OQ-PFHP1) and [OQ-PFHP2](#OQ-PFHP2)):**

```toml
# ~/.config/yolo-jail/config.toml
[http_proxy.litellm-tts]
url = "http://127.0.0.1:4000"
token_file = "~/.config/litellm/tts-token"
listen = "127.0.0.1:8320"
env = "LITELLM_TTS_URL"
allowed_routes = ["/v1/audio/speech"]
allowed_methods = ["POST"]
workspaces = ["~/code/explainers"]
```

### 2.4 Failure paths, degenerate inputs, and observability

- **Empty `[http_proxy]` table:** Valid no-op.
- **Missing required field (`url`, `token_file`, or `listen`):** Refused by `yolo config check`, `yolo check`, and launch, naming the missing key and the `yolo config set` command to fix it.
- **Unreadable, symlinked, or wrong-mode `token_file`:** Refused on the host before container startup by the existing `fencedfile.go` check (with `chmod 600` / path guidance); never degrades to an unauthenticated proxy.
- **Unknown key inside `[http_proxy.<name>]`:** Refused by config validation (no silent ignore).
- **Port collision on `listen`:** Refused before startup when two active proxies (pack-free or pack-declared) claim the same `listen` address in one launch.
- **Non-existent workspace path in `workspaces`:** Warned in `yolo config check` / `yolo check` (a repo may be temporarily absent or on another machine), never matched against another workspace.
- **Observable status:** `yolo config check` validates schema, URL, token-file path, route/method syntax, and collisions; `yolo loopholes status` lists pack-free HTTP proxies with their active/dormant/skipped standing for the current workspace (redacting `token_file` bytes and showing only the host path to the user on the host).

## 3. Non-goals

- **No arbitrary host commands in user config.** Pack-free config definitions are strictly limited to core's declarative `http-auth-proxy`. Custom host daemons, CLIs, skills, or call brokers still require a pack.
- **No workspace-chosen `url` or `token_file`.** Preserves [`OQ-HP1`](../reference/loophole-system.md#oq-hp1) unconditionally.
- **No per-call approval doorbell (a host-side interactive per-call approval prompt, as used by broker writes) or custom response rewriting.** Uses `internal/httpauthproxy/` as built (static route/method ceilings, header strip/inject, SSE flushing, redirect refusal).
- **No change to existing pack `[http_proxy]` loopholes.** Packs declaring `[http_proxy]` in `loophole.toml` keep working identically.

## 4. Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| **Bypassing the per-workspace config-change gate ([`LG-D12`](../reference/loophole-grants.md#LG-D12))** if user-config `workspaces` silently grants access without a gate prompt. | Resolved explicitly in [OQ-PFHP1](#OQ-PFHP1); the leaning preserves a one-time gate approval line for each targeted workspace. |
| **Namespace collision with pack names** if `[allow.<name>]` / `[requests.<name>]` share one flat table with pack-free proxies. | Resolved explicitly in [OQ-PFHP2](#OQ-PFHP2); the leaning isolates pack-free proxies under `[http_proxy.<name>]` and `[requests.http_proxy.<name>]`. |
| **Leaking host paths or proxy existence into unrelated jails** through inherited config or always-on daemons. | Strip `http_proxy` from inherited jail config (`PFHP-D1`) and enforce zero-footprint skip for non-granted workspaces (`PFHP-D6`). |
| **Workspace impersonation via bare directory names** (for example `/tmp/explainers`). | Require canonical absolute/`~` host paths in `workspaces` (`PFHP-D3`). |
| **Divergent proxy logic** between pack `[http_proxy]` and pack-free `[http_proxy]`. | Synthesize the same internal `loopholes.Loophole` + `loopholedecl.HTTPProxy` record so validation, settings snapshots, disclosure, `svcendpoint`, and `yolo-jaild` share one code path. |

## 5. Open Questions

1. 💬 **OQ-PFHP1: How should a pack-free `[http_proxy.<name>]` be scoped and gated for a workspace?**

   Suppose you add `[http_proxy.litellm-tts]` in `~/.config/yolo-jail/config.toml` so only `~/code/explainers` can call LiteLLM `/v1/audio/speech`. Under **Option A (two-layer opt-in)**, user config lists allowed workspaces (`workspaces = ["~/code/explainers"]`) and `explainers/yolo-jail.toml` must also opt in via a request block before the launch gate approves it. Under **Option B (direct `workspaces` targeting + optional `on_request`)**, listing `workspaces = ["~/code/explainers"]` directly targets that workspace (shown once at its launch gate, with no `yolo-jail.toml` edit needed), while `on_request = true` lets any workspace opt in or narrow routes/methods. Under **Option C (user-only `workspaces`)**, only `workspaces = [...]` exists and workspace configs never reference pack-free proxies.

   <!-- vantage: question id=OQ-PFHP1 leaning="Option B — direct workspaces targeting (shown once at that workspace's launch gate, no yolo-jail.toml edit required) plus optional on_request = true for workspaces that want to opt in or narrow routes/methods." -->

   _Leaning:_ Option B — direct `workspaces` targeting (shown once at that workspace's launch gate, no `yolo-jail.toml` edit required) plus optional `on_request = true` for workspaces that want to opt in or narrow routes/methods.

   **Answer:**
   > Option A (two-layer opt-in) as the baseline, **and** allow user config (`~/.config/yolo-jail/config.toml`) to directly opt in specific workspaces or all workspaces (e.g. `workspaces = [...]` or `workspaces = ["*"]`) when the user wants, with **no** workspace-level confirmation/launch-gate prompt (we trust explicit user-config workspace targeting).

2. 💬 **OQ-PFHP2: Where should pack-free proxy definitions and workspace requests live in the TOML namespace?**

   Today, `[allow.<pack>]` and `[requests.<pack>]` belong strictly to selected packs (`packs = [...]` in [`user-config.md`](../reference/config/user-config.md#one-switch-packs)), and unknown names are refused. Under **Option A (dedicated namespace)**, every proxy field (`url`, `token_file`, `listen`, `env`, ceilings, and scoping) lives in one `[http_proxy.<name>]` table in `~/.config/yolo-jail/config.toml`, `[allow.<pack>]` stays pack-only, and any workspace opt-in uses `[requests.http_proxy.<name>]`. Under **Option B (shared `[allow.<name>]` / `[requests.<name>]`)**, transport fields live in `[http_proxy.<name>]` while ceilings and scoping live in `[allow.<name>]` and `[requests.<name>]`, sharing the pack namespace with collision refusals.

   <!-- vantage: question id=OQ-PFHP2 leaning="Option A — keep all user-scope fields in one [http_proxy.<name>] table and use [requests.http_proxy.<name>] for workspace opt-ins so [allow.<pack>] stays strictly pack-owned." -->

   _Leaning:_ Option A — keep all user-scope fields in one `[http_proxy.<name>]` table and use `[requests.http_proxy.<name>]` for workspace opt-ins so `[allow.<pack>]` stays strictly pack-owned.

   **Answer:**
   > Option A — dedicated namespace: all user-scope fields live in `[http_proxy.<name>]` in `~/.config/yolo-jail/config.toml`, workspace opt-ins use `[requests.http_proxy.<name>]`, and `[allow.<pack>]` stays strictly pack-only.

## 6. Decision Ledger

All `PFHP-D*` rows below are **designer's decisions** grounded in standing rulings ([`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP3`](../reference/loophole-system.md#oq-hp3), [`UHP-D32`](unified-workspace-home-plan.md#UHP-D32)); none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="PFHP-D1"></a>`PFHP-D1` | **Designer's decision (reversible by owner):** `[http_proxy.<name>]` is strictly user-scope only (refused in workspace config, stripped from inherited jail config) and executes only core's `http-auth-proxy` daemon — never arbitrary host commands. | 2026-12-09 | [§2.1](#21-core-owned-config-declarations-pfhp-d1) | No |
| <a id="PFHP-D2"></a>`PFHP-D2` | **Designer's decision (reversible by owner):** Reuse `internal/httpauthproxy/` validators and runtime verbatim (`url` loopback-or-HTTPS per [`OQ-HP1`](../reference/loophole-system.md#oq-hp1), host-only fenced `token_file` `O_NOFOLLOW`/`0600`/`<= 8 KiB` per [`OQ-HP3`](../reference/loophole-system.md#oq-hp3), route/method ceilings and non-suppressible launch disclosure per [`OQ-HP2`](../reference/loophole-system.md#oq-hp2), SSE flushing, redirect refusal). | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | No |
| <a id="PFHP-D3"></a>`PFHP-D3` | **Designer's decision (reversible by owner):** Workspace targets in user config must be canonical absolute/`~`-prefixed host paths (matching `workspace_sets` and `resource_groups.workspaces`); bare directory basenames and relative paths are refused. | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | No |
| <a id="PFHP-D4"></a>`PFHP-D4` | **Designer's decision (reversible by owner):** Require explicit loopback `listen` (`host:port`) on `[http_proxy.<name>]` and refuse duplicate `listen` addresses among proxies active in the same launch. Rejected: auto-assigning ephemeral loopback ports (non-deterministic URLs across restarts) and silently sharing a port across proxies (cross-service routing ambiguity). | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | No |
| <a id="PFHP-D5"></a>`PFHP-D5` | **Designer's decision (reversible by owner):** Proxy names must match `^[a-z0-9][a-z0-9_-]*$`, and collisions with any selected pack's loophole name are refused by validation and launch. | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | No |
| <a id="PFHP-D6"></a>`PFHP-D6` | **Designer's decision (reversible by owner):** Non-granted workspaces have zero runtime footprint — no host daemon, no settings snapshot, no `.endpoint`, no jail adapter, and no exported `env` variable. | 2026-12-09 | [§2.3](#23-workspace-scoping-and-zero-footprint-isolation-pfhp-d6) | No |

## 7. Queue hand-off

### Route pack-free HTTP proxy design into build items

Users who want to expose a single authenticated local or remote HTTP service (such as LiteLLM `/v1/audio/speech`) to one workspace currently have to scaffold a custom pack with `pack.toml`, `loophole.toml`, and a `packs` entry. Because the workspace scoping model and TOML namespace require owner rulings on [OQ-PFHP1](#OQ-PFHP1) and [OQ-PFHP2](#OQ-PFHP2), this design-seat item waits on those two open questions, then folds the owner's answers into this design document, updates the companion implementation plan, and cuts the settled build items.

- **Outcomes:**
  - Fold the owner's rulings on workspace scoping and TOML namespace into the normative design and Decision Ledger.
  - Complete the companion implementation plan against the current repository tree and remove all open questions.
  - Declare the bounded build items for config parsing, validation, launch wiring, env export, and tests.
- **Agent Details:**
  - **Ref:** [`docs/design/pack-free-http-proxy.md`](pack-free-http-proxy.md), [`docs/design/pack-free-http-proxy-plan.md`](pack-free-http-proxy-plan.md), [`docs/intake/item-idea-fc49db877b.txt`](../intake/item-idea-fc49db877b.txt).
  - **Where:** `docs/design/pack-free-http-proxy.md`, `docs/design/pack-free-http-proxy-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/pack-free-http-proxy.md docs/design/pack-free-http-proxy-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `pack-free-http-proxy.md`.

<!-- tillr: item id="item-design-pack-free-http-proxy" seat="design" paths="docs/design/pack-free-http-proxy.md,docs/design/pack-free-http-proxy-plan.md,docs/plans/roadmap.md" from="item-idea-fc49db877b" prose="2" -->

- **c1:** Fold the owner's rulings on [OQ-PFHP1](#OQ-PFHP1) and [OQ-PFHP2](#OQ-PFHP2) into the normative body and Decision Ledger of `docs/design/pack-free-http-proxy.md`, updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote `docs/design/pack-free-http-proxy-plan.md` from a design seed to a complete implementation plan with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update `docs/plans/roadmap.md` to reflect the settled design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
