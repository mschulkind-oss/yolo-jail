---
title: "One configured home for jail tools — without moving the host's mise"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: fafd24867
covers:
  - internal/config/misestore.go
  - internal/config/validate.go
  - internal/config/inherit.go
  - internal/config/schema.go
  - internal/paths/paths.go
  - internal/storage/misestore.go
  - internal/storage/misestore_linux.go
  - internal/storage/misestore_other.go
  - internal/storage/ensure.go
  - internal/cli/run/misestorecutover.go
  - internal/cli/run/run.go
  - internal/cli/run/hostcasalias.go
  - internal/cli/run/housekeeping.go
  - internal/cli/host.go
  - internal/cli/hostmanagementgate.go
  - internal/cli/check/check.go
  - internal/cli/check/checkcmd.go
  - internal/cli/stores/inventory.go
  - internal/cli/stores/stores.go
  - internal/cli/commands.go
  - internal/prune/prune.go
  - internal/prune/prunecmd.go
  - internal/render/configkeys.go
  - internal/setupcensus/configkeys.go
  - integration/misestore_test.go
tags: [reference, storage, mise, relocation]
summary: "As-built reference for selecting one trusted host directory (`mise_store`) as the shared Linux rootless-Podman jail mise/Rust/Cargo store, preserving /mise and leaving host mise untouched: single-resolver fan-out, mount-identity pinning, live-jail cutover refusal, dedup exclusion, and STR-D1..STR-D6."
---

# One configured home for jail tools — without moving the host's mise

**Status:** Verified 2026-12-08 against `fafd24867`. Graduated from
`docs/design/shared-tool-store-relocation.md` and its companion plan
`docs/plans/shared-tool-store-relocation.md`. All six decisions
([STR-D1](#STR-D1)–[STR-D6](#STR-D6), designer decisions from 2026-12-02 reversible by the
owner) are built and pinned by unit tests across config, storage, launch/attach cutover,
`yolo check`, `yolo stores`, `yolo prune`, and `yolo host`, plus `integration/misestore_test.go`.
Unmeasured on live hardware: running `integration/misestore_test.go` on a real Linux
rootless-Podman host (or CI), physical removable-drive hot-unplug, and non-Linux/rootful hosts
outside unit-test coverage.

> **In short.** The jail tool store is one shared writable tree, not the host's mise data. A
> dedicated user-scope `mise_store` setting selects that tree on Linux rootless Podman, keeps
> its guest name `/mise`, pins its mounted filesystem identity against offline mountpoints, and
> feeds one canonical host path to every launch, inventory, and maintenance consumer.

**Reads with:** [`../../userguide/guides/storage.md`](../../userguide/guides/storage.md)
(end-user guide), [`storage-and-config.md`](storage-and-config.md) (storage layout and scope
contracts), [`cache-relocation.md`](cache-relocation.md) (the distinct
`cache_relocations` map), and [`../design/storage-tiers.md`](../design/storage-tiers.md)
(workspace-tier storage design and Linux `mountinfo` measurements).

---

## Scope and boundary

The `mise_store` setting selects **the jail's shared mise data tree**, including mise tool
installs and the Rust state addressed by `RUSTUP_HOME=/mise/rustup` and
`CARGO_HOME=/mise/cargo`.

**Out of scope (what `mise_store` is not):**

- Not the host's own mise data (`~/.local/share/mise`, named by `storage.HostMiseDir` and used
  only by the legacy dangling-symlink heal). The selected jail store must remain disjoint from
  `HostMiseDir`.
- Not the user's host `mise` executable or host mise configuration.
- Not the shared download cache (`GlobalCache()/mise`, governed by `PurgeCacheByAge` and
  `cache_relocations`).
- Not Podman container storage or the full `~/.local/share/yolo-jail` state tree.

**Governing invariants:**

