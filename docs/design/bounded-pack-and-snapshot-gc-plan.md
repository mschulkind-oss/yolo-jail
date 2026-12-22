---
title: "Implementation plan: bounded keep-N and age-based GC for pack trees, host snapshots, and global store state"
date: 2026-12-11
status: accepted
stage: DECIDED
planning-actions: none
next: "None. Tasks t1, t2, and t3 are implemented and the completion evidence is recorded below."
depends-on:
  - bounded-pack-and-snapshot-gc.md
tags: [plan, storage, gc, prune, packs, host-floor, host-trees, skill-imports]
summary: "Completed three-task build of bounded keep-N and age GC for packs/trees and skill-imports, lease-gated keep-3 retention for host-floor/programs and host-trees plus intra-container agents/ sweeps, and unified wiring into yolo prune, quiet post-launch housekeeping, and cli.storeGCPass."
vantage:
  status-chip: true
---

# Implementation plan: bounded keep-N and age-based GC for pack trees, host snapshots, and global store state

**Written against:** `4ba03ac1a91ae9dd595351141a3bf07b1a9a34a7`, 2026-12-11. **Implemented and re-audited at:** `37738f6d57ea6ed7d2fe12bd19fd6e7f5a9019c0`. The tasks below are retained as the execution receipt; they are complete. **Design:** [`bounded-pack-and-snapshot-gc.md`](bounded-pack-and-snapshot-gc.md) (`BGC-D1`–`BGC-D7`, designer decisions from the storage-retention request, reversible by the owner).

Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan records the implementation that was verified against the tree. All three tasks are complete, so no further execution follows from this plan.

## Map

| Path | Change |
| :--- | :--- |
| `internal/packsrc/store.go` | Write and coalesce `.yolo-tree-meta.json` (`repo_slug`, `subdir_key`, `last_used`) on `Store.Materialize`, `Store.Resolve`, and `Store.ResolveExisting` hits; expose metadata reader/constants. |
| `internal/prune/packtrees.go`, `internal/prune/packtrees_test.go` | **New** — `PrunePackTrees` (pure candidate planner + guarded effectful remover with `PackTreeKeep = 3`, 14d age window, hard ceiling 10 per group, 1h staging grace, mirror-lock try-flock, user `pack.lock` pin protection, and fail-closed unreadable-dir handling). |
| `internal/skillimports/store.go` | Atomically write `<store>/workspace.json` (`{"workspace": "<abs-path>"}`) on `EnsureObjectStore` / `WriteResolution`; expose lock helper for GC. |
| `internal/prune/skillimports.go`, `internal/prune/skillimports_test.go` | **New** — `PruneSkillImports` running lossless `git gc --auto --quiet --prune=14.days.ago` on `objects.git` (preserving all commits in `records/*.json`) and reclaiming orphan partitions only when `workspace.json` proves `ENOENT` with accessible parent and no matching live/tracked container. |
| `internal/hostfloor/ensure.go`, `internal/hostfloor/reconcile.go`, `internal/cli/hosttrees.go`, `internal/cli/host.go` | Create per-version `.lease` files in new `host-floor/programs/<bin>/<version>/` and `host-trees/<slug>/<version>/` dirs; acquire inherited shared `flock` (`LOCK_SH`, non-`O_CLOEXEC`) before `exec` in `yolo host -- <cmd>`. |
| `internal/prune/hostfloor.go`, `internal/prune/hosttrees.go` | Add lease-gated automatic reclaimers (`PruneHostFloorLeased`, `PruneHostTreesLeased`) keeping active + `EWOULDBLOCK`-leased + 2 prior revisions (`HostSnapshotKeep = 3`), retaining legacy unleased dirs automatically while keeping `PruneHostFloorRetained` / `PruneHostTrees` for explicit `yolo prune --apply`. |
| `internal/prune/agentstaging.go` | Add `PruneStaleAgentSubdirsGuarded` sweeping stale `pack-trees/<old>`, `home/<old>`, and `.discard/<old>` inside active `<AgentsDir>/<cname>/` dirs past a 1h grace floor while preserving `.live` and live container mounts. |
| `internal/flakebundle/flakebundle.go` | Add `FlakeBundleKeep = 3` rollback cushion to `ReapGuarded` (preserving current + 2 newest + live mounts/`procExes` + 1h grace). |
| `internal/storegc/families.go`, `internal/cli/storegc.go` | Add `FamilyPackTrees`, `FamilyHostFloor`, `FamilyHostTrees`, and `FamilySkillImports`; replace the no-op `cli.storeGCPass` stub with the unified host coordinator pass. |
| `internal/cli/run/housekeeping.go`, `internal/cli/run/storefamilies.go` | Wire `PrunePackTrees`, `PruneSkillImports`, `PruneStaleAgentSubdirsGuarded`, `PruneHostArchiveBuckets` (`keep = 3`, `archive/config/` exempt), `PurgeSealedBuildCache` (30d), and lease-gated `host-floor`/`host-trees` passes into `runStorePass` and `runMacosUserHousekeeping` with 24h debounces. |
| `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go` | Wire `PrunePackTrees`, `PruneSkillImports`, `PruneStaleAgentSubdirsGuarded`, and `flakebundle.ReapGuarded` into `yolo prune` (text + JSON); update `stateReclaimers` for `packs`, `host-floor`, `host-trees`, `skill-imports`, and `flake-bundles`. |

