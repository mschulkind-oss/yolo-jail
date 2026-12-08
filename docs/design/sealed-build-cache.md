---
title: "Dedicated persistent build cache for sealed build jails"
date: 2026-12-08
status: accepted
stage: DECIDED
tags: [storage, cache, seal, forks, build, performance]
summary: "Give container sealed build jails one dedicated, credential-free, yolo-owned persistent build cache at ~/.local/share/yolo-jail/build-cache (SBC-D1), mounted at /var/cache/yolo-build with GOCACHE, GOMODCACHE, NPM_CONFIG_CACHE, and npm_config_cache pointed at it (SBC-D2), accounted for in the persistence map and seal contract (SBC-D3), provisioned fail-loud with concurrency-safe tool caches (SBC-D4), and visible to yolo stores and reclaimed by yolo prune (SBC-D5), with native macos-user builds deferred to a follow-on (SBC-D6). Designer decisions SBC-D1–SBC-D6 (2026-12-08) are reversible by the owner."
next: "Execute Tasks t1–t3 in docs/design/sealed-build-cache-plan.md (host path + sealed container mount/env, persistence map + seal contract tests, and yolo stores / yolo prune integration)"
vantage:
  status-chip: true
---

# Dedicated persistent build cache for sealed build jails

**Status:** 2026-12-08 (evidence verified at `d4170e8d1`). Nothing built. All decisions ([SBC-D1](#SBC-D1)–[SBC-D6](#SBC-D6)) are designer decisions from 2026-12-08, reversible by the owner.

> **In short.** Sealed build jails discard `GOCACHE`, `GOMODCACHE`, and npm caches on exit because every cache lands in a throwaway staging workspace. Giving sealed container builds one dedicated, credential-free, yolo-owned cache store (`~/.local/share/yolo-jail/build-cache`) keeps rebuilds warm without weakening the host↔build boundary.

**Why it matters.** Cold builds pay full internet downloads and stdlib/dependency recompilation on every rebuild: building `mschulkind-oss/flapboard/flapboard` in a sealed fork build took **75.4s** after container boot, versus ~2s in a warm workspace.

**The shape.** One dedicated store under `paths.GlobalStorage()` (`build-cache/{go-build,go-mod,npm}`), mounted only into sealed container builds at `/var/cache/yolo-build`, inventoried by `yolo stores`, and age-pruned by `yolo prune`.

**Cost.** Sealed builds on the same machine share one Go/npm cache across builds (trading inter-build cache isolation for rebuild speed) and add one new yolo-owned directory to disk inventory and pruning.

**Start at [§2 Design decisions](#2-design-decisions)** — the host boundary, mountpoint, and reclamation rules.

**Needs your ruling:** None. Every decision is settled in [§5 Decision Ledger](#5-decision-ledger); [SBC-D1](#SBC-D1)–[SBC-D6](#SBC-D6) are designer decisions that the owner may overturn.

**Reads with:** [`sealed-build-cache-plan.md`](sealed-build-cache-plan.md) (the build hand-off), [`forked-programs-as-packs.md`](../reference/forked-programs-as-packs.md) (THE SEAL, `FP-D9`–`FP-D26`), [`disk-footprint.md`](../reference/disk-footprint.md) (`yolo stores` and `yolo prune` rules).

---

## 1. Problem and measured baseline

Forked-program builds (`internal/cli/forkbuild.go`), patched-extension builds (`internal/cli/patchedadvance.go`), and installer captures (`internal/cli/programcapture.go`) run inside a **sealed build jail** (`run.Options{Sealed: true}`, [`seal.go`](../../internal/cli/run/seal.go), [`FP-D9`](../reference/forked-programs-as-packs.md#FP-D9)).

Today, every sealed container launch allocates private `~/.cache` and `/mise` directories under its throwaway staging workspace (`sealedStores(o.Workspace)` → `<staging>/.yolo/home/build-cache` and `build-mise`, `internal/cli/run/run.go:2646`):

- `GOCACHE` defaults to `/home/agent/.cache/go-build` inside that throwaway staging directory and is deleted when the build finishes.
- `NPM_CONFIG_CACHE` is set to `/home/agent/.cache/npm` (`internal/cli/run/assemble.go:1249`) inside that same throwaway staging directory and is deleted on exit.
- `GOMODCACHE` defaults to `$GOPATH/pkg/mod` (`/home/agent/go/pkg/mod`), which sits inside `paths.HomeSurfaces()` (`go`, `internal/paths/paths.go:817`) — both discarded with the staging workspace and risking module-cache noise inside a capture surface.

From the operator's request (citing `/ctx/host-yolo-logs/build-jail-fork-d1b6af7305c086a5.log`): building `mschulkind-oss/flapboard/flapboard` took **75.4s** even after container boot (vs **~2s** in a warm workspace) solely because every sealed build container starts with empty Go and npm caches.

## 2. Design decisions

Every decision below is a **designer decision (2026-12-08, reversible by the owner)** applying standing rulings ([`FP-D9`](../reference/forked-programs-as-packs.md#FP-D9) host↔build seal, [`disk-footprint.md`](../reference/disk-footprint.md) ownership and reclamation, and single-root storage under `paths.GlobalStorage()`).

### 2.1 Host store location (`SBC-D1`)

*Designer decision (2026-12-08, reversible by the owner).*

The dedicated sealed build cache lives at **`paths.SealedBuildCacheDir()`**:

```text
~/.local/share/yolo-jail/build-cache/
  go-build/
  go-mod/
  npm/
```

(`filepath.Join(paths.GlobalStorageUnder(home), "build-cache")`, leaf constant `SealedBuildCacheLeaf = "build-cache"`).

**Why under `GlobalStorage()` rather than a second XDG root (`~/.cache/yolo-jail/`):**

- Every yolo-owned machine store already lives under `paths.GlobalStorage()` (`cache/`, `mise/`, `home/`, `captures/`, `scratch/`, `embedded-packs/`, `host-floor/`, `tap-programs/`).
- `paths.WorkspaceScopeBreach` already protects `~/.local/share/yolo-jail` from being mounted as a workspace or read-write mount source.
- `internal/cli/stores/inventory.go`'s `stateStores` automatically discovers direct children of `paths.GlobalStorage()`, giving `build-cache/` first-class `yolo stores` visibility without a second root.

**Strict separation invariants:**

- `SealedBuildCacheDir()` is **never** under `GlobalCache()`, `GlobalHome()`, or `GlobalMise()`.
- `SealedBuildCacheDir()` is **never** mounted into unsealed/ordinary jails or read by host tools (`yolo host`).
- No host tool config, host user-home files, or host credentials are ever copied into or aliased from `SealedBuildCacheDir()`.

### 2.2 Container mountpoint and environment (`SBC-D2`)

*Designer decision (2026-12-08, reversible by the owner).*

On sealed container launches (`in.sealed && in.sealedBuildCache != ""`), both `podmanBaseMounts` and `appleContainerBaseMounts` bind `paths.SealedBuildCacheDir()` read-write at:

```text
/var/cache/yolo-build
```

(`sealedBuildCacheContainerDir = "/var/cache/yolo-build"`).

And `commonEnvBlock` sets four environment variables under the seal:

| Variable | Sealed container value | Ordinary launch value |
| :--- | :--- | :--- |
| `GOCACHE` | `/var/cache/yolo-build/go-build` | unchanged (unset) |
| `GOMODCACHE` | `/var/cache/yolo-build/go-mod` | unchanged (unset) |
| `NPM_CONFIG_CACHE` | `/var/cache/yolo-build/npm` | `/home/agent/.cache/npm` (unchanged) |
| `npm_config_cache` | `/var/cache/yolo-build/npm` | unchanged (unset) |

**Why `/var/cache/yolo-build` rather than under `/home/agent/.cache`:**

- It is completely outside `/home/agent` (`$HOME`), so `paths.HomeSurfaces()` and `captureStaged` can never walk or capture build-cache files into the capture store.
- It does not nest inside the `/home/agent/.cache` bind mount (`<ws>/.yolo/home/build-cache`), avoiding nested bind mounts on Apple Container (`assemble_parts.go`).
- It keeps `/home/agent/.cache` and `/mise` private to the build's staging workspace (`sealedStores`) so non-Go/non-npm caches written under `~/.cache` remain ephemeral per build.
- Setting both `NPM_CONFIG_CACHE` and `npm_config_cache` to `/var/cache/yolo-build/npm` preserves yolo's uppercase convention (`assemble.go`, `shell.go`, `shims.go`) while also satisfying tools or build scripts that inspect lowercase `npm_config_cache` directly.

### 2.3 Persistence map and seal contract (`SBC-D3`)

*Designer decision (2026-12-08, reversible by the owner).*

- **Persistence map (`internal/cli/run/persistencemap.go`):** When `sealed && sources.sealedBuildCacheSource != ""`, `persistenceMapForSources` records `/var/cache/yolo-build` with class `jailcontent.PathInternal` and `HostSources["/var/cache/yolo-build"] = sources.sealedBuildCacheSource`. This keeps `TestThePersistenceMapIsTheMountPlan` exact on every writable bind mount while **not** emitting `- **Every workspace on this machine**` in the sealed briefing (which would be false, because ordinary workspaces never share this store, and which `seal_test.go` asserts is absent).
- **Seal contract (`internal/cli/run/seal_test.go`):**
  - `sealedEnvAllowlist` adds `GOCACHE`, `GOMODCACHE`, and `npm_config_cache` (`NPM_CONFIG_CACHE` is already allowlisted).
  - The bind-source containment check explicitly admits `paths.SealedBuildCacheDir()` **only** at destination `/var/cache/yolo-build`, and asserts it is never equal to or under `paths.GlobalCache()`, `paths.GlobalHome()`, `paths.GlobalMise()`, or any user-home config/credential directory.

### 2.4 Provisioning, failure path, and concurrency (`SBC-D4`)

*Designer decision (2026-12-08, reversible by the owner).*

- **Trigger:** On every sealed container launch (`o.Sealed` in `runContainer`, `internal/cli/run/run.go`), immediately beside `sealedStores(o.Workspace)`, call `ensureSealedBuildCache()` to `os.MkdirAll` `paths.SealedBuildCacheDir()` and its three subdirs (`go-build`, `go-mod`, `npm`) with mode `0o755`.
- **Failure path (no silent fallback):** If `ensureSealedBuildCache()` fails, refuse the launch loudly with the error and an actionable next step (check permissions on `~/.local/share/yolo-jail/build-cache`), matching `sealedStores` and `ensureSharedDirSources`. Because `~/.local/share/yolo-jail` must already be writable to admit any capture artifact, silently falling back to an uncached ephemeral directory would hide a broken state directory and violate the no-silent-fallback ruling.
- **Degenerate inputs:** Empty or absent `build-cache/` is created lazily on the first sealed container build; `ensureGlobalStorage` does not need to pre-create it for users who never run sealed builds.
- **Concurrency and ordering:**
  - Simultaneous sealed builds share `build-cache/{go-build,go-mod,npm}` directly without a coarse build-cache lock: Go's `GOCACHE` uses atomic temp-file renames, Go's `GOMODCACHE` uses per-module `.lock` files (`cmd/go/internal/lockedfile`), and npm's `_cacache` uses atomic content-addressed writes.
  - Concurrent `yolo prune` uses the existing `prune.Guard` mtime-recheck before unlinking any file or unit, so entries refreshed by an in-flight build are kept.
- **One writer:** Only sealed container builds write cache entries into `build-cache/`; only `prune.PurgeSealedBuildCache` (via `yolo prune --apply`) reclaims stale entries from it.

### 2.5 Visibility and reclamation (`SBC-D5`)

*Designer decision (2026-12-08, reversible by the owner).*

- **`yolo stores` (`internal/cli/stores/inventory.go`):**
  - `build-cache/` appears automatically under `SectionState` (`yolo's state dir`) with stable key `state.build-cache`.
  - Register `"build-cache"` in `stateReclaimers` with `Verdict: VerdictYolo`, `Func: "PurgeSealedBuildCache"`, detail `"go-build, go-mod, and npm caches older than --cache-age"`, and trigger `"yolo prune --apply"`. `TestEveryNamedReclaimerExists` pins the symbol name.
- **`yolo prune` (`internal/prune/cachepurge.go`, `internal/prune/prunecmd.go`):**
  - Export `PurgeSealedBuildCache(buildCacheRoot string, olderThanDays float64, apply bool, now time.Time, guard Guard, deadline time.Time) CachePurgeResult`.
  - Governed by the existing `--cache-age` flag (default `30` days), `--apply` vs dry-run, and `CachePurgeBudget` (`60s`). Absent `build-cache/` is a quiet no-op (`0 B`, `0 files`).
  - **Subdir purge rules:**
    - `go-build` and `npm`: delegated directly to `PurgeCacheByAgeFrom` (reusing `cachePurgeUnits` for `npm/_npx/*`, `cacheHeld`, symlink safety via `os.OpenRoot`, and `guard` rechecks).
    - `go-mod`: Go marks unpacked module directories and files read-only (`0555`/`0444`) and trusts directory existence as proof a module version is complete. Under rootless podman, container uid 0 maps to the non-root host user, so plain `os.Remove` on a `0555` directory fails with `EACCES`. Therefore `PurgeSealedBuildCache` handles `go-mod` in two parts:
      1. `go-mod/cache/download`: per-file age purge (missing `.zip`/`.mod`/`.info` is a clean cache miss), relaxing owner write bits (`u+w`) on read-only parent dirs before unlinking when `apply == true`.
      2. Unpacked module directories (`go-mod/<module>@<version>`, anything outside `go-mod/cache`): treated as **whole version units** — removed whole only when the directory and every regular file inside it are older than the cutoff and unheld (`guard` checked), relaxing `u+w` permissions recursively before removal when `apply == true`. Never deletes individual files inside an unpacked module directory.
  - **Existing state:** On upgrade, `build-cache/` does not exist yet; the first sealed container build creates it and subsequent builds warm it. Existing per-workspace `sealedCacheLeaf` dirs in old staging workspaces are already cleaned up with their staging workspace.

### 2.6 Backend scope (`SBC-D6`)

*Designer decision (2026-12-08, reversible by the owner).*

- **Phase 1 (this design and companion plan):** Container sealed builds on `podman` (Linux and macOS) and Apple `container` (macOS), which share `runContainer`, `assembleRunCmd`, `podmanBaseMounts`, and `appleContainerBaseMounts`.
- **Deferred follow-on:** Native darwin `macos-user` sealed builds (`macosuser.RunForkBuildAct`, [`FP-D24`](../reference/forked-programs-as-packs.md#FP-D24)). `SeatbeltSealedCaptureProfile` denies `/Users` outside `/Users/Shared/yolo-captures/` (so `_yolojail` cannot access `~/.local/share/yolo-jail/build-cache`) and requires macOS kernel verification. A follow-on macOS slice can add a neutral-ground `/Users/Shared/yolo-captures/build-cache` dir with explicit Seatbelt allowlist rules and Mac CI proof.

## 3. Threat model, invariants, and honest non-claims

- **Host↔build boundary preserved ([`FP-D9`](../reference/forked-programs-as-packs.md#FP-D9)):** Zero host credentials, zero host tool config (`~/.gitconfig`, `~/.npmrc`, `~/.config/`, `~/.claude/`), zero `GlobalCache()`, zero `GlobalHome()`, and zero `GlobalMise()` cross into `build-cache/`.
- **Honest non-claim (TCB Principle 5):** Sharing `build-cache/` across sealed builds trades *inter-build* cache isolation for rebuild speed. A malicious build script running in one sealed build could write crafted files into `build-cache/` that a later sealed build reads (mitigated in part by Go's `go.sum` verification and npm's SRI integrity verification, though not a cryptographic sandbox between two sealed builds). Operators who want a completely cold rebuild can run `yolo prune --apply --cache-age 0` or remove `~/.local/share/yolo-jail/build-cache/`.
- **Forbidden behavior:**
  - Never mount `build-cache/` into an unsealed/ordinary jail.
  - Never place `build-cache/` under `GlobalCache()` or inside any `paths.HomeSurfaces()` directory.
  - Never silently fall back to an ephemeral cache if `ensureSealedBuildCache()` fails.
  - Never delete individual files inside an unpacked `go-mod/<module>@<version>` directory (unit-only removal).

## 4. What done looks like

1. **Warm reuse across sealed builds:** Running two sealed container builds of a Go or npm target reuses `~/.local/share/yolo-jail/build-cache/{go-build,go-mod,npm}` across invocations, keeping the second build warm instead of re-downloading modules/packages and recompiling stdlib from scratch.
2. **Seal integrity preserved:** `seal_test.go` verifies that a sealed launch mounts `paths.SealedBuildCacheDir()` at `/var/cache/yolo-build`, sets `GOCACHE`, `GOMODCACHE`, `NPM_CONFIG_CACHE`, and `npm_config_cache` inside `/var/cache/yolo-build`, and still withholds `GlobalCache()`, `GlobalHome()`, `GlobalMise()`, host credentials, and user-home config.
3. **Persistence map parity:** `TestThePersistenceMapIsTheMountPlan` passes for both sealed and unsealed container argvs without emitting `- **Every workspace on this machine**` in sealed briefings.
4. **Inventory and pruning:** `yolo stores` lists `build-cache/` under `yolo's state dir` with verdict `yolo` and reclaimer `PurgeSealedBuildCache`; `yolo prune` dry-run and `--apply` report and reclaim stale entries in `go-build`, `go-mod` (including `0555`/`0444` unpacked module trees as whole units), and `npm`, and quietly no-op when `build-cache/` is absent.

## 5. Decision Ledger

| ID | Decision | Date | Section |
| :--- | :--- | :--- | :--- |
| <a id="SBC-D1"></a>SBC-D1 | *Designer decision (2026-12-08, reversible by the owner).* Host store lives at `paths.SealedBuildCacheDir()` (`~/.local/share/yolo-jail/build-cache/{go-build,go-mod,npm}`), strictly separate from `GlobalCache()`, `GlobalHome()`, `GlobalMise()`, and host tool configs; never mounted into unsealed jails. | 2026-12-08 | [§2.1](#21-host-store-location-sbc-d1) |
| <a id="SBC-D2"></a>SBC-D2 | *Designer decision (2026-12-08, reversible by the owner).* Sealed container builds (`podman` and Apple `container`) bind `SealedBuildCacheDir()` read-write at `/var/cache/yolo-build` and set `GOCACHE=/var/cache/yolo-build/go-build`, `GOMODCACHE=/var/cache/yolo-build/go-mod`, `NPM_CONFIG_CACHE=/var/cache/yolo-build/npm`, and `npm_config_cache=/var/cache/yolo-build/npm`. Ordinary launches are unchanged. | 2026-12-08 | [§2.2](#22-container-mountpoint-and-environment-sbc-d2) |
| <a id="SBC-D3"></a>SBC-D3 | *Designer decision (2026-12-08, reversible by the owner).* Record `/var/cache/yolo-build` in `persistenceMapForSources` as `jailcontent.PathInternal` (with `HostSources` set) so `TestThePersistenceMapIsTheMountPlan` accounts for it without emitting `- **Every workspace on this machine**` in sealed briefings; update `seal_test.go` allowlists accordingly. | 2026-12-08 | [§2.3](#23-persistence-map-and-seal-contract-sbc-d3) |
| <a id="SBC-D4"></a>SBC-D4 | *Designer decision (2026-12-08, reversible by the owner).* Provision `build-cache/{go-build,go-mod,npm}` (`0o755`) lazily on sealed container launch via `ensureSealedBuildCache()`, failing loud on error (no silent fallback); concurrent sealed builds rely on Go/npm atomic cache semantics and `prune.Guard` mtime rechecks. | 2026-12-08 | [§2.4](#24-provisioning-failure-path-and-concurrency-sbc-d4) |
| <a id="SBC-D5"></a>SBC-D5 | *Designer decision (2026-12-08, reversible by the owner).* Inventory `build-cache/` in `yolo stores` (`state.build-cache`, `VerdictYolo`, `PurgeSealedBuildCache`) and reclaim stale entries in `yolo prune` under `--cache-age` (default 30d), reusing `PurgeCacheByAgeFrom` for `go-build`/`npm` and removing stale `go-mod` unpacked modules as whole units after relaxing `0555`/`0444` permissions (`u+w`). | 2026-12-08 | [§2.5](#25-visibility-and-reclamation-sbc-d5) |
| <a id="SBC-D6"></a>SBC-D6 | *Designer decision (2026-12-08, reversible by the owner).* Phase 1 covers container sealed builds (`podman` and Apple `container`); native darwin `macos-user` sealed builds (`SeatbeltSealedCaptureProfile`) are deferred to a follow-on macOS slice. | 2026-12-08 | [§2.6](#26-backend-scope-sbc-d6) |
