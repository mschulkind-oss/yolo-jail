---
title: "Implementation plan: live in-jail dev overrides for source-built pack programs"
date: 2026-12-24
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks t1 through t4 in dependency order"
depends-on:
  - in-jail-source-program-dev-override.md
tags: [plan, programs, fork-build, pack-build, launch-shims, dev-workflow]
summary: "Tree-grounded implementation hand-off for per-setup dev-override records, owner-pack boot reconciliation, source launcher integration with explicit update/install-only mode precedence, `yolo programs override` CLI, and end-to-end verification."
vantage:
  status-chip: true
---

# Implementation plan: live in-jail dev overrides for source-built pack programs

**Status:** 2026-12-24. Ready to build. Grounded against tree at `e5c1999db061`.

**Precedence:** [`in-jail-source-program-dev-override.md`](in-jail-source-program-dev-override.md) wins on every behavioral question. Do not re-open `SDO-D1`–`SDO-D6`.

---

## Preconditions: stop before committing

- Verify `git status` is clean before starting each task.
- Never use literal `/tmp` in tests — use `testtmp.Isolate`, `testtmp.ChildEnv`, and `testtmp.ShortDir()`.
- Never edit `BootPath` ordering (`block → live → launch`), `BlockDir()`, or `LiveDir()`.
- Commit cleanly and run `just done` at the end of the build.

---

## Map

| Path | Task | Current role and intended change |
| :--- | :--- | :--- |
| `internal/entrypoint/devoverride.go` | `t1` | **New.** Pure record parser (`ParseDevOverrideRecord`), target validator (`ValidateDevOverrideTarget`), boot reconciliation planner (`PlanDevOverrideReconcile`), status planner (`PlanDevOverrideStatus`), `DevOverrideDir(home)`, `EligibleSourcePrograms(e)`, and effectful `O_NOFOLLOW` read / atomic write / remove / `ReconcileDevOverrides` helpers. |
| `internal/entrypoint/devoverride_test.go` | `t1` | **New.** Unit tests for pure parsing, validation, owner-pack mismatch / same-name pack replacement pruning, status classification, `O_NOFOLLOW` symlink rejection, atomic write, and `FuzzParseDevOverrideRecord`. |
| `internal/entrypoint/testdata/fuzz/FuzzParseDevOverrideRecord/*` | `t1` | **New.** Checked-in fuzz corpus seeds (valid v1 record, bad version, bin mismatch, missing `owner_pack`, relative target, symlink/garbage JSON). |
| `internal/entrypoint/forklauncher.go` | `t2` | **Edit.** Bake `__YOLO_OWNER_PACK__`, `__YOLO_DEV_OVERRIDE_FILE__`, and `__YOLO_GENERATED_BIN_DIR__` into `sourceLauncherTemplate`; add fast-path existence check, `yolo internal dev-override-resolve` dispatch, explicit `YOLO_PACK_UPDATE=1` > `YOLO_INSTALL_ONLY=1` precedence, `_YOLO_LAUNCHER_ACTIVE` re-entry handling, and fail-closed normal exec. |
| `internal/entrypoint/shims.go` | `t2` | **Edit.** Track `eligible[bin] = sourceOwner(inst, d)` for every program that actually receives a source launcher in `generateAgentLaunchers`, and invoke `ReconcileDevOverrides(e, eligible)` before returning. |
| `internal/cli/internal.go` | `t2` | **Edit.** Register hidden verb `dev-override-resolve` in `runInternal` and its usage line. |
| `internal/cli/devoverride_internal.go` | `t2` | **New.** Thin `runDevOverrideResolve` handler parsing `--home`, `--bin`, `--owner`, `--generated-bin-dir` and mapping `entrypoint.ResolveDevOverride` outcomes to exit codes `0` / `10` / `11` / `12`. |
| `internal/entrypoint/devoverride_launcher_test.go` | `t2` | **New.** Production call-site tests through `GenerateAgentLaunchers` executing generated bash launchers across the full 2×2 `(YOLO_PACK_UPDATE, YOLO_INSTALL_ONLY)` × 4 override-state matrix (including **both flags set with a corrupt record**), `_YOLO_LAUNCHER_ACTIVE` re-entry, and same-name pack replacement (`A` → `B`) pruning. |
| `internal/entrypoint/bashn_test.go` | `t2` | **Verify / extend.** Confirm generated source launchers with the new override block pass `bash -n` syntax validation. |
| `internal/cli/programs.go` | `t3` | **Edit.** Dispatch `override` subcommand in `programsMain`, update `programsUsage`, and append the **Dev overrides** section to `programsLs` when any entry exists in `DevOverrideDir(e.Home)`. |
| `internal/cli/programsoverride.go` | `t3` | **New.** Implement `yolo programs override` (`ls`/`list`/`status`, `set <bin> <path>`, `clear <bin>`, `clear --all`) using `programsEnv`, `EligibleSourcePrograms`, `LiveDir()` shadow check, atomic write, and unconditional `clear` repair. |
| `internal/cli/programsoverride_test.go` | `t3` | **New.** CLI unit/call-site tests for `set`, `clear`, `clear --all`, `ls`, `yolo programs ls` integration, `LiveDir()` shadowing refusal & `shadowed-by-live` reporting, non-source refusal, target-in-`~/.yolo/bin` refusal, corrupt-record repair, and host-side refusal. |
| `internal/entrypoint/devoverride_e2e_test.go` | `t4` | **New.** Fast hermetic end-to-end tests (`go test -short`) driving `GenerateAgentLaunchers` + generated launcher execution + `yolo programs override` + `yolo internal dev-override-resolve` across simulated multi-tab invocations, in-place rebuilds without clobbering `PRODUCES`, `clear` restoring pack build, and restart with same pack vs removed pack vs same-name replacement pack. |

