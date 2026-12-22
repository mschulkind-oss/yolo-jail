---
title: "Good-citizen storage management — implementation plan seed"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Wait on OQ-GSM1, OQ-GSM2, and OQ-GSM3 in good-citizen-storage-management.md, then expand this seed against the live tree"
depends-on:
  - good-citizen-storage-management.md#OQ-GSM1
  - good-citizen-storage-management.md#OQ-GSM2
  - good-citizen-storage-management.md#OQ-GSM3
tags: [plan-seed, storage, goldfish, prune, per-side-paths, durable]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting good-citizen-storage-management.md; not a build hand-off until OQ-GSM1 through OQ-GSM3 are ruled."
vantage:
  status-chip: true
---

# Good-citizen storage management — implementation plan seed

**Status:** 2026-12-11 — seeded during design; not a hand-off, and incomplete until [`good-citizen-storage-management.md`](good-citizen-storage-management.md) is accepted.

> **Precedence rule.** [`good-citizen-storage-management.md`](good-citizen-storage-management.md) wins on all behavior decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-GSM1](good-citizen-storage-management.md#OQ-GSM1), [OQ-GSM2](good-citizen-storage-management.md#OQ-GSM2), and [OQ-GSM3](good-citizen-storage-management.md#OQ-GSM3) are ruled:

1. **User-scope storage tiering ([`GSM-D1`](good-citizen-storage-management.md#GSM-D1)–[`GSM-D3`](good-citizen-storage-management.md#GSM-D3), blocked on [OQ-GSM1](good-citizen-storage-management.md#OQ-GSM1)):**
   - `internal/paths/paths.go` (`GlobalStorage`, `GlobalStorageUnder`, `GlobalCache`, `WorkspaceStateDir`), `internal/paths/setupstate.go`, `internal/paths/unifiedhome.go`.
   - `internal/config/relocations.go`, `internal/config/validate.go`, `internal/config/config.go` — mirror user-scope-only loading and parent-existence validation used by `cache_relocations`. Note: [`shared-data-artifacts-plan.md`](shared-data-artifacts-plan.md) (`t2`) introduces the user-scope `[storage]` table first with `artifacts_fast_root` and `artifacts_cold_root`; extend that `[storage]` table with `cache_root`, `state_root`, and `workspace_rebuildable_root`.
   - `internal/cli/run/assemble_parts.go`, `internal/cli/run/mounts.go`, `internal/storage/ensure.go`, and `internal/macosuser/` — ensure container and non-VM mount/link builders consume resolved tier roots.
   - Check `internal/render/configkeys.go`, `internal/cli/config_ref.txt`, and `internal/cli/run/posturelock_test.go` for any new config keys.
2. **Zero-side-effect `yolo paths` and fast workspace/shadow visibility ([`GSM-D4`](good-citizen-storage-management.md#GSM-D4), [`GSM-D5`](good-citizen-storage-management.md#GSM-D5)):**
   - `internal/cli/` (command registry, `help.go`, `subhelp.go`) — register `yolo paths` (`--json` / `--format json`) with zero side effects and `clitest.AssertZeroSideEffects` coverage (`goldfish check --level 2 --good-citizen`).
   - `internal/cli/stores/stores.go`, `internal/cli/stores/inventory.go` (`Inventory`, `durableStores`, `SectionDurable`) — add `--workspace [path]` mode, include current workspace rows (`durable/`, `setups/`, `unified-home/`, `venv-shadows/`) when `o.InJail()` is true, and add host-side shadowed `per_side_paths` rows.
   - `internal/cli/run/mounts.go` (`venvShadowMountArgs`) — write bounded host-side `<wsState>/shadow-sizes.json` snapshot for in-jail shadow-size disclosure.
3. **Shared cache eviction and orphan cleanup ([`GSM-D7`](good-citizen-storage-management.md#GSM-D7), [`GSM-D9`](good-citizen-storage-management.md#GSM-D9), blocked on [OQ-GSM2](good-citizen-storage-management.md#OQ-GSM2)):**
   - `internal/prune/cachepurge.go` (`CachePurgeDefaultSubdirs`, `cachePurgeForbidden`, `PurgeCacheByAgeFrom`) and `internal/prune/prunecmd.go`.
   - `internal/perside/perside.go` (`ShadowCandidates`) + new orphan-shadow detector/reclaimer in `internal/prune/` wired into `yolo prune` and `internal/cli/run/housekeeping.go` (joining [`automatic-store-gc.md`](automatic-store-gc.md) coordinator when built).
4. **Safe `yolo durable` verbs and `.yolo/durable/` retention ([`GSM-D6`](good-citizen-storage-management.md#GSM-D6), blocked on [OQ-GSM3](good-citizen-storage-management.md#OQ-GSM3)):**
   - `internal/durable/durable.go`, `internal/durable/report.go` (`ScanDir`, `Measure`, `MeasureRel`, `LaunchLines`), `internal/durable/sizerecord.go`.
   - New `yolo durable` (`ls`, `prune`) command handler in `internal/cli/` with dry-run default, `--apply`, `--older-than`, `--worktrees-only`, `--json`, and dirty/locked worktree protection.
   - Check `internal/entrypoint/guardshim.go` to confirm `.yolo/durable/*` remains writable while `.yolo` and `.yolo/durable` stay guarded.
