---
title: "Batch Go fork-builds from the same pack/module into one go build invocation"
date: 2026-12-19
status: accepted
stage: DECIDED
next: "Build Tasks bgb1 through bgb3 in batched-go-fork-builds-plan.md"
tags: [startup-perf, fork-build, pack-build, go, macos-user]
summary: "Settled design for grouping compatible pending Go-module fork and pack-tree builds from the same pack, source tree, module root, and build environment/flags into a single `go build -o <outDir> <pkg1> <pkg2> ...` invocation while preserving per-program capture entries, deadlock-free lock ordering, error attribution, and live progress reporting."
vantage:
  status-chip: true
---

# Batch Go fork-builds from the same pack/module into one `go build` invocation

**Status:** 2026-12-19. Nothing built yet. Evidence rechecked against `8c6a86fa8`.

> **In short.** When a multi-binary Go pack updates, `yolo` currently spawns one sealed build jail and one `go build` per binary even when every binary compiles from the same Go module with identical flags — paying repeated module loading, shared-package compilation, and sandbox startup N times. Grouping compatible pending Go builds into one `go build -o <outDir>/ <pkg1> <pkg2> ...` pass inside one sealed build jail, then splitting and admitting each binary into its existing per-program capture store entry, turns N cold compiles into one compile and N links without changing manifest schemas, capture keys, or per-program isolation.

**Why it matters.** On macOS (`YOLO-JAIL-122 c2`/`c4`), `launch.fork_builds` took 213 s when a pack update (`tillr`, 13 Go binaries in one Go module) triggered 13 separate `go build` invocations (44–94 s each, 4 at a time across `SlotBuildJailsOn`). Every invocation re-staged the source tree, booted a separate sealed build act, and compiled the module's shared packages independently.

**The shape.** A pure Go-build command parser and batch planner (`internal/cli/gobuildbatch.go`) separated from an effectful batched runner (`buildGoBatch` in `internal/cli/forkbuildbatch.go`) that acquires member locks in strict ascending order, runs one sealed build jail through the existing `fork-build-jail` / `macosuser.RunForkBuildAct` seam, and admits each program into its own content-addressed `capture.Store` entry — wired into both `buildPool` ([`internal/cli/buildpool.go`](../../internal/cli/buildpool.go)) and `yolo pack build` ([`internal/cli/packbuild.go`](../../internal/cli/packbuild.go)).

**Cost.** One conservative shell-command parser for pure single-package `go build` lines, multi-lock acquisition in ascending lock-path order, and confined no-follow host-side per-program proto-entry assembly after the build jail exits. Zero manifest changes, zero CLI flags, zero capture-store migration, zero `fork-build-jail` protocol changes, and zero [`flake.nix`](../../flake.nix) or `internal/macosuser` changes.

