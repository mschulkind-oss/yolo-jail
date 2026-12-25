---
title: "Reuse verified patched-extension tree copies across workspaces"
date: 2026-12-25
status: draft
stage: DESIGN
next: "Rule OQ-STC1 (machine-wide vs per-workspace tree-copy root) and OQ-STC2 (live-container protection vs launch-path reaping), then compact rulings and cut build items"
tags: [design, perf, cli, patched-extensions, storage, v0.25]
summary: "Records what already landed for preparation.copy_install speed and designs machine-wide verified tree-copy reuse across workspaces for podman and macos-user, with fail-closed reclamation and explicit yolo stores/prune accounting."
vantage:
  status-chip: true
---

# Reuse verified patched-extension tree copies across workspaces

**Status:** 2026-12-25. Nothing built for cross-workspace sharing; per-workspace reuse and parallel copy/digest landed in `1cbac794e`, `0c8782f90`, `10b2c208d`, and `6b9dffa06`. Evidence verified at `0e2d1602e`.

> **In short.** Warm same-workspace launches already skip redundant `preparation.copy_install` reflink passes via parallel `statTreeDigest` verification, but every new workspace or worktree still repeats the full copy and byte-hash pass because `tree-copies/` is scoped per container name; moving verified copies to a single machine-wide root closes that last gap if the owner accepts cross-workspace read-only sharing.

**Why it matters.** Opening a new repo or worktree with four patched extensions still pays a cold copy and full-tree digest for every extension and duplicates thousands of extracted files under `AGENTS_DIR/<cname>/tree-copies`, even when another workspace on the same machine already verified the exact same capture entry.

**The shape.** One machine-wide host root (`<GlobalStorage>/tree-copies`) for `podman` and `macos-user` with existing `tree-copy/3` stamp verification, fail-closed live-mount reclamation in `yolo prune` / `store-gc`, and an explicit `state.tree-copies` row in `yolo stores`; Apple Container keeps per-launch copies.

**Cost.** Relaxes per-workspace host-staging isolation for `podman` and `macos-user` extension copies (relying on `:ro` bind mounts, Seatbelt write-denial, and stamp digests) and changes how superseded copies are reaped so running `podman` containers are never unlinked underneath.

