---
title: "Implementation plan: select one shared jail tool store (mise_store)"
status: accepted
stage: BUILT
next: "Run integration/misestore_test.go on a real Linux rootless-Podman host (or CI), then retire this plan when docs/design/shared-tool-store-relocation.md graduates."
depends-on:
  - ../design/shared-tool-store-relocation.md
tags: [plan, storage, mise]
summary: "Built implementation plan for user-scope mise_store selection on Linux rootless Podman (STR-D1–STR-D6)."
---

# Implementation plan: select one shared jail tool store (`mise_store`)

**Status:** BUILT, 2026-12-03 — Tasks 1–6 implemented.
**Design:** [`../design/shared-tool-store-relocation.md`](../design/shared-tool-store-relocation.md) (`DECIDED`, `accepted`; [STR-D1](../design/shared-tool-store-relocation.md#STR-D1)–[STR-D6](../design/shared-tool-store-relocation.md#STR-D6) are designer decisions from 2026-12-02, reversible by the owner).
**Precedence:** The design wins on behavior; the tree wins on source facts; this plan is advice and the first thing to be wrong. Stop and report if a call site or invariant disagrees with the tree, or if a change needs a file outside the map.

## Settled decisions (do not reopen)

All six rulings in [`../design/shared-tool-store-relocation.md#7-decision-ledger`](../design/shared-tool-store-relocation.md#7-decision-ledger) are designer decisions (2026-12-02, reversible by the owner):

- **[STR-D1](../design/shared-tool-store-relocation.md#STR-D1):** Dedicated user-scope scalar key `mise_store` in `~/.config/yolo-jail/config.toml` (managed via `yolo config set|unset --user mise_store`, refused in workspace/workspace-local/per-workspace/pack/assembled scopes). Explicitly setting `mise_store` to `GlobalMise()` is refused under `paths.WritableSourceScopeBreach` with next step `yolo config unset --user mise_store`.
- **[STR-D2](../design/shared-tool-store-relocation.md#STR-D2):** Pre-existing target directory (never auto-`mkdir`'d) verified by `/proc/self/mountinfo` (`statx` mount ID → `(mount_point, fs_type)`) plus a `<store>/.yolo-mise-store` regular-file marker (`O_NOFOLLOW`), pinned atomically on first host launch in `~/.local/share/yolo-jail/mise-store-identity.json`. Read-only for `yolo check`, `yolo config check`, `yolo stores`, and `yolo prune`.
- **[STR-D3](../design/shared-tool-store-relocation.md#STR-D3):** Resolve the configured `mise_store` once via `filepath.EvalSymlinks` to one canonical real directory; validate boundaries on the resolved path and pass that canonical path to every consumer. Refuse dangling links, symlink loops, missing paths, and non-directories.
- **[STR-D4](../design/shared-tool-store-relocation.md#STR-D4):** Support explicit `mise_store` on ordinary **Linux rootless Podman** (`podman-self` when `podman info` reports rootless) only. Refuse explicit `mise_store` on Linux rootful Podman, macOS Podman Machine, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`, and `yolo host`, naming the setup and next step. Nested jails (`/mise`) and sealed builds (private per-workspace `/mise`) take precedence and are never refused.
- **[STR-D5](../design/shared-tool-store-relocation.md#STR-D5):** Refuse a fresh host launch when any running `yolo-*` container mounts a different `/mise` source (or fail closed when Podman cannot be queried while an explicit `mise_store` or host identity pin is active). `yolo attach` keeps the running container's `/mise` mount and emits a disclosure warning on mismatch.
- **[STR-D6](../design/shared-tool-store-relocation.md#STR-D6):** Exclude an externally selected `mise_store` (and an inactive legacy `GlobalMise()`) from `yolo prune --dedup-global`, printing a dim note explaining that version pruning reclaims the external store instead.

## Map

| Path | Change |
| :--- | :--- |
| `internal/paths/paths.go` | Keep `GlobalMise()` authoritative; add `MiseStoreIdentityPath()` returning `filepath.Join(GlobalStorage(), "mise-store-identity.json")`. |
| `internal/config/misestore.go` (new) | Direct user-scope loader `LoadMiseStore` (reading `paths.UserConfigPath()` with `strict=true`, inert when `inJail()`), plus pure validation helpers (`expandUser`, absolute path, non-empty string, `:` rejection, `EvalSymlinks`, `paths.WritableSourceScopeBreach`, workspace-overlap via `rwMountRefusal`, and disjointness from resolved `HostMiseDir`). |
| `internal/config/misestore_test.go` (new) | Unit tests for `LoadMiseStore` and pure validation rules, including workspace-scope refusal, tilde/spaces/colon/non-string/empty, symlinks, credential/yolo boundaries (including explicit `GlobalMise()`), `HostMiseDir` overlap, workspace overlap, and nested-jail short circuit. |
| `internal/config/config.go`, `workspacescope.go`, `workspacescopefacts.go`, `schema.go`, `validate.go`, `inherit.go` | Register `mise_store` as a top-level user-scope-only scalar string key; refuse it in workspace/pack/assembled scopes; strip it in `inherit.go` (Neither — host path absent in container); validate shape/scope in `validate.go` without stat'ing host paths when `inJail()`. |
| `internal/changetiming/changetiming.go` | Add `"mise_store": AtNextRestart` to `schemaRows` (pinned by `TestEveryConfigKeyHasAnExplicitTimingRow`). |
| `internal/render/configkeys.go` | Add `"mise_store"` (`KeyNotApplicable` for `yolo host`, noting `STR-D4` refusal on `yolo host`). |
| `internal/setupcensus/configkeys.go` | Add `"mise_store"` entry with per-setup cells (Linux Podman honored when rootless; macOS Podman, Apple Container, and macos-user refused). |
| `internal/storage/ensure.go` | Remove `paths.GlobalMise()` from `EnsureGlobalStorage`'s unconditional `MkdirAll` list; add `EnsureDefaultMiseStore()` called only when `mise_store` is unset. Keep `HostMiseDir()` and `MigrateStorageLayout` untouched. |
| `internal/storage/misestore.go`, `misestore_linux.go`, `misestore_other.go` (new) | Host-side store resolver (`ResolveMiseStore`) separating pure checks from effectful shell: open target dir (triggering `autofs`), query `unix.Statx` mount ID + `/proc/self/mountinfo` `(mount_point, fs_type)`, read/adopt/create `<store>/.yolo-mise-store` (`O_NOFOLLOW`, regular file), read/atomically write `MiseStoreIdentityPath()` (write only on host launch enrollment; read-only mode for `check`/`stores`/`prune`), and inject fakeable proc/statx seams for tests. |
| `internal/storage/misestore_test.go` (new) | Unit tests for enrollment, verification, unpinned read-only mode, `H`/`R`/`D` separate-`/home` counterexample, missing/tampered `.yolo-mise-store`, unreadable mountinfo, path-switching, and non-creation of `GlobalMise()` on configured-path failure. |
| `internal/cli/run/misestorecutover.go` (new) | `STR-D4` setup-eligibility gate (Linux rootless Podman only; nested `/mise` and sealed private `/mise` precedence) and `STR-D5` live-container `/mise` mount-source check (via `prune.LiveYoloContainers` + `podman inspect --format {{json .Mounts}}`, fail-closed on query error) for fresh launch and attach disclosure warning. |
| `internal/cli/run/run.go`, `storagehelpers.go`, `hostcasalias.go`, `housekeeping.go`, `miseuserecording.go` | Resolve the single canonical `miseStore` once per launch; pass it to `assembleInput.miseStore`, `persistenceSources.miseSource`, `hostcas.Facts.JailMiseHost`, `markMiseUseRecording(miseStore)`, and `housekeeping.go`'s `FindUnusedMiseVersions`; enforce `STR-D4` and `STR-D5` before container start and emit the attach mismatch warning in `attachExisting`. |
| `internal/cli/hostrun.go` | Refuse explicit `mise_store` on `yolo host` (`STR-D4`), naming the setup and `yolo config unset --user mise_store`. |
| `internal/cli/check/check.go` | Resolve `mise_store` in read-only mode (never writing the identity pin, never creating `GlobalMise()` when set); report selected store path, mount-identity status (pinned/unpinned/mismatched), and live-container cutover mismatch. |
| `internal/cli/commands.go`, `internal/cli/stores/stores.go`, `internal/cli/stores/inventory.go` | Wire resolved `MiseStore` (and external flag) into `storesOptions` and `pruneOptions`; pass resolved path into `hostcas.Facts.JailMiseHost`; emit an explicit external selected-store row with `PruneUnusedMiseVersions` and separate-filesystem accounting; label any remaining `GlobalMise()` under `GlobalStorage` as inactive legacy data (`Reclaimer: none()`, `Verdict: VerdictHuman`) without double-counting active bytes. |
| `internal/prune/prunecmd.go`, `internal/prune/prune.go`, `internal/prune/report.go` | Pass resolved `MiseStore` via `Options.MiseStore` (plus `MiseStoreExternal` flag); exclude both external `mise_store` and inactive `GlobalMise()` from `WalkGlobalDedupable` when external (`STR-D6`) and print the dim note in `--dedup-global`; keep `DiskUsageReport` physical totals honest and `cachepurge.go` (`GlobalCache()/mise`) untouched. |
| `internal/cli/config_ref.txt`, `internal/cli/run/misestoreprose_test.go`, `docs/reference/storage-and-config.md`, `userguide/guides/storage.md`, `userguide/reference/settings-per-setup.md` | Document `mise_store`, default, user-scope-only rule, Linux rootless Podman scope, mount-identity pinning, manual migration, and failure next steps; keep `misestoreprose_test.go` and `setupcensus` prose pins green. |
| `integration/misestore_test.go` (new) | Linux rootless-Podman integration test using isolated HOME/user-config helpers from `integration/harness_test.go` and `packs_test.go`. |

## Reuse

- **`internal/config/relocations.go` (`LoadCacheRelocations`, lines 66–92):** Exact precedent for reading `paths.UserConfigPath()` directly with `loadUserScopeConfig(path, path, true, warn)`, short-circuiting when `inJail()`, expanding `~` via `expandUser` (`internal/config/envsources.go:317`), and rejecting `:` (`relocations.go:147`). Do not inherit `LoadCacheRelocations`'s warn-and-skip behavior: `mise_store` fails closed on malformed or invalid values.
- **`internal/paths/workspacescope.go` (`WritableSourceScopeBreach`) and `internal/config/mounts.go` (`rwMountRefusal`, line 428):** Existing boundary predicates for `$HOME`, `~/.config/yolo-jail`, `~/.local/share/yolo-jail`, and workspace overlap. Run them on the `EvalSymlinks`-resolved canonical path.
- **`internal/ctxinject/ctxinject_linux.go:285` (`unix.Statx`) and `internal/ioprio/disk.go:157` / `internal/resourcegroups/resolve.go` (`parseMountinfoLine` and octal unescaping):** Existing patterns for Linux `statx` and `/proc/self/mountinfo` parsing with `\040` space unescaping.
- **`internal/prune/probes.go:755` (`LiveYoloContainers`) and `internal/prune/probes_test.go:36` (`podman inspect --format {{json .Mounts}}`):** Existing tri-state live-container enumeration (`runtime.LiveSet{Known: false}` on error) and mount-inspection JSON shape.
- **`internal/cli/run/hostcasalias.go:62` (`o.hostCASOwnership(rt)`):** Existing rootless-vs-rootful decision derived from the launch's single `podman info` probe — reuse it for `STR-D4`'s rootless-Podman check instead of running a second `podman info`.
- **`internal/prune/miseversions.go` (`FindUnusedMiseVersions`, `PruneUnusedMiseVersionsGuarded`) and `internal/miseuse/miseuse.go` (`ReadAll`):** Already take the store root as an explicit parameter; thread the single resolved path through every caller.
- **`internal/cli/commands.go:485-520` (`pruneOptions`, `storesOptions`):** Existing front-door wiring where `internal/cli` reads user config and passes plain data into `internal/prune` and `internal/cli/stores` (neither package imports `internal/config` directly — preserve that package boundary).

## Traps

- **Early `GlobalMise()` creation:** `storage.EnsureGlobalStorage` (`internal/storage/ensure.go:49`) currently creates `paths.GlobalMise()` before config loads. Leaving it there creates an empty default directory even when `mise_store` is set or fails validation. Move `GlobalMise()` creation to `EnsureDefaultMiseStore()` after selection confirms `mise_store` is unset, and update any `internal/storage/*_test.go` test that asserts `EnsureGlobalStorage` creates `GlobalMise()`.
- **Config-key census pins:** Adding a top-level key touches multiple cross-package tests: `TestEveryConfigKeyHasAnExplicitTimingRow` (`internal/changetiming`), `internal/config/workspacescope_test.go`, `internal/config/schema_test.go`, `internal/config/inherit_test.go`, `internal/render` host-key tests, `internal/setupcensus` tests, `internal/cli/configrefcoverage_test.go`, and `internal/cli/run/misestoreprose_test.go`. Wire all registries in Task 1 so unit tests stay green throughout.
- **Separate-`/home` (`H`/`R`/`D`) false acceptance:** Never use `stat(target).Dev != stat(GlobalMise()).Dev` to check whether an external volume is mounted. Always verify `(mount_point, fs_type)` from `/proc/self/mountinfo` (matched by `statx` mount ID) plus `<store>/.yolo-mise-store`.
- **Symlinks inside the store vs. at the root:** `EvalSymlinks` resolves the configured root once (`STR-D3`); inside the store, keep `os.Root` and `O_NOFOLLOW` so agent-created symlinks inside `/mise` are never followed by host maintenance or `.yolo-mise-store` reads.
- **`GlobalCache()/mise` vs. `GlobalMise()`:** `internal/prune/cachepurge.go` (`PurgeCacheByAge`) operates on `GlobalCache()/mise` (the download cache), not `GlobalMise()`. Do not reroute cache purge to `mise_store`.
- **`HostMiseDir` vs. `GlobalMise()`:** `storage.MigrateStorageLayout` (`internal/storage/ensure.go:223`) heals dangling links in `HostMiseDir()` (`~/.local/share/mise`). Never point it at `mise_store`, and refuse any `mise_store` overlapping resolved `HostMiseDir()`.
- **Cross-device dedup estimates:** `HardlinkDuplicateFiles` does not partition dry-run candidates by device. Excluding both external `mise_store` and inactive `GlobalMise()` in `WalkGlobalDedupable` (`STR-D6`) keeps both dry-run and apply truthful.
- **Darwin `t.TempDir()` symlink trap:** On macOS `/var` → `/private/var`; use `EvalSymlinks(t.TempDir())` in unit tests that assert canonical paths.
- **Nested-jail verification blindness:** A nested jail runs with `--userns=host` and `--net=host`, so it cannot verify rootless-only ownership or physical removable-drive hot-unplug behavior. Keep automated claims bounded to what Linux unit tests and isolated rootless-Podman integration actually witness.

## Build tasks

### Task 1 — User-scope config key, validation, and key registries (`STR-D1`, `STR-D3`)

- **Tests first:** Add `internal/config/misestore_test.go` covering: unset default; valid explicit path; leading `~` expansion; path with spaces; workspace/workspace-local/per-workspace/pack/assembled scope refusal; empty/whitespace/non-string refusal; relative path refusal; `:` refusal; symlink canonicalization (`EvalSymlinks`) and dangling/loop/missing/non-directory refusal; `paths.WritableSourceScopeBreach` refusal (including explicit `GlobalMise()` naming `yolo config unset --user mise_store`); workspace-overlap refusal; `HostMiseDir()` overlap refusal; strict parse error on malformed user config; and `inJail()` short circuit.
- **Change:** Implement `internal/config/misestore.go`, register `mise_store` in `config.go`, `workspacescope.go`, `workspacescopefacts.go`, `schema.go`, `validate.go`, `inherit.go`, `internal/changetiming/changetiming.go`, `internal/render/configkeys.go`, and `internal/setupcensus/configkeys.go`.
- **Verify:** `go test -timeout 120s ./internal/config ./internal/changetiming ./internal/render ./internal/setupcensus`

### Task 2 — Mount-identity verification, pinning, and deferred default init (`STR-D2`)

- **Tests first:** Add `internal/storage/misestore_test.go` covering: `H`/`R`/`D` separate-`/home` counterexample (absent mountpoint on `R` rejected even when `R != H`); first-launch enrollment creating `.yolo-mise-store` (or adopting an existing one from a manual copy) and atomically writing `mise-store-identity.json`; subsequent-launch match and mismatch refusals (changed `mount_point`, changed `fs_type`, missing or tampered `.yolo-mise-store`, symlinked `.yolo-mise-store` rejected via `O_NOFOLLOW`, unreadable `/proc/self/mountinfo`); read-only mode accepting an existing unpinned target without writing the pin; switching `mise_store` to a new canonical path; and verifying `EnsureGlobalStorage` + configured-path failure never creates `GlobalMise()`.
- **Change:** Add `MiseStoreIdentityPath()` in `internal/paths/paths.go`; remove `paths.GlobalMise()` from `EnsureGlobalStorage` and add `EnsureDefaultMiseStore()` in `internal/storage/ensure.go`; implement `internal/storage/misestore.go`, `misestore_linux.go`, and `misestore_other.go` with injectable `statx`/mountinfo seams.
- **Verify:** `go test -timeout 120s ./internal/paths ./internal/storage`

### Task 3 — Launch wiring, setup eligibility, and live-jail cutover (`STR-D4`, `STR-D5`)

- **Tests first:** Add caller-level tests in `internal/cli/run/` (and `internal/cli/` for `yolo host`) covering: Linux rootless Podman launching with resolved canonical `mise_store` (including spaces in path) without creating `GlobalMise()`; `miseStore`, `persistenceSources.miseSource`, `hostcas.Facts.JailMiseHost`, `markMiseUseRecording`, and `housekeeping.go` all receiving the same canonical path; nested launch keeping `/mise` and sealed build keeping private `/mise` even when `mise_store` is set; refusal on rootful Linux Podman, macOS Podman, Apple Container, `seatbelt-self`, `seatbelt-yolo-account`, and `yolo host`; fresh-launch refusal when a running `yolo-*` container mounts a different `/mise` source (both default → external and external → default) and fail-closed refusal when Podman cannot be queried; and `attachExisting` preserving the running container's `/mise` mount while emitting the mismatch disclosure warning.
- **Change:** Implement `internal/cli/run/misestorecutover.go`; wire `ResolveMiseStore` into `run.go`, `storagehelpers.go`, `hostcasalias.go`, `housekeeping.go`, `miseuserecording.go`, and `internal/cli/hostrun.go`.
- **Verify:** `go test -timeout 180s ./internal/cli/run -run 'MiseStore|HostCAS|Housekeeping|Seal|Attach'` and `go test -timeout 120s ./internal/cli -run 'Host'`

### Task 4 — Preflight, inventory, and prune consumers (`STR-D6`)

- **Tests first:** Add consumer regressions in `internal/cli/check/`, `internal/cli/stores/`, `internal/cli/`, and `internal/prune/`:
  - `yolo check`: reports selected store path, pinned/unpinned/mismatched mount-identity status, and live cutover mismatch; never writes the pin or creates `GlobalMise()` when `mise_store` is set.
  - `yolo stores`: passes resolved `MiseStore` to `hostcas.Facts.JailMiseHost`; emits explicit external selected-store row with `PruneUnusedMiseVersions` and separate-filesystem accounting; labels a leftover `GlobalMise()` child as inactive legacy data (`Reclaimer: none()`, `Verdict: VerdictHuman`) without double-counting active bytes.
  - `yolo prune`: version pruning (`FindUnusedMiseVersions` / `PruneUnusedMiseVersionsGuarded`) acts on the selected store only; seeded sentinels in an inactive `GlobalMise()` are untouched; `--dedup-global` excludes both external `mise_store` and inactive `GlobalMise()` and prints the dim note; `DiskUsageReport` still reports physical bytes in `GlobalStorage`; `PurgeCacheByAge` still purges `GlobalCache()/mise` unchanged.
- **Change:** Update `internal/cli/check/check.go`, `internal/cli/commands.go` (`pruneOptions`, `storesOptions`), `internal/cli/stores/stores.go`, `internal/cli/stores/inventory.go`, `internal/prune/prunecmd.go`, and `internal/prune/prune.go`.
- **Verify:** `go test -timeout 180s ./internal/cli/check ./internal/cli/stores ./internal/prune ./internal/cli -run 'Mise|Store|Prune|Dedup|Check'`

### Task 5 — Documentation and prose pins

- **Change:** Update `internal/cli/config_ref.txt`, `docs/reference/storage-and-config.md`, `userguide/guides/storage.md`, and `userguide/reference/settings-per-setup.md` with `mise_store`, its default, user-scope-only rule, Linux rootless Podman scope, mount-identity pinning, manual migration procedure, and failure next steps. Update `internal/cli/run/misestoreprose_test.go` if needed so all prose pins pass.
- **Verify:** `go test -timeout 120s ./internal/cli/run -run 'TestConfigRefAgreesWithTheMiseStoreScope|TestSettingsPerSetupAgreesWithTheMiseStoreScope'` and `go test -timeout 120s ./internal/cli -run 'TestConfigRef'` and `uvx vantage-check docs/`.

### Task 6 — Linux rootless-Podman integration test and landing verification

- **Tests:** Add `integration/misestore_test.go` using the isolated HOME/user-config helpers in `integration/harness_test.go` and `packs_test.go`: seed a CPU-only fixture in an explicit `mise_store` directory, verify a fresh jail reads the seed and writes to the target at `/mise`, verify `GlobalMise()` is neither created nor modified, and verify `yolo stores` and `yolo prune` target the selected store. No network service or interactive agent.
- **Verify:**
  - `just format`
  - `go test -count=1 -timeout 0 -run '^TestMiseStore' ./integration` (on a real Linux rootless-Podman host or CI; report `podman info --format '{{.Host.Security.Rootless}}'` with the claim)
  - Landing gate (once on the combined tree): `just check-ci`, targeted integration suite, and `just done`.

## Don't

- Do not read or modify the host's own mise installation (`HostMiseDir`, `~/.local/share/mise`).
- Do not auto-`mkdir` a missing `mise_store` target, and never fall back to `GlobalMise()` on any configured-path failure.
- Do not copy, merge, adopt, version-prune, or deduplicate the former default `GlobalMise()` when an external `mise_store` is active.
- Do not let workspace, workspace-local, per-workspace, pack, or assembled config choose a writable host store path.
- Do not let `yolo check`, `yolo config check`, `yolo stores`, or `yolo prune` write `~/.local/share/yolo-jail/mise-store-identity.json` or create `GlobalMise()` when `mise_store` is set.
- Do not claim Linux or nested-jail results as verification for macOS Podman Machine, Apple Container, `seatbelt-self`, `seatbelt-yolo-account`, rootful Podman, or physical removable-drive hot-unplug behavior.
