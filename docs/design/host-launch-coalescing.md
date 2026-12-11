---
title: "Host-wide launch coalescing, image-load singleflight, and unchanged pack/config fast paths"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Implement HLC-D1 in internal/packsrc, HLC-D2 in internal/image, and HLC-D3 through HLC-D5 in internal/cli/run, internal/paths, and internal/prune"
tags: [startup-perf, concurrency, packsrc, image, packs, config]
summary: "Settled design consolidating three overlapping host-launch startup optimizations: cross-process singleflight and short-TTL coalescing for preparation.check keyed by (repo, ref), host-wide singleflight locking for launch.auto_load_image keyed by imageIdentity, and unchanged fast paths for launch.probe.config, launch.stage_packs, and launch.materialize_packs."
vantage:
  status-chip: true
---

# Host-wide launch coalescing, image-load singleflight, and unchanged pack/config fast paths

**Status:** 2026-12-11. Nothing built yet. Evidence verified against `4ba03ac1a`.

> **In short.** Concurrent and back-to-back host launches currently repeat identical upstream fork checks across processes, race into `image.nix_build` and `image.copier_build` before serializing on `image.copy_lock`, and re-parse, copy, and hash unchanged packs and config on every fresh start. Adding cross-process singleflight with a short TTL for `preparation.check`, a per-identity singleflight lock around `launch.auto_load_image`, and fingerprinted host-side fast paths for `launch.probe.config`, `launch.stage_packs`, and `launch.materialize_packs` removes that redundant work without weakening any freshness, isolation, or disclosure invariant.

**Why it matters.** Host performance traces show parallel and back-to-back launches duplicating `preparation.check` network probes for the same `(repo, ref)`, stalling concurrent cold launches behind duplicate `launch.auto_load_image` Nix evaluations, and spending roughly `3.8s` per launch across unchanged `launch.probe.config`, `launch.stage_packs`, and `launch.materialize_packs`.

**The shape.** Three coordinated host-side optimizations sharing one observability and fail-open degradation contract: a `pidlock`-backed cross-process coalescer in `internal/packsrc`, an identity-keyed `flock` around `AutoLoadImage` in `internal/image`, and in-process memoization plus host-only fingerprinted snapshots under `paths.GlobalStorage()` in `internal/cli/run`.

**Cost.** Small lock and metadata files under `s.Dir/{locks,checks}/`, `paths.GlobalStorage()/locks/`, `paths.GlobalStorage()/launch-cache/`, and `paths.GlobalStorage()/pack-snapshots/`, all age-pruned by `yolo prune`. No image format, CLI flag, or `flake.nix` change is required.

