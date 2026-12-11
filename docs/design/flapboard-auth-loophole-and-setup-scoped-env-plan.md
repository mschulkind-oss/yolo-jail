---
title: "Flapboard auth-injecting loophole and setup-scoped env — implementation plan seed"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Wait on OQ-SSE1 and OQ-SSE2 in flapboard-auth-loophole-and-setup-scoped-env.md, then expand this seed against the live tree"
depends-on:
  - flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE1
  - flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE2
tags: [plan-seed, env, setups, config, loopholes]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting flapboard-auth-loophole-and-setup-scoped-env.md; not a build hand-off until OQ-SSE1 and OQ-SSE2 are ruled."
vantage:
  status-chip: true
---

# Flapboard auth-injecting loophole and setup-scoped env — implementation plan seed

**Status:** 2026-12-11 — seeded during design; not a hand-off, and incomplete until [`flapboard-auth-loophole-and-setup-scoped-env.md`](flapboard-auth-loophole-and-setup-scoped-env.md) is accepted.

> **Precedence rule.** [`flapboard-auth-loophole-and-setup-scoped-env.md`](flapboard-auth-loophole-and-setup-scoped-env.md) wins on all behavior and trust-boundary decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-SSE1](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE1) and [OQ-SSE2](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE2) are ruled:

1. **Part 1 — Already shipped (no core work):**
   - Declarative `[http_proxy]` is already built in `internal/httpauthproxy/` and `internal/loopholedecl/httpproxy.go`, documented in [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack). Pack-free user-config `[http_proxy.<name>]` is tracked separately in [`pack-free-http-proxy.md`](pack-free-http-proxy.md).
2. **Setup model and config schema / validation:**
   - `internal/setup/setup.go` (`Setup`, `Confinement`, `Kind`, `KindJail`, `KindGuest`, `KindHost`) — single source of truth for container vs non-container matching ([`SSE-D3`](flapboard-auth-loophole-and-setup-scoped-env.md#SSE-D3)).
   - `internal/config/readablevalidate.go`, `internal/config/envsets.go` (`ResolveEnv`, `HydratedEnv`), and `internal/config/envlowering.go` — blocked on [OQ-SSE1](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE1) for exact subtable schema, target-name validation, and specificity ordering.
   - `internal/config/envprivateredact.go` (`RedactPrivateEnvValues`, `RedactPrivateEnvAt`) — extend private-env redaction to scoped `.secrets.set` tables ([`SSE-D4`](flapboard-auth-loophole-and-setup-scoped-env.md#SSE-D4)).
3. **Inherited config filtering ([`SE-D16`](../reference/providers.md#SE-D16)):**
   - `internal/config/inherit.go` (`readableInheritCensus["env"]`, `filterReadableInheritRoot` case `"env"`) — keep `InheritPreflight` excluding `env` whole and update `InheritNested` to copy only public fields (`sources`, `files`, `set`, `unset`) of scoped `[env]` blocks while dropping every `.secrets` subtable whole ([`SSE-D4`](flapboard-auth-loophole-and-setup-scoped-env.md#SSE-D4), [`SE-D16`](../reference/providers.md#SE-D16)).
4. **Launch, host, and check call sites:**
   - `internal/cli/host.go` (`composeHostVarsWith`, `hostScopedEnvSources`) — pass the host setup into setup-aware env resolution so container-only `[env]` blocks never leak into `host-self`.
   - `internal/cli/run/profilechannel.go` — pass the active launch `setup.Setup` into setup-aware env resolution.
   - `internal/cli/check/` (`packs.go`, `entrypoint.go`, `envoverrides.go`) and `yolo config why` — pass the active setup and attribute scoped keys to their exact TOML table path.
5. **Pack `[[env]]` gating (conditional on [OQ-SSE2](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE2)):**
   - Blocked on [OQ-SSE2](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE2): if Option B is chosen, check `internal/packdecl/contributes.go` and `envFold` in `internal/packload/packload.go` alongside `jail_only`.
