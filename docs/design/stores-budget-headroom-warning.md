---
title: "Per-store advisory budgets and owner-attributed low-headroom warnings in yolo stores"
date: 2026-12-24
status: draft
stage: DESIGN
next: "Rule OQ-SB1 and OQ-SB2 — per-store advisory budgets and low-headroom warning delivery wait on them"
tags: [design, storage, stores, disk-footprint, housekeeping]
summary: "Adds optional user-scope advisory per-store budgets in yolo stores, owner-attributed low-headroom warnings probed in the housekeeping slot without deleting non-yolo bytes, and machine-readable headroom and over-budget fields in yolo stores --json."
vantage:
  status-chip: true
design-audit:
  content-sha256: "eecdf6b78dd7148b9de5954e895df203c11a6ef251cc771673e76acc594b87ea"
  open-oqs:
    - OQ-SB1
    - OQ-SB2
---

# `yolo stores` should name over-budget stores and warn on low headroom without touching non-yolo bytes

**Status:** 2026-12-24. Nothing built. Evidence verified at `5828f26f1`.

> **In short.** When a host disk approaches full, operators need to know which stores exceeded their intended size, who owns each large store, and the single command that reclaims it — including host-aliased stores like `pants/lmdb_store` and non-yolo container images that yolo must never delete. Adding advisory per-store budgets, a cheap housekeeping-slot headroom probe backed by a bounded inventory snapshot (with an on-trigger bounded probe when no recent snapshot exists), and additive `yolo.stores/1` JSON fields closes that visibility gap without introducing destructive byte ceilings or a second daemon.

**Why it matters.** `yolo stores` already measures both yolo-owned stores and non-yolo stores (`SectionAlias`, `images.other`), but it neither flags stores above a user's threshold nor warns when filesystem free space drops below a safe floor — so multi-tens-of-gigabyte growth goes unnoticed until builds fail with `ENOSPC`.

**The shape.** A pure budget evaluator, a per-row ownership and reclaim-command derivation shared across all store sections, and a pure headroom-warning planner over `statfs` observations plus a compact `<state>/stores/latest.json` snapshot (or a 1.5 s on-trigger probe when low headroom hits without a fresh snapshot), wired into `yolo stores` (text + JSON) and the post-attach housekeeping slot.

