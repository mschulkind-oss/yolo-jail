---
title: "Zero-restart live operation: implementation plan seed"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Wait on OQ-ZRL1, OQ-ZRL2, and OQ-ZRL3 in zero-restart-live-operation.md, then expand this seed against the live tree"
depends-on:
  - zero-restart-live-operation.md#OQ-ZRL1
  - zero-restart-live-operation.md#OQ-ZRL2
  - zero-restart-live-operation.md#OQ-ZRL3
tags: [plan-seed, live-apply, brokers, changetiming, zero-restart]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting zero-restart-live-operation.md; not a build hand-off until OQ-ZRL1 through OQ-ZRL3 are ruled."
vantage:
  status-chip: true
---

# Zero-restart live operation: implementation plan seed

**Status:** 2026-12-11. Seeded during design; not a hand-off, and incomplete until [`zero-restart-live-operation.md`](zero-restart-live-operation.md) is accepted.

> **Precedence rule.** [`zero-restart-live-operation.md`](zero-restart-live-operation.md) wins on all behavior decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-ZRL1](zero-restart-live-operation.md#OQ-ZRL1), [OQ-ZRL2](zero-restart-live-operation.md#OQ-ZRL2), and [OQ-ZRL3](zero-restart-live-operation.md#OQ-ZRL3) are ruled:

1. **`changetiming.go` audit and capability reporting ([`ZRL-D1`](zero-restart-live-operation.md#ZRL-D1), [`ZRL-D5`](zero-restart-live-operation.md#ZRL-D5)):**
   - `internal/changetiming/changetiming.go`: classify every key explicitly (`agents_md_extra`, `repo_instructions`, `briefing_provenance`, `perf_logging`, `loopholes`, `artifacts`, etc.) and expose per-setup live vs. restart-only reasons in `yolo config drift --json`.
2. **Pre-wired loopback doorway and on-demand host broker startup ([`ZRL-D2`](zero-restart-live-operation.md#ZRL-D2), [`ZRL-D3`](zero-restart-live-operation.md#ZRL-D3), blocked on [OQ-ZRL1](zero-restart-live-operation.md#OQ-ZRL1)):**
   - `internal/cli/run/packloopholes.go` and `internal/cli/run/assemble_parts.go`: provision the zero-authority loopback CA and read-only endpoint mount directory at launch.
   - `internal/cli/run/liveapply.go` and `internal/cli/run/liveapplyplan.go`: start newly enabled host brokers on demand under the launch lock and write endpoint metadata atomically.
3. **Existing accepted live slices and doorbell request ([`ZRL-D7`](zero-restart-live-operation.md#ZRL-D7), blocked on [OQ-ZRL2](zero-restart-live-operation.md#OQ-ZRL2)):**
   - Implement [`attach-daemon-activation.md`](attach-daemon-activation.md) (`AD-D1`..`AD-D7`) for live profile-served in-jail daemons.
   - Implement `LA-D7` effective-config briefing re-render in `internal/cli/run/`.
   - Wire `yolo request apply` into `internal/approvalqueue/` / `internal/brokerstore/` if [OQ-ZRL2](zero-restart-live-operation.md#OQ-ZRL2) approves Option A.
