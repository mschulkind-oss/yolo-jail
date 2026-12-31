---
title: Startup Trace Performance & Coverage Audit
type: research
status: active
date: 2026-12-31
---

# Startup Trace Performance & Coverage Audit

An exhaustive line-by-line audit of `yolo-jail` startup, boot, build, and teardown traces as of December 31, 2026 (`HEAD` `c494e198c`). Every timed span, recorded boot step, and uninstrumented gap observed in live host and in-jail traces is mapped to its production Go source, analyzed for root-cause cost, and paired with concrete optimization or instrumentation proposals.

## Corpus & Methodology

Two live trace corpora were mined and reconciled against the current repository tree:

- **Host trace corpus** (`/ctx/host-yolo-logs/traces`): **50 non-empty trace directories** (newest December 31, 2026) containing **197 unique timed spans** (**148** `start`/`end` spans + **49** `record` spans across `launcher`, `keeper`, `fork_build`, `background_advance`, and 7 `host_service_*` lanes), 11 unique mark names, and 16 non-`background_advance` launch timelines.
- **Jail-local trace corpus** (`/home/agent/.local/share/yolo-jail/logs/traces`): **29 trace directories** (up to December 27, 2026) containing **143 unique timed spans**, exposing additional nested-jail tails (`capture.jail` 51.1 s, `launch.refresh_host_shared` 17.5 s, `launch.record_context.config_changes` 7.5 s, `keeper.check_plan.load_pack_tree` 6.3 s).

In the tables below:

- **Span** (`k: "start"` + `k: "end"`): a bracketed wall-clock interval emitted by `internal/perf`.
- **Record** (`k: "record"`): a single pre-measured duration appended after the fact (used for `container.boot.*`, `container.provision`, `process.*`, `keeper.pre_collector`, and `shutdown.window_a.*`).
- **Gap**: a contiguous wall-clock interval (> 5 ms) on the launcher lane where no child span (excluding the outer `invocation` wrapper and post-startup `launch.run_with_proxy`) is active.
- All durations are in **milliseconds (ms)** unless labeled `s`. `n` is the number of closed occurrences across the host corpus. Savings estimates are conservative engineering ranges, not post-change benchmarks.

---

## Executive Summary & Critical Paths

### Current Dec 31 Critical Paths

**Warm fresh launch (`733.7–1,812.7 ms` to `launch.run_with_proxy`):**

| Trace | `to_proxy` | Exact Critical Chain |
|---|---:|---|
| `1dc8448a782b` | **733.7 ms** | `probe.config` (26.7 ms) → `probe.runtime` (214.0 ms) → skew/pin/home (32.5 ms) → `stage_packs` (134.1 ms) → gate/attach/reap/approval (55.6 ms) → Region B (110.3 ms) → commit/briefing/keeper plan (118.0 ms) |
| `c07b4b0ba113` | **1,276.0 ms** | `probe.config` (35.9 ms) → `probe.runtime` (251.6 ms) → skew/pin/home (34.4 ms) → `stage_packs` (656.7 ms) → gate/approval (33.9 ms) → Region B (146.9 ms) → commit/briefing/keeper plan (67.8 ms) |
| `b2cee26a4e04` | **1,812.7 ms** | `probe.config` (23.9 ms) → `probe.runtime` (**1,263.0 ms**) → skew/pin/home (28.3 ms) → `stage_packs` (142.1 ms) → gate/approval (62.4 ms) → Region B (131.2 ms) → commit/briefing/keeper plan (124.0 ms) |

**Fork-build launch (`28.4 s` representative, `28–158.9 s` tail):**

In `0ffaa696c153` (**28,437.8 ms** to proxy): `probe.config` (622.7 ms) → `probe.runtime` (235.6 ms) → `refresh_configured_packs` (**2,801.9 ms**) → `stage_packs` (515.0 ms) → pins/context/artifacts/materialize/skills/auto-capture (**3,322 ms + 591 ms uninstrumented gap**) → Region B dominated by `launch.fork_builds` (**17,091.5 ms** across 4 sealed child jails; `auto_load_image` overlapped only 135.6 ms) → post-fork commit/briefings/assembly/keeper (883.2 ms).

### Reconciliation Against Existing Perf Designs

- **Shipped & working:** `startupDAG` / Region B (`internal/cli/run/startupregions.go`) already overlaps `FORK`, `PREFIX`, `PLAN`/`IMG`, `PRUNE`, and `MISE`; `housekeeping.slot` is detached post-ready (off `to_proxy`); `launch.start_loopholes` spawns host daemons concurrently (`internal/cli/run/loopholesruntime.go:730+`) with deterministic refusal ordering; warm-attach fast-path receipt hits take `0.1 ms` p50; container teardown `CBT-D6`–`CBT-D8` are landed.
- **Unbuilt or incomplete:**
  1. `launch.refresh_configured_packs` is still serialized after runtime/home/attach fallthrough instead of running as a Region A DAG peer (`concurrent-startup-dag.md`).
  2. `materialize_packs`, `prepare_fresh_skills`, `settings_preflight`, and `auto_capture` remain serialized in front of Region B instead of overlapping or sharing one staged snapshot.
  3. Container boot optimizations `CBT-D1`, `CBT-D2`, and `CBT-D5` (`container-boot-and-teardown-perf.md`) remain unbuilt; `report_durable_dir`, `generate_shims`, `configure_pack_surfaces`, and `generate_agent_launchers` still execute synchronously on every boot.
  4. `startup-tracing.md` still has coverage gaps around container spawn-to-entrypoint handoff, fork-slot planning, and process exit/empty-lane handling.

---

## 1. Trace Coverage & Uninstrumented Gap Audit

### 1.1 Every Observed Uninstrumented Launcher Gap (> 5 ms)

