---
title: "Implementation plan: batch Go fork-builds from the same pack/module"
date: 2026-12-19
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks bgb1 through bgb3 in dependency order"
depends-on:
  - batched-go-fork-builds.md
tags: [plan, startup-perf, fork-build, pack-build, go, macos-user]
summary: "Tree-grounded implementation hand-off for pure Go-build batch planning, deadlock-free batched execution with confined no-follow per-program capture admission, and call-site wiring across buildPool and yolo pack build."
vantage:
  status-chip: true
---

# Implementation plan: batch Go fork-builds from the same pack/module

**Written against:** `8c6a86fa89d53d115fff601b619b6d1e04bae9e3`, 2026-12-19. Planning only; no runtime code changed by this document. **Design:** [`batched-go-fork-builds.md`](batched-go-fork-builds.md) (`BGB-D1`–`BGB-D7`).

Precedence: [`batched-go-fork-builds.md`](batched-go-fork-builds.md) wins on all behavior, eligibility, concurrency, and failure-attribution decisions; the tree wins on current call sites and test names; this plan is advice and should be rechecked before landing. Do not reopen `BGB-D1` through `BGB-D7`, weaken a refusal or admission check to make a test pass, or touch `internal/macosuser/` or `fork-build-jail` wire formats.

## Preconditions: stop before committing

For every task below, stop and report rather than inventing a replacement if any of these holds:

1. A named production seam (`addForkKeys`, `buildForkUnderLock`, `packBuild`, `admitPackTreeCopy`, or `captureStagedWithAdmission`) has moved or changed ownership.
2. A required red test is already green for a reason other than the planned change, or fails for a different reason.
3. A named file is dirty with unrelated work, or the change requires editing a path outside the task fence (especially any [`.github/CODEOWNERS`](../../.github/CODEOWNERS) TCB path).
4. A gate fails outside scope on the unchanged base; preserve the failing command and base SHA as a trunk finding instead of fixing unrelated failures in-branch.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `internal/cli/gobuildbatch.go` (**new**), `internal/cli/gobuildbatch_test.go` (**new**) | `bgb1` | Pure Go-build command tokenizer/parser (`parseGoBuildCommand`), `cmd/go`-exact `exeFromImportPath` output-basename resolver (`defaultGoExecName`), output-target validator (`validateBatchOutputTarget`), canonical batch planner with `go.mod` / nested-`go.mod`, conservative `isMainPackage`, and output-target predicates and case-insensitive `outBase` collision partitioning (`planGoBuildBatches`), `shquote`-based batch command renderer (`renderBatchGoBuildScript`), and `# <pkg>` failure parser (`parseGoBuildFailurePackages`), with exhaustive table tests. |
| `internal/cli/forkbuildbatch.go` (**new**), `internal/cli/forkbuildbatch_test.go` (**new**), [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go) | `bgb2` | Effectful batched runner (`buildGoBatch` and `buildGoBatchForLaunch`): strict ascending `lockPath` acquisition with rollback, per-member post-lock hit and `BG-D13` backoff re-check, `0`/`1` dynamic shrink to reuse or `buildForkUnderLock`, single `fork-batch-<batchID>` staging workspace and post-staging module/main/output eligibility guards, synthetic non-pack-tree batch `forkBuild` executed through one sealed build jail via existing `runJail` / `forkBuildRunJail`, `forkBuildRunReturned` + `forkBuildWorkspaceReclaimable` verification, host-side per-member proto-entry assembly using `openRegularNoFollow` and `writeBinaryNoFollow` (component-wise `O_NOFOLLOW` confinement before writing) + `capture.ManifestForTree` + `packTreeAdmitProblem`/`missingProduces`/`linksIntoTheBuild` + `Store.AdmitEntryGuarded` + `entrypoint.AppendReceiptLine` + `recordPackTreeOutcome`, and atomic failure attribution. |
| [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go), [`internal/cli/buildreport.go`](../../internal/cli/buildreport.go), [`internal/cli/packbuild.go`](../../internal/cli/packbuild.go), [`internal/cli/buildpool_test.go`](../../internal/cli/buildpool_test.go), [`internal/cli/packbuild_test.go`](../../internal/cli/packbuild_test.go) | `bgb3` | Wire `planGoBuildBatches` and `buildGoBatchForLaunch` into `addForkKeys` (1 `poolItem`, 1 build slot, immediate non-suppressible batch disclosure, shared log, per-member answers + `freshAnswer`) and `planGoBuildBatches` + `buildGoBatch` into `packBuild` (per-pack batching after dev-override/prebuilt resolution with declaration-order per-member stdout result lines); add call-site unit tests pinning single-invocation batching, per-program capture artifacts, and non-Go/incompatible exclusion. |

