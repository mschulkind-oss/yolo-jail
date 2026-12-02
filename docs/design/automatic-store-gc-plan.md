---
title: "Automatic store GC — implementation material surfaced during design"
date: 2026-10-28
tags: [storage, retention, implementation-seed]
summary: "Uncompleted companion seed recording only seams surfaced during automatic-store-GC design; not build permission."
status: draft
stage: SKETCH
next: "Complete this implementation plan against the current tree (design accepted 2026-12-02; OQ-GC1–OQ-GC3 settled as designer decisions GC-D2–GC-D4, reversible by the owner)"
depends-on:
  - automatic-store-gc.md#OQ-GC1
  - automatic-store-gc.md#OQ-GC2
  - automatic-store-gc.md#OQ-GC3
---

# Automatic store GC — implementation material surfaced during design

**Status:** 2026-12-02 — seeded during design; not a hand-off, and still a seed until a planner completes it against the tree. [OQ-GC1](automatic-store-gc.md#OQ-GC1)–[OQ-GC3](automatic-store-gc.md#OQ-GC3) are settled as designer decisions ([GC-D2](automatic-store-gc.md#GC-D2)–[GC-D4](automatic-store-gc.md#GC-D4), reversible by the owner). No implementation or tests were authored here.

[The design](automatic-store-gc.md) wins on behavior. A planner completes the map, reuse survey, traps, build order and test plan against the current tree. An implementer must not build from this seed.

## Surfaced seams, not a new tree survey

The audited evidence (at `9049f7dc3`) identified these seams; their presence does not authorize edits:

- The capture receipt reader is split across CLI paths, and the [housekeeping exclusion](../../internal/cli/run/housekeeping.go#L217-L241) names a single reader home as a precondition. Check the then-current reader call sites before proposing factoring.
- [Generic supersession](../../internal/capture/gc.go#L163-L198), [admission/publication](../../internal/cli/programcapture.go#L20-L151), [keyed materialization](../../internal/cli/capturematerialize.go#L153-L171), [patched retirement](../../internal/cli/patchedadvance.go#L3501-L3558) and [handed delivery evidence](../../internal/cli/run/forkhanded.go#L231-L273) all surfaced. A common guarded retirement protocol must cover the production callers, not merely a new helper.
- [Markerless enumeration](../../internal/capture/store.go#L475-L501) is separate from a future recovery journal. Check how retirement state, same-key re-admission and fair cursors can survive interruptions without canonical receipt truncation.
- Existing [embedded lease retirement](../../internal/prune/embeddedtrees.go#L195-L280), [generation reaping with host-helper `procExes`](../../internal/flakebundle/flakebundle.go#L188-L263) and [build workspace known-gone checks](../../internal/cli/forkbuild.go#L95-L214) illustrate distinct family authority, not one reusable universal liveness answer.

## Settled policy inputs and validation stops

- **Scheduling ([GC-D2](automatic-store-gc.md#GC-D2), designer decision):** hourly user-level host scheduling (`launchd` user agent on macOS, `systemd` user timer/service where available on Linux), enabled by yolo with opt-out, alongside producer events and quiet launch housekeeping. Planning must validate platform registration, upgrade, opt-out/uninstall, restart and user-domain availability without privilege widening.
- **Accounting and admission ([GC-D3](automatic-store-gc.md#GC-D3), designer decision):** 8 GiB high / 6 GiB target logical bytes, 1,000 / 750 global complete keys, 30-day unused / 7-day superseded age windows, free-space pressure below `max(2 GiB, min(10 GiB, 5% capacity))` recovering best-effort to `+2 GiB`, and 64 MiB disposable GC metadata target (all unmeasured initial defaults). Complete keys alone exclude staging, pending/deleting payload and metadata; no physical-reclaim quota is promised.
- **Durable pins and migration ([GC-D4](automatic-store-gc.md#GC-D4), designer decision):** lasting exact-key availability after live obligations release requires an explicit durable pin. Planning must check exclusion or namespace isolation of old callers and safe rootless ownership cleanup; neither a version marker nor an attribution grace is a safety proof.

Safety engineering remains a first stop: verify shared reader/publication/retirement ordering, stable lock infrastructure, disk-full journal failure and bounded fair recovery. The planner must ground these contracts or return an unresolved design gap rather than let the implementer invent behavior. The design's [observable acceptance](automatic-store-gc.md#observable-acceptance) is behavioral intent, not a full test plan or passing result. No additional tree survey or implementation map is claimed here.