| Gap (`before -> after`) | n | Avg (ms) | Max (ms) | Root Cause & Exact Source | Fix |
|---|---:|---:|---:|---|---|
| `container.boot.probe_service_reachability -> attach.why_the_jail_ended` | 7 | 10,133.7 | 38,629.4 | **Not a startup bug** — this is live agent session lifetime between boot completion and session quit (`internal/entrypoint/boot.go:933-946`, `internal/cli/run/run.go:4020-4048`). | Emit an explicit `session.active` span/mark so session lifetime never appears as an uninstrumented gap. |
| `launch.await_container_spawned -> container.boot.hydrate_user_env` | 15 | **1,356.6** | **5,134.4** | `await_container_spawned` closes on keeper's `spawned` callback (`run.go:3865-3884`, `keeper.go:691-693`), before Podman finishes exec scheduling and before PID 1 finishes `applyIOPriority`, hangup/session-gate checks, read-only mount check, `EnvFromOS`, trace open, and boot-log attach (`internal/entrypoint/boot.go:796-933`). | Add `entrypoint.main_started`, `entrypoint.pre_boot` (covering I/O priority, session gate, `EnvFromOS`, trace/log open) and split `container.create` into `runtime_start` vs. `pid1_ready`. |
| `launch.fork_builds.exact_lookup -> preparation.check_slot` | 1 | **2,467.1** | **2,467.1** | Batch planning, candidate sorting, pool construction, and action scheduling between exact cache lookups and check-slot admission (`internal/cli/buildpool.go:1116-1148`, `internal/cli/run/buildslot.go:138-164`). | Add `launch.fork_builds.plan_batch` and `dag.build_slot.queue`. |
| `launch.auto_capture -> launch.fork_builds` / `.exact_lookup` | 7 | **1,215.9** | **1,464.6** | `prepareTapPrograms` (unspanned, `run.go:2811-2825`), fork-slot preflight/planning, and Region B DAG setup (`run.go:2803-2879`, `buildslot.go:138-164`). | Add `launch.prepare_tap_programs` and `launch.prepare_fork_plan`. |
| `launch.auto_capture -> launch.probe_store_prune` | 3 | **659.2** | **682.4** | Same serial tap/fork pre-Region-B work delaying DAG Region B start (`run.go:2803-2950`). | Move `PRUNE`/`MISE` DAG start ahead of tap/fork planning (no dependency). |
| `launch.stage_packs -> launch.check_config_changes` | 5 | **136.9** | **157.2** | Interstitial orchestration between staging end and config-change check: pack-pin prep, channel/grant/daemon setup, orphan reap, and keeper probe (`run.go:690-720`, `2505-2512`). | Span remaining interstitial glue (`launch.pack_pin_merge`, `launch.pre_gate_setup`). |
| `launch.build_keeper_plan -> launch.keeper_write_plan` | 2 | 33.2 | 60.6 | Keeper-plan disclosure, `holdSessionLock`, plan mutation, `snapshotJailPerf`, `run_with_proxy` setup, jail-source registration, and mount-source collection (`run.go:3787-3865`). | Add `launch.prepare_keeper_handoff`. |
| `launch.retire_jail_venv -> launch.prepare_ws_state` | 3 | 16.8 | 17.7 | `recordCurrentImage`, `commitHome`, live-files preparation, and pack-live anchoring (`run.go:2980-3031`). | Add `launch.record_current_image`, `launch.commit_home`, `launch.prepare_live_files`. |
| `launch.cache_relocations -> launch.host_cas_alias` | 2 | 9.9 | 13.8 | Interstitial relocation/store wiring (`run.go:3165-3221`). | Span if >5 ms persists; otherwise fold into `launch.host_storage_bindings`. |
| `process.pre_collector -> process.parse_run_args` | 6 | 9.2 | 11.7 | Front-door CLI dispatch, default `Options` construction, and `runRun` entry (`internal/cli/commands.go:1504-1556`). | Record `process.dispatch` at earliest `main()` entry. |
| `launch.probe_keeper -> launch.refresh_configured_packs`, `probe.runtime -> source_skew`, `stage_jail_grant -> mint_broker_certs` | 17 | 7–10 | 9–12 | Small unspanned control-flow glue between adjacent phases. | Add lightweight marks/spans where needed; low priority. |

### 1.2 Other Unspanned Pipeline Steps

- **Warm attach (`internal/cli/run/earlyattach.go:28-90`, `run.go:4388-5084`):** `waitForConcurrentLaunch`, `holdHomeLock`, `holdLaunchLock`, concurrent Podman-facts vs. container-inspect inside `launch.early_attach`, and post-`check_grant_and_setup` attach orchestration (setup truth, unsafe-context checks, skew, MCP, channel delivery, exec).
- **Keeper lifecycle & shutdown (`internal/cli/run/keeper.go:113-192, 447-793, 1246-1813`):** plan decode/lock handoff, watch-goroutine startup, session drain, `endJail`, `confirmGone`, lock release, and `finishKey/unwindKey`.
- **Entrypoint pre-boot & post-boot (`internal/entrypoint/boot.go:743-754, 796-946, 946-1020`):** `applyIOPriority`, session-gate wait/claim, `EnvFromOS`, `LD_LIBRARY_PATH` scrub, trace open, boot-log attach, perf dump, `genFailuresError`, and `execBash` (`session.exec` is a mark only).
- **Host shutdown tail (`internal/cli/run/lifecycle.go:415-519, 607-709`, `run.go:4204-4229`):** `stopJail` orchestration, full OOM table parsing, final timing-report emission, and terminal restore (`process.title_restore` is deferred and skipped on hard signal exits).

### 1.3 Why `process.pre_collector` and `process.title_setup` Are Slow

- **`process.pre_collector` (p50 62.95 ms, p90 140.69 ms, max 246.18 ms, n=17):** Measures OS process birth (`/proc/self/stat` or wrapper start timestamp) to `InvocationScope` collector init (`internal/cli/run/procstart.go:64-118`). Includes dynamic linker, Go runtime init, package `init()`s, and wrapper overhead. Not a `Run` bottleneck, though splitting `wrapper -> main()` vs. `main() -> collector` prevents misattribution.
- **`process.title_setup` (p50 56.15 ms, p90 73.86 ms, max 179.66 ms, n=10):** Calls `SetupJailIndicator` (`internal/cli/commands.go:1680-1683`, `internal/cli/terminal.go:49-70, 194-302`), which executes **multiple synchronous `exec.Command` subprocesses**: up to 6 `tmux` calls (4 pane options, window name, automatic-rename read + set/rename) or `kitten @ ls` + `kitten @` calls under Kitty. **Fix:** batch all tmux reads/writes into a single `tmux` invocation (or skip when no indicator is active), and reuse `KITTY_WINDOW_ID` instead of calling `kitten @ ls`. **Estimated savings: 45–70 ms p50/p90 on every interactive launch.**

### 1.4 Root Cause of Empty `.jsonl` Lane Files & Unclosed Spans

- **Empty `fork_build-*.jsonl` / `keeper-*.jsonl` files:** `TraceWriter` creates the lane file eagerly with `O_CREATE|O_APPEND|O_EXCL` before the first event (`internal/perf/tracestore.go:1671-1781`, `internal/perf/admittedtrace.go:43-95`). If admission, store join, or event-limit checks fail before the lane header is written, or `Write` disables itself on error, a 0-byte file remains on disk. **Fix:** defer file creation until the lane header is ready to write, or unlink/record `lane_declined` on aborted open.
- **Unclosed spans (`housekeeping.slot` 14, `keeper` 12, `invocation` 11, `launch.run_with_proxy` 9, `host_service_http_auth_proxy` `service.startup` 8, `preparation.build` 5, `host_service_journal` `service.startup` 3):**
  - `housekeeping.slot` runs on a post-ready goroutine (`run.go:3953-3961`); when the launcher exits, the goroutine dies without calling `defer sp.End()`.
  - Signal exits / `os.Exit` arms bypass `defer sp.End()`.
  - `http_auth_proxy` and `journal` host daemons never call `MarkStartupTraceReady` on certain exit/startup paths or remain open across unclosed sessions.
  - **Fix:** close `housekeeping.slot` with `cancelled`/`process_exit` on shutdown (or move housekeeping to a detached maintenance worker), ensure `http_auth_proxy`/`journal` always close `service.startup` on listener bind, and wire `InvocationScope.Finalize` into signal teardown.

