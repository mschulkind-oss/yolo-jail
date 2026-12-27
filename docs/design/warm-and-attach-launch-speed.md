---
title: "Warm and attach launch speed: near-instant attach, async housekeeping, and O(1) pack fast paths"
date: 2026-12-24
status: accepted
stage: DECIDED
next: "Execute the ordered build items in §5 alongside concurrent-startup-dag and container-boot-and-teardown-perf for v0.25.0"
tags: [design, performance, launch, attach, packs, v0.25]
summary: "Trace-backed v0.25.0 launch-speed plan targeting < 500 ms attach to running jails (down from 18.0 s p50), ~1.5–2.0 s warm fresh launches (down from 8.5 s p50), and < 500 ms yolo host launches (down from 2.9 s p50) by fixing attach short-circuiting, evicting housekeeping from the critical path, parallelizing startup and loopholes, and replacing O(N) pack/Lua/git walks with O(1) identity caches."
vantage:
  status-chip: true
---

# Warm and attach launch speed: near-instant attach, async housekeeping, and O(1) pack fast paths

**Status:** 2026-12-24. Accepted for `v0.25.0` by owner direction; backed by 50 host launch/attach traces and 50 `yolo host` perf blocks in `/ctx/host-yolo-logs/` (`2026-12-18`–`2026-12-24`, `podman-self`). Codebase verified at `2cff23675`.

> **In short.** Real host traces show attaching to an already-running jail takes **18.0 s p50** (`40.9 s` max) — twice as slow as a warm fresh launch (**8.5 s p50**) — because attach still runs config validation, pack refresh, pack staging, context recording, and runtime readiness before short-circuiting. On warm fresh launches, `housekeeping.slot` alone takes **3.91 s p50 (40.2% of wall time)** while pack/skill staging, fork-build checks, loophole startup, `derive.lua` evaluation, and entrypoint boot run serially or repeat O(N) walks. This design enumerates every measured attach, warm-fresh, pack-side, algorithmic, and `yolo host` win for `v0.25.0`.

