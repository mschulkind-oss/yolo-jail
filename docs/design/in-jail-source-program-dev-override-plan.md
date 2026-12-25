---
title: "Implementation plan: live in-jail dev overrides for source-built pack programs"
date: 2026-12-24
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks t1 through t5 in dependency order"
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
| `internal/entrypoint/devoverride.go` | `t1`, `t2`, `t5` | **Edit.** Existing file holding the pure record parser (`ParseDevOverrideRecord`), target validator (`ValidateDevOverrideTarget`), boot reconciliation planner (`PlanDevOverrideReconcile`), status planner (`PlanDevOverrideStatus`), `DevOverrideDir(home)`, `ReconcileDevOverrides`, and effectful `O_NOFOLLOW` read / atomic write / remove helpers. `t2` adds `ResolveDevOverrideIn(home, generatedBinDir, bin, owner)` (with `ResolveDevOverride` delegating to it). |
| `internal/entrypoint/devoverride_test.go` | `t1` | **New.** Unit tests for pure parsing, validation, owner-pack mismatch / same-name pack replacement pruning, status classification, `O_NOFOLLOW` symlink rejection, atomic write, and `FuzzParseDevOverrideRecord`. |
| `internal/entrypoint/testdata/fuzz/FuzzParseDevOverrideRecord/*` | `t1` | **New.** Checked-in fuzz corpus seeds (valid v1 record, bad version, bin mismatch, missing `owner_pack`, relative target, symlink/garbage JSON). |
| `internal/entrypoint/forklauncher.go` | `t2` | **Edit.** Bake `__YOLO_OWNER_PACK__` into `sourceLauncherTemplate` (keeping `sourceAgentLauncherSegmentsWithTmpdir`'s signature unchanged) and derive `OVERRIDE_FILE` and `GENERATED_BIN_DIR` from runtime `$HOME`; add fast-path existence check, `yolo internal dev-override-resolve` dispatch, explicit `YOLO_PACK_UPDATE=1` > `YOLO_INSTALL_ONLY=1` precedence with `clear` disclosures on valid/stale/corrupt, `_YOLO_LAUNCHER_ACTIVE` re-entry handling, preserved pre-exec contract, and fail-closed normal exec. |
| `internal/entrypoint/shims.go` | `t5` | **Edit.** Track `eligible[bin] = sourceOwner(inst, d)` for every program that actually receives a source launcher in `generateAgentLaunchers`, and invoke `ReconcileDevOverrides(e, eligible)` before returning. |
| `internal/cli/internal.go` | `t2` | **Edit.** Register hidden verb `dev-override-resolve` in `runInternal` and its usage line. |
| `internal/cli/devoverride_internal.go` | `t2` | **Edit.** Extend existing `runDevOverrideResolve` handler to parse optional `--home` and `--generated-bin-dir` alongside required `--bin` and `--owner`, and map `entrypoint.ResolveDevOverrideIn` outcomes to exit codes `0` / `10` / `11` / `12`. |
| `internal/cli/devoverride_internal_test.go` | `t2` | **New.** CLI unit tests for `runDevOverrideResolve` covering `--home`, `--bin`, `--owner`, `--generated-bin-dir`, defaults, empty/unexpected flag rejections, and exit codes `0` / `10` / `11` / `12`. |
| `internal/entrypoint/devoverride_launcher_test.go` | `t2` | **Edit.** Extend existing launcher tests with production call-site tests through `GenerateAgentLaunchers` executing generated bash launchers across the full 2×2 `(YOLO_PACK_UPDATE, YOLO_INSTALL_ONLY)` × 4 override-state matrix (including valid records in install-only, update-only, and combined mode and **both flags set with a corrupt record**), `_YOLO_LAUNCHER_ACTIVE` re-entry, resolver failure, and `bash -n` syntax through the existing `assertParses` helper. |
| `internal/entrypoint/devoverride_exec_test.go` | `t2` | **Edit.** Keep the existing source-launcher override execution tests aligned with the `SDO-D3` / `SDO-D4` disclosure and pre-exec contract. |
| `internal/entrypoint/devoverride_reconcile_test.go` | `t5` | **New.** Boot reconciliation tests through `GenerateAgentLaunchers`: keep, prune, same-name pack replacement (`A` → `B`), corrupt record kept with a warning, and a record replaced between planning and pruning. |
| `internal/cli/programs.go` | `t3` | **Edit.** Dispatch `override` subcommand in `programsMain`, update `programsUsage`, and append the **Dev overrides** section to `programsLs` when any entry exists in `DevOverrideDir(e.Home)`. |
| `internal/cli/programsoverride.go` | `t3` | **New.** Implement `yolo programs override` (`ls`/`list`/`status`, `set <bin> <path>`, `clear <bin>`, `clear --all`) using `programsEnv`, `EligibleSourcePrograms`, `LiveDir()` shadow check, atomic write, and unconditional `clear` repair. |
| `internal/cli/programsoverride_test.go` | `t3` | **New.** CLI unit/call-site tests for `set`, `clear`, `clear --all`, `ls`, `yolo programs ls` integration, `LiveDir()` shadowing refusal & `shadowed-by-live` reporting, non-source refusal, target-in-`~/.yolo/bin` refusal, corrupt-record repair, and host-side refusal. |
| `internal/cli/devoverride_e2e_test.go` | `t4` | **New.** Fast hermetic end-to-end tests (`go test -short`) driving `GenerateAgentLaunchers` + generated launcher execution + `yolo programs override` + `yolo internal dev-override-resolve` across simulated multi-tab invocations, in-place rebuilds without clobbering `PRODUCES`, `clear` restoring pack build, and restart with same pack vs removed pack vs same-name replacement pack. |

---

## Reuse

- **`ForkKeyDir(home)`** (`internal/entrypoint/forklauncher.go:179`): place `DevOverrideDir(home)` directly beside it at `filepath.Join(home, ".local", "state", "yolo", "dev-overrides")`.
- **`sourceOwner(inst, d)`** (`internal/entrypoint/forklauncher.go:153`): reuse as the single canonical owner-pack identity for both `owner_pack` binding and `eligible[bin]` reconciliation.
- **`packdecl.ValidBinName`** (`internal/packdecl`): reuse for every `<bin>` validation in parser, CLI, and resolver.
- **`LoadJailPacks(e)`**, **`selectedReadyPrograms`** (`internal/entrypoint/readiness.go:175`), **`launcherShadows`**, **`UnpublishedReason`**, **`privateClientBindings`** (`internal/entrypoint/shims.go:530-650`): reuse `selectedReadyPrograms` (which already applies `ValidBinName`, known install kinds, `launcherShadows`, `UnpublishedReason`, and first-writer-wins deduplication in `GenerateAgentLaunchers`'s order) together with `privateClientBindings` so `generateAgentLaunchers` and `EligibleSourcePrograms(e)` never disagree on which binaries are eligible.
- **`e.LiveDir()`** and **`e.GeneratedBinDir()`** (`internal/entrypoint/env.go:494,512`): reuse directly for live-overlay shadow detection and target-prefix rejection.
- **`HomeOverlayDigestWithItems`** (`internal/entrypoint/darwinoverlay.go`): copy its single-file read for `<bin>.json` (`O_NOFOLLOW` and `O_NONBLOCK` open, `fstat` regular-file check, `io.LimitReader`). `internal/nofollow` walks trees and has no single-file read, so it does not fit here.
- **`testutil.YoloBinaryDir(t)`** (`internal/testutil/yolobinary.go`): the real `yolo` for tests that execute a generated launcher.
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
7. **Pin call sites, not just helpers:** Tests in `t2`, `t4` and `t5` MUST drive `GenerateAgentLaunchers(e)` and execute the generated bash script, not call `sourceAgentLauncherSegmentsWithTmpdir` or pure helpers alone.
8. **No `cmd/` binary added:** `dev-override-resolve` is a subcommand of `yolo internal`, and `override` is a subcommand of `yolo programs`, so `flake.nix` (`shippedBinaries`) and `scripts/stage-source-bundle.sh` do not need new binary entries.
9. **`internal/cli` imports `internal/entrypoint`:** a test in `internal/entrypoint` cannot call `programsMain` or `runInternal`. The end-to-end test lives in `internal/cli`; tests in `internal/entrypoint` reach the resolver only through the built binary.
10. **`claimedOrExists` answers differently outside a boot:** with no anchor pass open it falls back to `pathExists` (`internal/entrypoint/fsx.go`), so in a running jail it reports every launcher as already claimed. `EligibleSourcePrograms(e)` MUST NOT call it; `selectedReadyPrograms` tracks taken names itself.
11. **`set -euo pipefail` in the launcher:** capture the resolver's status with `|| rc=$?`. A status outside `0`/`10`/`11`/`12`, or `0` with empty stdout, is handled as corrupt.
12. **`TestGeneratedShellSyntax` covers no source launcher:** its scenario matrix (`internal/entrypoint/testdata/entrypoint_matrix.json`) declares no source-built program, so it stays green on a broken `sourceLauncherTemplate`. Pass the generated source launcher to `assertParses` (`internal/entrypoint/launchersplice_test.go`) instead; it runs `bash -n` and refuses a leftover `__YOLO_` sentinel.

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
  - **c8:** `EligibleSourcePrograms(e)` returns `bin → owner pack` for exactly the programs that `GenerateAgentLaunchers(e)` gives a source launcher. A test runs both on one fixture holding a fork, a pack-tree program, an npm program, an image-shadowed name, a bound private client and a duplicate bin, then calls `EligibleSourcePrograms` again after generation and gets the same answer.
- **Settled, do not re-open:** `SDO-D1`, `SDO-D2`, `SDO-D5`.
- **Tests first:** Write `internal/entrypoint/devoverride_test.go` covering all schema rejections, target checks, same-name pack replacement (`A` → `B`), symlink rejection, atomic write, and `FuzzParseDevOverrideRecord`.
- **Verify:** `go test -short ./internal/entrypoint`
- **Fence:** `internal/entrypoint/devoverride.go`, `internal/entrypoint/devoverride_test.go`, `internal/entrypoint/testdata/fuzz/FuzzParseDevOverrideRecord/*`.
- **Commit:** `feat(entrypoint): add pure dev-override record, target validator, and owner-pack reconciler`

### Task t2: Source launcher override integration and `yolo internal dev-override-resolve`

- **After:** `t1`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `internal/cli/devoverride_internal.go` and `internal/cli/internal.go` wire `yolo internal dev-override-resolve` accepting required `--bin=...` and `--owner=...` and optional `--home=...` and `--generated-bin-dir=...` (defaulting to `entrypoint.JailEnvFromOS().Home` and `filepath.Join(home, ".yolo", "bin")` when omitted, rejecting explicit empty values or unexpected args with exit `12`), delegating to `entrypoint.ResolveDevOverrideIn(home, generatedBinDir, bin, owner)` (with `ResolveDevOverride(e, bin, owner)` calling it so `internal/entrypoint/env.go` stays untouched), with exact exit codes `0` (valid, prints target on stdout), `10` (absent), `11` (stale), `12` (corrupt / owner-mismatch / target in generated bin dir).
  - **c2:** `sourceAgentLauncherSegmentsWithTmpdir` (`internal/entrypoint/forklauncher.go`) keeps its existing signature (no `home` parameter added; `shims.go`, `sandboxtmpdir_test.go`, and `deadhelpers_test.go` stay untouched). `sourceLauncherTemplate` bakes `OWNER_PACK=__YOLO_OWNER_PACK__` with `shquote.Quote(sourceOwner(inst, d))`, derives `OVERRIDE_FILE="$HOME/.local/state/yolo/dev-overrides/$BIN.json"` and `GENERATED_BIN_DIR="$HOME/.yolo/bin"` from runtime `$HOME` (matching `REAL_BIN="$HOME/"__YOLO_PROGRAM_PATH__`, `capture-materialize --home="$HOME"`, and `refresh-servers --home="$HOME"`), and gates the `yolo internal dev-override-resolve --home="$HOME" --bin="$BIN" --owner="$OWNER_PACK" --generated-bin-dir="$GENERATED_BIN_DIR"` call behind `[ -e "$OVERRIDE_FILE" ] || [ -L "$OVERRIDE_FILE" ]` (zero subprocess overhead when absent). A test passes a generated source launcher to `assertParses`, for a fork program and a pack-tree program.
  - **c3:** On normal execution (`YOLO_PACK_UPDATE != 1` and `YOLO_INSTALL_ONLY != 1`):
    - Valid override skips empty-`$KEY` refusal and `_yolo_needs_materialize` / `capture-materialize`, preserves `treeGateShell`, `_refresh_servers`, `prelaunchRefreshCallShell`, agent env/auth/compile-cache/tmpdir setup, `LAUNCH_FLAGS`, and `__YOLO_EXEC_PREFIX__`, prints no extra banner to stdout/stderr, and `exec`s the override target.
    - Stale (`rc=11`) or corrupt/owner-mismatch (`rc=12`) fails closed (`exit 1`) with loud stderr naming `yolo programs override clear <bin>` and never materializes or falls back to `$REAL_BIN`.
  - **c4:** The `_YOLO_LAUNCHER_ACTIVE` re-entry branch also honors `$OVERRIDE_FILE` (execs `__YOLO_EXEC_PREFIX__"$OVERRIDE_TARGET"` when valid; fails closed when stale/corrupt) so recursive self-invocation never falls back to `$REAL_BIN`; with an override file present, update and install-only modes apply the same `SDO-D4` precedence and disclosures (naming `yolo programs override clear <bin>`) and exit `0` in this branch too.
  - **c5:** Invocation mode precedence per [`SDO-D4`](in-jail-source-program-dev-override.md#SDO-D4): `YOLO_PACK_UPDATE=1` is evaluated before `YOLO_INSTALL_ONLY=1`; **both** `YOLO_PACK_UPDATE=1` (alone or combined with `YOLO_INSTALL_ONLY=1`) and `YOLO_INSTALL_ONLY=1` (alone) exit `0` with loud disclosure/warning to stderr naming `yolo programs override clear <bin>` on **valid, stale, and corrupt** records alike (and printing the fork update note in `YOLO_PACK_UPDATE=1` mode), without materializing or executing. Generated-launcher tests explicitly exercise: (a) valid records in install-only (`YOLO_INSTALL_ONLY=1`), update-only (`YOLO_PACK_UPDATE=1`), and combined (`YOLO_PACK_UPDATE=1 YOLO_INSTALL_ONLY=1`) modes (asserting exit `0`, stderr disclosure naming `yolo programs override clear <bin>`, and no materialization), and (b) **both `YOLO_PACK_UPDATE=1` and `YOLO_INSTALL_ONLY=1` set with a corrupt record** (asserting exit `0`, stderr warning + `yolo programs override clear <bin>`, and no materialization).
  - **c6:** A resolver that is missing from `PATH`, exits with an unlisted status, or exits `0` with empty stdout is handled as corrupt: exit `1` on normal execution, exit `0` with a warning naming `yolo programs override clear <bin>` in both other modes, never a fallback to `$REAL_BIN`.
- **Settled, do not re-open:** `SDO-D1`, `SDO-D3`, `SDO-D4`.
- **Tests first:** Extend `internal/entrypoint/devoverride_launcher_test.go` with tests driving `GenerateAgentLaunchers` and executing the generated launcher with a stub `yolo` binary (or compiled test helper) across all 16 cells of the `(YOLO_PACK_UPDATE, YOLO_INSTALL_ONLY)` × override-state matrix, re-entry, and resolver failure; keep `internal/entrypoint/devoverride_exec_test.go` aligned; and write `internal/cli/devoverride_internal_test.go` to unit-test `runDevOverrideResolve`.
- **Verify:** `go test -short ./internal/entrypoint ./internal/cli`
- **Fence:** `internal/entrypoint/forklauncher.go`, `internal/entrypoint/devoverride.go`, `internal/entrypoint/devoverride_launcher_test.go`, `internal/entrypoint/devoverride_exec_test.go`, `internal/cli/internal.go`, `internal/cli/devoverride_internal.go`, `internal/cli/devoverride_internal_test.go`.
- **Commit:** `feat(entrypoint): honor per-setup dev overrides in source launchers`

### Task t5: Boot reconciliation of dev overrides by owner pack

- **After:** `t2`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `generateAgentLaunchers` (`internal/entrypoint/shims.go`) collects `eligible[bin] = sourceOwner(inst, d)` for every source launcher it wrote, drops the bins `privateClientBindings` binds, and calls `ReconcileDevOverrides(e, eligible)` before returning, including on a boot with no source-built program left.
  - **c2:** A record whose `(bin, owner_pack)` matches is kept, with a boot notice naming the target and `yolo programs override clear <bin>`; a stale target does not change that.
  - **c3:** A valid record whose program was removed, changed delivery kind or changed owner pack is pruned with a boot notice. A `GenerateAgentLaunchers` test replaces pack `A` with pack `B` declaring the same source-built `bin` and asserts `A`'s record is gone.
  - **c4:** A corrupt record is left in place with a boot warning naming the file and `yolo programs override clear <bin>`, and never fails the boot.
  - **c5:** `ReconcileDevOverrides` re-reads a record before pruning and leaves it when its bytes changed since planning, pinned by a test that replaces the record between the two.
- **Settled, do not re-open:** `SDO-D1`, `SDO-D5`.
- **Tests first:** Write `internal/entrypoint/devoverride_reconcile_test.go` driving `GenerateAgentLaunchers` for c1 through c4, and `ReconcileDevOverrides` for the c5 replacement.
- **Verify:** `go test -short ./internal/entrypoint`
- **Fence:** `internal/entrypoint/shims.go`, `internal/entrypoint/devoverride.go`, `internal/entrypoint/devoverride_reconcile_test.go`.
- **Commit:** `feat(entrypoint): reconcile dev overrides by owner pack at boot`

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

- **After:** `t2`, `t3`, `t5`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Hermetic end-to-end test in `internal/cli/devoverride_e2e_test.go` (run under `go test -short`, using `testtmp.Isolate`) exercises the full developer loop through production entrypoints (`GenerateAgentLaunchers`, `programsMain`, `runInternal`, and executing the generated `~/.yolo/bin/launch/<bin>` script):
    1. Initial launch materializes/runs the cached pack binary.
    2. Developer builds local binary v1 (both `/workspace/...` and `~/.local/bin/<bin>` cases), runs `yolo programs override set <bin> <path>`, and invokes `<bin>` from two separate simulated tab environments — both run v1 without re-materializing or clobbering.
    3. Developer rebuilds local binary v2 in place — next invocation across both tabs immediately runs v2.
    4. Simulated jail restart (`GenerateAgentLaunchers` + `_yolo_ready`-style `YOLO_INSTALL_ONLY=1` and `YOLO_PACK_UPDATE=1 YOLO_INSTALL_ONLY=1`) with the **same owner pack** keeps the override and does not clobber v2.
    5. Simulated jail restart with a **replacement pack `B`** declaring the same source-built `<bin>` prunes `A`'s override and delivers `B`'s build.
    6. `yolo programs override clear <bin>` restores the host-admitted pack build on the next invocation (re-materializing if `PRODUCES` was modified).
  - **c2:** All touched packages pass `just done` (and `TMPDIR` symlink check `mkdir -p ... && ln -sfn ... && TMPDIR=... go test -short ./internal/entrypoint ./internal/cli`).
- **Settled, do not re-open:** `SDO-D1`–`SDO-D6`.
- **Tests first:** Write `internal/cli/devoverride_e2e_test.go` asserting every lifecycle step above.
- **Verify:** `go test -short ./internal/entrypoint ./internal/cli && just done`
- **Fence:** `internal/cli/devoverride_e2e_test.go` (plus any bug fix surfaced in the files of `t1`, `t2`, `t3` and `t5`).
- **Commit:** `test(cli): add end-to-end dev-override multi-tab, rebuild, and pack-replacement tests`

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