---

## 2. Exhaustive Span-by-Span Analysis (All 197 Host Spans)

### 2.1 Process, Pre-Launch Probes, Config, Runtime & Early Checks

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `launch.check_config_changes` | 26.8 / **2,610.4** / **207,686.7** | 45 | `run.go:2505`, `preflight.go:579-648` | Strict workspace config re-read, mount/scope check, approval diff, and interactive y/N prompt (max = human wait). | Share Phase-1 workspace read & approval baseline; only re-read on post-stage drift; cache noninteractive clean verdict (**100–500 ms p90** compute; prompt wait excluded). |
| `launch.probe.config` | 35.9 / **1,698.7** / **3,577.6** | 45 | `run.go:301`, `preflight.go:48-205` | Config merge, schema/cross-field/pack validation, capability scan, and receipt replay. | Widen config-receipt cache reuse; skip capability/pack scans on receipt hit (**500–1,500 ms p90** on misses). |
| `launch.probe.runtime` / `runtime.ready` | **296.5** / **385.1** / **1,263.0** | 45 | `run.go:386`, `podmanready.go:96-134` | `LookPath` + `podman info` / Podman machine readiness gate. Largest mandatory warm-launch probe. | Reuse early-attach Podman facts instead of a second `podman info`; cache proven-runtime facts within launch (**250–350 ms p90** where duplicated; preserve machine-start wait). |
| `process.pre_collector` | 62.95 / 140.69 / 246.18 | 17 | `procstart.go:64-118` | OS exec + Go runtime/init to collector start. | Attribution split only (`wrapper` vs `main()`). |
| `process.title_setup` | 56.15 / 73.86 / 179.66 | 10 | `commands.go:1680`, `terminal.go:49-302` | Multiple serial `tmux` / `kitten @` subprocesses. | Batch into 1 tmux command; skip when inactive; reuse `KITTY_WINDOW_ID` (**45–70 ms p50/p90**). |
| `launch.recompose_grants` | 0.1 / 0.1 / 63.6 | 45 | `run.go:2529`, `loopholegrants.go:143` | Re-composes channel/grant env + daemons only when grants changed. | Already short-circuits via `DeepEqual`; avoid re-compose on unchanged channel (**50–60 ms max**). |
| `launch.early_attach` | 0.3 / 40.6 / 72.5 | 45 | `earlyattach.go:29-85` | Launch lock, reap snapshot, concurrent Podman facts + container inspect. | Keep; reuse snapshot across later reap/prune/mise (**5–20 ms**). |
| `launch.probe.ensure_storage` | 17.7 / 39.1 / 43.9 | 45 | `run.go:230, 2315` | Global storage creation + layout migration probe on every launch (including nested fork-build children). | Stamp/memoize "migrated" per storage root; skip in nested child jails (**20–30 ms p90**). |
| `launch.note_network` | 0.1 / 19.2 / 37.4 | 45 | `run.go:858`, `sharednetwork.go:37` | Shared-network facts + podman-mac/no-loopback validation. | Cache network/workload plan per launch (**15–18 ms p90**). |
| `launch.probe.config.cache_key` | 0.1 / 21.4 / 24.7 | 27 | `preflight.go:182-205` | Hashes effective config + cache inputs. | Skip hashing when config receipt already matches (**10–20 ms p90**). |
| `launch.probe.config_migration` | 4.9 / 10.5 / 18.9 | 45 | `run.go:248`, `migrateoffer.go:54` | Scans config files for old-format migration offers. | Memoize "no migration needed" by config file mtime/size (**5–8 ms p90**). |
| `launch.early_config_approval` | 8.2 / 12.6 / 13.6 | 15 | `earlyconfigapproval.go:189` | Offline pack approval + workspace read/diff. | Reuse already-loaded config instead of strict second read (**5–8 ms p90**). |
| `launch.probe.setup`, `host_import_exclusions`, `network_refusal`, `settings_preflight`, `check_doorway_placement` | 0.1–6.9 / 5.0–8.0 / 7.4–11.1 | 10–45 | `run.go:324-366, 2539, 2748` | Setup/network/exclusion/settings/doorway validation. | Signature-keyed in-process caches (**15–25 ms combined p90**). |
| `process.wire_pipeline`, `launch.pre_collector.attach_launch_log` | 3.0–5.6 / 6.5–7.3 / 8.2–8.4 | 10–17 | `commands.go:1557`, `launchlog.go:137` | Pipeline closure wiring; launch log open + old-run trim. | Defer old-run log trim to launch end (**2–4 ms**). |
| Sub-5 ms spans (`source_skew`, `probe.repo_root`, `probe.resource_group`, `probe.config.capabilities`, `resolve_jail_prefix`, `retire_stale_state`, `probe_keeper`, `plan_store_packages`, `acquire_workspace_lock`, `pin_helper`, `probe_running_container`, `recheck_running_container`, `find_stale_container`, `jail_grant`, `pre_collector.{early_guards,arm_launch_record}`, `process.parse_run_args`) | 0.01–1.4 / 0.01–2.9 / 0.01–4.1 | 4–51 | `run.go`, `lifecycle.go`, `flock.go` | Fast local checks, locks, and cached runtime probes. | Already near floor; merge running/stale container probes onto one snapshot (**1–3 ms**). |