**Start at [§2](#2-shared-tree-copy-architecture)** — root selection, concurrency, live-mount reclamation, and store accounting.

**Needs your ruling:** [OQ-STC1](#OQ-STC1), [OQ-STC2](#OQ-STC2).

**Reads with:** [`pi-extensions.md`](../reference/pi-extensions.md#81-in-a-jail) ([PPX-D22](../reference/pi-extensions.md#PPX-D22) per-launch container copy and [PPX-D51](../reference/pi-extensions.md#PPX-D51) per-workspace reusable copy), [`storage-and-config.md`](../reference/storage-and-config.md) (host storage layout), and [`item-idea-f9df36d830.txt`](../intake/item-idea-f9df36d830.txt) (verbatim saved idea).

---

## 1. What already landed, and what remains

The saved idea ([`item-idea-f9df36d830.txt`](../intake/item-idea-f9df36d830.txt)) came from 2026-12-10 host traces where `preparation.copy_install` spent `0.62s–0.96s` per extension (`1.5s–2.0s` total) performing sequential reflink copies, and asked to either parallelize `preparation.copy_install` across extensions or validate directory digests to skip redundant reflink passes on warm launches.

Four commits on trunk already closed the per-workspace and intra-copy portion of that request:

| Landed commit | What changed on trunk | Evidence |
| :--- | :--- | :--- |
| `1cbac794e` | Parallelized `capture.CopyTree` internally (4–16 workers above 16 files) and instrumented `preparation.copy_install` spans (`mode`, `files`, `bytes`). Independent extensions already run concurrently in `runBuildSlot`. | `internal/capture/treecopy.go:65`, `internal/cli/buildpool.go:842`, `internal/cli/treedelivery.go:205` |
| `0c8782f90` | Enabled verified tree-copy reuse (`ReuseCopies = true`) for `podman` alongside `macos-user` with `tree-copy/3` stamps. | `internal/cli/run/patchedtrees.go:285`, `internal/cli/treecopyreuse.go:105` |
| `10b2c208d` | Added `statTreeDigest` fast-path verification to `verifyTreeCopyStamp` so warm reuse skips full-tree byte hashing (`treedigest.Of`). | `internal/cli/treecopyreuse.go:296` |
| `6b9dffa06` | Parallelized `statTreeDigest` via bounded Merkle directory hashing (`hashStatDir`) and atomically backfilled legacy `tree-copy/3` stamps. | `internal/cli/treecopyreuse.go:365` |

**The remaining gap:** `(o *Options) treeBuildPlan(rt string)` (`internal/cli/run/patchedtrees.go:285`, lines 308–314) still sets `copyRoot, reuse = macosUserTreeCopyRoot(o.packTree), true`, which calls `paths.TreeCopyRootFor(packTree)` (`internal/paths/packtree.go:79`) and resolves to **per-workspace** `AGENTS_DIR/<cname>/tree-copies`. Every new workspace, worktree, or container name therefore misses warm reuse on its first launch, repeats `capture.CopyTree` + `treedigest.Of` + `statTreeDigest` for every extension, and stores another duplicate copy on disk. Additionally, `tree-copies` is excluded from `PruneStaleAgentSubdirsGuarded` (`internal/prune/agentstaging.go:255`) and has no dedicated `yolo stores` row.

---

## 2. Shared tree-copy architecture

The design keeps the **pure planning decision** separate from the **effectful copy and reclamation shell**:

- **Pure decision:** `(o *Options) treeBuildPlan(rt string)` (`internal/cli/run/patchedtrees.go:285`) decides `(copyRoot, reuse)` solely from runtime `rt` and whether the launch staged a pack tree. No filesystem probes or runtime calls happen in planning.
- **Effectful shell (one writer per concern):** `reusableTreeCopy` (`internal/cli/treecopyreuse.go:105`) is the sole writer for `<root>/<slug>/<copyName>/` staging, stamping, and atomic promotion under `<slug>.lock`. Deletion of superseded shared copies is owned by a single fail-closed reclaimer (exact trigger pending [OQ-STC2](#OQ-STC2)).

### 2.1 Root selection and runtime boundaries (`STC-D1`)

When [OQ-STC1](#OQ-STC1) selects machine-wide sharing, `podman` and `macos-user` resolve `CopyRoot` to `<GlobalStorage>/tree-copies` (under `paths.GlobalStorage()` at `internal/paths/paths.go:669`, outside `GlobalCache` so it is never mounted read-write into any jail).

- **`podman`:** Mounts `<root>/<slug>/<copyName>/tree` at `/home/agent/<into>:ro`, enforced by the container runtime.
- **`macos-user`:** Reads `<root>/<slug>/<copyName>/tree` once into the launch's home overlay, which Seatbelt write-protects.
- **Apple Container (`container`):** Keeps per-launch copies in `patchedCopiesDir(o.packTree)` with `ReuseCopies = false` ([PPX-D22](../reference/pi-extensions.md#PPX-D22)), because Apple Container ignores `:ro` mounts below its read-only floor.
- **Degenerate inputs:** When zero patched extensions are selected, `CapturesDir() == ""`, or `o.packTree == ""`, `treeBuildPlan` returns no copy root or `nil` request unchanged.

### 2.2 Stamp integrity, concurrency, and failure paths (`STC-D2`)

The on-disk layout `<root>/<PatchedCopySlug(key)>/<treeCopyName(entry, prefix)>/` (`tree`, `lease`, `stamp`) and `tree-copy/3` stamp contract (`Format`, `Key`, `Prefix`, `Ext`, `PatchDigest`, `TreeDigest`, `StatDigest`) stay unchanged:

- **Warm hit:** Under `withTreeCopyLock` (`internal/cli/treecopyreuse.go:248`), `leaseTreeCopy` takes a shared `flock` on `lease` and runs `verifyTreeCopyStamp` (parallel `statTreeDigest` fast path). On success, `reusableTreeCopy` returns `mode="reused"` with zero file copies.
- **Cold miss & concurrent writers:** Two workspaces missing the same `(entry, prefix)` copy in parallel into separate `.tmp-*` directories outside `<slug>.lock`, verify the capture-store completion marker, write `stamp`, and race to rename into `<final>` under `<slug>.lock`. The loser takes a shared lease on the winner's verified `<final>` and removes its own `.tmp-*`; if `<final>` fails verification while held by another process, the loser serves its own verified `.tmp-*` without disturbing `<final>`.
- **Failure paths:** A reaped capture-store entry returns `errTreeEntryGone` (removing `.tmp-*`) so `deliverTree` performs its single check-record re-read. Any copy, digest, or stamp write error closes the lease, removes `.tmp-*`, leaves existing verified copies untouched, and surfaces a warning naming the error without mutating the capture store. A tampered or partial `<final>` fails `verifyTreeCopyStamp` and is never served.

### 2.3 Cross-workspace liveness and reclamation (`STC-D3`)

Today `reapTreeCopies` (`internal/cli/treecopyreuse.go:508`) runs during every `reusableTreeCopy` call and deletes any other `<copyName>` under `<slug>` whose `lease` accepts an exclusive `flock`. On `macos-user`, the launcher process holds `lease` until the sandbox overlay has finished reading it. On **`podman`**, however, the container bind-mounts `tree` for its entire lifetime, which outlives the `yolo` launcher process (detached jails, `yolo attach`, keeper scopes). Once two workspaces share `<slug>`, Workspace B advancing to build `v2` would otherwise unlink build `v1` while Workspace A's running `podman` container still bind-mounts `v1/tree`.

[OQ-STC2](#OQ-STC2) settles whether live-mount protection runs inline at launch or defers superseded-copy reclamation to `yolo prune` / `store-gc`. Under either choice, **reclamation is strictly fail-closed**: if the container runtime cannot be queried for active bind-mount sources, the reclaimer declines to delete any copy directory rather than treating unknown state as unreferenced.

### 2.4 `yolo prune` and `yolo stores` integration (`STC-D4`)

- **Host store inventory:** Register `<GlobalStorage>/tree-copies` as `state.tree-copies` in `stateReclaimers` (`internal/cli/stores/inventory.go:404`) so `yolo stores` reports its exact size and names its reclaimer instead of folding copies into `state.agents`.
- **Manual and automatic reclamation:** Wire the shared tree-copy reclaimer into both manual `yolo prune` (`internal/prune/prunecmd.go`) and automatic `RunStoreGCPass` (`internal/cli/run/storefamilies.go:176`).
- **Lock-file retention rule:** Per-slug reclamation **never unlinks `<slug>.lock`**. Unlinking an `flock` target while another process is opening or locking it creates a split-inode lock race where two writers hold exclusive locks on different inodes for the same slug. Leaving the zero-byte `<slug>.lock` file in place is race-free and costs negligible disk space.

### 2.5 Existing per-workspace state and migration (`STC-D5`)

Upgrading to `<GlobalStorage>/tree-copies` performs no destructive in-place migration of existing `AGENTS_DIR/<cname>/tree-copies` directories so already-running jails keep their active bind mounts intact. Existing per-workspace `tree-copies` directories age out automatically through `PruneOrphanAgentStaging` (when `<cname>` is orphaned) and by adding `"tree-copies"` to `PruneStaleAgentSubdirsGuarded` (`internal/prune/agentstaging.go:255`, which already preserves live mount sources fail-closed). In `(o *Options) treeBuildPlan(rt string)` (`internal/cli/run/patchedtrees.go:285`, lines 308–314), `podman` and `macos-user` switch from `macosUserTreeCopyRoot(o.packTree)` to the new shared root helper.

---

## 3. What done looks like

- **Cross-workspace warm reuse:** Launching Workspace B with the same patched extension build already materialized by Workspace A records `preparation.copy_install` with `mode="reused"` and `files="0"` on both `podman` and `macos-user`.
- **Runtime parity preserved:** Apple Container launches continue using per-launch `patchedCopiesDir(o.packTree)` with `ReuseCopies = false`.
- **Observable storage & safe cleanup:** `yolo stores` displays a `state.tree-copies` row with its reclaimer; `yolo prune` reclaims unreferenced shared copies, preserves any copy mounted by a running `podman` container or leased by an in-flight launch, declines when runtime inspection fails, and never unlinks `<slug>.lock`.
- **Forbidden behaviors:** Never hardlink files from the capture store; never mount `<GlobalStorage>/tree-copies` read-write; never serve a copy that failed `verifyTreeCopyStamp`; never reap copies when container liveness is unknown.

---

## 4. Open Questions

1. 💬 **OQ-STC1: Should `podman` and `macos-user` share one machine-wide reusable tree-copy root across workspaces, or stay isolated per workspace?**

   A developer opens a fresh git worktree with four patched extensions that another workspace already launched. Today `treeBuildPlan` puts `tree-copies/` inside each workspace's `AGENTS_DIR/<cname>/`, so the new worktree repeats every reflink copy and full-tree digest and duplicates the extracted trees on disk. Sharing `<GlobalStorage>/tree-copies` skips those copies, while relaxing per-workspace host-staging isolation ([PPX-D51](../reference/pi-extensions.md#PPX-D51)).

   - **A — Share one machine-wide root (`<GlobalStorage>/tree-copies`).** Every `podman` and `macos-user` workspace reuses the same verified copy of a build, relying on `:ro` mounts, Seatbelt, and stamp digests. Apple Container keeps per-launch copies.
   - **B — Keep per-workspace `tree-copies` and close this idea as satisfied.** Preserve strict per-workspace isolation and accept one cold copy per new workspace.

   <!-- vantage: question id=OQ-STC1 leaning="A (Share one machine-wide root) — podman :ro mounts, Seatbelt overlays, and statTreeDigest already enforce read-only integrity, and the capture store itself is already machine-wide." -->

   _Leaning:_ A (Share one machine-wide root) — `podman` `:ro` mounts, Seatbelt overlays, and `statTreeDigest` already enforce read-only integrity, and the capture store itself is already machine-wide.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-STC2: When a shared tree copy is superseded by a newer build, should reclamation run asynchronously in `yolo prune` / `store-gc` or inline during launch?**

   Workspace A has a running `podman` container bind-mounting build `v1` from the shared root after its launcher exited (releasing its `flock` lease). Workspace B then advances the extension to `v2`. Reaping `v1` inline without checking live containers would unlink files under Workspace A's mount, whereas querying `podman` on every launch adds latency to the hot path we are speeding up.

   - **A — Defer superseded-copy deletion to `yolo prune` and background `store-gc`.** Launch-time `reusableTreeCopy` only reaps unleased `.tmp-*` crash leftovers; `yolo prune` and `store-gc` query live container mounts fail-closed before removing old builds.
   - **B — Query live container mounts inline during `reusableTreeCopy`.** Reclaim superseded builds immediately at launch, accepting a runtime query on the launch hot path whenever old builds exist.

   <!-- vantage: question id=OQ-STC2 leaning="A (Defer superseded-copy deletion to yolo prune and background store-gc) — keeps preparation.copy_install free of container-runtime queries on the launch hot path while protecting running podman mounts fail-closed." -->

   _Leaning:_ A (Defer superseded-copy deletion to `yolo prune` and background `store-gc`) — keeps `preparation.copy_install` free of container-runtime queries on the launch hot path while protecting running `podman` mounts fail-closed.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 5. Decision Ledger

All `STC-D1`–`STC-D5` rows are **designer's decisions (reversible by owner)**; none is an owner ruling until [OQ-STC1](#OQ-STC1) and [OQ-STC2](#OQ-STC2) are answered.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="STC-D1"></a>`STC-D1` | **Designer's decision (reversible by owner):** Place shared reusable copies at `<GlobalStorage>/tree-copies` (outside `GlobalCache`) for `podman` and `macos-user`, while keeping Apple Container on per-launch `patchedCopiesDir` copies ([PPX-D22](../reference/pi-extensions.md#PPX-D22)); gated on [OQ-STC1](#OQ-STC1). | 2026-12-25 | [§2.1](#21-root-selection-and-runtime-boundaries-stc-d1) | No |
| <a id="STC-D2"></a>`STC-D2` | **Designer's decision (reversible by owner):** Preserve `tree-copy/3` stamp verification (parallel `statTreeDigest` fast path), per-slug `flock` (`withTreeCopyLock`), capture-store completion-marker recheck, and fail-closed cleanup of `.tmp-*` on copy/verify errors. | 2026-12-25 | [§2.2](#22-stamp-integrity-concurrency-and-failure-paths-stc-d2) | No |
| <a id="STC-D3"></a>`STC-D3` | **Designer's decision (reversible by owner):** Enforce fail-closed live-mount protection whenever reclaiming superseded shared copies so running `podman` containers never lose bind-mounted files; exact trigger (async `yolo prune`/`store-gc` vs inline) awaits [OQ-STC2](#OQ-STC2). | 2026-12-25 | [§2.3](#23-cross-workspace-liveness-and-reclamation-stc-d3) | No |
| <a id="STC-D4"></a>`STC-D4` | **Designer's decision (reversible by owner):** Register `<GlobalStorage>/tree-copies` as `state.tree-copies` in `yolo stores`, wire reclamation into `yolo prune` and `RunStoreGCPass`, and never unlink `<slug>.lock` during per-slug reclamation to prevent Unix `flock` split-inode races. | 2026-12-25 | [§2.4](#24-yolo-prune-and-yolo-stores-integration-stc-d4) | No |
| <a id="STC-D5"></a>`STC-D5` | **Designer's decision (reversible by owner):** Leave existing per-workspace `AGENTS_DIR/<cname>/tree-copies` directories untouched for running jails and reclaim them via `PruneOrphanAgentStaging` and `PruneStaleAgentSubdirsGuarded`; switch `(o *Options) treeBuildPlan(rt string)` to the shared root helper when [OQ-STC1](#OQ-STC1) lands. | 2026-12-25 | [§2.5](#25-existing-per-workspace-state-and-migration-stc-d5) | No |

---

## 6. Queue hand-off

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

<!-- tillr: item id="item-design-shared-tree-copy-reuse" seat="design" paths="docs/design/shared-tree-copy-reuse.md,docs/design/shared-tree-copy-reuse-plan.md,docs/plans/roadmap.md" from="item-idea-f9df36d830" prose="2" -->

- **c1:** Fold the owner's rulings on [OQ-STC1](#OQ-STC1) and [OQ-STC2](#OQ-STC2) into the normative body and Decision Ledger of `docs/design/shared-tree-copy-reuse.md`, advancing frontmatter to `status: accepted` and `stage: DECIDED` (or `SUPERSEDED` if Option B is chosen on [OQ-STC1](#OQ-STC1)).
- **c2:** If machine-wide sharing is approved, author `docs/design/shared-tree-copy-reuse-plan.md` with file map, concurrency and fail-closed reaper tests, and bounded build items covering `internal/paths`, `internal/cli/run`, `internal/cli`, `internal/prune`, and `internal/cli/stores`.
- **c3:** Update `docs/plans/roadmap.md` to reflect the settled outcome, with `uvx vantage-check check --strict` and `uvx vantage-check index` passing with zero errors.
