---
title: "Sealed build cache — persistent tool caches for sealed build jails"
status: accepted
stage: CURRENT
verified: 2026-12-18
verified_commit: 8afab5ca8
covers:
  - internal/paths/paths.go
  - internal/cli/run/seal.go
  - internal/cli/run/run.go
  - internal/cli/run/assemble.go
  - internal/cli/run/assemble_parts.go
  - internal/cli/run/persistencemap.go
  - internal/cli/run/housekeeping.go
  - internal/cli/capturehost.go
  - internal/macosuser/capture.go
  - internal/macosuser/seatbeltcapture.go
  - internal/prune/cachepurge.go
  - internal/prune/prunecmd.go
  - internal/cli/stores/inventory.go
tags: [storage, cache, seal, forks, build, prune, evergreen]
summary: "How sealed build jails keep Go, npm, pnpm, uv, and Cargo caches warm across rebuilds without weakening the host-to-build seal: one dedicated, credential-free store under GlobalStorage, mounted outside $HOME in container builds and granted via CacheAliases in seatbelt-self builds, inventoried by yolo stores, and age-reclaimed by yolo prune and automatic housekeeping."
---

# Sealed build cache — persistent tool caches for sealed build jails

**Status:** Verified 2026-12-18 against `8afab5ca8`. Graduated from `docs/design/sealed-build-cache.md` and `docs/design/sealed-build-cache-plan.md` (both deleted); also reflects the built extra unkeyed tool caches (`CBC-D1`, `4157bb9d3`), automatic post-launch housekeeping (`859ca43a9`), and macOS `seatbelt-self` wiring (`ff2cbfa13`). MEASURED: event-driven unit tests pin every production call site across path separation, container mount/env assembly, persistence-map parity, seal invariants, store inventory, `yolo prune` (including read-only `go-mod` whole-unit removal), housekeeping debounce, and `seatbelt-self` Seatbelt/script planning. UNMEASURED: live macOS `seatbelt-self` warm-rebuild observation; native `seatbelt-yolo-account` (`_yolojail`) sealed build caching remains deferred ([`SBC-D6`](#SBC-D6)).

The **sealed build cache** *(coined here)* is a dedicated, credential-free, yolo-owned directory under machine storage that persists package-manager and compiler caches across sealed source builds (forked programs, patched extensions, and installer captures) while keeping the host-to-build seal intact. Ordinary jails and `yolo host` never mount or read it; each sealed build's own `~/.cache` and `/mise` remain ephemeral inside its throwaway staging workspace.

| Component | Lives in |
| :--- | :--- |
| Host store path and leaf constant | `internal/paths` (`SealedBuildCacheLeaf`, `SealedBuildCacheDir`, `SealedBuildCacheDirUnder`) |
| Lazy provisioning, subdir layout, and Cargo cache symlinks | `internal/cli/run` (`EnsureSealedBuildCache`, `ensureSealedBuildCache`, `sealedStores`) |
| Container launch wiring and fail-loud refusal | `internal/cli/run` (`runContainer`, `assembleRunCmd`, `commonEnvBlock`, `podmanBaseMounts`, `appleContainerBaseMounts`) |
| Persistence map entry and seal contract tests | `internal/cli/run` (`persistenceMapForSources`, `seal_test.go`, `persistencemap_test.go`) |
| macOS `seatbelt-self` sealed build wiring | `internal/cli` (`capturehost.go`), `internal/macosuser` (`BuildForkBuildPlan`, `SeatbeltSealedSelfCaptureProfileWithBuildCache`, `buildCacheEnv`) |
| Age and unit-safe reclamation | `internal/prune` (`PurgeSealedBuildCache`, `prunecmd.go`) |
| Store inventory registration | `internal/cli/stores` (`stateReclaimers`, `inventory.go`) |
| Post-launch automatic housekeeping | `internal/cli/run` (`reapSealedBuildCache`, `runHousekeeping`, `runMacosUserHousekeeping`) |

**Reads with:** [`forked-programs-as-packs.md`](forked-programs-as-packs.md) (the sealed build contract, [`FP-D9`](forked-programs-as-packs.md#FP-D9)–[`FP-D26`](forked-programs-as-packs.md#FP-D26)), [`disk-footprint.md`](disk-footprint.md) (`yolo stores`, `yolo prune`, and the housekeeping slot), [`storage-and-config.md`](storage-and-config.md) (machine-wide storage under `GlobalStorage`), and [`circleci-style-build-caches.md`](../design/circleci-style-build-caches.md) (the follow-on host-only keyed snapshot store `build-cache-keyed/`).

---

## Invariants and boundaries

### Strict store separation

- **Single root, separate leaf:** the host store sits directly under `paths.GlobalStorage()` so `paths.WorkspaceScopeBreach` already protects it from being mounted as a workspace or read-write mount source and `yolo stores` discovers it automatically under yolo's state directory.
- **Never overlaps ordinary stores:** `paths.SealedBuildCacheDir()` is never equal to or under `paths.GlobalCache()`, `paths.GlobalHome()`, `paths.GlobalMise()`, or any user-home configuration or credential directory.
- **Sealed builds only:** unsealed container launches and `yolo host` never mount, alias, or read the sealed build cache.
- **Separate from keyed snapshots:** the host-only keyed snapshot store (`paths.SealedKeyedCacheDir()`, [`circleci-style-build-caches.md`](../design/circleci-style-build-caches.md)) is a sibling directory that is never mounted into any container or Seatbelt profile, so mounting `SealedBuildCacheDir()` whole can never expose keyed snapshots to an untrusted build.
- **Zero host credentials or configs:** no host tool configuration (`~/.gitconfig`, `~/.npmrc`, `~/.config/`, `~/.cargo/config.toml`, `~/.claude/`), host user-home file, or credential ever enters the store.

### One-writer and concurrency ownership

- **Cache writers:** only sealed builds write tool cache entries into the sealed build cache. Simultaneous sealed builds share the directory without a coarse global build-cache lock: Go's build cache uses atomic temporary-file renames, Go's module cache uses per-module lock files, npm's `_cacache` uses atomic content-addressed writes, and Cargo serializes registry/git unpacking via an advisory `flock` on the shared `.package-cache` file inside `cargo-registry/`.
- **Reclaimers:** only `prune.PurgeSealedBuildCache` — invoked manually by `yolo prune --apply`, automatically by `reapSealedBuildCache` in the post-launch housekeeping slot, or by the unified hourly `yolo internal store-gc` pass (`RunStoreGCPass`, [`bounded-pack-and-snapshot-gc/coordinator-and-triggers.md`](bounded-pack-and-snapshot-gc/coordinator-and-triggers.md)) — deletes entries from the store. Concurrent reclamation uses `prune.Guard` mtime rechecks before unlinking any file or unit so entries touched by an in-flight build survive.

### Negative space and honest non-claims

- **Shared across sealed builds on one machine ([TCB Principle 5](security-audit-and-operating-principles.md#3-concrete-development-operating-principles)):** sharing one persistent cache across sealed builds trades *inter-build* cache isolation for warm rebuilds. A malicious build script running in one sealed build can write crafted files into the build cache that a later sealed build reads; package integrity checks (`go.sum`, npm SRI hashes) mitigate tampering but do not form a cryptographic sandbox between two sealed builds. An operator who wants a completely cold rebuild runs `yolo prune --apply --cache-age 0` or removes the store directory on the host.
- **Forbidden behavior:**
  - Never mount the sealed build cache into an unsealed jail.
  - Never place it under `GlobalCache()` or inside any `paths.HomeSurfaces()` directory.
  - Never silently fall back to an ephemeral cache when `ensureSealedBuildCache()` fails on a container sealed launch.
  - Never delete individual files inside an unpacked `go-mod/<module>@<version>` directory.

> [!WARNING]
> **Keep the container mount outside `/home/agent` and `/mise`.** Mounting under `/home/agent` would expose build-cache files to `paths.HomeSurfaces()` and `captureStaged`, polluting captured program entries; mounting under `/home/agent/.cache` or `/mise` would create nested bind mounts that Apple Container rejects. That is why Cargo's registry, git, and `.package-cache` paths are symlinked from the build's ephemeral `build-mise/cargo/` into the single mount rather than sharing `CARGO_HOME` or adding nested binds.

> [!WARNING]
> **Classify the container mount as `PathInternal`, never `PathMachineDurable`.** The persistence map must account for every writable bind mount so `TestThePersistenceMapIsTheMountPlan` stays exact, but `PathMachineDurable` emits machine-wide sharing text into the jail briefing — which would be false for a sealed build because ordinary workspaces never share this store.

> [!WARNING]
> **Never unlink individual files inside unpacked `go-mod` version directories.** Go marks unpacked module trees read-only and treats directory existence as proof that a module version is complete. Partial deletion leaves a corrupt module cache, and plain removal fails with `EACCES` under rootless Podman unless owner write bits (`u+w`) are relaxed before removing a whole version directory.

---

## How it works

### Host store provisioning

`ensureSealedBuildCache()` (exported as `EnsureSealedBuildCache()` in `internal/cli/run`) creates the store root and its tool cache subdirectories lazily on the first sealed build, plus the empty regular advisory lock file Cargo expects for registry/git locking. `storage.EnsureGlobalStorage` does not pre-create the store for machines that never run sealed builds.

On a container sealed launch (`runContainer` in `internal/cli/run`), `ensureSealedBuildCache()` runs beside `sealedStores(o.Workspace)`. If directory or lock-file creation fails, the launch refuses loudly with the store path and an actionable next step to check permissions on `GlobalStorage()`.

### Container sealed builds (`podman` and Apple `container`)

When a container launch is sealed and has a resolved host build-cache source:

- **One bind mount:** both `podmanBaseMounts` and `appleContainerBaseMounts` (`internal/cli/run`) bind the host store read-write at the container build-cache mountpoint outside `$HOME`.
- **Tool environment variables:** `commonEnvBlock` (`internal/cli/run`) redirects Go (`GOCACHE`, `GOMODCACHE`), npm (both `NPM_CONFIG_CACHE` and lowercase `npm_config_cache`, covering tools that read either spelling), pnpm (`PNPM_STORE_DIR`), and uv (`UV_CACHE_DIR`) into their respective subdirectories inside the mount. Ordinary unsealed launches leave `GOCACHE`, `GOMODCACHE`, `npm_config_cache`, `PNPM_STORE_DIR`, and `UV_CACHE_DIR` unset and keep `NPM_CONFIG_CACHE` inside `/home/agent/.cache/npm`.
- **Ephemeral `CARGO_HOME` with shared cache symlinks:** `CARGO_HOME` stays pinned to `/mise/cargo` inside the build's throwaway `build-mise` directory so Cargo binaries, `config.toml`, and credentials never persist. `sealedStores` (`internal/cli/run`) symlinks `registry`, `git`, and `.package-cache` inside `<staging>/.yolo/home/build-mise/cargo/` to the corresponding paths under the build-cache mount.

### Persistence map and seal contract

- **Persistence map:** `persistenceMapForSources` (`internal/cli/run`) records the build-cache mountpoint under `jailcontent.PathInternal` with `HostSources` set whenever a launch is sealed and carries a build-cache source. Unsealed launches never record it.
- **Seal verification:** `seal_test.go` (`internal/cli/run`) enforces the sealed environment allowlist (admitting the redirected cache variables and rejecting everything outside the allowlist), verifies that the host store binds exclusively to the build-cache container mountpoint, confirms non-overlap with `GlobalCache()`, `GlobalHome()`, `GlobalMise()`, and `SealedKeyedCacheDir()`, and proves across two distinct throwaway workspaces that artifacts persist between sealed builds without exposing host credentials or user-home config.

### macOS `macos-user` sealed builds

Native darwin sealed fork and patched-extension builds behave differently across the two `macos-user` modes:

- **Run-as-you mode (`seatbelt-self`, `macosuser.ModeSelf`):** `capturehost.go` (`internal/cli`) calls `run.EnsureSealedBuildCache()`, canonicalizes symlinks via `filepath.EvalSymlinks`, and passes the physical path in `ForkBuildOptions.BuildCacheDir`. `BuildForkBuildPlan` (`internal/macosuser`) opens that directory read-write via `CacheAliases` inside `SeatbeltSealedSelfCaptureProfileWithBuildCache` (ordered before the closing machine/shared store and seal denies, checked by `ForkBuildPlanInvariants`), and `buildCacheEnv` exports Go (including `GOFLAGS` with `-modcacherw` so unpacked modules stay writable during teardown), npm (both cases), pnpm, and uv cache paths into the build script. If preparation fails on `seatbelt-self`, `capturehost.go` leaves `BuildCacheDir` empty so the build runs uncached.
- **Account mode (`seatbelt-yolo-account`, `_yolojail`):** `SeatbeltSealedCaptureProfile` denies `/Users` outside `/Users/Shared/yolo-captures/` and the `_yolojail` account cannot write the invoking user's state directory. `BuildForkBuildPlan` ignores `BuildCacheDir` outside `ModeSelf`, so native account-mode sealed build caching remains deferred ([`SBC-D6`](#SBC-D6)).

### Visibility, pruning, and automatic housekeeping

- **`yolo stores`:** `stateStores` (`internal/cli/stores`) discovers the directory automatically under `SectionState` (`yolo's state dir`) as `state.build-cache`, and `stateReclaimers` registers it with `VerdictYolo`, reclaimer symbol `PurgeSealedBuildCache` (pinned by `TestEveryNamedReclaimerExists`), and trigger `yolo prune --apply`.
- **`yolo prune`:** `prunecmd.go` (`internal/prune`) invokes `PurgeSealedBuildCache` whenever `--cache-age` is positive, in both dry-run and `--apply` modes, bounded by `prune.CachePurgeBudget`. An absent store directory is a quiet no-op.
- **Subdirectory purge strategy (`prune.PurgeSealedBuildCache`):**
  1. `go-build`, `npm`, `pnpm-store`, `uv`, `cargo-registry`, and `cargo-git` are delegated to `PurgeCacheByAgeFrom` (reusing `os.OpenRoot` symlink confinement, `npm/_npx/*` unit rules, `cacheHeld` to spare `.package-cache`, and `prune.Guard` rechecks).
  2. `go-mod/cache/download` is age-purged per file (a missing archive or metadata file is a clean cache miss), sparing lock files and relaxing owner write bits (`u+w`) on read-only parents when applying.
  3. Unpacked module version directories outside `go-mod/cache` (`<module>@<version>`) are walked as whole version units: a directory is removed whole only when the directory and every regular file inside it are older than the cutoff and pass `guard`, relaxing `u+w` recursively before removal when applying.
- **Automatic post-launch housekeeping and hourly `store-gc`:** `reapSealedBuildCache` (`internal/cli/run`) runs inside container housekeeping (`runHousekeeping` / `runStorePass`), `macos-user` housekeeping (`runMacosUserHousekeeping`), and the unified hourly `yolo internal store-gc` pass (`RunStoreGCPass`, [`bounded-pack-and-snapshot-gc/coordinator-and-triggers.md`](bounded-pack-and-snapshot-gc/coordinator-and-triggers.md)). It skips inside a jail or when the auto-reap opt-out env var is set, debounces once per day via `classDebounce` (writing the completion stamp on return), and runs `PurgeSealedBuildCache` at the default age window under `prune.Guard` and `prune.CachePurgeBudget`.

---

## Failure modes

| Failure | Behavior |
| :--- | :--- |
| Host state dir unwritable on container sealed launch | `ensureSealedBuildCache()` returns an error and `runContainer` refuses the launch loudly, naming the cache path and advising the operator to check permissions on `GlobalStorage()`. Never falls back silently |
| `build-cache/` absent when `yolo prune` or housekeeping runs | `PurgeSealedBuildCache` returns zero bytes and zero files with no error (quiet no-op) |
| Prune pass hits `CachePurgeBudget` | `PurgeSealedBuildCache` stops cleanly with `Partial: true`; `yolo prune` reports the partial pass and instructs the operator to rerun `yolo prune --apply` |
| Read-only `go-mod` trees on a rootless host | When `apply` is true, `purgeWalk` relaxes owner write bits (`u+w`) before unlinking download files or removing whole unpacked module version directories |
| Prune runs concurrently with an active sealed build | `prune.Guard` re-checks mtimes before unlinking; Go atomic renames, Go module locks, npm atomic writes, and Cargo's `.package-cache` lock keep concurrent builds coherent |
| Unlink fails on a stale cache file during `yolo prune --apply` | The path is recorded in `CachePurgeResult.Failed`; `yolo prune` reports permissions advice and suggests rerunning `yolo prune --apply` |

---

## Why it's this way

Decisions [`SBC-D1`](#SBC-D1)–[`SBC-D6`](#SBC-D6) are designer decisions (2026-12-08, reversible by the owner) applying standing seal, storage, and reclamation rulings; post-design extensions landed in code are noted inline.

| ID | Decision and why it holds | Date |
| :--- | :--- | :--- |
| <a id="SBC-D1"></a>SBC-D1 | Place the store at `paths.SealedBuildCacheDir()` under `GlobalStorage()`, never under a second XDG root and never under `GlobalCache()`, `GlobalHome()`, or `GlobalMise()`. Keeps one storage root protected by `WorkspaceScopeBreach`, auto-discovered by `yolo stores`, and strictly isolated from unsealed jails and host configs. Extended by [`CBC-D1`](../design/circleci-style-build-caches.md#CBC-D1) (`4157bb9d3`) with `pnpm-store`, `uv`, `cargo-registry`, and `cargo-git`. | 2026-12-08 |
| <a id="SBC-D2"></a>SBC-D2 | Mount the host store read-write at `/var/cache/yolo-build` on sealed container launches (`podman` and Apple `container`) and redirect tool cache env vars into it (`GOCACHE`, `GOMODCACHE`, `NPM_CONFIG_CACHE`, `npm_config_cache`; later `PNPM_STORE_DIR`, `UV_CACHE_DIR`, and Cargo cache symlinks under `build-mise/cargo/`). Mounting outside `$HOME` and `/mise` prevents capture-surface leaks and avoids nested bind mounts rejected by Apple Container. | 2026-12-08 |
| <a id="SBC-D3"></a>SBC-D3 | Classify `/var/cache/yolo-build` in `persistenceMapForSources` as `jailcontent.PathInternal` (with `HostSources` populated) and allowlist the exact mount and env vars in `seal_test.go`. Keeps `TestThePersistenceMapIsTheMountPlan` exact on every writable bind without falsely claiming machine-wide sharing across ordinary workspaces in sealed briefings. | 2026-12-08 |
| <a id="SBC-D4"></a>SBC-D4 | Provision the store and subdirectories lazily on sealed container launch via `ensureSealedBuildCache()`, refusing loudly on failure rather than falling back to an ephemeral dir; rely on tool-native concurrency (Go atomic renames/locks, npm atomic cache, Cargo `.package-cache` lock) and `prune.Guard` instead of a coarse build-cache lock. | 2026-12-08 |
| <a id="SBC-D5"></a>SBC-D5 | Inventory `build-cache/` in `yolo stores` (`state.build-cache`, `VerdictYolo`, `PurgeSealedBuildCache`) and age-reclaim under `--cache-age`, delegating ordinary subdirs to `PurgeCacheByAgeFrom` and removing unpacked `go-mod` trees only as whole version units after relaxing `0555`/`0444` permissions (`u+w`). Later joined by daily automatic `reapSealedBuildCache` in the housekeeping slot (`859ca43a9`). | 2026-12-08 |
| <a id="SBC-D6"></a>SBC-D6 | Phase 1 targeted container sealed builds (`podman` and Apple `container`) and deferred native `macos-user` sealed builds. Run-as-you `seatbelt-self` builds subsequently wired `paths.SealedBuildCacheDir()` via `CacheAliases` (`ff2cbfa13`); account-mode `seatbelt-yolo-account` (`_yolojail`) sealed builds remain deferred because `_yolojail` cannot write the invoking user's state directory. | 2026-12-08 |

---

## Current values

Verified at `8afab5ca8`. The prose above explains what each setting is for; this table holds the exact names, paths, modes, and durations.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Host store leaf and path | `build-cache` under `GlobalStorage()` (`~/.local/share/yolo-jail/build-cache`) | `internal/paths` (`SealedBuildCacheLeaf`, `SealedBuildCacheDir`) |
| Container mountpoint | `/var/cache/yolo-build` (read-write bind on `podman` and Apple `container`) | `internal/cli/run` (`sealedBuildCacheContainerDir`, `podmanBaseMounts`, `appleContainerBaseMounts`) |
| Subdirectories and mode | `go-build`, `go-mod`, `npm`, `pnpm-store`, `uv`, `cargo-registry`, `cargo-git` (`0o755`) | `internal/cli/run` (`sealedBuildCacheSubdirs`, `ensureSealedBuildCache`) |
| Cargo advisory lock file | `cargo-registry/.package-cache` (`0o644`) | `internal/cli/run` (`ensureSealedBuildCache`) |
| Cargo symlinks (container) | `<staging>/.yolo/home/build-mise/cargo/{registry,git,.package-cache}` → `/var/cache/yolo-build/{cargo-registry,cargo-git,cargo-registry/.package-cache}` | `internal/cli/run` (`sealedStores`) |
| Sealed container env vars | `GOCACHE=/var/cache/yolo-build/go-build`, `GOMODCACHE=/var/cache/yolo-build/go-mod`, `NPM_CONFIG_CACHE=/var/cache/yolo-build/npm`, `npm_config_cache=/var/cache/yolo-build/npm`, `PNPM_STORE_DIR=/var/cache/yolo-build/pnpm-store`, `UV_CACHE_DIR=/var/cache/yolo-build/uv` | `internal/cli/run` (`commonEnvBlock`) |
| Sealed `seatbelt-self` env vars | `GOCACHE`, `GOMODCACHE`, `NPM_CONFIG_CACHE`, `npm_config_cache`, `PNPM_STORE_DIR`, `UV_CACHE_DIR` under physical `BuildCacheDir`, plus `GOFLAGS` appending `-modcacherw` | `internal/macosuser` (`buildCacheEnv`) |
| `seatbelt-self` Seatbelt alias | `CacheAlias{Tool: "yolo-build-cache", Target: <physical BuildCacheDir>}` | `internal/macosuser` (`SeatbeltSealedSelfCaptureProfileWithBuildCache`) |
| Persistence map entry | `/var/cache/yolo-build` classified as `jailcontent.PathInternal` | `internal/cli/run` (`persistenceMapForSources`) |
| Store inventory key and verdict | `state.build-cache`, `VerdictYolo`, `Func: "PurgeSealedBuildCache"`, `Trigger: "yolo prune --apply"` | `internal/cli/stores` (`stateReclaimers`) |
| Default prune age and budget | `30` days (`--cache-age`), `60s` (`CachePurgeBudget`) | `internal/prune` (`prunecmd.go`, `CachePurgeBudget`), `internal/cli/run` (`reapSealedBuildCache`) |
| Housekeeping debounce class & stamp | Class `sealed-build-cache`, interval `24h` (`AutoReapInterval`), stamp `BuildDir()/last-sealed-build-cache-reap`, opt-out `YOLO_NO_AUTO_IMAGE_REAP` | `internal/cli/run` (`reapSealedBuildCache`, `classDebounce`), `internal/prune` (`AutoReapInterval`) |
