---
title: "Bounded keep-N and age-based GC for pack trees, host snapshots, and global store state"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Execute Tasks t1, t2, and t3 in docs/design/bounded-pack-and-snapshot-gc-plan.md"
tags: [design, storage, gc, prune, packs, host-floor, host-trees, skill-imports, disk-footprint]
summary: "Closes YOLO-JAIL-17 by adding bounded keep-N and age-based garbage collection for ~/.local/share/yolo-jail/packs/trees, lease-gated keep-3 retention for host-floor/programs and host-trees, intra-container stale staging sweeps under agents/, lossless compaction and fail-closed orphan cleanup for skill-imports/, and unified wiring of flake-bundles, archive, and build-cache into yolo prune and the automatic store-GC coordinator."
vantage:
  status-chip: true
---

# Bounded keep-N and age-based GC for pack trees, host snapshots, and global store state

**Status:** 2026-12-11. Nothing built. Evidence verified at `4ba03ac1a`. All decisions (`BGC-D1`–`BGC-D7`) are designer decisions grounded in `YOLO-JAIL-17` and standing repository rulings, reversible by the owner.

> **In short.** On a busy host, `~/.local/share/yolo-jail` grows past 100 GiB because `packs/trees` and `skill-imports` have no garbage collection at all, `host-floor/programs` and `host-trees` lack host-session liveness leases for automatic reclamation, active `agents/<cname>` directories accumulate crashed-launch leftovers, and several existing reclaimers run only on manual `yolo prune` while the background `store-gc` coordinator remains a no-op stub. Adding fail-closed keep-active-plus-2 (`keep = 3`) and age-based reclaimers across these families and wiring every bounded family into `yolo prune`, quiet post-launch housekeeping, and the unified `store-gc` coordinator bounds global state automatically without breaking live jails or host sessions.

**Why it matters.** A real multi-workspace host (`terrapin`, measured in `YOLO-JAIL-17`) accumulated **118 GiB** under `/forge/yolo-jail`: **45 GiB** in `packs/trees` across 540 unpruned commit checkouts, **18 GiB** in `host-floor/programs` across 61 historical snapshots (`muse` 4.9 GiB, `pi` 4.7 GiB, `agy` 3.9 GiB, `codex` 3.8 GiB), and **14.7 GiB** across `captures` (3.5 GiB), `agents` (2.9 GiB), `host-trees` (1.9 GiB), `build-cache` (1.1 GiB), `flake-bundles` (939 MiB), `archive` (772 MiB), `skill-imports` (746 MiB), and `dev-bundles` (488 MiB).

**The shape.** Per-family, fail-closed reclaimers (`BGC-D1`–`BGC-D5`) preserving active state plus a 2-revision rollback cushion (`keep = 3` total) and a 1-hour in-flight staging grace, all routed through the single deletion protocol and `storegc` coordinator (`BGC-D7`) rather than adding a new daemon or coupling cleanup to `yolo host apply`.

**Cost.** Lightweight sidecar metadata in `packs/trees/` (`.yolo-tree-meta.json`) and `skill-imports/` (`workspace.json`), per-version `.lease` `flock` files in `host-floor/programs/` and `host-trees/` (shared with [`jit-host-launches.md`](jit-host-launches.md)), and occasional local re-checkouts from `packs/mirrors/` when an old pinned commit is requested after eviction.

