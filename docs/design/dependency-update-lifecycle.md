---
title: "Dependency update lifecycle, startup budgets, and caching"
date: 2026-12-03
status: in-review
stage: DESIGN
next: "Rule OQ-DU1..OQ-DU3; DU-D1 (Go-side imageIdentity), DU-D2 (MaterializeAt cache), DU-D3 (warm durable-dir report), DU-D4 (deterministic trace/benchmark CI gates), DU-D5 (yolo check floating mise warning), and the userguide page can proceed in parallel once U7b–U9 land"
tags: [updates, caching, performance, tracing, lifecycle, v0.23]
summary: "Defines one predictable update lifecycle matrix across all five moving parts of yolo-jail (host binary, Nix/OCI image, mise tools, pack programs and host_floor, git packs and extensions), concrete zero-Nix warm caching and trace-driven startup gates on Linux podman and macOS seatbelt-self, and the plain-English `userguide/` page that explains it."
vantage:
  status-chip: true
---

# Dependency update lifecycle, startup budgets, and caching

**Status:** DESIGN, 2026-12-03 (audited against `c6980de71`). Nothing in this doc is built yet; existing caching mechanisms in the tree (`floorcache.go`, `stockimage.go`, `packagesLaunchKey`, `durable.WalkBudget`) are inventoried in [Section 1](#1-what-exists-today-and-why-one-matrix-is-needed) and [Appendix A](#appendix-a-tree-verification-evidence). Startup targets are proposed gates; only the dated historical figures are measured.

> **In short.** Every dependency in yolo-jail follows one of four explicit cadences — **background + explicit command**, **explicit commit/pin only**, **once per fresh launch**, or **once per jail/host start (or `next-launch` background)** — while `v0.21.0` `yolo trace` enforces zero uncached work on warm relaunches so caches never silently stop working.

**Needs your ruling:** [OQ-DU1](#OQ-DU1) (`--offline` flag), [OQ-DU2](#OQ-DU2) (default `agent_updates = "next-launch"`), [OQ-DU3](#OQ-DU3) (`just release` wall-clock gate vs. advisory telemetry). *(Former [OQ-DU4](#OQ-DU4) is settled as a reversible designer decision, [DU-D5](#DU-D5).)*

**Reads with:** [`self-update.md`](../reference/self-update.md), [`image-staging-vs-baking.md`](../reference/image-staging-vs-baking.md), [`image-retention.md`](../reference/image-retention.md), [`local-pack-clones.md`](../reference/local-pack-clones.md), [`launcher-update-per-jail-start.md`](../reference/launcher-update-per-jail-start.md), [`host-floor-update-cadence.md`](host-floor-update-cadence.md), [`launch-update-preparation.md`](launch-update-preparation.md), [`startup-tracing.md`](startup-tracing.md), [`startup-tracing-plan.md`](startup-tracing-plan.md).

---

## 1. What exists today, and why one matrix is needed

Every moving part already has its own mechanism in the tree, and several warm-path caches have already landed, but rules, throttles, and remaining cold spots are split across seven documents:

- **Host binary (`internal/selfupdate/`, [`self-update.md`](../reference/self-update.md)):** background GitHub Releases check (24 h TTL) + explicit `yolo update` for release channels; `just install` / `just dev` snapshots never auto-check.
- **Nix flake, OCI image, and Darwin floor (`internal/image/`, `internal/darwinpkg/`, `internal/cli/run/storepackages.go`):**
  - `flake.lock` stays pinned.
  - **Already cached:** stock container images skip builds on **both** Podman and Apple Container via the `stock-<sha256>` tag (`internal/image/stockimage.go`, Apple Container tagging landed 2026-11-12); non-stock container images (`packages:` non-empty or `ImageAttrLean`) skip builds via `packagesLaunchKey` / `recordedPackagesImage` (`internal/image/autoload.go:499-517`); and `macos-user` (`seatbelt-self` / `seatbelt-yolo-account`) skips Nix completely on unchanged launches via `internal/darwinpkg/floorcache.go` (`packages.floor.json`, spanned as `macos_user.materialize.cached`).
  - **Still runs Nix on every warm launch:** (1) `EvalImageIdentity` (`internal/image/stockimage.go:258`) spawns `nix eval --impure --raw .#imageIdentity` (~0.49 s on Linux, more on macOS) on every container launch even though `flake.nix:116-121` defines `imageIdentity` as a pure SHA-256 of `flake.nix` and `flake.lock`; (2) `darwinpkg.MaterializeAt` (`internal/cli/run/storepackages.go:389`) for opt-in Linux `YOLO_STORE_PACKAGES=1` does not use `floorcache.go`.
- **`mise` tools (`internal/entrypoint/misereprovision.go`, `internal/config/validate.go:1274`):** `reprovisionMise` runs `mise install` at first session start only when `YOLO_MISE_TOOLS` / `MISE_DISABLE_TOOLS` changes; floating aliases like `"latest"` or `"stable"` silently stay at whatever version the first jail installed into `/mise`, and `yolo check` does not warn on them.
- **Pack programs & `host_floor`:** in-jail launchers check once per jail start ([`launcher-update-per-jail-start.md`](../reference/launcher-update-per-jail-start.md), `LU-D1`), and `agent_updates = "next-launch"` backgrounds builds/captures ([`launch-update-preparation.md`](launch-update-preparation.md), `stage: DECIDED`), while `host_floor` still keeps its legacy 1 h `DefaultUpdateInterval` poll (`internal/hostfloor/floor.go:205`; [`host-floor-update-cadence.md`](host-floor-update-cadence.md) awaits [`OQ-HF1`](host-floor-update-cadence.md#OQ-HF1)/[`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2)).
- **Git packs & extensions:** branch-following git packs and `skill_imports` probe `git ls-remote` every fresh launch under `PackCheckDeadline = 5s` (`internal/packsrc/refresh.go:98`, [`local-pack-clones.md`](../reference/local-pack-clones.md)); pi extensions follow `agent_updates` (sealed tree builds vs. per-start `pi update --extensions`); Claude Code pack plugins regenerate every fresh launch.
- **Durable-dir boot walk (`internal/entrypoint/durablereport.go`, `internal/entrypoint/bootsteps.go:386`):** `report_durable_dir` is already skipped on attach/session passes (`notSessionPass`, `DS-D11`) and bounded by `durable.WalkBudget = 2 * time.Second` (`internal/durable/report.go:21`) with background `yolo-jaild durable-size` spillover, but a fresh boot on a workspace with a large durable dir still spends up to 2.00 s synchronously before handing off to the background counter.
- **`yolo trace` (`internal/cli/trace.go`, `internal/perf/`):** `yolo trace list|show|export` and U6b3 carrier propagation are source-built, but `U6c`, `U7b`, `U8` (remaining host spans), `U9` (`macos-user`), and `U10` remain unbuilt ([`startup-tracing-plan.md`](startup-tracing-plan.md)), and `internal/perf/` has no `Benchmark*` functions or CI cache-hit regression gate.

---

## 2. The update lifecycle matrix

In `v0.23`, every component belongs to one row below with one cache location and one freeze/inspect path:

| Moving part | When it checks / updates | Where it is cached | Inspect / trigger / pin & freeze |
| :--- | :--- | :--- | :--- |
| **1. `yolo` host binary** | **Background (24 h TTL) + explicit apply** (`homebrew` only; `archive` prints link; `go-install`/`pipx`/`uv` refuse partial update; `just install` / `just dev` never auto-check). Running jails keep old binaries until restart | `~/.local/share/yolo-jail/update-check/state.json`, `flake-bundles/<stamp>/`, Homebrew Cellar keg | `yolo --version --full`, `yolo update [--check\|--from]`; freeze auto-checks with user `update_check = false` or `YOLO_NO_UPDATE_CHECK=1` |
| **2a. Nix flake (`flake.lock`)** | **Never automatically** (committed in the bundle; moves only on `yolo` upgrade or manual `nix flake update`) | Mounted bundle at `/opt/yolo-jail/share/yolo-jail/` | `yolo check`; pinned by `flake.lock` |
| **2b. Container image, Darwin floor & `install.nix`** | **On input change at fresh launch** (Go-side identity + input-hash cache skips `nix` when unchanged: [DU-D1](#DU-D1), [DU-D2](#DU-D2), `floorcache.go`). Failed build stops launch (`YOLO_ALLOW_STALE_IMAGE=1` opts in to stale) | `/nix/store` + durable GC roots (`build/roots/<sha16>`, 7-day non-live expiry; `packages.floor.json`), `build/last-load-<runtime>`, OCI `localhost/yolo-jail:<sha16>` / `stock-<sha256>`, temp `image-delivery/` | `yolo stores`, `yolo check`; pin `install.nix` entries with `nixpkgs` commit hash ([OQ-DU1](#OQ-DU1) for `--offline`) |
| **3. `mise` tools** | **Never auto-upgrades pinned versions**; `mise install` runs at first session start when `install.mise` / `mise.toml` changes | Linux Podman: `~/.local/share/yolo-jail/mise/` (or `mise_store`); macOS Podman: VM volume; Apple Container: per-project disk; `seatbelt-self`: `<Machine>/.yolo/mise`; usage in `.yolo-use/` (30-day prune) | `mise ls` / `mise upgrade` inside jail, `yolo stores`; pin exact versions in `[install.mise]` / `mise.toml` (`yolo check` warns on floating aliases: [DU-D5](#DU-D5)) |
| **4a. Pack programs (evergreen & captured)** | **Once per jail start** (`jail-start` id + `O_EXCL` marker) or **background (`next-launch`)** on supported backends (60 s wake, 1 h check, materialized at next launch). Captured installers refresh at 24 h age; vendor updaters (`claude`/`copilot`/`agy`) run independently | `<project>/.yolo/setups/<setup>/home/`, `~/.local/state/yolo/launch-checks/`, `~/.local/share/yolo-jail/{captures,background-advance}/` | `yolo programs ls`, `yolo --update` (`-u`), `yolo capture <prog>`; freeze with `agent_updates = false` + `[env] set` (`DISABLE_AUTOUPDATER=1`, `COPILOT_AUTO_UPDATE=false`); fallback `YOLO_USE_INSTALLED=<bin>` |
| **4b. Plain source forks & `host_floor`** | **Forks:** pinned on first launch, moved only by `yolo --update` / `yolo pack update`. **`host_floor`:** target **once per top-level `yolo host --` start** under 8 s `FloorCheckDeadline` ([`host-floor-update-cadence.md`](host-floor-update-cadence.md)) | `~/.config/yolo-jail/forks.lock.json`, `~/.local/share/yolo-jail/{host-floor,host-trees}/` | `yolo pack status`, `yolo host --update` (`-u`), `yolo check`; exclude host install with `host_floor = { "<pack>" = false }` |
| **5a. Git packs & `skill_imports`** | **Branch refs:** parallel `git ls-remote` every **fresh launch** (5 s `PackCheckDeadline`; timeout runs held copy). **Tag/commit refs:** never float. `local` reads user clone in place | `~/.local/share/yolo-jail/packs/`, `<workspace>/.yolo/pack-trees/` | `yolo pack status`, `yolo pack update`, `yolo pack install`; freeze by pinning `ref` to a tag or full commit |
| **5b. Extensions & plugins (pi / Claude)** | **Pack-built pi trees:** fresh launch or `next-launch`. **Raw pi `git:`/`npm:`:** `pi update --extensions` once per jail/host start. **Claude pack plugins:** regenerated every fresh launch (`skills_tier = "namespaced"`) | `captures/` (copied `:ro` per launch), `<store>/.yolo-refresh/`, host `~/.claude/plugins/` (when `MOD-D2` lands) | `yolo pack status`, `yolo --update`; freeze pi refresh/builds with `agent_updates = false` |

**One rule for running jails:** background checks (`yolo` binary, `next-launch` builds/captures, `git ls-remote`) never swap binaries, config files, or pack trees inside a running jail or host session. Re-launching the jail (`yolo stop` then `yolo`) is always how admitted updates take effect.

---

## 3. Concrete caching and boot-path mechanisms (`v0.23`)

*Every mechanism in this section is a designer engineering decision, reversible by the owner, constrained by standing rulings: no silent fallbacks (`PD-NF1`), no tool-name switches, and event-driven CI tests.*

### 3.1 Go-side `imageIdentity` computation ([DU-D1](#DU-D1))

`flake.nix:116-121` defines `imageIdentity` as a pure function of two files:

```nix
imageIdentity =
  "sha256:" + builtins.hashString "sha256" (
    "yolo-jail-image-identity v1\n"
    + "flake.nix ${builtins.hashFile "sha256" ./flake.nix}\n"
    + "flake.lock ${builtins.hashFile "sha256" ./flake.lock}\n"
  );
```

- **Change:** add `ComputeImageIdentity(repoRoot string) (string, bool)` in `internal/image/stockimage.go` that hashes `flake.nix` and `flake.lock` with `crypto/sha256` using the exact v1 format above. Make `EvalImageIdentityContext` try `ComputeImageIdentity` first and fall back to `nix eval --impure --raw .#imageIdentity` only when either file cannot be read directly.
- **Pinning:** add a test in `internal/image/` (and keep `integration/imageskew_test.go`) verifying `ComputeImageIdentity(repoRoot)` equals `nix eval --raw .#imageIdentity` byte-for-byte, matching the two-language pin pattern of `TestNightlyWorkflowTagsTheStockImage` and `TestTheFlakeReadsOnlyTheEnvTheFloorKeyHashes`.
- **Effect:** eliminates the ~0.49 s+ `nix eval` subprocess on every warm Podman and Apple Container launch (both stock and `packagesLaunchKey` non-stock paths) with zero policy change and zero staleness risk.

### 3.2 Input-hash cache for `darwinpkg.MaterializeAt` ([DU-D2](#DU-D2))

`internal/darwinpkg/floorcache.go` already caches `Materialize` (the `macos-user` floor) in `packages.floor.json` beside `ProfileRootLink`, keyed on `(floorRecordVersion, system, argv, YOLO_EXTRA_PACKAGES, NIXPKGS_*, flake.nix, flake.lock)` and validated against both the GC root symlink target and `os.Stat(rec.ProfilePath)`.

- **Change:** reuse `floorKey` / `cachedFloor` / `recordFloor` inside `MaterializeAt` (`internal/darwinpkg/materialize.go:114`) whenever `outLink != ""` and `repoRoot != ""`, writing the record beside `outLink` (e.g., `<outLink>.floor.json` so multiple content-keyed links in `storepackages.go` never collide on one fixed `packages.floor.json` leaf).
- **Invariants:** preserve `PD-NF1` (a miss, broken symlink, or collected store path builds unconditionally; a failed build remains fatal) and only record after a successful build whose skip-list eval succeeded (`pkgs.Skipped != nil`).
- **Effect:** eliminates redundant Nix evaluations on warm `YOLO_STORE_PACKAGES=1` Linux Podman launches.

### 3.3 Non-blocking warm `report_durable_dir` ([DU-D3](#DU-D3))

`ReportDurableDir` (`internal/entrypoint/durablereport.go`) already skips attach/session passes (`notSessionPass`) and caps the synchronous walk at `durable.WalkBudget` (2.00 s) before starting `yolo-jaild durable-size` in the background. On a workspace with a large durable dir, every fresh boot still pays the full 2.00 s synchronously.

- **Change:** when `durable.LastSize(ws)` holds a complete record younger than a freshness window (24 h) and the top-level durable directory's mtime has not advanced past `MeasuredAt`, `reportDurableDir` prints the recorded size immediately without running the synchronous walk, and spawns `yolo-jaild durable-size` asynchronously to refresh it for the next launch. `durable.ScanDir` (the gone-worktree safety check) remains synchronous.
- **Effect:** removes up to 2.00 s from warm fresh boots on large workspaces while preserving the launch disclosure and background refresh.

### 3.4 Deterministic trace and benchmark CI gates ([DU-D4](#DU-D4))

The owner's standing test ruling (2026-11-06, `AGENTS.md`): *"let's make tests event drive, not based on fragile timeouts. whenever possible."* PR CI therefore never asserts wall-clock duration.

1. **Complete dark-span coverage first ([`startup-tracing-plan.md`](startup-tracing-plan.md) `U6c`, `U7b`, `U8`, `U9`):** instrument deliberate child carriers, confined jail-source ingestion, Phase 1 config/probes, per-service `launch.start_loopholes` children, and `macos_user.materialize` so unattributed dark time is **< 5%** on both Linux `podman-self` and macOS `seatbelt-self`.
2. **Recorder overhead benchmark (`internal/perf/`):** add `Benchmark*` tests in `internal/perf/` verifying recorder allocation and CPU overhead stays within the **10 ms host / 5 ms boot** budget ([`startup-tracing.md`](startup-tracing.md)).
3. **Deterministic warm-launch cache-hit test (`integration/`):** run two back-to-back launches with `YOLO_TIMING=1`, export the second launch via `yolo trace export --format chrome`, and assert **zero** uncached work spans: `0` `image.nix_build` / `nix eval` spans, `0` git fetches, `0` `mise install` acts, and `0` program installs.

### 3.5 `yolo check` warning for floating `mise` aliases ([DU-D5](#DU-D5))

Because `reprovisionMise` (`internal/entrypoint/misereprovision.go`) only runs `mise install` when `YOLO_MISE_TOOLS` / `MISE_DISABLE_TOOLS` changes, a floating alias (`"latest"`, `"stable"`) silently pins whatever version the first jail downloaded into `/mise`, causing silent drift across machines.

- **Change:** in `yolo check`, inspect the merged `[install.mise]` tool table (`config.MergeMiseTools`) and emit a non-blocking `[WARN]` for any entry whose version is `"latest"` or `"stable"` (case-insensitive), naming the exact next step: pin an exact version in `[install.mise]`, or run `mise upgrade` inside the jail when you want to advance it.
- **Scope:** inspects `[install.mise]` only (never parses arbitrary repo `mise.toml` syntax) and never refuses a launch.

### 3.6 Sibling levers owned elsewhere (dependencies, not redesigned here)

- **`host_floor` 8 s concurrent `FloorCheckDeadline`:** owned by [`host-floor-update-cadence.md`](host-floor-update-cadence.md) (replaces serial 60 s `DefaultPollTimeout` / 1 h `DefaultUpdateInterval`).
- **`next-launch` background preparation:** owned by [`launch-update-preparation.md`](launch-update-preparation.md) (`stage: DECIDED`; moves heavy fork/extension builds and captures off the foreground launch path).
- **Host package-cache aliasing (`hostcas`):** already active for `uv`, `npm`, `pip`, `cargo` on Linux `podman-self` and macOS `seatbelt-self` ([`disk-footprint.md`](../reference/disk-footprint.md), `MMP-D12`).

---

## 4. Cold vs. warm startup budgets

**Historical measurements (not targets):** on 2026-11-19 ([`startup-tracing.md`](startup-tracing.md) Appendix A), a warm Linux `podman` launch took **~12 s** to reach the agent (9.26 s host+boot, incl. 4.05 s across 7 `launch.fork_builds` checks, 1.28–3.31 s `launch.start_loopholes`, and 2.00 s in `report_durable_dir`, plus ~2.7 s session pass and provisioning), while rebuilding one fork took **~69 s**. On macOS in October 2026 ([`macos-no-vm-direction.md`](../reference/macos-no-vm-direction.md)), `seatbelt-self` took **~5.5 s** on every launch (including second terminals, since Seatbelt has no attach) and **73.61 s** cold on a hosted runner, with `macos_user.materialize` sub-span breakdown still **UNMEASURED** post-`floorcache.go`.

Proposed `v0.23` startup budgets to `session.exec` (excluding uncached remote package builds or first-time vendor downloads):

| Setup | Warm launch target (caches hot, nothing moved) | Cold launch target (first project launch, binary caches hot) | Primary remaining bottlenecks |
| :--- | :--- | :--- | :--- |
| **Linux `podman-self`** | **<= 3.5 s** (~2.0 s host/probes/services + ~1.0 s container boot + ~0.5 s session pass) | **<= 25 s** (image load/stock record + initial capture + first `mise install`) | `EvalImageIdentity` nix subprocess ([DU-D1](#DU-D1)), `fork_builds` checks ([OQ-DU2](#OQ-DU2)), 2.00 s warm `report_durable_dir` ([DU-D3](#DU-D3)), serial service starts |
| **macOS `seatbelt-self`** | **<= 2.0 s** (`floorcache.go` hit, concurrent probes, reuse running host services) | **<= 30 s** (darwin floor realization + initial pack fetch/program setup) | Unmeasured `U9` spans on `seatbelt-self`, macOS first-exec scan (~0.4 s) |

PR CI enforces deterministic cache-hit counts ([DU-D4](#DU-D4)); whether `just release` enforces these wall-clock ceilings as hard failures or records them as advisory telemetry is [OQ-DU3](#OQ-DU3).

---

## 5. One plain-English page in `userguide/`

Add **`userguide/guides/updates-and-performance.md`**, built by `vantage-md` (`scripts/build-site.sh`) and linked from `userguide/README.md`, `userguide/features.md`, `userguide/guides/packs-and-skills.md` (replacing scattered update notes), and `userguide/guides/storage.md`. Keep it under ~140 lines in five plain sections:

1. **What updates when** — a single 5-row table matching [Section 2](#2-the-update-lifecycle-matrix) without internal jargon (*Background + `yolo update`*, *Only when you change config*, *On first use per jail*, *Every launch*).
2. **How to freeze everything** — exact copy-paste `config.toml` snippet (`agent_updates = false`, `update_check = false`, pinned pack tags/commits, exact `install.mise` versions, and `[env] set` for `DISABLE_AUTOUPDATER` / `COPILOT_AUTO_UPDATE`).
3. **How to update right now** — one list of the exact commands (`yolo update`, `yolo --update`, `yolo host --update`, `yolo pack update`, `yolo capture`, `mise upgrade` inside jail) and what `YOLO_USE_INSTALLED` does when an update fails.
4. **Where caches live and how to clear them** — short pointer to `yolo stores` and `yolo prune`, linking `storage.md`.
5. **How to find out why a launch was slow** — three commands (`yolo config set perf_logging true --user` or `YOLO_TIMING=1`, `yolo trace show`, `yolo trace export -o trace.json`).

---

## 6. Open questions

1. 💬 <a id="OQ-DU1"></a>**OQ-DU1: Should `v0.23` add an explicit `--offline` launch flag (`yolo` and `yolo host`) that skips network update probes?**

   With Nix memoization settled unconditionally ([DU-D1](#DU-D1), [DU-D2](#DU-D2), `floorcache.go`), an offline launch still waits out network deadlines: 5 s `PackCheckDeadline` (`git ls-remote`), up to 8 s `FloorCheckDeadline` (or today's 60 s `DefaultPollTimeout`), and launcher `UPDATE_TIMEOUT`. On 2026-11-23 the owner remarked on offline launches: *"What's the point of launching a jail without good internet? … just because it should be able to run without network doesn't mean that it has to always."* ([`launcher-update-per-jail-start.md`](../reference/launcher-update-per-jail-start.md#the-ruling)).

   - **A — Add a `--offline` flag on `yolo` (`runFlags`) and `yolo host` that skips network update probes and runs held/installed copies.** Does not persist any config change, and preserves `PF-D81` (recorded patch failures still refuse) and `PD-NF1` (missing initial artifacts still refuse). Gives travel and air-gapped CI one explicit switch.
   - **B — Do not add `--offline`; keep existing per-layer switches (`agent_updates = false`, `update_check = false`) and bounded deadlines.** Smaller CLI surface, aligned with the 2026-11-23 remark that offline launches are rare enough not to need a dedicated flag.

   <!-- vantage: question id=OQ-DU1 leaning="A — one non-persistent `--offline` switch avoids 5–13 s deadline waits on travel/CI networks without loosening `PF-D81` or `PD-NF1`, while Nix stays fast unconditionally." -->

   _Leaning:_ A — one non-persistent `--offline` switch avoids 5–13 s deadline waits on travel/CI networks without loosening `PF-D81` or `PD-NF1`, while Nix stays fast unconditionally.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 <a id="OQ-DU2"></a>**OQ-DU2: Should `agent_updates = "next-launch"` become the default for heavy sealed builds and captures on supported backends in `v0.23`?**

   [`launch-update-preparation.md`](launch-update-preparation.md) (`stage: DECIDED`, P4) keeps `agent_updates` defaulting to `"launch"` (foreground) and makes `"next-launch"` opt-in via a detached per-user host scheduler, while the owner's 2026-11-23 ruling ([`launcher-update-per-jail-start.md`](../reference/launcher-update-per-jail-start.md#the-ruling)) states: *"We want the updates when the updates come out as long as the check is not expensive."* Heavy fork/extension builds and captures can cost 4–69 s in the foreground, exceeding the `<= 3.5 s` warm target.

   - **A — Keep `"launch"` as the default (`"next-launch"` remains opt-in).** Preserves immediate currency on first launch after a release and spawns no detached background worker by default; users who want instant startup opt in with `yolo config set agent_updates '"next-launch"' --user`.
   - **B — Default to `"next-launch"` for heavy sealed builds and captures on supported backends (`podman-self`), keeping cheap once-per-start metadata checks foreground and `--update` (`-u`) for immediate builds.** Hits the `<= 3.5 s` warm target out of the box, at the cost of running a detached background worker by default and delivering heavy updates one launch later.

   <!-- vantage: question id=OQ-DU2 leaning="B for heavy sealed builds/captures on `podman-self` (where foreground checks cost 4–69 s, violating 'as long as the check is not expensive'), keeping cheap launcher checks foreground; ask owner before changing the `launch-update-preparation.md` P4 default." -->

   _Leaning:_ B for heavy sealed builds/captures on `podman-self` (where foreground checks cost 4–69 s, matching the owner's *"as long as the check is not expensive"* boundary), keeping cheap launcher checks foreground; confirm before changing the [`launch-update-preparation.md`](launch-update-preparation.md) P4 default.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 <a id="OQ-DU3"></a>**OQ-DU3: Should `just release` enforce the cold/warm wall-clock startup budgets as hard release-blocking gates, or record them as advisory telemetry?**

   Standing ruling (the owner, 2026-11-06, `AGENTS.md`): *"let's make tests event drive, not based on fragile timeouts. whenever possible."* [DU-D4](#DU-D4) keeps PR CI strictly deterministic (zero uncached work spans). The remaining policy call is whether `just release` qualification should hard-fail on wall-clock ceilings (`<= 3.5 s` Linux `podman-self`, `<= 2.0 s` macOS `seatbelt-self`) or report them as advisory numbers beside the deterministic gate.

   - **A — Two-tier gate: deterministic cache-hit assertions in PR CI ([DU-D4](#DU-D4)) + hard wall-clock ceiling checks (`<= 3.5 s` Linux `podman-self`, `<= 2.0 s` macOS `seatbelt-self`) on quiet runners in `just release` qualification (with an explicit override hatch).** Catches both missing caches and silent wall-clock bloat before cutting a release.
   - **B — Hard deterministic cache-hit assertions and `internal/perf` benchmarks only; record and print `yolo trace show` wall-clock numbers in `just release` as advisory telemetry.** Zero risk of loaded-machine release blocks, and strictly consistent with the 2026-11-06 event-driven ruling, but slow synchronous code that still hits caches can only be caught by human review of the trace summary.

   <!-- vantage: question id=OQ-DU3 leaning="A — deterministic cache-hit counts in PR CI plus quiet-runner trace budgets at release time." -->

   _Leaning:_ A — deterministic cache-hit counts in PR CI plus quiet-runner trace budgets at release time.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 7. Decision ledger

| ID | Decision | Attribution | Date | Section | Built |
| :--- | :--- | :--- | :--- | :--- | :--- |
| <a id="DU-D1"></a>`DU-D1` | Compute `imageIdentity` in Go directly from `flake.nix` + `flake.lock` (matching `flake.nix:116-121`), falling back to `nix eval --raw .#imageIdentity` only if unreadable, pinned by a two-language spelling test. | *Designer decision, reversible by owner.* | 2026-12-03 | [§3.1](#31-go-side-imageidentity-computation-du-d1) | no |
| <a id="DU-D2"></a>`DU-D2` | Extend `internal/darwinpkg/floorcache.go` input-hash memoization to `MaterializeAt` (`YOLO_STORE_PACKAGES=1`) using per-link `<outLink>.floor.json` records validated against the GC root link and store path existence. | *Designer decision, reversible by owner.* | 2026-12-03 | [§3.2](#32-input-hash-cache-for-darwinpkgmaterializeat-du-d2) | no |
| <a id="DU-D3"></a>`DU-D3` | Serve fresh `durable.LastSize(ws)` immediately on warm fresh boots when the durable dir's mtime has not advanced and refresh asynchronously via `yolo-jaild durable-size`, keeping `durable.ScanDir` synchronous. | *Designer decision, reversible by owner.* | 2026-12-03 | [§3.3](#33-non-blocking-warm-report_durable_dir-du-d3) | no |
| <a id="DU-D4"></a>`DU-D4` | Gate PR CI on deterministic `yolo trace export --format chrome` warm-launch cache-hit counts (`0` nix evals/builds, `0` git fetches, `0` `mise install` acts, `0` program installs) and `internal/perf` `Benchmark*` overhead tests — never wall-clock pass/fail assertions in PR CI (follows owner's 2026-11-06 event-driven test ruling). | *Designer decision, reversible by owner (constrained by 2026-11-06 owner ruling).* | 2026-12-03 | [§3.4](#34-deterministic-trace-and-benchmark-ci-gates-du-d4) | no |
| <a id="DU-D5"></a><a id="OQ-DU4"></a>`DU-D5` | Emit a non-blocking `[WARN]` in `yolo check` when `[install.mise]` uses floating aliases (`"latest"`, `"stable"`), naming the next step (pin an exact version or run `mise upgrade` in-jail). Replaces former [OQ-DU4](#OQ-DU4). | *Designer decision, reversible by owner.* | 2026-12-03 | [§3.5](#35-yolo-check-warning-for-floating-mise-aliases-du-d5) | no |

---

## Appendix A: Tree verification evidence

Checked against `c6980de71` on 2026-12-03:

- **`flake.nix:116-121`:** `imageIdentity` is `"sha256:" + builtins.hashString "sha256" ("yolo-jail-image-identity v1\n" + "flake.nix ${builtins.hashFile "sha256" ./flake.nix}\n" + "flake.lock ${builtins.hashFile "sha256" ./flake.lock}\n")`, defined outside `eachDefaultSystem`.
- **`internal/image/stockimage.go:258-288, 371-376`:** `EvalImageIdentityContext` spawns `nix eval --impure --raw .#imageIdentity`; `tagStockImage` covers both `podman` and `container` (Apple Container since 2026-11-12, pinned by `TestAppleContainerStockImageIsTaggedThenSkipsTheBuild`).
- **`internal/image/autoload.go:499-517`:** `packagesLaunchKey` / `recordedPackagesImage` already skips non-stock container image builds (`ExtraPackages`, `AmbientExtraPackages`, non-default `Attr`), after calling `o.EvalIdentity(o.RepoRoot)`.
- **`internal/darwinpkg/floorcache.go:1-130` & `internal/darwinpkg/materialize.go:75-120`:** `Materialize` (`macos-user` floor) already caches via `packages.floor.json` and `macos_user.materialize.cached`; `MaterializeAt` (called by `internal/cli/run/storepackages.go:389`) does not yet call `floorKey`/`cachedFloor`/`recordFloor`.
- **`internal/entrypoint/misereprovision.go:1-75` & `internal/config/validate.go:1274-1290`:** `reprovisionMise` keys on `YOLO_MISE_TOOLS` + `MISE_DISABLE_TOOLS`; `validate.go` checks only string type; `internal/cli/check/` has no floating-alias check.
- **`internal/entrypoint/bootsteps.go:386-392`, `internal/entrypoint/durablereport.go:31-75`, `internal/durable/report.go:21`:** `report_durable_dir` has `notSessionPass` (`DS-D11`), `WalkBudget = 2 * time.Second`, `durable.LastSize(ws)`, and `startDurableCount` (`yolo-jaild durable-size`).
- **`internal/hostfloor/floor.go:205-210`:** `DefaultUpdateInterval = time.Hour`, `DefaultCaptureRefreshAge = 24 * time.Hour`.
- **`internal/packsrc/refresh.go:98`:** `PackCheckDeadline = 5 * time.Second`.
- **`internal/perf/`:** zero `Benchmark*` functions exist today (`rg -n '^func Benchmark' internal/perf/` returns empty).
- **`internal/cli/runcmd.go:163`:** `runFlags` is the canonical run-flag inventory checked by `internal/cli/runcmd_test.go`.
