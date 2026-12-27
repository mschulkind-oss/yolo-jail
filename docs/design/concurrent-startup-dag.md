---
title: "Overlap independent host launch phases in a concurrent startup DAG"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Execute the remaining two build items in §7 Queue hand-off to wire host launch phases and add event-driven concurrency verification"
tags: [design, performance, launch, concurrency, dag, v0.22]
summary: "Models host launch preparation in internal/cli/run as a declarative concurrent DAG with explicit dependency edges so independent probes, pack refreshes, fork builds, image checks, and mise-store resolution overlap down to the critical path while preserving refusal precedence, deterministic output order, lock hierarchy, and perf tracing."
vantage:
  status-chip: true
---

# Overlap independent host launch phases in a concurrent startup DAG

**Status:** 2026-12-12. The `DAG-D1` engine (`startupDAG`, `runDAG`, `nodeBuffer` in `internal/cli/run/startupdag.go`, `startupdag_test.go`) and `progressCoordinator` (`internal/cli/run/launchprogress.go`) landed in `58dd42b79`; wiring host launch phases in `run.go` (`DAG-D2`–`DAG-D7`) remains unbuilt beyond the two existing ad-hoc overlaps (`startImagePrewarm` beside fork builds and `resolveLaunchMiseStoreWithLive` beside `autoLoadImage`). Evidence verified at `415c946bf` (engine landed in `58dd42b79`).

> **In short.** Host launch preparation spends wall time running independent probes, pack refreshes, fork builds, image loads, and mise-store checks in series. Replacing serial sequencing and ad-hoc goroutines with a declarative concurrent DAG (directed acyclic graph) with explicit dependency edges reduces host launch wall time to the critical path while preserving refusal order, non-suppressible disclosures, and lock safety.

**Why it matters.** Measurements in `host-perf.log` (Sessions 13 to 28, recorded in [`item-idea-d152aa7cfe.txt`](../intake/item-idea-d152aa7cfe.txt)) show six host preparation spans consuming seconds to nearly a minute each (`launch.probe.runtime` 0.5 to 4.1s, `launch.refresh_configured_packs` 1.1 to 7.3s, `launch.probe.config` 0.24 to 7.4s, `launch.fork_builds` 1.2 to 26.9s, `launch.auto_load_image` 0.5 to 58s, and `launch.resolve_mise_store` up to 8.8s) because independent phases wait on unrelated work before starting.

**The shape.** A pure DAG definition and bounded concurrent runner in `internal/cli/run` organized into three concurrent preparation stages separated by two serial gates (interactive/attach decisions and the final commit phase), with per-node buffered output flushed in canonical pipeline order, shared Ctrl-C cancellation, and thread-safe perf span attribution.

**Cost.** Replaces two ad-hoc overlap sites (`imageprewarm.go` and the inline mise-store goroutine in `run.go`) with one scheduler abstraction and adds per-node output buffering in `internal/cli/run`. No user-facing config keys, CLI flags, or log formats change.

