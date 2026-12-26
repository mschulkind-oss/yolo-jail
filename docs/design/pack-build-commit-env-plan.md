---
title: "Implementation plan: export YOLO_PACK_COMMIT to pack-tree program build commands"
date: 2026-12-26
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks pkc1 through pkc4 in dependency order"
depends-on:
  - pack-build-commit-env.md
tags: [plan, packs, programs, pack-build, pack-upgrade, cache-key, env]
summary: "Tree-grounded implementation hand-off for YOLO-JAIL-167: propagate resolved pack git commit SHA through Pack/_pack-tree.json/Fork/Install, key PackTreeRecipeWithCommit on non-empty pack commits for built programs, export YOLO_PACK_COMMIT in packTreePlacementScriptFrom and renderBatchGoBuildScript across container and macos-user builds while pinning sealed absence boundaries, and update pack build docs."
vantage:
  status-chip: true
---

# Implementation plan: export `YOLO_PACK_COMMIT` to pack-tree program build commands

**Written against:** `ff0b9a59a07290f519eefe1443f170e16d80bfdb`, 2026-12-26. Planning only; no runtime code changed by this document. **Design:** [`pack-build-commit-env.md`](pack-build-commit-env.md) (designer decisions [`PKC-D1`](pack-build-commit-env.md#PKC-D1)–[`PKC-D6`](pack-build-commit-env.md#PKC-D6), reversible by the owner).

Precedence: [`pack-build-commit-env.md`](pack-build-commit-env.md) wins on all behavior, provenance, cache-key, and export decisions; the tree wins on current call sites and test names; this plan is advice and should be rechecked before landing. Do not re-open [`PKC-D1`](pack-build-commit-env.md#PKC-D1)–[`PKC-D6`](pack-build-commit-env.md#PKC-D6), do not shell out to `git` on local/override directories, do not add unrequested fields to `entrypoint.BuildReceipt`, and do not modify TCB-owned paths in [`.github/CODEOWNERS`](../../.github/CODEOWNERS) (in particular `internal/macosuser/` and `internal/cli/run/packs.go`).

## Preconditions: stop before committing

For every task below, stop and report rather than inventing a replacement if any of these holds:

1. A named production seam (`config.ResolvePack`, `PackTreeEntry`, `WritePackTreeRecordForWorkspace`, `ApplyNaming`, `PackTreePrograms`, `PackTreeResolve`, `HonoredInstalls`, `PackTreeRecipe`, `packTreePlacementScriptFrom`, `goBuildBatchKey`, `renderBatchGoBuildScript`, `buildGoBatch`, or `resolvePackForUpgrade`) has moved or changed ownership.
2. A required red test is already green for a reason other than the planned change, or fails for a different reason.
3. A named file is dirty with unrelated work, or the change requires editing a path outside the task fence (especially any [`.github/CODEOWNERS`](../../.github/CODEOWNERS) TCB path).
4. A gate fails outside scope on the unchanged base; preserve the failing command and base SHA as a trunk finding instead of fixing unrelated failures in-branch.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| [`internal/packdecl/packdecl.go`](../../internal/packdecl/packdecl.go), [`internal/packload/packload.go`](../../internal/packload/packload.go), [`internal/packload/packtreerecord.go`](../../internal/packload/packtreerecord.go), [`internal/packload/forks.go`](../../internal/packload/forks.go), [`internal/packload/packtree.go`](../../internal/packload/packtree.go), [`internal/config/packresolve.go`](../../internal/config/packresolve.go), [`internal/cli/packupgrade.go`](../../internal/cli/packupgrade.go), plus unit tests in `internal/packload/`, `internal/config/`, and `internal/cli/` | `pkc1` | Add `Pack.Commit`, `PackTreeEntry.Commit` (`_pack-tree.json`), `Fork.PackCommit`, and runtime-only `Install.PackCommit`; hydrate `out.Pack.Commit = commit` in `config.ResolvePack` and `res.Commit` in `resolvePackForUpgrade`'s remote-ref branch; project through `PackTreePrograms` and `HonoredInstalls`; clear `PackCommit` on checkout override and prebuilt in `PackTreeResolve`. |
| [`internal/packdecl/packtree.go`](../../internal/packdecl/packtree.go), [`internal/packdecl/packtree_test.go`](../../internal/packdecl/packtree_test.go), [`internal/packload/packtree.go`](../../internal/packload/packtree.go), [`internal/packload/packtree_test.go`](../../internal/packload/packtree_test.go), [`internal/hostfloor/packtree_test.go`](../../internal/hostfloor/packtree_test.go), [`internal/cli/packtreeidentity_test.go`](../../internal/cli/packtreeidentity_test.go) | `pkc2` | Add `packdecl.PackTreeRecipeWithCommit(from, build, run, packCommit)`; wire `Fork.PackTreeRecipe()` and `Install.PackTreeRecipe()` to it; pin recipe sensitivity, local/copy-only/prebuilt/override invariance, `BuildCaches` exclusion, and `hostfloor.packTreePending` staleness detection. |
| [`internal/cli/packtreebuild.go`](../../internal/cli/packtreebuild.go), [`internal/cli/forkbuild.go`](../../internal/cli/forkbuild.go), [`internal/cli/gobuildbatch.go`](../../internal/cli/gobuildbatch.go), [`internal/cli/forkbuildbatch.go`](../../internal/cli/forkbuildbatch.go), [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go), plus unit tests in `internal/cli/packtreebuild_test.go`, `internal/cli/packtreemac_test.go`, `internal/cli/packbuild_test.go`, `internal/cli/packupgrade_test.go`, `internal/cli/forkbuildbatch_test.go`, `internal/cli/gobuildbatch_test.go`, `internal/cli/run/seal_test.go`, and `internal/cli/run/sealmacosuser_test.go` | `pkc3` | Export `YOLO_PACK_COMMIT` via `shquote.Quote` inside `packTreePlacementScriptFrom` and `renderBatchGoBuildScript` when `PackCommit != ""`; wire `b.Fork.PackCommit` through `b.buildLine()` / `b.buildLineFor(rt)`, `goBuildCandidate.PackCommit` (`goBuildBatchKey`), `buildGoBatch`, and `buildGoBatchForLaunch`; pin delivery across container, child-process, `macos-user`, batched Go, and `-ldflags "...$YOLO_PACK_COMMIT..."` singleton fallback paths, pin both sealed absence boundaries against inherited host/`env_sources`/pack `YOLO_PACK_COMMIT`, and pin cache-key miss on commit change. |
| [`docs/reference/pack-system.md`](../reference/pack-system.md), [`userguide/guides/packs-and-skills.md`](../../userguide/guides/packs-and-skills.md), [`userguide/reference/cli-reference.md`](../../userguide/reference/cli-reference.md) | `pkc4` | Document `YOLO_PACK_COMMIT` availability, unset origins, recipe cache-key sensitivity, and Go `-ldflags` usage; verify every modified Markdown file with `uvx vantage-check`. |

## Reuse

- **Shell quoting:** reuse `shquote.Quote` ([`internal/shquote`](../../internal/shquote)) for `export YOLO_PACK_COMMIT=<quoted>` in both `packTreePlacementScriptFrom` and `renderBatchGoBuildScript`.
- **Pack-tree record hydration:** reuse `WritePackTreeRecordForWorkspace` and `PackTreeEntry.ApplyNaming` ([`internal/packload/packtreerecord.go`](../../internal/packload/packtreerecord.go#L81-L161)) — every recorded-tree reader (`run/packtree.go`, `packupgrade.go`, `entrypoint/packsurfaces.go`, `configwhy.go`, `scopedrecord.go`) already calls `ApplyNaming`.
- **Runtime-only `Install` provenance:** mirror `PackRoot` (`json:"-"`, populated in [`Pack.HonoredInstalls`](../../internal/packload/packload.go#L1191-L1201)) for `PackCommit`.
- **Existing test harnesses:** reuse the fake-jail capture hooks in [`internal/cli/packtreebuild_test.go`](../../internal/cli/packtreebuild_test.go), [`internal/cli/packtreemac_test.go`](../../internal/cli/packtreemac_test.go), [`internal/cli/packbuild_test.go`](../../internal/cli/packbuild_test.go), [`internal/cli/packupgrade_test.go`](../../internal/cli/packupgrade_test.go), [`internal/cli/forkbuildbatch_test.go`](../../internal/cli/forkbuildbatch_test.go), [`internal/cli/run/seal_test.go`](../../internal/cli/run/seal_test.go), and [`internal/cli/run/sealmacosuser_test.go`](../../internal/cli/run/sealmacosuser_test.go) rather than inventing parallel mocks.

## Traps

- **Existing exact-string script assertions:** [`packtreebuild_test.go`](../../internal/cli/packtreebuild_test.go#L38), [`packtreemac_test.go`](../../internal/cli/packtreemac_test.go#L47-L92), and [`gobuildbatch_test.go`](../../internal/cli/gobuildbatch_test.go#L526) assert exact equality against `packTreePlacementScript(...)` / `packTreePlacementScriptFrom(...)` / `renderBatchGoBuildScript(...)` with no commit. Keep the output **byte-for-byte identical** when `packCommit == ""` (no `export`, no `unset`), and rely on + pin the sealed environment boundaries for absence.
- **Do not touch TCB paths:** `internal/macosuser/` and `internal/cli/run/packs.go` are in [`.github/CODEOWNERS`](../../.github/CODEOWNERS) (`internal/cli/run/seal_test.go` and `internal/cli/run/sealmacosuser_test.go` are not in `CODEOWNERS`). Because `config.ResolvePack` hydrates `out.Pack.Commit` after snapshot restore/staging and `macosuser.RunForkBuildAct` executes `seal.build` (= `b.buildLineFor("macos-user")`), neither TCB file needs any edit; `macosuser.BuildForkBuildPlan` can be exercised directly from `internal/cli/packtreemac_test.go`.
- **No snapshot format bump needed:** `internal/cli/run/packfastpath.go` stores staged files and `packstage.Result`, not `packload.Pack`. `config.ResolvePack` re-reads the manifest and hydrates `out.Pack.Commit` on both snapshot hits and misses.
- **Dev checkout override isolation (`BG-D19`/`BG-D20`):** When `programs.overrides.<bin>.path` is active, `run.ResolvePackTreeProgram` sets `f.Checkout` and calls `packload.PackTreeResolve`. `PackTreeResolve` must clear `f.PackCommit = ""` so a local checkout override never embeds or keys on the remote pack's commit SHA.
- **Remote-ref upgrade seam (`packupgrade.go:293-316`):** `resolvePackForUpgrade`'s raw `://` branch calls `store.Resolve(addr, name)` and currently builds `config.ResolvedPack{Pack: &packload.Pack{Name: name, Root: res.Root}}` without `res.Commit`. Copy `res.Commit` onto both `ResolvedPack.Commit` and `Pack.Commit` (and note `resolvedOrProblems` in [`internal/cli/checkdeps.go`](../../internal/cli/checkdeps.go#L500-L512) returns `res.Pack` untouched).
- **Batched Go builds with `$YOLO_PACK_COMMIT`:** `parseGoBuildCommand` ([`internal/cli/gobuildbatch.go`](../../internal/cli/gobuildbatch.go#L195-L207)) intentionally rejects expanding `$` in `-ldflags`, routing `go build -ldflags "-X main.commit=$YOLO_PACK_COMMIT" ...` to singleton builds (`BGB-D1`). Pin both: (1) an expanding `-ldflags "...$YOLO_PACK_COMMIT..."` falls back cleanly to singleton and delivers `YOLO_PACK_COMMIT`, and (2) non-expanding batched Go builds group by `PackCommit` (`goBuildBatchKey`) and still export `YOLO_PACK_COMMIT` in `renderBatchGoBuildScript`.
- **Test hygiene:** Use `filepath.EvalSymlinks(t.TempDir())` for Darwin symlink parity, write event-driven tests only (no sleeps), and run tests under `umask 022 && go run -mod=vendor ./tools/devgate leak-gate go test ...` (`scripts/tmp-leak-gate.py` was replaced by `tools/devgate`).
- **Out-of-fence `go-affected` sharded-package failures (trunk defect, do not widen task fences):** [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) (`go run -mod=vendor ./tools/devgate affected`) runs the six packages in [`shardedShortPackages`](../../tools/devgate/pkgshard.go#L21-L28) (`./internal/callbroker`, `./internal/cli`, `./internal/cli/check`, `./internal/cli/run`, `./internal/config`, `./internal/configmigrate`) by compiling `<tmp>/test.bin` outside `cmd/go`'s `go-build*/b*/<pkg>.test` work dir ([`runShardedShortPackage`](../../tools/devgate/pkgshard.go#L131-L145)) and invoking each shard under [`runLeakGateInDir`](../../tools/devgate/leakgate.go#L334-L442). Because [`testBinaryCacheDirFor`](../../internal/packload/embeddedcache.go#L275-L287) routes external test binaries to `$TMPDIR/yolo-test-embedded-packs-<euid>` ([`TestSharedCachePrefix`](../../internal/packload/embeddedcache.go#L218)) and test binaries intentionally leave cleanup of that shared base to the runner ([`releaseEmbeddedLocked`](../../internal/packload/embedded.go#L204-L220)), while `runLeakGateInDir` rejects every entry left in its private `TMPDIR`, sharded packages without package-wide `testtmp.Isolate()` (such as `internal/configmigrate` and `internal/callbroker`) can fail with `yolo-test-embedded-packs-*` leaks alongside unrelated `sleep 30` survivor leaks (`reapLinuxSurvivors`) in `internal/cli/run` and `internal/callbroker`. Those failures belong to a separate trunk/`devgate` fix lane — never widen `pkc1`–`pkc3`'s fences to touch `internal/cli/run` (outside `pkc3`'s named seal test files), `internal/callbroker`, `internal/configmigrate`, or `tools/devgate/`.

## Tasks

### Task pkc1: Propagate resolved pack commit provenance through `Pack`, `_pack-tree.json`, `Fork`, and `Install`

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** [`packload.Pack`](../../internal/packload/packload.go#L40-L193) gains `Commit string`; [`config.ResolvePack`](../../internal/config/packresolve.go#L550-L578) sets `out.Pack.Commit = commit` whenever `out.Pack != nil` (full resolved SHA for remote git, `git+file://`, and local-clone origin fallback; `""` for `file://`, active `local` clone working trees, embedded packs, and commit-less `StagedFrom`).
  - **c2:** [`resolvePackForUpgrade`](../../internal/cli/packupgrade.go#L293-L316)'s explicit remote-reference branch propagates `res.Commit` onto both `config.ResolvedPack.Commit` and `Pack.Commit`.
  - **c3:** [`packload.PackTreeEntry`](../../internal/packload/packtreerecord.go#L44-L77) gains `Commit string` (`json:"commit,omitempty"`); `WritePackTreeRecordForWorkspace` writes `entry.Commit = p.Commit`, and `PackTreeEntry.ApplyNaming` restores `p.Commit = e.Commit`, while existing `_pack-tree.json` files without `commit` continue to decode with `Commit == ""`.
  - **c4:** [`packload.Fork`](../../internal/packload/forks.go#L83-L167) gains `PackCommit string` populated from `p.Commit` in [`packload.PackTreePrograms`](../../internal/packload/packtree.go#L209-L231); `packdecl.Install` gains runtime-only `PackCommit string` (`json:"-"`, beside [`PackRoot`](../../internal/packdecl/packdecl.go#L513-L517)) populated from `p.Commit` in [`Pack.HonoredInstalls`](../../internal/packload/packload.go#L1191-L1201).
  - **c5:** [`packload.PackTreeResolve`](../../internal/packload/packtree.go#L125-L179) clears `f.PackCommit = ""` for `f.Checkout != ""` (dev override) and for prebuilt pins, while preserving `f.PackCommit` for normal pack-tree builds.
  - **c6:** Unit tests in `internal/config/`, `internal/packload/`, and `internal/cli/` pin every origin case in [`PKC-D1`](pack-build-commit-env.md#PKC-D1) and [`PKC-D2`](pack-build-commit-env.md#PKC-D2), including `_pack-tree.json` round-trip and backwards compatibility.
- **Settled, do not re-open:** [`PKC-D1`](pack-build-commit-env.md#PKC-D1), [`PKC-D2`](pack-build-commit-env.md#PKC-D2).
- **Tests first:** add failing unit tests for `ResolvePack` (`Pack.Commit` on git vs `file://` vs embedded vs working tree), `PackTreeEntry` round-trip, `PackTreePrograms` / `HonoredInstalls` / `PackTreeResolve` override clearing, and `resolvePackForUpgrade` remote-ref commit propagation; confirm red before editing production code.
- **Verify:** `umask 022 && go run -mod=vendor ./tools/devgate leak-gate go test -short -trimpath -race -timeout 120s ./internal/packdecl ./internal/packload ./internal/config ./internal/cli -run 'TestPackTree|TestResolvePack|TestPackUpgrade|TestHonoredInstalls|TestPackTreeRecord'`.
- **Fence & out-of-fence gate failures (designer's ruling, reversible by owner):** Keep the fence strictly as listed below — do **not** widen `pkc1` into `internal/cli/run`, `internal/callbroker`, `internal/configmigrate`, or `tools/devgate/`. Because `internal/cli` *is* in `pkc1`'s fence, isolate and verify any `internal/cli` assertion failure directly (e.g., `umask 022 && go run -mod=vendor ./tools/devgate leak-gate go test -short -trimpath ./internal/cli -run <failing-test>`) to confirm it is not a `pkc1` regression. If the `go-affected` offer check still fails only on out-of-fence packages (`internal/cli/run`, `internal/callbroker`, `internal/configmigrate`) due to the pre-existing sharded `yolo-test-embedded-packs-*` or `sleep 30` TMPDIR leak defects (or an unrelated base-SHA failure in `internal/cli` verified on the unchanged base), treat it per Precondition #4 as `OBSTACLE: trunk` (note that `go-affected` has `scope: "change"` and skips on an empty diff, so reproduce directly on the unchanged base SHA with `go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -trimpath -timeout=20m -- ./internal/configmigrate ./internal/callbroker ./internal/cli/run`) so a separate trunk/`devgate` lane owns those packages — do not edit out-of-fence files and do not escalate as `OBSTACLE: owner`.
- **Fence:** `internal/packdecl/packdecl.go`, `internal/packload/packload.go`, `internal/packload/packtreerecord.go`, `internal/packload/forks.go`, `internal/packload/packtree.go`, `internal/config/packresolve.go`, `internal/cli/packupgrade.go`, and their corresponding `*_test.go` files.
- **Commit:** `feat(packs): propagate resolved pack git commit through Pack, tree records, and program declarations`.

### Task pkc2: Add commit-sensitive `PackTreeRecipeWithCommit`

- **After:** `pkc1`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** [`internal/packdecl/packtree.go`](../../internal/packdecl/packtree.go#L221-L225) exports `PackTreeRecipeWithCommit(from, build, run, packCommit string) string`: returns `PackTreeRecipe(from, build, run)` (5-element JSON array) when `build == ""` or `packCommit == ""`, and `sha256(json(["pack-tree", PackTreeLayoutVersion, from, build, run, packCommit]))` (6-element JSON array) when both are non-empty.
  - **c2:** [`Fork.PackTreeRecipe()`](../../internal/packload/packtree.go#L54-L62) and [`Install.PackTreeRecipe()`](../../internal/packdecl/packtree.go#L285-L290) delegate to `PackTreeRecipeWithCommit(..., PackCommit)` while preserving `PackTreePrebuiltRecipe(f.Bin)` for prebuilts.
  - **c3:** Unit tests in `internal/packdecl/packtree_test.go`, `internal/packload/packtree_test.go`, `internal/hostfloor/packtree_test.go`, and `internal/cli/packtreeidentity_test.go` pin:
    - changing `packCommit` (`A` → `B`) changes `PackTreeRecipeWithCommit` and `forkBuild.id()` / `lockPath()`;
    - empty `packCommit` or empty `build` (copy-only) yields the exact legacy `PackTreeRecipe(from, build, run)`;
    - `IsPrebuilt()` and dev overrides (`Checkout != ""`) are invariant to pack commit;
    - `BuildCaches` additions still leave `PackTreeRecipe` unchanged (`CBC-D2`);
    - `hostfloor.Floor.packTreePending` detects a pack-commit change via `rec.Recipe != in.PackTreeRecipe()` / `d.Recipe`.
- **Settled, do not re-open:** [`PKC-D4`](pack-build-commit-env.md#PKC-D4).
- **Tests first:** add failing unit tests in `packtree_test.go`, `hostfloor/packtree_test.go`, and `packtreeidentity_test.go`; confirm red before editing production code.
- **Verify:** `umask 022 && go run -mod=vendor ./tools/devgate leak-gate go test -short -trimpath -race -timeout 120s ./internal/packdecl ./internal/packload ./internal/hostfloor ./internal/cli -run 'TestPackTree|TestPackTreeRecipe'`.
- **Fence:** `internal/packdecl/packtree.go`, `internal/packdecl/packtree_test.go`, `internal/packload/packtree.go`, `internal/packload/packtree_test.go`, `internal/hostfloor/packtree_test.go`, `internal/cli/packtreeidentity_test.go`.
- **Commit:** `feat(packdecl): key pack-tree build recipes on resolved pack commit`.

### Task pkc3: Export `YOLO_PACK_COMMIT` to pack-tree build commands and pin delivery, sealed absence, and cache-key sensitivity

- **After:** `pkc2`
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** [`packTreePlacementScriptFrom`](../../internal/cli/packtreebuild.go#L61-L69) (and [`packTreePlacementScript`](../../internal/cli/packtreebuild.go#L52-L54) / [`forkBuild.buildLine`](../../internal/cli/forkbuild.go#L435-L447) / [`buildLineFor`](../../internal/cli/forkbuild.go#L453-L458)) exports `YOLO_PACK_COMMIT` via `export YOLO_PACK_COMMIT=<shquote.Quote(packCommit)>` on its own line inside `{ ... }` before `<build>` whenever `packCommit != ""`, and leaves the script byte-for-byte unchanged when `packCommit == ""`.
  - **c2:** [`goBuildCandidate`](../../internal/cli/gobuildbatch.go#L42-L58) adds `PackCommit string` (populated from `b.Fork.PackCommit` in [`goBuildCandidateFor`](../../internal/cli/buildpool.go#L1202-L1216)) and includes it in [`goBuildBatchKey`](../../internal/cli/gobuildbatch.go#L494-L500); [`renderBatchGoBuildScript`](../../internal/cli/gobuildbatch.go#L599-L618) exports `YOLO_PACK_COMMIT` when `packCommit != ""`, and [`buildGoBatch`](../../internal/cli/forkbuildbatch.go#L211-L260) and [`buildGoBatchForLaunch`](../../internal/cli/buildpool.go#L1285-L1286) pass the batch's `PackCommit`.
  - **c3:** Unit tests in `internal/cli/` and `internal/cli/run/` pin:
    - container build argv (`forkBuildJailArgv(b.buildLineFor(""))`) and child-process argv (`forkBuildChildArgv`) deliver `export YOLO_PACK_COMMIT='<sha>'` before `<build>` when `PackCommit` is set, and omit it when empty (non-git local pack / dev override);
    - native Darwin build options (`macos-user` arm via `b.buildLineFor("macos-user")` / `packtreemac_test.go`) carry `export YOLO_PACK_COMMIT='<sha>'` inside `ForkBuildOptions.Build`;
    - actual bash execution of the rendered placement script under a clean environment (matching the sealed boundary) proves `$YOLO_PACK_COMMIT` and subprocess `printenv YOLO_PACK_COMMIT` observe `<sha>` when set and remain absent (`${YOLO_PACK_COMMIT+set}` empty) when `PackCommit == ""`;
    - **sealed absence on the container build path** (`internal/cli/run/seal_test.go`): assert `!sealedEnvAllowlist["YOLO_PACK_COMMIT"]`, and run `sealFixture.launch(t, true)` with `t.Setenv("YOLO_PACK_COMMIT", "stale-host-sha")` plus user `env_sources` and pack `[env]` setting `YOLO_PACK_COMMIT`, proving neither container `-e` flags nor `yolo-user-env.sh` carry `YOLO_PACK_COMMIT`;
    - **sealed absence on the `macos-user` build path** (`internal/cli/run/sealmacosuser_test.go` and `internal/cli/packtreemac_test.go`): with `t.Setenv("YOLO_PACK_COMMIT", "stale-host-sha")` and `env_sources` setting `YOLO_PACK_COMMIT`, prove `runSealedMacosUser` hands `MacosUserRun` a `seen.env` without `YOLO_PACK_COMMIT`, and prove `macosuser.BuildForkBuildPlan` for a commit-less pack-tree build crosses through `env -i`, carries no `YOLO_PACK_COMMIT` in `plan.DriverArgv`, and sets no `YOLO_PACK_COMMIT` in `plan.EnvFileContent`;
    - cache-key sensitivity end-to-end through `resolveForkBuild` / `buildFork` / `yolo pack build` / `yolo pack upgrade`: two commits with identical `from` tree digest produce distinct recipes, cause a cache miss on commit change (`A` → `B`), and hit on repeat at `B`;
    - Go batching: candidates with differing `PackCommit` do not batch together (`goBuildBatchKey`); non-expanding batched Go builds carry `YOLO_PACK_COMMIT`; a `go build -ldflags "-X main.commit=$YOLO_PACK_COMMIT" ...` command falls back to singleton (`BGB-D1`) and still delivers `YOLO_PACK_COMMIT`.
- **Settled, do not re-open:** [`PKC-D3`](pack-build-commit-env.md#PKC-D3), [`PKC-D5`](pack-build-commit-env.md#PKC-D5).
- **Tests first:** add failing unit tests in `packtreebuild_test.go`, `packtreemac_test.go`, `packbuild_test.go`, `packupgrade_test.go`, `gobuildbatch_test.go`, `forkbuildbatch_test.go`, `run/seal_test.go`, and `run/sealmacosuser_test.go`; confirm red before editing production code.
- **Verify:** `umask 022 && go run -mod=vendor ./tools/devgate leak-gate go test -short -trimpath -race -timeout 180s ./internal/cli ./internal/cli/run -run 'TestPackTree|TestPackBuild|TestPackUpgrade|TestGoBuildBatch|TestForkBuildBatch|TestBuildGoBatch|TestASealed'`.
- **Fence:** `internal/cli/packtreebuild.go`, `internal/cli/forkbuild.go`, `internal/cli/gobuildbatch.go`, `internal/cli/forkbuildbatch.go`, `internal/cli/buildpool.go`, their corresponding `*_test.go` files, `internal/cli/run/seal_test.go`, and `internal/cli/run/sealmacosuser_test.go`.
- **Commit:** `feat(cli): export YOLO_PACK_COMMIT to pack-tree build commands across container and macos-user builds`.

### Task pkc4: Document `YOLO_PACK_COMMIT` in pack build reference and user guide

- **After:** `pkc3`
- **Seat:** docs
- **Waits on questions:** none
- **Criteria:**
  - **c1:** [`docs/reference/pack-system.md`](../reference/pack-system.md) documents `YOLO_PACK_COMMIT` under pack-tree `[[program]]` builds (resolved git commit SHA for fetched git packs; unset/absent for local `file://` packs, active `local` clone working trees, embedded packs, and dev checkout overrides; included in `PackTreeRecipe` for `build != ""` pack-tree programs; excluded from copy-only, prebuilt, `BuildCaches`, and upstream forks; delivered identically on container and `macos-user` builds for `yolo pack build`, `yolo pack upgrade`, launch, and `yolo host`).
  - **c2:** [`userguide/guides/packs-and-skills.md`](../../userguide/guides/packs-and-skills.md) adds a concise pack-tree `[[program]]` example showing Go revision stamping with `YOLO_PACK_COMMIT` (`-ldflags "-X main.commit=${YOLO_PACK_COMMIT:-dev}"`).
  - **c3:** [`userguide/reference/cli-reference.md`](../../userguide/reference/cli-reference.md) notes `YOLO_PACK_COMMIT` under `yolo pack build` and `yolo pack upgrade`.
  - **c4:** Every edited Markdown document passes `uvx vantage-check <file>`.
- **Settled, do not re-open:** [`PKC-D6`](pack-build-commit-env.md#PKC-D6).
- **Tests first:** N/A (documentation-only task; verify with `uvx vantage-check`).
- **Verify:** `uvx vantage-check docs/reference/pack-system.md userguide/guides/packs-and-skills.md userguide/reference/cli-reference.md`.
- **Fence:** `docs/reference/pack-system.md`, `userguide/guides/packs-and-skills.md`, `userguide/reference/cli-reference.md`.
- **Commit:** `docs(packs): document YOLO_PACK_COMMIT build environment variable and recipe caching`.

## Ships with

- After `pkc1`–`pkc4` land and pass `just done` (and `uvx vantage-check` on all touched docs), advance [`pack-build-commit-env.md`](pack-build-commit-env.md) to `stage: BUILT` with commit SHA and measurement clause, and update [`docs/plans/roadmap.md`](../plans/roadmap.md).

## Don't

- Do not touch any [`.github/CODEOWNERS`](../../.github/CODEOWNERS) TCB path (`internal/macosuser/`, `internal/cli/run/packs.go`, etc.).
- Do not add fields to `entrypoint.BuildReceipt`.
- Do not invoke `git` on local `file://` packs, `local` clone working trees, or dev checkout overrides to fabricate `YOLO_PACK_COMMIT`.
- Do not key `BuildCaches` (`GOCACHE`, `GOMODCACHE`, `npm`/`pnpm`/`uv`) or upstream `via = "source"` forks on `YOLO_PACK_COMMIT`.
- Do not change `packTreePlacementScriptFrom` or `renderBatchGoBuildScript` output when `packCommit == ""`.
