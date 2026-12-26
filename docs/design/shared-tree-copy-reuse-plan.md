---
title: "Implementation plan: reuse verified patched-extension tree copies across workspaces"
date: 2026-12-26
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks stc1 through stc4 in dependency order"
depends-on:
  - shared-tree-copy-reuse.md
tags: [plan, perf, cli, patched-extensions, storage, v0.25]
summary: "Tree-grounded implementation hand-off for narrowing launch-time tree-copy cleanup to unleased unstamped crash leftovers before moving podman and macos-user verified patched-extension tree copies to <GlobalStorage>/tree-copies, implementing fail-closed PruneSharedTreeCopies across yolo prune and store-gc, aging legacy per-workspace tree-copies, and registering state.tree-copies in yolo stores."
vantage:
  status-chip: true
---

# Implementation plan: reuse verified patched-extension tree copies across workspaces

**Written against:** `8c3162a7ac12114f1951b9e53483b0ae3c3aec5a`, 2026-12-26. Planning only; no runtime code changed by this document. **Design:** [`shared-tree-copy-reuse.md`](shared-tree-copy-reuse.md) (owner rulings [`OQ-STC1`](shared-tree-copy-reuse.md#OQ-STC1) Option A and [`OQ-STC2`](shared-tree-copy-reuse.md#OQ-STC2) Option A recorded in `81339889f`; companion architectural decisions [`STC-D1`](shared-tree-copy-reuse.md#STC-D1)–[`STC-D5`](shared-tree-copy-reuse.md#STC-D5)).

Precedence: [`shared-tree-copy-reuse.md`](shared-tree-copy-reuse.md) wins on all behavior, root boundaries, concurrency, and fail-closed reclamation invariants; the tree wins on current call sites and test names; this plan is advice and should be rechecked before landing. Do not re-open [`OQ-STC1`](shared-tree-copy-reuse.md#OQ-STC1), [`OQ-STC2`](shared-tree-copy-reuse.md#OQ-STC2), or [`STC-D1`](shared-tree-copy-reuse.md#STC-D1)–[`STC-D5`](shared-tree-copy-reuse.md#STC-D5).

## Preconditions: stop before committing

For every task below, stop and report rather than inventing a replacement if any of these holds:

1. A named production seam (`paths.GlobalStorage`, `paths.TreeCopyRootFor`, `(*Options).treeBuildPlan`, `reusableTreeCopy`, `withTreeCopyLock`, `reapTreeCopies`, `prune.LiveMountSourceSet`, `prune.PruneStaleAgentSubdirsGuarded`, `prune.Run`, `RunStoreGCPass`, `runStorePass`, `runMacosUserHousekeeping`, or `stores.stateReclaimers`) has moved or changed ownership.
2. A required red test is already green for a reason other than the planned change, or fails for a different reason.
3. A named file is dirty with unrelated work, or the change requires editing a path outside the task fence.
4. A gate fails outside scope on the unchanged base; preserve the failing command and base SHA as a trunk finding instead of fixing unrelated failures in-branch.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| [`internal/cli/treecopyreuse.go`](../../internal/cli/treecopyreuse.go), [`internal/cli/treecopyreuse_test.go`](../../internal/cli/treecopyreuse_test.go) | `stc1` | Narrow launch-time `reapTreeCopies` to `reapTreeCopyLeftovers` (unleased unstamped `.tmp-*` crash leftovers and `.reap-*` only; never verified `<copyName>`, stamped `.tmp-*` fallbacks, or `<slug>.lock`) **before** enabling cross-workspace sharing; add cross-workspace warm-reuse, concurrent cold-miss publication-race, tampered-`<final>` fallback-preservation, and `.reap-*` retry tests. |
| [`internal/paths/packtree.go`](../../internal/paths/packtree.go), [`internal/paths/paths_test.go`](../../internal/paths/paths_test.go), [`internal/cli/run/patchedtrees.go`](../../internal/cli/run/patchedtrees.go), [`internal/cli/run/patchedtrees_test.go`](../../internal/cli/run/patchedtrees_test.go), [`internal/cli/run/macosusertreeslot_test.go`](../../internal/cli/run/macosusertreeslot_test.go) | `stc2` | Add `paths.SharedTreeCopyRoot()` / `paths.SharedTreeCopyRootUnder(home)` (`<GlobalStorage>/tree-copies`, returning `""` on unresolved `"/"` home); switch `(*Options).treeBuildPlan(rt)` for `podman` and `macos-user` to the shared root while keeping Apple Container on `patchedCopiesDir(o.packTree)` with `ReuseCopies = false`; fix stale `ReuseCopies` comments and pin cross-workspace shared-root equality. |
| `internal/prune/treecopies.go`, `internal/prune/treecopies_test.go`, [`internal/prune/agentstaging.go`](../../internal/prune/agentstaging.go), [`internal/prune/staleagentsubdirs_test.go`](../../internal/prune/staleagentsubdirs_test.go), [`internal/prune/prunecmd.go`](../../internal/prune/prunecmd.go), [`internal/prune/prunecmd_test.go`](../../internal/prune/prunecmd_test.go), [`internal/prune/jsonreport_test.go`](../../internal/prune/jsonreport_test.go) | `stc3` | Implement fail-closed `prune.PruneSharedTreeCopies` (per-slug `<slug>.lock` rename-aside, deletion outside lock, keep leased + mounted + newest valid `tree-copy/3` per slug + fresh unstamped `.tmp-*`, never unlink `<slug>.lock`); add `"tree-copies"` to `PruneStaleAgentSubdirsGuarded`; wire `PruneSharedTreeCopies` into manual `yolo prune` (`prunecmd.go`) with sibling-`podman` liveness checks on `macos-user` per [`OQ-LS2`](../reference/image-retention.md#declining-and-how-loud) and `shared_tree_copies` JSON ledger reporting. |
| [`internal/cli/run/storefamilies.go`](../../internal/cli/run/storefamilies.go), [`internal/cli/run/housekeeping.go`](../../internal/cli/run/housekeeping.go), `internal/cli/run/treecopyhousekeeping_test.go`, [`internal/cli/stores/inventory.go`](../../internal/cli/stores/inventory.go), [`internal/cli/stores/inventory_test.go`](../../internal/cli/stores/inventory_test.go), [`docs/reference/pi-extensions.md`](../reference/pi-extensions.md), [`docs/reference/storage-and-config.md`](../reference/storage-and-config.md) | `stc4` | Wire `o.reapSharedTreeCopies(rt, guard)` into `RunStoreGCPass`, `runStorePass`, and `runMacosUserHousekeeping` (`storegc.FamilyClasses`); register `state.tree-copies` (`PruneSharedTreeCopies`) and update `state.agents` detail in `stateReclaimers` with production prune-callsite tests; reconcile `pi-extensions.md` and `storage-and-config.md`. |

## Reuse

- **Unresolved-home path guard (`internal/paths/paths.go:1173–1199`):** Follow `EmbeddedPacksDir()` / `EmbeddedPacksDirUnder(home)` and `StagedPacksDir()` — resolve `GlobalStorageUnder(home)` and return `""` when `home()` resolves to `"/"`, keeping `<GlobalStorage>/tree-copies` outside `GlobalCache()`.
- **Existing `tree-copy/3` verification & lock protocol (`internal/cli/treecopyreuse.go:249–561`):** Keep `withTreeCopyLock`, `createTreeCopyLease`, `leaseTreeCopy`, `verifyTreeCopyStamp`, `statTreeDigest`, `hashStatDir`, and `removeTreeCopy` intact. The stamp format (`tree-copy/3`) and layout (`<root>/<slug>/<copyName>/{tree,lease,stamp}`) do not change.
- **Fail-closed live-mount evidence (`internal/prune/agentstaging.go:173–215,321–338`):** Reuse `LiveMountSourceSet(rt, live, run)` and `mountedUnder(path, sources)` (which compares both cleaned original and `filepath.EvalSymlinks` spellings against exact mount sources and descendant paths).
- **Sibling container runtime check on `macos-user` (`internal/prune/prunecmd.go:1646–1665`):** Reuse `InstalledContainerRuntimes(opts.HasBinary)` / `hasBinary("podman")` and the [`OQ-LS2`](../reference/image-retention.md#declining-and-how-loud) decline pattern: when `macos-user` is active and `podman` is installed beside it, a non-answering `podman` (e.g., stopped Podman Machine) declines the sweep fail-closed without failing the overall `yolo prune` command exit code.
- **Lease-gated rename-aside pattern (`internal/prune/embeddedtrees.go:190–276`):** Follow the same safe rename-aside + unlock + delete-outside-lock structure and `EmbeddedReap`-style structured result (`Declined`, `Bytes`, `Removed`, `Names`, `Kept`, `Errors`) for `PruneSharedTreeCopies` and `prunecmd.go` rendering.
- **Unified host GC and launch housekeeping slots (`internal/cli/run/storefamilies.go:181–294`, `internal/cli/run/housekeeping.go:305–344,394–424`):** Wrap `o.reapSharedTreeCopies(rt, guard)` as `storegc.FuncAuthority{Of: storegc.FamilyClasses, ...}` (reusing `storegc.FamilyClasses` so `internal/storegc` needs no edits and `storegc.Unknown` propagates cleanly into `PassResult.Unresolved`).
- **Store inventory symbol verification (`internal/cli/stores/inventory_test.go:331–370`):** `TestEveryNamedReclaimerExists` automatically parses exported receiverless functions in `internal/prune`, so exporting `prune.PruneSharedTreeCopies` satisfies it; pair that with an explicit production call-site test proving `prune.Run` and `RunStoreGCPass` actually invoke it.

## Traps

- **Landing order safety (`stc1` before `stc2`):** `reusableTreeCopy` (`internal/cli/treecopyreuse.go:155`) currently calls `reapTreeCopies`, which deletes any sibling `<copyName>` whose `lease` is unlocked. On `podman`, the container keeps bind-mounting `tree` after the launcher process exits and releases `lease`. Switching `podman` to a machine-wide root before narrowing launch-time cleanup would let another workspace's launch unlink a running container's mounted copy. **`stc1` must land before `stc2`** so every intermediate commit on trunk is safe.
- **Stamped `.tmp-*` fallback mount hazard (`stc1`, `stc3`):** When `<final>` exists and fails `verifyTreeCopyStamp`, `reusableTreeCopy` (`internal/cli/treecopyreuse.go:229–234`) hands back `tmp/tree` after writing `tmp/stamp` (`treecopyreuse.go:210`). Once the `yolo` launcher exits, that `podman` container keeps bind-mounting `tmp/tree` without holding `tmp/lease`. Launch-time `reapTreeCopyLeftovers` must therefore reap **only** unleased `.tmp-*` directories that have **no `stamp` file** (plus `.reap-*` leftovers), leaving stamped `.tmp-*` fallbacks for `prune.PruneSharedTreeCopies` where live `podman` mounts are checked fail-closed.
- **Cross-runtime `podman` liveness on `macos-user` hosts (`stc3`, `stc4`):** For per-container-name `AGENTS_DIR/<cname>`, `prunecmd.go:1592` sets `mountsKnown = true` on `macos-user` without querying `podman`. For machine-wide `<GlobalStorage>/tree-copies`, that would be unsafe on macOS hosts running both `macos-user` and `podman`. Always check whether `podman` is installed on `PATH`: if installed, query `podman` live containers and `LiveMountSourceSet("podman", ...)` and decline fail-closed if `podman` cannot answer; only treat `mountSources` as known-empty when `podman` is not installed.
- **Never unlink `<slug>.lock` (`stc1`, `stc3`):** Unlinking `<slug>.lock` while another process opens or locks it creates a Unix `flock` split-inode race where two writers hold exclusive locks on different inodes for the same slug. Both `reapTreeCopyLeftovers` and `PruneSharedTreeCopies` must leave `<slug>.lock` untouched (skip non-directories and never delete lock files).
- **Never run `os.RemoveAll` while holding `<slug>.lock` (`stc1`, `stc3`):** Always rename eligible directories into `.reap-*/x` under `<slug>.lock`, release `<slug>.lock`, and run `removeTreeCopy` (with `0o700` owner-write-bit fallback for read-only subtrees) outside the lock so slow deletions never stall concurrent launches.
- **Keep the newest valid `tree-copy/3` `<copyName>` per `<slug>` (`stc3`):** `PruneSharedTreeCopies` must preserve the newest valid stamped copy per `<slug>` (ordered by `stamp` mtime, fallback directory mtime, deterministic name tie-break) even when zero containers are currently running, so manual `yolo prune` or hourly `store-gc` does not evict the active build and cause a cold-copy regression on the next launch. A directory with a missing or malformed `tree-copy/3` stamp (e.g., `"format" != "tree-copy/3"` or missing `tree/` directory) does **not** count as valid and is eligible for reclamation once unleased and unmounted.
- **Manual `yolo prune` passes a `nil` `prune.Guard` (`stc3`):** `prune.Guard(nil).Do(recheck, del)` (`internal/prune/guard.go:17–26`) calls `del()` without running `recheck`. Never rely on `guard.Do` to perform lease or live-mount checks; perform `flock` + `mountedUnder` checks unconditionally under `<slug>.lock` and use `guard` only as an optional outer housekeeping deletion fence.
- **`PruneStaleAgentSubdirsGuarded` recheck boundary (`stc3`):** Adding `"tree-copies"` to the `[]string{"pack-trees", "home", ".discard", "tree-copies"}` loop at `internal/prune/agentstaging.go:255` automatically applies both the `1h` `StaleAgentSubdirGrace` floor and `mountedUnder(entry, mountSources)` exclusion (because `sub != ".discard"`). Also update the human header string in `internal/prune/prunecmd.go:1588` and the `agents` detail in `internal/cli/stores/inventory.go:409` so CLI text stays truthful.
- **Existing tests pinned to inline sibling reaping and workspace-scoped `TreeCopyRoot` (`stc1`, `stc2`):**
  - `internal/cli/treecopyreuse_test.go:126` (`TestAMacosUserLaunchReapsOnlyTheTreeCopiesNoLaunchHolds`) asserts launch-time deletion of an unheld sibling `<copyName>`; update in `stc1` to pin the [`OQ-STC2`](shared-tree-copy-reuse.md#OQ-STC2) Option A contract (unleased unstamped `.tmp-*` and `.reap-*` reaped at launch; superseded `<copyName>` and stamped `.tmp-*` preserved for `PruneSharedTreeCopies`).
  - `internal/cli/run/patchedtrees_test.go:121` (`TestALaunchRunsTheTreeArmAndMountsItsCopy`) asserts `paths.TreeCopyRoot(...)` for `podman`; update in `stc2` to `paths.SharedTreeCopyRoot()`.
  - `internal/cli/run/macosusertreeslot_test.go:136` (`TestAMacosUserLaunchBuildsAPatchedExtensionForDarwinAndOverlaysIt`) asserts `paths.TreeCopyRoot(...)` for `macos-user`; update in `stc2` to `paths.SharedTreeCopyRoot()`.
  - Keep `paths.TreeCopyRoot` (`packtree.go:88`) and `paths.TreeCopyRootFor` (`packtree.go:92`, plus `TestTreeCopyRootForAPackTreeIsTheWorkspacesTreeCopyRoot` in `internal/paths/paths_test.go:347`) intact as legacy per-workspace paths for migration/aging.
- **`TestEveryNamedReclaimerExists` does not prove prune invocation (`stc4`):** Add a dedicated test in `internal/cli/stores/inventory_test.go` (alongside call-site tests in `internal/prune/prunecmd_test.go` and `internal/cli/run/treecopyhousekeeping_test.go`) proving `PruneSharedTreeCopies` is actually called by `prune.Run`, `RunStoreGCPass`, `runStorePass`, and `runMacosUserHousekeeping`.
- **TCB ownership check (verified at `8c3162a7a`):** None of the fenced files in `stc1`–`stc4` appear in [`.github/CODEOWNERS`](../../.github/CODEOWNERS). Do not touch TCB-owned sibling files (`internal/paths/workspacescope.go`, `internal/paths/contextreadonly.go`, `internal/cli/run/assemble_parts.go`, etc.); if a later rebase ever touches a CODEOWNERS path, add a `TCB-Audit:` commit trailer.
- **Darwin symlink parity, event-driven concurrency, and `TMPDIR` leak gate:** Mint test temp dirs with `filepath.EvalSymlinks(t.TempDir())`, synchronize concurrent goroutines/child processes with channels or readiness pipes (never `time.Sleep`), use `testtmp.Isolate` / injected clocks, and run tests under `umask 022 && python3 scripts/tmp-leak-gate.py go test ...`.

## Tasks

### Task stc1: Narrow launch-time `reusableTreeCopy` cleanup to unleased unstamped leftovers and pin cross-workspace concurrency

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** In [`internal/cli/treecopyreuse.go`](../../internal/cli/treecopyreuse.go), replace inline sibling-copy deletion in `reapTreeCopies` (`treecopyreuse.go:508–543`, called at `treecopyreuse.go:155`) with `reapTreeCopyLeftovers` that under `<slug>.lock` renames aside **only**:
    1. `.tmp-*` directories whose `lease` accepts a nonblocking exclusive `flock` (or is absent) **and** that have **no `stamp` file** (`os.Lstat(filepath.Join(p, treeCopyStampLeaf))` returns `os.ErrNotExist`);
    2. existing `.reap-*` directories left by an interrupted deletion.
    Physical `removeTreeCopy` continues to run outside `<slug>.lock`. Verified sibling `<copyName>` directories, stamped `.tmp-*` fallback directories, and `<slug>.lock` are **never** touched on the launch path ([`OQ-STC2`](shared-tree-copy-reuse.md#OQ-STC2), [`STC-D2`](shared-tree-copy-reuse.md#STC-D2)).
  - **c2:** Update and expand [`internal/cli/treecopyreuse_test.go`](../../internal/cli/treecopyreuse_test.go) with deterministic, event-driven tests (using `filepath.EvalSymlinks(t.TempDir())` and channels / child-process readiness pipes, zero `time.Sleep`) pinning:
    - **Cross-workspace warm reuse:** Workspace A materializes a build under a shared `CopyRoot`, then Workspace B (different `Workspace` path) launches with the same `CopyRoot` on `podman` and `macos-user`, receiving the identical `Dir`, `mode="reused"`, `files=0`, and total `CopyTree` count == 1;
    - **Concurrent cold-miss publication race:** multiple concurrent goroutines (plus a cross-process child holding a shared `flock` on `lease`) race on a cold miss for the same `(entry, prefix)` under `-race`; exactly one verified `<final>` exists, all callers receive valid verified `tree` paths, losers remove their own `.tmp-*`, and zero corrupt copies are served;
    - **Tampered `<final>` fallback preservation:** when `<final>` fails `verifyTreeCopyStamp`, launch serves a verified stamped `.tmp-*` without unlinking `<final>`, and a subsequent launch's `reapTreeCopyLeftovers` preserves both `<final>` and the stamped `.tmp-*` fallback;
    - **Launch-time leftover cleanup & lock retention:** `reapTreeCopyLeftovers` removes unleased unstamped `.tmp-*` and leftover `.reap-*` directories, preserves a held `.tmp-*`, preserves superseded sibling `<copyName>` directories, and leaves `<slug>.lock` with its original inode untouched.

- **Settled, do not re-open:** [`OQ-STC2`](shared-tree-copy-reuse.md#OQ-STC2) Option A, [`STC-D2`](shared-tree-copy-reuse.md#STC-D2), [`STC-D3`](shared-tree-copy-reuse.md#STC-D3).
- **Tests first:** write failing tests in `internal/cli/treecopyreuse_test.go` for superseded-sibling preservation, stamped `.tmp-*` fallback preservation, and concurrent publication race before editing `internal/cli/treecopyreuse.go`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -count=3 ./internal/cli -run 'Test.*TreeCopy|Test.*ReusableTreeCopy|TestStatTreeDigest|TestVerifyTreeCopyStamp'`
- **Fence:** `internal/cli/treecopyreuse.go`, `internal/cli/treecopyreuse_test.go`.
- **Commit:** `feat(cli): restrict launch-time tree-copy cleanup to unstamped leftovers and test concurrent reuse`

### Task stc2: Add `paths.SharedTreeCopyRoot` and switch `podman` and `macos-user` `treeBuildPlan` to the machine-wide root

- **After:** `stc1`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Add `SharedTreeCopyRoot() string` and `SharedTreeCopyRootUnder(home string) string` to [`internal/paths/packtree.go`](../../internal/paths/packtree.go) returning `<GlobalStorageUnder(home)>/tree-copies` (outside `GlobalCache`), with `SharedTreeCopyRoot()` returning `""` when resolved `home()` is `"/"` (matching `EmbeddedPacksDir` in [`internal/paths/paths.go`](../../internal/paths/paths.go#L1173-L1184)). Retain `TreeCopyRoot` and `TreeCopyRootFor` documented as legacy per-workspace paths for migration/aging.
  - **c2:** Update `(o *Options) treeBuildPlan(rt string)` in [`internal/cli/run/patchedtrees.go`](../../internal/cli/run/patchedtrees.go#L287-L336) so `rt == "podman"` and `rt == "macos-user"` set `copyRoot, reuse = sharedTreeCopyRoot(o.packTree), true` (returning `""` when `o.packTree == ""` or `paths.SharedTreeCopyRoot() == ""`), while Apple Container (`container`) keeps `patchedCopiesDir(o.packTree), false` ([`PPX-D22`](../reference/pi-extensions.md#PPX-D22)). Update the stale `TreeBuildRequest.ReuseCopies` comment (`patchedtrees.go:108`) so it accurately names both `podman` and `macos-user`.
  - **c3:** Unit tests in [`internal/paths/paths_test.go`](../../internal/paths/paths_test.go), [`internal/cli/run/patchedtrees_test.go`](../../internal/cli/run/patchedtrees_test.go), and [`internal/cli/run/macosusertreeslot_test.go`](../../internal/cli/run/macosusertreeslot_test.go) pin:
    - `SharedTreeCopyRootUnder(home)` resolves to `<GlobalStorageUnder(home)>/tree-copies` (outside `GlobalCacheUnder(home)`) and `SharedTreeCopyRoot()` returns `""` when `HOME=/`;
    - two distinct workspaces on `podman` and `macos-user` plan the exact same `CopyRoot == paths.SharedTreeCopyRoot()` with `ReuseCopies == true`;
    - empty `o.packTree` produces `CopyRoot == ""`;
    - Apple Container (`container`) keeps `patchedCopiesDir(o.packTree)` with `ReuseCopies == false`.

- **Settled, do not re-open:** [`OQ-STC1`](shared-tree-copy-reuse.md#OQ-STC1) Option A, [`STC-D1`](shared-tree-copy-reuse.md#STC-D1), [`PPX-D22`](../reference/pi-extensions.md#PPX-D22).
- **Tests first:** add/update failing root-selection assertions in `internal/paths/paths_test.go`, `internal/cli/run/patchedtrees_test.go`, and `internal/cli/run/macosusertreeslot_test.go`, confirm red before editing production files.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/paths ./internal/cli/run -run 'Test.*TreeCopy|TestALaunchRunsTheTreeArm|TestBelowTheAppleContainerFloor|TestAMacosUserLaunchBuildsAPatchedExtension'`
- **Fence:** `internal/paths/packtree.go`, `internal/paths/paths_test.go`, `internal/cli/run/patchedtrees.go`, `internal/cli/run/patchedtrees_test.go`, `internal/cli/run/macosusertreeslot_test.go`.
- **Commit:** `feat(run): share machine-wide tree-copy root across podman and macos-user workspaces`

### Task stc3: Implement fail-closed `PruneSharedTreeCopies`, age legacy `tree-copies`, and wire manual `yolo prune`

- **After:** `stc1`, `stc2`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Create `internal/prune/treecopies.go` implementing `PruneSharedTreeCopies(root string, mountSources map[string]bool, mountsKnown, apply bool, now time.Time, guard Guard) SharedTreeCopiesReap` (with `Declined bool`, `Bytes int64`, `Removed int`, `Names []string`, `Kept map[string]int`, `Errors []string`):
    - Returns immediately with `Declined: true` and zero deletions when `!mountsKnown`;
    - Missing `root` returns empty non-declined result;
    - For each `<slug>` directory under `root`, acquires blocking exclusive `flock` on `<root>/<slug>.lock` (`O_NOFOLLOW`, **never unlinking `<slug>.lock`**), inspects child directories, renames eligible directories to `.reap-*/x` under `<slug>.lock` (respecting `guard` when non-nil and `apply`), releases `<slug>.lock`, and removes `.reap-*` outside the lock with owner-write-bit `0o700` fallback;
    - Always keeps:
      - any directory whose `lease` fails `LOCK_EX|LOCK_NB` (`flock` busy or non-`ErrNotExist` error);
      - any directory matched by `mountedUnder(entry, mountSources)` (checking both `<entry>` and `<entry>/tree` against cleaned and symlink-resolved mount sources);
      - the **newest valid `tree-copy/3` `<copyName>`** per `<slug>` (valid `stamp` JSON with `format == "tree-copy/3"` and existing `tree/` dir; ordered by `stamp` mtime, fallback dir mtime, deterministic name tie-break);
      - any unleased unstamped `.tmp-*` younger than `StaleAgentSubdirGrace` (`1h`);
    - Reclaims (or reports in dry-run `apply=false`): older unmounted unleased `<copyName>` copies, unmounted unleased corrupt/invalid `<copyName>` directories, unmounted unleased stamped `.tmp-*` fallbacks, unleased unstamped `.tmp-*` past `1h`, and `.reap-*` leftovers.
  - **c2:** Add `"tree-copies"` to the subdirectory slice in `PruneStaleAgentSubdirsGuarded` ([`internal/prune/agentstaging.go`](../../internal/prune/agentstaging.go#L255)) so pre-existing per-workspace `AGENTS_DIR/<cname>/tree-copies` directories age out past `StaleAgentSubdirGrace` (`1h`) while preserving live mount sources fail-closed ([`STC-D5`](shared-tree-copy-reuse.md#STC-D5)).
  - **c3:** Wire `PruneSharedTreeCopies` into manual `yolo prune` in [`internal/prune/prunecmd.go`](../../internal/prune/prunecmd.go) (gated by `!opts.NoBuildRoots`, updating the stale-staging section header to list `tree-copies` too):
    - When `rt == "podman"`, reuse `live` + `LiveMountSourceSet("podman", live, opts.Exec)` and call `decline()` on failure;
    - When `rt != "podman"` (including `macos-user` and `container`), check whether `podman` is installed (`opts.HasBinary("podman")` / `InstalledContainerRuntimes(opts.HasBinary)`): if not installed, pass `mountsKnown = true` with empty `mountSources`; if installed, query `podman` live containers and `LiveMountSourceSet("podman", ...)` and decline the sweep fail-closed on failure (following [`OQ-LS2`](../reference/image-retention.md#declining-and-how-loud) informational decline on `macos-user`, matching `prunecmd.go:1653–1661`);
    - Record reclaimed/would-reclaim bytes in the prune ledger under `shared_tree_copies` so both text and `--format json` output include it.
  - **c4:** Comprehensive tests in `internal/prune/treecopies_test.go`, [`internal/prune/staleagentsubdirs_test.go`](../../internal/prune/staleagentsubdirs_test.go), [`internal/prune/prunecmd_test.go`](../../internal/prune/prunecmd_test.go), and [`internal/prune/jsonreport_test.go`](../../internal/prune/jsonreport_test.go) pin:
    - `mountsKnown == false` declines with zero deletions;
    - live `podman` mount on `<copyName>/tree` (raw and symlink-resolved `TMPDIR`) preserves superseded copy;
    - held `lease` `flock` (from live descriptor and child process) preserves copy;
    - newest valid `tree-copy/3` copy per `<slug>` is kept when idle, while older valid copy, corrupt/tampered copy, unmounted stamped `.tmp-*` fallback, old unstamped `.tmp-*` (`>1h`), and `.reap-*` are removed (and young unstamped `.tmp-*` `<1h` is kept);
    - `<slug>.lock` inode survives untouched after reclamation;
    - dry-run (`apply=false`) reports exact bytes/counts/names and deletes nothing;
    - `PruneStaleAgentSubdirsGuarded` reaps stale unmounted legacy `AGENTS_DIR/<cname>/tree-copies` past `1h` and preserves mounted or fresh ones;
    - `prune.Run` call-site tests cover `podman` sweep, `podman` inspect-failure decline, `macos-user` with no `podman` installed (sweeps cleanly), and `macos-user` with non-answering sibling `podman` (skips fail-closed without deleting and without failing exit code per [`OQ-LS2`](../reference/image-retention.md#declining-and-how-loud)).

- **Settled, do not re-open:** [`OQ-STC2`](shared-tree-copy-reuse.md#OQ-STC2) Option A, [`STC-D3`](shared-tree-copy-reuse.md#STC-D3), [`STC-D4`](shared-tree-copy-reuse.md#STC-D4), [`STC-D5`](shared-tree-copy-reuse.md#STC-D5).
- **Tests first:** add failing tests in `internal/prune/treecopies_test.go` and `internal/prune/staleagentsubdirs_test.go`, confirm red before implementing `PruneSharedTreeCopies` and wiring `prunecmd.go`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/prune -run 'Test.*SharedTreeCop|Test.*StaleAgentSubdirs|TestPrune|TestJSON'`
- **Fence:** `internal/prune/treecopies.go`, `internal/prune/treecopies_test.go`, `internal/prune/agentstaging.go`, `internal/prune/staleagentsubdirs_test.go`, `internal/prune/prunecmd.go`, `internal/prune/prunecmd_test.go`, `internal/prune/jsonreport_test.go`.
- **Commit:** `feat(prune): add fail-closed PruneSharedTreeCopies and age legacy workspace tree-copies`

### Task stc4: Wire `RunStoreGCPass` and housekeeping slots, register `state.tree-copies` in `yolo stores`, and update reference docs

- **After:** `stc3`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Add `(o *Options) reapSharedTreeCopies(rt string, guard prune.Guard) storegc.Result` in [`internal/cli/run/housekeeping.go`](../../internal/cli/run/housekeeping.go) (no-op inside a jail; queries `podman` live mount sources whenever `rt == "podman"` or `podman` is on `PATH` beside `macos-user`, returning `storegc.Result{Verdict: storegc.Unknown}` when `podman` liveness is unknown or `PruneSharedTreeCopies` declines, and `storegc.Result{Verdict: storegc.Done}` otherwise). Wire it as a `storegc.FuncAuthority{Of: storegc.FamilyClasses, ...}` in:
    - `runStoreGCPassWithRuntime` ([`internal/cli/run/storefamilies.go`](../../internal/cli/run/storefamilies.go#L209-L253));
    - `runStorePass` ([`internal/cli/run/housekeeping.go`](../../internal/cli/run/housekeeping.go#L305-L344));
    - `runMacosUserHousekeeping` ([`internal/cli/run/housekeeping.go`](../../internal/cli/run/housekeeping.go#L394-L424)).
  - **c2:** Register `"tree-copies"` in `stateReclaimers` ([`internal/cli/stores/inventory.go`](../../internal/cli/stores/inventory.go#L407-L495)) with `Func: "PruneSharedTreeCopies"`, descriptive fail-closed `Detail` (newest valid copy per extension + live mounts and leases kept; fail-closed on container liveness), and `Trigger: "yolo prune --apply; post-launch slot; hourly store-gc"`. Update the `"agents"` `Detail` string (`inventory.go:409`) to list `pack-trees/home/tree-copies/.discard`.
  - **c3:** Add unit tests in `internal/cli/run/treecopyhousekeeping_test.go` and [`internal/cli/stores/inventory_test.go`](../../internal/cli/stores/inventory_test.go) pinning:
    - `RunStoreGCPass`, `runStorePass`, and `runMacosUserHousekeeping` invoke `PruneSharedTreeCopies` against `paths.SharedTreeCopyRoot()`, reclaim unreferenced superseded copies, preserve live-mounted copies, and return `storegc.Unknown` (`PassResult.Unresolved`) when `podman` inspection fails (including sibling `podman` on `macos-user`);
    - `yolo stores` reports `<GlobalStorage>/tree-copies` as `state.tree-copies` with `VerdictYolo`, `Reclaimer.Func == "PruneSharedTreeCopies"`, and the expected trigger, keeping `TestEveryNamedReclaimerExists` green;
    - an AST / call-site test in `internal/cli/stores/inventory_test.go` pins that `PruneSharedTreeCopies` is invoked in production `internal/prune/prunecmd.go` (not just declared).
  - **c4:** Reconcile [`docs/reference/pi-extensions.md`](../reference/pi-extensions.md#81-in-a-jail) (in-jail delivery, storage table, and [`PPX-D51`](../reference/pi-extensions.md#PPX-D51)) and [`docs/reference/storage-and-config.md`](../reference/storage-and-config.md) (`agents/<container-name>/` and `<GlobalStorage>/tree-copies`) to reflect machine-wide `<GlobalStorage>/tree-copies` reuse for `podman` and `macos-user`, Apple Container per-launch retention ([`PPX-D22`](../reference/pi-extensions.md#PPX-D22)), and deferred fail-closed reclamation in `yolo prune` / `store-gc`. Verify changed Markdown passes `scripts/vantage-check.sh check --strict`.

- **Settled, do not re-open:** [`OQ-STC1`](shared-tree-copy-reuse.md#OQ-STC1) Option A, [`OQ-STC2`](shared-tree-copy-reuse.md#OQ-STC2) Option A, [`STC-D4`](shared-tree-copy-reuse.md#STC-D4), [`STC-D5`](shared-tree-copy-reuse.md#STC-D5).
- **Tests first:** add failing unit tests in `internal/cli/run/treecopyhousekeeping_test.go` and `internal/cli/stores/inventory_test.go`, confirm red before editing production wiring and `stateReclaimers`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/cli/run -run 'Test.*SharedTreeCop|TestRunStoreGCPass' && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/cli/stores && scripts/vantage-check.sh check --strict docs/reference/pi-extensions.md docs/reference/storage-and-config.md`
- **Fence:** `internal/cli/run/storefamilies.go`, `internal/cli/run/housekeeping.go`, `internal/cli/run/treecopyhousekeeping_test.go`, `internal/cli/stores/inventory.go`, `internal/cli/stores/inventory_test.go`, `docs/reference/pi-extensions.md`, `docs/reference/storage-and-config.md`.
- **Commit:** `feat(stores): wire shared tree-copy GC and register state.tree-copies in yolo stores`
