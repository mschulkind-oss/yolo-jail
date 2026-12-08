---
title: "Sealed build-jail preflight: build hand-off"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t3 in order (pack refresh skip, sealed-build config validation narrowing, and end-to-end sealed-build preflight verification)"
depends-on:
  - sealed-build-jail-preflight.md
tags: [plan, performance, sealed-build, packs, config]
summary: "Tree-grounded implementation hand-off for skipping unrelated pack refresh and full-config pack probing inside narrowed sealed build jails across internal/cli/run and internal/config."
---

# Sealed build-jail preflight: build hand-off

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-08. Planning only; no
runtime changed by this document. **Design:**
[`sealed-build-jail-preflight.md`](sealed-build-jail-preflight.md) (`SB-D1`–`SB-D4` settled;
designer decisions from operator request, 2026-12-08, reversible by the owner). Precedence: the
design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be
wrong. Stop and report without committing if a named seam disappears, a proposed red test is not
red for the stated reason, someone else's file is dirty, a fix crosses a task's fence, or an
out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `internal/cli/run/packrefresh.go` | Skip `refreshConfiguredPacks` in `(o *Options) refreshPacks()` when `o.Sealed && o.selectionNarrowed()`, returning early before emitting `launch.refresh_configured_packs` or touching the pack store. |
| `internal/cli/run/packrefresh_test.go` | Pin the production call site: sealed narrowed launches (`OnlyPacks: []string{"target"}` and `OnlyPacks: []string{}`) perform zero git refreshes and touch zero unrelated packs; unsealed launches and un-narrowed sealed captures (`OnlyPacks: nil`) still refresh. |
| `internal/config/validate.go` | Add `SealedBuild bool` to `ValidationOptions` and gate every pack-probing / seal-withheld validator inside `validateConfigWithEditContext` on `!validationOptions.SealedBuild`, keeping strict schema and core-key checks active. |
| `internal/config/validate_test.go` | Pin `ValidateConfigWithOptions(..., ValidationOptions{LaunchMode: true, SealedBuild: true})`: core config errors (`packages`, unknown keys, `resources`, `security`) still fail, while unrelated unfetched/broken git packs, `allow.<unrelated>`, local-clone git probes, and loophole resolvers are never probed. |
| `internal/cli/run/preflight.go` | In `(o *Options) loadAndValidateConfig()`, when `o.Sealed && o.selectionNarrowed()`, pass a `nil` `LoopholeResolver`, call `config.ValidateConfigWithOptions(cfg, o.Workspace, nil, config.ValidationOptions{LaunchMode: true, SealedBuild: true})`, and skip `config.AllowPackSwitchErrors()`. |
| `internal/cli/run/sealnarrowing_test.go` | Pin `Run()` / `loadAndValidateConfig()` end-to-end for sealed narrowed launches: unrelated broken/unfetched git packs and `allow.<unrelated>` entries do not slow down or refuse the build jail, malformed/invalid core config still refuses, and all existing `seal_test.go` / `sealnarrowing_test.go` isolation invariants stay green. |

## Reuse and engineering choices

- **Reuse `Options.selectionNarrowed()` (`internal/cli/run/seal.go:223`):** Already defined as
  `o.OnlyPacks != nil` and already used by `refuseUnmetCapabilities` (`preflight.go:164`),
  `stagePacks` (`packs.go:468`), and `sealnarrowing_test.go`. Do not invent a second predicate.
- **Reuse `config.ValidationOptions` (`internal/config/validate.go:79`):** Already carries
  `SkipLocalCloneGit`, `SkipHostPathFacts`, and `LaunchMode`, and is already accepted by
  `config.ValidateConfigWithOptions` (`validate.go:98`). Adding `SealedBuild bool` keeps one shared
  validator without duplicating `validateConfigWithEditContext`.
