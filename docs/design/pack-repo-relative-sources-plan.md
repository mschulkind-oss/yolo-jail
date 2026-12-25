---
title: "Implementation plan: close repo-relative pack sources hardening, diagnostics, and CLI lint/footprint"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks rsm1 through rsm5 in dependency order"
depends-on:
  - pack-repo-relative-sources.md
tags: [plan, packs, staging, confinement, cli]
summary: "Tree-grounded closing implementation hand-off for repo-relative pack sources (from = \"//...\"): manifest/embedded validation and footprint disclosure, packstage os.Root/O_NOFOLLOW confinement hardening, packsrc store and clean-clone fixes, ResolvePack staged-tree loading and bare-file:// diagnostics, and CLI yolo pack lint/footprint --repo-root support with v2 snapshot upgrade tests."
vantage:
  status-chip: true
---

# Implementation plan: close repo-relative pack sources hardening, diagnostics, and CLI lint/footprint

**Written against:** `b99f02f8b3fa3c16662b7de61eb47fb17ec930c8` (repo-source Go seams unchanged since `5748604fa`), 2026-12-25. Planning only; no runtime code changed by this document. **Design:** [`pack-repo-relative-sources.md`](pack-repo-relative-sources.md) (owner rulings [`OQ-RSM1`](pack-repo-relative-sources.md#OQ-RSM1) Option B and [`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A; designer decisions [`RSM-D1`](pack-repo-relative-sources.md#RSM-D1)–[`RSM-D5`](pack-repo-relative-sources.md#RSM-D5), reversible by the owner).

Precedence: [`pack-repo-relative-sources.md`](pack-repo-relative-sources.md) wins on all behavior, confinement, origin-symlink, and CLI-boundary decisions; the tree wins on current call sites and test names; this plan is advice and should be rechecked before landing. Do not re-open [`OQ-RSM1`](pack-repo-relative-sources.md#OQ-RSM1), [`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2), or [`RSM-D1`](pack-repo-relative-sources.md#RSM-D1)–[`RSM-D5`](pack-repo-relative-sources.md#RSM-D5), do not weaken a refusal or symlink check to make a test pass, and do not modify TCB-owned paths in [`.github/CODEOWNERS`](../../.github/CODEOWNERS).

## Already landed at HEAD — do not rebuild

Core `from = "//..."` support is already on trunk at `5748604fa`:

- Pure `SourceSpec` / `StagedSourcePath` / `PlanRepoSources` / `repoSourceProblems` in [`internal/packdecl/reposource.go`](../../internal/packdecl/reposource.go) (called from [`internal/packdecl/contributes.go`](../../internal/packdecl/contributes.go#L5491-L5492) and [`internal/packdecl/packtree.go`](../../internal/packdecl/packtree.go#L76-L77)).
- `.yolo-repo-sources/` staging and reserved-directory refusal in [`internal/packstage/packstage.go`](../../internal/packstage/packstage.go) and [`internal/packload/packload.go`](../../internal/packload/packload.go#L1325-L1361).
- Sparse `trees/<commit>-<12-hex>` checkouts (`MaterializeWithRepoPaths` / `treeDirPaths` / `checkoutTree`) in [`internal/packsrc/store.go`](../../internal/packsrc/store.go#L960-L1158) and local-clone repo-path staging (`planCommittedTree` / `planWorkingTree`) in [`internal/packsrc/workingtree.go`](../../internal/packsrc/workingtree.go#L171-L343).
- `v2` snapshot cache keys: `packSnapshotFormat = "yolo-pack-snapshots/v2"` ([`internal/cli/run/packfastpath.go`](../../internal/cli/run/packfastpath.go#L95)) and `stagedPackFormat = "yolo-staged-packs/v2"` ([`internal/packload/processtree.go`](../../internal/packload/processtree.go#L26)).
- Staged-path consumers in [`internal/cli/run/packfiles.go`](../../internal/cli/run/packfiles.go#L81-L121), [`internal/cli/run/packtree.go`](../../internal/cli/run/packtree.go#L242-L322), [`internal/packload/packtree.go`](../../internal/packload/packtree.go#L195-L231), [`internal/entrypoint/hostfilestree.go`](../../internal/entrypoint/hostfilestree.go#L123), and [`internal/entrypoint/programcompatibility.go`](../../internal/entrypoint/programcompatibility.go#L45-L58).

Tasks `rsm1` through `rsm5` below close the remaining correctness bug (`ResolvePack` staged-tree `.yolo-repo-sources` self-refusal), diagnostic wording, validation/confinement hardening, store/clone edge cases, CLI `lint`/`footprint` support, and regression tests.

## Preconditions: stop before committing

For every task below, stop and report rather than inventing a replacement if any of these holds:

1. A named production seam (`repoSourceProblems`, `loadEmbeddedPack`, `FootprintOf`, `packstage.Stage`, `MaterializeWithRepoPaths`, `ResolveWorkingTree`, `ResolvePack`, `packLint`, or `packFootprint`) has moved or changed ownership.
2. A required red test is already green for a reason other than the planned change, or fails for a different reason.
3. A named file is dirty with unrelated work, or the change requires editing a path outside the task fence (especially any [`.github/CODEOWNERS`](../../.github/CODEOWNERS) TCB path such as `internal/nofollow/`, `internal/config/workspacepacks.go`, or `internal/packdecl/workspaceverdict.go`).
4. A gate fails outside scope on the unchanged base; preserve the failing command and base SHA as a trunk finding instead of fixing unrelated failures in-branch.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| [`internal/packdecl/reposource.go`](../../internal/packdecl/reposource.go), [`internal/packdecl/reposource_test.go`](../../internal/packdecl/reposource_test.go), [`internal/packload/packload.go`](../../internal/packload/packload.go), [`internal/packload/footprint.go`](../../internal/packload/footprint.go), [`internal/packload/stagedrepo_test.go`](../../internal/packload/stagedrepo_test.go), [`internal/packload/packload_test.go`](../../internal/packload/packload_test.go), [`internal/packload/footprint_test.go`](../../internal/packload/footprint_test.go) | `rsm1` | Reject `.yolo` and `node_modules` segments in `repoSourceProblems`; refuse `from = "//..."` in `loadEmbeddedPack`; export `LoadDirStaged`, `LoadDirStagedForLocalUse`, and `PlanRepoSourcesFromBytes`; disclose repo-relative `from` in `FootprintOf` for ordinary `[[files]]` and `via = "pack"` `[[program]]` entries. |
| [`internal/packstage/packstage.go`](../../internal/packstage/packstage.go), [`internal/packstage/packstage_test.go`](../../internal/packstage/packstage_test.go), [`internal/packstage/check_test.go`](../../internal/packstage/check_test.go) | `rsm2` | Replace invalid `source and subdir` wording in bare-`file://` refusal with TOML `{ local = ..., subdir = ... }` / `{ pack = ..., subdir = ... }`; upgrade `FollowSymlinks == false` repo-source traversal and copy jobs to Go stdlib `os.OpenRoot` (`*os.Root`) descriptor confinement (refusing escaping symlinks and directory symlinks, keeping `noimports_test.go` green); refuse non-regular special files in `Stage`/`Check`; skip `.git` symlinks; preserve empty repo-source directories; skip `repoSources()` when `only`/`exclude` drops every manifest in `Spec.Root`. |
| [`internal/packsrc/store.go`](../../internal/packsrc/store.go), [`internal/packsrc/workingtree.go`](../../internal/packsrc/workingtree.go), [`internal/packsrc/reposource_test.go`](../../internal/packsrc/reposource_test.go) | `rsm3` | Pre-validate every `repoPaths` entry in `materializeRepo` (existence at commit + gitlink `160000` refusal) before temp staging; batch `prefetchBlobs` into one call across `a.Path` + `repoPaths`; add `ResolveExistingWithRepoPaths` for read-only checkout reuse; add `ReadCommittedManifest` in `workingtree.go`; add explicit `.git`/`.yolo`/`node_modules` exclusions and pre-existing `.yolo-repo-sources` refusal inside `planCommittedTree` and `planWorkingTree`. |
| [`internal/config/packresolve.go`](../../internal/config/packresolve.go), [`internal/config/packresolverepo_test.go`](../../internal/config/packresolverepo_test.go) | `rsm4` | Fix staged-tree `.yolo-repo-sources` self-refusal by selecting `LoadDirStagedForUse` / `LoadDirStagedForLocalUse` whenever `loadFrom != root || out.PreStagedRepoSources`; update bare-`file://` refusal to name TOML `{ local = ..., subdir = ... }` / `{ pack = ..., subdir = ... }`; set `out.PreStagedRepoSources = true` when `out.StagedFrom != ""`; wire `store.ResolveExistingWithRepoPaths` under `ReadOnlyStore`; plan `cloneRepoPaths` from `store.ReadCommittedManifest` + `packload.PlanRepoSourcesFromBytes` when `!entry.LocalDirty`. |
| [`internal/cli/pack.go`](../../internal/cli/pack.go), [`internal/cli/pack_test.go`](../../internal/cli/pack_test.go), [`internal/cli/packlintseries_test.go`](../../internal/cli/packlintseries_test.go), [`internal/cli/run/packfastpath_test.go`](../../internal/cli/run/packfastpath_test.go), [`internal/packload/processtree_reposource_test.go`](../../internal/packload/processtree_reposource_test.go) | `rsm5` | Add `--repo-root <dir>` to `yolo pack lint` and `yolo pack footprint` (rejecting unknown `-` flags on `footprint`, refusing `--repo-root` on embedded names, failing closed naming `--repo-root` when a manifest declares `//...` without it, confining `packDir` inside `repoRoot`, staging with `FollowSymlinks: false` per `NC-D61`, and loading with strict `packload.LoadDirStaged`); add `v2` launch and host-process snapshot upgrade-invalidation regression tests. |

## Reuse

- **Manifest decoding & planning:** reuse `packdecl.IsRepoRelativeFrom`, `packdecl.StagedRepoSourcesDir`, `packdecl.PlanRepoSources`, and `packload.decodeManifest` ([`internal/packload/packload.go`](../../internal/packload/packload.go#L1416-L1442)) — never add a second `//` prefix parser or manifest discovery order.
- **Root-confined descriptor I/O:** reuse Go 1.26 stdlib `os.OpenRoot` (`*os.Root`, already used in [`internal/config/packresolve.go`](../../internal/config/packresolve.go#L449)) directly inside `internal/packstage/packstage.go` rather than importing `internal/nofollow`.
- **Store checkout primitives:** reuse `treeDirPaths`, `treeComplete`, `touchTreeMeta`, `treeResolved`, `literalPathspec`, and `checkSubdir` in [`internal/packsrc/store.go`](../../internal/packsrc/store.go), plus `scopeOf`, `readCommittedBlobs`, and `workingTreeFallback` disclosure in [`internal/packsrc/workingtree.go`](../../internal/packsrc/workingtree.go).
- **TOML config reference lowering:** bare-`file://` diagnostics must match the real TOML syntax lowered by `ParseStandaloneLocalPackReference` / `ParsePackReference` ([`internal/packsrc/naming.go`](../../internal/packsrc/naming.go#L42-L121)) and `readablepacks.go` ([`internal/config/readablepacks.go`](../../internal/config/readablepacks.go#L57-L90)): `{ local = "<repo>", subdir = "<pack-subdir>" }` or `{ pack = "<handle>", subdir = "<pack-subdir>" }`.
- **CLI lint/footprint rendering:** reuse `packdecl.StagedSourcePath` (already wired at [`internal/cli/pack.go`](../../internal/cli/pack.go#L809-L818) and [`#L1251-L1261`](../../internal/cli/pack.go#L1251-L1261)), `printPackFootprint` / `reportFootprint`, and `packload.FootprintOf`.

## Traps

- **Staged-tree `.yolo-repo-sources` self-refusal bug (`packresolve.go:528-534`):** `ResolvePack` currently calls `packload.LoadDirForUse` / `packload.LoadDirForLocalUse` on `loadFrom` even when `packstage.Stage`, `ProcessPackDir`, or `ResolveWorkingTree` just placed `.yolo-repo-sources/` inside `loadFrom`. Because both loaders pass `allowStagedRepoSources = false`, `loadDir` (`packload.go:1358`) appends `.yolo-repo-sources is reserved` to `out.Problems` on every repo-source pack resolution. Existing tests in `internal/config/packresolverepo_test.go` missed this because none asserted `len(res.Problems) == 0`. Every positive test in `rsm4` must assert `len(res.Problems) == 0`.
- **`TestPackstageTakesNoInternalImports` (`internal/packstage/noimports_test.go`):** `internal/packstage` must have **zero** production imports under `github.com/mschulkind-oss/yolo-jail/...`. Do **not** import `internal/nofollow` or relax `noimports_test.go`; implement descriptor-confined `FollowSymlinks == false` repo-source traversal and copy jobs directly with Go 1.26 stdlib `os.OpenRoot` (`*os.Root`).
- **Keep `os.Root` open across async copy workers:** `packstage.Stage` dispatches copy jobs to background goroutines (`packstage.go:202-208`). If a `copyJob` carries a `*os.Root` handle alongside a root-relative slash path, close the `*os.Root` only **after** worker goroutines finish waiting (`wg.Wait()`), never in a `defer` inside `repoSources()`.
- **Authoring-strict vs. use-read staged loading:** `yolo pack lint` and `yolo pack footprint` must stay strict authoring reads (`forUse = false`, refusing unknown fields/kinds) while permitting the `.yolo-repo-sources/` directory they just staged. Add `packload.LoadDirStaged` (`forUse = false, allowStagedRepoSources = true`); do **not** call `LoadDirStagedForUse` from `packLint` or `packFootprintLocal`.
- **Circular import boundary (`packload` imports `packsrc`):** `internal/packsrc` cannot import `internal/packload`. Keep committed-tip manifest reading byte-level in `internal/packsrc/workingtree.go` (`ReadCommittedManifest`) and decode/plan in `internal/config/packresolve.go` via `packload.PlanRepoSourcesFromBytes`.
- **Local-clone `.yolo-repo-sources` spoofing:** Because `ResolvePack` sets `PreStagedRepoSources = true` for local-clone snapshots (`wt.Root`), `packstage` will accept `.yolo-repo-sources/` from `wt.Root`. Therefore `planCommittedTree` and `planWorkingTree` in `internal/packsrc/workingtree.go` must refuse any pre-existing `.yolo-repo-sources` entry inside the clone's pack scope (`scopeOf(addrPath, subdir)`) before staging repo sources beside it.
- **`packstage` root `"."` skip-rule bypass & manifest-survival gating:** In `packstage.go:296-298`, the walk callback returns immediately for `sub == "."`. Checking repo-source path segments in `repoSourceProblems` (`rsm1`) plus refusing `.git`/`.yolo`/`node_modules` segments at the start of `repoSources()` (`rsm2`) prevents an explicit source root from bypassing walk skips. For manifest-survival gating, check whether `Spec.Root` actually holds a manifest (`pack.toml`, `pack.jsonc`, `pack.json`) — a manifest-less convention-only pack has no repo sources anyway, and a pack whose manifest exists in `Spec.Root` but was excluded by `Spec.Only`/`Spec.Exclude` must skip `repoSources()`.
- **Existing bare-`file://` refusal test assertion:** `TestResolvePackBareFileSourceRefusesARepoSourceNamingSourceAndSubdir` (`internal/config/packresolverepo_test.go:93-105`) currently asserts `"source"` and `"subdir"`. Update it in `rsm4` to assert TOML `local`/`pack` + `subdir` guidance and verify `"set source to"` is absent.
- **`packFootprint` flag parsing:** `packFootprint` (`internal/cli/pack.go:1859`) currently has no flag parser at all. When adding `--repo-root <dir>` / `--repo-root=<dir>`, reject unknown `-` flags with exit code 2 and usage text, and refuse `--repo-root` when targeting an embedded pack name (not a local directory).
- **Snapshot test hook, Darwin symlink parity, and `TMPDIR` leak gate:** `snapshotBase` (`internal/cli/run/packfastpath.go:148-158`) disables launch snapshots by default under `go test` unless overridden via the existing test helper in `packfastpath_test.go`. Mint test temp directories with `filepath.EvalSymlinks(t.TempDir())`, write event-driven tests only (no `time.Sleep`), and run every `go test` under `umask 022 && python3 scripts/tmp-leak-gate.py go test ...` (or `go run ./tools/devgate leak-gate`).
- **TCB boundary:** None of the files in the Map is in [`.github/CODEOWNERS`](../../.github/CODEOWNERS). Do not edit `internal/nofollow/`, `internal/config/workspacepacks.go`, `internal/packdecl/workspaceverdict.go`, or `internal/cli/run/packs.go`.

## Tasks

### Task rsm1: Manifest validation hardening, embedded-pack `//...` refusal, staged loaders, and footprint disclosure

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `repoSourceProblems` in [`internal/packdecl/reposource.go`](../../internal/packdecl/reposource.go#L111-L142) rejects `.yolo` and `node_modules` at any path segment alongside `.git` and `StagedRepoSourcesDir`, with `TestRepoSourceRefusals` in [`internal/packdecl/reposource_test.go`](../../internal/packdecl/reposource_test.go) pinning `//.yolo`, `//.yolo/state`, `//node_modules`, `//a/node_modules/b`, and `//a/.yolo/b` (`RSM-D1`, `RSM-D4`).
  - **c2:** `loadEmbeddedPack` in [`internal/packload/packload.go`](../../internal/packload/packload.go#L1549-L1555) inspects `p.Decl.Contributions()` after `LoadDir` and appends an actionable problem whenever any contribution has `packdecl.IsRepoRelativeFrom(c.From)` (naming the embedded pack and `c.From`, explaining embedded official packs have no external repository root), pinned by a unit test in [`internal/packload/packload_test.go`](../../internal/packload/packload_test.go) (`RSM-D1`).
  - **c3:** [`internal/packload/packload.go`](../../internal/packload/packload.go#L1293-L1339) exports:
    - `LoadDirStaged(root, name string) (*Pack, []string)` calling `loadDir(root, name, false, false, true)` (strict authoring mode accepting `.yolo-repo-sources/`);
    - `LoadDirStagedForLocalUse(root, name string) (*Pack, []string)` calling `loadDir(root, name, true, true, true)` (local use-read mode following local links and accepting `.yolo-repo-sources/`);
    - `PlanRepoSourcesFromBytes(data []byte, manifestName string) []string` decoding `data` via `decodeManifest(data, manifestName, "", true)` and returning `packdecl.PlanRepoSources(decl.Contributions())`;
    all three pinned by unit tests in [`internal/packload/stagedrepo_test.go`](../../internal/packload/stagedrepo_test.go) verifying strict unknown-field refusal on `LoadDirStaged` and `.yolo-repo-sources/` acceptance on both staged loaders (`RSM-D2`, `RSM-D3`).
  - **c4:** `FootprintOf` in [`internal/packload/footprint.go`](../../internal/packload/footprint.go#L608-L704) discloses repo-relative sources clearly:
    - ordinary `KindFiles` with `packdecl.IsRepoRelativeFrom(c.From)` sets `detail = "read-only tree from " + c.From` (before audience/registration suffix), keeping pack-relative ordinary `KindFiles` unchanged (`"read-only tree"`);
    - `KindProgram` with `ViaPack` and `packdecl.IsRepoRelativeFrom(c.From)` sets `detail = "repo tree: " + c.From` (before build/prebuilt suffix), keeping pack-relative `ViaPack` unchanged (`"pack tree: " + c.From`);
    pinned by tests in [`internal/packload/footprint_test.go`](../../internal/packload/footprint_test.go) covering both repo-relative and pack-relative `[[files]]` and `via = "pack"` `[[program]]` entries (`RSM-D4`).

- **Settled, do not re-open:** [`OQ-RSM1`](pack-repo-relative-sources.md#OQ-RSM1) Option B (`//` prefix), `RSM-D1`, `RSM-D2`.
- **Tests first:** add failing unit tests in `internal/packdecl/reposource_test.go`, `internal/packload/packload_test.go`, `internal/packload/stagedrepo_test.go`, and `internal/packload/footprint_test.go`, and confirm red before editing production files.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -timeout 120s ./internal/packdecl ./internal/packload`.
- **Fence:** `internal/packdecl/reposource.go`, `internal/packdecl/reposource_test.go`, `internal/packload/packload.go`, `internal/packload/footprint.go`, `internal/packload/stagedrepo_test.go`, `internal/packload/packload_test.go`, `internal/packload/footprint_test.go`.
- **Commit:** `feat(packdecl,packload): harden repo-source validation, embedded refusal, staged loaders, and footprint disclosure`.

### Task rsm2: `packstage` `os.Root` confinement hardening, special-file/dir-symlink/empty-dir/manifest-filter guards, and bare-`file://` diagnostic fix

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Update the missing-repository refusal in [`internal/packstage/packstage.go`](../../internal/packstage/packstage.go#L451-L454) to name TOML `{ local = "<repo>", subdir = "<pack-subdir>" }` (or `{ pack = "<handle>", subdir = "<pack-subdir>" }`) instead of `source and subdir`, and pin the message in `TestStageRepoSourceWithoutRepoRootFailsClosed` ([`internal/packstage/packstage_test.go`](../../internal/packstage/packstage_test.go#L372-L379)) ([`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A).
  - **c2:** Upgrade `FollowSymlinks == false` repo-relative source staging in `repoSources()` ([`internal/packstage/packstage.go`](../../internal/packstage/packstage.go#L448-L497)) to use Go stdlib `os.OpenRoot(rootResolved)` (`*os.Root`, keeping `TestPackstageTakesNoInternalImports` green with zero internal imports):
    - open and traverse repo-relative source paths exclusively through `*os.Root` (`Lstat`, `Stat`, `Open`, `ReadDir`), keeping the `*os.Root` alive until async copy workers finish (`copyJob` reads via `*os.Root` + relative path when set, closing `*os.Root` after `wg.Wait()`);
    - refuse any symlink (at the repo-source root or nested inside a repo-source directory) whose resolved target escapes `RepoRoot` as a hard error;
    - refuse **directory symlinks** (both an explicit repo-source root that is a symlink to a directory and any nested directory symlink inside a repo-source tree) as a hard error rather than traversing or silently skipping them;
    - materialize in-repo regular-file symlinks as plain files opened through `*os.Root`;
    - refuse explicit repo-source paths containing `.git`, `.yolo`, `node_modules`, or `.yolo-repo-sources` segments (`RSM-D4`).
  - **c3:** Refuse non-regular special files (e.g., FIFOs via `unix.Mkfifo`, sockets, device nodes; `!mode.IsRegular()` after symlink resolution where permitted) in both `Stage` and `Check` across pack and repo-source walks; skip `.git` symlinks alongside `.git` directories (`RSM-D4`).
  - **c4:** Preserve empty directory targets declared as repo-relative sources: when a declared repo-relative directory exists and matches `only`/`exclude` (not excluded), `Stage` creates `<Dest>/.yolo-repo-sources/<p>` even when it contains zero files (and `Check` succeeds without error).
  - **c5:** Gate `repoSources()` on manifest survival: if `Spec.Root` contains a manifest file (`pack.toml`, `pack.jsonc`, or `pack.json`) and `Spec.Only`/`Spec.Exclude` filters drop every manifest file in `Spec.Root`, do not stage any repo-relative sources (`RSM-D2`).
  - **c6:** Preserve `FollowSymlinks == true` behavior for configured local `file://` + `subdir` packs ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) / `NC-D60`): file and directory symlinks dereference into plain files under `.yolo-repo-sources/<p>` while dangling links, symlink loops, and special files fail closed.
  - **c7:** Unit tests in [`internal/packstage/packstage_test.go`](../../internal/packstage/packstage_test.go) and [`internal/packstage/check_test.go`](../../internal/packstage/check_test.go) pin every behavior in c1–c6 (using `filepath.EvalSymlinks(t.TempDir())` and `TestPackstageTakesNoInternalImports` remaining green).

- **Settled, do not re-open:** [`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A, `RSM-D3`, `RSM-D4` ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) / `NC-D60` / `NC-D61`).
- **Tests first:** add failing unit tests in `internal/packstage/packstage_test.go` and `internal/packstage/check_test.go` (covering bare-`file://` diagnostic text, escaping symlink, explicit and nested directory symlink refusal under `FollowSymlinks == false`, dotfile-manager file+dir symlink dereferencing under `FollowSymlinks == true`, FIFO special-file refusal in `Stage` and `Check`, empty repo-source directory creation, and manifest-filtered-out skipping `repoSources()`), and confirm red before modifying `packstage.go`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -timeout 120s ./internal/packstage`.
- **Fence:** `internal/packstage/packstage.go`, `internal/packstage/packstage_test.go`, `internal/packstage/check_test.go`. Do not touch `internal/packstage/noimports_test.go` or `internal/nofollow/`.
- **Commit:** `feat(packstage): harden repo-source os.Root confinement, special-file/empty-dir handling, and bare-file diagnostic`.

### Task rsm3: `packsrc` store pre-validation, batched blob prefetch, read-only checkout lookup, and clean-clone hardening

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** In [`internal/packsrc/store.go`](../../internal/packsrc/store.go), `materializeRepo` validates every path `p` in `repoPaths` before calling `installTree` / `os.MkdirTemp`: for `p != "."`, verify `<commit>:<p>` exists via `git rev-parse --verify` and check `git ls-tree <commit> -- <literalPathspec(p)>` to refuse gitlinks (`160000`) with a clear error naming the pack address, commit, and path (`RSM-D5`).
  - **c2:** In [`internal/packsrc/store.go`](../../internal/packsrc/store.go#L1129-L1195), generalize `prefetchBlobs` to accept multiple pathspecs (e.g. `prefetchBlobs(b budget, mirror, commit string, paths ...string)`) so `checkoutTree` runs **one** batched `prefetchBlobs` invocation across `a.Path` and `repoPaths` instead of looping per path (`RSM-D5`).
  - **c3:** Export `func (s *Store) ResolveExistingWithRepoPaths(a Addr, commit string, repoPaths []string) (*Resolved, error)` in [`internal/packsrc/store.go`](../../internal/packsrc/store.go): when `s.treeComplete(s.treeDirPaths(a, commit, repoPaths))` is true, touch tree metadata (matching `existingFromStore`) and return `treeResolved(a, tree, commit)` (with `RepoRoot: tree`); otherwise return a wrapped `ErrNotFetched` pointing to a host launch refresh (`RSM-D5`).
  - **c4:** Export `func (s *Store) ReadCommittedManifest(clone string, a Addr, subdir string) (name string, data []byte, ok bool, err error)` in [`internal/packsrc/workingtree.go`](../../internal/packsrc/workingtree.go): resolve `top` and the clone's committed branch tip (`refs/heads/<ref>`, matching `ResolveWorkingTree` ref rules), inspect `scopeOf(a.Path, subdir)` via `git ls-tree` for `pack.toml`, `pack.jsonc`, `pack.json` in precedence order, and return the first matching blob via `readCommittedBlobs` (`ok == false, err == nil` when no manifest exists at the tip) (`RSM-D5`, `LPC-D19`).
  - **c5:** In [`internal/packsrc/workingtree.go`](../../internal/packsrc/workingtree.go), update both `planCommittedTree` and `planWorkingTree` to:
    - explicitly exclude entries with any `.git`, `.yolo`, or `node_modules` path segment;
    - refuse any pre-existing `.yolo-repo-sources` entry inside the pack scope (`scopeOf(addrPath, subdir)`), returning a clear error so `ResolveWorkingTree` falls back to origin with explicit disclosure naming `.yolo-repo-sources` (`RSM-D3`, `RSM-D4`, `LPC-D13`).
  - **c6:** Unit tests in [`internal/packsrc/reposource_test.go`](../../internal/packsrc/reposource_test.go) pin: missing repo-path and gitlink pre-validation in `MaterializeWithRepoPaths` (verifying no temp/incomplete tree left behind), `ResolveExistingWithRepoPaths` hit vs. `ErrNotFetched` miss, `ReadCommittedManifest` returning committed tip manifest bytes while ignoring uncommitted working-tree manifest edits, `.yolo`/`node_modules` exclusion in both `planCommittedTree` and `planWorkingTree`, and pre-existing `.yolo-repo-sources` refusal in both committed and dirty local clones.

- **Settled, do not re-open:** `RSM-D3`, `RSM-D4`, `RSM-D5`, `LPC-D13`, `LPC-D19`.
- **Tests first:** add failing unit tests in `internal/packsrc/reposource_test.go`, confirm red before editing `store.go` and `workingtree.go`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -timeout 120s ./internal/packsrc`.
- **Fence:** `internal/packsrc/store.go`, `internal/packsrc/workingtree.go`, `internal/packsrc/reposource_test.go`. Do not import `internal/packload` from `internal/packsrc`.
- **Commit:** `feat(packsrc): pre-validate repo paths, batch blob prefetch, add read-only lookup and clean-clone guards`.

### Task rsm4: `ResolvePack` staged-tree loading fix, bare-`file://` diagnostics, nested `StagedFrom` wiring, `ReadOnlyStore` reuse, and clean-clone manifest planning

- **After:** rsm1, rsm2, rsm3
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Fix [`internal/config/packresolve.go`](../../internal/config/packresolve.go#L528-L534) so `ResolvePack` selects `packload.LoadDirStagedForUse` / `packload.LoadDirStagedForLocalUse` whenever `loadFrom != root || out.PreStagedRepoSources` (while keeping `LoadDirForUse` / `LoadDirForLocalUse` for unstaged in-place reads). Assert `len(res.Problems) == 0` in every positive test in [`internal/config/packresolverepo_test.go`](../../internal/config/packresolverepo_test.go) — including `ResolvePackForProcess` (`RSM-D3`).
  - **c2:** Update the bare-`file://` refusal in [`internal/config/packresolve.go`](../../internal/config/packresolve.go#L419-L424) to name TOML `{ local = "<repo>", subdir = "<pack-subdir>" }` (or `{ pack = "<handle>", subdir = "<pack-subdir>" }`) instead of `source` and `subdir`. Update `TestResolvePackBareFileSourceRefusesARepoSourceNamingSourceAndSubdir` (rename or update assertion) to pin the TOML `local`/`pack` + `subdir` guidance and verify `"set source to"` is absent ([`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A).
  - **c3:** When `out.StagedFrom != ""` ([`internal/config/packresolve.go`](../../internal/config/packresolve.go#L378)), set `out.PreStagedRepoSources = true` so nested `YOLO_PACK_ROOT` launches preserve an already-staged `.yolo-repo-sources/` subtree verbatim without failing reserved-directory refusal or seeking a repository root (`RSM-D3`).
  - **c4:** Under `spec.ReadOnlyStore` ([`internal/config/packresolve.go`](../../internal/config/packresolve.go#L393-L396)), call `store.ResolveExistingWithRepoPaths(addr, commit, repoPaths)` so already-materialized `trees/<commit>-<12-hex>` checkouts succeed offline and missing checkouts fail closed with `packsrc.ErrNotFetched` (`RSM-D5`).
  - **c5:** For `entry.Local != ""` ([`internal/config/packresolve.go`](../../internal/config/packresolve.go#L312-L319)), when `!entry.LocalDirty`, read the committed tip's manifest via `store.ReadCommittedManifest(entry.Local, wtAddr, entry.Subdir)` and plan `cloneRepoPaths` via `packload.PlanRepoSourcesFromBytes(data, name)` (falling back to empty `cloneRepoPaths` if no manifest exists at the tip, never reading uncommitted working-tree manifest edits); keep `packload.PlanRepoSourcesFromRoot` when `entry.LocalDirty == true` (`RSM-D5`, `LPC-D19`).
  - **c6:** Call-site regression tests in [`internal/config/packresolverepo_test.go`](../../internal/config/packresolverepo_test.go) pin:
    - fetched subdirectory pack, `local` clone, `file://` + `subdir`, and `ResolvePackForProcess` all return `len(res.Problems) == 0` and materialize `.yolo-repo-sources/`;
    - `ReadOnlyStore` succeeds after a host launch materialized `trees/<commit>-<12-hex>` and still fails closed with `packsrc.ErrNotFetched` before materialization;
    - clean `local` clone (`LocalDirty: false`) ignores both uncommitted edits to the canonical repo file AND uncommitted edits to `pack.toml` declaring a new `//...` path, whereas `LocalDirty: true` picks up both;
    - nested `StagedFrom` (`YOLO_PACK_ROOT` pointing at a staged pack containing `.yolo-repo-sources/`) resolves cleanly with `PreStagedRepoSources == true`, `len(res.Problems) == 0`, and preserves `.yolo-repo-sources/` in `spec.Dest`;
    - a source pack root illegally carrying `.yolo-repo-sources/` is still refused by `ResolvePack`.

- **Settled, do not re-open:** [`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A, `RSM-D3`, `RSM-D5`, `LPC-D19`.
- **Tests first:** add failing assertions (`len(res.Problems) == 0` and new test cases for c2–c6) in `internal/config/packresolverepo_test.go`, confirm red before editing `packresolve.go`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -timeout 120s ./internal/config`.
- **Fence:** `internal/config/packresolve.go`, `internal/config/packresolverepo_test.go`. Do not edit `internal/config/workspacepacks.go`, `internal/config/workspacescope.go`, `internal/config/snapshot.go`, or `internal/config/gateread.go` (TCB-owned).
- **Commit:** `fix(config): load staged repo-source trees cleanly, fix bare-file diagnostic, and close clone/read-only/nested paths`.

### Task rsm5: CLI `yolo pack lint` & `yolo pack footprint` `--repo-root` integration (`NC-D61`) and `v2` snapshot upgrade regression tests

- **After:** rsm1, rsm2, rsm4
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `packLint` ([`internal/cli/pack.go`](../../internal/cli/pack.go#L600-L692)) accepts `--repo-root <dir>` and `--repo-root=<dir>` alongside `--online` (rejecting missing value or unknown flags with exit 2 and updated usage text in `packLint` and `yolo pack --help`):
    - plan repo sources from `lintRoot` via `packload.PlanRepoSourcesFromRoot(lintRoot)`;
    - if `len(repoSources) > 0 && repoRoot == ""`: record an actionable problem naming `--repo-root <repo-dir>` (honoring [`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A — never walking upward for `.git`) alongside source manifest validation and return 1;
    - when `repoRoot != ""`: verify `repoRoot` is an existing directory and `lintRoot` resides inside `repoRoot` (via `EvalSymlinks` + `filepath.Rel`, failing closed if outside), stage with `packstage.Spec{Root: dir, Dest: staged, RepoRoot: repoRoot, RepoSources: repoSources, FollowSymlinks: false}` (`NC-D61`), and load the staged directory via strict authoring `packload.LoadDirStaged(staged, packDirName)` (`RSM-D4`).
  - **c2:** `packFootprint` / `packFootprintLocal` ([`internal/cli/pack.go`](../../internal/cli/pack.go#L1859-L1960)) parses `--repo-root <dir>` and `--repo-root=<dir>`, rejects unknown `-` flags with exit 2 and usage text, refuses `--repo-root` when targeting an embedded pack name (exit 2), and applies the exact same explicit-boundary check, `FollowSymlinks: false` staging (`NC-D61`), and strict `packload.LoadDirStaged` load on local directories so `yolo pack footprint --repo-root <repo> <pack-dir>` succeeds and discloses canonical `//...` repo paths on both `[[files]]` and `via = "pack"` `[[program]]` claims ([`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2), `RSM-D4`).
  - **c3:** CLI tests in [`internal/cli/pack_test.go`](../../internal/cli/pack_test.go) and [`internal/cli/packlintseries_test.go`](../../internal/cli/packlintseries_test.go) pin:
    - `yolo pack lint --repo-root <repo> <repo>/packs/demo` passes for valid repo-relative `[[files]]` and `via = "pack"` `[[program]]` sources, and fails on missing target, escaping symlink or directory symlink (asserting a symlink-specific refusal naming the link, distinct from the missing `--repo-root` refusal), pre-existing `.yolo-repo-sources/`, or `packDir` outside `--repo-root`;
    - `yolo pack lint <repo>/packs/demo` without `--repo-root` fails closed naming `--repo-root` even when `<repo>` contains `.git` (proving no implicit upward `.git` walk);
    - `yolo pack footprint --repo-root <repo> <repo>/packs/demo` prints both the canonical `//...` source path and destination for `[[files]]` and `via = "pack"` `[[program]]`, while bare `yolo pack footprint <repo>/packs/demo` fails closed naming `--repo-root` and unknown flags exit 2;
    - `TestPackLintRefusesAnUnknownFlag` and `TestAuthorLintAndFootprintIgnoreScopedUserSelection` stay green.
  - **c4:** Upgrade cache-invalidation regression tests pin both `v2` snapshot boundaries:
    - in [`internal/cli/run/packfastpath_test.go`](../../internal/cli/run/packfastpath_test.go): seed `pack-snapshots/` with a pre-upgrade unversioned snapshot key (lacking `packSnapshotFormat` and lacking `.yolo-repo-sources/`) for a fetched pack with `from = "//..."`, then run `snapshotStage` and assert it misses the pre-upgrade entry and materializes `.yolo-repo-sources/` under `"yolo-pack-snapshots/v2"`;
    - in [`internal/packload/processtree_reposource_test.go`](../../internal/packload/processtree_reposource_test.go): seed `staged-packs/` with a `"yolo-staged-packs/v1"` directory for the same `(sourceID, immutableID, slug, only, exclude, follow)` lacking `.yolo-repo-sources/`, then run `ProcessPackDir` and assert it misses `v1` and materializes `.yolo-repo-sources/` under `"yolo-staged-packs/v2"` (`RSM-D5`).

- **Settled, do not re-open:** [`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A, `RSM-D4` (`NC-D61`), `RSM-D5`.
- **Tests first:** add failing CLI tests in `internal/cli/pack_test.go` and failing snapshot upgrade tests in `internal/cli/run/packfastpath_test.go` and `internal/packload/processtree_reposource_test.go`, confirm red before editing `internal/cli/pack.go`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -timeout 120s ./internal/cli -run 'TestPackLint|TestPackFootprint|TestAuthorLintAndFootprint'` and `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -timeout 120s ./internal/cli/run -run 'TestSnapshot|TestPackFastPath'` and `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race -timeout 120s ./internal/packload -run 'TestStagedSourcePath|TestProcessPackDir'`.
- **Fence:** `internal/cli/pack.go`, `internal/cli/pack_test.go`, `internal/cli/packlintseries_test.go`, `internal/cli/run/packfastpath_test.go`, `internal/packload/processtree_reposource_test.go`. Do not edit any TCB-owned file in `internal/cli/` or `internal/cli/run/`.
- **Commit:** `feat(cli): add --repo-root to pack lint/footprint and pin v2 snapshot upgrade invalidation`.

## Ships with

- **Unit & call-site tests:** every task adds red-first tests in its own package (`internal/packdecl`, `internal/packload`, `internal/packstage`, `internal/packsrc`, `internal/config`, `internal/cli`, `internal/cli/run`) pinning real callers (`ResolvePack`, `ResolvePackForProcess`, `packLint`, `packFootprint`, `snapshotStage`, `ProcessPackDir`) and verifying `len(res.Problems) == 0` on every positive resolution path.
- **Documentation graduation:** once Tasks `rsm1`–`rsm5` land and verify green, update the Decision Ledger `Built` column in [`pack-repo-relative-sources.md`](pack-repo-relative-sources.md#6-decision-ledger), advance both docs to `stage: BUILT`, and fold the `from = "//..."` syntax and `--repo-root` flag into [`docs/reference/pack-system.md`](../reference/pack-system.md) and [`userguide/`](../../userguide/README.md).
- **Cheap and yours:** exact helper names internal to `packstage` for `*os.Root` traversal, exact formatting of `--repo-root` usage lines (must name `--repo-root <repo-dir>`), and helper test fixture layout.

## Don't

- Don't import `internal/nofollow` or any other `internal/` package into `internal/packstage` (`TestPackstageTakesNoInternalImports`).
- Don't walk upward for `.git` in `ResolvePack`, `packLint`, or `packFootprint` when no explicit repository boundary (`subdir` or `--repo-root`) is configured ([`OQ-RSM2`](pack-repo-relative-sources.md#OQ-RSM2) Option A).
- Don't call tolerant `LoadDirStagedForUse` inside `yolo pack lint` or `yolo pack footprint` — authoring inspection must stay strict (`LoadDirStaged`).
- Don't weaken [`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) / `NC-D60` symlink following on configured local `file://` + `subdir` packs, and don't relax `NC-D61` / `LPC-D13` no-escape confinement on fetched packs, local clones, or CLI `lint`/`footprint`.
- Don't touch `internal/jailcontent/workspaceskills.go`, `internal/config/workspacepacks.go`, `internal/packdecl/workspaceverdict.go`, or `internal/nofollow/`.
