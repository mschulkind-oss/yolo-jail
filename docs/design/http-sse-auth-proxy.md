---
title: "Passing bearer tokens to host and remote HTTP APIs without exposing them to the jail"
date: 2026-12-07
status: accepted
stage: BUILT
next: "Graduate to docs/reference/ when the HTTP/SSE auth-proxy surface is folded into the standing reference docs."
tags: [design, broker, packs, http, loopholes]
summary: "Built architecture for a declarative HTTP and SSE credential-injecting proxy loophole (OQ-HP1 through OQ-HP4), bundled with custom host-daemon contract documentation."
---

# Passing bearer tokens to host and remote HTTP APIs without exposing them to the jail

**Status:** BUILT, 2026-12-07. All rulings ([`OQ-HP1`](#decision-ledger) through [`OQ-HP4`](#decision-ledger)) are built and verified end-to-end (see [http-sse-auth-proxy-plan.md](http-sse-auth-proxy-plan.md)).

> **In short.** A pack whose CLI talks to a local or remote HTTP and Server-Sent Events (SSE) API should not have to write a custom TLS daemon or mount a secret token into the jail just to inject a bearer header. User-scope config on the host owns the upstream target, secret path, and route/method ceiling under `[allow.<pack>]`, while workspaces request access within that ceiling.

**Why it matters.** Today a tool like `flapboard` either exposes its real bearer token to the jail through a host file mount, opens a raw host port, or writes a bespoke Go daemon to speak `yolo-jail`'s loopback-TLS protocol.

**The shape.** A host-side HTTP and SSE reverse proxy declared in a pack's loophole manifest, shipped together with complete `yolo config-ref` and `docs/reference/` documentation for custom socket-based host daemons.

**Cost.** Allowing user-configured loopback HTTP and optional coarse ceilings widens what a single loophole can reach compared to the SaaS-only `call_broker.http` rules, so the launch stream discloses broad service access loudly.

**Start at [Trust model and proposed shape](#trust-model-and-proposed-shape):** the full settled design is there.

**Needs your ruling:** None.

**Reads with:** [`pack-brokers-http.md`](pack-brokers-http.md) (the SaaS-oriented HTTP pack-broker design), [`pack-brokers.md`](pack-brokers.md) (shared classifier, grant, and approval rules), [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md) (the existing `.endpoint` wire format and socket-based host-daemon contract).

---

## What exists today

`yolo-jail` already ships the surrounding pieces that an HTTP tool pack needs:

- **Program delivery:** A pack can deliver its CLI binary into the jail from a release or a local dev checkout without bind-mounting host binaries.
- **Loopback-TLS loopholes:** A loophole (a controlled host-to-jail service channel) gives each jail its own `0600` endpoint file and `YOLO_SERVICE_<NAME>_ENDPOINT` environment variable over local TLS.
- **Custom host daemons:** A pack can already run its own host daemon by publishing a Unix socket (`publishes = "socket"`). Core passes both resolved settings and grants in one JSON settings file, and [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md) documents the one-line `.endpoint` format. Core refuses `publishes = "endpoint"` on every manifest it reads.
- **Existing user config layout:** Loophole settings already live alongside grant ceilings in user-scope config under `[allow.<pack>]` (for example, `yolo config set allow.aws-auth.profile my-sso-profile`). Each pack gets its own `[allow.<pack>]` table, so configuring two HTTP loopholes (such as `flapboard` and `linear`) puts each service's ceiling, `url`, and `token_file` in its own `[allow.<pack>]` block.
- **SaaS HTTP pack brokers:** Accepted [`pack-brokers-http.md`](pack-brokers-http.md) defines a host-managed HTTP front for remote SaaS APIs where `call_broker.http.origin` requires `https://` with a dotted DNS hostname and a pack-declared request classifier.

## Trust model and proposed shape

The design separates three actors and enforces one rule for each:

1. **The jailed agent** cannot read the real bearer token, cannot spoof host-derived identity or scope headers, and cannot choose or redirect the upstream destination.
2. **A workspace config** (`.yolo.toml` in a cloned repo) cannot choose the proxy target (`url`) or `token_file`. It can only request access within the ceiling that user-scope config grants.
3. **User-scope config on the host** owns the upstream `url`, `token_file`, and authorization ceiling under `[allow.<pack>]`.

### User-scope config layout (`[allow.<pack>]`)

All settings and ceilings for one HTTP loophole pack live together under `[allow.<pack>]` in user-scope config, matching existing loophole packs (such as `aws-auth` and `host-processes`). Having two HTTP loopholes simply means two pack tables (`[allow.flapboard]` and `[allow.linear]`), editable with `yolo config set`:

```toml
[allow.flapboard]
url = "http://127.0.0.1:8310"
token_file = "~/.config/flapboard/token"
on_request = ["*"]

[allow.linear]
url = "https://api.linear.app"
token_file = "~/.config/linear/token"
```

- Only user-scope config on the host may set `url` and `token_file`. A pack manifest declares that it accepts them; a workspace config never supplies them.
- `token_file` enforces the existing fenced-file rules: host-owned, non-symlink regular file, mode `0600`, at most 8 KiB, read strictly on the host.
- Plain `http://` is allowed only for host loopback (`127.0.0.1`, `[::1]`, or `localhost`). Every non-loopback `url` must use `https://` so bearer tokens never leave the host in cleartext.
- Redirects are disabled so the proxy never follows an upstream response to a second host.

### Authorization ceiling and workspace requests

- User-scope config sets the ceiling for the API, including optional allowed routes and HTTP methods.
- A workspace requests access within that ceiling. If the user ceiling allows all routes and methods on the upstream (for example, when the upstream itself enforces workspace scope from host-injected headers like `flapboard` does), no per-route classifier is required and the launch stream discloses broad access to that service. If the user narrows the ceiling to specific routes or methods, the host proxy enforces that ceiling before forwarding.

### Host-side header injection and SSE streaming

- `token_file` is read strictly on the host; its path and bytes never enter the jail.
- On every forwarded request, the host strips any jail-supplied `Authorization` or configured identity/scope headers and injects `Authorization: Bearer <token>` plus any configured workspace-derived or grant-derived headers (such as `X-Actor` and `X-Scope-Project`).
- When an upstream responds with `Content-Type: text/event-stream`, the proxy flushes chunks without response buffering and cancels the upstream request when the jail client disconnects.

### Bundled custom host-daemon contract documentation

This work also ships complete documentation in `yolo config-ref` and `docs/reference/` for packs that implement a custom host daemon directly: `loophole.toml` keys (`host_daemon`, `[[grants]]`, settings schema), the `publishes = "socket"` lifecycle, the `{settings}` JSON payload carrying resolved settings and grants, and cross-links to the `.endpoint` wire format in [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-HP1 | Only user-scope config on the host sets `url` and `token_file` (never workspace or pack defaults); allow plain `http://` on host loopback (`127.0.0.1`, `[::1]`, `localhost`) and require `https://` for every non-loopback target (tier 1 structural). | 2026-12-07 | [User-scope config layout (`[allow.<pack>]`)](#user-scope-config-layout-allowpack) | Yes |
| OQ-HP2 | User-scope config sets the API ceiling (including optional route and method limits), and workspaces request access within that ceiling; coarse ceilings without a per-route classifier are allowed when disclosed at launch (tier 1 structural). | 2026-12-07 | [Authorization ceiling and workspace requests](#authorization-ceiling-and-workspace-requests) | Yes |
| OQ-HP3 | Keep `url` and `token_file` together with grant and route ceilings under `[allow.<pack>]` as declared loophole settings (matching existing packs like `aws-auth`, with one `[allow.<pack>]` table per HTTP loophole pack and fenced-file validation on `token_file`; tier 1 structural). | 2026-12-07 | [User-scope config layout (`[allow.<pack>]`)](#user-scope-config-layout-allowpack) | Yes |
| OQ-HP4 | Keep custom host-daemon contract documentation (`publishes = "socket"`, `{settings}`, `.endpoint`) bundled with the HTTP and SSE auth-proxy work rather than splitting it into a separate item (tier 1 structural). | 2026-12-07 | [Bundled custom host-daemon contract documentation](#bundled-custom-host-daemon-contract-documentation) | Yes |