**Cost.** Amends [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) if user-scope advisory budget keys are approved ([OQ-SB1](#OQ-SB1)), adds static `ReclaimCommand` metadata to `hostcas.Store` and `Reclaimer`, adds one compact snapshot file (`<state>/stores/latest.json`) written by `yolo stores`, and adds one small machine-wide warning snapshot (`<state>/build/headroom-warning.json`) written by the housekeeping slot.

**Start at [§3](#3-architecture-pure-planning-effectful-shell-and-data-contracts)** for the budget, ownership, headroom, and JSON contracts; [§4](#4-open-questions) holds the two rulings owed before planning.

**Needs your ruling:** [OQ-SB1](#OQ-SB1), [OQ-SB2](#OQ-SB2).

**Reads with:** [`stores-budget-headroom-warning-plan.md`](stores-budget-headroom-warning-plan.md) (the implementation plan's seed — incomplete while [OQ-SB1](#OQ-SB1) and [OQ-SB2](#OQ-SB2) are open), [`disk-footprint.md`](../reference/disk-footprint.md) (the standing [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) and [`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way) rulings), [`automatic-store-gc.md`](automatic-store-gc.md) (the shared `FreeThreshold` pressure formula), [`good-citizen-storage-management.md`](good-citizen-storage-management.md) (sibling storage-tiering and workspace-visibility design), and [`item-idea-0f56afa2f5.txt`](../intake/item-idea-0f56afa2f5.txt) (saved idea brief).

---

## 1. Defined terms, non-goals, and standing invariants

Three terms anchor this design:

- **Advisory store budget** *(coined here)* — a user-configured byte limit attached to a store key that annotates `yolo stores` output (`over` / `under` / `unknown`) and JSON reports, and never triggers automatic deletion or eviction.
- **Filesystem headroom** *(coined here)* — the available free bytes reported by `statfs` on a mounted filesystem holding one or more inventoried stores, compared against a free-space floor.
- **Store owner** *(coined here)* — the party responsible for reclaiming a store: `"yolo"` (`VerdictYolo`), `"host (<tool-or-runtime>)"` for non-yolo stores (`VerdictNotOurs`, covering both host-aliased tool caches in `hostcas.Stores` and non-yolo container images in `images.other`), or `"user"` for unowned yolo-adjacent trees (`VerdictHuman`).

Five standing invariants constrain every option below:

1. **Never delete non-yolo bytes ([`SB-D1`](#SB-D1)).** Every store with `VerdictNotOurs` — both host-aliased caches in [`hostcas.go`](../../internal/hostcas/hostcas.go) (including `pants/lmdb_store`) and non-yolo container runtime images (`images.other` in [`inventory.go`](../../internal/cli/stores/inventory.go)) — is strictly read-only for yolo. Budgets and low-headroom warnings name the owner and the owner's reclaim command and never invoke it.
2. **User-scope configuration only ([`SB-D2`](#SB-D2)).** Any budget or headroom-floor setting lives exclusively in `~/.config/yolo-jail/config.toml` and is refused in workspace, pack, and assembled configs, matching [`GSM-D1`](good-citizen-storage-management.md#GSM-D1) and [`STR-D1`](../reference/shared-tool-store-relocation.md#STR-D1). Workspace configs are jail-editable and must not alter host storage alerts.
3. **Honest sizing discipline ([`SB-D3`](#SB-D3)).** Every byte figure carries its `Sizing` provenance (`measured`, `partial`, `cached`, `absent`, `unknown`). A `partial` walk is a lower bound and never reports `"under"` a budget; an `unknown` size is never treated as zero; and any on-trigger probe in the housekeeping slot stays strictly within `HousekeepingSlotBudget` (3 seconds) and marks truncated walks `partial`.
4. **One writer per state file ([`SB-D4`](#SB-D4)).** `yolo stores` remains the sole writer of `<state>/stores/<key>.samples` ([`ledger.go`](../../internal/cli/stores/ledger.go)) and `<state>/stores/latest.json` (both gated on `!NoRecord`). The housekeeping slot is the sole writer of `<state>/build/headroom-warning.json` and writes `<workspace>/.yolo/logs/housekeeping.log` only through its existing root-scoped log opener.
5. **No second daemon or timer ([`SB-D5`](#SB-D5)).** Headroom probing runs in the existing post-attach housekeeping slot ([`housekeeping.go`](../../internal/cli/run/housekeeping.go)) and on demand in `yolo stores`, introducing no new background daemon or cron job.

**Non-goals:** automatic budget-driven eviction (reclaim policy stays with [`disk-footprint.md`](../reference/disk-footprint.md) and [`good-citizen-storage-management.md`](good-citizen-storage-management.md)); scanning arbitrary non-yolo host directories outside the stores `yolo stores` already inventories; and changing `yolo stores`'s exit code (it always exits `0` on any complete or partial inventory, even when stores are over budget or headroom is low).

## 2. What exists today and where it stops

At `5828f26f1`, three pieces already exist and two standing rulings collide with a naive reading of the saved idea:

1. **Inventory and sample ledger (`internal/cli/stores`).** [`stores.go`](../../internal/cli/stores/stores.go), [`inventory.go`](../../internal/cli/stores/inventory.go), [`render.go`](../../internal/cli/stores/render.go), and [`ledger.go`](../../internal/cli/stores/ledger.go) inventory yolo's state dir, shared cache, host-aliased caches (`SectionAlias`, including `pants-lmdb-store` labeled `pants/lmdb_store`), container images (`images.yolo`, `images.untagged`, `images.other`), volumes, tool disks, workspace trees, and Nix outputs, recording up to 30 dated `(at, sizing, bytes, count)` samples per store key and emitting `yolo.stores/1` JSON. Today `Store` has no `budget`, `owner`, or `reclaim_command` field, `Report` has no filesystem `headroom` summary, and the sample ledger does not store path, device ID, owner, or aggregate-row metadata.
2. **Free-space pressure math (`internal/storegc`).** [`policy.go`](../../internal/storegc/policy.go) already defines `DefaultPolicy().FreeThreshold(capacity) = max(2 GiB, min(10 GiB, 5% of capacity))` and [`maintenance.go`](../../internal/cli/stores/maintenance.go) already renders capture-store free space. That threshold is scoped to capture-store GC and does not surface top stores across yolo and non-yolo caches.
3. **Housekeeping slot and "measure late, offer early" (`internal/cli/run`).** [`housekeeping.go`](../../internal/cli/run/housekeeping.go) runs after container attach under a 3-second `HousekeepingSlotBudget` (with `capBudgetToSlot` bounding slot walks) and **never writes to the terminal** (`housekeepingNote` logs only to `.yolo/logs/housekeeping.log` because `stdout` and `stderr` belong to the attached agent's PTY per [`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way)). [`offer.go`](../../internal/cli/run/offer.go) bridges that gap by having the slot write dated measurements to `<state>/build/` so the *next* launch displays its notice before attaching.

Those facts create two explicit collisions that only the owner can settle in [§4](#4-open-questions):

- **Collision with [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way):** that ruling forbade any byte-budget key (reaffirmed as *"still with no byte-budget config key"* when [`OQ-GSM2`](good-citizen-storage-management.md#OQ-GSM2) added a built-in shared-cache cap). Configurable advisory per-store budgets require narrowing [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) to forbid *eviction* byte-budget keys while permitting *advisory* visibility budgets ([OQ-SB1](#OQ-SB1)).
- **Collision with [`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way) / `housekeepingNote`:** printing a low-headroom warning directly from the post-attach housekeeping goroutine corrupts the running agent's TUI. The owner must choose between the existing pre-attach next-launch delivery pattern and log/`yolo stores`-only surfacing ([OQ-SB2](#OQ-SB2)).

## 3. Architecture: pure planning, effectful shell, and data contracts

Every state mutation is split into a pure decision function (unit-tested with injected clocks, `statfs` readings, and snapshot entries) and a thin effectful shell.

### 3.1 Per-store advisory budgets and `yolo stores` rendering (`SB-D6`)

Subject to [OQ-SB1](#OQ-SB1), `~/.config/yolo-jail/config.toml` accepts a user-scope `[stores]` table:

```toml
[stores]
headroom_floor = "10 GiB"   # optional; omit to use storegc.DefaultPolicy().FreeThreshold(capacity)

[stores.budgets]
"alias.pants-lmdb-store" = "10 GiB"
"cache.uv" = "5 GiB"
```

- **Key matching and degenerate inputs:** Budget keys match `Store.Key` (the stable ledger key) or, as a convenience alias, `Store.Name` (such as `pants/lmdb_store`); if both match one row, exact `Store.Key` wins. Byte quantities parse IEC/SI suffixes (`MiB`, `GiB`, `TiB`, `MB`, `GB`, or integer bytes). A zero, negative, or unparseable quantity is refused at config load with a clear next step (`yolo config set --user`). A budget whose store key is absent from the current inventory is accepted silently as dormant so a fresh machine's config never fails.
- **Pure evaluator `EvaluateBudget(sizing, bytes, limitBytes)`:**
  - `SizingMeasured`: `"over"` when `bytes > limitBytes` (`over_bytes = bytes - limitBytes`), else `"under"` (`over_bytes = 0`).
  - `SizingPartial`: `"over"` when `bytes > limitBytes` (the lower bound already exceeds the budget), else `"unknown"` (never falsely `"under"` on an incomplete walk).
  - `SizingAbsent`: `"under"` (`0 <= limitBytes`).
  - `SizingUnknown`: `"unknown"`.
  - `SizingCached`: same rule as `SizingMeasured`, preserving the `cached` provenance on the row.
- **Text rendering:** When a store has a configured budget, `yolo stores` shows the budget and status beside size and growth (for example `pants/lmdb_store 29.7 GiB, budget 10 GiB, over` in the table/summary and a concise over-budget summary line under the header when `over_budget_count > 0`). When no budgets are configured, the existing table columns stay unchanged so unconfigured users pay zero visual noise.

*Rejected alternative:* **enforcing per-store budgets as automatic eviction ceilings** was rejected because it contradicts [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) (thrashing rebuilds on active caches) and cannot apply to `VerdictNotOurs` host stores anyway.

### 3.2 Store ownership and per-row reclaim-command derivation (`SB-D7`)

Every inventoried `Store` carries an explicit `Owner` and `ReclaimCommand`, derived per row from the row's own `Reclaimer`, `hostcas.Store`, or runtime metadata — **never** by mapping every `VerdictYolo` row blindly to `yolo prune --apply`. An empty `ReclaimCommand` (`""`, omitted in JSON; rendered as `none` in text) is an explicit first-class outcome whenever a store is self-bounded, lifecycle-managed, or has no single safe command.

To keep `Trigger` prose and `ReclaimCommand` from drifting, `Reclaimer` carries a structured `Command` field set beside `Trigger` at each row's definition site in [`inventory.go`](../../internal/cli/stores/inventory.go). A row receives a `yolo prune` command **only** when `yolo prune` actually runs its reclaimer:

| Store class | `owner` | `reclaim_command` derivation |
| :--- | :--- | :--- |
| `VerdictYolo` — rows wired into `yolo prune` | `"yolo"` | From `Reclaimer.Command`: `"yolo prune --apply"` for default passes; `"yolo prune --apply --purge-heavy-caches"` for [`CachePurgeHeavySubdirs`](../../internal/prune/cachepurge.go) (`cache.ms-playwright`, `cache.huggingface`); and on `macos-user` the container-setup form already carried by `onMacosUserContainerPass`, `storeOutputReclaimer`, and `cacheStores`'s `copilot` row (e.g. `"YOLO_SETUP=podman-self yolo prune --apply"` or `"YOLO_SETUP=apple-container-self yolo prune --apply"`). |
| `VerdictYolo` — self-bounded, live-lifecycle, or non-prune-wired rows (`Reclaimer.Func == ""`, `volumes.scratch.live`, or `tap-programs`) | `"yolo"` | **Empty (`""`)** — explicitly no manual reclaim command. Covers `state.broker` (audit log rotated by its writer; `yolo prune` never touches it), `state.stores` (sample ledger bounded to `MaxSamples = 30`), `state.model-menus` (self-bounded by `yolo host --`), `volumes.scratch.live` (removed by the launcher's detached remover on jail exit), and `tap-programs` (`tapprograms.Reap`, trigger `"tap-store retention"`, which `yolo prune` does not invoke). |
| `VerdictNotOurs` — host-aliased tool caches (`SectionAlias`, [`hostcas.Stores`](../../internal/hostcas/hostcas.go)) | `"host (" + store.Tool + ")"` | Static `ReclaimCommand` field on `hostcas.Store`, expanding `<path>` to the resolved host path where the tool has no dedicated prune subcommand for that exact directory: `pants-lmdb-store` → `"rm -rf <path>"`, `npm-cacache` → `"npm cache clean --force"`, `pnpm-store` → `"pnpm store prune"`, `pnpm-cache` → `"rm -rf <path>"` (`pnpm store prune` only prunes the content store, not `$XDG_CACHE_HOME/pnpm`), `yarn-cache` → `"yarn cache clean"`, `pip-cache` → `"pip cache purge"`, `uv-cache` → `"uv cache clean"`, `go-build-cache` → `"go clean -cache"`, `go-mod-cache` → `"go clean -modcache"`, `cargo-registry` → `"rm -rf <path>"`, `mise-downloads` → `"rm -rf <path>"` (not `mise cache clear`, which deletes `MISE_CACHE_DIR` rather than the aliased `MISE_DATA_DIR/downloads` directory). |
| `VerdictNotOurs` — non-yolo container images (`images.other` in `SectionImages`) | `"host (" + rt + ")"` | **Empty (`""`)** — explicitly no single safe command. `images.other` holds only named non-yolo images (`podman image prune` without `-a` only removes dangling images counted under `images.untagged`, and `-a` would also delete unused yolo images). When `rt == "podman"`, the row note advises removing chosen images with `podman image rm <image>`. |
| `VerdictHuman` — user-decided rows | `"user"` | Explicit per-row command where a single safe command is already documented on the row (`images.untagged` → `"podman image prune"`, `setups.<hash>` → `"yolo prune --workspace-setups-age <days> --apply"`, `unifiedhome.<hash>` → `"yolo prune --workspace-unified-home-age <days> --apply"`, `podman.yolo-workloads` → `"podman machine rm yolo-workloads"`, `nix.stream` → `"nix store gc"`, or `"yolo durable prune --apply"` for `durable.<hash>` once [`GSM-D6`](good-citizen-storage-management.md#GSM-D6) ships); otherwise **empty (`""`)** (e.g. `durable.<hash>` today, uncovered `cache/*` subdirs, and root-owned legacy macOS trees). |

Unit tests pin every invariant of this table: every `hostcas.Store` declares a non-empty `Tool` and `ReclaimCommand` that never names `yolo prune`; every row emitting a `yolo prune` `reclaim_command` has its reclaimer actually invoked by `yolo prune` (catching both `Reclaimer.Func == ""` and non-prune-wired reclaimers like `tap-programs`'s `tapprograms.Reap`); `images.other` emits an empty `reclaim_command`; and every heavy cache subdir in `prune.CachePurgeHeavySubdirs` emits `--purge-heavy-caches`.

### 3.3 Low-headroom probe, snapshot metadata, and warning lifecycle (`SB-D8`)

#### Inventory snapshot metadata (`<state>/stores/latest.json`)

The existing `<state>/stores/<sanitized-key>.samples` files ([`ledger.go`](../../internal/cli/stores/ledger.go)) record only `<RFC3339> <sizing> <bytes> <count>` for growth rates and intentionally lack path, filesystem device ID, owner, reclaim command, and aggregate-row flags. Rather than changing the `.samples` line format, `yolo stores` (inside `record()`, gated on `!NoRecord`) atomically writes one compact companion file, `<state>/stores/latest.json` (`schema: "yolo.stores.snapshot/1"`, ~3–5 KiB, temp-file + rename):

- **Per-entry fields (`SnapshotEntry`):** `key` (unsanitized `Store.Key`), `name`, `section`, `path`, `device_id` (`uint64` from `stat(path).Dev` for filesystem-backed rows; `0` when virtual or unreadable), `aggregate` (`bool`), `sizing`, `bytes`, `measured_at` (`RFC3339` UTC), `owner`, and `reclaim_command` (`omitempty`).
- **Anti-double-count flag (`aggregate: true`):** `state.<cacheLeaf>` (e.g. `state.cache`, which `stateStores` sums from `cacheRows`) is marked `aggregate: true`. Every leaf row (`cache.<name>`, other `state.*` children, `alias.*`, `mise_store`, etc.) has `aggregate: false`. `PlanHeadroomWarning` always excludes `aggregate == true` entries before ranking so `cache/` and `cache/<name>` never appear together in the top 5.

#### Trigger, cost bound, and on-trigger refresh

- **Step 1 — Cheap `statfs` probe (`< 10 ms`, every housekeeping pass):** Runs once per housekeeping-slot pass inside `withHousekeepingPass` ([`housekeeping.go`](../../internal/cli/run/housekeeping.go)), capped by `HousekeepingSlotBudget` (3 seconds). Calls `statfs` on each distinct mounted filesystem holding `paths.GlobalStorage()`, `paths.GlobalCache()`, any configured `mise_store` / `cache_relocations` / storage-tier root, and each active `hostcas` host store path, deduplicated by filesystem device ID.
  - If every known filesystem has `available_bytes >= floor_bytes`, the planner returns `Active: false`, the shell removes any stale `<state>/build/headroom-warning.json`, and **zero directory walks occur**.
- **Step 2 — Store ranking when `available_bytes < floor_bytes`:**
  - **Fresh snapshot path (`<state>/stores/latest.json` exists and `age <= 7 days`):** Read `latest.json` directly (zero directory walks) and pass its entries to `PlanHeadroomWarning` with sizing labeled `cached <YYYY-MM-DD>` (`SizingCached`).
  - **Bounded on-trigger probe (`latest.json` is missing or `age > 7 days`):** Because most operators do not run `yolo stores` every week, relying only on manual runs would leave the low-headroom warning unable to name any store when disk pressure actually hits. Only on a low-headroom filesystem with no fresh snapshot, the slot runs a hard-capped read-only probe bounded to `min(1.5 s, remaining slot budget via capBudgetToSlot)`:
    - Enumerates candidate leaf directories on that low-headroom `device_id` (`state/*` excluding `cache/`, `cache/*`, configured `mise_store`, and active `hostcas.Stores` residing on that device — never `/nix/store`, never `podman images`, never aggregate rows).
    - Allocates each candidate a fair per-store slice (`remaining / remainingCandidates`, capped at 250 ms) using the existing bounded `Walk` helper, recording `SizingMeasured` on completion or `SizingPartial` (`≥ X GiB` lower bound) if the slice expires, and deriving `owner` and `reclaim_command` from the same [§3.2](#32-store-ownership-and-per-row-reclaim-command-derivation-sb-d7) logic.
    - Persists the resulting warning ONLY to `<state>/build/headroom-warning.json` — never writing `<state>/stores/*.samples` or `<state>/stores/latest.json`, preserving [`SB-D4`](#SB-D4) / [`OQ-BF9`](../reference/disk-footprint.md#why-its-this-way) single-writer ownership.
    - If any probed candidate was `partial` or skipped when the 1.5 s cap expired, attaches `"partial probe — run yolo stores for a complete inventory"`.

#### Pure planner `PlanHeadroomWarning(fsObs, entries, budgets, floorOverride, now)`

- Computes each filesystem's `floor_bytes`: `floorOverride` if configured in user scope, else `storegc.DefaultPolicy().FreeThreshold(capacity)` (`max(2 GiB, min(10 GiB, 5% of capacity))`).
- Filters `entries` to exclude `aggregate == true`, `SizingUnknown`, and `SizingAbsent`, and matches entries to each low-headroom filesystem by `device_id` (entries with `device_id == 0`, such as container image totals or Nix outputs without a resolved host device, are never guessed onto a device). Whenever unattributed/virtual stores are excluded (either `device_id == 0` rows in `latest.json` or the skipped virtual stores on the bounded on-trigger probe), the rendered warning discloses that omission (`"excluding container images and Nix outputs (no per-filesystem device); run yolo stores to inspect all stores"`).
- Selects up to `N = 5` largest stores per low-headroom filesystem by `bytes` descending (ties broken by `key`), attaching `name`, `bytes`, `sizing` (`cached <YYYY-MM-DD>`, `measured`, or `partial`), `owner`, `reclaim_command`, and advisory budget status if configured.
- **Degenerate inputs and failure paths:**
  - `statfs` fails on a path → mark that filesystem's headroom `unknown`, log one line in `housekeeping.log`, never fail or delay the launch.
  - Both `latest.json` and the bounded on-trigger probe yield zero readable stores (e.g. stalled I/O or zero remaining slot budget) → still emit the low-headroom warning with `available_bytes`, `capacity_bytes`, and `floor_bytes`, plus `"no store sizes available — run yolo stores to identify the largest stores"`.
  - Two launches race → `withHousekeepingPass` already skips overlapping passes; `<state>/build/headroom-warning.json` is written atomically via temp-file + rename so a concurrent reader never sees a partial file.
- **Delivery surface:** Settled by [OQ-SB2](#OQ-SB2) (Option A: pre-attach `stderr` notice on the next launch, rate-limited to once per 24 hours per filesystem unless available space drops by ≥ 25% from the last warned figure, plus `housekeeping.log` and `yolo stores`; Option B: `housekeeping.log` and `yolo stores` / `yolo check` only). Printing directly from the post-attach housekeeping goroutine to the live TTY is explicitly forbidden.

### 3.4 Machine-readable `yolo stores --json` schema (`SB-D9`)

All additions to `yolo.stores/1` ([`inventory.go`](../../internal/cli/stores/inventory.go)) are additive and backwards-compatible:

- **Top-level `Report` fields:**
  - `low_headroom` (`bool`): `true` if any probed filesystem is below its floor.
  - `over_budget_count` (`int`): count of stores whose `budget.status == "over"`.
  - `headroom` (`[]FilesystemHeadroom`, `omitempty`): one entry per deduplicated filesystem with `path`, `device_id`, `sizing` (`measured` | `unknown`), `available_bytes`, `capacity_bytes`, `floor_bytes`, and `low_headroom` (`bool`).
- **Per-`Store` fields:**
  - `owner` (`string`): `"yolo"`, `"host (<tool-or-runtime>)"`, or `"user"`.
  - `reclaim_command` (`string`, `omitempty`): the one command for that store's owner, omitted when no single safe command applies.
  - `budget` (`*StoreBudget`, `omitempty`): omitted when no budget is configured for that store; otherwise `{limit_bytes, status, over_bytes}` where `status` is `"under"`, `"over"`, or `"unknown"`.

## 4. Open questions

Both open questions ([OQ-SB1](#OQ-SB1) and [OQ-SB2](#OQ-SB2)) sit directly beneath the [`item-design-stores-budget-headroom-warning`](#route-stores-budget-and-headroom-design-into-build-items) hand-off block in [§7](#7-queue-hand-off) so the queue item is explicitly gated on their owner rulings.

## 5. What done looks like

Once [OQ-SB1](#OQ-SB1) and [OQ-SB2](#OQ-SB2) are ruled and the implementation ships:

1. **Per-store budgets in `yolo stores`:** With `[stores.budgets]` configured in `~/.config/yolo-jail/config.toml` (if Option A of [OQ-SB1](#OQ-SB1) is chosen), `yolo stores` prints each budgeted store's current size, growth, budget, and `over`/`under`/`unknown` status (e.g. `pants/lmdb_store 29.7 GiB, budget 10 GiB, over`), never reports a `partial` walk as `under`, and leaves unconfigured stores uncluttered.
2. **Owner-attributed low-headroom warning:** When free space drops below the floor, the housekeeping slot finishes within `HousekeepingSlotBudget`, uses `<state>/stores/latest.json` when fresh (≤ 7 days) or runs a bounded ≤ 1.5 s on-trigger leaf-store probe on that device when missing/stale, excludes aggregate rows (`state.cache`), records the warning naming up to 5 largest stores on that filesystem with their honest sizing, owner, and accurate per-row reclaim command (or none when self-bounded), never deletes any non-yolo byte, and surfaces the warning according to [OQ-SB2](#OQ-SB2).
3. **Machine-readable `yolo stores --json`:** `yolo stores --json` and `yolo stores --format json` emit `headroom`, `low_headroom`, `over_budget_count`, and per-store `owner`, `reclaim_command`, and `budget` fields on `yolo.stores/1` while keeping exit code `0`.

## 6. Decision Ledger

All `SB-D*` rows below are **designer's decisions (reversible by owner)** grounded in [`disk-footprint.md`](../reference/disk-footprint.md), [`automatic-store-gc.md`](automatic-store-gc.md), and the live tree at `5828f26f1`.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SB-D1"></a>`SB-D1` | **Designer's decision (reversible by owner):** Non-yolo stores (`VerdictNotOurs`, including all `hostcas.Stores` and `images.other`) are strictly read-only; budgets and headroom warnings name the owner and its reclaim command and never delete non-yolo bytes. | 2026-12-24 | [§1](#1-defined-terms-non-goals-and-standing-invariants) | No |
| <a id="SB-D2"></a>`SB-D2` | **Designer's decision (reversible by owner):** Any `[stores]` budget or headroom-floor configuration is strictly user-scope (`~/.config/yolo-jail/config.toml`), refused in workspace, pack, and assembled configs. | 2026-12-24 | [§1](#1-defined-terms-non-goals-and-standing-invariants) | No |
| <a id="SB-D3"></a>`SB-D3` | **Designer's decision (reversible by owner):** Preserve `yolo stores` honest-sizing rules: never classify a `partial` walk as `"under"` budget, never treat `unknown` as `0`, and bound any on-trigger slot probe within `HousekeepingSlotBudget` with truncated walks marked `partial`. | 2026-12-24 | [§1](#1-defined-terms-non-goals-and-standing-invariants), [§3.1](#31-per-store-advisory-budgets-and-yolo-stores-rendering-sb-d6), [§3.3](#33-low-headroom-probe-snapshot-metadata-and-warning-lifecycle-sb-d8) | No |
| <a id="SB-D4"></a>`SB-D4` | **Designer's decision (reversible by owner):** Single-writer ownership: `yolo stores` remains sole writer of `<state>/stores/<key>.samples` and `<state>/stores/latest.json` (gated on `!NoRecord`); the housekeeping slot is sole writer of `<state>/build/headroom-warning.json` (written atomically) and `housekeeping.log`. | 2026-12-24 | [§1](#1-defined-terms-non-goals-and-standing-invariants), [§3.3](#33-low-headroom-probe-snapshot-metadata-and-warning-lifecycle-sb-d8) | No |
| <a id="SB-D5"></a>`SB-D5` | **Designer's decision (reversible by owner):** Run headroom probing in the existing post-attach housekeeping slot and on demand in `yolo stores`; add no second daemon or timer. | 2026-12-24 | [§1](#1-defined-terms-non-goals-and-standing-invariants) | No |
| <a id="SB-D6"></a>`SB-D6` | **Designer's decision (reversible by owner):** Pure `EvaluateBudget` evaluator over all five `Sizing` states, with advisory-only budgets keyed by `Store.Key` or `Store.Name` and dormant keys allowed silently (gating config surface on [OQ-SB1](#OQ-SB1)). | 2026-12-24 | [§3.1](#31-per-store-advisory-budgets-and-yolo-stores-rendering-sb-d6) | No |
| <a id="SB-D7"></a>`SB-D7` | **Designer's decision (reversible by owner):** Derive `owner` and `reclaim_command` per row from `Reclaimer.Command`, `hostcas.Store.ReclaimCommand`, and runtime metadata — emitting a `yolo prune` command only for rows whose reclaimer `yolo prune` actually runs (not `tap-programs` or self-bounded rows) and an empty command for `images.other` (noting `podman image rm <image>`), while handling heavy caches, `macos-user` setup prefixes, and `mise-downloads`. | 2026-12-24 | [§3.2](#32-store-ownership-and-per-row-reclaim-command-derivation-sb-d7) | No |
| <a id="SB-D8"></a>`SB-D8` | **Designer's decision (reversible by owner):** Pure `PlanHeadroomWarning` over deduplicated `statfs` readings and `<state>/stores/latest.json` (excluding `aggregate: true` rows like `state.cache`), backed by a ≤ 1.5 s on-trigger leaf-store probe when low headroom hits without a fresh snapshot, defaulting the floor to `storegc.DefaultPolicy().FreeThreshold(capacity)` and ranking top-5 stores per low-headroom filesystem (gating terminal delivery on [OQ-SB2](#OQ-SB2)). | 2026-12-24 | [§3.3](#33-low-headroom-probe-snapshot-metadata-and-warning-lifecycle-sb-d8) | No |
| <a id="SB-D9"></a>`SB-D9` | **Designer's decision (reversible by owner):** Add backwards-compatible `headroom`, `low_headroom`, `over_budget_count`, and per-store `owner`, `reclaim_command`, and `budget` fields to `yolo.stores/1` JSON while keeping exit code `0`. | 2026-12-24 | [§3.4](#34-machine-readable-yolo-stores---json-schema-sb-d9) | No |

## 7. Queue hand-off

### Route stores budget and headroom design into build items

Operators running multiple workspaces accumulate tens of gigabytes across both yolo-owned stores and host-aliased caches such as Pants' LMDB store, yet the store inventory currently has no way to flag stores that exceed a chosen size or warn when disk free space drops below a safe floor. Because introducing user-scope advisory budget keys amends a standing no-byte-budget ruling ([OQ-SB1](#OQ-SB1)) and surfacing a housekeeping-slot warning without corrupting a running agent terminal requires a launch-output policy choice ([OQ-SB2](#OQ-SB2)), this design-seat item waits on those two rulings, then folds the answers into this document, completes the companion implementation plan, and cuts the bounded build items.

- **Outcomes:**
  - Fold the owner's rulings on advisory per-store budgets and low-headroom warning delivery into the normative design and Decision Ledger, and advance the design to accepted.
  - Expand the companion implementation plan seed against the live tree with exact file maps, reuse seams, verification gates, and bounded build tasks.
  - Declare the bounded build items covering per-row ownership and reclaim commands, advisory budget evaluation and rendering, snapshot-backed and on-trigger headroom warnings, and the machine-readable JSON fields.
- **Agent Details:**
  - **Ref:** [`docs/design/stores-budget-headroom-warning.md`](stores-budget-headroom-warning.md), [`docs/design/stores-budget-headroom-warning-plan.md`](stores-budget-headroom-warning-plan.md), [`docs/intake/item-idea-0f56afa2f5.txt`](../intake/item-idea-0f56afa2f5.txt).
  - **Where:** `docs/design/stores-budget-headroom-warning.md`, `docs/design/stores-budget-headroom-warning-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/stores-budget-headroom-warning.md docs/design/stores-budget-headroom-warning-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `stores-budget-headroom-warning.md`.

<!-- tillr: item id="item-design-stores-budget-headroom-warning" seat="design" paths="docs/design/stores-budget-headroom-warning.md,docs/design/stores-budget-headroom-warning-plan.md,docs/plans/roadmap.md" from="item-idea-0f56afa2f5" prose="2" -->

- **c1:** Fold the owner's rulings on [OQ-SB1](#OQ-SB1) and [OQ-SB2](#OQ-SB2) into the normative body and Decision Ledger of [`docs/design/stores-budget-headroom-warning.md`](stores-budget-headroom-warning.md), updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote [`docs/design/stores-budget-headroom-warning-plan.md`](stores-budget-headroom-warning-plan.md) from a design seed to a complete implementation plan with file maps, reuse points, verification gates, and bounded build tasks.
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) and declare the bounded build items for per-store budgets, owner-attributed low-headroom warnings, and `yolo stores --json` fields, with `uvx vantage-check check --strict` passing on all touched docs.

1. 💬 **OQ-SB1: Should yolo amend [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) to allow user-scope advisory per-store budgets and a headroom floor in `~/.config/yolo-jail/config.toml`?**

   An operator sees `pants/lmdb_store` grow to 29.7 GiB alongside yolo's own caches and wants `yolo stores` to flag it as over a 10 GiB budget. Today [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) forbids any byte-budget config key so yolo never evicts active caches by size. Allowing advisory-only budgets keeps eviction untouched but adds a new user-scope config surface.

   - **A — Allow advisory user-scope `[stores]` budgets and `headroom_floor`.** `yolo stores` shows configured budgets (`over`/`under`) in text and JSON, and never auto-deletes on them.
   - **B — Keep [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) strict (no budget config keys).** Ship only headroom reporting and owner/reclaim-command fields; leave per-store thresholds to external host monitoring.

   <!-- vantage: question id=OQ-SB1 leaning="A (Allow advisory user-scope [stores] budgets and headroom_floor) — OQ-DF4 rejected destructive eviction ceilings, whereas advisory budgets never delete bytes and cover non-yolo stores like pants/lmdb_store." -->

   _Leaning:_ A (Allow advisory user-scope `[stores]` budgets and `headroom_floor`) — [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) rejected destructive eviction ceilings, whereas advisory budgets never delete bytes and cover non-yolo stores like `pants/lmdb_store`.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-SB2: Where should the housekeeping slot's low-headroom warning surface to the user?**

   Free space on `/home` drops below the floor while a jail is running, and the housekeeping slot detects it. Because the container already owns `stdout` and `stderr` during the slot ([`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way)), printing from the slot would overwrite the agent's TUI. That leaves a choice between surfacing the slot's cached warning before the next launch attaches or keeping launches quiet.

   - **A — Measure in the slot, warn pre-attach on the next launch (plus `housekeeping.log` and `yolo stores`).** Matches [`offer.go`](../../internal/cli/run/offer.go); prints a rate-limited stderr warning before the PTY attaches, naming largest stores, owners, and reclaim commands.
   - **B — Record in `housekeeping.log` and surface only in `yolo stores` / `yolo check`.** Zero new lines on launch; operators see low headroom only when they inspect stores or logs.

   <!-- vantage: question id=OQ-SB2 leaning="A (Measure in the slot, warn pre-attach on the next launch) — a disk-full warning buried only in housekeeping.log is invisible until ENOSPC hits, while pre-attach rendering preserves the OQ-BF5 TUI invariant." -->

   _Leaning:_ A (Measure in the slot, warn pre-attach on the next launch) — a disk-full warning buried only in `housekeeping.log` is invisible until `ENOSPC` hits, while pre-attach rendering preserves the [`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way) TUI invariant.

   **Answer:**
   > _(empty — fill in when decided)_