### 2.2 Pack Staging, Refresh, Materialization, Pins & Attach Fast Path

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `launch.stage_packs` | **515.0** / **2,479.1** / **6,267.0** | 45 | `run.go:690`, `packs.go:129-464` | Resolves/copies/snapshots packs, parses manifests, validates conflicts, resolves skill payloads, writes digest sidecar. | Eliminate resolve-then-materialize split; reuse immutable staged snapshot + memoized `ContentDigest` (**300–700 ms p50, 0.5–1.8 s p90**). |
| `attach.fast_pack_path` | 0.1 / 0.2 / **5,993.4** | 45 | `run.go:676`, `packtree.go:748-824` | Receipt hit = 0.1 ms; miss loads live tree + `resolve_configured`, then falls back into refresh + full `stage_packs`. | Key receipt by `(config_digest, live_tree_digest)` in one stat/read; coalesce miss fallback so tree isn't loaded twice (**0.5–3 s on misses**). |
| `launch.refresh_configured_packs` | **1,774.7** / **4,230.6** / **5,468.8** | 10 | `packrefresh.go:41-116, 237` | Loads config, reconciles records, runs per-mirror git `ls-remote`/fetch/materialize + lockfile write. Serialized after runtime probe. | Run as a Region A DAG peer; singleflight per launch; skip network probes for pinned commits/tags (**0.5–1.5 s p50, 1.5–3.5 s p90**). |
| `launch.materialize_packs` | **2,581.7** / **2,852.1** / **4,858.4** | 5 | `run.go:1968`, `packs.go:187-205` | Fresh launch re-stages and re-hashes a second tree after `resolveRunPacks` already walked declarations/closure. (Jail-local: 5.1 s p50 / 9.4 s max.) | Carry a portable staging plan + snapshot digests from `resolveRunPacks`; materialize only missing files (**0.8–2.0 s p50/p90**). |
| `refresh.fetch_step` | **207.6** / **703.8** / **3,116.3** | 51 | `internal/packsrc/refresh.go:726` | Per-mirror `git ls-remote` / `git fetch` subprocesses. | Batch ref resolution + fetch once per repository; reuse advertised-ref snapshot across multi-pack repos (**100–300 ms p50, 300–500 ms p90**). |
| `refresh.materialize` | 14.3 / **1,103.4** / **1,493.6** | 51 | `internal/packsrc/refresh.go:738` | Per-item `resolveCommit` + mirror checkout/copy. | Materialize once per `(repo, commit)` and copy subdirs; skip unchanged checkout (**400–900 ms p90**). |
| `launch.prepare_pack_pins` | 0.2 / **384.4** / **559.0** | 45 | `run.go:722`, `packtreepins.go:63` | Re-walks and content-hashes source directories for pack-tree pins after `stage_packs` already hashed staged roots. | Reuse `stage_packs` sidecar/snapshot digests instead of re-hashing source trees (**150–300 ms p90, 250–450 ms max**). |
| `launch.refresh_host_shared` | 0.1 / **310.2** / **1,272.7** | 43 | `run.go:2971`, `hostfloor.go:1593` | Refreshes `shared-without-shim` host binaries via `hostfloor.Ensure` (jail-local max **17.5 s** on capture/build). | Skip `Ensure` when `(pack, pin, platform)` digest stamp is unchanged; share delivery keys with fork slot (**100–300 ms p90 host**). |
| Sub-5 ms spans (`refresh.mirror_lock`, `launch.prepare_programs`, `refresh.lockfile_write`, `refresh.load_lock`, `launch.pack_refresh_outcome`) | 0.1–1.0 / 0.1–2.2 / 0.1–5.1 | 6–51 | `refresh.go`, `programcapture.go` | Lock acquisition, JSON lock read/write, program capture wrapper. | Pass parsed lock from `load_lock` into `lockfile_write` without re-reading (**1–2 ms**). |

### 2.3 Skills, Briefings, Disclosures, Context & Config Artifacts

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `launch.prepare_fresh_skills` (`.resolve`, `.stage`, `.write_record`) | 0.1 / **1,007.9** / **1,104.5** (resolve p50 **378.4**, stage p50 **468.2**) | 45 (10) | `gitskillpayloads.go:31-65`, `packs.go:511`, `skillpayloadtree.go:45` | **Duplicated resolution:** `stagePacks` validates sourced skills with `write=false`, then `prepareFreshSkillPayloads` resolves the exact same Git rows again with `write=true`, then copies trees. | Pass the validated resolution plan from `stagePacks` into `prepareFreshSkillPayloads`; content-address/reflink staged payloads (**300–700 ms p90**, up to **1 s** cold). |
| `launch.refresh_jail_briefings` (`.skill_imports`, `.prepare_skills`, `.inputs`, `.write_briefings`, `.mechanics_facts`, `.render_builtins`) | **358.1** / **402.5** / **2,769.7** (`skill_imports` max **2,473.1**, `prepare_skills` p50 **84.4**) | 8 | `run.go:3494`, `prepare.go:77-689`, `workspaceskills.go:99` | Resolves workspace skill imports, then opens store again to project; rebuilds full skill staging tree across all destinations; renders & writes briefings. | Resolve + project imports in one store pass; skip store resolution unless `--update`/ref changed; digest-gate skill+briefing recomposition (**100–250 ms p90**, **2.3 s** import outlier). |
| `launch.write_config_artifacts` | 0.7 / **396.5** / **632.4** | 45 | `run.go:2554`, `preflight.go:854-901` | Freezes MCP, writes assembled config + origins, **reloads workspace config**, writes boot baseline, mints token, writes effective-config record as separate operations. | Pass already-loaded config snapshot; serialize once; write artifacts in one change-only atomic batch (**200–500 ms p90**). |
| `launch.record_context` (`.config_changes`, `.captured_edits`) | 0.1 / 15.3 / **396.0** (`.config_changes` p50 **110.4** / p90 **325.1**; jail-local max **7,467.6**) | 45 (10) | `run.go:849`, `launchcontext.go:319-383, 741-789` | Re-snapshots & redacts effective config, reopens pack digests, reads previous launch state, runs `TextDiff`, rewrites two state files. | Reuse canonical frozen config snapshot + pack digests; skip `TextDiff` and state writes when digest matches (**100–300 ms p90 host**, **1–5 s jail-local tail**). |
| `launch.post_briefing.disclosures` | **61.7** / **222.2** / **336.1** | 43 | `run.go:3685`, `packloopholes.go:1046-1094` | Re-walks loophole/host-exec/pack-jail-code/inert-loophole disclosures even when no text is emitted. | Cache converged loophole/host-service plan per `(runtime, config, packs)`; skip empty sections (**40–150 ms p90 host**, **150–300 ms jail-local**). |
| `launch.channel` | 0.1 / **56.3** / **82.8** | 45 | `run.go:801` | Composes effective profile, pack env, provider table, env sources, and credential fold. | Cache pure profile/provider/env fold by `(cfg digest, pack IDs, profile)` (**20–60 ms p90**). |
| `launch.post_briefing.preflights` | 8.0 / 10.9 / 13.6 | 43 | `run.go:3559-3623` | Rechecks bind sources, forward-port refusal, env overrides, provider creds. | Memoize bind/env projections from assembly; keep auth checks live (**3–8 ms p90**). |
| Sub-10 ms spans (`deliver_channel`, `post_briefing.{record_metadata,records,mcp_callbacks}`, `handoff_read`) | 0.1–0.5 / 0.1–3.8 / 0.1–9.5 | 8–43 | `run.go:3057, 3521-3669`, `prepare.go:220` | Digest-gated env delivery, callback planning, metadata/record writes, handoff read. | Batch metadata writes into one transaction (**1–5 ms**). |

