---
title: "Good-citizen storage tiering, cache bounds, shadow visibility, and .yolo/durable cleanup"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Rule OQ-GSM1, OQ-GSM2, and OQ-GSM3 on declarative storage tiering, cache eviction polarity, and .yolo/durable retention policy"
tags: [design, storage, goldfish, prune, per-side-paths, durable, disk-footprint]
summary: "Consolidates YOLO-JAIL-9 and YOLO-JAIL-11 into one good-citizen storage design: user-scope storage tiering to retire manual bind-mount services, zero-side-effect paths/info JSON introspection, host/jail per_side_paths shadow visibility and orphan cleanup, safe yolo durable verbs, and bounded eviction for shared caches and .yolo/durable."
vantage:
  status-chip: true
design-audit:
  content-sha256: "09a65b43249abd75f2587389e76fb40443085b20b89f0a33c9930354067d5a06"
  open-oqs:
    - OQ-GSM1
    - OQ-GSM2
    - OQ-GSM3
---

# Good-citizen storage tiering, cache bounds, shadow visibility, and `.yolo/durable` cleanup

**Status:** 2026-12-11. Nothing built. Evidence verified at `9f01b7b8e`.

> **In short.** `yolo-jail` currently mixes canonical session history with tens of gigabytes of rebuildable toolchains, shared caches, `per_side_paths` shadows, and `.yolo/durable/` scratch trees under two flat roots, forcing operators onto manual bind-mount services while leaving retired caches and abandoned worktrees unbounded. Separating storage into four Goldfish Good-Citizen tiers, adding zero-side-effect `yolo paths --json` and fast workspace/shadow introspection, and bounding shared caches, orphan shadows, and `.yolo/durable/` closes both `YOLO-JAIL-9` and `YOLO-JAIL-11` under one storage architecture.

