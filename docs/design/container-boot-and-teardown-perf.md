---
title: "Container boot parallelism, unchanged boot artifact caching, and Podman teardown latency"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Implement CBT-D1 and CBT-D2 in internal/entrypoint, internal/perf, and internal/cli/run; CBT-D13 in internal/entrypoint under its filed request; and CBT-D14 to CBT-D16 in internal/cli and internal/cli/run under theirs"
tags: [startup-perf, container-boot, entrypoint, caching, teardown, podman, keeper]
summary: "Consolidated design for container lifecycle performance: declarative parallel lanes for independent container.boot.* steps in yolo-entrypoint with honest per-step timing, single-load pack sharing plus convergent writes and fail-closed caching for unchanged boot artifacts (including generate_agent_launchers), and lower Podman jail teardown latency across keeper_teardown, yolo stop, and podman_teardown contention."
vantage:
  status-chip: true
---

# Container boot parallelism, unchanged boot artifact caching, and Podman teardown latency

**Status:** 2027-01-01. `CBT-D3` and `CBT-D4` (`17996420f`), and `CBT-D6`–`CBT-D8` (`0fbd15d3b`) built on trunk, and `CBT-D5` is in the tree at `05488d63c`; `CBT-D9` (`0a5199b1c`), and `CBT-D11` and `CBT-D12` (`71c2cc669`) are also built. `CBT-D10` is in the tree (`2e9a27b60`, digest key changed in `f06220b14`), but the digest description in [§2.10](#210-which-unchanged-boot-work-is-skipped-and-how-cbt-d10) does not match that change yet. `CBT-D1`, `CBT-D2`, and `CBT-D13`–`CBT-D16` are not built. Initial evidence verified against `5f3d601ee`; `CBT-D9`–`CBT-D12` against `05488d63c`; `CBT-D14`–`CBT-D16` against `2de46b656`.

> **In short.** Container startup and shutdown spend avoidable wall time running independent `yolo-entrypoint` boot steps in series, re-parsing the staged pack tree ten times per boot while deleting and rewriting unchanged scripts on persistent storage, and running redundant sequential Podman probes during keeper teardown. Running independent boot lanes concurrently behind a frozen environment spine, converging and caching unchanged boot artifacts fail-closed, and eliminating redundant Podman teardown round-trips cut both ends of the container lifecycle down to their real critical paths without weakening isolation, disclosures, or refusal guarantees.

**Why it matters.** Recent container lifecycle traces identified three overlapping bottlenecks: serialized `container.boot.*` steps inside `yolo-entrypoint`, `generate_agent_launchers` taking ~3.6s on warm starts despite unchanged inputs, and multi-second Podman teardown latency across `session.keeper_teardown`, `stop.keeper_teardown`, and `shutdown.window_a.podman_teardown`. Together they add several seconds to every container launch, attach, and quit.

**The shape.** Three coordinated slices across the container boundary: a declarative parallel boot-lane runner with explicit per-step durations (`internal/entrypoint`, `internal/perf`, `internal/cli/run`), per-boot pack/node-floor memoization with convergent writes and a fail-closed boot-artifact digest cache (`internal/entrypoint`), and probe-sharing plus overlapped process shutdown in the container keeper and `yolo stop` (`internal/cli/run`, `internal/cli`).

**Cost.** One small per-step buffering layer inside `internal/entrypoint/bootsteps.go`, one optional explicit-duration column read by `internal/cli/run/jailperf.go`, one fail-closed artifact digest record under persistent/runtime boot state, and a tightened 2-second hold-main stop grace. Zero `flake.nix`, image-layer, config-schema, or CLI-flag changes.

**Start at [§2](#2-design-decisions)** — the decisions (`CBT-D1`–`CBT-D16`). Everything else follows from them.

**Needs your ruling:** None. `CBT-D1`–`CBT-D16` are designer decisions grounded in three operator requests and standing repository invariants; the owner may overturn any of them.

**Reads with:** [`container-boot-and-teardown-perf-plan.md`](container-boot-and-teardown-perf-plan.md) (companion implementation seed), [`concurrent-startup-dag.md`](concurrent-startup-dag.md) (sibling host-side startup DAG design), [`host-launch-coalescing.md`](host-launch-coalescing.md) (host-side pack/config caching), [`macos-user-provision-perf.md`](macos-user-provision-perf.md) (macOS non-VM provisioning fast path), [`jail-keeper.md`](../reference/jail-keeper.md) (keeper lifecycle, lock ordering, and hold signals), [`perf-logging.md`](../reference/perf-logging.md) (`container.boot.*`, Window A, and `keeper_teardown` spans), and [`diagnostics-past-the-boundary.md`](../reference/diagnostics-past-the-boundary.md) (`boot.log` and always-on refusal snapshots).

---

## 1. Current state and root-cause findings

Inspection of the tree at `5f3d601ee` pinpoints the concrete causes behind all three areas in [`item-idea-f33eac3c42.txt`](../intake/item-idea-f33eac3c42.txt):

1. **Serial `container.boot.*` execution and non-thread-safe `Env` / `perfLog` (`internal/entrypoint`).**
   - `bootSteps()` ([`bootsteps.go`](../../internal/entrypoint/bootsteps.go)) declares 49 steps (42 run on `bootContainer`, 25 on `bootDarwin`). `runSteps` executes them in a strictly serial `for` loop. Only `start_egress_probe` overlaps later work via background `b.startJailPacks()` and dial goroutines.
   - Only seven container steps mutate `e.Vars` or `os.Setenv` (`hydrate_user_env`, `generate_store_packages`, `export_image_ld_lib`, `export_podman_required_conf`, `export_chromium_executable_env`, `generate_ca_bundle`, `prepare_session_homes`). After those finish, independent subsystems — `generate_ld_cache` (`ldconfig`), `report_durable_dir` (durable-dir walk), the bin/launcher chain (`generate_shims` → `reconcile_installed_programs`), shell/mise/MCP generation, pack surface rendering, and `port_forwarding` → `start_jail_daemon_supervisor` — still wait for one another serially.
   - `Env` accumulation fields (`genFailures`, `genRecords`, `serviceRefusals`, `notReadyServices`, `warnedOnce`, `Stderr`, `LogOnly`) and `perfLog` ([`boot.go`](../../internal/entrypoint/boot.go)) have no synchronization, and `perf.StepsFromMarks` ([`foreign.go`](../../internal/perf/foreign.go)) computes step durations as monotonic cumulative deltas (`m.At - prev`), which drops backwards timestamps and misattributes overlapping parallel steps.
2. **Why `generate_agent_launchers` and sibling artifact steps are slow on warm starts (`internal/entrypoint`).**
   - **10x redundant pack-tree loading:** `bootRun.jailPacks()` caches loaded packs, yet `GenerateShims`, `GenerateAgentLaunchers`, `GeneratePackageManagerLaunchers`, `DeliverLaunchFlags`, `AssertRequiredBins`, `CatalogInstalledOrphans`, `GenerateBashrc`, `GenerateBootstrapScript`, `GenerateVenvPrecreateScript`, and `ConfigureHostFiles` each bypass it and call `LoadJailPacks(e)` ([`packsurfaces.go`](../../internal/entrypoint/packsurfaces.go)), re-reading `_pack-tree.json` (`packload.PackTreeRecordName` in [`packtreerecord.go`](../../internal/packload/packtreerecord.go)) and re-parsing every manifest in `/ctx/packs` ten times per boot pass.
   - **Uncached `ResolveNodeForFloor` per program:** `GenerateAgentLaunchers` ([`shims.go`](../../internal/entrypoint/shims.go)) calls `nodeExecPrefix(inst.NodeFloor)` → `ResolveNodeForFloor` ([`nodefloor.go`](../../internal/entrypoint/nodefloor.go)) inside the per-program loop with no memoization; any fallback to `node --version` (2s bound) or `$MISE_DATA_DIR/installs/node` scans repeats per program.
   - **Destructive delete-and-recreate on persistent bind mounts:** `~/.yolo/bin` is bind-mounted persistently from `<wsState>/yolo-bin` ([`persistencemap.go`](../../internal/cli/run/persistencemap.go)). Every boot and every hold-main session pass calls `resetAnchorDir` (`ClearContents`, deleting every child) followed by `writeExecutable` (`os.WriteFile` + `os.Chmod`) for every script, hitting host filesystem metadata locks even when zero bytes changed. Single-file binds (`~/.bashrc`, `~/.yolo-bootstrap.sh`, `~/.yolo-venv-precreate.sh`, `~/.local/bin/mcp-wrappers/*`) likewise truncate and rewrite unconditionally.
   - **Duplicate execution on hold-main cold starts:** Because `generate_shims`, `generate_agent_launchers`, `generate_package_manager_launchers`, and `deliver_launch_flags` do not carry `notSessionPass`, a fresh hold-main launch runs them once in PID 1 and immediately again in the first session pass.
3. **Why Podman jail teardown (`keeper_teardown` and `podman_teardown`) burns extra seconds (`internal/cli/run`, `internal/cli`).**
   - **Redundant `podman ps` round-trips:** `keeper.confirmGone()` ([`keeper.go`](../../internal/cli/run/keeper.go)) runs `probeExistingContainer` (`podman ps -a -q`) and, if still present, a second `probeRunningContainer` (`podman ps -q`) on each 200ms poll tick. Immediately after `confirmGone()` confirms the container is gone, `teardownAfterExit` → `stopLoopholesWithProbe` ([`loopholesruntime.go`](../../internal/cli/run/loopholesruntime.go)) runs **another** `probeExistingContainer` (`podman ps -a -q`, contending with `recordWindowA`'s concurrent `podman events` for Podman's DB lock).
   - **Serial host-service shutdown after `podman stop` + `confirmGone()`:** `cleanupPortForwarding` (`SIGTERM` → up to 2s grace) and `stopLoopholes` daemon stops (`SIGTERM` → 1s default grace) do not begin until both `keeper.stop_jail` (`podman stop -t 5`) and `confirmGone()` finish, even though `endJail` always tears down keeper-owned host processes whether or not `stopJail` succeeds.
   - **Conservative hold-main stop grace and redundant `yolo stop` re-probe:** `TeardownStopTimeoutSeconds` is `5` ([`lifecycle.go`](../../internal/cli/run/lifecycle.go)) even though PID 1 (`catatonit` + `yolo-entrypoint --yolo-hold-main`) exits `143` immediately on `SIGTERM` ([`jailmain.go`](../../internal/entrypoint/jailmain.go)). On `yolo stop` ([`stop.go`](../../internal/cli/stop.go)), `stopContainerGone` runs an extra `podman container exists` even after `FinishStop` confirmed the keeper exited cleanly.
   - **`shutdown.window_a.podman_teardown` scope:** `podman_teardown` measures strictly `died` → `remove` inside Podman/conmon (netavark teardown, unmounts, libpod DB removal). `yolo-jail` cannot rewrite Podman's internal teardown code, only eliminate self-inflicted Podman DB/storage lock contention during that window and keep `recordWindowA` from stalling non-reporting quits.

---

## 2. Design decisions

All the decisions below are **designer's decisions**, reversible by the owner. `CBT-D1`–`CBT-D8` come from [`item-idea-f33eac3c42.txt`](../intake/item-idea-f33eac3c42.txt); `CBT-D9`–`CBT-D13` come from a later operator request drawn from [`startup-trace-audit.md`](../research/startup-trace-audit.md), and `CBT-D14`–`CBT-D16` from a third, drawn from its teardown findings.

### 2.1 Declarative parallel container boot lanes behind a frozen env spine (`CBT-D1`)

Partition `bootContainer` execution inside `runSteps` ([`bootsteps.go`](../../internal/entrypoint/bootsteps.go)) into three phases while preserving the single `bootSteps()` table and its canonical order:

1. **Serial Spine A (freeze `e.Vars`, `os.Setenv`, and `/run/yolo/packages`):** Run all seven env-mutating steps and the non-blocking egress seed serially before any parallel lane starts:
   - `hydrate_user_env` → `start_egress_probe` → `generate_store_packages` → `configure_graphics_drivers` → `export_image_ld_lib` → `export_podman_required_conf` → `export_chromium_executable_env` → `generate_ca_bundle` → `prepare_session_homes`.
   - Wait for `b.jailPacks()` once at the end of Spine A (replaying pack skew warnings once) so every parallel lane receives an immutable, preloaded `[]*packload.Pack` with zero races.
2. **Parallel Wave (five disjoint lanes, bounded goroutines, zero `e.Vars` mutation):**
   - **Lane 1 (OS & Daemon Runtime):** `configure_timezone`, `scratch_permissions`, `write_jail_start`, `generate_ld_cache`, `cgroup_delegation`, `cleanup_stale_wrappers`, `published_port_localnet` → `port_forwarding`, `note_service_caller_auth` → `write_caller_token_files` → `start_jail_daemon_supervisor`, `start_nix_root_watcher`. (Inside Lane 1, independent sub-steps such as `generate_ld_cache` and `port_forwarding` → `start_jail_daemon_supervisor` may also run as sibling goroutines so `ldconfig` never delays `yolo-jaild` startup.)
   - **Lane 2 (Bin & Program Chain):** `generate_shims` → `generate_agent_launchers` → `generate_package_manager_launchers` → `deliver_launch_flags` → `assert_required_bins` → `catalog_installed_orphans` → `reconcile_installed_programs`.
   - **Lane 3 (Shell, Mise & MCP Wrappers):** `generate_bashrc`, `generate_bootstrap_script`, `generate_venv_precreate_script`, `generate_mise_config` → `mise_uninstall_retired`, `generate_mcp_wrappers`, `skills_skipped`.
   - **Lane 4 (Pack Surfaces & Host Files):** `configure_pack_surfaces` → `configure_host_files` → `link_context_dir`.
   - **Lane 5 (Durable Dir Walk):** `report_durable_dir` (`notSessionPass`).
3. **Final Serial Barrier (deterministic flush, pack checks, network & refusal gate):**
   - Join all parallel lanes, then flush each step's buffered `Stderr` warnings, `LogOnly` notes, `genFailures`, `genRecords`, `serviceRefusals`, `notReadyServices`, and `perfLog` records into the parent `*Env` and `*perfLog` in **canonical `bootSteps()` table order**. Deduplicate `warnOnce` / `noteOnce` lines at flush time in canonical order.
   - Run `run_pack_boot_checks` (`notSessionPass`, after all generators, surfaces, and daemons are ready), `report_egress` (`notSessionPass`), and `probe_service_reachability` (always last, immediately above `genFailuresError`).
4. **Concurrency safety and [`A12`](../reference/jail-home.md#why-its-this-way) preservation:**
   - Each parallel step runs against a lightweight step-scoped `*Env` view (sharing read-only `Vars` and preloaded packs, with private buffers for `Stderr`, `LogOnly`, `genFailures`, `genRecords`, `serviceRefusals`, `notReadyServices`, and `warnOnce` entries). Every lane recovers panics into a fatal generator failure rather than crashing PID 1 silently.
   - Every step still runs when a sibling fails (preserving [`A12`](../reference/jail-home.md#why-its-this-way), the report-every-problem boot refusal rule).
   - `bootDarwin` remains strictly serial in `runSteps`, preserving `darwin_home_layout`'s [`FS-D10`](../reference/pack-system.md#FS-D10) early-stop invariant unchanged.
   - `bootSteps()` itself retains its exact canonical slice order so `TestTheContainerBootRunsItsStepsInOrder`, `TestTheMacosUserBootRunsItsStepsInOrder`, and `TestTheContainerPerfLogKeepsItsLabels` stay intact.

**Rejected alternatives:**

- *Adding a mutex around every `e.Stderr` write and letting parallel lanes print as they finish.* Interleaves multi-line warnings and makes `boot.log` non-deterministic across runs.
- *Running `run_pack_boot_checks` inside Lane 4.* A pack's `boot_check` script may inspect generated launchers, `~/.bashrc`, or running daemons; keeping it in the Final Serial Barrier guarantees complete state.
- *Parallelizing `bootDarwin` in the same change.* `macos-user` has [`FS-D10`](../reference/pack-system.md#FS-D10) early-stop semantics and separate optimization coverage ([`macos-user-provision-perf.md`](macos-user-provision-perf.md)); keep it serial.

### 2.2 Explicit per-step durations in `perfLog` and `container.boot.*` spans (`CBT-D2`)

Keep `container.boot.<step>` honest when steps overlap in parallel:

1. Record each step's own measured `dur time.Duration` alongside its wall-clock completion offset on `perfEntry` ([`boot.go`](../../internal/entrypoint/boot.go)).
2. When flushing `perfLog` at the end of the Parallel Wave in canonical `bootSteps()` order, keep the `elapsed` column monotonically non-decreasing (using the wave's running high-water mark so legacy monotonic readers never drop entries) and write the step's actual duration in the `+%.3fs` column (for example `  0.412s   +0.185s  generate_agent_launchers`).
3. Extend `perf.ForeignMark` ([`foreign.go`](../../internal/perf/foreign.go)) with an optional `Dur time.Duration` field (`HasDur bool`), populated by `parseJailPerfMark` ([`jailperf.go`](../../internal/cli/run/jailperf.go)) from the `+<delta>s` token when present (clamped to `[0, 24h]` as untrusted jail input). `perf.StepsFromMarks` uses `m.Dur` directly when `m.HasDur` is true and falls back to `m.At - prev` when absent, preserving full backwards compatibility with existing logs and `macos-user`'s `boot-perf.log`.
4. Keep `e.trace.Start("boot." + s.name)` / `End` streaming immediately from each goroutine (`internal/jailtrace` is already mutex-protected), so a hung step in any lane still leaves an unclosed `start` line on disk.

**Rejected alternatives:**

- *Leaving `StepsFromMarks` on `m.At - prev`.* Either drops out-of-order marks silently (`m.At < prev`) or misattributes a 1.5s parallel step as `0.002s`.
- *Changing the `~/.yolo-perf.log` line format to JSON.* Breaks human readability, `buildSessionCmd`'s tail print, and existing `jailperf_test.go` fixtures.

### 2.3 Single-load pack caching on `*Env` and per-boot `ResolveNodeForFloor` memoization (`CBT-D3`)

Eliminate redundant pack-tree parsing and Node-floor probing across every boot step and standalone `yolo check` run:

1. **Pack cache on `*Env`:** Add a memoized pack-load cache on `*Env` keyed by `(YOLO_PACK_ROOT, WorkspaceDir, YOLO_REPO_INSTRUCTIONS)` (immutable once populated, safe for concurrent reads after Spine A). `bootRun.jailPacks()` populates it once from `startJailPacks()`, and `LoadJailPacks(e)` returns the cached slice on every subsequent call in the same boot pass — reducing 10+ disk/TOML parses per boot to **1** while keeping every `func(*Env) error` signature and `yolo check` dry-run caller working unchanged.
   - Preserve `LoadJailPacks`'s skew-warning semantics: skew notes/warnings still emit once per `*Env` via `replayPackSkew` / `warnOnce`.
   - If a test mutates `e.Vars["YOLO_PACK_ROOT"]` or `YOLO_REPO_INSTRUCTIONS` on the same `*Env`, the cache key changes and reloads cleanly.
2. **Memoize `ResolveNodeForFloor` per boot pass:** Cache `(floor -> resolvedPath)` and the single `imageNodeVersion()` / `packageFloorNodes()` probe result for the lifetime of one `GenerateAgentLaunchers` run (or on `*Env`, bypassed when test hooks override `imageNodeVersion` / `miseNodeStore` or keyed on the current hook/env state so all `floorlaunchers_test.go` and `darwinfloor_test.go` cases remain deterministic).

**Rejected alternatives:**

- *Changing every generator signature to `func(*Env, []*packload.Pack) error`.* Breaks `yolo check`'s `preflightgenerators_test.go` contract and forces invasive churn across dozens of test call sites for no benefit over caching on `*Env`.

### 2.4 Convergent anchor-directory sync and content-checked in-place writes (`CBT-D4`)

Stop deleting and rewriting unchanged files on persistent bind-mounted storage:

1. **Content-checked in-place writes (`WriteInPlaceIfChanged` / `writeExecutableIfChanged`):** Add `WriteInPlaceIfChanged(path string, data []byte, perm os.FileMode) (written bool, err error)` in [`fsx.go`](../../internal/entrypoint/fsx.go) (and `writeExecutableIfChanged` in [`helpers.go`](../../internal/entrypoint/helpers.go)):
   - Inspect `path` with `os.Lstat` (**no symlink guessing** — a symlink is never treated as a matching regular file and is replaced cleanly or handled per existing rules).
   - If `path` is a regular file whose size matches `len(data)`, whose permission bits match `perm` (e.g., `0o755` for executables), and whose bytes equal `data`, return `(false, nil)` with **zero** `O_TRUNC`, write, or `Chmod` syscalls.
   - Otherwise write through the existing `WriteInPlace` + explicit `os.Chmod` path, preserving the bind-mount inode invariant (`fsx.go`).
2. **Convergent anchor-directory sync (`syncAnchorDir`):** Replace `resetAnchorDir` (`ClearContents` deleting every file up front) + per-file `writeExecutable` in `GenerateShims` (`BlockDir`) and the `LaunchDir` / `FloorPendingDir` / `PrivateClientDir` generators with a convergent sync:
   - Render the desired `map[string]string` of filenames → script bytes in memory first (preserving the invariant in `TestGenerateShimsPreservesInterceptsWhenLoadJailPacksFails` that a failed pack load never wipes existing files).
   - Write each desired entry via `writeExecutableIfChanged` (or `WriteInPlaceIfChanged` for non-executable `FloorPendingDir` files).
   - Remove only stale entries in the anchor directory that are **not** in the desired set (never unlinking the anchor directory itself, matching `fsx.go`).
   - Coordinate the three `LaunchDir` writers (`generate_agent_launchers` → `generate_package_manager_launchers` → `deliver_launch_flags`) by tracking the cumulative claimed filenames for the pass (or pruning stale `LaunchDir` entries once at the end of `deliver_launch_flags` / inside `GenerateAgentLaunchers` without clobbering `pnpm` or flag wrappers before they run, while keeping standalone `GenerateAgentLaunchers(e)` callers removing stale launchers). Specifically: `GenerateAgentLaunchers` builds its desired map, writes changed files, and removes any stale entries not in its desired set (and when called standalone, behaves identically to `resetAnchorDir` + writes); `GeneratePackageManagerLaunchers` and `DeliverLaunchFlags` write their additional entries via `writeExecutableIfChanged`.
3. Apply `WriteInPlaceIfChanged` / `writeExecutableIfChanged` to `GenerateBashrc`, `GenerateBootstrapScript`, `GenerateVenvPrecreateScript`, and `GenerateMCPWrappers` so unchanged single-file binds incur zero disk writes while preserving inodes on every change.

**Rejected alternatives:**

- *Skipping writes based solely on `mtime` without comparing bytes.* Persistent `<wsState>/yolo-bin` is agent-writable inside the jail; an agent or failed previous run could alter a script without changing its name. Comparing bytes + regular-file `Lstat` + mode is tamper-proof and takes microseconds in memory.

### 2.5 Fail-closed boot-artifact digest cache for unchanged warm restarts and session passes (`CBT-D5`)

Layer a fail-closed input-digest fast path (`internal/entrypoint/bootcache.go`) over the expensive artifact families (`launch_dir` covering `generate_shims` + `generate_agent_launchers` + `generate_package_manager_launchers` + `deliver_launch_flags`, and `ca_bundle` covering `generate_ca_bundle`) so unchanged warm starts and hold-main session passes skip template assembly, `node_floor` resolution, and PEM parsing altogether:

1. **Canonical input fingerprint:** Compute a SHA-256 digest over all inputs that determine the artifact family's output and disclosures:
   - For `launch_dir`: `_pack-tree.json` (`packload.PackTreeRecordName`) + staged pack manifest digests, `YOLO_BLOCK_CONFIG`, `YOLO_STORE_PACKAGES`, `YOLO_MISE_TOOLS`, `YOLO_FORK_BUILDS`, `YOLO_PATCHED_TREES`, `YOLO_PRIVATE_HTTP_CLIENTS`, `YOLO_MCP_SERVERS`, `YOLO_PROGRAM_CAPTURES`, `YOLO_CAPTURES_DIR`, `YOLO_AGENT_UPDATES`, `YOLO_USE_PROFILES`, `YOLO_NO_LAUNCH_FLAGS`, `YOLO_AGENT_ENV_FILES`, `YOLO_REPO_INSTRUCTIONS`, `YOLO_DARWIN_WORKSPACE`, `imageProbePath` bin listing, resolved Node interpreter path/version (from `/bin/node` readlink + `$MISE_DATA_DIR/installs/node` dir listing), and the entrypoint binary's own build/version stamp (`runtime/debug.ReadBuildInfo` or version constant).
   - For `ca_bundle`: image root bundle `stat`, host CA mount file digests, and the user's CA env vars (`SSL_CERT_FILE`, etc.).
2. **Cache record location and fail-closed verification:**
   - Store the digest record as JSON in `~/.yolo/bin/.boot-cache.json` (persistent across container restarts) and mirror intra-container session-pass state in `/run/yolo/main/boot-cache.json` (container-private tmpfs, never persisted). Exclude `.boot-cache.json` from `syncAnchorDir` pruning and `LaunchDir`/`BlockDir` scans.
   - A cache record stores: `input_digest`, the exact map of output paths → `(sha256, mode)`, any exported env vars (for `ca_bundle`, the 5 TLS/CA vars), and the exact ordered list of non-fatal warnings/disclosures emitted when the artifacts were generated (`launcherShadows` notes, `UnpublishedReason` warnings, `discloseLaunchFlagDelivery`, `discloseEnvCarriers`).
   - **Fail-closed hit check:** A hit succeeds **only** if:
     - `input_digest` matches,
     - every listed output file passes `os.Lstat` as a regular file with matching permission bits and matching SHA-256 content hash, and
     - no unexpected extra files exist in `BlockDir`, `LaunchDir`, `FloorPendingDir`, or `PrivateClientDir`.
   - On a verified hit: replay every recorded warning/disclosure onto `e.warn` / `e.note` (preserving [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) non-suppressible disclosures), export the recorded env vars (for `ca_bundle`), and skip generation.
   - On **any** mismatch, missing/corrupt record, extra file, symlink, or tampered content: fall through cleanly to full generation (`CBT-D3` + `CBT-D4`) and overwrite the cache record best-effort. A cache read/write failure never fails the boot.
   - Record `boot_cache_hit` (`true`/`false`) via `e.note` (and `jailtrace` span note) so `boot.log` makes hits and misses observable.

**Rejected alternatives:**

- *Trusting a digest file in agent-writable `<wsState>` without verifying output file hashes.* An agent inside the jail could tamper with `~/.yolo/bin/block/git` or `~/.yolo/bin/launch/claude` and survive across restarts. Verifying regular-file `Lstat` + SHA-256 on hit keeps the cache 100% fail-closed while still avoiding template rendering, `node --version` execs, PEM parsing, and all disk writes.
- *Adding `notSessionPass` to `generate_agent_launchers` / `generate_shims`.* Unsafe because an attach (`sessionPass == true`) can carry an updated per-entry channel (`YOLO_USE_PROFILES`, `YOLO_NO_LAUNCH_FLAGS`, `YOLO_MCP_SERVERS`, etc.); the digest fast path skips identical session passes automatically while re-rendering whenever the channel actually changed.

### 2.6 Single-call `confirmGone()` probe and probe reuse in keeper teardown (`CBT-D6`)

Eliminate redundant `podman ps` subprocesses and DB-lock contention during keeper teardown:

1. **Single-call container state probe in `confirmGone()`:** Replace the back-to-back `probeExistingContainer` (`podman ps -a -q`) + `probeRunningContainer` (`podman ps -q`) pair inside `keeper.confirmGone()` ([`keeper.go`](../../internal/cli/run/keeper.go)) with one tri-state `probeContainerState(cname, rt, timeout)` call (`podman ps -a --filter name=^/<cname>$ --format '{{.ID}} {{.State}}'` on Podman; `container ls` on Apple Container) that distinguishes `absent`, `running`, `stopped`, and `unknown` in a **single** subprocess.
   - On `absent`: return `true` immediately.
   - On `stopped` (first time): run `forceRemoveStoppedContainerResult` (`podman rm --force`) immediately, preserving [`JL-D82`](../reference/jail-keeper.md#JL-D82).
   - On `running` or `unknown`: retry with short initial backoff (`50ms` → `100ms` → `200ms`, capped at `restartPollInterval = 200ms`, preserving the 15s total wall-clock bound) so a fast `--rm` cleanup does not pay a full 200ms sleep.
2. **Reuse `confirmGone()`'s proven-absent result in `teardownAfterExit`:** When `k.confirmGone()` returns `true`, the keeper still holds its exclusive liveness lock (`locks/<cname>.keeper`) and exclusive session lock (`locks/<cname>.sessions`), preventing any new launch of `<cname>` ([`JL-D28`](../reference/jail-keeper.md#JL-D28)). Pass a `confirmedGone bool` (producing `containerProbeResult{probed: true, id: "", known: true}`) into `teardownAfterExit` → `stopLoopholesWithProbe` ([`loopholesruntime.go`](../../internal/cli/run/loopholesruntime.go)):
   - `stopLoopholesWithProbe` still takes the non-blocking workspace relaunch lock (`locks/<cname>.lock`) as defense-in-depth (backing off if another launcher somehow holds it), then reuses the keeper's proven-absent `probe` instead of spawning a duplicate `podman ps -a -q` subprocess, and forwards that same `probe` to `forgetGoneContainerWithProbe`.
   - Non-keeper callers (unkept-jail reapers, `orphan` sweeps, direct `stopLoopholes` calls) pass `confirmedGone = false` and retain the full tri-state `probeExistingContainer` check, preserving [`HSD-1`](../reference/jail-home.md#why-its-this-way) (the host-services directory rule: remove `socketsDir` only after the runtime confirms no container of that name exists), [`OQ-PK2`](../reference/pack-system.md#oq-pk2), and `TestReapingAnOrphanKeepsTheDirOfARelaunch`.

**Rejected alternatives:**

- *Skipping the workspace relaunch lock (`locks/<cname>.lock`) in `stopLoopholesWithProbe`.* Keeping the non-blocking flock costs microseconds and preserves defense-in-depth against any non-keeper race.

### 2.7 Overlap host-service/port-forward shutdown with `keeper.stop_jail` and tighten hold-main stop grace (`CBT-D7`)

Remove serial wait time from `session.keeper_teardown` while preserving every stop-order and unkept-jail invariant:

1. **Overlap process teardown with `keeper.stop_jail` + `confirmGone()`:** In `keeper.endJail` ([`keeper.go`](../../internal/cli/run/keeper.go)), after `k.rescueIfMoved()` completes (so any moved-`.yolo` rescue still runs while the container is alive):
   - Launch `cleanupPortForwarding(k.socat, p.ForwardDir)` and the process-stop half of `stopLoopholes` (`h.stop()` + `h.finalFailure()` for each host service handle) concurrently with `o.stopJail` → `k.confirmGone()`.
   - Gate all container-gone-dependent filesystem cleanups (`socketsDir` removal + `retireFrontSockets`, `forgetGoneContainerWithProbe`, `runOnceBoundary`, `captureConfigOnTerminate`, `startScratchRemoval`, `recordWindowA`) strictly **after** `k.confirmGone()` completes, so [`HSD-1`](../reference/jail-home.md#why-its-this-way), [`OQ-PK2`](../reference/pack-system.md#oq-pk2), and [E3 config capture](../reference/jail-keeper.md#terms) (capturing in-jail edits to composed config files on termination so `yolo config diff` shows them) still run only once the container is confirmed gone.
   - If `k.confirmGone()` returns `false` (unkept jail), host processes are already stopped, `socketsDir` and container-held state are left intact, and `o.writeOwnerPID(p.Cname)` + start record remain intact — identical to today's [`JL-D65`](../reference/jail-keeper.md#JL-D65) contract.
2. **Tighten hold-main stop grace from 5s to 2s:** Set `TeardownStopTimeoutSeconds = 2` ([`lifecycle.go`](../../internal/cli/run/lifecycle.go)) for `podman stop -t 2` (exec timeout `TeardownStopTimeoutSeconds + 5 = 7s`). Because PID 1 in every kept jail is `catatonit` + `yolo-entrypoint --yolo-hold-main` — which exits `143` in milliseconds on `SIGTERM` (`holdUntil` and `holdExitStatus` in [`jailmain.go`](../../internal/entrypoint/jailmain.go)) after all user sessions have already exited — a 2-second grace still gives clean `SIGTERM` shutdowns >100x headroom while cutting worst-case stuck-child `SIGKILL` escalation latency by 3 seconds. Keep `yolo stop --force` at `-t 0`.

**Rejected alternatives:**

- *Using `podman kill` or `-t 0` for normal keeper drains.* Bypasses `SIGTERM` exit `143` handling in `holdJail` and prevents clean `SIGKILL`-free container stop events.
- *Deleting `socketsDir` or running `captureConfigOnTerminate` before `confirmGone()`.* Violates [`HSD-1`](../reference/jail-home.md#why-its-this-way) and risks racing an in-jail process still writing config overlays.

### 2.8 Trim redundant `yolo stop` re-probe, keep non-reporting `recordWindowA` off the terminal tail, and state the `podman_teardown` boundary (`CBT-D8`)

1. **Avoid redundant `podman container exists` in `yolo stop`:** In `stopJailEndedHolding` ([`stop.go`](../../internal/cli/stop.go)), when `FinishStop` (`stop.keeper_teardown`) observed a live keeper drain cleanly to completion (liveness lock released and keeper start record removed, meaning `confirmGone()` returned `true`), skip the redundant trailing `stopContainerGone` `podman container exists` subprocess. Keep `stopContainerGone` whenever no keeper was running, the keeper timed out, `--force` was passed, or an unkept jail was reaped.
2. **Bound and decouple quiet `recordWindowA`:** Inside the keeper's `teardownAfterExit`, `recordWindowA` (`podman events --stream=false`, 3s timeout) runs in parallel with `forgetGoneContainerWithProbe` and `captureConfigOnTerminate`. Because `CBT-D6` removes the duplicate `podman ps -a -q` from `stopLoopholesWithProbe`, `recordWindowA` no longer contends with a sibling `podman` subprocess for Podman's DB lock. Additionally, cap `attributeWindowA`'s timeout when running inside the keeper's background teardown at `1500ms` (still >75x the measured 19ms healthy query) so a sluggish Podman event log never stalls `session.keeper_teardown` for 3 full seconds on quiet quits.
3. **Measured scope boundary for `shutdown.window_a.podman_teardown`:** `shutdown.window_a.podman_teardown` measures strictly `died` → `remove` inside Podman/conmon (netavark network teardown, overlayfs/bind unmounts, and libpod DB removal). Rewriting Podman's internal unmount or netavark teardown path is **deliberately out of scope for `yolo-jail`**. `yolo-jail`'s contribution to `podman_teardown` is eliminating self-inflicted Podman DB/storage lock contention during that window (`CBT-D6`, `CBT-D8`, plus the already-shipped detached `scratch-rm`, detached `discard-rm`, and post-ready `housekeeping.slot`).

**Rejected alternatives:**

- *Always running `stopContainerGone` after `FinishStop` even when the keeper confirmed a clean drain.* Adds an unconditional extra `podman container exists` subprocess that contends for Podman's DB lock even though the keeper's released liveness lock and removed start record already prove `confirmGone()` returned `true`.
- *Skipping `stopContainerGone` unconditionally on all `yolo stop` paths.* Would miss an unkept, forced, or timed-out container that is still running when no live keeper confirmed its removal.
- *Keeping the 3-second `attributeWindowA` timeout inside keeper teardown or dropping Window A attribution there.* Keeping 3 seconds stalls `session.keeper_teardown` for 3 full seconds on quiet quits whenever Podman's event log is slow, while dropping Window A attribution altogether would blind performance traces to `podman_teardown` regressions; capping keeper-side `attributeWindowA` at `1500ms` preserves >75x headroom over the measured 19ms healthy query while bounding the tail.

### 2.9 One directory inventory for the launcher chain (`CBT-D9`)

`generate_shims`, `generate_agent_launchers` and `assert_required_bins` each look programs up one path at a time, and `launchDirDigest` ([`bootcache.go`](../../internal/entrypoint/bootcache.go)) lists many of the same directories again. They share one **executable inventory** (a term coined here): an in-memory map, held on `*Env`, from a directory to its entries' names and types, plus the executable verdict of each entry that was asked about.

1. **Keyed by directory, never by program name.** The callers search different paths on purpose: launchers search `imageProbePath`, while shims and the required-program check search `agentPath`. Each caller still passes its own path, and the lookup walks that path in order and returns the first executable match, exactly as `lookPathIn` does. A single name-to-path map would merge the paths, and a program already installed in the home would then suppress its own launcher.
2. **One directory read each.** A directory is read the first time it is needed. A name absent from the listing needs no further system call. A name present is checked once with `isExecutableFile`, which follows symlinks, and the verdict is kept.
3. **Lifetime.** It is created when the `launch_dir` family opens, before its digest, and dropped after `assert_required_bins`. It is never written to disk and never shared between passes. `generate_package_manager_launchers` and `deliver_launch_flags` run inside that window and use it too. Outside the boot table (`yolo check`, a test) there is no inventory and every lookup is live.
4. **Directories the boot itself writes are never held.** `BlockDir`, `LiveDir`, `LaunchDir`, `FloorPendingDir` and `PrivateClientDir` are always checked live, because an earlier step in the same chain can change them.
5. **Doubt means a live check.** A directory that exists but cannot be listed is checked live. On macOS a name absent from the listing is also checked live, because its filesystem may ignore case.
6. **The digest reads the same listings.** `launchDirDigest` takes the directories it shares with the inventory from it, so a cache miss does not list them twice. The digest's value for a given tree does not change.

Both boots get this, since both run these steps.

**Rejected alternatives:**

- *One map from program name to path.* It loses the difference between the callers' paths (point 1).
- *Scanning every directory and checking every entry up front.* It would check every program in `/bin` to answer a handful of questions.

### 2.10 Which unchanged boot work is skipped, and how (`CBT-D10`)

| Step | What a warm boot skips | State |
| :--- | :--- | :--- |
| `generate_shims` | the whole generator, through the `launch_dir` family (`CBT-D5`) | in the tree |
| `generate_ca_bundle` | the whole generator, through the `ca_bundle` family (`CBT-D5`) | in the tree |
| `generate_ld_cache` | the `ldconfig` run, through a new `ld_cache` family | in the tree (`2e9a27b60`, digest key changed in `f06220b14`) |
| `configure_pack_surfaces` | every file write whose bytes already match; and, per surface, the compose and write when its fingerprint is unchanged ([`CBT-D13`](#CBT-D13)) | writes: in the tree since `2e9a27b60`; `CBT-D13`: not built |

**The `ld_cache` family.** `/run` starts empty in every container, so skipping `ldconfig` needs the previous result kept somewhere that survives.

1. After a successful `ldconfig`, copy `/run/ld.so.cache` to `.ld.so.cache` beside `.boot-cache.json`, and record its SHA-256. A failed or timed-out run records nothing, so the step has to learn `ldconfig`'s result, which `generateLdCache` discards today.
2. The digest covers the entrypoint's build stamp, the resolved `ldconfig` path, the arguments, the bytes of `/etc/ld.so.conf`, and every directory `ldconfig` will scan, including `glibc-hwcaps` subdirectories.
3. A directory that resolves into `/nix/store` is identified by its resolved path. In any other directory, each `*.so*` entry is identified by its resolved path when that is in `/nix/store`, and by its content hash otherwise. Modification times are not used: files from the Nix store all carry the same one.
4. An `/etc/ld.so.conf` with a line that is not a comment or an absolute directory (`include`, for example) is never cached.
5. On a hit, check the saved copy's hash and write it to `/run/ld.so.cache`. On any mismatch or error, run `ldconfig`.

The saved copy sits in agent-writable storage. That grants nothing new: the agent can already write `/run/ld.so.cache` in its own jail, and nixpkgs' loader does not read that file (see the comment on `generateLdCache` in [`system_boot.go`](../../internal/entrypoint/system_boot.go)). Nothing here changes `LD_LIBRARY_PATH`, which must never name `/lib` or `/usr/lib`.

**Pack surfaces skip unchanged writes.** The saved request asks to skip "unchanged outputs", and for this step the output is the file. Every surface writer, and every writer of a surface's side files, goes through the content check of `CBT-D4`, so a boot that changes nothing writes nothing. Session capture, pack hooks, reconciliation and printed notices are untouched. This decision first said the render also runs on every pass. [`CBT-D13`](#CBT-D13) amends that: the step still runs, but one surface's compose and write is skipped when its fingerprint is unchanged ([§2.13](#213-skip-one-pack-surfaces-compose-and-write-when-its-fingerprint-is-unchanged-cbt-d13)). The content check stays as the path every miss takes.

**Shared record file.** `storeBootCache` reads, changes and rewrites one JSON file. That is safe while boot steps run one at a time. Once `CBT-D1` runs them in parallel, the read and write must happen under one lock, or two families finishing together lose one record.

**Rejected alternatives:**

- *Skipping the whole `configure_pack_surfaces` step on a digest match.* A surface's render reads the file's previous contents (`savedSurfaceStrings` in [`packsurfaces.go`](../../internal/entrypoint/packsurfaces.go)), which the agent edits while it runs, and it sets in-memory results that later notices read. No complete list of the whole step's inputs exists, so a hit could not be proven safe. `CBT-D13` skips only the part that has such a list. The audit also puts the step's median at 0.0 ms ([`startup-trace-audit.md`](../research/startup-trace-audit.md)).
- *Building the base library cache into the image.* It needs a `flake.nix` change, which [§3](#3-non-goals-and-forbidden-behavior) rules out.

### 2.11 Skip a proven `mise install` and bootstrap in the container's provisioning stage (`CBT-D11`)

The container's first session runs the provisioning stage once per container. On an unchanged home it asks mise what is missing, runs `mise install`, then runs the bootstrap script to confirm every Node version and program is present. A script hash cannot replace that last check: the text is the same after a program has been deleted. So a hash match is required but never enough, and a hit must prove again what the step would have proved.

**Where it runs.** Go code in `provisionThisSession` ([`jailmain.go`](../../internal/entrypoint/jailmain.go)) decides both answers just before the stage starts and passes them to the stage as two variables. The steps in [`provision.go`](../../internal/provision/provision.go) test them inside their existing timing wrapper, so each step still writes its timing line. With a variable unset, the step behaves as it does now; macos-user and a later session's `mise install` never set them. macos-user has its own fast path ([`macos-user-provision-perf.md`](macos-user-provision-perf.md)).

**The record** is `.provision-cache.json` beside `.boot-cache.json`, written best-effort. The stage's exit status is not evidence, because a failure the user accepted also ends in 0. Each step instead leaves a success marker in the container's `/run/yolo/main`, only when its own command exited 0, and Go writes the record from those markers after the stage.

**The mise answer is a hit when all of these hold:**

1. The digest matches. It covers the resolved mise binary, every `MISE_*` variable, and the presence and bytes of every file mise can read its configuration, tool versions or lock from: the stage's working directory and each parent, the global directory and the system directory.
2. Every tool directory recorded after the last success still exists, following symlinks. The tool store is shared between jails, so another jail may have removed one.
3. The launch is not `--update`.

Nothing is recorded when mise reports a configuration file the digest did not cover, when a configuration file has a `[hooks]` table or a template other than `{{config_root}}`, or when version files such as `.nvmrc` are enabled. Those launches run the step as today. Before coding the file list, check it against the documentation of the mise version the image ships.

**The bootstrap answer is a hit when all of these hold:**

1. The mise answer is a hit, so no Node version can have changed since the check.
2. The script's digest matches, leaving out the retry hint, which quotes the launch's own command line.
3. Every readiness program's launcher is byte-identical to the one recorded, and its program is executable at the real path that launcher uses.
4. Every declared Node floor resolves now through `ResolveNodeForFloor`, and `FloorPendingDir` is empty.
5. The last run installed everything. A run that continued with programs missing under `YOLO_ALLOW_MISSING_PROGRAMS` leaves no marker.

Only plain npm and native programs qualify. If any selected program is built from source, delivered by the host, served from a program capture, overridden for development, or carries a version-compatibility or patched-extension check, the whole script runs, because its launcher proves more than presence.

On a hit the stage runs `fc-cache` alone in place of the script. It takes about 4 ms when nothing changed, and the font directories are not part of the digest.

**Why this respects the recorded rulings.** [`OQ-JR1`](../reference/program-readiness.md#OQ-JR1) refuses a launch whose declared program is missing. [`OQ-AR2`](../reference/agent-program-runtimes.md#oq-ar2) and [`OQ-AR3`](../reference/agent-program-runtimes.md#oq-ar3) install Node floors eagerly and refuse an unmet one with no escape hatch. A hit checks both conditions live, and any failure runs the script, which installs or refuses as it does today. A forged record can therefore not silence a refusal.

**Measure it.** The build records `container.provision` on a warm home, with the cache hitting and missing, in its commit message. Both halves are required whatever the numbers say; dropping one would be a new decision here.

**Rejected alternatives:**

- *Skipping on the script hash alone.* It would start a jail with a declared program or Node version missing, against [`OQ-JR1`](../reference/program-readiness.md#OQ-JR1) and [`OQ-AR3`](../reference/agent-program-runtimes.md#oq-ar3).
- *A `yolo internal` command run from the stage.* Starting a process for the check spends part of what it saves; the Go code before the stage is already running.

### 2.12 Skip the Python environment step when nothing declares one (`CBT-D12`)

`~/.yolo-venv-precreate.sh` already stops when the workspace has no mise file. With one, it runs `mise which uv` and `mise which python` before looking for a declaration, so every mise workspace pays for both.

The script looks for the declaration first. If none of the four mise files it reads contains the text `venv` or a `\u` or `\U` escape, it exits 0 before starting mise or Python. Otherwise it continues as today. The text test can only let extra cases through, since the full parser still decides; the escape clause covers a key spelled with TOML escapes. The test uses bash alone, because `grep` may be blocked in a jail.

### 2.13 Skip one pack surface's compose and write when its fingerprint is unchanged (`CBT-D13`)

This amends [`CBT-D10`](#CBT-D10), which said the render always runs. `CBT-D10` refused to skip the whole `configure_pack_surfaces` step because that step has no complete input list. That reason still holds, and the step still runs on every pass. One surface's compose and write does have a complete list: the arguments of `writeSurfaceThrough` ([`surfaceloop.go`](../../internal/entrypoint/surfaceloop.go)), the place it writes to, and a fixed set of files. A **surface fingerprint** (a term coined here) is a SHA-256 digest over that list.

**Where the gate sits.** It wraps the one `writeSurfaceThrough` call in `renderPlannedSurface` ([`packsurfaces.go`](../../internal/entrypoint/packsurfaces.go)). Everything before and after that call runs on every pass: looping-link repair, the derive (the pack's Lua that computes the dynamic layer) and its notices, host-layer reads and refusals, session capture, pack hooks, reconciliation and the model-reference reports. The host render calls `writeSurfaceThrough` from [`hostrender.go`](../../internal/entrypoint/hostrender.go) and is not gated. `ConfigurePackSurfaces` turns the gate on, so the single-pack probe of `yolo check` renders as it does today.

**The fingerprint covers all of these:**

1. The build stamp (`buildStamp` in [`bootcache.go`](../../internal/entrypoint/bootcache.go)). It also covers tables compiled into the binary, such as the known-bad values a render repairs.
2. The mechanism: `computed`, `rmw` or `stateful`.
3. Every field of the surface declaration, after the autonomy posture is folded in.
4. The home, the workspace directory, and the resolved path of the surface and of each side file in point 9. Variables that choose those paths enter here.
5. The host bytes, with "no host layer" distinct from an empty file.
6. The computed layer exactly as passed, including the reserved selection keys on a `stateful` surface, and the list of tables it declares in full.
7. Every contribution field, in order: each overlay's pack, data and append flag; every field of each list contribution; and each provider key's pointer and pattern. The host-only fields (`hostLeaves`, `hostClears`, `hostLeafClears`) are never set in a jail. If one is set, no record is used.
8. What the writers read only to word a notice: `YOLO_JAIL_DIAG`, and, for an `rmw` surface, this pass's record of the MCP servers withheld, gated or superseded for its agent (`mcpWithheld`, `mcpGatedFor`, `mcpGatedReach`, `remoteMCPWithheld`, `mcpPlatformWithheld`, `mcpSuperseded`). `mcpGatedFor` is a function that also looks at which agents have environment files, so the digest takes its answer and not the map behind it. An entry that another pack's overlay adds to a table yolo rebuilds is removed and reported on every boot while the file stays the same, and these decide which report it gets.
9. The state just before the write of the surface file and its `last_render`, seeded marker, overlay, list-capture, config-list insert, selection and provenance files. Each is either absent, or a regular file with its full mode (permission, setuid, setgid and sticky bits) and content hash. Session capture can change the shared overlay, so this state is read after it.

Points 4 and 8 add to the list in the request, which asked for any further input the writers read. `surfaceLayers` and `surfaceContribs` have only unexported fields, and `encoding/json` writes such a struct as `{}`. The digest therefore names each field itself. It also records each value's type and the key order of an ordered map, because the codecs write an integer and a float differently. A value it cannot encode means no record.

**When no record is used.** The surface renders normally, and nothing is stored, when any of these holds:

- One of the files in point 9 is a symlink or other irregular file, is a mount point, or cannot be read. The `computed` and `stateful` writers return success without writing at a mount point, so "no error and no change" proves nothing there.
- The pass renders this surface into a session's own home. That is the case when the surface path or the `last_render` path differs between `Env.renderTarget` and `Env.sharedRenderTarget`. There the `last_render`, selection, provenance and insert records belong to the session while the overlay and list capture stay shared, so a record would mix the two.
- The pass is a capture of another session's edits (`Env.captureOnly`).

**Storing.** A record is stored only after a write that returned no error and no refusal, reported no adoption archive and no first migration, and left every file in point 9 identical in bytes and mode. That proves the render reproduces its own inputs. The boot that first writes a surface therefore stores nothing, the next unchanged boot stores the record, and later boots hit.

**A hit** needs the fingerprint to match. `writeSurfaceThrough` is then not called, the code after it sees a write that archived and migrated nothing, and the lines the recorded write printed are replayed in order ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)). Like the other families, each surface logs whether it hit. An agent's edit changes the file's hash, so it misses and is captured or restored by the normal render.

**Where records live.** They are one map in `.boot-cache.json`, beside the other families, keyed by agent and surface name. `ConfigurePackSurfaces` reads it once and writes it once, after the loop, and drops records of surfaces no pack plans any more. A surface that is planned but not written this pass keeps its record. The other families rewrite the same file, so they must carry this map through. The lock that [§2.10](#210-which-unchanged-boot-work-is-skipped-and-how-cbt-d10) asks for once steps run in parallel covers it too. A corrupt or unreadable record file is a miss.

**What an agent could do with it.** The record is agent-writable, like the other families' records. An agent that forges one could keep its own edit to a managed key across a restart, and could drop or change the replayed lines, until another input changes. Without the gate, the next boot would restore the key. The agent can already edit the file while it runs, so what a forgery adds is lasting past a restart.

**Old copies.** `retireMatchingCopies` ([`surfaceretire.go`](../../internal/entrypoint/surfaceretire.go)) composes a `stateful` surface a second time before it knows whether an old copy exists. It looks for the copies named by `retireIfMatchesRender` first, and composes only when one is there and decodes. A matching copy is still removed, on a hit as well as a miss.

**Why the list is complete.** These reads were checked in the code, so the builder does not need to repeat them:

- The composer, `internal/agentcfg` with its codecs, reads no file, clock or environment variable. Its output depends on its arguments and on tables compiled into the binary, which points 1 to 9 cover.
- `internal/render` adds only the home, the workspace and the paths it resolves (point 4). Its one file read, `HostLeafWrote`, answers a question about the host's own files and is not on this path.
- `logOverlayChange` ([`providerkeys.go`](../../internal/entrypoint/providerkeys.go)) reads the clock and appends to `capture.log`, but only when the overlay changed or a provider key was newly dropped from a captured edit. A write that left the surface file, its `last_render` and its overlay identical had neither. `capture.log` is therefore not an input, and a hit loses no line from it. This follows from reading the code, and the build adds a test for it.

**Rejected alternatives:**

- *Skipping the whole step.* See [§2.10](#210-which-unchanged-boot-work-is-skipped-and-how-cbt-d10).
- *Storing a record after the first successful write.* The state before that write differs from the state after it, so the record could never match, and nothing would yet show that the render settles.
- *Digesting every environment variable, as the `launch_dir` family does.* The layers already hold what the environment decided, so an unrelated variable would only cause misses.

### 2.14 Wake the wait on a keeper when its log grows (`CBT-D14`)

A last session's quit and `yolo stop` both wait for the keeper to end, and print its log as it grows ([`JL-D11`](../reference/jail-keeper.md#JL-D11), [`JL-D25`](../reference/jail-keeper.md#JL-D25)). The wait is `waitForKeeper` ([`keeperstate.go`](../../internal/cli/run/keeperstate.go)). The kernel's word that the keeper's process ended (`keeperExitWatch` in [`keeperexit.go`](../../internal/cli/run/keeperexit.go)) already wakes it at once. While it prints, it also looks at the log every 50 ms (`keeperPoll`). That timer is what goes.

1. **A second event: the log grew.** A **log watch** (a term coined here) is a kernel notification that the keeper's log file was written to: inotify on Linux, and a kqueue file-write event on macOS. Both are reachable from packages the tree already uses, so there is no new dependency. It follows the same shape as `keeperExitWatch`: a channel, a cancel function that is safe to call twice, and a replaceable variable so a test can stand in for the kernel. It carries no data. Several writes may arrive as one event, because the reader always reads to the end of the file.
2. **Order.** The wait arms both watches before its first look at the lock and the log, so nothing written in between is missed.
3. **With both watches armed, a printing wait sleeps until an event.** It wakes on a log write, the keeper's exit, a Ctrl-C, or the 5-second safety look (`keeperRecheck`) that the quiet wait already has.
4. **What decides the end does not change.** "Gone" is still a free liveness lock, read by `probeKeeper`. Both events are only hints. After the lock is seen free, the wait reads the log once more, so the keeper's last lines are printed.
5. **Without a watch it polls as today.** If either watch cannot be armed (no log file yet, a kernel limit, another platform), or the exit event fired while the lock is still held, the wait looks every 50 ms. The 2-minute bound ([`JL-D34`](../reference/jail-keeper.md#JL-D34)) stays.

**What this gains.** Each line appears when it is written instead of up to 50 ms later, and the wait stops waking twenty times a second. It does not make the keeper's own teardown shorter, and the end of the wait was already an event, so no time saving is promised.

**The outcome of the MCP services' final save stays in its own file.** The request asked to fold it into "the final keeper record". The keeper leaves no such record. Its start record is removed when the jail ends cleanly, and that absence is what [`CBT-D8`](#CBT-D8) reads as a clean end. The outcome must outlive the keeper, is bound to one launch's ID, and is published once, so that a partial or foreign file never reads as success ([`mcpteardown.go`](../../internal/cli/run/mcpteardown.go)). The wait already reads it once, after the keeper is gone, with no polling. That order is kept and gets a test.

**Rejected alternatives:**

- *Printing the whole log once, at the end.* It needs no log watch, but a slow teardown would then show nothing while it runs, which [`JL-D11`](../reference/jail-keeper.md#JL-D11) exists to prevent.
- *Waiting by blocking on the liveness lock.* The waiter would hold the lock for an instant when it came free, and a new launch or another reader could take that for a live keeper.
- *Keeping the start record and adding the outcome to it.* Every reader that takes a missing start record as a clean end would have to change, to save one small file read.

### 2.15 Skip the container stop when the container has already ended (`CBT-D15`)

`endJail` ([`keeper.go`](../../internal/cli/run/keeper.go)) runs the runtime's `stop` whenever its caller asks for one. When the keeper learns first that the container ended, its main loop already asks for none. The gap is a container that ends at the same moment as the last quit or a signal, or while the moved-`.yolo` rescue runs.

1. **"Confirmed ended" has one meaning:** the channel `watchContainer` returns is closed. On Podman that means `podman wait` answered, or failed while the runtime listed no container of the name. On either runtime it also means the main process's client exited and a probe then found no running container of the name.
2. **These are not confirmation:** the client's exit alone (`k.jm.exited`), because a killed client leaves the container running, and a probe that could not answer ([`JL-P3`](../reference/jail-keeper.md#JL-P3)).
3. **The check.** The keeper keeps that channel. `endJail` looks at it once, without waiting, after the rescue and just before the stop. Closed means skip. Open, or never armed because the jail ended before it was ready, means stop as today.
4. **A skipped stop is not recorded as one.** The keeper writes no stop reason, because it did not end the container. It calls `explainUnrecordedEnd` instead, as the main loop does for a container that ended by itself. It logs that the container had already ended, and there is no `keeper.stop_jail` span.
5. **Everything after the stop is unchanged.** `confirmGone` still runs, and still removes a stopped leftover. Host processes still stop beside it ([`CBT-D7`](#CBT-D7)).

**What this gains.** It is a rare case. On an ordinary last quit the container is still running and has to be stopped, so the usual cost of `keeper.stop_jail` stays.

**Rejected alternative:** *asking the runtime just before every stop.* It adds a `podman ps` to every ordinary quit to save a `stop` on a rare one.

### 2.16 Capture only the config files that changed (`CBT-D16`)

Each teardown records edits made to composed config files in the jail, so `yolo config diff` shows them ([E3 config capture](../reference/jail-keeper.md#terms)). Today that composes and rewrites the capture files of every such surface, edited or not.

1. **A surface is dirty when its file differs, byte for byte, from yolo's last render of it.** Both are files the capture already reads. The host compares them at teardown, after both reads and before it composes. Equal means the surface is skipped and none of its files is written. Different means it is captured as today.
2. **No marker file is written.** The edits happen inside the jail, so only something in the jail could write a marker. An agent that edits a file directly would not write one, and a missing marker would hide a real edit from `yolo config diff`.
3. **E3 still runs on every teardown and is still not an option to turn on.** It looks at every surface each time, on every backend that runs it. Only work that finds no edit is left out. The on-demand `yolo config capture` does not change.
4. **Nothing is lost by a skip.** With equal files there is no edit to record. The capture also tidies older entries in its store, and drops ones the agent's provider selection now decides. The next boot's render does the same with more information, so on a skip that waits for the next boot.
5. **The agent gains nothing.** It can already write both files. If it makes them equal, today's capture finds no edit either.
6. **Doubt means today's path.** A missing surface or last render, a link, or a read error behaves as it does now.

**Rejected alternatives:**

- *A marker written by the entrypoint or a file watcher in the jail.* See point 2.
- *Comparing sizes and modification times.* An agent can set them, and a same-size edit within the clock's resolution would be missed.

Part of the request is already in the tree and needs no change: the 2-second stop grace ([`CBT-D7`](#CBT-D7)), the 1,500 ms bound on the keeper's Window A query ([`CBT-D8`](#CBT-D8)), and that query's `--since`, which is the start time of the timing recorder (`attributeWindowA` in [`perfevents.go`](../../internal/cli/run/perfevents.go)).

**Tests.** All are driven by events, with the poll and recheck intervals set to an hour so that only the event can end the wait:

- A line written to the log is printed on a log-watch event, and the wait ends on the exit event. Each platform's real log watch fires on an append and is released by its cancel. With no log watch the wait still polls.
- The MCP outcome is read only after the keeper is gone.
- `endJail` runs no stop when the container is confirmed ended, and one stop when only the client exited, when the probe could not answer, or when nothing was armed.
- An unedited surface leaves its capture files untouched, an edited one is captured, and a mix captures only the edited one. This runs through the teardown hook, so removing the comparison fails it.

---

## 3. Non-goals and forbidden behavior

- **Do not weaken [`A12`](../reference/jail-home.md#why-its-this-way) refusal collection or [`FS-D10`](../reference/pack-system.md#FS-D10) darwin early-stop.** Every container boot step still runs so one boot reports all problems; `bootDarwin` remains serial.
- **Do not break inode preservation or mount-anchor safety (`fsx.go`).** Every write to a bind-mounted file uses `WriteInPlace` (never temp+rename); anchor directories are never unlinked.
- **Do not guess through symlinks.** `WriteInPlaceIfChanged`, `syncAnchorDir`, and `bootcache.go` must use `os.Lstat` and treat symlinks as non-matching regular files.
- **Do not trust agent-writable cache files without verifying outputs (`CBT-D5`).** Every boot-cache hit must verify regular-file `Lstat`, permissions, and content hashes on disk and replay all recorded disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)).
- **Do not delete `socketsDir`, pack trees, or home skeletons before confirming container absence ([`HSD-1`](../reference/jail-home.md#why-its-this-way), [`OQ-PK2`](../reference/pack-system.md#oq-pk2), [`JL-D28`](../reference/jail-keeper.md#JL-D28)).**
- **Do not add sleep-based or elapsed-time-bound tests.** Every concurrency, barrier, cache, and teardown test must use channels, barriers, and injected fakes/clocks per [AGENTS.md](../../AGENTS.md#testing--workflow).
- **Do not change `flake.nix`, `imageIdentity`, CLI flags, or user config schemas.**

---

## 4. Decision Ledger

All `CBT-D*` rows below are **designer's decisions** grounded in standing repository invariants and an operator's request: [`item-idea-f33eac3c42.txt`](../intake/item-idea-f33eac3c42.txt) for `CBT-D1`–`CBT-D8`, and a later filed request drawn from [`startup-trace-audit.md`](../research/startup-trace-audit.md) for `CBT-D9`–`CBT-D13`, and a third drawn from the same audit for `CBT-D14`–`CBT-D16`. None is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CBT-D1"></a>`CBT-D1` | **Designer's decision (reversible by owner):** Partition `bootContainer` in `runSteps` into Serial Spine A (all seven `e.Vars`/`os.Setenv` mutators + `b.jailPacks()`), a 5-lane Parallel Wave over step-scoped `*Env` views with panic recovery, and a Final Serial Barrier that flushes buffered logs/failures in canonical `bootSteps()` order before `run_pack_boot_checks`, `report_egress`, and `probe_service_reachability`; keep `bootDarwin` serial. | 2026-12-11 | [§2.1](#21-declarative-parallel-container-boot-lanes-behind-a-frozen-env-spine-cbt-d1) | No |
| <a id="CBT-D2"></a>`CBT-D2` | **Designer's decision (reversible by owner):** Record explicit per-step durations on `perfEntry`, emit them in the `+%.3fs` column with monotonic `elapsed` in `~/.yolo-perf.log`, and teach `parseJailPerfMark` and `perf.StepsFromMarks` (`ForeignMark.Dur`/`HasDur`) to use explicit durations when present while falling back to `m.At - prev` for legacy logs. | 2026-12-11 | [§2.2](#22-explicit-per-step-durations-in-perflog-and-containerboot-spans-cbt-d2) | No |
| <a id="CBT-D3"></a>`CBT-D3` | **Designer's decision (reversible by owner):** Memoize `LoadJailPacks(e)` on `*Env` (keyed by pack root, workspace, and repo instructions; populated once from `bootRun.jailPacks()`) and memoize `ResolveNodeForFloor` per boot pass so pack parsing runs once instead of 10+ times and Node-floor probes run once per distinct floor. | 2026-12-11 | [§2.3](#23-single-load-pack-caching-on-env-and-per-boot-resolvenodeforfloor-memoization-cbt-d3) | Yes (`17996420f`) |
| <a id="CBT-D4"></a>`CBT-D4` | **Designer's decision (reversible by owner):** Add `WriteInPlaceIfChanged` / `writeExecutableIfChanged` (using `os.Lstat`, regular-file, mode, and byte checks) and convergent `syncAnchorDir` to replace destructive `resetAnchorDir` + unconditional rewrites across shims, launchers, bashrc, bootstrap, venv-precreate, and MCP wrappers while preserving inodes and mount anchors. | 2026-12-11 | [§2.4](#24-convergent-anchor-directory-sync-and-content-checked-in-place-writes-cbt-d4) | Yes (`17996420f`) |
| <a id="CBT-D5"></a>`CBT-D5` | **Designer's decision (reversible by owner):** Add a fail-closed input-digest cache (`bootcache.go`) for the `launch_dir` and `ca_bundle` artifact families that verifies on-disk regular-file `Lstat`, mode, and SHA-256 hashes, ensures no unexpected extra files exist, replays recorded disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), and falls back cleanly to full generation on any mismatch or error. | 2026-12-11 | [§2.5](#25-fail-closed-boot-artifact-digest-cache-for-unchanged-warm-restarts-and-session-passes-cbt-d5) | In the tree at `05488d63c` (`bootcache.go`, both families) |
| <a id="CBT-D6"></a>`CBT-D6` | **Designer's decision (reversible by owner):** Unify `keeper.confirmGone()`'s two `podman ps` calls into one tri-state `probeContainerState` call with short initial backoff (`50ms` → `100ms` → `200ms`, 15s cap), and forward the keeper's proven-absent probe into `teardownAfterExit` → `stopLoopholesWithProbe` (keeping the non-blocking workspace relaunch lock) to eliminate the redundant post-`confirmGone` `podman ps`. | 2026-12-11 | [§2.6](#26-single-call-confirmgone-probe-and-probe-reuse-in-keeper-teardown-cbt-d6) | Yes (`0fbd15d3b`) |
| <a id="CBT-D7"></a>`CBT-D7` | **Designer's decision (reversible by owner):** Overlap `cleanupPortForwarding` and host-service process stops with `keeper.stop_jail` + `confirmGone()` (after `rescueIfMoved()`, while gating `socketsDir` removal, `forgetGoneContainer`, [E3 config capture](../reference/jail-keeper.md#terms), and `recordWindowA` strictly after `confirmGone()`), and tighten `TeardownStopTimeoutSeconds` from `5` to `2` seconds for hold-main stops. | 2026-12-11 | [§2.7](#27-overlap-host-serviceport-forward-shutdown-with-keeperstop_jail-and-tighten-hold-main-stop-grace-cbt-d7) | Yes (`0fbd15d3b`) |
| <a id="CBT-D8"></a>`CBT-D8` | **Designer's decision (reversible by owner):** Skip `yolo stop`'s trailing `stopContainerGone` probe when `FinishStop` confirmed a clean keeper drain, cap keeper-side `attributeWindowA` at `1500ms`, and record that Podman/conmon's internal `died` → `remove` teardown (`podman_teardown`) is out of `yolo-jail` scope beyond eliminating self-inflicted Podman DB-lock contention. | 2026-12-11 | [§2.8](#28-trim-redundant-yolo-stop-re-probe-keep-non-reporting-recordwindowa-off-the-terminal-tail-and-state-the-podman_teardown-boundary-cbt-d8) | Yes (`0fbd15d3b`) |
| <a id="CBT-D9"></a>`CBT-D9` | **Designer's decision, from an operator request (reversible by owner):** Share one in-memory inventory, keyed by directory, across `launchDirDigest` and the steps from `generate_shims` to `assert_required_bins`. Each caller keeps its own search path, and directories the boot writes are always checked live. | 2027-01-01 | [§2.9](#29-one-directory-inventory-for-the-launcher-chain-cbt-d9) | Yes (`0a5199b1c`) |
| <a id="CBT-D10"></a>`CBT-D10` | **Designer's decision, from an operator request (reversible by owner):** Add a fail-closed `ld_cache` family that restores a saved `/run/ld.so.cache` and runs `ldconfig` only when its inputs change. For `configure_pack_surfaces`, skip unchanged file writes and always run the step; its "always run the render" is amended by [`CBT-D13`](#CBT-D13). | 2027-01-01 | [§2.10](#210-which-unchanged-boot-work-is-skipped-and-how-cbt-d10) | In the tree (`2e9a27b60`, `f06220b14`); digest text in [§2.10](#210-which-unchanged-boot-work-is-skipped-and-how-cbt-d10) not yet updated |
| <a id="CBT-D11"></a>`CBT-D11` | **Designer's decision, from an operator request (reversible by owner):** In the container's provisioning stage, skip `mise install` and the bootstrap script only when their digests match and the tools, programs and Node floors they guarantee are proven present again. Never skip on a hash alone. | 2027-01-01 | [§2.11](#211-skip-a-proven-mise-install-and-bootstrap-in-the-containers-provisioning-stage-cbt-d11) | Yes (`71c2cc669`) |
| <a id="CBT-D12"></a>`CBT-D12` | **Designer's decision, from an operator request (reversible by owner):** The Python environment script looks for a `venv` declaration before it starts mise or Python, and exits when there is none. | 2027-01-01 | [§2.12](#212-skip-the-python-environment-step-when-nothing-declares-one-cbt-d12) | Yes (`71c2cc669`) |
| <a id="CBT-D13"></a>`CBT-D13` | **Designer's decision, from an operator request (reversible by owner):** In `renderPlannedSurface`, skip one surface's `writeSurfaceThrough` call when a fingerprint of everything it reads is unchanged, and replay the lines it printed. Store a record only after a write that changed nothing; any doubt renders normally. Amends `CBT-D10`'s "always run the render"; the step itself still runs. The record is agent-writable, so a forged one could keep an agent's edit to a managed key across a restart. `retireMatchingCopies` looks for an old copy before it composes. | 2027-01-01 | [§2.13](#213-skip-one-pack-surfaces-compose-and-write-when-its-fingerprint-is-unchanged-cbt-d13) | No |
| <a id="CBT-D14"></a>`CBT-D14` | **Designer's decision, from an operator request (reversible by owner):** A wait that prints the keeper's log wakes on a kernel notification that the log grew, or on the keeper's exit, instead of looking every 50 ms. The free liveness lock still decides the end, and a watch that cannot be armed means polling as today. The outcome of the MCP services' final save stays in its own file, read once after the keeper is gone. | 2027-01-01 | [§2.14](#214-wake-the-wait-on-a-keeper-when-its-log-grows-cbt-d14) | No |
| <a id="CBT-D15"></a>`CBT-D15` | **Designer's decision, from an operator request (reversible by owner):** `endJail` skips the runtime's `stop` when the channel `watchContainer` returns is already closed. The client's exit alone, or a probe that could not answer, is not confirmation. `confirmGone` still runs. | 2027-01-01 | [§2.15](#215-skip-the-container-stop-when-the-container-has-already-ended-cbt-d15) | No |
| <a id="CBT-D16"></a>`CBT-D16` | **Designer's decision, from an operator request (reversible by owner):** Config capture at teardown skips a surface whose file equals yolo's last render byte for byte. The host makes the comparison, and no marker file is written. E3 capture still runs on every teardown. | 2027-01-01 | [§2.16](#216-capture-only-the-config-files-that-changed-cbt-d16) | No |

---

## 5. Queue hand-off

`CBT-D9`, `CBT-D11`, and `CBT-D12` are built, and the code for `CBT-D10` is in the tree. `CBT-D13` is not built. The filed request that asked for all five carries what remains, so they have no entry here: `CBT-D13`, and bringing the `ld_cache` digest description in [§2.10](#210-which-unchanged-boot-work-is-skipped-and-how-cbt-d10) in line with the code.

`CBT-D14`, `CBT-D15`, and `CBT-D16` are not built. None of them needs another, so the filed request that asked for them is to be split into one part for each. The parts carry them, so they have no entry here either.

### Add parallel container boot lanes and per-step timing

Every container boot currently runs all forty-two entrypoint steps one after another, even though independent work such as building the shared library cache, walking the durable directory, generating launchers and shell scripts, rendering pack surfaces, and starting in-jail daemons have no dependency on one another once the environment and package farm are ready. Because the boot log and performance recorder also assume serial execution, simply spawning goroutines would scramble log output and distort step durations. Running independent container boot lanes in parallel behind a frozen environment spine while flushing logs in canonical order and recording explicit per-step durations cuts boot latency down to the critical path without changing observable boot behavior.

- **Outcomes:**
  - Execute independent container boot lanes concurrently after environment-mutating steps finish, while keeping the macOS non-VM bootstrap serial.
  - Buffer per-step warnings, notes, and failures during parallel lanes and flush them in canonical boot order so logs and refusals stay deterministic.
  - Record each step's own duration in the jail performance log and foreign-span parser so overlapping steps report accurate timings without breaking legacy logs.
- **Agent Details:**
  - **Ref:** [`docs/design/container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md) (`CBT-D1`, `CBT-D2`), [`docs/design/container-boot-and-teardown-perf-plan.md`](container-boot-and-teardown-perf-plan.md).
  - **Where:** `internal/entrypoint/bootsteps.go`, `internal/entrypoint/bootsteps_test.go`, `internal/entrypoint/env.go`, `internal/entrypoint/boot.go`, `internal/entrypoint/bootparallel_test.go` (new), `internal/perf/foreign.go`, `internal/perf/foreign_test.go` (new), `internal/cli/run/jailperf.go`, `internal/cli/run/jailperf_test.go`. This item is code-only and does not edit `docs/design/container-boot-and-teardown-perf.md`; frontmatter `next:`, `**Status:**`, and the `CBT-D1`/`CBT-D2` Decision Ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -race -short -timeout 120s ./internal/entrypoint ./internal/perf ./internal/cli/run -run 'Test.*Boot|Test.*StepsFromMarks|Test.*JailPerf|Test.*Parallel'`; event-driven barrier tests (zero sleeps) asserting two parallel lanes overlap concurrently, outputs/warnings/failures flush in canonical `bootSteps()` order, [`A12`](../reference/jail-home.md#why-its-this-way) still runs every step on failure, `bootDarwin` remains serial, `TestTheContainerBootRunsItsStepsInOrder` and `TestTheContainerPerfLogKeepsItsLabels` pass unchanged, and `parseJailPerfMark` / `StepsFromMarks` honor explicit step durations while falling back to cumulative deltas on legacy logs.

<!-- tillr: item id="item-build-container-boot-parallelism" seat="build" paths="internal/entrypoint/bootsteps.go,internal/entrypoint/bootsteps_test.go,internal/entrypoint/env.go,internal/entrypoint/boot.go,internal/entrypoint/bootparallel_test.go,internal/perf/foreign.go,internal/perf/foreign_test.go,internal/cli/run/jailperf.go,internal/cli/run/jailperf_test.go" from="item-idea-f33eac3c42" prose="2" -->

- **c1:** `runSteps` in `internal/entrypoint/bootsteps.go` executes `bootContainer` in three phases — Serial Spine A (all seven `e.Vars`/`os.Setenv` mutators plus `b.jailPacks()`), a 5-lane Parallel Wave over isolated step-scoped `*Env` views with panic recovery, and a Final Serial Barrier flushing outputs/failures in canonical `bootSteps()` order before `run_pack_boot_checks`, `report_egress`, and `probe_service_reachability` — while keeping `bootDarwin` serial (`CBT-D1`).
- **c2:** All existing boot-table and ordering tests (`TestTheContainerBootRunsItsStepsInOrder`, `TestTheMacosUserBootRunsItsStepsInOrder`, `TestTheContainerPerfLogKeepsItsLabels`, and pairwise ordering pins) pass unchanged, and `go test -race` reports zero data races across parallel container boot lanes (`CBT-D1`).
- **c3:** `perfLog` in `internal/entrypoint/boot.go` records explicit per-step durations and emits monotonic `elapsed` with explicit `+%.3fs` step durations in canonical order; `parseJailPerfMark` in `internal/cli/run/jailperf.go` and `perf.StepsFromMarks` in `internal/perf/foreign.go` use `ForeignMark.Dur` when present and fall back to `m.At - prev` on legacy logs (`CBT-D2`).
- **c4:** Event-driven tests in `internal/entrypoint/bootparallel_test.go`, `internal/perf/foreign_test.go`, and `internal/cli/run/jailperf_test.go` (using barriers/channels, zero sleeps) verify real lane overlap, deterministic canonical flush order, [`A12`](../reference/jail-home.md#why-its-this-way) failure collection across lanes, panic recovery, and explicit-duration vs. legacy foreign-step parsing (`CBT-D1`, `CBT-D2`).

### Add boot pack sharing and convergent artifact caching

On warm container starts and hold-main session passes, the entrypoint currently re-parses the entire staged pack tree ten separate times, re-probes Node runtime floors for every program, and deletes and rewrites every generated shim, launcher, shell script, and wrapper on persistent workspace storage even when nothing changed. Under concurrent launches or slow host filesystems, that redundant parsing and metadata churn turns launcher generation into a multi-second bottleneck. Sharing loaded packs and Node-floor resolutions across the boot, converging files in place without destructive directory clears, and adding a fail-closed digest cache for unchanged artifact families eliminates that waste while staying tamper-proof against agent-writable storage.

- **Outcomes:**
  - Load the staged pack tree once per boot pass and memoize Node-floor resolution so downstream generators stop repeating disk parses and interpreter probes.
  - Replace destructive directory clears and unconditional file rewrites with content-checked in-place convergence that preserves bind-mount inodes and never follows symlinks.
  - Skip regenerating unchanged launcher, shim, and CA bundle artifacts via a fail-closed digest cache that verifies on-disk file hashes and replays all non-suppressible disclosures.
- **Agent Details:**
  - **Ref:** [`docs/design/container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md) (`CBT-D3`, `CBT-D4`, `CBT-D5`), [`docs/design/container-boot-and-teardown-perf-plan.md`](container-boot-and-teardown-perf-plan.md).
  - **Where:** `internal/entrypoint/env.go`, `internal/entrypoint/packsurfaces.go`, `internal/entrypoint/nodefloor.go`, `internal/entrypoint/fsx.go`, `internal/entrypoint/helpers.go`, `internal/entrypoint/shims.go`, `internal/entrypoint/launchwrapper.go`, `internal/entrypoint/shell.go`, `internal/entrypoint/mcp_wrappers.go`, `internal/entrypoint/catrust.go`, `internal/entrypoint/bootcache.go` (new), `internal/entrypoint/bootcache_test.go` (new), `internal/entrypoint/launcherdir_test.go`, `internal/entrypoint/floorlaunchers_test.go`. This item is code-only and does not edit `docs/design/container-boot-and-teardown-perf.md`; frontmatter `next:`, `**Status:**`, and the `CBT-D3`–`CBT-D5` Decision Ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/entrypoint ./internal/cli/check`; tests asserting: `LoadJailPacks(e)` parses the pack tree once across all generators in one boot pass and reloads when `YOLO_PACK_ROOT` or `YOLO_REPO_INSTRUCTIONS` changes; `ResolveNodeForFloor` runs once per distinct floor per boot; `WriteInPlaceIfChanged` and `syncAnchorDir` skip writes/chmods on identical regular files (preserving inode and mtime), replace symlinks without mutating targets, and prune only stale files; `bootcache.go` hits when inputs and on-disk hashes match, replays recorded warnings/disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), and fails closed to full regeneration on tampered content, extra files, symlinks, or corrupt cache JSON; and `TestThePreflightRunsEveryBootGenerator` in `internal/cli/check` remains green.

<!-- tillr: item id="item-build-container-boot-artifact-cache" seat="build" paths="internal/entrypoint/env.go,internal/entrypoint/packsurfaces.go,internal/entrypoint/nodefloor.go,internal/entrypoint/fsx.go,internal/entrypoint/helpers.go,internal/entrypoint/shims.go,internal/entrypoint/launchwrapper.go,internal/entrypoint/shell.go,internal/entrypoint/mcp_wrappers.go,internal/entrypoint/catrust.go,internal/entrypoint/bootcache.go,internal/entrypoint/bootcache_test.go,internal/entrypoint/launcherdir_test.go,internal/entrypoint/floorlaunchers_test.go" from="item-idea-f33eac3c42" prose="2" -->

- **c1:** `LoadJailPacks(e)` caches the loaded `[]*packload.Pack` on `*Env` keyed by `(YOLO_PACK_ROOT, WorkspaceDir, YOLO_REPO_INSTRUCTIONS)` (populated once by `bootRun.jailPacks()`), and `ResolveNodeForFloor` memoizes distinct floor lookups per boot pass without breaking standalone `yolo check` or test hooks (`CBT-D3`).
- **c2:** `WriteInPlaceIfChanged` / `writeExecutableIfChanged` (using `os.Lstat`, regular-file, permission, and byte comparison) and convergent `syncAnchorDir` replace destructive `resetAnchorDir` and unconditional writes across shims, launchers, bashrc, bootstrap, venv-precreate, and MCP wrappers, preserving bind-mount inodes, mount anchors, and no-symlink-guessing invariants (`CBT-D4`).
- **c3:** `internal/entrypoint/bootcache.go` implements a fail-closed input-digest cache for the `launch_dir` and `ca_bundle` artifact families that verifies every output file via `os.Lstat`, mode, and SHA-256 hash plus absence of unexpected files, replays recorded warnings/disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), and falls back cleanly on any mismatch, tampering, or I/O error (`CBT-D5`).
- **c4:** Unit tests in `internal/entrypoint/bootcache_test.go`, `internal/entrypoint/launcherdir_test.go`, `internal/entrypoint/floorlaunchers_test.go`, and `internal/cli/check` verify single-parse pack caching, floor memoization, zero-write convergence on unchanged artifacts, fail-closed cache invalidation on tampering/extra files/symlinks, disclosure replay, and `TestThePreflightRunsEveryBootGenerator` (`CBT-D3`, `CBT-D4`, `CBT-D5`).

### Prevent redundant Podman probes and serial keeper teardown

When the last session leaves a Podman container jail or the user runs `yolo stop`, the keeper currently waits for `podman stop` and a two-command `podman ps` confirmation loop to finish before sending shutdown signals to host services and port forwards, then runs another redundant `podman ps` check inside the teardown chain that competes with the Window A event query for Podman's database lock. On `yolo stop`, the CLI runs yet another container-existence check even after the keeper already confirmed the container gone. Unifying the container state probe, reusing the keeper's proven-absent result, overlapping host process shutdown with container stop, and tightening the hold-main stop grace removes those extra Podman round-trips and serial waits without weakening cleanup safety.

- **Outcomes:**
  - Replace the two-command container confirmation poll with a single tri-state runtime state probe using short initial backoff, and reuse that proven-absent result in keeper teardown instead of running a duplicate probe.
  - Overlap host-service and port-forward process shutdown with container stop while keeping directory removal, tracking cleanup, and config capture gated strictly after confirmed absence.
  - Tighten the hold-main container stop grace to two seconds, cap keeper-side Window A event queries at 1.5 seconds, and skip the redundant trailing existence probe in `yolo stop` after a clean keeper drain.
- **Agent Details:**
  - **Ref:** [`docs/design/container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md) (`CBT-D6`, `CBT-D7`, `CBT-D8`), [`docs/design/container-boot-and-teardown-perf-plan.md`](container-boot-and-teardown-perf-plan.md).
  - **Where:** `internal/cli/run/keeper.go`, `internal/cli/run/lifecycle.go`, `internal/cli/run/run.go`, `internal/cli/run/loopholesruntime.go`, `internal/cli/run/keeperspawn.go`, `internal/cli/run/perfevents.go`, `internal/cli/run/keeperconfirm_test.go`, `internal/cli/run/timingspans_test.go`, `internal/cli/stop.go`, `internal/cli/stop_test.go`. This item is code-only and does not edit `docs/design/container-boot-and-teardown-perf.md`; frontmatter `next:`, `**Status:**`, and the `CBT-D6`–`CBT-D8` Decision Ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/cli/run ./internal/cli -run 'Test.*Keeper|Test.*Teardown|Test.*ConfirmGone|Test.*Stop|Test.*ReapingAnOrphan|Test.*WindowA'`; event-driven tests (barriers/fakes, zero sleeps) asserting: `confirmGone()` issues one state probe per attempt (handling `absent`, `running`, `stopped` + `rm --force`, `unknown`), `endJail` reuses proven-absent state so `stopLoopholesWithProbe` issues zero duplicate `podman ps` while still taking the non-blocking relaunch lock (and non-keeper callers still probe), host-service and socat stops overlap `stopJail` while `socketsDir` removal and `captureConfigOnTerminate` wait for `confirmGone()`, `TeardownStopTimeoutSeconds == 2`, keeper-side `attributeWindowA` uses the `1500ms` timeout, and `yolo stop` skips `stopContainerGone` only after a confirmed clean keeper drain while keeping it for unkept/forced/timeout paths.