- **Audit every validator in `validateConfigWithEditContext` before gating:** Confirm every
  validator left active under `SealedBuild: true` does zero calls to `resolver.Known()`,
  `resolveSelectedPacks*()`, `UseProfileCLINames()`, `LoadPacks*()`, `LoadPackEntries()`, or `git`.
  In particular, verify `validateWorkspaceFile`, `validateImportedFile`, `validateCacheRelocations`,
  `validateMiseStore`, `validateHostImportExclusions`, and `validateWorkspacePacksPolicy` do not
  resolve packs.
- **Check `AllowPackSwitchErrors()` and `loopholeResolver()`:** Both live in `preflight.go:55–61`
  and must be skipped under `o.Sealed && o.selectionNarrowed()`.

## Traps and gates common to every task

- **Call-site pinning:** Every new test must fail if the production guard in `packrefresh.go`,
  `preflight.go`, or `validate.go` is deleted. Testing a helper alone is not sufficient.
- **Event-driven tests only:** Never use sleeps or elapsed-time bounds as pass conditions. Prove zero
  pack refresh / zero pack probing by pointing unrelated packs at a failing/counting git binary or
  unreachable source, or by asserting `packCheckStart` / `resolver.Known()` is never invoked.
- **Temp-dir hygiene:** Keep `scripts/tmp-leak-gate.py` green; isolate `HOME`/`TMPDIR` with
  `t.TempDir()` and canonicalize minted paths with `filepath.EvalSymlinks` where symlink resolution
  is compared (darwin `/var` → `/private/var`).
- **No `seal.go` weakening:** Run `go test -short -timeout 120s ./internal/cli/run -run 'Test.*Seal'`
  after changes to verify every crossing invariant stays intact.
- **Nested-jail verification:** After the final code task, run `just format`, `just build-dev-bundle`,
  and smoke-test from a throwaway workspace per `AGENTS.md` Workflow step 2.

## Tasks

### Task t1: Skip `refresh_configured_packs` in narrowed sealed build jails

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/cli/run/packrefresh.go`, `internal/cli/run/packrefresh_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli/run -run 'Test.*Refresh|TestLaunchFetches'`
- **Criteria:**
  - **c1:** `(o *Options) refreshPacks()` returns early without calling `refreshConfiguredPacks` or
    emitting `launch.refresh_configured_packs` when `o.Sealed && o.selectionNarrowed()`.
  - **c2:** Unsealed launches (`o.Sealed == false`) and un-narrowed sealed captures
    (`o.Sealed == true, o.OnlyPacks == nil`) still call `refreshConfiguredPacks` unchanged.
  - **c3:** Red-first unit tests in `packrefresh_test.go` prove both `OnlyPacks: []string{"target"}`
    and `OnlyPacks: []string{}` skip refresh (zero git invocations / `packCheckStart` calls) while
    unsealed and `OnlyPacks == nil` launches still invoke it.
- **Settled, do not re-open:** `SB-D1`, `SB-D3`.
- **Tests first:** Add a test in `internal/cli/run/packrefresh_test.go` configuring a git pack with a
  counting/failing `packCheckStart` hook or git binary, invoking `o.refreshPacks()` across four
  table cases — sealed with `OnlyPacks: []string{"target"}`, sealed with `OnlyPacks: []string{}`,
  sealed with `OnlyPacks: nil`, and unsealed — asserting zero calls for the two narrowed sealed
  cases and active refresh for the other two.
- **Change:** Add `if o.Sealed && o.selectionNarrowed() { return }` beside `if o.DryRun { return }`
  in `(o *Options) refreshPacks()` with a concise comment citing `SB-D1`.
- **Fence:** Do not modify `RefreshConfiguredPacks`, `refreshConfiguredPacks`, or `internal/config/`.
- **Commit:** `perf(run): skip pack refresh in narrowed sealed build jails`

### Task t2: Skip unrelated-pack probing in config validation for sealed build jails

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/config/validate.go`, `internal/config/validate_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/config -run 'TestValidate'`
- **Criteria:**
  - **c1:** `config.ValidationOptions` gains `SealedBuild bool` (or equivalent documented field)
    honored by `validateConfigWithEditContext`.
  - **c2:** Under `SealedBuild: true`, pure in-memory core config validation (`reportUnknownKeys`,
    `validatePackages`, `validateSetups`, `validateResources`, `ValidateResourceGroups`,
    `validateSecurity`, `validateNetwork`, `validatePerfLogging`, etc.) still runs and reports errors.
  - **c3:** Under `SealedBuild: true`, zero pack-probing or seal-withheld validators run
    (no calls to `resolver.Known()`, `resolveSelectedPacks*()`, `UseProfileCLINames()`,
    `LoadPacks*()`, `LoadPackEntries()`, or local-clone git commands).
  - **c4:** Existing `ValidateConfig` and `ValidateConfigForLaunch` behavior is completely unchanged.
