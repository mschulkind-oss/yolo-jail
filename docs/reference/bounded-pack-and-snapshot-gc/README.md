---
title: "Bounded store garbage collection"
status: accepted
stage: CURRENT
verified: 2026-12-22
verified_commit: 1bcd7bfc0
covers:
  - internal/packsrc/store.go
  - internal/skillimports/store.go
  - internal/hostlease/hostlease.go
  - internal/hostfloor/ensure.go
  - internal/hostfloor/reconcile.go
  - internal/cli/hosttrees.go
  - internal/cli/host.go
  - internal/cli/storegc.go
  - internal/flakebundle/flakebundle.go
  - internal/prune/packtrees.go
  - internal/prune/skillimports.go
  - internal/prune/hostfloor.go
  - internal/prune/hosttrees.go
  - internal/prune/agentstaging.go
  - internal/prune/flakebundles.go
  - internal/prune/hostarchive.go
  - internal/prune/prunecmd.go
  - internal/storegc/families.go
  - internal/cli/run/housekeeping.go
  - internal/cli/run/storefamilies.go
  - internal/cli/run/storehealth.go
  - internal/cli/stores/inventory.go
tags: [storage, gc, prune, packs, host-floor, host-trees, skill-imports, flake-bundles, evergreen]
summary: "How yolo bounds global storage across pack commit trees, leased host snapshots, active agent staging, workspace skill imports, flake bundles, host archives, and sealed build caches through manual prune, quiet post-launch housekeeping, and the unified store-gc coordinator."
---

# Bounded store garbage collection

**Status:** Verified 2026-12-22 against `1bcd7bfc0`. Graduated from `docs/design/bounded-pack-and-snapshot-gc.md` and `docs/design/bounded-pack-and-snapshot-gc-plan.md` (both deleted; built across `854db3af9`, `cb5a57df5`, `8e495fb55`, `859ca43a9`, and `37738f6d5`; recover history with `git log --diff-filter=D -- docs/design/bounded-pack-and-snapshot-gc.md`). MEASURED: Linux unit and production call-site tests across `internal/packsrc`, `internal/skillimports`, `internal/hostlease`, `internal/hostfloor`, `internal/flakebundle`, `internal/prune`, `internal/cli`, `internal/cli/run`, and `internal/cli/stores`. UNMEASURED: live `exec`/`SIGKILL` inherited-lease lifetimes, concurrent probe/delete and guard-recheck races, physical byte reclaim from `git gc --auto`, and native macOS host-storage or `launchd` execution.

