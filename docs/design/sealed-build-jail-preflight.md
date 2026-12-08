---
title: "Sealed build-jail preflight: skip unrelated pack refresh and full-config pack probing"
date: 2026-12-08
status: accepted
stage: DECIDED
next: "Execute Tasks t1–t3 in sealed-build-jail-preflight-plan.md to skip refresh_configured_packs and unrelated-pack config probing in narrowed sealed build jails, then fold the settled behavior into docs/reference/forked-programs-as-packs.md and docs/reference/pi-extensions.md"
tags: [performance, sealed-build, packs, config, startup]
summary: "Skip launch.refresh_configured_packs and unrelated-pack config probing inside narrowed sealed build jails (pack-tree programs, plain/patched forks, patched extensions, and ordinary npm capture producers) while keeping strict core config validation, target-pack fail-closed staging, and every sealed-build isolation invariant intact. Cuts sealed build-jail pre-container overhead from ~72s to <2s. Decisions SB-D1–SB-D4 are designer decisions from an operator request (2026-12-08, reversible by the owner)."
vantage:
  status-chip: true
---

# Sealed build-jail preflight: skip unrelated pack refresh and full-config pack probing

**Status:** 2026-12-08. Nothing built. Evidence verified at `d4170e8d1`.

> **In short.** A narrowed sealed build jail is spawned by a parent act that has already refreshed
> and resolved the exact target pack(s), so repeating host-wide git pack refresh and full-config
> pack probing inside the child wastes ~70s per build for zero safety gain. Skipping
> `refresh_configured_packs` and unrelated-pack config validators whenever a launch is both sealed
> and selection-narrowed cuts pre-container overhead from ~72s to <2s without weakening any
> isolation invariant.

**Why it matters.** A real sealed fork build (`build-jail-fork-d1b6af7305c086a5.log`) spent 152s
total to run a 2s Go build: 36.438s in `launch.refresh_configured_packs` re-probing unrelated git
packs (`tillr`, `goldfish`, `bmad`, `superpowers`, `matt-*`, etc.) and 34.173s in
`launch.probe.config` re-validating every configured pack across more than a dozen validators.

**The shape.** Gate both host-wide pack refresh and pack-probing config validation on the existing
sealed-and-narrowed launch predicate (`Options.Sealed && Options.selectionNarrowed()`), keeping
strict core config loading, pure in-memory config validation, fail-closed target-pack staging, and
every `seal.go` crossing guard unchanged.

**Cost.** None to ordinary launches, `yolo check`, `yolo config check`, or un-narrowed installer
captures (`yolo capture <bin>`). A narrowed sealed build jail no longer catches unrelated pack or
host-crossing config errors that its parent launch already validates.

