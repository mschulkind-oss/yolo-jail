---
title: "Passing bearer tokens to host and remote HTTP APIs without exposing them to the jail"
date: 2026-12-07
status: in-review
stage: DESIGN
next: "Rule OQ-HP1 through OQ-HP4, then split the HTTP/SSE proxy and host-daemon contract docs into build work"
tags: [design, broker, packs, http, loopholes]
summary: "Four open rulings needed before adding a declarative HTTP and SSE credential-injecting proxy loophole alongside standalone host-daemon contract documentation."
---

# Passing bearer tokens to host and remote HTTP APIs without exposing them to the jail

**Status:** 2026-12-07. Nothing built.

> **In short.** A pack whose CLI talks to a local or remote HTTP and Server-Sent Events (SSE) API should not have to write a custom TLS daemon or mount a secret token into the jail just to inject a bearer header. Adding a declarative HTTP and SSE proxy loophole solves that, but it collides with three rules that the existing HTTP pack broker enforces today.

**Why it matters.** Today a tool like `flapboard` either exposes its real bearer token to the jail through a host file mount, opens a raw host port, or writes a bespoke Go daemon to speak `yolo-jail`'s loopback-TLS protocol.

**The shape.** A host-side HTTP and SSE reverse proxy declared in a pack's loophole manifest, paired with a separate documentation update for packs that still write their own custom host daemon.

**Cost.** Relaxing the existing HTTP broker rules for this loophole widens what a user-configured URL can reach (loopback HTTP on the host) and, if allowed without a classifier, lets a jailed agent call any path on that upstream service.

