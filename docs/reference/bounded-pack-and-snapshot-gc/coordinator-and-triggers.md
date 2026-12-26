---
title: "Bounded store GC: family wiring, coordinator spine, and triggers"
status: accepted
stage: CURRENT
verified: 2026-12-22
verified_commit: 1bcd7bfc0
covers:
  - internal/flakebundle/flakebundle.go
  - internal/prune/flakebundles.go
  - internal/prune/flakebundles_run_test.go
  - internal/prune/hostarchive.go
  - internal/prune/prunecmd.go
  - internal/storegc/families.go
  - internal/storegc/run.go
  - internal/cli/storegc.go
  - internal/cli/storegc_test.go
  - internal/cli/run/housekeeping.go
  - internal/cli/run/storefamilies.go
  - internal/cli/run/storefamilies_test.go
  - internal/cli/run/storehealth.go
  - internal/cli/stores/inventory.go
  - internal/cli/stores/inventory_test.go
tags: [storage, gc, store-gc, housekeeping, flake-bundles, archive, build-cache, evergreen]
summary: "How flake-bundles, host archives, and sealed build caches wire into manual prune, quiet post-launch housekeeping, and the unified hourly store-gc coordinator, with exact family ordering, lock rules, and health observability."
---

# Bounded store GC: family wiring, coordinator spine, and triggers

**Status:** Verified 2026-12-22 against `1bcd7bfc0`. Part of the [Bounded store garbage collection](README.md) reference.