**Start at [§2](#2-which-launches-take-the-fast-path-sb-d1)** — the predicate and what each step
skips versus keeps.

**Needs your ruling:** None. All decisions ([SB-D1](#SB-D1)–[SB-D4](#SB-D4)) are settled by
standing rulings ([FP-D9](../reference/forked-programs-as-packs.md#FP-D9),
[PPX-D39](../reference/pi-extensions.md#PPX-D39),
[`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)) and standard engineering practice; each
is recorded as a designer decision from an operator request that the owner may overturn.

**Reads with:** [`sealed-build-jail-preflight-plan.md`](sealed-build-jail-preflight-plan.md) (the
companion build hand-off), [`../reference/forked-programs-as-packs.md`](../reference/forked-programs-as-packs.md)
(the seal, `FP-D9`–`FP-D26`), [`../reference/pi-extensions.md`](../reference/pi-extensions.md)
(selection narrowing, `PPX-D39`, `PPX-D41`, `PPX-D48`).

---

## 1. Problem and measured evidence

Every pooled fork build, pack-tree program build, and patched extension build runs as a nested
`yolo internal fork-build-jail` child process on the host (`internal/cli/forkbuildchild.go`,
`internal/cli/capturehost.go`), and ordinary CLI/MCP npm preparation runs through the same
`runCaptureJail` seam (`internal/cli/programcaptureproducer.go`). That child executes the full
`run.Run` pipeline (`internal/cli/run/run.go`) with `Options.Sealed = true` and a non-nil
`Options.OnlyPacks` slice.

Before the container even starts, `Run` currently executes two host-wide steps that ignore the
sealed build's narrowed scope:

1. **`o.refreshPacks()` (`internal/cli/run/run.go:255`, `internal/cli/run/packrefresh.go:136`).**
   Skips only `o.DryRun` and `config.InJail()`. Because `fork-build-jail` runs on the host, it
   loads every configured git pack via `config.LoadPacks`, reconciles records, and runs
   `launchStore().Refresh(...)` across the entire user pack list — repeating network probes and
   lock waits that the parent launch just completed. In
   `/ctx/host-yolo-logs/build-jail-fork-d1b6af7305c086a5.log`, `launch.refresh_configured_packs`
   consumed **36.438s** for a build targeting one already-staged pack (`mschulkind-oss/flapboard`).
2. **`o.loadAndValidateConfig()` (`internal/cli/run/run.go:256`, `internal/cli/run/preflight.go:23`).**
   Calls `config.ValidateConfigForLaunch(cfg, o.Workspace, loopholeResolver())` and
   `config.AllowPackSwitchErrors()`. Inside `validateConfigWithEditContext`
   (`internal/config/validate.go:103`), more than a dozen validators independently call
   `resolver.Known()`, `resolveSelectedPacks()`, `resolveSelectedPacksForWorkspace()`,
   `UseProfileCLINames()`, `LoadPacks()`, `LoadPackEntries()`, or `git` against local clones —
   resolving every configured pack in the user's config over and over, even though the sealed build
   withholds all loopholes, brokers, host mounts, host files, providers, profiles, MCP servers, and
   unrelated packs. In the same log, `launch.probe.config` consumed **34.173s**.

Together, those two steps account for **70.611s** of a **~72s** pre-container overhead before a 2s
Go build even runs.

## 2. Which launches take the fast path (`SB-D1`)

The fast path applies **if and only if** `Options.Sealed && Options.selectionNarrowed()` (where
`selectionNarrowed()` is `Options.OnlyPacks != nil`, `internal/cli/run/seal.go:223`):

| Launch kind | `Sealed` | `OnlyPacks` | Takes fast path? | Why |
| :--- | :--- | :--- | :--- | :--- |
| Pack-tree program build (`fork-build-jail`) | `true` | `[<pack>]` | **Yes** | Parent act already refreshed and resolved the target pack |
| Plain or patched fork build (`fork-build-jail` / `forkbuild.go`) | `true` | `[<fork>, <bases>...]` | **Yes** | Parent act already refreshed and resolved the fork and its base chain |
| Patched extension build (`fork-build-jail --tree=...`) | `true` | `[<treepack>, ...]` | **Yes** | Parent act already refreshed and resolved the contributing pack |
| Ordinary CLI/MCP npm capture (`programcaptureproducer.go`) | `true` | `[]` (non-nil empty) | **Yes** | Needs zero packs; refreshing or probing configured packs is pure waste |
| Installer capture (`yolo capture <bin>`, `capturehost.go`) | `true` | `nil` | **No** | Keeps the whole pack selection and may run standalone without a parent launch |
| Ordinary host/container/macos-user launch | `false` | `nil` | **No** | Must refresh configured git packs and validate the full host config |
| `yolo check` / `yolo config check` | — | — | **No** | Separate entry points; keep full validation |

**Degenerate inputs:**
- `OnlyPacks == nil` with `Sealed == true`: treated as un-narrowed; does NOT take the fast path.
- `OnlyPacks == []string{}` (non-nil empty slice) with `Sealed == true`: `selectionNarrowed()` is
  `true`; takes the fast path, skips refresh and unrelated-pack validation, and stages zero packs
  downstream.
- `OnlyPacks` naming a missing or broken pack: still fails closed downstream in `o.stagePacks(cname)`
  (which calls `o.narrowedPackEntries(entries)` and resolves each named pack).

## 3. What sealed-build preflight skips and what it keeps (`SB-D1`, `SB-D2`)

### 3.1 Pack refresh (`o.refreshPacks`)

When `o.Sealed && o.selectionNarrowed()`:
- `o.refreshPacks()` returns immediately without calling `refreshConfiguredPacks`, without reading
  `config.LoadPacks`, without reconciling pack records, without touching the pack store or lockfile,
  and without spawning git or opening network connections.
- No `launch.refresh_configured_packs` span or "Checking fetched packs for updates" progress line is
  emitted (matching `o.DryRun`).

### 3.2 Config loading and validation (`o.loadAndValidateConfig` and `config.ValidationOptions`)

When `o.Sealed && o.selectionNarrowed()`:
- **Strict config loading stays:** `config.LoadConfigWithSourcesAndTrial` still runs in strict mode
  so malformed TOML/JSONC fails fast before any container work.
- **Pure in-memory core validation stays:** `config.ValidateConfigWithOptions` runs with
  `ValidationOptions{LaunchMode: true, SealedBuild: true}` (name delegated to implementer as long as
  its doc comment names the sealed-build contract) and a `nil` `LoopholeResolver`. Every pure
  in-memory check on keys the sealed build reads or on top-level schema shape still runs
  (`reportUnknownKeys`, `validatePackages`, `validateSetups`, `validateSetupsRetired`,
  `validateResources`, `ValidateResourceGroups`, `validateSecurity`, `validateNetwork`,
  `validatePerfLogging`, `validateIncludeIfFound`, `validateWorkspaceReadonly`, etc.) — taking
  milliseconds and touching zero packs, git repos, or host paths.
- **Unrelated-pack and seal-withheld validators are skipped:** under `SealedBuild: true`:
  - `loopholeResolver()` is not called (`nil` resolver passed);
  - `config.AllowPackSwitchErrors()` is not called in `loadAndValidateConfig()`;
  - Inside `validateConfigWithEditContext`, every validator that probes configured packs,
    `resolver.Known()`, `resolveSelectedPacks*()`, `UseProfileCLINames()`, `LoadPacks*()`, or
    local-clone git repositories is skipped:
    - Loophole / broker / HTTP-proxy / allowance group: `validateLoopholes`,
      `validateBrokerMountFence`, `validateBrokered`, `validateCallBrokerConfig`,
      `validateLoopholeGrants`, `validateHTTPProxyConfig`, `validateBrokeredRequests`,
      `validateGateReadableAllowance`;
    - Agent / provider / profile / MCP group: `validatePackMCPServers`, `validateProviders`,
      `validateActiveProvider`, `validateProfile`, `validateProfiles`, `validateAdapters`;
    - Host-crossing & pack-reservation group: `validateMounts`, `validateWritableHomeDirs`,
      `validateHostFiles`, `validateHostWrappers`, `validateLocalClones`, `validateProvisioners`,
      `validatePacks`, `validatePrograms`.
  - `refuseUnmetCapabilities` already skips under `o.selectionNarrowed()` (`PPX-D39`,
    `internal/cli/run/preflight.go:164`) and remains skipped.

### 3.3 Failure paths, concurrency, and forbidden behavior

- **Failure paths:**
  - Malformed user/workspace config still fails in `LoadConfigWithSourcesAndTrial` with exit 1.
  - Invalid core config keys (`packages`, unknown top-level keys, `resources`, `security`, etc.)
    still fail in `loadAndValidateConfig` with exit 1 and source annotations.
  - A missing, unresolvable, or invalid pack named in `o.OnlyPacks` still fails closed in
    `o.stagePacks(cname)` before container start.
- **Concurrency and ordering:** No shared mutable state is written during sealed-build preflight
  (skipping `refreshPacks` removes the lockfile/mirror contention across concurrent pooled builds
  in `run.SlotBuildJails`). `stagePacks` continues to stage each build into its own per-launch
  pack tree ([`OQ-PK2`](../reference/pack-system.md#oq-pk2)).
- **Existing state:** No on-disk schema, lockfile, or config format changes. Existing stores,
  lockfiles, and configs work unchanged.
- **Forbidden behavior:**
  - Never weaken or bypass any `seal.go` crossing guard (credentials, `env_sources`, host files,
    mounts, loopholes, brokers, host-loopback forwarding, bridged network, private `build-cache`
    and `build-mise`, `YOLO_SEALED_BUILD=1`).
  - Never skip `refreshPacks` or pack-probing validation on an unsealed launch, on `yolo check`,
    on `yolo config check`, or on an un-narrowed capture (`OnlyPacks == nil`).
  - Never introduce a quiet flag or suppressible trust disclosure
    ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)).
  - Never add a new `YOLO_*` environment dial for this behavior.

## 4. Observability and what done looks like (`SB-D3`, `SB-D4`)

- **Observable perf spans:** In a sealed build jail's perf log
  (`~/.local/share/yolo-jail/logs/build-jail-<id>.log` or startup trace),
  `launch.refresh_configured_packs` is absent and `launch.probe.config` completes in milliseconds
  (bringing total pre-container overhead from ~72s to <2s on a warm host with many configured git
  packs).
- **Caller-driven verification (`SB-D4`):** Unit tests pin the production call sites (deleting the
  skip breaks the tests):
  1. A sealed narrowed launch (`Sealed: true, OnlyPacks: []string{"target"}` and
     `OnlyPacks: []string{}`) performs zero git pack refreshes and does not touch unrelated
     configured git packs, while unsealed launches and un-narrowed captures (`OnlyPacks: nil`)
     still refresh.
  2. `ValidateConfigWithOptions` with `SealedBuild: true` validates core keys while performing
     zero pack resolution, loophole discovery, or local-clone git probes — proven with a fixture
     containing an unrelated broken/unfetched git pack or failing git stub.
  3. `loadAndValidateConfig()` on a sealed narrowed launch succeeds despite unrelated broken packs
     or `allow.<unrelated>` tables, still refuses malformed config and invalid core keys, and keeps
     all existing `seal_test.go` / `sealnarrowing_test.go` isolation tests green.
  - All tests are event/behavior-driven with zero wall-clock sleep or elapsed-time pass budgets.

## 5. Decision Ledger

| ID | Decision | Date | Section |
| :--- | :--- | :--- | :--- |
| <a id="SB-D1"></a>SB-D1 | *Designer decision from operator request (reversible by the owner).* **Gate both the pack-refresh skip and the sealed-build config-validation fast path on `Options.Sealed && Options.selectionNarrowed()` (`Options.OnlyPacks != nil`).** Covers pack-tree program builds, plain/patched fork builds, patched extension builds, and ordinary npm capture producers (`OnlyPacks: []string{}`). Unsealed launches, `yolo check`, `yolo config check`, and un-narrowed installer captures (`OnlyPacks == nil`) keep full refresh and full validation. Rejected: gating on bare `Options.Sealed` (would skip refresh on standalone `yolo capture <bin>`). | 2026-12-08 | [§2](#2-which-launches-take-the-fast-path-sb-d1), [§3](#3-what-sealed-build-preflight-skips-and-what-it-keeps-sb-d1-sb-d2) |
| <a id="SB-D2"></a>SB-D2 | *Designer decision from operator request (reversible by the owner).* **Under `SealedBuild: true`, keep strict config loading and pure in-memory core config validation (`packages`, unknown keys, `setup`/`setups`, `resources`, `security`, `perf_logging`, `network` shape, etc.), pass a `nil` `LoopholeResolver`, skip `AllowPackSwitchErrors()`, and skip all pack-probing and seal-withheld validators.** Target pack(s) in `OnlyPacks` continue to be resolved and fail-closed validated by `stagePacks`. All `seal.go` isolation invariants stay untouched. Rejected: skipping `loadAndValidateConfig()` entirely (would drop strict syntax/schema checks on `packages` and core keys read by the build launch). | 2026-12-08 | [§3.2](#32-config-loading-and-validation-oloadandvalidateconfig-and-configvalidationoptions), [§3.3](#33-failure-paths-concurrency-and-forbidden-behavior) |
| <a id="SB-D3"></a>SB-D3 | *Designer decision from operator request (reversible by the owner).* **Omit `launch.refresh_configured_packs` when `refreshPacks()` skips (matching `DryRun`), and keep emitting `launch.probe.config` so perf logs honestly report the reduced pre-container overhead.** No quiet flag and no new `YOLO_*` dial. | 2026-12-08 | [§3.1](#31-pack-refresh-orefreshpacks), [§4](#4-observability-and-what-done-looks-like-sb-d3-sb-d4) |
| <a id="SB-D4"></a>SB-D4 | *Designer decision from operator request (reversible by the owner).* **Pin production call sites with event-driven unit tests proving zero unrelated pack refreshes and zero unrelated pack probes under `Sealed && OnlyPacks != nil`, with no wall-clock timing pass conditions.** Target pre-container overhead (<2s, down from ~72s) is an observable operator outcome verified in perf logs rather than a fragile unit-test timeout. | 2026-12-08 | [§4](#4-observability-and-what-done-looks-like-sb-d3-sb-d4) |
