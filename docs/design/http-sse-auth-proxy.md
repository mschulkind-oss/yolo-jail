---
title: "Generic HTTP/SSE auth-proxy loophole (and host-daemon contract)"
date: 2026-12-07
status: proposed
stage: DESIGN
next: "Settle OQ-HP1 through OQ-HP4, then split Option A (generic HTTP/SSE auth-proxy) and Option B (host-daemon contract docs) into build items"
tags: [design, broker, packs, http, loopholes]
summary: "Open TCB and schema questions for adding a declarative HTTP/SSE credential-injecting reverse-proxy loophole (motivated by flapboard) alongside standalone host-daemon contract documentation."
---

# Generic HTTP/SSE auth-proxy loophole (and host-daemon contract)

**Status:** 2026-12-07. Proposed. Originated from `scratch/yolo-jail-http-broker-request.md` (tracked in `tillr` as `item-request-e3832de525`). Four owner rulings ([`OQ-HP1`](#OQ-HP1)–[`OQ-HP4`](#OQ-HP4)) are needed before splitting into build work.

**Reads with:** [`pack-brokers-http.md`](pack-brokers-http.md) (existing HTTP pack-broker design and [`OQ-HTTP1`](pack-brokers-http.md#OQ-HTTP1)); [`pack-brokers.md`](pack-brokers.md) (shared classifier, grant, and executor rules); [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md) (existing `.endpoint` wire format and `publishes = "socket"` host-daemon contract).

## Context

Tools like `flapboard` (and similar host-local or remote HTTP/SSE services) need jailed agents to call an HTTP+SSE API without exposing the real bearer token to the jail or falling back to raw `forward_host_ports` / `reads-host` token mounts.

`yolo-jail` already ships two pieces of this stack:
- `[[program]]` with `via = "pack"` and `[programs.overrides.<bin>]` delivers the CLI binary cleanly.
- `[[loophole]]` (`loopback-tls`) provides per-jail `0600` endpoint files (`/run/yolo-services/<name>.endpoint`) and `YOLO_SERVICE_<NAME>_ENDPOINT`.

The request asks for two things:
- **Option A (built-in generic HTTP/SSE credential-injecting loophole):** A declarative loophole in `loophole.toml` handled by `yolo-jail` itself that reads a host-only `token_file`, injects `Authorization: Bearer <token>` plus optional host-derived workspace/scope headers (`X-Actor`, `X-Scope-Project`), streams `text/event-stream` (SSE) responses without buffering while propagating client disconnects, and exposes the standard loopback-TLS endpoint (or local loopback HTTP proxy inside the jail).
- **Option B (host-daemon contract docs):** Document the exact `loophole.toml` + `loopback-tls` host-daemon contract in `yolo config-ref` and `docs/reference/` for custom Go daemons. Note that the request's draft assumed `publishes = "endpoint"` and separate settings/grants files, whereas core actually refuses `publishes = "endpoint"` (using `publishes = "socket"`), passes both settings and grants in `{settings}`, and already documents the `.endpoint` format in [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md).

## Open questions

<a id="OQ-HP1"></a>
### [`OQ-HP1`](#OQ-HP1) — Origin and SSRF policy: allow loopback HTTP alongside HTTPS DNS?

Accepted [`pack-brokers-http.md`](pack-brokers-http.md) restricts HTTP broker upstreams to **HTTPS with a DNS hostname** (refusing plain HTTP and IP literals to prevent SSRF against host-local services). `flapboard` and similar developer daemons often run on the host itself at `http://127.0.0.1:<port>` (or `http://[::1]:<port>`), alongside remote hubs at `https://<dns-host>`.

- **Option 1 (allow user-configured loopback HTTP + remote HTTPS DNS):** Allow plain `http://127.0.0.1:<port>` and `http://[::1]:<port>` *only* when set in user-scope config (never from workspace or pack defaults), while keeping all non-loopback origins strictly `https://<dns-host>` (still refusing private LAN / link-local / cloud metadata IPs).
- **Option 2 (HTTPS DNS only):** Keep [`pack-brokers-http.md`](pack-brokers-http.md)'s rule unchanged; local daemons must terminate TLS behind a DNS name (e.g. Tailscale/local CA) or ship a custom `host_daemon`.

<a id="OQ-HP2"></a>
### [`OQ-HP2`](#OQ-HP2) — Authorization model: require a `callbroker` classifier or allow classifier-free header-injecting reverse proxy?

[`pack-brokers-http.md`](pack-brokers-http.md) and [`OQ-HTTP1`](pack-brokers-http.md#OQ-HTTP1) require every HTTP broker request to pass through a pack-declared `callbroker` classifier and an operation grant before dispatch. For services like `flapboard` that already enforce workspace/project authorization server-side from host-injected headers (`X-Actor`, `X-Scope-Project`), writing a full HTTP classifier is boilerplate — but skipping the classifier widens the proxy into an authenticated tunnel to every path on `url`.

- **Option 1 (allow opt-in classifier-free proxy):** Allow a pack to declare a classifier-free credential-injecting reverse proxy whose security boundary is the user-configured `url` + host-injected non-spoofable identity/scope headers (`Authorization`, `X-Actor`, `X-Scope-Project`), disclosed explicitly as broad access to that service.
- **Option 2 (require `callbroker` classifier + grant):** Keep [`pack-brokers-http.md`](pack-brokers-http.md)'s invariant: every built-in HTTP loophole must declare a `callbroker` classifier and grant table, even if a pack chooses a coarse grant.

<a id="OQ-HP3"></a>
### [`OQ-HP3`](#OQ-HP3) — Config placement: loophole settings (`fenced_file`) vs `[allow.<pack>]`?

The request sketches `url` and `token_file` under `[allow.<pack>]`. In `yolo-jail`'s config model, `[allow.<pack>]` is the **grant ceiling** (`always` / `on_request` / `never`), whereas typed loophole parameters live in loophole settings (where host-only secret paths already reuse `fenced_file` rules: host-owned, non-symlink, mode `0600`, `<= 8 KiB`).

- **Option 1 (loophole settings + `fenced_file`):** Put `url` and `token_file` in loophole settings (user-scope only, enforcing `fenced_file` on `token_file`) and leave `[allow.<pack>]` strictly for grant ceilings.
- **Option 2 (expand `[allow.<pack>]`):** Allow `[allow.<pack>]` to carry `url` and `token_file` directly alongside grant ceilings.

<a id="OQ-HP4"></a>
### [`OQ-HP4`](#OQ-HP4) — Split Option B (host-daemon contract docs) into an independent item?

Documenting the actual `loophole.toml` + `publishes = "socket"` + `{settings}` host-daemon contract in `yolo config-ref` and `docs/reference/` has standalone value for custom Go daemons and does not depend on Option A's TCB rulings.

- **Option 1 (split — recommended):** Split Option B into its own independent docs item that matches the real `publishes = "socket"` / `{settings}` / `loophole-protocol.md` contract, and keep Option A gated on [`OQ-HP1`](#OQ-HP1)–[`OQ-HP3`](#OQ-HP3).
- **Option 2 (keep bundled):** Hold Option B until Option A is designed and ship both together.
