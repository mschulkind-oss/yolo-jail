---
title: "Pack files and programs from canonical repo paths, without pack-sync mirrors"
status: accepted
stage: DECIDED
next: "Build Tasks rsm1 through rsm5 in pack-repo-relative-sources-plan.md"
vantage:
  status-chip: true
---

# Pack files and programs from canonical repo paths, without pack-sync mirrors

**Status:** 2026-12-25. Core slices built; closing diagnostic wording, validation/confinement hardening, store/clone edge cases, and CLI lint/footprint support remain. Evidence verified at `5748604fa`.

> **In short.** Subdirectory packs can reference canonical repository files and pack-built programs directly from their repository root and materialize only those declared paths into a self-contained `.yolo-repo-sources/` subtree of the staged pack, eliminating byte-for-byte `pack-sync` mirrors without weakening confinement or checking out whole monorepos.

**Why it matters.** Without repo-relative sources, every `[[files]]` and `[[program]]` (`via = "pack"`) source path must live inside the pack's own subdirectory, forcing repositories to maintain duplicate mirrored trees or symlinks that fetched packs and `local` Git clones refuse.

**The shape.** A pure manifest source-root parser and planner in `internal/packdecl` feed one effectful materializer per pack origin that copies only declared repo-relative paths into `.yolo-repo-sources/<path>` inside the staged pack tree, honoring each origin's standing symlink and confinement rules.

**Cost.** Adds a repo-relative `from = "//..."` spelling to `[[files]]` and `[[program]]` (`via = "pack"`), a commit-plus-pathset checkout key for fetched Git packs that use it, `v2` staging-format versions on launch and host-process pack snapshots (both already live at `5748604fa`), and automatic process-snapshot staging when `ResolvePack` reads a pack with repo-relative sources (already live).

