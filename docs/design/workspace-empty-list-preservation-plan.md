---
title: "Workspace empty-list preservation: build hand-off"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t4 in order (removal policy split, scope-boundary merge unification, yolo check and yolo config why alignment, regression tests, and docs/reference/config updates)"
depends-on:
  - workspace-empty-list-preservation.md
tags: [plan, config, merge, scopes, toml]
summary: "Tree-grounded implementation hand-off for stopping workspace empty lists from wiping user-scope additive lists while preserving intra-scope resets and intentional cross-scope overrides."
---

# Workspace empty-list preservation: build hand-off

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-08. Planning only; no
runtime changed by this document. **Design:**
[`workspace-empty-list-preservation.md`](workspace-empty-list-preservation.md) (`WE-D1` owner
ruling of 2026-12-08; `WE-D2`–`WE-D5` designer decisions reversible by the owner). Precedence:
the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to
be wrong.

## Map

| Path | Change |
| :--- | :--- |
| `internal/config/removals.go` | Add cross-scope clearing metadata (e.g. `CrossScope bool` on `RemovalRule`, default `false`) and helper `RemovalClearsAcrossScopes(path []string) bool` (or `readableMergeRemovalAllowsCrossScope`). Mark only `security.blocked_tools` and per-entry nested lists (`mcp_servers.*.{command,args,oauth.scopes,requires_env}`, `providers.*.capabilities`, `providers.*.every_model.{thinking,accepts}`, `providers.*.models.*.{thinking,accepts}`, `model_facts.*.{thinking,accepts}`) as cross-scope-clearable (`WE-D3`). Keep `RemovalEmptyList` unchanged for all existing paths so `LowerLegacyNulls` and intra-scope resets keep working. |
| `internal/config/readablemerge.go` | Extend `mergeReadableConfigMode` / `mergeReadableConfigWalk` with a `crossScope bool` (or merge-mode struct) parameter. When `crossScope` is true, clear `baseList` only if the path allows cross-scope clearing; otherwise suppress both `overrideListNode.clearList` and `len(overrideList) == 0` clearing, run `mergeLists`, and do not propagate `overrideListNode.clearList` onto the merged `srcNode` (`WE-D1`, `WE-D2`). |
| `internal/config/load.go` | In `loadReadableWorkspaceConfigOverWithInputUse`, compose `yolo-jail.toml` and `yolo-jail.local.toml` (with their includes) into a standalone workspace layer first (intra-workspace `crossScope = false`), then merge that composed workspace layer over `base` (user scope) with `crossScope = true`, followed by `keepUserOffSwitchesOff` and `lowerReadableCallRoots` (`WE-D2`). |
| `internal/config/sources.go` | Route `MergeConfigWithSources` through the same cross-scope merge seam (`crossScope = true`) plus `keepUserOffSwitchesOff`, replacing the legacy `mergeConfig` call (`WE-D4`). Expose a helper (or update `ClearsList` / add `ClearsUserList` / use `config.RemovalClearsAcrossScopes`) so `yolo check` can check whether a path actually clears across the scope boundary. |
| `internal/cli/check/check.go`, `internal/cli/check/check_test.go` | Gate `workspaceEmptyListResetWarnings` so it warns only when the path clears across the user → workspace boundary (`WE-D5`). Update `check_test.go` so `mounts = []`, `install.nix = []`, and `env.files = []` produce no reset warning while `security.blocked_tools = []` over a non-empty user list still warns. |
| `internal/cli/configwhy.go`, `internal/cli/configwhy_test.go` | Verify `yolo config why` prints the preserved user-scope items (and accurate item/list provenance) when workspace writes `mounts = []` / `install.nix = []` / `env.files = []`, and add regression tests in `configwhy_test.go`. |
| `internal/config/readableconfig_test.go` | Update `TestLoadReadableConfigComposesEmptyListResetAcrossThreeLayersWithSources` and `TestLoadReadableConfigComposesNewUserAndWorkspaceLayers` for the new preservation semantics; add comprehensive regression tests covering all additive lists (`mounts`, `install.nix`, `machine.ports`, `machine.forward`, `env.sources`, `env.files`, `env.secrets.files`, `env.unset`, `devices`, `writable_home_dirs`, `host_files`, `host_path`, `packs`, `required_capabilities`), mixed `env.sources`/`env.files`, intra-user resets, intra-workspace resets (`call_roots.*`, `requests.*`, `yolo-jail.local.toml` over `yolo-jail.toml`), and cross-scope `security.blocked_tools = []`. |
| `docs/reference/config/README.md`, `docs/reference/config/rulings.md`, `internal/cli/config_ref.txt` | Document the scope-boundary rule in `docs/reference/config/README.md` (updating the removal table), record `RC-D76` in `docs/reference/config/rulings.md` (quoting the 2026-12-08 owner ruling verbatim and noting it supersedes `RC-D52` for workspace-over-user additive lists), and update any `config_ref.txt` prose that says an empty list unconditionally drops earlier layers across scopes. |

## Reuse and traps

