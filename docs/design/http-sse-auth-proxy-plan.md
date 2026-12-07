---
title: "Implementation plan: passing bearer tokens to host and remote HTTP APIs without exposing them to the jail"
date: 2026-12-07
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task p1 (loophole manifest schema for declarative HTTP/SSE auth-proxy)"
depends-on:
  - http-sse-auth-proxy.md
tags: [design, broker, packs, http, loopholes, plan]
summary: "Tree-grounded implementation plan for the declarative HTTP/SSE auth-proxy loophole (OQ-HP1 through OQ-HP4) and bundled custom host-daemon contract documentation."
---

# Implementation plan: passing bearer tokens to host and remote HTTP APIs without exposing them to the jail

**Status:** 2026-12-07. Written against `9b8245d4b6edbdc434346593d840364a523683c3`. Nothing built. **Design:** [http-sse-auth-proxy.md](http-sse-auth-proxy.md).

**Precedence:** The design wins on behavior, the tree wins on cosmetic facts, and this plan is advice and first to be wrong. Do not reopen settled rulings [`OQ-HP1`](http-sse-auth-proxy.md#decision-ledger) through [`OQ-HP4`](http-sse-auth-proxy.md#decision-ledger). Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, a sibling file is dirty, a fix crosses a task fence, or an out-of-scope gate fails.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Leaf manifest schema | `internal/loopholedecl/` (`loopholedecl.go`, `settings.go`, `grants.go`, `callbroker.go`, `packshipped.go`, `keys.go`, `fuzz_test.go`) | Leaf manifest decoding, `SettingScopeUser`, `[[grants]]`, `PublishesSocket`, shipped-pack constraints |
| Loophole runtime & settings | `internal/loopholes/` (`settings.go`, `runtime.go` with `CoreCallBrokerHostDaemon`, `SettingsFileFor`, `SuppliedSettings`, `FrozenSettingsBytes`) | Settings resolution, `{settings}` freezing, core-owned host daemon metadata |
| Config & ceiling validation | `internal/config/` (`validate_loopholes.go`, `validate_loopholesettings.go`, `readableallow.go`, `loopholegrants.go`) | `[allow.<pack>]` user-scope ceiling and `[requests.<pack>]` workspace request validation |
| Fenced credential reader | `internal/callbroker/http_executor.go` (`readFencedHTTPCredential`) | Host-owned, non-symlink, `O_NOFOLLOW` descriptor-relative walk, mode `0600`, `<= 8 KiB` fenced-file credential reading |
| Loopback-TLS front | `internal/svcendpoint/front.go` (`ServeFrontWithOptions`), `internal/hostservice/hostservice.go` | `publishes = "socket"` loopback-TLS front with host-asserted connection preamble and tier-1 crossing audit |
| Daemon & adapter dispatch | `internal/internaldaemon/internaldaemon.go`, `cmd/yolo-jaild/main.go`, `packs/aws-auth/loopholes/aws-auth/loophole.toml` | Host daemon dispatch (`yolo internal daemon <name>`), jail-side adapter dispatch (`yolo-jaild <name>`), and `listen` / `caller_token` / `host_cmd` pattern |
| Launch wiring & disclosure | `internal/cli/run/` (`loopholesruntime.go`, `loopholesettings.go`, `loopholegrants.go`) | Launch-time settings freezing, grant standings, daemon start, and non-suppressible launch-stream disclosure |
| Reference documentation | `internal/cli/configref.go`, `internal/cli/config_ref.txt`, `docs/reference/loophole-protocol.md`, `docs/reference/loophole-system.md` | `yolo config-ref` text + pinning tests and reference docs for custom host daemons and `.endpoint` |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `p1` | `build` | `internal/loopholedecl/` (`httpproxy.go`, `httpproxy_test.go`, `loopholedecl.go`, `keys.go`, `packshipped.go`, `fuzz_test.go`, `testdata/fuzz/`) | Schema + leaf decoder + fuzz seeds only; no runtime execution or config validation yet |
| `p2` | `build` | `internal/config/` (`validate_loopholes.go`, `validate_loopholesettings.go`, `loopholegrants.go`), `internal/loopholes/runtime.go`, `internal/httpauthproxy/` (validation helpers) | URL/fenced-file/ceiling validation + `CoreHTTPAuthProxyHostDaemon()`; no daemon listener or jail adapter yet |
| `p3` | `build` | `internal/httpauthproxy/` (daemon, proxy, SSE, tests), `internal/internaldaemon/internaldaemon.go` | Host-side daemon behind `svcendpoint` + `internaldaemon` registration; no jail-side adapter or launch wiring yet |
| `p4` | `build` | `internal/httpauthproxy/` (jail adapter), `cmd/yolo-jaild/main.go`, `internal/internaldaemon/internaldaemon.go`, `internal/cli/run/` (`loopholesruntime.go`, `loopholesettings.go`, `loopholegrants.go`) | Jail-side adapter, `host_cmd` doorway, launch startup/disclosure + call-site-pinning tests |
| `p5` | `docs` | `internal/cli/config_ref.txt`, `internal/cli/` (pinning test), `docs/reference/loophole-system.md`, `docs/reference/loophole-protocol.md` | Documentation + config-ref pinning test only; no runtime code edits |
| `p6` | `verify` | `integration/` (new HTTP/SSE auth-proxy integration test), `docs/design/http-sse-auth-proxy.md`, `docs/design/http-sse-auth-proxy-plan.md` | End-to-end verification + graduate both design docs to `stage: BUILT` with Decision Ledger `Built` set to `Yes` |

## Reuse and traps

- **`internal/loopholedecl` is a strict leaf package.** Its repository imports are limited to `brokerpolicy`, `json5`, `jsonx`, `pytext`, and `tomlx`. Verify after any edit with `go list -deps ./internal/loopholedecl | rg yolo-jail`.
- **Fenced `token_file` handling.** Follow `readFencedHTTPCredential` (`internal/callbroker/http_executor.go`): `O_NOFOLLOW` descriptor-relative walk, regular file, owned by current host UID, mode `0600`, `<= 8 KiB`, non-empty, and no ASCII control characters. Never expose `token_file` path or token bytes to the jail, logs, or error messages.
- **URL scheme and redirect rules ([`OQ-HP1`](http-sse-auth-proxy.md#decision-ledger)).** Plain `http://` is permitted ONLY for host loopback (`127.0.0.1`, `[::1]`, or `localhost`). Every non-loopback `url` must use `https://`. Redirects must be disabled (`http.ErrUseLastResponse`) so the proxy never follows an upstream response to a second host.
- **Event-driven tests and TCB fuzzing.** All tests must be event-driven (channels, local `httptest` servers, real Unix sockets + `svcendpoint` fronts; no sleeps or elapsed-time pass budgets). Every untrusted parser gets checked-in fuzz seeds in `testdata/fuzz/`. Security gates and launch disclosures must have tests that fail if the production call site is removed.
- **No pack-declared `binaries`.** Official packs declare no `binaries` (`TestNoOfficialPackDeclaresABinary`). Built-in daemons are `yolo internal daemon <name>` and `yolo-jaild <name>` subcommands.

## Tasks

### Task p1: Loophole manifest schema for declarative HTTP/SSE auth-proxy

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `internal/loopholedecl/httpproxy.go`, `internal/loopholedecl/httpproxy_test.go`
- **Verify:** `go test -short ./internal/loopholedecl`
- **Criteria:**
  - **c1:** `loophole.toml` accepts a `[http_proxy]` block in `internal/loopholedecl/` (`httpproxy.go`, `loopholedecl.go`, `keys.go`, `packshipped.go`), mutually exclusive with `[host_daemon]` and `[call_broker]`.
  - **c2:** `[http_proxy]` requires user-scope-only `url` and `token_file` settings with no workspace scope and no pack defaults ([`OQ-HP1`](http-sse-auth-proxy.md#decision-ledger), [`OQ-HP3`](http-sse-auth-proxy.md#decision-ledger)), and supports optional route/method ceiling settings and `[[grants]]` ([`OQ-HP2`](http-sse-auth-proxy.md#decision-ledger)).
  - **c3:** `[http_proxy]` declares header strip/inject rules (including host-derived identity/scope headers) and jail-adapter `listen` / `caller_token` configuration.
  - **c4:** `internal/loopholedecl` remains a strict leaf package (`go list -deps ./internal/loopholedecl | rg yolo-jail`), unit tests in `httpproxy_test.go` pass, and checked-in fuzz seeds in `testdata/fuzz/` replay cleanly via `fuzz_test.go`.

### Task p2: User-scope URL, fenced-file, and ceiling validation and settings resolution

- **Seat:** build
- **After:** p1
- **Waits on questions:** none
- **Creates:** `internal/httpauthproxy/`
- **Verify:** `go test -short ./internal/config ./internal/loopholes ./internal/httpauthproxy`
- **Criteria:**
  - **c1:** `internal/config/` enforces [`OQ-HP1`](http-sse-auth-proxy.md#decision-ledger) and [`OQ-HP3`](http-sse-auth-proxy.md#decision-ledger): `url` and `token_file` are accepted only in user-scope `[allow.<pack>]` (never workspace scope), plain `http://` is permitted only on host loopback (`127.0.0.1`, `[::1]`, `localhost`), and every non-loopback `url` requires `https://`.
  - **c2:** `internal/httpauthproxy/` provides host-side fenced-file validation and token reading matching `readFencedHTTPCredential` (`O_NOFOLLOW`, host UID, regular file, mode `0600`, `<= 8 KiB`, non-empty, no control characters), without exposing the path or bytes to jail-facing outputs.
  - **c3:** Route and HTTP method ceiling validation in `internal/config/` enforces [`OQ-HP2`](http-sse-auth-proxy.md#decision-ledger), allowing both coarse (`*` / unrestricted) ceilings and narrowed route/method ceilings while keeping workspace requests bounded within the user ceiling.
  - **c4:** `internal/loopholes/runtime.go` provides `CoreHTTPAuthProxyHostDaemon()` wired for `publishes = "socket"` and `{settings}` resolution, and all unit tests in `./internal/config`, `./internal/loopholes`, and `./internal/httpauthproxy` pass.

### Task p3: Host-side HTTP and SSE auth-proxy daemon

- **Seat:** build
- **After:** p2
- **Waits on questions:** none
- **Creates:** `internal/httpauthproxy/`
- **Verify:** `go test -short -race ./internal/httpauthproxy ./internal/internaldaemon`
- **Criteria:**
  - **c1:** `internal/httpauthproxy/` implements the host-side HTTP and SSE reverse-proxy daemon (`yolo internal daemon http-auth-proxy`) behind `svcendpoint`'s `publishes = "socket"` front and registers it in `internal/internaldaemon/internaldaemon.go`.
  - **c2:** On every request, the daemon reads `token_file` strictly on the host, enforces the resolved route/method ceiling, strips any jail-supplied `Authorization` and configured identity/scope headers, injects `Authorization: Bearer <token>` plus host-derived workspace/grant headers (`X-Actor`, `X-Scope-Project`, etc.), and disables redirects (`http.ErrUseLastResponse`).
  - **c3:** When an upstream responds with `Content-Type: text/event-stream`, the daemon flushes chunks without response buffering and cancels the upstream request when the jail client disconnects.
  - **c4:** Event-driven tests (including `-race`) verify ceiling enforcement, header stripping/injection, redirect refusal, SSE chunk streaming, and upstream cancellation on disconnect.

### Task p4: Jail-side HTTP/SSE adapter and launch-stream wiring and disclosure

- **Seat:** build
- **After:** p3
- **Waits on questions:** none
- **Creates:** `internal/httpauthproxy/`
- **Verify:** `go test -short ./internal/httpauthproxy ./cmd/yolo-jaild ./internal/cli/run`
- **Criteria:**
  - **c1:** `internal/httpauthproxy/` implements the jail-side loopback HTTP/SSE adapter (`yolo-jaild http-auth-proxy`) and the macOS/shared-loopback `host_cmd` doorway in `internal/internaldaemon/internaldaemon.go`, with `cmd/yolo-jaild/main.go` dispatching `http-auth-proxy`.
  - **c2:** `internal/cli/run/` (`loopholesruntime.go`, `loopholesettings.go`, `loopholegrants.go`) starts and stops the HTTP/SSE auth-proxy daemon and freezes its settings without exposing `token_file` or token bytes to the jail.
  - **c3:** The launch stream loudly discloses the proxy target URL and broad coarse-ceiling access ([`OQ-HP2`](http-sse-auth-proxy.md#decision-ledger)) via non-suppressible launch output.
  - **c4:** Call-site-pinning tests in `internal/cli/run/` fail if the disclosure or wiring call sites are removed, and `go test -short ./internal/httpauthproxy ./cmd/yolo-jaild ./internal/cli/run` passes.

### Task p5: Bundled custom host-daemon contract documentation

- **Seat:** docs
- **After:** p1
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/cli`
- **Criteria:**
  - **c1:** `internal/cli/config_ref.txt` and `docs/reference/loophole-system.md` / `docs/reference/loophole-protocol.md` document custom host-daemon `loophole.toml` keys (`host_daemon`, `[[grants]]`, settings schema), the `publishes = "socket"` lifecycle, the `{settings}` JSON payload carrying resolved settings and grants, `[allow.<pack>]` HTTP proxy configuration, and cross-links to the `.endpoint` wire format ([`OQ-HP4`](http-sse-auth-proxy.md#decision-ledger)).
  - **c2:** A pinning test in `internal/cli/` verifies `yolo config-ref` covers the documented custom host-daemon and HTTP proxy keys, and `go test -short ./internal/cli` passes.

### Task p6: End-to-end verification and design graduation

- **Seat:** verify
- **After:** p4, p5
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/loopholedecl ./internal/config ./internal/loopholes ./internal/httpauthproxy ./internal/internaldaemon ./cmd/yolo-jaild ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** Targeted integration coverage under `integration/` exercises HTTP/SSE auth-proxy end-to-end behavior (loopback HTTP, HTTPS, fenced `token_file` refusal, header strip/inject, redirect refusal, SSE streaming + disconnect cancellation, coarse-ceiling disclosure).
  - **c2:** `docs/design/http-sse-auth-proxy.md` and `docs/design/http-sse-auth-proxy-plan.md` are updated to `stage: BUILT` with Decision Ledger `Built` updated to `Yes`.
  - **c3:** All targeted unit tests and relevant integration tests pass on the combined tree.