Every regenerable store under `paths.GlobalStorage()` has a bounded retention policy that keeps live state plus a small rollback cushion without waiting for a human to run `yolo prune` or `yolo host apply`. Per-family reclaimers run through three triggers — explicit `yolo prune`, quiet post-launch housekeeping, and the hourly `yolo internal store-gc` coordinator (`run.RunStoreGCPass`) — under shared locks, per-family isolation, and conservative failure rules derived from [`automatic-store-gc.md`](../../design/automatic-store-gc.md#safety-before-recurrence) (`P1`–`P6`).

## Reading map

| Question | Owner |
| :--- | :--- |
| How are `packs/trees` checkouts and `skill-imports/` object stores bounded without evicting active checkouts, pins, or unmounted workspaces? | [Pack commit trees and skill imports](pack-and-skill-stores.md) |
| How do inherited `.lease` locks bound `host-floor/programs` and `host-trees`, and how are crashed-launch staging leftovers swept inside active `agents/<cname>/` roots? | [Host snapshots and active agent staging](host-snapshots-and-staging.md) |
| How do `flake-bundles`, `archive`, and `build-cache` wire into the unified `store-gc` coordinator, in what order do families run across triggers, and where is health recorded? | [Family wiring, coordinator spine, and triggers](coordinator-and-triggers.md) |

**Reads with:** [`disk-footprint.md`](../disk-footprint.md) (housekeeping slot, image ledgers, shared cache, mise, and development bundles), [`storage-and-config.md`](../storage-and-config.md) (global storage layout and scope ownership), [`host-agent-environment.md`](../host-agent-environment.md#deselection-and-old-build-reclaim) (host floor lifecycle and deselection reconciliation), [`sealed-build-cache.md`](../sealed-build-cache.md) (sealed build cache structure and unit purge), [`config-ownership.md`](../config-ownership.md#the-adoption-archive) (permanent adoption-archive exemption), [`workspace-git-skills/README.md`](../workspace-git-skills/README.md) (skill-import object store and projection), [`local-pack-clones.md`](../local-pack-clones.md) (pack mirrors and local clones), [`automatic-store-gc.md`](../../design/automatic-store-gc.md) (coordinator safety invariants `P1`–`P6` and capture retention), [`good-citizen-storage-management.md`](../../design/good-citizen-storage-management.md) (sibling ownership of `[storage]` tiering, shared `cache/` byte caps, and workspace durable-scratch retention), and [`jit-host-launches.md`](../../design/jit-host-launches.md) (`JHL-D3`–`JHL-D4` host-launch boundaries).

## Vocabulary

| Term | Meaning and exclusion |
| :--- | :--- |
| **Pack commit tree** | An immutable git checkout under `packs/trees/` materialized from `packs/mirrors/` and copied into jail staging at launch. Never mounted directly into a container, and distinct from `packs/mirrors/` bare repos, `embedded-packs/`, and per-jail `agents/<cname>/pack-trees/`. |
| **Host snapshot** | One materialized version directory under `host-floor/programs/<bin>/<version>/` or `host-trees/<slug>/<version>/`. Distinct from per-jail staging and never mounted into a container. |
| **Version lease** | A per-version `.lease` file locked with a shared `flock` (`LOCK_SH`) by `yolo host -- <cmd>` and inherited across `exec` so the kernel releases it on exit or `SIGKILL`. Not a held retirement fence during `os.RemoveAll`. |
| **Pre-lease (legacy) version** | A host snapshot directory that has no `.lease` file because it predates lease creation or lease creation failed. Retained by automatic passes; removable by explicit `yolo prune --apply`. |
| **Intra-root stale staging** | Leftover `pack-trees/`, `home/`, and `.discard/` subdirectories inside a still-live or tracked `agents/<cname>/` directory. Distinct from whole-root orphan staging handled by `PruneOrphanAgentStagingGuarded`. |
| **Skill-import partition** | A per-workspace store `<GlobalStorage>/skill-imports/<ws-hash>/` holding `objects.git`, `records/`, and `workspace.json`. Not a pack mirror and not workspace-resident data. |
| **Workspace breadcrumb** | The atomic `workspace.json` file recording a skill-import partition's resolved absolute workspace path so orphan cleanup can verify deletion. Absent on legacy partitions. |
| **Deletion guard** | A `prune.Guard` callback that takes the shared housekeeping lock and re-verifies freshness right before deleting one entry. Supplied by automatic passes where wired; `nil` in manual `yolo prune` (which skips the recheck). |
| **Family authority** | One isolated unit (`storegc.Authority`) invoked by the coordinator under a `storegc.Family` identifier so one declined or panicking family never blocks its siblings. |

## Execution spine

```mermaid
flowchart LR
    T1["yolo prune / --apply"] --> F["Per-family reclaimers"]
    T2["Post-launch housekeeping\n(container / macos-user)"] --> L1["housekeeping-pass.lock\n(nonblocking flock)"]
    T3["Hourly yolo internal store-gc\n(host-only)"] --> L1
    L1 --> C["Coordinator / pass loop\n(per-family isolation + daily debounce)"]
    C --> L2["housekeeping.lock\n(deletion guard where supplied)"]
    L2 --> F
    F --> FL["Family locks / probes\n(mirror flock, .lease, dir-fd flock)"]
    C --> O1["store-maintenance/health.json"]
    T3 --> O2["store-gc/state.json"]
    T2 --> O3[".yolo/logs/housekeeping.log"]
    F --> O4["yolo stores / yolo prune output"]
```

Every path resolves store directories through `internal/paths`, so future `[storage]` tier roots apply without per-reclaimer path changes. Exact family ordering, platform exclusions, and lock exceptions live in [Family wiring, coordinator spine, and triggers](coordinator-and-triggers.md).

## What this subsystem does not touch

- **Canonical and irreplaceable user data:** `archive/config/` pre-yolo adoption originals ([`config-ownership.md`](../config-ownership.md#the-adoption-archive)), `packs/mirrors/` bare git repositories, credentials, `approvals/`, and workspace `unified-home/` are never reclaimed.
- **Unchanged sibling retention policies (`BGC-D6`):** `captures/` retention (`GC-D1`–`GC-D4` in [`automatic-store-gc.md`](../../design/automatic-store-gc.md)) and `dev-bundles/` retention ([`disk-footprint.md`](../disk-footprint.md#development-bundles)) keep their own rules unchanged and simply join the unified `store-gc` pass.
- **Sibling storage-management scope:** user-scope `[storage]` tiering, shared `cache/` byte-cap polarity, workspace durable-scratch retention, `yolo paths --json`, and `per_side_paths` visibility belong to [`good-citizen-storage-management.md`](../../design/good-citizen-storage-management.md).
- **No second daemon or timer:** automatic maintenance runs only from the post-launch housekeeping slot and the existing `yolo internal store-gc` scheduled entrypoint; no second background daemon or OS timer is added.
- **No destructive superseded-snapshot GC during `yolo host apply`:** rendering never calls `PruneHostFloorLeased` or `PruneHostTreesLeased` ([Host snapshots and active agent staging](host-snapshots-and-staging.md#the-yolo-host-apply-boundary)).

## Where the code lives

| Responsibility | Package and primary symbols |
| :--- | :--- |
| Pack tree metadata sidecar and mirror try-lock | `internal/packsrc` (`TreeMeta`, `ReadTreeMeta`, `Store.Materialize`, `Store.Resolve`, `Store.ResolveExisting`, `TryLockMirrorBySlug`) |
| Pack commit tree retention and cleanup | `internal/prune` (`PrunePackTrees`, `PackTreesReap`) |
| Workspace skill-import breadcrumb and GC lock | `internal/skillimports` (`WorkspaceBreadcrumb`, `ReadWorkspaceBreadcrumb`, `TryLockForGC`) |
| Skill-import compaction and orphan cleanup | `internal/prune` (`PruneSkillImports`, `SkillImportsReap`) |
| Inherited host snapshot version leases | `internal/hostlease` (`Create`, `Has`, `Acquire`, `Leases.KeepAcrossExec`, `Busy`) |
| Lease-gated and explicit host snapshot reclaim | `internal/hostfloor` (`Floor.ReclaimSuperseded`, `Floor.RemoveRetainedVersions`), `internal/prune` (`PruneHostFloorLeased`, `PruneHostTreesLeased`, `PruneHostFloorRetained`, `PruneHostTrees`) |
| Intra-`<cname>` stale staging sweep | `internal/prune` (`PruneStaleAgentSubdirsGuarded`, `LiveMountSourceSet`, `SessionStagingNames`) |
| Flake-bundle keep-N and host archive buckets | `internal/flakebundle` (`ReapGuardedKeep`), `internal/prune` (`PruneFlakeBundles`, `PruneHostArchiveBuckets`) |
| Unified coordinator, launch housekeeping, health, inventory | `internal/storegc` (`Family*`, `Coordinator`), `internal/cli` (`storeGCPass`), `internal/cli/run` (`RunStoreGCPass`, `runStorePass`, `runMacosUserHousekeeping`, `recordStoreHealth`), `internal/cli/stores` (`stateReclaimers`) |

## Why it's this way

*All `BGC-D1`–`BGC-D7` rows below are **designer's decisions** (2026-12-11, grounded in the operator's storage-retention request, owner ruling [`GC-D1`](../../design/automatic-store-gc.md#GC-D1), and the 2026-12-09 host-launch principle in [`jit-host-launches.md`](../../design/jit-host-launches.md#1-principle-and-boundaries)); none is an owner ruling, and the owner may overturn any of them.*

| ID | Decision and why it holds |
| :--- | :--- |
| <a id="BGC-D1"></a>BGC-D1 | **Group `packs/trees/` by `(repo_slug, subdir_key)` via `.yolo-tree-meta.json`, keeping active/pinned/grace trees plus a keep-3 cushion, evicting past 14 days or above a ceiling of 10.** Global keep-N without repo grouping would let one fast-moving monorepo evict quieter packs' active checkouts; container-lifetime tree locks are unnecessary because jails mount staged copies under `agents/<cname>/pack-trees/`, never `packs/trees/`. |
| <a id="BGC-D2"></a>BGC-D2 | **Pair per-version `.lease` `flock` (inherited across `exec`) on `host-floor/programs/` and `host-trees/` with an automatic keep-3 rollback cushion and conservative legacy retention.** Dropping all unleased superseded builds (`keep = 1`) eliminates fast rollback after a broken upgrade; guessing host-session liveness from `ps` or age violates `P1` because long-lived `tmux` sessions outlive any age cutoff. Explicit `yolo prune --apply` stays available to clear pre-lease debt. |
| <a id="BGC-D3"></a>BGC-D3 | **Sweep crashed-launch `pack-trees/`, `home/`, and `.discard/` subdirectories inside active `agents/<cname>/` roots once runtime, session, and mount evidence are all known.** Lowering the whole-`<cname>` orphan grace floor cannot touch stranded subdirectories inside a workspace that stays live. |
| <a id="BGC-D4"></a>BGC-D4 | **Combine lossless `objects.git` compaction (preserving all recorded commits) with `workspace.json`-proven orphan cleanup (`ENOENT` plus accessible parent).** Inferring orphans from mtime alone violates `P1` because a quiet workspace with pinned skills may go months without refreshing. |
| <a id="BGC-D5"></a>BGC-D5 | **Wire `flakebundle.ReapGuardedKeep` (keep-3) into `yolo prune` and `yolo stores`, and wire `PruneHostArchiveBuckets` (keep-3, `archive/config/` exempt) and `PurgeSealedBuildCache` (30-day window) into quiet housekeeping and `store-gc`.** Leaves existing working reclaimers with automatic triggers instead of manual-only checklists (`GC-D1`). |
| <a id="BGC-D6"></a>BGC-D6 | **Leave `captures` and `dev-bundles` retention policies unchanged and route both into the unified `store-gc` pass.** Avoids duplicating capture design (`automatic-store-gc.md`) or altering already-bounded Linux dev-bundle rules (`disk-footprint.md`). |
| <a id="BGC-D7"></a>BGC-D7 | **Bind `cli.storeGCPass` to the unified `run.RunStoreGCPass` coordinator over all bounded families, decoupled from `yolo host apply`.** Covers host-only (`yolo host`) workflows and idle hosts without requiring container launches or a second background daemon. |
