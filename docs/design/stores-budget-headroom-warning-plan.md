---
title: "Per-store advisory budgets and low-headroom warnings: implementation plan seed"
date: 2026-12-24
status: draft
stage: DESIGN
depends-on:
  - stores-budget-headroom-warning.md#OQ-SB1
  - stores-budget-headroom-warning.md#OQ-SB2
next: "Expand into a full implementation plan once OQ-SB1 and OQ-SB2 are settled"
tags: [plan, seed, storage, stores, housekeeping]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting stores-budget-headroom-warning.md; not a build hand-off."
vantage:
  status-chip: true
---

# Per-store advisory budgets and low-headroom warnings: implementation plan seed

**Status:** 2026-12-24 — seeded during design; not a hand-off, and incomplete until [`stores-budget-headroom-warning.md`](stores-budget-headroom-warning.md) is accepted.

> **In short.** This seed parks the live-tree seams surfaced while drafting [`stores-budget-headroom-warning.md`](stores-budget-headroom-warning.md). The design document wins on all behavior; a planner completes this file against HEAD once [OQ-SB1](stores-budget-headroom-warning.md#OQ-SB1) and [OQ-SB2](stores-budget-headroom-warning.md#OQ-SB2) are settled.

**Reads with:** [`stores-budget-headroom-warning.md`](stores-budget-headroom-warning.md) (normative design — owns all behavior and open questions).

---

## Surfaced touchpoints (verify against HEAD when expanding)

- **Store inventory, per-row reclaim commands, snapshot writer, rendering, and JSON (`yolo.stores/1`):**
  - [`internal/cli/stores/stores.go`](../../internal/cli/stores/stores.go), [`internal/cli/stores/inventory.go`](../../internal/cli/stores/inventory.go), [`internal/cli/stores/render.go`](../../internal/cli/stores/render.go), [`internal/cli/stores/ledger.go`](../../internal/cli/stores/ledger.go).
  - Add structured `Command` on `Reclaimer` so `cacheStores` (heavy caches in [`internal/prune/cachepurge.go`](../../internal/prune/cachepurge.go), `copilot` on `macos-user`), `stateStores` (self-bounded `broker/`, `stores/`, `model-menus/`, non-prune-wired `tap-programs`, aggregate `cache/`), `onMacosUserContainerPass`, `storeOutputReclaimer`, and `imageStores` (`images.other` with empty command and `podman image rm <image>` note) each emit accurate `owner` and `reclaim_command` (or empty when self-bounded, not run by `yolo prune`, or without a single safe command), and add a test pinning that every `yolo prune` `reclaim_command` corresponds to a reclaimer actually invoked by `yolo prune`.
  - Write `<state>/stores/latest.json` (`yolo.stores.snapshot/1`) atomically inside `record()` (gated on `!NoRecord`) with `device_id`, `aggregate`, `owner`, and `reclaim_command`, leaving `<state>/stores/<key>.samples` untouched.
  - Check whether [`good-citizen-storage-management.md`](good-citizen-storage-management.md) (`yolo stores --workspace` and `yolo durable prune --apply`) has landed before wiring the workspace durable directory's `reclaim_command`.
- **Host-aliased store ownership & reclaim commands:**
  - [`internal/hostcas/hostcas.go`](../../internal/hostcas/hostcas.go) (`hostcas.Store` and `hostcas.Stores` table, including `pants-lmdb-store`, `pnpm-cache`, and `mise-downloads` using `"rm -rf <path>"`).
- **Free-space floor reuse:**
  - [`internal/storegc/policy.go`](../../internal/storegc/policy.go) (`DefaultPolicy().FreeThreshold(capacity)`) and existing `statfs` helper in `internal/storegc` / `internal/storage`.
- **Housekeeping slot, bounded on-trigger probe, and pre-attach notice seam:**
  - [`internal/cli/run/housekeeping.go`](../../internal/cli/run/housekeeping.go) (`withHousekeepingPass`, `HousekeepingSlotBudget`, `capBudgetToSlot`, `housekeepingNote`).
  - When `statfs` reports low headroom and `<state>/stores/latest.json` is missing or > 7 days old, run the ≤ 1.5 s leaf-store probe capped by `capBudgetToSlot` and write only `<state>/build/headroom-warning.json`, disclosing when unattributed/virtual stores (container images, Nix outputs) are excluded from per-filesystem ranking.
  - [`internal/cli/run/offer.go`](../../internal/cli/run/offer.go) (`maybeOfferReclaim`, `RecordOfferMeasurement` / `LastOfferMeasurement` pattern under `paths.BuildDir()`).
  - Blocked on [OQ-SB2](stores-budget-headroom-warning.md#OQ-SB2) — determines whether a pre-attach `stderr` warning reader is added beside `maybeOfferReclaim` or whether the slot only writes `housekeeping.log` and the persisted snapshot.
- **User-scope config parsing:**
  - `internal/config/` (check how `cache_relocations` and `mise_store` enforce user-scope-only loading and `yolo config set --user` validation).
  - Blocked on [OQ-SB1](stores-budget-headroom-warning.md#OQ-SB1) — determines whether `[stores]` (`headroom_floor`, `[stores.budgets]`) is added to user-scope config and [`disk-footprint.md`](../reference/disk-footprint.md) ([`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way)) is amended.
