---
title: "Dependency update lifecycle, startup budgets, and caching"
date: 2026-12-03
status: draft
stage: DESIGN
next: "Rule OQ-DU1..OQ-DU4, finish pending `yolo trace` spans (`U7b`–`U9`), capture cold/warm baselines on Linux podman and macOS seatbelt-self, then ship the `v0.23` cache skips, trace gates, and userguide page"
tags: [updates, caching, performance, tracing, lifecycle, v0.23]
summary: "Defines one predictable update lifecycle matrix across all five moving parts of yolo-jail (host binary, Nix/OCI image, mise tools, pack programs and host_floor, git packs and extensions), a trace-driven cold/warm startup budget gated by `v0.21.0` `yolo trace` on Linux podman and macOS seatbelt-self, and the plain-English `userguide/` page that explains it."
vantage:
  status-chip: true
---

# Dependency update lifecycle, startup budgets, and caching

**Status:** 2026-12-03. Initial `v0.23` design draft grounded in the current tree (`CHANGELOG.md` at `0.21.0`, `internal/cli/trace.go`, `internal/image/`, `internal/selfupdate/`, `internal/packsrc/`, `internal/hostfloor/`, and `internal/entrypoint/`). Startup targets are proposed gates; only the dated historical figures are measured.

> **In short.** Every dependency in yolo-jail should follow one of four explicit cadences — **background + explicit command**, **explicit commit/pin only**, **once per fresh launch**, or **once per jail/host start (or `next-launch` background)** — while `v0.21.0` `yolo trace` measures cold and warm startup so caches never silently stop working.

