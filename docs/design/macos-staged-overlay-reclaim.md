---
title: "macos-user staged home-overlay and ctx reclaim and APFS-cloned staging"
date: 2026-12-11
tags: [macos, seatbelt, macos-user, disk-footprint, prune, design]
summary: "Adds liveness-gated yolo prune --apply reclaimers (PruneStagedHomeOverlays and PruneStagedCtx) for /Users/Shared/yolo-staged/{home-overlay,ctx}, reflects them in yolo stores, and uses APFS clonefile(2) with regular-copy fallback when staging home-overlay trees. Acknowledges GC-D1: manual prune establishes the guarded family authority (automatic-store-gc.md P5) while automatic invocation remains owed follow-up work."
status: accepted
stage: BUILT
depends-on:
  - automatic-store-gc.md
  - ../lab-reports/2026-12-10-mac-staged-home-overlays-are-never-reclaimed.md
next: "Graduate MSO-D1 through MSO-D3 into docs/reference/disk-footprint.md, delete this doc and its companion plan (MSO-D4), and wire PruneStagedHomeOverlays and PruneStagedCtx into automatic maintenance (GC-D1 / GC-D2) as follow-up"
---

# macos-user staged home-overlay and ctx reclaim and APFS-cloned staging

**Status:** 2026-12-16 (verified at `3b3442a02`). Built on trunk: [`MSO-D1`](#MSO-D1) (`95a6d3c29`), [`MSO-D2`](#MSO-D2) (`23bedd126`), and [`MSO-D3`](#MSO-D3) (`703f9c3db`) are implemented and unit-tested; [`MSO-D4`](#MSO-D4) settles graduation into [`docs/reference/disk-footprint.md`](../reference/disk-footprint.md) and authorizes deleting this design doc and its companion plan during graduation. UNMEASURED: live APFS physical-block savings on a macOS host have not been measured post-build. [§1](#1-problem-and-current-state) below preserves the pre-build state audited at `a49bfae29` (2026-12-11). Every design decision (`MSO-D1`–`MSO-D4`) is a designer decision (with `MSO-D1`–`MSO-D3` from the operator's request) that the owner may overturn; wiring these guarded reclaimers into automatic maintenance ([GC-D1](automatic-store-gc.md#GC-D1) / [GC-D2](automatic-store-gc.md#GC-D2)) remains owed follow-up work.

> **In short.** Give macos-user's staged `home-overlay/` and `ctx/` directories a fail-closed, liveness-gated reclaimer (`macosuser.PruneStagedHomeOverlays` and `macosuser.PruneStagedCtx`) wired into `yolo prune` / `yolo prune --apply` and `yolo stores`, and stage `home-overlay/` via APFS `clonefile(2)` (with transparent regular-copy fallback) so workspaces on APFS share physical blocks instead of duplicating 150–250 MiB per jail.

**Why it matters.** On macOS, `/Users/Shared/yolo-staged/home-overlay/` grew to 7.4–10 GiB across 633 entries (44 real-workspace entries of 117–259 MiB each, mostly `.pi/agent/yolo-patched`, plus 565 integration-test entries), with `ctx/` (867 entries) sharing the same unreclaimed shape ([lab report](../lab-reports/2026-12-10-mac-staged-home-overlays-are-never-reclaimed.md#1-the-store-and-what-yolo-stores-says-about-it)). Deleted workspaces can never replace their staged copy.

**Reconciliation with [GC-D1](automatic-store-gc.md#GC-D1).** Owner ruling [GC-D1](automatic-store-gc.md#GC-D1) (2026-10-28) requires automatic maintenance so routine manual pruning is not needed to stop disk growth, and [`automatic-store-gc.md`](automatic-store-gc.md#safety-before-recurrence) P5 (*One deletion protocol*) requires manual prune and automatic passes to share one guarded family authority. This design delivers that guarded family authority (`PruneStagedHomeOverlays`, `PruneStagedCtx`) wired into `yolo prune --apply` and `yolo stores`, plus APFS copy-on-write staging. Manual `yolo prune --apply` does **not** close or waive [GC-D1](automatic-store-gc.md#GC-D1): wiring these same guarded reclaimers into automatic maintenance (`runMacosUserHousekeeping` in `internal/cli/run/housekeeping.go` and/or the hourly coordinator in [`automatic-store-gc.md`](automatic-store-gc.md#GC-D2)) remains explicitly owed follow-up work.

**Reads with:** [lab report](../lab-reports/2026-12-10-mac-staged-home-overlays-are-never-reclaimed.md), [`automatic-store-gc.md`](automatic-store-gc.md), [`macos-staged-overlay-reclaim-plan.md`](macos-staged-overlay-reclaim-plan.md).

---

## 1. Problem and current state

Audited at `a49bfae29` (2026-12-11):

- **Staging layout (`internal/macosuser/macosuser.go`):** `StagedHomeOverlay` places each jail's staged skills, briefings, and patched extension overlay at `<stateDir>/home-overlay/<cname>` (sealed `a-w,a+rX`), and `StagedCtxRoot` places each jail's staged context tree at `<stateDir>/ctx/<cname>`. Both are keyed by `<cname>` (one per workspace and setup), not per launch.
- **No reclaimer (`internal/cli/stores/inventory.go`):** In `macosUserStateRows` and `macosUserPerWorkspaceLeaves`, only `packs` has a reclaimer (`macosuser.PrunePackTrees`, `VerdictYolo`, trigger `yolo prune --apply`). Both `home-overlay` and `ctx` report `VerdictHuman` with `Reclaimer{Detail: "a launch replaces its own jail's copy; nothing removes another's"}` (empty `Func`, rendered as `none`).
- **Existing liveness-gated pattern (`internal/macosuser/packtreeproof.go`):** `PrunePackTrees` (delegating to `reapPackTrees`) sweeps `<stateDir>/packs/` using `liveSessionCnames(SessionRecordsDir())` and `guestProcessesReal(mode)` via `packTreeHolders`, declining the entire sweep when the directory, session records, or sandbox process table cannot be queried, keeping entries owned by another UID, and unsealing before removal on `apply == true`.
- **Full-block copy on staging (`internal/macosuser/macosuser.go`):** `StageHomeOverlayCommands` copies `<hostOverlay>` to `<dst>.new` via `/bin/cp -R`, which allocates fresh physical blocks on APFS for every file even when the host overlay and `/Users/Shared/yolo-staged` sit on the same APFS volume. `HomeOverlayStagedCurrent` skips re-staging when digests match, but every distinct workspace still allocates its own copy.
- **Prune wiring (`internal/cli/commands.go`, `internal/prune/prunecmd.go`):** `pruneOptions` injects `opts.GuestPackTrees = guestPackTreeSweep` (wrapping `macosuser.PrunePackTrees` through `guestPackTreeReap` into `prune.EmbeddedReap`), and `prune.Run` renders the section and accumulates reclaimed bytes into `totalSaved`.

---

## 2. Design decisions

### 2.1 Liveness-gated family authority and GC-D1 boundary (`MSO-D1`)

Add two exported reclaimers in `internal/macosuser`:

- `PruneStagedHomeOverlays(mode Mode, apply bool) PackTreeReap`: sweeps `<stateDir>/home-overlay/`.
- `PruneStagedCtx(mode Mode, apply bool) PackTreeReap`: sweeps `<stateDir>/ctx/`.

Both delegate to a shared injectable helper `reapStagedDir(sd, leaf, sessionDir string, procs func() ([]GuestProc, error), run func([]string) int, uid int, apply bool) PackTreeReap` that reuses `PackTreeReap` / `PackTreeReapEntry` and enforces the same fail-closed reaper contract as `reapPackTrees`:

1. **Absent directory:** If `<sd>/<leaf>` does not exist, return `Applicable: false` (quiet no-op, not a decline).
2. **Unreadable directory:** If `os.ReadDir` fails for any other error, return `Applicable: true` with `Declined` set.
3. **Candidate selection:** Consider directory entries (skipping non-directories and symlinks via `os.Lstat`). Keep any entry owned by another UID (`Reason: "another account's"`). Derive the jail name `cname` from the entry name, stripping a trailing `.new` suffix so an in-progress or interrupted staging sibling `<cname>.new` is gated by `<cname>`'s liveness.
4. **Fail-closed runtime liveness:**
   - Query `liveSessionCnames(sessionDir)`. If `known == false`, set `Declined` and return without removing anything.
   - Query `procs()`. If `procs()` returns an error, set `Declined` and return without removing anything.
5. **Per-entry protection:**
   - If `liveSessions[cname]` is true, keep with `Reason: "its workspace has a running session"`.
   - If `packTreeHolders(procList, 0, nil, tree.mtime)` is non-empty, keep with `Reason: "a sandbox process may still read it"` (with formatted holder detail, matching `reapPackTrees`).
6. **Dry-run and apply:** Measure each eligible entry's bytes. When `apply == false`, report it in `Removed` without touching the filesystem. When `apply == true`, unseal and remove via the existing `removeSealedTree` / `removeSealedCommands` path (recording any removal error on `PackTreeReapEntry.Err`).

**Relationship to [GC-D1](automatic-store-gc.md#GC-D1):** `MSO-D1` intentionally implements the single guarded family authority ([`automatic-store-gc.md`](automatic-store-gc.md#safety-before-recurrence) P5) and exposes it through `yolo prune` / `yolo prune --apply`. It does **not** supersede [GC-D1](automatic-store-gc.md#GC-D1) and does **not** claim that manual `yolo prune --apply` alone satisfies the owner's no-manual-pruning requirement. Automatic invocation (wiring `PruneStagedHomeOverlays` and `PruneStagedCtx` into `runMacosUserHousekeeping` and/or the hourly coordinator from [GC-D2](automatic-store-gc.md#GC-D2)) is tracked as follow-up work built on this same family authority.

### 2.2 `yolo prune` and `yolo stores` integration (`MSO-D2`)

- **`internal/prune/prunecmd.go`:** Add `GuestHomeOverlays func(apply bool) (EmbeddedReap, bool)` and `GuestCtxDirs func(apply bool) (EmbeddedReap, bool)` to `prune.Options`. In `prune.Run`, invoke each right after `opts.GuestPackTrees` using `renderEmbeddedReap`, propagating `Declined` via `decline()`, accumulating `Bytes` into `totalSaved`, and emitting JSON report categories `"macos_guest_home_overlays"` and `"macos_guest_ctx_dirs"`.
- **`internal/cli/commands.go`:** Wire `opts.GuestHomeOverlays = guestHomeOverlaySweep` and `opts.GuestCtxDirs = guestCtxSweep` in `pruneOptions`, backed by swappable package variables `pruneStagedHomeOverlays = macosuser.PruneStagedHomeOverlays` and `pruneStagedCtx = macosuser.PruneStagedCtx`, reusing `guestPackTreeReap`.
- **`internal/cli/stores/inventory.go`:** In `macosUserStateRows`, for non-legacy `stagingFlavor` rows:
  - `"home-overlay"` sets `Verdict: VerdictYolo` and `Reclaimer{Func: "macosuser.PruneStagedHomeOverlays", Detail: "staged overlays for jails with no running session and no sandbox process that may read them", Trigger: "yolo prune --apply"}`.
  - `"ctx"` sets `Verdict: VerdictYolo` and `Reclaimer{Func: "macosuser.PruneStagedCtx", Detail: "staged context trees for jails with no running session and no sandbox process that may read them", Trigger: "yolo prune --apply"}`.
  - Legacy `/var/yolo-jail` (`f.legacy == true`), `env/`, and loose `profile-*.sb` rows keep their existing `VerdictHuman` notes and manual commands unchanged.

### 2.3 APFS copy-on-write cloning for staged home overlays (`MSO-D3`)

Replace the `/bin/cp -R` step of home-overlay staging with an in-process Go tree copier (`copyTree` in `internal/macosuser/copytree.go`) that attempts APFS `clonefile(2)` per regular file on macOS (`copytree_darwin.go`, calling `golang.org/x/sys/unix.Clonefile`, mirroring `internal/packstage/clone_darwin.go`) and transparently falls back to a regular `io.Copy` when `clonefile` returns an error (such as `EXDEV`, `ENOTSUP`, or non-APFS filesystems) or on non-darwin platforms (`copytree_other.go`).

- **Preserved semantics:**
  - Directories are created fresh with `os.MkdirAll`; symlinks are recreated with `os.Readlink` / `os.Symlink` (never dereferenced into host files outside the composed overlay); regular files are cloned or copied with their mode bits.
  - The existing staging invariants stay intact: `HomeOverlayStagedCurrent` still skips staging when the digest matches; `copyTree` populates `<dst>.new`, after which the existing seal (`chmod -R a-w,a+rX`), manifest drop (`dropListScript`), old-tree unseal/remove (`removeSealedCommands`), and atomic swap (`mv -f <dst>.new <dst>`) run unchanged.
  - `RunPlan` records the staged home-overlay source/destination so `orchestrator.go` runs `copyTree` before the post-copy seal/swap commands under the existing home-overlay timing span.
- **Why APFS `clonefile(2)` over cross-workspace shared subtrees:**
  - Keeps every jail's `<stateDir>/home-overlay/<cname>` self-contained and independently reclaimable by `PruneStagedHomeOverlays`, requiring zero changes to Seatbelt read rules, `YOLO_DARWIN_HOME_OVERLAY`, or `entrypoint.InstallHomeOverlay`, and zero cross-workspace refcounting.
- **Honest non-claim:** `clonefile(2)` shares physical APFS blocks between source and staged copy on the same APFS volume; logical byte walks (`yolo stores` logical sizing) still sum each staged tree's logical file sizes, and cross-volume or non-APFS staging falls back to a regular copy without failing the launch.

### 2.4 Graduation and retirement contract (`MSO-D4`)

Per the repository's graduation rules ([`docs/plans/README.md#oq-dt1`](../plans/README.md#oq-dt1), fold into an existing reference rather than mint a second authority):

1. **Target reference:** Fold `MSO-D1`, `MSO-D2`, and `MSO-D3` into [`docs/reference/disk-footprint.md`](../reference/disk-footprint.md), which already owns `yolo prune`, `yolo stores`, and `macos-user` staging sweeps ([`BF-D2`](../reference/disk-footprint.md#BF-D2), [`BF-D3`](../reference/disk-footprint.md#BF-D3)):
   - Add `internal/macosuser/stagedreap.go`, `internal/macosuser/copytree.go`, `internal/macosuser/copytree_darwin.go`, and `internal/macosuser/copytree_other.go` to `covers:` and the component table.
   - Document the fail-closed, liveness-gated `home-overlay/` and `ctx/` reclaimers (`macosuser.PruneStagedHomeOverlays`, `macosuser.PruneStagedCtx`, `reapStagedDir`), their `yolo prune` (`GuestHomeOverlays`, `GuestCtxDirs`, JSON categories `"macos_guest_home_overlays"` and `"macos_guest_ctx_dirs"`) and `yolo stores` (`macosUserStateRows`, `VerdictYolo`, `Trigger: "yolo prune --apply"`) integration, and APFS `clonefile(2)` home-overlay staging (`copyTree`, `cloneOrCopyFile` via `unix.Clonefile` with `io.Copy` fallback).
   - Preserve explicit HTML anchors `<a id="MSO-D1"></a>`, `<a id="MSO-D2"></a>`, and `<a id="MSO-D3"></a>` in [`docs/reference/disk-footprint.md#why-its-this-way`](../reference/disk-footprint.md#why-its-this-way) so Go comments (`internal/macosuser/stagedreap.go`, `internal/macosuser/macosuser.go`, `internal/macosuser/runplan.go`, `internal/macosuser/orchestrator.go`, `internal/prune/prunecmd.go`) and doc links keep resolving.
   - Carry both open caveats into [`docs/reference/disk-footprint.md#owed-measurements`](../reference/disk-footprint.md#owed-measurements) and update its existing `macos-user` storage bullet so it distinguishes the reclaimed `/Users/Shared/yolo-staged/{packs,home-overlay,ctx}` trees from legacy `/var/yolo-jail` and sandbox-account caches:
     - **UNMEASURED:** live APFS physical-block savings on a macOS host have not been measured post-build.
     - **GC-D1 / GC-D2 follow-up:** `MSO-D1` establishes the single guarded deletion protocol ([`automatic-store-gc.md`](automatic-store-gc.md#safety-before-recurrence) P5) for `yolo prune --apply`; wiring automatic invocation into `runMacosUserHousekeeping` and/or the hourly coordinator ([`GC-D1`](automatic-store-gc.md#GC-D1) / [`GC-D2`](automatic-store-gc.md#GC-D2)) remains owed follow-up work.
   - Add a brief cross-link from [`docs/reference/macos-user-home-tiers.md#the-overlay-replaces-its-destinations-and-nothing-else`](../reference/macos-user-home-tiers.md#the-overlay-replaces-its-destinations-and-nothing-else) and [`docs/reference/macos-user-privilege-lifecycle.md#host-owned-staging-root`](../reference/macos-user-privilege-lifecycle.md#host-owned-staging-root) to `docs/reference/disk-footprint.md` for `home-overlay/` and `ctx/` reclaim and APFS `clonefile(2)` staging.
2. **Designer-authorized deletion of both design files:** Zero open questions remain, so no stub is needed ([`docs/plans/README.md#oq-dt1`](../plans/README.md#oq-dt1)). The graduation run (on the `build` or `docs` seat) is explicitly authorized and directed by the design seat to **delete** both `docs/design/macos-staged-overlay-reclaim.md` and its companion plan `docs/design/macos-staged-overlay-reclaim-plan.md` in the graduation commit once the settled body and `MSO-D1`–`MSO-D3` anchors are folded into `docs/reference/disk-footprint.md`. Removing these two files during graduation executes this settled decision (`MSO-D4`) rather than redesigning settled decisions.
3. **Inbound link rewrites:** Rewrite the external inbound link in `docs/plans/roadmap.md` (`v0.23` item 32, currently `../design/macos-staged-overlay-reclaim.md`) to `../reference/disk-footprint.md#MSO-D3`, and link the `v0.21.0..HEAD` built summary bullet for `MSO-D1`–`MSO-D3` to `../reference/disk-footprint.md#MSO-D1`. Go comments cite bare `MSO-D1`–`MSO-D3` IDs without a `docs/design/` path, so no Go edits are needed.

---

## 3. Open Questions

None. Every decision is settled in the [Decision Ledger](#4-decision-ledger) as a designer decision that the owner may overturn; [GC-D1](automatic-store-gc.md#GC-D1) is preserved without contradiction.

---

## 4. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MSO-D1"></a>**MSO-D1** | *Designer decision (2026-12-11, from the operator's request; reversible by the owner).* Add fail-closed, liveness-gated family reclaimers `macosuser.PruneStagedHomeOverlays` and `macosuser.PruneStagedCtx` backed by a shared `reapStagedDir` helper matching `macosuser.PrunePackTrees` (checking `liveSessionCnames` and `packTreeHolders`, declining on any query failure, keeping other UIDs, unsealing on `apply`). Exposed via `yolo prune` / `yolo prune --apply` as the guarded deletion protocol ([`automatic-store-gc.md`](automatic-store-gc.md#safety-before-recurrence) P5). **GC-D1 reconciliation:** Explicitly acknowledges owner ruling [GC-D1](automatic-store-gc.md#GC-D1) and does not supersede or waive it; manual prune alone does not satisfy GC-D1, and automatic invocation via `runMacosUserHousekeeping` / the [GC-D2](automatic-store-gc.md#GC-D2) coordinator remains owed follow-up work. | 2026-12-11 | [§2.1](#21-liveness-gated-family-authority-and-gc-d1-boundary-mso-d1) | `95a6d3c29` (`internal/macosuser/stagedreap.go`, `stagedreap_test.go`) |
| <a id="MSO-D2"></a>**MSO-D2** | *Designer decision (2026-12-11, from the operator's request; reversible by the owner).* Wire `PruneStagedHomeOverlays` and `PruneStagedCtx` into `prune.Options` (`GuestHomeOverlays`, `GuestCtxDirs`), `pruneOptions` in `internal/cli/commands.go`, and `macosUserStateRows` in `internal/cli/stores/inventory.go` (`VerdictYolo`, `Trigger: "yolo prune --apply"` for non-legacy `home-overlay` and `ctx`, leaving legacy `/var/yolo-jail`, `env/`, and loose `profile-*.sb` unchanged). | 2026-12-11 | [§2.2](#22-yolo-prune-and-yolo-stores-integration-mso-d2) | `23bedd126` (`internal/prune/prunecmd.go`, `internal/cli/commands.go`, `internal/cli/stores/inventory.go`, tests) |
| <a id="MSO-D3"></a>**MSO-D3** | *Designer decision (2026-12-11, from the operator's request; reversible by the owner).* Stage `home-overlay/` via an in-process Go `copyTree` helper using APFS `unix.Clonefile` per regular file on macOS (`copytree_darwin.go`) with transparent `io.Copy` fallback (`copytree_other.go` and cross-volume/non-APFS errors), preserving `HomeOverlayStagedCurrent`, sealing, and atomic swap. Rejected alternative: cross-workspace shared content-addressed subtrees (adds Seatbelt/entrypoint layout changes and cross-workspace refcounting). | 2026-12-11 | [§2.3](#23-apfs-copy-on-write-cloning-for-staged-home-overlays-mso-d3) | `703f9c3db` (`internal/macosuser/copytree.go`, `copytree_darwin.go`, `copytree_other.go`, `macosuser.go`, `runplan.go`, `orchestrator.go`, tests) |
| <a id="MSO-D4"></a>**MSO-D4** | *Designer decision (2026-12-16; reversible by the owner).* Graduate `MSO-D1`–`MSO-D3` by folding them into [`docs/reference/disk-footprint.md`](../reference/disk-footprint.md) (preserving explicit `#MSO-D1`, `#MSO-D2`, and `#MSO-D3` anchors in `## Why it's this way`, carrying forward the `UNMEASURED` APFS physical-block savings note and owed `GC-D1`/`GC-D2` automatic-maintenance follow-up in `## Owed measurements and open gaps`, and cross-linking from `macos-user-home-tiers.md` and `macos-user-privilege-lifecycle.md`). Explicitly authorizes the graduation run (`build` or `docs` seat) to delete both `docs/design/macos-staged-overlay-reclaim.md` and `docs/design/macos-staged-overlay-reclaim-plan.md` in the graduation commit and rewrite `docs/plans/roadmap.md` inbound links. Rejected alternative: minting a standalone `docs/reference/macos-staged-overlay-reclaim.md` (violates [`OQ-DT1`](../plans/README.md#oq-dt1)'s fold-into-existing-authority rule). | 2026-12-16 | [§2.4](#24-graduation-and-retirement-contract-mso-d4) | Pending graduation |