Individual reclaimers keep storage bounded only when they run automatically across both container and host-only workflows. This page covers the newly wired existing reclaimers ([`BGC-D5`](README.md#BGC-D5)), the unified `store-gc` coordinator (`cli.storeGCPass` → `run.RunStoreGCPass`, [`BGC-D7`](README.md#BGC-D7)), how the three triggers differ by platform, the lock hierarchy, and where maintenance verdicts are recorded.

## Newly wired store families (`BGC-D5`)

- **`flake-bundles/` (`internal/flakebundle`, `internal/prune/flakebundles.go`):** Production keep-3 callers invoke `flakebundle.ReapGuardedKeep(..., flakebundle.FlakeBundleKeep, guard)` rather than the older `ReapGuarded` wrapper (which still defaults to `keep = 1`). `ReapGuardedKeep` retains the resolved `flake-bundle` symlink target, the newest `keep - 1` non-current generations by descending mtime (descending path tie-break), any generation within the grace floor, and any generation containing a live container mount source or a running host process executable (`" (deleted)"` suffix stripped; symlink resolution walks the longest existing parent). Unknown runtime liveness, a `nil` process reader, or an unreadable process table removes nothing. Under a supplied guard, the deletion-time recheck re-reads the current symlink and mtime without re-querying mounts or processes. `prune.PruneFlakeBundles` exposes this in `yolo prune` (text dry-run, `--apply`, and JSON category `flake_bundles`), reading processes once and counting only applied removals.
- **`archive/` (`internal/prune/hostarchive.go`):** `PruneHostArchiveBuckets` enumerates subdirectories under `archive/`, sorts bucket names, and runs `PruneHostArchive` per bucket to retain the newest stamped generations. `looksLikeArchiveStamp` parses directory names with `time.Parse("20060102-150405", name)`. Wired into manual prune, container and `macos-user` post-launch housekeeping, and `RunStoreGCPass`.
- **`build-cache/` (`internal/prune/cachepurge.go`, [`sealed-build-cache.md`](../sealed-build-cache.md)):** `PurgeSealedBuildCache` runs in manual `yolo prune` (`--cache-age`, where `0` skips it), container and `macos-user` post-launch housekeeping (`reapSealedBuildCache`), and `RunStoreGCPass`. Automatic passes invoke it at the default age window with `now.Add(prune.CachePurgeBudget)` (not clamped to `HousekeepingSlotBudget`) and stamp daily completion on return.

> [!WARNING]
> **Structural `archive/config/` exemption and silent archive errors.** `archive/config/` (pre-yolo adoption originals, [`config-ownership.md`](../config-ownership.md#the-adoption-archive)) is protected structurally because its surface-named children (`<agent>-<name>`) do not parse as `YYYYMMDD-HHMMSS` timestamps — there is no hard-coded `config` path exclusion, so no writer may ever place a timestamped directory directly inside `archive/config/`. In addition, `PruneHostArchiveBuckets` swallows unreadable roots and skipped removals rather than returning `storegc.VerdictUnknown`.

## Unified `store-gc` coordinator (`BGC-D7`)

`internal/cli/storegc.go` binds `storeGCPass` directly to `run.RunStoreGCPass`. `storeGCMain` refuses in-jail execution whenever `YOLO_VERSION != ""` and runs through `storegc.Runner` holding the nonblocking pass lock.

`internal/storegc/families.go` defines eleven `Family` identifiers (`captures`, `runtime-images`, `image-gc-roots`, `flake-generations`, `embedded-pack-trees`, `pack-trees`, `staged-packs`, `host-floor`, `host-trees`, `skill-imports`, `housekeeping-classes`). `runStoreGCPassWithRuntime` executes authorities in this exact order ("container-only" means `rt != "" && rt != "macos-user"`):

1. `FamilyImages` — container-only (`autoReapOldImages`)
2. `FamilyImageRoots` — container-only (`reapBuildStateLinks`, ahead of store outputs)
3. `FamilyEmbeddedTrees` (`reapEmbeddedPackTrees`)
4. `FamilyPackTrees` (`reapPackTrees`)
5. `FamilyStagedPacks` (`reapStagedPackTrees`, daily debounce `staged-packs`)
6. `FamilyHostFloor` (`reapHostFloor`)
7. `FamilyHostTrees` (`reapHostTrees`)
8. `FamilySkillImports` — container-only (`reapSkillImports`)
9. `FamilyClasses` — in order: `capSharedCacheSize`, `reapSupersededStoreOutputs` (container-only), `reapSealedBuildCache`, `reapHostArchiveBuckets`, followed by either container classes (`reapCopilotPkgVersions`, `reapSmallAutomaticClasses` [orphan agents, intra-`<cname>` stale subdirs, retired loophole state], `reapOrphanCnameState`, `reapImageTars`) or, on non-container macOS, `reapMacosUserCopilotPkgVersions` and `reapOrphanCnameStateMacosUser`
10. `FamilyGenerations` — container-only (`reapFlakeBundleGenerations`, then `reapDevBundles` if pass budget remains)
11. `FamilyCaptures` (`capturesAuthority`)
12. Second `FamilyClasses` — container-only (`reapScratchVolumes`)

**Per-family isolation:** `runStoreGCFamilyIsolated` (and `storegc.Coordinator.Maintain`) recovers panics as `VerdictFailed` and continues executing sibling families. Between families, the loop polls cancellation and `p.Done()`: budget exhaustion records `VerdictSkipped` (`pass budget spent`) and sets `PassResult.Reclaimable = true`; `VerdictUnknown` sets `PassResult.Unresolved = true`; `VerdictFailed` does not set `Unresolved`.

## Trigger matrix

| Trigger | Scope and platform differences | Notes and opt-out |
| :--- | :--- | :--- |
| **`yolo prune` / `--apply`** | All families in `prunecmd.go` section order (text dry-run, `--apply`, JSON). `--no-build-roots` also gates `PruneStaleAgentSubdirsGuarded`; `--cache-age 0` skips sealed build cache. | Passes `nil` `prune.Guard`; does not take `housekeeping-pass.lock`. Also removes unleased legacy `host-floor`/`host-trees` versions with warning. |
| **Container post-launch housekeeping** (`runStorePass`, started after `frameReady`) | Same spine as `RunStoreGCPass`, plus inside `FamilyClasses`: offered cache age purge (`measureAndPurgeCache`), `measureAndPurgeMiseVersions`, `reapWorkspaceAgentLogs`, and `reapWorkspacePastes`. | Quiet (never writes to terminal); logs to `<workspace>/.yolo/logs/housekeeping.log`. Per-family daily debounce (`classDebounce`). Honors `YOLO_NO_AUTO_IMAGE_REAP`. |
| **`macos-user` post-launch housekeeping** (`runMacosUserHousekeeping`) | Runs classes (cache measure/purge, retired loophole state, macos-user Copilot), `FamilyEmbeddedTrees`, `FamilyPackTrees`, `FamilyHostFloor`, `FamilyHostTrees`, and classes (archive, sealed build cache, workspace pastes, macos-user orphan cname). **Omits `FamilyCaptures`, `FamilySkillImports`, and `FamilyGenerations`.** | Quiet; runs on its own goroutine before backend dispatch. |
| **Hourly `yolo internal store-gc`** (`RunStoreGCPass`) | Host-only unified pass (steps 1–11 above). **Omits** offered cache age purge, mise versions, workspace agent logs, and workspace pastes; non-container hosts skip container-only families. | Covers `yolo host` workflows and idle hosts without a second daemon. Honors `YOLO_NO_AUTO_IMAGE_REAP` except `FamilyCaptures`, which still resumes interrupted retirements when opted out or debounced. |
| **`yolo host apply`** | No superseded-snapshot or archive GC during render. | `Floor.Reconcile` only unlinks deselected launchers/records and drops unused floor Node releases. |

## Concurrency, lock hierarchy, and guard exceptions

The declared lock hierarchy (`internal/storegc/families.go`) is:

1. **Pass lock** (`<GlobalStorage>/locks/housekeeping-pass.lock`) — nonblocking exclusive `flock`; busy defers the pass quietly.
2. **Deletion guard** (`<GlobalStorage>/locks/housekeeping.lock`) — blocking exclusive `flock` per deletion (`deletionGuard`), opened once per pass and flocked around each guarded recheck + removal.
3. **Family lock** — innermost (`packs/locks/<repo_slug>.lock`, host-floor per-program install lock / `.lease` probe, or `skillimports.TryLockForGC` directory-fd `flock`).

**Actual per-caller exceptions at this commit:**

- Manual `yolo prune --apply` does not take `housekeeping-pass.lock` and passes `nil` guards (skipping deletion-time rechecks).
- Automatic `reapHostFloor` and `reapHostTrees` rely on family locks/probes without acquiring `housekeeping.lock`.
- Automatic `reapHostArchiveBuckets` brackets the entire bucket sweep inside one guard call rather than per-directory, and stamps debounce even if the guard returns `false`; `reapSmallAutomaticClasses` and `reapFlakeBundleGenerations` likewise stamp daily completion even when an internal sub-step (such as mount-source or process-table lookup) declined.

## Observability and store inventory

- **Per-family verdict health:** `<GlobalStorage>/store-maintenance/health.json`, written by `recordStoreHealth` (`internal/cli/run/storehealth.go`) at the end of every launch-slot and scheduled pass.
- **Scheduled runner state:** `<GlobalStorage>/store-gc/state.json` (`failures`, `last_run`, `next_run`, `reason`, `error`), persisted by `storegc.Runner`.
- **Quiet launch notes:** `<workspace>/.yolo/logs/housekeeping.log` (timestamped UTC RFC 3339). `maintainStores` writes unknown/failed family verdicts there; scheduled `runStoreGCPassWithRuntime` records `health.json` without a workspace log.
- **Store inventory (`yolo stores`):** `stateReclaimers` (`internal/cli/stores/inventory.go`, verified by `TestEveryNamedReclaimerExists`) maps every store (`packs`, `host-floor`, `host-trees`, `skill-imports`, `flake-bundles`, `archive`, `build-cache`, `agents`, `captures`, `dev-bundles`) to a real exported reclaimer function. At this commit, `packs` and `flake-bundles` advertise all three triggers in `Trigger`, while `host-floor`, `host-trees`, `skill-imports`, `archive`, `build-cache`, and `agents` still display `"yolo prune --apply"`.

## Current values

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Flake bundle keep-N & grace | `3` (current + `2` newest), `1 h` grace | `flakebundle.FlakeBundleKeep`, `GenerationGrace` (`internal/flakebundle/flakebundle.go`) |
| Host archive keep-N per stamped bucket | `3` (`20060102-150405` stamp format) | `hostArchiveKeep` (`internal/prune/prunecmd.go`), `hostArchiveKeepInSlot` (`internal/cli/run/housekeeping.go`) |
| Sealed build cache age & walk budget | `30 days` (`--cache-age`), `60 s` per pass | `prune.CachePurgeBudget` (`internal/prune/cachepurge.go`), `reapSealedBuildCache` (`internal/cli/run/housekeeping.go`) |
| Launch housekeeping slot budget | `3 s` | `run.HousekeepingSlotBudget` (`internal/cli/run/housekeeping.go`) |
| Per-family automatic debounce & stamp | `24 h`, `<BuildDir>/last-<class>-reap` | `prune.AutoReapInterval`, `HousekeepingStampPath` (`internal/cli/run/housekeeping.go`) |
| Debounce class keys | `pack-trees`, `host-floor`, `host-trees`, `skill-imports`, `host-archive`, `sealed-build-cache`, `small-classes`, `bundle-generations`, `dev-bundles`, `captures` | `internal/cli/run/housekeeping.go`, `storefamilies.go` |
| Producer event coalescing window | `1 m` | `storegc.CoalesceWindow` (`internal/storegc/families.go`) |
| Auto-reap opt-out env var | `YOLO_NO_AUTO_IMAGE_REAP` | `autoReapOptOutEnv` (`internal/cli/run/autoreapimages.go`) |
| Shared lock paths | `locks/housekeeping-pass.lock`, `locks/housekeeping.lock` | `HousekeepingPassLockPath`, `HousekeepingLockPath` (`internal/cli/run/housekeeping.go`) |
| Health and runner state files | `store-maintenance/health.json`, `store-gc/state.json` | `internal/cli/run/storehealth.go`, `internal/cli/storegc.go` |
| `yolo prune --format json` categories | `flake_bundles`, `pack_trees`, `host_floor_retained`, `host_trees_retained`, `stale_agent_subdirs`, `skill_imports`, `host_render_archive`, `sealed_build_cache`, `superseded_captures`, `dev_bundles` | `internal/prune/prunecmd.go` |

## Where the code lives

| Responsibility | Package and anchors |
| :--- | :--- |
| Flake bundle keep-N reaper and manual wrapper | `internal/flakebundle` (`ReapGuardedKeep`), `internal/prune` (`PruneFlakeBundles`) |
| Stamped host archive pruning | `internal/prune` (`PruneHostArchiveBuckets`, `PruneHostArchive`, `looksLikeArchiveStamp`) |
| Coordinator families, isolation, and runner | `internal/storegc` (`Family*`, `Coordinator.Maintain`, `Runner`), `internal/cli` (`storeGCPass`, `storeGCMain`) |
| Unified scheduled pass, launch housekeeping, and health | `internal/cli/run` (`RunStoreGCPass`, `runStoreGCPassWithRuntime`, `runStorePass`, `runMacosUserHousekeeping`, `reapSmallAutomaticClasses`, `recordStoreHealth`) |
| Manual prune CLI and store inventory table | `internal/prune` (`prunecmd.go`), `internal/cli/stores` (`inventory.go`: `stateReclaimers`) |