**Why it matters.** On a real multi-workspace host (`terrapin`, measured 2026-12-10 and 2026-12-11), `/forge` hit 90% utilization with 279 GiB under `/forge/workspaces` (including 48 GiB in one workspace's `.yolo/durable/worktrees/`), 25 GiB in `cache/` (including 2.1 GiB from retired `board/bin`), 38.9 GiB of invisible host-side `per_side_paths` build trees on NVMe, and 57 manual OS bind mounts in `/etc/forge-binds.conf` just to keep `.yolo/` off the root drive.

**The shape.** A four-tier storage taxonomy ([`GSM-D2`](#GSM-D2)) configured only in user scope ([`GSM-D1`](#GSM-D1)), read-only `yolo paths --json` plus fast workspace and host/jail shadow visibility ([`GSM-D4`](#GSM-D4)–[`GSM-D5`](#GSM-D5)), safe `yolo durable ls|prune` and orphan shadow reclaim ([`GSM-D6`](#GSM-D6)–[`GSM-D7`](#GSM-D7)), and three owner policy rulings ([OQ-GSM1](#OQ-GSM1)–[OQ-GSM3](#OQ-GSM3)) wired into the existing automatic GC coordinator ([`GSM-D9`](#GSM-D9)).

**Cost.** New user-scope storage tier resolution across `internal/paths` and container/native mount builders, a new `yolo paths` and `yolo durable` CLI surface, and one small host-written shadow-size snapshot per workspace. Changing a tier root never migrates existing bytes automatically ([`GSM-D3`](#GSM-D3)).

**Start at [§2](#2-what-exists-today-and-where-it-breaks)** for the four gaps measured on disk. The three owner rulings are in [§4](#4-open-questions).

**Needs your ruling:** [OQ-GSM1](#OQ-GSM1), [OQ-GSM2](#OQ-GSM2), [OQ-GSM3](#OQ-GSM3).

**Reads with:** [`good-citizen-storage-management-plan.md`](good-citizen-storage-management-plan.md) (the implementation plan's seed, incomplete while [OQ-GSM1](#OQ-GSM1)–[OQ-GSM3](#OQ-GSM3) are open), [`automatic-store-gc.md`](automatic-store-gc.md) (the shared coordinator and [`P1`–`P6` safety invariants](automatic-store-gc.md#safety-before-recurrence)), [`per-side-shadow-mounts.md`](per-side-shadow-mounts.md) (owns conditional `.venv`/`node_modules` auto-shadowing via [OQ-PSM1](per-side-shadow-mounts.md#OQ-PSM1)), [`goldfish-compliance.md`](goldfish-compliance.md) (Goldfish Levels 1–3 CLI contract), [`storage-and-config.md`](../reference/storage-and-config.md) (current storage map), [`cache-relocation.md`](../reference/cache-relocation.md) (existing per-subdir cache relocation), and [`item-idea-60695f4146.txt`](../intake/item-idea-60695f4146.txt) (saved consolidation brief).

---

## 1. Non-goals and settled constraints

A **storage tier** *(coined here, aligned with Goldfish `GOOD-CITIZEN.md`)* is a classification of yolo-owned directories by durability, backup value, and secret sensitivity (config, canonical state, rebuildable runtime state, or secret-free shared cache), independent of which workspace or backend created them.

Five constraints bound this design before any owner policy choice:

- **Tier roots are user-scope only ([`GSM-D1`](#GSM-D1)).** Storage-tier paths live exclusively in `~/.config/yolo-jail/config.toml`, read directly from the host user file just like `cache_relocations` ([`relocations.go`](../../internal/config/relocations.go)) and `mise_store`. Workspace configs are jail-editable and must never redirect host bind-mount sources.
- **No silent cross-filesystem migration ([`GSM-D3`](#GSM-D3)).** Unset tier roots resolve to today's exact paths (`~/.local/share/yolo-jail/` and `<workspace>/.yolo/`). Setting a new tier root affects new launches and does not move existing gigabytes automatically; `yolo check` and launch disclose leftover bytes at the previous path, matching [`CR-D9`](../reference/cache-relocation.md#CR-D9).
- **No duplicate auto-shadowing design ([`GSM-D8`](#GSM-D8)).** `YOLO-JAIL-11` also raised unconditional `node_modules` auto-shadowing. That decision already lives in [`per-side-shadow-mounts.md`](per-side-shadow-mounts.md) ([OQ-PSM1](per-side-shadow-mounts.md#OQ-PSM1)) and is deliberately not reopened here.
- **One automatic GC coordinator ([`GSM-D9`](#GSM-D9)).** Any automatic sweep selected by [OQ-GSM2](#OQ-GSM2) or [OQ-GSM3](#OQ-GSM3) joins the single coordinator, retirement fence, and [`P1`–`P6` safety invariants](automatic-store-gc.md#safety-before-recurrence) in [`automatic-store-gc.md`](automatic-store-gc.md) (unknown means retain; no privilege expansion; no second daemon or timer).
- **Out of scope: `hurld` threshold tuning.** `YOLO-JAIL-9` asked for suggested `~/code/hurld/rules.toml` alert thresholds; that is host telemetry guidance outside the `yolo-jail` repository and belongs in a Flapboard reply rather than this design.

## 2. What exists today and where it breaks

Four concrete storage and visibility gaps were measured across `terrapin` (`YOLO-JAIL-9`) and `potato-music-lab` (`YOLO-JAIL-11`):

1. **Flat storage roots force manual OS bind mounts.** Everything machine-wide lives under `paths.GlobalStorage()` (`~/.local/share/yolo-jail/`) in [`paths.go`](../../internal/paths/paths.go), and everything per-workspace lives under `paths.WorkspaceStateDir(ws)` (`<workspace>/.yolo/`). `cache_relocations` ([`cache-relocation.md`](../reference/cache-relocation.md)) only relocates named subdirectories of `cache/`, and `mise_store` only relocates `mise/`. Putting `.yolo/` on `/forge` via OS bind mounts mixes canonical session history (`unified-home/`, `archive/`) with multi-gigabyte rebuildable state (`durable/`, `setups/`, `venv-shadows/`, `logs/`, `nix-roots/`).
2. **Hardcoded cache allowlist leaks new and retired tool caches.** `PurgeCacheByAge` in [`cachepurge.go`](../../internal/prune/cachepurge.go) only sweeps the 12 names in `CachePurgeDefaultSubdirs` plus opt-in heavy dirs (`ms-playwright`, `huggingface`). On `terrapin`, `/forge/yolo-jail/cache` reached 25 GiB with subdirs outside that list (`stt/models` 3.7 GiB, `tillr/bin` 3.1 GiB, retired `board/bin` 2.1 GiB, `ccache` 1.3 GiB, `comgr` 1.1 GiB, `cargo/registry` 980 MiB).
3. **No zero-side-effect path introspection, and blind spots in `yolo stores`.** `yolo` has no `yolo paths --json` or `yolo info --json` verb (Goldfish `GOOD-CITIZEN.md`, storage tiering and path reporting). Meanwhile, `yolo stores` ([`inventory.go`](../../internal/cli/stores/inventory.go)) writes a sample ledger by default, walks stores for up to 60s each (taking `2m3s` inside a jail in `YOLO-JAIL-11`), and discovers workspaces only via running runtime containers (`FindYoloWorkspaces`). Stopped workspaces disappear, in-jail `yolo stores` omits `.yolo/durable/`, `.yolo/setups/`, and `venv-shadows/`, and host-side directories hidden behind `per_side_paths` mounts (38.9 GiB across `build*` in `potato-music-lab`) are completely invisible inside the jail.
4. **Unbounded `venv-shadows/` and `.yolo/durable/` with no agent cleanup verb.** `venvShadowMountArgs` ([`mounts.go`](../../internal/cli/run/mounts.go)) creates backing directories under `<wsState>/venv-shadows/` with no orphan detection when an entry leaves `per_side_paths` and no `yolo prune` section. `.yolo/durable/` has inspection code in [`internal/durable/`](../../internal/durable/report.go) and is exempted beneath its root in [`guardshim.go`](../../internal/entrypoint/guardshim.go), but has no `yolo durable ls` or `yolo durable prune` verb and no retention policy, letting `earwell/.yolo/durable/worktrees/` reach 48 GiB.

## 3. Baseline architecture (independent of open rulings)

### 3.1 Four-tier Good-Citizen storage taxonomy (`GSM-D2`)

Every yolo-owned directory belongs to one of four tiers, reported by `yolo paths --json` and respected by backup and reclaim tools:

| Tier | Backup | Secret-bearing | Examples today |
| :--- | :--- | :--- | :--- |
| `config` | Yes | May reference host paths | `~/.config/yolo-jail/` |
| `canonical` | Yes | Yes (credentials, sessions) | `approvals/`, `home/`, `packs/`, workspace `unified-home/`, `archive/`, `prism/` |
| `rebuildable` | No | No (derived/scratch) | `agents/`, `flake-bundles/`, `embedded-packs/`, `host-floor/`, `host-trees/`, `pack-binaries/`, `model-menus/`, workspace `setups/`, `venv-shadows/`, `durable/`, `logs/`, `nix-roots/` |
| `cache` | No | No (secret-free CAS/downloads) | `cache/`, `captures/`, `build/`, `build-cache/`, `build-cache-keyed/`, `mise/` |

Ephemeral per-run files remain in `$TMPDIR` (`ephemeral` tier) and are never persisted.

*Rejected alternatives:* (a) **A coarse two-tier split (`state` vs. `cache`, mirroring XDG `XDG_DATA_HOME` / `XDG_CACHE_HOME`)** was rejected because it collapses secret-bearing canonical history (`approvals/`, `unified-home/`, `archive/`) together with multi-gigabyte rebuildable runtime state (`setups/`, `venv-shadows/`, `durable/`, `flake-bundles/`), preventing operators from offloading rebuildable gigabytes onto bulk storage while backing up canonical state cleanly; (b) **per-directory ad-hoc relocation maps** (extending `cache_relocations` and `mise_store` with a separate config key for every directory family) were rejected because each new pack or runtime store would add another bespoke config key and fragment backup, prune, and `yolo paths --json` reporting.

### 3.2 Zero-side-effect `yolo paths` and fast workspace/shadow visibility (`GSM-D4`, `GSM-D5`)

- **`yolo paths [--json|--format json]` (`GSM-D4`).** A pure read-only verb that resolves and prints every active storage path with its `tier`, `backup` boolean, `scope` (`machine | workspace | jail`), `frame` (`host | in-jail`), and whether an override (`[storage]`, `cache_relocations`, `mise_store`, `XDG_*`) is active. It performs zero directory walks, creates no directories, and writes no ledger, satisfying Goldfish `clitest.AssertZeroSideEffects` and `goldfish check --level 2 --good-citizen` (rejecting overloading `yolo stores --json`, which walks multi-gigabyte trees and writes a sample ledger by default). (`yolo info` may alias or wrap `yolo paths` plus version/setup metadata if desired during planning; `yolo paths` is the canonical storage surface.)
- **Fast workspace-scoped `yolo stores` (`GSM-D4`).** Add `yolo stores --workspace [path]` (and include the current workspace automatically when `yolo stores` runs in-jail) so inspecting `.yolo/durable/`, `.yolo/setups/`, `unified-home/`, and `venv-shadows/` completes quickly without walking unrelated host stores or depending on running-container discovery.
- **Host/jail `per_side_paths` shadow visibility (`GSM-D5`).** On the host, `yolo stores` reports both the jail-side backing directory (`<wsState>/venv-shadows/<rel>`) and any non-empty host-side directory shadowed at `<workspace>/<rel>`. At container launch, the host records a bounded, non-blocking size summary in `<wsState>/shadow-sizes.json` (read-only to the jail) so in-jail `yolo stores` can report `"host-side shadowed <rel>: ~N GiB (hidden behind bind mount; clean on host)"` without exposing host filesystem contents into the jail.

### 3.3 Safe `yolo durable` verbs and orphan shadow cleanup (`GSM-D6`, `GSM-D7`)

- **`yolo durable ls [--json]` and `yolo durable prune [--apply] [--older-than <dur>] [--worktrees-only] [--json]` (`GSM-D6`).** Built on [`internal/durable`](../../internal/durable/report.go) and runnable both on the host and inside a jail:
  - `ls` lists registered git worktrees (size, idle age, dirty/locked status, branch/detached state) and top-level non-worktree entries under `.yolo/durable/`.
  - `prune` defaults to dry-run; `--apply` removes eligible entries, refusing dirty or locked git worktrees by default, using `git worktree remove` (or cleaning stale admin files for gone worktrees), and preserving `durable.Open` symlink safety.
  - *Rejected alternatives:* (a) **relying on raw `rm -rf .yolo/durable/*` or manual `git worktree remove`** was rejected because raw deletion strands stale git worktree admin metadata, bypasses dirty/locked checks, and gives agents no machine-readable (`--json`) inventory; (b) **folding durable cleanup into machine-wide `yolo prune` with destructive-by-default flags** was rejected because `.yolo/durable/` holds user- and agent-created workspace artifacts (`android-sdk`, active scratch trees, git worktrees) that need workspace-scoped inspection (`ls`) and a dry-run-by-default `--apply` gate.
- **Orphan `per_side_paths` shadow cleanup (`GSM-D7`).** An **orphan shadow** *(coined here)* is a directory under `<wsState>/venv-shadows/` whose normalized name no longer matches any active `per_side_paths`, `mise`-venv, or default shadow entry for that workspace. `yolo prune` reports orphan shadows in dry-run and removes them under `--apply` (and in quiet housekeeping when no container for that workspace is running, failing closed on unknown liveness per [`P1`/`P2`](automatic-store-gc.md#safety-before-recurrence)). Active shadows are reclaimed only via explicit `yolo prune --shadows --apply` when the workspace jail is stopped.

### 3.4 Policy options awaiting owner ruling

| Question | Option A | Option B | Option C |
| :--- | :--- | :--- | :--- |
| [OQ-GSM1](#OQ-GSM1) Storage tiering config | User-scope `[storage]` table with `cache_root`, `state_root`, and `workspace_rebuildable_root` (keyed `<folder>-<sha12>`, keeping canonical `unified-home/` in `.yolo/`), layered under `cache_relocations`/`mise_store`. | Coarse single-root overrides (`XDG_*` + `workspace_state_root` moving all of `.yolo/` wholesale). | Defer native tiering; add only top-level `cache_root`/`captures_root` relocations and leave `.yolo/` to OS bind mounts. |
| [OQ-GSM2](#OQ-GSM2) `cache/` eviction polarity | Sweep all `cache/` subdirs except `cachePurgeForbidden` and `cacheHeld`, using 30-day age windows plus a total byte cap (e.g. 20 GiB high / 15 GiB target, oldest-mtime first). | Keep explicit `CachePurgeDefaultSubdirs` allowlist (adding common tools) and only warn about unrecognized/retired subdirs in `yolo stores`. | (none) |
| [OQ-GSM3](#OQ-GSM3) `.yolo/durable/` auto-GC | Soft size/age warning (e.g. 10 GiB or 14d idle) + auto-prune **only** clean, unlocked git worktrees under `.yolo/durable/worktrees/` older than 14 days; never auto-delete non-worktree dirs. | Warn-only + manual `yolo durable prune --apply`; zero automatic deletion inside `.yolo/durable/`. | Hard LRU byte cap evicting oldest entries across all of `.yolo/durable/`. |

## 4. Open Questions

1. 💬 **OQ-GSM1: How should you tell yolo where to put shared caches and rebuildable state across disks?**

   Suppose your fast SSD is filling up and you want shared caches and multi-gigabyte rebuildable workspace state on a larger `/data` drive, while keeping canonical session history and `.yolo/` workspaces on your fast drive. Today you have to maintain dozens of manual OS bind mounts in systemd because `~/.config/yolo-jail/config.toml` only lets you relocate individual cache subdirectories one by one. Every workspace with large SDKs, shadow mounts, or durable scratch hits this limit when a single disk cannot hold everything.

   - **Option A: Add a user-scope `[storage]` table with separate tier roots.** Set `cache_root` (shared caches), `state_root` (rebuildable machine state), and `workspace_rebuildable_root` (rebuildable per-workspace state such as `setups/`, `durable/`, `venv-shadows/`, `logs/`, and `nix-roots/`), while keeping canonical session history in `.yolo/`. Existing per-tool relocations override the tier root, and you can retire manual OS bind mounts.
   - **Option B: Relocate `.yolo/` wholesale with a single root.** Move the entire `.yolo/` directory to another disk via one setting, which keeps config simpler but mixes canonical session history with multi-gigabyte rebuildable scratch.
   - **Option C: Defer native tiering and keep relying on OS bind mounts.** Add only top-level cache and capture relocations in yolo config and leave `.yolo/` tiering to host systemd mounts.

   <!-- vantage: question id=OQ-GSM1 leaning="Option A: add a user-scope [storage] table with cache_root, state_root, and workspace_rebuildable_root (keeping canonical session history in .yolo/), layered beneath existing per-subdir cache and mise overrides so manual OS bind mounts can be retired." -->

   _Leaning:_ Option A: add a user-scope `[storage]` table with `cache_root`, `state_root`, and `workspace_rebuildable_root` (keeping canonical session history in `.yolo/`), layered beneath existing per-subdir cache and mise overrides so manual OS bind mounts can be retired.

   **Answer:**
   > _(empty: fill in when decided)_

2. 💬 **OQ-GSM2: Should automatic cache pruning sweep all unknown subdirectories, or only a fixed allowlist?**

   Suppose a tool pack is retired or a new tool creates a large cache directory inside yolo's shared cache folder (`board/bin` at 2.1 GiB, `stt/models` at 3.7 GiB, `tillr/bin` at 3.1 GiB). Months later you run `yolo stores` or `yolo prune` and wonder why disk usage stays high: automatic pruning currently skips every directory not in a 12-entry hardcoded allowlist, so unrecognized or retired caches grow forever. This affects every host running multiple tools over time.

   - **Option A: Sweep every cache subdirectory except explicit protected lists.** Prune all subdirectories under the shared cache root using a 30-day age window plus a total byte cap (20 GiB high / 15 GiB target, oldest first), while explicitly excluding browser profiles, `copilot`, credentials, and lock files.
   - **Option B: Keep the explicit allowlist and only warn in `yolo stores`.** Never delete unrecognized cache directories automatically, and require manual cleanup when `yolo stores` flags them.

   <!-- vantage: question id=OQ-GSM2 leaning="Option A: sweep all shared cache subdirectories except protected browser, credential, and lock directories under age windows plus a total byte cap (20 GiB high / 15 GiB target), so retired and new tool caches never leak silently." -->

   _Leaning:_ Option A: sweep all shared cache subdirectories except protected browser, credential, and lock directories under age windows plus a total byte cap (20 GiB high / 15 GiB target), so retired and new tool caches never leak silently.

   **Answer:**
   > _(empty: fill in when decided)_

3. 💬 **OQ-GSM3: Should automatic cleanup delete old clean git worktrees inside `.yolo/durable/`?**

   Suppose you check disk usage on a host after weeks of agent runs and find 48 GiB of abandoned git worktrees under one workspace's `.yolo/durable/worktrees/`, sitting right next to 22 GiB of intentional Android SDK/AVD state in another workspace's `.yolo/durable/`. You want stale agent worktrees cleaned up automatically without ever risking intentional durable tools or dirty branches.

   - **Option A: Soft warnings plus automatic pruning of clean, unlocked git worktrees older than 14 days.** Emit soft size/age warnings for `.yolo/durable/` as a whole, auto-prune only proven-clean, unlocked git worktrees under `.yolo/durable/worktrees/` older than 14 days, and keep all other durable directories (such as `android-sdk`) protected for explicit `yolo durable prune --apply`.
   - **Option B: Warn only and require manual cleanup.** Never delete anything inside `.yolo/durable/` automatically; rely solely on `yolo durable prune --apply`.
   - **Option C: Enforce a hard LRU byte cap across all of `.yolo/durable/`.** Reclaim space aggressively, but risks evicting intentional durable assets such as Android SDKs.

   <!-- vantage: question id=OQ-GSM3 leaning="Option A: soft size/age warnings plus automatic pruning only for proven-clean, unlocked git worktrees under .yolo/durable/worktrees/ older than 14 days, keeping non-worktree durable dirs (such as android-sdk) protected for explicit yolo durable prune --apply." -->

   _Leaning:_ Option A: soft size/age warnings plus automatic pruning only for proven-clean, unlocked git worktrees under `.yolo/durable/worktrees/` older than 14 days, keeping non-worktree durable dirs (such as `android-sdk`) protected for explicit `yolo durable prune --apply`.

   **Answer:**
   > _(empty: fill in when decided)_

---

## 5. Decision Ledger

All `GSM-D*` rows below are **designer's decisions** grounded in `YOLO-JAIL-9`, `YOLO-JAIL-11`, Goldfish `GOOD-CITIZEN.md`, and standing repository invariants; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GSM-D1"></a>`GSM-D1` | **Designer's decision (reversible by owner):** Storage-tier roots are strictly user-scope (`~/.config/yolo-jail/config.toml`), never workspace-scope, preserving the `cache_relocations` / `mise_store` threat model. | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="GSM-D2"></a>`GSM-D2` | **Designer's decision (reversible by owner):** Classify every yolo-owned directory into four Good-Citizen tiers (`config`, `canonical`, `rebuildable`, `cache`, plus `$TMPDIR` `ephemeral`) with explicit backup and secret-sensitivity metadata, rejecting both a coarse two-tier `state`/`cache` XDG split and per-directory ad-hoc relocation maps. | 2026-12-11 | [§3.1](#31-four-tier-good-citizen-storage-taxonomy-gsm-d2) | No |
| <a id="GSM-D3"></a>`GSM-D3` | **Designer's decision (reversible by owner):** Unset tier roots default to today's paths; configuring a tier root never silently moves existing bytes across filesystems, instead disclosing leftover bytes at the old path ([`CR-D9`](../reference/cache-relocation.md#CR-D9)). | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="GSM-D4"></a>`GSM-D4` | **Designer's decision (reversible by owner):** Add zero-side-effect `yolo paths [--json|--format json]` for storage-tier introspection (`goldfish check --level 2 --good-citizen`), rejecting overloading disk-walking, ledger-writing `yolo stores --json`, and fast workspace-scoped `yolo stores --workspace` (including current-workspace rows in-jail). | 2026-12-11 | [§3.2](#32-zero-side-effect-yolo-paths-and-fast-workspaceshadow-visibility-gsm-d4-gsm-d5) | No |
| <a id="GSM-D5"></a>`GSM-D5` | **Designer's decision (reversible by owner):** Surface both jail-side `venv-shadows/` and host-side shadowed `per_side_paths` bytes in `yolo stores`, using a bounded host-written `<wsState>/shadow-sizes.json` snapshot so in-jail queries see hidden host-side sizes without widening filesystem access. | 2026-12-11 | [§3.2](#32-zero-side-effect-yolo-paths-and-fast-workspaceshadow-visibility-gsm-d4-gsm-d5) | No |
| <a id="GSM-D6"></a>`GSM-D6` | **Designer's decision (reversible by owner):** Add `yolo durable ls [--json]` and `yolo durable prune [--apply] [--older-than <dur>] [--worktrees-only] [--json]` built on `internal/durable`, dry-run by default and refusing dirty or locked git worktrees (rejecting raw shell deletion and folding destructive-by-default durable sweeps into machine-wide `yolo prune`). | 2026-12-11 | [§3.3](#33-safe-yolo-durable-verbs-and-orphan-shadow-cleanup-gsm-d6-gsm-d7) | No |
| <a id="GSM-D7"></a>`GSM-D7` | **Designer's decision (reversible by owner):** Detect orphan `<wsState>/venv-shadows/` directories no longer in the workspace's active shadow set, reclaiming them in `yolo prune` (and stopped-container housekeeping) while gating active shadow deletion behind explicit `yolo prune --shadows --apply`. | 2026-12-11 | [§3.3](#33-safe-yolo-durable-verbs-and-orphan-shadow-cleanup-gsm-d6-gsm-d7) | No |
| <a id="GSM-D8"></a>`GSM-D8` | **Designer's decision (reversible by owner):** Leave conditional `.venv` and `node_modules` auto-shadowing in [`per-side-shadow-mounts.md`](per-side-shadow-mounts.md) ([OQ-PSM1](per-side-shadow-mounts.md#OQ-PSM1)) rather than duplicating that ruling here. | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="GSM-D9"></a>`GSM-D9` | **Designer's decision (reversible by owner):** Wire any automatic cache, shadow, or durable-worktree reclaimers into the single coordinator and [`P1`–`P6` safety invariants](automatic-store-gc.md#safety-before-recurrence) of [`automatic-store-gc.md`](automatic-store-gc.md). | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints) | No |

---

## 6. Queue hand-off

### Route good-citizen storage management design into build items

Multi-workspace hosts currently accumulate tens of gigabytes across shared caches, per-side shadow directories, and workspace durable worktrees while relying on dozens of manual host bind mounts to keep rebuildable state off the root drive, and agents inside jails lack fast visibility or safe cleanup verbs for their own workspace storage. Because declarative storage tiering ([OQ-GSM1](#OQ-GSM1)), shared-cache eviction polarity ([OQ-GSM2](#OQ-GSM2)), and automatic workspace durable-directory retention boundaries ([OQ-GSM3](#OQ-GSM3)) are product and data-safety trade-offs owned by the maintainer, this design-seat item waits on those rulings, then folds the answers into this document, expands the companion implementation plan, and cuts the settled build items.

- **Outcomes:**
  - Fold the owner's rulings on storage tiering, cache eviction polarity, and workspace durable-directory retention into the normative design and Decision Ledger and mark the design accepted.
  - Expand the companion implementation plan seed against the live tree with exact file maps, reuse points, verification gates, and bounded build tasks.
  - Declare the bounded build items covering read-only storage path introspection, fast workspace and host/jail shadow visibility, safe durable-directory listing and pruning, orphan shadow reclaim, and the settled tiering and maintenance policies.
- **Agent Details:**
  - **Ref:** [`docs/design/good-citizen-storage-management.md`](good-citizen-storage-management.md), [`docs/design/good-citizen-storage-management-plan.md`](good-citizen-storage-management-plan.md), [`docs/intake/item-idea-60695f4146.txt`](../intake/item-idea-60695f4146.txt).
  - **Where:** `docs/design/good-citizen-storage-management.md`, `docs/design/good-citizen-storage-management-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/good-citizen-storage-management.md docs/design/good-citizen-storage-management-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `good-citizen-storage-management.md`.

<!-- tillr: item id="item-design-good-citizen-storage-management" seat="design" paths="docs/design/good-citizen-storage-management.md,docs/design/good-citizen-storage-management-plan.md,docs/plans/roadmap.md" from="item-idea-60695f4146" prose="2" -->

- **c1:** Fold the owner's rulings on [OQ-GSM1](#OQ-GSM1), [OQ-GSM2](#OQ-GSM2), and [OQ-GSM3](#OQ-GSM3) into the normative body and Decision Ledger of [`docs/design/good-citizen-storage-management.md`](good-citizen-storage-management.md), updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote [`docs/design/good-citizen-storage-management-plan.md`](good-citizen-storage-management-plan.md) from a design seed to a complete implementation plan with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