## Reuse

- **Locks & identity:** reuse `forkBuild.lockPath()`, `contentBuildID`, `pidlock.Acquire`, `forkBuildWaitBound`, `packTreeAfterLock`, and `recordPackTreeOutcome` in [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go) and [`internal/cli/packtreebuild.go`](../../internal/cli/packtreebuild.go). Never introduce a second lock family or change `forkBuild.recipe()`.
- **Build jail execution:** reuse `forkBuildRunJail`, `forkBuildWorkspace`, `forkBuildRunReturned`, `forkBuildWorkspaceReclaimable`, and `cleanupForkBuildWorkspace` in [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go), `childJail` in [`internal/cli/buildreport.go`](../../internal/cli/buildreport.go#L659-L671), `appleRequiredBuildAdmission` in [`internal/cli/preparationapple.go`](../../internal/cli/preparationapple.go#L73-L91), and `buildMode.runJail` verbatim — passing a synthetic non-pack-tree batch `forkBuild` carrying `batchID`, `sealPacks`, `NodeFloor`, and the rendered batched `go build` line.
- **Host-side assembly & admission:** reuse `stagePackTreeSource`, `packTreeAdmitProblem`, and `admitPackTreeCopy`'s `EvalSymlinks` `run` confinement pattern in [`internal/cli/packtreebuild.go`](../../internal/cli/packtreebuild.go), `copySourceTreeSkipping`, `missingProduces`, and `linksIntoTheBuild` in [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go), `golang.org/x/sys/unix` (`Openat`, `Fstatat`, `Mkdirat`, `Unlinkat`, `Fchmod`, `AT_SYMLINK_NOFOLLOW`, `O_NOFOLLOW`) directly inside `internal/cli/forkbuildbatch.go` (without touching TCB-owned `internal/nofollow/`), `resolveForkBuild` in [`internal/cli/capturematerialize.go`](../../internal/cli/capturematerialize.go#L572-L621), `capture.ManifestForTree` / `capture.WriteManifest` / `capture.ReceiptsPath` in [`internal/capture/manifest.go`](../../internal/capture/manifest.go), `capture.Store.AdmitEntryGuarded` in [`internal/capture/store.go`](../../internal/capture/store.go#L307-L325), `packdecl.PackTreeLinkTarget` in [`internal/packdecl/packtree.go`](../../internal/packdecl/packtree.go#L253-L255), and `entrypoint.AppendReceiptLine` in [`internal/entrypoint/capturereceipt.go`](../../internal/entrypoint/capturereceipt.go#L219-L239).
- **Shell quoting:** use `shquote.Quote` ([`internal/shquote`](../../internal/shquote)) for every argument rendered into `renderBatchGoBuildScript`.
- **Report & refusal dedup:** reuse `buildReport.begin`, `buildRun.phase`, `buildRun.streams`, `buildRun.markReused`, `buildRun.fail`, and `buildRun.failSaying` in [`internal/cli/buildreport.go`](../../internal/cli/buildreport.go), and `noteRefused` / `refusedSeal` in [`internal/cli/buildcauses.go`](../../internal/cli/buildcauses.go#L63-L85).

## Traps

- **Go `exeFromImportPath` major-version stripping:** `go build -o <dir>/ ./cmd/tool/v2` writes `tool`, NOT `v2`, because `cmd/go` strips a terminal `vN` major-version element (`v2`, `v3`, `v10`, …; not `v0`, `v1`, `v02`). Always compute `outBase` with `defaultGoExecName`, reject single-segment `./vN` (whose filename depends on `go.mod`), use `outBase` for omitted `-o`, and run collision partitioning on `strings.ToLower(outBase)` so `./cmd/tool` and `./cmd/tool/v2` partition cleanly (`BGB-D1`, `BGB-D2`).
- **Host-side output write confinement (`writeBinaryNoFollow`):** `copySourceTreeSkipping` copies symlinks in `src` literally without following them. Writing the compiled binary into `<programDir>/<resolvedOut>` with `os.MkdirAll`/`os.OpenFile` would follow a symlink in an output parent (`bin -> /outside/dir`) or at the destination (`bin/helper -> /outside/file`) and overwrite host files outside staging — especially for a helper binary (`resolvedOut != run`) that the later `run` check never inspects. Always read the batch binary with `openRegularNoFollow` and write the destination with `writeBinaryNoFollow` (component-by-component `unix.Fstatat(..., AT_SYMLINK_NOFOLLOW)` + `unix.Openat(..., O_NOFOLLOW)`, rejecting any symlinked parent or symlink/directory/non-regular destination before writing) (`BGB-D4`).
- **Exclude `-n` (dry-run) and env-smuggled flags:** `go build -n` prints commands without emitting executables; batching it would fail every member's required output check even when a single pack-tree build with a checked-in `run` file succeeds. Reject `-n` (all forms) as well as `GOFLAGS`, `GOENV`, `GO111MODULE=off`, and `GOOS=windows` (`BGB-D1`).
- **Synthetic batch `forkBuild` must not be `IsPackTree()`:** `forkBuild.buildLineFor` wraps pack-tree builds in `packTreePlacementScript` (copying `src` into `.local/lib/yolo-programs/<bin>` and checking `run`). Keep `IsPackTree() == false` on the synthetic batch `forkBuild` so both container `forkBuildJailArgv` and `macosuser.ForkBuildScript` run `cd <src> && <batchScript>` directly (`BGB-D3`).
- **Never admit `.local/lib/yolo-go-batch`:** `capture-run` captures `$HOME/.local/lib` on both container jails and `macos-user`. Do not call `store.AdmitEntry` on `fork-batch-<batchID>`; assemble each member's clean proto-entry on the host and admit only per-member `fork-<id>` trees (`BGB-D3`, `BGB-D4`).
- **Keyed `build_caches` scope:** `forkKeyedCacheScope` ([`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L2111-L2120)) includes `f.Bin`. Programs with `len(f.BuildCaches) > 0` must stay on the per-program path (`BGB-D1`).
- **Dev overrides (`BG-D19`) and prebuilts (`BG-D18`):** run `run.ResolvePackTreeProgram` ([`internal/cli/run/programoverrides.go`](../../internal/cli/run/programoverrides.go#L95-L119)) before planning in `packBuild` so `f.BuildSource()` and tree digest reflect any checkout override and prebuilt/no-build arms bypass batching cleanly (`BGB-D2`, `BGB-D7`).
- **macOS APFS case-insensitivity:** Two packages `./cmd/Foo` and `./cmd/foo` (or `./cmd/Tool` and `./cmd/tool/v2`) collide in `-o <dir>/` on default macOS APFS. Partition collisions using `strings.ToLower(outBase)` (`BGB-D2`), not case-sensitive equality.
- **Nested `go.mod` modules:** A pack tree with a root `go.mod` and a nested `cmd/sub/go.mod` cannot batch `./cmd/sub` from the root module. Walk every path segment between `moduleRoot` and `<pkg>` (inclusive) in `hasGoMod` (`BGB-D2`).
- **Require `main` before batching:** `go build -o <file> ./internal/lib` can emit an archive used by a pack-tree wrapper, whereas directory-output mode emits no executable for that package. Inject read-only `isMainPackage` into the planner: use `go/parser` `PackageClauseOnly` on every non-test `.go` file directly in the package directory, require at least one and all `package main` regardless of build tags/GOOS suffixes, and treat symlinks, non-regular files, parse/read errors, and non-`main` clauses as uncertain. Traverse/open without following symlinks. Exclude uncertain members before pack-tree grouping and after plain-fork checkout; recheck staged pack-tree sources. Missing batch outputs remain a defensive post-build error, never the eligibility test (`BGB-D1`, `BGB-D2`, `BGB-D6`).
- **Existing directory output without trailing slash:** Go treats `-o bin` (or omitted `-o` defaulting to `outBase`) as directory output when that path already exists as a directory. `validateBatchOutputTarget` must inspect the source target with no-follow traversal and exclude directories or uncertain/unsafe inspection before batching; do not reinterpret the directory as a file or fail a formerly valid wrapper. Recheck against the staged source (`BGB-D1`, `BGB-D2`).
- **Trailing slash on `-o`:** Always emit `-o "$_yolo_bo/"` after `mkdir -p "$_yolo_bo"` so `cmd/go` unconditionally operates in directory-output mode (`BGB-D3`).
- **Lock-order deadlock:** Never acquire member `pidlock`s in declaration order — always sort by `lockPath` ascending before acquiring, and release acquired locks in reverse order on any error or cancellation (`BGB-D5`).
- **Darwin temp-dir symlink parity & TMPDIR leak gate:** Mint every test temp directory with `filepath.EvalSymlinks(t.TempDir())` so macOS `/var` → `/private/var` matches, and run every `go test` under `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate` (no leftover files in `TMPDIR`).
- **Event-driven tests only:** Use channels, barriers, and fake `runJail` hooks — never `time.Sleep` or short elapsed-time assertions.
- **TCB boundary:** None of the files in the Map is in [`.github/CODEOWNERS`](../../.github/CODEOWNERS). Do not modify `internal/macosuser/` or `internal/nofollow/`; if a future fix ever touches a CODEOWNERS path, add a `TCB-Audit:` commit trailer.
- **Pin call sites, not only helpers:** `bgb3` must include caller-level tests through `addForkKeys` / `runBuildSlot` and `packBuild` that go red if the batching call site is removed.

## Tasks

### Task bgb1: Pure Go-build command parser, batch planner, and failure-package parser

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `parseGoBuildCommand` and `defaultGoExecName` in `internal/cli/gobuildbatch.go` strictly tokenize and recognize safe single-subpackage `go build` lines (`./<subpath>`, optional single `cd <relDir> &&` OR first flag `-C <relDir>`, optional leading `KEY=VALUE` env rejecting `HOME`, `GOFLAGS`, `GOENV`, `GO111MODULE=off`, `GOOS=windows`, and duplicate keys, explicit safe-flag allowlist **excluding `-n` in every form**, `-buildmode` restricted to default/`exe`/`pie`, optional `-o <path>` without empty value or trailing `/` and defaulting to `outBase` in `moduleRoot`, optional `--`). `defaultGoExecName` implements `cmd/go`'s `exeFromImportPath` / `isVersionElement` rule (`./cmd/tool/v2` → `tool`, `./cmd/tool/v10` → `tool`, `./cmd/tool/v1` → `v1`, `./cmd/tool/v0` → `v0`, `./cmd/tool/v02` → `v02`), returning `ok == false` on single-segment version packages (`./v2`), `.` root packages, `.go` file args, `...` wildcards, `-n` dry runs, unknown flags, shell metacharacters, or multi-command lines (`BGB-D1`).
  - **c2:** `validateBatchOutputTarget` validates clean relative `-o` targets inside `from` for pack-tree programs and exact single-output `$HOME/`/`${HOME}/`/`~/` `produces[0]` matches for plain source forks, rejecting multi-`produces` forks or escaping paths. Its injected read-only source predicate excludes existing directory targets (explicit `-o bin` without trailing slash and omitted `-o` defaulting to `outBase`) or uncertain/unsafe inspection; no-follow traversal must not inspect outside source (`BGB-D1`, `BGB-D2`).
  - **c3:** `planGoBuildBatches` groups eligible items (`len(BuildCaches) == 0`) by the full canonical `goBuildBatchKey`, enforces `go.mod` at `moduleRoot` and zero nested `go.mod` along `<pkg>` via an injected `hasGoMod` predicate, requires injected `isMainPackage` proof (every non-test `.go` package clause is `main` regardless of build tags/GOOS suffixes; at least one file; no-follow source access; unknown means per-program), excludes existing-directory/uncertain output targets via the injected output predicate, partitions case-insensitive `exeFromImportPath`-resolved `outBase` collisions (including `./cmd/tool` + `./cmd/tool/v2` and `./cmd/Tool` + `./cmd/tool/v2`) and duplicate `lockPath` collisions greedily in declaration order, keeps size-1 groups on the single-program unit kind, and preserves first-member declaration order (`BGB-D2`).
  - **c4:** `renderBatchGoBuildScript` produces the `shquote.Quote`-safe batched `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && ... go build ... -o "$_yolo_bo/" <pkgs...>` script, and `parseGoBuildFailurePackages` extracts `# <import-path>` headers from `go build` output cleanly (`BGB-D3`, `BGB-D6`).
  - **c5:** Table-driven unit tests in `internal/cli/gobuildbatch_test.go` pin every accepted form, every rejected shell/flag/env/package/output form — explicitly including `-n` / `--n` / `-n=true` / `-n=false` exclusion, `GOFLAGS`/`GOENV`/`GO111MODULE=off`/`GOOS=windows` rejection, `./cmd/tool/v2` → `tool` and `./cmd/tool/v1` → `v1` output naming, omitted `-o` defaulting to `outBase`, single-segment `./v2` rejection, `./cmd/tool` + `./cmd/tool/v2` (and `./cmd/Tool` + `./cmd/tool/v2`) collision partitioning in `planGoBuildBatches`, canonical key splits (env, flags, module root, pack, commit, platform, seal packs, node floor, `build_caches`), nested `go.mod` exclusion, `main` proof (ordinary main accepted; non-main archive helper with wrapper, build-tag/GOOS-dependent mixed clauses, no sources, symlinked sources, and parse/read failures excluded), existing-directory output exclusion (`-o bin` with wrapper `run` and omitted `-o` when `outBase` is a directory), script quoting, and `# <pkg>` attribution parsing.

- **Settled, do not re-open:** `BGB-D1`, `BGB-D2`, `BGB-D3` (script shape), and `BGB-D6` (`# <pkg>` parsing).
- **Tests first:** add failing tests in `internal/cli/gobuildbatch_test.go`, confirm red with `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -timeout 120s ./internal/cli -run 'TestParseGoBuildCommand|TestDefaultGoExecName|TestIsMainPackage|TestValidateBatchOutputTarget|TestPlanGoBuildBatches|TestRenderBatchGoBuildScript|TestParseGoBuildFailurePackages'`.
- **Verify:** `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -race -timeout 120s ./internal/cli -run 'TestParseGoBuildCommand|TestDefaultGoExecName|TestIsMainPackage|TestValidateBatchOutputTarget|TestPlanGoBuildBatches|TestRenderBatchGoBuildScript|TestParseGoBuildFailurePackages'`.
- **Fence:** `internal/cli/gobuildbatch.go` and `internal/cli/gobuildbatch_test.go` only; no production runner or pool edits.
- **Commit:** `feat(cli): add pure Go fork-build batch planner and command parser`.

### Task bgb2: Effectful batched build runner with multi-lock ordering and confined per-program admission

- **After:** bgb1
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `buildGoBatch` in `internal/cli/forkbuildbatch.go` acquires all member `b.lockPath()` `pidlock`s in strict ascending lexicographical order, emits wait callbacks on contention, and releases already-held locks in reverse order on any error, timeout, or `ctx` cancellation (`BGB-D5`).
  - **c2:** Under all held locks, `buildGoBatch` re-checks each member (`packTreeAfterLock` for pack-tree when `!force`, `resolveForkBuild` for plain source forks), releases satisfied members' locks early, skips the build jail when `0` members remain, delegates to single-program `buildForkUnderLock` when `1` member remains, and runs the batched build only when `2+` members remain (`BGB-D5`).
  - **c3:** For `2+` remaining members, `buildGoBatch` stages `fork-batch-<batchID>` (running the exact retained-workspace ownership, keeper-alive, runtime sidecar, `appleRequiredBuildAdmission`, `forkBuildRunReturned`, and `forkBuildWorkspaceReclaimable` checks), stages the source once (running the `hasGoMod` / `isMainPackage` / output-target guards on the staged source, including post-checkout plain forks, with clean per-program fallback under the held locks for excluded members and shrink-to-0/1 handling before jail boot), and executes ONE sealed build jail via `mode.runJail` / `forkBuildRunJail` using a synthetic non-pack-tree `forkBuild` (`BGB-D2`, `BGB-D3`).
  - **c4:** On `rc == 0` and proven reclaim, `buildGoBatch` reads each member's compiled executable via `openRegularNoFollow` (component-wise `O_NOFOLLOW` + `fstat` regular-file check), assembles each member's independent proto-entry (pack-tree layout with `copySourceTreeSkipping` + `writeBinaryNoFollow(programDir, resolvedOut_i, srcFile, 0o755)` + `EvalSymlinks` `run` check + `.local/bin/<bin>` symlink, or plain-fork `writeBinaryNoFollow(memberTree, produces_i[0], srcFile, 0o755)`), rejecting any symlink in an output parent or any symlink/directory/non-regular file at the destination **before writing**, runs `capture.ManifestForTree(memberTree, batchManifest.Home, b.Platform)` and existing admission validators (`packTreeAdmitProblem` / `missingProduces` + `linksIntoTheBuild`), commits via `store.AdmitEntryGuarded`, appends each member's `entrypoint.BuildReceipt` with its unchanged `b.recipe()`, and calls `recordPackTreeOutcome` per pack-tree member — never admitting `.local/lib/yolo-go-batch` (`BGB-D4`).
  - **c5:** Whole-batch failures (`forkBuildNotStarted`, Ctrl-C, timeout, unproven reclaim, non-zero `go build` exit) admit zero entries, never silently retry per-program, record per-member `BG-D13` failures for pack-tree programs, and attach `# <pkg>` per-member attribution; a `rc == 0` missing single executable or single-member assembly/admission error (including a symlinked output path) fails only that member while admitting valid siblings (`BGB-D6`).
  - **c6:** Event-driven unit tests in `internal/cli/forkbuildbatch_test.go` (fake `runJail`, barriers, zero sleeps) pin:
    - 1 jail invocation producing N independent capture entries + receipts (including a `./cmd/tool/v2` member whose batch output filename is `tool`) with exact `resolveForkBuild` hits afterward and no `.local/lib/yolo-go-batch` leakage;
    - pre-build source guards keep a non-main archive helper plus wrapper `run` and an existing output directory (`-o bin` without a trailing slash, plus omitted `-o` directory target) on the existing per-program path, preserve archive/directory placement and successful wrapper delivery, and leave compatible main siblings batchable;
    - a `-n` dry-run build with a checked-in executable `run` stays on the existing path and succeeds without requiring a newly emitted batch binary;
    - mixed build-tag/GOOS package clauses and uncertain source inspections exclude the affected member before the batched jail; post-checkout plain forks and staged pack trees enforce the same main/output guards under held locks;
    - direct `writeBinaryNoFollow` tests and assembly tests with adversarial copied trees (independent of planner exclusion) prove that:
      - a pack-tree source with a symlinked output parent (`bin -> <outsideDir>`, `-o bin/helper`, separate wrapper `run`) fails member admission and creates nothing under `<outsideDir>`;
      - a pack-tree source with a symlink at the output destination (`bin/helper -> <outsideFile>` holding sentinel bytes) fails member admission and leaves `<outsideFile>` byte-for-byte untouched while valid siblings still admit;
      - an existing directory at `resolvedOut` is refused before writing;
    - concurrent overlapping batches (`[a,b,c]` + `[b,c]`) serializing without deadlock and reusing winner entries;
    - partial lock failure releasing held locks;
    - shrink-to-1 and shrink-to-0 under lock;
    - non-zero `go build` exit admitting 0 entries with `# <pkg>` own-vs-sibling attribution;
    - `rc == 0` missing-binary isolation; and
    - plain-fork post-checkout missing-`go.mod`, non-main/uncertain-package, and invalid-output fallback.

- **Settled, do not re-open:** `BGB-D3`, `BGB-D4`, `BGB-D5`, and `BGB-D6`.
- **Tests first:** add failing tests in `internal/cli/forkbuildbatch_test.go`, confirm red before implementing `buildGoBatch`.
- **Verify:** `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -race -timeout 120s ./internal/cli -run 'TestBuildGoBatch|TestWriteBinaryNoFollow|TestParseGoBuild|TestDefaultGoExecName|TestIsMainPackage|TestPlanGoBuild'`.
- **Fence:** `internal/cli/forkbuildbatch.go`, `internal/cli/forkbuildbatch_test.go`, and minimal shared-helper exports/seams in [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go) only; do not edit `internal/macosuser/`, `internal/capture/`, or `internal/nofollow/`.
- **Commit:** `feat(cli): execute batched Go fork builds with confined per-program capture admission`.

### Task bgb3: Wire Go build batching into `buildPool` and `yolo pack build` with call-site tests

- **After:** bgb2
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `addForkKeys` in [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go) routes pending plain-fork and pack-tree builds through `planGoBuildBatches`; each batch (`len >= 2`) registers as one `poolItem` at its first member's declaration index, acquires 1 build slot from `pool.builds`, honors `awaitSettled` / `pool.refusing` / `ActInterrupt`, prints one immediate non-suppressible disclosure start line ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)) naming all members and the batched `go build` command, shares one build log in `buildReport`, and populates `answer(bin, delivery)` for every member in declaration order (preserving `freshAnswer` under `--update` and `report.noteRefused` deduplication) (`BGB-D7`).
  - **c2:** `packBuild` in [`internal/cli/packbuild.go`](../../internal/cli/packbuild.go) resolves each pack's pending buildable `via = "pack"` programs (after dev-override and prebuilt resolution) through `planGoBuildBatches` and `buildGoBatch`, printing one declaration-ordered result line per member to `out` (`built`, `up to date`, `skipped`, `failed`) while streaming build progress/output to `errw`, keeping existing exit codes (`0`/`1`/`2`) and prebuilt/no-build/platform-skip paths unchanged (`BGB-D7`).
  - **c3:** Call-site unit tests in [`internal/cli/buildpool_test.go`](../../internal/cli/buildpool_test.go) and [`internal/cli/packbuild_test.go`](../../internal/cli/packbuild_test.go) verify (and fail if the call site is removed):
    - multiple compatible Go `via = "pack"` programs (and compatible plain `via = "source"` Go forks) from one pack/module trigger **1** `go build` invocation while delivering all expected per-program capture store entries and receipts;
    - non-Go programs, custom build commands, non-main/uncertain packages, existing-directory output targets, `-n` dry-run builds, programs with incompatible flags/env/`build_caches`, and patched forks do **not** batch and continue through the per-program path;
    - a mixed pack batches its compatible Go programs while running its non-Go / incompatible programs individually in declaration order;
    - `Ctrl-C`, lock-wait progress notes, and compile-error attribution surface cleanly through `buildPool` and `yolo pack build`.
  - **c4:** Run `just format` and verify the targeted CLI test suite passes cleanly under [`tools/devgate/leakgate.go`](../../tools/devgate/leakgate.go), plus `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...` compiles cleanly on Linux (verifying macOS build parity; note that live macOS `seatbelt-self` wall-time re-measurement remains an operator Mac witness).

- **Settled, do not re-open:** `BGB-D7` and standing [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) / `PPX-D13` / `PF-D57` / [`BG-D10`](pack-buildable-programs.md#BG-D10) invariants.
- **Tests first:** add caller-level tests in [`internal/cli/buildpool_test.go`](../../internal/cli/buildpool_test.go) and [`internal/cli/packbuild_test.go`](../../internal/cli/packbuild_test.go) before wiring `addForkKeys` and `packBuild`.
- **Verify:**
  - `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -race -timeout 120s ./internal/cli -run 'TestBuildPool|TestPackBuild|TestBuildGoBatch|TestWriteBinaryNoFollow|TestParseGoBuild|TestDefaultGoExecName|TestIsMainPackage|TestPlanGoBuild|TestForkBuild'`
  - `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...`
  - `just build-dev-bundle` and verify from a throwaway workspace by absolute path (remembering nested-jail blindness caveats from [`AGENTS.md`](../../AGENTS.md#testing--workflow)).
- **Fence:** [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go), [`internal/cli/buildreport.go`](../../internal/cli/buildreport.go), [`internal/cli/packbuild.go`](../../internal/cli/packbuild.go), [`internal/cli/buildpool_test.go`](../../internal/cli/buildpool_test.go), [`internal/cli/packbuild_test.go`](../../internal/cli/packbuild_test.go). Do not update [`batched-go-fork-builds.md`](batched-go-fork-builds.md) `Built` rows inside the code commit unless landing closes the milestone; keep unrelated trunk failures untouched.
- **Commit:** `feat(cli): batch compatible Go builds in launch pool and yolo pack build`.

## Ships with

- Pure Go-build command parser, `cmd/go`-exact output-basename resolver, batch planner, and failure-package attribution (`bgb1`).
- Effectful multi-lock batched build runner with confined no-follow per-program capture admission (`bgb2`).
- `buildPool` and `yolo pack build` call-site wiring with caller-level regression tests (`bgb3`).
- Operator-visible single batched disclosure start line, shared build log, and single `preparation.build` / `build_jail` span in `host-perf.log` for multi-binary Go pack updates.

## Don't

- Don't special-case `"tillr"` or any pack/agent name in core.
- Don't add a manifest schema key, CLI flag, or quiet mode.
- Don't edit `internal/macosuser/`, `internal/capture/`, `internal/nofollow/`, or [`flake.nix`](../../flake.nix).
- Don't silently fall back to N per-program builds when a batched `go build` exits non-zero.
- Don't follow symlinks when reading batch outputs or writing compiled binaries into host-side per-program staging trees.
- Don't use `time.Sleep` or elapsed-time assertions in tests.
