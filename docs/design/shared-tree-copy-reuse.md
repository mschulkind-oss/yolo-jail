---
title: "Reuse verified patched-extension tree copies across workspaces"
date: 2026-12-25
status: accepted
stage: DECIDED
next: "Build Tasks stc1 through stc4 in docs/design/shared-tree-copy-reuse-plan.md"
tags: [design, perf, cli, patched-extensions, storage, v0.25]
summary: "Records what already landed for preparation.copy_install speed and settles machine-wide verified tree-copy reuse across workspaces for podman and macos-user under <GlobalStorage>/tree-copies, with deferred fail-closed reclamation in yolo prune / store-gc and explicit state.tree-copies accounting in yolo stores."
vantage:
  status-chip: true
---

# Reuse verified patched-extension tree copies across workspaces

**Status:** 2026-12-26. Owner rulings [`OQ-STC1`](#OQ-STC1) (Option A) and [`OQ-STC2`](#OQ-STC2) (Option A) recorded in `81339889f`; companion build plan written in [`shared-tree-copy-reuse-plan.md`](shared-tree-copy-reuse-plan.md). Nothing built yet for cross-workspace sharing; per-workspace reuse and parallel copy/digest landed in `1cbac794e`, `0c8782f90`, `10b2c208d`, and `6b9dffa06`. Evidence verified at `8c3162a7a`.

> **In short.** Warm same-workspace launches already skip redundant `preparation.copy_install` reflink passes via parallel `statTreeDigest` verification, but every new workspace or worktree still repeats the full copy and byte-hash pass because `tree-copies/` is scoped per container name; moving verified `podman` and `macos-user` copies to one machine-wide `<GlobalStorage>/tree-copies` root with deferred fail-closed reclamation closes that last gap.

**Why it matters.** Opening a new repo or worktree with four patched extensions still pays a cold copy and full-tree digest for every extension and duplicates thousands of extracted files under `AGENTS_DIR/<cname>/tree-copies`, even when another workspace on the same machine already verified the exact same capture entry.

**The shape.** One machine-wide host root (`<GlobalStorage>/tree-copies`) for `podman` and `macos-user` with existing `tree-copy/3` stamp verification, launch-time cleanup narrowed to unleased unstamped crash leftovers, deferred fail-closed live-mount reclamation in `yolo prune` / `store-gc`, and an explicit `state.tree-copies` row in `yolo stores`; Apple Container keeps per-launch copies.

**Cost.** Relaxes per-workspace host-staging isolation for `podman` and `macos-user` extension copies (relying on `:ro` bind mounts, Seatbelt write-denial, and `tree-copy/3` stamp digests) and retains superseded shared copies on disk until `yolo prune` or `store-gc` proves no running `podman` container mounts them.

**Start at [§2](#2-shared-tree-copy-architecture)** — root selection, concurrency, deferred fail-closed reclamation, and store accounting.

**Needs your ruling:** None.

**Reads with:** [`shared-tree-copy-reuse-plan.md`](shared-tree-copy-reuse-plan.md) (tree-grounded implementation plan with tasks `stc1`–`stc4`), [`pi-extensions.md`](../reference/pi-extensions.md#81-in-a-jail) ([PPX-D22](../reference/pi-extensions.md#PPX-D22) per-launch container copy and [PPX-D51](../reference/pi-extensions.md#PPX-D51) per-workspace reusable copy), [`storage-and-config.md`](../reference/storage-and-config.md) (host storage layout), and [`item-idea-f9df36d830.txt`](../intake/item-idea-f9df36d830.txt) (verbatim saved idea).

---

## 1. What already landed, and what remains

The saved idea ([`item-idea-f9df36d830.txt`](../intake/item-idea-f9df36d830.txt)) came from 2026-12-10 host traces where `preparation.copy_install` spent `0.62s–0.96s` per extension (`1.5s–2.0s` total) performing sequential reflink copies, and asked to either parallelize `preparation.copy_install` across extensions or validate directory digests to skip redundant reflink passes on warm launches.

Four commits on trunk already closed the per-workspace and intra-copy portion of that request:

| Landed commit | What changed on trunk | Evidence |
| :--- | :--- | :--- |
| `1cbac794e` | Parallelized `capture.CopyTree` internally (4–16 workers above 16 files) and instrumented `preparation.copy_install` spans (`mode`, `files`, `bytes`). Independent extensions already run concurrently in `runBuildSlot`. | `internal/capture/treecopy.go:73`, `internal/cli/buildpool.go:842`, `internal/cli/treedelivery.go:205` |
| `0c8782f90` | Enabled verified tree-copy reuse (`ReuseCopies = true`) for `podman` alongside `macos-user` with `tree-copy/3` stamps. | `internal/cli/run/patchedtrees.go:287`, `internal/cli/treecopyreuse.go:105` |
| `10b2c208d` | Added `statTreeDigest` fast-path verification to `verifyTreeCopyStamp` so warm reuse skips full-tree byte hashing (`treedigest.Of`). | `internal/cli/treecopyreuse.go:302` |
| `6b9dffa06` | Parallelized `statTreeDigest` via bounded Merkle directory hashing (`hashStatDir`) and atomically backfilled legacy `tree-copy/3` stamps. | `internal/cli/treecopyreuse.go:393` |

**The remaining gap:** `(o *Options) treeBuildPlan(rt string)` (`internal/cli/run/patchedtrees.go:287`, lines 311–317) still sets `copyRoot, reuse = macosUserTreeCopyRoot(o.packTree), true`, which calls `paths.TreeCopyRootFor(packTree)` (`internal/paths/packtree.go:92`) and resolves to **per-workspace** `AGENTS_DIR/<cname>/tree-copies`. Every new workspace, worktree, or container name therefore misses warm reuse on its first launch, repeats `capture.CopyTree` + `treedigest.Of` + `statTreeDigest` for every extension, and stores another duplicate copy on disk. Additionally, `tree-copies` is excluded from `PruneStaleAgentSubdirsGuarded` (`internal/prune/agentstaging.go:255`) and has no dedicated `yolo stores` row.

---

## 2. Shared tree-copy architecture

The design keeps the **pure planning decision** separate from the **effectful copy and reclamation shell**:

- **Pure decision:** `(o *Options) treeBuildPlan(rt string)` (`internal/cli/run/patchedtrees.go:287`) decides `(copyRoot, reuse)` solely from runtime `rt` and whether the launch staged a pack tree. No filesystem probes or runtime calls happen in planning.
- **Effectful shell (one writer per concern):** `reusableTreeCopy` (`internal/cli/treecopyreuse.go:105`) is the sole writer for `<root>/<slug>/<copyName>/` staging, stamping, and atomic promotion under `<slug>.lock`, reaping only unleased unstamped `.tmp-*` crash leftovers and `.reap-*` leftovers on the launch hot path. Deletion of superseded, corrupt, or stamped-fallback shared copies is owned solely by `prune.PruneSharedTreeCopies` (`internal/prune/treecopies.go`), run asynchronously in manual `yolo prune`, `RunStoreGCPass`, and launch housekeeping slots ([`OQ-STC2`](#OQ-STC2)).

### 2.1 Root selection and runtime boundaries (`STC-D1`)

`podman` and `macos-user` share one machine-wide `CopyRoot` at `paths.SharedTreeCopyRoot()` (`<GlobalStorage>/tree-copies`, [`OQ-STC1`](#OQ-STC1), under `paths.GlobalStorage()` at `internal/paths/paths.go:670`, outside `GlobalCache` so it is never mounted read-write into any jail, and returning `""` when the resolved home is `"/"` just like `paths.EmbeddedPacksDir`).

- **`podman`:** Mounts `<root>/<slug>/<copyName>/tree` at `/home/agent/<into>:ro`, enforced by the container runtime.
- **`macos-user`:** Reads `<root>/<slug>/<copyName>/tree` once into the launch's home overlay, which Seatbelt write-protects.
- **Apple Container (`container`):** Keeps per-launch copies in `patchedCopiesDir(o.packTree)` with `ReuseCopies = false` ([PPX-D22](../reference/pi-extensions.md#PPX-D22)), because Apple Container ignores `:ro` mounts below its read-only floor.
- **Degenerate inputs:** When zero patched extensions are selected, `CapturesDir() == ""`, `o.packTree == ""`, or `paths.SharedTreeCopyRoot() == ""`, `treeBuildPlan` returns no copy root or `nil` request unchanged.

### 2.2 Stamp integrity, concurrency, and failure paths (`STC-D2`)

The on-disk layout `<root>/<PatchedCopySlug(key)>/<treeCopyName(entry, prefix)>/` (`tree`, `lease`, `stamp`) and `tree-copy/3` stamp contract (`Format`, `Key`, `Prefix`, `Ext`, `PatchDigest`, `TreeDigest`, `StatDigest`) stay unchanged:

- **Warm hit:** Under `withTreeCopyLock` (`internal/cli/treecopyreuse.go:249`), `leaseTreeCopy` takes a shared `flock` on `lease` and runs `verifyTreeCopyStamp` (parallel `statTreeDigest` fast path). On success, `reusableTreeCopy` returns `mode="reused"` with zero file copies.
- **Cold miss & concurrent writers:** Two workspaces missing the same `(entry, prefix)` copy in parallel into separate `.tmp-*` directories outside `<slug>.lock`, verify the capture-store completion marker, compute `TreeDigest` and `StatDigest`, write `stamp`, and race to rename into `<final>` under `<slug>.lock`. The loser takes a shared lease on the winner's verified `<final>` and removes its own `.tmp-*`.
- **Tampered or mismatched `<final>` fallback:** If `<final>` already exists and fails `verifyTreeCopyStamp`, `reusableTreeCopy` never serves `<final>` and never unlinks `<final>` on the launch path (because a running `podman` container could still mount it). Instead it serves its own verified, stamped `.tmp-*` directory, leaving both the unverified `<final>` and the stamped `.tmp-*` fallback to `prune.PruneSharedTreeCopies` once live-mount evidence confirms no running container references them.
- **Unstamped vs. stamped `.tmp-*` invariant:** Because `stamp` is written only after copy and digest verification succeed and before `reusableTreeCopy` ever returns a path to a container, an **unstamped** `.tmp-*` directory is guaranteed to be a crash leftover that no container ever mounted, whereas a **stamped** `.tmp-*` directory may be a served fallback mounted by a running `podman` container.
- **Failure paths:** A reaped capture-store entry returns `errTreeEntryGone` (removing `.tmp-*`) so `deliverTree` performs its single check-record re-read. Any copy, digest, or stamp write error closes the lease, removes `.tmp-*`, leaves existing verified copies untouched, and surfaces a warning naming the error without mutating the capture store.

### 2.3 Cross-workspace liveness and reclamation (`STC-D3`)

Previously `reapTreeCopies` (`internal/cli/treecopyreuse.go:508`) ran during every `reusableTreeCopy` call and deleted any other `<copyName>` under `<slug>` whose `lease` accepts an exclusive `flock`. On `macos-user`, the launcher process holds `lease` until the sandbox overlay has finished reading it. On **`podman`**, however, the container bind-mounts `tree` for its entire lifetime, which outlives the `yolo` launcher process (detached jails, `yolo attach`, keeper scopes). Once two workspaces share `<slug>`, Workspace B advancing to build `v2` would unlink build `v1` while Workspace A's running `podman` container still bind-mounts `v1/tree`.

Superseded shared-copy reclamation is deferred to `yolo prune` and background `store-gc` ([`OQ-STC2`](#OQ-STC2)), keeping `preparation.copy_install` free of container-runtime queries on the launch hot path:

- **Launch-time cleanup (`reapTreeCopyLeftovers`):** Under `<slug>.lock`, `reusableTreeCopy` renames aside only (1) unleased `.tmp-*` directories that have **no `stamp` file** (guaranteed crash leftovers never mounted by any container) and (2) existing `.reap-*` directories left by an interrupted removal, then deletes them outside `<slug>.lock`. It never removes `<copyName>` directories or stamped `.tmp-*` fallbacks.
- **Deferred fail-closed reaper (`prune.PruneSharedTreeCopies`):**
  - **Runtime liveness gate:** Requires confirmed `podman` live-mount evidence (`mountsKnown == true`) whenever `podman` is the active runtime or installed on `PATH` beside `macos-user` (`InstalledContainerRuntimes` / `hasBinary("podman")`, matching `orphancname.go`). When `podman` is not installed on `PATH`, `mountSources` is known empty (`mountsKnown = true`). Whenever `mountsKnown == false` (container enumeration or `podman inspect` failed), `PruneSharedTreeCopies` returns `Declined = true` and deletes **nothing**. On `macos-user`, if a sibling `podman` installation cannot answer (e.g., a stopped Podman Machine), manual `yolo prune` skips the sweep with an informational note per [`OQ-LS2`](../reference/image-retention.md#declining-and-how-loud) without failing the command; `RunStoreGCPass` returns `storegc.Unknown`.
  - **Per-slug retention under `<slug>.lock`:** For each `<slug>` directory, acquire exclusive `flock` on `<slug>.lock` (never unlinking `<slug>.lock`), classify children, rename eligible directories into `.reap-*/x` under the lock, release `<slug>.lock`, and delete `.reap-*` outside the lock via `removeTreeCopy`. Always keep:
    1. Any directory whose `lease` cannot be exclusively `flock`ed (`LOCK_EX|LOCK_NB` busy or non-`ErrNotExist` error);
    2. Any directory matched by `mountedUnder(entry, mountSources)` (checking cleaned and symlink-resolved spellings of the directory and its `tree/` leaf against live `podman` mount sources);
    3. The **newest valid `tree-copy/3` `<copyName>`** per `<slug>` (ordered by `stamp` mtime, falling back to directory mtime, deterministic name tie-break) so idle pruning never evicts the current build and breaks warm reuse;
    4. Any unleased unstamped `.tmp-*` directory younger than `StaleAgentSubdirGrace` (`1h`).
  - **Reclaimed entries:** Older unmounted unleased `<copyName>` directories, unmounted unleased corrupt/invalid `<copyName>` directories (tampered or bad/missing stamp), unmounted unleased stamped `.tmp-*` fallbacks, unleased unstamped `.tmp-*` past `1h`, and `.reap-*` leftovers.

### 2.4 `yolo prune` and `yolo stores` integration (`STC-D4`)

- **Host store inventory:** Register `<GlobalStorage>/tree-copies` as `state.tree-copies` in `stateReclaimers` (`internal/cli/stores/inventory.go:407`) naming `PruneSharedTreeCopies` (`trigger: "yolo prune --apply; post-launch slot; hourly store-gc"`) so `yolo stores` reports its exact size and reclaimer instead of folding copies into `state.agents` or marking `<GlobalStorage>/tree-copies` unreclaimed.
- **Manual and automatic reclamation:** Wire `PruneSharedTreeCopies` into manual `yolo prune` (`internal/prune/prunecmd.go`, gated by `!opts.NoBuildRoots`, reporting text totals/entries and JSON ledger key `shared_tree_copies`), `RunStoreGCPass` (`internal/cli/run/storefamilies.go:181`), and both launch housekeeping slots (`runStorePass` and `runMacosUserHousekeeping` in `internal/cli/run/housekeeping.go`) as an isolated `storegc.FuncAuthority{Of: storegc.FamilyClasses, ...}` so an `Unknown` decline propagates cleanly without blocking other families.
- **Lock-file retention rule:** Per-slug reclamation **never unlinks `<slug>.lock`**. Unlinking an `flock` target while another process is opening or locking it creates a split-inode lock race where two writers hold exclusive locks on different inodes for the same slug. Leaving the zero-byte `<slug>.lock` file in place is race-free and costs negligible disk space.

### 2.5 Existing per-workspace state and migration (`STC-D5`)

Upgrading to `<GlobalStorage>/tree-copies` performs no destructive in-place migration of existing `AGENTS_DIR/<cname>/tree-copies` directories so already-running jails keep their active bind mounts intact. Existing per-workspace `tree-copies` directories age out automatically through `PruneOrphanAgentStaging` (when `<cname>` is orphaned) and by adding `"tree-copies"` to `PruneStaleAgentSubdirsGuarded` (`internal/prune/agentstaging.go:255`, which already preserves live mount sources fail-closed and respects the `1h` grace floor). In `(o *Options) treeBuildPlan(rt string)` (`internal/cli/run/patchedtrees.go:287`, lines 311–317), `podman` and `macos-user` switch from `macosUserTreeCopyRoot(o.packTree)` to `paths.SharedTreeCopyRoot()`. Reference docs ([`pi-extensions.md`](../reference/pi-extensions.md#81-in-a-jail) and [`storage-and-config.md`](../reference/storage-and-config.md)) are updated alongside the final slice.

---

## 3. What done looks like

- **Cross-workspace warm reuse:** Launching Workspace B with the same patched extension build already materialized by Workspace A records `preparation.copy_install` with `mode="reused"` and `files="0"` on both `podman` and `macos-user`, using `<GlobalStorage>/tree-copies`.
- **Runtime parity preserved:** Apple Container launches continue using per-launch `patchedCopiesDir(o.packTree)` with `ReuseCopies = false`.
- **Observable storage & safe cleanup:** `yolo stores` displays a `state.tree-copies` row naming `PruneSharedTreeCopies`; `yolo prune` and `store-gc` reclaim unreferenced superseded/corrupt shared copies, keep the newest valid copy per slug, preserve any copy mounted by a running `podman` container or leased by an in-flight launch, decline fail-closed when `podman` inspection fails (including sibling `podman` on `macos-user`), and never unlink `<slug>.lock`.
- **Legacy aging:** Pre-existing `AGENTS_DIR/<cname>/tree-copies` entries age out safely through `PruneStaleAgentSubdirsGuarded` (past `1h`, unmounted) and `PruneOrphanAgentStaging`.
- **Forbidden behaviors:** Never hardlink files from the capture store; never mount `<GlobalStorage>/tree-copies` read-write; never serve a copy that failed `verifyTreeCopyStamp`; never delete a verified `<copyName>` or stamped `.tmp-*` fallback on the launch hot path; never reap copies when `podman` liveness is unknown.

---

## 4. Decision Ledger

Owner rulings [`OQ-STC1`](#OQ-STC1) and [`OQ-STC2`](#OQ-STC2) (recorded in `81339889f`) settle machine-wide sharing and deferred fail-closed reclamation; `STC-D1`–`STC-D5` record the companion architectural details (with designer-chosen mechanism details reversible by the owner).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-STC1"></a>[`OQ-STC1`](#OQ-STC1) | **Owner ruling (`81339889f`):** Share one machine-wide reusable tree-copy root (`<GlobalStorage>/tree-copies`) across workspaces for `podman` and `macos-user` (`podman` `:ro` mounts, Seatbelt overlays, and `statTreeDigest` enforce read-only integrity; Apple Container keeps per-launch copies). | 2026-12-25 | [§2.1](#21-root-selection-and-runtime-boundaries-stc-d1) | No |
| <a id="OQ-STC2"></a>[`OQ-STC2`](#OQ-STC2) | **Owner ruling (`81339889f`):** Defer superseded-copy deletion to `yolo prune` and background `store-gc` with fail-closed live-mount protection; launch-time `reusableTreeCopy` only reaps unleased `.tmp-*` crash leftovers so `preparation.copy_install` stays free of container-runtime queries. | 2026-12-25 | [§2.3](#23-cross-workspace-liveness-and-reclamation-stc-d3) | No |
| <a id="STC-D1"></a>`STC-D1` | **Settled under [`OQ-STC1`](#OQ-STC1) (path helper detail reversible by owner):** Expose `paths.SharedTreeCopyRoot()` / `paths.SharedTreeCopyRootUnder(home)` resolving to `<GlobalStorage>/tree-copies` (outside `GlobalCache`, returning `""` on unresolved `/` home) for `podman` and `macos-user`, while keeping Apple Container on per-launch `patchedCopiesDir` copies ([PPX-D22](../reference/pi-extensions.md#PPX-D22)). | 2026-12-25 | [§2.1](#21-root-selection-and-runtime-boundaries-stc-d1) | No |
| <a id="STC-D2"></a>`STC-D2` | **Designer's decision (reversible by owner):** Preserve `tree-copy/3` stamp verification (parallel `statTreeDigest` fast path), per-slug `flock` (`withTreeCopyLock`), capture-store completion-marker recheck, fail-closed cleanup of unstamped `.tmp-*` on copy/verify errors, and stamped `.tmp-*` fallback when `<final>` exists and fails verification without unlinking `<final>`. | 2026-12-25 | [§2.2](#22-stamp-integrity-concurrency-and-failure-paths-stc-d2) | No |
| <a id="STC-D3"></a>`STC-D3` | **Settled under [`OQ-STC2`](#OQ-STC2) (retention detail reversible by owner):** Enforce fail-closed `podman` live-mount protection in `prune.PruneSharedTreeCopies` (declining with zero deletions whenever `mountsKnown == false`, including when sibling `podman` on `macos-user` cannot answer per [`OQ-LS2`](../reference/image-retention.md#declining-and-how-loud)), keep the newest valid `tree-copy/3` `<copyName>` per slug plus all leased and mounted copies, and run physical `removeTreeCopy` deletions outside `<slug>.lock`. | 2026-12-25 | [§2.3](#23-cross-workspace-liveness-and-reclamation-stc-d3) | No |
| <a id="STC-D4"></a>`STC-D4` | **Designer's decision (reversible by owner):** Register `<GlobalStorage>/tree-copies` as `state.tree-copies` in `yolo stores` (`stateReclaimers`), wire `PruneSharedTreeCopies` into manual `yolo prune`, `RunStoreGCPass`, and both launch housekeeping slots (`storegc.FamilyClasses`), and never unlink `<slug>.lock` during per-slug reclamation to prevent Unix `flock` split-inode races. | 2026-12-25 | [§2.4](#24-yolo-prune-and-yolo-stores-integration-stc-d4) | No |
| <a id="STC-D5"></a>`STC-D5` | **Settled under [`OQ-STC1`](#OQ-STC1):** Leave existing per-workspace `AGENTS_DIR/<cname>/tree-copies` directories untouched for running jails and reclaim them via `PruneOrphanAgentStaging` and `PruneStaleAgentSubdirsGuarded` (adding `"tree-copies"` with mount exclusion and `1h` grace); switch `(o *Options) treeBuildPlan(rt string)` to `paths.SharedTreeCopyRoot()` and update reference docs. | 2026-12-25 | [§2.5](#25-existing-per-workspace-state-and-migration-stc-d5) | No |

---

## 5. Queue hand-off

### Route shared tree-copy reuse rulings into build items

Warm launches inside an existing workspace already skip redundant extension copies, because recent changes parallelized tree copying and added fast metadata-digest verification. Every new workspace or worktree still pays a full cold copy and digest pass for each patched extension, however, because reusable copies are stored inside each workspace's own agent directory. Because sharing one machine-wide copy root across workspaces trades off per-workspace host-staging isolation and changes how running container mounts are protected during cleanup, this design item waits on those two owner rulings before settling the design and cutting build items.

- **Outcomes:**
  - Fold the owner's rulings on cross-workspace copy sharing and superseded-copy reclamation into this design document and Decision Ledger.
  - Mark the design accepted (or close the remaining gap if per-workspace isolation is retained) and write the companion implementation plan when work is approved.
  - Cut bounded build items for shared root selection, fail-closed reclamation, and store inventory visibility, and update the roadmap.
- **Agent Details:**
  - **Ref:** [`docs/design/shared-tree-copy-reuse.md`](shared-tree-copy-reuse.md), [`docs/intake/item-idea-f9df36d830.txt`](../intake/item-idea-f9df36d830.txt).
  - **Where:** `docs/design/shared-tree-copy-reuse.md`, `docs/design/shared-tree-copy-reuse-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/shared-tree-copy-reuse.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `shared-tree-copy-reuse.md`.