- **Settled, do not re-open:** `SB-D1`, `SB-D2`.
- **Tests first:** Add a test in `internal/config/validate_test.go` with a panicking/counting
  `LoopholeResolver` and an unrelated broken/unfetched git pack (and local clone pointing at a
  poisoned `git` on PATH) verifying `ValidateConfigWithOptions(..., ValidationOptions{LaunchMode: true, SealedBuild: true})`
  never calls `resolver.Known()`, never invokes `git`, returns no unrelated-pack errors, and still
  rejects an unknown top-level key and an invalid `packages` entry.
- **Change:** Add `SealedBuild bool` to `ValidationOptions` in `internal/config/validate.go` and
  guard all pack-probing / seal-withheld validators in `validateConfigWithEditContext` with
  `if !validationOptions.SealedBuild { ... }`.
- **Fence:** Do not alter `ValidateConfig` or `ValidateConfigForLaunch` semantics when `SealedBuild`
  is `false`.
- **Commit:** `perf(config): skip unrelated pack probes in sealed-build validation`

### Task t3: Wire `loadAndValidateConfig` to sealed-build validation and verify end-to-end

- **Seat:** build
- **After:** t1, t2
- **Waits on questions:** none
- **Scope:** `internal/cli/run/preflight.go`, `internal/cli/run/sealnarrowing_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli/run -run 'Test.*Seal|Test.*Narrow|Test.*Preflight|Test.*Refresh'`
- **Criteria:**
  - **c1:** In `(o *Options) loadAndValidateConfig()`, when `o.Sealed && o.selectionNarrowed()`,
    `loopholeResolver()` is not called (`nil` resolver passed), `config.ValidateConfigWithOptions`
    is called with `ValidationOptions{LaunchMode: true, SealedBuild: true}`, and
    `config.AllowPackSwitchErrors()` is skipped.
  - **c2:** End-to-end launch tests in `sealnarrowing_test.go` prove a sealed narrowed build jail
    (`Sealed: true, OnlyPacks: []string{"treepack"}`) reaches container argv assembly without
    refreshing or probing an unrelated configured git pack or tripping on `allow.<unrelated>`, while
    still rejecting malformed config / invalid `packages` and keeping all `seal_test.go` isolation
    invariants intact.
  - **c3:** `launch.probe.config` span continues to be recorded, and `launch.refresh_configured_packs`
    is not recorded for a sealed narrowed build jail.
- **Settled, do not re-open:** `SB-D1`, `SB-D2`, `SB-D3`, `SB-D4`.
- **Tests first:** Add a red-first test in `internal/cli/run/sealnarrowing_test.go` configuring an
  unrelated unfetched git pack + an `allow.<unrelated>` table alongside `treepack`, proving a sealed
  narrowed `fakePodmanLaunch` succeeds without invoking git or loophole discovery, while a sealed
  narrowed launch with an invalid `packages` entry still fails in `loadAndValidateConfig`.
- **Change:** Update `(o *Options) loadAndValidateConfig()` in `internal/cli/run/preflight.go` to
  branch cleanly on `o.Sealed && o.selectionNarrowed()`.
- **Fence:** Keep all `seal.go` crossing sites unchanged; do not add a quiet flag or new `YOLO_*`
  environment variable; leave reference doc fold-in (`forked-programs-as-packs.md`,
  `pi-extensions.md`) for graduation after build verification.
- **Commit:** `perf(run): skip unrelated pack probing in sealed build-jail preflight`