## Reuse and traps

- **Existing lease pattern:** `internal/cli/hostsessionhome.go` and `internal/prune/embeddedtrees.go` already demonstrate inherited `flock` `.lease` files and `LOCK_EX | LOCK_NB` retirement checks.
- **Existing sealed-tree removal:** Use `packsrc.RemoveSealedSkillTree` when removing read-only/sealed pack trees under `agents/<cname>/pack-trees/` (avoid raw `os.RemoveAll`, which fails on `0555` directories).
- **Existing adoption-archive boundary:** `PruneHostArchiveBuckets` ([`hostarchive.go`](../../internal/prune/hostarchive.go)) only sweeps timestamped `YYYYMMDD-HHMMSS` directories; never alter `looksLikeArchiveStamp` so unstamped `archive/config/` remains permanently exempt ([`OQ-CO7`](../reference/config-ownership.md#the-adoption-archive)).
- **Trap — `TestEveryNamedReclaimerExists`:** `internal/cli/stores/inventory.go`'s `stateReclaimers` table is mechanically verified against real exported Go symbols. Keep every `Func` name exact.
- **Trap — lock ordering (`P5`):** Always acquire `housekeepingPassLock` (non-blocking) → `deletionGuard` (`housekeeping.lock`) → family lock (innermost). Never reverse this order.
- **Trap — TMPDIR hygiene:** The former `scripts/tmp-leak-gate.py` wrapper is not present at the verified HEAD; affected tests use the repository's `internal/testtmp` isolation helpers.

## Tasks

### Task t1: Add bounded keep-N and age GC for `packs/trees` and `skill-imports`

- **Completed:** `854db3af9` implements pack-tree GC; `cb5a57df5` implements skill-import compaction and orphan cleanup.

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/packsrc/store.go`, `internal/prune/packtrees.go`, `internal/prune/packtrees_test.go`, `internal/skillimports/store.go`, `internal/prune/skillimports.go`, `internal/prune/skillimports_test.go`, `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go`
- **Verify:** `umask 022 && go test -short -timeout 120s ./internal/packsrc ./internal/skillimports ./internal/prune ./internal/cli/stores -run 'TestPackTree|TestPrunePackTrees|TestSkillImport|TestPruneSkillImports|TestEveryNamedReclaimerExists'`
- **Criteria:**
  - **c1:** `packsrc.Store` writes and coalesces (1h window) `.yolo-tree-meta.json` (`repo_slug`, `subdir_key`, `last_used`) on materialize and resolve hits; `prune.PrunePackTrees` keeps active/1h-grace/pinned trees plus `PackTreeKeep = 3` per `(repo_slug, subdir_key)`, evicting older trees past 14 days unused (or above hard ceiling 10 per group) and legacy trees past 14 days, fail-closed under mirror locks (`BGC-D1`).
  - **c2:** `skillimports.Store` atomically writes `workspace.json` on store writes; `prune.PruneSkillImports` runs lossless `git gc --auto --quiet --prune=14.days.ago` on `objects.git` preserving all commits named in `records/*.json`, and reaps orphan partitions only when `workspace.json` proves `ENOENT` with an accessible parent and no matching live/tracked container (`BGC-D4`).
  - **c3:** `yolo prune` (text + JSON, dry-run + `--apply`) invokes both reclaimers and `stateReclaimers` in `inventory.go` registers both (`BGC-D1`, `BGC-D4`).
  - **c4:** Unit tests cover keep-3, 14-day age eviction, ceiling-10 eviction, 1h staging grace, held mirror lock skip, unreadable-dir fail-closed decline, lossless `objects.git` compaction, and unmounted-parent protection.

### Task t2: Add lease-gated keep-3 GC for host snapshots and intra-`<cname>` agent staging

- **Completed:** `8e495fb55` implements version leases, host-snapshot retention, and stale active-staging sweeps.
- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/hostfloor/ensure.go`, `internal/hostfloor/reconcile.go`, `internal/cli/hosttrees.go`, `internal/cli/host.go`, `internal/prune/hostfloor.go`, `internal/prune/hosttrees.go`, `internal/prune/agentstaging.go`, `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go`
- **Verify:** `umask 022 && go test -short -timeout 120s ./internal/hostfloor ./internal/prune ./internal/cli ./internal/cli/stores -run 'TestHostFloor|TestPruneHostFloor|TestPruneHostTrees|TestPruneStaleAgentSubdirs|TestEveryNamedReclaimerExists'`
- **Criteria:**
  - **c1:** Newly materialized `host-floor/programs/<bin>/<version>/` and `host-trees/<slug>/<version>/` directories contain `.lease`, and `yolo host -- <cmd>` holds inherited shared `flock` descriptors (`LOCK_SH`, non-`O_CLOEXEC`) across `exec` (`BGC-D2`).
  - **c2:** Lease-gated reclaimers (`PruneHostFloorLeased`, `PruneHostTreesLeased`) keep the active version, any `EWOULDBLOCK`-leased version, and 2 prior revisions (`HostSnapshotKeep = 3`), retaining legacy pre-lease directories automatically (`P1`) while keeping explicit `yolo prune --apply` legacy cleanup (`BGC-D2`).
  - **c3:** `prune.PruneStaleAgentSubdirsGuarded` reclaims crashed-launch `pack-trees/<old>`, `home/<old>`, and `.discard/<old>` inside active `<AgentsDir>/<cname>/` dirs past a 1h grace floor while preserving `.live`, live container mounts, and unknown runtime/session states (`BGC-D3`).
  - **c4:** `yolo prune` invokes `PruneStaleAgentSubdirsGuarded`, and `stateReclaimers` in `inventory.go` accurately names the `host-floor` and `host-trees` reclaimers (`BGC-D2`, `BGC-D3`).

### Task t3: Wire bounded store reclaimers into `yolo prune`, housekeeping, and `cli.storeGCPass`

- **Completed:** `859ca43a9` wires the reclaimers into manual pruning, housekeeping, inventory, and the unified `store-gc` coordinator; `37738f6d5` pins the flake-bundle prune call site.
- **Seat:** build
- **After:** t1, t2
- **Waits on questions:** none
- **Scope:** `internal/flakebundle/flakebundle.go`, `internal/storegc/families.go`, `internal/cli/storegc.go`, `internal/cli/run/housekeeping.go`, `internal/cli/run/storefamilies.go`, `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go`
- **Verify:** `umask 022 && go test -short -timeout 120s ./internal/flakebundle ./internal/storegc ./internal/prune ./internal/cli ./internal/cli/run ./internal/cli/stores -run 'TestFlakeBundle|TestStoreGC|TestHousekeeping|TestPrune|TestEveryNamedReclaimerExists'`
- **Criteria:**
  - **c1:** `flakebundle.ReapGuarded` preserves `FlakeBundleKeep = 3` (current + 2 newest + live mounts/`procExes` + 1h grace), is wired into `yolo prune` (text + JSON), and `"flake-bundles"` is registered in `stateReclaimers` (`BGC-D5`).
  - **c2:** Quiet post-launch housekeeping (`housekeeping.go` / `storefamilies.go`) runs `PruneHostArchiveBuckets` (`keep = 3`, `archive/config/` exempt), `PurgeSealedBuildCache` (30d), `PrunePackTrees`, `PruneSkillImports`, `PruneStaleAgentSubdirsGuarded`, and lease-gated `host-floor`/`host-trees` passes under 24h per-family debounces (`BGC-D5`, `BGC-D7`).
  - **c3:** `internal/storegc/families.go` adds `FamilyPackTrees`, `FamilyHostFloor`, `FamilyHostTrees`, and `FamilySkillImports`, and `cli.storeGCPass` in `internal/cli/storegc.go` executes the unified host coordinator pass under `housekeepingPassLock` and `deletionGuard` (`BGC-D7`).
  - **c4:** Call-site tests verify `yolo internal store-gc` runs the unified pass with per-family isolation, `archive/config/` is never touched by automatic passes, and `yolo host apply` performs no destructive GC during render.
