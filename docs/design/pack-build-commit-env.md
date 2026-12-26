---
title: "Export YOLO_PACK_COMMIT to pack-tree program build commands and key artifact recipes on it"
date: 2026-12-26
status: accepted
stage: DECIDED
next: "Build Tasks pkc1 through pkc4 in pack-build-commit-env-plan.md"
tags: [design, packs, programs, pack-build, pack-upgrade, cache-key, env]
summary: "Propagate each resolved git pack's commit SHA through pack resolution and _pack-tree.json, export YOLO_PACK_COMMIT to via='pack' build commands across container and macos-user builds, enforce absence on commit-less builds via the sealed build environment boundaries, include non-empty pack commits in PackTreeRecipe for built programs, and document the contract."
vantage:
  status-chip: true
---

# Export `YOLO_PACK_COMMIT` to pack-tree program build commands and key artifact recipes on it

**Status:** 2026-12-26. Nothing built. Tree verified at `ff0b9a59a07290f519eefe1443f170e16d80bfdb`.

> **In short.** Staged pack-tree builds strip `.git`, so Go binaries built from a pack tree lose `vcs.revision`. Exporting the resolved pack git SHA as `YOLO_PACK_COMMIT` inside the pack-tree build script and folding it into `PackTreeRecipe` whenever a fetched pack runs a build command closes the gap across every backend without touching TCB paths or thrashing tool caches, while the existing sealed build boundaries guarantee `YOLO_PACK_COMMIT` stays absent whenever no resolved commit exists.

**Why it matters.** Go programs delivered via `[[program]]` (`via = "pack"`) cannot stamp their own git revision when built by `yolo pack build`, `yolo pack upgrade`, jail launch, or `yolo host`, and a subdirectory `from` whose bytes did not change between commits would otherwise serve a cached binary carrying the previous commit's revision.

**The shape.** Provenance flows once from `config.ResolvePack` into `packload.Pack.Commit` (persisted in `_pack-tree.json`), projects onto `packload.Fork.PackCommit` and `packdecl.Install.PackCommit`, exports `YOLO_PACK_COMMIT` inside `packTreePlacementScriptFrom` / `renderBatchGoBuildScript`, relies on and pins the existing sealed environment boundaries (`sealedChannel` + `sealedEnvAllowlist` for containers; `runSealedMacosUser` + `env -i` + sealed `SandboxEnv` for `macos-user`) to guarantee absence on commit-less builds, and enters `PackTreeRecipeWithCommit` only for non-empty commits on `build != ""` pack-tree programs.

**Cost.** Fetched git packs with a subdirectory `from` and a `build` command rebuild on pack-commit bumps even when files under `from` are unchanged, and existing fetched-pack capture entries rebuild once on upgrade to acquire commit-keyed recipes.