**Reads with:** [`concurrent-startup-dag.md`](concurrent-startup-dag.md) (host startup DAG Region A/B wiring), [`container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md) (entrypoint single pack load, parallel boot lanes, fail-closed boot-artifact cache), and [`copier-cache-and-housekeeping-handoff.md`](copier-cache-and-housekeeping-handoff.md) (post-ready housekeeping handoff).

---

## 1. Measured baseline (2026-12-18 to 2026-12-24 host traces)

| Launch category | Traces | p50 wall | p95 wall | Max wall | v0.25.0 target |
| :--- | ---: | ---: | ---: | ---: | :--- |
| Attach to running jail | 4 | **17,981 ms** | 37,751 ms | 40,891 ms | **< 500 ms** |
| Warm fresh launch | 4 | **8,490 ms** | 12,106 ms | 12,707 ms | **~1,500–2,000 ms** |
| `yolo host` launch | 50 | **2,896 ms** | 4,743 ms | 16,951 ms | **< 500 ms** |

Top measured bottlenecks driving every win below:

- **Attach:** `launch.probe.config` (`2,960 ms`), `launch.refresh_configured_packs` (`2,769 ms`, 20 `refresh.fetch_step` calls), `launch.record_context` (`2,143 ms`), `launch.stage_packs` (`2,043 ms`), `launch.early_config_approval` (`1,060 ms`), `launch.probe.runtime` (`531 ms`), `launch.prepare_pack_pins` (`495 ms`), `attach.running_pack_view` (`475 ms`), `launch.refresh_jail_briefings` (`125 ms`), plus `launch.select_home` (`37.0 s` max) and `attach.live_apply` (`5.39 s` max).
- **Warm fresh:** `housekeeping.slot` (`3,913 ms`, 40.2% wall), `launch.stage_packs` + `launch.materialize_packs` (`1,888 ms`), `launch.prepare_fresh_skills` (`827 ms`), `container.create` + `await_container_spawned` (`815 ms`), `launch.fork_builds` (`585 ms`), `launch.refresh_configured_packs` (`461 ms`), `write_config_artifacts` + `post_briefing.disclosures` + `refresh_jail_briefings` (`677 ms`), `launch.start_loopholes` (`192 ms`, 31 sequential per-loophole starts), and in-container `generate_shims` + `configure_pack_surfaces` (`321 ms`–`3.6 s`).
- **`yolo host`:** Pack refresh eats `0.5–2.6 s` with advance/preflight/render ~`0.5 s` each.

---

## 2. Attach-to-running-jail wins (A1–A5)

- **A1 — True early running-jail attach gate at the top of `Run()`:** Immediately after workspace and container-name resolution in `internal/cli/run/run.go`, run one combined runtime probe (`podman inspect <cname>` / `container inspect`) returning running state, env, and mounts in a single subprocess call. When the jail is already running and no mutating flags require fresh staging, bypass `launch.probe.runtime`, `launch.refresh_configured_packs`, `launch.stage_packs`, `launch.early_config_approval`, and `launch.prepare_pack_pins` completely.
- **A2 — Fix `tryFastWarmAttachPacks()` fallthrough and make `.live` + cached running-jail contract authoritative:** Diagnose and eliminate why all 4 host attach traces fell through `tryFastWarmAttachPacks()` (`internal/cli/run/packtree.go`) into full pack refresh and staging. Persist a fail-closed running-jail contract digest (setup, network, provider, pack root) so bare attach validates identity in O(1) without full config/pack re-materialization.
- **A3 — Eliminate the `2.14 s` `launch.record_context` cost on attach:** Profile and replace any synchronous scan, lock wait, or repeated subprocess inside `launch.record_context` with O(1) cached/async context recording (never blocking `podman exec`).
- **A4 — Digest-gated no-op for `refreshJailBriefings()` and `deliverChannel()` on attach:** Compare the running jail's booted mechanics/pack/selection/grant/env digest before calling `refreshJailBriefings()` (`internal/cli/run/run.go`) or `deliverChannel()`; on exact match, perform zero file rewrites and zero redundant provider pre-flights.
- **A5 — Deduplicate attach runtime probes and move diagnostic launch checks off the attach path:** Reuse the single `inspect` CID/env/mounts result across `probeRunningContainer`, keeper check, and `inspectContainerEnvAndMounts`, and run non-contract diagnostic checks asynchronously.

---

## 3. Warm fresh-launch wins (W1–W5)

- **W1 — Evict `housekeeping.slot` (`3.91 s` p50, 40.2% wall) completely off the critical path:** Ensure `housekeeping.slot` never executes synchronously before `child.spawned` (true detached/post-ready handoff, verifying zero regression in trace timeline `invocation.start -> child.spawned`).
- **W2 — Wire host `startupDAG` Region A and Region B ([`concurrent-startup-dag.md`](./concurrent-startup-dag.md)):** Overlap `probe.config`, `probe.runtime`, `refresh_configured_packs`, `fork_builds`, `auto_load_image`, `resolve_mise_store`, and `prepare_fresh_skills` on the already-landed `startupDAG` engine (`internal/cli/run/startupdag.go`).
- **W3 — Parallelize `launch.start_loopholes` (`internal/cli/run/loopholesruntime.go`):** Start independent per-jail loophole daemons concurrently (traces show 31 sequential `launch.start_loophole` calls across 4 warm launches) while preserving deterministic refusal order and clean teardown on error.
- **W4 — Skip warm no-op work in `launch.fork_builds`, `launch.prepare_fresh_skills`, and `write_config_artifacts`:** Gate warm fork-build checks (`585 ms`), skill resolution/staging (`827 ms`), and config/briefing artifact writes (`677 ms`) on a single O(1) input-digest check so unchanged warm starts reuse verified outputs without re-walking or re-staging.
- **W5 — Land in-container entrypoint parallelism, single pack load, and fail-closed boot-artifact cache ([`container-boot-and-teardown-perf.md`](./container-boot-and-teardown-perf.md)):** Land `CBT-D1` (single pack-tree load + Node-floor memo), `CBT-D3` (parallel boot lanes), and `CBT-D5` (fail-closed SHA-256 cache for shims, launchers, and CA bundle).

---

## 4. Pack-side, algorithmic, and `yolo host` wins (P1–P6)

- **P1 — Memoize `derive.lua` VM/script compilation and results per staged pack:** Stop re-reading and re-instantiating `GopherLuaVM` across `DerivedSurfaces`, `AgentEnv`, and briefings (`internal/packload/deriveenv.go`, `derivebriefing.go`).
- **P2 — Carry content digests inside warm pack snapshots:** Eliminate the second `WalkDir` + SHA-256 pass in `writePackTreeDigests` (`internal/cli/run/packtree.go`) on every warm snapshot hit for local and fetched packs.
- **P3 — O(1) immutable commit/mtime fingerprinting in `packfastpath.go`:** Replace repeated `git rev-parse` calls and full local-pack `WalkDir` metadata walks (`internal/cli/run/packfastpath.go`) with lock/commit identity keys and parent-directory mtime short-circuits; invoke `git` only when genuinely uncached or dirty.
- **P4 — Eliminate full-tree relink walks on unchanged warm pack-tree hits:** Reuse immutable staged pack trees directly (or via atomic copy-on-write/clone/bind where safe) instead of walking and hardlinking every file into a brand-new `pack-trees/<stamp>/` directory on every warm launch.
- **P5 — Eliminate redundant pack-diff serialization when `.live` root identity matches:** Short-circuit `diffPackSetsWithMeta` (`internal/cli/run/packtree.go`) in O(1) when staged and booted pack-root digests are byte-identical.
- **P6 — Apply O(1) pack-refresh TTL / commit-pin fast path to `yolo host`:** Eliminate the `0.5–2.6 s` per-invocation pack refresh and redundant render work on warm `yolo host` launches (`host-notch-perf.log`, `2.90 s` p50 → `< 500 ms`).

---

## 5. Ordered v0.25.0 build items

1. **Item 1 (`W1` + `A3`) — Evict `housekeeping.slot` from warm-launch critical path and eliminate `2.14 s` `launch.record_context` latency:** Detach `housekeeping.slot` strictly post-ready/out-of-band and make `launch.record_context` O(1)/non-blocking; pin with trace-span ordering and timing regression tests.
2. **Item 2 (`A1` + `A2` + `A4` + `A5`) — Near-instant attach fast path (`< 500 ms`):** Early single-`inspect` running-jail gate at the top of `Run()`, fix `tryFastWarmAttachPacks()` fallthrough, fail-closed running-jail contract cache, and digest-gated no-op for `refreshJailBriefings()` and `deliverChannel()`.
3. **Item 3 (`P1` + `P2` + `P3` + `P5`) — O(1) pack identity, snapshot digest carry-through, and `derive.lua` memoization:** Memoize `derive.lua` per staged pack, embed digests in warm snapshots, replace repeated `git`/`WalkDir` fingerprints with commit/mtime keys, and O(1)-short-circuit identical pack diffs.
4. **Item 4 (`W3` + `W4` + `P4`) — Parallel `start_loopholes` and digest-gated warm skill/fork-build/pack-tree reuse:** Parallelize loophole startup, digest-gate warm skill/fork-build/artifact no-ops, and avoid full-tree relink walks on unchanged snapshots.
5. **Item 5 (`P6`) — Fast warm `yolo host` launches (`< 500 ms`):** Avoid redundant pack refresh and re-render on unchanged `yolo host` invocations.
6. **Companion `v0.25.0` items already tracked in sibling designs:** Host `startupDAG` Region A/B wiring ([`concurrent-startup-dag.md`](concurrent-startup-dag.md)) and entrypoint single-load/parallel-boot/artifact-cache ([`container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md)).