**Start at [§2](#2-current-state-of-every-directory-in-yolo-jail-17)** — the audited 10-directory map. Design decisions are in [§3](#3-design-decisions) and queue items in [§7](#7-queue-hand-off).

**Needs your ruling:** None. Every decision is settled in [§6](#6-decision-ledger) as a designer decision grounded in owner rulings [`GC-D1`](automatic-store-gc.md#GC-D1) and the 2026-12-09 host-launch principle ([`jit-host-launches.md`](jit-host-launches.md#1-principle-and-boundaries)); the owner may overturn any of them.

**Reads with:** [`bounded-pack-and-snapshot-gc-plan.md`](bounded-pack-and-snapshot-gc-plan.md) (the three-task implementation plan), [`good-citizen-storage-management.md`](good-citizen-storage-management.md) (sibling design owning `[storage]` tiering, `cache/` eviction polarity, `.yolo/durable/`, and `yolo paths --json`), [`automatic-store-gc.md`](automatic-store-gc.md) (the shared coordinator and [`P1`–`P6` safety invariants](automatic-store-gc.md#safety-before-recurrence)), [`jit-host-launches.md`](jit-host-launches.md) (`JHL-D3`–`JHL-D4` lease-gated host-floor and host-tree GC), [`copier-cache-and-housekeeping-handoff.md`](copier-cache-and-housekeeping-handoff.md) (`CH-D4` post-ready housekeeping handoff), and [`item-idea-111bb45699.txt`](../intake/item-idea-111bb45699.txt) (verbatim intake).

---

## 1. Standing constraints and coordination boundaries

Four standing constraints shape this design before any family-level choice:

- **Automatic maintenance without manual checklists ([`GC-D1`](automatic-store-gc.md#GC-D1)).** Owner ruling (2026-10-28): *"have our designer pair work out a design for automatic GC of stores like this capture. I don't want to have ot run manual steps to stop my disk from filling up."* Every bounded family must run both via explicit `yolo prune` and via automatic maintenance.
- **No dependence on `yolo host apply` ([`jit-host-launches.md`](jit-host-launches.md#1-principle-and-boundaries)).** Owner principle (2026-12-09): *"collection of old stuff shouldn't depend on it being run. Imagine `yolo host apply` doesn't exist."* Nor may `yolo host apply` perform destructive cleanup as a side effect of rendering ([`hostarchive.go`](../../internal/prune/hostarchive.go)).
- **Fail-closed liveness (`P1`–`P6`).** Every reclaimer obeys [`automatic-store-gc.md`](automatic-store-gc.md#safety-before-recurrence): unknown runtime, unreadable manifest/lock, or missing lease means **retain** (`P1`); reader protection and retirement share a fence (`P3`); manual `yolo prune`, quiet post-launch housekeeping, and hourly `store-gc` share one deletion protocol (`P5`); and no pass expands privileges or boots stopped guests (`P6`).
- **Clean split with [`good-citizen-storage-management.md`](good-citizen-storage-management.md) (`item-idea-60695f4146`).** That sibling design owns user-scope `[storage]` tiering ([OQ-GSM1](good-citizen-storage-management.md#OQ-GSM1)), `GlobalCache()` (`cache/`) eviction polarity ([OQ-GSM2](good-citizen-storage-management.md#OQ-GSM2)), `.yolo/durable/` retention ([OQ-GSM3](good-citizen-storage-management.md#OQ-GSM3)), zero-side-effect `yolo paths --json`, and `per_side_paths` shadow visibility. This design owns bounded keep-N and age GC for `~/.local/share/yolo-jail` pack checkouts, host snapshots, active agent staging leftovers, skill imports, and global maintenance wiring. Every new reclaimer resolves paths through `internal/paths` so any future `[storage]` tier root applies automatically.

**Non-goals:**

- Re-designing `captures` retention (already `DECIDED` in [`automatic-store-gc.md`](automatic-store-gc.md), `GC-D1`–`GC-D4`).
- Modifying canonical or irreplaceable user data: `archive/config/` (pre-yolo adoption archive, [`OQ-CO7`](../reference/config-ownership.md#the-adoption-archive)), `packs/mirrors/` bare git repositories, credentials, `approvals/`, or workspace `unified-home/`.
- Adding a second background daemon or OS timer beside `yolo internal store-gc` ([`GSM-D9`](good-citizen-storage-management.md#GSM-D9)).

---

## 2. Current state of every directory in `YOLO-JAIL-17`

Audited against `4ba03ac1a` across `internal/packsrc`, `internal/hostfloor`, `internal/skillimports`, `internal/flakebundle`, `internal/prune`, `internal/storegc`, `internal/cli/run`, and `internal/cli/stores`:

| Directory | Measured (`YOLO-JAIL-17`) | Current state in tree | Disposition here |
| :--- | :--- | :--- | :--- |
| `packs/trees` | 45 GiB (540 trees) | **No GC anywhere.** `Store.Materialize` ([`store.go`](../../internal/packsrc/store.go)) creates `<commit>` and `<commit>-<subdir-key>` checkouts and never deletes old ones. Absent from `yolo prune` and `stateReclaimers` ([`inventory.go`](../../internal/cli/stores/inventory.go)). | New keep-3 + 14-day age reclaimer ([`BGC-D1`](#BGC-D1)). |
| `host-floor/programs` | 18 GiB (61 snapshots) | `PruneHostFloor` sweeps interrupted installs; `PruneHostFloorRetained` ([`hostfloor.go`](../../internal/prune/hostfloor.go)) deletes all unreferenced versions only on manual `yolo prune --apply` with a running-session warning. No `.lease` tracking yet. | Lease-gated keep-3 automatic GC ([`BGC-D2`](#BGC-D2)), coordinating with `JHL-D4`. |
| `host-trees` | 1.9 GiB | `PruneHostTrees` ([`hosttrees.go`](../../internal/prune/hosttrees.go)) deletes all unlinked versions only on manual `yolo prune --apply` (fail-closed on unreadable `host-skills-manifest.json`). Missing `Func` in `stateReclaimers`. | Lease-gated keep-3 automatic GC + `inventory.go` entry ([`BGC-D2`](#BGC-D2)). |
| `agents` | 2.9 GiB | `PruneOrphanAgentStagingGuarded` ([`agentstaging.go`](../../internal/prune/agentstaging.go)) reaps whole `<cname>/` dirs for gone containers, but skips any live or tracked `<cname>/`, letting crashed-launch `pack-trees/<old>`, `home/<old>`, and `.discard/<old>` accumulate inside active workspaces. | Intra-`<cname>` stale staging sweep ([`BGC-D3`](#BGC-D3)). |
| `skill-imports` | 746 MiB | **No GC anywhere.** [`lifecycle.md`](../reference/workspace-git-skills/lifecycle.md) explicitly notes no cleanup policy; absent from `yolo prune`, `housekeeping.go`, and `inventory.go`. | Lossless `objects.git` compaction + fail-closed orphan sweep ([`BGC-D4`](#BGC-D4)). |
| `flake-bundles` | 939 MiB | `flakebundle.ReapGuarded` ([`flakebundle.go`](../../internal/flakebundle/flakebundle.go)) runs in the container housekeeping slot, but is missing from `yolo prune` and `stateReclaimers` in `inventory.go`. | Wire into `yolo prune`, `inventory.go`, and `storegc` with keep-3 cushion ([`BGC-D5`](#BGC-D5)). |
| `archive` | 772 MiB | `PruneHostArchiveBuckets` ([`hostarchive.go`](../../internal/prune/hostarchive.go)) keeps newest `hostArchiveKeep = 3` per stamped bucket (`archive/config/` exempt), but runs **only** on manual `yolo prune --apply`. | Wire into quiet housekeeping and `storegc` ([`BGC-D5`](#BGC-D5)). |
| `build-cache` | 1.1 GiB | `PurgeSealedBuildCache` ([`cachepurge.go`](../../internal/prune/cachepurge.go)) sweeps subdirs older than `--cache-age` (30d), but runs **only** on manual `yolo prune --apply`. | Wire into quiet housekeeping and `storegc` ([`BGC-D5`](#BGC-D5)). |
| `captures` | 3.5 GiB | Already has `auto/` namespace, retirement fence, and `PruneSupersededCapturesWithOptions`; full budget/age GC is `DECIDED` in [`automatic-store-gc.md`](automatic-store-gc.md), but `cli.storeGCPass` ([`storegc.go`](../../internal/cli/storegc.go)) is a no-op stub. | Deliberately not re-designed ([`BGC-D6`](#BGC-D6)); unblocked by [`BGC-D7`](#BGC-D7). |
| `dev-bundles` | 488 MiB | `PruneDevBundles` ([`devbundles.go`](../../internal/prune/devbundles.go)) already keeps newest `DevBundleKeep = 3` + 1h grace + live mounts/procs after `just dev`, in housekeeping, and in `yolo prune`. | Already bounded on Linux ([`BGC-D6`](#BGC-D6)); joins `storeGCPass` ([`BGC-D7`](#BGC-D7)). |

---

## 3. Design decisions

All seven decisions (`BGC-D1`–`BGC-D7`) are **designer decisions** grounded in `YOLO-JAIL-17` and standing rulings, reversible by the owner.

### 3.1 Bounded keep-N and age GC for `packs/trees` (`BGC-D1`)

A **pack commit tree** is an immutable git checkout under `paths.PacksDir()/trees/<commit>/` or `<commit>-<subdir-key>/` materialized from `packs/mirrors/<repo-slug>` by `packsrc.Store.Materialize` ([`store.go`](../../internal/packsrc/store.go)). Containers never mount `packs/trees/` directly; host launches copy from it into `agents/<cname>/pack-trees/` during staging.

To bound `packs/trees/` without breaking in-flight launches or evicting active packs:

1. **Lightweight sidecar metadata (`.yolo-tree-meta.json`).** When `Store.Materialize` writes `.yolo-pack-complete`, and when `Store.Resolve` or `Store.ResolveExisting` hits an existing tree, record (best-effort, coalesced to 1 hour) a small JSON sidecar inside the tree holding `repo_slug` (the mirror group key), `subdir_key` (empty for whole-commit trees), and `last_used` (RFC 3339 UTC).
2. **Retention rule (pure planner).** Group trees by `(repo_slug, subdir_key)` when `.yolo-tree-meta.json` is present:
   - **Always protect:** any tree missing `.yolo-pack-complete` whose mirror lock (`packs/locks/<repo-slug>.lock`) is currently held or whose directory mtime is within the **1-hour in-flight staging grace**; any tree whose `last_used` (or mtime if absent) is within the **1-hour staging grace**; and any commit currently pinned in a readable user-scope `pack.lock`.
   - **Keep-N per group:** keep the **3 most recently used** complete trees (`PackTreeKeep = 3`, active + 2 prior revisions) per `(repo_slug, subdir_key)` group regardless of age.
   - **Age eviction:** evict trees beyond the newest 3 in their group once unused for **14 days** (`PackTreeMaxAge = 14 * 24 * time.Hour`), or immediately when a group exceeds a hard ceiling of **10 trees** (oldest-used first) so rapid branch-tracking commits cannot wait 14 days to shrink.
   - **Legacy trees (no `.yolo-tree-meta.json`):** treat as one conservative legacy bucket; protect any tree within the 1-hour mtime grace or named by a readable user-scope `pack.lock`, and evict legacy trees whose mtime is older than **14 days**. Deleting an unused checkout never loses history because `packs/mirrors/` retains the bare git objects and re-materializes any needed commit locally.
3. **Fail-closed retirement (effectful shell).** Before removing a candidate tree, acquire the per-deletion guard, re-check that the tree's mtime/`last_used` has not moved into the 1-hour grace window, and — when `repo_slug` is known — attempt a non-blocking `flock` on `packs/locks/<repo-slug>.lock` (skipping the tree if the mirror lock is held). If `packs/trees/` cannot be read, return `VerdictUnknown` and remove nothing (`P1`).

**Rejected alternatives:**

- *Global keep-N across all packs without repo grouping.* Rejected because one rapidly moving monorepo would evict the active trees of quieter packs.
- *Adding a per-tree `flock` held for container lifetime.* Rejected as unnecessary because running containers never mount `packs/trees/`; they mount their own staged copy in `agents/<cname>/pack-trees/`.

### 3.2 Lease-gated keep-3 retention for `host-floor/programs` and `host-trees` (`BGC-D2`)

[`jit-host-launches.md`](jit-host-launches.md#4-independent-gc-for-deselected-host_floor-entries-and-old-host-builds) (`JHL-D4`) establishes the exact liveness mechanism required to make host-side GC fail-closed: a `.lease` file inside each version directory (`host-floor/programs/<bin>/<version>/.lease` and `host-trees/<slug>/<version>/.lease`) on which `yolo host -- <cmd>` holds a shared `flock` (`LOCK_SH`, inherited across `exec`, never `O_CLOEXEC`).

This design refines `JHL-D4` with `YOLO-JAIL-17`'s rollback cushion and makes it independently shippable without waiting on [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1):

1. **Keep-3 rollback cushion (`HostSnapshotKeep = 3`).** For each binary under `host-floor/programs/<bin>/` and each slug under `host-trees/<slug>/`, automatic GC and quiet housekeeping always keep:
   - the active version (referenced by `records/<bin>.json` for `host-floor`, or linked by `host-skills-manifest.json` for `host-trees`),
   - any version whose `.lease` file cannot be acquired with non-blocking `LOCK_EX | LOCK_NB` (`EWOULDBLOCK` = live host session), and
   - the **2 newest superseded versions** by completion-marker/directory mtime (so active + 2 prior = **3 total** survive for rollback).
2. **Legacy pre-lease directories (`P1`).** Existing version directories created before `.lease` existed (such as the 61 historical snapshots on `terrapin`) have no `.lease` file. Automatic GC and quiet housekeeping **retain** legacy unleased directories rather than guessing host-session liveness. Explicit `yolo prune --apply` keeps its existing `PruneHostFloorRetained` / `PruneHostTrees` behavior (printing the running-session warning and removing unreferenced legacy versions so an operator can clear historical debt in one command).
3. **Fail-closed manifest and record reads.** If `records/<bin>.json` or `host-skills-manifest.json` exists and cannot be read or parsed, decline that family and remove nothing (`P1`).
4. **Accurate `yolo stores` reporting.** Update `stateReclaimers["host-floor"]` and `stateReclaimers["host-trees"]` in [`inventory.go`](../../internal/cli/stores/inventory.go) so both report their real reclaimers instead of stale prose or `none()`.

**Rejected alternatives:**

- *Deleting all unleased non-current versions immediately (`keep = 1`).* Rejected because `YOLO-JAIL-17` asks for active + 2–3 revisions and keeping 2 prior snapshots caps `host-floor/programs` to ~1–2 GiB while preserving fast rollback after a broken agent upgrade.
- *Guessing host-session liveness from `ps` or age alone for legacy unleased dirs in automatic GC.* Rejected because `P1` forbids age-based guessing when a long-lived `tmux` agent session can outlive any age window.

### 3.3 Intra-`<cname>` stale staging sweep under `agents/` (`BGC-D3`)

`PruneOrphanAgentStagingGuarded` ([`agentstaging.go`](../../internal/prune/agentstaging.go)) removes whole `<AgentsDir>/<cname>/` directories only after a container is both gone and untracked. When a workspace jail is killed abruptly (`SIGKILL`, OOM, host reboot) and later restarted under the same `<cname>`, old `pack-trees/<timestamp>-*`, `home/<id>`, and `.discard/<batch>` entries remain stranded inside the live `<cname>/` directory.

Add a sibling helper `PruneStaleAgentSubdirsGuarded` that sweeps inside each `<AgentsDir>/<cname>/` directory:

- **Fail-closed preconditions (`P1`).** Requires `liveKnown == true` (runtime enumerated live containers and their mount sources) and `sessionsKnown == true` (macos-user/host-services sessions enumerated). If either is unknown, decline and remove nothing.
- **Protected entries inside `<cname>/`:**
  - `<cname>/pack-trees/`: keep `.live`, `.live-launch`, the tree named by `.live` (and its `.forks.json` / `.digests.json` sidecars), any tree whose resolved path appears in a live container's mount sources, and any entry modified within the **1-hour grace floor**.
  - `<cname>/home/`: keep any skeleton whose resolved path appears in a live container's mount sources and any entry modified within the **1-hour grace floor**.
  - `<cname>/.discard/`: remove leftover discard batches modified more than **1 hour** ago (covering crashed `yolo internal discard-rm` processes).
- **Guarded deletion.** Each removal runs under the shared `prune.Guard`, re-checking `.live` and the 1-hour mtime floor before calling `packsrc.RemoveSealedSkillTree`.

**Rejected alternatives:**

- *Lowering the orphan whole-`<cname>` grace floor.* Rejected because it does not touch stranded subdirs inside still-live workspaces.

### 3.4 Lossless compaction and fail-closed orphan cleanup for `skill-imports/` (`BGC-D4`)

Each `<GlobalStorage>/skill-imports/<ws-hash>/` directory holds `objects.git` (an add-only bare git object store) and `records/<hex-handle>.json` ([`store.go`](../../internal/skillimports/store.go)). Today nothing ever compacts `objects.git` or removes partitions for deleted workspaces.

Add `PruneSkillImports` in `internal/prune/` (delegating lock acquisition to `internal/skillimports`):

1. **Workspace breadcrumb (`workspace.json`).** Whenever `skillimports.Store` writes a resolution record or initializes `objects.git`, atomically write `<store>/workspace.json` recording the resolved workspace path (`{"workspace": "<abs-path>"}`).
2. **Orphan workspace partition reclaim (fail-closed).** A `<ws-hash>/` partition is eligible for removal only when:
   - `workspace.json` is present and valid,
   - `os.Stat(workspacePath)` returns `fs.ErrNotExist` **and** `os.Stat(filepath.Dir(workspacePath))` succeeds (proving the workspace was deleted rather than living on an unmounted volume),
   - no live or tracked container matches `<ws-hash>`, and
   - the partition's newest file mtime is older than **14 days** (`SkillImportOrphanGrace = 14 * 24 * time.Hour`).
   Legacy partitions without `workspace.json` are retained automatically (`P1`) and still receive lossless object compaction below.
3. **Lossless `objects.git` compaction.** For every surviving partition whose `objects.git` exists, under the store's lock (skipping if busy), run `git --git-dir <objects.git> gc --auto --quiet --prune=14.days.ago` (keeping every commit referenced by any valid `records/*.json` via explicit keep refs or reachability check before pruning). If `records/` cannot be read, skip compaction for that partition (`P1`).
4. **Visibility.** Register `skill-imports` in `yolo prune` and `stateReclaimers` in [`inventory.go`](../../internal/cli/stores/inventory.go).

**Rejected alternatives:**

- *Inferring orphan partitions from mtime alone without `workspace.json`.* Rejected under `P1`: a quiet workspace with pinned skills may not refresh for months.

### 3.5 Wiring `flake-bundles`, `archive`, and `build-cache` into manual and automatic passes (`BGC-D5`)

Three families already have working reclaimers that are only half-wired:

- **`flake-bundles`:** Wire `flakebundle.ReapGuarded` into `yolo prune` / `yolo prune --apply` (using the same `LivePrefixSources` + `ProcessExes` liveness proof as the housekeeping slot, failing closed when either is unknown) and register `"flake-bundles"` in `stateReclaimers` ([`inventory.go`](../../internal/cli/stores/inventory.go)). Add an optional `keep` parameter (`FlakeBundleKeep = 3`: current symlink target + 2 newest non-current generations) so normal passes preserve a 2-generation rollback cushion while live mounts and running helper processes remain unconditionally protected.
- **`archive`:** Keep `PruneHostArchiveBuckets` (`hostArchiveKeep = 3` per stamped bucket, with unstamped `archive/config/` strictly exempt per [`OQ-CO7`](../reference/config-ownership.md#the-adoption-archive)) and wire it into quiet post-launch housekeeping (`reapSmallAutomaticClasses` / `runMacosUserHousekeeping`) and `storegc` under `prune.Guard`.
- **`build-cache`:** Wire `PurgeSealedBuildCache` (default 30-day age window, bounded 60-second / pass-budget walk) into quiet post-launch housekeeping (daily debounce) and `storegc`. Any future byte-cap rule decided under [OQ-GSM2](good-citizen-storage-management.md#OQ-GSM2) composes on top of this same family authority.

### 3.6 Deliberately unchanged families (`BGC-D6`)

Two directories named in `YOLO-JAIL-17` are intentionally not re-designed here:

- **`captures` (3.5 GiB):** Already fully designed in [`automatic-store-gc.md`](automatic-store-gc.md) (`GC-D1`–`GC-D4`: 24 GiB / 18 GiB byte budget, 1,000 / 750 key cap, 30d/7d age windows, cooperative retirement fence, durable pins). Its remaining operational gap — the no-op `cli.storeGCPass` stub — is closed by [`BGC-D7`](#BGC-D7).
- **`dev-bundles` (488 MiB):** Already bounded on Linux by `PruneDevBundles` (`DevBundleKeep = 3`, `DevBundleGrace = 1h`, liveness-gated across `just dev`, container housekeeping, and `yolo prune`). It joins `storeGCPass` in [`BGC-D7`](#BGC-D7) without changing its retention rules. (macOS process-start liveness remains an explicit OS decline via `DevBundleOSCanAnswer`.)

### 3.7 Unified `store-gc` coordinator and trigger matrix (`BGC-D7`)

Replace the no-op `cli.storeGCPass` stub in [`internal/cli/storegc.go`](../../internal/cli/storegc.go) with a real host-only coordinator pass invoking every bounded family authority in load-bearing order under `housekeepingPassLock` (non-blocking) and per-deletion `deletionGuard` (`P5`):

1. `FamilyImages` (`runtime-images`)
2. `FamilyImageRoots` (`image-gc-roots`, before store outputs)
3. `FamilyEmbeddedTrees` (`embedded-pack-trees`)
4. `FamilyPackTrees` (`pack-trees`, new — `BGC-D1`)
5. `FamilyHostFloor` (`host-floor`, new — `BGC-D2`)
6. `FamilyHostTrees` (`host-trees`, new — `BGC-D2`)
7. `FamilySkillImports` (`skill-imports`, new — `BGC-D4`)
8. `FamilyClasses` (`agents` orphan + intra-`<cname>` subdirs, `archive` stamped buckets, `build-cache`, `cache/`, `mise`, logs/pastes)
9. `FamilyGenerations` (`flake-bundles` + `dev-bundles`)
10. `FamilyCaptures` (`captures` superseded + resumable retirements)

**Trigger matrix:**

| Trigger | What runs | Notes |
| :--- | :--- | :--- |
| **`yolo prune` / `yolo prune --apply`** | Dry-run report / guarded execution of all families above | One deletion protocol (`P5`). Also cleans legacy pre-lease `host-floor` and `host-trees` versions with explicit warning. |
| **Post-launch housekeeping slot** (container after `frameReady` per [`CH-D4`](copier-cache-and-housekeeping-handoff.md#24-start-container-housekeeping-after-jail-readiness-ch-d4), `macos-user`, and `yolo apply` jail launches) | Bounded, debounced (24h per family) quiet pass via `runStorePass` | Never writes to terminal; logs to `<workspace>/.yolo/logs/housekeeping.log`; honors `YOLO_NO_AUTO_IMAGE_REAP`. |
| **Hourly `yolo internal store-gc`** ([`GC-D2`](automatic-store-gc.md#GC-D2)) | Bounded `storeGCPass` over all families above | Covers host-only (`yolo host`) workflows and idle hosts without requiring new launches or `yolo host apply`. |
| **`yolo host apply`** | **No destructive GC during render** | May emit a non-blocking coalesced `storegc` event; never deletes old versions or archives as a render side effect. |

---

## 4. Failure paths, concurrency, and observability

- **Degenerate inputs:** Missing store directories (`fs.ErrNotExist`) are quiet no-ops returning zero removed and `VerdictDone`. Empty directories are no-ops. Unreadable directories or corrupt JSON sidecars/manifests return `VerdictUnknown` and delete nothing (`P1`).
- **Concurrency and lock order:** Stable lock hierarchy across every pass: `housekeepingPassLock` (non-blocking) → per-deletion `housekeeping.lock` (`deletionGuard`) → family-specific lock (`packs/locks/<repo-slug>.lock`, `<version>/.lease`, or `skillimports` `DirectoryLock`). Busy locks defer the entry or pass without failing the caller.
- **Interrupted passes:** Every reclaimer removes one complete directory at a time and stamps its debounce file only after the pass completes, matching `housekeeping.go`'s restartability invariant.
- **Forbidden behavior:** Never delete `archive/config/`, `packs/mirrors/`, or legacy unleased `host-floor`/`host-trees` dirs during automatic passes; never write to stdout/stderr from the post-launch housekeeping slot; never fail a launch or `yolo apply` because a GC pass deferred or declined.
- **Observable outcomes:** `yolo stores` reports a real `Reclaimer` (never `none()`) for `packs/trees`, `host-floor`, `host-trees`, `skill-imports`, and `flake-bundles`; `yolo prune` dry-run lists candidate bytes and counts per family (or explicit `skipped — <reason>` on unknown liveness); `housekeeping.log` and `store-gc/state.json` record per-family verdicts (`done`, `unknown`, `skipped`, `failed`).

---

## 5. Open Questions

None. Every decision is settled in [§6](#6-decision-ledger) as a designer decision grounded in `YOLO-JAIL-17`, [`GC-D1`](automatic-store-gc.md#GC-D1), [`P1`–`P6`](automatic-store-gc.md#safety-before-recurrence), and the 2026-12-09 host-launch principle ([`jit-host-launches.md`](jit-host-launches.md#1-principle-and-boundaries)); the owner may overturn any of them.

---

## 6. Decision Ledger

All `BGC-D*` rows below are **designer's decisions** (from operator request `YOLO-JAIL-17`, 2026-12-11); none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BGC-D1"></a>`BGC-D1` | **Designer's decision (reversible by owner):** Bound `packs/trees/` with a lightweight `.yolo-tree-meta.json` sidecar (`repo_slug`, `subdir_key`, `last_used`), keeping active/1h-grace/pinned trees plus the newest 3 revisions per `(repo_slug, subdir_key)` (`PackTreeKeep = 3`), evicting beyond 3 after 14 days unused (or above a hard ceiling of 10 per group), and sweeping legacy sidecar-less trees past 14 days unused, fail-closed under mirror locks (`P1`). | 2026-12-11 | [§3.1](#31-bounded-keep-n-and-age-gc-for-packstrees-bgc-d1) | No |
| <a id="BGC-D2"></a>`BGC-D2` | **Designer's decision (reversible by owner):** Combine `JHL-D4`'s per-version `.lease` `flock` (inherited across `exec`) on `host-floor/programs/<bin>/<version>/` and `host-trees/<slug>/<version>/` with a keep-3 rollback cushion (`HostSnapshotKeep = 3`, active + 2 prior) in automatic GC and quiet housekeeping, retaining legacy pre-lease directories automatically (`P1`) while keeping explicit `yolo prune --apply` cleanup, and updating `stateReclaimers` in `inventory.go`. | 2026-12-11 | [§3.2](#32-lease-gated-keep-3-retention-for-host-floorprograms-and-host-trees-bgc-d2) | No |
| <a id="BGC-D3"></a>`BGC-D3` | **Designer's decision (reversible by owner):** Add fail-closed intra-`<cname>` sweep `PruneStaleAgentSubdirsGuarded` under `agents/<cname>/` reclaiming crashed-launch `pack-trees/<old>`, `home/<old>`, and `.discard/<old>` past a 1-hour grace floor while preserving `.live`, mounted paths, and unknown runtime states (`P1`). | 2026-12-11 | [§3.3](#33-intra-cname-stale-staging-sweep-under-agents-bgc-d3) | No |
| <a id="BGC-D4"></a>`BGC-D4` | **Designer's decision (reversible by owner):** Record `workspace.json` in `skill-imports/<ws-hash>/`, run lossless `git gc --auto --quiet --prune=14.days.ago` on `objects.git` preserving all recorded commits, and reclaim orphan partitions only when `workspace.json` proves the workspace is `ENOENT` (with accessible parent) and no live/tracked container matches (`P1`). | 2026-12-11 | [§3.4](#34-lossless-compaction-and-fail-closed-orphan-cleanup-for-skill-imports-bgc-d4) | No |
| <a id="BGC-D5"></a>`BGC-D5` | **Designer's decision (reversible by owner):** Wire `flakebundle.ReapGuarded` (with `FlakeBundleKeep = 3` rollback cushion) into `yolo prune` and `inventory.go`, and wire `PruneHostArchiveBuckets` (`keep = 3`, `archive/config/` exempt) and `PurgeSealedBuildCache` (30-day age window) into quiet post-launch housekeeping and `storegc`. | 2026-12-11 | [§3.5](#35-wiring-flake-bundles-archive-and-build-cache-into-manual-and-automatic-passes-bgc-d5) | No |
| <a id="BGC-D6"></a>`BGC-D6` | **Designer's decision (reversible by owner):** Do not re-design `captures` (owned by [`automatic-store-gc.md`](automatic-store-gc.md), `GC-D1`–`GC-D4`) or `dev-bundles` (already bounded to `DevBundleKeep = 3` + 1h grace + liveness on Linux); both join the unified `storeGCPass` coordinator unchanged. | 2026-12-11 | [§3.6](#36-deliberately-unchanged-families-bgc-d6) | No |
| <a id="BGC-D7"></a>`BGC-D7` | **Designer's decision (reversible by owner):** Replace the no-op `cli.storeGCPass` stub in `internal/cli/storegc.go` with the unified host coordinator pass executing all bounded families under `housekeepingPassLock` and `deletionGuard` (`P5`), without coupling destructive GC to `yolo host apply` rendering. | 2026-12-11 | [§3.7](#37-unified-store-gc-coordinator-and-trigger-matrix-bgc-d7) | No |

---

## 7. Queue hand-off

### Add bounded GC for pack trees and skill imports

Global pack checkouts and workspace skill-import object stores currently grow without any upper bound because neither store has a reclaimer, causing busy hosts to accumulate tens of gigabytes of obsolete commit checkouts and unreachable git objects. Adding lightweight usage and workspace breadcrumbs alongside fail-closed keep-3 and age-based reclaimers bounds both stores automatically while protecting active launches, pinned commits, and workspaces on unmounted volumes.

- **Outcomes:**
  - Record per-tree usage metadata on pack checkout and resolve hits, and prune obsolete pack commit trees while keeping active, pinned, in-grace, and newest-3 revisions per repository.
  - Compact skill-import git object stores losslessly and remove orphan workspace import partitions only when the recorded workspace path is confirmed deleted.
  - Surface both reclaimers in manual dry-run and apply pruning and in store inventory reporting.
- **Agent Details:**
  - **Ref:** [`docs/design/bounded-pack-and-snapshot-gc.md#31-bounded-keep-n-and-age-gc-for-packstrees-bgc-d1`](bounded-pack-and-snapshot-gc.md#31-bounded-keep-n-and-age-gc-for-packstrees-bgc-d1), [`#34-lossless-compaction-and-fail-closed-orphan-cleanup-for-skill-imports-bgc-d4`](bounded-pack-and-snapshot-gc.md#34-lossless-compaction-and-fail-closed-orphan-cleanup-for-skill-imports-bgc-d4), [`bounded-pack-and-snapshot-gc-plan.md`](bounded-pack-and-snapshot-gc-plan.md) (Task `t1`).
  - **Where:** `internal/packsrc/store.go`, `internal/prune/packtrees.go`, `internal/prune/packtrees_test.go`, `internal/skillimports/store.go`, `internal/prune/skillimports.go`, `internal/prune/skillimports_test.go`, `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go`.
  - **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/packsrc ./internal/skillimports ./internal/prune ./internal/cli/stores -run 'TestPackTree|TestPrunePackTrees|TestSkillImport|TestPruneSkillImports|TestEveryNamedReclaimerExists'`

<!-- tillr: item id="item-build-packs-trees-and-skill-imports-gc" seat="build" paths="internal/packsrc/store.go,internal/prune/packtrees.go,internal/prune/packtrees_test.go,internal/skillimports/store.go,internal/prune/skillimports.go,internal/prune/skillimports_test.go,internal/prune/prunecmd.go,internal/cli/stores/inventory.go" from="item-idea-111bb45699" prose="2" -->

- **c1:** Write and coalesce `.yolo-tree-meta.json` (`repo_slug`, `subdir_key`, `last_used`) on `packsrc.Store` materialize/resolve hits, and implement `prune.PrunePackTrees` keeping active/1h-grace/pinned trees plus `PackTreeKeep = 3` per group, evicting past 14 days unused (or above 10 per group) and legacy trees past 14 days, fail-closed under mirror locks (`BGC-D1`).
- **c2:** Write `workspace.json` on `skillimports.Store` writes and implement `prune.PruneSkillImports` running lossless `git gc --auto --quiet --prune=14.days.ago` on `objects.git` and reclaiming orphan partitions only when `workspace.json` proves `ENOENT` with an accessible parent and no matching live/tracked container (`BGC-D4`).
- **c3:** Wire `PrunePackTrees` and `PruneSkillImports` into `yolo prune` (dry-run, `--apply`, and JSON output) and register both in `stateReclaimers` in `internal/cli/stores/inventory.go` (`BGC-D1`, `BGC-D4`).
- **c4:** Add unit tests pinning keep-3 retention, 14-day age eviction, hard-ceiling-10 eviction, 1h staging grace, held mirror lock skip, unreadable-dir fail-closed decline, lossless `objects.git` compaction, and unmounted-parent protection.

### Add lease-gated GC for host snapshots and agent staging

Historical host-floor agent snapshots and patched-extension builds accumulate tens of gigabytes because host launches hold no process-level liveness lease, while crashed container launches leave stale pack trees and home skeletons stranded inside still-active agent staging directories. Adding kernel-enforced version leases with a keep-3 rollback cushion and sweeping stale subdirectories inside live agent staging roots lets automatic maintenance reclaim obsolete snapshots safely without disrupting running sessions.

- **Outcomes:**
  - Hold shared per-version leases across host agent execution so automatic maintenance can reclaim superseded host-floor programs and patched-extension builds beyond the newest three revisions while keeping legacy unleased directories safe for manual pruning.
  - Reclaim crashed-launch pack trees, home skeletons, and discard batches stranded inside active container staging directories whenever they are unmounted, unreferenced, and past the one-hour grace floor.
  - Report the real reclaimers for host-floor and host-trees in store inventory output.
- **Agent Details:**
  - **Ref:** [`docs/design/bounded-pack-and-snapshot-gc.md#32-lease-gated-keep-3-retention-for-host-floorprograms-and-host-trees-bgc-d2`](bounded-pack-and-snapshot-gc.md#32-lease-gated-keep-3-retention-for-host-floorprograms-and-host-trees-bgc-d2), [`#33-intra-cname-stale-staging-sweep-under-agents-bgc-d3`](bounded-pack-and-snapshot-gc.md#33-intra-cname-stale-staging-sweep-under-agents-bgc-d3), [`bounded-pack-and-snapshot-gc-plan.md`](bounded-pack-and-snapshot-gc-plan.md) (Task `t2`).
  - **Where:** `internal/hostfloor/ensure.go`, `internal/hostfloor/reconcile.go`, `internal/cli/hosttrees.go`, `internal/cli/host.go`, `internal/prune/hostfloor.go`, `internal/prune/hosttrees.go`, `internal/prune/agentstaging.go`, `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go`. This item is code-only and scoped strictly to those Go packages — it does not edit `docs/design/bounded-pack-and-snapshot-gc.md`, so frontmatter `next:`, `**Status:**`, the [§2](#2-current-state-of-every-directory-in-yolo-jail-17) pre-landing directory-state table (`host-floor/programs` and `host-trees` rows), and the `BGC-D2` and `BGC-D3` Decision Ledger `Built` rows (`No`) intentionally remain pre-landing on the code-only candidate branch (including when the item marker is retired during candidate preparation) and update in a post-landing doc commit once on trunk (not a `stale-built-status` defect on the build branch).
  - **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/hostfloor ./internal/prune ./internal/cli ./internal/cli/stores -run 'TestHostFloor|TestPruneHostFloor|TestPruneHostTrees|TestPruneStaleAgentSubdirs|TestEveryNamedReclaimerExists'`

<!-- tillr: item id="item-build-host-snapshots-and-agents-gc" seat="build" paths="internal/hostfloor/ensure.go,internal/hostfloor/reconcile.go,internal/cli/hosttrees.go,internal/cli/host.go,internal/prune/hostfloor.go,internal/prune/hosttrees.go,internal/prune/agentstaging.go,internal/prune/prunecmd.go,internal/cli/stores/inventory.go" from="item-idea-111bb45699" prose="2" -->

- **c1:** Create per-version `.lease` files in newly materialized `host-floor/programs/<bin>/<version>/` and `host-trees/<slug>/<version>/` directories and hold inherited shared `flock` descriptors (`LOCK_SH`, non-`O_CLOEXEC`) across `yolo host -- <cmd>` execution (`BGC-D2`).
- **c2:** Add lease-gated automatic reclaim functions for `host-floor` and `host-trees` keeping the active version, any `EWOULDBLOCK`-leased version, and 2 prior revisions (`HostSnapshotKeep = 3`), while retaining legacy pre-lease directories in automatic mode and preserving explicit `yolo prune --apply` legacy cleanup (`BGC-D2`).
- **c3:** Implement `prune.PruneStaleAgentSubdirsGuarded` sweeping stale `pack-trees/<old>`, `home/<old>`, and `.discard/<old>` inside active `<AgentsDir>/<cname>/` dirs past a 1-hour grace floor, preserving `.live` and live container mounts and failing closed when runtime or session liveness is unknown (`BGC-D3`).
- **c4:** Wire `PruneStaleAgentSubdirsGuarded` into `yolo prune` and update `stateReclaimers["host-floor"]` and `stateReclaimers["host-trees"]` in `internal/cli/stores/inventory.go` (`BGC-D2`, `BGC-D3`).
- **c5:** Add unit tests pinning inherited-lease protection (`EWOULDBLOCK`), keep-3 rollback retention, legacy pre-lease retention in automatic mode, unreadable manifest/record fail-closed decline, and intra-`<cname>` `.live`/mounted/grace protection.

### Route bounded store reclaimers through prune and store-GC

Even after individual store reclaimers exist, disk usage keeps climbing when flake bundles are absent from manual pruning, host archives and sealed build caches run only on manual commands, and the scheduled store-GC entrypoint remains a no-op stub. Wiring every bounded family into manual pruning, quiet post-launch housekeeping, and the unified store-GC coordinator ensures global storage stays bounded automatically across both container and host-only workflows.

- **Outcomes:**
  - Expose flake-bundle generation reaping with a keep-3 rollback cushion in manual pruning and store inventory reporting.
  - Run stamped host-archive pruning (preserving adoption backups), sealed build-cache age pruning, pack-tree pruning, lease-gated host-snapshot pruning, skill-import cleanup, and intra-container agent staging cleanup in quiet post-launch housekeeping.
  - Replace the no-op scheduled store-GC pass with the unified coordinator executing every bounded family authority under the shared pass lock and per-deletion guard.
- **Agent Details:**
  - **Ref:** [`docs/design/bounded-pack-and-snapshot-gc.md#35-wiring-flake-bundles-archive-and-build-cache-into-manual-and-automatic-passes-bgc-d5`](bounded-pack-and-snapshot-gc.md#35-wiring-flake-bundles-archive-and-build-cache-into-manual-and-automatic-passes-bgc-d5), [`#37-unified-store-gc-coordinator-and-trigger-matrix-bgc-d7`](bounded-pack-and-snapshot-gc.md#37-unified-store-gc-coordinator-and-trigger-matrix-bgc-d7), [`bounded-pack-and-snapshot-gc-plan.md`](bounded-pack-and-snapshot-gc-plan.md) (Task `t3`).
  - **Where:** `internal/flakebundle/flakebundle.go`, `internal/storegc/families.go`, `internal/cli/storegc.go`, `internal/cli/run/housekeeping.go`, `internal/cli/run/storefamilies.go`, `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go`.
  - **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/flakebundle ./internal/storegc ./internal/prune ./internal/cli ./internal/cli/run ./internal/cli/stores -run 'TestFlakeBundle|TestStoreGC|TestHousekeeping|TestPrune|TestEveryNamedReclaimerExists'`

<!-- tillr: item id="item-build-storegc-bounded-families-wiring" seat="build" paths="internal/flakebundle/flakebundle.go,internal/storegc/families.go,internal/cli/storegc.go,internal/cli/run/housekeeping.go,internal/cli/run/storefamilies.go,internal/prune/prunecmd.go,internal/cli/stores/inventory.go" from="item-idea-111bb45699" prose="2" -->

- **c1:** Add keep-3 rollback cushion (`FlakeBundleKeep = 3`, preserving current + 2 newest + live mounts/procs + 1h grace) to `flakebundle.ReapGuarded`, wire it into `yolo prune` (dry-run, `--apply`, JSON), and register `"flake-bundles"` in `stateReclaimers` (`BGC-D5`).
- **c2:** Wire `PruneHostArchiveBuckets` (`keep = 3`, `archive/config/` exempt), `PurgeSealedBuildCache` (30d age window), `PrunePackTrees`, `PruneSkillImports`, `PruneStaleAgentSubdirsGuarded`, and lease-gated `host-floor` / `host-trees` passes into quiet post-launch housekeeping (`housekeeping.go` / `storefamilies.go`) with per-family 24h debounces (`BGC-D5`, `BGC-D7`).
- **c3:** Register `FamilyPackTrees`, `FamilyHostFloor`, `FamilyHostTrees`, and `FamilySkillImports` in `internal/storegc/families.go` and replace the no-op `cli.storeGCPass` stub in `internal/cli/storegc.go` with the unified host coordinator pass executing all bounded families under `housekeepingPassLock` and `deletionGuard` (`BGC-D7`).
- **c4:** Add call-site tests pinning that `yolo internal store-gc` executes the unified coordinator pass (isolated per family so one `VerdictUnknown` never blocks sibling families), that `archive/config/` is never touched by automatic passes, and that `yolo host apply` never performs destructive GC during render.
