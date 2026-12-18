---
title: "Restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)"
date: 2026-12-18
status: draft
stage: DESIGN
next: "Owner ruling on OQ-T2S1 and OQ-T2S2"
tags: [design, storage, scratch, tiers, btrfs, linux]
summary: "Evaluates how yolo-jail should expose a restart-surviving, owner-chosen local fast scratch mount (prompted by `YOLO-JAIL-32` / `TILLR_SCRATCH_DIR`) without breaking `storage-tiers.md` (`BS-D1`, `P3`, `P5`) or putting vendor/tool names in yolo core."
vantage:
  status-chip: true
---

# Restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)

**Status:** 2026-12-18. Draft proposal prompted by `YOLO-JAIL-32` (Gap 1: Tier-2 local scratch mount; Gap 2 `ionice` is separate); nothing built. Verified against `44988a179`.

> **In short.** Consumers running high-concurrency worktree pools inside a jail on a btrfs workspace hit `btrfs_tree_read_lock_nested` contention and asked for a dedicated restart-surviving non-btrfs local scratch mount (`TILLR_SCRATCH_DIR`), which collides with [`storage-tiers.md`](storage-tiers.md) (`BS-D1`, `P3`, `P5`) and core's vendor-neutrality rule.

**Why it matters.** Existing per-launch scratch mounts (`internal/paths/scratchslots.go`, `internal/cli/run/runmount.go`) are ephemeral Podman volumes that do not survive jail restarts, while `$YOLO_DURABLE_DIR` (`.yolo/durable`) lives on the workspace filesystem (btrfs on the affected host). Without a restart-surviving scratch root on a separate local filesystem, warm lane worktrees and shared build caches contend on the workspace's btrfs metadata locks.

**Cost.** Yolo cannot create a non-btrfs filesystem itself — the host directory must come from owner-written user-scope config. Adding a standalone scratch-mount key risks duplicating [`storage-tiers.md`](storage-tiers.md), while wiring it through [`storage-tiers.md`](storage-tiers.md) requires deciding whether a tier can also export an in-jail path/env contract and whether yolo checks filesystem type.

**Needs your ruling:** [OQ-T2S1](#OQ-T2S1), [OQ-T2S2](#OQ-T2S2).

**Reads with:** [`storage-tiers.md`](storage-tiers.md) (accepted design `BS-D1`–`BS-D18`, principles `P1`–`P5`), [`jail-home.md`](../reference/jail-home.md#storage-classes-and-the-durable-dir) (restart-surviving `$YOLO_DURABLE_DIR` contract).

---

## 1. Where the request collides with standing design

1. **Placement model ([`BS-D1`](storage-tiers.md#decision-ledger)):** [`storage-tiers.md`](storage-tiers.md) places named workspace-relative directories on owner-chosen host disks via host symlinks plus mirrored mounts (`P1`: no new path or env var for the agent to learn). It does not define an out-of-workspace restart-surviving scratch directory or an exported env var.
2. **Owner-only host paths & no silent fallback (`P3`, `P5`):** The host scratch root must be chosen by the owner in user-scope config; `P3` forbids silently falling back to the workspace filesystem if the configured root is unavailable.
3. **Vendor-neutral core:** `TILLR_SCRATCH_DIR` is a `tillr`-specific variable name. Core yolo-jail does not hardcode tool-specific env var names (packs or user config can map a generic yolo var to a tool-specific one).

## 2. Open questions

1. 💬 <a id="OQ-T2S1"></a>**OQ-T2S1: How should yolo-jail provide a restart-surviving local fast scratch mount on a separate host disk?**

   - **Option A — Build it as a workspace-scoped durable scratch root on [`storage-tiers.md`](storage-tiers.md) (or wait for [`storage-tiers.md`](storage-tiers.md)):** Place `.yolo/durable` (or a named workspace scratch part such as `.yolo/scratch`) on an owner-configured tier via [`storage-tiers.md`](storage-tiers.md) (`BS-D1`), so `$YOLO_DURABLE_DIR` itself lives on the fast non-btrfs disk with no second storage mechanism.
   - **Option B — Add a dedicated user-scope `durable_scratch_root` (or `scratch_tier`) config key independent of [`storage-tiers.md`](storage-tiers.md):** Mount `<host_root>/<workspace-id>` into the jail at a fixed path (e.g., `/run/yolo/scratch` or `$YOLO_SCRATCH_DIR`), surviving jail restarts, without waiting on full [`storage-tiers.md`](storage-tiers.md) symlink/move machinery.
   - **Option C — Decline a new core feature:** Owners who want a non-btrfs scratch mount today already have user-scope read-write `mounts` + `[env.set]` (or a pack `[env.set]`), so no new core key is needed.

   <!-- vantage: question id=OQ-T2S1 leaning="Option A — place .yolo/durable (or a named scratch part) on a storage-tiers.md tier so one mechanism owns multi-disk placement, or Option C via user-scope mounts + env.set in the interim." -->

   _Leaning:_ Option A — place `.yolo/durable` (or a named scratch part) on a [`storage-tiers.md`](storage-tiers.md) tier so one mechanism owns multi-disk placement, or Option C via user-scope `mounts` + `[env.set]` in the interim.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 <a id="OQ-T2S2"></a>**OQ-T2S2: If yolo exports an environment variable or verifies the filesystem for Option A/B, what should the contract be?**

   - **Option A — Generic core variable (`YOLO_SCRATCH_DIR` or existing `YOLO_DURABLE_DIR`), no filesystem-type enforcement:** Core never hardcodes `TILLR_SCRATCH_DIR` (the `tillr` pack maps `TILLR_SCRATCH_DIR` from yolo's generic var if wanted), and yolo treats the owner's configured host path as trusted without probing `statfs` for btrfs (refusing only if missing/unwritable per `P3`).
   - **Option B — Generic core variable + explicit opt-in filesystem check (e.g. `require_non_btrfs` or `expected_fs`):** Still vendor-neutral, and refuses launch if the host path sits on a disallowed filesystem type rather than silently running on btrfs.

   <!-- vantage: question id=OQ-T2S2 leaning="Option A — keep core vendor-neutral (YOLO_DURABLE_DIR / YOLO_SCRATCH_DIR, mapped by packs) and trust the owner's configured disk without hardcoding btrfs checks." -->

   _Leaning:_ Option A — keep core vendor-neutral (`YOLO_DURABLE_DIR` / `YOLO_SCRATCH_DIR`, mapped by packs) and trust the owner's configured disk without hardcoding btrfs checks.

   **Answer:**
   > _(empty — fill in when decided)_