### 2.4 Fork Builds, Auto-Capture & Background Preparation

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `launch.fork_builds` | 0.3 / **35,314.3** / **158,921.8** | 43 | `run.go:1099`, `buildslot.go:109` | Parent wall wait for fork-build/patched-extension slot (exact lookups, checks, nested sealed build jails, copy/install). | Driven by child optimizations below (**2–10 s+ p90**). |
| `launch.fork_builds.exact_lookup` | 5.0 / **4,320.5** / **8,180.2** | **190** | `buildpool.go:1116`, `capturematerialize.go:587-676`, `fence.go:224, 358` | **Huge avoidable host cost:** Per-key `ReadExactMark` → `BeginRead` (retirement-fence write!) → `Resolve` → `RecordVerifiedUse` (fence write!), falling back to `capture.Scan` on miss and serializing behind retirement/admit locks. | Build one in-memory exact-mark + scan index per launch; batch `RecordVerifiedUse` into a single launch-scoped flush (**2–4 s p90**). |
| `fork-build` | **10,296.8** / **27,673.5** / **33,461.5** | 25 | `forkbuildchild.go:533-605`, `buildpool.go:1296` | Full nested sealed build jail: repeats `probe.config`, `probe.runtime`, `ensure_storage`, `auto_load_image` (can hit 30 s `image.load_lock`!), `container.create`, build cmd, teardown. | Pass proven parent runtime/image identity to child build jails so children skip redundant `probe.runtime`/`ensure_storage`/`image.load_lock` (**2–10 s p90**). |
| `preparation.build` | **15,161.3** / **33,451.0** / **42,477.7** | 42 | `buildpool.go:807-839` | Key lock + child build jail + admit/release. | Short-circuit before build-slot entry if exact entry already complete; split child boot vs. build vs. admit spans. |
| `preparation` / `preparation.act` | **3,083.8** / **7,783.1** / **43,323.8** | 33 | `preparationtrace.go:82`, `preparationscheduler.go:357` | Background scheduler act (off launch critical path unless overlapping). | Short-circuit unchanged subscriptions before spawning goroutines (**100–500 ms**). |
| `preparation.check` | **2,612.0** / **3,357.3** / **7,833.6** | 50 | `buildpool.go:694-726`, `hostcoalesce.go` | Per-key mirror/source check + coalesced fetch (while `check_slot` is 0.3 ms and `check_lock` is 0.09 ms). | Batch source checks per repository (not per fork key); add stale-while-revalidate per-source readiness cache (**0.5–1.5 s p50/p90**). |
| `launch.auto_capture` | 0.1 / **1,983.1** / **3,960.1** | 45 | `run.go:2803`, `autocapture.go:57-113` | Runs installer-bin capture synchronously before Region B. (`capture.jail` reaches **51.1 s** in jail-local traces.) | Coalesce multiple installer bins into one capture jail; move eligibility scan to staging (**0.5–3 s** when triggered). |
| `preparation.copy_install` | 18.3 / **776.5** / **1,113.5** | 40 | `treedelivery.go:205-308` | Tree copy/reflink into launch tree + post-copy re-resolution under store fence. | Maximize `ReuseCopies` / reflink reuse; combine completion check + re-resolve into one transaction (**400–900 ms p90**). |
| `preparation.registration` | 89.2 / 104.7 / 396.3 | 16 | `preparationforks.go:108-181` | State file lock/write + synchronous scheduler start/wake. | Commit registration state then wake scheduler asynchronously (**50–200 ms**). |
| Sub-10 ms spans (`preparation.check_slot`, `preparation.check_lock`, `launch.cache_relocations`, `launch.host_cas_alias`) | 0.09–4.1 / 0.12–4.6 / 0.13–10.0 | 8–50 | `buildpool.go:681`, `run.go:3148, 3221` | Check-slot queue, lock-wait record, relocation/CAS config. | Cache relocation/CAS plan per launch (**1–3 ms**). |

### 2.5 Image Loading, Store/Mise, Housekeeping & Workspace Setup

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `launch.auto_load_image` | **170.4** / **23,791.3** / **34,190.1** | 44 | `run.go:2918`, `internal/image/autoload.go:475-510, 1656` | Warm p50 = **170 ms** due to `warmRecorded`/`warmStock` + `ConfirmLoaded` runtime inspect under housekeeping lock. Cold p90 = 23.8 s (`nix_build` + `layer_copy` + `load_lock`). | Memoize warm image identity + runtime inspect across launch/child jails (**50–120 ms warm p50**); prewarm stock ref. |
| `image.load_lock` | **23,667.3** / **30,292.1** / **30,639.2** | 7 | `autoload.go:598-621` | Machine-wide lock coalescing concurrent loads; fork-build child jails queue behind parent/peer builds. | Deduplicate waiters in-process before flock; pass already-confirmed image digest to child build jails (**10–20 s** concurrent tail). |
| `image.nix_build` / `image.layer_copy` / `image.copier_build` / `image.copy_lock` | `nix_build` 14.7 s / 22.3 s; `layer_copy` 11.8 s / 13.8 s; `copier_build` 1.6 ms; `copy_lock` 0.2 ms | 3 | `autoload.go:635, 899, 943, 969` | Cold/changed Nix image build + C9 per-blob OCI copy. | Persistent GC roots + bundle-precached `imageCopier` + manifest prefetch before `copy_lock` (**2–10 s cold**). |
| `housekeeping.slot` | **14,610.4** / **29,329.2** / **90,362.2** | 9 closed (14 unclosed) | `run.go:3953`, `housekeeping.go:212-349` | Post-ready background goroutine (0 ms on `to_proxy`). 3 s budget polls between families, not mid-step, so single steps overrun to 15–90 s and get killed unclosed on exit. | Run as a detached low-priority maintenance worker with interruptible per-family cursors; close span with `cancelled` on exit (**5–20 s** host I/O contention). |
| `launch.reap_orphaned_jails` + `launch.probe_store_prune` + `launch.resolve_mise_store` | reap **30.8** (max 1,288.7); prune **44.0** (max 97.7); mise **74.0** (max 103.1) | 9–43 | `earlyattach.go:55`, `lifecycle.go:377`, `run.go:2932`, `misestorecutover.go:62` | **Duplicate container enumeration:** `podman ps -a` / container-mount inspection runs across orphan reap, store-prune probe, and mise cutover. | Share **one** runtime container snapshot across all three steps; batch live-container `/mise` inspect (**30–100 ms** on fresh launches). |
| `launch.select_home` | 31.2 / 52.5 / 74.5 | 45 | `run.go:620`, `legacyhome.go:374` | Takes project lock for setup membership + legacy-home migration check on every launch. | Hold project lock only when a legacy home actually exists (**10–30 ms p50, 30–50 ms p90**). |
| `launch.prepare_cpu_priority` | 14.9 / 24.2 / 31.2 | 43 | `run.go:3467`, `cpupriority.go:242` | Plans/realizes cgroup CPU priority + reads podman facts/unit. | Memoize podman-facts/cgroup plan; skip realization when unchanged (**5–15 ms p50, 10–20 ms p90**). |
| `launch.unify_home`, `launch.prepare_ws_state`, `launch.build_home_skeleton` | 1.3–4.8 / 4.0–9.9 / 6.7–46.8 | 43 | `unifyhome.go:235`, `prepare.go:797`, `homeskeleton.go:76` | Unified home merge, `os.Root` wsState verification, per-jail home skeleton creation. | Stamp/no-op unchanged layouts; batch `MkdirAll` (**3–20 ms**). |
| Sub-2 ms spans (`ensure_durable_dir`, `ensure_shared_dirs`, `prepare_ctx_mounts`, `retire_jail_venv`, `mark_mise_use_recording`) | 0.1–0.2 / 0.1–0.3 / 0.2–1.3 | 8–43 | `durabledir.go`, `retire.go`, `miseuserecording.go` | Best-effort stamps/mkdirs/venv checks. | Stamp `mark_mise_use_recording` and `retire_jail_venv` once per day/epoch (**< 1 ms**). |

