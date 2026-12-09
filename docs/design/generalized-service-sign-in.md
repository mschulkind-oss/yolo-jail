---
title: "Generalized host-side service sign-in: register once at user scope, grant per jail"
date: 2026-12-09
status: draft
stage: DESIGN
next: "Rule OQ-GS1 (initial sign-in vs MS-R2) and OQ-GS2 (default-off per-jail grant vs OQ-MA5/MA-D11)"
depends-on: []
tags: [design, auth, oauth, credentials, broker, mcp, http-proxy, grants]
summary: "Generalizes host-side `sign_in = \"once\"` service authentication beyond agent-adopted public-client MCP servers: user-level `[auth_services.<name>]` registration, host-only OAuth `client_secret` and refresh-token custody, consumer bindings for remote MCP servers, declarative `[http_proxy]` loopholes, `pack-brokers-http`, and future API brokers, and default-off per-jail grants. Surfaces two standing-ruling collisions (`MS-R2` and `OQ-MA5`/`MA-D11`) as open questions."
vantage:
  status-chip: true
design-audit:
  content-sha256: "6053758199ae7640339ac03ad4a0c47d4f3655b2410608ec386f4f68eb2b2148"
  open-oqs:
    - OQ-GS1
    - OQ-GS2
---

# Generalized host-side service sign-in: register once at user scope, grant per jail

**Status:** 2026-12-09. Nothing built. Drafted from the saved idea ([`item-idea-77f57a6687.txt`](../intake/item-idea-77f57a6687.txt)), broadening `YOLO-JAIL-20`.

> **In short.** Registering an OAuth service once at user scope should give yolo host-only custody
> of its `client_secret` and refresh token across every brokered consumer — remote MCP servers,
> `[http_proxy]` loopholes, and HTTP pack brokers — while keeping per-jail access default-off until
> a workspace is explicitly granted it.

**Why it matters.** Today, `mcp-auth` only shares public-client sign-ins adopted from an agent
(where no `client_secret` is needed) and shares them with every jail on the machine, while
`[http_proxy]` and `pack-brokers-http` only read static bearer token files or host env vars.
Confidential OAuth services (such as Google Drive/Docs MCP servers `drivemcp`/`docsmcp` or Drive
API brokers) cannot sign in inside a jail without leaking `client_secret`, and cannot safely share
one credential across unrelated workspaces without per-jail grants.

**The shape.** One user-scope `[auth_services.<name>]` registration table, one host-only
credential and single-refresher custody layer, consumer bindings across `mcp_servers`,
`[http_proxy]`, and `pack-brokers-http`, and default-off per-workspace grants via the existing
`allow` / `requests` ceiling and config-change gate.

