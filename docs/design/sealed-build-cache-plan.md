---
title: "Dedicated persistent build cache for sealed build jails: build hand-off"
date: 2026-12-08
tags: [plan, storage, cache, seal, build]
summary: "Tree-grounded implementation hand-off for SBC-D1–SBC-D6: dedicated host build-cache store under GlobalStorage, sealed container mount and Go/npm env wiring, persistence map and seal contract updates, and yolo stores / yolo prune integration with read-only go-mod unit reclamation."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t3 in order (host path + sealed container mount/env, persistence map + seal contract tests, and yolo stores / yolo prune integration)"
depends-on:
  - sealed-build-cache.md
---

# Dedicated persistent build cache for sealed build jails: build hand-off

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-08. Planning only; no runtime changed by this document. **Design:** [sealed-build-cache.md](sealed-build-cache.md) (`SBC-D1`–`SBC-D6` settled as designer decisions on 2026-12-08, reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an overtaken plan. Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, someone else's file is dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `internal/paths/paths.go`, `internal/paths/paths_test.go` | Add `SealedBuildCacheLeaf = "build-cache"`, `SealedBuildCacheDir()`, and `SealedBuildCacheDirUnder(home)` under `GlobalStorageUnder(home)`, with tests pinning non-overlap against `GlobalCache()`, `GlobalHome()`, and `GlobalMise()`. |
| `internal/cli/run/seal.go`, `internal/cli/run/run.go`, `internal/cli/run/assemble.go`, `internal/cli/run/assemble_parts.go` | Add `ensureSealedBuildCache()` (creates `build-cache/{go-build,go-mod,npm}` with `0o755`, fail-loud on error); carry `sealedBuildCache` on `assembleInput`; bind `-v <host>:/var/cache/yolo-build` in `podmanBaseMounts` and `appleContainerBaseMounts` only when `in.sealed && in.sealedBuildCache != ""`; emit `GOCACHE`, `GOMODCACHE`, `NPM_CONFIG_CACHE`, and `npm_config_cache` under `/var/cache/yolo-build` in `commonEnvBlock` when sealed. |
| `internal/cli/run/persistencemap.go`, `internal/cli/run/persistencemap_test.go`, `internal/cli/run/seal_test.go` | Add `sealedBuildCacheSource` to `persistenceSources` and record `/var/cache/yolo-build` as `jailcontent.PathInternal`; update `sealedEnvAllowlist` and bind-source containment checks in `seal_test.go`; add tests proving sealed launches reuse the persistent build cache across invocations without leaking host credentials or `GlobalCache()`. |
| `internal/prune/cachepurge.go`, `internal/prune/prunecmd.go`, `internal/prune/sealedbuildcache_test.go` (new) | Export `PurgeSealedBuildCache` reusing `PurgeCacheByAgeFrom` for `go-build` and `npm`, plus `go-mod` age purge (`cache/download` per-file and unpacked `<module>@<version>` dirs as whole units, relaxing `0555`/`0444` permissions `u+w` before unlink/remove); wire into `yolo prune` under `--cache-age`. |
| `internal/cli/stores/inventory.go`, `internal/cli/stores/inventory_test.go` | Register `paths.SealedBuildCacheLeaf` (`"build-cache"`) in `stateReclaimers` pointing to `PurgeSealedBuildCache` (`VerdictYolo`); add inventory test verifying `state.build-cache` row and reclaimer symbol. |

## Reuse and engineering choices

- **Constraint (single storage root):** Put `SealedBuildCacheDir()` under `paths.GlobalStorage()` (`~/.local/share/yolo-jail/build-cache`), matching `HostScratchDir()`, `EmbeddedPacksDir()`, and `TapProgramsDir()`. Do not invent a second `~/.cache/yolo-jail` root.
- **Constraint (TCB path `assemble_parts.go`):** `/internal/cli/run/assemble_parts.go` is listed in `.github/CODEOWNERS`. Any commit modifying it **must** carry a `TCB-Audit:` commit trailer naming the invariant or breakout check run (`scripts/check-tcb-audit.py`).
- **Constraint (no `PathMachineDurable` for sealed build cache):** `seal_test.go:425` asserts that a sealed launch's briefing does **not** contain `- **Every workspace on this machine**`. Classify `/var/cache/yolo-build` as `jailcontent.PathInternal` in `persistenceMapForSources` so `TestThePersistenceMapIsTheMountPlan` passes while keeping the briefing truthful.
- **Constraint (`go-mod` read-only permissions and unit integrity):** Go marks unpacked module trees `0555`/`0444`. Under rootless podman, host `yolo prune` runs as a non-root user and hits `EACCES` on plain `os.Remove`. Relax `u+w` permissions before unlinking stale `go-mod` entries when `apply == true`, and remove unpacked module directories only as whole version units (never individual files inside an unpacked module).
- **Constraint (preserve unsealed frozen argvs):** Keep `assembleInput.sealedBuildCache == ""` on all unsealed launches (and hand-built unsealed test fixtures) so no existing unsealed argv golden or persistence-map test shifts.
- **Constraint (reclaimer symbol pin):** `TestEveryNamedReclaimerExists` in `internal/cli/stores/inventory_test.go` parses `internal/prune` for every `Func` named in `stateReclaimers`. Export `PurgeSealedBuildCache` in `internal/prune` before or in the same task as registering it in `stateReclaimers`.

## Traps and gates common to every implementation task

- **Event-driven tests only:** Inject clocks (`now time.Time`), never sleep.
- **Temp-dir hygiene:** Every test runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()` / `EvalSymlinks(t.TempDir())` (darwin `/var` → `/private/var`).
- **Caller-driven tests:** Verify production call sites (`run.Run` → `ensureSealedBuildCache` → `assembleRunCmd`, `prune.Run` → `PurgeSealedBuildCache`, `stores.Inventory` → `state.build-cache`), not just helpers in isolation.
- **Nested-jail smoke:** After `cmd/`/`internal/` changes, run `just build-dev-bundle` and verify a sealed container launch from a throwaway workspace (or targeted integration test) reuses the build cache across two invocations.
- **Gates per task:** Write red tests first, run targeted `go test -short -timeout 120s`, run `just format`, and leave full `just check-ci` to combined landing.

## Tasks

### Task t1: Host `SealedBuildCacheDir` path and sealed container mount/env wiring

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/paths/paths.go`, `internal/paths/paths_test.go`, `internal/cli/run/seal.go`, `internal/cli/run/run.go`, `internal/cli/run/assemble.go`, `internal/cli/run/assemble_parts.go`
- **Verify:** `go test -short -timeout 120s ./internal/paths ./internal/cli/run`
- **Criteria:**
  - **c1:** `paths.SealedBuildCacheLeaf` (`"build-cache"`), `paths.SealedBuildCacheDir()`, and `paths.SealedBuildCacheDirUnder(home)` resolve to `<GlobalStorage>/build-cache` and unit tests assert non-overlap with `GlobalCache()`, `GlobalHome()`, and `GlobalMise()` (`SBC-D1`).
  - **c2:** `ensureSealedBuildCache()` in `internal/cli/run/seal.go` creates the sealed build-cache root and its `go-build`, `go-mod`, and `npm` subdirectories (`0o755`) and is called from `runContainer` when `o.Sealed`, refusing loudly with an actionable error on failure (`SBC-D4`).
  - **c3:** `podmanBaseMounts` and `appleContainerBaseMounts` emit `-v <sealedBuildCache>:/var/cache/yolo-build` when `in.sealed && in.sealedBuildCache != ""`, and never emit it when `!in.sealed` (`SBC-D2`).
  - **c4:** `commonEnvBlock` emits `GOCACHE=/var/cache/yolo-build/go-build`, `GOMODCACHE=/var/cache/yolo-build/go-mod`, `NPM_CONFIG_CACHE=/var/cache/yolo-build/npm`, and `npm_config_cache=/var/cache/yolo-build/npm` when `in.sealed && in.sealedBuildCache != ""`, leaving unsealed launches unchanged (`SBC-D2`).
  - **c5:** Commit includes a `TCB-Audit:` trailer because `internal/cli/run/assemble_parts.go` is a CODEOWNERS path.

- **Settled, do not re-open:** `SBC-D1`, `SBC-D2`, `SBC-D4`, `SBC-D6` (container backends only in Phase 1).
- **Tests first:** Add red tests in `internal/paths/paths_test.go` for `SealedBuildCacheDir()` non-overlap, and in `internal/cli/run/seal_test.go` asserting the sealed argv binds `paths.SealedBuildCacheDir()` at `/var/cache/yolo-build` and sets all four env vars while an unsealed argv binds neither `/var/cache/yolo-build` nor `paths.SealedBuildCacheDir()`.
- **Change:** Implement `SealedBuildCacheDir*` in `internal/paths/paths.go`; implement `ensureSealedBuildCache()` in `internal/cli/run/seal.go`; wire `sealedBuildCache` through `run.go`, `assemble.go`, and `assemble_parts.go`.
- **Fence:** Keep persistence map and `yolo stores`/`yolo prune` changes in `t2` and `t3` (or keep `persistencemap.go` updated in `t1` if `TestThePersistenceMapIsTheMountPlan` requires it immediately to stay green).
- **Commit:** `feat(seal): mount dedicated persistent Go/npm build cache in sealed container jails` (with `TCB-Audit:` trailer)

### Task t2: Persistence map, seal contract verification, and cross-invocation cache-reuse test

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/cli/run/persistencemap.go`, `internal/cli/run/persistencemap_test.go`, `internal/cli/run/seal_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli/run`
- **Criteria:**
  - **c1:** `persistenceSources` carries `sealedBuildCacheSource` and `persistenceMapForSources` records `/var/cache/yolo-build` as `jailcontent.PathInternal` (with `HostSources` set) when `sealed && sources.sealedBuildCacheSource != ""` (`SBC-D3`).
  - **c2:** `TestThePersistenceMapIsTheMountPlan` passes for both sealed and unsealed launches on `podman` and `container` (`SBC-D3`).
  - **c3:** `seal_test.go` allowlists `GOCACHE`, `GOMODCACHE`, `npm_config_cache`, and the exact `/var/cache/yolo-build` bind from `paths.SealedBuildCacheDir()`, while verifying that sealed briefings still omit `- **Every workspace on this machine**` and zero host credentials, `GlobalCache()`, or user-home config cross (`SBC-D3`).
  - **c4:** A two-invocation sealed launch test proves two distinct sealed build workspaces mount the same persistent `paths.SealedBuildCacheDir()` host directory (retaining files written by the first build for the second) without exposing any host credentials or user-home config.

- **Settled, do not re-open:** `SBC-D3` (`PathInternal` classification; no `GlobalCache()` or host credential crossing).
- **Tests first:** Add red tests in `internal/cli/run/persistencemap_test.go` and `internal/cli/run/seal_test.go` verifying the persistence map entry, briefing exclusion of machine-wide text, and two-invocation reuse across throwaway staging workspaces.
- **Change:** Wire `sealedBuildCacheSource` in `persistencemap.go` and `run.go`; update `seal_test.go` allowlists and add cross-invocation persistence + isolation tests.
- **Fence:** Do not modify `internal/prune` or `internal/cli/stores`.
- **Commit:** `test(seal): pin persistent build cache persistence map and cross-invocation isolation`

### Task t3: `yolo stores` inventory and `yolo prune` reclamation for the sealed build cache

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/prune/cachepurge.go`, `internal/prune/prunecmd.go`, `internal/prune/sealedbuildcache_test.go` (new), `internal/cli/stores/inventory.go`, `internal/cli/stores/inventory_test.go`
- **Creates:** `internal/prune/sealedbuildcache_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/prune ./internal/cli/stores`
- **Criteria:**
  - **c1:** `prune.PurgeSealedBuildCache` purges stale files older than `olderThanDays` in `go-build` and `npm` via `PurgeCacheByAgeFrom` (respecting `guard`, `deadline`, `apply`, and `os.OpenRoot` symlink safety), and handles an absent sealed build-cache directory as a quiet no-op (`SBC-D5`).
  - **c2:** `prune.PurgeSealedBuildCache` purges stale `go-mod` entries safely: module download archives (under the `cache` download subtree) per file and unpacked module version directories as whole version units only when the directory and all files inside it are older than the cutoff and pass `guard`, relaxing `0555`/`0444` permissions (`u+w`) before removal when `apply == true` (`SBC-D5`).
  - **c3:** `yolo prune` (`internal/prune/prunecmd.go`) invokes `PurgeSealedBuildCache` under `--cache-age` (default 30 days) for both dry-run and `--apply`, reporting bytes and files removed clearly (`SBC-D5`).
  - **c4:** `internal/cli/stores/inventory.go` registers `paths.SealedBuildCacheLeaf` in `stateReclaimers` with `Func: "PurgeSealedBuildCache"` and `VerdictYolo`, and `TestEveryNamedReclaimerExists` plus a new `state.build-cache` inventory test pass (`SBC-D5`).

- **Settled, do not re-open:** `SBC-D5` (`state.build-cache` under `SectionState`, `VerdictYolo`, unit-safe `0555` `go-mod` reclamation under `--cache-age`).
- **Tests first:** Add red tests in `internal/prune/sealedbuildcache_test.go` covering: dry-run vs apply on `go-build` and `npm`, read-only (`0555`/`0444`) `go-mod` unpacked module dir kept whole when any file is fresh and removed whole when all files are stale, `go-mod` download-cache per-file purge, `guard` veto, absent dir no-op, and `prune.Run` caller integration; add red test in `internal/cli/stores/inventory_test.go` asserting `state.build-cache` has `VerdictYolo` and `Reclaimer.Func == "PurgeSealedBuildCache"`.
- **Change:** Implement `PurgeSealedBuildCache` in `internal/prune/cachepurge.go`; wire into `internal/prune/prunecmd.go`; register `"build-cache"` in `internal/cli/stores/inventory.go`.
- **Fence:** Do not touch `internal/macosuser` (Phase 2 follow-on per `SBC-D6`) or `CHANGELOG.md`.
- **Commit:** `feat(prune): inventory and age-prune sealed build cache including read-only go-mod units`