### 2.6 Assembly, Keeper Spawn, Container Create, Loopholes & Host Services

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `container.create` | **394.8** / **1,500.8** / **9,121.6** | 43 | `keeper.go:678`, `jailmain.go:139`, `mcpcallbackfallback.go:80` | Broad span from before runtime `exec` to first jail output/ready; mixes Podman create/network/mount setup, PID 1 start, and callback retry. | Split into `container.runtime_start`, `container.pid1_ready`, `container.output_ready`; warm runtime/image state (**attribution clarity + 200 ms–2 s p90** under contention). |
| `launch.start_loopholes` (`.start_loophole`, `.wait_ready`, `.front_publish`, `.spawn`, `.resolve_argv`) | **224.2** / **339.4** / **362.5** (`wait_ready` p50 **48.5**, p90 **115.3**, max **276.4**) | 8 (56–64) | `keeper.go:596`, `loopholesruntime.go:577-745, 1789-2400` | Already spawns host services **concurrently** (`loopholesruntime.go:735+`), so wall time is bounded by the slowest daemon's cold Go init (`service.startup` p90 81.8 ms, max 198.2 ms) + polling in `wait_ready`. | Replace polling in `wait_ready` with an inherited readiness pipe/FD notification from `internaldaemon`; memoize argv resolution (**30–120 ms p90**). |
| `service.startup` | 3.8 / **81.8** / **198.2** | 45 | `internal/hostservice/trace.go:24`, `internaldaemon.go:183` | Daemon-side process init to listener bind (jail-local max 563 ms; unclosed for `http_auth_proxy` & `journal`). | Fix unclosed `MarkStartupTraceReady` in `http_auth_proxy`/`journal`; optionally host lightweight brokers in one resident supervisor (**20–80 ms p90**). |
| `launch.await_container_spawned` | 5.1 / **227.6** / **618.9** | 43 | `run.go:3865-3882` | Waits from keeper `started` frame to `jail_main.spawned` (includes keeper `check_plan` + `start_loopholes` + runtime `Start()`). | Driven by keeper `load_pack_tree` + loophole `wait_ready` improvements (**50–200 ms p90**). |
| `launch.assemble_argv` (`host_git_identity`, `host_loopback_probe`) | 12.5 / **84.4** / **270.3** | 43 | `run.go:3482`, `assemble.go:308, 732`, `assemble_parts.go:347` | Composes runtime argv; runs `git config --get` calls, loopback probe, and unspanned host probes. | Instrument remaining leaf probes; batch `git config` into one call; cache loopback facts by runtime/netmode (**20–40 ms p90, 50–120 ms max**). |
| `keeper.check_plan` (`.load_pack_tree`, `.verify_services`, `.decode_config`) | 5.3 / **40.9** / **233.4** (`load_pack_tree` max **225.1**; jail-local **6.3 s**) | 43 | `keeper.go:557, 972-1025` | Security cross-process trust check: keeper reloads entire pack tree from disk and re-converges services to verify launcher didn't hide a daemon. | Pass a content-addressed pack-tree digest from launcher; verify names/digest via fast stat/metadata walk and full-reload only on mismatch (**10–80 ms p90, 100–180 ms max**). |
| `launch.await_keeper_started` / `keeper.pre_collector` | `await` 22.2 / 40.4 / 108.8; `pre_collector` 17.4 / 25.0 / 81.2 | 43–44 | `run.go:3858`, `procstart.go:130` | Keeper ELF/Go init + `move_into_scope` (4.2 ms) + `open_log` + `write_start_record` before `started` frame. | Batch `write_owner_pid` + `stamp_state_identity` + `write_start_record` into one atomic file write (**5–15 ms**). |
| `launch.jail_daemons` | 5.2 / 28.7 / 47.0 | 45 | `run.go:887`, `packservices.go:90` | Composes jail-daemon payload by walking pack records. | Memoize payload for unchanged `(cfg, packs)` (**5–15 ms p90**). |
| Sub-12 ms spans (`keeper_write_plan`, `keeper_spawn`, `build_keeper_plan`, `host_ca_trust`, `mint_broker_certs`, `stage_host_files`, `stage_jail_grant`, `start_port_forwarding`, `keeper.{read_plan,move_into_scope,open_log,write_owner_pid,stamp_state_identity,write_start_record,await_liveness_lock}`) | 0.1–5.9 / 0.2–9.0 / 0.3–11.4 | 8–44 | `keeperspawn.go`, `keeper.go`, `run.go` | Atomic JSON plan write, CA/cert prep, port forwards, keeper bookkeeping. | Cache CA bundle by cert fingerprints; reuse valid leaf certs (**3–10 ms combined**). |

