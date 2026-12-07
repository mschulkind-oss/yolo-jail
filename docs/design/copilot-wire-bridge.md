---
title: "Brokered GitHub Copilot auth through a host daemon and wire-bridge"
date: 2026-12-07
status: draft
stage: SKETCH
next: "Expand into a full DESIGN doc with open questions for Vantage review"
tags: [design, auth, copilot, wire-bridge, broker]
summary: "Keep the long-lived GitHub Copilot OAuth token strictly on the host in a copilot-auth loophole daemon and route jail and host agents (starting with pi) through wire-bridge instead of sharing a jail-writable auth.json."
---

# Brokered GitHub Copilot auth through a host daemon and wire-bridge

**Status:** 2026-12-07. Sketch only; nothing built. Queued in `v0.22` right behind [`http-sse-auth-proxy.md`](http-sse-auth-proxy.md).

> **In short.** Today `pi` keeps its GitHub Copilot OAuth token in a jail-writable `auth.json` shared across jails, which creates both a jail-to-host trust crossing when `host_shared_credentials = true` and concurrent refresh races between jails and `yolo host`. Keeping the long-lived GitHub OAuth token in a host-side `copilot-auth` daemon and routing Copilot model requests through `wire-bridge` eliminates both problems.

**Why it matters.** Using `pi` with `github-copilot` on both jails and `yolo host` should work out of the box with one host-owned login, without giving jails write access to the host's canonical credentials file or racing OAuth token refreshes.

**The shape.** Two cooperating pieces built on existing `yolo-jail` primitives:

1. **Host-side `copilot-auth` loophole daemon** (following the same pattern as `packs/openai-auth` and `packs/aws-auth`): owns the long-lived GitHub OAuth token in a host-only store that no jail mounts, exchanges it on the host for short-lived Copilot API tokens (`/copilot_internal/v2/token`), and serializes refreshes under a single host writer.
2. **`wire-bridge` route for `github-copilot`:** `wire-bridge` (the in-jail service daemon) exposes a `github-copilot` route that agents (starting with `pi`, via its `models.json` `baseUrl` and `YOLO_SERVICE_WIRE_BRIDGE_TOKEN`) call instead of holding a GitHub OAuth token in `auth.json`. `wire-bridge` forwards requests upstream using the host-managed Copilot credentials from the `copilot-auth` loophole so the jail never sees the long-lived GitHub token.

**Reads with:** [`../reference/wire-bridge.md`](../reference/wire-bridge.md) (the in-jail `wire-bridge` daemon and `pi` via-route wiring), [`../reference/agent-credentials.md`](../reference/agent-credentials.md) (host credential brokers, `openai-auth`, `claude-oauth-broker`, and `host_shared_credentials`), [`wire-bridge-gateway.md`](wire-bridge-gateway.md) (ongoing `wire-bridge` gateway work).

## Scope for the full design

The full `DESIGN` pass should settle:

- **Host token storage and login flow:** Where the host-only GitHub OAuth token lives (and how initial login / `yolo host` login populates or adopts an existing Copilot login without breaking bare `pi`).
- **Token-mint vs host-proxy split:** Whether the host `copilot-auth` daemon serves short-lived (~30 min) Copilot API tokens to `wire-bridge` over loopback-TLS (like `aws-auth` / `openai-auth`) or terminates the Copilot HTTPS call on the host itself (so even the short-lived bearer token never enters the jail).
- **Agent and `yolo host` parity:** How `packs/pi/derive.lua` (and any other `github-copilot`-capable agent packs such as `opencode` or `oh-omp`) route `github-copilot` through `wire-bridge` in jails and on `yolo host`, and what happens to `packs/copilot-auth` and `host_shared_credentials`.
- **Fallback and migration:** Clean coexistence with existing `.pi-shared-credentials/auth.json` logins so current sessions do not break silently.
