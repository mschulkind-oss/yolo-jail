---
title: "CircleCI-style keyed build caches and extra tool caches for sealed builds"
date: 2026-12-10
status: accepted
stage: DECIDED
tags: [storage, cache, seal, forks, build, performance]
summary: "Extend sealed container build caching beyond Go/npm with unkeyed pnpm, uv, and Cargo registry/git caches under build-cache/ (CBC-D1) and host-side, CircleCI-style checksum-keyed directory snapshots declared in pack manifests (CBC-D2–CBC-D5), stored in a separate host-only build-cache-keyed/ store visible to yolo stores and LRU/age-pruned by yolo prune (CBC-D6), with native macos-user builds deferred to a follow-on (CBC-D7). Designer decisions CBC-D1–CBC-D7 (2026-12-10) are reversible by the owner."
next: "Execute the remaining three build items in §7 Queue hand-off (extra unkeyed tool caches, host-side keyed cache store and forkbuild wiring, and yolo stores / yolo prune integration); manifest schema and template parser (CBC-D2, CBC-D3) are landed on trunk"
vantage:
  status-chip: true
---

# CircleCI-style keyed build caches and extra tool caches for sealed builds

**Status:** 2026-12-11 (evidence verified at `584e9a507`; Part 1 `t1` and `t3` `yolo stores`/`yolo prune` wiring are in the tree). [CBC-D2](#CBC-D2) and [CBC-D3](#CBC-D3) (manifest `build_caches` schema and pure, fuzz-tested key template parser) are built on trunk (`881dc24e9`). [CBC-D1](#CBC-D1), [CBC-D4](#CBC-D4), [CBC-D5](#CBC-D5), [CBC-D6](#CBC-D6), and [CBC-D7](#CBC-D7) are not built on trunk yet; their `Built` rows in [§6 Decision Ledger](#6-decision-ledger) remain `No` on trunk and on code-only build branches until each item lands on trunk. All decisions ([CBC-D1](#CBC-D1)–[CBC-D7](#CBC-D7)) are designer decisions from 2026-12-10, reversible by the owner.

> **In short.** Unkeyed download caches (`GOCACHE`, `GOMODCACHE`, `NPM_CONFIG_CACHE`, plus pnpm, uv, and Cargo) eliminate network refetches, while host-side, checksum-keyed directory snapshots (`node_modules`, `tsconfig.tsbuildinfo`, build outputs) eliminate full dependency extraction and incremental recompilation across 1-line patch rebuilds — without ever exposing the snapshot store to the untrusted build jail.

**Why it matters.** Even with warm package download caches, rebuilding a patched monorepo fork such as `pi-fork` after a 1-line patch still spends 6–10 minutes unpacking `node_modules` and running cold TypeScript/native builds from scratch because every sealed build starts in an empty staging checkout.

**The shape.** Extra unkeyed tool caches (`pnpm-store`, `uv`, `cargo-registry`, `cargo-git`) join `~/.local/share/yolo-jail/build-cache/` mounted at `/var/cache/yolo-build`, while declarative `[[program.build_caches]]` / `[[files.build_caches]]` snapshots are restored into `staging/src` and saved back strictly on the host using a separate, never-mounted `~/.local/share/yolo-jail/build-cache-keyed/` store.

**Cost.** Adds a `build_caches` manifest field and pure template parser to `packdecl`, a host-only `.tar.gz` snapshot store under `GlobalStorage()`, and per-scope LRU + `--cache-age` reclamation in `yolo stores` and `yolo prune`.

**Start at [§2 Design decisions](#2-design-decisions)** — the host-only keyed store boundary, manifest contract, and restore/save lifecycle.

**Needs your ruling:** None. Every decision is settled in [§6 Decision Ledger](#6-decision-ledger); [CBC-D1](#CBC-D1)–[CBC-D7](#CBC-D7) are designer decisions that the owner may overturn.

**Reads with:** [`sealed-build-cache.md`](sealed-build-cache.md) (Part 1 unkeyed Go/npm store, `SBC-D1`–`SBC-D6`), [`forked-programs-as-packs.md`](../reference/forked-programs-as-packs.md) (THE SEAL, `FP-D9`–`FP-D26`), [`disk-footprint.md`](../reference/disk-footprint.md) (`yolo stores` and `yolo prune` rules), and [`item-idea-c9da6e3a03.txt`](../intake/item-idea-c9da6e3a03.txt) (the verbatim saved idea).

---

## 1. Problem and current state

Part 1 ([`sealed-build-cache.md`](sealed-build-cache.md), `SBC-D1`–`SBC-D6`) introduced a dedicated, credential-free persistent cache store at `~/.local/share/yolo-jail/build-cache/` (`paths.SealedBuildCacheDir()`), mounted into sealed container builds at `/var/cache/yolo-build` with `GOCACHE`, `GOMODCACHE`, `NPM_CONFIG_CACHE`, and `npm_config_cache` pointed at it, along with `yolo stores` inventory and `yolo prune` age reclamation (Tasks `t1` and `t3` are landed at `7c7f2923e`; `internal/cli/run/seal.go`, `internal/cli/run/assemble.go`, `internal/prune/cachepurge.go`, `internal/prune/prunecmd.go`, `internal/cli/stores/inventory.go`).

Two gaps keep real fork rebuilds slow:

1. **Other ecosystems still start cold.** Sealed builds using `pnpm`, `uv`, or `cargo` still download every package/crate/wheel from scratch into the throwaway staging workspace (`CARGO_HOME` is pinned to `/mise/cargo` inside the build's ephemeral `build-mise` directory in `commonEnvBlock` of `internal/cli/run/assemble.go`).
2. **Download caches alone do not cache workspace build artifacts.** Even when `NPM_CONFIG_CACHE` is warm, rebuilding a patched TypeScript/Node monorepo such as `pi-fork` after a 1-line patch still unpacks tens of thousands of files into `node_modules`, runs native addon builds, and recompiles every workspace package because `tsconfig.tsbuildinfo` and `node_modules` are discarded with `staging/src`.

All sealed source builds — plain forks, patched forks, patched extensions (`[[files]]` with `source` + `patches`/`patch_branch`), and pack-tree programs (`via = "pack"` with `build`) — flow through `buildFork` in `internal/cli/forkbuild.go`, which prepares `staging/src` on the host, launches the sealed build jail, verifies `forkBuildWorkspaceReclaimable` (jail known gone), and admits the build output before cleaning up `staging`.

## 2. Design decisions

Every decision below is a **designer decision (2026-12-10, reversible by the owner)** applying standing rulings ([`FP-D9`](../reference/forked-programs-as-packs.md#FP-D9)–[`FP-D26`](../reference/forked-programs-as-packs.md#FP-D26), [`SBC-D1`](sealed-build-cache.md#SBC-D1)–[`SBC-D6`](sealed-build-cache.md#SBC-D6), [`disk-footprint.md`](../reference/disk-footprint.md), TCB Principles 1–5, convention over configuration, and no silent fallbacks).

### 2.1 Extra unkeyed tool caches under `build-cache/` (`CBC-D1`)

*Designer decision (2026-12-10, reversible by the owner).*

Extend `ensureSealedBuildCache()` (`internal/cli/run/seal.go`) and `commonEnvBlock` (`internal/cli/run/assemble.go`) so every sealed container build provisions and wires four additional credential-free tool cache directories under `paths.SealedBuildCacheDir()` (`~/.local/share/yolo-jail/build-cache/`):

| Subdir under `build-cache/` | Container path | Container wiring (sealed builds only) |
| :--- | :--- | :--- |
| `pnpm-store` | `/var/cache/yolo-build/pnpm-store` | `PNPM_STORE_DIR=/var/cache/yolo-build/pnpm-store` |
| `uv` | `/var/cache/yolo-build/uv` | `UV_CACHE_DIR=/var/cache/yolo-build/uv` |
| `cargo-registry` | `/var/cache/yolo-build/cargo-registry` | Symlink `<staging>/.yolo/home/build-mise/cargo/registry` → `/var/cache/yolo-build/cargo-registry` |
| `cargo-git` | `/var/cache/yolo-build/cargo-git` | Symlink `<staging>/.yolo/home/build-mise/cargo/git` → `/var/cache/yolo-build/cargo-git` |

**Why Cargo uses symlinks inside `build-mise/cargo/` instead of sharing `CARGO_HOME` or adding nested bind mounts:**

- `CARGO_HOME` stays `/mise/cargo` (inside the build's throwaway `build-mise` dir), so `bin/`, `config.toml`, `credentials.toml`, and `.crates.toml` never persist across sealed builds (`TestNoStoreNamesAConfigOrCredentialPath`).
- Binding `/mise/cargo/registry` directly would create a nested bind mount inside `/mise`, which Apple Container rejects (`SBC-D2`). Symlinking from the build's own `build-mise/cargo/` into the already-mounted `/var/cache/yolo-build/` works identically on both Podman and Apple Container with zero extra bind mounts.
- **Cargo concurrency lock:** Cargo serializes registry/git unpacking via an `flock` on `$CARGO_HOME/.package-cache` (and `.package-cache-mutate`). `ensureSealedBuildCache()` creates an empty regular lock file `build-cache/cargo-registry/.package-cache` (mode `0o644`), and `sealedStores` also symlinks `<build-mise>/cargo/.package-cache` → `/var/cache/yolo-build/cargo-registry/.package-cache` so concurrent sealed Cargo builds share the advisory lock without sharing any Cargo config or credentials.
- **Zero-config convention:** These four subdirs are always provisioned alongside `go-build`, `go-mod`, and `npm` on sealed container launches (zero cost when unused; fail-loud if `ensureSealedBuildCache()` cannot create them, per `SBC-D4`). `sealedEnvAllowlist` in `seal_test.go` adds `PNPM_STORE_DIR` and `UV_CACHE_DIR`.
- **Reclamation:** `PurgeSealedBuildCache` (`SBC-D5`) adds `"pnpm-store"`, `"uv"`, `"cargo-registry"`, and `"cargo-git"` to its `PurgeCacheByAgeFrom` list under `--cache-age` (default `30` days), holding `.package-cache` via `cacheHeld`.

### 2.2 Declarative manifest schema (`CBC-D2`)

*Designer decision (2026-12-10, reversible by the owner).*

Add an optional `build_caches` list to buildable contributions on `packdecl.Contribution` (`[[program.build_caches]]` and `[[files.build_caches]]` in `pack.toml`, and `build_caches` in legacy `pack.json`, projected onto `packdecl.Install.BuildCaches` and `packload.Fork.BuildCaches`):

```toml
[[program]]
bin = "pi"
via = "source"
fork_of = "pi"
source = "git+https://github.com/..."
patch_branch = "git+https://github.com/...?ref=patches"
build = "npm ci && npm run build && ..."
produces = [".npm-global/bin/pi", "..."]

  [[program.build_caches]]
  key = 'v1-node-{{ .Platform }}-{{ checksum "package-lock.json" }}'
  restore_keys = [
    'v1-node-{{ .Platform }}-',
  ]
  paths = ["node_modules", "packages/*/tsconfig.tsbuildinfo"]
```

**Schema and load-time validation rules (enforced by `packdecl` on `yolo config check` and pack load):**

- **Allowed only with `build`:** Refused on any contribution whose `build` field is empty (such as `via = "npm"`, `via = "brew"`, static `files`, or `loophole`), naming the field and why.
- **Bounds:** When present, `build_caches` must contain `1`–`8` entries; each entry requires a non-empty `key`, optional `restore_keys` (`0`–`8` non-empty strings, no duplicates), and required `paths` (`1`–`32` non-empty strings, no exact duplicates within one entry or across entries on the same contribution).
- **Path grammar:** Every element of `paths` is a slash-separated relative path or `filepath.Glob`-style pattern (supporting `*`, `?`, `[...]`, and `**` recursive segment wildcards) relative to `src/` (the build checkout root). Absolute paths, empty segments, `.` or `..` segments, backslashes, NUL bytes, and anything targeting `.git` or `.git/...` are refused at load time.
- **Excluded from build artifact identity (`recipe`):** `BuildCaches` is strictly a build-acceleration hint and is **excluded** from `Install.SourceRecipe()` and `Install.PackTreeRecipe()`. Editing a cache key template never invalidates already-admitted capture entries in `captures/`.

### 2.3 Pure, fuzz-tested key template grammar (`CBC-D3`)

*Designer decision (2026-12-10, reversible by the owner).*

Because `pack.toml` manifests can come from untrusted or workspace-selected packs (TCB Principle 3), `key` and `restore_keys` are parsed by a dedicated, linear-time, **pure template parser** in `internal/buildcache` — **never** Go's `text/template` and **never** reading host environment variables or executing commands.

Supported placeholders:

| Placeholder | Resolved value |
| :--- | :--- |
| `{{ checksum "<relpath>" }}` | Lowercase hex SHA-256 of the file at `<relpath>` inside `staging/src` (opened strictly with `os.Root` + `O_NOFOLLOW`; any symlink escaping `staging/src` is refused). If `<relpath>` is absent, renders the fixed sentinel `absent` (distinct from a 0-byte file's SHA-256). |
| `{{ .Platform }}` | Target build platform with `/` replaced by `-` (for example `linux-amd64`, `linux-arm64`, `darwin-arm64`). |
| `{{ .OS }}` | Target OS (`linux`, `darwin`). |
| `{{ .Arch }}` | Target architecture (`amd64`, `arm64`). |
| `{{ .Branch }}` | Source ref/branch name sanitized to `[A-Za-z0-9._-]`, or `detached` when pinned to a bare commit/tag or pack-tree source. |
| `{{ .Toolchain }}` | Short 16-hex-char SHA-256 of the build jail's image identity + declared `node_floor` (busting native-addon caches when the build image or Node floor changes). |

**Validation and limits:**

- Unknown placeholders, unclosed `{{`, nested `{{`, or invalid `<relpath>` (absolute, `..`, NUL, backslash) are hard errors at manifest validation time (`packdecl`).
- Rendered keys are capped at `512` bytes; literal characters outside `[A-Za-z0-9._:@/-]` are refused at validation time.
- The template parser and glob/path validator carry a Go `testing.F` fuzz target with checked-in `testdata/fuzz/` seeds replayed under `just check-ci` (TCB Principle 3).

### 2.4 Host-only keyed snapshot store (`CBC-D4`)

*Designer decision (2026-12-10, reversible by the owner).*

Keyed directory snapshots live in a **dedicated host-only store** separate from `paths.SealedBuildCacheDir()`:

```text
~/.local/share/yolo-jail/build-cache-keyed/
  <scope-sha256-16>/
    <entry-sha256-16>.tar.gz
    <entry-sha256-16>.meta.json
```

(`paths.SealedKeyedCacheDir()`, leaf constant `SealedKeyedCacheLeaf = "build-cache-keyed"` under `paths.GlobalStorage()`).

**Why a separate host-only store rather than a subdir under `build-cache/`:**

- `SBC-D2` mounts `paths.SealedBuildCacheDir()` whole at `/var/cache/yolo-build`. Keeping keyed snapshots in a sibling directory (`build-cache-keyed/`) makes the security boundary a top-level invariant: **`SealedKeyedCacheDir()` is NEVER mounted into any container or Seatbelt profile**, and `seal_test.go` asserts it never appears in any launch argv.
- An untrusted build script running inside a sealed container can never read, enumerate, or tamper with another pack's or another key's snapshots.
- **Namespace isolation:** `<scope-sha256-16>` hashes the canonical tuple `(pack_name, contribution_kind, bin_or_into, target_platform)`. Even if two packs declare identical `key = 'v1-{{ checksum "package-lock.json" }}'`, or a pack author omits `{{ .Platform }}`, snapshots never collide across packs, targets, or architectures.
- **Metadata file (`.meta.json`):** Stores `{ "version": 1, "format": "tar+gzip", "scope": "...", "key": "<rendered-key>", "created_at": "<rfc3339>", "paths": [...] }` so `restore_keys` prefix matching reads rendered keys cleanly without relying on filesystem-unsafe filenames, and future compression formats remain cleanly extensible.
- **Archive format:** Stdlib `archive/tar` + `compress/gzip` (`gzip.BestSpeed`, zero new `vendor/` dependencies). Storing each snapshot as one `.tar.gz` file makes atomic saves a single rename, prevents host inode exhaustion from 50k-file `node_modules` trees, and makes `yolo stores` and `yolo prune` O(snapshots) instead of O(hundreds of thousands of files).

### 2.5 Host-side restore, save, safety, and concurrency lifecycle (`CBC-D5`)

*Designer decision (2026-12-10, reversible by the owner).*

All keyed cache operations run **on the host** inside `buildFork` (`internal/cli/forkbuild.go`), never inside the build jail:

1. **Trigger — Restore (after source checkout/patch replay into `staging/src`, before `runJail`):**
   - For each declared `build_caches` entry in order:
     - Evaluate `key` and `restore_keys` against `staging/src`.
     - Look for an exact `key` match in the scope directory.
     - If absent, walk `restore_keys` in declared order and select the snapshot with the newest mtime whose `.meta.json` `key` has that prefix (strict prefix match).
     - On hit: touch the matched `.tar.gz` and `.meta.json` mtimes to `now` (true LRU), and extract into `staging/src` using strict host-side confinement:
       - Allow only regular files, directories, and **relative symlinks whose lexical target stays strictly inside `staging/src`** (preserving `node_modules/.bin/*` and pnpm internal links).
       - Reject absolute paths, `..` traversal, escaping symlinks, hardlinks, and device/FIFO/socket nodes.
       - **Never overwrite an existing file in `staging/src`:** if the fresh checkout or patch replay already placed a file at a destination path, skip overwriting it (so stale cache bytes can never mask patched source files).
     - Disclose hit/miss (`exact`, `prefix`, or `miss`) and key in the build log (`launch.log` / build output).
   - **Corrupt archive failure path:** If a matched snapshot fails decompression, tar parsing, or confinement checks during restore, unlink the corrupt `.tar.gz` + `.meta.json`, emit a loud warning in the build log naming the key and reason, and continue with the next candidate or a cold build (never fail a fork build because of a corrupt cache archive).

2. **Trigger — Save (only after `runJail` exits 0, `lifetimeReturned` is true, `forkBuildWorkspaceReclaimable` proves the build jail is known gone, and `captureStagedWithAdmission` admits the build):**
   - Running save strictly after `forkBuildWorkspaceReclaimable` eliminates host↔container TOCTOU races on `staging/src`.
   - Running save strictly after capture admission ensures failed or unadmitted builds never pollute the keyed cache.
   - For each `build_caches` entry whose exact `key` was **not** already present before the build:
     - Expand `paths` globs inside `staging/src` with `O_NOFOLLOW` traversal. If no files match, disclose a note and skip saving an empty archive.
     - Stream regular files, directories, and intra-workspace relative symlinks into `<scope>/.tmp.<entry-hash>.<pid>.<rand>.tar.gz` (plus `.tmp.*.meta.json`).
     - **Escape refusal:** If any matched path contains a symlink resolving outside `staging/src` or a special file (FIFO/device/socket), abort saving that cache entry, remove the temp files, and emit a loud warning naming the offending path (without failing the already-admitted build).
     - **Immutable exact keys & concurrency:** Atomically link/rename the `.tar.gz` and `.meta.json` into place using first-writer-wins (`os.Link` / non-overwriting commit or `O_EXCL` check). If a concurrent build already saved the exact key while this build ran, discard the temp files cleanly and keep the winner.
     - **Per-scope LRU cap:** Immediately after committing a new snapshot, if the scope directory holds more than **`5` snapshots** (default cap), delete the oldest snapshots by mtime (both `.tar.gz` and `.meta.json`) down to `5`.
   - **Host I/O failure path:** If creating `SealedKeyedCacheDir()` or writing a snapshot fails (for example disk full or read-only filesystem), emit a loud warning with an actionable next step (check free space / permissions on `~/.local/share/yolo-jail/build-cache-keyed`) and leave the build result intact — never fail silently.

**One-writer ownership:** Only host-side `buildFork` writes snapshots into `build-cache-keyed/`; only `buildFork`'s post-save per-scope LRU trim and `prune.PurgeSealedKeyedCache` (via `yolo prune --apply`) remove them.

### 2.6 Visibility and reclamation (`CBC-D6`)

*Designer decision (2026-12-10, reversible by the owner).*

- **`yolo stores` (`internal/cli/stores/inventory.go`):**
  - `build-cache-keyed/` appears automatically under `SectionState` (`yolo's state dir`) with stable key `state.build-cache-keyed`.
  - Register `paths.SealedKeyedCacheLeaf` (`"build-cache-keyed"`) in `stateReclaimers` with `Verdict: VerdictYolo`, `Func: "PurgeSealedKeyedCache"`, detail `"keyed build cache snapshots older than --cache-age"`, and trigger `"yolo prune --apply"`. `TestEveryNamedReclaimerExists` pins the symbol.
  - Update `state.build-cache`'s detail text (`SBC-D5`) to reflect the expanded tool set (`go-build, go-mod, npm, pnpm-store, uv, and cargo caches older than --cache-age`).
- **`yolo prune` (`internal/prune/`):**
  - Export `PurgeSealedKeyedCache(root string, olderThanDays float64, apply bool, now time.Time, guard Guard, deadline time.Time) CachePurgeResult`.
  - Governed by the existing `--cache-age` flag (default `30` days), `--apply` vs dry-run, `prune.Guard` mtime recheck, and `CachePurgeBudget` (`60s`). Absent `build-cache-keyed/` is a quiet no-op (`0 B`, `0 files`).
  - Treats each snapshot pair (`<hash>.tar.gz` + `<hash>.meta.json`) as one unit (stale when the `.tar.gz` mtime — refreshed on every restore hit — is older than the cutoff and passes `guard`).
  - Also sweeps orphaned `.tmp.*` files older than `1` hour and removes now-empty `<scope>` directories when `apply == true`.
- **Existing state:** On upgrade, `build-cache-keyed/` does not exist yet and is created lazily on the first sealed build with `build_caches`. Existing `build-cache/{go-build,go-mod,npm}` directories from Part 1 (`SBC-D1`) remain untouched in place.

### 2.7 Backend scope (`CBC-D7`)

*Designer decision (2026-12-10, reversible by the owner).*

- **Phase 1 (this design):** Container sealed builds on `podman` (Linux and macOS) and Apple `container` (macOS), matching [`SBC-D6`](sealed-build-cache.md#SBC-D6).
- **Deferred follow-on:** Native darwin `macos-user` sealed builds (`macosuser.RunForkBuildAct`, [`FP-D24`](../reference/forked-programs-as-packs.md#FP-D24)). Because `RunForkBuildAct` copies `staging/src` into `/Users/Shared/yolo-captures/fork-<id>/src` for `_yolojail` and sweeps that tree on exit without copying `src` back, `macos-user` keyed-cache save and unkeyed tool caches belong in the macOS follow-on slice alongside [`SBC-D6`](sealed-build-cache.md#SBC-D6) (with Mac CI proof). On `macos-user` builds today, `build_caches` declarations are accepted at validation time and skipped with a clear build-log note until that slice lands.

## 3. Threat model, invariants, and honest non-claims

- **Host↔build boundary preserved ([`FP-D9`](../reference/forked-programs-as-packs.md#FP-D9)):** Zero host credentials, zero host tool config, and zero `GlobalCache()`/`GlobalHome()`/`GlobalMise()` paths enter either `build-cache/` or `build-cache-keyed/`. `build-cache-keyed/` is never mounted into any jail.
- **No host file disclosure via templates or symlinks:** `{{ checksum "..." }}` and snapshot save/restore use `os.Root` + `O_NOFOLLOW` confinement strictly inside `staging/src`. A malicious pack cannot read host files via `{{ checksum "../../.ssh/id_rsa" }}` or exfiltrate host files via symlinks planted during a build.
- **Honest non-claim (TCB Principle 5):**
  - Unkeyed tool caches (`build-cache/`) are shared across sealed builds on the same machine (same trade-off documented in [`sealed-build-cache.md` §3](sealed-build-cache.md#3-threat-model-invariants-and-honest-non-claims)).
  - Keyed caches (`build-cache-keyed/`) are isolated per `(pack, contribution, platform)`, so one pack cannot poison another pack's keyed snapshots. Within a *single* pack's fork, a malicious earlier build of that same fork could leave crafted files in a declared cached path that a later build of the same fork restores (without overwriting checked-out source files). Operators wanting a completely cold rebuild can run `yolo prune --apply --cache-age 0` or remove `~/.local/share/yolo-jail/build-cache-keyed/`.
- **Forbidden behavior:**
  - Never mount `build-cache-keyed/` into any sealed or unsealed jail.
  - Never point `CARGO_HOME` itself at `/var/cache/yolo-build` (only `registry`, `git`, and `.package-cache`).
  - Never use Go's `text/template` or expose host environment variables in cache key templates.
  - Never overwrite an existing file in `staging/src` during snapshot restore.
  - Never save a keyed snapshot before `forkBuildWorkspaceReclaimable` and capture admission succeed.
  - Never include `build_caches` in `SourceRecipe()` or `PackTreeRecipe()`.

## 4. What done looks like

1. **Extra unkeyed tool caches warm across builds:** Sealed container builds using `pnpm`, `uv`, or `cargo` reuse `~/.local/share/yolo-jail/build-cache/{pnpm-store,uv,cargo-registry,cargo-git}` while keeping `CARGO_HOME` ephemeral under `/mise/cargo` and preserving all seal invariants in `seal_test.go`.
2. **Manifest + fuzz-tested template parser:** `pack.toml` (`[[program.build_caches]]`, `[[files.build_caches]]`) and legacy `pack.json` decode, validate, and reject malformed templates/paths at load time without affecting `SourceRecipe()`; `testdata/fuzz/` seeds replay cleanly under `just check-ci`.
3. **Host-side keyed cache hits drop rebuild time:** Rebuilding a fork with a 1-line source patch (unchanged lockfile) logs an exact or prefix cache hit, restores `node_modules` / `tsconfig.tsbuildinfo` into `staging/src` without overwriting patched source files, runs the sealed build warm, and saves new exact keys atomically after admission (never mounting `build-cache-keyed/` into the container).
4. **Inventory and reclamation:** `yolo stores` reports both `state.build-cache` and `state.build-cache-keyed` under `yolo's state dir` with `VerdictYolo` and their reclaimers; `yolo prune` dry-run and `--apply` reclaim stale snapshots and orphaned temp files under `--cache-age`, and per-scope LRU keeps at most 5 snapshots per scope.

## 5. Open Questions

None. All decisions follow from standing rulings ([`FP-D9`](../reference/forked-programs-as-packs.md#FP-D9)–[`FP-D26`](../reference/forked-programs-as-packs.md#FP-D26), [`SBC-D1`](sealed-build-cache.md#SBC-D1)–[`SBC-D6`](sealed-build-cache.md#SBC-D6), [`disk-footprint.md`](../reference/disk-footprint.md), and TCB Principles 1–5) and are recorded below as reversible designer decisions.

## 6. Decision Ledger

All `CBC-D*` rows below are **designer's decisions (2026-12-10, reversible by the owner)**; none is an owner ruling.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CBC-D1"></a>`CBC-D1` | **Designer's decision (reversible by owner):** Extend `paths.SealedBuildCacheDir()` (`~/.local/share/yolo-jail/build-cache/`) with `pnpm-store`, `uv`, `cargo-registry`, and `cargo-git`; set `PNPM_STORE_DIR` and `UV_CACHE_DIR` in sealed container launches; symlink `<build-mise>/cargo/{registry,git,.package-cache}` into `/var/cache/yolo-build/` so `CARGO_HOME` stays ephemeral and Apple Container avoids nested bind mounts; add all four subdirs to `PurgeSealedBuildCache`. | 2026-12-10 | [§2.1](#21-extra-unkeyed-tool-caches-under-build-cache-cbc-d1) | No |
| <a id="CBC-D2"></a>`CBC-D2` | **Designer's decision (reversible by owner):** Add `build_caches` (`key`, `restore_keys`, `paths`) to buildable `[[program]]` and `[[files]]` contributions in `pack.toml` and legacy `pack.json`, validated strictly at load time (1–8 entries, relative non-escaping paths excluding `.git`), and excluded from `SourceRecipe()`/`PackTreeRecipe()`. | 2026-12-10 | [§2.2](#22-declarative-manifest-schema-cbc-d2) | Yes |
| <a id="CBC-D3"></a>`CBC-D3` | **Designer's decision (reversible by owner):** Parse `key` and `restore_keys` with a pure, linear-time, fuzz-tested template parser (`{{ checksum "<relpath>" }}` with `O_NOFOLLOW` confinement, `{{ .Platform }}`, `{{ .OS }}`, `{{ .Arch }}`, `{{ .Branch }}`, `{{ .Toolchain }}`) — never `text/template`, never host env access, with checked-in `testdata/fuzz/` seeds. | 2026-12-10 | [§2.3](#23-pure-fuzz-tested-key-template-grammar-cbc-d3) | Yes |
| <a id="CBC-D4"></a>`CBC-D4` | **Designer's decision (reversible by owner):** Store keyed snapshots in a separate, host-only store at `paths.SealedKeyedCacheDir()` (`~/.local/share/yolo-jail/build-cache-keyed/`), scoped by `(pack, contribution, platform)` hash, as `.tar.gz` (`gzip.BestSpeed`) + `.meta.json` pairs, and never mount it into any jail. | 2026-12-10 | [§2.4](#24-host-only-keyed-snapshot-store-cbc-d4) | No |
| <a id="CBC-D5"></a>`CBC-D5` | **Designer's decision (reversible by owner):** Run keyed cache restore and save strictly on the host in `buildFork` — restore after checkout/patch replay without overwriting existing checkout files, and save only after `rc == 0`, `forkBuildWorkspaceReclaimable`, and capture admission, with immutable exact keys (first-writer-wins atomic commit), `O_NOFOLLOW`/no-escape enforcement, corrupt-archive quarantine, and a per-scope LRU cap of 5 snapshots. | 2026-12-10 | [§2.5](#25-host-side-restore-save-safety-and-concurrency-lifecycle-cbc-d5) | No |
| <a id="CBC-D6"></a>`CBC-D6` | **Designer's decision (reversible by owner):** Inventory `build-cache-keyed/` in `yolo stores` (`state.build-cache-keyed`, `VerdictYolo`, `PurgeSealedKeyedCache`) and reclaim stale snapshot units (plus orphaned `.tmp.*` files older than 1 hour) in `yolo prune` under `--cache-age` (default 30d), `prune.Guard`, and `CachePurgeBudget`. | 2026-12-10 | [§2.6](#26-visibility-and-reclamation-cbc-d6) | No |
| <a id="CBC-D7"></a>`CBC-D7` | **Designer's decision (reversible by owner):** Phase 1 covers container sealed builds (`podman` and Apple `container`); native darwin `macos-user` sealed builds defer unkeyed tool caches and keyed-cache save to the macOS follow-on slice alongside `SBC-D6`. | 2026-12-10 | [§2.7](#27-backend-scope-cbc-d7) | No |

## 7. Queue hand-off

### Add pnpm, uv, and Cargo caches to sealed builds

Part 1 of sealed build caching keeps Go and npm downloads warm across sealed container builds, but packs built with pnpm, uv, or Cargo still re-download every package, wheel, and crate from scratch on every rebuild. Extending the shared sealed build cache to cover pnpm, uv, and Cargo's registry and git caches eliminates repeated network fetches across all major toolchains while keeping Cargo's config, credentials, and installed binaries isolated inside each build's ephemeral workspace.

- **Outcomes:**
  - Provision credential-free pnpm, uv, and Cargo registry/git directories inside the sealed build cache and wire them into sealed container launches without sharing Cargo's home directory or adding nested bind mounts.
  - Share Cargo's advisory package-cache lock across concurrent sealed builds so parallel Cargo builds do not race while unpacking crates.
  - Extend the sealed build cache pruner and store inventory descriptions to cover the four new tool cache directories under the existing cache-age window.
- **Agent Details:**
  - **Ref:** [`docs/design/circleci-style-build-caches.md#21-extra-unkeyed-tool-caches-under-build-cache-cbc-d1`](circleci-style-build-caches.md#21-extra-unkeyed-tool-caches-under-build-cache-cbc-d1) (`CBC-D1`).
  - **Where:** `internal/cli/run/seal.go`, `internal/cli/run/assemble.go`, `internal/cli/run/seal_test.go`, `internal/prune/cachepurge.go`, `internal/prune/sealedbuildcache_test.go`, `internal/cli/stores/inventory.go`. This item is code-only and does not edit `docs/design/circleci-style-build-caches.md`; frontmatter `next:`, `**Status:**`, §1 current state, and the `CBC-D1` ledger `Built` row remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/cli/run ./internal/prune ./internal/cli/stores`; assert sealed container argvs export `PNPM_STORE_DIR` and `UV_CACHE_DIR` under `/var/cache/yolo-build`, leave `CARGO_HOME=/mise/cargo`, create `build-mise/cargo/{registry,git,.package-cache}` symlinks into `/var/cache/yolo-build/`, keep unsealed launches unchanged, and include a `TCB-Audit:` trailer if any CODEOWNERS file is touched.

<!-- tillr: item id="item-build-sealed-extra-tool-caches" seat="build" paths="internal/cli/run/seal.go,internal/cli/run/assemble.go,internal/cli/run/seal_test.go,internal/prune/cachepurge.go,internal/prune/sealedbuildcache_test.go,internal/cli/stores/inventory.go" from="item-idea-c9da6e3a03" prose="2" -->

- **c1:** `ensureSealedBuildCache()` creates `pnpm-store`, `uv`, `cargo-registry`, and `cargo-git` (`0o755`) plus `cargo-registry/.package-cache` (`0o644`) under `paths.SealedBuildCacheDir()`, failing loud on error (`CBC-D1`).
- **c2:** `commonEnvBlock` sets `PNPM_STORE_DIR=/var/cache/yolo-build/pnpm-store` and `UV_CACHE_DIR=/var/cache/yolo-build/uv` on sealed container launches only, leaving `CARGO_HOME=/mise/cargo` and unsealed launches unchanged (`CBC-D1`).
- **c3:** `sealedStores` links `<build-mise>/cargo/{registry,git,.package-cache}` to `/var/cache/yolo-build/{cargo-registry,cargo-git,cargo-registry/.package-cache}` with no nested bind mounts (`CBC-D1`).
- **c4:** `seal_test.go` allowlists `PNPM_STORE_DIR` and `UV_CACHE_DIR` and verifies sealed launches set them while keeping `CARGO_HOME` inside `/mise/cargo` and unsealed launches untouched (`CBC-D1`).
- **c5:** `PurgeSealedBuildCache` purges stale entries in `pnpm-store`, `uv`, `cargo-registry`, and `cargo-git` under `--cache-age` while holding `.package-cache`, and `yolo stores` updates `state.build-cache` detail text (`CBC-D1`, `CBC-D6`).

### Add build cache declarations and fuzz-tested template parser

Pack authors need a declarative way to name the lockfile-keyed directories that make fork rebuilds fast (such as `node_modules` and TypeScript incremental build info) without embedding arbitrary scripts or risking host file disclosure from untrusted manifests. Adding a validated build-cache schema to pack manifests alongside a pure, fuzz-tested key template parser lets authors declare cache keys and fallback prefixes that are checked immediately at config validation time and never invalidate already-built artifacts.

- **Outcomes:**
  - Support declarative cache entries with key templates, fallback prefixes, and relative paths on buildable program and file contributions in both TOML and legacy JSON pack manifests.
  - Validate cache key templates, path patterns, and bounds at manifest load time while keeping cache hints out of build artifact identity.
  - Provide a pure, linear-time template parser and checksum evaluator with symlink confinement and checked-in fuzz corpora.
- **Agent Details:**
  - **Ref:** [`docs/design/circleci-style-build-caches.md#22-declarative-manifest-schema-cbc-d2`](circleci-style-build-caches.md#22-declarative-manifest-schema-cbc-d2), [`#23-pure-fuzz-tested-key-template-grammar-cbc-d3`](circleci-style-build-caches.md#23-pure-fuzz-tested-key-template-grammar-cbc-d3) (`CBC-D2`, `CBC-D3`).
  - **Where:** `internal/packdecl/` (schema, TOML/JSON decode/encode, validation, recipe projection), `internal/packload/` (`Fork.BuildCaches`), `internal/buildcache/` (new package: template parser, checksum/placeholder evaluator, path/glob validator, `fuzz_test.go`, `testdata/fuzz/`). This item is code-only and does not edit `docs/design/circleci-style-build-caches.md`; `CBC-D2` and `CBC-D3` ledger `Built` rows remain `No` on the branch and flip to `Yes` after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/packdecl ./internal/packload ./internal/buildcache`; assert valid TOML/JSON parity, load-time refusal of non-build contributions, absolute/`..`/`.git` paths, unknown placeholders, escaping checksum symlinks, `SourceRecipe()`/`PackTreeRecipe()` invariance, and clean replay of `testdata/fuzz/` seeds.

<!-- tillr: item id="item-build-keyed-cache-manifest-and-template" seat="build" paths="internal/packdecl/,internal/packload/,internal/buildcache/" from="item-idea-c9da6e3a03" prose="2" -->

- **c1:** `packdecl` decodes and encodes `build_caches` (`key`, `restore_keys`, `paths`) on `[[program]]` and `[[files]]` contributions in both `pack.toml` and legacy `pack.json`, and projects them onto `Install.BuildCaches` and `packload.Fork.BuildCaches` (`CBC-D2`).
- **c2:** Manifest validation enforces `build != ""`, entry/key/path count bounds, no duplicate paths across entries on one contribution, and strict relative path rules rejecting absolute paths, `..`, backslashes, NUL bytes, and `.git` (`CBC-D2`).
- **c3:** `Install.SourceRecipe()` and `Install.PackTreeRecipe()` exclude `BuildCaches` so editing cache declarations does not invalidate admitted capture entries (`CBC-D2`).
- **c4:** `internal/buildcache` implements the pure template parser and evaluator supporting `{{ checksum "<relpath>" }}` (with `os.Root`/`O_NOFOLLOW` confinement and `absent` sentinel), `{{ .Platform }}`, `{{ .OS }}`, `{{ .Arch }}`, `{{ .Branch }}`, and `{{ .Toolchain }}` without `text/template` or host env access (`CBC-D3`).
- **c5:** `internal/buildcache` ships `testing.F` fuzz targets and checked-in `testdata/fuzz/` seeds covering template parsing and path/glob validation, replaying cleanly under `go test -short` (`CBC-D3`).

### Add host-side keyed cache restore and save

Even with warm download caches, rebuilding a patched fork from an empty checkout spends minutes re-extracting dependencies and running cold incremental compilers. Restoring and saving keyed directory snapshots strictly on the host around each sealed container build keeps the snapshot store completely outside the build jail, prevents stale cache files from overwriting patched source files, and ensures only admitted builds commit immutable snapshots.

- **Outcomes:**
  - Create a dedicated host-only keyed snapshot store under yolo's global storage that is never mounted into any jail and scopes snapshots by pack, target, and platform.
  - Restore exact or newest prefix-matched snapshots into the staging checkout before the build jail starts, skipping any files already present in the checkout and quarantining corrupt archives with a clear log warning.
  - Save declared paths as atomic compressed tarballs only after the build jail is proven gone and its output is admitted, enforcing symlink confinement, first-writer-wins immutability, and a per-scope LRU cap of 5 snapshots.
- **Agent Details:**
  - **Ref:** [`docs/design/circleci-style-build-caches.md#24-host-only-keyed-snapshot-store-cbc-d4`](circleci-style-build-caches.md#24-host-only-keyed-snapshot-store-cbc-d4), [`#25-host-side-restore-save-safety-and-concurrency-lifecycle-cbc-d5`](circleci-style-build-caches.md#25-host-side-restore-save-safety-and-concurrency-lifecycle-cbc-d5), [`#27-backend-scope-cbc-d7`](circleci-style-build-caches.md#27-backend-scope-cbc-d7) (`CBC-D4`, `CBC-D5`, `CBC-D7`).
  - **Where:** `internal/paths/paths.go`, `internal/paths/paths_test.go`, `internal/buildcache/` (store, tar+gzip save/restore, confinement, LRU cap), `internal/cli/forkbuild.go`, `internal/cli/forkbuild_test.go`, `internal/cli/run/seal_test.go`. This item is code-only and does not edit `docs/design/circleci-style-build-caches.md`; frontmatter `next:`, `**Status:**`, and the `CBC-D4`, `CBC-D5`, and `CBC-D7` ledger `Built` rows remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/paths ./internal/buildcache ./internal/cli ./internal/cli/run`; assert exact hit, `restore_keys` newest-mtime fallback, no-overwrite of existing checkout files, intra-workspace relative symlinks preserved while escaping symlinks are rejected on save and restore, corrupt archive quarantine, atomic concurrent save (first-writer-wins), per-scope 5-snapshot LRU cap, save skipped on failed/unadmitted build, and `seal_test.go` proving `SealedKeyedCacheDir()` is never bound into any jail.

<!-- tillr: item id="item-build-keyed-cache-store-and-forkbuild" seat="build" paths="internal/paths/paths.go,internal/paths/paths_test.go,internal/buildcache/,internal/cli/forkbuild.go,internal/cli/forkbuild_test.go,internal/cli/run/seal_test.go" from="item-idea-c9da6e3a03" prose="2" -->

- **c1:** `paths.SealedKeyedCacheLeaf` (`"build-cache-keyed"`), `paths.SealedKeyedCacheDir()`, and `paths.SealedKeyedCacheDirUnder(home)` resolve under `paths.GlobalStorage()` without overlapping `GlobalCache()`, `GlobalHome()`, `GlobalMise()`, or `SealedBuildCacheDir()` (`CBC-D4`).
- **c2:** `internal/buildcache` implements host-side restore (exact key then newest-by-mtime `restore_keys` prefix match, mtime LRU touch, no-overwrite of existing files in `staging/src`, intra-workspace relative symlinks preserved, escaping symlinks/special files rejected, corrupt archive unlinked with disclosed warning) (`CBC-D4`, `CBC-D5`).
- **c3:** `internal/buildcache` implements host-side `.tar.gz` (`gzip.BestSpeed`) + `.meta.json` save with `O_NOFOLLOW`/no-escape validation, immutable exact keys via temp file + first-writer-wins atomic commit, and per-scope LRU trim to at most 5 snapshots (`CBC-D4`, `CBC-D5`).
- **c4:** `buildFork` (`internal/cli/forkbuild.go`) invokes restore after source prep and before `runJail` and invokes save only after `rc == 0`, `lifetimeReturned`, `forkBuildWorkspaceReclaimable`, and capture admission succeed, disclosing hit/miss/save status in build output (and skipping with a note on `macos-user` per `CBC-D7`) (`CBC-D5`, `CBC-D7`).
- **c5:** `seal_test.go` asserts `paths.SealedKeyedCacheDir()` never appears in any sealed or unsealed container bind mount (`CBC-D4`).

### Add inventory and pruning for keyed build caches

Keyed build cache snapshots can accumulate across abandoned forks or old platforms if they are invisible to disk accounting and cleanup. Registering the keyed build cache store in the store inventory and wiring a unit-safe age and orphan pruner into the cache pruner gives operators clear visibility into disk usage and predictable reclamation under the existing cache-age window.

- **Outcomes:**
  - Report the keyed build cache store under yolo's state directory in the store inventory with yolo ownership and its named reclaimer.
  - Reclaim stale snapshot pairs older than the cache-age window and orphaned temporary files older than one hour, respecting dry-run mode, modification-time rechecks, and the purge time budget.
  - Remove empty scope directories after pruning and treat an absent keyed cache store as a quiet no-op.
- **Agent Details:**
  - **Ref:** [`docs/design/circleci-style-build-caches.md#26-visibility-and-reclamation-cbc-d6`](circleci-style-build-caches.md#26-visibility-and-reclamation-cbc-d6) (`CBC-D6`).
  - **Where:** `internal/prune/cachepurge.go`, `internal/prune/prunecmd.go`, `internal/prune/sealedkeyedcache_test.go` (new), `internal/cli/stores/inventory.go`, `internal/cli/stores/inventory_test.go`. This item is code-only and does not edit `docs/design/circleci-style-build-caches.md`; frontmatter `next:`, `**Status:**`, and the `CBC-D6` ledger `Built` row remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/prune ./internal/cli/stores`; assert `TestEveryNamedReclaimerExists`, `state.build-cache-keyed` inventory row (`VerdictYolo`, `PurgeSealedKeyedCache`), dry-run vs `--apply` snapshot-pair removal, LRU-refreshed snapshots kept, `guard` veto, orphaned `.tmp.*` sweep (>1h only), empty scope dir cleanup, and absent-dir no-op.

<!-- tillr: item id="item-build-keyed-cache-stores-and-prune" seat="build" paths="internal/prune/cachepurge.go,internal/prune/prunecmd.go,internal/prune/sealedkeyedcache_test.go,internal/cli/stores/inventory.go,internal/cli/stores/inventory_test.go" from="item-idea-c9da6e3a03" prose="2" -->

- **c1:** `prune.PurgeSealedKeyedCache` reclaims stale `<hash>.tar.gz` + `<hash>.meta.json` snapshot units older than `olderThanDays` (keyed off `.tar.gz` mtime), respecting `apply`, `guard`, and `deadline`, and quietly no-ops when the directory is absent (`CBC-D6`).
- **c2:** `prune.PurgeSealedKeyedCache` sweeps orphaned `.tmp.*` files older than 1 hour and removes empty scope directories when `apply == true` (`CBC-D6`).
- **c3:** `yolo prune` (`internal/prune/prunecmd.go`) invokes `PurgeSealedKeyedCache` on `joinPath(gs, "build-cache-keyed")` (using `paths.SealedKeyedCacheLeaf` if already defined in `internal/paths/paths.go`, or the `"build-cache-keyed"` literal otherwise so this item builds independently of `internal/paths/paths.go`) under `--cache-age` (default 30 days) in both dry-run and `--apply` modes and reports reclaimed bytes and files (`CBC-D6`).
- **c4:** `internal/cli/stores/inventory.go` registers `"build-cache-keyed"` (using `paths.SealedKeyedCacheLeaf` if already defined in `internal/paths/paths.go`, or the `"build-cache-keyed"` literal otherwise so this item builds independently of `internal/paths/paths.go`) in `stateReclaimers` with `VerdictYolo`, `Func: "PurgeSealedKeyedCache"`, detail `"keyed build cache snapshots older than --cache-age"`, and trigger `"yolo prune --apply"`, passing `TestEveryNamedReclaimerExists` and an inventory unit test (`CBC-D6`).