### 2.7 Container Entrypoint Boot & Provisioning (All 35 `container.boot.*` + `container.provision`)

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `container.boot.report_durable_dir` | 0.0 / 20.0 / **1,759.0** | 44 | `bootsteps.go:452`, `durablereport.go:39` | **Biggest boot defect:** synchronously walks and sizes `<workspace>/.yolo/durable` on the critical boot path purely for an informational banner! | **Defer 100% off the boot critical path** (async/post-ready or cached TTL census; never walk synchronously on boot) (**150–500 ms p90, up to 1.5 s max**). |
| `container.boot.generate_shims` | 20.0 / **247.0** / **1,475.0** | 44 | `bootsteps.go:387`, `shims.go:29` | Generates guard/intercept shims and resolves real binaries across `PATH` on every boot. | Fingerprint `(shim decls, image/store bins)` and skip unchanged writes; pre-bake static shims in image (**100–250 ms p90, 0.5–1.1 s max**). |
| `container.boot.configure_pack_surfaces` | 0.0 / **168.0** / **679.0** | 44 | `bootsteps.go:543`, `packsurfaces.go:329`, `packhooks.go:96` | Reloads packs, captures session-home state, renders every pack surface, and runs hooks. | Fingerprint pack tree + rendered surfaces; single in-memory pack parse; run hooks only on pack delta (**50–150 ms p90, 250–500 ms max**). |
| `container.provision` | **93.5** / **378.0** / **654.0** | 32 | `internal/provision/provision.go:120-330` | Store dangling-symlink prune + `mise ls --missing` / install + venv precreate + `~/.yolo-bootstrap.sh`. | Warm-cache `mise ls --missing` + bootstrap result by config/script hash; skip venv when no Python/mise decl; emit subphase spans (**50–200 ms p90, 250–400 ms max**). |
| `container.boot.generate_agent_launchers` | **38.5** / **126.0** / **350.0** | 44 | `bootsteps.go:388`, `shims.go:513` | Per-launcher image probe + script generation. | One batched executable-inventory map shared with `generate_shims` & `assert_required_bins`; cache by `(pack, provider, profile)` (**50–120 ms p90, 150–250 ms max**). |
| `container.boot.generate_ca_bundle` | 11.5 / **31.0** / **181.0** | 44 | `bootsteps.go:461`, `bootcache.go:613`, `catrust.go:82` | Combines public + host + user CA certs into bundle. | Bake public roots; cache merged bundle by source cert mtimes/hash (**20–60 ms p90, 80–150 ms max**). |
| `container.boot.reconcile_installed_programs` | 11.0 / **34.0** / **150.0** | 44 | `bootsteps.go:435`, `reconcile.go:83` | Compares program receipts against disk state and reports drift. | Cache receipt fingerprints; move read-only drift reporting off critical path while keeping fatal checks (**15–40 ms p90, 50–100 ms max**). |
| `container.boot.generate_ld_cache` | 8.5 / **44.0** / **137.0** | 44 | `bootsteps.go:353`, `system_boot.go:85` | Runs `ldconfig` to rebuild `/run/ld.so.cache` from `/lib` + store-package lib dirs. | Bake base `/run/ld.so.cache` in image; run `ldconfig` only when store-package lib dirs delta (**20–70 ms warm, up to 100 ms cold**). |
| `container.boot.jail_daemon_supervisor` | 0.0 / 12.0 / **128.0** | 44 | `bootsteps.go:696`, `requiredservice.go:112` | Starts in-jail daemon supervisor and awaits readiness. | Start independent in-jail daemons concurrently (**20–80 ms tail**). |
| `container.boot.generate_mise_config` & `probe_service_reachability` | `mise` 1 / 5 / 36; `probe` 0 / 4 / 35 | 44 | `prism_mise.go:57`, `reachability.go:375` | Generates mise prism + retires stale tools; concurrently dials required host services. | Diff mise config before write; reuse readiness snapshot in reachability (**5–25 ms p90**). |
| Remaining 24 sub-20 ms `container.boot.*` spans (`hydrate_user_env`, `run_pack_boot_checks`, `report_egress`, `assert_required_bins`, `generate_mcp_wrappers`, `generate_venv_precreate_script`, `generate_bashrc`, `generate_bootstrap_script`, `published_port_localnet`, `port_forwarding`, `generate_store_packages`, `export_image_ld_lib`, `generate_package_manager_launchers`, `catalog_installed_orphans`, `cleanup_stale_wrappers`, `deliver_launch_flags`, `cgroup_delegation`, `start_egress_probe`, `scratch_permissions`, `configure_timezone`, `skills_skipped`, `prepare_session_homes`, `link_context_dir`, `configure_host_files`, `configure_graphics_drivers`) | 0.0 / 0.0–3.0 / 0.0–17.0 | 44 | `internal/entrypoint/bootsteps.go:245-730` | Fast file renders, symlinks, permission checks, and conditional no-ops. | Fingerprint-skip unchanged shell/MCP/store-package writes; share one executable inventory (**10–30 ms combined tail**). |

### 2.8 Session Proxy, Keeper Teardown & Shutdown

| Span | p50 / p90 / max (ms) | n | Source Anchor | Work & Root Cause | Optimization & Est. Savings |
|---|---:|---:|---|---|---|
| `invocation` / `launch.run_with_proxy` / `keeper` | 5.0–6.6 s p50 / 9.7–11.9 s p90 / 14.4–17.0 s max | 6–31 | `invocationtrace.go:122`, `run.go:3811`, `keeper.go:447` | Outer session/process lifetime wrappers (not pure startup overhead). | Split `launch.run_with_proxy` into startup handoff vs. `session.active` so lifetime doesn't conflate with launch latency. |
| `session.keeper_teardown` | **169.9** / **303.2** / **486.7** | 31 | `keeperspawn.go:620-683` | Follows keeper log and waits for keeper exit + MCP harvest confirmation. | Replace timer polling with EOF/liveness-lock event wakeup; fold MCP outcome into final keeper record (**40–120 ms p50, 100–180 ms p90**). |
| `keeper.stop_jail` | **88.7** / **163.2** / **355.3** | 31 | `keeper.go:870, 1264` | Signals runtime `podman stop` (currently 5 s hold-main grace). | Lower stop grace to 2 s (`CBT-D7`); skip `stop` when container already confirmed exited (**20–100 ms p50, 80–220 ms p90**). |
| `shutdown.window_a_podman_events` (`window_a`, `.podman_teardown`, `.client_exit`) | `events` 29.1 / **82.5** / **192.7**; `window_a` 42.5 / 79.8 / 102.1 | 31–32 | `perfevents.go:140-292` | Runs `podman events --stream=false` to attribute Window A (`died → cleanup/remove → client_exit`). | Restrict `--since` to launch start, cap timeout at 1,500 ms (from 3,000 ms), drop non-essential event notes (**10–35 ms p50, 30–70 ms p90**). |
| `shutdown.capture_config` | 19.5 / 45.6 / 67.7 | 31 | `run.go:4149`, `runcmd.go:1236` | Folds in-container config edits back to host overlays on exit. | Skip when no dirty-config marker exists (**10–20 ms p50, 20–40 ms p90**). |
| Sub-12 ms shutdown spans (`clear_tracking` + `.discard`/`.credentials`/`.probe`, `stop_loopholes`, `stop_loopholes_wait`, `cleanup_port_forwarding`, `shutdown.oom_check`, `attach.why_the_jail_ended`, `session.after_quit`) | 0.1–2.3 / 0.1–4.6 / 0.4–11.4 | 31–62 | `trackingcleanup.go`, `discardremoval.go`, `network.go`, `stopreason.go`, `lifecycle.go:607` | Already parallel/detached; `oom_check` runs even on non-137 exits (`n=62`). | Skip `shutdown.oom_check` span entirely for non-137 exits; reuse proven-absent container state in `why_the_jail_ended` (**2–8 ms**). |

---

## 3. Prioritized Optimization & Instrumentation Proposals

### Tier 1 — High-Impact Critical-Path Wins (Seconds / Multi-Hundred ms)

1. **Fix `launch.fork_builds.exact_lookup` N× fence & scan amplification (est. 2–4 s p90 on fork launches)**
   - **Files:** `internal/cli/buildpool.go:1116`, `internal/cli/capturematerialize.go:587-676`, `internal/capture/fence.go:224, 358`
   - **Change:** Build a single in-memory exact-mark + capture-scan index per launch before iterating plain-fork keys, and batch `RecordVerifiedUse` into one launch-scoped fence flush instead of per-key atomic writes.
   - **Invariants to preserve:** Capture retirement provenance (`internal/capture/retire.go`) and `entryUsableForPlatform` relocatability gate (`01790b93c`).

2. **Eliminate the `resolveRunPacks` → `materializeRunPacks` double-staging split + share pack-pin digests (est. 1.0–2.5 s p50/p90 on fresh launches)**
   - **Files:** `internal/cli/run/run.go:1935-1989, 722-749`, `internal/cli/run/packs.go:129-205`, `internal/cli/run/packtreepins.go:63-75`
   - **Change:** Have `resolveRunPacks` emit a portable staging plan + snapshot digests so `materializeRunPacks` only copies missing files rather than re-walking manifests/closure/digests, and have `launch.prepare_pack_pins` reuse the sidecar digests instead of re-hashing source trees.

