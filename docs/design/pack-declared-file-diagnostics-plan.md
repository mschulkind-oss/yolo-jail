---
title: "Pack-declared file diagnostics — implementation seed"
date: 2026-09-18
status: deprecated
tags: [sketch, packs, diagnostics, check, plan]
summary: "SUPERSEDED 2026-12-02 alongside pack-declared-file-diagnostics.md by agent-directory-map.md (AM-D28 / OQ-AM8)."
vantage:
  status-chip: true
stage: SUPERSEDED
next: "Nothing: superseded alongside pack-declared-file-diagnostics.md by agent-directory-map.md (AM-D28)"
depends-on:
  - ../reference/agent-directory-map.md#AM-D28
  - ../reference/agent-directory-map.md#OQ-AM8
---

# Pack-declared file diagnostics — implementation seed

**Status:** 2026-12-02 — **superseded** alongside
the design it seeded (deleted) by
[`agent-directory-map.md`](../reference/agent-directory-map.md) ([`AM-D28`](../reference/agent-directory-map.md#AM-D28),
designer decision reversible by the owner). Nothing is built.

> **Precedence:** [`agent-directory-map.md`](../reference/agent-directory-map.md) (`AM-D28`) carries the decisions; the design this seed was written against is deleted as superseded. Do not plan from this seed.

## 1. Surfaced Starting Points

| File | Note Surfaced During Design |
| :--- | :--- |
| [`internal/packdecl/kinds.go`](../../internal/packdecl/kinds.go), [`internal/packdecl/contributes.go`](../../internal/packdecl/contributes.go) | Add `traps` to the `footprints` table `KnownKinds()` derives from, add its fields to `Contribution`, and validate path/condition/level/summary/remedy in `Validate`. Blocked on [`OQ-1`](../reference/agent-directory-map.md#OQ-AM8) and [`OQ-3`](../reference/agent-directory-map.md#OQ-AM8). |
| [`internal/packload/packload.go`](../../internal/packload/packload.go) | Collect `traps` contributions across selected packs in deterministic selection order. Blocked on [`OQ-1`](../reference/agent-directory-map.md#OQ-AM8). |
| [`internal/cli/check/section_hostretiredfiles.go`](../../internal/cli/check/section_hostretiredfiles.go) | Closest existing observe-only host-home check pattern (`o.inJail()` guard, `o.selectedPacksKnown`, `paths.Home()`, `os.Lstat`, deduplication, actionable next steps); reuse its shape for a new `section_traps.go` in `internal/cli/check/`. Blocked on [`OQ-2`](../reference/agent-directory-map.md#OQ-AM8). |
| [`packs/pi/pack.toml`](../../packs/pi/pack.toml) | Declare initial `[[traps]]` entry for `~/.pi/agent/APPEND_SYSTEM.md` pointing to `[[briefing]]` (`to = "pi/briefing"`) or host `~/.pi/agent/AGENTS.md`. |

## 2. Blockers and Decisions

- Closed 2026-12-02: [`OQ-1`](../reference/agent-directory-map.md#OQ-AM8), [`OQ-2`](../reference/agent-directory-map.md#OQ-AM8), and [`OQ-3`](../reference/agent-directory-map.md#OQ-AM8) closed into [`agent-directory-map.md#AM-D28`](../reference/agent-directory-map.md#AM-D28) (designer decision, reversible by the owner).