---

## Reuse

- **`ForkKeyDir(home)`** (`internal/entrypoint/forklauncher.go:179`): place `DevOverrideDir(home)` directly beside it at `filepath.Join(home, ".local", "state", "yolo", "dev-overrides")`.
- **`sourceOwner(inst, d)`** (`internal/entrypoint/forklauncher.go:153`): reuse as the single canonical owner-pack identity for both `owner_pack` binding and `eligible[bin]` reconciliation.
- **`packdecl.ValidBinName`** (`internal/packdecl`): reuse for every `<bin>` validation in parser, CLI, and resolver.
- **`LoadJailPacks(e)`**, **`selectedReadyPrograms`** (`internal/entrypoint/readiness.go:175`), **`launcherShadows`**, **`UnpublishedReason`**, **`privateClientBindings`** (`internal/entrypoint/shims.go:530-650`): reuse `selectedReadyPrograms` (which already applies `ValidBinName`, known install kinds, `launcherShadows`, `UnpublishedReason`, and first-writer-wins deduplication in `GenerateAgentLaunchers`'s order) together with `privateClientBindings` so `generateAgentLaunchers` and `EligibleSourcePrograms(e)` never disagree on which binaries are eligible.
- **`e.LiveDir()`** and **`e.GeneratedBinDir()`** (`internal/entrypoint/env.go:494,512`): reuse directly for live-overlay shadow detection and target-prefix rejection.
- **`internal/nofollow`**: reuse for `O_NOFOLLOW` regular-file reads on `DevOverrideDir` and `<bin>.json` records (no symlinks followed).
- **`programsEnv(pr)`** (`internal/cli/programs.go:100`): reuse for jail-context detection (`YOLO_PACK_ROOT` discriminator) across container and `macos-user` jails.
- **`shquote.Quote`** (`internal/shquote`): quote every new sentinel spliced into `sourceLauncherTemplate`.

---

## Traps

1. **Combined `YOLO_PACK_UPDATE=1 YOLO_INSTALL_ONLY=1` during `_yolo_ready`:** `internal/entrypoint/shell.go:593,598` invokes launchers with `YOLO_PACK_UPDATE="$_update" YOLO_INSTALL_ONLY=1`. `YOLO_PACK_UPDATE=1` MUST be checked before `YOLO_INSTALL_ONLY=1` AND MUST exit `0` (printing a loud warning + `yolo programs override clear <bin>` to stderr) on valid, stale, and corrupt records alike, so update-readiness can never prevent the jail from booting and lock out the jail-side repair verb.
2. **Same-name pack replacement:** Reconciling only by `bin` membership lets pack `A`'s override survive when pack `A` is removed and pack `B` declares the same source-built `bin`. Both `PlanDevOverrideReconcile` and `dev-override-resolve` MUST compare `record.OwnerPack == eligible[bin]` (`sourceOwner(inst, d)`).
3. **`_YOLO_LAUNCHER_ACTIVE` re-entry:** `forklauncher.go:279-287` short-circuits directly to `exec "$REAL_BIN"` when `$BIN` is already in `_YOLO_LAUNCHER_ACTIVE`. Update that branch to resolve `$OVERRIDE_FILE` too, or recursive self-invocation silently drops back to the cached fork build.
4. **Symlinked `TMPDIR` (Darwin symlink class):** Resolve `filepath.EvalSymlinks(t.TempDir())` in tests before comparing target paths against `GeneratedBinDir()`.
5. **`LiveDir()` shadowing:** `~/.yolo/bin/live/<bin>` sits ahead of `~/.yolo/bin/launch/<bin>` and is mounted `:ro`. Refuse `set` if `filepath.Join(e.LiveDir(), bin)` exists, and surface `shadowed-by-live` in `ls` if a host upgrade lands afterward.
6. **Zero overhead on normal runs:** Gate the `yolo internal dev-override-resolve` subprocess call behind `[ -e "$OVERRIDE_FILE" ] || [ -L "$OVERRIDE_FILE" ]` so un-overridden invocations spawn nothing extra.
7. **Pin call sites, not just helpers:** Tests in `t2` and `t4` MUST drive `GenerateAgentLaunchers(e)` and execute the generated bash script, not call `sourceAgentLauncherSegmentsWithTmpdir` or pure helpers alone.
8. **No `cmd/` binary added:** `dev-override-resolve` is a subcommand of `yolo internal`, and `override` is a subcommand of `yolo programs`, so `flake.nix` (`shippedBinaries`) and `scripts/stage-source-bundle.sh` do not need new binary entries.

---

## Tasks

### Task t1: Pure dev-override record parser, target validator, boot reconciliation planner, status planner, and fuzz target

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `DevOverrideDir(home)` returns `filepath.Join(home, ".local", "state", "yolo", "dev-overrides")`, and `DevOverrideRecord` implements the `version: 1` schema (`version`, `bin`, `owner_pack`, `target`, `set_at`) per [`SDO-D1`](in-jail-source-program-dev-override.md#SDO-D1).
  - **c2:** `ParseDevOverrideRecord(data, expectedBin)` enforces the `64 KiB` cap, `version == 1`, `packdecl.ValidBinName(bin)`, `bin == expectedBin`, non-empty `owner_pack`, clean absolute `target`, and non-empty `set_at`.
  - **c3:** `ValidateDevOverrideTarget` rejects targets inside `GeneratedBinDir()` (both lexical and `EvalSymlinks`-resolved), missing targets, directories, and non-executable files; accepts valid executable targets both under `/workspace/...` and under `PRODUCES` paths like `~/.local/bin/<bin>`.
  - **c4:** `PlanDevOverrideReconcile` keeps matching `(bin, owner_pack)`, prunes absent `bin` or mismatched `owner_pack` (including **same-name pack replacement**: pack `A` removed and pack `B` declares the same source-built `bin`), and classifies corrupt/symlink entries as `Corrupt` without scheduling them for deletion per [`SDO-D5`](in-jail-source-program-dev-override.md#SDO-D5).
  - **c5:** `PlanDevOverrideStatus` classifies `ok`, `stale`, `shadowed-by-live`, `owner-mismatch`, and `corrupt` deterministically in sorted order per [`SDO-D2`](in-jail-source-program-dev-override.md#SDO-D2) and [`SDO-D6`](in-jail-source-program-dev-override.md#SDO-D6).
  - **c6:** Effectful helpers (`ReadDevOverrideFile`, `WriteDevOverrideAtomic`, `RemoveDevOverride`, `ResolveDevOverride`) enforce `O_NOFOLLOW` regular-file reads (rejecting symlinks as corrupt), `0700`/`0600` modes, and atomic `O_CREATE|O_EXCL` temp + `os.Rename` writes.
  - **c7:** `FuzzParseDevOverrideRecord` exists in `internal/entrypoint/devoverride_test.go` with checked-in seeds under `internal/entrypoint/testdata/fuzz/FuzzParseDevOverrideRecord/`.
- **Settled, do not re-open:** `SDO-D1`, `SDO-D2`, `SDO-D5`.
- **Tests first:** Write `internal/entrypoint/devoverride_test.go` covering all schema rejections, target checks, same-name pack replacement (`A` → `B`), symlink rejection, atomic write, and `FuzzParseDevOverrideRecord`.
- **Verify:** `go test -short -run 'TestDevOverride|FuzzParseDevOverrideRecord' ./internal/entrypoint`
- **Fence:** `internal/entrypoint/devoverride.go`, `internal/entrypoint/devoverride_test.go`, `internal/entrypoint/testdata/fuzz/FuzzParseDevOverrideRecord/*`.
- **Commit:** `feat(entrypoint): add pure dev-override record, target validator, and owner-pack reconciler`

### Task t2: Source launcher override integration, `yolo internal dev-override-resolve`, and boot reconciliation wiring

- **After:** `t1`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `internal/cli/devoverride_internal.go` and `internal/cli/internal.go` wire `yolo internal dev-override-resolve --home=... --bin=... --owner=... --generated-bin-dir=...` with exact exit codes `0` (valid, prints target on stdout), `10` (absent), `11` (stale), `12` (corrupt / owner-mismatch / target in `~/.yolo/bin`).
  - **c2:** `sourceAgentLauncherSegmentsWithTmpdir` and `sourceLauncherTemplate` (`internal/entrypoint/forklauncher.go`) bake `OWNER_PACK`, `OVERRIDE_FILE`, and `GENERATED_BIN_DIR` with `shquote.Quote`, and gate the `dev-override-resolve` call behind `[ -e "$OVERRIDE_FILE" ] || [ -L "$OVERRIDE_FILE" ]` (zero subprocess overhead when absent).
  - **c3:** On normal execution (`YOLO_PACK_UPDATE != 1` and `YOLO_INSTALL_ONLY != 1`):
    - Valid override skips empty-`$KEY` refusal and `_yolo_needs_materialize` / `capture-materialize`, preserves `treeGateShell`, `_refresh_servers`, `prelaunchRefreshCallShell`, agent env/auth/compile-cache/tmpdir setup, `LAUNCH_FLAGS`, and `__YOLO_EXEC_PREFIX__`, prints no extra banner to stdout/stderr, and `exec`s the override target.
    - Stale (`rc=11`) or corrupt/owner-mismatch (`rc=12`) fails closed (`exit 1`) with loud stderr naming `yolo programs override clear <bin>` and never materializes or falls back to `$REAL_BIN`.
  - **c4:** The `_YOLO_LAUNCHER_ACTIVE` re-entry branch also honors `$OVERRIDE_FILE` (execs override target when valid; fails closed when stale/corrupt) so recursive self-invocation never falls back to `$REAL_BIN`.
  - **c5:** Invocation mode precedence per [`SDO-D4`](in-jail-source-program-dev-override.md#SDO-D4): `YOLO_PACK_UPDATE=1` is evaluated before `YOLO_INSTALL_ONLY=1`; **both** `YOLO_PACK_UPDATE=1` (alone or combined with `YOLO_INSTALL_ONLY=1`) and `YOLO_INSTALL_ONLY=1` (alone) exit `0` with loud disclosure/warning (naming `yolo programs override clear <bin>` on stale/corrupt) without materializing or executing. A generated-launcher test explicitly exercises **both `YOLO_PACK_UPDATE=1` and `YOLO_INSTALL_ONLY=1` set with a corrupt record** and asserts exit `0`, stderr warning + `yolo programs override clear <bin>`, and no materialization.
  - **c6:** `generateAgentLaunchers` (`internal/entrypoint/shims.go`) collects `eligible[bin] = sourceOwner(inst, d)` for every generated source launcher and calls `ReconcileDevOverrides(e, eligible)`: keeps matching `(bin, owner_pack)` with boot notice, prunes removed/changed-kind/changed-owner-pack overrides (pinned by a `GenerateAgentLaunchers` **same-name pack replacement test** where pack `A` is replaced by pack `B` declaring the same source-built `bin`), and warns without deleting corrupt records.
  - **c7:** Existing `bash -n` tests in `internal/entrypoint/bashn_test.go` pass on generated source launchers.
- **Settled, do not re-open:** `SDO-D1`, `SDO-D3`, `SDO-D4`, `SDO-D5`.
- **Tests first:** Write `internal/entrypoint/devoverride_launcher_test.go` driving `GenerateAgentLaunchers` and executing the generated launcher with a stub `yolo` binary (or compiled test helper) across all 16 cells of the `(YOLO_PACK_UPDATE, YOLO_INSTALL_ONLY)` × override-state matrix, re-entry, and same-name pack replacement.
- **Verify:** `go test -short ./internal/entrypoint ./internal/cli`
- **Fence:** `internal/entrypoint/forklauncher.go`, `internal/entrypoint/shims.go`, `internal/entrypoint/devoverride.go`, `internal/entrypoint/devoverride_launcher_test.go`, `internal/entrypoint/bashn_test.go`, `internal/cli/internal.go`, `internal/cli/devoverride_internal.go`.
- **Commit:** `feat(entrypoint): honor per-setup dev overrides in source launchers with owner-pack boot reconciliation`

### Task t3: Jail-side CLI `yolo programs override` (`set`, `clear`, `ls`) and `yolo programs ls` integration

- **After:** `t1`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `yolo programs override` (bare / `-h` / `--help`) prints usage and exits `0` without doing work.
  - **c2:** `yolo programs override set <bin> <path>` validates jail context (`YOLO_PACK_ROOT` via `programsEnv`, refusing on host with `exit 1`), `ValidBinName(bin)`, eligible `InstallKindSource` ownership via `EligibleSourcePrograms(e)` (refusing undeclared or npm/native/brew programs with their actual kind), absence of `~/.yolo/bin/live/<bin>` (refusing with `yolo stop && yolo` next step), absolute/resolved target outside `GeneratedBinDir()`, and executable target; writes `<bin>.json` atomically with `owner_pack = sourceOwner(inst, d)` and prints clear confirmation + `clear` command.
  - **c3:** `yolo programs override clear <bin>` removes `<bin>.json` unconditionally (including corrupt records and dangling symlinks) and is idempotent (`exit 0` when absent); `yolo programs override clear --all` removes every entry in `DevOverrideDir(e.Home)`.
  - **c4:** `yolo programs override ls` (aliases `list`, `status`) prints all entries with `bin`, `owner_pack`, `target`, and health (`ok`, `stale`, `shadowed-by-live`, `owner-mismatch`, `corrupt`), exiting `0`.
  - **c5:** `yolo programs ls` renders the same **Dev overrides** section whenever `DevOverrideDir(e.Home)` is non-empty.
- **Settled, do not re-open:** `SDO-D2`, `SDO-D6`.
- **Tests first:** Write `internal/cli/programsoverride_test.go` covering every subcommand, refusal path (host-side, non-source, `LiveDir()` shadow, target inside `~/.yolo/bin`, missing/non-exec target), corrupt-record repair, and `yolo programs ls` output.
- **Verify:** `go test -short -run 'TestPrograms' ./internal/cli`
- **Fence:** `internal/cli/programs.go`, `internal/cli/programsoverride.go`, `internal/cli/programsoverride_test.go`.
- **Commit:** `feat(cli): add yolo programs override set/clear/ls and report overrides in yolo programs ls`

### Task t4: End-to-end multi-tab, rebuild-without-clobber, restart, and pack-replacement verification

- **After:** `t2`, `t3`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Hermetic end-to-end test in `internal/entrypoint/devoverride_e2e_test.go` (run under `go test -short`, using `testtmp.Isolate`) exercises the full developer loop through production entrypoints (`GenerateAgentLaunchers`, `programsMain`, `runInternal`, and executing the generated `~/.yolo/bin/launch/<bin>` script):
    1. Initial launch materializes/runs the cached pack binary.
    2. Developer builds local binary v1 (both `/workspace/...` and `~/.local/bin/<bin>` cases), runs `yolo programs override set <bin> <path>`, and invokes `<bin>` from two separate simulated tab environments — both run v1 without re-materializing or clobbering.
    3. Developer rebuilds local binary v2 in place — next invocation across both tabs immediately runs v2.
    4. Simulated jail restart (`GenerateAgentLaunchers` + `_yolo_ready`-style `YOLO_INSTALL_ONLY=1` and `YOLO_PACK_UPDATE=1 YOLO_INSTALL_ONLY=1`) with the **same owner pack** keeps the override and does not clobber v2.
    5. Simulated jail restart with a **replacement pack `B`** declaring the same source-built `<bin>` prunes `A`'s override and delivers `B`'s build.
    6. `yolo programs override clear <bin>` restores the host-admitted pack build on the next invocation (re-materializing if `PRODUCES` was modified).
  - **c2:** All touched packages pass `just done` (and `TMPDIR` symlink check `mkdir -p ... && ln -sfn ... && TMPDIR=... go test -short ./internal/entrypoint ./internal/cli`).
- **Settled, do not re-open:** `SDO-D1`–`SDO-D6`.
- **Tests first:** Write `internal/entrypoint/devoverride_e2e_test.go` asserting every lifecycle step above.
- **Verify:** `go test -short ./internal/entrypoint ./internal/cli && just done`
- **Fence:** `internal/entrypoint/devoverride_e2e_test.go` (plus any bug fix surfaced in `t1`–`t3` files).
- **Commit:** `test(entrypoint): add end-to-end dev-override multi-tab, rebuild, and pack-replacement tests`

---

## Ships with

- `go test -short ./internal/entrypoint ./internal/cli` green (including `FuzzParseDevOverrideRecord` seed replay).
- Darwin symlink-`TMPDIR` test green for `./internal/entrypoint ./internal/cli`.
- `just done` green on the final commit.

## Don't

- Do not modify `BootPath`, `BlockDir()`, `LiveDir()`, host `capture.Store` / `forks.lock.json`, or host-side `programs.overrides` ([`OQ-BG3`](pack-buildable-programs.md#decision-ledger) / [`BG-D19`](pack-buildable-programs.md#BG-D19) checkout overrides).
- Do not allow overrides for `npm`, `native`, `brew`, blocked tools, or bound private HTTP clients.
- Do not silently fall back to `$REAL_BIN` when an override is stale or corrupt during normal execution.
- Do not silently delete corrupt override records at boot, and do not fail `_yolo_ready` (`YOLO_INSTALL_ONLY=1` or `YOLO_PACK_UPDATE=1 YOLO_INSTALL_ONLY=1`) on a stale or corrupt override record.
- Do not write override state under `~/.cache`.