3. **Defer `container.boot.report_durable_dir` off the synchronous boot path (est. 150–500 ms p90, up to 1.5 s max)**
   - **Files:** `internal/entrypoint/bootsteps.go:452-460`, `internal/entrypoint/durablereport.go:39`
   - **Change:** Never synchronously walk `<workspace>/.yolo/durable` during PID 1 boot. Either emit a cached/TTL summary asynchronously after boot readiness or compute on demand.

4. **Eliminate duplicated sourced-skill resolution + single-pass workspace skill imports (est. 500 ms–1.3 s p90, up to 2.3 s tail)**
   - **Files:** `internal/cli/run/packs.go:511`, `internal/cli/run/gitskillpayloads.go:31-65`, `internal/cli/run/run.go:3505`, `internal/cli/run/workspaceskills.go:99-137`
   - **Change:** Pass the validated resolution plan from `stagePacks` to `prepareFreshSkillPayloads` (stopping the double Git resolution), content-address/reflink staged skill payloads, and combine workspace skill-import resolve + projection into one store pass skipped when no ref changed and `--update` is unset.

5. **Complete Startup DAG Region A/B wiring & stop child fork-build jails from re-probing/queuing on `image.load_lock` (est. 1–3 s fresh, 2–10 s fork-build)**
   - **Files:** `internal/cli/run/startupregions.go`, `internal/cli/run/run.go:263-380, 684-697, 2860-2955`, `internal/cli/forkbuildchild.go:533-605`, `internal/image/autoload.go:475-621`
   - **Change:** Make `launch.refresh_configured_packs` a Region A DAG peer (with per-repo batched `git ls-remote`/fetch and singleflight); start `PRUNE`/`MISE` before tap/fork planning; pass proven parent runtime/image identity to sealed fork-build children so they skip redundant `ensure_storage`, `probe.runtime`, and `image.load_lock` waits.

6. **Widen `launch.probe.config` receipt reuse & batch `write_config_artifacts` + `record_context.config_changes` (est. 0.8–2.0 s p90)**
   - **Files:** `internal/cli/run/preflight.go:48-205, 579-648, 854-901`, `internal/cli/run/launchcontext.go:319-383, 741-789`
   - **Change:** Skip capability/pack scans on config-receipt hits; freeze one canonical effective-config JSON snapshot in launch state and derive origins, baseline, effective record, and `record_context.config_changes` diff from it (skipping `TextDiff` and state writes when unchanged).

### Tier 2 — Warm-Path & Tail Polish (20–300 ms Each)

7. **Fingerprint/bake container boot generators (`generate_shims`, `generate_agent_launchers`, `configure_pack_surfaces`, `generate_ld_cache`, `generate_ca_bundle`) + warm-cache `container.provision` (est. 250–650 ms p90, 1–2 s max)**
   - **Files:** `internal/entrypoint/{shims.go,packsurfaces.go,system_boot.go,catrust.go,bootcache.go}`, `internal/provision/provision.go`
   - **Change:** Share one executable-inventory map across `generate_shims`, `generate_agent_launchers`, and `assert_required_bins`; bake base `/run/ld.so.cache` and public CA roots in the image; fingerprint-skip unchanged shims/surfaces/bootstrap.

8. **Single runtime container snapshot across `reap_orphaned_jails`, `probe_store_prune`, and `resolve_mise_store` + warm `auto_load_image` memo (est. 80–220 ms warm p50)**
   - **Files:** `internal/cli/run/{earlyattach.go,lifecycle.go,run.go,misestorecutover.go}`, `internal/image/autoload.go`
   - **Change:** Enumerate containers once per launch and pass the snapshot to reap, store-prune, and mise cutover; memoize warm image identity + inspect once per launch.

9. **Batch `process.title_setup` tmux/kitty calls (est. 45–70 ms p50/p90 on every interactive launch)**
   - **Files:** `internal/cli/terminal.go:49-70, 194-302`
   - **Change:** Collapse multiple serial `tmux` subprocesses into one `tmux` call; skip when no terminal indicator is active; reuse `KITTY_WINDOW_ID` instead of `kitten @ ls`.

10. **Event-driven loophole readiness & keeper pack-tree digest check (est. 40–200 ms p90)**
    - **Files:** `internal/cli/run/loopholesruntime.go:2004-2070`, `internal/internaldaemon/internaldaemon.go`, `internal/cli/run/keeper.go:972-1025`
    - **Change:** Replace `wait_ready` polling with a readiness FD/pipe notification from `internaldaemon`; pass a pack-tree digest in the keeper plan so `keeper.check_plan.load_pack_tree` verifies names/digest cheaply and full-reloads only on mismatch (preserving the cross-process trust boundary).

11. **Cache `post_briefing.disclosures`, `launch.channel`, `select_home`, `prepare_cpu_priority`, and `ensure_storage` (est. 80–250 ms p90 combined)**
    - **Files:** `internal/cli/run/{packloopholes.go,run.go,legacyhome.go,cpupriority.go}`

12. **Faster, cleaner teardown (`keeper.stop_jail` 2 s grace, event-driven `session.keeper_teardown`, dirty-marker `shutdown.capture_config`) (est. 100–350 ms teardown p90)**
    - **Files:** `internal/cli/run/{keeper.go,keeperspawn.go,perfevents.go,runcmd.go}`

### Tier 3 — Instrumentation & Trace Integrity Fixes

13. **Close every > 5 ms blind spot in the trace:**
    - Entrypoint bridge: add `entrypoint.main_started` and `entrypoint.pre_boot` (covering I/O priority, session gate, `EnvFromOS`, trace/log open) + split `container.create` into `runtime_start` vs. `pid1_ready` (resolves the **1.36–5.13 s** gap).
    - Pre-Region-B & fork planning: add `launch.prepare_tap_programs`, `launch.prepare_fork_plan`, `launch.fork_builds.plan_batch` (resolves the **1.2–2.5 s** gaps).
    - Handoff & commit: add `launch.prepare_keeper_handoff`, `launch.record_current_image`, `launch.commit_home`, `launch.prepare_live_files`, `process.dispatch`, and `session.active` (resolves the 17–60 ms gaps and separates session lifetime from startup).
    - Provisioning: emit subphase records (`prune`, `mise`, `venv`, `bootstrap`) under `container.provision`.
14. **Fix empty `.jsonl` lane files and unclosed spans:**
    - Defer `TraceWriter` file creation until lane header admission succeeds (or unlink on decline).
    - Move `housekeeping.slot` to a detached maintenance worker or close it with `cancelled` on launcher exit.
    - Ensure `http_auth_proxy` and `journal` host daemons always close `service.startup` upon listener bind.
    - Gate `shutdown.oom_check` so it does not emit a span on non-137 exits.
