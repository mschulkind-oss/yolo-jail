---
title: "Bounded store GC: pack commit trees and skill imports"
status: accepted
stage: CURRENT
verified: 2026-12-22
verified_commit: 1bcd7bfc0
covers:
  - internal/packsrc/store.go
  - internal/packsrc/lock.go
  - internal/packsrc/refresh.go
  - internal/prune/packtrees.go
  - internal/prune/packtrees_test.go
  - internal/skillimports/store.go
  - internal/prune/skillimports.go
  - internal/prune/skillimports_test.go
  - internal/prune/guard.go
tags: [storage, gc, packs, skill-imports, prune, evergreen]
summary: "Sidecar-backed keep-N, age, and ceiling retention for packs/trees (BGC-D1) alongside workspace-breadcrumb orphan cleanup and lossless git object compaction for skill-imports/ (BGC-D4)."
---

# Bounded store GC: pack commit trees and skill imports

**Status:** Verified 2026-12-22 against `1bcd7bfc0`. Part of the [Bounded store garbage collection](README.md) reference.

Both `packs/trees/` and `skill-imports/` are regenerable or compactable stores backed by git objects that otherwise grow with every fetched commit or deleted workspace. Each pairs a small, self-contained metadata file with a conservative reclaimer: `packs/trees/` groups checkouts by repository and subdirectory through `.yolo-tree-meta.json` ([`BGC-D1`](README.md#BGC-D1)), while `skill-imports/` records workspace ownership in `workspace.json` so surviving partitions compact losslessly and only confirmed-deleted workspaces are removed ([`BGC-D4`](README.md#BGC-D4)).

## Pack commit trees (`packs/trees`)

A **pack commit tree** is an immutable checkout under `paths.PacksDir()/trees/<commit>` or `trees/<commit>-<subdirKey>` materialized from `packs/mirrors/<repo_slug>`. Jails never mount `packs/trees/` directly; host launches copy from it into per-jail `agents/<cname>/pack-trees/` during staging. Evicting an unused tree never destroys history because `packs/mirrors/` retains the bare git repository and re-materializes any commit locally.

### Usage sidecar (`.yolo-tree-meta.json`)

When `packsrc.Store.Materialize` finishes a checkout and writes the completion marker, and whenever `Store.Resolve` or `Store.ResolveExisting` hits an existing tree, `touchTreeMeta` records a small JSON sidecar (`packsrc.TreeMeta`: `repo_slug`, `subdir_key`, and UTC `last_used`). Legacy whole-commit fallback for a subdirectory writes an empty `subdir_key`; local-clone addresses and staged-copy fallbacks do not touch pack-store metadata.

To prevent rewrite churn across rapid launches, `touchTreeMeta` suppresses rewrites when the group identifiers already match and elapsed time is nonnegative and within the coalescing window (future timestamps are rewritten). Writes use a same-directory temp file and atomic rename without `fsync` and are best-effort: metadata write failures never abort pack resolution.

> [!NOTE]
> `Store.ResolveExisting` performs this best-effort metadata touch on hits even though it avoids git checkout.

### Retention rules and grouping

`prune.PrunePackTrees` scans the root `trees/` directory (skipping symlinks, non-directories, and failed individual `Lstat` entries) and classifies each directory into one of three buckets before building deletion candidates:

- **Grouped complete trees** (both completion marker and valid `.yolo-tree-meta.json` present): grouped by `(repo_slug, subdir_key)` and sorted by descending `last_used` (falling back to directory mtime if `last_used` is zero) with descending directory name as tie-breaker. Within each group, the planner protects:
  1. the newest keep-N revisions regardless of age,
  2. any commit pinned by a readable user-scope `packs.lock.json` (matched case-insensitively against the full tree name or the commit prefix before the first `-` across every `lock.Packs` entry), and
  3. any tree whose activity timestamp is within the staging grace window.
  Remaining trees become candidates once unused past the maximum age, or immediately once a group's rank reaches the per-group ceiling. Because pins and staging grace run ahead of the ceiling check, protected trees can legally exceed the ceiling.
- **Legacy complete trees** (completion marker present, `.yolo-tree-meta.json` absent): placed in one conservative legacy bucket, protected by user `packs.lock.json` pins and the staging grace window, and evicted once directory mtime exceeds the maximum age. Complete trees whose metadata file exists but is malformed or unreadable are retained.
- **Incomplete trees** (completion marker absent): protected when directory mtime is within the staging grace window, or when **any** probed mirror lock in `packs/locks/*.lock` (excluding `lockfile-*` and `check-*` files) is busy or fails its probe. Incomplete trees do not receive group keep-N or pin protection.

### Fail-closed deletion and guard behavior

- **Whole-pass decline:** an unreadable `trees/` root, an unreadable/corrupt/newer-schema `packs.lock.json` beside `paths.UserConfigPath()`, or an unreadable `packs/locks/` directory (when incomplete trees require probing) returns `PackTreesReap.Declined = true` and deletes nothing. Automatic callers (`reapPackTrees`) project `Declined` into `storegc.VerdictUnknown`. Absent `trees/` or absent `packs.lock.json` is an ordinary empty no-op.
- **Mirror-lock check:** before removing a grouped complete tree, `PrunePackTrees` acquires a nonblocking exclusive `flock` on `packs/locks/<repo_slug>.lock` (`packsrc.TryLockMirrorBySlug`), skipping the tree if busy. Legacy and incomplete trees carry no `repo_slug`, so no mirror lock is held across their `os.RemoveAll`.
- **Deletion guard:** automatic callers supply `prune.Guard` (`locks/housekeeping.lock`), which re-verifies real-directory status, directory mtime outside grace, and readable nonzero `last_used` outside grace before deletion (a metadata reread error inside the recheck does not itself veto deletion). Manual `yolo prune --apply` passes a `nil` guard, which executes deletion directly without the guard recheck.

## Workspace skill imports (`skill-imports/`)

Each workspace with imported git skills owns a partition `<GlobalStorage>/skill-imports/<ws-hash>/` holding `objects.git` (a bare git object store) and `records/<handle>.json` ([`workspace-git-skills/README.md`](../workspace-git-skills/README.md)).

### Workspace breadcrumb (`workspace.json`)

Both `skillimports.Store.EnsureObjectStore` and `Store.WriteResolution` ensure the private partition directory and write `workspace.json` (`skillimports.WorkspaceBreadcrumb`: `{"workspace": "<abs-path>"}`). If an existing breadcrumb already matches, it is left untouched; otherwise it is replaced atomically (`0600` temp file, `fsync`, rename, directory `fsync`), propagating write errors to the caller.

### Fail-closed orphan partition reclaim

`prune.PruneSkillImports` marks a `<ws-hash>/` partition eligible for deletion only when **all** of these hold:

1. runtime and session liveness is known (`liveKnown == true`),
2. `workspace.json` exists and parses to a nonempty absolute path,
3. no known live, tracked, or session container matches `<ws-hash>` (exact match or `<ws-hash>-` prefix),
4. `os.Stat(workspacePath)` returns `fs.ErrNotExist` **and** `os.Stat(filepath.Dir(workspacePath))` succeeds (checking that the immediate parent directory is accessible, rather than a full mount-table proof), and
5. the newest mtime across a recursive walk of the partition (including root and subdirectories, not only files) is at least the orphan grace age.

Partitions lacking `workspace.json` (legacy partitions) or failing any condition above are retained and still proceed to lossless compaction. Under a supplied `prune.Guard`, the deletion-time recheck repeats workspace/parent stats, reloads tracked container names from `containers/`, and recomputes newest mtime (it does not re-query live container runtime or session lists); manual `yolo prune --apply` passes a `nil` guard, skipping that recheck. Deletion takes `skillimports.TryLockForGC` inside the guard before `os.RemoveAll`.

> [!WARNING]
> `prune.TrackedContainerNames` treats a `containers/` directory-read error as an empty set rather than an unknown state. An unreadable `containers/` directory therefore does not by itself veto orphan deletion if all other checks (breadcrumb, `ENOENT` workspace, accessible parent, and 14-day idle walk) pass.

### Lossless `objects.git` compaction

For every surviving partition containing a real `objects.git` directory, `PruneSkillImports` acquires `skillimports.TryLockForGC` (nonblocking exclusive `flock` on a read-only directory descriptor of the workspace's parent directory when present, otherwise the partition directory; compaction does not take `housekeeping.lock`):

1. Read `records/*.json` (an absent `records/` directory means an empty recorded set). Any unreadable file, malformed JSON, or invalid commit hex (must be 40 or 64 ASCII hex characters, lowercased) aborts compaction for that partition.
2. Synchronize `refs/yolo-keep/<commit>` in `objects.git`: delete stale keep refs and write keep refs for every recorded commit verified by `git cat-file -e <commit>^{commit}` (commits failing `cat-file` are skipped individually).
3. Run `git --git-dir <objects.git> gc --auto --quiet --prune=14.days.ago` under `skillimports.IsolatedGitEnv` (stripping `GIT_*`, disabling global/system git config and terminal prompts).

Lock contention, record-read errors, or git command errors leave `Compacted` unchanged rather than flagging `Declined`. `Compacted` counts successful `git gc --auto` invocations regardless of whether git chose to repack objects on that pass.

## What pack and skill-import GC does not do

- Never deletes or mutates `packs/mirrors/` bare git repositories or user-owned local clones ([`local-pack-clones.md`](../local-pack-clones.md)).
- Never deletes active workspace projections or relies on mtime alone to infer orphan skill-import partitions.
- Never holds container-lifetime locks on `packs/trees/`.

## Current values

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Pack completion marker | `.yolo-pack-complete` | `packsrc.TreeCompleteMarker` (`internal/packsrc/store.go`) |
| Pack tree metadata sidecar | `.yolo-tree-meta.json` (`repo_slug`, `subdir_key`, `last_used`) | `packsrc.TreeMetaFile`, `TreeMeta` (`internal/packsrc/store.go`) |
| Pack metadata coalesce window | `1 h` | `packsrc.TreeMetaCoalesceWindow` (`internal/packsrc/store.go`) |
| User pack lockfile | `packs.lock.json` (schema `1`, beside `UserConfigPath`) | `packsrc.LockName`, `LockSchema` (`internal/packsrc/lock.go`) |
| Pack tree keep-N per group | `3` (active + 2 prior) | `prune.PackTreeKeep` (`internal/prune/packtrees.go`) |
| Pack tree age eviction cutoff | `14 days` (`> 14d` inactive) | `prune.PackTreeMaxAge` (`internal/prune/packtrees.go`) |
| Pack tree per-group ceiling | `10` (subordinate to pins and staging grace) | `prune.PackTreeGroupCeiling` (`internal/prune/packtrees.go`) |
| Pack tree staging grace | `1 h` | `prune.PackTreeStagingGrace` (`internal/prune/packtrees.go`) |
| Skill-import breadcrumb file | `workspace.json` (`{"workspace": "<abs-path>"}`, mode `0600`) | `skillimports.WorkspaceBreadcrumbFile` (`internal/skillimports/store.go`) |
| Skill-import orphan grace | `14 days` (`>= 14d` since newest recursive mtime) | `prune.SkillImportOrphanGrace` (`internal/prune/skillimports.go`) |
| Skill-import keep-ref namespace | `refs/yolo-keep/<commit>` (40 or 64 hex chars) | `internal/prune/skillimports.go` |
| Skill-import compaction command | `git --git-dir <objects.git> gc --auto --quiet --prune=14.days.ago` | `internal/prune/skillimports.go` |

## Where the code lives

| Responsibility | Package and anchors |
| :--- | :--- |
| Pack tree checkout, metadata touch, mirror try-lock, lockfile loader | `internal/packsrc` (`Store.Materialize`, `Store.Resolve`, `Store.ResolveExisting`, `ReadTreeMeta`, `TryLockMirrorBySlug`, `LoadLock`) |
| Pack tree retention planner and deleter | `internal/prune` (`PrunePackTrees`, `PackTreesReap`) |
| Skill-import breadcrumb writer, GC dir-fd lock, isolated git env | `internal/skillimports` (`Store.EnsureObjectStore`, `Store.WriteResolution`, `ReadWorkspaceBreadcrumb`, `TryLockForGC`, `IsolatedGitEnv`) |
| Skill-import orphan sweep and lossless compaction | `internal/prune` (`PruneSkillImports`, `SkillImportsReap`) |
| Deletion guard wrapper | `internal/prune` (`Guard`, `Guard.Do`) |