**Start at [§2](#2-pure-vs-effectful-architecture-and-one-writer-rules)** — the unified staged layout makes every backend, attach, and nested launch work without dual-path renderers.

**Reads with:** [`pack-repo-relative-sources-plan.md`](pack-repo-relative-sources-plan.md) (closing implementation plan — Tasks `rsm1`–`rsm5`), [`item-idea-8e8368206f.txt`](../intake/item-idea-8e8368206f.txt) (verbatim saved idea), [`pack-system.md`](../reference/pack-system.md) (manifest model and staging), [`local-pack-clones.md`](../reference/local-pack-clones.md) (`LPC-D13` and `LPC-D19` clone confinement), [`notch-convergence.md`](../plans/notch-convergence.md#NC-D60) ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger), `NC-D60`, and `NC-D61` origin-based symlink rules), [`workspace-packs.md`](../reference/workspace-packs.md) (`WP-D1` workspace boundary), [`agent-briefings.md`](../reference/agent-briefings.md) (workspace-skill confinement).

---

## 1. Problem, terms, and scope

When a repository hosts a yolo pack in a subdirectory — selected via `git+https://...//packs/my-pack?ref=main`, `subdir = "packs/my-pack"`, a Git `local` clone, or a local `file://` entry — its canonical tools, scripts, and shared configuration files often live elsewhere in the same repository (for example `tools/my-cli` or `shared/rules/style.md`).

Historically, `appendPathProblems` in [`packdecl.go`](../../internal/packdecl/packdecl.go#L1188-L1212) rejected leading `/` and `..` on `from`, `packstage` walked only the pack directory, `store.go` checked out only `Addr.Path` for fetched `//subpath` packs, and `workingtree.go` limited planning to `scopeOf(addrPath, subdir)`. As a result, pack authors either maintained byte-for-byte `pack-sync` mirror copies inside the pack directory or committed relative symlinks that fetched packs and `local` Git clones refused as escaping links. At `5748604fa`, the core `from = "//..."` implementation has landed across `internal/packdecl/reposource.go`, `internal/packstage/packstage.go`, `internal/packsrc/store.go`, `internal/packsrc/workingtree.go`, `internal/config/packresolve.go`, `v2` snapshot caches, and staged-path consumers; each section below distinguishes live behavior from the remaining closing items.

### Defined terms

- **Pack root** — the directory containing the pack's manifest (`pack.toml`, `pack.jsonc`, or `pack.json`) after applying `Addr.Path` and `subdir` ([`pack-system.md`](../reference/pack-system.md)).
- **Repository root** *(coined here)* — the enclosing source-repository root against which a pack's repo-relative source paths resolve: commit root for fetched Git packs, `git rev-parse --show-toplevel` for Git `local` clones, and the decoded `file://` root directory (configured in TOML via `{ local = "/repo", subdir = "packs/demo" }` or `{ pack = "<handle>", subdir = "packs/demo" }`) for local directory packs that declare `subdir` ([`OQ-RSM2`](#OQ-RSM2)).
- **Repo-relative source** *(coined here)* — a clean path anchored at the repository root rather than the pack root, declared on an ordinary `[[files]]` or `[[program]]` (`via = "pack"`) contribution.
- **Staged repo subtree** *(coined here)* — the reserved `.yolo-repo-sources/` directory inside a staged pack tree where every declared repo-relative source is materialized at `.yolo-repo-sources/<repo-rel-path>`.

### In scope

1. **Ordinary `[[files]]` content** (TOML `[[files]]` — note the plural spelling in [`toml.go`](../../internal/packdecl/toml.go#L912-L921) — and JSON `"kind": "files"` in `pack.json` / `pack.jsonc`) with one route (`into`, `agents`, or `to`), targeting either a single file or a directory tree.
2. **Pack-built `[[program]]` entries** (TOML `[[program]]` and JSON `"kind": "program"`) with `via = "pack"` ([`packtree.go`](../../internal/packdecl/packtree.go#L65-L99)): the repo-relative source names the build/source directory, while `run` remains relative to that directory and `build` executes inside it.
3. **Pack origins:** fetched Git packs (`git+https://`, `git+ssh://`, `git+file://`), Git packs with `local` clones (`LPC-D19` committed-tip default and `dirty = true`), and local `file://` directory packs configured in TOML with `subdir` (`{ local = "/repo", subdir = "packs/demo" }` or `{ pack = "<handle>", subdir = "packs/demo" }`, [`OQ-RSM2`](#OQ-RSM2)); bare local directory packs without `subdir` fail closed rather than walking upward above their configured root.

### Deliberately out of scope (and why)

- **`[[skills]]`, `[[briefing]]`, `[[loophole]]`, `[[mcp_sign_in_bundle]]`, and `[[hook]]`:** The saved idea specifically targets `files` and `programs`. `[[skills]]` already supports external/repo Git addresses via `source = "git+...//skills/<name>?ref=..."` ([`sourcedskills.go`](../../internal/packdecl/sourcedskills.go#L13-L76)), and `[[hook]]` `from` is home-relative. Keeping v1 focused on `files` and `program` (`via = "pack"`) delivers the requested capability while leaving the `.yolo-repo-sources/` staging seam reusable if other kinds ever need it (`RSM-D1`).
- **`[[files]]` destinations, built extensions, and `provenance`:** Destination rows (`agent` + `into`) carry no source; built-extension rows already fetch from an external Git `source`; `provenance` metadata JSON stays pack-relative.
- **Embedded official packs (`packs.FS`):** Shipped packs embed only `packs/<name>` and have no external repository root at runtime; declaring a repo-relative source in an embedded pack is refused at validation (`RSM-D1`).
- **Workspace-selected packs and workspace skills:** Standing rulings [`WP-D1`](../reference/workspace-packs.md#why-its-this-way) (workspace config admits shipped bare-name packs only; repository-carried packs remain refused) and [`OQ-WS1` / `WS-D6`–`WS-D8`](../reference/agent-briefings.md#why-its-this-way) (agent-editable workspace skills are read exclusively via `confinedTree` + `openat` + `O_NOFOLLOW` in [`workspaceskills.go`](../../internal/jailcontent/workspaceskills.go#L13-L48), implementation [`#L1088-L1344`](../../internal/jailcontent/workspaceskills.go#L1088-L1344)) remain completely unchanged (`RSM-D4`).

---

## 2. Pure vs. effectful architecture and one-writer rules

Every state transition is split between pure decision logic and an effectful filesystem/Git shell (`RSM-D2`).

```text
  pack.toml / pack.json
          │
          ▼  (PURE: internal/packdecl)
  Contribution.SourceSpec() -> SourceSpec{ Root: SourceRootPack | SourceRootRepo, Path }
  PlanRepoSources(contributions) -> sorted, collapsed []string
          │
          ▼  (EFFECTFUL: internal/packsrc + internal/packstage)
  Materialize pack root + ONLY declared RepoSources (filtered by only/exclude) into:
      <staged-pack-root>/...
      <staged-pack-root>/.yolo-repo-sources/<repo-rel-path>
          │
          ▼  (READ-ONLY CONSUMERS via packdecl.StagedSourcePath)
  packFilesTargets(), PackTreePrograms()/Fork.SourceDir(), RenderHostFiles(), macos-user
```

### Pure decision layer

1. **Manifest decoding and validation (`internal/packdecl`):**
   - Both TOML (`pack.toml`) and JSON (`pack.jsonc`, `pack.json`) decode into the same `Contribution` struct, spelling repo-relative paths with a leading `//` prefix on existing `from` (for example `from = "//tools/demo-cli"`, echoing `git+...//subpath`, per [`OQ-RSM1`](#OQ-RSM1)).
   - **Live at `5748604fa`:** One pure helper, `Contribution.SourceSpec()` in [`reposource.go`](../../internal/packdecl/reposource.go#L32-L47), strips `RepoSourcePrefix` (`"//"`) and returns a single `SourceSpec` struct (`SourceSpec{Root SourceRoot, Path string}`); `SourceSpec.StagedRelPath()` and `StagedSourcePath(from string)` ([`#L51-L63`](../../internal/packdecl/reposource.go#L51-L63)) map any `from` into its staged path so staging, digesting, linting, footprinting, file delivery, and program building never re-parse raw syntax.
   - **Validation (`repoSourceProblems` in [`reposource.go`](../../internal/packdecl/reposource.go#L111-L142)):**
     - *Live:* Enforces after stripping `//` a clean relative path (`path.Clean(p) == p`, non-empty, no leading `/`, no `..` segments, no `:`, no `\`, no NUL/CR/LF); refusal of `"//"` and `"//."` on `[[files]]` (prevents accidentally copying an entire repository into `~/`) while permitting `"//."` on `[[program]]` (`via = "pack"`) when the repository root itself is the buildable module; refusal of single-slash absolute paths (`"/..."`); refusal of `.git` and `.yolo-repo-sources` segments; and refusal of `//` on unsupported kinds.
     - *Remaining hardening:* Reject `.yolo` and `node_modules` segments in `repoSourceProblems` (so explicit `from = "//.yolo"` or `from = "//node_modules"` cannot bypass `packstage`'s traversal root skip), and refuse `//...` on embedded official packs (`loadEmbeddedPack` in [`packload.go`](../../internal/packload/packload.go#L1549-L1555)).
2. **Repo-source planner and filter matching (`internal/packdecl` + `internal/packstage`):**
   - *Live:* `PlanRepoSources(contributions []Contribution) []string` lives in [`internal/packdecl/reposource.go`](../../internal/packdecl/reposource.go#L74-L97) (wrapped by `packload.PlanRepoSourcesFromRoot` in [`packload.go`](../../internal/packload/packload.go#L1331-L1338)). Given decoded contributions, it extracts all repo-relative source paths, sorts them lexicographically, and collapses any path that is a descendant of another declared repo-relative directory (for example `tools/cli/bin` under `tools/cli`) so each file is fetched and copied at most once.
   - *Live:* `packstage.Stage` ([`packstage.go`](../../internal/packstage/packstage.go#L448-L497)) maps each declared repo-relative path `P` deterministically to `.yolo-repo-sources/<P>` inside the staged pack tree and matches each file under a repo-relative source against `only`/`exclude` using its repo-relative path (users never write `.yolo-repo-sources/` in globs).
   - *Remaining hardening:* Gate `repoSources()` in `packstage.Stage` so that if `only`/`exclude` filters drop the manifest itself, no repo-relative sources are staged (currently `repoSources()` runs regardless of manifest survival).

### Effectful shell and one-writer rules

- **`packsrc.Store` (under the repository mirror lock)** is the **sole writer** of commit checkout trees under `~/.local/share/yolo-jail/packs/trees/`. Existing completed trees are immutable and never modified in place.
- **`packstage.Stage`** is the **sole writer** of staged pack trees (`spec.Dest`, `pack-trees/<stamp>/<slug>`, and `staged-packs/<key>`).
- **`packload` and all renderers** — `packFilesTargets` in [`packfiles.go`](../../internal/cli/run/packfiles.go#L80-L122), `PackTreePrograms` / `Fork.SourceDir` in [`packtree.go`](../../internal/packload/packtree.go#L195-L231), `RenderHostFiles` in [`hostfilestree.go`](../../internal/entrypoint/hostfilestree.go#L123), `programcompatibility.go` ([`#L45-L58`](../../internal/entrypoint/programcompatibility.go#L45-L58)), `yolo host apply`, `yolo pack lint`, and `yolo pack footprint` — are **read-only** consumers of the staged tree via `packdecl.StagedSourcePath`.

### One staged layout everywhere (`RSM-D3`)

Because every repo-relative source lands at `<staged-pack-root>/.yolo-repo-sources/<P>`, the staged pack tree is **100% self-contained**:

- **Reserved pack-root name (live):** `.yolo-repo-sources` is reserved for staged trees. If any **source pack** already contains a `.yolo-repo-sources` file or directory at its pack root, staging ([`packstage.go`](../../internal/packstage/packstage.go#L307-L310)) and ordinary loading ([`packload.go`](../../internal/packload/packload.go#L1358-L1361)) refuse it with an explicit error so source packs cannot spoof or collide with materialized repo sources.
- **Podman (`/ctx/packs`), Apple Container, and `macos-user` (`StagedPackRoot`):** deliver the staged tree unchanged; no second repository bind mount is exposed to the jail.
- **Attach (`pack-trees/.live`, [`OQ-PK2`](../reference/pack-system.md#oq-pk2)) (live):** reads the booted staged tree via `LoadDirStagedForUse` ([`packtree.go`](../../internal/cli/run/packtree.go#L242-L280)) without re-resolving or re-staging.
- **Nested launches (`StagedFrom` / `YOLO_PACK_ROOT`) and `ResolvePack` staged-tree loading (remaining closing work):** `AllowPreStagedRepoSources` ([`packstage.go`](../../internal/packstage/packstage.go#L82-L85)) is currently wired only for local-clone snapshots ([`packresolve.go`](../../internal/config/packresolve.go#L320-L323)), and `ResolvePack` ([`packresolve.go`](../../internal/config/packresolve.go#L528-L534)) still calls `LoadDirForUse` / `LoadDirForLocalUse` on staged trees carrying `.yolo-repo-sources/`, appending a spurious reserved-directory problem to `out.Problems`. Closing work sets `PreStagedRepoSources = true` when `StagedFrom != ""` and routes staged `ResolvePack` reads through `LoadDirStagedForUse` / `LoadDirStagedForLocalUse` whenever `loadFrom != root || out.PreStagedRepoSources`.
- **Host notch (`ResolvePackForProcess` / `ResolvePack`) (live):** Unfiltered packs without repo-relative sources continue to read in place with zero copy overhead; whenever a non-inspection resolution has `len(out.RepoSources) > 0 && spec.Dest == ""`, `ResolvePack` ([`packresolve.go`](../../internal/config/packresolve.go#L473-L479), called by `ResolvePackForProcess` at [`#L616-L655`](../../internal/config/packresolve.go#L616-L655)) routes the pack through `packload.ProcessPackDir` so host verbs read the same leased `.yolo-repo-sources/` snapshot as container launches.
- **Digests (`ContentDigest` / `StagedContentDigest`) (live):** automatically cover `.yolo-repo-sources/`, so launch diffing, process-snapshot keying, and `PackTreeDigest` stay accurate with no parallel hash walker.

---

## 3. Materialization across every pack source type

### Fetched Git packs (`internal/packsrc/store.go`)

Checking out a whole 3,000-file repository for a 50-file pack regresses cold-fetch latency by an order of magnitude. Instead, fetched subdirectory packs use a two-step immutable checkout (`RSM-D5`):

1. **Live (`MaterializeWithRepoPaths` / `materializeRepo` / `treeDirPaths` in [`store.go`](../../internal/packsrc/store.go#L960-L1158)):**
   - Materialize or reuse the pack subdirectory checkout (`trees/<commit>-<subdirKey(a.Path)>`) and read its manifest via `packload.PlanRepoSourcesFromRoot` to obtain the pure sorted list of repo-relative paths `R`.
   - If `R` is empty, nothing changes. If `R` is non-empty, `treeDirPaths` ([`#L1092-L1100`](../../internal/packsrc/store.go#L1092-L1100)) computes `trees/<commit>-<hex(sha256(a.Path + "\x00" + strings.Join(R, "\x00"))[:6])>` (12 hex characters from the first 6 hash bytes) and materializes it under the mirror lock: `checkoutTree` ([`#L1129-L1148`](../../internal/packsrc/store.go#L1129-L1148)) runs **one** `git checkout --force` with a private empty `GIT_INDEX_FILE` and literal pathspecs `[literalPathspec(a.Path), literalPathspec(p1), ...]`, and `installTree` ([`#L1016-L1045`](../../internal/packsrc/store.go#L1016-L1045)) writes `.yolo-complete` last before atomic rename. Existing `trees/<commit>-<subdirKey>` is never mutated, and bounded store GC reclaims `trees/<commit>-<key>` uniformly.
2. **Remaining closing items for fetched Git packs:**
   - Pre-validate every path in `R` (`git rev-parse --verify <commit>:<p>` and refuse gitlinks `160000`) before creating the temporary staging directory (currently `materializeRepo` calls `checkSubdir` only for `a.Path` at `#L997`).
   - Combine `checkoutTree`'s per-path `prefetchBlobs` calls ([`#L1135-L1142`](../../internal/packsrc/store.go#L1135-L1142)) into one batched blob prefetch across `a.Path` and `R`.
   - Narrow `ReadOnlyStore` handling in [`packresolve.go`](../../internal/config/packresolve.go#L393-L396) to reuse an already-materialized `trees/<commit>-<hash>` checkout when present on disk and fail closed with `packsrc.ErrNotFetched` only when that checkout is absent (currently `ReadOnlyStore` refuses any fetched pack with non-empty `repoPaths` unconditionally).
3. **Version-skew snapshot invalidation (launch and host-process caches) — live at `5748604fa`:**
   - `packSnapshotFormat = "yolo-pack-snapshots/v2"` in [`packfastpath.go`](../../internal/cli/run/packfastpath.go#L95-L121) is already included in `snapshotKey` under [`PackSnapshotsDir()`](../../internal/paths/paths.go#L1036-L1040), partitioning post-upgrade launch snapshots (which include `.yolo-repo-sources/`) from pre-upgrade unversioned entries while staying deterministic within one `yolo` version.
   - `stagedPackFormat = "yolo-staged-packs/v2"` in [`processtree.go`](../../internal/packload/processtree.go#L26) is already included in `ProcessPackDir`'s cache key ([`#L142-L149`](../../internal/packload/processtree.go#L142-L149)), cleanly separating post-upgrade host snapshots containing `.yolo-repo-sources/` from pre-upgrade `v1` trees cached for the same commit.
   - Upgrade-invalidation regression tests pinning both `v2` boundaries remain part of the closing test suite.

### Git packs with `local` clones (`internal/packsrc/workingtree.go`)

`ResolveWorkingTree` ([`workingtree.go`](../../internal/packsrc/workingtree.go#L104-L166)) computes `top` via `git -C <clone> rev-parse --show-toplevel` and enforces [`LPC-D13`](../reference/local-pack-clones.md#why-its-this-way) (fetched-pack confinement, no escaping symlinks) and [`LPC-D19`](../reference/local-pack-clones.md#why-its-this-way) (committed branch tip by default; working tree only when `dirty = true`).

1. **Live:** `planCommittedTree` ([`#L263-L342`](../../internal/packsrc/workingtree.go#L263-L342)) and `planWorkingTree` ([`#L172-L249`](../../internal/packsrc/workingtree.go#L172-L249)) accept `WorkingTreeSpec.RepoPaths`, collect both `scopeOf(addrPath, subdir)` and each `p` in `R` anchored at `top`, refuse symlinks lexically escaping `top`, skip gitlinks (`160000`), stage out-of-scope repo paths under `<subdir>/.yolo-repo-sources/<p>`, and fall back to origin with disclosure on failure.
2. **Remaining closing items:**
   - Plan `cloneRepoPaths` from the committed tip's manifest when `LocalDirty == false` (currently [`packresolve.go`](../../internal/config/packresolve.go#L313-L315) reads the clone's on-disk manifest even when `LocalDirty == false`).
   - Add explicit `.git`, `.yolo`, and `node_modules` exclusions and refuse any pre-existing `.yolo-repo-sources` entry inside `scopeOf(addrPath, subdir)` in `planCommittedTree` / `planWorkingTree` (so a local clone cannot spoof staged repo sources via `PreStagedRepoSources = true`).

### Local `file://` directory packs

Local `file://` directory packs use an **explicit boundary only** ([`OQ-RSM2`](#OQ-RSM2)):

- **Live resolution:** In TOML user config, a local directory pack with a repository root is written `{ local = "/repo", subdir = "packs/demo" }` (or `{ pack = "<handle>", subdir = "packs/demo" }` for a handle under `local/` or a path-based pack source; `ParseStandaloneLocalPackReference` and `ParsePackReference` in [`naming.go`](../../internal/packsrc/naming.go#L42-L121), lowered in [`readablepacks.go`](../../internal/config/readablepacks.go#L57-L90), derive `Source = "file:///repo"` and `Subdir = "packs/demo"` internally). `ResolvePack` ([`packresolve.go`](../../internal/config/packresolve.go#L404-L413)) sets `out.RepoRoot = addr.Path` (`/repo`), and `packstage.Stage` copies the pack directory and stages each `p` in `R` from that repository root into `spec.Dest/.yolo-repo-sources/<p>` under the configured local-pack symlink rule (`followsSymlinks(entry) == true`, per [`OQ-NC9` / `NC-D60`](../plans/notch-convergence.md#NC-D60)) detailed in [§4](#4-confinement-invariants-failure-modes-and-bounds). A bare local `file://` pack without `subdir` (whether `{ local = "/repo/packs/demo" }` in TOML or a legacy JSONC `source = "file://..."` entry, which rejects `subdir`) never walks upward above its configured directory to look for `.git` and already fails closed ([`packresolve.go`](../../internal/config/packresolve.go#L417-L424), [`packstage.go`](../../internal/packstage/packstage.go#L451-L454)).
- **Required diagnostic fix (not yet live at `5748604fa`):** Both live bare-`file://` refusals ([`packresolve.go`](../../internal/config/packresolve.go#L419-L423) and [`packstage.go`](../../internal/packstage/packstage.go#L452-L453)) still tell users to set `source` and `subdir` — a field combination that neither TOML (refuses `source`) nor legacy JSONC (refuses `subdir`) accepts (`TestLoadPackEntriesScopedShippedAndLegacyBoundaries`). A closing build item must update both refusal messages to name `{ local = "<repo>", subdir = "<pack-subdir>" }` (or `{ pack = "<handle>", subdir = "<pack-subdir>" }`) in TOML config.

### Linting and footprint (`yolo pack lint`, `yolo pack footprint`) — remaining closing work

- **Live gap:** `yolo pack lint <dir>` ([`pack.go`](../../internal/cli/pack.go#L642)) and local `yolo pack footprint <dir>` ([`pack.go`](../../internal/cli/pack.go#L1941-L1943)) currently call `packstage.Stage` with only `Root` and `Dest` (refusing a pre-existing `.yolo-repo-sources/` directory in the source pack, but not supplying `RepoRoot`/`RepoSources`, so `//...` targets are neither materialized nor validated on disk). `packload.FootprintOf` ([`footprint.go`](../../internal/packload/footprint.go#L608-L620)) already discloses `c.From` for `via = "pack"` programs (`"pack tree: " + c.From`), while ordinary `[[files]]` claims ([`#L673-L704`](../../internal/packload/footprint.go#L673-L704)) omit `c.From`.
- **Target behavior (closing build item; designer decision for `--repo-root`, reversible by the owner):**
  - `yolo pack lint [--online] [--repo-root <dir>] [dir]` and `yolo pack footprint [--repo-root <dir>] [pack|dir]` accept an explicit `--repo-root <dir>` boundary (honoring [`OQ-RSM2`](#OQ-RSM2) Option A and [`NC-D61`](../plans/notch-convergence.md#NC-D61): CLI directory inspection enforces the published-pack no-escape rule without implicit upward `.git` discovery). Bare `yolo pack lint <dir>` or `yolo pack footprint <dir>` without `--repo-root` fails closed naming `--repo-root <repo-dir>` whenever the manifest declares `from = "//..."`; when `--repo-root` is given, the pack directory must reside inside it, staging runs with `FollowSymlinks = false`, and the staged tree loads via strict authoring `packload.LoadDirStaged` (preserving unknown-field refusal while allowing `.yolo-repo-sources/`).
  - `yolo pack footprint` lists repo-relative `[[files]]` (`"read-only tree from " + c.From`) and `via = "pack"` `[[program]]` (`"repo tree: " + c.From`) sources with their canonical repo path and delivery destination so capability disclosures stay truthful.

---

## 4. Confinement invariants, failure modes, and bounds

### Origin-based confinement (`RSM-D4`)

Repo-relative source staging follows the same origin-based symlink boundary that `yolo` already enforces on `from` ([`followsSymlinks`](../../internal/config/packresolve.go#L577-L599), [`OQ-NC9` / `NC-D60` / `NC-D61`](../plans/notch-convergence.md#NC-D60), [`LPC-D13`](../reference/local-pack-clones.md#why-its-this-way)):

- **Fetched Git packs, Git `local` clones (`LPC-D13`), and CLI directory reads (`yolo pack lint <dir>`, `yolo pack footprint <dir>` per `NC-D61`):** `FollowSymlinks = false`. Live `packstage.Stage` ([`packstage.go`](../../internal/packstage/packstage.go#L389-L408), [`#L448-L497`](../../internal/packstage/packstage.go#L448-L497)) refuses escaping symlinks via `filepath.EvalSymlinks` + `filepath.Rel`, materializes in-repo regular-file symlinks as plain files, and skips descendant directory symlinks (while resolving an explicit directory-symlink repo source). Closing hardening upgrades `FollowSymlinks = false` repo-source traversal and copy jobs to Go stdlib `os.OpenRoot` (`*os.Root`) descriptor-relative confinement directly inside `internal/packstage` (preserving [`TestPackstageTakesNoInternalImports`](../../internal/packstage/noimports_test.go#L17-L46) and keeping TCB-owned `internal/nofollow/` untouched) and refuses directory symlinks rather than skipping or traversing them.
- **Configured local `file://` packs (`followsSymlinks(entry) == true` per [`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) / [`NC-D60`](../plans/notch-convergence.md#NC-D60)) (live):** [`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) ruled A that a user-configured local `file://` pack follows symlinks wherever they point at every notch without exception, protecting dotfile-manager layouts (`rcm`, `stow`, `chezmoi`). Repo-relative sources in a configured local `file://` pack follow the same `Spec.FollowSymlinks = true` rule as `from` in that pack — dereferencing file and directory symlinks as plain files into `.yolo-repo-sources/<p>` — while refusing dangling symlinks, symlink loops, and manifest path traversal (`..`, leading `/`).
- **Universal exclusions and reserved directory:** Across every origin, `.git`, `.yolo`, `node_modules`, and Git submodule gitlinks (`160000`) must never be staged; non-regular special files (FIFOs, sockets, device nodes) must be refused; and a pre-existing `.yolo-repo-sources` entry in any source pack root is refused (accepted only from pre-staged trees). *Live vs. remaining:* `packstage` already refuses pre-existing `.yolo-repo-sources` and skips `.git`/`.yolo`/`node_modules` directories inside walks, while closing hardening adds an explicit `!IsRegular()` special-file refusal in `packstage`, blocks `.yolo`/`node_modules` segments in `repoSourceProblems`, and adds explicit exclusions in `workingtree.go`.
- **No boundary bleed (live):** Workspace skills remain solely on [`workspaceskills.go`](../../internal/jailcontent/workspaceskills.go#L13-L48) ([`#L1088-L1344`](../../internal/jailcontent/workspaceskills.go#L1088-L1344), [`OQ-WS1`](../reference/agent-briefings.md#why-its-this-way), never following links); workspace config pack selection remains solely on [`WP-D1`](../reference/workspace-packs.md#why-its-this-way).

### Degenerate inputs, failure paths, concurrency, and existing state

- **Degenerate inputs:**
  - Zero repo-relative declarations: zero extra Git calls, zero `.yolo-repo-sources/` directory created, identical behavior to today (live).
  - Overlapping declarations (e.g., `tools/cli` and `tools/cli/sub`): `PlanRepoSources` collapses descendants so files are copied once; both contributions still resolve cleanly to `.yolo-repo-sources/<their path>` (live).
  - `"//."` on `[[files]]`: refused at validation. `"//."` on `[[program]]` (`via = "pack"`): permitted, skipping `.git`, `.yolo`, `node_modules`, and pack store markers (live in `repoSourceProblems`; explicit root-exclusion hardening in closing work).
  - Empty directory target: target behavior stages an empty directory (or flags missing `run` in `PackTreeResolve`); live `packstage` currently creates directories lazily for copied files, so preserving empty directory targets is closing work.
  - Source pack whose own root already contains `.yolo-repo-sources`: refused at staging and load (live); nested `StagedFrom` / `YOLO_PACK_ROOT` preservation via `PreStagedRepoSources` is closing work.
- **Failure paths:**
  - Missing repo-relative path at commit or on disk: hard launch/lint error naming the pack, commit or repo root, and missing path (live for launch staging; closing work for `yolo pack lint`).
  - Offline / `ReadOnlyStore` launch without the needed `trees/<commit>-<key>` checkout: fails closed with an actionable message pointing to a host launch refresh (live `packresolve.go#L393-L396` fails closed unconditionally for fetched repo sources; closing work reuses an already-materialized checkout when present).
  - `local` clone with an escaping symlink or unreadable repo-relative path: falls back to origin's pinned copy with the existing `ResolveWorkingTree` disclosure naming the exact path and reason (live).
  - Bare local `file://` pack without `subdir` ([`OQ-RSM2`](#OQ-RSM2)): fails closed rather than walking upward above the configured directory (live in `packresolve.go#L417-L424` and `packstage.go#L451-L454`); updating the refusal message from invalid `source` + `subdir` to `{ local = "<repo>", subdir = "<pack-subdir>" }` (or `{ pack = "<handle>", subdir = "<pack-subdir>" }`) in TOML config is a required closing diagnostic fix.
- **Concurrency and ordering:**
  - Concurrent launches targeting the same `(commit, a.Path, R)` serialize on `packsrc.Store`'s mirror lock; `.yolo-complete` is written last, so incomplete checkouts are discarded and re-materialized cleanly (live).
  - Per-launch `pack-trees/<stamp>/<slug>` directories are write-once; running jails and attaches never observe partial staging (live).
- **Existing state and upgrades:**
  - Existing `pack.toml`, `pack.jsonc`, and `pack.json` manifests without repo-relative sources require zero migration and behave identically (live).
  - Existing `trees/<commit>-<subdirKey>` store checkouts remain valid and untouched (live).
  - Pre-upgrade launch snapshots in `pack-snapshots/` (written before `.yolo-repo-sources/` staging existed) are bypassed automatically on upgrade because `snapshotKey` already includes `packSnapshotFormat = "yolo-pack-snapshots/v2"` ([`packfastpath.go`](../../internal/cli/run/packfastpath.go#L95-L121)).
  - Pre-upgrade host process snapshots in `staged-packs/` (written under `yolo-staged-packs/v1`) are bypassed automatically on upgrade because `stagedPackFormat` is already `"yolo-staged-packs/v2"` ([`processtree.go`](../../internal/packload/processtree.go#L26)), and existing dead-lease GC reclaims old `v1` entries.

### Forbidden behavior

- Never check out an entire repository commit when a subdirectory pack only declares specific repo-relative paths.
- Never follow a symlink that escapes the repository root (or a directory symlink) when staging a repo-relative source for a fetched Git pack, a `local` Git clone (`LPC-D13`), or `yolo pack lint` / `yolo pack footprint` (`NC-D61`).
- Never accept a pre-existing `.yolo-repo-sources/` entry from a source pack root; accept it only from an already-staged `StagedFrom` / `YOLO_PACK_ROOT` tree.
- Never serve a pre-upgrade `pack-snapshots/` or `staged-packs/` entry across a staging-format upgrade boundary.
- Never mutate a completed `trees/<commit>-*` directory or a running jail's `.live` pack tree.
- Never admit repository-carried packs in `.yolo/config.toml` or route workspace skills through pack staging.
- Never silently drop a missing repo-relative `[[files]]` or `[[program]]` source.

---

## 5. What done looks like

An operator verifies the shipped behavior end to end across `pack.toml` and `pack.json`:

1. **Zero-mirror `[[files]]` delivery:** A subdirectory pack (`//packs/demo` or `subdir = "packs/demo"`) declares a canonical file and directory from the repository root (such as `shared/rules/style.md`) with zero copy inside `packs/demo/`; launching a jail mounts those bytes read-only at the declared `into` destination, and `yolo host apply` delivers the same bytes.
2. **Zero-mirror `[[program]]` (`via = "pack"`) build:** The same pack declares a `via = "pack"` program pointing at a canonical repo directory (such as `tools/demo-cli`) with `run` relative to it; launching builds and installs the program from `.yolo-repo-sources/tools/demo-cli` and digests it cleanly through `PackTreeDigest`.
3. **Sparse Git materialization:** Fetching a subdirectory pack from a large Git fixture repo checks out only the pack subdirectory and the declared repo-relative paths (verifying unrelated repo sibling files are absent from `trees/<commit>-<key>`).
4. **Local clone parity (`LPC-D19` / `LPC-D13`):** With `local = "/path/to/clone"` and `dirty = false`, uncommitted edits to the canonical repo file are ignored (committed tip runs); with `dirty = true`, uncommitted edits are staged; an escaping symlink under the repo-relative target triggers refusal/origin fallback with explicit disclosure.
5. **Local `file://` symlink parity ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) / [`NC-D60`](../plans/notch-convergence.md#NC-D60)) and CLI lint confinement (`NC-D61`):** A configured local `file://` pack (with `subdir`) whose repo-relative source contains a dotfile-manager file or directory symlink materializes the link targets as plain files into `.yolo-repo-sources/` at launch and `yolo host apply` (while still refusing dangling links and loops). Separately:
   - running `yolo pack lint --repo-root <repo> <dir>` on the same directory fails with a symlink-specific refusal naming the escaping or directory symlink per `NC-D61`;
   - running bare `yolo pack lint <dir>` (or `yolo pack footprint <dir>`) without `--repo-root` fails closed with an error naming `--repo-root <repo-dir>` (even when `<repo>` contains `.git`), honoring [`OQ-RSM2`](#OQ-RSM2) Option A.
6. **Upgrade cache invalidation (version skew):** Seeding `pack-snapshots/` with a pre-upgrade snapshot (old unversioned key, no `.yolo-repo-sources/`) and `staged-packs/` with a `yolo-staged-packs/v1` entry for the same `(source, commit, subdir)`, then launching and running `yolo host apply` on the upgraded `yolo`, misses both stale caches and materializes `.yolo-repo-sources/`.
7. **Confinement and reserved-directory proof:** `..` segments, absolute paths, colons, escaping symlinks (on fetched packs, `local` clones, and `yolo pack lint --repo-root <repo>`), gitlinks, `.git` paths, pre-existing `.yolo-repo-sources/` in a source pack root, and embedded-pack repo-relative sources all fail closed in `packdecl` validation and `packstage` staging; `StagedFrom` nested launches preserve `.yolo-repo-sources/`; existing workspace-skill (`workspaceskills.go`) and workspace-pack (`WP-D1`) refusal tests remain green.

---

## 6. Decision Ledger

[`OQ-RSM1`](#OQ-RSM1) and [`OQ-RSM2`](#OQ-RSM2) are owner rulings; `RSM-D1` through `RSM-D5` below are designer decisions grounded in [`item-idea-8e8368206f.txt`](../intake/item-idea-8e8368206f.txt) and standing repository rulings (reversible by the owner).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-RSM1"></a>[`OQ-RSM1`](#OQ-RSM1) | **Option B — `//` prefix on existing `from`.** Authors spell repo-relative paths as `from = "//tools/demo-cli"` in `pack.toml` and `pack.json`, echoing `git+...//subpath` instead of adding a separate `from_repo` field. | 2026-12-24 | [§2](#2-pure-vs-effectful-architecture-and-one-writer-rules) | Yes |
| <a id="OQ-RSM2"></a>[`OQ-RSM2`](#OQ-RSM2) | **Option A — Explicit boundary only (no upward `.git` walk).** Repo-relative `//...` sources work for `git+...`, Git `local` clones, and local directory packs configured in TOML with `subdir` (`{ local = "/repo", subdir = "packs/demo" }` or `{ pack = "<handle>", subdir = "packs/demo" }`, whose decoded `PackEntry.Source` is `file:///repo`). Bare `file://` packs without `subdir` fail closed naming `{ local = "<repo>", subdir = "<pack-subdir>" }` (or `{ pack = "<handle>", subdir = "<pack-subdir>" }`) in TOML config, never reading above the user's configured directory. | 2026-12-24 | [§3](#3-materialization-across-every-pack-source-type) | Partial (fail-closed refusal and explicit `file://`+`subdir` staging live; refusal messages in `packresolve.go` and `packstage.go` still cite `source`+`subdir` and require diagnostic fix) |
| <a id="RSM-D1"></a>`RSM-D1` | *Designer decision (reversible by the owner).* Scope v1 repo-relative sources to ordinary `[[files]]` content (`into`/`agents`/`to`) and `[[program]]` (`via = "pack"`) across `pack.toml`, `pack.jsonc`, and `pack.json`; keep `[[skills]]`, `[[briefing]]`, `[[loophole]]`, `[[hook]]`, `provenance`, and embedded official packs unchanged. | 2026-12-24 | [§1](#1-problem-terms-and-scope) | Partial (kind scoping live; `.yolo`/`node_modules` segment checks in `repoSourceProblems` and embedded-pack `//...` refusal remain) |
| <a id="RSM-D2"></a>`RSM-D2` | *Designer decision (reversible by the owner).* Split pure manifest parsing (`Contribution.SourceSpec() SourceSpec`) and path collapsing (`PlanRepoSources` in `internal/packdecl`) from effectful Git materialization and staging, with `packsrc.Store` sole writer of commit trees and `packstage.Stage` sole writer of staged pack trees. | 2026-12-24 | [§2](#2-pure-vs-effectful-architecture-and-one-writer-rules) | Yes |
| <a id="RSM-D3"></a>`RSM-D3` | *Designer decision (reversible by the owner).* Materialize all declared repo-relative sources into `<staged-pack-root>/.yolo-repo-sources/<repo-rel-path>`, refuse pre-existing `.yolo-repo-sources` in any source pack root (accepting it only from pre-staged trees), load staged `ResolvePack` trees via `LoadDirStagedForUse`/`LoadDirStagedForLocalUse`, and route non-inspection process reads through `ProcessPackDir` in `ResolvePack` when any repo-relative source is present. | 2026-12-24 | [§2](#2-pure-vs-effectful-architecture-and-one-writer-rules) | Partial (layout, reserved-dir refusal, and `ResolvePack` process staging live; `ResolvePack` staged-tree loader fix, nested `StagedFrom` -> `PreStagedRepoSources` wiring, and local-clone `.yolo-repo-sources` refusal remain — `rsm3`/`rsm4`) |
| <a id="RSM-D4"></a>`RSM-D4` | *Designer decision (reversible by the owner), honoring standing rulings [`OQ-NC9` / `NC-D60` / `NC-D61`](../plans/notch-convergence.md#NC-D60) and [`LPC-D13`](../reference/local-pack-clones.md#why-its-this-way).* Match origin-based symlink rules on repo-relative sources: enforce strict stdlib `os.OpenRoot` (`*os.Root`) descriptor-confined repo-root traversal (refusing escaping symlinks and directory symlinks) on fetched Git packs, `local` Git clones (`LPC-D13`), and CLI `yolo pack lint`/`footprint` with explicit `--repo-root <dir>` (`NC-D61`); follow symlinks (`Spec.FollowSymlinks = true`, still refusing dangling links and loops) on configured local `file://` packs ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger)/[`NC-D60`](../plans/notch-convergence.md#NC-D60)); exclude `.git`, `.yolo`, `node_modules`, gitlinks, and special files everywhere; leave `WP-D1` and `workspaceskills.go` untouched. | 2026-12-24 | [§4](#4-confinement-invariants-failure-modes-and-bounds) | Partial (origin `FollowSymlinks` parity and escaping-symlink refusal live; `*os.Root` traversal, directory-symlink & special-file refusal, and `--repo-root` `lint`/`footprint` integration remain — `rsm1`/`rsm2`/`rsm5`) |
| <a id="RSM-D5"></a>`RSM-D5` | *Designer decision (reversible by the owner).* Materialize fetched Git packs that declare repo-relative sources into an immutable `trees/<commit>-<12-hex-chars>` checkout via literal-pathspec `checkoutTree` and batched `prefetchBlobs`, extend `planCommittedTree` / `planWorkingTree` in `workingtree.go` to preserve `LPC-D19` and `LPC-D13`, and version both launch snapshots (`packSnapshotFormat = "yolo-pack-snapshots/v2"` in `packfastpath.go`) and host process snapshots (`stagedPackFormat = "yolo-staged-packs/v2"` in `processtree.go`) so pre-upgrade caches cannot serve trees missing `.yolo-repo-sources/`. | 2026-12-24 | [§3](#3-materialization-across-every-pack-source-type) | Partial (`trees/<commit>-<12-hex>` checkouts, clone repo-path staging, and both `v2` snapshot keys live; per-path pre-validation, single batched `prefetchBlobs`, `ReadOnlyStore` checkout reuse, and `LocalDirty == false` committed-tip manifest planning remain) |

---

## 8. Queue hand-off

### Route repo-relative pack source rulings into build items

The owner settled [OQ-RSM1](#OQ-RSM1) as Option B (`from = "//..."` prefix on existing `from`) and [OQ-RSM2](#OQ-RSM2) as Option A (explicit boundary only: TOML `{ local = "/repo", subdir = "packs/demo" }` or `{ pack = "<handle>", subdir = "packs/demo" }`, no upward `.git` walk for bare `file://` packs). Core `from = "//..."` parsing/planning, `.yolo-repo-sources/` staging, sparse Git and local-clone checkouts, `v2` launch and host-process snapshot format keys (`packSnapshotFormat`, `stagedPackFormat`), and staged-path `[[files]]`/`[[program]]` delivery have landed on trunk (`5748604fa`), and the companion implementation plan ([`pack-repo-relative-sources-plan.md`](pack-repo-relative-sources-plan.md)) now defines the remaining closing work as ordered build Tasks `rsm1`–`rsm5`.

- **Next build tasks (in [`pack-repo-relative-sources-plan.md`](pack-repo-relative-sources-plan.md)):**
  - **`rsm1`:** Validation hardening (`.yolo`/`node_modules` rejection), embedded-pack `//...` refusal, `LoadDirStaged` / `LoadDirStagedForLocalUse` / `PlanRepoSourcesFromBytes` exports, and `FootprintOf` repo-source disclosure.
  - **`rsm2`:** `packstage` stdlib `os.OpenRoot` descriptor confinement, directory-symlink and special-file refusal, empty-directory preservation, manifest-survival gating, and bare-`file://` diagnostic wording fix.
  - **`rsm3`:** `packsrc` per-path pre-validation and gitlink refusal, single batched `prefetchBlobs`, `ResolveExistingWithRepoPaths`, `ReadCommittedManifest`, and local-clone `.git`/`.yolo`/`node_modules` exclusions + pre-existing `.yolo-repo-sources` refusal.
  - **`rsm4`:** `ResolvePack` staged-tree loading fix (`.yolo-repo-sources` self-refusal), bare-`file://` diagnostic wording fix, nested `StagedFrom` → `PreStagedRepoSources` wiring, `ReadOnlyStore` checkout reuse, and clean-clone (`LocalDirty == false`) committed-tip manifest planning.
  - **`rsm5`:** CLI `yolo pack lint` and `yolo pack footprint` explicit `--repo-root <dir>` support (`NC-D61` strict confinement with `LoadDirStaged`, separate missing-flag and symlink-specific refusal checks) and `v2` launch/process snapshot upgrade-invalidation regression tests.
- **Agent Details:**
  - **Ref:** [this design](#pack-files-and-programs-from-canonical-repo-paths-without-pack-sync-mirrors) ([OQ-RSM1](#OQ-RSM1), [OQ-RSM2](#OQ-RSM2), [`RSM-D1`](#RSM-D1)–[`RSM-D5`](#RSM-D5)), [`happy-path-principle.md`](../reference/happy-path-principle.md), and [`item-idea-8e8368206f.txt`](../intake/item-idea-8e8368206f.txt).
  - **Where:** `docs/design/pack-repo-relative-sources.md`, `docs/design/pack-repo-relative-sources-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:**

```bash
uvx vantage-check check --strict docs/design/pack-repo-relative-sources.md docs/design/pack-repo-relative-sources-plan.md docs/plans/roadmap.md
uvx vantage-check index
```

<!-- tillr: item id="item-design-pack-repo-relative-sources" seat="design" paths="docs/design/pack-repo-relative-sources.md,docs/design/pack-repo-relative-sources-plan.md,docs/plans/roadmap.md" from="item-idea-8e8368206f" prose="2" -->

- **c1:** Fold the owner's [OQ-RSM1](#OQ-RSM1) Option B ruling (`from = "//..."`) and [OQ-RSM2](#OQ-RSM2) Option A ruling (explicit TOML `{ local = ..., subdir = ... }` / `{ pack = ..., subdir = ... }` boundary only) into the companion plan and keep the [Decision Ledger](#6-decision-ledger) aligned with what is already built at trunk vs. remaining.
- **c2:** Author the companion implementation plan (`docs/design/pack-repo-relative-sources-plan.md`) with ordered closing build items covering bare-`file://` refusal diagnostic wording in `internal/config/packresolve.go` and `internal/packstage/packstage.go` (replacing invalid `source`+`subdir` with TOML `{ local = ..., subdir = ... }` / `{ pack = ..., subdir = ... }`), `repoSourceProblems` `.yolo`/`node_modules` rejection and embedded-pack `//...` refusal, `packstage` `O_NOFOLLOW`/`os.Root` confinement and directory-symlink/special-file/manifest-filter/empty-dir hardening plus nested `StagedFrom` -> `PreStagedRepoSources` wiring, `packsrc` per-path pre-validation/batched `prefetchBlobs`/`ReadOnlyStore` materialized-tree reuse/`LocalDirty == false` committed-tip manifest planning, and `yolo pack lint`/`footprint` repo-root integration (`NC-D61` + `[[files]]` `c.From` disclosure) with `v2` snapshot upgrade and confinement regression tests.
- **c3:** Update [`roadmap.md`](../plans/roadmap.md) to link the settled design and companion plan, and verify `uvx vantage-check check --strict` and `uvx vantage-check index` pass with zero errors and zero open questions remaining on the design.
