---
title: "Pack-free, workspace-scoped HTTP auth proxies in user config"
date: 2026-12-17
status: accepted
stage: DECIDED
next: "Execute accepted Tasks t1–t4 in pack-free-http-proxy-plan.md; graduate to BUILT only after their evidence lands"
tags: [design, loopholes, http-proxy, config, workspace-scoping]
summary: "Let users declare workspace-scoped [http_proxy.<name>] entries directly in ~/.config/yolo-jail/config.toml, reusing internal/httpauthproxy/ and its host-fenced token boundary without authoring a custom pack."
vantage:
  status-chip: true
---

# Pack-free, workspace-scoped HTTP auth proxies in user config

**Status:** 2026-12-17. Core config, validation, launch synthesis, status, and unit tests landed in `91b28deff` (verified at `8d767bc4f`); Apple Container setup-census alignment, config-gate call-site tests, real-jail integration tests, and reference docs remain in [`pack-free-http-proxy-plan.md`](pack-free-http-proxy-plan.md). **Known defect (found 2026-12-23):** a launch on `podman-self` with a granted `[http_proxy.<name>]` crashes before the container starts, because the synthesized loophole has no `JailEnv`; plan Task `t3` carries the fix and its regression test.

> **In short.** Users can declare a workspace-scoped HTTP/SSE auth proxy directly in `~/.config/yolo-jail/config.toml` under `[http_proxy.<name>]` and reuse `internal/httpauthproxy/`'s host-fenced token boundary without authoring a custom pack.

**Why it matters.** Giving a single workspace such as `explainers` access to a local authenticated service (such as LiteLLM `/v1/audio/speech`) previously required creating a custom pack directory (`pack.toml`, `loophole.toml`, `[settings.*]`, `[[grants]]`, `[[env]]`), selecting it in `packs = [...]`, and configuring `[allow.<pack>]`, even when no CLI, binary, or skill is involved.

**The shape.** User-scope `[http_proxy.<name>]` declarations in `~/.config/yolo-jail/config.toml` synthesize core-owned `http-auth-proxy` loopholes on the host, reuse the existing `svcendpoint` socket front and `yolo-jaild http-auth-proxy` adapter, admit workspaces via two-layer opt-in (`on_request = true` + `[requests.http_proxy.<name>]`) or direct user-config targeting (`workspaces = [...]` / `["*"]`), export optional loopback URL environment variables into granted jails, and start nothing in non-matching workspaces.

**Cost.** Adds a dedicated user-scope `[http_proxy.<name>]` table and workspace `[requests.http_proxy.<name>]` opt-in namespace outside `packs = [...]` (keeping `[allow.<pack>]` strictly pack-only), plus validation, status, and launch disclosure across `yolo config check`, `yolo check`, `yolo loopholes status`, and launch.