**Start at [§3](#3-proposed-concurrent-startup-dag)** for the DAG stages, dependency edges, and coordination rules.

**Needs your ruling:** None. Every decision ([DAG-D1](#DAG-D1) through [DAG-D7](#DAG-D7)) follows standing rulings and is recorded in [§6](#6-decision-ledger).

**Reads with:** [`item-idea-d152aa7cfe.txt`](../intake/item-idea-d152aa7cfe.txt) (the verbatim saved idea), [`startup-tracing.md`](startup-tracing.md) (span parenting and log sinks), [`patched-forks.md`](../reference/patched-forks.md#71-cancelling-a-launchs-builds) (two-tier Ctrl-C cancellation, [`BC-D1`](../reference/patched-forks.md#BC-D1)–[`BC-D6`](../reference/patched-forks.md#BC-D6), and cross-process lock hierarchy [`PF-D17`](../reference/patched-forks.md#PF-D17)), [`parallel-build-progress-ui.md`](parallel-build-progress-ui.md) (live terminal progress coordination), and [`forked-programs-as-packs.md`](../reference/forked-programs-as-packs.md#the-sealed-build) (narrowed sealed-build fast path, [`SB-D1`](../reference/forked-programs-as-packs.md#SB-D1)–[`SB-D4`](../reference/forked-programs-as-packs.md#SB-D4)).

---

## 1. Goal and non-goals

### Goal

Reduce host launch wall time to the critical path by overlapping every genuinely independent host preparation phase inside `internal/cli/run` through one explicit, testable DAG scheduler, without altering refusal precedence, trust disclosures, interactive prompt behavior, or cross-process lock safety.

### Non-goals

- **No new config knobs or CLI flags.** Concurrency is an internal host scheduling strategy, not a user-configured feature. A launch keeps its existing no-quiet-mode contract ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)).
- **No changes to in-jail boot or entrypoint steps.** This design covers host-side preparation before container/sandbox exec (`internal/cli/run`), not `yolo-entrypoint`.
- **No speculative mutation before interactive gates.** Config migration (`offerConfigMigration`), config-change approval (`checkConfigChanges`), attach vs. fresh-launch branching, and legacy home migration (`commitHome`) never mutate state speculatively while an earlier gate can still refuse.
- **No changes to perf log file schemas.** `host-perf.log` and `yolo-perf.log` retain their existing formats ([`TR-D8`](startup-tracing.md#53-writers-files-and-trust)).

---

## 2. Current state and measured gaps

All six spans named in [`item-idea-d152aa7cfe.txt`](../intake/item-idea-d152aa7cfe.txt) live in `internal/cli/run`:

| Span | Implementation anchor | Measured range | Current scheduling |
| :--- | :--- | :--- | :--- |
| `launch.probe.config` | `Options.loadAndValidateConfig` in `preflight.go` (called from `Run` in `run.go`) | 0.24 to 7.4s | Serial after `offerConfigMigration`; blocks setup, runtime probe, and pack refresh. |
| `launch.probe.runtime` | `Options.resolveRuntime` in `preflight.go` (called from `Run` in `run.go`) | 0.5 to 4.1s | Serial after `loadAndValidateConfig`, `resolveSetup`, and `refuseNetworkMode`; blocks pack refresh and staging. |
| `launch.refresh_configured_packs` | `Options.refreshPacks` in `packrefresh.go` (called from `Run` in `run.go`) | 1.1 to 7.3s | Serial in Phase 2 after `resolveRuntime`, `resolveHelperPin`, and `selectHome`; skipped on warm attach fast path, dry-run, and narrowed sealed builds. |
| `launch.fork_builds` | `Options.runForkBuildSlotAndRefusals` in `buildslot.go` (called from `runContainer` in `run.go`) | 1.2 to 26.9s | Serial on the fresh-launch branch after `prepareTapPrograms`; internally parallelizes fork/tree builds and kicks off silent `startImagePrewarm`. |
| `launch.auto_load_image` | `Options.autoLoadImage` in `imageload.go` (called from `runContainer` in `run.go`) | 0.5 to 58s | Serial after `runForkBuildSlotAndRefusals`, `resolveJailPrefix`, and `planStorePackages`; overlaps only with an inline goroutine for mise-store prep. |
| `launch.resolve_mise_store` | `Options.resolveLaunchMiseStoreWithLive` in `misestorecutover.go` (called from `runContainer` in `run.go`) | up to 8.8s | Overlaps with `autoLoadImage` via an inline goroutine in `runContainer` (verified by `TestFreshLaunchOverlapsAutoLoadImageAndMiseStore` in `internal/cli/run/hostgapspans_test.go`), but waits until `fork_builds` and `resolve_jail_prefix` finish. |

Two partial ad-hoc overlaps already exist (`startImagePrewarm` in `imageprewarm.go` and the inline `miseDone` goroutine in `runContainer`). Adding more one-off goroutines in `run.go` duplicates cancellation wiring, output buffering, and error precedence logic while leaving three major serial bottlenecks unaddressed:

1. **Pre-staging serialization:** `launch.probe.runtime`, `launch.refresh_configured_packs`, and `launch.probe.config` wait on one another even though reading user pack entries for git refresh does not depend on probing Podman readiness, and probing Podman readiness depends only on resolving the setup from the raw config rather than waiting for full pack-surface config validation.
2. **Fresh-launch prep serialization:** `launch.resolve_jail_prefix`, `launch.resolve_mise_store` (plus `launch.probe_store_prune`), `launch.fork_builds`, and `launch.auto_load_image` have independent inputs once the fresh-launch gate passes, yet `resolve_jail_prefix` and `resolve_mise_store` wait for `fork_builds` to complete, and `auto_load_image` cannot share a unified cancellation/progress contract with `fork_builds` when store-delivered packages or macOS hosts bypass `imageprewarm.go`.
3. **Inconsistent lifecycle and observability:** `startImagePrewarm` sets `opts.Perf = nil` to avoid confusing flat span logs, hiding prewarm work from `host-perf.log`, while `miseDone` buffers warnings manually and drains them only after `autoLoadImage` returns.

---

## 3. Proposed concurrent startup DAG

### 3.1 Pure DAG definition and bounded runner (`DAG-D1`)

Separate the **pure DAG specification** from the **effectful execution engine**:

- **Pure graph layer (`startupDAG`):** Declares named nodes (`ID`, `Order` for canonical pipeline priority, `Deps []string`, `Enabled bool`, and `Run func(ctx context.Context, out *nodeBuffer) error`). Validation runs before any goroutine starts: it rejects duplicate node IDs, unknown dependency IDs, and cycles, returning an explicit internal error rather than deadlocking.
- **Effectful runner (`runDAG`):** Executes enabled nodes as soon as all of their enabled dependencies succeed. Disabled nodes (for example `refresh_configured_packs` on a narrowed sealed build or `resolve_mise_store` inside a jail) are treated as immediately satisfied no-ops so downstream edges stay static and declarative.
- **Bounded concurrency and panic safety:** Each ready node runs in its own goroutine bounded by `maxParallel` (default `8`, matching `SlotChecks` in `buildslot.go`; `0` means unbounded for the small static launch graph). Every goroutine recovers panics, converts them to a node error with stack trace, cancels siblings, and never leaks a goroutine after `runDAG` returns.
- **Degenerate inputs:** An empty graph or a graph with zero enabled nodes returns `nil` immediately with zero goroutines spawned. A single-node graph runs directly without extra synchronization overhead.

### 3.2 Phase graph and explicit dependency edges (`DAG-D2`)

Host launch preparation is structured as three DAG regions separated by two mandatory serial boundaries (the interactive/attach gate and the final commit phase):

```mermaid
flowchart TD
    MIG["offerConfigMigration (serial interactive)"] --> LOAD["loadConfigFileStage (raw config)"]
    LOAD --> CFG["launch.probe.config (validateLoadedConfig)"]
    LOAD --> SETUP["resolveSetup + refuseNetworkMode"]
    LOAD --> REF["launch.refresh_configured_packs (host, non-dry-run, non-narrowed)"]
    SETUP --> RT["launch.probe.runtime"]
    RT --> SKEW["source_skew + resolveHelperPin"]
    CFG --> STAGE["launch.stage_packs (after warm-attach check)"]
    REF --> STAGE
    SKEW --> STAGE
    STAGE --> GATE["Serial Gate: attach decision, checkConfigChanges, check_doorway_placement, workspace lock"]
    GATE --> FORK["launch.fork_builds"]
    GATE --> PREFIX["launch.resolve_jail_prefix"]
    GATE --> MISE["launch.probe_store_prune + launch.resolve_mise_store"]
    GATE --> PLAN["planStorePackages + addImageExtras"]
    PLAN --> IMG["launch.auto_load_image"]
    FORK --> COMMIT["Serial Commit: recordCurrentImage, commitHome, prepareWsState, unifyHome, assembleRunCmd"]
    PREFIX --> COMMIT
    MISE --> COMMIT
    IMG --> COMMIT
```

Explicit dependency rules for each region:

1. **Region A (Pre-staging probes and pack refresh):**
   - `offerConfigMigration` runs first and serially because it may prompt the user interactively and rewrite config files before anything reads them.
   - `loadConfigFileStage` parses the config once and produces immutable inputs for three parallel branches:
     - `launch.probe.config` (`validateLoadedConfig`, excluding pack-refresh network I/O).
     - `resolveSetup` -> `refuseNetworkMode` -> `launch.probe.runtime` -> `source_skew` + `resolveHelperPin`.
     - `launch.refresh_configured_packs` (enabled only when `!o.inJail() && !o.DryRun && !(o.Sealed && o.selectionNarrowed())` and when the warm-attach fast path does not short-circuit). Note: when `loadAndValidateConfig` needs refreshed fetched packs to validate pack-declared surfaces, validation reads the already-present store for core schema checks and defers fetched-pack-dependent checks until `REF` finishes, or `CFG` depends on `REF` only when a selected fetched pack is missing from disk (zero-miss warm launches overlap `CFG`, `RT`, and `REF` completely).
   - **Warm-attach fast path preservation:** When a running container already exists and its staged pack tree matches (`tryFastWarmAttachPacks`), the fast path runs before `REF` starts (or cancels `REF` immediately if `RT` confirms a warm attach) so warm attaches never pay for `launch.refresh_configured_packs` (preserving `warmattachfastpath_test.go`).
2. **Serial Gate (Attach, interactive approval, and lock acquisition):**
   - Runs strictly after Region A succeeds: `holdLaunchLock`, `reapOrphanedJailsSnapshot`, `probeRunningContainer`, `attachExisting` (which exits early on attach), `checkConfigChanges` (interactive prompt), `recomposeForApprovedGrants`, `refusePlacementOfJailDoorways` (`launch.check_doorway_placement`), `writeLaunchConfigArtifacts`, and `prepareOrdinaryPrograms` / `autoCaptureInstallerPrograms` / `prepareTapPrograms`.
   - `autoCaptureInstallerPrograms` stays ahead of Region B's image load on first-ever uncaptured runs so the capture jail's own image load warms the store before the outer launch checks it.
3. **Region B (Fresh-launch concurrent preparation):**
   - Runs strictly after the Serial Gate commits to a fresh launch (under the workspace launch lock).
   - Four independent branches execute concurrently:
     - `launch.fork_builds` (`runForkBuildSlotAndRefusals`).
     - `launch.resolve_jail_prefix` (`resolveJailPrefix`).
     - `launch.probe_store_prune` -> `launch.resolve_mise_store` (`liveYoloContainers` + `resolveLaunchMiseStoreWithLive`, enabled when `!o.inJail() && !o.Sealed`).
     - `planStorePackages` + `addImageExtras` -> `launch.auto_load_image` (`autoLoadImage`).
   - Because `autoLoadImage` now runs directly as a peer DAG node beside `launch.fork_builds`, the separate silent `startImagePrewarm` goroutine in `imageprewarm.go` is retired and subsumed by the DAG node.
4. **Serial Commit Phase:**
   - Runs only after every Region B node succeeds: `recordCurrentImage` ([`OQ-LS3`](../reference/image-retention.md#why-its-this-way)), `commitHome`, `prepareWsState`, `unifyHome`, `deliverChannel`, `stageJailGrant`, `mintBrokerCertificates`, `cache_relocations`, `host_cas_alias`, `stage_host_files`, `assembleRunCmd`, and keeper spawn.

### 3.3 Deterministic refusal precedence and interactive gate isolation (`DAG-D3`)

- **Canonical failure ordering:** Every DAG node carries a static `Order` matching the existing serial pipeline sequence (`probe.config` < `probe.runtime` < `refresh_configured_packs`; `fork_builds` < `resolve_jail_prefix` < `auto_load_image` < `resolve_mise_store`). When a node fails, `runDAG` cancels the region context so siblings stop promptly, waits for all started goroutines to exit, and returns the failure with the **lowest `Order`** whose error is not a derived `context.Canceled`.
- **Interactive gate isolation:** No node inside a concurrent DAG region may read from `o.Stdin` or show an interactive prompt. Interactive prompts (`offerConfigMigration`, `checkConfigChanges`, attach-skew restart prompt, reclaim prompt) live exclusively in the serial boundaries.
- **Doorway placement invariant:** Checking whether a credential **doorway** (the thin host-side adapter bridging a loophole service to a launch, defined in [`HS-D21`](../reference/host-notch-services.md#HS-D21)) is allowed by placement rules (`launch.check_doorway_placement`, [`HS-D34`](../reference/host-notch-services.md#HS-D34)) stays in the Serial Gate before Region B starts, so a refused doorway never wastes time on fork builds or image loads.
- **Non-fatal refresh semantics preserved:** `launch.refresh_configured_packs` never fails a launch directly; fetch warnings buffer onto its node output and resolution reports any missing pack fatally in `stage_packs`, matching `packrefresh.go` today.

### 3.4 Context cancellation and Ctrl-C semantics (`DAG-D4`)

- Each concurrent region creates a derived `ctx, cancel := context.WithCancel(parentCtx)` wired to `InterruptScope` ([`BC-D1`](../reference/patched-forks.md#BC-D1), [`BC-D2`](../reference/patched-forks.md#BC-D2)).
- On the first `SIGINT`, `cancel()` fires immediately so every running node (`podman` probes, git pack refreshes, fork builds, nix image builds, and mise-store probes) receives cancellation through its subprocess context.
- If `launch.fork_builds` was interrupted without a serving build (or under `--update`), or any other required DAG node was interrupted by `SIGINT`, the launch exits `130` with the clear cancellation line and never falls through to a misleading exit `1` refusal.
- A second `SIGINT` while unwinding disarms `InterruptScope` and escalates to the enclosing signal handler ([`BC-D1`](../reference/patched-forks.md#BC-D1)).
- `runDAG` never returns until every spawned node goroutine and its child processes have exited, eliminating orphaned `nix eval` or `git fetch` processes.

### 3.5 Terminal output and live progress coordination (`DAG-D5`)

Concurrent nodes must never interleave partial lines on `o.Stderr` or drop mandatory trust disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)).

- **Per-node buffered emission in canonical order:** Each node receives a private `nodeBuffer` for its standard disclosures, warnings, and refusal lines. When a region completes (or fails), `runDAG` flushes buffers in ascending `Order` up to and including the winning failure node (suppressing secondary cancellation noise from later-ordered siblings).
- **Single-writer live progress coordinator:** Live status lines (such as `"Checking fetched packs for updates"`, image load progress, and [`BUI-D2`](parallel-build-progress-ui.md#BUI-D2)'s `progress.Panel` for fork builds) route through one mutex-guarded `progressCoordinator` owning TTY redraws. On TTYs, active DAG nodes register transient status lines in canonical order; on non-TTY streams, only concise start/done milestones emit without ANSI escape codes. When `progress.Panel` is active during `launch.fork_builds`, peer nodes (`auto_load_image`, `resolve_mise_store`) render as single-line status rows in the same coordinator rather than fighting over cursor positioning.

#### Rejected alternatives

- **Alternative A: Direct uncoordinated writes to `o.Stderr` from each goroutine.** Rejected because parallel pack disclosures, warnings, and refusal blocks would interleave mid-line and corrupt both terminal output and `launch.log`, breaking deterministic test assertions (`TestStagePacksPreservesPrecedenceAndWarningOrder`) and readability.
- **Alternative B: Suppress all live terminal progress until the entire DAG region finishes.** Rejected because `launch.fork_builds` and `launch.auto_load_image` can run for 20 to 60 seconds; hiding progress makes a working launch appear hung and violates the loud-wait expectation in `copylock.go` and `report-tiers.md`.
- **Alternative C: Give each concurrent node its own independent TTY spinner.** Rejected because multiple independent ANSI cursor-rewrite loops tear each other's lines and corrupt `progress.Panel` redraws.

### 3.6 Perf logging and trace attribution (`DAG-D6`)

- **Stable span names and log formats:** Every existing span name (`launch.probe.config`, `launch.probe.runtime`, `launch.refresh_configured_packs`, `launch.fork_builds`, `launch.resolve_jail_prefix`, `launch.auto_load_image`, `launch.probe_store_prune`, `launch.resolve_mise_store`) is emitted with the exact same name and start/end format in `host-perf.log` and `yolo-perf.log` ([`TR-D8`](startup-tracing.md#53-writers-files-and-trust)).
- **Explicit lane/parent attribution:** `perf.Log` is already mutex-safe for concurrent `Span` calls; each DAG node opens its span with explicit parent/lane metadata so concurrent spans never mis-nest under a sibling span under time-enclosure parenting ([`TR-D7`](startup-tracing.md#54-parents)).
- **Sealed narrowed parity:** Narrowed sealed build jails (`o.Sealed && o.selectionNarrowed()`) disable the `refresh_configured_packs` node and omit its span while still emitting `launch.probe.config` ([`SB-D1`](../reference/forked-programs-as-packs.md#SB-D1)–[`SB-D4`](../reference/forked-programs-as-packs.md#SB-D4)).

### 3.7 Lock ordering and cross-process safety (`DAG-D7`)

Running preparation phases concurrently must never introduce cross-process or in-process lock-order inversions:

| Lock | Scope | Acquired by | Ordering invariant |
| :--- | :--- | :--- | :--- |
| Workspace launch lock (`acquireWorkspaceLock`) | Per container name | Serial Gate (before Region B) | Held across all of Region B; never acquired inside a Region B node. |
| Pack mirror lock (`Store.lockMirror`) | Per git mirror | `launch.refresh_configured_packs` (Region A) and fork-check mirror fetches inside `launch.fork_builds` (Region B) | Regions A and B never overlap; inside Region B, fork builds follow [`PF-D17`](../reference/patched-forks.md#PF-D17) (build lock -> record lock -> mirror lock). |
| Image-copy lock (`lockImageCopy`, `ImageCopyLockPath`, `imageCopyLockName` in `internal/image/copylock.go`) | Machine-wide (`locks/image-copy.lock`) | `launch.auto_load_image` (Region B) | Independent of fork-build locks and mise-store probes; never held while acquiring any fork-build or mirror lock. |
| Mise-store enrollment/probe | Host user storage | `launch.resolve_mise_store` (Region B) | Read-only live-container probe plus atomic enrollment; acquires none of the image-copy or fork-build locks. |

Because Region A finishes completely before the Serial Gate acquires the workspace launch lock, and Region B's four parallel branches touch disjoint lock domains (fork-build locks, image-copy lock via `lockImageCopy`, jail-prefix build dir, and mise-store), no circular wait is possible either within one launch or across concurrent launches on the same machine.

---

## 4. Failure paths, degenerate inputs, and observability

| Scenario | Behavior | Observable signal |
| :--- | :--- | :--- |
| **`probe.config` fails while `probe.runtime` and `refresh_configured_packs` are running** | `runDAG` cancels Region A context, waits for siblings to stop, flushes `probe.config`'s buffer, and returns exit `1`. | Exact config validation error on stderr; no interleaved runtime/refresh noise; zero leaked child processes. |
| **`auto_load_image` fails while `fork_builds` and `resolve_mise_store` are running** | `runDAG` cancels Region B context, drains in-flight builds and probes cleanly, flushes buffers in canonical order up to the earliest failure, and releases the workspace lock before returning exit `1`. | Earliest failure printed cleanly; `commitHome` and `assembleRunCmd` never run. |
| **Live-container `/mise` mismatch ([`STR-D5`](../reference/shared-tool-store-relocation.md#STR-D5)) detected while `auto_load_image` runs** | `resolve_mise_store` returns the cutover refusal; `runDAG` cancels `auto_load_image` and siblings, waits for exit, and reports the mismatch refusal if no earlier-ordered node failed. | Exact `STR-D5` mismatch message naming containers and paths; no container created. |
| **Warm attach fast path (`tryFastWarmAttachPacks`)** | Skips `refresh_configured_packs` and never enters Region B. | `launch.refresh_configured_packs` absent from `host-perf.log`; unchanged warm-attach latency. |
| **Narrowed sealed build (`o.Sealed && o.selectionNarrowed()`)** | `refresh_configured_packs` and `resolve_mise_store` nodes disabled; `probe.config` runs with `SealedBuild: true` ([`SB-D1`](../reference/forked-programs-as-packs.md#SB-D1), [`SB-D2`](../reference/forked-programs-as-packs.md#SB-D2)). | `launch.refresh_configured_packs` omitted; `launch.probe.config` recorded ([`SB-D3`](../reference/forked-programs-as-packs.md#SB-D3)). |
| **In-jail nested launch or `--dry-run`** | `refresh_configured_packs` disabled; Region B skips host-only `resolve_mise_store` and image load as applicable. | Same in-jail and dry-run behavior as today; zero host store mutations. |
| **First `SIGINT` during Region A or Region B** | Context cancels every active node immediately; waits for child cleanup; exits `130` with cancellation notice. | Clean cancellation message; zero orphaned `nix`, `git`, or `podman` subprocesses. |
| **Static DAG misconfiguration (cycle or unknown dep)** | Detected synchronously before launching any goroutine; fails closed with an internal error naming the cycle or missing node. | Unit test catches any graph regression at `go test -short` time. |

### What done looks like

- On a cold or semi-warm host launch, `host-perf.log` shows overlapping `[start, end]` timestamps for independent Region A nodes (`launch.probe.config`, `launch.probe.runtime`, `launch.refresh_configured_packs`) and independent Region B nodes (`launch.fork_builds`, `launch.resolve_jail_prefix`, `launch.auto_load_image`, `launch.resolve_mise_store`), bringing total host preparation wall time down to the critical path.
- Every refusal, warning, and trust disclosure prints in the exact same deterministic order as the serial pipeline, with zero interleaved lines.
- `imageprewarm.go` and the inline `miseDone` goroutine in `run.go` are removed and replaced by the declarative Region B DAG.
- Event-driven tests (using channel barriers, zero sleep-based pass conditions) prove true concurrent overlap, deterministic refusal precedence, Ctrl-C cancellation without leaked goroutines, and lock-free/narrowed-seal parity.

---

## 5. Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| **Data races on shared `Options` fields** when Region A or Region B nodes mutate `o.*` concurrently. | Pass immutable input structs to each DAG node and have each node return its own typed result struct; merge results onto `Options` only on the main goroutine after `runDAG` returns. Verify with `go test -race`. |
| **Silent lock-order inversion** between fork builds, pack refreshes, and image loads under parallel launches. | Enforce disjoint lock domains per region ([`DAG-D7`](#DAG-D7)): workspace lock is taken only in the Serial Gate; Region B's `auto_load_image` uses only `lockImageCopy` (`ImageCopyLockPath` / `imageCopyLockName` in `internal/image/copylock.go`), while `fork_builds` follows [`PF-D17`](../reference/patched-forks.md#PF-D17). |
| **Terminal corruption** when `progress.Panel` and `auto_load_image` emit status updates simultaneously. | Route all live status lines through one mutex-guarded `progressCoordinator` and buffer non-transient disclosures per node ([`DAG-D5`](#DAG-D5)). |
| **Warm-attach regression** if `refresh_configured_packs` starts eagerly before checking for a running container. | Keep the warm-attach fast path check ahead of `refresh_configured_packs` (or gated on `!fastAttached`) so warm attaches never touch git mirrors. |
| **Subtle perf-trace mis-nesting** when concurrent spans overlap in wall time. | Record explicit parent/lane metadata on DAG spans so [`TR-D7`](startup-tracing.md#54-parents) time-enclosure placement never nests a sibling under another sibling. |

---

## 6. Decision Ledger

All `DAG-D1` through `DAG-D7` rows below are **designer's decisions** grounded in standing rulings and reversible by the owner.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="DAG-D1"></a>`DAG-D1` | Split a pure declarative `startupDAG` graph (with upfront cycle/missing-dep validation and canonical `Order`) from a bounded, panic-safe `runDAG` executor where disabled nodes act as satisfied no-ops. | 2026-12-11 | [§3.1](#31-pure-dag-definition-and-bounded-runner-dag-d1) | Yes (`58dd42b79`: `startupdag.go`, `launchprogress.go`; `run.go` wiring unbuilt) |
| <a id="DAG-D2"></a>`DAG-D2` | Partition host launch preparation into Region A (overlapping `probe.config`, `probe.runtime` + `source_skew`/`pin_helper`, and `refresh_configured_packs`), a Serial Gate (attach, interactive prompts, doorway placement per [`HS-D34`](../reference/host-notch-services.md#HS-D34), workspace lock), Region B (overlapping `fork_builds`, `resolve_jail_prefix`, `probe_store_prune` + `resolve_mise_store`, and `planStorePackages` + `auto_load_image`), and a Serial Commit phase (`recordCurrentImage`, `commitHome`, `prepareWsState`, `unifyHome`, `assembleRunCmd`), retiring `imageprewarm.go` and the inline `miseDone` goroutine. | 2026-12-11 | [§3.2](#32-phase-graph-and-explicit-dependency-edges-dag-d2) | No |
| <a id="DAG-D3"></a>`DAG-D3` | Keep all interactive prompts strictly in serial boundaries; on parallel failure, cancel siblings, wait for exit, and report the lowest-`Order` non-cancellation error so refusal precedence stays deterministic. | 2026-12-11 | [§3.3](#33-deterministic-refusal-precedence-and-interactive-gate-isolation-dag-d3) | No |
| <a id="DAG-D4"></a>`DAG-D4` | Wire every DAG region's context to `InterruptScope` ([`BC-D1`](../reference/patched-forks.md#BC-D1), [`BC-D2`](../reference/patched-forks.md#BC-D2)) so first `SIGINT` cancels all in-flight nodes, awaits subprocess cleanup, and exits `130` without orphaned children. | 2026-12-11 | [§3.4](#34-context-cancellation-and-ctrl-c-semantics-dag-d4) | No |
| <a id="DAG-D5"></a>`DAG-D5` | Buffer each node's disclosures, warnings, and errors in a per-node buffer flushed in canonical `Order` (preserving [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), and route live progress lines through one mutex-guarded `progressCoordinator` cooperating with [`BUI-D2`](parallel-build-progress-ui.md#BUI-D2). | 2026-12-11 | [§3.5](#35-terminal-output-and-live-progress-coordination-dag-d5) | No |
| <a id="DAG-D6"></a>`DAG-D6` | Preserve all existing span names and `host-perf.log`/`yolo-perf.log` formats ([`TR-D8`](startup-tracing.md#53-writers-files-and-trust)), add explicit parent/lane metadata for [`TR-D7`](startup-tracing.md#54-parents) compatibility, and keep narrowed sealed-build span omission ([`SB-D1`](../reference/forked-programs-as-packs.md#SB-D1)–[`SB-D4`](../reference/forked-programs-as-packs.md#SB-D4)). | 2026-12-11 | [§3.6](#36-perf-logging-and-trace-attribution-dag-d6) | No |
| <a id="DAG-D7"></a>`DAG-D7` | Keep Region A and Region B lock domains disjoint: acquire the workspace lock only in the Serial Gate, keep `auto_load_image` on `lockImageCopy` (`ImageCopyLockPath` / `imageCopyLockName` in `internal/image/copylock.go`), and keep `fork_builds` on [`PF-D17`](../reference/patched-forks.md#PF-D17). | 2026-12-11 | [§3.7](#37-lock-ordering-and-cross-process-safety-dag-d7) | No |
| <a id="OQ-DAG1"></a>[`OQ-DAG1`](#OQ-DAG1) | *Engineering sequencing decision (not an owner question):* Option A — hold `item-test-startup-dag-concurrency` behind `item-build-startup-dag-wiring` and keep `c1`–`c5` unchanged so live Region A/B call-site overlap, refusal precedence, and `SIGINT` cancellation are pinned once wiring lands. | 2026-12-24 | [§7](#7-queue-hand-off) | No |

---

## 7. Queue hand-off

### Add the concurrent startup DAG engine and output coordinator

Host launch phases currently execute in series or rely on one-off goroutines that duplicate cancellation, output buffering, and error precedence logic. Introducing a dedicated, dependency-driven DAG scheduler with deterministic buffered output and single-writer progress coordination gives the launch pipeline one clean concurrency primitive that cannot deadlock, interleave terminal output, or leak goroutines on Ctrl-C.

- **Outcomes:**
  - Validate static dependency graphs upfront, rejecting cycles, duplicate IDs, and missing dependencies before any worker starts.
  - Execute independent nodes concurrently under one cancellation context and return the earliest failure in canonical pipeline order.
  - Flush per-node output buffers in canonical order and coordinate live progress lines through a single mutex-guarded writer.
- **Agent Details:**
  - **Ref:** [`docs/design/concurrent-startup-dag.md#31-pure-dag-definition-and-bounded-runner-dag-d1`](concurrent-startup-dag.md#31-pure-dag-definition-and-bounded-runner-dag-d1), [`#33-deterministic-refusal-precedence-and-interactive-gate-isolation-dag-d3`](concurrent-startup-dag.md#33-deterministic-refusal-precedence-and-interactive-gate-isolation-dag-d3), [`#34-context-cancellation-and-ctrl-c-semantics-dag-d4`](concurrent-startup-dag.md#34-context-cancellation-and-ctrl-c-semantics-dag-d4), [`#35-terminal-output-and-live-progress-coordination-dag-d5`](concurrent-startup-dag.md#35-terminal-output-and-live-progress-coordination-dag-d5) (`DAG-D1`, `DAG-D3`, `DAG-D4`, `DAG-D5`).
  - **Where:** `internal/cli/run/startupdag.go`, `internal/cli/run/startupdag_test.go`, `internal/cli/run/launchprogress.go`.
  - **Verify:** `go test -race -timeout 60s ./internal/cli/run -run TestStartupDAG` passes with event-driven channel barriers (zero sleep-based pass conditions).

<!-- tillr: item id="item-build-startup-dag-engine" seat="build" paths="internal/cli/run/startupdag.go,internal/cli/run/startupdag_test.go,internal/cli/run/launchprogress.go" from="item-idea-d152aa7cfe" prose="2" -->

- **c1:** Implement pure `startupDAG` validation rejecting duplicate node IDs, unknown dependency IDs, and cycles, while handling empty graphs, single-node graphs, and disabled no-op nodes cleanly (`DAG-D1`).
- **c2:** Implement bounded concurrent `runDAG` execution with panic recovery, context cancellation on first failure or parent cancel, and wait-for-exit cleanup guaranteeing zero leaked goroutines (`DAG-D1`, `DAG-D4`).
- **c3:** Enforce canonical `Order` refusal precedence so when multiple concurrent nodes fail, `runDAG` returns the lowest-`Order` non-cancellation error (`DAG-D3`).
- **c4:** Provide per-node `nodeBuffer` output capture flushed in ascending `Order` up to the winning failure, plus a mutex-guarded `progressCoordinator` for live TTY/non-TTY status updates (`DAG-D5`).
- **c5:** Add event-driven `go test -race` unit tests in `startupdag_test.go` covering cycle/unknown-dep rejection, true parallel overlap via channel barriers, deterministic failure precedence, output ordering, panic recovery, and context cancellation.

### Route host pre-staging and fresh-launch phases through the startup DAG

Even with a DAG engine in place, the host launch pipeline still runs its probes, fork builds, jail-prefix resolution, image loads, and mise-store checks serially or via ad-hoc goroutines. Wiring Region A (pre-staging probes) and Region B (fresh-launch preparation) onto the startup DAG overlaps independent work down to the critical path, retires the duplicate ad-hoc concurrency code, and preserves every interactive gate (including early config approval under [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)), warm-attach fast path, and narrowed sealed-build optimization.

- **Outcomes:**
  - Overlap config validation (`CFG` -> `RG` -> `EXCL`) and setup/runtime probing (`SETUP` -> `NET` -> `RT`) in the pre-staging region while keeping interactive config migration before Region A and keeping `tryEarlyAttach`, the `SKEW` steps, `beginEarlyConfigApproval`, `tryFastWarmAttachPacks`, and `launch.refresh_configured_packs` (`refreshPacks`) in their settled post-Region-A serial order ([`OQ-ECA1`](early-config-approval.md#OQ-ECA1), `ECA-D1`–`ECA-D4`).
  - Overlap fork builds, jail-prefix resolution, image loading, and mise-store resolution in the fresh-launch region after the serial approval and workspace-lock gate.
  - Retire the separate image-prewarm goroutine and inline mise-store goroutine so one scheduler owns cancellation, output ordering, and perf spans.
- **Agent Details:**
  - **Ref:** [`docs/design/concurrent-startup-dag.md#32-phase-graph-and-explicit-dependency-edges-dag-d2`](concurrent-startup-dag.md#32-phase-graph-and-explicit-dependency-edges-dag-d2), [`#36-perf-logging-and-trace-attribution-dag-d6`](concurrent-startup-dag.md#36-perf-logging-and-trace-attribution-dag-d6), [`#37-lock-ordering-and-cross-process-safety-dag-d7`](concurrent-startup-dag.md#37-lock-ordering-and-cross-process-safety-dag-d7) (`DAG-D2`, `DAG-D6`, `DAG-D7`); [`docs/design/early-config-approval.md#32-the-early-gate-and-its-post-stage-re-check-eca-d2`](early-config-approval.md#32-the-early-gate-and-its-post-stage-re-check-eca-d2) ([`OQ-ECA1`](early-config-approval.md#OQ-ECA1), `ECA-D1`–`ECA-D4`).
  - **Where:** `internal/cli/run/run.go`, `internal/cli/run/preflight.go`, `internal/cli/run/buildslot.go`, `internal/cli/run/imageload.go`, `internal/cli/run/imageprewarm.go`, `internal/cli/run/misestorecutover.go` (`internal/cli/run/packrefresh.go` requires no changes once `refreshPacks` stays after `beginEarlyConfigApproval` per [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).
  - **Verify:** `go test -race -timeout 120s ./internal/cli/run -run 'TestRunPhase1AndPreLockSpansWithoutDuplicates|TestEarlyAttach|TestTheEarlyAttachGateTakesTheProjectLockFirst|TestAnEarlyAttachSkipsTheEarlyConfigApproval|TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases|TestFreshLaunchOverlapsAutoLoadImageAndMiseStore|TestFreshLaunchHostGapSpans|TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing|TestRunPreservesPerfSpansWithConcurrentPackPrep|TestLaunchFetchesANeverInstalledGitPack|TestWarmAttachFastPath|TestMappedLaunchUsesResourceGroupPlanBeforePrewarm|TestARememberedImageIsRecordedUnderTheHousekeepingLock'` passes cleanly.
- **Execution plan — build all three sequential slices (`c1`–`c5`) in this single build run (designer's decision, from operator guidance; reversible by the owner).** The operator guidance (`2026-12-21T02:39:56Z`) reads "split into three sequential slices — (1) Region A (c1+c2), (2) Region B (c3+c4), and (3) perf attribution (c5)". The slices are the order of work inside this one item, not three items and not three runs. So a run handed the full `c1`–`c5` brief is briefed correctly: it builds all three, and there is no slice to choose and no split to wait for. Do not stop after Slice 1 or wait for separate queue items. This item keeps its single directive and identity intact. Verify each slice independently before committing all three together:
  - Removing `REF` (`launch.refresh_configured_packs`) from Region A per landed owner ruling [`OQ-ECA1`](early-config-approval.md#OQ-ECA1) (`3c0c25ff0`) eliminates the `configCacheKey` race guard, the warm-attach read-only helper extraction from `tryFastWarmAttachPacks`, any `packrefresh.go`/`packtree.go` edits, and refresh-dedup plumbing in `fallbackFromFastAttach`.
  - The DAG engine (`internal/cli/run/startupdag.go`) and progress coordinator (`internal/cli/run/launchprogress.go`) are already landed (`58dd42b79`). The remaining work touches two bounded windows in `internal/cli/run/run.go` (`Run` pre-staging probes and `runContainer` fresh-launch prep), retires `startImagePrewarm` (`imageprewarm.go`, `buildslot.go`) and `miseDone`, and adds explicit perf span parent/lane attribution via existing `internal/perf/perf.go` APIs (`(*perf.Span).Child`, `(*perf.Log).SpanWith`, `perf.Attr`).
  - Complete and verify the three sequential slices in order, then make one commit covering `c1`–`c5`:
    1. **Slice 1 — Region A (`c1` + `c2`):** Rewire `Run` pre-staging probes through the 6-node `startupDAG` below while leaving `tryEarlyAttach` -> `SKEW` -> `selectHome` -> `waitForConcurrentLaunch` -> `beginEarlyConfigApproval` -> `tryFastWarmAttachPacks` / `refreshPacks` -> `launch.stage_packs` -> `recheckEarlyConfigApproval` serial in trunk order, then verify with `go test -race -timeout 120s ./internal/cli/run -run 'TestRunPhase1AndPreLockSpansWithoutDuplicates|TestEarlyAttach|TestTheEarlyAttachGateTakesTheProjectLockFirst|TestAnEarlyAttachSkipsTheEarlyConfigApproval|TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases|TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing|TestRunPreservesPerfSpansWithConcurrentPackPrep|TestLaunchFetchesANeverInstalledGitPack|TestWarmAttachFastPath|TestMappedLaunchUsesResourceGroupPlanBeforePrewarm'`.
    2. **Slice 2 — Region B (`c3` + `c4`):** Rewire `runContainer` fresh-launch prep through the 4-branch `startupDAG` below, retire `startImagePrewarm` and `miseDone`, keep `addPackTreePins` serially ahead of Region B and `refreshHostSharedPrograms` / `ensureDurableDir` / `retireJailMadeVenv` at the start of Serial Commit, then verify with `go test -race -timeout 120s ./internal/cli/run -run 'TestFreshLaunchOverlapsAutoLoadImageAndMiseStore|TestFreshLaunchHostGapSpans|TestARememberedImageIsRecordedUnderTheHousekeepingLock'`.
    3. **Slice 3 — Perf attribution (`c5`):** Add explicit parent/lane attribution on concurrent DAG spans (`(*perf.Span).Child` or `(*perf.Log).SpanWith` with `perf.Attr`, compatible with `TR-D7` and `TR-D8`), then run the full `Verify` command above and `just done`.
- **Region A specification.** This is the designer's build specification reconciling [`DAG-D2`](#DAG-D2) and [`DAG-D3`](#DAG-D3) with landed owner ruling [`OQ-ECA1`](early-config-approval.md#OQ-ECA1) (`docs/design/early-config-approval.md`, implemented in `3c0c25ff0`); the designer's mechanism choices below may be overturned by the owner, while [`OQ-ECA1`](early-config-approval.md#OQ-ECA1) itself is an owner ruling. Where this block differs from the [§3.2](#32-phase-graph-and-explicit-dependency-edges-dag-d2) graph or from [§3.2](#32-phase-graph-and-explicit-dependency-edges-dag-d2) rule 1, this block governs the build:
  - **`REF` (`launch.refresh_configured_packs`) is NOT a Region A node ([`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).** Owner ruling [`OQ-ECA1`](early-config-approval.md#OQ-ECA1) (2026-12-18, `answer_head` `2a6e4c1c05284ffd604be99a208b7254da75d3a7`, option B) rules verbatim:

    ```text
    Moves the fresh-launch config-change approval gate ahead of pack refresh, staging, pin preparation, channel composition and keeper probes. Prompts early from cached pack metadata and re-asks only if a refreshed remote Git pack changes a gate-relevant loophole field (OQ-ECA1: B).
    ```

    As recorded in [`docs/design/early-config-approval.md#32-the-early-gate-and-its-post-stage-re-check-eca-d2`](early-config-approval.md#32-the-early-gate-and-its-post-stage-re-check-eca-d2) (`DAG-D2`'s serial gate moves ahead of `refresh_configured_packs` and `stage_packs`) and AST-pinned by `TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases` (`internal/cli/run/earlyconfigapproval_test.go`), `o.refreshPacks()` must stay AFTER `o.beginEarlyConfigApproval(cfg, rt, cname)` and `o.tryFastWarmAttachPacks(cname, rt)` at its trunk serial call site in `Run` (and in `fallbackFromFastAttach` in `internal/cli/run/packtree.go`). Consequently, neither "or" mechanism in [§3.2](#32-phase-graph-and-explicit-dependency-edges-dag-d2) rule 1 is built: `validateLoadedConfig` is not split, no `configCacheKey` concurrency re-check guard is needed (since `CFG` finishes before `refreshPacks` runs), no read-only warm-attach candidate helper is extracted from `tryFastWarmAttachPacks`, and no refresh-dedup flag is needed across the `else` branch or `fallbackFromFastAttach`. Rewrite the stale "THE PACK REFRESH" comment in `Run` to state the settled [`OQ-ECA1`](early-config-approval.md#OQ-ECA1) / Region A order (refresh runs after `beginEarlyConfigApproval` and `tryFastWarmAttachPacks`, ahead of `launch.stage_packs`).
  - **Serial before `runDAG`, on the main goroutine.** The order is: `offerConfigMigration`, then `loadConfigFileStage`, with the one `materializeLockedPackTree` repair and reload that `loadAndValidateConfig` does today (`internal/cli/run/preflight.go`). If the load still fails, `validateLoadedConfig` prints the error and the launch exits `1` without starting the region. Then `config.SelectResourceGroup(cfg, o.Workspace)` is called to find out whether a group is selected. This call only reads: it neither places nor refuses. A selection error counts as selected, so that the `RG` node reports the error in its trunk position.
  - **Nodes, in canonical `Order` (the trunk sequence), with their dependency edges:**
    1. `CFG` (`launch.probe.config`): `validateLoadedConfig`, unchanged, with the span's existing end attributes (`fastpathAttr`, `receiptSpanAttrs`). It has no dependencies.
    2. `RG` (`launch.probe.resource_group`): `placeOrRefuseResourceGroup`. It depends on `CFG`, so it never places the launcher for a config that is refused.
    3. `EXCL` (`launch.probe.host_import_exclusions`): `config.LoadHostImportExclusions` and its refusal. It depends on `RG`.
    4. `SETUP` (`launch.probe.setup`): `resolveSetup` and `refuseImportedSeatbeltSetup`. It has no dependencies.
    5. `NET` (`launch.probe.network_refusal`): `refuseNetworkMode`. It depends on `SETUP`.
    6. `RT` (`launch.probe.runtime`): `resolveRuntime`, with exit `130` on `readinessInterrupted`. It depends on `NET`, and also on `RG` when a group is selected. `placeOrRefuseResourceGroup` places the launcher before the launch's expensive work. Before it calls `resolveRuntime`, `RT` takes the early look described next.
  - **The early attach gate (`tryEarlyAttach`, `internal/cli/run/earlyattach.go`) stays off the DAG.** On trunk it runs between `refuseNetworkMode` and `resolveRuntime`: when this workspace's podman jail is already running, the launch attaches without the readiness wait ([A1 in `warm-and-attach-launch-speed.md`](warm-and-attach-launch-speed.md)). It takes the project and workspace launch locks, sweeps orphaned jails, and writes `Options`, so it may not run in a Region A node ([`DAG-D7`](#DAG-D7)). It must not run before the config is accepted either, because a refused config sweeps nothing on trunk. The designer keeps both the overlap and the skipped wait this way (the owner may overturn it):
    - **An early look inside `RT`, which only advises.** When the early gate could hit (`o.Exec` is set, the setup's backend is `podman` and `usesReadinessGate` holds, and none of `NeverAttach`, `FreshHome`, `Update`, `DryRun`, or `TrialLayer` is set), `RT` first asks whether this workspace's jail is running, through `liveYoloContainers`, which `runContainer` already calls from a worker goroutine on trunk. The look has its own span, `launch.probe.running_jail`. It takes no lock, sweeps nothing, and writes no `Options` field. If the listing is known and names the jail, `RT` succeeds with a "deferred" result: it neither calls `resolveRuntime` nor opens `launch.probe.runtime`. In every other case, an unknown listing included, `RT` calls `resolveRuntime`.
    - **The decision, after Region A, on the main goroutine.** `tryEarlyAttach` runs unchanged, under its own locks. On a hit the runtime is the one it returns. On a miss it is `RT`'s result, or, when `RT` deferred because the jail stopped in between, a serial `resolveRuntime` call under `launch.probe.runtime` with the same exit `130` rule. A wrong early look therefore costs time and never changes the outcome.
  - **`SKEW` is not a node.** Every Region A node precedes it and it precedes none, so a node would add no overlap, and the early attach decision must come first. After `runDAG` returns, the main goroutine runs, in this order:
    1. Merge every typed result onto `Options`.
    2. When `CFG`, `RG`, `EXCL`, and `SETUP` all succeeded, call `keyLaunchRecord`, `recordResolvedJail`, and `recordSetup` once. This holds when `NET` or `RT` refused too, so those refusals still key the launch record as on trunk, and a config, resource-group, or exclusion refusal still does not.
    3. If the region failed, return its exit code. No lock has been taken and no orphan swept.
    4. Call `tryEarlyAttach` and settle the runtime as above.
    5. Run the `SKEW` steps in trunk order: the `OnRuntimeResolved` callback, `validateRequiredSourceLocks`, the macos-user `--update` refusal, the `probes.done` mark, the repo-root and `--dry-run` refusals, `launch.source_skew`, and `launch.pin_helper`.
  - **Lowest `Order` ranks errors returned by nodes that ran (`internal/cli/run/startupdag.go`).** `runDAG` cancels `regionCtx` on the first node failure, stops dispatching ready successors, waits for all started goroutines to exit, and returns the lowest-`Order` non-derived-cancellation error among the nodes that actually ran ([`DAG-D3`](#DAG-D3)). Because `CFG` and `SETUP` start independently, if `CFG` fails alongside `SETUP` (or `NET`/`RT`), `CFG` (Order 1) wins; however, if `SETUP` (or `NET`, or `RT` when no resource group is selected) fails while `CFG` is still running and `CFG` succeeds, `runDAG` does not dispatch unstarted `CFG` successors (`RG`, `EXCL`) and returns that sibling's refusal instead of strict serial evaluation. The designer accepts this bounded deviation from strict serial evaluation so `CFG` and `SETUP`→`RT` can overlap without changing `runDAG`'s fail-fast dispatch semantics (the owner may overturn this). Nodes read a predecessor's typed result, never `o.Setup` or other `Options` fields that another node sets.
  - **The remaining serial steps stay unchanged on the main goroutine, in trunk order.** These are `selectHome` and its refusals, `jailName`, `waitForConcurrentLaunch`, `beginEarlyConfigApproval` ([`OQ-ECA1`](early-config-approval.md#OQ-ECA1)), the unchanged `tryFastWarmAttachPacks` call (preserving all guards and side effects: `packload.MapSkillPayloadTargets`, `adoptPackRecords`, `noteWorkspacePacks`, and `recordAndRetirePackLoopholes` only when `o.OnlyPacks == nil`), and in its `else` branch `refreshPacks`, the deferred `beginEarlyConfigApproval` call when `!earlyReady` ([`ECA-D4`](early-config-approval.md#ECA-D4)), `launch.stage_packs` (`stageRunPacks` / `resolveRunPacks`), and `recheckEarlyConfigApproval`.
- **Region B lock and concurrency specification.** This is the designer's build specification under [`DAG-D7`](#DAG-D7) (and [`DAG-D2`](#DAG-D2), [`DAG-D5`](#DAG-D5)), and the owner may overturn it. Where [§3.7](#37-lock-ordering-and-cross-process-safety-dag-d7), [§5](#5-risks-and-mitigations), or [`DAG-D7`](#DAG-D7) state that `launch.auto_load_image` uses only `lockImageCopy`, this block governs the build:
  - **`launch.auto_load_image` stays concurrent in Region B and retains the [`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way) housekeeping bracket unchanged.** `autoLoadImage` (`internal/cli/run/imageload.go`) continues wiring `o.lockHousekeepingFn()` to both `image.AutoLoadOptions.LockHousekeeping` and `memoizedImageLoad`'s `confirm` callback (`image.ConfirmLoaded`), preserving [`docs/reference/disk-footprint.md#one-writer-concurrency-failure`](../reference/disk-footprint.md#one-writer-concurrency-failure) on the host (`nil` in-jail, where no host reaper runs). Dropping the housekeeping lock is forbidden, and serializing `autoLoadImage` out of Region B is unnecessary because the full lock hierarchy is acyclic.
  - **Acyclic lock partial order across Region B, nested sealed capture jails, Serial Commit, and post-readiness housekeeping:**
    1. **Outer tier:** the parent launch's workspace lock (`holdLaunchLock` and `acquireWorkspaceLock`, defined in `internal/cli/run/flock.go` and called from `internal/cli/run/run.go` in the Serial Gate before Region B and held through Serial Commit; never re-acquired for the parent `cname` inside Region B); inside `launch.fork_builds`, [`PF-D17`](../reference/patched-forks.md#PF-D17) fork locks (`build lock -> record lock -> mirror lock`) and, for any in-process sealed capture jail (`runCaptureJail` -> `run.Run`), that capture jail's own scratch-workspace launch lock (a distinct lock file from the parent `cname`); or, outside Region B altogether, a post-readiness housekeeping pass (`runHousekeeping` in `internal/cli/run/housekeeping.go`, called from `internal/cli/run/run.go` after container readiness and workspace-lock handoff, or another launch/capture's post-ready slot), which takes `housekeeping-pass.lock` (`HousekeepingPassLockPath()`, non-blocking `TryLock`) outside per-deletion `housekeeping.lock` (`deletionGuard`) and never acquires any workspace, `PF-D17`, `imageLoads.Mutex`, `LockImageLoad`, or `LockImageCopy` lock.
    2. **Process-local memo tier:** the embedded `sync.Mutex` of the `imageLoads` memo struct (`sync.Mutex` + `ready map[imageLoadKey]image.LoadResult` in `internal/cli/run/imageload.go`), held across `memoizedImageLoad` (both memo-hit `confirm` -> `image.ConfirmLoaded` and miss `imageAutoLoad` -> `image.AutoLoadImage`). When `launch.fork_builds` runs an in-process sealed capture jail concurrently with the parent launch's `launch.auto_load_image`, `imageLoads.Mutex` serializes same-process `memoizedImageLoad` calls; a later caller reuses a memoized result only when it shares the same `imageLoadKey`, the prior load returned `OK`, and `confirm` succeeds (a failed `confirm` deletes the entry and calls `imageAutoLoad`, as do a distinct key or a failed prior load), and the lock order holds in every case. Nothing executed while holding `imageLoads.Mutex` acquires a workspace lock, a `PF-D17` fork lock, or `housekeeping-pass.lock`.
    3. **Per-identity image-load OS flock:** `AutoLoadOptions.LockImageLoad(key)` (`internal/image/autoload.go`, backed by `ImageLoadLockPath` / `lockImageLoad` at `locks/image-load-<16hex>.lock` in `internal/image/loadlock.go`), acquired on fast-path misses in `internal/image/autoload.go` and released via `defer` on return.
    4. **Non-nested leaf flocks (inside `LockImageLoad` on misses, or without `LockImageLoad`/`LockImageCopy` on memo-hit and pre-lock probes):**
       - `LockHousekeeping` (`locks/housekeeping.lock`, `HousekeepingLockPath()`, via `o.lockHousekeepingFn()` in `internal/cli/run/housekeeping.go`): held only for `image.ConfirmLoaded`'s short `image inspect` + `AddLoadedPath` bracket (`internal/image/autoload.go`) and released via `defer` before `AutoLoadImage` ever acquires `LockImageCopy`. Its existing call sites stay distinct and unchanged: (a) `memoizedImageLoad`'s `confirm` callback (`internal/cli/run/imageload.go`) on a process-memo hit under `imageLoads.Mutex`; (b) `AutoLoadImage`'s post-build presence probe (`internal/image/autoload.go`), under `LockImageLoad` on a miss; and (c) `recordedPackagesImage` (`internal/image/launchrecord.go`), reached from `warmRecorded` (both before and under `LockImageLoad`) only when a valid recorded launch-image entry exists (`launchKey != ""`, record file readable, its trimmed path satisfies `filepath.IsAbs(p)`, and `StorePathValid(p)` returns true — otherwise `warmRecorded` returns without calling `ConfirmLoaded`, and `warmStock` checks `stockImageLoaded` in `internal/image/stockimage.go` without calling `ConfirmLoaded`).
       - `LockImageCopy` (`AutoLoadOptions.LockImageCopy` in `internal/image/autoload.go`, backed by `ImageCopyLockPath()` / `imageCopyLockName` at `locks/image-copy.lock` in `internal/image/copylock.go`): held only for re-inspect and store-write/delivery and released explicitly before tags, records, and GC roots; never acquires `LockHousekeeping` or `LockImageLoad`.
  - **Fresh-launch steps adjacent to Region B (`58f04986b` spans).** `o.addPackTreePins(staged.packs, rt)` runs serially in the Serial Gate immediately before Region B starts so `launch.fork_builds` reads immutable pins. Inside Region B, `launch.plan_store_packages` (`o.planStorePackages` + `o.addImageExtras`) stays the predecessor node of `launch.auto_load_image`, preserving its `launch.plan_store_packages` span. `launch.refresh_host_shared` (`o.refreshHostSharedPrograms`), `launch.ensure_durable_dir` (`o.ensureDurableDir`), and `launch.retire_jail_venv` (`o.retireJailMadeVenv`) run serially at the start of Serial Commit (after Region B succeeds and before `recordCurrentImage` and `commitHome`), preserving `refreshHostSharedPrograms`'s dependency on `launch.fork_builds`, avoiding workspace/host mutations on Region B failure, avoiding concurrent `Options` mutation, and keeping every 1/1 span assertion in `TestFreshLaunchHostGapSpans`.
  - **Other Region B peers, Serial Commit, and output isolation.** `launch.resolve_jail_prefix`, `launch.plan_store_packages` + `addImageExtras`, and `launch.probe_store_prune` -> `launch.resolve_mise_store` acquire none of the workspace, housekeeping, image-load, image-copy, or `PF-D17` locks. Serial Commit's `recordCurrentImage` (`internal/cli/run/currentimage.go`) runs strictly after Region B completes (with no `imageLoads.Mutex`, `LockImageLoad`, or `LockImageCopy` held) and takes only `LockHousekeeping` under the parent workspace lock, obeying the same outer-to-inner order. Inside Region B, `autoLoadImage` and its `lockHousekeepingFn()` lock-wait notices route through the node's isolated options view (`nodeBuffer` and `progressCoordinator`, [§3.5](#35-terminal-output-and-live-progress-coordination-dag-d5)) rather than uncoordinated writes to shared `o.Stderr`.
- **Decision Ledger amendments (designer's decisions, reversible by the owner, plus verbatim reference to owner ruling [`OQ-ECA1`](early-config-approval.md#OQ-ECA1); recorded inside this item block rather than altering [§6](#6-decision-ledger)):**

  | Amends | Designer decision | Date | Built |
  | :--- | :--- | :--- | :--- |
  | [`DAG-D2`](#DAG-D2) | **Designer's decision (owner may overturn), reconciled with owner ruling [`OQ-ECA1`](early-config-approval.md#OQ-ECA1) (2026-12-18, `answer_head` `2a6e4c1c05284ffd604be99a208b7254da75d3a7`, option B, landed in `3c0c25ff0`):** remove `REF` (`launch.refresh_configured_packs`) from Region A so `o.refreshPacks()` stays at its trunk serial call site after `beginEarlyConfigApproval` and `tryFastWarmAttachPacks` (and in `fallbackFromFastAttach`), with neither "or" mechanism in [§3.2](#32-phase-graph-and-explicit-dependency-edges-dag-d2) rule 1, no `configCacheKey` race guard, no warm-attach helper extraction, and no refresh-dedup flag; Region A has 6 nodes (`CFG`->`RG`->`EXCL` beside `SETUP`->`NET`->`RT`), with `SKEW` serial after them per the next row; the downstream test hand-off block (`#test-concurrent-startup-dag-overlap-refusal-precedence-and-cancellation`, `c1`) is aligned to test Region A probe overlap while keeping `launch.refresh_configured_packs` serial; in Region B, `addPackTreePins` runs serially immediately before Region B, `launch.plan_store_packages`+`addImageExtras` precedes `launch.auto_load_image`, and `launch.refresh_host_shared`, `launch.ensure_durable_dir`, and `launch.retire_jail_venv` run serially at the start of Serial Commit ahead of `recordCurrentImage`. | 2026-12-21 | No |
  | [`DAG-D2`](#DAG-D2), [`DAG-D7`](#DAG-D7) | **Designer's decision (owner may overturn):** keep `tryEarlyAttach` serial on the main goroutine after Region A, because it takes the launch locks, sweeps orphans, and writes `Options`; have `RT` take a lock-free early look at the running jails and skip the readiness wait when this workspace's jail is listed; move `SKEW` out of the graph to run after the early attach decision. Rejected: running the gate inside a node (takes the workspace lock in Region A); making `RT` wait for `CFG` (loses the main Region A overlap); always probing readiness (loses the skipped wait on attach). | 2026-12-27 | No |
  | [`DAG-D3`](#DAG-D3) | **Designer's decision (owner may overturn):** `runDAG` cancels on the first failure, stops dispatching ready successors, and ranks only non-derived-cancellation errors returned by nodes that ran (`internal/cli/run/startupdag.go`); if an independent branch (`SETUP`, `NET`, or `RT`) fails while `CFG` is still running and `CFG` succeeds, unstarted `CFG` successors (`RG`, `EXCL`) are not dispatched and that failure is returned instead of strict serial evaluation. | 2026-12-18 | No |
  | [`DAG-D7`](#DAG-D7) | **Designer's decision (owner may overturn):** `launch.auto_load_image` stays concurrent in Region B and retains `o.lockHousekeepingFn()` (`LockHousekeeping` on `AutoLoadOptions` and `memoizedImageLoad`'s `image.ConfirmLoaded`, preserving [`OQ-BF5`](../reference/disk-footprint.md#why-its-this-way) and [`docs/reference/disk-footprint.md#one-writer-concurrency-failure`](../reference/disk-footprint.md#one-writer-concurrency-failure)) alongside `imageLoads.Mutex`, `LockImageLoad`, and `LockImageCopy` in the strict acyclic partial order `workspace / PF-D17 -> imageLoads.Mutex -> LockImageLoad` above non-nested sibling leaves `LockHousekeeping` and `LockImageCopy` (skipping `LockImageLoad` on memo-hit and pre-lock probes, releasing `LockHousekeeping` before `LockImageCopy`, keeping `runHousekeeping` post-readiness only, and keeping `recordCurrentImage` in Serial Commit under the parent workspace lock). | 2026-12-18 | No |

<!-- tillr: item id="item-build-startup-dag-wiring" seat="build" paths="internal/cli/run/run.go,internal/cli/run/preflight.go,internal/cli/run/packrefresh.go,internal/cli/run/buildslot.go,internal/cli/run/imageload.go,internal/cli/run/imageprewarm.go,internal/cli/run/misestorecutover.go" from="item-idea-d152aa7cfe" prose="2" -->

- **c1:** Wire Region A through `startupDAG` as the Region A specification above lays it out. That covers the serial `offerConfigMigration` / `loadConfigFileStage` / `SelectResourceGroup` prefix; the 6 nodes `CFG` < `RG` < `EXCL` < `SETUP` < `NET` < `RT` with exactly the listed edges (and no `REF` node in Region A, per [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)); the early look in `RT`; the serial steps after the region, from the launch-record writes through `tryEarlyAttach` to `SKEW`; no split of `validateLoadedConfig`; and the rewritten "THE PACK REFRESH" comment. Pass immutable inputs, and merge typed results onto `Options` on the main goroutine after `runDAG` returns (`DAG-D2`, `DAG-D3`, [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).
- **c2:** Preserve the early attach (`tryEarlyAttach` unchanged, after Region A; a hit records no `launch.early_config_approval` span, and no `launch.probe.runtime` span when the early look listed the jail; a refused config takes no launch lock and sweeps no orphan), adding a test that a listed jail skips the readiness probe through `Run` and a test that a jail gone by the locked decision falls back to `resolveRuntime`. Preserve early config approval (`beginEarlyConfigApproval`, `recheckEarlyConfigApproval`, and `TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases`), the warm-attach fast path (`tryFastWarmAttachPacks` at its trunk call site with every guard and side effect intact, keeping `refreshPacks` after `beginEarlyConfigApproval` and `tryFastWarmAttachPacks` and in `fallbackFromFastAttach`), the narrowed sealed-build fast path (`SB-D1`–`SB-D4`), in-jail read-only mode, and `--dry-run` behavior without starting unnecessary pack refreshes or host probes (`DAG-D2`, `DAG-D6`, [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).
- **c3:** Wire Region B (`launch.fork_builds`, `launch.resolve_jail_prefix`, `launch.probe_store_prune` -> `launch.resolve_mise_store`, and `launch.plan_store_packages`/`addImageExtras` -> `launch.auto_load_image`) through `startupDAG` after the Serial Gate (keeping `addPackTreePins` serially immediately before Region B) and ahead of the Serial Commit phase (`launch.refresh_host_shared`, `launch.ensure_durable_dir`, `launch.retire_jail_venv`, `recordCurrentImage`, `commitHome`, `prepareWsState`, `unifyHome`, `assembleRunCmd`), retaining `o.lockHousekeepingFn()` on `AutoLoadOptions.LockHousekeeping` and `memoizedImageLoad`'s `image.ConfirmLoaded` under the Region B lock partial order and node-isolated output routing specified above (`DAG-D2`, `DAG-D5`, `DAG-D7`).
- **c4:** Retire `imageprewarm.go`'s separate prewarm goroutine and the inline `miseDone` goroutine in `run.go`, routing both through Region B's DAG nodes with `InterruptScope` cancellation (`DAG-D2`, `DAG-D4`).
- **c5:** Emit all existing perf span names (including the six host-prep spans and the `58f04986b` fresh-launch spans checked by `TestFreshLaunchHostGapSpans`) with explicit parent/lane attribution via `internal/perf/perf.go` (`(*perf.Span).Child` or `(*perf.Log).SpanWith` + `perf.Attr`) compatible with `TR-D7` and `TR-D8`, with zero data races under `go test -race` (`DAG-D6`).

### Test concurrent startup DAG overlap, refusal precedence, and cancellation

Concurrent launch orchestration can silently regress to serial execution or leak subprocesses when later changes alter a dependency edge or context check. Adding event-driven call-site tests that pin real overlap across Regions A and B, refusal ordering, Ctrl-C unwinding, and lock safety guarantees the critical-path speedup stays enforced on every commit.

- **Outcomes:**
  - Verify true concurrent overlap across pre-staging probes (while keeping `launch.refresh_configured_packs` serial after early config approval per [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)) and fresh-launch fork builds, image loads, jail-prefix resolution, and mise-store probes using deterministic channel barriers.
  - Pin canonical refusal ordering, deterministic warning/disclosure order, and `SIGINT` exit-130 cleanup with zero leaked goroutines or subprocesses.
  - Confirm narrowed sealed builds, warm attaches, and in-jail launches still omit skipped phases and preserve perf span invariants.
- **Agent Details:**
  - **Ref:** [`docs/design/concurrent-startup-dag.md#4-failure-paths-degenerate-inputs-and-observability`](concurrent-startup-dag.md#4-failure-paths-degenerate-inputs-and-observability) (`DAG-D2`–`DAG-D7`); [`docs/design/concurrent-startup-dag.md#route-host-pre-staging-and-fresh-launch-phases-through-the-startup-dag`](concurrent-startup-dag.md#route-host-pre-staging-and-fresh-launch-phases-through-the-startup-dag); [`docs/design/early-config-approval.md#32-the-early-gate-and-its-post-stage-re-check-eca-d2`](early-config-approval.md#32-the-early-gate-and-its-post-stage-re-check-eca-d2) ([`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).
  - **Where:** `internal/cli/run/startupdag_launch_test.go`, `internal/cli/run/hostgapspans_test.go`, `internal/cli/run/sealnarrowing_test.go`, `internal/cli/run/warmattachfastpath_test.go`.
  - **Verify:** `go test -race -timeout 120s ./internal/cli/run -run 'TestStartupDAG|TestFreshLaunchOverlapsAutoLoadImageAndMiseStore|TestRunPhase1AndPreLockSpansWithoutDuplicates|TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases|TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing'` passes with zero TMPDIR leaks.

<!-- tillr: item id="item-test-startup-dag-concurrency" seat="test-write" paths="internal/cli/run/startupdag_launch_test.go,internal/cli/run/hostgapspans_test.go,internal/cli/run/sealnarrowing_test.go,internal/cli/run/warmattachfastpath_test.go" from="item-idea-d152aa7cfe" prose="2" -->

- **c1:** Add event-driven channel-barrier tests proving Region A overlaps `launch.probe.config` (`CFG` -> `RG` -> `EXCL`) and `launch.probe.runtime` (`SETUP` -> `NET` -> `RT`) on cold/semi-warm host launches with zero wall-clock sleeps, while keeping `launch.refresh_configured_packs` serial after `beginEarlyConfigApproval` and `tryFastWarmAttachPacks` (`DAG-D2`, [`OQ-ECA1`](early-config-approval.md#OQ-ECA1)).
- **c2:** Add event-driven channel-barrier tests proving Region B overlaps `launch.fork_builds`, `launch.resolve_jail_prefix`, `launch.auto_load_image`, and `launch.resolve_mise_store` and never runs `commitHome` or `assembleRunCmd` when any Region B node fails (`DAG-D2`, `DAG-D3`).
- **c3:** Pin deterministic refusal precedence and canonical disclosure/warning order when multiple Region A or Region B nodes emit warnings or fail concurrently (`DAG-D3`, `DAG-D5`).
- **c4:** Pin `SIGINT` cancellation during concurrent Region A/B execution, verifying exit `130`, sibling context cancellation, and zero leaked goroutines or child processes (`DAG-D4`).
- **c5:** Verify `host-perf.log` emits every expected span cleanly with overlapping intervals and preserves `TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing` and warm-attach fast-path invariants under `go test -race` (`DAG-D6`).
