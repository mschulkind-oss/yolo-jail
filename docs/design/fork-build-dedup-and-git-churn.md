---
title: "Cross-workspace fork-build deduplication, host CPU contention hints, and guardrails git fast path"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Implement FBD-D1 in internal/cli (forkbuild/patchedadvance/capturematerialize), FBD-D2 and FBD-D3 in internal/cli (host build slot pool and CPU PSI progress hints), and FBD-D4 in internal/entrypoint (zero-fork guardrails git shim)"
tags: [startup-perf, fork-build, concurrency, progress, guardrails, git]
summary: "Settled design addressing YOLO-JAIL-12: content-addressed cross-workspace deduplication for fork builds, a host-wide build-jail concurrency cap, live build phase and Linux CPU PSI contention hints, a zero-fork fast path for the guardrails git shim, and the measured scope boundary for in-jail git exec churn."
vantage:
  status-chip: true
---

# Cross-workspace fork-build deduplication, host CPU contention hints, and guardrails git fast path

**Status:** 2026-12-11. Nothing built yet. Evidence verified against `1ef5f01f3`.

> **In short.** `yolo-jail` already stores fork builds and locks globally under `~/.local/share/yolo-jail/`. Cross-workspace reuse still misses when packs name one fork differently or pin the same commit through different refs. Concurrent launches also stack unbounded `fork-build-jail` processes and hide host CPU saturation behind silent progress lines. This design keys build locks and lookups by build content and caps parallel build jails host-wide. It surfaces build phases and Linux CPU pressure on the progress line. It also gives `packs/guardrails`'s `git` shim a zero-fork fast path to eliminate `yolo-jail`'s per-`git` fork overhead.

**Why it matters.** Under host CPU saturation, a workspace launch stalled for ~8 minutes inside `yolo internal fork-build-jail` with no contention hint. The Linux kernel's CPU Pressure Stall Information (`CPU PSI`, read from `/proc/pressure/cpu`) showed `some avg10=87.05%` — meaning at least one runnable task waited for CPU during 87.05% of the last 10 seconds. At the same time, `hurld` (the host's telemetry daemon) measured ~25.5 `git` exec/s inside `yolo-yolo-jail` `podman-self` containers alongside 766 D-state stalls (processes blocked in Linux uninterruptible sleep, typically waiting on disk or filesystem locks). Code inspection shows `yolo-jail` originates zero periodic `git` execs inside containers. However, its `guardrails` `git` shim adds one `/bin/sh` exec and three subshell forks to every `git` call.

**The shape.** Three host-side build improvements in `internal/cli` (content-keyed deduplication, a host-wide file-locked build-slot pool, and phase + CPU PSI progress hints) paired with a zero-fork POSIX shell fast path in `internal/entrypoint/guardshim.go` and `internal/entrypoint/guardgit.go`.

**Cost.** One small lock family (`build-slot-<idx>.lock`) under `paths.GlobalStorage()/locks/`, one extra receipt record appended when a second fork adopts an existing content-identical build entry, and zero image, CLI-flag, or `flake.nix` changes.

**Start at [§2](#2-design-decisions)** — the five decisions (`FBD-D1`–`FBD-D5`). Everything else follows from them.

**Needs your ruling:** None. `FBD-D1`–`FBD-D5` are designer decisions grounded in the saved request ([`item-idea-3e38957ea6.txt`](../intake/item-idea-3e38957ea6.txt)) and standing repository invariants; the owner may overturn any of them.

**Reads with:** [`fork-build-dedup-and-git-churn-plan.md`](fork-build-dedup-and-git-churn-plan.md) (companion implementation seed), [`host-launch-coalescing.md`](host-launch-coalescing.md) (sibling startup-perf slice for `preparation.check` and `launch.auto_load_image`), [`sealed-build-cache.md`](sealed-build-cache.md) and [`circleci-style-build-caches.md`](circleci-style-build-caches.md) (in-build download and keyed directory caches), [`patched-forks.md`](../reference/patched-forks.md) (`PF-D7`, `PF-D17`, `PF-D79`), [`pi-extension-store-builds.md`](../reference/pi-extension-store-builds.md) (`XB-D10`, `XB-D56`), and [`report-tiers.md`](../reference/report-tiers.md) ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)).

---

## 1. Current state and root-cause findings

Inspection of the tree at `1ef5f01f3` separates what already works from the concrete gaps behind `YOLO-JAIL-12`:

1. **Fork build storage and same-ID locking are already global, but four gaps remain.**
   - `paths.CapturesDir()` ([`paths.go`](../../internal/paths/paths.go)) and `forkBuildLockPath` (`~/.local/share/yolo-jail/locks/fork-build-<id>.lock`, [`forkbuild.go`](../../internal/cli/forkbuild.go)) are machine-wide, and `buildFork` already waits on the lock and re-checks the store after acquiring it.
   - **Pack-name split on patched builds:** `patchedBuildID` ([`forkbuild.go`](../../internal/cli/forkbuild.go)) hashes `f.Key()` (`<pack>/<bin>`) into the lock ID, and `resolvePatchedBuildGuarded` ([`patchedadvance.go`](../../internal/cli/patchedadvance.go)) requires `r.Fork == fork`. Two workspaces declaring the identical upstream repo, commit, build command, outputs, and patch series under different pack names miss each other's store entry and run duplicate `fork-build-jail` children concurrently.
   - **Newest-wins and `?ref=` sensitivity on plain forks:** `resolveForkBuildGuarded` ([`capturematerialize.go`](../../internal/cli/capturematerialize.go)) calls `capture.Select` (newest entry per `(Bin, Platform, Source)`) with `?ref=` preserved in `Source`. Two workspaces pinned to the same commit via different refs, or to two different revisions both present in `captures/`, miss each other and trigger redundant rebuilds.
   - **Process-local build concurrency cap:** `SlotBuildJails(rt)` ([`buildslot.go`](../../internal/cli/run/buildslot.go), `min(4, max(1, cpus/2))` on container runtimes, `1` on Apple Container and `macos-user`) is enforced only by an in-process `fifoSem` ([`buildpool.go`](../../internal/cli/buildpool.go)). Concurrent launches across workspaces can stack `N * SlotBuildJails` parallel `fork-build-jail` containers at once, amplifying host CPU saturation.
   - **Opaque progress and missing CPU-saturation hints:** `buildRun.phase` ([`buildreport.go`](../../internal/cli/buildreport.go)) updates the pool's progress line only when `detail` starts with `"waiting"` (lock wait); active phases (`checking out`, `replaying`, `building`) stay hidden in the build log, non-TTY 15-second heartbeats omit build activity, and nothing reads host CPU pressure (`/proc/pressure/cpu`).
2. **`yolo-jail` originates zero periodic `git` execs in `podman-self` containers, but `packs/guardrails` amplifies every caller's `git` exec.**
   - Every in-jail `yolo-jail` subsystem executes **0** periodic `git` commands. This covers `yolo-jaild` (all subcommands), `yolo internal footer` ([`footer.go`](../../internal/footer/footer.go)), `yolo-entrypoint` (`configureGit` is `notContainer` in [`bootsteps.go`](../../internal/entrypoint/bootsteps.go)), `packs/git` (`git-remote-yolo` only triggers on network remotes), static shell prompts ([`shell.go`](../../internal/entrypoint/shell.go)), and all pack footer and `packs/herdr` agent-state hook scripts. `yolo-jaild reap-worktrees` runs at most once per hour via `.yolo-reap.stamp`, and `gh` and `yolo access` run `git` only on explicit invocations.
   - When `packs/guardrails` is selected, `~/.yolo/bin/block/git` ([`guardshim.go`](../../internal/entrypoint/guardshim.go), [`guardgit.go`](../../internal/entrypoint/guardgit.go)) sits first on `PATH` and runs `/bin/sh` on **every** `git` invocation. Before checking whether the subcommand is `git clean`, it evaluates `_yg_wsr=$(_yg_dir "$_yg_ws")` (two subshell forks plus `cd -P` and `pwd -P`) and wraps `_yg_git "$@"` in a third subshell. At 25.5 `git` exec/s, that adds ~25.5 `/bin/sh` execs/s and ~76.5 unnecessary subshell forks/s (~102 extra process creations/s). That extra process churn worsens kernel Virtual File System (`VFS`) and uninterruptible-sleep (`D-state`) contention. On `git clean`, the shim also spawns two separate `git rev-parse` calls instead of one.

---

## 2. Design decisions

All five decisions below are **designer's decisions** grounded in the saved request ([`item-idea-3e38957ea6.txt`](../intake/item-idea-3e38957ea6.txt)) and standing repository invariants, reversible by the owner.

### 2.1 Content-addressed cross-workspace fork-build deduplication (`FBD-D1`)

Deduplicate fork builds across workspaces and pack names by exact build content while preserving per-fork receipt attribution and retirement safety:

1. **Content-keyed build lock.** Key `forkBuildLockPath` on the content identity `(bin, buildSource, commit, recipe, platform)`, omitting `f.Key()` and using `buildSource = packsrc.BuildSource(source)` (stripping `?ref=`) for both plain and patched forks. Two concurrent launches building the same artifact under different pack names or `?ref=` spellings then serialize on one lock instead of starting parallel `fork-build-jail` containers. Keep `stagingID` derived from `b.id()` so staging workspaces stay unambiguous.
2. **Cross-pack exact-match adoption for patched forks and extensions.** In `resolvePatchedBuildGuarded` ([`patchedadvance.go`](../../internal/cli/patchedadvance.go)), prefer an exact match with `r.Fork == fork`. When none exists, scan for the newest admitted build `capture.Record` matching `(r.Bin == bin, r.Platform == platform, r.Source == source, r.Revision == commit, r.Recipe == recipe)` with non-empty `r.Source` and `r.Recipe` (`capturerecords.Read` populates `Source`, `Revision`, and `Recipe` only for `capturerecords.ReceiptKindBuild` receipts). When adopting an entry built under another `r.Fork`, append a receipt record naming the adopting `fork` onto that entry under the build lock (or atomically via the capture store's receipt writer) so:
   - `(*advance).onlyThisFork(e.Records)` automatically sees both forks and refuses to retire the shared entry while the other fork still uses it;
   - `(*advance).building(e.Records)` checks the content-keyed lock (`contentBuildID(...)`) rather than a fork-specific lock; and
   - future launches of the adopting fork hit the fast `r.Fork == fork` path immediately.
   Never adopt across differing `Bin`, `Platform`, `Source` (repo+subdir), `Revision`, or `Recipe` (which includes build command, produces list, subdir, and patch series digest).
3. **Exact-match scan and ref-stripped matching for plain forks.** Replace `capture.Select`'s single newest-entry check in `resolveForkBuildGuarded` ([`capturematerialize.go`](../../internal/cli/capturematerialize.go)) with a `capture.Scan` exact match on `(r.Bin == bin, r.Platform == platform, packsrc.BuildSource(r.Source) == packsrc.BuildSource(source), r.Revision == revision, r.Recipe == recipe)` (taking the newest exact match). Only when no exact match exists in the store does it fall back to the existing `forkBuildMissNoPrior` / `forkBuildMissRevision` / `forkBuildMissRecipe` diagnostics.

**Rejected alternatives:**

- *Dropping `r.Fork` from receipts entirely.* Breaks per-fork retirement safety (`onlyThisFork` in `reapOthers` / `reapOne`) and `yolo stores` attribution.
- *Sharing builds across differing `Recipe` or `Platform` values.* Unsafe: different build commands, outputs, patch series, or target platforms produce different artifacts.

### 2.2 Host-wide build-jail concurrency cap (`FBD-D2`)

Enforce `SlotBuildJails(rt)` across all `yolo` processes on the host, not only within one launch's `buildPool`:

1. **File-locked slot pool under `paths.GlobalStorage()/locks/`.** Add a host-wide slot allocator (`hostBuildSlot` in `internal/cli/hostbuildslot.go`) owning `K = run.SlotBuildJails(rt)` lock files under `filepath.Join(paths.GlobalStorage(), "locks")`, named `build-slot-0.lock` through `build-slot-(K-1).lock`. Acquire a host build slot only after the per-key `pidlock` confirms a build is needed, so cache hits and waiters hold zero host slots. Each worker tries a non-blocking flock (`LOCK_NB`) across slots `0..K-1`. When all `K` slots are busy, it waits in a bounded retry cycle that honors `ctx` cancellation.
2. **Loud wait disclosure and span.** When all `K` host slots are occupied by other workspaces' builds, emit a `waiting for a host build slot (K/K busy)` note through `poolItem.setNote` ([`buildpool.go`](../../internal/cli/buildpool.go)) and record wait duration under a dedicated `preparation.host_build_slot_wait` perf span.
3. **Fail-open on lock-dir error.** If `paths.GlobalStorage()/locks/` cannot be created or locked, emit a single dim warning and fall back to the existing in-process `fifoSem` so a degraded lock directory never blocks a launch.

**Rejected alternatives:**

- *A single global build lock (`K = 1` on Linux).* Serializes independent builds even on idle multi-core hosts, regressing multi-fork launch latency (`XB-D10`).
- *Introducing a host build-queue daemon.* Adds daemon lifecycle and IPC complexity when `K` advisory lock files (`K <= 4`) provide crash-safe, kernel-reaped cross-process bounding with zero background process.

### 2.3 Live build phases and host CPU saturation hints (`FBD-D3`)

Make long-running `fork-build-jail` waits legible on both TTYs and non-TTY streams when the host is saturated:

1. **Surface active build phases on the pool progress line.** Update `buildRun.phase` ([`buildreport.go`](../../internal/cli/buildreport.go)) so `poolItem.setNote` displays concise active phases (`checking out`, `replaying`, `building`, `waiting for pid <N>`, `waiting for host build slot`) rather than hiding every non-`"waiting"` phase in the build log.
2. **Linux CPU PSI contention hint.** Add a small, pure-Go pressure reader (`internal/cli/hostpressure.go`) that parses Linux `/proc/pressure/cpu` (`some avg10=<float>`). Once a build pool has run for at least `HostContentionHintAfter = 10 * time.Second` and sampled `some avg10 >= HostCPUSaturationPSI` (default `25.0` percent), append a concise clause to `buildPool.renderLocked()`, such as `host CPU busy (PSI 87%)`. Both TTY redraws and non-TTY 15-second heartbeats then explain why a build is slow.
   - Sample at most once per `5 * time.Second` (cached behind a clock seam for deterministic event-driven tests) so reading `/proc/pressure/cpu` adds negligible overhead.
   - On non-Linux hosts, or whenever `/proc/pressure/cpu` is absent or unreadable, degrade silently to no hint (zero warnings, zero errors).
   - Never print a hint below `HostCPUSaturationPSI` or before `HostContentionHintAfter`, keeping warm and uncontended launches visually unchanged.
3. **Perf trace attribution.** Record `host_cpu_psi_avg10` (when readable) as a numeric attribute on `preparation.build` spans so host perf traces immediately distinguish CPU-saturated runs from regressions in the build command itself.

**Rejected alternatives:**

- *Using `loadavg` on Linux as a fallback when PSI is unavailable.* Load average conflates uninterruptible I/O wait with CPU saturation and varies with core count; Linux PSI (`some avg10`) directly measures CPU stall percentage and matches `hurld`'s telemetry (`CPU PSI some avg10=87.05%`).
- *Suppressing or shortening `forkBuildWaitBound` (`20m`) under saturation.* A saturated host needs *clearer* progress, not premature build kills.

### 2.4 Zero-fork fast path for the `guardrails` `git` shim (`FBD-D4`)

Eliminate `yolo-jail`'s per-`git`-call fork amplification in `packs/guardrails` without changing any `git clean` safety rule:

1. **Pure-shell `clean` detection before any subshell or `cd -P`.** In `guardScript` ([`guardshim.go`](../../internal/entrypoint/guardshim.go)) and `guardGit` ([`guardgit.go`](../../internal/entrypoint/guardgit.go)), when `tool == "git"`:
   - Scan `"$@"` first using a pure-POSIX-shell `for _yg_a in "$@"` loop (zero subshells, zero `shift`, zero `cd -P`, zero `pwd -P`) that recognizes Git's global options and detects whether the subcommand is `clean`.
   - When the subcommand is **not** `clean` (the 99.9%+ case: `status`, `rev-parse`, `diff`, `log`, `fetch`, `commit`, `worktree`, etc.), fall straight through to `exec "$realBin" "$@"` — **zero** subshell forks, **zero** `_yg_dir` / `cd -P` calls, and **zero** extra `git` execs.
   - Only when the subcommand **is** `clean` do we run `_yg_wsr=$(_yg_dir "$_yg_ws")` and invoke `(_yg_git "$@") || exit $?` with the exact existing pathspec and dry-run checks.
2. **Collapse the two `git rev-parse` calls on `git clean` into one.** In `_yg_git` ([`guardgit.go`](../../internal/entrypoint/guardgit.go)), replace the two separate `_yg_git_query --show-toplevel` and `_yg_git_query --show-prefix` calls with a single `git rev-parse --show-toplevel --show-prefix` invocation (parsing the two lines in shell, preserving the exact handling of an empty `--show-prefix` line at repo root), cutting `git clean`'s helper execs in half.
3. **Preserve every existing refusal and bypass invariant.** `YOLO_BYPASS_SHIMS=1`, chained `-C` / `-c` / `--git-dir` / `--work-tree`, `--icase-pathspecs`, dry-run `-n`, and every existing case in [`guardgit_test.go`](../../internal/entrypoint/guardgit_test.go) and [`guardshim_test.go`](../../internal/entrypoint/guardshim_test.go) must behave identically.

**Rejected alternatives:**

- *Replacing the `git` guard shim with a compiled Go binary in `cmd/`.* Adds a new shipped binary to `flake.nix` and `scripts/stage-source-bundle.sh` for marginal gain over a zero-fork POSIX `sh` fast path; can be revisited later only if `/bin/sh` exec itself measures as a bottleneck in `hurld`.
- *Disabling `guardrails`'s `git` guard.* Violates workspace `.yolo` state safety.

### 2.5 Measured scope boundary for originating ~25.5/s `git` churn (`FBD-D5`)

Reducing the originating ~25.5 `git` exec/s rate inside `yolo-yolo-jail` containers is **deliberately not done in `yolo-jail`**. Codebase inspection verified that `yolo-jail` originates **0** periodic `git` execs inside `podman-self` containers ([§1](#1-current-state-and-root-cause-findings)). The originating calls come from in-jail workloads (such as `tillr`, `tillr-status`, agent sessions, or test suites) running inside the container, so those fixes belong to their respective tools. `yolo-jail`'s responsibility is to avoid generating background `git` churn and to stop amplifying caller `git` execs with unnecessary subshell forks (`FBD-D4`).

---

## 3. Non-goals and forbidden behavior

- **Do not weaken build isolation or receipt integrity.** Cross-pack deduplication (`FBD-D1`) must match exact `(Bin, Platform, BuildSource, Revision, Recipe)` and preserve `onlyThisFork` retirement protection by recording the adopting fork's receipt on the shared entry.
- **Do not bypass `SlotBuildJails(rt) == 1` on Apple Container or `macos-user`.** The host slot pool (`FBD-D2`) must use `run.SlotBuildJails(rt)` as its ceiling `K`.
- **Do not suppress launch disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)).** Start lines, seal disclosures, build commands, and wait notices must remain visible.
- **Do not add sleep-based or elapsed-time-bound tests.** Every concurrency, slot-wait, and PSI-sampling test must use channels, barriers, and injected clocks per [AGENTS.md](../../AGENTS.md#testing).
- **Do not break `guardrails` `git clean` protection.** Every existing test in [`guardgit_test.go`](../../internal/entrypoint/guardgit_test.go) and [`guardshim_test.go`](../../internal/entrypoint/guardshim_test.go) must remain green, and the fast path must never misclassify a `git clean` invocation preceded by any supported global option.

---

## 4. Decision Ledger

All `FBD-D*` rows below are **designer's decisions** grounded in the saved request ([`item-idea-3e38957ea6.txt`](../intake/item-idea-3e38957ea6.txt)) and standing repository invariants; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="FBD-D1"></a>`FBD-D1` | **Designer's decision (reversible by owner):** Key cross-process fork-build locks by content `(Bin, BuildSource, Commit, Recipe, Platform)` (ref-stripped, pack-name-independent); allow patched forks/extensions to adopt content-identical entries while appending their own `r.Fork` receipt so `onlyThisFork` protects shared entries; and switch plain-fork lookup from newest-wins `capture.Select` to exact-match `capture.Scan` with ref-stripped source matching. | 2026-12-11 | [§2.1](#21-content-addressed-cross-workspace-fork-build-deduplication-fbd-d1) | No |
| <a id="FBD-D2"></a>`FBD-D2` | **Designer's decision (reversible by owner):** Enforce `run.SlotBuildJails(rt)` across all `yolo` processes on the host via `paths.GlobalStorage()/locks/build-slot-<0..K-1>.lock`, surfacing `waiting for a host build slot` on the progress line and `preparation.host_build_slot_wait` in perf traces, and failing open to the in-process semaphore on lock-dir error. | 2026-12-11 | [§2.2](#22-host-wide-build-jail-concurrency-cap-fbd-d2) | No |
| <a id="FBD-D3"></a>`FBD-D3` | **Designer's decision (reversible by owner):** Surface active build phases on the pool progress line, read Linux `/proc/pressure/cpu` (`some avg10`) at most every 5s to append `host CPU busy (PSI <N>%)` after 10s when `avg10 >= 25.0` (silent no-op when unavailable), and record `host_cpu_psi_avg10` on `preparation.build` spans. | 2026-12-11 | [§2.3](#23-live-build-phases-and-host-cpu-saturation-hints-fbd-d3) | No |
| <a id="FBD-D4"></a>`FBD-D4` | **Designer's decision (reversible by owner):** Give `packs/guardrails`'s `git` shim a zero-fork POSIX shell fast path that detects `clean` before running `_yg_dir` / `cd -P` or spawning any subshell, and collapse `git clean`'s two `git rev-parse` queries into one `git rev-parse --show-toplevel --show-prefix` call. | 2026-12-11 | [§2.4](#24-zero-fork-fast-path-for-the-guardrails-git-shim-fbd-d4) | No |
| <a id="FBD-D5"></a>`FBD-D5` | **Designer's decision (reversible by owner):** Confirm `yolo-jail` originates 0/s periodic `git` execs in `podman-self` containers; keep reducing the originating workload's ~25.5/s `git` rate out of `yolo-jail` scope while eliminating `yolo-jail`'s own `guardrails` fork amplification (`FBD-D4`). | 2026-12-11 | [§2.5](#25-measured-scope-boundary-for-originating-255s-git-churn-fbd-d5) | N/A (scope boundary) |

---

## 5. Queue hand-off

### Add content-addressed cross-workspace fork build deduplication

When two workspaces build the exact same upstream commit and patch series under different pack names, or pin the same commit through different branch or tag refs, the launcher currently misses the existing cached artifact in the global capture store and starts a redundant sealed build container. Under heavy host load, those duplicate builds turn a warm launch into a multi-minute stall. Keying cross-process build locks and capture lookups by exact build content while preserving per-fork receipts lets workspaces share one build and one store entry safely without breaking retirement rules.

- **Outcomes:**
  - Serialize concurrent builds of identical content across different pack names and ref spellings behind one host-wide lock.
  - Reuse content-identical entries in the capture store for both patched and plain forks while recording the adopting fork's receipt so shared entries are not retired prematurely.
  - Replace newest-wins lookup on plain forks with an exact-match scan so workspaces pinned to different revisions or refs do not evict each other's cache hits.
- **Agent Details:**
  - **Ref:** [`docs/design/fork-build-dedup-and-git-churn.md`](fork-build-dedup-and-git-churn.md) (`FBD-D1`), [`docs/design/fork-build-dedup-and-git-churn-plan.md`](fork-build-dedup-and-git-churn-plan.md).
  - **Where:** `internal/cli/forkbuild.go`, `internal/cli/forkbuild_test.go`, `internal/cli/patchedadvance.go`, `internal/cli/patchedadvance_test.go`, `internal/cli/capturematerialize.go`, `internal/cli/capturematerialize_test.go`. This item is code-only and does not edit `docs/design/fork-build-dedup-and-git-churn.md`; frontmatter `next:`, `**Status:**`, and the `FBD-D1` Decision Ledger `Built` row remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/cli -run 'Test.*ForkBuild|Test.*PatchedBuild|Test.*ResolveFork|Test.*ReapOthers'`; event-driven tests asserting: two packs declaring the same `(Bin, BuildSource, Commit, Recipe, Platform)` share one lock file and one capture entry with both `r.Fork` records present; `reapOthers` does not retire a shared entry while the second fork's record remains; `building()` checks the content-keyed lock; plain forks pinned to the same commit via `?ref=main` and `?ref=v1.0.0` (or two workspaces on distinct revisions both in `captures/`) hit without rebuilding; and differing `Recipe` or `Platform` still misses.

<!-- tillr: item id="item-build-cross-workspace-fork-dedup" seat="build" paths="internal/cli/forkbuild.go,internal/cli/forkbuild_test.go,internal/cli/patchedadvance.go,internal/cli/patchedadvance_test.go,internal/cli/capturematerialize.go,internal/cli/capturematerialize_test.go" from="item-idea-3e38957ea6" prose="2" -->

- **c1:** `forkBuild.lockPath()` in `internal/cli/forkbuild.go` keys its lock by content `(Bin, BuildSource, Commit, Recipe, Platform)` with `?ref=` stripped and without `f.Key()`, and `(*advance).building` in `internal/cli/patchedadvance.go` checks that same content-keyed lock (`FBD-D1`).
- **c2:** `resolvePatchedBuildGuarded` in `internal/cli/patchedadvance.go` prefers an exact `r.Fork == fork` match and otherwise adopts the newest content-identical build `capture.Record` matching `(r.Bin == bin, r.Platform == platform, r.Source == source, r.Revision == commit, r.Recipe == recipe)` with non-empty `r.Source` and `r.Recipe`, recording a receipt for the adopting `fork` so `onlyThisFork` protects shared entries from premature retirement (`FBD-D1`).
- **c3:** `resolveForkBuildGuarded` in `internal/cli/capturematerialize.go` scans `capture.Scan` for the newest exact match on `(Bin, Platform, packsrc.BuildSource(Source), Revision, Recipe)` before returning `forkBuildMissNoPrior` / `forkBuildMissRevision` / `forkBuildMissRecipe` (`FBD-D1`).
- **c4:** Event-driven unit tests in `internal/cli/forkbuild_test.go`, `internal/cli/patchedadvance_test.go`, and `internal/cli/capturematerialize_test.go` verify cross-pack lock/entry sharing, `reapOthers` protection of shared entries, ref-independent and multi-revision plain-fork hits, and non-adoption across differing `Recipe` or `Platform`, passing `go test -short -timeout 120s ./internal/cli` (`FBD-D1`).

### Add host build slot cap and CPU contention hints

When several workspaces launch at the same time on one machine, each launcher enforces its build concurrency limit only inside its own process, allowing parallel sealed build containers to pile up and saturate host CPUs. While those builds crawl under contention, the progress line hides active build phases in the log and gives no signal that host CPU pressure is slowing progress. Adding a host-wide build-slot cap and surfacing active build phases alongside Linux CPU pressure hints keeps parallel launches bounded and makes saturated waits immediately legible.

- **Outcomes:**
  - Bound concurrent sealed build containers across all launcher processes on the host to the runtime's slot limit, showing a clear wait note when all host slots are busy.
  - Display active build phases on the pool progress line and append a concise host CPU saturation hint once a build runs past ten seconds under high Linux CPU pressure.
  - Record host slot wait spans and sampled CPU pressure in host performance traces while degrading cleanly when pressure metrics or lock directories are unavailable.
- **Agent Details:**
  - **Ref:** [`docs/design/fork-build-dedup-and-git-churn.md`](fork-build-dedup-and-git-churn.md) (`FBD-D2`, `FBD-D3`), [`docs/design/fork-build-dedup-and-git-churn-plan.md`](fork-build-dedup-and-git-churn-plan.md).
  - **Where:** `internal/cli/hostbuildslot.go` (new), `internal/cli/hostbuildslot_test.go` (new), `internal/cli/hostpressure.go` (new), `internal/cli/hostpressure_test.go` (new), `internal/cli/buildpool.go`, `internal/cli/buildpool_test.go`, `internal/cli/buildreport.go`, `internal/cli/buildreport_test.go`. This item is code-only and does not edit `docs/design/fork-build-dedup-and-git-churn.md`; frontmatter `next:`, `**Status:**`, and the `FBD-D2` / `FBD-D3` Decision Ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/cli -run 'Test.*HostBuildSlot|Test.*HostPressure|Test.*BuildPool|Test.*BuildReport'`; event-driven tests (barriers and injected clocks, zero sleeps) asserting: at most `K` concurrent host slots are granted across callers and a waiting caller emits `waiting for a host build slot` and respects `ctx` cancellation; unwritable lock dir warns and falls back to the in-process semaphore; Linux `/proc/pressure/cpu` parser extracts `some avg10`, suppresses hints below `25.0%` or before `10s`, appends `host CPU busy (PSI <N>%)` at or above `25.0%` after `10s`, and returns unavailable cleanly on missing/malformed files; `buildRun.phase` surfaces active phases on the progress line; and `preparation.host_build_slot_wait` plus `host_cpu_psi_avg10` are recorded in perf traces.

<!-- tillr: item id="item-build-host-slot-cap-and-cpu-hints" seat="build" paths="internal/cli/hostbuildslot.go,internal/cli/hostbuildslot_test.go,internal/cli/hostpressure.go,internal/cli/hostpressure_test.go,internal/cli/buildpool.go,internal/cli/buildpool_test.go,internal/cli/buildreport.go,internal/cli/buildreport_test.go" from="item-idea-3e38957ea6" prose="2" -->

- **c1:** `internal/cli/hostbuildslot.go` implements a host-wide file-locked slot pool (`paths.GlobalStorage()/locks/build-slot-<0..K-1>.lock`, `K = run.SlotBuildJails(rt)`) honoring `ctx` cancellation, emitting a `waiting for a host build slot` callback on contention, and degrading cleanly to the in-process semaphore on lock-dir I/O error (`FBD-D2`).
- **c2:** `internal/cli/buildpool.go` acquires a host build slot before launching a `fork-build-jail` child, records wait time under `preparation.host_build_slot_wait`, and surfaces the slot wait on the pool progress line without taking a host slot for cache hits (`FBD-D2`).
- **c3:** `internal/cli/hostpressure.go` parses Linux `/proc/pressure/cpu` (`some avg10`), caches samples at most every 5 seconds behind an injected clock seam, and degrades silently to unavailable on non-Linux or unreadable files (`FBD-D3`).
- **c4:** `internal/cli/buildreport.go` and `internal/cli/buildpool.go` display active build phases on the progress line, append `host CPU busy (PSI <N>%)` after `10s` when `some avg10 >= 25.0`, and record `host_cpu_psi_avg10` on `preparation.build` perf spans (`FBD-D3`).
- **c5:** Event-driven tests in `internal/cli/hostbuildslot_test.go`, `internal/cli/hostpressure_test.go`, `internal/cli/buildpool_test.go`, and `internal/cli/buildreport_test.go` (using barriers and injected clocks, zero sleeps) cover slot capping, cancellation, degraded lock fallback, PSI threshold/timing/unavailable behavior, phase display, and perf attributes, passing `go test -short -timeout 120s ./internal/cli` (`FBD-D2`, `FBD-D3`).

### Prevent extra subshell forks in the guardrails git shim

Every `git` command run inside a container with the guardrails pack enabled passes through a shell shim that protects workspace state from destructive clean commands. Today that shim unconditionally spawns three subshells and resolves the workspace path with `cd -P` on every `git` invocation before even checking whether the command is `git clean`. When in-jail workloads run `git` dozens of times per second, those extra forks multiply process-creation overhead and worsen filesystem lock stalls. Moving `clean` detection to a zero-fork fast path at the top of the shim and collapsing `git clean`'s two repository queries into one removes that overhead while keeping every safety check intact.

- **Outcomes:**
  - Detect whether a `git` command invokes `clean` in pure shell before spawning any subshell or resolving directories, immediately executing real `git` on all other subcommands.
  - Collapse the two `git rev-parse` helper calls used during `git clean` validation into a single `git rev-parse --show-toplevel --show-prefix` invocation.
  - Preserve every existing `git clean` refusal, global-option parsing rule, and bypass hatch without regressing guardrails tests.
- **Agent Details:**
  - **Ref:** [`docs/design/fork-build-dedup-and-git-churn.md`](fork-build-dedup-and-git-churn.md) (`FBD-D4`, `FBD-D5`), [`docs/design/fork-build-dedup-and-git-churn-plan.md`](fork-build-dedup-and-git-churn-plan.md).
  - **Where:** `internal/entrypoint/guardshim.go`, `internal/entrypoint/guardgit.go`, `internal/entrypoint/guardshim_test.go`, `internal/entrypoint/guardgit_test.go`. This item is code-only and does not edit `docs/design/fork-build-dedup-and-git-churn.md`; frontmatter `next:`, `**Status:**`, and the `FBD-D4` Decision Ledger `Built` row remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/entrypoint -run 'Test.*Guard'`; tests asserting: the rendered `git` guard script checks for `clean` before calling `_yg_dir` or spawning `$(...)` / `(...)` subshells; non-`clean` invocations (including chained global options like `git -C dir -c k=v status`) execute real `git` directly with zero extra `git` execs and zero `_yg_dir` / `cd -P` work; `git clean` issues only one `git rev-parse` invocation (`--show-toplevel --show-prefix`) instead of two, including when `--show-prefix` is empty at the repo root; and all existing `guardgit_test.go` and `guardshim_test.go` refusal/allow/bypass cases pass.

<!-- tillr: item id="item-build-guardrails-git-fastpath" seat="build" paths="internal/entrypoint/guardshim.go,internal/entrypoint/guardgit.go,internal/entrypoint/guardshim_test.go,internal/entrypoint/guardgit_test.go" from="item-idea-3e38957ea6" prose="2" -->

- **c1:** `guardScript` in `internal/entrypoint/guardshim.go` and `guardGit` in `internal/entrypoint/guardgit.go` detect whether the `git` subcommand is `clean` using a pure-POSIX-shell scan of `"$@"` (supporting all currently recognized global options) before running `_yg_dir` / `cd -P` or spawning any subshell, falling straight through to `exec "$realBin" "$@"` for all non-`clean` commands (`FBD-D4`).
- **c2:** `_yg_git` in `internal/entrypoint/guardgit.go` replaces the two separate `git rev-parse --show-toplevel` and `git rev-parse --show-prefix` queries with a single `git rev-parse --show-toplevel --show-prefix` invocation while preserving exact handling of both non-empty and empty prefix lines (`FBD-D4`).
- **c3:** Unit tests in `internal/entrypoint/guardgit_test.go` and `internal/entrypoint/guardshim_test.go` verify the zero-fork fast path for non-`clean` commands, the single `rev-parse` call on `git clean` (both at repo root and in subdirectories), and all existing `git clean` refusal, dry-run, pathspec, and `YOLO_BYPASS_SHIMS=1` invariants, passing `go test -short -timeout 120s ./internal/entrypoint` (`FBD-D4`).