- **Trusted user scope only ([STR-D1](#STR-D1)).** A workspace, workspace-local, per-workspace,
  pack, or assembled in-jail config cannot grant a jail a writable host path.
- **No implicit migration or fallback.** Leaving `mise_store` unset preserves each setup's
  default. Setting it selects one store with no automatic copy, merge, import, adoption, or
  fallback to `paths.GlobalMise()`.
- **Unchanged guest contract.** Inside container jails, the mount destination and environment
  stay `/mise`, `MISE_DATA_DIR=/mise`, `RUSTUP_HOME=/mise/rustup`, and
  `CARGO_HOME=/mise/cargo`.
- **Nested and sealed precedence ([STR-D4](#STR-D4)).** A nested jail keeps using its outer
  jail's `/mise`, and a sealed build keeps its private per-workspace `/mise`; neither is
  redirected or refused by a host `mise_store` setting.
- **Fail closed.** An absent, unmounted, non-directory, unsafe, or cutover-conflicting target
  refuses before provisioning or launching; it never silently falls back to `paths.GlobalMise()`,
  creates a directory on an unmounted mountpoint, or writes elsewhere.
- **Narrow setup scope ([STR-D4](#STR-D4)).** Ordinary host invocations honor `mise_store` only
  on **Linux rootless Podman** (`podman-self` when `podman info` reports rootless). Every other
  ordinary host setup refuses an explicit `mise_store` rather than silently ignoring it.

---

## One selected store, everywhere

The core invariant is **one resolved host store path per ordinary, supported host invocation**.
`storage.ResolveMiseStore` (`internal/storage/misestore.go`) reads `mise_store` from user scope,
validates and canonicalizes it, verifies mount identity, and returns the single path every
consumer uses. No consumer independently reads the key, falls back to `paths.GlobalMise()`, or
constructs a second path spelling.

### Precedence and setup eligibility

Resolution follows a strict order:

1. **Nested jail invocation (`InJail == true`):** Always returns `/mise`. The resolver never
   stats, validates mount identity of, or mounts a host path named in copied host user config.
   (`yolo config check` in-jail validates syntax, shape, and scope only, skipping host path and
   mount probes.)
2. **Sealed build (`Sealed == true`):** Keeps its private per-workspace `/mise` directory
   (`sealedStores`, `<ws>/.yolo/build-mise`). An explicit `mise_store` neither shares the sealed
   store nor causes a refusal.
3. **Unset `mise_store`:** Preserves each setup's default (`paths.GlobalMise()` on Linux Podman;
   the `yolo-mise-data-v2` named volume on macOS Podman; a per-workspace tool disk on
   `apple-container-self`; `<Machine>/.yolo/mise` on `seatbelt-self` and
   `seatbelt-yolo-account`; the host environment on `yolo host`).
4. **Explicit `mise_store` on an ordinary host invocation ([STR-D4](#STR-D4)):**
   - **Supported:** Linux rootless Podman (`podman-self` when `podman info` reports rootless).
   - **Refused:** Linux rootful Podman, macOS Podman Machine, `apple-container-self`,
     `seatbelt-self`, `seatbelt-yolo-account`, and `yolo host` (enforced by
     `internal/cli/run/misestorecutover.go` and `internal/cli/hostmanagementgate.go`). The
     refusal names the active setup, states that `mise_store` is supported only on Linux
     rootless Podman, and names the next step (`yolo config unset --user mise_store`, or switch
     to Linux rootless Podman).

### Pure vs. effectful split and one-writer rules

- **Pure planning and validation:** Leading `~` expansion, path cleaning, non-empty string and
  absolute-path checks, `:` rejection, setup-eligibility decision, and containment/disjointness
  predicates over already-resolved paths (`internal/config/misestore.go`).
- **Effectful shell:** Reading `paths.UserConfigPath()` directly, `filepath.EvalSymlinks`,
  `os.Stat`, opening the target directory (triggering any `autofs` mount) and reading
  `/proc/self/mountinfo` via `statx` mount ID (`internal/storage/misestore_linux.go`),
  reading/writing `.yolo-mise-store` and the host identity pin file, inspecting live `yolo-*`
  containers' `/mise` mount sources via Podman (`internal/cli/run/misestorecutover.go`), and
  creating `paths.GlobalMise()` only when `mise_store` is unset (`internal/storage/ensure.go`).

| State | Sole writer | Write trigger & atomicity |
| :--- | :--- | :--- |
| User config `mise_store` | User (`yolo config set\|unset --user mise_store` or `~/.config/yolo-jail/config.toml`) | Explicit user action |
| Host mount-identity pin (`~/.local/share/yolo-jail/mise-store-identity.json`, `paths.MiseStoreIdentityPath`) | Host store resolver (`storage.ResolveMiseStore`) | First host launch against an unpinned existing external store; atomic temp-file + rename. Read-only for `yolo check`, `yolo config check`, `yolo stores`, and `yolo prune`. |
| Store identity marker (`<store>/.yolo-mise-store`) | Host store resolver (`storage.ResolveMiseStore`) | Created on initial enrollment if absent (regular file, `0644`, random token); adopted if already present (e.g., from a manual copy of an existing store). |
| `.yolo-use` records and `miseuse.SinceName` | Host launch (`markMiseUseRecording`) and in-jail entrypoint (`$MISE_DATA_DIR`) | Every launch / tool use, targeting the selected store only. |

### Initialization ordering and consumer fan-out

`storage.EnsureGlobalStorage` does not create `paths.GlobalMise()` unconditionally before config
loads. Initialization runs in order:

1. `EnsureGlobalStorage` creates the config-independent state directories (`GlobalStorage`,
   `GlobalHome`, `GlobalCache`, `ContainerDir`, `AgentsDir`, `BuildDir`, `CapturesDir`) and runs
   `HostMiseDir` legacy handling untouched.
2. `storage.ResolveMiseStore` reads user-scope `mise_store`.
3. Only when `mise_store` is **unset** (and `EnsureDefault` is set) does yolo create
   `paths.GlobalMise()` (`storage.EnsureDefaultMiseStore`). When `mise_store` is **set**, yolo
   never creates `GlobalMise()` and never creates a missing external target directory.

Every host-side consumer receives the resolved canonical path:

- **Launch mount & metadata (`internal/cli/run/run.go`):** Feeds `assembleInput.miseStore`,
  `persistenceSources.miseSource`, `hostcas.Facts.JailMiseHost`, and
  `markMiseUseRecording(miseStore)`.
- **Preflight (`internal/cli/check/check.go`):** Reports the selected store path, its
  mount-identity status (pinned/unpinned/mismatched), and any active-jail cutover mismatch;
  never creates `GlobalMise()` when `mise_store` is set.
- **Inventory (`internal/cli/stores/inventory.go`, `stores.go`):** Passes the resolved path to
  `hostcas.Facts.JailMiseHost`. When `mise_store` is external:
  - Emits an explicit selected-store row naming the external path with
    `PruneUnusedMiseVersions` as its reclaimer, accounted on its own filesystem (never summed
    into `GlobalStorage` bytes, matching separate-filesystem accounting for `cache_relocations`).
  - If the former default `GlobalMise()` directory still exists on disk under `GlobalStorage`,
    keeps it visible in physical-size accounting (`stateStores` and `DiskUsageReport`) but labels
    it **inactive legacy data** with `Reclaimer: none()` and `Verdict: VerdictHuman` — never
    attributing `PruneUnusedMiseVersions` to it and never double-counting active bytes.
- **Maintenance (`internal/cli/commands.go`, `internal/cli/run/housekeeping.go`, `internal/prune/prunecmd.go`):**
  Injects the resolved path into `Options.MiseStore` and `housekeeping.go`'s
  `FindUnusedMiseVersions`. Version pruning acts on the **selected** store only; inactive bytes
  in `GlobalMise()` are untouched unless the user explicitly returns to the default by unsetting
  `mise_store`.
- **Global hardlink dedup ([STR-D6](#STR-D6), `internal/prune/prune.go`, `prunecmd.go`):** When
  `mise_store` is unset, `WalkGlobalDedupable` scans `globalStorage/{cache,mise,home}`. When an
  external `mise_store` is active, `WalkGlobalDedupable` scans only `cache` and `home` —
  excluding both the external store (avoiding cross-device `EXDEV` failures and misleading
  dry-run estimates) and the inactive legacy `GlobalMise()`. `yolo prune --dedup-global` prints
  a dim note explaining that the external mise store is excluded from hardlink dedup and
  reclaimed by version pruning instead.
- **Download cache:** `PurgeCacheByAge`'s `mise` entry (`GlobalCache()/mise`) is completely
  unaffected by `mise_store`.

---

## Config, cutover, and live-jail safety

### User-scope configuration (`STR-D1`)

`mise_store` is a dedicated scalar string key in user-scope TOML
(`~/.config/yolo-jail/config.toml`; legacy JSONC is read while JSONC remains supported):

```toml
# ~/.config/yolo-jail/config.toml — user scope ONLY
mise_store = "/mnt/nvme2/yolo-mise"
```

Users manage it via `yolo config set --user mise_store /mnt/nvme2/yolo-mise` and return to the
default via `yolo config unset --user mise_store`.

`config.LoadMiseStore` reads `paths.UserConfigPath()` directly with a strict parse — an
unreadable or malformed user config is a hard error, never a silent fallback to `GlobalMise()`
— matching `config.LoadCacheRelocations`'s trust boundary. Setting `mise_store` in workspace,
workspace-local, per-workspace, pack, or assembled config is refused during validation, naming
the offending file and `yolo config set --user mise_store <path>`.

### Manual transfer and live-jail cutover refusal (`STR-D5`)

Changing `mise_store` selects a store; it never moves, copies, merges, or adopts existing data.
Moving an existing store is an explicit human procedure: stop all running jails, copy and verify
the tree (preserving hard links, ownership, `.yolo-use`, and any `.yolo-mise-store`), update
`mise_store` (or unset it to return to `GlobalMise()`), verify a fresh jail, and delete the old
tree as a separate step.

To prevent split-brain where running jails keep writing the old store while new launches write
the new one (`internal/cli/run/misestorecutover.go`):

- **Fresh host launch refuses on live mismatch.** `CheckLiveMiseStoreCutover` queries Podman
  for running `yolo-*` containers and inspects each container's `/mise` bind mount source
  (canonicalized). Sealed build jails mounting their own private `<ws>/.yolo/build-mise` are
  excluded from the check. If any other live container mounts a `/mise` source that differs from
  the newly resolved canonical `mise_store` (including switching between an external store and
  the unset default `GlobalMise()`), the launch refuses — naming the running container(s), their
  active `/mise` path, the configured target path, and the next step (stop those jails, complete
  any manual transfer, then relaunch).
- **Fail closed on runtime query failure.** Consistent with yolo's reaper invariant, if Podman
  cannot be queried to check running containers while an explicit `mise_store` is active (or
  while a host identity pin exists), the fresh launch refuses naming the runtime error and next
  step rather than assuming zero jails are running.
- **`yolo attach` never switches mounts.** Attaching to an already-running container attaches to
  its existing `/mise` mount as-is. If the running container's `/mise` source differs from the
  currently configured `mise_store`, attach emits a visible disclosure warning naming both paths
  and telling the user to stop and relaunch the workspace to pick up the new store.
- **Inspection verbs stay runnable.** `yolo check` reports a live mismatch as a finding with the
  same stop/relaunch next step; `yolo stores` and `yolo prune` remain runnable so the user can
  inspect storage before stopping jails.

---

## Path safety, symlinks, and mount-identity verification

### Input validation, boundaries, and symlinks (`STR-D1`, `STR-D3`)

Every explicit `mise_store` value is validated by `config.ValidateMiseStoreValue` before any
mount or write. No validation failure falls back to `GlobalMise()`.

| Condition | Behavior & next step |
| :--- | :--- |
| Unset / absent | Uses the setup's default (`paths.GlobalMise()` on Linux Podman). |
| Empty string, whitespace-only, or non-string | Refused; never treated as unset. Names `mise_store` and `yolo config unset --user mise_store` to use the default. |
| Leading `~` / `~/...` | Expanded via `config.expandUser`, then cleaned. `~user` is not expanded and fails the absolute-path check. |
| Relative path | Refused; requires an absolute path. |
| Contains `:` | Refused; Linux Podman parses `:` as a `-v src:dst:options` separator. |
| Contains spaces | Allowed; passed as a single argv element without shell splitting. |
| Symlinks in configured root ([STR-D3](#STR-D3)) | Resolved once via `filepath.EvalSymlinks` to one canonical real directory, which every consumer receives. Dangling links, symlink loops, missing paths, and non-directories (regular file, socket, FIFO) are refused before provisioning or launching. |
| Credential & yolo boundaries | Runs `paths.WritableSourceScopeBreach` and workspace-overlap checks (`config.rwMountRefusal`) on the **resolved** canonical path: refuses `$HOME`, any ancestor of `$HOME`, `~/.config/yolo-jail`, `~/.local/share/yolo-jail`, anything inside either yolo directory, and either-direction overlap with the workspace. Explicitly setting `mise_store` to `GlobalMise()` is refused under this same rule with the next step `yolo config unset --user mise_store` ([STR-D1](#STR-D1)). |
| Host's own mise data (`HostMiseDir`) | Explicitly refused if the resolved canonical path equals, lies inside, or contains the resolved `storage.HostMiseDir()` (`~/.local/share/mise`), structurally enforcing that a jail never mounts or mutates the host's own mise store. |
| Symlinks inside the store | Agent-created links inside the store remain untrusted: per-file version pruning walks beneath `os.Root`, and no maintenance consumer follows symlinks inside the store root. |

### Proving the external filesystem is mounted (`STR-D2`)

Comparing `stat(target).Dev != stat(GlobalMise()).Dev` is **not** proof that an external drive
is mounted. If `$HOME` sits on filesystem `H` and an absent removable drive's mountpoint sits on
the root filesystem `R` while the intended volume is `D`, `R != H` falsely accepts the offline
mountpoint and fills `R`. A missing nested mount under any other filesystem fails the same way.

Furthermore, [`../design/storage-tiers.md` Appendix B](../design/storage-tiers.md#appendix-b-which-identity-a-non-root-launcher-can-read-on-linux)
measured on Linux 7.2 (btrfs on LUKS) that `FS_IOC_GETFSUUID` fails with `ENOTTY` on btrfs,
`stat` device numbers on btrfs name subvolumes rather than the mountinfo filesystem, and ZFS
datasets, mergerfs pools, NFS, and SMB have no block UUID at all — whereas `/proc/self/mountinfo`
(matched by `statx` mount ID) is readable unprivileged and works across every Linux filesystem
type.

Mount-identity verification therefore uses two layers (`internal/storage/misestore.go`,
`misestore_linux.go`):

1. **Pre-existing target directory (no auto-creation).** The user creates the target directory
   once on the mounted volume (e.g. `mkdir -p /mnt/hdd/yolo-mise`). Yolo never `mkdir`s a
   missing `mise_store` target, so an unmounted drive whose subdirectory does not exist on the
   underlying mountpoint refuses immediately.
2. **Host-side mountinfo pin + store marker.**
   - **Enrollment (first host launch against an unpinned existing target):** Open the canonical
     directory (triggering any systemd `autofs` automount), query its `statx` mount ID, look up
     `(mount_point, fs_type)` in `/proc/self/mountinfo`, read or create
     `<store>/.yolo-mise-store` (regular file opened with `O_NOFOLLOW` beneath the resolved
     root; if already present from a manual copy, adopt its `store_id`), and atomically write
     `{canonical_path, mount_point, fs_type, store_id}` to
     `~/.local/share/yolo-jail/mise-store-identity.json`.
   - **Verification (every subsequent host invocation — launch, `yolo check`, `yolo stores`, `yolo prune`):**
     Open the canonical directory, verify that `/proc/self/mountinfo`'s `(mount_point, fs_type)`
     matches the pinned entry for `canonical_path`, and verify that `<store>/.yolo-mise-store`
     (opened `O_NOFOLLOW`, regular file) matches the pinned `store_id`.
   - **Failure path:** Any mismatch (unmounted volume, different filesystem type,
     missing/tampered `.yolo-mise-store`, or unreadable `/proc/self/mountinfo`) refuses the
     operation before mounting or pruning. The refusal names the recorded vs. observed
     `(mount_point, fs_type)` and marker state, and gives the next step: mount the expected
     volume, or — if the drive was intentionally replaced/reformatted — remove
     `~/.local/share/yolo-jail/mise-store-identity.json` (or update `mise_store`) and re-verify
     with `yolo check`.
   - **Before first launch (unpinned existing target):** `yolo check`, `yolo stores`, and
     `yolo prune` accept a valid existing unpinned directory and note that its mount identity
     will be pinned on the first host launch (never writing the pin themselves).
   - **Switching paths:** Changing `mise_store` to a new canonical path does not match the old
     path's pin; once no live container holds the old store, the first host launch against the
     new path pins the new `(canonical_path, mount_point, fs_type, store_id)`.

> [!WARNING]
> Because `/mise` is mounted read-write in the jail, an agent inside a jail can delete or alter
> `/mise/.yolo-mise-store`. That is strictly a fail-closed availability impact, never a silent
> redirect: the next host invocation detects the missing or mismatched marker and refuses, while
> the host-side `/proc/self/mountinfo` `(mount_point, fs_type)` check remains outside the jail's
> reach.

---

## Why it's this way

<a id="decision-ledger"></a>

### Decision ledger

All six rulings below ([`STR-D1`](#STR-D1)–[`STR-D6`](#STR-D6), settling [`OQ-STR1`](#OQ-STR1)–[`OQ-STR6`](#OQ-STR6)) are designer decisions
from 2026-12-02, reversible by the owner, and built on 2026-12-03.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="STR-D1"></a><a id="OQ-STR1"></a>**STR-D1 ([OQ-STR1](#OQ-STR1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — dedicated user-scope scalar key `mise_store`** in `~/.config/yolo-jail/config.toml` (managed via `yolo config set\|unset --user mise_store`, refused in workspace/pack/assembled config). Explicitly setting `mise_store` to `GlobalMise()` is **refused** under `paths.WritableSourceScopeBreach` with next step `yolo config unset --user mise_store`, keeping one uniform security boundary with no state-dir carve-out. Rejected alternative: **B** (extend `cache_relocations` — conflates whole-store lifecycle, `.yolo-use` records, and version pruning with per-subdir cache mounts while [OQ-CR1](cache-relocation.md#OQ-CR1) remains settled separately). | 2026-12-02 | [Scope and boundary](#scope-and-boundary), [User-scope configuration](#user-scope-configuration-str-d1), [Input validation](#input-validation-boundaries-and-symlinks-str-d1-str-d3) | 2026-12-03 |
| <a id="STR-D2"></a><a id="OQ-STR2"></a>**STR-D2 ([OQ-STR2](#OQ-STR2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — verify expected mounted filesystem identity via `/proc/self/mountinfo` (`statx` mount ID → `(mount_point, fs_type)`) plus a `<store>/.yolo-mise-store` marker**, requiring the target directory to already exist (never auto-`mkdir`'d) and pinning its identity atomically in `~/.local/share/yolo-jail/mise-store-identity.json` on first host launch. Works unprivileged on btrfs, ext4, XFS, ZFS, mergerfs, NFS, and SMB without owner-typed UUIDs, and defeats the separate-`/home` (`H`/`R`/`D`) counterexample. Rejected alternatives: **A** (`stat` device difference against `GlobalMise()` — falsely accepts an offline mountpoint on `R` when `$HOME` is on `H`); **C** (directory-exists only — silently writes onto an unmounted local mountpoint). | 2026-12-02 | [Pure vs. effectful split](#pure-vs-effectful-split-and-one-writer-rules), [Proving the external filesystem is mounted](#proving-the-external-filesystem-is-mounted-str-d2) | 2026-12-03 |
| <a id="STR-D3"></a><a id="OQ-STR3"></a>**STR-D3 ([OQ-STR3](#OQ-STR3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — resolve the configured `mise_store` path once via `filepath.EvalSymlinks` to one canonical real directory**, validate boundaries on the resolved path, and pass that canonical path to every consumer; refuse unresolved/dangling symlinks and non-directories. Preserves `os.Root` and no-symlink-follow protections inside the store. Rejected alternatives: **B** (refuse any symlink component — needlessly breaks user convenience links like `/data/yolo-mise`); **C** (pass raw spelling and let each consumer follow it — breaks symlink-refusing walks and causes consumer drift). | 2026-12-02 | [One selected store, everywhere](#one-selected-store-everywhere), [Input validation](#input-validation-boundaries-and-symlinks-str-d1-str-d3) | 2026-12-03 |
| <a id="STR-D4"></a><a id="OQ-STR4"></a>**STR-D4 ([OQ-STR4](#OQ-STR4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — support ordinary Linux rootless Podman (`podman-self` when rootless) only in the initial delivery; refuse explicit `mise_store` on every other ordinary host setup** (Linux rootful Podman, macOS Podman Machine, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`, `yolo host`), naming the setup and next step. Nested jails (`/mise`) and sealed builds (private `/mise`) take precedence and are never refused. Rejected alternatives: **B** (also support rootful Linux Podman immediately — introduces host-root-owned files in a user-selected directory before rootful ownership policy is settled); **C** (warn and ignore — silently sends tool installs to the default store on unsupported setups). | 2026-12-02 | [Scope and boundary](#scope-and-boundary), [Precedence and setup eligibility](#precedence-and-setup-eligibility) | 2026-12-03 |
| <a id="STR-D5"></a><a id="OQ-STR5"></a>**STR-D5 ([OQ-STR5](#OQ-STR5))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — refuse a fresh host launch when any running `yolo-*` container holds a different `/mise` mount source** (or when Podman cannot be queried to check running containers, fail-closed), naming the containers, paths, and stop/relaunch next step. `yolo attach` keeps the container's live `/mise` mount and emits a disclosure warning on mismatch. Rejected alternative: **B** (documentation-only cutover rule — permits silent split-brain writes across two shared stores simultaneously). | 2026-12-02 | [Manual transfer and live-jail cutover refusal](#manual-transfer-and-live-jail-cutover-refusal-str-d5) | 2026-12-03 |
| <a id="STR-D6"></a><a id="OQ-STR6"></a>**STR-D6 ([OQ-STR6](#OQ-STR6))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — exclude an externally selected `mise_store` (and an inactive legacy `GlobalMise()`) from `yolo prune --dedup-global`**, keeping `PruneUnusedMiseVersions` as the external store's sole yolo reclaimer and printing a dim note in `--dedup-global` output. Rejected alternative: **A** (same-filesystem dedup inclusion — requires adding per-device candidate partitioning to `HardlinkDuplicateFiles` first; optional optimization deferred until needed). | 2026-12-02 | [Initialization ordering and consumer fan-out](#initialization-ordering-and-consumer-fan-out) | 2026-12-03 |
