---
title: "One configured home for jail tools — without moving the host's mise"
status: accepted
stage: BUILT
next: "Run integration/misestore_test.go on a real Linux rootless-Podman host (or CI), then graduate docs/design/shared-tool-store-relocation.md into docs/reference/."
tags: [design, storage, mise, relocation]
summary: "Built design for selecting one trusted host directory (`mise_store`) as the shared Linux rootless-Podman jail mise/Rust/Cargo store, while preserving /mise and leaving host mise untouched. STR-D1–STR-D6 are implemented across config, storage, launch/attach, check, stores, prune, docs, and integration."
---

# One configured home for jail tools — without moving the host's mise

**Status:** BUILT, 2026-12-03. All six decisions ([STR-D1](#STR-D1)–[STR-D6](#STR-D6)) are implemented across user-scope config (`internal/config/misestore.go`), mount-identity pinning and deferred default init (`internal/storage/misestore.go`, `misestore_linux.go`, `ensure.go`), launch/attach cutover and setup eligibility (`internal/cli/run/misestorecutover.go`, `run.go`, `host.go`), preflight/inventory/prune (`internal/cli/check/check.go`, `internal/cli/stores/`, `internal/prune/`, `internal/cli/commands.go`), docs, and `integration/misestore_test.go`. [OQ-STR1](#OQ-STR1)–[OQ-STR6](#OQ-STR6) were settled 2026-12-02 as designer decisions [STR-D1](#STR-D1)–[STR-D6](#STR-D6) (reversible by the owner). Original draft 2026-10-06 at `d5bc7a418`.

> **In short.** The jail tool store is one shared writable tree, not the host's mise data. A dedicated user-scope `mise_store` setting selects that tree on Linux rootless Podman, keeps its guest name `/mise`, pins its mounted filesystem identity against offline mountpoints, and feeds one canonical host path to every launch, inventory, and maintenance consumer.

**Why it matters.** The default Linux store (`~/.local/share/yolo-jail/mise`) is tied to the filesystem holding yolo's state directory; moving it safely by hand requires stopping every writer and coordinating every store reader.

**The shape.** One host-side store resolver reads `mise_store` directly from user config, resolves and validates one canonical directory, verifies mount identity and active-jail cutover, and feeds that path to initialization, mounts, `hostcas`, persistence mapping, `yolo check`, `yolo stores`, `.yolo-use` recording, housekeeping, and `yolo prune`.

**Cost.** An external path sits outside `~/.local/share/yolo-jail`, so inventory adds an explicit selected-store row, global hardlink dedup excludes the external store, and selection never moves existing data.

**Start at [§3](#3-one-selected-store-everywhere)** — the single-resolver invariant all consumers share.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#7-decision-ledger)); [STR-D1](#STR-D1)–[STR-D6](#STR-D6) are designer decisions that the owner may overturn.

**Reads with:** [`../plans/shared-tool-store-relocation.md`](../plans/shared-tool-store-relocation.md) (completed implementation plan against `07ff6c6f5ba9`), [`../reference/storage-and-config.md`](../reference/storage-and-config.md) (scope and current path contracts), [`../reference/cache-relocation.md`](../reference/cache-relocation.md) (the distinct `cache_relocations` map), [`storage-tiers.md`](storage-tiers.md) (workspace-tier storage design and Linux mountinfo measurements).

---

## 1. The request and its boundary

The `mise_store` setting selects **the jail's shared mise data tree**, including mise tool installs and the Rust state addressed by `RUSTUP_HOME=/mise/rustup` and `CARGO_HOME=/mise/cargo`.

**Out of scope (what `mise_store` is not):**

- Not the host's own mise data (`~/.local/share/mise`, named by `storage.HostMiseDir` and used only by the legacy dangling-symlink heal). The selected jail store must remain disjoint from `HostMiseDir`.
- Not the user's host `mise` executable or host mise configuration.
- Not the shared download cache (`GlobalCache()/mise`, governed by `PurgeCacheByAge` and `cache_relocations`).
- Not Podman container storage or the full `~/.local/share/yolo-jail` state tree.

**Governing constraints:**

- **Trusted user scope only ([STR-D1](#STR-D1)).** A workspace, workspace-local, per-workspace, pack, or assembled in-jail config cannot grant a jail a writable host path.
- **No implicit migration or fallback.** Leaving `mise_store` unset preserves the current default on every setup. Setting it selects one store with no automatic copy, merge, import, adoption, or fallback to `GlobalMise()`.
- **Unchanged guest contract.** Inside container jails, the mount destination and environment stay `/mise`, `MISE_DATA_DIR=/mise`, `RUSTUP_HOME=/mise/rustup`, and `CARGO_HOME=/mise/cargo`.
- **Nested and sealed precedence ([STR-D4](#STR-D4)).** A nested jail keeps using its outer jail's `/mise`, and a sealed build keeps its private per-workspace `/mise`; neither is redirected or refused by a host `mise_store` setting.
- **Fail closed.** An absent, unmounted, non-directory, unsafe, or cutover-conflicting target refuses before provisioning or launching; it never silently falls back to `GlobalMise()`, creates a directory on an unmounted mountpoint, or writes elsewhere.
- **Narrow initial setup scope ([STR-D4](#STR-D4)).** Ordinary host invocations honor `mise_store` only on **Linux rootless Podman** (`podman-self` when `podman info` reports rootless). Every other ordinary host setup refuses an explicit `mise_store` rather than silently ignoring it.

## 2. What the tree does today

Audited against `5d94f36c9` (2026-12-02):

| Concern | Current source behavior |
| :--- | :--- |
| Default location and init | `paths.GlobalMise()` is `<GlobalStorage>/mise`, where `GlobalStorage` is `~/.local/share/yolo-jail` ([`paths.go:958`](../../internal/paths/paths.go#L958)). `storage.EnsureGlobalStorage` creates `paths.GlobalMise()` unconditionally before config loads ([`ensure.go:49`](../../internal/storage/ensure.go#L49)); `storage.JailMiseStoreDir` returns `paths.GlobalMise()` ([`ensure.go:170`](../../internal/storage/ensure.go#L170)). |
| Linux container source | Host launch sets `miseStore` from `jailMiseStoreDir(o.inJail())`, overridden for sealed builds by `sealedStores` ([`run.go:2519-2527`](../../internal/cli/run/run.go#L2519-L2527), [`storagehelpers.go:14-18`](../../internal/cli/run/storagehelpers.go#L14-L18)). Podman binds `in.miseStore` at `/mise` ([`assemble_parts.go:125,210`](../../internal/cli/run/assemble_parts.go#L125)). |
| Nested launch | `jailMiseStoreDir(true)` returns `/mise`; no host path is derived ([`storagehelpers.go:15-17`](../../internal/cli/run/storagehelpers.go#L15-L17)). |
| Other setups | macOS Podman uses a machine-wide named volume (`miseStoreVolume`, [`assemble.go:29`](../../internal/cli/run/assemble.go#L29), [`run.go:2546-2548`](../../internal/cli/run/run.go#L2546-L2548)); `apple-container-self` uses a per-workspace tool disk ([`run.go:2544-2545`](../../internal/cli/run/run.go#L2544-L2545)); `seatbelt-self` and `seatbelt-yolo-account` set `MISE_DATA_DIR` to `<Machine>/.yolo/mise` ([`macosuser.go:1350,1486`](../../internal/macosuser/macosuser.go#L1350), [`runplan.go:893,1659`](../../internal/macosuser/runplan.go#L893)); `yolo host` uses the host environment. |
| Guest environment and provisioning | Container launches set `MISE_DATA_DIR=/mise`, `RUSTUP_HOME=/mise/rustup`, and `CARGO_HOME=/mise/cargo` ([`assemble.go:1257`](../../internal/cli/run/assemble.go#L1257)); provisioning prunes dangling symlinks beneath `$MISE_DATA_DIR/installs/*/*` ([`provision.go:128`](../../internal/provision/provision.go#L128)). |
| Host-CAS and persistence map | Launch passes `JailMiseHost: jailMiseStoreDir(o.inJail())` into `hostcas.Plan` to detect stranded private copies under `/mise` ([`hostcasalias.go:72`](../../internal/cli/run/hostcasalias.go#L72), [`hostcas.go:757,796`](../../internal/hostcas/hostcas.go#L757)), and `miseMountSource` into `persistenceSources.miseSource` ([`run.go:2549`](../../internal/cli/run/run.go#L2549), [`persistencemap.go:118-125`](../../internal/cli/run/persistencemap.go#L118-L125)). `yolo stores` also passes `JailMiseHost: paths.GlobalMise()` ([`stores.go:369`](../../internal/cli/stores/stores.go#L369)). |
| Use records and version pruning | Host launch calls `o.markMiseUseRecording(miseStore)` ([`run.go:2531`](../../internal/cli/run/run.go#L2531), [`miseuserecording.go:19`](../../internal/cli/run/miseuserecording.go#L19)). Launch housekeeping calls `prune.FindUnusedMiseVersions(paths.GlobalMise(), ...)` directly ([`housekeeping.go:468`](../../internal/cli/run/housekeeping.go#L468)). `yolo prune` reads `opts.MiseStore()` (defaulting to `paths.GlobalMise()` on Linux host, `""` on macOS) and runs `FindUnusedMiseVersions` / `PruneUnusedMiseVersionsGuarded` ([`prunecmd.go:175,312,1377`](../../internal/prune/prunecmd.go#L175), [`miseversionsreport.go:34-37`](../../internal/prune/miseversionsreport.go#L34-L37), [`miseversions.go:121,229`](../../internal/prune/miseversions.go#L121), [`miseuse.go`](../../internal/miseuse/miseuse.go)). |
| Preflight and inventory | `yolo check` lists `{"Mise (jail store)", paths.GlobalMise()}` after `EnsureGlobalStorage` ([`check.go:526`](../../internal/cli/check/check.go#L526)). `yolo stores` discovers state children under `GlobalStorage` and calls `miseRow` only for `filepath.Base(paths.GlobalMise())` ([`inventory.go:505,542-575`](../../internal/cli/stores/inventory.go#L505)). An external path is invisible to both. |
| Dedup, totals, and legacy heal | `WalkGlobalDedupable` scans `globalStorage/{cache,mise,home}` and refuses a symlink at each root ([`prune.go:208`](../../internal/prune/prune.go#L208), [`prunecmd.go:513`](../../internal/prune/prunecmd.go#L513)); `HardlinkDuplicateFiles` does not partition dry-run candidates by filesystem device. `DiskUsageReport` walks every child of `GlobalStorage` ([`report.go:64`](../../internal/prune/report.go#L64)). `MigrateStorageLayout`'s dangling-link heal scans `HostMiseDir`, not `GlobalMise` ([`ensure.go:146,223`](../../internal/storage/ensure.go#L146)). |
| Download cache (separate) | `PurgeCacheByAge` / `PurgeCacheByAgeFrom`'s `mise` entry is `GlobalCache()/mise`, governed by cache policy and `cache_relocations`, never by `mise_store` ([`cachepurge.go:54-135`](../../internal/prune/cachepurge.go#L54-L135)). |
| Config-ref prose tests | `TestConfigRefAgreesWithTheMiseStoreScope` and `TestSettingsPerSetupAgreesWithTheMiseStoreScope` pin `config-ref` and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) against the mise store scope ([`misestoreprose_test.go:52,85`](../../internal/cli/run/misestoreprose_test.go#L52)). |

## 3. One selected store, everywhere

The invariant is **one resolved host store path per ordinary, supported host invocation**. One host-side store resolver reads `mise_store` from user scope, validates and canonicalizes it, and returns the single path every consumer uses. No consumer independently reads the key, falls back to `GlobalMise()`, or constructs a second path spelling.

### 3.1 Precedence and setup eligibility

Resolution follows a strict order:

1. **Nested jail invocation (`inJail == true`):** Always returns `/mise`. The resolver never stats, validates mount identity of, or mounts a host path named in copied host user config. (`yolo config check` in-jail validates syntax and path shape only and notes that host path and mount checks are skipped.)
2. **Sealed build (`sealed == true`):** Keeps its private per-workspace `/mise` directory (`sealedStores`). An explicit `mise_store` neither shares the sealed store nor causes a refusal.
3. **Unset `mise_store`:** Preserves each setup's existing store selection (`paths.GlobalMise()` on Linux Podman; named volume on macOS Podman; per-workspace tool disk on `apple-container-self`; `<Machine>/.yolo/mise` on `seatbelt-self` and `seatbelt-yolo-account`; host environment on `yolo host`).
4. **Explicit `mise_store` on an ordinary host invocation ([STR-D4](#STR-D4)):**
   - **Supported:** Linux rootless Podman (`podman-self` when `podman info` reports rootless).
   - **Refused:** Linux rootful Podman, macOS Podman Machine, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`, and `yolo host`. The refusal names the active setup, states that `mise_store` is supported only on Linux rootless Podman, and names the next step (`yolo config unset --user mise_store`, or switch to Linux rootless Podman).

### 3.2 Pure vs. effectful split and one-writer rules

- **Pure planning and validation:** Leading `~` expansion (`config.expandUser`), path cleaning, non-empty string and absolute-path checks, `:` rejection, setup-eligibility decision, and containment/disjointness predicates over already-resolved paths.
- **Effectful shell:** Reading `paths.UserConfigPath()` directly, `filepath.EvalSymlinks`, `os.Stat`, opening the target directory (triggering any `autofs` mount) and reading `/proc/self/mountinfo` via `statx` mount ID, reading/writing `.yolo-mise-store` and the host identity pin file, inspecting live `yolo-*` containers' `/mise` mount sources via Podman, and creating `paths.GlobalMise()` only when `mise_store` is unset.

**One writer per piece of state:**

| State | Sole writer | Write trigger & atomicity |
| :--- | :--- | :--- |
| User config `mise_store` | User (`yolo config set\|unset --user mise_store` or `~/.config/yolo-jail/config.toml`) | Explicit user action |
| Host mount-identity pin (`~/.local/share/yolo-jail/mise-store-identity.json`) | Host store resolver | First host launch against an unpinned existing external store; atomic temp-file + rename. Read-only for `yolo check`, `yolo config check`, `yolo stores`, and `yolo prune`. |
| Store identity marker (`<store>/.yolo-mise-store`) | Host store resolver | Created on initial enrollment if absent (regular file, `0644`, random token); adopted if already present (e.g., from a manual copy of an existing store). |
| `.yolo-use` records and `miseuse.SinceName` | Host launch (`markMiseUseRecording`) and in-jail entrypoint (`$MISE_DATA_DIR`) | Every launch / tool use, targeting the selected store only. |

### 3.3 Initialization ordering and consumer fan-out

`storage.EnsureGlobalStorage` stops creating `paths.GlobalMise()` unconditionally before config loads. Instead, initialization runs in order:

1. `EnsureGlobalStorage` creates the config-independent state directories (`GlobalStorage`, `GlobalHome`, `GlobalCache`, `ContainerDir`, `AgentsDir`, `BuildDir`, `CapturesDir`) and runs `HostMiseDir` legacy handling untouched.
2. The store resolver reads user-scope `mise_store`.
3. Only when `mise_store` is **unset** does yolo `MkdirAll(paths.GlobalMise(), 0o755)`. When `mise_store` is **set**, yolo never creates `GlobalMise()` and never creates a missing external target directory ([§5.2](#52-proving-the-external-filesystem-is-mounted-str-d2)).

Every host-side consumer receives the resolved canonical path:

- **Launch mount & metadata:** `assembleInput.miseStore`, `persistenceSources.miseSource`, `hostcas.Facts.JailMiseHost`, and `markMiseUseRecording(miseStore)`.
- **Preflight (`yolo check`):** Reports the selected store path, its mount-identity status (pinned/unpinned/mismatched), and any active-jail cutover mismatch; never creates `GlobalMise()` when `mise_store` is set.
- **Inventory (`yolo stores`):** Passes the resolved path to `hostcas.Facts.JailMiseHost`. When `mise_store` is external:
  - Emits an explicit selected-store row naming the external path with `PruneUnusedMiseVersions` as its reclaimer, accounted on its own filesystem (never summed into `GlobalStorage` bytes, matching separate-filesystem accounting for `cache_relocations`).
  - If the former default `GlobalMise()` directory still exists on disk under `GlobalStorage`, keeps it visible in physical-size accounting (`stateStores` and `DiskUsageReport`) but labels it **inactive legacy data** with `Reclaimer: none()` and `Verdict: VerdictHuman` — never attributing `PruneUnusedMiseVersions` to it and never double-counting active bytes.
- **Maintenance (`yolo prune` and launch housekeeping):** Injects the resolved path into `Options.MiseStore` and `housekeeping.go`'s `FindUnusedMiseVersions`. Version pruning acts on the **selected** store only; inactive bytes in `GlobalMise()` are untouched unless the user explicitly returns to the default by unsetting `mise_store`.
- **Global hardlink dedup ([STR-D6](#STR-D6)):** When `mise_store` is unset, `WalkGlobalDedupable` continues scanning `globalStorage/{cache,mise,home}`. When an external `mise_store` is active, `WalkGlobalDedupable` scans only `cache` and `home` — excluding both the external store (avoiding cross-device `EXDEV` failures and misleading dry-run estimates) and the inactive legacy `GlobalMise()`. `yolo prune --dedup-global` prints a dim note explaining that the external mise store is excluded from hardlink dedup and reclaimed by version pruning instead.
- **Download cache:** `PurgeCacheByAge`'s `mise` entry (`GlobalCache()/mise`) is completely unaffected by `mise_store`.

## 4. Config, cutover, and live-jail safety

### 4.1 User-scope configuration (`STR-D1`)

`mise_store` is a dedicated scalar string key in user-scope TOML (`~/.config/yolo-jail/config.toml`; legacy JSONC is read while JSONC remains supported):

```toml
# ~/.config/yolo-jail/config.toml — user scope ONLY
mise_store = "/mnt/nvme2/yolo-mise"
```

Users manage it via `yolo config set --user mise_store /mnt/nvme2/yolo-mise` and return to the default via `yolo config unset --user mise_store`.

The resolver reads `paths.UserConfigPath()` directly (strict parse — an unreadable or malformed user config is a hard error, never a silent fallback to `GlobalMise()`), following `config.LoadCacheRelocations`'s trust boundary ([`relocations.go:66-92`](../../internal/config/relocations.go#L66-L92)). Setting `mise_store` in workspace, workspace-local, per-workspace, pack, or assembled config is refused during validation, naming the offending file and `yolo config set --user mise_store <path>`.

### 4.2 Manual transfer and live-jail cutover refusal (`STR-D5`)

Changing `mise_store` selects a store; it never moves, copies, merges, or adopts existing data. Moving an existing store is an explicit human procedure: stop all running jails, copy and verify the tree (preserving hard links, ownership, `.yolo-use`, and any `.yolo-mise-store`), update `mise_store` (or unset it to return to `GlobalMise()`), verify a fresh jail, and delete the old tree as a separate step.

To prevent split-brain where running jails keep writing the old store while new launches write the new one:

- **Fresh host launch refuses on live mismatch.** Before starting a new container, the launcher queries Podman for running `yolo-*` containers and inspects each container's `/mise` bind mount source (canonicalized). If any live container mounts a `/mise` source that differs from the newly resolved canonical `mise_store` (including switching between an external store and the unset default `GlobalMise()`), the launch refuses — naming the running container(s), their active `/mise` path, the configured target path, and the next step (stop those jails, complete any manual transfer, then relaunch).
- **Fail closed on runtime query failure.** Consistent with yolo's reaper invariant, if Podman cannot be queried to check running containers while an explicit `mise_store` is active (or while a host identity pin exists), the fresh launch refuses naming the runtime error and next step rather than assuming zero jails are running.
- **`yolo attach` never switches mounts.** Attaching to an already-running container attaches to its existing `/mise` mount as-is. If the running container's `/mise` source differs from the currently configured `mise_store`, attach emits a visible disclosure warning naming both paths and telling the user to stop and relaunch the workspace to pick up the new store.
- **Inspection verbs stay runnable.** `yolo check` reports a live mismatch as a finding with the same stop/relaunch next step; `yolo stores` and `yolo prune` remain runnable so the user can inspect storage before stopping jails.

## 5. Path safety, symlinks, and mount-identity verification

### 5.1 Input validation, boundaries, and symlinks (`STR-D1`, `STR-D3`)

Every explicit `mise_store` value is validated before any mount or write. No validation failure falls back to `GlobalMise()`.

| Condition | Behavior & next step |
| :--- | :--- |
| Unset / absent | Uses the setup's default (`paths.GlobalMise()` on Linux Podman). |
| Empty string, whitespace-only, or non-string | Refused; never treated as unset. Names `mise_store` and `yolo config unset --user mise_store` to use the default. |
| Leading `~` / `~/...` | Expanded via `config.expandUser` ([`envsources.go:317`](../../internal/config/envsources.go#L317)), then cleaned. `~user` is not expanded and fails the absolute-path check. |
| Relative path | Refused; requires an absolute path. |
| Contains `:` | Refused; Linux Podman parses `:` as a `-v src:dst:options` separator ([`relocations.go:147`](../../internal/config/relocations.go#L147)). |
| Contains spaces | Allowed; passed as a single argv element without shell splitting. |
| Symlinks in configured root ([STR-D3](#STR-D3)) | Resolved once via `filepath.EvalSymlinks` to one canonical real directory, which every consumer receives. Dangling links, symlink loops, missing paths, and non-directories (regular file, socket, FIFO) are refused before provisioning or launching. |
| Credential & yolo boundaries | Runs `paths.WritableSourceScopeBreach` ([`workspacescope.go`](../../internal/paths/workspacescope.go)) and workspace-overlap checks (`config.rwMountRefusal`, [`mounts.go:428`](../../internal/config/mounts.go#L428)) on the **resolved** canonical path: refuses `$HOME`, any ancestor of `$HOME`, `~/.config/yolo-jail`, `~/.local/share/yolo-jail`, anything inside either yolo directory, and either-direction overlap with the workspace. Explicitly setting `mise_store` to `GlobalMise()` is refused under this same rule with the next step `yolo config unset --user mise_store` ([STR-D1](#STR-D1)). |
| Host's own mise data (`HostMiseDir`) | Explicitly refused if the resolved canonical path equals, lies inside, or contains the resolved `storage.HostMiseDir()` (`~/.local/share/mise`), structurally enforcing that a jail never mounts or mutates the host's own mise store. |
| Symlinks inside the store | Agent-created links inside the store remain untrusted: per-file version pruning walks beneath `os.Root`, and no maintenance consumer follows symlinks inside the store root. |

### 5.2 Proving the external filesystem is mounted (`STR-D2`)

Comparing `stat(target).Dev != stat(GlobalMise()).Dev` is **not** proof that an external drive is mounted. If `$HOME` sits on filesystem `H` and an absent removable drive's mountpoint sits on the root filesystem `R` while the intended volume is `D`, `R != H` falsely accepts the offline mountpoint and fills `R`. A missing nested mount under any other filesystem fails the same way.

Furthermore, [`storage-tiers.md` Appendix B](storage-tiers.md#appendix-b-which-identity-a-non-root-launcher-can-read-on-linux) measured on Linux 7.2 (btrfs on LUKS) that `FS_IOC_GETFSUUID` fails with `ENOTTY` on btrfs, `stat` device numbers on btrfs name subvolumes rather than the mountinfo filesystem, and ZFS datasets, mergerfs pools, NFS, and SMB have no block UUID at all — whereas `/proc/self/mountinfo` (matched by `statx` mount ID) is readable unprivileged and works across every Linux filesystem type.

Therefore, mount-identity verification uses two layers:

1. **Pre-existing target directory (no auto-creation).** The user creates the target directory once on the mounted volume (e.g. `mkdir -p /mnt/hdd/yolo-mise`). Yolo never `mkdir`s a missing `mise_store` target, so an unmounted drive whose subdirectory does not exist on the underlying mountpoint refuses immediately.
2. **Host-side mountinfo pin + store marker.**
   - **Enrollment (first host launch against an unpinned existing target):** Open the canonical directory (triggering any systemd `autofs` automount), query its `statx` mount ID, look up `(mount_point, fs_type)` in `/proc/self/mountinfo`, read or create `<store>/.yolo-mise-store` (regular file opened with `O_NOFOLLOW` beneath the resolved root; if already present from a manual copy, adopt its `store_id`), and atomically write `{canonical_path, mount_point, fs_type, store_id}` to `~/.local/share/yolo-jail/mise-store-identity.json`.
   - **Verification (every subsequent host invocation — launch, `yolo check`, `yolo stores`, `yolo prune`):** Open the canonical directory, verify that `/proc/self/mountinfo`'s `(mount_point, fs_type)` matches the pinned entry for `canonical_path`, and verify that `<store>/.yolo-mise-store` (opened `O_NOFOLLOW`, regular file) matches the pinned `store_id`.
   - **Failure path:** Any mismatch (unmounted volume, different filesystem type, missing/tampered `.yolo-mise-store`, or unreadable `/proc/self/mountinfo`) refuses the operation before mounting or pruning. The refusal names the recorded vs. observed `(mount_point, fs_type)` and marker state, and gives the next step: mount the expected volume, or — if the drive was intentionally replaced/reformatted — remove `~/.local/share/yolo-jail/mise-store-identity.json` (or update `mise_store`) and re-verify with `yolo check`.
   - **Before first launch (unpinned existing target):** `yolo check`, `yolo stores`, and `yolo prune` accept a valid existing unpinned directory and note that its mount identity will be pinned on the first host launch (never writing the pin themselves).
   - **Switching paths:** Changing `mise_store` to a new canonical path does not match the old path's pin; once no live container holds the old store ([§4.2](#42-manual-transfer-and-live-jail-cutover-refusal-str-d5)), the first host launch against the new path pins the new `(canonical_path, mount_point, fs_type, store_id)`.

> [!WARNING]
> Because `/mise` is mounted read-write in the jail, an agent inside a jail can delete or alter `/mise/.yolo-mise-store`. That is strictly a fail-closed availability impact, never a silent redirect: the next host invocation detects the missing or mismatched marker and refuses, while the host-side `/proc/self/mountinfo` `(mount_point, fs_type)` check remains outside the jail's reach.

## 6. Completion evidence

The implementation is complete when all of the following are observable and verified:

- On Linux rootless Podman (`podman-self`), setting `mise_store` in user config gives a fresh jail that canonical host directory at `/mise`; reads and writes in `/mise` land in the selected store; the old `GlobalMise()` default is neither created nor written to by that launch.
- `yolo check`, `yolo stores`, `hostcas` stranded-copy resolution, `persistencemap`, `.yolo-use` recording, launch housekeeping, and `yolo prune` all report and act on that same canonical selected path.
- `yolo stores` displays the external selected store as its own row with `PruneUnusedMiseVersions` and separate-filesystem accounting, labels any leftover `GlobalMise()` directory as inactive legacy data with no reclaimer, and does not double-count active bytes.
- `yolo prune --dedup-global` excludes both an externally selected `mise_store` and an inactive `GlobalMise()` (`STR-D6`), while `PurgeCacheByAge` continues purging `GlobalCache()/mise` unchanged.
- Unset `mise_store` preserves existing behavior on every setup; nested launches continue using `/mise`; sealed builds continue using their private per-workspace `/mise`.
- Explicit `mise_store` is refused on unsupported ordinary host setups (`STR-D4`), in workspace/pack/assembled config (`STR-D1`), on malformed/missing/non-directory/unresolved-symlink paths (`STR-D3`), on `WritableSourceScopeBreach` (including explicit `GlobalMise()`), workspace overlap, and `HostMiseDir` overlap, on offline/mismatched mountinfo or `.yolo-mise-store` identity (`STR-D2`, including the separate-`/home` `H`/`R`/`D` counterexample), and on live-container `/mise` source mismatch (`STR-D5`, with `yolo attach` warning and preserving the live mount).

Linux tests do not license claims about native macOS (`seatbelt-self`, `seatbelt-yolo-account`), macOS Podman Machine, `apple-container-self`, rootful Podman, or physical removable-drive hot-unplug behavior.

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="STR-D1"></a><a id="OQ-STR1"></a>**STR-D1 ([OQ-STR1](#OQ-STR1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — dedicated user-scope scalar key `mise_store`** in `~/.config/yolo-jail/config.toml` (managed via `yolo config set\|unset --user mise_store`, refused in workspace/pack/assembled config). Explicitly setting `mise_store` to `GlobalMise()` is **refused** under `paths.WritableSourceScopeBreach` with next step `yolo config unset --user mise_store`, keeping one uniform security boundary with no state-dir carve-out. Rejected alternative: **B** (extend `cache_relocations` — conflates whole-store lifecycle, `.yolo-use` records, and version pruning with per-subdir cache mounts while [OQ-CR1](../reference/cache-relocation.md#OQ-CR1) remains held). | 2026-12-02 | [§1](#1-the-request-and-its-boundary), [§4.1](#41-user-scope-configuration-str-d1), [§5.1](#51-input-validation-boundaries-and-symlinks-str-d1-str-d3) | 2026-12-03 |
| <a id="STR-D2"></a><a id="OQ-STR2"></a>**STR-D2 ([OQ-STR2](#OQ-STR2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — verify expected mounted filesystem identity via `/proc/self/mountinfo` (`statx` mount ID → `(mount_point, fs_type)`) plus a `<store>/.yolo-mise-store` marker**, requiring the target directory to already exist (never auto-`mkdir`'d) and pinning its identity atomically in `~/.local/share/yolo-jail/mise-store-identity.json` on first host launch. Works unprivileged on btrfs, ext4, XFS, ZFS, mergerfs, NFS, and SMB without owner-typed UUIDs, and defeats the separate-`/home` (`H`/`R`/`D`) counterexample. Rejected alternatives: **A** (`stat` device difference against `GlobalMise()` — falsely accepts an offline mountpoint on `R` when `$HOME` is on `H`); **C** (directory-exists only — silently writes onto an unmounted local mountpoint). | 2026-12-02 | [§3.2](#32-pure-vs-effectful-split-and-one-writer-rules), [§5.2](#52-proving-the-external-filesystem-is-mounted-str-d2) | 2026-12-03 |
| <a id="STR-D3"></a><a id="OQ-STR3"></a>**STR-D3 ([OQ-STR3](#OQ-STR3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — resolve the configured `mise_store` path once via `filepath.EvalSymlinks` to one canonical real directory**, validate boundaries on the resolved path, and pass that canonical path to every consumer; refuse unresolved/dangling symlinks and non-directories. Preserves `os.Root` and no-symlink-follow protections inside the store. Rejected alternatives: **B** (refuse any symlink component — needlessly breaks user convenience links like `/data/yolo-mise`); **C** (pass raw spelling and let each consumer follow it — breaks symlink-refusing walks and causes consumer drift). | 2026-12-02 | [§3](#3-one-selected-store-everywhere), [§5.1](#51-input-validation-boundaries-and-symlinks-str-d1-str-d3) | 2026-12-03 |
| <a id="STR-D4"></a><a id="OQ-STR4"></a>**STR-D4 ([OQ-STR4](#OQ-STR4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — support ordinary Linux rootless Podman (`podman-self` when rootless) only in the initial delivery; refuse explicit `mise_store` on every other ordinary host setup** (Linux rootful Podman, macOS Podman Machine, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`, `yolo host`), naming the setup and next step. Nested jails (`/mise`) and sealed builds (private `/mise`) take precedence and are never refused. Rejected alternatives: **B** (also support rootful Linux Podman immediately — introduces host-root-owned files in a user-selected directory before rootful ownership policy is settled); **C** (warn and ignore — silently sends tool installs to the default store on unsupported setups). | 2026-12-02 | [§1](#1-the-request-and-its-boundary), [§3.1](#31-precedence-and-setup-eligibility) | 2026-12-03 |
| <a id="STR-D5"></a><a id="OQ-STR5"></a>**STR-D5 ([OQ-STR5](#OQ-STR5))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — refuse a fresh host launch when any running `yolo-*` container holds a different `/mise` mount source** (or when Podman cannot be queried to check running containers, fail-closed), naming the containers, paths, and stop/relaunch next step. `yolo attach` keeps the container's live `/mise` mount and emits a disclosure warning on mismatch. Rejected alternative: **B** (documentation-only cutover rule — permits silent split-brain writes across two shared stores simultaneously). | 2026-12-02 | [§4.2](#42-manual-transfer-and-live-jail-cutover-refusal-str-d5) | 2026-12-03 |
| <a id="STR-D6"></a><a id="OQ-STR6"></a>**STR-D6 ([OQ-STR6](#OQ-STR6))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — exclude an externally selected `mise_store` (and an inactive legacy `GlobalMise()`) from `yolo prune --dedup-global`**, keeping `PruneUnusedMiseVersions` as the external store's sole yolo reclaimer and printing a dim note in `--dedup-global` output. Rejected alternative: **A** (same-filesystem dedup inclusion — requires adding per-device candidate partitioning to `HardlinkDuplicateFiles` first; optional optimization deferred until needed). | 2026-12-02 | [§3.3](#33-initialization-ordering-and-consumer-fan-out) | 2026-12-03 |

## 8. Open questions

None. Every filed question is settled in the [Decision Ledger](#7-decision-ledger) ([OQ-STR1](#OQ-STR1)/[STR-D1](#STR-D1) through [OQ-STR6](#OQ-STR6)/[STR-D6](#STR-D6) are designer decisions from 2026-12-02 that the owner may overturn).