---

## 6. Implementation Status

Status as of `97a96892b` on `main`, except `A1` and `A2`, which are as of `808a15efe`. Each item below names the landed commit(s) or the reason it is not landed. Items not listed are not started.

| Item | Status | Evidence |
| :--- | :--- | :--- |
| `W1` | Already satisfied | `internal/cli/run/run.go` runs `housekeeping.slot` as a detached post-ready handoff (`housekeepingSlots.Go`) after `child.spawned`. |
| `A1` | Landed, in part | `d8a38ad9b`, `554629744`: early running-jail gate at the top of `Run()`, for Podman. Repairs: `c5e10ba47` takes the project lock first and drops the gate's answers with the lock; `00a6a5293` skips the early config approval on a hit and keeps fresh launches off the attach pack path. Not built: bypassing `launch.prepare_pack_pins`, and a gate for Apple Container ([Blockers 1 and 3](warm-and-attach-launch-speed-plan.md#blockers)). |
| `A2` | Landed, in part | `b6884d01c`: `tryFastWarmAttachPacks()` fallthrough diagnostics and `packStageMeta` comparison. `808a15efe`: the comparison reads the booted tree's recorded digests. Not built: the persisted running-jail contract digest ([Blocker 2](warm-and-attach-launch-speed-plan.md#blockers)). |
| `A3` | Landed | `82ecdb5f1`: `recordLaunchContext` reuses the persisted `.pack-tree-digests.json`. |
| `A4` | Landed | `28e7a38aa`: `WriteBriefing` returns `(changed bool, err error)`. `c804d9704`: `deliverChannel` Podman digest gate; Apple Container always delivers. |
| `A5` | Dropped | Real Podman already performs a single `env+mounts` inspect, so there is nothing to deduplicate. |
| `P1` | Landed | `0e8f4798d`: `derive.lua` memoization. |
| `P2` | Landed | `0e8f4798d`: snapshot content-digest carry-through. |
| `P3` | Landed | `d04517d18`: O(1) commit and local-edit snapshot keys in `packfastpath.go`. |
| `P4` | Landed | `e7b163113`: Option b. Manifest-driven warm snapshot population with `WalkDir` fallback, preserving [`OQ-PK2`](../reference/pack-system.md#oq-pk2) (one immutable tree per launch). |
| `P5` | Landed | `0e8f4798d`: O(1) identical-root short-circuit in `diffPackSetsWithMeta`. |
| `P6` | Landed | `6565d1512`: Option B. `stamps/launch-frozen.json` gives an O(1) skip for held 40-hex commit-pinned git packs. Branch and tag packs keep `LPC-D1`. |
| `W2` | In flight (companion) | Host `startupDAG` Region A/B wiring, tracked in [`concurrent-startup-dag.md`](concurrent-startup-dag.md). |
| `W3` | Landed | `29e5ed669`: parallel `startLoopholesMatching` with deterministic canonical-index refusal order. |
| `W4` | Landed | `26db39840`: `FBD-D1`-safe exact-mark cache in `internal/capture/exactmarks.go` skips the full `capture.Scan` on warm plain-fork hits. `launch.prepare_fresh_skills` intentionally has no serialized `SkillRowPlan` cache. |
| `W5` | In flight (companion) | Entrypoint single-load, parallel boot lanes, and boot-artifact cache, tracked in [`container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md). |

**Measured attach.** The `< 500 ms` attach target is **met** on the nested Podman measurement taken after attach receipts (`r1`–`r4`, `r6`, `r8`–`r10`) landed: a median of **270.6 ms** to `child.spawned` across three matching attaches (`295.8 ms`, `264.3 ms`, `270.6 ms`, all `receipt=hit` on `attach.fast_pack_path`) at `c0335f7a0`, down from `624 ms` at `808a15efe` (nested, loaded machine, `podman info --format '{{.Host.Security.Rootless}}' = false`, 7 shipped packs, so still a nested-jail time rather than a host time). The trace IDs, spans, `load_booted` median (`6.1 ms`), and limits of that run are in [the attach-receipt plan's r5 measurement record](attach-receipt-plan.md#measured-attach-after-r6).
