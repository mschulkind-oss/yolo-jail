---
title: "Pack files and programs from canonical repo paths, without pack-sync mirrors"
status: draft
stage: DESIGN
next: "Rule OQ-RSM1 and OQ-RSM2, then cut the companion plan and build items"
vantage:
  status-chip: true
---

# Pack files and programs from canonical repo paths, without pack-sync mirrors

**Status:** 2026-12-24. Nothing built. Evidence verified at `5828f26f`.

> **In short.** Subdirectory packs can reference canonical repository files and pack-built programs directly from their repository root and materialize only those declared paths into a self-contained `.yolo-repo-sources/` subtree of the staged pack, eliminating byte-for-byte `pack-sync` mirrors without weakening confinement or checking out whole monorepos.

**Why it matters.** Today every `[[files]]` and `[[program]]` (`via = "pack"`) source path must live inside the pack's own subdirectory, forcing repositories to maintain duplicate mirrored trees or symlinks that fetched packs and `local` Git clones refuse.

**The shape.** A pure manifest source-root parser and staging planner feed one effectful materializer per pack origin that copies only declared repo-relative paths into `.yolo-repo-sources/<path>` inside the staged pack tree, honoring each origin's standing symlink and confinement rules.

**Cost.** Adds a repo-relative source spelling to `[[files]]` and `[[program]]` (`via = "pack"`), a commit-plus-pathset checkout key for fetched Git packs that use it, a staging-format version bump on launch and host-process pack snapshots, and mandatory process-snapshot staging when `yolo host apply` reads a pack with repo-relative sources.