**Start at [§2](#2-settled-shape)** — the config contract, workspace scoping, gating, setup parity, and runtime lifecycle.

**Needs your ruling:** None.

**Reads with:** [`pack-free-http-proxy-plan.md`](pack-free-http-proxy-plan.md) (the companion implementation plan — file map, reuse points, verification gates, and remaining build tasks), [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) (the shipped declarative `[http_proxy]` contract, [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4)), [`loophole-grants.md`](../reference/loophole-grants.md) (two-layer grant approval and [`LG-D12`](../reference/loophole-grants.md#LG-D12)), [`user-config.md`](../reference/config/user-config.md) (user config conventions and `packs` as the switch), and [`item-idea-fc49db877b.txt`](../intake/item-idea-fc49db877b.txt) (the verbatim saved idea).

---

## 1. Problem and current state

The declarative HTTP/SSE auth-proxy loophole (`internal/httpauthproxy/`, graduated into [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) under [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4)) already separates the three actors cleanly:

1. **The jailed agent** talks to a loopback adapter (`yolo-jaild http-auth-proxy`) and never sees the real bearer token, cannot spoof host-injected headers, and cannot redirect the upstream destination.
2. **The workspace config** (`yolo-jail.toml`) cannot choose `url` or `token_file`; it can only request access or narrower route/method subsets within the user-scope ceiling (`internal/config/validate_httpproxy.go`).
3. **The user config** (`~/.config/yolo-jail/config.toml`) owns `url`, `token_file` (host-only fenced file: `O_NOFOLLOW`, host UID, regular file, mode `0600`, `<= 8 KiB`), and optional `allowed_routes` / `allowed_methods`.

Today, however, `[http_proxy]` can only be declared inside a pack's `loophole.toml`. Wiring a one-off local or remote authenticated HTTP endpoint for a single workspace forces the user to scaffold a local pack (`pack.toml` + `loopholes/<name>/loophole.toml`), add `"local/<name>"` to `packs = [...]`, and then configure `[allow.<name>]`. That pack ceremony makes sense when shipping a CLI, skills, or custom host daemon; it is pure boilerplate when the user only wants a host-fenced bearer-token proxy for one local service in one workspace.

## 2. Settled shape

### 2.1 Core-owned config declarations and dedicated namespace (`PFHP-D1`)

A **pack-free HTTP proxy** *(coined here: a declarative HTTP/SSE auth proxy defined directly in user config without a pack manifest, executed exclusively by core's `yolo internal daemon http-auth-proxy` and `yolo-jaild http-auth-proxy`)* uses a **dedicated TOML namespace** (owner ruling [`OQ-PFHP2`](#OQ-PFHP2)):

- All user-scope fields (`url`, `token_file`, `listen`, `env`, `allowed_routes`, `allowed_methods`, `caller_token`, `strip_headers`, `inject_headers`, `workspaces`, and `on_request`) live together in `[http_proxy.<name>]` in `~/.config/yolo-jail/config.toml` (and `config.d/*.toml`).
- Workspace opt-ins and optional route/method narrowings live under `[requests.http_proxy.<name>]` in `yolo-jail.toml` (or `yolo-jail.local.toml`).
- `[allow.<pack>]` stays strictly pack-only: pack-free proxies never share `[allow.<name>]`, and `[allow.http_proxy]` is refused unless a selected pack or declared broker is named `http_proxy`.

`[http_proxy.<name>]` is strictly **user-scope only** (`PFHP-D1`):

- Writing `[http_proxy]` or `[http_proxy.<name>]` in `yolo-jail.toml` or `yolo-jail.local.toml` is a config validation error naming `~/.config/yolo-jail/config.toml` and `yolo config set`.
- `http_proxy` is stripped from inherited in-jail config snapshots (the same `preflight=false, nested=false` inheritance exclusion used for `workspace_sets` and `resource_groups` in [`inherit.go`](../../internal/config/inherit.go)) so host paths (`token_file`, workspace paths) never leak into a jail's view of config.
- Unlike legacy JSONC `loopholes.<name>` entries, a pack-free `[http_proxy.<name>]` carries **no** arbitrary shell `command`: core always runs `CoreHTTPAuthProxyHostDaemon()` (`yolo internal daemon http-auth-proxy`) behind `svcendpoint`'s `publishes = "socket"` authenticated loopback-TLS front.

### 2.2 Fields and trust boundary (`PFHP-D2`–`PFHP-D5`)

Every field reuses the exact validators already built in `internal/httpauthproxy/` and `internal/loopholedecl/`:

| Field | Required | Meaning and validation |
| :--- | :--- | :--- |
| `url` | Yes | Upstream base URL; validated with `httpauthproxy.ValidateUpstreamURL` (plain `http://` on host loopback `127.0.0.1`, `[::1]`, `localhost` only; `https://` required for all non-loopback targets, per [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)). |
| `token_file` | Yes | Host path to a host-owned, non-symlink regular file (`O_NOFOLLOW`), mode `0600`, `<= 8 KiB`; validated with `httpauthproxy.ValidateTokenFilePath` and read strictly on the host via `internal/httpauthproxy/fencedfile.go`. Never enters the jail or logs. |
| `listen` | Yes (`PFHP-D4`) | Jail-side loopback `host:port` (for example `127.0.0.1:8320`); validated with `loopholedecl.ListenAddressProblem`. Duplicate `listen` addresses among proxies active in the same launch are refused before container startup. |
| `env` | No | Optional environment variable name (string, or list of valid names passing `loopholedecl.ValidHTTPProxyEnvName`: `^[A-Za-z_][A-Za-z0-9_]*$`, excluding `YOLO_*` and reserved shell identity/path variables) exported into granted jails as `http://<listen>` (with no trailing slash). Omitted when no env export is needed. |
| `allowed_routes` | No | Optional route pattern ceiling (`httpauthproxy.ValidateRoutePatterns`, for example `["/v1/audio/speech"]`). Omitted or `["*"]` is treated as a coarse ceiling and disclosed loudly at launch ([`OQ-HP2`](../reference/loophole-system.md#oq-hp2)). |
| `allowed_methods` | No | Optional HTTP method ceiling (`httpauthproxy.ValidateHTTPMethods`, for example `["POST"]`). Omitted is treated as a coarse ceiling and disclosed loudly at launch. |
| `caller_token` | No (default `false`) | When `true`, the jail-side adapter demands the launch's per-launch caller token (`YOLO_SERVICE_<SLUG>_TOKEN`), matching pack `[http_proxy].caller_token`. |
| `strip_headers` | No | Additional request header names stripped before forwarding (on top of `Authorization`, `Proxy-*`, `Yolo-*`, hop-by-hop headers, and `inject_headers`), validated with `loopholedecl.ValidHTTPProxyHeaderName`. |
| `inject_headers` | No | Mapping of `Header-Name = "value"` injected on every forwarded request (literals or host-derived tokens such as `{actor}`, `{workspace_name}`), validated with `loopholedecl.ValidHTTPProxyHeaderName` (and forbidding `Authorization`). |
| `workspaces` | No | List of canonical absolute/`~`-prefixed host workspace paths (`PFHP-D3`), or `"*"` for all workspaces, directly opted in by user config with no workspace-level confirmation/launch-gate prompt ([`OQ-PFHP1`](#OQ-PFHP1)). |
| `on_request` | No (default `false`) | When `true`, enables the two-layer opt-in baseline ([`OQ-PFHP1`](#OQ-PFHP1)): workspaces declaring `[requests.http_proxy.<name>]` in `yolo-jail.toml` (approved through the workspace config-change gate) are granted access within the user-scope ceiling. |

Additional constraints:

- **Explicit loopback `listen` address (`PFHP-D4`).** Every `[http_proxy.<name>]` declares an explicit jail-side loopback `host:port` (validated with `loopholedecl.ListenAddressProblem`), and duplicate `listen` addresses among proxies active in the same launch (pack-free or pack-declared) are refused before container startup. Non-overlapping workspaces may reuse the same `listen` port because only proxies active in the launching workspace collide. Rejected alternatives: auto-assigning ephemeral loopback ports (makes the jail-side URL non-deterministic across restarts for callers that do not read `env`) and silently sharing one port across proxies (requires path-prefix multiplexing and risks cross-service routing ambiguity).
- **Canonical host paths and `"*"` wildcard for workspace targeting (`PFHP-D3`).** Each entry in `workspaces` must be either the literal `"*"` (matching all workspaces, per owner ruling [`OQ-PFHP1`](#OQ-PFHP1)) or an absolute host path (supporting leading `~/` expansion on the host) canonicalized the same way `workspace_sets` ([`workspacesets.go`](../../internal/config/workspacesets.go)) and `resource_groups.workspaces` ([`resourcegroups.go`](../../internal/config/resourcegroups.go)) match workspaces. Bare directory names (such as `"explainers"`), relative paths, bare `"~"`, and `"~user/..."` are refused with a message naming the absolute/`~/` form, so an unrelated directory sharing the basename cannot match.
- **Identifier grammar and collision refusal (`PFHP-D5`).** `<name>` must match `^[a-z0-9][a-z0-9_-]*$` so service env slugs, socket paths, and settings snapshot names stay safe and deterministic. A pack-free `[http_proxy.<name>]` that collides with any selected pack's loophole name is refused by `yolo config check` and launch, naming both definitions.

### 2.3 Workspace scoping, gating, and zero-footprint isolation (`PFHP-D6`, `PFHP-D7`)

Pack-free HTTP proxies exist specifically so a single workspace (such as `explainers`) can reach a host-fenced local service while every other workspace gets nothing. Owner ruling [`OQ-PFHP1`](#OQ-PFHP1) settles two admission modes on one pure resolver (`config.ResolvePackFreeHTTPProxies`):

1. **Two-layer opt-in (baseline):** User config declares `[http_proxy.<name>]` with `on_request = true` (holding `url`, `token_file`, `listen`, and optional ceilings). A workspace opts in by adding `[requests.http_proxy.<name>]` to `yolo-jail.toml` (or `yolo-jail.local.toml`), optionally narrowing `allowed_routes` and/or `allowed_methods`. Because `[requests.http_proxy.<name>]` is workspace config read by `ReadWorkspaceForGate` and retained in `approvalConfigPartWith`, adding or modifying it triggers the standard per-workspace config-change launch gate (`runConfigGate` / `ApproveWorkspaceRead`).
2. **Direct user-config workspace targeting:** User config declares `workspaces = ["~/code/explainers"]` (specific canonical paths) or `workspaces = ["*"]` (all workspaces) in `[http_proxy.<name>]`. Targeted workspaces receive the proxy directly without any `yolo-jail.toml` edit and with **no** workspace-level confirmation/launch-gate prompt, because explicit user-config workspace targeting is trusted on its own.

Pure admission and narrowing rules (`PFHP-D7`, designer decision, reversible by owner):

- **Admission predicate:** `granted = wsMatched || (on_request && reqPresent)`. When a proxy sets both `workspaces` and `on_request = true`, OR semantics apply: a workspace is granted if it matches `workspaces` OR if it opts in via `[requests.http_proxy.<name>]`.
- **Three standings:**
  - `active`: `granted == true` (reason records whether targeted by `workspaces` or requested via `[requests.http_proxy.<name>]`).
  - `dormant`: neither `workspaces` nor `on_request = true` is configured — valid, default-deny, grants access to **no** workspace.
  - `skipped`: `workspaces` or `on_request = true` is configured, but this workspace is neither targeted nor opted in.
- **Monotonic workspace narrowing:** `[requests.http_proxy.<name>]` permits **only** `allowed_routes` and `allowed_methods` (any user-only key such as `url` or `token_file` is refused naming `yolo config set http_proxy.<name>.<key> <value> --user`; any unknown key is refused). Whenever a workspace is granted — whether by `on_request` or by direct `workspaces` match — a valid `[requests.http_proxy.<name>]` table narrows effective routes/methods within the user-scope ceiling (`RoutesWithinCeiling`, `MethodsWithinCeiling`). Narrowing is strictly monotonic: a workspace request can never widen a ceiling and never grants access when `on_request = false` and the workspace is not in `workspaces`.
- **Zero footprint in non-granted jails (`PFHP-D6`):** Unlike a pack loophole whose daemon runs in every jail and returns a refusal without a grant ([`loophole-grants.md` §4.1](../reference/loophole-grants.md#41-one-rule-for-every-loophole)), a pack-free HTTP proxy that does **not** cover the launching workspace starts **no** host daemon, writes **no** settings snapshot, publishes **no** `.endpoint`, starts **no** jail-side adapter, and exports **no** `env` variable. Other jails cannot observe that the proxy even exists in user config.
- **Private snapshot and non-suppressible disclosure:** For a workspace that *is* granted access, launch writes the private `0600` host-only settings snapshot (`publishLoopholeSettings`), emits the non-suppressible launch disclosure line naming the proxy, target URL, route/method ceilings, and exported env vars (`discloseHTTPProxySettings`), and runs the host proxy + jail-side adapter (and exports `env` variables as `http://<listen>` via `composeHTTPProxyClientEnv`, refusing collisions with any other env declaration).

**Examples:**

```toml
# 1. Direct user-config targeting (no yolo-jail.toml edit, no workspace launch-gate prompt):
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

```toml
# 2. Two-layer opt-in baseline (workspace requests and optionally narrows; approved at launch gate):
# ~/.config/yolo-jail/config.toml
[http_proxy.internal-api]
url = "https://api.internal.example"
token_file = "~/.config/internal-api/token"
listen = "127.0.0.1:8321"
env = "INTERNAL_API_URL"
allowed_routes = ["/v1/*"]
allowed_methods = ["GET", "POST"]
on_request = true

# <workspace>/yolo-jail.toml
[requests.http_proxy.internal-api]
allowed_routes = ["/v1/audio/speech"]
allowed_methods = ["POST"]
```

### 2.4 Setup parity and honest non-claims (`PFHP-D8`)

Pack-free HTTP proxies ride on each backend's host-service loopback-TLS admission (`HostServiceAdmittedOn` in `internal/cli/run/loopholesruntime.go`):

| Setup | Disposition | Behavior |
| :--- | :--- | :--- |
| `podman-self` (Linux & macOS) | Honored | Host daemon `yolo internal daemon http-auth-proxy` + loopback-TLS front + in-jail `yolo-jaild http-auth-proxy` + `env` export. |
| `seatbelt-self`, `seatbelt-yolo-account` (`macos-user`) | Honored | Same host daemon + loopback-TLS front + sandboxed guest/host adapter + `env` export. |
| `apple-container-self` | Unsupported / warned | `HostServiceAdmittedOn` on `rt == "container"` admits only `openai-auth-broker` and Claude credential views (no general container-to-Mac host-service loopback-TLS forwarding). Setup census (`internal/setupcensus/configkeys.go`) and `userguide/reference/settings-per-setup.md` must report this honestly rather than claiming `honored`, and a launch with a granted `[http_proxy.<name>]` on `apple-container-self` must emit a clear notice naming `--setup podman-self` or `--setup seatbelt-self` instead of silently starting no daemon. |
| `yolo host` | Not applicable | Runs directly on the host without a jail loopback boundary (`internal/render/configkeys.go` marks `http_proxy` `KeyNotApplicable`). |

### 2.5 Failure paths, degenerate inputs, and observability

- **Empty `[http_proxy]` table:** Valid no-op.
- **Missing required field (`url`, `token_file`, or `listen`):** Refused by `yolo config check`, `yolo check`, and launch, naming the missing key and the `yolo config set` command to fix it.
- **Unreadable, symlinked, or wrong-mode `token_file`:** Refused on the host before container startup by the existing `fencedfile.go` check (with `chmod 600` / path guidance); never degrades to an unauthenticated proxy.
- **Unknown key inside `[http_proxy.<name>]` or `[requests.http_proxy.<name>]`:** Refused by config validation (no silent ignore).
- **Undefined `[requests.http_proxy.<name>]` or ceiling violation:** Refused by validation naming `~/.config/yolo-jail/config.toml` and `yolo config set` (for missing definitions) or the violated route/method ceiling.
- **Env name collision:** `composeHTTPProxyClientEnv` refuses launch if an `http_proxy.<name>.env` variable collides with user env, pack env, or another active proxy's env, naming both declarations.
- **Port collision on `listen`:** Refused before startup when two active proxies (pack-free or pack-declared) claim the same `listen` address in one launch.
- **Non-existent workspace path in `workspaces`:** Warned in `yolo config check` / `yolo check` (a repo may be temporarily absent or on another machine), never matched against another workspace.
- **Restart timing:** `http_proxy` changes take effect `AtNextRestart` (`internal/changetiming/changetiming.go`); an attach never re-stages or mutates a running jail's proxy set.
- **Observable status:** `yolo config check` validates schema, URL, token-file path, route/method syntax, ceilings, and collisions; `yolo loopholes status` (plain text and `--format json`) lists pack-free HTTP proxies with their `active`/`dormant`/`skipped` standing, reason, listen address, exported env vars, and host `token_file` path while never printing token bytes.

## 3. Non-goals

- **No arbitrary host commands in user config.** Pack-free config definitions are strictly limited to core's declarative `http-auth-proxy`. Custom host daemons, CLIs, skills, or call brokers still require a pack.
- **No workspace-chosen `url` or `token_file`.** Preserves [`OQ-HP1`](../reference/loophole-system.md#oq-hp1) unconditionally.
- **No per-call approval doorbell (a host-side interactive per-call approval prompt, as used by broker writes) or custom response rewriting.** Uses `internal/httpauthproxy/` as built (static route/method ceilings, header strip/inject, SSE flushing, redirect refusal).
- **No change to existing pack `[http_proxy]` loopholes.** Packs declaring `[http_proxy]` in `loophole.toml` keep working identically.

## 4. Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| **Untrusted workspace self-granting access** without user approval ([`LG-D12`](../reference/loophole-grants.md#LG-D12)). | Settled in [`OQ-PFHP1`](#OQ-PFHP1): two-layer opt-in (`on_request = true` + `[requests.http_proxy.<name>]`) goes through the workspace config-change launch gate, while explicit user-config targeting (`workspaces = [...]` / `["*"]`) is trusted with no workspace prompt and still emits non-suppressible launch disclosure. |
| **Namespace collision with pack names** if `[allow.<name>]` / `[requests.<name>]` share one flat table with pack-free proxies. | Settled in [`OQ-PFHP2`](#OQ-PFHP2): user-scope fields live in `[http_proxy.<name>]`, workspace opt-ins live in `[requests.http_proxy.<name>]`, and `[allow.<pack>]` stays strictly pack-only; proxy names colliding with selected pack loopholes are refused (`PFHP-D5`). |
| **Leaking host paths or proxy existence into unrelated jails** through inherited config or always-on daemons. | Strip `http_proxy` from inherited jail config (`PFHP-D1`) and enforce zero-footprint skip for non-granted workspaces (`PFHP-D6`). |
| **Workspace impersonation via bare directory names** (for example `/tmp/explainers`). | Require canonical absolute/`~/` host paths (or explicit `"*"`) in `workspaces` (`PFHP-D3`). |
| **Divergent proxy logic** between pack `[http_proxy]` and pack-free `[http_proxy]`. | Synthesize the same internal `loopholes.Loophole` + `loopholedecl.HTTPProxy` record (`internal/loopholes/corehttpproxy.go`) so validation, settings snapshots, disclosure, `svcendpoint`, and `yolo-jaild` share one code path. |
| **Silent setup mismatch on `apple-container-self`** where `HostServiceAdmittedOn` starts no proxy daemon while setup census claims `honored`. | Settled in `PFHP-D8`: align `internal/setupcensus/configkeys.go`, `userguide/reference/settings-per-setup.md`, and launch/check reporting with `HostServiceAdmittedOn`. |

## Decision Ledger

[`OQ-PFHP1`](#OQ-PFHP1) and [`OQ-PFHP2`](#OQ-PFHP2) are **owner rulings** (2026-12-10, `024543f57`, quoted verbatim). All `PFHP-D*` rows are **designer's decisions** grounded in standing rulings ([`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP3`](../reference/loophole-system.md#oq-hp3), [`UHP-D32`](unified-workspace-home-plan.md#UHP-D32)); the owner may overturn any `PFHP-D*` row.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-PFHP1"></a>[`OQ-PFHP1`](#OQ-PFHP1) | **Owner ruling (`024543f57`):** *"Option A (two-layer opt-in) as the baseline, **and** allow user config (`~/.config/yolo-jail/config.toml`) to directly opt in specific workspaces or all workspaces (e.g. `workspaces = [...]` or `workspaces = ["*"]`) when the user wants, with **no** workspace-level confirmation/launch-gate prompt (we trust explicit user-config workspace targeting)."* | 2026-12-10 | [§2.3](#23-workspace-scoping-gating-and-zero-footprint-isolation-pfhp-d6-pfhp-d7) | Partial (`91b28deff`; gate call-site & integration tests open) |
| <a id="OQ-PFHP2"></a>[`OQ-PFHP2`](#OQ-PFHP2) | **Owner ruling (`024543f57`):** *"Option A — dedicated namespace: all user-scope fields live in `[http_proxy.<name>]` in `~/.config/yolo-jail/config.toml`, workspace opt-ins use `[requests.http_proxy.<name>]`, and `[allow.<pack>]` stays strictly pack-only."* | 2026-12-10 | [§2.1](#21-core-owned-config-declarations-and-dedicated-namespace-pfhp-d1) | Partial (`91b28deff`; `[allow.http_proxy]` & CLI tests open) |
| <a id="PFHP-D1"></a>`PFHP-D1` | **Designer's decision (reversible by owner):** `[http_proxy.<name>]` is strictly user-scope only (refused in workspace config, stripped from inherited jail config) and executes only core's `http-auth-proxy` daemon — never arbitrary host commands. | 2026-12-09 | [§2.1](#21-core-owned-config-declarations-and-dedicated-namespace-pfhp-d1) | Yes (`91b28deff`) |
| <a id="PFHP-D2"></a>`PFHP-D2` | **Designer's decision (reversible by owner):** Reuse `internal/httpauthproxy/` validators and runtime verbatim (`url` loopback-or-HTTPS per [`OQ-HP1`](../reference/loophole-system.md#oq-hp1), host-only fenced `token_file` `O_NOFOLLOW`/`0600`/`<= 8 KiB` per [`OQ-HP3`](../reference/loophole-system.md#oq-hp3), route/method ceilings and non-suppressible launch disclosure per [`OQ-HP2`](../reference/loophole-system.md#oq-hp2), SSE flushing, redirect refusal). | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | Partial (`91b28deff`; granted `podman-self` launch crashes, fix and real-jail integration witness open in plan Task `t3`) |
| <a id="PFHP-D3"></a>`PFHP-D3` | **Designer's decision (reversible by owner):** Workspace targets in user config must be canonical absolute/`~/`-prefixed host paths (matching `workspace_sets` and `resource_groups.workspaces`) or the literal `"*"` wildcard per [`OQ-PFHP1`](#OQ-PFHP1); bare directory basenames, relative paths, bare `"~"`, and `"~user/..."` are refused. | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | Yes (`91b28deff`) |
| <a id="PFHP-D4"></a>`PFHP-D4` | **Designer's decision (reversible by owner):** Require explicit loopback `listen` (`host:port`) on `[http_proxy.<name>]` and refuse duplicate `listen` addresses among proxies active in the same launch. Rejected: auto-assigning ephemeral loopback ports (non-deterministic URLs across restarts) and silently sharing a port across proxies (cross-service routing ambiguity). | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | Yes (`91b28deff`) |
| <a id="PFHP-D5"></a>`PFHP-D5` | **Designer's decision (reversible by owner):** Proxy names must match `^[a-z0-9][a-z0-9_-]*$`, and collisions with any selected pack's loophole name are refused by validation and launch. | 2026-12-09 | [§2.2](#22-fields-and-trust-boundary-pfhp-d2pfhp-d5) | Yes (`91b28deff`) |
| <a id="PFHP-D6"></a>`PFHP-D6` | **Designer's decision (reversible by owner):** Non-granted workspaces have zero runtime footprint — no host daemon, no settings snapshot, no `.endpoint`, no jail adapter, and no exported `env` variable. | 2026-12-09 | [§2.3](#23-workspace-scoping-gating-and-zero-footprint-isolation-pfhp-d6-pfhp-d7) | Partial (`91b28deff`; real-jail integration witness open) |
| <a id="PFHP-D7"></a>`PFHP-D7` | **Designer's decision (reversible by owner):** When both `workspaces` and `on_request = true` are set, admission uses OR semantics (`wsMatched \|\| (on_request && reqPresent)`). Whenever a workspace is granted, a valid `[requests.http_proxy.<name>]` may monotonically narrow `allowed_routes` / `allowed_methods` within the user-scope ceiling; it never widens ceilings and never grants access to an untargeted workspace when `on_request = false`. | 2026-12-17 | [§2.3](#23-workspace-scoping-gating-and-zero-footprint-isolation-pfhp-d6-pfhp-d7) | Partial (`91b28deff`; combined-mode tests open) |
| <a id="PFHP-D8"></a>`PFHP-D8` | **Designer's decision (reversible by owner):** Setup parity follows `HostServiceAdmittedOn`: `podman-self`, `seatbelt-self`, and `seatbelt-yolo-account` honor `[http_proxy.<name>]`; `yolo host` is `NotApplicable`; `apple-container-self` does not run general host services and must report `http_proxy` honestly (with next-step guidance naming `--setup podman-self` or `--setup seatbelt-self`) rather than claiming `honored`. | 2026-12-17 | [§2.4](#24-setup-parity-and-honest-non-claims-pfhp-d8) | No (Apple Container census/notice mismatch) |

## Queue hand-off

### Build hand-off: execute the accepted implementation plan

This document is **settled at `stage: DECIDED`**. [`OQ-PFHP1`](#OQ-PFHP1) and [`OQ-PFHP2`](#OQ-PFHP2) are owner-ruled, the normative config and trust boundaries are recorded in [§2](#2-settled-shape), and the remaining work is fully specified in the accepted [companion implementation plan](pack-free-http-proxy-plan.md). No build task should reopen the namespace or workspace-admission decisions; a changed requirement needs a new owner ruling or an explicit design amendment.

- **Outcomes:**
  - Execute plan Tasks `t1`–`t4`: Apple Container parity, launch-gate and CLI call-site tests, the `JailEnv` launch-crash fix with real-jail integration witnesses, and evergreen reference docs.
  - Preserve the landed `PFHP-D1`–`PFHP-D6` core seam rather than rebuilding proxy validation, token custody, or runtime transport.
  - Advance this document and its plan to `stage: BUILT` only after the four task criteria pass and their commit/test evidence is recorded.
- **Agent Details:**
  - **Ref:** [`docs/design/pack-free-http-proxy.md`](pack-free-http-proxy.md), [`docs/design/pack-free-http-proxy-plan.md`](pack-free-http-proxy-plan.md), [`docs/intake/item-idea-fc49db877b.txt`](../intake/item-idea-fc49db877b.txt).
  - **Where:** remaining task scopes are fixed by [`pack-free-http-proxy-plan.md`](pack-free-http-proxy-plan.md); graduation updates this design and that plan.
  - **Verify:** `uvx vantage-check check --strict docs/design/pack-free-http-proxy.md docs/design/pack-free-http-proxy-plan.md docs/plans/roadmap.md`, then confirm `uvx vantage-check index` lists `pack-free-http-proxy.md` under **Ready to build** with no open question attached.


