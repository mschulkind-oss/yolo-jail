---
title: "Passing bearer tokens to host and remote HTTP APIs without exposing them to the jail"
date: 2026-12-07
status: in-review
stage: DESIGN
next: "Rule OQ-HP3 and OQ-HP4, then split the HTTP/SSE proxy and host-daemon contract docs into build work"
tags: [design, broker, packs, http, loopholes]
summary: "Settled trust boundary and ceiling model for a declarative HTTP and SSE credential-injecting proxy loophole (OQ-HP1 and OQ-HP2 decided); two schema and split rulings remain (OQ-HP3, OQ-HP4)."
---

# Passing bearer tokens to host and remote HTTP APIs without exposing them to the jail

**Status:** 2026-12-07. Nothing built. [`OQ-HP1`](#decision-ledger) and [`OQ-HP2`](#decision-ledger) are settled; [`OQ-HP3`](#OQ-HP3) and [`OQ-HP4`](#OQ-HP4) remain open.

> **In short.** A pack whose CLI talks to a local or remote HTTP and Server-Sent Events (SSE) API should not have to write a custom TLS daemon or mount a secret token into the jail just to inject a bearer header. User-scope config on the host owns the upstream target and the route/method ceiling, while workspaces request access within that ceiling.

**Why it matters.** Today a tool like `flapboard` either exposes its real bearer token to the jail through a host file mount, opens a raw host port, or writes a bespoke Go daemon to speak `yolo-jail`'s loopback-TLS protocol.

**The shape.** A host-side HTTP and SSE reverse proxy declared in a pack's loophole manifest, paired with standalone documentation for packs that still write their own custom host daemon.

**Cost.** Allowing user-configured loopback HTTP and optional coarse ceilings widens what a single loophole can reach compared to the SaaS-only `call_broker.http` rules, so the launch stream discloses broad service access loudly.

**Start at [Trust model and proposed shape](#trust-model-and-proposed-shape):** the settled architecture is there, and only two open rulings remain below.

**Needs your ruling:** [`OQ-HP3`](#OQ-HP3), [`OQ-HP4`](#OQ-HP4).

**Reads with:** [`pack-brokers-http.md`](pack-brokers-http.md) (the SaaS-oriented HTTP pack-broker design), [`pack-brokers.md`](pack-brokers.md) (shared classifier, grant, and approval rules), [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md) (the existing `.endpoint` wire format and socket-based host-daemon contract).

---

## What exists today

`yolo-jail` already ships the surrounding pieces that an HTTP tool pack needs:

- **Program delivery:** A pack can deliver its CLI binary into the jail from a release or a local dev checkout without bind-mounting host binaries.
- **Loopback-TLS loopholes:** A loophole (a controlled host-to-jail service channel) gives each jail its own `0600` endpoint file and `YOLO_SERVICE_<NAME>_ENDPOINT` environment variable over local TLS.
- **Custom host daemons:** A pack can already run its own host daemon by publishing a Unix socket (`publishes = "socket"`). Core passes both resolved settings and grants in one JSON settings file, and [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md) documents the one-line `.endpoint` format. Core refuses `publishes = "endpoint"` on every manifest it reads.
- **SaaS HTTP pack brokers:** Accepted [`pack-brokers-http.md`](pack-brokers-http.md) defines a host-managed HTTP front for remote SaaS APIs where `call_broker.http.origin` requires `https://` with a dotted DNS hostname and a pack-declared request classifier.

## Trust model and proposed shape

The design separates three actors and enforces one rule for each:

1. **The jailed agent** cannot read the real bearer token, cannot spoof host-derived identity or scope headers, and cannot choose or redirect the upstream destination.
2. **A workspace config** (`.yolo.toml` in a cloned repo) cannot choose the proxy target (`url`) or `token_file`. It can only request access within the ceiling that user-scope config grants.
3. **User-scope config on the host** owns both the upstream `url` and the authorization ceiling for the API.

### Upstream target (`url`)

- Only user-scope config on the host may set `url` and `token_file`. A pack manifest declares that it accepts them; a workspace config never supplies them.
- Plain `http://` is allowed only for host loopback (`127.0.0.1`, `[::1]`, or `localhost`). Every non-loopback `url` must use `https://` so bearer tokens never leave the host in cleartext.
- Redirects are disabled so the proxy never follows an upstream response to a second host.

### Authorization ceiling and workspace requests

- User-scope config sets the ceiling for the API, including optional allowed routes and HTTP methods.
- A workspace requests access within that ceiling. If the user ceiling allows all routes and methods on the upstream (for example, when the upstream itself enforces workspace scope from host-injected headers like `flapboard` does), no per-route classifier is required and the launch stream discloses broad access to that service. If the user narrows the ceiling to specific routes or methods, the host proxy enforces that ceiling before forwarding.

### Host-side header injection and SSE streaming

- `token_file` is read strictly on the host; its path and bytes never enter the jail.
- On every forwarded request, the host strips any jail-supplied `Authorization` or configured identity/scope headers and injects `Authorization: Bearer <token>` plus any configured workspace-derived or grant-derived headers (such as `X-Actor` and `X-Scope-Project`).
- When an upstream responds with `Content-Type: text/event-stream`, the proxy flushes chunks without response buffering and cancels the upstream request when the jail client disconnects.

## Open Questions

1. 💬 **OQ-HP3: Where in user-scope config should a user set `url` and `token_file`?**

   Matt configures the `flapboard` loophole in his user config and wants to set `url` and `token_file`. Today `[allow.<pack>]` holds grant ceilings (`always`, `on_request`, or `never`), while typed loophole parameters live in loophole settings where host-only secret paths already reuse fenced-file validation (host-owned, non-symlink, mode `0600`, at most 8 KiB). Putting `url` and `token_file` in loophole settings keeps ceilings and connection parameters separate, while putting them under `[allow.<pack>]` keeps everything for a pack in one table.

   - **A: Put `url` and `token_file` in user-scope loophole settings.** `[allow.<pack>]` stays strictly a grant and route/method ceiling, and `token_file` reuses existing fenced-file validation with no new config semantics.
   - **B: Expand `[allow.<pack>]` to accept `url` and `token_file`.** Users configure the grant ceiling, route limits, `url`, and `token_file` in one table, at the cost of mixing authorization ceilings with service parameters across the config schema.

   <!-- vantage: question id=OQ-HP3 leaning="A (Put url and token_file in loophole settings) because it keeps authorization ceilings separate from service parameters and reuses fenced-file checks." -->

   _Leaning:_ A (Put `url` and `token_file` in loophole settings) because it keeps authorization ceilings separate from service parameters and reuses fenced-file checks.

   **Answer:**
   > _(empty, fill in when decided)_

2. 💬 **OQ-HP4: Should documenting the custom host-daemon contract ship as its own independent item?**

   Authors writing custom Go host daemons (such as a dedicated `flapboard broker`) want one complete reference in `yolo config-ref` and `docs/reference/` covering `loophole.toml` keys, the `publishes = "socket"` lifecycle, the `{settings}` JSON payload containing settings and grants, and the `.endpoint` format already documented in [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md). That documentation describes behavior that already exists today and does not depend on [`OQ-HP3`](#OQ-HP3) or on building the HTTP and SSE proxy.

   - **A: Split the host-daemon contract docs into an independent item.** Documentation for custom Go host daemons lands immediately against the existing `publishes = "socket"` and `{settings}` contract, while the built-in HTTP and SSE proxy waits on [`OQ-HP3`](#OQ-HP3).
   - **B: Keep both bundled in one item.** The host-daemon contract docs wait until the built-in HTTP and SSE proxy is ruled and built, so both land together.

   <!-- vantage: question id=OQ-HP4 leaning="A (Split into an independent item) because the custom host-daemon contract already exists and unblocks external daemon authors right away." -->

   _Leaning:_ A (Split into an independent item) because the custom host-daemon contract already exists and unblocks external daemon authors right away.

   **Answer:**
   > _(empty, fill in when decided)_

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-HP1 | Only user-scope config on the host sets `url` and `token_file` (never workspace or pack defaults); allow plain `http://` on host loopback (`127.0.0.1`, `[::1]`, `localhost`) and require `https://` for every non-loopback target (tier 1 structural). | 2026-12-07 | [Upstream target (`url`)](#upstream-target-url) | No |
| OQ-HP2 | User-scope config sets the API ceiling (including optional route and method limits), and workspaces request access within that ceiling; coarse ceilings without a per-route classifier are allowed when disclosed at launch (tier 1 structural). | 2026-12-07 | [Authorization ceiling and workspace requests](#authorization-ceiling-and-workspace-requests) | No |
