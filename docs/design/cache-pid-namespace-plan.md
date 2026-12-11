---
title: "Shared /home/agent/.cache across separate container PID namespaces — implementation plan seed"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Wait on OQ-CPN1 in cache-pid-namespace.md, then expand this seed against the live tree"
depends-on:
  - cache-pid-namespace.md#OQ-CPN1
tags: [plan-seed, storage, cache, podman, pid-namespace]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting cache-pid-namespace.md; not a build hand-off until OQ-CPN1 is ruled."
vantage:
  status-chip: true
---

# Shared `/home/agent/.cache` across separate container PID namespaces — implementation plan seed

**Status:** 2026-12-11 — seeded during design; not a hand-off, and incomplete until [`cache-pid-namespace.md`](cache-pid-namespace.md) is accepted.

> **Precedence rule.** [`cache-pid-namespace.md`](cache-pid-namespace.md) wins on all behavior decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-CPN1](cache-pid-namespace.md#OQ-CPN1) is ruled:

1. **In-jail persistence briefing and reference/user docs ([`CPN-D2`](cache-pid-namespace.md#CPN-D2)):**
   - `internal/jailcontent/persistencesection.go` (`persistenceSection`) and `internal/jailcontent/persistencesection_test.go` — add concise note under machine-shared cache guidance warning that containers run in separate PID namespaces, so `kill -0 <pid>` lock/temp cleanup under `~/.cache` is unsafe (use per-container `/tmp` or `/run`, or `flock`/`fcntl` advisory locks).
   - [`docs/reference/jail-home.md`](../reference/jail-home.md#sharing-semantics) — note the cross-PID-namespace constraint beside the `~/.cache` sharing scope.
   - [`docs/reference/disk-footprint.md`](../reference/disk-footprint.md) — expand the existing `hostcas` PID-namespace note so it covers ordinary shared `~/.cache` as well as `hostcas` aliases.
   - [`userguide/reference/settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) — mirror the namespace-safe lock/temp note for Podman users.
2. **Container `/home/agent/.cache` mount selection (depends on [OQ-CPN1](cache-pid-namespace.md#OQ-CPN1)):**
   - Blocked on [OQ-CPN1](cache-pid-namespace.md#OQ-CPN1) — if Option A is chosen, coordinate with [`docs/design/cache-isolation-plan.md`](cache-isolation-plan.md) (slices S1–S5) and promote its roadmap priority; if Option B is chosen, no container mount changes are needed; if Option C is chosen, amend [`docs/design/cache-isolation.md`](cache-isolation.md) (`CI-D9`) and map per-launch backing lifecycle in `internal/cli/run/run.go` and `internal/cli/run/assemble_parts.go`.
3. **Yolo's own in-jail `~/.cache` writers ([`CPN-D3`](cache-pid-namespace.md#CPN-D3)):**
   - Re-verify `internal/entrypoint/programcaptures.go` and package-manager stamp writers under `~/.cache` remain free of `kill -0 <pid>` cleanup.