**Needs your ruling:** [OQ-DU1](#OQ-DU1), [OQ-DU2](#OQ-DU2), [OQ-DU3](#OQ-DU3), [OQ-DU4](#OQ-DU4).

**Reads with:** [`self-update.md`](../reference/self-update.md), [`image-staging-vs-baking.md`](../reference/image-staging-vs-baking.md), [`image-retention.md`](../reference/image-retention.md), [`local-pack-clones.md`](../reference/local-pack-clones.md), [`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md), [`host-floor-update-cadence.md`](host-floor-update-cadence.md), [`launch-update-preparation.md`](launch-update-preparation.md), [`startup-tracing.md`](startup-tracing.md).

---

## 1. What exists today, and why one matrix is needed

Every moving part already has its own mechanism in the tree, but rules and throttles are split across seven documents and three half-finished migrations:

- **Host binary (`self-update.md`):** background GitHub Releases check (24 h TTL) + explicit `yolo update` for release channels; `just install` snapshots never auto-check.
- **Nix flake & OCI image (`image-staging-vs-baking.md`, `image-retention.md`):** `flake.lock` stays pinned; every launch evaluates Nix and rebuilds/reloads when the store path moves, except Podman skips builds via the stock tag when `packages:` is empty, while Apple Container still runs a 3.2–3.5 s no-op build (`macos-no-vm-direction.md`) and no offline/skip-eval switch exists (`SkipBuild` is hardcoded `false` in `internal/cli/run/imageload.go`).
- **`mise` tools (`misereprovision.go`, `miseuse.go`):** `reprovisionMise` runs `mise install` at first session start only when `YOLO_MISE_TOOLS` / `MISE_DISABLE_TOOLS` changes; floating aliases like `"latest"` silently stay at the first installed version in `/mise`.
- **Pack programs & `host_floor`:** in-jail launchers already check once per jail start ([`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md)), and `agent_updates = "next-launch"` backgrounds builds/captures on Podman ([`launch-update-preparation.md`](launch-update-preparation.md)), while `host_floor` still keeps its legacy 1 h `DefaultUpdateInterval` poll ([`host-floor-update-cadence.md`](host-floor-update-cadence.md) awaits [`OQ-HF1`](host-floor-update-cadence.md#OQ-HF1)/[`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2)).
- **Git packs & extensions:** branch-following git packs and `skill_imports` probe `git ls-remote` every fresh launch under a 5 s `PackCheckDeadline` (`local-pack-clones.md`); pi extensions follow `agent_updates` (sealed tree builds vs. per-start `pi update --extensions`); Claude Code pack plugins regenerate every launch.
- **`yolo trace` (`0.21.0`):** `yolo trace list|show|export` and launcher/keeper carrier propagation (`U6b3`) are built, but `U6c`, `U7b`, `U8` (remaining host spans), `U9` (`macos-user`), and `U10` remain unbuilt, and `internal/perf/` has no `Benchmark` or CI regression gate.

---

## 2. The update lifecycle matrix

In `v0.23`, every component belongs to one row below with one cache location and one freeze/inspect path:

| Moving part | When it checks / updates | Where it is cached | Inspect / trigger / pin & freeze |
| :--- | :--- | :--- | :--- |
| **1. `yolo` host binary** | **Background (24 h TTL) + explicit apply** (`homebrew` only; `archive` prints link; `go-install`/`pipx`/`uv` refuse partial update; `just install` / `just dev` never auto-check). Running jails keep old binaries until restart | `~/.local/share/yolo-jail/update-check/state.json`, `flake-bundles/<stamp>/`, Homebrew Cellar keg | `yolo --version --full`, `yolo update [--check\|--from]`; freeze auto-checks with user `update_check = false` or `YOLO_NO_UPDATE_CHECK=1` |
| **2a. Nix flake (`flake.lock`)** | **Never automatically** (committed in the bundle; moves only on `yolo` upgrade or manual `nix flake update`) | Mounted bundle at `/opt/yolo-jail/share/yolo-jail/` | `yolo check`; pinned by `flake.lock` |
| **2b. Container image & `install.nix`** | **On input change at fresh launch** (or `/run/yolo/packages` via `YOLO_STORE_PACKAGES=1` on Linux Podman + nix daemon). Failed build stops launch (`YOLO_ALLOW_STALE_IMAGE=1` opts in to stale) | `/nix/store` + durable GC roots (`build/roots/<sha16>`, 7-day non-live expiry), `build/last-load-<runtime>`, OCI `localhost/yolo-jail:<sha16>`, temp `image-delivery/` | `yolo stores`, `yolo check`; pin `install.nix` entries with `nixpkgs` commit hash ([OQ-DU1](#OQ-DU1) for offline skip) |
| **3. `mise` tools** | **Never auto-upgrades pinned versions**; `mise install` runs at first session start when `install.mise` / `mise.toml` changes | Linux Podman: `~/.local/share/yolo-jail/mise/` (or `mise_store`); macOS Podman: VM volume; Apple Container: per-project disk; `seatbelt-self`: `<Machine>/.yolo/mise`; usage in `.yolo-use/` (30-day prune) | `mise ls` / `mise upgrade` inside jail, `yolo stores`; pin exact versions in `[install.mise]` / `mise.toml` ([OQ-DU4](#OQ-DU4)) |
| **4a. Pack programs (evergreen & captured)** | **Once per jail start** (`jail-start` id + `O_EXCL` marker) or **background (`next-launch`)** on Podman (60 s wake, 1 h check, materialized at next launch). Captured installers refresh at 24 h age; vendor updaters (`claude`/`copilot`/`agy`) run independently | `<project>/.yolo/setups/<setup>/home/`, `~/.local/state/yolo/launch-checks/`, `~/.local/share/yolo-jail/{captures,background-advance}/` | `yolo programs ls`, `yolo --update` (`-u`), `yolo capture <prog>`; freeze with `agent_updates = false` + `[env] set` (`DISABLE_AUTOUPDATER=1`, `COPILOT_AUTO_UPDATE=false`); fallback `YOLO_USE_INSTALLED=<bin>` |
| **4b. Plain source forks & `host_floor`** | **Forks:** pinned on first launch, moved only by `yolo --update` / `yolo pack update`. **`host_floor`:** target **once per top-level `yolo host --` start** under 8 s `FloorCheckDeadline` ([`host-floor-update-cadence.md`](host-floor-update-cadence.md)) | `~/.config/yolo-jail/forks.lock.json`, `~/.local/share/yolo-jail/{host-floor,host-trees}/` | `yolo pack status`, `yolo host --update` (`-u`), `yolo check`; exclude host install with `host_floor = { "<pack>" = false }` |
| **5a. Git packs & `skill_imports`** | **Branch refs:** parallel `git ls-remote` every **fresh launch** (5 s `PackCheckDeadline`; timeout runs held copy). **Tag/commit refs:** never float. `local` reads user clone in place | `~/.local/share/yolo-jail/packs/`, `<workspace>/.yolo/pack-trees/` | `yolo pack status`, `yolo pack update`, `yolo pack install`; freeze by pinning `ref` to a tag or full commit |
| **5b. Extensions & plugins (pi / Claude)** | **Pack-built pi trees:** fresh launch or `next-launch`. **Raw pi `git:`/`npm:`:** `pi update --extensions` once per jail/host start. **Claude pack plugins:** regenerated every fresh launch (`skills_tier = "namespaced"`) | `captures/` (copied `:ro` per launch), `<store>/.yolo-refresh/`, host `~/.claude/plugins/` (when `MOD-D2` lands) | `yolo pack status`, `yolo --update`; freeze pi refresh/builds with `agent_updates = false` |

**One rule for running jails:** background checks (`yolo` binary, `next-launch` builds/captures, `git ls-remote`) never swap binaries, config files, or pack trees inside a running jail or host session. Re-launching the jail (`yolo stop` then `yolo`) is always how admitted updates take effect.

---

## 3. Trace-driven startup performance and caching budget

### Cold vs. warm startup targets

Historical measurements (not targets): on 2026-11-19 ([`startup-tracing.md`](startup-tracing.md) Appendix A), a warm Linux `podman` launch took **~12 s** to reach the agent (9.26 s host+boot, incl. 4.05 s across 7 `launch.fork_builds` checks, 1.28–3.31 s `launch.start_loopholes`, and 2.00 s in `report_durable_dir`, plus ~2.7 s session pass and provisioning), while rebuilding one fork took **~69 s**. On macOS in October 2026 (`macos-no-vm-direction.md`), `seatbelt-self` took **~5.5 s** on every launch (including second terminals, since Seatbelt has no attach) and **73.61 s** cold on a hosted runner, with `macos_user.materialize` breakdown still **UNMEASURED**.

`v0.23` startup budgets to `session.exec` (excluding uncached remote package builds or first-time vendor downloads):

| Setup | Warm launch target (caches hot, nothing moved) | Cold launch target (first project launch, binary caches hot) | Primary bottleneck to remove |
| :--- | :--- | :--- | :--- |
| **Linux `podman-self`** | **<= 3.5 s** (~2.0 s host/probes/services + ~1.0 s container boot + ~0.5 s session pass) | **<= 25 s** (image load/stock record + initial capture + first `mise install`) | 4.05 s `fork_builds` checks, 2.00 s `report_durable_dir` boot walk, serial service starts |
| **macOS `seatbelt-self`** | **<= 2.0 s** (zero `nix` rebuilds, concurrent probes, reuse running host services) | **<= 30 s** (darwin floor realization + initial pack fetch/program setup) | Unmeasured `macos_user.materialize` eval/build, macOS first-exec scan (~0.4 s) |

### How `yolo trace` gates regressions

`AGENTS.md` forbids wall-clock pass/fail assertions in normal tests because loaded CI machines flake. `v0.23` therefore uses a two-part trace gate built on `v0.21.0` `yolo trace` (`~/.local/share/yolo-jail/logs/traces/`, 50 traces / 10 MB cap):

1. **Finish dark-span coverage first ([`startup-tracing-plan.md`](startup-tracing-plan.md) `U7b`, `U8`, `U9`):** instrument `process.wrapper`, Phase 1 config/probes, per-service `launch.start_loopholes` children, confined jail-source ingestion, and `macos_user.materialize` so unattributed dark time is **< 5%** on both Linux `podman-self` and `seatbelt-self`.
2. **Deterministic CI invariant gate + quiet-runner release budget:**
   - **Per-PR / `just test`:** run a Go benchmark in `internal/perf` verifying the **10 ms host / 5 ms boot** recorder overhead ([`startup-tracing.md`](startup-tracing.md)) plus deterministic trace assertions on `yolo trace export --format chrome` confirming **zero** uncached work on a second warm launch (`0` nix builds, `0` git fetches, `0` `mise install` acts, `0` program installs).
   - **Release qualification (`just release` / quiet runners):** run `YOLO_TIMING=1` cold and warm launches on Linux `podman-self` and macOS `seatbelt-self`, archive `yolo trace show`, and fail or block release if warm `session.exec` exceeds the table targets above ([OQ-DU3](#OQ-DU3)).

### Top caching levers (ranked)

1. **Memoize Nix evaluation and stock-tag skips across all backends:** record `(flake/packages hash, backend) → store path` so unchanged warm launches skip `nix eval`/`nix build` completely (eliminating Apple Container's 3.2–3.5 s no-op build and preventing redundant `macos_user.materialize` work on `seatbelt-self`).
2. **Finish `next-launch` + parallel host checks:** move heavy fork/extension builds and `captures/` out of the foreground (`agent_updates = "next-launch"`), and replace `host_floor`'s serial 60 s poll with [`host-floor-update-cadence.md`](host-floor-update-cadence.md)'s 8 s concurrent `FloorCheckDeadline`.
3. **Eliminate warm boot I/O walks and maximize cache reuse:** bound or skip `report_durable_dir`'s 2.00 s walk on warm boots, share `/mise` (`mise_store`) and `captures/` across projects, and keep `hostcas` package-cache aliasing (`uv`, `npm`, `pip`, `cargo`) active on Linux `podman-self` and macOS `seatbelt-self` (`MMP-D12`).
4. **Keep host self-update and pack probes bounded:** 24 h async GitHub release cache (`update-check/state.json`) and parallel 5 s `PackCheckDeadline` (`git ls-remote` only when branch-following).

---

## 4. One plain-English page in `userguide/`

Add **`userguide/guides/updates-and-performance.md`**, built by `vantage-md` (`scripts/build-site.sh`) and linked from `userguide/README.md`, `userguide/features.md`, `userguide/guides/packs-and-skills.md` (replacing scattered update notes), and `userguide/guides/storage.md`. Keep it under ~140 lines in five plain sections:

1. **What updates when** — a single 5-row table matching [Section 2](#2-the-update-lifecycle-matrix) without internal jargon (*Background + `yolo update`*, *Only when you change config*, *On first use per jail*, *Every launch*).
2. **How to freeze everything** — exact copy-paste `config.toml` snippet (`agent_updates = false`, `update_check = false`, pinned pack tags/commits, exact `install.mise` versions, and `[env] set` for `DISABLE_AUTOUPDATER` / `COPILOT_AUTO_UPDATE`).
3. **How to update right now** — one list of the exact commands (`yolo update`, `yolo --update`, `yolo host --update`, `yolo pack update`, `yolo capture`, `mise upgrade` inside jail) and what `YOLO_USE_INSTALLED` does when an update fails.
4. **Where caches live and how to clear them** — short pointer to `yolo stores` and `yolo prune`, linking `storage.md`.
5. **How to find out why a launch was slow** — three commands (`yolo config set perf_logging true --user` or `YOLO_TIMING=1`, `yolo trace show`, `yolo trace export -o trace.json`).

---

## 5. Open questions

1. 💬 <a id="OQ-DU1"></a>**OQ-DU1: Should `v0.23` add an explicit `--offline` flag and cache `nix eval` across unchanged launches?**

   Today `flake.lock` never moves on its own, yet every container launch still invokes Nix (costing 3.2–3.5 s on Apple Container and unmeasured time on `seatbelt-self`), and an offline launch still waits 5 s on `PackCheckDeadline` and 8–60 s on program/host polls.

   - **A — Add a local `(imageIdentity, packages) → storePath` memoization cache (skipping `nix` when the store path still exists) plus a `--offline` launch flag that skips all network probes and uses held/installed copies.** Fast warm launches unconditionally and one clear travel/CI switch without adding another persistent disable key.
   - **B — Add only the unconditional Nix memoization cache; keep existing per-layer switches (`agent_updates`, `update_check`) with no `--offline` flag.** Smaller CLI surface, but offline launches still wait out every network deadline.

   <!-- vantage: question id=OQ-DU1 leaning="A — Nix memoization directly hits the cold/warm budget on Mac and Linux, and `--offline` solves flaky-network travel cleanly without persisting a global off switch." -->

   _Leaning:_ A — Nix memoization directly hits the cold/warm budget on Mac and Linux, and `--offline` solves flaky-network travel cleanly without persisting a global off switch.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 <a id="OQ-DU2"></a>**OQ-DU2: Should `agent_updates = "next-launch"` become the default for heavy builds and captures in `v0.23`?**

   [`launch-update-preparation.md`](launch-update-preparation.md) builds `next-launch` background preparation on Podman so launches do not block 4–69 s on upstream builds/captures, while [`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md) preserves the owner's 2026-11-23 rule ("want updates when they come out as long as the check is not expensive").

   - **A — Keep `"launch"` as the default (`"next-launch"` remains opt-in).** Preserves immediate currency on first launch after a release; users who want instant startup opt into `"next-launch"`.
   - **B — Default to `"next-launch"` on supported backends (`podman-self`), keeping cheap once-per-start metadata checks foreground and `--update` (`-u`) for immediate builds.** Meets the <= 3.5 s warm target out of the box, at the cost of running a detached background worker by default and delivering heavy updates one launch later.

   <!-- vantage: question id=OQ-DU2 leaning="A for `npm`/native launchers (cheap check, immediate update), B if `next-launch` applies only to sealed builds/captures — ask owner whether default `next-launch` is wanted for all of `agent_updates`." -->

   _Leaning:_ A for cheap `npm`/native checks and B for heavy sealed builds/captures — clarify whether `agent_updates` should default to `"next-launch"` whole or stay opt-in.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 <a id="OQ-DU3"></a>**OQ-DU3: Should `v0.23` gate startup performance with hard wall-clock budgets in release qualification (`just release`), or only deterministic cache-hit counts?**

   `AGENTS.md` forbids timed pass conditions in unit/integration tests, yet without a real budget gate regressions like `report_durable_dir` (2.00 s) or Apple Container's auto-capture retry (61 s) slip into releases unnoticed.

   - **A — Two-tier gate: deterministic cache-hit assertions (`0` builds/fetches/installs on warm relaunch) in CI + quiet-runner `yolo trace` wall-clock ceiling checks (<= 3.5 s Linux `podman-self`, <= 2.0 s macOS `seatbelt-self`) in `just release` qualification.** Catches both missing caches and silent wall-clock bloat without making PR CI flaky.
   - **B — Deterministic cache-hit assertions and `internal/perf` sink benchmarks only; treat wall-clock targets as advisory telemetry.** Zero risk of runner-noise failures, but slow uncached steps can still regress between releases.

   <!-- vantage: question id=OQ-DU3 leaning="A — deterministic cache-hit counts in PR CI plus quiet-runner trace budgets at release time." -->

   _Leaning:_ A — deterministic cache-hit counts in PR CI plus quiet-runner trace budgets at release time.

   **Answer:**
   > _(empty — fill in when decided)_

4. 💬 <a id="OQ-DU4"></a>**OQ-DU4: Should `yolo check` warn when `install.mise` or `mise.toml` uses floating aliases (`"latest"`, `"stable"`)?**

   Because `reprovisionMise` only runs `mise install` when the tool table changes, a floating alias silently pins whatever version the first jail downloaded into `/mise`, so two machines diverge without warning.

   - **A — Warn in `yolo check` on floating aliases (`latest`, `stable`) and recommend pinning an explicit version.** Matches yolo's project-toolchain reproducibility contract at zero runtime cost.
   - **B — Keep `yolo check` silent and document the install-once behavior in `userguide/guides/updates-and-performance.md`.** Avoids noisy warnings for users who intentionally only care that a tool is present.

   <!-- vantage: question id=OQ-DU4 leaning="A — one `yolo check` note prevents silent drift across machines." -->

   _Leaning:_ A — one `yolo check` note prevents silent drift across machines.

   **Answer:**
   > _(empty — fill in when decided)_