**Cost.** One new user-scope config table, a generalized host custody store, and two standing
rulings that must be reconciled before implementation ([OQ-GS1](#OQ-GS1), [OQ-GS2](#OQ-GS2)).

**Start at [§3](#3-user-level-service-registration)** — the registration model and its custody
boundary. [§6](#6-default-off-per-workspace-and-per-jail-grants) covers per-jail grants, and
[§7](#7-open-questions) surfaces the two standing-ruling collisions.

**Needs your ruling:** [OQ-GS1](#OQ-GS1), [OQ-GS2](#OQ-GS2).

**Reads with:** [`mcp-auth-sharing.md`](mcp-auth-sharing.md) (remote MCP sharing, `OnceBroker`,
`MA-D11`, `MA-D26`, [`OQ-MA5`](mcp-auth-sharing.md#decision-ledger)), [`managed-mcp-sign-in.md`](../reference/managed-mcp-sign-in.md)
(`MS-R2`, sign-in points, delivery routes),
[`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)
(`[http_proxy]` and `internal/httpauthproxy` fenced-file contract),
[`pack-brokers-http.md`](pack-brokers-http.md) (HTTP pack-broker credential injection),
[`loophole-grants.md`](../reference/loophole-grants.md) (the ceiling / request / gate grant model).

---

## 1. Problem and scope

`YOLO-JAIL-20` surfaced a gap in yolo's credential architecture: confidential OAuth services such
as Google Drive and Docs remote MCP servers (`drivemcp`, `docsmcp`) require an OAuth
`client_secret` and a refresh token to mint short-lived access tokens, yet neither secret belongs
inside any jail. The same gap repeats for every other host-brokered OAuth service:

- **Remote MCP servers (`mcp-auth`):** `mcp_servers.<name>` with `sign_in = "once"` currently
  supports adopting a public-client sign-in from an agent's store
  ([`mcp-auth-sharing.md` §9.3](mcp-auth-sharing.md#93-adopting-a-sign-in-an-agent-already-has)).
  `MA-D26` anticipated a host-only `oauth.client_secret_command`, but it is not built and is tied
  to a single `mcp_servers.<name>` entry rather than reusable across services.
- **Declarative HTTP/SSE auth proxies (`[http_proxy]` / `internal/httpauthproxy`):**
  [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)
  injects a static bearer token from a host-fenced `token_file`, with no OAuth refresh lifecycle.
- **HTTP pack brokers (`pack-brokers-http`):**
  [`pack-brokers-http.md`](pack-brokers-http.md#http-binding-and-executor) injects a static
  credential from `host_env` or `fenced_file`, again with no OAuth refresh lifecycle.
- **Future API brokers (e.g., Google Drive, Docs, or workspace APIs):** a user should be able to
  register one OAuth service once at user scope and bind both an MCP server (`drivemcp`) and an
  HTTP API broker to it without duplicating client metadata, secrets, or sign-ins.

**Non-goals:**

- Core never names a provider or service (`google`, `slack`, `drivemcp`, `docsmcp`). Every
  provider-specific endpoint, scope, or URL lives in user config or a selected pack.
- Model logins (`claude-oauth-broker`, `openai-auth-broker`, `copilot-auth-broker`) remain on
  their own provider-shaped brokers and are not merged here
  ([`mcp-auth-sharing.md` §9.8](mcp-auth-sharing.md#98-how-this-sits-with-one-model-login-for-several-agents)).
- `MA-D18` stands unchanged: yolo never starts an authorization flow under another product's
  adopted client id, and never renders another product's client id into an agent's config.

## 2. Vocabulary

Terms from [`mcp-auth-sharing.md` §2](mcp-auth-sharing.md#2-vocabulary) (*sign-in*, *canonical
store*, *delivery route*, *one-sign-in server*) and
[`loophole-grants.md` §1](../reference/loophole-grants.md#1-the-verdict-in-four-words) (*ceiling*,
*request*, *granted*) keep their meanings. Four terms are *(coined here)*:

- **Service registration** *(coined here)* — a user-scope `[auth_services.<name>]` entry declaring
  how the host authenticates to one external OAuth service (endpoints, client id, host-only secret
  source, scopes). Registration holds no grant to any workspace.
- **Service custody store** *(coined here)* — the host-only, mode-`0600` canonical store holding
  each registered service's refresh token, current access token, expiry, and metadata. No jail
  mounts it.
- **Service consumer** *(coined here)* — a host-brokered surface (`mcp_servers.<name>`, an
  `[http_proxy]` pack, or a `pack-brokers-http` pack) that binds to a service registration to
  obtain short-lived access tokens.
- **Service grant** *(coined here)* — the per-workspace authorization that lets a specific jail's
  consumers receive access tokens from a named service registration.

## 3. User-level service registration

A service is registered once in user-scope `~/.config/yolo-jail/config.toml` under
`[auth_services.<name>]` (**`GS-D1`**, *designer decision; reversible by the owner*):

```toml
[auth_services.google-drive]
type = "oauth2"
issuer = "https://accounts.google.com"           # or explicit authorization_endpoint + token_endpoint
client_id = "1234567890-abc.apps.googleusercontent.com"
client_secret_file = "~/.config/yolo-jail/secrets/google-drive.secret"
# or: client_secret_command = ["pass", "show", "google-drive-oauth-secret"]
scopes = ["https://www.googleapis.com/auth/drive.readonly"]
callback_port = 8400                             # optional; host loopback only (if OQ-GS1 takes A)
```

**Schema and pure validation rules:**

| Field | Scope | Required | Rule |
| :--- | :--- | :--- | :--- |
| `type` | user only | yes | `"oauth2"` (v1); unknown values fail `yolo config check`. |
| `issuer` | user only | conditional | `https://` URL (or `http://` host loopback only). Used for RFC 8414 / OIDC discovery when explicit endpoints are omitted. |
| `authorization_endpoint`, `token_endpoint` | user only | conditional | `https://` URLs (or `http://` host loopback). Either `issuer` or `token_endpoint` is required (`authorization_endpoint` also required when interactive host login is used). |
| `client_id` | user only | yes | Non-empty string, no control characters. |
| `client_secret_file` | user only | optional | Absolute or `~/` path; mutually exclusive with `client_secret_command`. Validated by the fenced-file path rules of `internal/httpauthproxy/fencedfile.go` (no `..`, no control characters). |
| `client_secret_command` | user only | optional | Non-empty argv list (`string_list`), host-only, mutually exclusive with `client_secret_file` (extends `MA-D26`). |
| `scopes` | user only | optional | List of non-empty scope strings; default `[]`. |
| `callback_port` | user only | optional | Integer in `1024..65535`; ignored unless host interactive login is enabled ([OQ-GS1](#OQ-GS1)). |
| `resource` / `audience` | user only | optional | String passed as RFC 8707 `resource` or `audience` parameter on token requests when set. |

**Scope and degenerate inputs:**

- `[auth_services.*]` is **user-scope only**. Any appearance in a workspace config (`.yolo.toml`
  or `.yolo.local.toml`) or a pack manifest is refused at load and `yolo config check`, naming
  `yolo config set auth_services.<name>... --user`.
- An inline `client_secret = "..."` key is explicitly **refused** with a targeted message naming
  `client_secret_file` or `client_secret_command`, so secrets are never written into config files
  that users commit or inspect.
- Unknown keys inside `[auth_services.<name>]` are refused so misspelled security-bearing fields
  never degrade silently.
- An empty `[auth_services]` table is a no-op; a registered service with zero bound consumers
  validates cleanly and starts no per-jail daemon until a consumer binds it.
- Service names must match `[a-z0-9][a-z0-9_-]{0,63}`; duplicates cannot occur in TOML tables.

## 4. Host-only credential custody and refresh

The custody boundary is unconditional (**`GS-D2`**, *designer decision; reversible by the owner*):
**neither `client_secret` nor any `refresh_token` ever crosses into a jail.**

### 4.1 Secret loading

- **`client_secret_file`:** read strictly on the host using the exact fenced-file contract in
  [`internal/httpauthproxy/fencedfile.go`](../../internal/httpauthproxy/fencedfile.go) —
  descriptor-relative `O_NOFOLLOW` walk from `/`, regular file, owned by the current host UID,
  mode `0600`, `<= 8 KiB`, non-empty after trailing-newline trim, zero ASCII control characters.
  Errors never include the raw path or file bytes.
- **`client_secret_command`:** executed strictly on the host with no shell expansion (`exec.Command`
  with argv), a 10-second timeout, stdout capped at 8 KiB and trimmed of a single trailing newline,
  control characters rejected, and stderr never logged with token bytes.
- **Public clients:** when neither `client_secret_file` nor `client_secret_command` is set, token
  requests authenticate with `client_id` alone (PKCE / public-client refresh).
- **Failure path:** if reading the secret file or running the secret command fails during refresh,
  the refresh fails closed, records a token-free outcome note, and surfaces a plain next-step line
  naming `yolo auth status <service>` (or `yolo mcp-auth status` for MCP consumers).

### 4.2 Canonical service store and single refresher

- **One host-only store:** `~/.local/share/yolo-jail/service-auth/records.json` beside its lock
  file `records.lock`, mode `0600` (dir `0700`), atomic write-and-rename (**`GS-D3`**, *designer
  decision; reversible by the owner*). Never mounted into any container or guest sandbox.
- **One writer, serialized refresh:** reuses the `OnceBroker` concurrency and refresh model from
  [`internal/mcpauth/once.go`](../../internal/mcpauth/once.go) — per-record lock with re-read
  inside the lock so concurrent jails or consumers coalesce to one refresh per window.
- **Schedule and retry:** proactive refresh when `max(lifetime / 4, 10m)` remains; transient
  network/5xx failures back off at `30s, 1m, 2m, 5m`; definitive OAuth failures (`invalid_grant`,
  `invalid_client`, `unauthorized_client`) quarantine the spent refresh token's SHA-256 in memory
  so a revoked credential is never hammered in a loop and status reports the re-auth next step.
- **Rotation:** single-use refresh tokens are persisted atomically before any refreshed access
  token is returned to a caller.

### 4.3 Forbidden behavior

No launch, derive, snapshot, or diagnostic path may:

1. Render `client_secret`, `client_secret_file` (path or contents), `client_secret_command` (argv
   or output), or `refresh_token` into any jail's `mcp.json`, agent config, agent credential
   store, environment file, `boot.log`, `launch.log`, or generated config snapshot.
2. Mount `~/.local/share/yolo-jail/service-auth/` or any `client_secret_file` into a jail.
3. Let a workspace config or jailed process select or override `issuer`, `token_endpoint`,
   `client_id`, `client_secret_*`, or `scopes`.

## 5. Consumer bindings

One `[auth_services.<name>]` registration can serve any combination of host-brokered consumers
(**`GS-D4`**, *designer decision; reversible by the owner*):

| Consumer | How it binds (user scope only) | How the access token reaches the upstream | What enters the jail |
| :--- | :--- | :--- | :--- |
| **Remote MCP server (`mcp_servers.<srv>`)** | `auth_service = "<name>"` (implies `sign_in = "once"`; refused in workspace config) | `mcp-auth` host daemon fetches the current access token from the service custody store and serves it through the existing header-command (`yolo mcp-auth header <srv>`) or access-token-only store-entry route ([`mcp-auth-sharing.md` §9.6](mcp-auth-sharing.md#96-delivery-routes)). | Short-lived access token only (via header helper on demand, or store entry where no helper exists). `auth_service` is stripped before `derive.lua` renders agent configs. |
| **Declarative HTTP/SSE proxy (`[http_proxy]`)** | `[allow.<pack>]` sets `auth_service = "<name>"` instead of `token_file` (mutually exclusive) | Host `http-auth-proxy` daemon requests a current unexpired access token from the service custody layer on each forwarded request and injects `Authorization: Bearer <token>`, preserving URL pinning, header stripping, redirect refusal, and SSE streaming ([`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)). | **No token at all.** The jail talks to the local loopback adapter (`yolo-jaild http-auth-proxy`); the real bearer token never leaves the host. |
| **Pack HTTP broker (`pack-brokers-http`)** | `http.credential` sets `source = "auth_service"` and `key = "<name>"` | Core's pinned transport fetches the current access token *after* the real allow decision and injects it into the outbound header, never exposing it to the classifier, jail, or audit log ([`pack-brokers-http.md`](pack-brokers-http.md#http-binding-and-executor)). | **No token at all.** Same host-side injection boundary as `fenced_file`. |
| **Future API brokers (e.g., Google Drive/Docs)** | Declared as `[http_proxy]` or `pack-brokers-http` packs referencing `auth_service = "<name>"` | Same host-side injection path; zero provider-specific code in core. | **No token at all.** |

**Validation across consumers:**

- Referencing an undefined `auth_service` fails `yolo config check` and refuses launch, naming the
  missing `[auth_services.<name>]` table.
- Setting both `token_file` and `auth_service` on `[allow.<pack>]`, or setting both `oauth.*`
  static client fields and `auth_service` on `mcp_servers.<srv>`, is refused with a message naming
  the conflicting keys.
- On a backend where a consumer cannot reach the host broker (such as `mcp_servers` on Apple
  Container without a header helper), the existing delivery-route fallback applies (access-token-only
  store entry where supported, otherwise a clear launch disclosure naming the limitation).

## 6. Default-off per-workspace and per-jail grants

Registering a service in `[auth_services.<name>]` defines *how* the host authenticates and keeps
the credential fresh; it grants **no** workspace or jail access by default. This applies the same
ceiling / request / gate separation that [`loophole-grants.md`](../reference/loophole-grants.md)
establishes for loopholes:

```toml
# User scope (~/.config/yolo-jail/config.toml): ceiling
[allow.auth_services]
on_request = ["google-drive"]     # workspaces may ask; approved per workspace at the gate
always = []                       # default empty; explicit opt-in for every-workspace access

# Workspace scope (<workspace>/.yolo.toml): ask
[requests]
auth_services = ["google-drive"]
```

- **Default-off:** when `[allow.auth_services]` is absent or empty, zero jails receive access to
  any registered `auth_service`.
- **Two ways a workspace obtains a grant:**
  1. **Workspace request + user ceiling + gate approval:** the workspace lists the service under
     `[requests]` (`auth_services`), the user's `[allow.auth_services].on_request` permits it, and
     the user approves it at the config-change gate (recorded in the workspace approval record).
  2. **Explicit user grant:** the user lists the service in `[allow.auth_services].always` (all
     workspaces), or grants it for one workspace in `~/.config/yolo-jail/workspaces/<ws>.toml`.
- **Host-enforced binding per jail:** at launch, core freezes the workspace's approved
  `auth_services` set into the per-jail launch input. Every host daemon (`mcp-auth`,
  `http-auth-proxy`, `pack-brokers-http`) checks the jail's host-asserted identity against that
  frozen grant set before issuing or injecting a token.
- **Unapproved service behavior:**
  - For an `mcp_servers.<srv>` bound to an ungranted `auth_service`: the server is withheld from
    that jail's one-sign-in delivery (no header token issued, no store entry written), and the
    non-suppressible launch disclosure names the server and the next step (`yolo request ...` or
    `yolo allow ...`).
  - For an `[http_proxy]` or `pack-brokers-http` consumer bound to an ungranted `auth_service`:
    the host proxy/broker refuses calls with a plain refusal naming the missing service grant and
    the next step; no token is ever fetched or injected.
- **Revocation and concurrency:** removing a service from `[allow.auth_services]` or from a
  workspace's grant takes effect on the next launch (and immediately on live grant-file reload for
  daemons that watch their grant file). Two jails for different workspaces running concurrently
  hold independent frozen grant sets: granting `google-drive` to workspace A never exposes its
  token to workspace B.

## 7. Open Questions

Both questions below arise from direct collisions with standing rulings in the tree. Neither is
guessed here; both need the owner's ruling before this design is accepted and cut into build items.

### Summary of the two standing-ruling collisions

| Question | Standing ruling it collides with | Core tension |
| :--- | :--- | :--- |
| [OQ-GS1](#OQ-GS1) | [`MS-R2`](../reference/managed-mcp-sign-in.md#MS-R2) ("no separately installed host client and no third yolo login ceremony") | Confidential OAuth clients (`client_secret` on host only) and non-MCP API brokers have no in-jail agent sign-in flow that can complete OAuth without exposing `client_secret` to the jail. |
| [OQ-GS2](#OQ-GS2) | [`OQ-MA5` / `MA-D11`](mcp-auth-sharing.md#decision-ledger) (`mcp_servers.<name>.sign_in = "once"` shares one sign-in across every jail on the machine) | Generalized service auth is default-off per jail; applying that rule to existing `sign_in = "once"` MCP servers would break existing machine-wide sharing configs unless migrated. |

1. 💬 **OQ-GS1: How does a generalized `auth_service` obtain its initial sign-in token given [`MS-R2`](../reference/managed-mcp-sign-in.md#MS-R2)?**

   - **Option A — Narrow host-side `yolo auth login <service>` exception to `MS-R2`:** Add a host-only
     `yolo auth login <service>` (plus `status` / `logout`) that runs the OAuth authorization-code
     flow with PKCE on the host browser and host loopback callback for registered `[auth_services.*]`.
     Keep `MS-R2` intact for ordinary agent-native public-client MCP sign-ins.
   - **Option B — Strictly preserve `MS-R2` (adopt-only):** Add no yolo login command. Users sign in
     with an external host CLI or credential helper and point `[auth_services.<name>]` at its
     host-side token file or command; yolo only adopts and refreshes tokens on the host.

   <!-- vantage: question id=OQ-GS1 leaning="Option A — allow a narrow host-only `yolo auth login <service>` for registered `[auth_services.*]` while keeping MS-R2 intact for agent-native public-client MCP sign-ins." -->

   _Leaning:_ Option A — allow a narrow host-only `yolo auth login <service>` for registered `[auth_services.*]` while keeping MS-R2 intact for agent-native public-client MCP sign-ins.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-GS2: Should default-off per-jail grants apply only to new `[auth_services.*]` registrations, or also migrate existing `mcp_servers.<name>.sign_in = "once"` under [`OQ-MA5` / `MA-D11`](mcp-auth-sharing.md#decision-ledger)?**

   - **Option A — Default-off for `[auth_services.*]` only (back-compat):** Services registered in
     `[auth_services.*]` are default-off per jail and require an explicit grant or ceiling + request.
     Existing `mcp_servers.<name>.sign_in = "once"` and `mcp_sign_in = "once"` keep their
     [`OQ-MA5`](mcp-auth-sharing.md#decision-ledger) machine-wide sharing behavior; users who want
     per-jail gating bind the MCP server to an `auth_service`.
   - **Option B — Migrate existing `sign_in = "once"` to default-off too:** Every one-sign-in MCP
     server becomes default-off per jail; `yolo config migrate` writes `[allow.auth_services].always`
     for existing configs to preserve current behavior on upgrade.

   <!-- vantage: question id=OQ-GS2 leaning="Option A — apply default-off per-jail grants only to new `[auth_services.*]` registrations so existing `mcp_servers.<name>.sign_in = once` configs stay backward-compatible." -->

   _Leaning:_ Option A — apply default-off per-jail grants only to new `[auth_services.*]` registrations so existing `mcp_servers.<name>.sign_in = once` configs stay backward-compatible.

   **Answer:**
   > _(empty — fill in when decided)_

## 8. Decision Ledger

`GS-D1`–`GS-D4` are designer decisions recorded in this draft (reversible by the owner). No owner
ruling has been recorded here yet; [OQ-GS1](#OQ-GS1) and [OQ-GS2](#OQ-GS2) remain open.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GS-D1"></a>`GS-D1` | *Designer decision (reversible by the owner).* User-scope `[auth_services.<name>]` table in `~/.config/yolo-jail/config.toml` holds reusable OAuth service registrations; refused in workspace configs and pack manifests; inline `client_secret` strings are refused. | 2026-12-09 | [§3](#3-user-level-service-registration) | — |
| <a id="GS-D2"></a>`GS-D2` | *Designer decision (reversible by the owner).* Host-only `client_secret` custody via mutually exclusive `client_secret_file` (reusing `internal/httpauthproxy/fencedfile.go` `O_NOFOLLOW`/UID/`0600`/`<= 8 KiB` rules) or `client_secret_command` (host-only argv, 10s timeout, `<= 8 KiB`, `MA-D26`); neither `client_secret` nor `refresh_token` ever enters any jail config, store, env, log, or snapshot. | 2026-12-09 | [§4](#4-host-only-credential-custody-and-refresh) | — |
| <a id="GS-D3"></a>`GS-D3` | *Designer decision (reversible by the owner).* One host-only canonical service custody store (`~/.local/share/yolo-jail/service-auth/records.json`, mode `0600`) with serialized single-refresher ownership reusing `internal/mcpauth`'s `OnceBroker` schedule, retry backoff, and definitive-failure quarantine. | 2026-12-09 | [§4.2](#42-canonical-service-store-and-single-refresher) | — |
| <a id="GS-D4"></a>`GS-D4` | *Designer decision (reversible by the owner).* Consumers bind to a registered service via `auth_service = "<name>"` on `mcp_servers.<srv>`, `[allow.<pack>]` (mutually exclusive with `token_file` for `[http_proxy]`), or `http.credential` (`source = "auth_service"`) for `pack-brokers-http`, with core naming no provider. | 2026-12-09 | [§5](#5-consumer-bindings) | — |

## 9. Next step: settle rulings and cut build items

### Add build items for generalized host service sign-in

This design cannot move to implementation until the owner rules on the two open questions that
collide with standing policies: whether host-only confidential services may use a narrow host
login command despite the no-third-ceremony rule, and whether default-off per-jail grants apply
only to the new service registration table or also migrate existing one-sign-in MCP servers. Once
both rulings are recorded, the design seat needs to fold those decisions into the body and ledger,
mark the design accepted, and cut the work into small, ordered build items covering registration
validation, host-only custody and refresh, consumer bindings, and per-jail grant enforcement.

**Outcomes:**

- Fold the owner's rulings on both standing-ruling collisions into the design body and decision
  ledger, and mark the document accepted.
- Cut the settled design into ordered, testable build items with explicit dependencies starting
  from the smallest working end-to-end slice.
- Move the design out of the roadmap's waiting-on-ruling section into the active build order.

**Agent Details:**

- **Ref:** [§3](#3-user-level-service-registration)–[§7](#7-open-questions),
  [OQ-GS1](#OQ-GS1), and [OQ-GS2](#OQ-GS2).
- **Where:** `docs/design/generalized-service-sign-in.md` (frontmatter, body, decision ledger, and
  closing build items), optional companion plan `docs/design/generalized-service-sign-in-plan.md`,
  and `docs/plans/roadmap.md`.
- **Verify:** Run `uvx vantage-check docs/design/generalized-service-sign-in.md docs/plans/roadmap.md`
  and `uvx vantage-check index` with zero errors or unrouted questions; confirm `status: accepted`,
  `stage: DECIDED`, and every resulting build item carries a bounded path fence, testable criteria,
  and explicit `blocked_by` ordering.

<!-- tillr: item id="item-design-generalized-service-sign-in" seat="design" paths="docs/design/generalized-service-sign-in.md,docs/plans/roadmap.md" from="item-idea-77f57a6687" prose="2" -->

- **c1:** Both open questions ([OQ-GS1](#OQ-GS1) and [OQ-GS2](#OQ-GS2)) are answered by the owner, compacted into the body and decision ledger, and the frontmatter is updated to `status: accepted` and `stage: DECIDED`.
- **c2:** `uvx vantage-check docs/design/generalized-service-sign-in.md docs/plans/roadmap.md` passes with zero errors and zero unrouted questions.
- **c3:** The settled design is cut into small, ordered build items (or a companion plan) covering user-scope `[auth_services.*]` validation, host-only secret/refresh custody, consumer bindings (`mcp-auth`, `[http_proxy]`, `pack-brokers-http`), and default-off per-jail grant enforcement, each with testable criteria and explicit `blocked_by` dependencies.
- **c4:** `docs/plans/roadmap.md` no longer lists this design under waiting on an owner ruling.