- **Do not drop `RemovalEmptyList` from `ReadableRemovalPolicies()`.** `LowerLegacyNulls`
  (`internal/config/nulllowering.go:35`) and `TestMigrationKeepsEveryLegacyNullRead` /
  `TestMixedFormatEveryRemovalCrossesAsTOML` depend on `RemovalEmptyList` remaining on those
  paths for legacy `null` lowering and intra-scope resets.
- **`env.sources` / `env.files` alignment (`internal/config/envlowering.go`).**
  `alignEnvForMerge` copies `clearList` when combining `env.sources` and `env.files`
  (`envlowering.go:302`). Because `mergeReadableConfigWalk` checks `crossScope` before honoring
  `overrideListNode.clearList`, both `env.sources = []` and `env.files = []` (and cross-key pairs)
  are handled cleanly in one place. Verify `canonicalEnvReset` still only rewrites when the merged
  list is actually empty.
- **Standalone `LoadReadableWorkspaceConfig` (`base` is empty).**
  `loadReadableWorkspaceConfig` calls `loadReadableWorkspaceConfigOver` with an empty `base` and
  `nil` `baseNode`. Composing workspace layers first and then merging onto empty `base` produces
  the exact same result (and preserves `clearList` on the workspace `srcNode` for callers like
  `yolo check`'s `wsSrc.ClearsList`!). Double-check that `wsSrc.ClearsList` on a standalone
  workspace load still sees `clearList = true` on workspace-authored `[]` so `yolo check` can
  detect `security.blocked_tools = []`.
- **Prospective selection receipts (`recordProspectiveSelection`).**
  Keep `recordProspectiveSelection` inside the `yolo-jail.toml` / `yolo-jail.local.toml` loop in
  `loadReadableWorkspaceConfigOverWithInputUse` untouched; only change how `wsCfg`/`wsNode` is
  accumulated before merging onto `base`/`baseNode`.
- **`internal/cli/config_ref.txt` tests.**
  Run `go test -short -timeout 120s ./internal/cli` after any `config_ref.txt` edit to verify
  `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` and sibling doc-pinning tests stay green.
- **No `CHANGELOG.md` edit.** Changelogs are written at release time only.

## Tasks

### Task t1: Policy split and cross-scope merge engine (`internal/config`)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/config/removals.go`, `internal/config/readablemerge.go`, `internal/config/load.go`, `internal/config/sources.go`, `internal/config/readableconfig_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/configmigrate ./internal/configedit`
- **Criteria:**
  - **c1:** `RemovalRule` in `internal/config/removals.go` adds cross-scope clearing metadata (default `false`) and marks only `security.blocked_tools` and per-entry nested lists (`mcp_servers.*.{command,args,oauth.scopes,requires_env}`, `providers.*.capabilities`, `providers.*.every_model.{thinking,accepts}`, `providers.*.models.*.{thinking,accepts}`, `model_facts.*.{thinking,accepts}`) as cross-scope-clearable (`WE-D3`), while keeping `RemovalEmptyList` on all existing paths for `LowerLegacyNulls` and intra-scope resets.
  - **c2:** `mergeReadableConfigMode` / `mergeReadableConfigWalk` in `internal/config/readablemerge.go` supports cross-scope mode: when merging across the user → workspace boundary, `[]` and `overrideListNode.clearList` clear `baseList` only when the path allows cross-scope clearing; otherwise it union-merges without propagating `overrideListNode.clearList` (`WE-D1`, `WE-D2`).
  - **c3:** `loadReadableWorkspaceConfigOverWithInputUse` (`internal/config/load.go`) composes `yolo-jail.toml` and `yolo-jail.local.toml` (with their includes) first with intra-workspace resets enabled, then merges the composed workspace over `base` (user scope) in cross-scope mode, preserving standalone `LoadReadableWorkspaceConfig` `clearList` markers and `keepUserOffSwitchesOff` / `lowerReadableCallRoots` ordering (`WE-D2`).
  - **c4:** `MergeConfigWithSources` (`internal/config/sources.go`) routes through the same cross-scope merge seam plus `keepUserOffSwitchesOff` (`WE-D4`).
  - **c5:** Existing tests in `internal/config/readableconfig_test.go` (`TestLoadReadableConfigComposesEmptyListResetAcrossThreeLayersWithSources`, `TestLoadReadableConfigComposesNewUserAndWorkspaceLayers`) are updated to assert user-scope preservation and targeted package tests pass.

- **Settled, do not re-open:** `WE-D1` (2026-12-08 owner ruling), `WE-D2`–`WE-D4` (designer decisions reversible by the owner).
- **Tests first:** Add red-first tests in `internal/config/readableconfig_test.go` proving user `mounts` / `install.nix` / `env.files` survive a workspace `[]`, and `MergeConfigWithSources` agrees with `LoadReadableConfigWithSources`.
- **Change:** Implement the cross-scope allowlist in `removals.go`, cross-scope mode in `readablemerge.go`, two-stage workspace composition in `load.go`, and unified cross-scope merge in `sources.go`.
- **Fence:** Do not edit `internal/cli/` or `docs/reference/` yet.
- **Commit:** `fix(config): stop workspace empty lists from wiping user-scope additive lists`

### Task t2: `yolo check` and `yolo config why` alignment (`internal/cli`)

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/cli/check/check.go`, `internal/cli/check/check_test.go`, `internal/cli/configwhy.go`, `internal/cli/configwhy_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli ./internal/cli/check ./internal/cli/run`
- **Criteria:**
  - **c1:** `workspaceEmptyListResetWarnings` in `internal/cli/check/check.go` warns only when a workspace `[]` actually clears across the user → workspace boundary (`WE-D5`), never emitting false warnings for additive lists (`mounts`, `install.nix`, `env.files`, etc.).
  - **c2:** `internal/cli/check/check_test.go` asserts no reset warning for `mounts = []`, `install.nix = []`, and `env.files = []` over non-empty user lists, while `security.blocked_tools = []` over a non-empty user list still warns.
  - **c3:** `internal/cli/configwhy_test.go` verifies `yolo config why mounts`, `mounts[0]`, `install.nix`, and `env.files` print the preserved user-scope entries and accurate file:line provenance when workspace config writes `[]`.

- **Settled, do not re-open:** `WE-D4`, `WE-D5`.
- **Tests first:** Update `internal/cli/check/check_test.go` and add `internal/cli/configwhy_test.go` cases before editing `check.go`.
- **Change:** Gate `workspaceEmptyListResetWarnings` on `config.RemovalClearsAcrossScopes(keyPath)` and verify `configwhy.go` output against the unified provenance tree.
- **Fence:** Do not alter `internal/config/` merge semantics or `docs/reference/` in this task.
- **Commit:** `fix(cli): align yolo check warnings and config why with preserved user lists`

### Task t3: Comprehensive scope-boundary regression matrix (`internal/config`)

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/config/readableconfig_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/config`
- **Criteria:**
  - **c1:** Table-driven regression tests cover every additive list (`mounts`, `install.nix`, `machine.ports`, `machine.forward`, `env.sources`, `env.files`, `env.secrets.files`, `env.unset`, `devices`, `writable_home_dirs`, `host_files`, `host_path`, `packs`, `required_capabilities`) written as `[]` in `yolo-jail.toml` and in `yolo-jail.local.toml` preserving user-scope entries.
  - **c2:** Cross-key `env.sources` / `env.files` combinations across user and workspace scopes preserve user entries without triggering `canonicalEnvReset`.
  - **c3:** Regression tests pin `security.blocked_tools = []` clearing user-scope `security.blocked_tools`, intra-user `[]` (`config.d/*.toml`, `--user-layer`) clearing `config.toml`, intra-workspace `[]` (`call_roots.*`, `requests.*`, `yolo-jail.local.toml` over `yolo-jail.toml`) clearing earlier workspace layers, and `MergeConfigWithSources` parity with `LoadReadableConfigWithSources`.

- **Settled, do not re-open:** `WE-D1`–`WE-D4`.
- **Tests first:** Write the full table-driven matrix in `internal/config/readableconfig_test.go`.
- **Change:** Add the regression suite covering all additive lists, cross-key env alignment, intentional overrides, and intra-scope resets.
- **Fence:** Test-only task; no production code edits unless a real bug is uncovered.
- **Commit:** `test(config): add workspace empty-list preservation regression matrix`

### Task t4: Reference docs, `config_ref.txt`, and nested-jail verification

- **Seat:** docs
- **After:** t2, t3
- **Waits on questions:** none
- **Scope:** `docs/reference/config/README.md`, `docs/reference/config/rulings.md`, `internal/cli/config_ref.txt`
- **Verify:** `uvx vantage-check check --strict docs/reference/config/README.md docs/reference/config/rulings.md && go test -short -timeout 120s ./internal/cli`
- **Criteria:**
  - **c1:** `docs/reference/config/README.md` documents that workspace `[]` adds zero project items without wiping user-scope additive lists, while intra-scope resets and `security.blocked_tools = []` keep clearing.
  - **c2:** `docs/reference/config/rulings.md` records `RC-D76` with the verbatim 2026-12-08 owner ruling, superseding `RC-D52` for workspace-over-user additive lists, and names the pinning tests.
  - **c3:** `internal/cli/config_ref.txt` is reconciled wherever it previously claimed `[]` unconditionally drops earlier layers across scopes, and `go test -short ./internal/cli` plus `uvx vantage-check check --strict` pass.

- **Settled, do not re-open:** `WE-D1`–`WE-D5`, `RC-D52`, `RC-D76`.
- **Tests first:** Run `uvx vantage-check check --strict` and `go test -short ./internal/cli` to confirm doc-pinning tests stay green.
- **Change:** Update `docs/reference/config/README.md`, `docs/reference/config/rulings.md`, and `internal/cli/config_ref.txt`; verify with `just build-dev-bundle` and a nested-jail smoke check from a throwaway workspace that user-scope `mounts` survive a workspace `mounts = []`.
- **Fence:** No `CHANGELOG.md` edit; no production merge-logic changes.
- **Commit:** `docs(config): record RC-D76 workspace empty-list preservation ruling`