**Start at [Open Questions](#open-questions):** four rulings settle the security boundary and the split before any code is written.

**Needs your ruling:** [`OQ-HP1`](#OQ-HP1), [`OQ-HP2`](#OQ-HP2), [`OQ-HP3`](#OQ-HP3), [`OQ-HP4`](#OQ-HP4).

**Reads with:** [`pack-brokers-http.md`](pack-brokers-http.md) (the accepted HTTP pack-broker design whose origin and classifier rules this request challenges), [`pack-brokers.md`](pack-brokers.md) (shared classifier, grant, and approval rules), [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md) (the existing `.endpoint` wire format and socket-based host-daemon contract).

---

## What exists today

`yolo-jail` already ships the surrounding pieces that an HTTP tool pack needs:

- **Program delivery:** A pack can deliver its CLI binary into the jail from a release or a local dev checkout without bind-mounting host binaries.
- **Loopback-TLS loopholes:** A loophole (a controlled host-to-jail service channel) gives each jail its own `0600` endpoint file and `YOLO_SERVICE_<NAME>_ENDPOINT` environment variable over local TLS.
- **Custom host daemons:** A pack can already run its own host daemon by publishing a Unix socket (`publishes = "socket"`). Core passes both resolved settings and grants in one JSON settings file, and [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md) documents the one-line `.endpoint` format. Core refuses `publishes = "endpoint"` on every manifest it reads.
- **Managed HTTP pack brokers:** Accepted [`pack-brokers-http.md`](pack-brokers-http.md) defines a host-managed HTTP front that holds credentials on the host. It requires every upstream origin to use HTTPS with a DNS hostname, and it requires every request to pass through a pack-declared classifier and an operation grant before dispatch.

## Where the request collides with existing rules

`flapboard` (and similar developer tools) talk to either a local host daemon (such as `http://127.0.0.1:8310`) or a remote hub (such as `https://flapboard.example.ts.net`), stream long-lived SSE (`Content-Type: text/event-stream`) responses, and enforce workspace scope server-side from trusted request headers (`Authorization`, `X-Actor`, `X-Scope-Project`).

| Need | Today in `yolo-jail` | Ruling needed |
| :--- | :--- | :--- |
| Call a local host daemon at `http://127.0.0.1:<port>` | Refused by [`pack-brokers-http.md`](pack-brokers-http.md) (HTTPS with DNS hostnames only) | [`OQ-HP1`](#OQ-HP1) |
| Inject `Authorization`, `X-Actor`, and `X-Scope-Project` without writing a per-endpoint classifier | Refused by [`pack-brokers-http.md`](pack-brokers-http.md) and [`OQ-HTTP1`](pack-brokers-http.md#OQ-HTTP1) (classifier and grant required) | [`OQ-HP2`](#OQ-HP2) |
| Configure `url` and host-only `token_file` in user config | `[allow.<pack>]` holds grant ceilings (`always`, `on_request`, `never`); typed parameters live in loophole settings | [`OQ-HP3`](#OQ-HP3) |
| Document the custom host-daemon contract for Go daemons | Wire format exists in [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md); `yolo config-ref` does not document the `loophole.toml` host-daemon contract end to end | [`OQ-HP4`](#OQ-HP4) |

## What this does not license

Regardless of how [`OQ-HP1`](#OQ-HP1) through [`OQ-HP4`](#OQ-HP4) are ruled, this design keeps four hard boundaries:

1. **No jail-controlled upstream URLs.** The upstream `url` is configured only in user-scope config on the host, never by the workspace or by a pack default.
2. **No private-network or metadata SSRF.** Private LAN ranges, link-local addresses, and cloud metadata IPs remain refused even if loopback HTTP is allowed.
3. **No secret bytes in the jail.** `token_file` is read strictly on the host; the jail never sees the file path or token value, and any spoofed `Authorization` or host-derived identity header from the jail is stripped and overwritten on the host.
4. **No buffered SSE.** When an upstream responds with `text/event-stream`, the proxy flushes chunks immediately and cancels the upstream request when the jail client disconnects.

## Open Questions

1. 💬 **OQ-HP1: May a user point an HTTP loophole at plain HTTP on host loopback (`127.0.0.1` or `[::1]`)?**

   Matt runs `flapboard` locally on his desktop at `http://127.0.0.1:8310` and wants jailed agents to call it through a built-in HTTP loophole. Today [`pack-brokers-http.md`](pack-brokers-http.md) restricts every HTTP broker upstream to HTTPS with a DNS hostname to block Server-Side Request Forgery (SSRF) against host-local services. If that rule stays unchanged, every local host daemon must either terminate TLS behind a DNS name or ship its own custom host daemon. We know of one concrete local daemon today (`flapboard`), with other host-local developer tools expected to follow the same pattern.

   - **A: Allow user-configured loopback HTTP alongside remote HTTPS DNS.** Users can set `url = "http://127.0.0.1:<port>"` or `http://[::1]:<port>` in user-scope config, while every non-loopback origin still requires `https://<dns-host>` and private LAN, link-local, and metadata IPs stay refused. Local daemons work out of the box without TLS boilerplate, at the cost of trusting user-scope config to name a loopback port.
   - **B: Keep HTTPS with DNS hostnames only.** Every HTTP loophole rejects plain HTTP and IP literals. Local services must run behind local TLS and a DNS name, or implement a custom socket-based host daemon instead of using the built-in proxy.

   <!-- vantage: question id=OQ-HP1 leaning="A (Allow user-configured loopback HTTP) because user-scope config already controls host port forwarding, and requiring local TLS blocks the common host-daemon case." -->

   _Leaning:_ A (Allow user-configured loopback HTTP) because user-scope config already controls host port forwarding, and requiring local TLS blocks the common host-daemon case.

   **Answer:**
   > _(empty, fill in when decided)_

2. 💬 **OQ-HP2: May a pack declare a classifier-free HTTP proxy when the upstream service enforces authorization from host-injected headers?**

   Matt writes a `flapboard` pack whose upstream server already authorizes every request from three host-injected headers (`Authorization`, `X-Actor`, and `X-Scope-Project`). Today [`pack-brokers-http.md`](pack-brokers-http.md) and [`OQ-HTTP1`](pack-brokers-http.md#OQ-HTTP1) require every HTTP broker call to pass through a pack-declared request classifier and an operation grant before the host sends it. Requiring a classifier forces pack authors to mirror an upstream API's routes in `yolo-jail` even when the upstream already enforces scope, while dropping the classifier turns the loophole into an authenticated tunnel to every path on `url`.

   - **A: Allow an opt-in classifier-free header-injecting proxy.** A pack can declare a credential-injecting reverse proxy without a request classifier; the host overwrites `Authorization`, `X-Actor`, and `X-Scope-Project` on every request and discloses broad access to that service at launch. Pack authors skip route-mirroring boilerplate, at the cost of relying on the upstream service to enforce per-route rules.
   - **B: Require a request classifier and grant on every built-in HTTP loophole.** Every pack using the built-in HTTP proxy must declare a classifier and grant table, even if the grant is coarse. All HTTP loopholes follow one uniform approval and audit contract, at the cost of extra manifest work for packs whose upstream already authorizes by actor and project.

   <!-- vantage: question id=OQ-HP2 leaning="A (Allow an opt-in classifier-free proxy) when disclosed loudly at launch, because server-side actor and project scoping is common for internal HTTP tools." -->

   _Leaning:_ A (Allow an opt-in classifier-free proxy) when disclosed loudly at launch, because server-side actor and project scoping is common for internal HTTP tools.

   **Answer:**
   > _(empty, fill in when decided)_

3. 💬 **OQ-HP3: Where should a user configure `url` and `token_file` for an HTTP loophole?**

   Matt configures the `flapboard` loophole in his user config and wants to set `url` and `token_file`. The original request sketched both keys under `[allow.<pack>]`, which today holds only grant ceilings (`always`, `on_request`, or `never`). Typed loophole parameters already live in loophole settings, where host-only secret paths automatically enforce fenced-file checks (host-owned, non-symlink, mode `0600`, at most 8 KiB).

   - **A: Put `url` and `token_file` in user-scope loophole settings.** `[allow.<pack>]` stays strictly a grant ceiling, and `token_file` reuses the existing fenced-file validation with no new config semantics. Users configure settings in the same table as every other loophole.
   - **B: Expand `[allow.<pack>]` to accept `url` and `token_file`.** Users put the grant ceiling and connection settings in one table, at the cost of mixing authorization ceilings with service parameters across the config schema.

   <!-- vantage: question id=OQ-HP3 leaning="A (Put url and token_file in loophole settings) because it keeps grant ceilings separate from service parameters and reuses fenced-file checks." -->

   _Leaning:_ A (Put `url` and `token_file` in loophole settings) because it keeps grant ceilings separate from service parameters and reuses fenced-file checks.

   **Answer:**
   > _(empty, fill in when decided)_

4. 💬 **OQ-HP4: Should documenting the custom host-daemon contract ship as its own independent item?**

   Authors writing custom Go host daemons (such as a dedicated `flapboard broker`) want one complete reference in `yolo config-ref` and `docs/reference/` covering `loophole.toml` keys, the `publishes = "socket"` lifecycle, the `{settings}` JSON payload containing settings and grants, and the `.endpoint` format already documented in [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md). That documentation describes behavior that already exists today and does not depend on [`OQ-HP1`](#OQ-HP1) through [`OQ-HP3`](#OQ-HP3).

   - **A: Split the host-daemon contract docs into an independent item.** Documentation for custom Go host daemons lands immediately against the existing `publishes = "socket"` and `{settings}` contract, while the built-in HTTP and SSE proxy waits on [`OQ-HP1`](#OQ-HP1) through [`OQ-HP3`](#OQ-HP3).
   - **B: Keep both bundled in one item.** The host-daemon contract docs wait until the built-in HTTP and SSE proxy is ruled and designed, so both land together.

   <!-- vantage: question id=OQ-HP4 leaning="A (Split into an independent item) because the custom host-daemon contract already exists and unblocks external daemon authors right away." -->

   _Leaning:_ A (Split into an independent item) because the custom host-daemon contract already exists and unblocks external daemon authors right away.

   **Answer:**
   > _(empty, fill in when decided)_
