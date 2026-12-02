---
title: "Pack-declared file diagnostics — implementation seed"
date: 2026-09-18
status: draft
tags: [sketch, packs, diagnostics, check, plan]
summary: "Implementation seed for pack-declared traps and bypassed file diagnostics in yolo check."
vantage:
  status-chip: true
stage: SKETCH
next: "Nothing to build from here until the design's three questions are ruled; retire this seed if agent-directory-map.md absorbs traps"
depends-on:
  - pack-declared-file-diagnostics.md
  - pack-declared-file-diagnostics.md#oq-1
  - pack-declared-file-diagnostics.md#oq-2
  - pack-declared-file-diagnostics.md#oq-3
---

# Pack-declared file diagnostics — implementation seed

**Status:** 2026-12-02 — seeded during design; not a hand-off, and incomplete until [`pack-declared-file-diagnostics.md`](pack-declared-file-diagnostics.md) is accepted. Nothing is built.

> **Precedence:** [`pack-declared-file-diagnostics.md`](pack-declared-file-diagnostics.md) leads on all behavioral
> and architectural decisions. A planner completes this seed against the tree only once the design is accepted
> (with zero open questions) and not superseded by [`agent-directory-map.md`](agent-directory-map.md).

## 1. Surfaced Starting Points

| File | Note Surfaced During Design |
| :--- | :--- |
| [`internal/packdecl/kinds.go`](../../internal/packdecl/kinds.go), [`internal/packdecl/contributes.go`](../../internal/packdecl/contributes.go) | Add `traps` to the `footprints` table `KnownKinds()` derives from, add its fields to `Contribution`, and validate path/condition/level/summary/remedy in `Validate`. Blocked on [`OQ-1`](pack-declared-file-diagnostics.md#oq-1) and [`OQ-3`](pack-declared-file-diagnostics.md#oq-3). |
| [`internal/packload/packload.go`](../../internal/packload/packload.go) | Collect `traps` contributions across selected packs in deterministic selection order. Blocked on [`OQ-1`](pack-declared-file-diagnostics.md#oq-1). |
| [`internal/cli/check/section_hostretiredfiles.go`](../../internal/cli/check/section_hostretiredfiles.go) | Closest existing observe-only host-home check pattern (`o.inJail()` guard, `o.selectedPacksKnown`, `paths.Home()`, `os.Lstat`, deduplication, actionable next steps); reuse its shape for a new `section_traps.go` in `internal/cli/check/`. Blocked on [`OQ-2`](pack-declared-file-diagnostics.md#oq-2). |
| [`packs/pi/pack.toml`](../../packs/pi/pack.toml) | Declare initial `[[traps]]` entry for `~/.pi/agent/APPEND_SYSTEM.md` pointing to `[[briefing]]` (`to = "pi/briefing"`) or host `~/.pi/agent/AGENTS.md`. |

## 2. Blockers and Decisions

- Blocked on [`OQ-AM8`](agent-directory-map.md#OQ-AM8) (if [`agent-directory-map.md`](agent-directory-map.md) absorbs traps, retire this seed).
- Blocked on owner rulings for [`OQ-1`](pack-declared-file-diagnostics.md#oq-1), [`OQ-2`](pack-declared-file-diagnostics.md#oq-2), and [`OQ-3`](pack-declared-file-diagnostics.md#oq-3).