**Start at [§2](#2-design-decisions)** — the provenance, export, sealed-absence, and cache-key contract.

**Needs your ruling:** None.

**Reads with:** [`pack-build-commit-env-plan.md`](pack-build-commit-env-plan.md) (tree-grounded implementation plan for Tasks `pkc1`–`pkc4`), [`pack-buildable-programs.md`](pack-buildable-programs.md) (base pack-tree program identity and build placement), [`batched-go-fork-builds.md`](batched-go-fork-builds.md) (Go batching grammar and grouping contract), [`pack-system.md`](../reference/pack-system.md) (reference documentation to update).

---

## 1. Problem, terms, and scope

### 1.1 Why pack-tree builds lose VCS revision today

When `yolo` builds a pack-tree program (`[[program]]` with `via = "pack"` in `pack.toml` / `pack.json`), [`stagePackTreeSource`](../../internal/cli/packtreebuild.go#L87-L119) copies only the program's `from` directory while stripping `.git`, `.yolo`, `.yolo-pack-complete`, and `.yolo-tree-meta.json` ([`packTreeDigestSkip`](../../internal/packload/packtree.go#L240-L245)). Because the build working directory has no `.git` tree, Go's `runtime/debug.ReadBuildInfo()` omits `vcs.revision`, and `git rev-parse HEAD` cannot run inside the sealed build workspace.

The enclosing pack's resolved git commit SHA already exists at resolution time in [`config.ResolvedPack.Commit`](../../internal/config/packresolve.go#L127-L129), but three seams currently drop it before a build runs:

- [`config.ResolvePack`](../../internal/config/packresolve.go#L174-L176) (`resolvePack`, [`L378-L379`](../../internal/config/packresolve.go#L378-L379) and [`L550-L578`](../../internal/config/packresolve.go#L550-L578)) populates `out.Commit` without setting a commit field on `out.Pack`, so every caller that passes `*packload.Pack` — [`resolveStagedPack`](../../internal/cli/packbuild.go#L204-L213), [`resolveConfiguredPackForUpgrade`](../../internal/cli/packupgrade.go#L324-L338), [`floorStagePack`](../../internal/cli/hostfloorpacktree.go#L42-L55), and launch pack resolution — discards it.
- [`resolvePackForUpgrade`](../../internal/cli/packupgrade.go#L244-L319)'s explicit remote-reference branch ([`L293-L316`](../../internal/cli/packupgrade.go#L293-L316)) resolves `res, err := store.Resolve(addr, name)` and drops `res.Commit` when constructing `config.ResolvedPack`.
- [`PackTreeEntry`](../../internal/packload/packtreerecord.go#L44-L77) (`_pack-tree.json`) does not record a pack's commit SHA, so reloading a staged pack tree via [`ApplyNaming`](../../internal/packload/packtreerecord.go#L81-L88) cannot recover it.

In addition, [`PackTreeRecipe`](../../internal/packdecl/packtree.go#L221-L225) hashes only `["pack-tree", PackTreeLayoutVersion, from, build, run]` and [`forkBuild`](../../internal/cli/forkbuild.go#L339-L356) keys its revision solely on `PackTreeDigest(from)`. If a pack advances from commit `A` to commit `B` without modifying files inside a subdirectory `from`, the tree digest is unchanged and the capture store would serve the artifact compiled at commit `A` with stale embedded revision `A`.

### 1.2 Terms

- **Pack-tree program** (defined in [`pack-buildable-programs.md`](pack-buildable-programs.md)): a `[[program]]` contribution with `via = "pack"`, delivered from the pack's own staged tree (including repo-relative `from = "//..."` defined in [`pack-repo-relative-sources.md`](pack-repo-relative-sources.md)).
- **Pack commit** *(coined here)*: the full resolved git commit SHA of the enclosing pack repository recorded by `packsrc.Store` (`config.ResolvedPack.Commit`), never a branch name, tag label, or program tree digest. Empty (`""`) whenever the staged pack did not come from a pinned git commit.
- **Host build** (defined in [`pack-buildable-programs.md`](pack-buildable-programs.md)): an explicit or host-floor build targeting the host notch (`yolo pack build --setup <host-setup>`, `yolo host`, `yolo host apply`). On Linux this runs inside a sealed Linux container build jail; on macOS it runs under the native `macos-user` Seatbelt build act ([`packBuildRuntime`](../../internal/cli/packbuild.go#L107-L124)). Arbitrary pack build commands never execute directly in the caller's unsandboxed host shell; every production pack-tree build command executes through [`runCaptureJail`](../../internal/cli/capturehost.go#L818-L855) with a non-nil `seal`, setting `opts.Sealed = true`.

### 1.3 Scope and non-goals

In scope (from operator request `YOLO-JAIL-167`):

- Propagating the pack commit from pack resolution and `_pack-tree.json` to all pack-tree program build callers (`yolo pack build`, `yolo pack upgrade`, jail launch build pool, and host floor).
- Exporting `YOLO_PACK_COMMIT` into the build environment of `via = "pack"` program build commands across container build jails (`podman`, `docker`, `apple-container`) and native macOS (`macos-user`) builds, for both singleton and batched Go builds, while pinning the sealed environment boundaries that keep `YOLO_PACK_COMMIT` absent when no resolved commit exists.
- Keying the capture-store build recipe on non-empty pack commits for built pack-tree programs (`build != ""`) while leaving unaffected caches invariant.
- Updating pack build reference and user-guide documentation and adding unit tests pinning delivery, sealed absence on commit-less builds, and cache-key sensitivity.

Out of scope:

- Exporting `YOLO_PACK_COMMIT` to upstream fork builds (`via = "source"` / `fork_of`), which clone an external upstream repository at its own pinned commit and must remain pack-agnostic under `FBD-D1`.
- Invoking `git` against `file://` local packs, `local` clone working trees, or user dev checkout overrides (`programs.overrides.<bin>.path`, prohibited by `BG-D20`).
- Adding new fields to `entrypoint.BuildReceipt` (unrequested; `PackTreeRecipeWithCommit` already binds the pack commit into `BuildReceipt.Recipe`).
- Changing `parseGoBuildCommand`'s conservative shell-expansion grammar (`BGB-D1` in [`batched-go-fork-builds.md`](batched-go-fork-builds.md)) or keying intermediate tool caches (`BuildCaches`, excluded from recipes by `CBC-D2` in [`circleci-style-build-caches.md`](circleci-style-build-caches.md)).
- Modifying TCB-owned paths in [`.github/CODEOWNERS`](../../.github/CODEOWNERS) (specifically `internal/macosuser/` and `internal/cli/run/packs.go`).

---

## 2. Design decisions

Every decision below is either directly specified by operator request `YOLO-JAIL-167` or a **designer's decision (reversible by owner)** constrained by standing rulings (`BG-D1`–`BG-D20`, `FP-D9`, `FP-D24`, `FBD-D1`, `CBC-D2`, `BGB-D1`, `BGB-D2`).

### 2.1 `PKC-D1`: Pack commit provenance rules by pack origin

*Designer's decision (reversible by owner), following operator request `YOLO-JAIL-167` and `BG-D19`/`BG-D20`.*

`YOLO_PACK_COMMIT` carries the exact full resolved commit SHA from `packsrc.Resolved.Commit` whenever the build compiles bytes from a resolved git pack checkout, and is **unset** (absent from the build environment — never exported as an empty string, never inherited from the caller's host shell or user/pack env config, and never guessed by running `git` on disk) in every other case:

| Pack / build origin | `Pack.Commit` | `YOLO_PACK_COMMIT` exported? | Rationale |
| :--- | :--- | :--- | :--- |
| Remote git pack (`git+https://`, `git+ssh://`, GitHub shorthand, `[pack_sources]` handle) | Full resolved SHA (`res.Commit`) | Yes (`<sha>`) | Pinned fetched checkout in `packsrc.Store` |
| Local git repo pack (`git+file://`) | Full resolved SHA (`res.Commit`) | Yes (`<sha>`) | `KindGit` resolved checkout in `packsrc.Store` |
| Local clone fell back to origin (`WorkingTree == nil`, `WorkingTreeFallback != ""`) | Origin's resolved SHA (`res.Commit`) | Yes (`<sha>`) | Origin's fetched checkout is what was staged |
| Non-git local directory (`file://`, `{ local = "..." }`) | `""` | No (unset) | On-disk working files; no resolved git commit |
| Active `local` clone working tree (`WorkingTree != nil`) | `""` | No (unset) | Working-tree snapshot may contain uncommitted/untracked edits; `ResolvePack` deliberately leaves `Commit` empty |
| Embedded official pack | `""` | No (unset) | Shipped inside `yolo` binary; no pack git repo |
| Dev checkout override (`programs.overrides.<bin>.path`, `f.Checkout != ""`) | Cleared to `""` on resolved `Fork` | No (unset) | Builds user's local checkout (`BG-D19`), not the pack commit; invoking `git` on an agent-writable checkout is forbidden (`BG-D20`) |
| Copy-only (`build == ""`) or `prebuilt` artifact | Ignored (no build command runs) | N/A | No build shell runs (`BG-D5`, `BG-D7`) |
| Staged fallback without recorded commit (`StagedFrom != ""`, older `_pack-tree.json`) | `""` | No (unset) | Absent provenance degrades to unset rather than failing or guessing |

When unset, leaving `YOLO_PACK_COMMIT` absent from the environment rather than exporting `YOLO_PACK_COMMIT=""` ensures shell idioms (`${YOLO_PACK_COMMIT:-dev}`) and programmatic presence checks (`os.LookupEnv("YOLO_PACK_COMMIT")`) both work cleanly, and keeps build scripts for local/override builds byte-for-byte identical to today. Absence is enforced by the sealed build environment boundaries documented and pinned in [`PKC-D3`](#23-pkc-d3-export-yolo_pack_commit-inside-the-pack-tree-build-script-and-pin-the-sealed-absence-boundaries).

### 2.2 `PKC-D2`: Single provenance path through `Pack.Commit` and `_pack-tree.json`

*Designer's decision (reversible by owner).*

Provenance flows through one typed field on each layer instead of threading parallel commit maps through every CLI caller:

1. [`packload.Pack`](../../internal/packload/packload.go#L40-L193) gains `Commit string` (non-manifest per-load provenance, alongside `SourceRoot`, `Official`, `Local`, and `WorkingTreeDigest`).
2. [`config.ResolvePack`](../../internal/config/packresolve.go#L550-L578) sets `out.Pack.Commit = commit` whenever `out.Pack != nil`. Because launch snapshots ([`internal/cli/run/packfastpath.go`](../../internal/cli/run/packfastpath.go#L50-L121)) cache staged bytes and `packstage.Result` rather than serialized `Pack` structs, `ResolvePack` hydrates `out.Pack.Commit` on both snapshot hits and misses with no snapshot format bump required.
3. [`resolvePackForUpgrade`](../../internal/cli/packupgrade.go#L293-L316)'s explicit remote-reference branch copies `res.Commit` onto both `config.ResolvedPack.Commit` and `Pack.Commit`.
4. [`packload.PackTreeEntry`](../../internal/packload/packtreerecord.go#L44-L77) gains `Commit string` (`json:"commit,omitempty"`). [`WritePackTreeRecordForWorkspace`](../../internal/packload/packtreerecord.go#L104-L161) writes `entry.Commit = p.Commit`, and [`PackTreeEntry.ApplyNaming`](../../internal/packload/packtreerecord.go#L81-L88) restores `p.Commit = e.Commit`. Existing `_pack-tree.json` files without `commit` decode cleanly with `Commit == ""`.
5. [`packload.PackTreePrograms`](../../internal/packload/packtree.go#L209-L231) copies `PackCommit: p.Commit` onto [`packload.Fork`](../../internal/packload/forks.go#L83-L167), and [`Pack.HonoredInstalls`](../../internal/packload/packload.go#L1191-L1201) copies `PackCommit: p.Commit` onto `packdecl.Install` (runtime-only `json:"-"` field beside [`PackRoot`](../../internal/packdecl/packdecl.go#L513-L517)).
6. [`packload.PackTreeResolve`](../../internal/packload/packtree.go#L125-L179) clears `f.PackCommit = ""` whenever `f.Checkout != ""` (dev checkout override) or when selecting the `prebuilt` rung.

All four pack-tree build callers (`yolo pack build`, `yolo pack upgrade`, jail launch `packTreePins` / `buildpool`, and host floor `floorPackTree`) automatically see the identical `PackCommit` and compute the identical capture key.

### 2.3 `PKC-D3`: Export `YOLO_PACK_COMMIT` inside the pack-tree build script and pin the sealed absence boundaries

*Designer's decision (reversible by owner), relying on and pinning the existing sealed build boundaries (`FP-D9`, `FP-D24`).*

`YOLO_PACK_COMMIT` is exported by the pure script renderer [`packTreePlacementScriptFrom`](../../internal/cli/packtreebuild.go#L61-L69) (and [`renderBatchGoBuildScript`](../../internal/cli/gobuildbatch.go#L599-L618) for batched Go builds) rather than by adding backend-specific `-e` / `SandboxEnv` / child-argv plumbing:

- When `packCommit == ""`, `packTreePlacementScriptFrom` emits the exact placement script it emits today (zero behavior or string change for local, embedded, and override builds).
- When `packCommit != ""`, `packTreePlacementScriptFrom` inserts `export YOLO_PACK_COMMIT=<shquote.Quote(packCommit)>` on its own line immediately inside the `{ ... }` command group, before `<build>`:

```sh
d="$HOME"/'<dir>' && mkdir -p "$d" && cp -a '<src>'/. "$d"/ && cd "$d" && : > '<started>' && {
export YOLO_PACK_COMMIT='<packCommit>'
<build>
} && test -f "$d"/'<run>' && chmod +x "$d"/'<run>' && mkdir -p "$HOME"/.local/bin && ln -sfn '<target>' "$HOME"/'<link>'
```

- For batched Go builds ([`renderBatchGoBuildScript`](../../internal/cli/gobuildbatch.go#L599-L618)), when `packCommit != ""`, the rendered command prepends `export YOLO_PACK_COMMIT=<shquote.Quote(packCommit)> && ` before `cd <modroot> && ... go build ...` (and leaves the command byte-for-byte unchanged when `packCommit == ""`, including for all upstream `via = "source"` Go batches).

**Why omitting the export guarantees `YOLO_PACK_COMMIT` is absent on commit-less builds (both build paths):**

Every production pack-tree build command — across `yolo pack build` (including `--setup <host-setup>`), `yolo pack upgrade`, jail launch (`forkBuildChild` → `runForkBuildJail`), `yolo host` / `yolo host apply`, and batched Go builds (`buildGoBatch`) — executes through [`runCaptureJail`](../../internal/cli/capturehost.go#L818-L855) with a non-nil `seal`, which sets `opts.Sealed = true`:

1. **Container build jails (`podman`, `docker`, `apple-container`):** Under `opts.Sealed = true`, `opts.launchChannel` returns [`sealedChannel`](../../internal/cli/run/seal.go#L168-L183), which withholds all host `env_sources`, user env, and pack `[env]` declarations (so `yolo-user-env.sh` contains no `YOLO_PACK_COMMIT`). Container runtimes do not inherit unlisted host environment variables, the checked-in base image environment ([`flake.nix`](../../flake.nix#L2063-L2079)) defines no `YOLO_PACK_COMMIT`, and generated container `-e` flags are pinned by the test allowlist [`sealedEnvAllowlist`](../../internal/cli/run/seal_test.go#L37-L54), which excludes `YOLO_PACK_COMMIT`. [`forkBuildJailArgv`](../../internal/cli/forkbuild.go#L1999-L2012) runs non-login, non-interactive `bash -c <script>`.
2. **Native macOS / host builds (`macos-user`):** Under `opts.Sealed = true`, [`runSealedMacosUser`](../../internal/cli/run/seal.go#L468-L519) exits above all host-crossing sites and passes `sealedChannel`'s empty wire tables as `ForkBuildOptions.SandboxEnv` (withholding all host `env_sources` and pack `[env]`). [`macosuser.BuildForkBuildPlan`](../../internal/macosuser/capture.go#L1671-L1718) → [`buildDriverArgv`](../../internal/macosuser/capture.go#L1795-L1812) crosses via `runAs.Argv(false, "-i")` (`/usr/bin/env -i`, wiping the entire inherited host environment), re-adds only the closed fixed list in [`sandboxEnvPairs`](../../internal/macosuser/macosuser.go#L1712-L1752), and loads `plan.EnvFileContent` via `ExecWithEnvFile` (composed solely from sealed `SandboxEnv` and the darwin Nix floor's `Darwin.Env`, which `darwinpkg.ProfilePaths` populates only with `PKG_CONFIG_PATH`), then invokes non-login, non-interactive `/bin/bash -c <script>`.

Because both build paths start from a sealed environment that excludes `YOLO_PACK_COMMIT`, a commit-less build cannot inherit a host, `env_sources`, or pack-declared `YOLO_PACK_COMMIT` that its cache key does not track. Both boundaries are explicitly pinned by unit tests in Task `pkc3` (injecting a stale host `YOLO_PACK_COMMIT` and config `env_sources` / pack `[env]` `YOLO_PACK_COMMIT` into both sealed launch paths).

Why script-level export beats container-flag / `SandboxEnv` plumbing:

- **Backend parity by construction:** Container builds ([`forkBuildJailArgv`](../../internal/cli/forkbuild.go#L1999-L2012)), launch child-process builds ([`forkBuildChildArgv`](../../internal/cli/forkbuildchild.go#L109-L143)), and native Darwin Seatbelt builds ([`macosuser.BuildForkBuildPlan`](../../internal/macosuser/capture.go#L1671-L1718)) all execute `b.buildLineFor(rt)` through `bash -c`. Exporting inside the placement script reaches every backend identically, with no new `fork-build-jail` CLI flag and **zero edits to TCB-owned `internal/macosuser/`**.
- **Full shell and subprocess visibility:** Because `export YOLO_PACK_COMMIT=...` runs on a dedicated line before `<build>`, both bash variable expansion (`go build -ldflags "-X main.commit=$YOLO_PACK_COMMIT" ...`), compound commands (`cd sub && ...`, pipelines, trailing `# comments`), and subprocesses (`make`, `./scripts/build.sh`, `go generate`, `build.rs`) observe the exported variable.
- **Injection-safe:** Every value is shell-quoted through `shquote.Quote` (per repository safety invariant).
- **Minimal blast radius:** Neither `capture-run` nor jail boot receives `YOLO_PACK_COMMIT`; only the pack program's build command does.

### 2.4 `PKC-D4`: Include non-empty `PackCommit` in `PackTreeRecipe` for built programs only

*Designer's decision (reversible by owner), following operator request `YOLO-JAIL-167`, `BG-D3`, and `CBC-D2`.*

Extend [`internal/packdecl/packtree.go`](../../internal/packdecl/packtree.go#L221-L225) with `PackTreeRecipeWithCommit(from, build, run, packCommit string) string`:

- When `build == ""` or `packCommit == ""`: returns `PackTreeRecipe(from, build, run)` = `sha256(json(["pack-tree", PackTreeLayoutVersion, from, build, run]))` (5-element canonical JSON array, identical to today).
- When `build != ""` and `packCommit != ""`: returns `sha256(json(["pack-tree", PackTreeLayoutVersion, from, build, run, packCommit]))` (6-element canonical JSON array, guaranteed disjoint from the 5-element commit-less recipe and from every fork/tree/prebuilt recipe).

`Fork.PackTreeRecipe()` and `Install.PackTreeRecipe()` delegate to `PackTreeRecipeWithCommit(..., PackCommit)` (while `Fork.PackTreeRecipe()` continues to return `PackTreePrebuiltRecipe(f.Bin)` for prebuilts).

Why `PackCommit` belongs in **recipe** (unconditionally when `build != "" && packCommit != ""`), and nowhere else:

- **Soundness over lexical guessing:** A build command such as `build = "make"` or `build = "./scripts/build.sh"` or a Cargo `build.rs` can read `YOLO_PACK_COMMIT` without the manifest's `build` string mentioning `"YOLO_PACK_COMMIT"`. Lexical scanning of `build` would silently serve stale embedded revisions across commit bumps — violating both the request's invariant and the repository's fail-closed rule.
- **Preserves `revision` as `PackTreeDigest`:** `b.Commit` remains the 64-hex source-tree digest, so [`stagePackTreeSource`](../../internal/cli/packtreebuild.go#L87-L119)'s byte-integrity verification (`got != digest`), `yolo pack build` output (`tree digest <shortSHA>`), and `hostfloor` version strings (`tree <shortSHA>`) stay accurate and unchanged.
- **Automatic end-to-end cache sensitivity:** Every lookup and lock already keys on `b.recipe()`: [`resolveForkBuild`](../../internal/cli/capturematerialize.go#L632-L634), [`forkBuild.id()`](../../internal/cli/forkbuild.go#L421-L429), [`forkBuild.lockPath()`](../../internal/cli/forkbuild.go#L474-L476), `entrypoint.BuildReceipt.Recipe`, and [`hostfloor.Floor.packTreePending`](../../internal/hostfloor/packtree.go#L211-L228) (including its pre-resolution fallback on `in.PackTreeRecipe()`).
- **Appropriate exclusions:** Copy-only (`build == ""`), prebuilt (`IsPrebuilt()`), non-git/local/override/embedded (`packCommit == ""`), upstream forks (`via = "source"`), and intermediate acceleration caches (`BuildCaches` / persistent `GOCACHE`/`GOMODCACHE`, per `CBC-D2`) are completely unaffected.

### 2.5 `PKC-D5`: Go batching compatibility (`gobuildbatch`)

*Designer's decision (reversible by owner), preserving `BGB-D1` and `BGB-D2`.*

- Add `PackCommit string` to [`goBuildCandidate`](../../internal/cli/gobuildbatch.go#L42-L58) (populated from `b.Fork.PackCommit` in [`goBuildCandidateFor`](../../internal/cli/buildpool.go#L1202-L1216)) and include it in [`goBuildBatchKey`](../../internal/cli/gobuildbatch.go#L494-L500), so two builds with different pack commits can never share a batch jail.
- Propagate `PackCommit` from `members[remaining[0]].Build.Fork.PackCommit` into [`renderBatchGoBuildScript`](../../internal/cli/gobuildbatch.go#L599-L618) (in both [`buildGoBatch`](../../internal/cli/forkbuildbatch.go#L211-L260) and [`buildGoBatchForLaunch`](../../internal/cli/buildpool.go#L1285-L1286)'s report line), so batched Go builds of a fetched pack also export `YOLO_PACK_COMMIT`.
- Keep [`parseGoBuildCommand`](../../internal/cli/gobuildbatch.go#L75-L241)'s existing `BGB-D1` rejection of expanding `$` tokens in flags unchanged: a build command such as `go build -ldflags "-X main.commit=$YOLO_PACK_COMMIT" -o bin/tool ./cmd/tool` cleanly falls back to the ordinary singleton build path (no error, no warning), where `bash -c` expands `$YOLO_PACK_COMMIT` inside `packTreePlacementScriptFrom`.

### 2.6 `PKC-D6`: Documentation surface

*From operator request `YOLO-JAIL-167`.*

Document `YOLO_PACK_COMMIT` (value semantics, unset cases, recipe cache-key sensitivity, and a Go `-ldflags` example) in:

- [`docs/reference/pack-system.md`](../reference/pack-system.md) (authoritative pack-tree `[[program]]` build contract, `yolo pack build`, and `yolo pack upgrade`).
- [`userguide/guides/packs-and-skills.md`](../../userguide/guides/packs-and-skills.md) (pack-tree `[[program]]` build guidance with `YOLO_PACK_COMMIT`).
- [`userguide/reference/cli-reference.md`](../../userguide/reference/cli-reference.md) (`yolo pack build` / `yolo pack upgrade` build environment summary).

---

## 3. Architecture: pure planning, effectful shell, and one-writer boundaries

| Layer | Pure decision | Effectful shell | Single writer / owner |
| :--- | :--- | :--- | :--- |
| Pack provenance | `packsrc.Resolved.Commit` → `Pack.Commit`; `PackTreeResolve` clears `PackCommit` for `Checkout != ""` and `IsPrebuilt()` | `config.ResolvePack`, `resolvePackForUpgrade`, `WritePackTreeRecordForWorkspace` / `ApplyNaming` | `config.ResolvePack` owns fresh resolution; `packload.WritePackTreeRecordForWorkspace` owns `_pack-tree.json` writes |
| Artifact identity | `packdecl.PackTreeRecipeWithCommit(from, build, run, packCommit)`; `goBuildBatchKey(c)` | `resolveForkBuild`, `forkBuild.lockPath()`, `hostfloor.Floor.packTreePending` | `internal/packdecl/packtree.go` is the sole canonical recipe definition |
| Build command rendering & environment boundary | `packTreePlacementScriptFrom(src, bin, run, build, packCommit)` and `renderBatchGoBuildScript(..., packCommit)`; sealed env boundaries (`sealedChannel` + `sealedEnvAllowlist`; `runSealedMacosUser` + `env -i` + sealed `SandboxEnv`) guarantee absence when `packCommit == ""` | `runCaptureJail` (`opts.Sealed = true`), `forkBuildRunJail`, `forkBuildChild`, `macosuser.RunForkBuildAct` (unchanged) | `internal/cli/packtreebuild.go` owns singleton pack-tree script rendering; `internal/cli/gobuildbatch.go` owns batch Go script rendering; `internal/cli/run/seal.go` and `internal/macosuser/capture.go` own the sealed boundaries |

### 3.1 Degenerate inputs, failure paths, concurrency, and existing state

- **Degenerate inputs:** Empty `packCommit` (`""`) or empty `build` (`""`) collapses `PackTreeRecipeWithCommit` to `PackTreeRecipe` and omits `export YOLO_PACK_COMMIT=...` from the script (with absence guaranteed by the sealed container and `macos-user` environment boundaries). Non-hex or whitespace characters (possible only in synthetic tests) are safely shell-quoted by `shquote.Quote` and never split or inject shell commands.
- **Failure paths:** This feature introduces no new network calls, git subprocesses, or hard refusals. If a staged tree record (`_pack-tree.json`) predates this change and omits `commit`, `Pack.Commit` defaults to `""`, `YOLO_PACK_COMMIT` is unset inside the sealed build environment, and `PackTreeRecipeWithCommit` matches the existing commit-less recipe cleanly.
- **Concurrency and ordering:** Per-build locking uses [`contentBuildID`](../../internal/cli/forkbuild.go#L481-L483) (`bin`, `source`, `revision`, `recipe`, `platform`). Because `recipe` now binds `PackCommit`, concurrent builds of the same pack program at two different commits take distinct content locks and stage in distinct workspaces (`buildID`), while concurrent builds at the same commit serialize and share the admitted entry as today.
- **Existing state on upgrade:** Existing capture entries for non-git local packs, embedded packs, dev overrides, copy-only programs, and prebuilts retain identical recipes and stay warm. Existing capture entries for fetched git pack programs with `build != ""` were built with `YOLO_PACK_COMMIT` unset under the 5-element recipe; on first build/launch/upgrade after updating `yolo`, they miss once, rebuild with `YOLO_PACK_COMMIT` exported, and admit under the 6-element commit-keyed recipe. Old entries are reclaimed by existing capture GC (`yolo prune`).
- **Forbidden behavior:**
  - Never run `git` against a local `file://` pack directory, a `local` clone working tree, or a `programs.overrides.<bin>.path` checkout to synthesize `YOLO_PACK_COMMIT`.
  - Never export a remote pack's `Commit` when building a user's `programs.overrides.<bin>.path` checkout.
  - Never export `YOLO_PACK_COMMIT=""` (empty string) or let an inherited host/`env_sources`/pack `YOLO_PACK_COMMIT` cross into a commit-less build; leave it absent across both sealed build paths.
  - Never include `PackCommit` in `BuildCaches` keys, persistent tool cache paths, or upstream `via = "source"` fork recipes.
  - Never edit TCB-owned paths in [`.github/CODEOWNERS`](../../.github/CODEOWNERS) to deliver this feature.

---

## 4. What done looks like

1. A fetched git pack declaring a `[[program]]` (`via = "pack"`) with `build = "go build -ldflags \"-X main.commit=$YOLO_PACK_COMMIT\" -o bin/tool ./cmd/tool"` embeds the exact resolved pack git SHA when built via `yolo pack build`, `yolo pack upgrade`, jail launch, or `yolo host`, on both Linux container builds and macOS `macos-user` builds.
2. Advancing the pack repository from commit `A` to commit `B` without changing files under `from` causes a cache miss and rebuilds with `YOLO_PACK_COMMIT=B`; rebuilding at commit `B` again hits the capture cache.
3. Non-git local packs (`file://`), active `local` clone working trees, embedded packs, and `programs.overrides.<bin>.path` dev checkouts leave `YOLO_PACK_COMMIT` absent inside both sealed build paths (even when `YOLO_PACK_COMMIT` is set in the caller's host shell, user `env_sources`, or pack `[env]`) and keep the exact 5-element `PackTreeRecipe` hash.
4. Copy-only (`build == ""`), `prebuilt`, and `via = "source"` fork programs keep their existing recipes unchanged, and `BuildCaches` keys remain independent of `PackCommit`.
5. Reference and user-guide pack build docs accurately document `YOLO_PACK_COMMIT` and pass `uvx vantage-check`.

---

## 5. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="PKC-D1"></a>`PKC-D1` | **Designer's decision (reversible by owner), following operator request `YOLO-JAIL-167`:** Export `YOLO_PACK_COMMIT` with the exact full resolved git SHA (`packsrc.Resolved.Commit`) for fetched git packs (`git+https://`, `git+ssh://`, `git+file://`, handles, and origin fallback); keep `YOLO_PACK_COMMIT` unset (absent from the build environment) for `file://` local packs, active `local` clone working trees, embedded packs, dev checkout overrides (`BG-D19`/`BG-D20`), and commit-less staged fallbacks. | 2026-12-26 | [§2.1](#21-pkc-d1-pack-commit-provenance-rules-by-pack-origin) | Not yet |
| <a id="PKC-D2"></a>`PKC-D2` | **Designer's decision (reversible by owner):** Carry resolved pack commit on `packload.Pack.Commit` (hydrated by `config.ResolvePack` and `resolvePackForUpgrade`), persist in `packload.PackTreeEntry.Commit` (`_pack-tree.json`, restored by `ApplyNaming`), project onto `packload.Fork.PackCommit` and runtime-only `packdecl.Install.PackCommit`, and clear on checkout override / prebuilt in `PackTreeResolve`. | 2026-12-26 | [§2.2](#22-pkc-d2-single-provenance-path-through-packcommit-and-_pack-treejson) | Not yet |
| <a id="PKC-D3"></a>`PKC-D3` | **Designer's decision (reversible by owner):** Export `YOLO_PACK_COMMIT` via `shquote.Quote` inside `packTreePlacementScriptFrom` (and `renderBatchGoBuildScript` for batched Go builds) when non-empty; keep commit-less scripts byte-for-byte unchanged and pin the existing sealed build environment boundaries (`sealedChannel` + `sealedEnvAllowlist` on containers; `runSealedMacosUser` + `env -i` + sealed `SandboxEnv` on `macos-user`) so commit-less builds cannot inherit `YOLO_PACK_COMMIT`. Delivers container, launch-child, and `macos-user` parity with zero TCB edits. | 2026-12-26 | [§2.3](#23-pkc-d3-export-yolo_pack_commit-inside-the-pack-tree-build-script-and-pin-the-sealed-absence-boundaries) | Not yet |
| <a id="PKC-D4"></a>`PKC-D4` | **Designer's decision (reversible by owner), following operator request `YOLO-JAIL-167`:** Add `packdecl.PackTreeRecipeWithCommit(from, build, run, packCommit)` hashing the 6-element canonical JSON array when `build != "" && packCommit != ""` and collapsing to the 5-element `PackTreeRecipe` otherwise. Excludes copy-only, prebuilts, non-git/local/override/embedded builds, upstream forks (`FBD-D1`), and `BuildCaches` (`CBC-D2`). | 2026-12-26 | [§2.4](#24-pkc-d4-include-non-empty-packcommit-in-packtreerecipe-for-built-programs-only) | Not yet |
| <a id="PKC-D5"></a>`PKC-D5` | **Designer's decision (reversible by owner):** Include `PackCommit` in `goBuildCandidate` / `goBuildBatchKey` and `renderBatchGoBuildScript`; retain `BGB-D1`'s conservative singleton fallback for expanding `$YOLO_PACK_COMMIT` expressions in `go build` flags. | 2026-12-26 | [§2.5](#25-pkc-d5-go-batching-compatibility-gobuildbatch) | Not yet |
| <a id="PKC-D6"></a>`PKC-D6` | **From operator request `YOLO-JAIL-167`:** Document `YOLO_PACK_COMMIT` delivery, unset cases, and recipe cache-key behavior in [`docs/reference/pack-system.md`](../reference/pack-system.md), [`userguide/guides/packs-and-skills.md`](../../userguide/guides/packs-and-skills.md), and [`userguide/reference/cli-reference.md`](../../userguide/reference/cli-reference.md). | 2026-12-26 | [§2.6](#26-pkc-d6-documentation-surface) | Not yet |
