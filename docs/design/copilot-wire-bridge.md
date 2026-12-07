---
title: "Brokered GitHub Copilot auth through a host daemon and wire-bridge"
date: 2026-12-07
status: accepted
stage: DECIDED
next: "Build Task c1 in docs/design/copilot-wire-bridge-plan.md (copilot-auth-broker host daemon, canonical store, and packs/copilot-auth loophole manifest)"
tags: [design, auth, copilot, wire-bridge, broker]
summary: "Decided architecture keeping the long-lived GitHub Copilot OAuth token strictly on the host in a copilot-auth-broker loophole daemon inside packs/copilot-auth, minting short-lived Copilot API tokens to wire-bridge's /provider/github-copilot route, and wiring pi across jails, macos-user, and yolo host via an env-driven extension without violating HS-D31. Designer decisions CWB-D1 through CWB-D6 (2026-12-07) are reversible by the owner."
---

# Brokered GitHub Copilot auth through a host daemon and wire-bridge

**Status:** 2026-12-07. Nothing built. Expanded from the `SKETCH` (`bb50b72c6`) into a complete `DECIDED` design. Decisions [`CWB-D1`](#CWB-D1)–[`CWB-D6`](#CWB-D6) are reversible designer decisions grounded in standing rulings and `pi-ai` / `pi-coding-agent` source inspection; evidence verified at `c84130f16`.

> **In short.** Keeping the long-lived GitHub OAuth token inside a host-only `copilot-auth-broker` daemon (`packs/copilot-auth`) and routing `github-copilot` inference through a provider-scoped `wire-bridge` route eliminates both jail-writable GitHub OAuth exposure and concurrent refresh races across jails and `yolo host`, without writing per-launch files to the host home.

**Why it matters.** Today `pi` stores its long-lived GitHub OAuth token in jail-writable `auth.json` (`.pi-shared-credentials/auth.json` across jails, harvested on host exit when `host_shared_credentials = true`), crossing the jail-to-host trust boundary and racing `/copilot_internal/v2/token` refreshes across concurrent sessions.

**The shape.** Three cooperating pieces on existing yolo primitives: a host-only `copilot-auth-broker` loophole daemon in `packs/copilot-auth`, a provider-scoped `/provider/github-copilot/<subpath>` route in `wire-bridge`, and an env-driven `yolo-copilot-auth.js` extension in `packs/pi` that activates in jails, `macos-user`, and `yolo host -- pi` while staying inert for bare `pi`.

**Cost.** Existing `pi` users on `github-copilot` run a one-time `yolo copilot-auth import` or `yolo copilot-auth login` instead of relying on jail-writable `auth.json`, and `packs = ["pi", "copilot-auth"]` now joins `wire-bridge`.

**Start at [§2 Architecture and trust split](#2-architecture-and-trust-split)** — the component split and why token-minting matches `openai-auth-broker` and `aws-auth`.

**Needs your ruling:** None. Every design decision is settled in the [Decision Ledger](#decision-ledger) ([`CWB-D1`](#CWB-D1)–[`CWB-D6`](#CWB-D6) are designer decisions from 2026-12-07 that the owner may overturn).

**Reads with:** [`../reference/wire-bridge.md`](../reference/wire-bridge.md) (the `wire-bridge` daemon and caller-token model), [`../reference/agent-credentials.md`](../reference/agent-credentials.md) (`openai-auth-broker`, `aws-auth`, `claude-oauth-broker`, and `host_shared_credentials`), [`../reference/providers.md`](../reference/providers.md) ([`OQ-PE5`](../reference/providers.md#OQ-PE5), `PE-D6`, [`BR-D27`](../reference/providers.md#BR-D27)), [`host-notch-services.md`](host-notch-services.md) ([`HS-D31`](host-notch-services.md#HS-D31)), [`../reference/loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) (contrasting static-token host proxying).

---

## 1. Problem and measured constraints

Today `packs/copilot-auth/pack.toml` declares `[providers.github-copilot]` (`alias = "copilot"`, `pinned_endpoint = true`, `platform = "github-copilot"`) with no loophole and no credential broker. `packs/pi/derive.lua` treats `github-copilot` as a built-in provider (`piOwn`), writes no `models.json` row, and leaves `pi` to manage its own GitHub Copilot OAuth login in `~/.pi/agent/auth.json` — symlinked in jails to machine-scoped `.pi-shared-credentials/auth.json` and, when `host_shared_credentials = true`, copied and harvested by `internal/cli/hostcredview.go`.

That status quo has two structural defects:

1. **Jail-writable long-lived credential.** The long-lived GitHub OAuth token (`ghu_...` / `gho_...`, `read:user` scope) lives in a file every jail on the machine can read and overwrite. Under `host_shared_credentials = true`, host sessions harvest jail-modified `auth.json` bytes back into the machine store.
2. **Unserialized concurrent refreshes.** Every jail and `yolo host` session independently calls `GET /copilot_internal/v2/token` and rewrites `auth.json` without a single host writer; concurrent sessions clobber each other's updates.

Three measured facts from the codebase and the installed `@earendil-works/pi-ai` / `@earendil-works/pi-coding-agent` runtime shape the solution:

- **GitHub Copilot has a native two-tier token model** (SOURCED from `@earendil-works/pi-ai/dist/auth/oauth/github-copilot.js`): a long-lived GitHub OAuth token obtained via GitHub Device Flow (`client_id = Iv1.b507a08c87ecfe98`, `scope = read:user`, supporting both `github.com` and GitHub Enterprise Server domains) exchanges at `GET https://api.<domain>/copilot_internal/v2/token` for a short-lived (~30 min) Copilot API token (`tid=...;exp=...;proxy-ep=proxy.<tier>.githubcopilot.com;...`). The upstream API host is **dynamic per account**, derived from `proxy-ep=` (`proxy.xxx` → `https://api.xxx`, falling back to `https://copilot-api.<enterprise_domain>` or `https://api.individual.githubcopilot.com`).
- **`pi`'s `github-copilot` provider speaks five APIs on one `baseUrl`** (SOURCED from `@earendil-works/pi-ai/dist/providers/github-copilot.js`): chat APIs `openai-completions` (`/chat/completions`), `openai-responses` (`/responses`), and `anthropic-messages` (`/v1/messages`), plus classifier APIs `openai-decisions` (`/v1/decisions`) and `typesafe-system-one` (`/v1/systemone`), plus `/models` and `/models/<id>/policy`.
- **`auth.json` silently beats `models.json` on `baseUrl`, and `yolo host -- pi` writes no files:**
  - In `@earendil-works/pi-coding-agent/dist/core/model-registry.js:60`, `githubCopilotOAuth.toAuth(credential)` returns `{ apiKey, baseUrl }` and overwrites `model.baseUrl`. A `models.json`-only override is therefore silently bypassed whenever a legacy `"github-copilot"` entry remains in `auth.json`.
  - Under [`HS-D31`](host-notch-services.md#HS-D31) (`internal/cli/host.go:3680-3695`), `yolo host --` renders no per-launch config files and refuses to start `wire-bridge` for file-carried `via` routes (`~/.pi/agent/models.json`).

## 2. Architecture and trust split

```text
Host Space:
  ~/.local/share/yolo-jail/state/copilot-auth-broker/
    credentials.json (0600, host-only — never mounted by any jail)
    refresh.lock     (machine-wide host flock)
        ▲
        │ one writer (flock-serialized)
  [copilot-auth-broker] (yolo internal daemon copilot-auth-broker)
    - owns long-lived GitHub OAuth token + enterprise domain
    - exchanges at api.<domain>/copilot_internal/v2/token
    - returns { copilot_token, expires_at, api_base_url }
        │
        ├── Jail: authenticated loopback-TLS front
        │         (/run/yolo-services/copilot-auth-broker.endpoint)
        └── Host half (macos-user / yolo host --): private AF_UNIX socket
        ▼
  [wire-bridge] (yolo-jaild wire-bridge in jail; host half on macos-user / yolo host)
    - listens on via_address: /provider/github-copilot/<subpath>
    - authenticates caller via YOLO_SERVICE_WIRE_BRIDGE_TOKEN
    - caches short-lived Copilot token in memory (singleflight + 1 retry on 401)
    - strips caller auth, attaches Bearer <copilot_token> + COPILOT_HEADERS
    - forwards upstream to <api_base_url>/<subpath>
        ▲
        │ HTTP on loopback (YOLO_PI_COPILOT_BRIDGE_URL + YOLO_SERVICE_WIRE_BRIDGE_TOKEN)
  [pi + yolo-copilot-auth.js]
    - overrides github-copilot baseUrl + apiKey in-process when bridge env is set
    - preserves all 5 built-in Copilot APIs and full model catalog
    - no-op outside yolo (bare pi keeps ~/.pi/agent/auth.json untouched)
```

### Token-mint on host vs host-side HTTPS proxy (`CWB-D1`)

**Decision ([`CWB-D1`](#CWB-D1), designer decision reversible by the owner):** `copilot-auth-broker` mints and serves short-lived (~30 min) Copilot API tokens plus `api_base_url` to `wire-bridge` over loopback-TLS (in jails) or its private `AF_UNIX` socket (on the host half); `wire-bridge` makes the upstream HTTPS call to GitHub Copilot.

This matches yolo's standing broker architecture for two-tier credentials:

- `openai-auth-broker` (`internal/wirebridged/handler.go:NewCodexResponsesHandler` / `NewCodexResponsesHandlerUnix`) keeps the long-lived OpenAI refresh token on the host and serves short-lived access tokens to `wire-bridge` over loopback-TLS / private Unix socket.
- `aws-auth` (`internal/sigv4/credentials.go`) keeps the long-lived SSO session on the host and serves short-lived (~1h) narrowed STS credentials over loopback-TLS.
- By contrast, [declarative HTTP/SSE auth proxies](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) terminate HTTPS on the host specifically because static bearer tokens have no short-lived mintable equivalent.

**Trade-off accepted:** A compromised process inside a jail that can reach `copilot-auth-broker`'s loopback-TLS endpoint can obtain a ~30-minute Copilot inference token (usable until its TTL expires), but **never** the long-lived GitHub `read:user` OAuth token and **never** write access to the canonical host store. In exchange, streaming SSE payloads cross a single local proxy (`wire-bridge`) instead of double-hopping through a second host HTTPS proxy, and `copilot-auth-broker` stays small, auditable, and structurally identical to `openai-auth-broker`.

## 3. Host credential broker (`copilot-auth-broker`)

### 3.1 Pack placement and lifecycle (`CWB-D5`)

Per [`OQ-PE5`](../reference/providers.md#OQ-PE5) and [`OQ-A10`](../reference/loophole-system.md#oq-a10), every shipped loophole belongs to its `<agent>-auth` pack — never a standalone pack or core channel. `packs/copilot-auth` therefore owns `packs/copilot-auth/loopholes/copilot-auth-broker/loophole.toml`:

- `name = "copilot-auth-broker"`, `serves = ["copilot-token-mint"]`, `transport = "loopback-tls"`, `lifecycle = "spawned"`.
- `state_files = [".mount-sentinel"]` — non-empty so the framework never mounts the host state directory into any jail.
- `[host_daemon]`: `cmd = ["yolo", "internal", "daemon", "copilot-auth-broker", "--socket", "{socket}", "--state-file", "{state}/credentials.json"]`, `publishes = "socket"`, `detach = true` (per [`HD-R1`](../reference/host-daemon-ownership.md): one daemon per jail, SIGTERM finishes any in-flight refresh before exiting).
- `doctor_cmd`: `["yolo", "internal", "daemon", "copilot-auth-broker", "--self-check", "--state-file", "{state}/credentials.json"]`.
- No `[jail_daemon]` adapter is required: `wire-bridge` is already the in-jail loopback listener and talks directly to `YOLO_SERVICE_COPILOT_AUTH_BROKER_ENDPOINT` (in jails) or `YOLO_COPILOT_AUTH_HOST_SOCKET` (on the host half), exactly as `wire-bridge` talks to `openai-auth-broker`.

### 3.2 Canonical host store and one-writer locking (`CWB-D3`)

**One writer:** Only `copilot-auth-broker` (host daemon instances and the `yolo copilot-auth` host CLI) reads or writes `~/.local/share/yolo-jail/state/copilot-auth-broker/credentials.json` (directory mode `0700`, file mode `0600`, max read size `1 MiB`).

**Schema (version 1 JSON):**

```json
{
  "version": 1,
  "github_token": "ghu_...",
  "enterprise_domain": "",
  "copilot_token": "tid=...;exp=...;proxy-ep=proxy.individual.githubcopilot.com;...",
  "copilot_expires_at": 1796600000,
  "api_base_url": "https://api.individual.githubcopilot.com",
  "generation": 1
}
```

- `enterprise_domain`: empty string for `github.com`, or normalized hostname (scheme/path stripped, validated host) for GitHub Enterprise Server.
- `api_base_url`: parsed from `proxy-ep=<host>` inside `copilot_token` by rewriting leading `proxy.` → `api.` with `https://`; fallback when `proxy-ep=` is absent is `https://copilot-api.<enterprise_domain>` if `enterprise_domain != ""`, else `https://api.individual.githubcopilot.com`.
- `generation`: monotonically incremented on every minted Copilot token so callers can distinguish a stale cached token from a freshly minted one under concurrent `force_refresh` calls.

**Serialization and double-checked refresh:**

- Every read-modify-write and token exchange acquires a host-side `flock` on `refresh.lock` beside `credentials.json` with a **5-second (`5s`) timeout**.
- Fast path: if `credentials.json` holds a `copilot_token` with `now + 5m < copilot_expires_at` and the caller did not pass `force_refresh = true` (or passed `min_generation` already satisfied by `state.generation`), return it immediately without hitting GitHub.
- Refresh path: under `refresh.lock`, re-read `credentials.json` first (double-check: if another jail's broker just minted a newer generation with `> 5m` remaining, return that without a duplicate network call). Otherwise call `GET https://api.<domain>/copilot_internal/v2/token` (HTTP timeout **`15s`**) with `Authorization: Bearer <github_token>`, `Accept: application/json`, and `COPILOT_HEADERS` (`User-Agent: GitHubCopilotChat/0.35.0`, `Editor-Version: vscode/1.107.0`, `Editor-Plugin-Version: copilot-chat/0.35.0`, `Copilot-Integration-Id: vscode-chat`).
- Persist via temp-file + `fsync` + atomic `rename` (`0600`) in the state directory.

### 3.3 Broker RPC protocol

Over its private `AF_UNIX` socket (and through the framework's loopback-TLS front in jails), `copilot-auth-broker` serves a minimal JSON-over-HTTP surface:

- `POST /v1/token` with optional JSON body `{"force_refresh": bool, "stale_generation": int}`:
  - `200 OK`: `{"copilot_token": "...", "expires_at": <unix_sec>, "api_base_url": "https://...", "generation": <int>}`. Never includes `github_token`.
  - `401 Unauthorized` (`{"error": "login_required", "message": "..."}`): `credentials.json` is absent, or GitHub rejected `github_token` with `401`/`403` (broker clears the cached `copilot_token` but leaves `github_token` intact so `status` can report why; message names `yolo copilot-auth login` and `yolo copilot-auth import`).
  - `502 Bad Gateway` / `503 Service Unavailable`: GitHub token endpoint returned `429`/`5xx`, timed out (`15s`), or `refresh.lock` timed out (`5s`). Never discards `github_token`.
- `GET /v1/status`:
  - `200 OK`: `{"logged_in": bool, "enterprise_domain": "...", "api_base_url": "...", "copilot_expires_at": <unix_sec>, "generation": <int>}`. Never returns any token value.

### 3.4 Host operator CLI (`yolo copilot-auth`) (`CWB-D3`)

Mirrors `yolo openai-auth` (`internal/openaiauthhost/operator.go`) and `yolo claude-auth` (`internal/cli/claudeauth.go`):

- `yolo copilot-auth login [--enterprise <domain>]`: runs GitHub Device Flow (`POST https://<domain>/login/device/code` with `client_id = Iv1.b507a08c87ecfe98`, `scope = read:user`, prints user code and verification URI, polls `POST https://<domain>/login/oauth/access_token`), immediately exchanges for a Copilot token to verify subscription access, and atomically writes `credentials.json` (`0600`) under `refresh.lock`. On timeout, cancellation, or error, leaves any existing `credentials.json` untouched.
- `yolo copilot-auth import [--from <path>]`: explicit one-shot adoption of an existing `"github-copilot"` OAuth entry from `--from`, else checking `~/.local/share/yolo-jail/machine-shared-credentials/.pi-shared-credentials/auth.json` then `~/.pi/agent/auth.json`. Validates the imported `refresh` token by calling `/copilot_internal/v2/token`, writes `credentials.json` (`0600`) under `refresh.lock`, and prints the exact next step to remove the old `"github-copilot"` entry from the source `auth.json` (never silently mutating the source file).
- `yolo copilot-auth status`: prints login state, enterprise domain, `api_base_url`, and cached Copilot token expiry without printing secrets. If unauthenticated and a legacy `"github-copilot"` entry exists in `.pi-shared-credentials/auth.json` or `~/.pi/agent/auth.json`, names `yolo copilot-auth import` alongside `yolo copilot-auth login`.
- `yolo copilot-auth logout`: removes `credentials.json` under `refresh.lock`.
- `--self-check` (`doctor_cmd`): validates directory/file permissions and presence of a readable `credentials.json`; fails with actionable guidance naming `yolo copilot-auth login` and `yolo copilot-auth import` when missing or malformed.

## 4. `wire-bridge` route for `github-copilot` (`CWB-D4`)

### 4.1 Provider-scoped route on `via_address`

`wire-bridge` currently serves `/agent/<agent>/...` on `via_address` (`127.0.0.1:8216` in jails; ephemeral loopback port on the host half), which binds one agent to one `selected_provider`. Real `pi` sessions routinely run `github-copilot` alongside `openai-codex` or in mixed provider sets (`profile = { pi = ["bedrock-bridge", "copilot"] }`), where `/agent/pi/` is already occupied or no single provider is selected.

**Decision ([`CWB-D4`](#CWB-D4), designer decision reversible by the owner):** `wire-bridge` adds a provider-scoped route on `via_address`:

```text
http://<via_address>/provider/github-copilot/<subpath>
```

- **Activation (`WillServe`):** Active whenever `packs/copilot-auth` is in the staged pack set and a `copilot-auth-broker` route is wired (`YOLO_SERVICE_COPILOT_AUTH_BROKER_ENDPOINT` in a jail, or `YOLO_COPILOT_AUTH_HOST_SOCKET` on the host half).
- **Caller authentication:** Enforces the existing `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` gate (`Authorization: Bearer <token>` or `x-api-key: <token>`, returning `401` with `WWW-Authenticate: Bearer realm="wire-bridge"` on mismatch).
- **Path hygiene and allowlist:** Applies `wire-bridge`'s existing segment-cleaning guard (`..`, `.`, `//`, encoded traversal rejected with `400`). Only Copilot's known API subpaths are forwarded (all others return `404`):
  - `POST /chat/completions`
  - `POST /responses`
  - `POST /v1/messages`
  - `POST /v1/decisions`
  - `POST /v1/systemone`
  - `GET /models`
  - `POST /models/<id>/policy`
- **Header handling:** Strips the caller's `Authorization` and `x-api-key` headers, attaches `Authorization: Bearer <copilot_token>` and `COPILOT_HEADERS` (preserving caller-supplied Copilot/Anthropic/OpenAI operational headers such as `Content-Type`, `Accept`, `anthropic-version`, `anthropic-beta`, `X-GitHub-Api-Version`, `Copilot-Vision-Request`, `X-Initiator`, `Openai-Intent`), and streams responses (including `text/event-stream` SSE) with immediate flush and request-context cancellation.
- **In-memory cache and single 401 retry:** `wire-bridge` caches `{copilot_token, expires_at, api_base_url, generation}` in memory under a mutex/singleflight so concurrent `pi` requests (parallel tool turns, chat + classifier) do not stampede `copilot-auth-broker`. If `now + 5m >= expires_at`, it refreshes from `copilot-auth-broker` before forwarding. If GitHub Copilot returns `401 Unauthorized`, `wire-bridge` requests a forced refresh (`force_refresh: true, stale_generation: <gen>`) and retries the upstream request **at most once** (for replayable bodies).
- **Error propagation:** When `copilot-auth-broker` returns `login_required`, `wire-bridge` returns `401` with an OpenAI/Anthropic-readable error message naming `yolo copilot-auth login` and `yolo copilot-auth import`. Upstream `4xx`/`5xx` bodies from GitHub Copilot (rate limits, policy errors) pass through unchanged so `pi` can display them.

## 5. Agent routing and `yolo host` parity

### 5.1 `pi`: env-driven `yolo-copilot-auth.js` extension (`CWB-D2`)

**Decision ([`CWB-D2`](#CWB-D2), designer decision reversible by the owner):** `packs/pi` ships a `yolo-copilot-auth.js` extension (beside `yolo-openai-auth.js` in `packs/pi/home/.pi/agent/extensions/`) activated exclusively by two launch-injected environment variables:

- `YOLO_PI_COPILOT_BRIDGE_URL`: set by yolo to `http://<via_address>/provider/github-copilot` whenever `packs/copilot-auth` and `wire-bridge` are active for `pi` (in container jails, `macos-user`, and `yolo host -- pi`).
- `YOLO_SERVICE_WIRE_BRIDGE_TOKEN`: the launch's existing 256-bit `wire-bridge` caller token.

When both variables are set, `yolo-copilot-auth.js` registers a provider override for `github-copilot` (`pi.registerProvider("github-copilot", ...)`) that:

1. Points `baseUrl` at `YOLO_PI_COPILOT_BRIDGE_URL` and sets `apiKey` to `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` while inheriting `pi`'s full built-in `github-copilot` model catalog and all five APIs (`openai-completions`, `openai-responses`, `anthropic-messages`, `openai-decisions`, `typesafe-system-one`).
2. Replaces `github-copilot`'s built-in `oauth` resolver with bridge-token auth so a leftover `"github-copilot"` entry in `auth.json` **cannot** trigger `model-registry.js:60`'s `baseUrl` overwrite and silently bypass `wire-bridge`.
3. Reports actionable errors naming `yolo copilot-auth login` / `yolo copilot-auth import` when the bridge responds with `login_required`.

**Why this satisfies `HS-D31` and bare `pi` simultaneously:**

- **At `yolo host -- pi`:** The route is carried purely in environment variables (`YOLO_PI_COPILOT_BRIDGE_URL` + `YOLO_SERVICE_WIRE_BRIDGE_TOKEN`), NOT in `~/.pi/agent/models.json`. `yolo host -- pi` starts `copilot-auth-broker` and `wire-bridge`'s host half on an ephemeral loopback port, writes **zero files** to `~/.pi/agent/`, and keeps [`HS-D31`](host-notch-services.md#HS-D31) completely intact.
- **In container jails and `macos-user`:** Exact same env-driven mechanism — one code path across all three notches, and `packs/pi/derive.lua` continues to omit `github-copilot` from `models.json` (preserving `TestPiCopilotAuth` / built-in catalog fidelity).
- **On bare `pi` (launched outside yolo):** `YOLO_PI_COPILOT_BRIDGE_URL` is unset, so `yolo-copilot-auth.js` does nothing and bare `pi` continues to use `~/.pi/agent/auth.json` unchanged.

### 5.2 Conditional `wire-bridge` dependency and other packs (`CWB-D5`)

- `packs/copilot-auth/pack.toml` declares `needs = [{ pack = "wire-bridge", when_bins = ["pi"] }]` — the same conditional `when_bins` pattern as `packs/cerebras`, `packs/kilo`, and `packs/bedrock` ([`BR-D27`](../reference/providers.md#BR-D27)). Selecting `packs = ["pi", "copilot-auth"]` joins `wire-bridge` automatically; selecting `packs = ["copilot"]` alone does not start an idle `wire-bridge`.
- **`packs/copilot` (GitHub Copilot CLI):** Untouched. The Copilot CLI uses its own GitHub CLI auth / macOS keychain `COPILOT_GITHUB_TOKEN` (its `COPILOT_PROVIDER_BASE_URL` is for non-Copilot BYOK providers), so it does not consume `/provider/github-copilot`.
- **`opencode` and `oh-omp` (future follow-up):** Both declare `"github-copilot"` in `built_in_providers.names` and lack an env-driven extension hook (their configs are file-carried). Because `wire-bridge`'s `/provider/github-copilot/<subpath>` route is agent-agnostic, wiring them in jails later requires only per-pack config derivation and adding them to `when_bins`, with no broker or bridge protocol changes.

## 6. Migration, coexistence, and forbidden behavior (`CWB-D6`)

- **`.pi-shared-credentials/auth.json` and `host_shared_credentials` stay:** `auth.json` still holds logins for non-brokered providers (such as Meta/Muse), so neither `.pi-shared-credentials` nor `host_shared_credentials` is removed.
- **Explicit adoption, never silent migration:** Launch never silently reads `~/.pi/agent/auth.json` or `.pi-shared-credentials/auth.json` to seed `copilot-auth-broker`, and `yolo copilot-auth import` never mutates the source `auth.json`.
- **No silent fallback:** When `copilot-auth` is selected and `copilot-auth-broker` has no credentials, `pi` never falls back to reading a GitHub OAuth token from jail-writable `auth.json`. Every failure stops loudly naming `yolo copilot-auth login` and `yolo copilot-auth import`.

| Forbidden behavior | Enforcement point |
| :--- | :--- |
| Exposing `github_token` outside `copilot-auth-broker` | RPC responses omit `github_token`; `state_files = [".mount-sentinel"]` prevents directory mount; status/logs redact tokens. |
| Mounting `~/.local/share/yolo-jail/state/copilot-auth-broker/` into any jail | Non-empty `state_files = [".mount-sentinel"]` in `loophole.toml`. |
| Writing `~/.pi/agent/models.json` or `auth.json` during `yolo host -- pi` | Route is 100% env-carried (`YOLO_PI_COPILOT_BRIDGE_URL`, `YOLO_SERVICE_WIRE_BRIDGE_TOKEN`); `HS-D31` preserved. |
| Forwarding `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` upstream to GitHub | `wire-bridge` strips inbound `Authorization` / `x-api-key` before attaching `Authorization: Bearer <copilot_token>`. |
| Silently falling back to `auth.json` when broker is unauthenticated or unreachable | Reachability witness refuses unreachable broker at jail boot; `yolo-copilot-auth.js` overrides OAuth unconditionally when bridge env is set; `wire-bridge` returns `401` naming `yolo copilot-auth login` / `import`. |
| Unserialized concurrent refreshes of `/copilot_internal/v2/token` | Host `flock` on `refresh.lock` (5s timeout) + double-check under lock + atomic temp-file rename (`0600`). |

## 7. Observable outcomes (what done looks like)

1. `yolo copilot-auth login` (and `yolo copilot-auth import`) writes `~/.local/share/yolo-jail/state/copilot-auth-broker/credentials.json` (`0600`), and `yolo copilot-auth status` displays logged-in status, enterprise domain, derived `api_base_url`, and Copilot token expiry with zero secret material printed.
2. `yolo check` runs `copilot-auth-broker --self-check` and reports an actionable next step (`yolo copilot-auth login` or `yolo copilot-auth import`) when unauthenticated.
3. A jail with `packs = ["pi", "copilot-auth"]` mounts only `.mount-sentinel` for `copilot-auth-broker`, automatically joins `wire-bridge`, and routes `pi`'s `github-copilot` chat, responses, Anthropic-messages, and classifier calls through `wire-bridge` — even alongside a stale `"github-copilot"` entry in `.pi-shared-credentials/auth.json` or in a mixed provider set (`["bedrock-bridge", "copilot"]`).
4. `yolo host -- pi` with `copilot-auth` selected starts `copilot-auth-broker` and `wire-bridge`'s host half, sets `YOLO_PI_COPILOT_BRIDGE_URL` and `YOLO_SERVICE_WIRE_BRIDGE_TOKEN`, writes zero files under `~/.pi/agent/`, and routes `github-copilot` through the same serialized host broker.
5. Bare `pi` launched outside `yolo` continues to operate against `~/.pi/agent/auth.json` with no behavioral change.

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CWB-D1"></a>**CWB-D1** | *Designer decision (2026-12-07, reversible by the owner).* **Host token-mint broker (`copilot-auth-broker`) + upstream HTTPS in `wire-bridge`.** `copilot-auth-broker` keeps the long-lived GitHub OAuth token strictly on the host, exchanges it for short-lived (~30 min) Copilot API tokens under `refresh.lock`, and serves `{copilot_token, expires_at, api_base_url, generation}` to `wire-bridge` over loopback-TLS (jails) or private `AF_UNIX` socket (host half); `wire-bridge` makes the upstream HTTPS call. Matches `openai-auth-broker` and `aws-auth` for two-tier credentials and avoids double-hopping SSE streams. Rejected alternative: **host-side HTTPS termination in `copilot-auth-broker`** (keeps even the ~30-min token out of the jail, at the cost of double-proxying every LLM SSE stream and duplicating `wire-bridge`'s HTTP proxy machinery). | 2026-12-07 | [§2 Architecture and trust split](#2-architecture-and-trust-split) | No |
| <a id="CWB-D2"></a>**CWB-D2** | *Designer decision (2026-12-07, reversible by the owner).* **Env-driven `yolo-copilot-auth.js` extension in `packs/pi` across all notches.** `pi` receives `YOLO_PI_COPILOT_BRIDGE_URL` + `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` in jails, `macos-user`, and `yolo host -- pi`, overriding `github-copilot` in-process while preserving all 5 built-in APIs and catalog entries, defeating `model-registry.js:60`'s `auth.json` OAuth `baseUrl` override, leaving bare `pi` untouched, and keeping [`HS-D31`](host-notch-services.md#HS-D31) intact (zero files written at `yolo host -- pi`). Rejected alternative: **rendering a per-launch `models.json` in `session_home` on `yolo host -- pi`** (relaxes `HS-D31` and still loses to a legacy `"github-copilot"` entry in `auth.json`). | 2026-12-07 | [§5.1 `pi`: env-driven `yolo-copilot-auth.js` extension](#51-pi-env-driven-yolo-copilot-authjs-extension-cwb-d2) | No |
| <a id="CWB-D3"></a>**CWB-D3** | *Designer decision (2026-12-07, reversible by the owner).* **Host-only canonical store + `yolo copilot-auth <login\|status\|import\|logout>` operator CLI.** Store at `~/.local/share/yolo-jail/state/copilot-auth-broker/credentials.json` (`0600`), flock-serialized via `refresh.lock` (`5s` timeout) with double-checked refresh (`5m` proactive margin, `15s` upstream timeout, atomic rename) and `state_files = [".mount-sentinel"]`. Supports both `github.com` and GitHub Enterprise domains (`--enterprise`), deriving `api_base_url` from `proxy-ep=`. Mirrors `openai-auth-broker` and `claude-oauth-broker`. | 2026-12-07 | [§3.2 Canonical host store and one-writer locking](#32-canonical-host-store-and-one-writer-locking-cwb-d3), [§3.4 Host operator CLI](#34-host-operator-cli-yolo-copilot-auth-cwb-d3) | No |
| <a id="CWB-D4"></a>**CWB-D4** | *Designer decision (2026-12-07, reversible by the owner).* **Provider-scoped `/provider/github-copilot/<subpath>` route on `wire-bridge`'s `via_address`.** Authenticated by `YOLO_SERVICE_WIRE_BRIDGE_TOKEN`, allowlisting Copilot's chat, responses, Anthropic-messages, models, policy, and classifier subpaths, stripping caller auth, injecting `Authorization: Bearer <copilot_token>` + `COPILOT_HEADERS`, caching tokens in memory with singleflight, and retrying once on upstream `401`. Chosen over `/agent/<agent>/` so `github-copilot` works in mixed provider sets (`["bedrock-bridge", "copilot"]`) and default multi-provider `pi` sessions without route collision. | 2026-12-07 | [§4 `wire-bridge` route for `github-copilot`](#4-wire-bridge-route-for-github-copilot-cwb-d4) | No |
| <a id="CWB-D5"></a>**CWB-D5** | *Designer decision (2026-12-07, reversible by the owner).* **`packs/copilot-auth` owns `loopholes/copilot-auth-broker` and conditionally needs `wire-bridge` when `pi` is selected (`when_bins = ["pi"]`).** Follows [`OQ-PE5`](../reference/providers.md#OQ-PE5), [`OQ-A10`](../reference/loophole-system.md#oq-a10), and [`BR-D27`](../reference/providers.md#BR-D27): keeps `packs = ["copilot"]` free of an idle `wire-bridge` while automatically joining `wire-bridge` for `packs = ["pi", "copilot-auth"]`. `opencode` and `oh-omp` can adopt the same route in a follow-up without broker or bridge changes. | 2026-12-07 | [§3.1 Pack placement and lifecycle](#31-pack-placement-and-lifecycle-cwb-d5), [§5.2 Conditional `wire-bridge` dependency and other packs](#52-conditional-wire-bridge-dependency-and-other-packs-cwb-d5) | No |
| <a id="CWB-D6"></a>**CWB-D6** | *Designer decision (2026-12-07, reversible by the owner).* **Explicit `yolo copilot-auth import`, no silent migration or fallback, and `.pi-shared-credentials` retained.** Existing `auth.json` files are never silently read or mutated; unauthenticated broker calls fail loudly naming `yolo copilot-auth login` and `yolo copilot-auth import`; `.pi-shared-credentials` and `host_shared_credentials` remain intact for non-brokered providers. | 2026-12-07 | [§6 Migration, coexistence, and forbidden behavior](#6-migration-coexistence-and-forbidden-behavior-cwb-d6) | No |
