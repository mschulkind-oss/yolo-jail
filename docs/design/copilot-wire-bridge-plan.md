---
title: "Implementation plan: brokered GitHub Copilot auth through a host daemon and wire-bridge"
date: 2026-12-07
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task c1 (copilot-auth-broker host daemon, canonical store, and packs/copilot-auth loophole manifest)"
depends-on:
  - copilot-wire-bridge.md
tags: [design, auth, copilot, wire-bridge, broker, plan]
summary: "Tree-grounded implementation plan for copilot-auth-broker, yolo copilot-auth, wire-bridge's /provider/github-copilot route, and packs/pi's env-driven yolo-copilot-auth.js extension across jails, macos-user, and yolo host (CWB-D1 through CWB-D6)."
---

# Implementation plan: brokered GitHub Copilot auth through a host daemon and wire-bridge

**Status:** 2026-12-07. Written against `3b99602d15176c5f924c0b6f0584eefef52057ed`. Nothing built. **Design:** [copilot-wire-bridge.md](copilot-wire-bridge.md).

**Precedence:** The design wins on behavior, the tree wins on cosmetic facts, and this plan is advice and first to be wrong. Do not reopen settled decisions [`CWB-D1`](copilot-wire-bridge.md#CWB-D1) through [`CWB-D6`](copilot-wire-bridge.md#CWB-D6). Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, a sibling file is dirty, a fix crosses a task fence, or an out-of-scope gate fails.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Host token-mint broker pattern | `internal/openaiauth/` (`broker.go`, `state.go`), `internal/openaiauthdaemon/` (`main.go`, `handler.go`, `upstream.go`, `detach_test.go`, `selfcheck_test.go`) | Host-only `0600` credentials store, `flock`-serialized double-checked refresh, `--socket` / `--state-file` / `--self-check` / `--end-with-pid` daemon lifecycle, graceful SIGTERM finish-in-flight |
| Private host daemon & operator CLI | `internal/openaiauthhost/` (`privatedaemon.go`, `operator.go`), `internal/cli/` (`dispatch.go`, `help.go`, `subhelp.go`, `claudeauth.go`) | Per-launch private `AF_UNIX` host daemon (`StartPrivate` under HD-R1) and host operator verb registration (`openai-auth`, `claude-auth`) |
| Host daemon dispatch | `internal/internaldaemon/internaldaemon.go` | Single dispatch table for `yolo internal daemon <name>` shared by CLI and package `TestMain` helpers |
| Pack & loophole manifests | `packs/copilot-auth/pack.toml`, `packs/codex-auth/loopholes/openai-auth-broker/loophole.toml`, `packs/wire-bridge/pack.toml` | `publishes = "socket"`, `state_files = [".mount-sentinel"]`, `detach = true`, conditional `needs = [{ pack = "wire-bridge", when_bins = [...] }]` |
| Shipped loophole & env censuses | `internal/loopholedecl/shipped_test.go` (`shippedManifestHome`), `internal/loopholes/shipped_test.go` (`shippedLoopholes`), `internal/cli/run/unknownlaunchenv.go` (`knownLaunchYOLOEnvNames`) | Total coverage tables for shipped loopholes and launch `YOLO_*` environment variables |
| `wire-bridge` daemon & host half | `internal/wirebridged/` (`boot.go`, `via.go`, `hosthalf.go`, `auth.go`, `handler.go`, `launchrefusal.go`) | `via_address` listener (`127.0.0.1:8216` in jails; reserved ephemeral port on host half), `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` auth gate, `WillServe`, `resolvePlan`, loopback-TLS / Unix-socket broker dialing |
| `pi` extension & cross-notch launch | `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`, `internal/cli/run/packservices.go`, `internal/cli/run/macosuserservices.go`, `internal/cli/host.go` (`serviceInput`, `planHostViaService`, `startHostOpenAIService`) | In-process `pi` provider/OAuth extension pattern, container/macos-user service registration (`YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT`, `YOLO_JAIL_DAEMON_READY_NAMES`), and `yolo host --` zero-file service startup (`HS-D31`) |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `c1` | `build` | `internal/copilotauth/` (store, lock, upstream exchange, RPC handler, daemon `Main`, tests), `internal/internaldaemon/internaldaemon.go`, `packs/copilot-auth/pack.toml`, `packs/copilot-auth/loopholes/copilot-auth-broker/loophole.toml`, `internal/loopholedecl/shipped_test.go`, `internal/loopholes/shipped_test.go` | Host broker daemon, canonical store, loophole manifest, and conditional `needs` only; no `yolo copilot-auth` CLI, `wire-bridge` route, or `pi` extension yet |
| `c2` | `build` | `internal/copilotauth/` (device-flow login, explicit import, status, logout), `internal/cli/` (`copilotauth.go`, `dispatch.go`, `help.go`, `subhelp.go`, `copilotauth_test.go`) | Host operator CLI `yolo copilot-auth` only; no `wire-bridge` or launch-path edits |
| `c3` | `build` | `internal/wirebridged/` (`copilotroute.go`, `copilotroute_test.go`, `boot.go`, `via.go`, `hosthalf.go`) | `/provider/github-copilot/<subpath>` route, broker client, token cache, and `WillServe`/`resolvePlan` activation only; no `packs/pi` or `internal/cli/host.go` edits |
| `c4` | `build` | `packs/pi/home/.pi/agent/extensions/yolo-copilot-auth.js`, `internal/copilotauth/` (`privatedaemon.go`), `internal/cli/run/` (`packservices.go`, `macosuserservices.go`, `unknownlaunchenv.go`, tests), `internal/cli/host.go`, `internal/entrypoint/` (extension tests) | `pi` extension and cross-notch launch wiring (jails, `macos-user`, `yolo host -- pi`) + call-site-pinning tests |
| `c5` | `docs` | `internal/cli/config_ref.txt`, `docs/reference/agent-credentials.md`, `docs/reference/wire-bridge.md`, `docs/reference/providers.md`, `internal/cli/` (pinning tests) | Reference and CLI help/config-ref documentation + pinning tests only; no runtime code edits |
| `c6` | `verify` | `integration/` (targeted end-to-end copilot-wire-bridge test), `docs/design/copilot-wire-bridge.md`, `docs/design/copilot-wire-bridge-plan.md` | End-to-end verification + graduate both design docs to `stage: BUILT` with Decision Ledger `Built` set to `Yes` |

## Reuse and traps

- **Shipped-loophole total tables.** Adding `packs/copilot-auth/loopholes/copilot-auth-broker/loophole.toml` will fail `TestShippedManifestHomeIsTotal` (`internal/loopholedecl/shipped_test.go`) and `internal/loopholes/shipped_test.go` unless `"copilot-auth-broker"` is added to both tables in Task `c1`.
- **Never mount the host state directory.** `loophole.toml` must keep `state_files = [".mount-sentinel"]` non-empty so `~/.local/share/yolo-jail/state/copilot-auth-broker/credentials.json` is never bind-mounted into any jail.
- **`WillServe` and multi-provider `pi` sessions.** `pi` users commonly run without `-p pi=copilot` (default multi-provider catalog) or with mixed provider sets (`profile = { pi = ["bedrock-bridge", "copilot"] }`). `wirebridged.resolvePlan` and `wirebridged.WillServe` must activate `/provider/github-copilot/<subpath>` whenever `copilot-auth-broker` is wired for the launch — not only when `YOLO_USE_PROFILES` names a single `copilot` profile — so the reachability witness (`YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT` and `YOLO_JAIL_DAEMON_READY_NAMES`) and the daemon agree.
- **Launch env var census.** `TestEveryYOLOEnvNameTheModuleSpellsIsClassified` (`internal/cli/run/unknownlaunchenv_census_test.go`) fails on any new `YOLO_*` env var that is not classified in `internal/cli/run/unknownlaunchenv.go` (`YOLO_SERVICE_COPILOT_AUTH_BROKER_ENDPOINT`, `YOLO_COPILOT_AUTH_HOST_SOCKET`, `YOLO_PI_COPILOT_BRIDGE_URL`).
- **`HS-D31` zero-file invariant at `yolo host -- pi`.** `yolo host -- pi` must carry `YOLO_PI_COPILOT_BRIDGE_URL` and `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` strictly in process environment variables, writing zero files under `~/.pi/agent/`. Do not route `github-copilot` through `packs/pi/derive.lua`'s `models.json`.
- **No silent migration, no silent fallback, no secret leaks.** Never silently read or mutate `~/.pi/agent/auth.json` or `.pi-shared-credentials/auth.json`; never fall back to `auth.json` when the broker is unauthenticated; never include `github_token` in broker RPC responses, status output, or logs; never forward `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` upstream to GitHub.
- **Event-driven tests and call-site pinning.** All tests must be event-driven (channels, local `httptest` servers, real Unix sockets / `svcendpoint` fronts; no sleeps or elapsed-time pass budgets). Security gates and launch wiring must include tests that fail if the production call site is removed.

## Tasks

### Task c1: Host credential store, `copilot-auth-broker` daemon, and loophole manifest

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `internal/copilotauth/`, `packs/copilot-auth/loopholes/copilot-auth-broker/loophole.toml`
- **Verify:** `go test -short -race ./internal/copilotauth ./internal/internaldaemon ./internal/loopholedecl ./internal/loopholes`
- **Criteria:**
  - **c1:** `internal/copilotauth/` implements the version-1 canonical host store (`credentials.json`, dir `0700`, file `0600`, max read `1 MiB`), `refresh.lock` host `flock` (`5s` timeout) with double-checked refresh (`5m` proactive margin, `15s` upstream HTTP timeout, atomic temp-file + `fsync` + `rename`), `proxy-ep=` → `https://api.<tier>` `api_base_url` derivation (with GitHub Enterprise and `api.individual.githubcopilot.com` fallbacks), and `COPILOT_HEADERS` exchange at `GET https://api.<domain>/copilot_internal/v2/token` ([`CWB-D1`](copilot-wire-bridge.md#CWB-D1), [`CWB-D3`](copilot-wire-bridge.md#CWB-D3)).
  - **c2:** `internal/copilotauth/` serves `POST /v1/token` (honoring `force_refresh` and `stale_generation`, never returning `github_token`, returning `401` `login_required` naming `yolo copilot-auth login` / `import` without discarding `github_token`, and `502`/`503` on upstream or lock failure) and `GET /v1/status` (no secret values), plus `--socket`, `--state-file`, `--self-check`, `--end-with-pid`, and graceful SIGTERM finish-in-flight, registered as `"copilot-auth-broker"` in `internal/internaldaemon/internaldaemon.go`.
  - **c3:** `packs/copilot-auth/loopholes/copilot-auth-broker/loophole.toml` declares `transport = "loopback-tls"`, `lifecycle = "spawned"`, `state_files = [".mount-sentinel"]`, `publishes = "socket"`, `detach = true`, and `doctor_cmd`; `packs/copilot-auth/pack.toml` registers `[[loophole]]` and `needs = [{ pack = "wire-bridge", when_bins = ["pi"] }]` ([`CWB-D5`](copilot-wire-bridge.md#CWB-D5)).
  - **c4:** `internal/loopholedecl/shipped_test.go` and `internal/loopholes/shipped_test.go` include `"copilot-auth-broker"` (pinning that only `.mount-sentinel` is mounted), and event-driven unit tests (with `-race`) cover concurrent lock serialization, double-checked refresh, `proxy-ep=` parsing, enterprise domains, `--self-check`, and zero `github_token` exposure.

### Task c2: Host operator CLI (`yolo copilot-auth`)

- **Seat:** build
- **After:** c1
- **Waits on questions:** none
- **Creates:** `internal/cli/copilotauth.go`, `internal/cli/copilotauth_test.go`
- **Verify:** `go test -short ./internal/copilotauth ./internal/cli`
- **Criteria:**
  - **c1:** `yolo copilot-auth login [--enterprise <domain>]` runs GitHub Device Flow (`POST https://<domain>/login/device/code` with `client_id = Iv1.b507a08c87ecfe98`, `scope = read:user`, polling `POST https://<domain>/login/oauth/access_token`), verifies access via `/copilot_internal/v2/token`, atomically writes `credentials.json` (`0600`) under `refresh.lock`, and leaves any existing `credentials.json` untouched on error or cancellation ([`CWB-D3`](copilot-wire-bridge.md#CWB-D3)).
  - **c2:** `yolo copilot-auth import [--from <path>]` explicitly imports a `"github-copilot"` OAuth entry from `--from` (or `.pi-shared-credentials/auth.json` then the host pi agent directory's `auth.json`), validates it against `/copilot_internal/v2/token`, writes `credentials.json` (`0600`) under `refresh.lock`, never mutates the source `auth.json`, and prints the next step to remove the old entry ([`CWB-D6`](copilot-wire-bridge.md#CWB-D6)).
  - **c3:** `yolo copilot-auth status` prints login state, enterprise domain, derived `api_base_url`, and Copilot token expiry with zero secret material (and names `yolo copilot-auth import` alongside `login` when unauthenticated and a legacy `"github-copilot"` `auth.json` entry exists); `yolo copilot-auth logout` removes `credentials.json` under `refresh.lock`.
  - **c4:** `internal/cli/` (`dispatch.go`, `help.go`, `subhelp.go`) wires `copilot-auth` alongside `openai-auth` and `claude-auth`, and tests in `internal/copilotauth` and `internal/cli/copilotauth_test.go` pass.

### Task c3: `wire-bridge` `/provider/github-copilot/<subpath>` route and token cache

- **Seat:** build
- **After:** c1
- **Waits on questions:** none
- **Creates:** `internal/wirebridged/copilotroute.go`, `internal/wirebridged/copilotroute_test.go`
- **Verify:** `go test -short -race ./internal/wirebridged`
- **Criteria:**
  - **c1:** `internal/wirebridged/` serves `/provider/github-copilot/<subpath>` on `via_address` whenever `copilot-auth-broker` is wired (`YOLO_SERVICE_COPILOT_AUTH_BROKER_ENDPOINT` in jails via loopback-TLS, or `YOLO_COPILOT_AUTH_HOST_SOCKET` on the host half via `AF_UNIX`), and `resolvePlan` / `WillServe` activate it cleanly for default multi-provider `pi`, `-p pi=copilot`, and mixed provider sets without colliding with `/agent/<agent>/` ([`CWB-D4`](copilot-wire-bridge.md#CWB-D4)).
  - **c2:** The route enforces `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` (`401` with `WWW-Authenticate: Bearer realm="wire-bridge"` on mismatch), applies `wire-bridge` path-segment hygiene (`400` on traversal), allowlists only `POST /chat/completions`, `POST /responses`, `POST /v1/messages`, `POST /v1/decisions`, `POST /v1/systemone`, `GET /models`, and `POST /models/<id>/policy` (`404` for all other paths/methods), strips inbound `Authorization` and `x-api-key`, and injects `Authorization: Bearer <copilot_token>` + `COPILOT_HEADERS` while preserving operational headers (`Content-Type`, `Accept`, `anthropic-version`, `anthropic-beta`, `X-GitHub-Api-Version`, `Copilot-Vision-Request`, `X-Initiator`, `Openai-Intent`).
  - **c3:** The route caches `{copilot_token, expires_at, api_base_url, generation}` in memory under mutex/singleflight with a `5m` proactive refresh margin, retries at most once on upstream `401` with `{force_refresh: true, stale_generation: <gen>}` for replayable bodies, streams `text/event-stream` SSE responses with immediate flush and request-context cancellation, translates broker `login_required` into `401` naming `yolo copilot-auth login` / `import`, and passes upstream `4xx`/`5xx` bodies through unchanged.
  - **c4:** Event-driven tests (with `-race`) in `internal/wirebridged/copilotroute_test.go` cover caller-token auth, allowlist/traversal rejection, header strip/inject, singleflight caching, single `401` retry, SSE streaming + disconnect cancellation, `login_required` error formatting, and both loopback-TLS and host-socket broker transports.

### Task c4: `packs/pi` `yolo-copilot-auth.js` extension and cross-notch launch wiring

- **Seat:** build
- **After:** c3
- **Waits on questions:** none
- **Creates:** `packs/pi/home/.pi/agent/extensions/yolo-copilot-auth.js`, `internal/copilotauth/privatedaemon.go`
- **Verify:** `go test -short ./internal/copilotauth ./internal/cli/run ./internal/cli ./internal/entrypoint`
- **Criteria:**
  - **c1:** `packs/pi/home/.pi/agent/extensions/yolo-copilot-auth.js` activates exclusively when both `YOLO_PI_COPILOT_BRIDGE_URL` and `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` are set, registering a `github-copilot` provider override that points `baseUrl` at `YOLO_PI_COPILOT_BRIDGE_URL`, sets `apiKey` to `YOLO_SERVICE_WIRE_BRIDGE_TOKEN`, preserves all 5 built-in Copilot APIs and full model catalog, overrides `oauth` resolution so a legacy `"github-copilot"` entry in `auth.json` cannot overwrite `baseUrl` or silently fall back, formats `login_required` errors naming `yolo copilot-auth login` / `import`, and is a complete no-op when `YOLO_PI_COPILOT_BRIDGE_URL` is unset (bare `pi`) ([`CWB-D2`](copilot-wire-bridge.md#CWB-D2), [`CWB-D6`](copilot-wire-bridge.md#CWB-D6)).
  - **c2:** Container jail and `macos-user` launches (`internal/cli/run/packservices.go`, `internal/cli/run/macosuserservices.go`, `internal/cli/run/unknownlaunchenv.go`) join `wire-bridge` when `packs = ["pi", "copilot-auth"]` (and do not join `wire-bridge` for `packs = ["copilot"]` alone), register `wire-bridge` with the reachability witness / `YOLO_JAIL_DAEMON_READY_NAMES`, export `YOLO_PI_COPILOT_BRIDGE_URL` + `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` to `pi`, and classify every new `YOLO_*` env var so `TestEveryYOLOEnvNameTheModuleSpellsIsClassified` passes ([`CWB-D5`](copilot-wire-bridge.md#CWB-D5)).
  - **c3:** `yolo host -- pi` (`internal/cli/host.go` + `internal/copilotauth/privatedaemon.go`) starts a per-launch `copilot-auth-broker` (`StartPrivate`, HD-R1) and `wire-bridge`'s host half on an ephemeral loopback port, passes `YOLO_COPILOT_AUTH_HOST_SOCKET` into `wire-bridge`'s input, exports `YOLO_PI_COPILOT_BRIDGE_URL` + `YOLO_SERVICE_WIRE_BRIDGE_TOKEN` to `pi`, stops both daemons on exit, and writes zero files under the host pi agent directory ([`HS-D31`](host-notch-services.md#HS-D31), [`CWB-D2`](copilot-wire-bridge.md#CWB-D2)).
  - **c4:** Call-site-pinning tests in `internal/cli/run/`, `internal/cli/`, and `internal/entrypoint/` (and JS extension tests against `yolo-copilot-auth.js`) fail if the wiring, `auth.json` override, or zero-file host invariant is removed.

### Task c5: Reference and CLI documentation for `copilot-auth-broker` and `yolo copilot-auth`

- **Seat:** docs
- **After:** c2, c4
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/cli`
- **Criteria:**
  - **c1:** `internal/cli/config_ref.txt`, `docs/reference/agent-credentials.md`, `docs/reference/wire-bridge.md`, and `docs/reference/providers.md` document `copilot-auth-broker` in `packs/copilot-auth`, the `yolo copilot-auth <login|import|status|logout>` operator verbs, `packs/copilot-auth`'s conditional `wire-bridge` dependency (`when_bins = ["pi"]`), and `wire-bridge`'s `/provider/github-copilot/<subpath>` route.
  - **c2:** Existing CLI/config-ref pinning tests in `internal/cli/` pass with `go test -short ./internal/cli`.

### Task c6: End-to-end verification and design graduation

- **Seat:** verify
- **After:** c4, c5
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/copilotauth ./internal/wirebridged ./internal/internaldaemon ./internal/loopholedecl ./internal/loopholes ./internal/cli ./internal/cli/run ./internal/entrypoint`
- **Criteria:**
  - **c1:** Targeted integration coverage under `integration/` exercises `packs = ["pi", "copilot-auth"]` end to end (confirming only `.mount-sentinel` is mounted for `copilot-auth-broker`, `wire-bridge` joins and serves `/provider/github-copilot/*` with caller-token auth, `yolo-copilot-auth.js` routes `github-copilot` through `wire-bridge` even with a stale `"github-copilot"` entry in `.pi-shared-credentials/auth.json`, and `yolo host -- pi` starts the host broker + `wire-bridge` host half while writing zero files under the host pi agent directory).
  - **c2:** `docs/design/copilot-wire-bridge.md` and `docs/design/copilot-wire-bridge-plan.md` are updated to `stage: BUILT` with Decision Ledger `Built` updated to `Yes` for [`CWB-D1`](copilot-wire-bridge.md#CWB-D1)–[`CWB-D6`](copilot-wire-bridge.md#CWB-D6).
  - **c3:** All targeted unit tests and relevant integration tests pass on the combined tree.
