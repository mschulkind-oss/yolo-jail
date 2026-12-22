---
title: "Bounded store GC: host snapshots and active agent staging"
status: accepted
stage: CURRENT
verified: 2026-12-22
verified_commit: 1bcd7bfc0
covers:
  - internal/hostlease/hostlease.go
  - internal/hostlease/hostlease_test.go
  - internal/hostfloor/ensure.go
  - internal/hostfloor/reconcile.go
  - internal/cli/hosttrees.go
  - internal/cli/host.go
  - internal/cli/hostfloor.go
  - internal/prune/hostfloor.go
  - internal/prune/hosttrees.go
  - internal/prune/hostsnapshotleases_test.go
  - internal/prune/agentstaging.go
  - internal/prune/staleagentsubdirs_test.go
tags: [storage, gc, host-floor, host-trees, leases, agents, staging, evergreen]
summary: "Inherited shared-flock version leases and keep-3 automatic GC for host-floor/programs and host-trees (BGC-D2), plus fail-closed intra-root stale staging sweeps under active agents/<cname>/ directories (BGC-D3)."
---

# Bounded store GC: host snapshots and active agent staging

**Status:** Verified 2026-12-22 against `1bcd7bfc0`. Part of the [Bounded store garbage collection](README.md) reference.

Host agent sessions exec directly into materialized version directories without a container runtime to enumerate them, while crashed container launches strand old staging directories inside still-active `agents/<cname>/` roots. Two independent mechanisms bound those stores: kernel-enforced per-version `.lease` locks for `host-floor/programs/` and `host-trees/` ([`BGC-D2`](README.md#BGC-D2)), and a tri-state-gated subdirectory sweep for active `agents/<cname>/` trees ([`BGC-D3`](README.md#BGC-D3)).

## Host snapshot leases (`host-floor/programs` and `host-trees`)

Every newly materialized host-floor program directory (`host-floor/programs/<bin>/<version>/`) and host patched-extension tree (`host-trees/<slug>/<version>/`) carries a `.lease` file so automatic maintenance can distinguish live host sessions from superseded builds without asking `yolo host apply` to exist.

### Lease lifecycle (`internal/hostlease`)

1. **Creation before publication:** `hostfloor` installs call `hostlease.Create(dir)` before writing `.yolo-floor-complete`, and `materializeHostTree` calls `hostlease.Create(tmp)` before renaming the published directory into place. Already-existing versions are returned untouched without retrofitting a lease. Creation is best-effort: an error is ignored and leaves the directory in pre-lease (legacy) state.
2. **Acquisition at host launch:** `acquireHostLeases` in `internal/cli/host.go` acquires blocking shared `flock` locks (`LOCK_SH`, mode `0600`) on the served floor version returned by `Floor.ServedLauncherVersionDir` and on each deduplicated linked host-tree directory from the ownership manifest. Resident execution holds those descriptors until return (`defer leases.Close()`).
3. **Inheritance across `exec`:** Go opens every file descriptor with `FD_CLOEXEC` set. Immediately before `exec`, `Leases.KeepAcrossExec` clears `FD_CLOEXEC` (`unix.FcntlInt(fd, unix.F_SETFD, 0)`) so the exec'd host program inherits the shared lock and the kernel releases it automatically on normal exit or `SIGKILL`.
4. **Liveness probe (`hostlease.Busy`):** attempts a nonblocking exclusive lock (`LOCK_EX | LOCK_NB`), immediately unlocks on success, and returns `(busy, known)`:
   - missing `.lease` file → `(false, true)` (automatic callers separately check `hostlease.Has` to detect legacy directories);
   - `EWOULDBLOCK` → `(true, true)` (a live host session holds the version);
   - any other open or `flock` error → `(false, false)` (unknown state).

> [!WARNING]
> **Lease failure and probe-window limits.** `acquireHostLeases` silently skips acquisition and manifest-load errors, and a `KeepAcrossExec` error logs a warning without refusing launch — so an acquisition failure on an already-leased version directory does not downgrade it to legacy. In addition, `hostlease.Busy` releases its exclusive probe before `os.RemoveAll`; for `host-floor`, `Floor.ReclaimSuperseded` holds the per-program nonblocking install lock across the check and delete, while `host-trees` holds no cross-deletion exclusive lease fence.

### Automatic vs. explicit snapshot retention

| Mode | Callers and entry points | Kept versions | Legacy (no `.lease`) and error handling |
| :--- | :--- | :--- | :--- |
| **Automatic** | Quiet post-launch housekeeping and hourly `store-gc` via `prune.PruneHostFloorLeased` (`Floor.ReclaimSuperseded`) and `prune.PruneHostTreesLeased` | Active/linked version + newest `HostSnapshotKeep - 1` superseded versions (by completion-marker mtime for floor, directory mtime for trees) + every busy or unknown lease | **All legacy pre-lease directories are retained.** Preflight declines the entire floor family on a corrupt `records/<bin>.json`, and declines host-trees on an unreadable/unparseable `host-skills-manifest.json` (absent manifest = empty linkage; failed individual `Readlink` or `.tmp-*` entries are skipped). |
| **Explicit manual** | `yolo prune` / `yolo prune --apply` via `prune.PruneHostFloorRetained` (`Floor.RemoveRetainedVersions`) and `prune.PruneHostTrees` | Active/linked version + versions with a known-busy `.lease` (no rollback cushion) | Removes unreferenced legacy pre-lease directories after printing the running-session warning so operators can clear historical debt in one command. |

> [!WARNING]
> **Explicit cleanup is not fail-closed on unknown lease errors.** Both `Floor.RemoveRetainedVersions` and `prune.PruneHostTrees` discard `hostlease.Busy`'s `known` boolean; an unreadable `.lease` file blocks automatic deletion but does not block explicit `yolo prune --apply`. Similarly, explicit floor enumeration skips a program whose existing record is unreadable rather than declining the whole family.

### The `yolo host apply` boundary

Rendering via `yolo host apply` never invokes `PruneHostFloorLeased` or `PruneHostTreesLeased` and never deletes completed superseded program snapshots. During `applyHostFloor`, `Floor.Reconcile(progs, write)` still unlinks deselected launchers and records and calls `dropUnusedNode` to remove unused floor Node releases when no selected or unreadable record requires them ([`host-agent-environment.md`](../host-agent-environment.md#deselection-and-old-build-reclaim)). Host apply does not emit a `storegc` wake event at this commit.

## Intra-root stale agent staging (`agents/<cname>/`)

Whole-root orphan cleanup (`PruneOrphanAgentStagingGuarded`, [`disk-footprint.md`](../disk-footprint.md#lifecycle-sweeps)) spares every `agents/<cname>/` directory whose container is live or tracked. When a jail dies abruptly (`SIGKILL`, OOM, host reboot) and later restarts under the same `<cname>`, prior `pack-trees/`, `home/`, and `.discard/` subdirectories accumulate inside that active root.

### Tri-state precondition gate

`prune.PruneStaleAgentSubdirsGuarded` enters **only** `<cname>` directories present in `known` (leaving unknown names to the whole-root orphan sweep) and requires **all three** evidence booleans to be `true`:

- `liveKnown` — the container runtime enumerated live containers,
- `sessionsKnown` — `SessionStagingNames` enumerated macOS/host-services sessions (preserving both live and unknown-state sessions; total enumeration failure returns `ok = false`), and
- `mountsKnown` — `LiveMountSourceSet` inspected every live container's mounts (failing closed if enumeration or **any** container inspect fails; supports both Podman and Apple Container inspect shapes).

If any of the three is `false`, the sweep declines and removes zero entries.

### Subdirectory protection rules

Inside each active `agents/<cname>/`, three subdirectories are inspected:

- **`pack-trees/`:** protects every entry whose name starts with `.live` (including `.live` and `.live-launch`), the tree named by `.live` together with its `.forks.json` and `.digests.json` sidecars, any entry younger than the grace floor, and any entry matched by `mountedUnder`. An existing `.live` pointer that cannot be read skips that `<cname>`'s entire `pack-trees/` sweep.
- **`home/`:** protects any entry younger than the grace floor or matched by `mountedUnder`.
- **`.discard/`:** age-only eligibility past the grace floor, cleaning up interrupted `yolo internal discard-rm` batches without applying mount checks.

`mountedUnder` compares both cleaned original paths and symlink-resolved candidate paths against live mount sources, protecting mounts at the entry itself or any descendant path. Note that sidecar unit protection (`.forks.json` / `.digests.json`) applies to the current `.live` tree; for an older still-mounted non-current tree, `mountedUnder` protects the mounted tree directory itself rather than its sibling sidecars.

### Sealed-tree removal and guard behavior

Because staged pack trees are sealed `0555`, eligible entries are removed via `packsrc.RemoveSealedSkillTree(agentsDir, entry)` rather than plain `os.RemoveAll`. Automatic callers pass `prune.Guard`, whose recheck re-verifies directory mtime and `.live` under `locks/housekeeping.lock`; manual `yolo prune --apply` passes a `nil` guard (keeping the initial checks while bypassing the guard-time recheck).

## What host-snapshot and staging GC does not do

- Automatic host-snapshot GC never guesses session liveness from `ps` or directory age for legacy pre-lease directories.
- `PruneStaleAgentSubdirsGuarded` does not touch whole-directory orphans (owned by `PruneOrphanAgentStagingGuarded`) and does not discharge the separate automatic-wiring gap for macOS `/Users/Shared/yolo-staged/{home-overlay,ctx}` tracked in [`disk-footprint.md`](../disk-footprint.md#owed-measurements).

## Current values

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Host snapshot lease file | `.lease` (mode `0600`, `LOCK_SH` inherited across `exec`) | `hostlease.FileName` (`internal/hostlease/hostlease.go`) |
| Host snapshot keep-N (automatic) | `3` (active/linked + `2` newest superseded) | `prune.HostSnapshotKeep` (`internal/prune/hosttrees.go`) |
| Floor completion marker & records | `.yolo-floor-complete`, `records/<bin>.json` | `internal/hostfloor/ensure.go`, `reconcile.go` |
| Host-trees ownership manifest | `host-skills-manifest.json` | `internal/prune/hosttrees.go` (`linkedHostTreeTargets`) |
| Active-root stale staging grace | `1 h` | `prune.StaleAgentSubdirGrace` (`internal/prune/agentstaging.go`) |
| Protected `.live` sidecars | `.live*`, `<live-tree>.forks.json`, `<live-tree>.digests.json` | `internal/prune/agentstaging.go` (`PruneStaleAgentSubdirsGuarded`) |

## Where the code lives

| Responsibility | Package and anchors |
| :--- | :--- |
| Shared `flock` lease creation, exec inheritance, nonblocking probe | `internal/hostlease` (`Create`, `Has`, `Acquire`, `Lease.KeepAcrossExec`, `Leases.KeepAcrossExec`, `Busy`) |
| Lease creation at materialization and launch acquisition | `internal/hostfloor` (`ensure.go`), `internal/cli` (`hosttrees.go`: `materializeHostTree`; `host.go`: `acquireHostLeases`) |
| Automatic and explicit host-floor reclaimers | `internal/hostfloor` (`Floor.ReclaimSuperseded`, `Floor.RemoveRetainedVersions`), `internal/prune` (`PruneHostFloorLeased`, `PruneHostFloorRetained`) |
| Automatic and explicit host-tree reclaimers | `internal/prune` (`PruneHostTreesLeased`, `PruneHostTrees`, `linkedHostTreeTargets`) |
| Intra-`<cname>` stale staging sweep and mount/session liveness | `internal/prune` (`PruneStaleAgentSubdirsGuarded`, `LiveMountSourceSet`, `SessionStagingNames`, `mountedUnder`) |