**Start at [§3](#3-design-decisions)** — the seven settled designer decisions (`BGB-D1`–`BGB-D7`). Failure paths, concurrency, and observable acceptance sit in [§4](#4-failure-paths-concurrency-and-observability).

**Needs your ruling:** None. `BGB-D1`–`BGB-D7` are designer decisions grounded in the operator's saved request (`YOLO-JAIL-122 c2`/`c4`) and standing repository invariants ([`BG-D3`](pack-buildable-programs.md#BG-D3), [`BG-D4`](pack-buildable-programs.md#BG-D4), [`BG-D13`](pack-buildable-programs.md#BG-D13), [`FBD-D1`](fork-build-dedup-and-git-churn.md#FBD-D1), [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), [`PD-NF1`](../reference/program-delivery/rulings.md#PD-NF1)); the owner may overturn any of them.

**Reads with:** [`batched-go-fork-builds-plan.md`](batched-go-fork-builds-plan.md) (tree-grounded implementation hand-off), [`pack-buildable-programs.md`](pack-buildable-programs.md) (`via = "pack"` layout, placement script, and `yolo pack build`), [`fork-build-dedup-and-git-churn.md`](fork-build-dedup-and-git-churn.md) (content-keyed locks `FBD-D1` and progress hints), [`forked-programs-as-packs.md`](../reference/forked-programs-as-packs.md) (plain source forks and sealed build jails), [`patched-forks.md`](../reference/patched-forks.md) (why patched forks stay per-program), and [`roadmap.md`](../plans/roadmap.md) (`v0.23c`).

---

## 1. Problem, terms, and scope

### Defined terms

- **Pack-tree program:** a `[[program]]` contribution declared with `via = "pack"`, `from`, `build`, and `run`, represented as a `packload.Fork` with `IsPackTree() == true` ([`pack-buildable-programs.md`](pack-buildable-programs.md)).
- **Plain source fork:** a `[[program]]` contribution declared with `via = "source"`, `fork_of`, `source`, `build`, and `produces` without `patches` or `patch_branch` ([`forked-programs-as-packs.md`](../reference/forked-programs-as-packs.md)).
- **Go build batch** *(coined here)*: a group of two or more pending pack-tree programs or plain source forks sharing one pack, source tree, revision, Go module root, platform, seal inputs, build environment, and `go build` flags, compiled by one `go build -o <outDir>/ <pkg1> <pkg2> ...` invocation and split into independent per-program capture entries.
- **Output basename (`outBase`)** *(coined here)*: the exact executable filename `cmd/go` writes inside `<outDir>/` for a module-relative subpackage `<pkg>`, following `cmd/go`'s module-aware `exeFromImportPath` / `isVersionElement` rule: for `clean := path.Clean(pkg)`, when `path.Base(clean)` is a Go major-version element (`v2`, `v3`, `v10`, …; not `v0`, `v1`, or zero-padded `v02`) and `clean` has at least two segments, `cmd/go` strips the terminal version segment and emits `path.Base(path.Dir(clean))` (for example `./cmd/tool/v2` yields `tool`); otherwise it emits `path.Base(clean)` (for example `./cmd/tillr-item` yields `tillr-item` and `./cmd/tool/v1` yields `v1`). Single-segment version elements such as `./v2` depend on the module path in `go.mod` and stay on the per-program path.

### Why multi-binary Go packs are slow today

Inspection of trunk (`8c6a86fa8`) shows every pending build executes as an isolated one-program act:

1. **Launch pool (`addForkKeys` in [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go#L924-L1026)):** for each `packload.ForkPin` in `req.Pins` that misses `resolveForkBuild` ([`internal/cli/capturematerialize.go`](../../internal/cli/capturematerialize.go#L572-L621)), `addForkKeys` appends an independent `poolItem` running `buildPlainForkForLaunch` ([`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L1483-L1617)) → `buildFork` ([`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L883-L1400)). Each item takes one build slot (`SlotBuildJailsOn` in [`internal/cli/run/buildslot.go`](../../internal/cli/run/buildslot.go#L53-L62), at most 4 on container/macos-user and 1 on Apple Container), stages a copy of the source tree, boots a sealed build jail (`fork-build-jail` or `macosuser.RunForkBuildAct`), runs `go build` for one binary, captures and trims the home tree, and admits one entry.
2. **Explicit pack builds (`packBuild` in [`internal/cli/packbuild.go`](../../internal/cli/packbuild.go#L124-L213)):** iterates each selected pack's `via = "pack"` programs in a serial loop calling `packBuildOne` ([`internal/cli/packbuild.go`](../../internal/cli/packbuild.go#L253-L372)) → `buildFork`, repeating the same full build-jail + `go build` cycle N times serially.
3. **No pack-name or language hardcoding exists in `packdecl`:** `Contribution.Build` ([`internal/packdecl/contributes.go`](../../internal/packdecl/contributes.go#L98-L102)) is a single shell command line. Multi-binary Go packs like `tillr` declare N separate `[[program]]` contributions sharing `from` (or `source`) with per-binary `build = "go build ... -o <target> ./cmd/<name>"` lines.

### Non-goals and settled boundaries

- **No pack-name special-casing.** Core never checks for `"tillr"` or any pack/tool name; eligibility is purely structural over `packload.Fork` and `Contribution.Build`.
- **No manifest schema or CLI flag additions.** Existing `pack.toml` declarations batch automatically when safe, with no opt-in key and no new user flag.
- **No change to capture store keys, receipt schema, or delivery.** Every batched program produces its own content-addressed `capture.Store` entry under its existing `forkBuild.recipe()`, `buildSource()`, `Commit`, and `Platform`, with its own `entrypoint.BuildReceipt`.
- **No batching of patched forks or patched extensions.** Patched forks (`f.Patched()`) and patched trees (`f.IsTree()`) run asynchronous upstream checks, candidate walks, patch replays, and per-fork good-build ratchets (`advancePatchedFork` / `deliverTree`); their target commits are not statically known at pool setup, so they stay on the existing per-program path.
- **No batching of non-Go, custom, or incompatible commands.** Any command the strict Go-build parser cannot prove safe stays on the existing per-program path without warning or failure.

---

## 2. What exists today and what we reuse

| Existing component | Exact location | Reused for |
| :--- | :--- | :--- |
| Content-keyed build locks (`FBD-D1`) | [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L463-L474) (`contentBuildID`, `lockPath`) | Per-member lock identity acquired in strict ascending order across a batch. |
| Sealed build jail runner & child process | [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L1887-L1940) (`forkBuildJailArgv`, `forkBuildRunJail`), [`internal/cli/forkbuildchild.go`](../../internal/cli/forkbuildchild.go#L523-L607) (`runForkBuildJail`), [`internal/cli/buildreport.go`](../../internal/cli/buildreport.go#L659-L671) (`childJail`) | Running the single batched `go build` line with zero wire-protocol or `internal/macosuser` changes. |
| Retained workspace & reclaim safety | [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L91-L217), [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L941-L1080), [`internal/cli/preparationapple.go`](../../internal/cli/preparationapple.go#L73-L91) (`appleRequiredBuildAdmission`) | Ownership lock, keeper-alive check, runtime sidecar, `forkBuildRunReturned`, and `forkBuildWorkspaceReclaimable` for `fork-batch-<id>`. |
| Host-side pack-tree staging & admission | [`internal/cli/packtreebuild.go`](../../internal/cli/packtreebuild.go#L83-L131) (`stagePackTreeSource`), [`internal/cli/packtreebuild.go`](../../internal/cli/packtreebuild.go#L219-L364) (`packTreeAdmitProblem`, `admitPackTreeCopy` pattern), [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L1810-L1879) (`copySourceTreeSkipping`) | Digest-verified no-follow source staging once per batch and host-side per-program proto-entry assembly + validation. |
| Full-scan manifest & guarded CAS admission | [`internal/capture/manifest.go`](../../internal/capture/manifest.go#L203-L226) (`ReceiptsPath`, `WriteManifest`), [`internal/capture/manifest.go`](../../internal/capture/manifest.go#L324-L360) (`ManifestForTree`), [`internal/capture/store.go`](../../internal/capture/store.go#L246-L325) (`Stage`, `AdmitEntryGuarded`) | Rebuilding per-member `RefScanFull` manifests and atomically committing each member's store entry. |
| Build receipt & pack-tree backoff (`BG-D13`) | [`internal/entrypoint/capturereceipt.go`](../../internal/entrypoint/capturereceipt.go#L219-L239) (`AppendReceiptLine`), [`internal/cli/packtreebuild.go`](../../internal/cli/packtreebuild.go#L479-L586) (`recordPackTreeOutcome`, `packTreeAfterLock`) | Per-member build receipts and 5-minute failed-build waiter coalescing. |
| Launch pool, live progress & refusal dedup | [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go#L58-L1026), [`internal/cli/buildreport.go`](../../internal/cli/buildreport.go#L196-L582), [`internal/cli/buildcauses.go`](../../internal/cli/buildcauses.go#L63-L85) (`noteRefused`, `refusedSeal`) | Declaration-order scheduling, single build-slot occupancy, Ctrl-C cancellation, immediate disclosures, shared build logging, and refusal deduplication. |

---

## 3. Design decisions

All seven decisions below (`BGB-D1`–`BGB-D7`) are **designer's decisions** grounded in the operator's saved request (`YOLO-JAIL-122 c2`/`c4`) and standing repository invariants, reversible by the owner.

### 3.1 Scope and conservative Go-build command recognition (`BGB-D1`)

Batching applies to pending non-prebuilt **pack-tree programs** (`via = "pack"`, non-empty `build`) in both jail launches (`addForkKeys`) and `yolo pack build` (`packBuild`), and pending **plain source forks** (`via = "source"`, `!f.Patched()`, `!f.IsTree()`) in jail launches. Patched forks, patched trees, prebuilts, no-build pack-tree copies, `req.FreshUpdate && !f.IsPackTree()`, singletons (group size 1), and programs declaring per-program `build_caches` (`len(f.BuildCaches) > 0`, because `forkKeyedCacheScope` in [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go#L2111-L2120) keys on `f.Bin`) stay on the existing per-program path.

A pure parser (`parseGoBuildCommand(build string) (goBuildSpec, bool)`) decides whether a program's `build` line is a safe single-package `go build` command. It fails closed (`ok == false`, keeping the program on the per-program path) on anything outside this grammar:

1. **Strict shell tokenization.** Support POSIX single quotes, double quotes, and backslash escapes outside single quotes. Reject any unquoted shell control/expansion/redirection/glob character: `;`, `|`, `||`, `&` (single), `>`, `<`, `` ` ``, `$(`, `\n`, `\r`, `#`, `*`, `?`, `[`, `]`, `~` (except leading `~/` inside `-o` for plain source forks), and `$` (except leading `$HOME/` or `${HOME}/` inside `-o` for plain source forks). Reject backticks and `$(` inside double quotes too.
2. **Optional module-directory step (at most one).** Allow either one leading `cd <relDir> &&` before the command OR Go's `-C <relDir>` / `-C=<relDir>` as the first flag after `build`, never both. Reject any other `&&` anywhere in the command. `<relDir>` must be a non-empty relative path with no flags (`-`), no leading `/`, and `path.Clean(relDir)` must not start with `..`. When absent, `moduleRoot` is `"."`.
3. **Optional leading environment assignments.** Zero or more `KEY=VALUE` tokens (`^[A-Za-z_][A-Za-z0-9_]*=.*$`) immediately preceding `go`. Reject duplicate keys and reject `HOME=...` (alters capture home semantics), `GOFLAGS=...` / `GOENV=...` (can smuggle disallowed flags such as `-n`, `-o`, `-overlay`, `-toolexec`, or `-buildmode` past the allowlist), `GO111MODULE=off` (disables module-aware `exeFromImportPath` naming and `go.mod` semantics), and `GOOS=windows` (appends `.exe` to directory-output filenames). Normalize into a sorted key/value list.
4. **Command verb.** Next two tokens must be literally `"go"` and `"build"`.
5. **Explicit safe-flag allowlist.** Normalize `--flag` to `-flag` and split `-flag=val` canonically.
   - **Output flag (per-member):** at most one `-o <path>` / `-o=<path>`; reject empty values and trailing `/`. When omitted, `-o` defaults to `outBase` (`defaultGoExecName(clean)`, matching `cmd/go`'s `DefaultExecName()`) in `moduleRoot`.
   - **Allowed batch-shared boolean flags:** `-a`, `-race`, `-msan`, `-asan`, `-cover`, `-v`, `-work`, `-x`, `-linkshared`, `-trimpath`, `-buildvcs` (accepting `-buildvcs`, `-buildvcs=true`, `-buildvcs=false`, `-buildvcs=auto`; other allowed boolean flags accept bare `-flag` and `-flag=true`/`-flag=false` normalized canonically).
   - **Allowed batch-shared value flags:** `-p`, `-asmflags`, `-buildmode` (ONLY when value is `default`, `exe`, or `pie`; reject `c-archive`, `c-shared`, `shared`, `plugin`, `archive`, or any other mode), `-compiler`, `-gccgoflags`, `-gcflags`, `-installsuffix`, `-ldflags`, `-mod`, `-modfile`, `-pkgdir`, `-tags`, `-covermode`, `-coverpkg`, `-pgo`.
   - **Explicitly rejected flags:** **`-n`** (all forms: `-n`, `--n`, `-n=true`, `-n=false`, because dry-run prints commands without emitting executables and cannot preserve a single pack-tree dry run where `src` already holds a valid `run`), `-i`, `-json`, `-toolexec`, `-overlay`, and **every unknown flag** starting with `-` (fail closed so unknown value-taking or multi-package-unsafe flags never batch).
   - Optional `--` ends flag parsing.
6. **Single concrete subpackage argument and exact `cmd/go` output naming (`defaultGoExecName`).** Require **exactly one** positional argument `<pkg>`. Reject zero args (implicit `.`), multiple args, `.go` file lists (`strings.HasSuffix(pkg, ".go")`), wildcards (`strings.Contains(pkg, "...")`), absolute paths, `"."`, or anything cleaning to `"."` or starting with `".."`. Require `strings.HasPrefix(pkg, "./")` so `clean := path.Clean(pkg)` is a concrete module-relative subpackage, and compute `outBase, ok := defaultGoExecName(clean)` following `cmd/go`'s module-aware `exeFromImportPath` / `isVersionElement` rule (`cmd/go/internal/load/pkg.go`):
   - Define `isGoVersionElement(s)` identically to `cmd/go`'s `isVersionElement`: `v2`, `v3`, `v10`, … (starts with `'v'`, length ≥ 2, all following bytes ASCII digits, first digit not `'0'`, and not `"v1"`).
   - If `isGoVersionElement(path.Base(clean))` is true:
     - When `!strings.Contains(clean, "/")` (a single-segment version package such as `./v2` or `./v10`), **reject** (`ok == false`, keep on the per-program path) because `cmd/go` derives the binary filename from the module path declared in `go.mod`.
     - When `strings.Contains(clean, "/")` (two or more segments, such as `./cmd/tool/v2` or `./cmd/v2`), `outBase = path.Base(path.Dir(clean))` (`"tool"` or `"cmd"`), matching `cmd/go`'s single-step strip of the terminal major-version element.
   - Otherwise (`!isGoVersionElement(path.Base(clean))`, including `./cmd/tillr-item`, `./cmd/tool/v0`, `./cmd/tool/v1`, `./cmd/tool/v02`), `outBase = path.Base(clean)`.
7. **Output-target match (`validateBatchOutputTarget`).**
   - **Pack-tree (`via = "pack"`):** `-o` must be a clean relative path (no leading `/`, no `$HOME`/`~`) such that `resolvedOut := path.Clean(path.Join(moduleRoot, outPath))` stays lexically inside the source tree (`resolvedOut != "."` and `!strings.HasPrefix(resolvedOut, "..")`). (When `resolvedOut == path.Clean(f.ProgramRun())`, the binary is `run` itself; when `resolvedOut` is another relative file path inside `from` that passes the non-directory source check in [§3.2](#32-batch-grouping-key-gomod-boundary-verification-and-collision-partitioning-bgb-d2) — for example a helper binary invoked by a wrapper `run` — placing the binary at `resolvedOut` produces the exact tree a single build would, subject to the host-side no-follow confinement check in [§3.4](#34-per-program-output-assembly-confined-no-follow-writes-and-atomic-admission-bgb-d4) before any byte is written.)
   - **Plain source fork (`via = "source"`):** `len(f.Produces) == 1`, and `-o` must resolve (via `$HOME/<rel>`, `${HOME}/<rel>`, or `~/<rel>`) to the exact cleaned `f.Produces[0]` path. Multi-artifact forks or builds writing elsewhere stay on the per-program path.

The parser proves command shape only; a concrete `./<pkg>` is not proof of an executable. Before forming a batch, the source checks in [§3.2](#32-batch-grouping-key-gomod-boundary-verification-and-collision-partitioning-bgb-d2) must establish `package main` and a file output target. Otherwise, the member stays on the existing path without a new failure: `go build -o <file> ./internal/lib` can legitimately emit an archive consumed by a wrapper `run`, while directory-output mode skips non-`main` packages.

**Rejected alternatives:**

- *Allowing `.` (root main package) or single-segment major-version packages (`./v2`) in a batch.* In Go, `go build -o <dir>/ .` and `go build -o <dir>/ ./v2` derive the binary filename from the module path in `go.mod`, adding `go.mod` module-path parsing and edge cases. Implementing `exeFromImportPath` directly for all multi-segment `./<parent>/vN` packages while keeping `.` and `./vN` on the per-program path is exact, zero-I/O, and covers every multi-binary Go layout (`./cmd/a`, `./cmd/tool/v2`, …).
- *Allowing `-n` (dry-run) in a batch.* Because the batch runner splits compiled executables out of `$_yolo_bo/`, a `-n` dry run emits zero binaries and would turn a pack-tree dry run (which can succeed single-program when `src` already holds `run`) into a hard failure. Keeping `-n` on the per-program path preserves exact single-program semantics.
- *Parsing arbitrary shell pipelines or multi-command scripts (`go generate && go build`).* Unsafe: side effects, extra generated files, or per-binary scripts cannot be proven equivalent under a single `go build`.

### 3.2 Batch grouping key, `go.mod` boundary verification, and collision partitioning (`BGB-D2`)

Batch planning always runs **after** dev-override (`config.ProgramOverride`, `BG-D19`) and prebuilt (`BG-D18`) resolution (`req.Pins` in `addForkKeys`; `run.ResolvePackTreeProgram` in [`internal/cli/run/programoverrides.go`](../../internal/cli/run/programoverrides.go#L95-L119) for `packBuild`). A pure planner (`planGoBuildBatches`) groups eligible pending items by an exact canonical `goBuildBatchKey`:

| Field | Value | Why it must match |
| :--- | :--- | :--- |
| Build kind | `"pack-tree"` or `"plain-source"` | Distinct source staging and capture layouts. |
| Pack name | `f.Pack` | Scopes batching to one pack and preserves pack disclosure ownership. |
| Source identity | `f.BuildSource()` (pack-tree, encoding `pack:<pack>/<from>` or dev checkout `pack:<pack>/<checkout>`) or `packsrc.BuildSource(f.Source)` (plain fork, ref-stripped per [`FBD-D1`](fork-build-dedup-and-git-churn.md#FBD-D1)) | Guarantees identical source tree and keeps distinct dev checkouts separate while allowing binaries sharing one dev checkout to batch. |
| Revision | `b.Commit` | Exact tree digest or pinned git commit SHA. |
| Target platform & runtime | `b.Platform`, `rt` | Prevents mixing container Linux and macOS Darwin builds. |
| Seal inputs | Canonical `sealPacks(f)`, `f.NodeFloor` | Guarantees identical narrowed pack selection and Node floor inside the sealed build jail. |
| Module root | `spec.ModuleRoot` (`"."` or cleaned subdir) | `go build` runs from one Go module directory. |
| Leading env | Canonical sorted `KEY=VALUE` pairs | Identical `CGO_ENABLED`, `GOOS`, `GOARCH`, `CC`, `CGO_CFLAGS`, etc. |
| Go build flags | Canonicalized flags excluding `-o` and `-C` (preserving order for repeatable flags like `-ldflags`, `-gcflags`, `-asmflags`) | Identical compile/link behavior across all packages. |

Four source and collision guards gate final batch formation (read-only predicates injected into the pure planner):

1. **Go module boundary verification (`hasGoMod`).** A batch is valid only when `<src>/<moduleRoot>/go.mod` exists as a regular non-symlink file AND no directory along `<moduleRoot>/<seg1>`, …, `<moduleRoot>/<pkg>` contains a nested `go.mod` file (which would place that package in a separate Go module that `go build` from `<moduleRoot>` cannot batch).
   - For **pack-tree programs**, `f.SourceDir()` is already staged on disk at planning time, so the planner checks `hasGoMod` immediately and excludes any failing member before creating the batch.
   - For **plain source forks**, the git checkout does not exist on disk until after locks are acquired; `buildGoBatch` runs the exact same `hasGoMod` check on the checked-out `<batchStaging>/src` before launching the build jail, dissolving cleanly to per-program builds (under the already-held locks) for any excluded member or if fewer than two eligible members remain.
2. **Conservative main-package proof (`isMainPackage`).** Inspect package clauses of all non-test `.go` files directly in the package directory using `go/parser` in `PackageClauseOnly` mode. Require at least one such file, and require every inspected file to declare `package main`, regardless of build tags or GOOS/GOARCH filename suffixes. Read files and traverse package parents without following symlinks; unreadable, non-regular, symlinked, missing, or unparsable sources, or any non-`main` clause, make the member uncertain and keep it on the per-program path. Do not infer `main` from a `cmd/` directory name. This deliberately rejects mixed-package trees even when the effective build settings would select only `main`; any subset selected by the shared flags/environment must still contain only `main` declarations. An empty effective selection remains the Go compiler's error, just as on the existing path. This check runs before grouping pack-tree programs and after checkout, before jail boot, for plain forks, with the same clean dissolution under held locks as `hasGoMod`.
3. **File output target, not an existing directory (`validateBatchOutputTarget`).** For pack-tree members, inspect the effective target `<src>/<moduleRoot>/<outPath>`, including the default `outBase` when `-o` is omitted. If it already names a directory, exclude the member before batching: Go interprets `-o bin` as directory output when `bin` exists even without a trailing slash, placing the executable at `bin/<outBase>`. Leave that behavior to the existing path rather than trying to write over `bin`. Inspect parents and destination without following symlinks; an uncertain or unsafe inspection also excludes the member. Absence is valid for a new file target. Recheck these source guards against the digest-verified staged pack tree before running the batch so planning-time observations cannot authorize a changed tree. Plain forks already require an exact home-relative single `produces` file target; retain the no-follow destination checks during assembly.
4. **Case-insensitive `outBase` and lock-path uniqueness.** Within a batch, every member must have a unique `strings.ToLower(spec.OutBase)` — where `spec.OutBase` is the `exeFromImportPath`-resolved filename from [`BGB-D1`](#BGB-D1) — and a unique `b.lockPath()` (preventing self-deadlock). This prevents both case-insensitive macOS APFS overwrites (`./cmd/Foo` vs `./cmd/foo`) and major-version basename collisions (`./cmd/tool` vs `./cmd/tool/v2`, or `./cmd/Tool` vs `./cmd/tool/v2`, which both emit `tool` under `-o <dir>/`). Colliding members are partitioned greedily in declaration order into subsequent sub-batches; any sub-batch of size 1 runs on the existing per-program path.

Every output unit from `planGoBuildBatches` is ordered by its first member's declaration index, preserving declaration-order slot fairness (`fifoSem`) and output ordering (`PPX-D13`).

### 3.3 Single batched `go build` inside the existing sealed build jail (`BGB-D3`)

Each batch of `N >= 2` members stages **one** build workspace `fork-batch-<batchID>` (where `<batchID>` is the 16-hex SHA-256 prefix over the canonical batch key plus sorted member build IDs) and runs **one** sealed build jail through the existing `fork-build-jail` child (`childJail` / `forkBuildRunJail`) and `macosuser.RunForkBuildAct` path:

- **Synthetic non-pack-tree batch `forkBuild`.** `buildGoBatch` passes a synthetic `forkBuild` carrying the shared `Pack`, `Base`, `PackBases`, `NodeFloor`, `Platform`, deterministic `batchID`, and `Build = renderBatchGoBuildScript(...)` with pack-tree status cleared (`IsPackTree() == false`, `IsTree() == false`). Clearing `IsPackTree()` ensures `buildLineFor` does **not** wrap the batched command in `packTreePlacementScript`, so both container `forkBuildJailArgv` and `macosuser.ForkBuildScript` execute `cd <src> && <batchScript>` directly.
- **Batched build script (`renderBatchGoBuildScript`).** Built using `shquote.Quote` (never raw string interpolation):
  ```sh
  _yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && cd <moduleRoot> && <envAssignments> go build <canonicalFlags> -o "$_yolo_bo/" <pkg1> <pkg2> ... <pkgN>
  ```
  (Omitting `cd <moduleRoot> && ` when `moduleRoot == "."` because both `forkBuildJailArgv` and `macosuser.ForkBuildScript` already `cd` into `<src>`.)
- **Why `"$HOME/.local/lib/yolo-go-batch"`:** `$HOME/.local/lib` is already an unconditionally captured home surface in `capture-run` on both container jails and `macos-user` Seatbelt builds, and trailing `/` on `-o "$_yolo_bo/"` forces `cmd/go` directory-output mode unambiguously. Crucially, `buildGoBatch` **never** admits `<batchStaging>` directly into `capture.Store`: it only reads `<batchStaging>/out/capture-manifest.json` (for `Home`, `Surfaces`, `Excluded`) and the compiled binaries under `<batchStaging>/out/tree/.local/lib/yolo-go-batch/`, then assembles each member's clean proto-entry on the host ([§3.4](#34-per-program-output-assembly-confined-no-follow-writes-and-atomic-admission-bgb-d4)), so `.local/lib/yolo-go-batch` never appears in any admitted pack-tree or plain-source capture entry. Neither `fork-build-jail`, `capture-run`, `internal/macosuser`, nor [`flake.nix`](../../flake.nix) requires any change.
- **Lifecycle parity.** `buildGoBatch` runs the exact same retained-workspace ownership check, keeper-alive probe, runtime sidecar verification, `appleRequiredBuildAdmission`, `forkBuildRunReturned` witness check, and `forkBuildWorkspaceReclaimable` gate on `fork-batch-<batchID>` that `buildForkUnderLock` runs on `fork-<id>`.

### 3.4 Per-program output assembly, confined no-follow writes, and atomic admission (`BGB-D4`)

Once the single build jail exits `0`, its `forkBuildRunReturned` witness is verified, and `forkBuildWorkspaceReclaimable` proves the jail is gone, the host assembles and admits an independent `capture.Store` entry for each remaining member `i` in declaration order (inside a temporary per-member staging directory `store.Stage("fork-" + b_i.id())`, cleaned up on return):

1. **Locate and open compiled executable without following symlinks (`openRegularNoFollow`):** walk component-by-component from `<batchStaging>/out/tree` down `.local/lib/yolo-go-batch/<outBase_i>` opening every directory with `unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC` and the final file with `unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC`, and verify via `unix.Fstat` that it is a regular file (`S_IFREG`). Reject any missing file, symlink, directory, or special file before reading bytes.
2. **Assemble per-member tree with confined no-follow output writes (`writeBinaryNoFollow`):**
   - **Why a no-follow destination write is required:** `copySourceTreeSkipping` preserves symlinks in the source tree as symlinks without following them during the copy. If the host then used `os.MkdirAll` and `os.OpenFile` on `<programDir>/<resolvedOut_i>`, a symlink planted in an output parent (e.g., `bin -> /outside/dir`) or at the destination itself (e.g., `bin/helper -> /outside/file`) would redirect the host write outside the staging tree — and the later `EvalSymlinks` check on `run` would neither prevent the write nor catch a helper binary (`resolvedOut_i != run_i`).
   - **`writeBinaryNoFollow(rootDir, relSlash, srcFile, 0o755)`:** validates `rel := filepath.FromSlash(path.Clean(relSlash))` is local (`filepath.IsLocal(rel)`, `rel != "."`), opens `rootDir` as a directory descriptor (`unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC`), and walks every component strictly without following symlinks:
     - For each parent component `comp`: calls `unix.Fstatat(dirfd, comp, &st, unix.AT_SYMLINK_NOFOLLOW)`. If `ENOENT`, creates the directory via `unix.Mkdirat(dirfd, comp, 0o755)`. If it exists and is a symlink (`S_IFLNK`) or non-directory (`!S_IFDIR`), **refuses immediately before creating or writing anything**. Opens `comp` with `unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC`, closes the prior descriptor, and advances.
     - For the final component `leaf`: calls `unix.Fstatat(dirfd, leaf, &st, unix.AT_SYMLINK_NOFOLLOW)`. If it exists and is a symlink (`S_IFLNK`), directory (`S_IFDIR`), or any non-regular file, **refuses immediately before writing anything**. If it exists as a regular file (`S_IFREG`, such as a stale binary copied from `src`), unlinks it via `unix.Unlinkat(dirfd, leaf, 0)`. Opens a fresh inode via `unix.Openat(dirfd, leaf, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o755)`, copies bytes from `srcFile`, sets mode `0o755` via `unix.Fchmod` (bypassing umask), and closes.
   - **Pack-tree (`via = "pack"`):** copy the already-digest-verified `<batchStaging>/src` into `programDir = <memberTree>/.local/lib/yolo-programs/<bin_i>/` via `copySourceTreeSkipping` (preserving the `internal/nofollow` boundary — never following symlinks and never re-reading outside the staged workspace), place the compiled executable via `writeBinaryNoFollow(programDir, resolvedOut_i, srcFile, 0o755)`, verify `<run_i>` resolves inside `programDir` to a regular file and ensure exec bit (`0o111`) using the same `EvalSymlinks` confinement check as `admitPackTreeCopy`, and create `<memberTree>/.local/bin/<bin_i>` symlink pointing to `packdecl.PackTreeLinkTarget(bin_i, run_i)` ([`internal/packdecl/packtree.go`](../../internal/packdecl/packtree.go#L253-L255)).
   - **Plain source fork (`via = "source"`):** place the compiled executable via `writeBinaryNoFollow(memberTree, produces_i[0], srcFile, 0o755)`.
3. **Manifest, admission check, and atomic commit:**
   - Build `<memberManifest>` via `capture.ManifestForTree(memberTree, batchManifest.Home, b_i.Platform)` (which performs `RefScanFull` content-reference scanning against the build jail's exact `Home` so relocation fidelity matches a single-program build), carry over `batchManifest.Surfaces` / `Excluded`, and write `<memberOut>/capture-manifest.json`.
   - Run the exact existing admission validator: `packTreeAdmitProblem(memberManifest, b_i.Fork, batchWorkspace)` for pack-tree programs, or `missingProduces(memberManifest, b_i.Fork.Produces)` + `linksIntoTheBuild(memberManifest, batchWorkspace)` for plain source forks, where `batchWorkspace = forkBuildWorkspace(mode.runtime, batchID)`.
   - Admit atomically via `store.AdmitEntryGuarded(memberOut, mode.admitGuard)` (acquiring `entry-<key>.lock`, freezing read-only, renaming to `entries/<key>`, writing `.yolo-capture-complete` last).
   - Append member `i`'s own `entrypoint.BuildReceipt` via `entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), receipt.Line())`, carrying member `i`'s exact existing `Bin`, `b_i.buildSource()`, `b_i.Commit`, `b_i.recipe()`, `Platform`, and the batch's `toolchain` string.
   - For pack-tree members, call `recordPackTreeOutcome(b_i, memberMode, nil)` while holding member `i`'s lock.

Because every admitted entry has the identical layout, manifest shape, content-address key, and receipt fields as a single-program build, existing entries in `captures/` remain valid with zero migration, and any future single-program lookup hits immediately.

### 3.5 Deadlock-free multi-lock ordering and post-lock hit coalescing (`BGB-D5`)

Every batched member keeps its existing content-keyed lock file (`b_i.lockPath()`, [`FBD-D1`](fork-build-dedup-and-git-churn.md#FBD-D1)) so concurrent launches, `yolo pack build`, and `yolo capture <bin>` serialize accurately against one another:

1. **Strict ascending lock acquisition.** Sort the batch's members by `b_i.lockPath()` ascending (already guaranteed distinct by [`BGB-D2`](#BGB-D2)) and acquire each `pidlock` in that total order using `mode.lock` (`Wait: true`, `Bound: forkBuildWaitBound` = `20m`, `Cancel: ctx.Done()`). On contention, invoke the wait callback reporting `waiting for pid <pid>'s build of <bin>, at most 20m` to the pool panel / `errw`.
2. **Rollback on partial acquisition failure.** If acquiring lock `k` returns `ErrHeld`, `ErrTimedOut`, cancellation, or an I/O error, immediately release locks `0..k-1` in reverse order and return that failure for the unacquired/remaining members without running a build.
3. **Per-member post-lock hit & `BG-D13` re-check.** Once all locks are held, re-check every member `i` (unless `mode.force` is set):
   - Pack-tree members run `packTreeAfterLock(b_i, store, waited_i, waitStart_i)` (returning either the winner's newly admitted entry OR the winner's recorded `<lock>.failed` error within the 5-minute backoff window per [`BG-D13`](pack-buildable-programs.md#BG-D13)).
   - Plain source forks run `resolveForkBuild`.
   - Any member satisfied under the lock is recorded immediately (reused hit or `BG-D13` failure), removed from the remaining build list, and its lock is released early.
4. **Dynamic shrink after lock re-check:**
   - **0 remaining:** skip staging and build jail completely; report all members reused (or their `BG-D13` errors).
   - **1 remaining:** run that single remaining member through the existing single-program `buildForkUnderLock` under its already-held lock (preserving exact single-program script and behavior).
   - **2+ remaining:** run the batched `go build` for the remaining subset only.

Because every single-program build holds at most 1 lock and every batched build acquires locks in strict ascending `lockPath` order, circular lock wait across any mix of concurrent `yolo` launches, `yolo pack build`, and `yolo capture` processes is impossible.

### 3.6 Failure atomicity and per-member error attribution (`BGB-D6`)

- **Whole-batch failures admit nothing and do not silently retry per-program.** When the build jail fails to start (`forkBuildNotStarted`), is interrupted by Ctrl-C (`ctx.Err() != nil`), exceeds `forkBuildWaitBound` (`20m`), fails `forkBuildWorkspaceReclaimable` (`forkBuildRetained`), or exits non-zero from `go build`, **zero** capture entries are admitted. No silent per-program fallback runs: retrying N separate builds after a compile error would multiply failure wall-clock time by N and violate [`BG-D13`](pack-buildable-programs.md#BG-D13) and the no-silent-fallback rule.
- **Per-package stderr attribution (`parseGoBuildFailurePackages`).** On a non-zero `go build` exit, parse `# <import-path>` headers from the captured build log/tail (pure helper). Match each member's `./<subpath>` suffix against the reported package headers so every member's failure message and `ForkDelivery.Reason` states:
  - if its own package appears in the failing headers: that `<bin>` (`<pkg>`) failed to compile in the batched Go build;
  - if only sibling package(s) appear in the failing headers: that `<bin>` was not stored because sibling package(s) `<pkgs>` failed in the same batched Go build;
  - if a shared/internal package or module-level error failed (no specific member `cmd/` matched): that the batched Go build for `<pack>` failed;
  - in all cases, naming the shared build log path, the retry command (`yolo pack build <pack>` or `yolo capture <bin>`), and `PrebuiltOptInClause(platform)` ([`internal/packload/packtree.go`](../../internal/packload/packtree.go#L92-L95)).
- **Independent post-build admission isolation.** If `go build` exits `0` yet one member's expected `<outBase_i>` is absent (despite the pre-build main-package proof, indicating an unexpected output mismatch), fails `writeBinaryNoFollow` (for example a symlinked output parent or destination in `src`), or fails `packTreeAdmitProblem` / `missingProduces` / `linksIntoTheBuild`, all other valid members are still admitted atomically into their own store entries and only the failing member reports its specific assembly/admission error without touching any outside path.
- **Pack-tree failure recording.** `recordPackTreeOutcome` runs per pack-tree member under lock on both success and failure so concurrent waiting launches see the recorded outcome ([`BG-D13`](pack-buildable-programs.md#BG-D13)).
- **One cause, once ([`internal/cli/buildcauses.go`](../../internal/cli/buildcauses.go)).** When a batch hits `forkBuildNotStarted` with `ns.configRefused`, `report.noteRefused` records the refusal once so later unrelated pool items do not repeat it.

**Rejected alternatives:**

- *Automatically retrying each member individually when a batched `go build` exits non-zero.* Turns a fast compile failure in a 13-binary pack into 13 separate 44–94 s builds (~213 s wasted) before refusing the launch anyway ([`OQ-JR1`](../reference/program-readiness.md#OQ-JR1) stops a launch when any selected pack-tree program fails). A user who wants to test one fork alone already has `yolo capture <bin>` (batch size 1 → per-program path).

### 3.7 Pool scheduling, non-suppressible disclosures, and `yolo pack build` parity (`BGB-D7`)

- **Launch pool ([`internal/cli/buildpool.go`](../../internal/cli/buildpool.go)):**
  - `addForkKeys` resolves cache hits (`addReusedFork`) and non-batchable arms (patched forks, fresh-update plain forks, prebuilts, no-build copies), collects pending buildable items in declaration order, and invokes `planGoBuildBatches`.
  - Each `goBuildBatch` (`len >= 2`) registers as **one** `poolItem` anchored at its first member's declaration index, occupying **1** build slot from `pool.builds`, waiting once on `awaitSettled` for any patched settlers, respecting `pool.refusing` and `ActInterrupt` Ctrl-C cancellation once, and answering every member (`answer(m.Fork.Bin, d)`) in declaration order (wrapped by `freshAnswer` under `--update`).
  - Its panel `shortName` is `<pack> (<N> Go programs)` (disambiguated cleanly if two batches exist in one pack by appending the first member's `Bin`, e.g., `<pack> (<N> Go programs: <first>, ...)`).
  - Its immediate, non-suppressible start line ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)) lists all batched program names, the shared source & digest/commit, the seal disclosure, and the exact batched `go build` command line, teeing build-jail output to one build log under `<workspace>/.yolo/logs/builds/`.
  - On completion, `buildReport` prints concise completion status naming the batch and each admitted member's store key (or per-member failure attribution).
- **Explicit `yolo pack build` ([`internal/cli/packbuild.go`](../../internal/cli/packbuild.go)):**
  - For each pack in scope, resolve all of its `via = "pack"` programs in declaration order (platform skip, `run.ResolvePackTreeProgram` dev-override/prebuilt resolution, pin error, Mac build-floor refusal, prebuilt, no-build copy, and when `!opts.force`, cache hit).
  - Pass remaining buildable programs for that pack through the exact same `planGoBuildBatches` and `buildGoBatch` runner.
  - Print one result line per member to `out` in declaration order (`built`, `up to date`, `skipped`, or `failed`), keeping build progress/output on `errw` — preserving `packBuild`'s exact stdout/stderr contract and exit codes (`0`/`1`/`2`).

---

## 4. Failure paths, concurrency, and observability

### Pure vs. effectful split and one-writer rules

| Layer | Owns | Writes |
| :--- | :--- | :--- |
| **Pure planner** (`internal/cli/gobuildbatch.go`) | `parseGoBuildCommand`, `defaultGoExecName`, `validateBatchOutputTarget`, `planGoBuildBatches`, `renderBatchGoBuildScript`, `parseGoBuildFailurePackages`. | None (read-only `hasGoMod`, `isMainPackage`, and output-target predicates injected by caller). |
| **Effectful batch runner** (`internal/cli/forkbuildbatch.go`) | Ascending lock acquisition/rollback, post-lock hit & `BG-D13` check, single source staging, staged-source module/main/output eligibility recheck, one sealed build jail, `openRegularNoFollow` + `writeBinaryNoFollow` per-member proto-entry assembly, admission, receipts, cleanup. | Exclusively owns `fork-batch-<batchID>` staging dir and per-member temporary `fork-<id>` staging dirs while holding member `pidlock`s; never follows symlinks out of those roots. |
| **Capture store** ([`internal/capture/store.go`](../../internal/capture/store.go)) | `Store.AdmitEntryGuarded` under `entry-<key>.lock` and `.yolo-capture-complete` marker. | Sole writer of `entries/<key>`. |
| **Launch pool & report** ([`internal/cli/buildpool.go`](../../internal/cli/buildpool.go), [`internal/cli/buildreport.go`](../../internal/cli/buildreport.go)) | `pool.mu` ordered output flush, `progress.Panel`, refused-seal deduplication, `forks[bin]` answer map under `runBuildSlot`'s mutex. | Sole writer of terminal stream and launch build log. |

### Degenerate inputs and edge cases

| Case | Behavior |
| :--- | :--- |
| `0` pending builds (all cache hits) | Pool stays silent ([`BG-D10`](pack-buildable-programs.md#BG-D10)); zero batches planned. |
| `1` pending Go build (e.g., 12 of 13 already cached) | Group size is `1`; routes unchanged to existing single-program `buildPlainForkForLaunch` / `packBuildOne`. |
| Mixed Go and non-Go (or incompatible Go flags/env, `-n` dry runs, `./v2`) in one pack | Compatible Go programs batch; non-Go, `-n` dry-run, ambiguous `./vN`, and incompatible Go programs run on the existing per-program path in declaration order. |
| Two Go programs with colliding `strings.ToLower(outBase)` (e.g. `./cmd/a/tool` + `./cmd/b/tool`, `./cmd/Foo` + `./cmd/foo`, or `./cmd/tool` + `./cmd/tool/v2`) | Partitioned greedily into separate sub-batches; never overwrite each other in `<outDir>/` (safe on macOS APFS and across major-version subpackages). |
| Missing `go.mod` at `moduleRoot`, or nested `go.mod` inside a member's package subtree | Member excluded from batch and runs on existing per-program path; plain source forks re-verify after git checkout before starting the build jail. |
| Non-`main` or uncertain package (including build-tag/GOOS-dependent mixed package clauses) | Excluded before batch execution; a wrapper consuming an archive from `go build -o helper.a ./internal/lib` keeps its existing per-program behavior. |
| Existing directory at explicit or default output target (e.g. `-o bin` with existing `bin/` and wrapper `run`) | Excluded before batching; the existing path preserves Go's `bin/<outBase>` placement even without a trailing slash. |
| Symlink in an output parent or at the output destination in `src` (whether `resolvedOut == run` or a helper binary `!= run`) | Source inspection excludes unsafe targets before batching. Independently, `writeBinaryNoFollow` rejects any such path encountered during assembly before opening the destination for writing; only that member fails admission, valid siblings still admit, and any outside symlink target remains byte-for-byte untouched. |
| Concurrent launches building overlapping subsets (`[a, b, c]` and `[b, c]`) | Strict ascending `lockPath` order prevents deadlock; waiter finds hits (or `BG-D13` recorded failure) after lock and skips rebuilding already-admitted members. |
| `Ctrl-C` during lock wait or mid-build | Releases all acquired locks immediately, cancels the single build jail via `ctx`, admits nothing, and marks every member stopped with the existing retry hint (`PF-D57`). |
| `go build` exits `0` but one proven-main member's `<outBase>` is unexpectedly missing | All other valid members admit cleanly; missing member fails with explicit per-member attribution and zero stored entry. |
| Existing `captures/` entries built before this change | 100% compatible — identical recipe hashes, source strings, directory layout, and receipts. Zero migration. |

### Trigger and defaults

- **Trigger:** automatically on every fresh jail launch (`addForkKeys` in [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go)) and every `yolo pack build` invocation ([`internal/cli/packbuild.go`](../../internal/cli/packbuild.go)) whenever 2+ pending builds share a canonical batch key.
- **Defaults (with units):** reuses existing `forkBuildWaitBound = 20 * time.Minute` per lock wait and build jail timeout, existing `5 * time.Minute` pack-tree failed-build backoff ([`BG-D13`](pack-buildable-programs.md#BG-D13)), and existing `SlotBuildJailsOn(rt, cpus)` build-slot ceiling (1 slot consumed per batch). No new timeout or configuration knob is introduced.

### Forbidden behavior

- Never batch across different packs, different commits/tree digests, different dev checkouts, different `moduleRoot`s, different leading env vars, different non-`-o`/`-C` flags, or programs with `build_caches`.
- Never batch a package without conservative main-package proof, or reinterpret an existing directory output target as a file.
- Never silently accept `-n` (dry-run), `GOFLAGS`/`GOENV`, `GO111MODULE=off`, `GOOS=windows`, single-segment `./vN` packages, an unknown `go build` flag, or a shell metacharacter into a batch.
- Never follow a symlink in an output parent directory or at the output destination when placing a compiled binary on the host (whether `resolvedOut == run` or a helper binary `!= run`), and never follow a symlink when reading a compiled binary out of the batch output tree.
- Never acquire multiple member locks out of ascending `lockPath` order, and never leak held locks on partial failure or cancellation.
- Never admit partial output from a non-zero `go build` exit or an unreclaimed build jail, and never admit `.local/lib/yolo-go-batch` into any store entry.
- Never suppress the batched build's disclosure start line ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)) or run a silent per-program retry fallback on a failed batch compile.
- Never add sleep-based or elapsed-time-bound tests; use event-driven barriers, channels, and fake jail runners.

### What done looks like

An operator can verify this design end to end when:

1. Updating a multi-binary Go pack (such as a pack with 13 `via = "pack"` Go binaries sharing one Go module) during `yolo` launch or `yolo pack build <pack>` discloses and executes **one** `go build -o "$HOME/.local/lib/yolo-go-batch/" ./cmd/...` invocation inside **one** sealed build jail instead of 13 separate invocations, occupying 1 build slot.
2. Every binary in the pack lands as its own independent content-addressed entry in `captures/` (`yolo stores` / `resolveForkBuild`), so a subsequent launch hits all 13 entries silently ([`BG-D10`](pack-buildable-programs.md#BG-D10)), and rebuilding a single program or updating only 1 of 13 falls back cleanly to the single-program path.
3. Non-`main` or uncertain packages, existing-directory output targets (including omitted `-o`), non-Go programs, custom shell build lines, `-n` dry-run commands, single-segment `./vN` packages, builds with incompatible flags/env/buildmode, builds with colliding `exeFromImportPath` output basenames (including `./cmd/tool` + `./cmd/tool/v2`), and builds with nested `go.mod` files stay on the per-program path (or separate sub-batches) without breaking.
4. Failing one package inside a batch admits nothing, surfaces the failing `# <pkg>` attribution and shared log path clearly for every member, and does not spawn N redundant retries; concurrent launches serialize without deadlocking and reuse the winner's admitted entries; symlinked output parents or destinations in a source tree fail member assembly without touching any file outside staging.
5. `host-perf.log` shows a single `preparation.build` / `build_jail` span for the batched Go compile under `launch.fork_builds`.

---

## 5. Decision Ledger

All `BGB-D*` rows below are **designer's decisions** grounded in the operator's saved request (`YOLO-JAIL-122 c2`/`c4`) and standing repository invariants; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BGB-D1"></a>`BGB-D1` | **Designer's decision (reversible by owner):** Batch eligible pending `via = "pack"` programs (in `buildPool` and `yolo pack build`) and plain `via = "source"` forks (in `buildPool`) when their `build` line parses strictly as a pure single-subpackage `go build` command (`./<subpath>` with `cmd/go`'s `exeFromImportPath` / `isVersionElement` naming via `defaultGoExecName`, explicit safe-flag allowlist excluding `-n` dry runs, optional single `cd <rel>` or `-C <rel>`, optional leading `KEY=VALUE` env excluding `HOME`/`GOFLAGS`/`GOENV`/`GO111MODULE=off`/`GOOS=windows`, proven `main` package and non-directory output target, no `build_caches`); keep patched forks, patched trees, prebuilts, no-build copies, singletons, `.` and single-segment `./vN` packages, `-n` dry runs, unknown flags, and custom/non-Go commands on the per-program path. | 2026-12-19 | [§3.1](#31-scope-and-conservative-go-build-command-recognition-bgb-d1) | No |
| <a id="BGB-D2"></a>`BGB-D2` | **Designer's decision (reversible by owner):** Run batch planning after dev-override and prebuilt resolution, group eligible builds by exact `(kind, pack, buildSource, commit, platform, runtime, sealPacks, nodeFloor, moduleRoot, canonicalEnv, canonicalFlags)`, require `<src>/<moduleRoot>/go.mod` as a regular file with no nested `go.mod` along any member's package path (checked at plan time for pack-tree and post-checkout before jail boot for plain source forks), require conservative `isMainPackage` proof and exclude existing directory output targets (including omitted `-o`), recheck source guards after staging, and greedily partition case-insensitive `exeFromImportPath`-resolved `outBase` collisions (including `./cmd/tool` vs `./cmd/tool/v2` and macOS APFS case collisions) in declaration order. | 2026-12-19 | [§3.2](#32-batch-grouping-key-gomod-boundary-verification-and-collision-partitioning-bgb-d2) | No |
| <a id="BGB-D3"></a>`BGB-D3` | **Designer's decision (reversible by owner):** Execute each batch in one `fork-batch-<batchID>` staging workspace via a synthetic non-pack-tree `forkBuild` through the existing `fork-build-jail` / `macosuser.RunForkBuildAct` seam, running `go build <flags> -o "$HOME/.local/lib/yolo-go-batch/" <pkg1> ... <pkgN>` with identical retained-workspace, `forkBuildRunReturned`, and `forkBuildWorkspaceReclaimable` gates and zero wire-protocol or `internal/macosuser` changes. | 2026-12-19 | [§3.3](#33-single-batched-go-build-inside-the-existing-sealed-build-jail-bgb-d3) | No |
| <a id="BGB-D4"></a>`BGB-D4` | **Designer's decision (reversible by owner):** After the build jail exits `0` and is reclaimed, assemble and atomically admit each member's independent `capture.Store` entry using `openRegularNoFollow` to read the compiled binary and `writeBinaryNoFollow` (component-by-component `openat`/`Fstatat(..., AT_SYMLINK_NOFOLLOW)` rejecting any symlinked output parent or symlink/directory/non-regular destination before writing) beside `copySourceTreeSkipping`, `ManifestForTree` full ref-scan, existing `packTreeAdmitProblem`/`missingProduces`/`linksIntoTheBuild` checks, `AdmitEntryGuarded`, `AppendReceiptLine`, and `recordPackTreeOutcome` — preserving exact existing recipe hashes and zero store migration, never admitting `.local/lib/yolo-go-batch`. | 2026-12-19 | [§3.4](#34-per-program-output-assembly-confined-no-follow-writes-and-atomic-admission-bgb-d4) | No |
| <a id="BGB-D5"></a>`BGB-D5` | **Designer's decision (reversible by owner):** Acquire all member content-keyed `pidlock`s (`b.lockPath()`, `FBD-D1`) in strict ascending lexicographical order (releasing held locks in reverse order on any partial failure), re-check per-member store hits and `BG-D13` backoff under lock, release satisfied locks early, and dynamically shrink to `0` builds or the single-program `buildForkUnderLock` path when fewer than 2 members remain. | 2026-12-19 | [§3.5](#35-deadlock-free-multi-lock-ordering-and-post-lock-hit-coalescing-bgb-d5) | No |
| <a id="BGB-D6"></a>`BGB-D6` | **Designer's decision (reversible by owner):** Keep whole-batch failures atomic (admit nothing on non-zero `go build` exit, start failure, Ctrl-C, timeout, or unproven reclaim) with no silent per-program retry fallback; parse `# <pkg>` headers from `go build` stderr for per-member error attribution, isolate single-member post-build assembly/admission errors (such as an unexpected missing executable or a symlinked output path) from valid siblings, and record per-member `BG-D13` outcomes. | 2026-12-19 | [§3.6](#36-failure-atomicity-and-per-member-error-attribution-bgb-d6) | No |
| <a id="BGB-D7"></a>`BGB-D7` | **Designer's decision (reversible by owner):** Schedule each batch as one `poolItem` (1 build slot) anchored at its first member's declaration index in `buildPool` with immediate non-suppressible batch disclosure ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)) and shared build log, and wire the identical planner and runner into `yolo pack build` while preserving per-member stdout result lines in declaration order. | 2026-12-19 | [§3.7](#37-pool-scheduling-non-suppressible-disclosures-and-yolo-pack-build-parity-bgb-d7) | No |