**Start at [§2](#2-design-decisions)** — the five decisions (`HLC-D1`–`HLC-D5`). Everything else follows from them.

**Needs your ruling:** None. `HLC-D1`–`HLC-D5` are designer decisions grounded in the saved request ([`item-idea-834905d98b.txt`](../intake/item-idea-834905d98b.txt)) and standing repository invariants; the owner may overturn any of them.

**Reads with:** [`copier-cache-and-housekeeping-handoff.md`](copier-cache-and-housekeeping-handoff.md) (sibling startup-perf slice caching `.#imageCopier` and moving housekeeping past jail readiness), [`local-pack-clones.md`](../reference/local-pack-clones.md) (`LPC-D6` no-throttle freshness contract), [`image-staging-vs-baking.md`](../reference/image-staging-vs-baking.md) (image delivery contract), [`pack-system.md`](../reference/pack-system.md) ([`OQ-PK2`](../reference/pack-system.md#oq-pk2) immutable per-launch pack trees), [`report-tiers.md`](../reference/report-tiers.md) ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) non-suppressible launch disclosures), and [`perf-logging.md`](../reference/perf-logging.md) (host perf span schema).

---

## 1. Current state and measured bottlenecks

Three overlapping startup bottlenecks appear in host traces across concurrent and back-to-back launches:

1. **Duplicate cross-process `preparation.check` probes.** Within one process, `CheckCoalescer` ([`checkcoalesce.go`](../../internal/packsrc/checkcoalesce.go)) singleflights repository fetches across concurrent checks in a single launch pool, and `(*Store).patchBranchFetchWith` / `(*Store).patchBranchFetchWait` ([`patchbranchcopy.go`](../../internal/packsrc/patchbranchcopy.go)) reuse remote fetches via an in-process `sync.Map` (`patchBranchFetches`). Across separate `yolo` processes on the same host, however, neither mechanism shares state: every parallel or rapid back-to-back launch runs its own `preparation.check` (`(*poolItem).check` in [`buildpool.go`](../../internal/cli/buildpool.go)) and hits the upstream remote independently for the same `(repo, ref)`.
2. **Late serialization in `launch.auto_load_image`.** Today `o.LockImageCopy()` under the `image.copy_lock` span inside `AutoLoadImage` in [`autoload.go`](../../internal/image/autoload.go) (backed by [`copylock.go`](../../internal/image/copylock.go)) serializes only the final `image.layer_copy` step. When multiple launches start simultaneously for the same uncached `imageIdentity`, every launch misses the unlocked `recordedPackagesImage` / `stockImageLoaded` check, runs `image.nix_build` (`o.BuildStorePath`) and `image.copier_build` (`o.resolveCopier`) in parallel, and only discovers `peerDelivered = true` after waiting on the single machine-wide `image-copy.lock`.
3. **Repeated config validation and pack staging/materialization (~`3.8s`).** On a fresh launch with unchanged config and packs, the launcher resolves and parses the same selected packs three times:
   - inside `launch.probe.config` (`(*Options).loadAndValidateConfig` in [`preflight.go`](../../internal/cli/run/preflight.go)), where `validationMemo` ([`validationmemo.go`](../../internal/config/validationmemo.go)) calls `resolveSelectedPacks()` and `resolveSelectedPacksForWorkspace(workspace)`;
   - inside `launch.stage_packs` (`(*Options).resolveRunPacks` / `(*Options).stageRunPacks` in [`run.go`](../../internal/cli/run/run.go) calling `(*Options).stagePacksWithMode` in [`packs.go`](../../internal/cli/run/packs.go)); and
   - inside `launch.materialize_packs` (`(*Options).materializeRunPacks` in [`run.go`](../../internal/cli/run/run.go) calling `(*Options).materializePacks` in [`packs.go`](../../internal/cli/run/packs.go)), which copies every selected pack into `newPackTree(cname)`, re-parses every manifest from the copied tree, and re-hashes every file in `writePackTreeDigests` ([`packtree.go`](../../internal/cli/run/packtree.go)).

---

## 2. Design decisions

All five decisions below are **designer's decisions** derived from the saved request ([`item-idea-834905d98b.txt`](../intake/item-idea-834905d98b.txt)) and standing repository invariants, reversible by the owner.

### 2.1 Host-wide singleflight and short-TTL coalescing for `preparation.check` (`HLC-D1`)

Add a cross-process coalescer in `internal/packsrc` keyed by canonical `(storeDir, repo, ref, remoteTracking)` — hashed to a 16-byte hex digest — so concurrent and rapid back-to-back launches on the same host share one upstream probe per `(repo, ref)`:

1. **In-flight singleflight across processes.** Before executing a remote `ls-remote`/fetch for `(repo, ref)`, acquire a per-key `pidlock.Acquire` lock at `filepath.Join(s.Dir, "locks", "check-coalesce-"+key+".lock")`, honoring `s.Ctx` cancellation and `CheckOptions.Check` deadlines and surfacing contention through the existing `waiting` callback (never blocking silently).
2. **Short-TTL reuse of completed successful checks.** When the lock holder completes a successful remote check, it atomically writes a small JSON stamp record (`os.CreateTemp` + `Sync` + `os.Rename`) to `filepath.Join(s.Dir, "checks", "coalesce-"+key+".json")` containing `repo`, `ref`, `started_at`, `completed_at`, and the observed mirror stamp. Any ordinary launch arriving while `now.Sub(completed_at) < HostCheckCoalesceTTL` (default `15 * time.Second`) and the mirror still exists reuses the mirror's freshly fetched state without contacting the remote again. Waiters that queued on the lock re-check the stamp record immediately after acquiring it so an in-flight peer's completion satisfies every queued waiter.
3. **Strict freshness and bypass rules.**
   - Explicit acts (`CheckOptions.Force == true`) and fresh-boundary checks (`CheckOptions.FreshAfter != nil`) always bypass the short TTL and require a check that started after the boundary, preserving `CheckStart` / `(*CheckStart).Qualifies` in [`checkstart.go`](../../internal/packsrc/checkstart.go) (pinned by `TestFreshCheckBoundaryExcludesInFlightAndSharesFollowup` in [`checkstart_test.go`](../../internal/packsrc/checkstart_test.go)).
   - Failed fetches, timeouts, and transport errors are **never** written to the coalesce stamp record, so transient failures retry immediately on the next launch ([`LPC-D6`](../reference/local-pack-clones.md#LPC-D6)).
   - Local checkout reads (a local git path rather than a network remote) are never TTL-cached across launches, preserving the local-read rule in `(*Store).patchBranchFetchWith` / `(*Store).patchBranchFetchWait` ([`patchbranchcopy.go`](../../internal/packsrc/patchbranchcopy.go)) so a locally moved branch is seen immediately.
   - Any lock or stamp I/O error degrades cleanly to running the check uncoalesced without failing the launch.

**Rejected alternatives:**

- *Restoring the former 1-hour check throttle.* Violates [`LPC-D6`](../reference/local-pack-clones.md#LPC-D6) by hiding freshly pushed upstream commits across ordinary launches; a 15-second burst window coalesces concurrent and rapid back-to-back launches while keeping ordinary launches fresh.
- *Caching failed fetches for the TTL window.* Delays recovery from transient network blips and breaks `LPC-D6`'s requirement that failed fetches retry on the next launch.
- *Introducing a long-lived host daemon to hold an in-memory singleflight table.* Adds daemon startup, socket lifecycle, and crash-recovery surface when `pidlock` plus atomic JSON files under `s.Dir` already provide cross-process coordination with zero background process.

### 2.2 Host-wide singleflight lock for `launch.auto_load_image` keyed by `imageIdentity` (`HLC-D2`)

Add a per-identity host-wide singleflight lock in `internal/image` around the miss path of `AutoLoadImage` ([`autoload.go`](../../internal/image/autoload.go)):

1. **Identity key.** Derive the lock key from the launch's exact image identity: `launchKey` (`o.packagesLaunchKey(packagesIdentity)`) when `ExtraPackages`, `AmbientExtraPackages`, or a non-default `Attr` is set, and otherwise the stock `identity` (`o.stockIdentity()`). Hash the key with SHA-256 (first 16 hex bytes) to form `filepath.Join(paths.GlobalStorage(), "locks", "image-load-"+hash+".lock")`. When `o.SkipBuild` is true or the identity key is empty, skip the identity lock and proceed unchanged.
2. **Unlocked fast path first, then lock on miss.** Keep the existing unlocked `recordedPackagesImage(launchKey)` and `stockImageLoaded(identity)` checks at the top of `AutoLoadImage` so warm launches with an already-loaded image take zero locks. Only when both miss does `AutoLoadImage` acquire the per-identity lock via `o.LockImageLoad(key)` under a dedicated `image.load_lock` perf span — using the same non-blocking `LOCK_NB` probe, loud `waiting` notice ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), and degrade-to-unserialized-on-error contract as `lockImageCopy` in [`copylock.go`](../../internal/image/copylock.go).
3. **Double-check under the lock before `image.nix_build`.** Immediately after acquiring the identity lock, re-run the `recordedPackagesImage` / `stockImageLoaded` + `stockStorePath` check. If the peer that held the lock just built, loaded, tagged, and recorded the image, register the GC root (`o.RegisterRoot(storePath)`), update the load sentinel when applicable, release the lock, and return `LoadResult{OK: true, ...}` — skipping `image.nix_build`, `image.copier_build`, `image.copy_lock`, and `image.layer_copy` completely.
4. **Preserve `o.LockImageCopy()` for cross-identity store writes.** Keep `o.LockImageCopy()` under the `image.copy_lock` span inside `AutoLoadImage` ([`autoload.go`](../../internal/image/autoload.go)) so launches building *different* image identities still serialize `containers-storage` writes without forcing unrelated identities to queue behind each other's `image.nix_build`. Failed builds and failed copies never write tags or launch records, so releasing the lock lets the next waiter retry cleanly.

**Rejected alternatives:**

- *Moving the single global `image-copy.lock` (`o.LockImageCopy()`) above `image.nix_build`.* A workspace with custom `packages:` running a multi-minute Nix build would block unrelated stock-image launches that do not share its identity.
- *Relying solely on Nix's internal derivation lock.* Concurrent launches still pay parallel Nix flake evaluations (`image.nix_build`), parallel `image.copier_build` evaluations, and redundant `image.copy_lock` waits.
- *Skipping the post-lock re-inspect.* Without re-checking `recordedPackagesImage` / `stockImageLoaded` under the lock, N concurrent launches would run N identical Nix builds sequentially instead of coalescing them.

### 2.3 In-process pack sharing and fingerprinted fast path for `launch.probe.config` (`HLC-D3`)

Cut redundant pack resolution and config validation work across `launch.probe.config` and `launch.stage_packs`:

1. **Share resolved pack declarations within one launch process.** When `(*Options).loadAndValidateConfig` ([`preflight.go`](../../internal/cli/run/preflight.go)) resolves the effective selected packs during validation (`validationMemo` in [`validationmemo.go`](../../internal/config/validationmemo.go)), retain the resolved pack declarations and `config.WorkspacePacksResult` on `Options` for the current launch. When `(*Options).resolveRunPacks` ([`run.go`](../../internal/cli/run/run.go)) runs immediately afterward and `o.refreshPacks()` made no pack mutations (and `o.TrialLayer == nil`, `o.OnlyPacks == nil`), reuse those already-loaded declarations instead of re-reading and re-parsing every pack manifest a second time.
2. **Pure-Go fingerprinted config-validation cache.** Persist clean (zero-error) validation results under `filepath.Join(paths.GlobalStorage(), "launch-cache", "config-"+key+".json")` (atomically via `os.CreateTemp` + `os.Rename`), where `key` is the SHA-256 of:
   - the raw bytes of every loaded config file (user config, workspace config, imported config),
   - `packload.EmbeddedHash()` (`func EmbeddedHash() (string, bool)` in [`embeddedcache.go`](../../internal/packload/embeddedcache.go)),
   - each selected pack's immutable identity (git commit SHA + `only`/`exclude`/`follow_symlinks`, or `(mtime, size)` stat fingerprint of manifest files for local packs),
   - `o.Workspace`, `o.Sealed`, `o.OnlyPacks`, `o.DryRun`, and the running `yolo` build identity.
3. **Never skip disclosures or dynamic trust gates.** A cache hit skips only pure schema/cross-field config validation and replays the recorded `configWarnings` verbatim so every warning stays visible ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)). Dynamic gates — `offerConfigMigration`, `config.UnmetCapabilities`, `config.AllowPackSwitchErrors()`, the config-diff approval prompt, and any `o.TrialLayer != nil` invocation — always run live. Invalid/errored configs are never cached, and any missing, corrupt, or unwritable cache file degrades transparently to full validation.

**Rejected alternatives:**

- *Keying the config cache by file mtime alone.* Same-second edits, filesystem timestamp granularity, and restored files can collide on mtime; hashing the small config files' raw bytes in pure Go takes microseconds and is exact.
- *Skipping `configWarnings`, `UnmetCapabilities`, or `AllowPackSwitchErrors()` on a cache hit.* Weakens [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) disclosure guarantees and allows host-environment changes to bypass capability checks.
- *Caching failed/invalid validation results.* Risks repeating a stale refusal after the user repairs an external pack or host file outside the config file bytes.

### 2.4 Host-only immutable pack snapshots and hardlink materialization for `launch.stage_packs` and `launch.materialize_packs` (`HLC-D4`)

Preserve [`OQ-PK2`](../reference/pack-system.md#oq-pk2) (every fresh launch owns its own immutable per-launch directory under `paths.PackTreeRoot(cname)`) while eliminating repeated file copying and full-tree digest hashing for unchanged packs:

1. **Content-addressed host-only pack snapshots.** Store materialized read-only (`0444`/`0555`) per-pack snapshots and their precomputed `packTreeDigestEntry` sidecars under `filepath.Join(paths.GlobalStorage(), "pack-snapshots", snapKey)` — **never** under `paths.GlobalCache()`, which containers mount read-write (see `paths.EmbeddedPacksDir` in [`paths.go`](../../internal/paths/paths.go)). Key each snapshot by:
   - official embedded packs: `packload.EmbeddedHash()` (`func EmbeddedHash() (string, bool)` in [`embeddedcache.go`](../../internal/packload/embeddedcache.go)), pack name, `only`, `exclude`, `follow_symlinks`;
   - git/sourced packs: `(source, commit, subdir, only, exclude, follow_symlinks)`.
   Local working-tree packs are **never** hardlinked from the user's mutable working tree; they are copied into each launch tree as today (or snapshotted into a read-only yolo-owned copy only when stat-verified, falling back to direct copy on any stat change).
2. **Hardlink population into each per-launch tree.** On a snapshot hit inside `(*Options).materializePacks` ([`packs.go`](../../internal/cli/run/packs.go)), `newPackTree(cname)` still creates a fresh `pack-trees/<stamp>-<rand>/` directory. Unchanged official and git packs populate their subdirectory in that launch tree by recreating directories and hardlinking (`os.Link`) regular files from the read-only snapshot, falling back transparently to regular file copy on `EXDEV` or any filesystem error.
3. **Reuse precomputed digest entries and preserve `Pack.Root` / `Pack.SourceRoot`.** When a pack is materialized from a verified snapshot, copy its recorded `packTreeDigestEntry` directly into `.pack-tree-digests.json` instead of re-walking and re-hashing every file in `writePackTreeDigests` ([`packtree.go`](../../internal/cli/run/packtree.go)). Every loaded `*packload.Pack` keeps `packload.Pack.Root` pointing to the new per-launch staged tree directory and `packload.Pack.SourceRoot` pointing to the user-editable source directory ([`packload.go`](../../internal/packload/packload.go)), and `writePackTreeRecord`, `discardPackTree`, `forgetGoneContainer`, and all non-suppressible launch disclosures (`noteWorkspacePacks`, closure additions, `notePackHostAccess`) run unchanged.

**Rejected alternatives:**

- *Sharing one mutable pack-tree directory across launches or containers.* Violates [`OQ-PK2`](../reference/pack-system.md#oq-pk2): a later launch or attach could mutate or delete files out from under a running container's `/ctx/packs` bind mount.
- *Hardlinking directly from a user's local working-tree pack directory.* Violates immutability and [`no-symlink-guessing-principle.md`](../reference/no-symlink-guessing-principle.md): any subsequent edit in the user's editor would silently mutate a running jail's `:ro` bind mount.
- *Storing snapshots under `paths.GlobalCache()`.* `GlobalCache()` is bind-mounted read-write into every jail at `~/.cache`; host-trusted pack trees must never reside in a jail-writable directory (`internal/paths/paths.go`).

### 2.5 Observability, pruning, and fail-open invariants (`HLC-D5`)

Keep every optimization observable in host perf traces, bounded on disk, and safe under failure:

1. **Dedicated perf spans and attributes.** Follow [`perf-logging.md`](../reference/perf-logging.md):
   - `preparation.check` records a `coalesce` attribute (`hit_ttl`, `hit_singleflight`, `miss`, `bypass`) and a separate `preparation.check_lock` span for lock wait time.
   - `AutoLoadImage` records `image.load_lock` as its own span in `imageSpans` ([`launchprogress.go`](../../internal/cli/run/launchprogress.go)), separate from `image.nix_build`, `image.copier_build`, `image.copy_lock`, and `image.layer_copy`.
   - `launch.probe.config`, `launch.stage_packs`, and `launch.materialize_packs` record `fastpath=hit|miss` attributes.
2. **Bounded disk lifecycle.**
   - Coalesce stamp files under `s.Dir/checks/coalesce-*.json` older than 24 hours are swept opportunistically during housekeeping / `yolo prune` (never deleting active lock files).
   - `paths.GlobalStorage()/pack-snapshots/` and `paths.GlobalStorage()/launch-cache/` are reported by `yolo stores` and age-pruned by `yolo prune` (retaining entries touched within 7 days; unlinking a snapshot entry is safe for live hardlinked pack trees because POSIX hardlinks keep the inode alive until the last per-launch tree is removed).
3. **Fail-open caches, fail-closed gates.** Every cache read/write and coalescing lock degrades cleanly to the uncached/unserialized path on I/O or lock error (with a lock-degraded warning on `image.load_lock`, matching [`copylock.go`](../../internal/image/copylock.go)). No security, trust, disclosure, or build-failure gate is ever bypassed.

**Rejected alternatives:**

- *Folding `image.load_lock` wait time into `image.nix_build` or `image.layer_copy`.* Distorts Nix build and warm layer-copy latency budgets so a healthy coalesced waiter looks like a regression.
- *Leaving `pack-snapshots/` and `launch-cache/` unpruned.* Repeated `yolo` upgrades and git-pack updates would accumulate unbounded snapshot directories under `paths.GlobalStorage()`.
- *Failing a launch when a cache file or coalesce lock cannot be written.* A read-only or contended cache directory degrades only to slower startup; it must never block a user from entering a jail.

---

## 3. Non-goals and forbidden behavior

- **Do not weaken `LPC-D6` or `CheckStart` freshness.** Explicit `--update` / `Force: true` / `FreshAfter != nil` checks must never be satisfied by a TTL cache entry, and failed fetches must never be cached.
- **Do not place host-trusted caches under `paths.GlobalCache()`.** Pack snapshots and config validation caches must live under `paths.GlobalStorage()`, never inside a directory bind-mounted read-write into containers.
- **Do not share a mutable pack-tree directory across containers.** Every fresh launch must still materialize its own `pack-trees/<stamp>-<rand>/` tree ([`OQ-PK2`](../reference/pack-system.md#oq-pk2)), and `packload.Pack.Root` / `packload.Pack.SourceRoot` ([`packload.go`](../../internal/packload/packload.go)) must stay distinct and accurate.
- **Do not hardlink a user's mutable local working-tree pack.** Only yolo-owned read-only snapshots may be hardlinked into per-launch trees.
- **Do not suppress any launch disclosure or warning on a fast-path hit.** Non-suppressible disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)) and dynamic capability/approval checks must always run.
- **Do not add sleep-based or elapsed-time-bound tests.** All concurrency and singleflight tests must be event-driven using channels, barriers, and injected clocks per [AGENTS.md](../../AGENTS.md#testing).

---

## 4. Decision Ledger

All `HLC-D*` rows below are **designer's decisions** grounded in the saved request ([`item-idea-834905d98b.txt`](../intake/item-idea-834905d98b.txt)) and standing repository invariants; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="HLC-D1"></a>`HLC-D1` | **Designer's decision (reversible by owner):** Coalesce remote `preparation.check` probes across host processes by `(storeDir, repo, ref, remoteTracking)` using `pidlock` singleflight and an atomic 15-second TTL stamp record for successful checks; bypass on `Force` / `FreshAfter` (`CheckStart`), never cache errors or local checkout reads, and degrade on lock/IO failure. | 2026-12-11 | [§2.1](#21-host-wide-singleflight-and-short-ttl-coalescing-for-preparationcheck-hlc-d1) | No |
| <a id="HLC-D2"></a>`HLC-D2` | **Designer's decision (reversible by owner):** Add a per-`imageIdentity` (`launchKey` or stock `identity`) host-wide singleflight `flock` (`image-load-<sha16>.lock`) around `AutoLoadImage`'s miss path before `image.nix_build` and `image.copier_build`, re-checking `recordedPackagesImage` / `stockImageLoaded` under the lock while preserving `o.LockImageCopy()` for cross-identity store writes. | 2026-12-11 | [§2.2](#22-host-wide-singleflight-lock-for-launchauto_load_image-keyed-by-imageidentity-hlc-d2) | No |
| <a id="HLC-D3"></a>`HLC-D3` | **Designer's decision (reversible by owner):** Share resolved pack declarations from `launch.probe.config` into `launch.stage_packs` within a launch when no refresh mutated packs, and cache clean pure-config validation results (with recorded `configWarnings`) under `paths.GlobalStorage()/launch-cache/` keyed by config bytes, `packload.EmbeddedHash()`, and pack identities without skipping dynamic trust/capability gates. | 2026-12-11 | [§2.3](#23-in-process-pack-sharing-and-fingerprinted-fast-path-for-launchprobeconfig-hlc-d3) | No |
| <a id="HLC-D4"></a>`HLC-D4` | **Designer's decision (reversible by owner):** Cache read-only materialized pack snapshots and precomputed `packTreeDigestEntry` sidecars under `paths.GlobalStorage()/pack-snapshots/` (never `GlobalCache()`), populating each fresh launch's `pack-trees/<stamp>-<rand>/` directory via hardlinks (with copy fallback) while preserving [`OQ-PK2`](../reference/pack-system.md#oq-pk2), `Pack.Root` / `Pack.SourceRoot`, and direct copying for mutable local working-tree packs. | 2026-12-11 | [§2.4](#24-host-only-immutable-pack-snapshots-and-hardlink-materialization-for-launchstage_packs-and-launchmaterialize_packs-hlc-d4) | No |
| <a id="HLC-D5"></a>`HLC-D5` | **Designer's decision (reversible by owner):** Emit dedicated perf spans/attrs (`preparation.check_lock`, `image.load_lock`, `fastpath=hit\|miss`), prune aged coalesce stamps/snapshots/launch-cache entries via `yolo prune`, and keep every cache/lock fail-open while every security/build gate stays fail-closed. | 2026-12-11 | [§2.5](#25-observability-pruning-and-fail-open-invariants-hlc-d5) | No |

---

## 5. Queue hand-off

### Add host-wide singleflight and TTL coalescing for preparation checks

Parallel and back-to-back launches on the same host currently run separate upstream network checks for the same repository and ref, because in-process coalescing disappears as soon as a launcher process exits. Under concurrent agent drains or rapid relaunches, those redundant checks add avoidable network latency and remote contention. Adding a host-wide singleflight lock and a short 15-second reuse window for successful remote checks lets concurrent and closely spaced launches share one upstream probe while keeping explicit updates, local checkouts, and failed fetches strictly fresh.

- **Outcomes:**
  - Serialize concurrent cross-process checks for the same repository and ref behind one host-wide lock so waiting launches reuse the leader's result instead of probing the remote again.
  - Reuse a recently completed successful remote check within a 15-second window for ordinary launches while bypassing the window for explicit updates, fresh-boundary checks, local checkouts, and failed fetches.
  - Record lock-wait timing and coalescing outcomes in host performance traces, and sweep expired stamp files during pruning.
- **Agent Details:**
  - **Ref:** [`docs/design/host-launch-coalescing.md`](host-launch-coalescing.md) (`HLC-D1`, `HLC-D5`).
  - **Where:** `internal/packsrc/hostcoalesce.go` (new), `internal/packsrc/hostcoalesce_test.go` (new), `internal/packsrc/patchcheck.go`, `internal/packsrc/patchbranchcopy.go`, `internal/cli/buildpool.go`, `internal/prune/buildstate.go`. This item is code-only and does not edit `docs/design/host-launch-coalescing.md`; frontmatter `next:`, `**Status:**`, and the `HLC-D1` / `HLC-D5` Decision Ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/packsrc ./internal/cli ./internal/prune`; event-driven tests (channels/barriers and injected clock, no sleeps) asserting: two concurrent callers for the same `(repo, ref)` execute one remote fetch and the waiter reuses it; an ordinary caller within 15s reuses the atomic stamp without hitting the remote; `Force: true` and `FreshAfter != nil` (`CheckStart` / `(*CheckStart).Qualifies`, keeping `TestFreshCheckBoundaryExcludesInFlightAndSharesFollowup` green) bypass TTL; failed fetches never write a stamp; local checkout reads in `(*Store).patchBranchFetchWith` / `(*Store).patchBranchFetchWait` bypass TTL; and unwritable lock/check dirs degrade without failing.

<!-- tillr: item id="item-build-host-check-coalescing" seat="build" paths="internal/packsrc/hostcoalesce.go,internal/packsrc/hostcoalesce_test.go,internal/packsrc/patchcheck.go,internal/packsrc/patchbranchcopy.go,internal/cli/buildpool.go,internal/prune/buildstate.go" from="item-idea-834905d98b" prose="2" -->

- **c1:** `internal/packsrc/hostcoalesce.go` implements host-wide singleflight via `pidlock.Acquire` (`s.Dir/locks/check-coalesce-<hash>.lock`) and atomic JSON TTL stamp persistence (`s.Dir/checks/coalesce-<hash>.json`, default `HostCheckCoalesceTTL = 15 * time.Second`) keyed by canonical `(storeDir, repo, ref, remoteTracking)`, honoring `s.Ctx` cancellation, `CheckOptions.Check` deadlines, and the `waiting` callback (`HLC-D1`).
- **c2:** Remote checks in `internal/packsrc/patchcheck.go` and `(*Store).patchBranchFetchWith` / `(*Store).patchBranchFetchWait` in `internal/packsrc/patchbranchcopy.go` consult the host coalescer on ordinary launches, reusing a valid stamp within TTL and writing a stamp only after a successful remote check (`HLC-D1`).
- **c3:** `CheckOptions.Force == true`, `CheckOptions.FreshAfter != nil` (`CheckStart` / `(*CheckStart).Qualifies` in `internal/packsrc/checkstart.go`), failed fetches, and local checkout reads bypass TTL reuse and never persist error stamps, keeping `TestFreshCheckBoundaryExcludesInFlightAndSharesFollowup` in `internal/packsrc/checkstart_test.go` green (`HLC-D1`).
- **c4:** `internal/cli/buildpool.go` and `internal/packsrc` record `preparation.check_lock` and coalesce outcome attributes (`hit_ttl`, `hit_singleflight`, `miss`, `bypass`), lock/cache I/O errors degrade cleanly to uncoalesced execution, and `internal/prune/buildstate.go` sweeps coalesce stamp files older than 24 hours without removing active locks (`HLC-D1`, `HLC-D5`).
- **c5:** Event-driven tests in `internal/packsrc/hostcoalesce_test.go` (using barriers and injected clocks, zero sleeps) cover singleflight deduplication, TTL hit/expiry, `Force` and `FreshAfter` bypass, non-caching of errors and local checkouts, context cancellation, unwritable-dir degradation, and stale-stamp pruning, passing `go test -short -timeout 120s ./internal/packsrc ./internal/cli ./internal/prune` (`HLC-D1`, `HLC-D5`).

### Add host-wide singleflight lock for image auto-loading

When several launches start at once for the same uncached jail image, every launch misses the pre-build check and enters the Nix image build and copier build in parallel. Today the host-wide image-copy lock only serializes the final layer copy, so concurrent launches waste CPU and wall-clock time duplicating Nix evaluations before discovering that a peer already delivered the image. Adding a host-wide singleflight lock keyed by image identity around the miss path lets one leader build and load the image while peers wait loudly and return immediately on re-inspection.

- **Outcomes:**
  - Acquire a per-identity host-wide lock on an image-load miss before starting Nix builds, while keeping already-loaded warm launches lock-free.
  - Re-check image presence under the lock so waiting launches skip Nix builds, copier builds, and layer copies once a peer delivers the image, while keeping cross-identity store writes serialized.
  - Record lock waits under a dedicated `image.load_lock` span and degrade cleanly to unserialized execution if the lock cannot be taken.
- **Agent Details:**
  - **Ref:** [`docs/design/host-launch-coalescing.md`](host-launch-coalescing.md) (`HLC-D2`, `HLC-D5`).
  - **Where:** `internal/image/loadlock.go` (new), `internal/image/loadlock_test.go` (new), `internal/image/autoload.go`, `internal/image/autoload_test.go`, `internal/cli/run/launchprogress.go`. This item is code-only and does not edit `docs/design/host-launch-coalescing.md`; frontmatter `next:`, `**Status:**`, and the `HLC-D2` / `HLC-D5` Decision Ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/image ./internal/cli/run -run 'Test.*LoadLock|Test.*AutoLoad|Test.*CopyLock|Test.*LaunchProgress'`; event-driven tests asserting: warm loaded hit takes zero locks; two concurrent misses for the same `imageIdentity` serialize on `image-load-<sha16>.lock`, emit a `waiting` notice, and the waiter hits the post-lock re-inspect with zero `BuildStorePath` / `resolveCopier` / `LockImageCopy` calls while still calling `RegisterRoot`; two different identities take distinct lock files and do not block each other's `image.nix_build`; leader build failure lets waiter retry; flock error warns and degrades without refusing; and `image.load_lock` is recorded as its own span in `imageSpans`.

<!-- tillr: item id="item-build-image-identity-load-lock" seat="build" paths="internal/image/loadlock.go,internal/image/loadlock_test.go,internal/image/autoload.go,internal/image/autoload_test.go,internal/cli/run/launchprogress.go" from="item-idea-834905d98b" prose="2" -->

- **c1:** `internal/image/loadlock.go` implements `ImageLoadLockPath(identityKey string)` under `paths.GlobalStorage()/locks/image-load-<sha16>.lock` and a non-blocking-probe-then-blocking `flock` helper with separate `waiting` and `warn` notices that degrades to a no-op unlock on lock error (`HLC-D2`).
- **c2:** `AutoLoadImage` in `internal/image/autoload.go` keeps the initial unlocked `recordedPackagesImage` / `stockImageLoaded` fast path lock-free, and on a miss with a non-empty identity key (`launchKey` or stock `identity`) and `!o.SkipBuild` acquires `o.LockImageLoad(key)` under an `image.load_lock` span before `image.nix_build` and `image.copier_build` (`HLC-D2`, `HLC-D5`).
- **c3:** Immediately after acquiring `o.LockImageLoad(key)`, `AutoLoadImage` re-checks `recordedPackagesImage` / `stockImageLoaded` + `stockStorePath`; when a peer delivered the image, the waiter registers its GC root (`o.RegisterRoot`), updates the load sentinel where applicable, releases the lock, and returns `LoadResult{OK: true, ...}` without running `BuildStorePath`, `resolveCopier`, or `LockImageCopy` (`HLC-D2`).
- **c4:** `o.LockImageCopy()` under `image.copy_lock` inside `AutoLoadImage` remains intact for cross-identity store writes, failed leader builds never block waiters from retrying, and `imageSpans` in `internal/cli/run/launchprogress.go` includes `image.load_lock` (`HLC-D2`, `HLC-D5`).
- **c5:** Event-driven tests in `internal/image/loadlock_test.go` and `internal/image/autoload_test.go` cover warm lock-free hits, same-identity singleflight coalescing, distinct-identity parallelism, leader failure retry, degraded flock fallback, and `image.load_lock` span emission, passing `go test -short -timeout 120s ./internal/image ./internal/cli/run` (`HLC-D2`, `HLC-D5`).

### Add unchanged pack-tree and config validation fast paths

On a fresh launch whose configuration and selected packs have not changed, the launcher currently resolves and parses the same packs during config validation, again during pack staging, and a third time while copying and hashing every file into a new per-launch pack tree. That repeated work costs nearly four seconds on every launch even when every input is identical to the previous start. Sharing resolved pack declarations within the process, caching clean config validation by exact input fingerprint, and populating each launch's immutable pack tree via hardlinks from host-only read-only snapshots removes that overhead while keeping per-launch isolation and every disclosure intact.

- **Outcomes:**
  - Share resolved pack declarations between config validation and pack staging within a launch, and cache clean config validation results under a host-only directory while always replaying warnings and running dynamic trust gates.
  - Materialize unchanged official and git packs into each fresh launch's immutable pack tree via hardlinks from host-only read-only snapshots, reusing precomputed digest entries while keeping local working-tree packs copied safely.
  - Track host-only snapshot and launch-cache directories in store accounting and age-prune them via `yolo prune`, emitting `fastpath=hit|miss` attributes in host traces.
- **Agent Details:**
  - **Ref:** [`docs/design/host-launch-coalescing.md`](host-launch-coalescing.md) (`HLC-D3`, `HLC-D4`, `HLC-D5`).
  - **Where:** `internal/paths/paths.go`, `internal/cli/run/packfastpath.go` (new), `internal/cli/run/packfastpath_test.go` (new), `internal/cli/run/preflight.go`, `internal/cli/run/run.go`, `internal/cli/run/packs.go`, `internal/cli/run/packtree.go`, `internal/prune/buildstate.go`. This item is code-only and does not edit `docs/design/host-launch-coalescing.md`; frontmatter `next:`, `**Status:**`, and the `HLC-D3` / `HLC-D4` / `HLC-D5` Decision Ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/paths ./internal/cli/run ./internal/prune`; tests asserting: `paths.GlobalStorage()` hosts `pack-snapshots` and `launch-cache` (never `GlobalCache()`); an unchanged launch reuses the config-validation cache and replays `configWarnings` verbatim while still running `UnmetCapabilities` and `AllowPackSwitchErrors()`; any config byte, `packload.EmbeddedHash()` (`internal/packload/embeddedcache.go`), or pack-commit change invalidates the cache; `materializePacks` creates a fresh `pack-trees/<stamp>-<rand>/` directory ([`OQ-PK2`](../reference/pack-system.md#oq-pk2)), hardlinks official/git packs from read-only snapshots with copy fallback, copies cached `packTreeDigestEntry` into `.pack-tree-digests.json`, keeps `packload.Pack.Root` and `packload.Pack.SourceRoot` (`internal/packload/packload.go`) accurate, and never hardlinks a user's mutable local working-tree pack; `fastpath=hit|miss` attrs emit on `launch.probe.config`, `launch.stage_packs`, and `launch.materialize_packs`; and `yolo prune` sweeps aged snapshots and launch-cache entries safely.

<!-- tillr: item id="item-build-pack-config-fastpath" seat="build" paths="internal/paths/paths.go,internal/cli/run/packfastpath.go,internal/cli/run/packfastpath_test.go,internal/cli/run/preflight.go,internal/cli/run/run.go,internal/cli/run/packs.go,internal/cli/run/packtree.go,internal/prune/buildstate.go" from="item-idea-834905d98b" prose="2" -->

- **c1:** `internal/paths/paths.go` defines host-only directories `PackSnapshotsDir()` (`paths.GlobalStorage()/pack-snapshots`) and `LaunchCacheDir()` (`paths.GlobalStorage()/launch-cache`), explicitly outside `GlobalCache()`, and `internal/prune/buildstate.go` age-prunes entries older than 7 days (`HLC-D3`, `HLC-D4`, `HLC-D5`).
- **c2:** `(*Options).loadAndValidateConfig` in `internal/cli/run/preflight.go` and `(*Options).resolveRunPacks` in `internal/cli/run/run.go` share in-process resolved pack declarations when no refresh mutated packs (`TrialLayer == nil`, `OnlyPacks == nil`), and cache clean config-validation results (plus `configWarnings`) atomically under `LaunchCacheDir()` keyed by config file bytes, `packload.EmbeddedHash()` (`internal/packload/embeddedcache.go`), pack identities, workspace, mode flags, and build identity, always replaying warnings and running `offerConfigMigration`, `UnmetCapabilities`, and `AllowPackSwitchErrors()` live (`HLC-D3`).
- **c3:** `(*Options).materializePacks` in `internal/cli/run/packs.go` and `internal/cli/run/packfastpath.go` cache read-only (`0444`/`0555`) snapshots and precomputed `packTreeDigestEntry` sidecars for official and git packs under `PackSnapshotsDir()`, populating each fresh `newPackTree(cname)` directory via `os.Link` (with transparent copy fallback on `EXDEV`/error) and reusing the cached digest entry in `.pack-tree-digests.json` without re-hashing every file (`HLC-D4`).
- **c4:** Local working-tree packs are never hardlinked from the user's mutable working tree; every materialized `*packload.Pack` preserves `packload.Pack.Root` (the per-launch staged tree path) and `packload.Pack.SourceRoot` (the user-editable source path, `internal/packload/packload.go`); and `writePackTreeRecord`, `discardPackTree`, `forgetGoneContainer`, and all non-suppressible launch disclosures stay intact (`HLC-D4`).
- **c5:** `launch.probe.config`, `launch.stage_packs`, and `launch.materialize_packs` record `fastpath=hit|miss` perf attributes, cache/snapshot I/O errors degrade cleanly to full validation/copy, and unit tests in `internal/cli/run/packfastpath_test.go` verify all hit/miss/invalidation, warning replay, hardlink-vs-local-copy, `Pack.Root`/`SourceRoot`, and prune invariants, passing `go test -short -timeout 120s ./internal/paths ./internal/cli/run ./internal/prune` (`HLC-D3`, `HLC-D4`, `HLC-D5`).
