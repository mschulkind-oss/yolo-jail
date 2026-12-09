---
title: "Pack-free, workspace-scoped HTTP auth proxies — implementation plan seed"
date: 2026-12-09
status: draft
stage: DESIGN
next: "Wait on OQ-PFHP1 and OQ-PFHP2 in pack-free-http-proxy.md, then expand this seed against the live tree"
depends-on:
  - pack-free-http-proxy.md#OQ-PFHP1
  - pack-free-http-proxy.md#OQ-PFHP2
tags: [plan-seed, loopholes, http-proxy, config]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting pack-free-http-proxy.md; not a build hand-off until OQ-PFHP1 and OQ-PFHP2 are ruled."
vantage:
  status-chip: true
---

# Pack-free, workspace-scoped HTTP auth proxies — implementation plan seed

**Status:** 2026-12-09 — seeded during design; not a hand-off, and incomplete until [`pack-free-http-proxy.md`](pack-free-http-proxy.md) is accepted.

> **Precedence rule.** [`pack-free-http-proxy.md`](pack-free-http-proxy.md) wins on all behavior and trust-boundary decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-PFHP1](pack-free-http-proxy.md#OQ-PFHP1) and [OQ-PFHP2](pack-free-http-proxy.md#OQ-PFHP2) are ruled:

1. **Reusable HTTP/SSE auth proxy core (no new proxy implementation needed):**
   - `internal/httpauthproxy/` (`validate.go`, `fencedfile.go`, `daemon.go`, `proxy.go`, `sse.go`, `adapter.go`) — already implements `ValidateUpstreamURL`, `ValidateTokenFilePath`, `ValidateRoutePatterns`, `ValidateHTTPMethods`, `RoutesWithinCeiling`, `MethodsWithinCeiling`, `Main`, and `JailMain`.
   - `internal/loopholedecl/httpproxy.go` — `HTTPProxy`, `HTTPProxyInjectHeader`, `ListenAddressProblem`, and header-name validation.
2. **Config schema, scope isolation, and validation:**
   - `internal/config/schema.go` (`ReadableSchemaKeys`), `internal/config/workspacescope.go` (user-only key refusal), and `internal/config/inherit.go` (exclude `http_proxy` from inherited jail config, alongside `workspace_sets` and `resource_groups`).
   - `internal/config/validate_httpproxy.go` — existing pack `[http_proxy]` URL/token/ceiling validation.
   - `internal/config/workspacesets.go` and `internal/config/resourcegroups.go` — existing canonical host workspace path matching helpers to reuse for `workspaces = [...]`.
   - Blocked on [OQ-PFHP1](pack-free-http-proxy.md#OQ-PFHP1) and [OQ-PFHP2](pack-free-http-proxy.md#OQ-PFHP2) — exact config table shape, `[requests.*]` parsing, and config-change gate integration (`internal/config/loopholegrants.go`, `internal/config/loopholegrantgate.go`, `internal/config/readableallow.go`).
3. **Loophole synthesis and launch runtime:**
   - `internal/loopholes/runtime.go` — `CoreHTTPAuthProxyHostDaemon()`, `manifestHostDaemonSpecs` (note: currently skips `m.FromConfig()`; pack-free core HTTP proxies must be admitted explicitly without admitting legacy arbitrary-command config loopholes), and `jailDaemonSpecs` (note: check both container `yolo-jaild http-auth-proxy` and host/non-VM `http-auth-proxy-adapter`).
   - `internal/cli/run/loopholesettings.go` — private `0600` host-only snapshot publication (`publishLoopholeSettings`) and non-suppressible launch disclosure (`discloseHTTPProxySettings`).
   - `internal/cli/run/loopholesruntime.go` — host daemon startup (`lp.HTTPProxy != nil`), workspace/actor flag forwarding, and optional `env` export of `http://<listen>` into granted jails only ([`PFHP-D6`](pack-free-http-proxy.md#PFHP-D6)).
4. **CLI introspection and reference docs:**
   - `yolo config check`, `yolo check`, `yolo loopholes status`, `yolo config-ref` (check `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` and `TestConfigRefDocumentsCustomHostDaemonAndHTTPProxy`).
   - Check whether `docs/reference/loophole-system.md` and `docs/reference/config/user-config.md` need updates upon build completion.