**Start at [§2](#2-pure-vs-effectful-architecture-and-one-writer-rules)** — the unified staged layout makes every backend, attach, and nested launch work without dual-path renderers.

**Needs your ruling:** [OQ-RSM1](#OQ-RSM1), [OQ-RSM2](#OQ-RSM2).

**Reads with:** [`item-idea-8e8368206f.txt`](../intake/item-idea-8e8368206f.txt) (verbatim saved idea), [`pack-system.md`](../reference/pack-system.md) (manifest model and staging), [`local-pack-clones.md`](../reference/local-pack-clones.md) (`LPC-D13` and `LPC-D19` clone confinement), [`notch-convergence.md`](../plans/notch-convergence.md#NC-D60) ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger), `NC-D60`, and `NC-D61` origin-based symlink rules), [`workspace-packs.md`](../reference/workspace-packs.md) (`WP-D1` workspace boundary), [`agent-briefings.md`](../reference/agent-briefings.md) (workspace-skill confinement).

---

## 1. Problem, terms, and scope

When a repository hosts a yolo pack in a subdirectory — selected via `git+https://...//packs/my-pack?ref=main`, `subdir = "packs/my-pack"`, a Git `local` clone, or a local `file://` entry — its canonical tools, scripts, and shared configuration files often live elsewhere in the same repository (for example `tools/my-cli` or `shared/rules/style.md`).

Today, `appendPathProblems` in [`packdecl.go`](../../internal/packdecl/packdecl.go#L1188-L1212) rejects leading `/` and `..` on `from`, [`packstage.go`](../../internal/packstage/packstage.go#L110-L163) walks only the pack directory, [`store.go`](../../internal/packsrc/store.go#L941-L1050) checks out only `Addr.Path` for fetched `//subpath` packs, and [`workingtree.go`](../../internal/packsrc/workingtree.go#L137-L195) limits `git ls-files` to `scopeOf(addrPath, subdir)`. As a result, pack authors either maintain byte-for-byte `pack-sync` mirror copies inside the pack directory or commit relative symlinks that fetched packs and `local` Git clones refuse as escaping links.

### Defined terms

- **Pack root** — the directory containing the pack's manifest (`pack.toml`, `pack.jsonc`, or `pack.json`) after applying `Addr.Path` and `subdir` ([`pack-system.md`](../reference/pack-system.md)).
- **Repository root** *(coined here)* — the enclosing source-repository root against which a pack's repo-relative source paths resolve: commit root for fetched Git packs, `git rev-parse --show-toplevel` for Git `local` clones, and the source boundary settled by [OQ-RSM2](#OQ-RSM2) for `file://` local packs.
- **Repo-relative source** *(coined here)* — a clean path anchored at the repository root rather than the pack root, declared on an ordinary `[[files]]` or `[[program]]` (`via = "pack"`) contribution.
- **Staged repo subtree** *(coined here)* — the reserved `.yolo-repo-sources/` directory inside a staged pack tree where every declared repo-relative source is materialized at `.yolo-repo-sources/<repo-rel-path>`.

### In scope

1. **Ordinary `[[files]]` content** (TOML `[[files]]` — note the plural spelling in [`toml.go`](../../internal/packdecl/toml.go#L912-L921) — and JSON `"kind": "files"` in `pack.json` / `pack.jsonc`) with one route (`into`, `agents`, or `to`), targeting either a single file or a directory tree.
2. **Pack-built `[[program]]` entries** (TOML `[[program]]` and JSON `"kind": "program"`) with `via = "pack"` ([`packtree.go`](../../internal/packdecl/packtree.go#L16-L95)): the repo-relative source names the build/source directory, while `run` remains relative to that directory and `build` executes inside it.
3. **Pack origins:** fetched Git packs (`git+https://`, `git+ssh://`, `git+file://`), Git packs with `local` clones (`LPC-D19` committed-tip default and `dirty = true`), and local `file://` directory packs (subject to [OQ-RSM2](#OQ-RSM2)).

### Deliberately out of scope (and why)

- **`[[skills]]`, `[[briefing]]`, `[[loophole]]`, `[[mcp_sign_in_bundle]]`, and `[[hook]]`:** The saved idea specifically targets `files` and `programs`. `[[skills]]` already supports external/repo Git addresses via `source = "git+...//skills/<name>?ref=..."` ([`sourcedskills.go`](../../internal/packdecl/sourcedskills.go#L13-L76)), and `[[hook]]` `from` is home-relative. Keeping v1 focused on `files` and `program` (`via = "pack"`) delivers the requested capability while leaving the `.yolo-repo-sources/` staging seam reusable if other kinds ever need it (`RSM-D1`).
- **`[[files]]` destinations, built extensions, and `provenance`:** Destination rows (`agent` + `into`) carry no source; built-extension rows already fetch from an external Git `source`; `provenance` metadata JSON stays pack-relative.
- **Embedded official packs (`packs.FS`):** Shipped packs embed only `packs/<name>` and have no external repository root at runtime; declaring a repo-relative source in an embedded pack is refused at validation (`RSM-D1`).
- **Workspace-selected packs and workspace skills:** Standing rulings [`WP-D1`](../reference/workspace-packs.md#why-its-this-way) (workspace config admits shipped bare-name packs only; repository-carried packs remain refused) and [`OQ-WS1` / `WS-D6`–`WS-D8`](../reference/agent-briefings.md#why-its-this-way) (agent-editable workspace skills are read exclusively via `confinedTree` + `openat` + `O_NOFOLLOW` in [`workspaceskills.go`](../../internal/jailcontent/workspaceskills.go#L13-L48)) remain completely unchanged (`RSM-D4`).

---

## 2. Pure vs. effectful architecture and one-writer rules

Every state transition is split between pure decision logic and an effectful filesystem/Git shell (`RSM-D2`).

```text
  pack.toml / pack.json
          │
          ▼  (PURE: internal/packdecl)
  Contribution.SourceSpec() -> { Root: Pack | Repo, Path }
          │
          ▼  (PURE: internal/packstage)
  PlanRepoSources(manifest, only, exclude) -> sorted, collapsed []RepoSource
          │
          ▼  (EFFECTFUL: internal/packsrc + internal/packstage)
  Materialize pack root + ONLY declared RepoSources into:
      <staged-pack-root>/...
      <staged-pack-root>/.yolo-repo-sources/<repo-rel-path>
          │
          ▼  (READ-ONLY CONSUMERS: internal/packload, cli/run, host apply, macosuser)
  packFilesTargets() & PackTreePrograms() read exclusively from <staged-pack-root>
```

### Pure decision layer

1. **Manifest decoding and validation (`internal/packdecl`):**
   - Both TOML (`pack.toml`) and JSON (`pack.jsonc`, `pack.json`) decode into the same `Contribution` struct, so both formats gain repo-relative sources identically (spelling settled by [OQ-RSM1](#OQ-RSM1)).
   - One pure helper, `Contribution.SourceSpec()`, returns `(root SourceRoot, cleanPath string)` so staging, digesting, linting, footprinting, file delivery, and program building never re-parse raw syntax.
   - Validation enforces: mutual exclusion with pack-relative `from`; clean relative path (`path.Clean(p) == p`, non-empty, no leading `/`, no `..` segments, no `:`, no `\`, no NUL/CR/LF); refusal of `"."` on `[[files]]` (prevents accidentally copying an entire repository into `~/`) while permitting `"."` on `[[program]]` (`via = "pack"`) when the repository root itself is the buildable module; refusal of paths inside `.git`, `.yolo`, `node_modules`, or `.yolo-repo-sources`; refusal on unsupported kinds or embedded packs.
2. **Staging planner (`internal/packstage`):**
   - Given a decoded manifest, extracts all repo-relative source paths, sorts them lexicographically, and collapses any path that is a descendant of another declared repo-relative directory (for example `tools/cli/bin` under `tools/cli`) so each file is fetched and copied at most once.
   - Maps each declared repo-relative path `P` deterministically to `.yolo-repo-sources/<P>` inside the staged pack tree.
   - Evaluates `only`/`exclude` filters consistently: if filters drop the manifest itself, no repo-relative sources are staged; otherwise each file under a repo-relative source is matched against `only`/`exclude` using its repo-relative path (users never write `.yolo-repo-sources/` in globs).

### Effectful shell and one-writer rules

- **`packsrc.Store` (under the repository mirror lock)** is the **sole writer** of commit checkout trees under `~/.local/share/yolo-jail/packs/trees/`. Existing completed trees are immutable and never modified in place.
- **`packstage.Stage`** is the **sole writer** of staged pack trees (`spec.Dest`, `pack-trees/<stamp>/<slug>`, and `staged-packs/<key>`).
- **`packload` and all renderers** (`packFilesTargets` in [`packfiles.go`](../../internal/cli/run/packfiles.go#L32-L124), `PackTreePrograms` in [`packtree.go`](../../internal/packload/packtree.go#L199-L229), `yolo host apply`, `yolo pack lint`, `yolo pack footprint`) are **read-only** consumers of the staged tree.

### One staged layout everywhere (`RSM-D3`)

Because every repo-relative source lands at `<staged-pack-root>/.yolo-repo-sources/<P>`, the staged pack tree is **100% self-contained**:

- **Reserved pack-root name:** `.yolo-repo-sources` is reserved for staged trees. If any **source pack** (fetched Git pack, `local` Git clone, local `file://` pack, embedded pack, or `yolo pack lint <dir>`) already contains a `.yolo-repo-sources` file or directory at its pack root, staging and linting refuse it with an explicit error so source packs cannot spoof or collide with materialized repo sources.
- **Podman (`/ctx/packs`), Apple Container, and `macos-user` (`StagedPackRoot`):** deliver the staged tree unchanged; no second repository bind mount is exposed to the jail.
- **Attach (`pack-trees/.live`, [`OQ-PK2`](../reference/pack-system.md#oq-pk2)):** reads the booted staged tree without re-resolving or re-staging.
- **Nested launches (`StagedFrom` / `YOLO_PACK_ROOT`):** the only origin permitted to carry a pre-existing `.yolo-repo-sources/` subtree; `packstage` preserves that subtree verbatim without walking for a repository root.
- **Host notch (`ResolvePackForProcess` in [`packresolve.go`](../../internal/config/packresolve.go#L539-L559)):** unfiltered packs without repo-relative sources continue to read in place with zero copy overhead; whenever a pack declares one or more repo-relative sources, `ResolvePackForProcess` sets `ProcessStage = true` so host verbs read the same leased `.yolo-repo-sources/` snapshot as container launches.
- **Digests (`ContentDigest` / `StagedContentDigest`):** automatically cover `.yolo-repo-sources/`, so launch diffing, process-snapshot keying, and `PackTreeDigest` stay accurate with no parallel hash walker.

---

## 3. Materialization across every pack source type

### Fetched Git packs (`internal/packsrc/store.go`)

Checking out a whole 3,000-file repository for a 50-file pack regresses cold-fetch latency by an order of magnitude ([`store.go`](../../internal/packsrc/store.go#L1036-L1047)). Instead, fetched subdirectory packs use a two-step immutable checkout (`RSM-D5`):

1. Materialize or reuse the pack subdirectory checkout (`trees/<commit>-<subdirKey(a.Path)>`) and read its manifest to obtain the pure sorted list of repo-relative paths `R`.
2. If `R` is empty, nothing changes. If `R` is non-empty, compute `repoCheckoutKey(a.Path, R) = sha256(a.Path + "\x00" + strings.Join(R, "\x00"))[:12]` and materialize `trees/<commit>-<repoCheckoutKey>` under the mirror lock:
   - Verify every path in `R` exists at `commit` (`git rev-parse --verify <commit>:<p>`) and is not a gitlink (`160000`) before creating the directory.
   - Run **one** batched `prefetchBlobs` and **one** `checkoutTree` with a private empty `GIT_INDEX_FILE` and literal pathspecs `[literalPathspec(a.Path), literalPathspec(p1), ...]`.
   - Write `.yolo-complete` last. Existing `trees/<commit>-<subdirKey>` is never mutated, and bounded store GC reclaims `trees/<commit>-<key>` uniformly.
3. **Version-skew snapshot invalidation (launch and host-process caches):**
   - `snapshotKey` in [`packfastpath.go`](../../internal/cli/run/packfastpath.go#L79-L100) currently hashes `(kind, source, commit, subdir, only, exclude, followSymlinks)` with no format version under the unversioned [`PackSnapshotsDir()`](../../internal/paths/paths.go#L1036-L1041), and `snapshotStage` stores the tree immediately after `packstage.Stage` before manifest decoding. Under [OQ-RSM1](#OQ-RSM1) Option A, an older `yolo` that skips `from_repo` via `SkewNotes` caches a tree **without** `.yolo-repo-sources/`; after upgrading `yolo`, the same `(source, commit, subdir)` would hit that stale snapshot and miss the declared repo sources. To prevent this, **`snapshotKey` adds a staging-format version token** (`packSnapshotFormat = "yolo-pack-snapshots/v2"`), partitioning post-upgrade launch snapshots from all pre-upgrade entries while staying deterministic within one `yolo` version (where `(source, commit, subdir)` determines the manifest and `R`).
   - **`stagedPackFormat` in [`processtree.go`](../../internal/packload/processtree.go#L25) must also be bumped** (`"yolo-staged-packs/v1"` → `"yolo-staged-packs/v2"`): for immutable fetched Git packs, `ProcessPackDir` keys the host process snapshot on `(stagedPackFormat, root, commit, slug, only, exclude, follow)` ([`packresolve.go`](../../internal/config/packresolve.go#L409-L414)), so bumping `stagedPackFormat` cleanly separates post-upgrade host snapshots containing `.yolo-repo-sources/` from pre-upgrade `v1` trees cached for the same commit.

### Git packs with `local` clones (`internal/packsrc/workingtree.go`)

`ResolveWorkingTree` already computes `top` via `git -C <clone> rev-parse --show-toplevel` and enforces [`LPC-D13`](../reference/local-pack-clones.md#why-its-this-way) (fetched-pack confinement, no escaping symlinks) and [`LPC-D19`](../reference/local-pack-clones.md#why-its-this-way) (committed branch tip by default; working tree only when `dirty = true`).

1. Read the pack manifest from the committed tip (when `dirty = false`) or working tree (when `dirty = true`) to obtain `R`.
2. Extend `planCommittedTree` and `planWorkingTree` to collect and validate both `scopeOf(addrPath, subdir)` and each `p` in `R` anchored at `top`, rejecting any symlink escaping `top`, skipping gitlinks (`160000`), and excluding `.git`, `.yolo`, and `node_modules`.
3. Stage the pack directory into `wt.Root` and each `p` in `R` into `wt.Root/.yolo-repo-sources/<p>`.

### Local `file://` directory packs

Repository-root discovery for bare `file://` entries without `subdir` is open in [OQ-RSM2](#OQ-RSM2). Once the repository root is determined, `packstage.Stage` copies the pack directory and stages each `p` in `R` from the repository root into `spec.Dest/.yolo-repo-sources/<p>` under the configured local-pack symlink rule (`followsSymlinks(entry) == true`, per [`OQ-NC9` / `NC-D60`](../plans/notch-convergence.md#NC-D60)) detailed in [§4](#4-confinement-invariants-failure-modes-and-bounds).

### Linting and footprint (`yolo pack lint`, `yolo pack footprint`)

- `yolo pack lint` resolves every repo-relative source through the same planner and strict repo-root confined reader (honoring [`NC-D61`](../plans/notch-convergence.md#NC-D61): CLI directory inspection enforces the published-pack no-escape rule), reporting missing targets, escaping symlinks, gitlinks, pre-existing `.yolo-repo-sources/`, or disallowed origins as errors rather than checking `<pack-root>/<from>`.
- `yolo pack footprint` lists repo-relative `[[files]]` and `[[program]]` sources with their canonical repo path and delivery destination so capability disclosures stay truthful.

---

## 4. Confinement invariants, failure modes, and bounds

### Origin-based confinement (`RSM-D4`)

Repo-relative source staging follows the same origin-based symlink boundary that `yolo` already enforces on `from` ([`followsSymlinks`](../../internal/config/packresolve.go#L520-L535), [`OQ-NC9` / `NC-D60` / `NC-D61`](../plans/notch-convergence.md#NC-D60), [`LPC-D13`](../reference/local-pack-clones.md#why-its-this-way)):

- **Fetched Git packs, Git `local` clones (`LPC-D13`), and CLI directory reads (`yolo pack lint <dir>`, `yolo pack footprint <dir>` per `NC-D61`):** `FollowSymlinks = false`. Every repo-relative source read is confined strictly to the repository root using descriptor-relative `O_NOFOLLOW` / `os.Root` traversal ([`walkroot.go`](../../internal/nofollow/walkroot.go#L12-L45), [`nofollow.go`](../../internal/nofollow/nofollow.go#L1-L100)). Any symlink whose resolved target leaves the repository root is refused as a hard error (never silently skipped or dereferenced). In-repo regular-file symlinks materialize as plain files only after verifying the resolved target stays inside the repository root; directory symlinks are refused.
- **Configured local `file://` packs (`followsSymlinks(entry) == true` per [`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) / [`NC-D60`](../plans/notch-convergence.md#NC-D60)):** [`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) ruled A that a user-configured local `file://` pack follows symlinks wherever they point at every notch without exception, protecting dotfile-manager layouts (`rcm`, `stow`, `chezmoi`). Repo-relative sources in a configured local `file://` pack follow the same `Spec.FollowSymlinks = true` rule as `from` in that pack — dereferencing file and directory symlinks as plain files into `.yolo-repo-sources/<p>` — while still refusing dangling symlinks, symlink loops, and manifest path traversal (`..`, leading `/`).
- **Universal exclusions and reserved directory:** Across every origin, `.git`, `.yolo`, `node_modules`, and Git submodule gitlinks (`160000`) are never staged; non-regular special files (FIFOs, sockets, device nodes) are refused; and a pre-existing `.yolo-repo-sources` entry in any source pack root is refused (accepted only from a pre-staged `StagedFrom` / `YOLO_PACK_ROOT` tree).
- **No boundary bleed:** Workspace skills remain solely on [`workspaceskills.go`](../../internal/jailcontent/workspaceskills.go#L13-L48) ([`OQ-WS1`](../reference/agent-briefings.md#why-its-this-way), never following links); workspace config pack selection remains solely on [`WP-D1`](../reference/workspace-packs.md#why-its-this-way).

### Degenerate inputs, failure paths, concurrency, and existing state

- **Degenerate inputs:**
  - Zero repo-relative declarations: zero extra Git calls, zero `.yolo-repo-sources/` directory created, identical behavior to today.
  - Overlapping declarations (e.g., `tools/cli` and `tools/cli/sub`): planner collapses descendants so files are copied once; both contributions still resolve cleanly to `.yolo-repo-sources/<their path>`.
  - `"."` on `[[files]]`: refused at validation. `"."` on `[[program]]` (`via = "pack"`): permitted, skipping `.git`, `.yolo`, `node_modules`, and pack store markers.
  - Empty directory target: staged as an empty directory (or flagged by `PackTreeResolve` if `run` is absent).
  - Source pack whose own root already contains `.yolo-repo-sources`: refused at staging and lint (only `StagedFrom` / `YOLO_PACK_ROOT` trees may carry `.yolo-repo-sources/`).
- **Failure paths:**
  - Missing repo-relative path at commit or on disk: hard launch/lint error naming the pack, commit or repo root, and missing path (never a silent skip).
  - Offline / `ReadOnlyStore` launch without the needed `trees/<commit>-<key>` checkout: fails closed with an actionable message pointing to a host launch refresh.
  - `local` clone with an escaping symlink or unreadable repo-relative path: falls back to origin's pinned copy with the existing `ResolveWorkingTree` disclosure naming the exact path and reason.
  - Bare `file://` pack without a valid repository root (under [OQ-RSM2](#OQ-RSM2) Option A): fails closed naming `source` + `subdir` as the fix.
- **Concurrency and ordering:**
  - Concurrent launches targeting the same `(commit, a.Path, R)` serialize on `packsrc.Store`'s mirror lock; `.yolo-complete` is written last, so incomplete checkouts are discarded and re-materialized cleanly.
  - Per-launch `pack-trees/<stamp>/<slug>` directories are write-once; running jails and attaches never observe partial staging.
- **Existing state and upgrades:**
  - Existing `pack.toml`, `pack.jsonc`, and `pack.json` manifests without repo-relative sources require zero migration and behave identically.
  - Existing `trees/<commit>-<subdirKey>` store checkouts remain valid and untouched.
  - Pre-upgrade launch snapshots in `pack-snapshots/` (written by an older `yolo` that skipped `from_repo` via `SkewNotes` without `.yolo-repo-sources/`) are bypassed automatically on upgrade because `snapshotKey` includes `packSnapshotFormat = "yolo-pack-snapshots/v2"`.
  - Pre-upgrade host process snapshots in `staged-packs/` (written under `yolo-staged-packs/v1`) are bypassed automatically on upgrade because `stagedPackFormat` bumps to `"yolo-staged-packs/v2"`, and existing dead-lease GC reclaims old `v1` entries.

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
5. **Local `file://` symlink parity ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger) / [`NC-D60`](../plans/notch-convergence.md#NC-D60)) and CLI lint confinement (`NC-D61`):** A configured local `file://` pack (with `subdir`) whose repo-relative source contains a dotfile-manager file or directory symlink materializes the link targets as plain files into `.yolo-repo-sources/` at launch and `yolo host apply` (while still refusing dangling links and loops); running `yolo pack lint <dir>` on the same directory refuses the escaping symlink per `NC-D61`.
6. **Upgrade cache invalidation (version skew):** Seeding `pack-snapshots/` with a pre-upgrade snapshot (old unversioned key, no `.yolo-repo-sources/`) and `staged-packs/` with a `yolo-staged-packs/v1` entry for the same `(source, commit, subdir)`, then launching and running `yolo host apply` on the upgraded `yolo`, misses both stale caches and materializes `.yolo-repo-sources/`.
7. **Confinement and reserved-directory proof:** `..` segments, absolute paths, colons, escaping symlinks (on fetched packs, `local` clones, and `yolo pack lint`), gitlinks, `.git` paths, pre-existing `.yolo-repo-sources/` in a source pack root, and embedded-pack repo-relative sources all fail closed in `packdecl` validation and `packstage` staging; `StagedFrom` nested launches preserve `.yolo-repo-sources/`; existing workspace-skill (`workspaceskills.go`) and workspace-pack (`WP-D1`) refusal tests remain green.

---

## 6. Open Questions

1. 💬 **OQ-RSM1: How should `pack.toml` and `pack.json` spell a repo-relative source path?**

   A repository author maintains `packs/demo/pack.toml` (or `pack.json`) and wants to deliver `tools/demo-cli` and `shared/style.md` without mirroring them under `packs/demo/`. Today `from` is always pack-relative, and older `yolo` builds rely on unknown-field `SkewNotes` (`PF-D68`/`PF-D75`) to tell users when a manifest needs a newer `yolo`.

   - **A — Dedicated `from_repo` field (mutually exclusive with `from`).** Authors write `from_repo = "tools/demo-cli"`. `from` stays strictly pack-relative, and older `yolo` builds report `from_repo` in `SkewNotes` with an `update yolo` hint.
   - **B — `//` prefix on existing `from`.** Authors write `from = "//tools/demo-cli"`, echoing `git+...//subpath`. Reuses one key, but older `yolo` builds fail with `"must be relative, not absolute"` and no upgrade hint.

   <!-- vantage: question id=OQ-RSM1 leaning="A (Dedicated from_repo field) — keeps from unambiguously pack-relative and preserves PF-D68/PF-D75 version-skew upgrade hints." -->

   _Leaning:_ A (Dedicated `from_repo` field) — keeps `from` unambiguously pack-relative and preserves `PF-D68`/`PF-D75` version-skew upgrade hints.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-RSM2: Should a bare `file://` local pack without `subdir` walk upward to discover an enclosing Git repository root?**

   A developer tests a monorepo pack locally. If they configure `source = "file:///repo"` with `subdir = "packs/demo"`, the repository root is already explicit. If they configure bare `source = "file:///repo/packs/demo"` without `subdir`, resolving a repo-relative source requires either walking above the configured directory to find `.git` or refusing until `subdir` is set.

   - **A — Explicit boundary only (no upward `.git` walk).** Repo-relative sources work for `git+...`, Git `local` clones, and `file://` with `subdir`. Bare `file://` fails closed with the exact `source` + `subdir` fix, never reading above the configured path or treating a dotfiles `$HOME` as a repo root.
   - **B — Upward `.git` discovery for bare `file://`.** Bare `file:///repo/packs/demo` works without config changes, refusing only when no `.git` ancestor exists or the root is `$HOME`.

   <!-- vantage: question id=OQ-RSM2 leaning="A (Explicit boundary only) — never reads above the user's configured source directory and gives a one-line source + subdir fix." -->

   _Leaning:_ A (Explicit boundary only) — never reads above the user's configured source directory and gives a one-line `source` + `subdir` fix.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 7. Decision Ledger

All `RSM-D1` through `RSM-D5` rows below are designer decisions grounded in [`item-idea-8e8368206f.txt`](../intake/item-idea-8e8368206f.txt) and standing repository rulings (reversible by the owner).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="RSM-D1"></a>`RSM-D1` | *Designer decision (reversible by the owner).* Scope v1 repo-relative sources to ordinary `[[files]]` content (`into`/`agents`/`to`) and `[[program]]` (`via = "pack"`) across `pack.toml`, `pack.jsonc`, and `pack.json`; keep `[[skills]]`, `[[briefing]]`, `[[loophole]]`, `[[hook]]`, `provenance`, and embedded official packs unchanged. | 2026-12-24 | [§1](#1-problem-terms-and-scope) | No |
| <a id="RSM-D2"></a>`RSM-D2` | *Designer decision (reversible by the owner).* Split pure manifest parsing (`Contribution.SourceSpec()`) and path collapsing/filtering (`PlanRepoSources`) from effectful Git materialization and staging, with `packsrc.Store` sole writer of commit trees and `packstage.Stage` sole writer of staged pack trees. | 2026-12-24 | [§2](#2-pure-vs-effectful-architecture-and-one-writer-rules) | No |
| <a id="RSM-D3"></a>`RSM-D3` | *Designer decision (reversible by the owner).* Materialize all declared repo-relative sources into `<staged-pack-root>/.yolo-repo-sources/<repo-rel-path>`, refuse pre-existing `.yolo-repo-sources` in any source pack root (accepting it only from `StagedFrom` / `YOLO_PACK_ROOT`), and set `ProcessStage = true` in `ResolvePackForProcess` when any repo-relative source is present. | 2026-12-24 | [§2](#2-pure-vs-effectful-architecture-and-one-writer-rules) | No |
| <a id="RSM-D4"></a>`RSM-D4` | *Designer decision (reversible by the owner), honoring standing rulings [`OQ-NC9` / `NC-D60` / `NC-D61`](../plans/notch-convergence.md#NC-D60) and [`LPC-D13`](../reference/local-pack-clones.md#why-its-this-way).* Match origin-based symlink rules on repo-relative sources: enforce strict descriptor-confined `O_NOFOLLOW` / `os.Root` repo-root confinement (refusing escaping symlinks and directory symlinks) on fetched Git packs, `local` Git clones (`LPC-D13`), and CLI `yolo pack lint`/`footprint` (`NC-D61`); follow symlinks (`Spec.FollowSymlinks = true`, still refusing dangling links and loops) on configured local `file://` packs ([`OQ-NC9`](../plans/notch-convergence.md#7-decision-ledger)/[`NC-D60`](../plans/notch-convergence.md#NC-D60)); exclude `.git`, `.yolo`, `node_modules`, gitlinks, and special files everywhere; leave `WP-D1` and `workspaceskills.go` untouched. | 2026-12-24 | [§4](#4-confinement-invariants-failure-modes-and-bounds) | No |
| <a id="RSM-D5"></a>`RSM-D5` | *Designer decision (reversible by the owner).* Materialize fetched Git packs that declare repo-relative sources into an immutable `trees/<commit>-<hash(subdir + sorted(repoPaths))>` checkout via one batched `prefetchBlobs` and literal-pathspec `checkoutTree`, extend `planCommittedTree` / `planWorkingTree` in `workingtree.go` to preserve `LPC-D19` and `LPC-D13`, add a staging-format version (`packSnapshotFormat = "yolo-pack-snapshots/v2"`) to `snapshotKey` (`packfastpath.go`), and bump `stagedPackFormat` (`processtree.go`) to `"yolo-staged-packs/v2"` so pre-upgrade caches cannot serve trees missing `.yolo-repo-sources/`. | 2026-12-24 | [§3](#3-materialization-across-every-pack-source-type) | No |

---

## 8. Queue hand-off

### Route repo-relative pack source rulings into build items

Repositories that keep a pack in a subdirectory currently have to maintain byte-for-byte mirror copies of canonical files and tools so the pack can deliver them, because every pack source path is restricted to the pack directory and escaping symlinks are refused for fetched packs and local clones. Both open questions in [§6](#6-open-questions) are already decided by standing repository rulings rather than requiring a blocking owner hold: [`PF-D68`](../reference/patched-forks.md#PF-D68)/[`PF-D75`](../reference/patched-forks.md#PF-D75) (`DecodeForUse` unknown-field `SkewNotes` upgrade hints) prune [OQ-RSM1](#OQ-RSM1) to Option A (dedicated `from_repo` field mutually exclusive with `from`), and the explicit-boundary confinement and happy-path rules ([`happy-path-principle.md`](../reference/happy-path-principle.md)) prune [OQ-RSM2](#OQ-RSM2) to Option A (explicit `source` + `subdir` boundary only, no upward `.git` walk for bare `file://` packs). This item settles both as designer decisions (explicitly marked reversible by the owner, never presented as owner rulings), compacts the specification, and splits it into ordered build items covering manifest validation, sparse Git and local-clone materialization, snapshot-cache format versioning, origin-appropriate staging, and file and program delivery.

- **Outcomes:**
  - Settle [OQ-RSM1](#OQ-RSM1) (Option A: dedicated `from_repo` field) and [OQ-RSM2](#OQ-RSM2) (Option A: explicit `source` + `subdir` boundary only, no upward `.git` walk) as designer decisions (reversible by the owner) grounded in standing rulings, compact them into the normative design body and decision ledger, and mark the design ready to build.
  - Author a companion implementation plan with concrete, ordered build items covering manifest parsing, sparse Git and local-clone staging, cache format versioning, origin-appropriate symlink handling, and file and program rendering.
  - Update the roadmap entry to link both the settled design and its companion build plan.
- **Agent Details:**
  - **Ref:** [this design](#pack-files-and-programs-from-canonical-repo-paths-without-pack-sync-mirrors) ([OQ-RSM1](#OQ-RSM1), [OQ-RSM2](#OQ-RSM2), [`RSM-D1`](#RSM-D1)–[`RSM-D5`](#RSM-D5)), [`PF-D68`](../reference/patched-forks.md#PF-D68)/[`PF-D75`](../reference/patched-forks.md#PF-D75), [`happy-path-principle.md`](../reference/happy-path-principle.md), and [`item-idea-8e8368206f.txt`](../intake/item-idea-8e8368206f.txt).
  - **Where:** `docs/design/pack-repo-relative-sources.md`, `docs/design/pack-repo-relative-sources-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:**

```bash
uvx vantage-check check --strict docs/design/pack-repo-relative-sources.md docs/design/pack-repo-relative-sources-plan.md docs/plans/roadmap.md
uvx vantage-check index
```

<!-- tillr: item id="item-design-pack-repo-relative-sources" seat="design" paths="docs/design/pack-repo-relative-sources.md,docs/design/pack-repo-relative-sources-plan.md,docs/plans/roadmap.md" from="item-idea-8e8368206f" prose="2" -->

- **c1:** Settle [OQ-RSM1](#OQ-RSM1) (Option A: dedicated `from_repo` field mutually exclusive with `from`, preserving [`PF-D68`](../reference/patched-forks.md#PF-D68)/[`PF-D75`](../reference/patched-forks.md#PF-D75) `SkewNotes` upgrade hints) and [OQ-RSM2](#OQ-RSM2) (Option A: explicit `source` + `subdir` boundary only, no upward `.git` walk for bare `file://` packs) as **designer decisions (reversible by the owner)** — never presented as owner rulings — compact them into the normative body and [Decision Ledger](#7-decision-ledger) (`RSM-D6`, `RSM-D7`) of [`pack-repo-relative-sources.md`](pack-repo-relative-sources.md), remove the answered question scaffolds, and set frontmatter `status: accepted` and `stage: DECIDED`.
- **c2:** Author the companion implementation plan (`docs/design/pack-repo-relative-sources-plan.md`) with ordered build items covering `internal/packdecl` validation (`pack.toml`/`pack.json`), sparse Git and `local`-clone repo-source materialization (`internal/packsrc`), `.yolo-repo-sources/` staging and reserved-directory refusal (`internal/packstage`, `internal/config`), launch and process snapshot format versioning (`internal/cli/run/packfastpath.go`, `internal/packload/processtree.go`), `[[files]]` and `via = "pack"` `[[program]]` delivery + lint/footprint (`internal/packload`, `internal/cli/run`), and confinement/upgrade regression tests.
- **c3:** Update [`roadmap.md`](../plans/roadmap.md) to link the settled design and companion plan, and verify `uvx vantage-check check --strict` and `uvx vantage-check index` pass with zero errors and zero open questions remaining on the design.
