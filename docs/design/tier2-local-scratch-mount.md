---
title: "Restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)"
date: 2026-12-23
status: draft
stage: DESIGN
next: "Owner ruling on OQ-T2S1 and OQ-T2S2"
tags: [design, storage, scratch, tiers, btrfs, linux]
summary: "Reconciles `YOLO-JAIL-32` Gap 1 against shipped user-scope `scratch_dir` (`610f3fc3b`, `/scratch` / `YOLO_SCRATCH_DIR`), `storage-tiers.md` (`BS-D1`, `P1`, `P3`, `P4`, `P5`), `cache-isolation.md`, and core's vendor-neutrality rule, leaving two owner product/policy decisions (`OQ-T2S1`, `OQ-T2S2`)."
vantage:
  status-chip: true
design-audit:
  content-sha256: "2e9d5d86bed8c722455f9ff84ad2170b238a8d84dce54cb8db6c6da5149d5892"
  open-oqs:
    - OQ-T2S1
    - OQ-T2S2
---

# Restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)

**Status:** 2026-12-23. Reconciled against `7fbbc661e` (supersedes the 2026-12-18 draft verified against pre-`610f3fc3b` commit `44988a179`). Core already shipped user-scope `scratch_dir` → `/scratch` (`YOLO_SCRATCH_DIR=/scratch`) in `610f3fc3b` for `YOLO-JAIL-32` Gap 1 (Gap 2 `ionice` is separate). Two owner product/policy questions ([OQ-T2S1](#OQ-T2S1), [OQ-T2S2](#OQ-T2S2)) remain open where shipped `scratch_dir` and the request's remaining asks collide with [`storage-tiers.md`](storage-tiers.md) and [`cache-isolation.md`](cache-isolation.md).

> **In short.** `610f3fc3b` already provides a user-scope `scratch_dir` mount at `/scratch` (`YOLO_SCRATCH_DIR=/scratch`) that survives jail restarts, and core's vendor-neutrality rule already forbids hardcoding `TILLR_SCRATCH_DIR`. What still needs an owner ruling is whether standalone shared `scratch_dir` stays as-is, narrows to per-workspace subdirectories (`P4`), or retires onto [`storage-tiers.md`](storage-tiers.md) (`BS-D1`), and whether yolo should stay filesystem-agnostic or check device/filesystem separation.

**Why it matters.** Consumers running high-concurrency worktree pools inside a jail on a btrfs workspace hit `btrfs_tree_read_lock_nested` contention when restart-surviving Tier-2 worktrees fall back to the workspace filesystem (the workspace durable dir, `internal/durable`). Per-launch scratch slots (`internal/paths/scratchslots.go`, `internal/cli/run/runmount.go`) do not survive restarts. Shipped `scratch_dir` (`610f3fc3b`) unblocks Tier-2 scratch on container setups today, but mounts one shared host directory across every container jail and omits `/scratch` from the agent briefing's persistence map (`internal/cli/run/persistencemap.go`).

**Cost.** Keeping `scratch_dir` alongside [`storage-tiers.md`](storage-tiers.md) maintains two multi-disk placement surfaces and (while shared) weakens per-workspace isolation (`P4`, [`cache-isolation.md`](cache-isolation.md)). Retiring `scratch_dir` onto [`storage-tiers.md`](storage-tiers.md) requires waiting for `storage-tiers` implementation and deprecating a shipped user config key. Hardcoding a `statfs` ban on btrfs would reject separate unbacked local btrfs subvolumes that the request itself cites as an example.

**Needs your ruling:** [OQ-T2S1](#OQ-T2S1), [OQ-T2S2](#OQ-T2S2).

**Reads with:** [`storage-tiers.md`](storage-tiers.md) (accepted design `BS-D1`–`BS-D18`, principles `P1`–`P5`), [`cache-isolation.md`](cache-isolation.md) (per-workspace writable isolation), [`jail-home.md`](../reference/jail-home.md#storage-classes-and-the-durable-dir) (restart-surviving durable-dir contract and persistence map), [`what-yolo-is.md`](../reference/what-yolo-is.md) (tool-neutral core).

---

## 1. What already shipped in `610f3fc3b`

Verified against `7fbbc661e`:

- **User-scope config key:** `config.ScratchDirKey` (`"scratch_dir"`) in `internal/config/scratchdir.go` (`HasExplicitScratchDir`, `LoadScratchDir`, `ValidateScratchDirValue`, `CheckScratchDirBoundaries`, `CheckScratchDirWorkspaceOverlap`) and `internal/config/validate.go` (`validateScratchDir`), documented in `internal/cli/config_ref.txt` and `userguide/reference/settings-per-setup.md`.
- **Scope and safety:** Read strictly from user config (`~/.config/yolo-jail/config.toml` or legacy JSONC plus trusted `include_if_found`); refused in workspace, workspace-local, per-workspace, pack, and assembled config. Inert inside nested jails (`inJail()`) and sealed builds (`o.Sealed`). Requires an existing absolute host directory (leading `~` expanded, never auto-created, no `:`, resolved once with `filepath.EvalSymlinks`), outside `paths.WritableSourceScopeBreach` and disjoint from the workspace.
- **Container mount and env var:** `internal/cli/run/run.go` (`runContainer`), `internal/cli/run/assemble.go` (`assembleInput.scratchDir`, `assembleRunCmd`), and `internal/cli/run/assemble_parts.go` (`podmanBaseMounts`, `appleContainerBaseMounts`) bind `in.scratchDir` read-write at `paths.ContainerScratchDir` (`/scratch`) and export `paths.ScratchDirEnv` (`YOLO_SCRATCH_DIR`) `=/scratch` on `podman-self` and `apple-container-self` (pinned in `internal/cli/run/scratchdir_test.go`).
- **Non-container parity:** On `seatbelt-self` and `seatbelt-yolo-account` (`macos-user`), `noteMacosUserPlatformGaps` emits `setupcensus.Warning(setupcensus.MacosUser, "scratch_dir")` and mounts nothing; `yolo host` ignores it.

What `610f3fc3b` does **not** do:

1. **No per-workspace scoping:** Every container jail mounts the same host `scratch_dir` root directly at `/scratch` rather than a per-workspace `<scratch_dir>/<workspace-id>` subdirectory.
2. **No filesystem or device probe:** `ValidateScratchDirValue` does not inspect `statfs` or compare `st_dev` against the workspace.
3. **Not in the briefing persistence map:** `persistenceMapForSources` (`internal/cli/run/persistencemap.go`) does not include `/scratch`, so the agent briefing's storage-classes section does not disclose it.
4. **No `TILLR_SCRATCH_DIR`:** Core exports only `YOLO_SCRATCH_DIR`, and `packs/` ships no `tillr` pack.

## 2. Standing rulings and remaining collisions (`YOLO-JAIL-32` Gap 1)

Two constraints are already settled by standing rulings and prune the option space before opening questions:

1. **Vendor-neutral core (settled):** Core yolo-jail does not hardcode tool-specific environment variable names such as `TILLR_SCRATCH_DIR` ([`what-yolo-is.md`](../reference/what-yolo-is.md)). Because `packs/` ships no `tillr` pack, consumers either read `YOLO_SCRATCH_DIR` directly or map `TILLR_SCRATCH_DIR` in user-scope `[env.set]` or an external consumer pack.
2. **Owner-only host paths and no silent fallback (settled, [`storage-tiers.md`](storage-tiers.md) `P3`, `P5`):** Yolo cannot provision a host filesystem itself; the host directory must come from owner-written user-scope config, and an unavailable configured directory must refuse launch rather than fall back to the workspace filesystem (already enforced by `config.LoadScratchDir` and `ValidateScratchDirValue`).

Two genuine product/policy collisions remain for owner ruling:

1. **Standalone shared `scratch_dir` vs. [`storage-tiers.md`](storage-tiers.md) (`BS-D1`, `P1`, `P4`) and [`cache-isolation.md`](cache-isolation.md):** Accepted [`storage-tiers.md`](storage-tiers.md) owns multi-disk workspace placement under one tree (`P1`: no new path or env var) with narrow per-workspace grants (`P4`: `<tier root>/yolo-tiers/<workspace id>/`). Shipped `scratch_dir` (`610f3fc3b`) adds a second standalone key, exposes `/scratch` and `YOLO_SCRATCH_DIR`, and shares one writable directory across every container jail.
2. **Filesystem/device enforcement vs. trusting the owner's path:** The request asks for a "non-btrfs" Tier-2 scratch mount while also naming "unbacked subvolume" (which on btrfs is still btrfs). Whether yolo should remain filesystem-agnostic or check for same-device (`st_dev`) overlap with `/workspace` / opt-in filesystem type is a policy choice.

## 3. Open questions

1. 💬 <a id="OQ-T2S1"></a>**OQ-T2S1: Now that user-scope `scratch_dir` (`610f3fc3b`) is shipped on trunk binding one shared host directory at `/scratch` (`YOLO_SCRATCH_DIR=/scratch`), what should the durable Tier-2 scratch contract be?**

   - **Option A — Keep shipped shared `scratch_dir` (`610f3fc3b`) as the Tier-2 contract (plus persistence-map disclosure):** Accept one owner-chosen shared `/scratch` root across container jails (`YOLO_SCRATCH_DIR=/scratch`) alongside [`storage-tiers.md`](storage-tiers.md), record the explicit `P1`/`P4` exception for opt-in user-scope `scratch_dir`, add `/scratch` to `persistenceMapForSources`, and treat `YOLO-JAIL-32` Gap 1 as satisfied.
   - **Option B — Keep `scratch_dir` / `YOLO_SCRATCH_DIR=/scratch`, but isolate each workspace under `<scratch_dir>/<workspace-id>`:** Retain the shipped `scratch_dir` key without waiting on full [`storage-tiers.md`](storage-tiers.md) symlink/move machinery, and uphold [`storage-tiers.md`](storage-tiers.md) `P4` and [`cache-isolation.md`](cache-isolation.md) by mounting a per-workspace directory (`<scratch_dir>/<workspace-id>`) at `/scratch` (plus listing `/scratch` in `persistenceMapForSources`).
   - **Option C — Retire standalone `scratch_dir` onto [`storage-tiers.md`](storage-tiers.md) (`BS-D1`):** Place the workspace durable dir (or a named workspace scratch part such as `.yolo/scratch`) on an owner-configured `storage_tiers` tier so one mechanism owns multi-disk placement with `P1` and `P4`, and deprecate/remove `scratch_dir` (owners needing a mount before `storage-tiers` lands use user-scope `mounts` + `[env.set]`).

   <!-- vantage: question id=OQ-T2S1 leaning="Option B — keep shipped scratch_dir / YOLO_SCRATCH_DIR=/scratch for immediate Tier-2 scratch, narrow each jail's bind to <scratch_dir>/<workspace-id> to uphold storage-tiers.md P4 and cache-isolation.md, and add /scratch to the briefing persistence map (or Option A if cross-workspace sharing in /scratch is explicitly desired)." -->

   _Leaning:_ Option B — keep shipped `scratch_dir` / `YOLO_SCRATCH_DIR=/scratch` for immediate Tier-2 scratch, narrow each jail's bind to `<scratch_dir>/<workspace-id>` to uphold [`storage-tiers.md`](storage-tiers.md) `P4` and [`cache-isolation.md`](cache-isolation.md), and add `/scratch` to the briefing persistence map (or Option A if cross-workspace sharing in `/scratch` is explicitly desired).

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 <a id="OQ-T2S2"></a>**OQ-T2S2: Should `scratch_dir` verify the host filesystem or device, or continue trusting the owner's configured path?**

   - **Option A — Stay filesystem-agnostic (current `610f3fc3b` behavior):** Keep generic `YOLO_SCRATCH_DIR=/scratch` (never `TILLR_SCRATCH_DIR`) with no `statfs` or `st_dev` check; once existence, directory type, and boundary checks pass, yolo trusts the owner's chosen host directory.
   - **Option B — Add a separate-device or opt-in filesystem guard:** Still tool-neutral (`YOLO_SCRATCH_DIR` only), and either warn/refuse when `scratch_dir` shares `st_dev` with the workspace (catching accidental placement on the same btrfs filesystem without banning a separate local unbacked btrfs disk/subvolume) or support an explicit opt-in filesystem check (e.g., `expected_fs`).

   <!-- vantage: question id=OQ-T2S2 leaning="Option A — stay filesystem-agnostic (or at most an advisory yolo check notice if scratch_dir shares st_dev with the workspace) and keep core tool-neutral (YOLO_SCRATCH_DIR only)." -->

   _Leaning:_ Option A — stay filesystem-agnostic (or at most an advisory `yolo check` notice if `scratch_dir` shares `st_dev` with the workspace) and keep core tool-neutral (`YOLO_SCRATCH_DIR` only).

   **Answer:**
   > _(empty — fill in when decided)_

## 4. Next work once ruled

No code changes land until [OQ-T2S1](#OQ-T2S1) and [OQ-T2S2](#OQ-T2S2) are answered:

- **If [`OQ-T2S1`](#OQ-T2S1) picks Option A:** Add `/scratch` (`jailcontent.PathMachineDurable`) to `persistenceMapForSources` in `internal/cli/run/persistencemap.go`, pin it in `TestThePersistenceMapIsTheMountPlan`, document the `P1`/`P4` exception, and close `YOLO-JAIL-32` Gap 1.
- **If [`OQ-T2S1`](#OQ-T2S1) picks Option B:** Scope `scratch_dir` per workspace under `<scratch_dir>/<workspace-id>` (matching `internal/config/workspacefile.go`'s `<folder>-<hash>` identity), add `/scratch` (`jailcontent.PathWorkspaceDurable`) to `persistenceMapForSources`, update `internal/cli/config_ref.txt`, and pin the per-workspace bind and persistence map in unit tests.
- **If [`OQ-T2S1`](#OQ-T2S1) picks Option C:** Deprecate/retire `scratch_dir` and route Tier-2 durable scratch through [`storage-tiers-plan.md`](storage-tiers-plan.md).
- **If [`OQ-T2S2`](#OQ-T2S2) picks Option B:** Implement the chosen `st_dev` or opt-in filesystem check in `internal/config/scratchdir.go` / `internal/cli/check/` with call-site unit tests.
