---
title: "Opt-in workspace retention and per-subdir visibility for .yolo/"
status: accepted
stage: DECIDED
next: "Implement split parts: per-subdir visibility across .yolo/{durable,setups,unified-home} and opt-in config+pack retention policies"
tags: [design, storage, disk, prune, packs]
---

# Opt-in workspace retention and per-subdir visibility for `.yolo/`

**Status:** 2026-12-11. Nothing built. Audited against `e56076cd4`. Settled by the owner's 2026-12-10 ruling ([`WR-R1`](#WR-R1)) and designer decisions [`WR-D1`](#WR-D1)–[`WR-D7`](#WR-D7) (each reversible by the owner).

> **In short.** Per-workspace `.yolo/{durable,setups,unified-home}` growth is bounded without breaking the no-default-deletion contract by pairing always-on per-subdir size visibility with an opt-in, age-based retention policy composed from jail config and pack manifests.

**Why it matters.** Workspaces accumulate hundreds of GiB across `.yolo/durable/`, `.yolo/setups/`, and `.yolo/unified-home/` with no per-subdir breakdown and no opt-in retention mechanism for disposable scratch dirs, stale handoffs, or regenerable agent caches.
**The shape.** Two independent halves: (1) budgeted `os.Root` per-subdir size visibility and threshold warnings across launch, `yolo check`, and `yolo stores`, and (2) an opt-in `[retention]` config table composed with pack `[[retention]]` declarations, executing `durable` rules in-jail via `yolo-jaild` and `unified-home`/`setups` rules host-side.
**Cost.** Workspaces with no `[retention]` config still grow until a human acts or opts in; `yolo check` spends up to its existing 10 s walk budget measuring `setups/` and `unified-home/` alongside `durable/`.
**Start at [§2](#2-per-subdir-size-visibility-and-warnings)** for visibility and **[§3](#3-opt-in-retention-policy-config--packs)** for opt-in retention.
**Needs your ruling:** None. Every question is settled ([Decision ledger](#7-decision-ledger)); [`WR-D1`](#WR-D1)–[`WR-D7`](#WR-D7) are designer decisions that the owner may overturn.
**Reads with:** [`disk-footprint.md`](../reference/disk-footprint.md) (reclaimer invariants, [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way), and what reclamation does not license), [`jail-home.md`](../reference/jail-home.md) ([`OQ-DS2`](../reference/jail-home.md#oq-ds2), [`DS-D3`](../reference/jail-home.md#DS-D3), [`DS-D22`](../reference/jail-home.md#DS-D22), and the durable-dir report), [`cache-isolation.md`](cache-isolation.md) (`CI-D10` and `CI-D7` cache-purge bounds), [`unified-workspace-home.md`](unified-workspace-home.md) (what lives in `.yolo/unified-home/` vs `.yolo/setups/<name>/home/`).

---

## 1. Governing rulings and boundaries

On 2026-12-10 the owner ruled verbatim ([`WR-R1`](#WR-R1)):

```text
Owner ruling (2026-12-10): (1) Keep OQ-DS2/DS-D3 intact — yolo must NOT automatically delete things in .yolo/durable/ or durable user data by default. (2) Instead, allow jails/agents to opt into cleanup/retention policies they define in jail config, composed from packs when packs declare cleanup/disposable-prefix requirements too. (3) Keep OQ-DF4 (no unasked byte-budget eviction by default) while adding per-subdir size visibility and warnings naming top subdirs and next commands. Proceed by designing/splitting the opt-in config+pack retention policy and per-subdir visibility cleanly.
```

This design preserves every standing invariant:

- **Zero automatic deletion of durable data by default ([`OQ-DS2`](../reference/jail-home.md#oq-ds2), [`WR-R1`](#WR-R1)).** With no `[retention]` opt-in, yolo deletes nothing new in `.yolo/durable/`, `.yolo/unified-home/`, or `.yolo/setups/`. Existing reclaimers (`packs/pi`'s clean idle worktree reaper and the 30-day `PurgeAgentLogsGuarded` log sweep) stay unchanged.
- **Host code never removes beneath `.yolo/durable/` or runs `git` in a workspace ([`DS-D3`](../reference/jail-home.md#DS-D3)).** Opted-in `durable` retention rules execute only inside the jail through `yolo-jaild`, never from host `yolo`.
- **No byte-budget eviction key ([`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way), [`CI-D10`](cache-isolation.md#CI-D10)).** Neither `[prune]` nor `[retention]` accepts a byte-cap eviction knob. Thresholds warn; retention rules judge by age (or clean/saved git worktree state).
- **No machine-wide workspace registry ([`DS-D22`](../reference/jail-home.md#DS-D22)).** `yolo stores` continues to discover workspaces from running containers (plus the invoking workspace when run inside one), while launch reporting and `yolo check` cover every workspace whether running or stopped.
- **No daemon, timer, or cron entry ([`disk-footprint.md`](../reference/disk-footprint.md#what-this-does-not-license)).** Every pass runs from a launch boot/housekeeping slot or an explicit CLI verb (`yolo check`, `yolo prune`, `yolo stores`).
- **Core knows no agent names.** New per-agent cache and worktree cleanup rules live in pack manifests (`pack.toml`), never hardcoded in core.

### What this design does not do

- It does not measure a specific external host's disk (such as `matt-desktop`); instead, [§2](#2-per-subdir-size-visibility-and-warnings) ships the per-subdir breakdown in `yolo check`, launch warnings, and `yolo stores` so any host exposes what fills `durable/`, `setups/`, and `unified-home/` on demand.
- It does not introduce cross-workspace deduplication of `.yolo/unified-home/` or `.yolo/setups/` (cross-workspace cache sharing is already governed by `hostcas` and [`cache-isolation.md`](cache-isolation.md)).
- It does not allow deleting credential-marked paths (`credential = true` in `[[directory]]`) or bare roots (`durable`, `unified-home`, `setups`).

---

## 2. Per-subdir size visibility and warnings

*Independent workstream 1. Can ship and deliver diagnostic value even if [§3](#3-opt-in-retention-policy-config--packs) never ships.*

### 2.1 What is measured

For a workspace `<ws>`, visibility inspects the three growth roots under `<ws>/.yolo/`:

| Root | Subdirs ranked | Notes |
| :--- | :--- | :--- |
| `.yolo/durable/` | Top-level entries (e.g. `scratch`, `handoff-20261026`), expanding `worktrees/` one level (`worktrees/pi-subagents`, `worktrees/<task>`) so tool-managed and hand-made worktrees are distinguishable | Opens via `durable.Open` (refusing links at `.yolo` and `durable`). |
| `.yolo/setups/` | `<setup>/home/<top-level-dir>` (e.g. `podman-self/home/.local`, `podman-self/home/.npm-global`) plus `<setup>/fresh-home.*` siblings | Opens beneath `os.Root` on `.yolo/setups`; never follows links. |
| `.yolo/unified-home/` | `<agent-dir>/<child>` (one level beneath each top-level agent dir, e.g. `.claude/projects`, `.claude/debug`, `.pi/agent/sessions`) | Opens via `paths.OpenUnifiedHomeRoot`; reveals why a workspace's `unified-home/` grows without a manual `du`. |

All walks use `lstat` only, follow no symlinks ([`no-symlink-guessing-principle.md`](../reference/no-symlink-guessing-principle.md)), read no file contents, and run no `git` ([`DS-D3`](../reference/jail-home.md#DS-D3)). Every entry name printed to a terminal passes through `durable.Printable` and rich-markup escaping ([`DS-D26`](../reference/jail-home.md#DS-D26)). Absent roots are skipped silently (never reported as an error).

### 2.2 Threshold configuration

Add one optional host-side key under `[prune]` (`internal/config/config.go`, `knownPruneKeys`, [`WR-D1`](#WR-D1)):

```toml
[prune]
warn_threshold_gb = 15            # existing: machine-wide yolo stores
workspace_warn_threshold_gb = 20  # new: per-workspace .yolo/{durable,setups,unified-home} total (GiB)
```

- **Type and validation:** positive number (`> 0`, int or float64; booleans and `<= 0` refused by `validatePrune`, matching `warn_threshold_gb`).
- **Default:** `20` (GiB).
- **Scope:** allowed in user and workspace config (`SchemaScopeBoth`, like `prune` today); host-side only for the combined workspace check, with the resolved numeric value passed into the jail boot environment (or read from the staged config snapshot) so the in-jail durable-dir launch line can warn at the same threshold.
- **Effect:** changes *when you are told*, never what is deleted ([`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way)).

### 2.3 Surfaces and next steps

Every warning names the top offending subdirs with sizes and the concrete next command ([`happy-path-principle.md`](../reference/happy-path-principle.md)):

1. **Fresh launch (`entrypoint.ReportDurableDir` + host launch notice):**
   - Extend `durable-size.json` (`internal/durable/sizerecord.go`) with an optional `subdirs` slice (`[{name, bytes}]`, top 5 entries by size, sorted descending). Older `durable-size.json` files without `subdirs` remain valid and simply omit the breakdown until the next background `yolo-jaild durable-size` refresh.
   - When `.yolo/durable/` is non-empty, the existing boot line appends the top 3 subdirs when known (e.g. `top: handoff-20261026 (25 GiB), scratch (11 GiB), worktrees/pi-subagents (6.4 GiB)`).
   - Host-side on fresh launch (never on attach, [`DS-D36`](../reference/jail-home.md#DS-D11)), a budgeted walk (capped at 500 ms so launch latency stays bounded) checks `.yolo/setups/` and `.yolo/unified-home/` plus the durable total (from `durable-size.json` or its own bounded walk). If the combined total exceeds `prune.workspace_warn_threshold_gb`, print a non-suppressible warning naming the top 3 subdirs across the three roots and the next commands: `yolo check` (full breakdown), `yolo prune --apply` (allowlisted caches/logs), and `yolo config set retention.enabled true` (opt into retention policies).
   - If the 500 ms budget expires before finishing, report `≥ <floor>` only if the floor already exceeds the threshold; never block the launch.
2. **`yolo check` (`internal/cli/check/`):**
   - Extend the durable-dir section into a **Workspace `.yolo/` storage** section covering `durable/`, `setups/`, and `unified-home/` under the shared 10 s `durableCheckBudget`.
   - For each present root, print total size (or `≥ <floor> (budget reached)`) and the top 5 subdirs sorted descending by size, plus an `(other)` rollup when more exist.
   - Annotate subdirs under `unified-home/` and `setups/<name>/home/` with their class from selected packs' `[[directory]]` maps (`cache`, `state`, `yours`, or `unclassified`) so an operator sees at a glance which gigabytes are regenerable caches vs durable transcripts.
   - When the combined total exceeds `prune.workspace_warn_threshold_gb`, emit a warning finding naming the top subdirs and exact next commands (`git worktree remove` for durable worktrees, `yolo prune --apply` for allowlisted caches/logs, or defining `[retention]` rules in `yolo-jail.toml`).
3. **`yolo stores` (`internal/cli/stores/`):**
   - Preserves [`DS-D22`](../reference/jail-home.md#DS-D22): inspects workspaces of running containers plus the current workspace when invoked inside a workspace with `.yolo/`.
   - Adds rows for `<ws>/.yolo/setups` and `<ws>/.yolo/unified-home` alongside `SectionDurable`, with top-subdir notes (up to 3 subdirs) and verdict `human` (or `opt-in` when an active `[retention]` rule covers paths under that root).

---

## 3. Opt-in retention policy (config + packs)

*Independent workstream 2. Can ship independently of [§2](#2-per-subdir-size-visibility-and-warnings).*

### 3.1 Config schema (`[retention]`)

Add a top-level `[retention]` table accepted in both user (`~/.config/yolo-jail/config.toml`) and workspace (`yolo-jail.toml`) config (`SchemaScopeBoth`, [`WR-D2`](#WR-D2)):

```toml
[retention]
enabled = true
use_pack_rules = true
include_pack_rules = []
exclude_pack_rules = ["pi:pi-subagents"]

[[retention.rules]]
name = "scratch"
root = "durable"
prefix = "scratch"
max_age_days = 14

[[retention.rules]]
name = "stale-handoffs"
root = "durable"
prefix = "handoff-*"
max_age_days = 30

[[retention.rules]]
name = "claude-debug"
root = "unified-home"
prefix = ".claude/debug"
max_age_days = 14
```

**Fields and defaults:**

| Key | Type | Default | Validation |
| :--- | :--- | :--- | :--- |
| `enabled` | bool | `false` | Master opt-in. When `false`, no retention rule deletes anything; `yolo check` and `yolo prune` dry-run still list configured rules as `inactive`. |
| `use_pack_rules` | bool | `false` | When `enabled = true`, opt into all `[[retention]]` rules declared by selected packs (minus `exclude_pack_rules`). |
| `include_pack_rules` | `[]string` | `[]` | Specific `<pack>:<name>` rules to opt into when `enabled = true` without turning on all pack rules. Unknown pack/rule IDs emit a warning (not a hard error, since packs may be deselected). |
| `exclude_pack_rules` | `[]string` | `[]` | Specific `<pack>:<name>` rules excluded from `use_pack_rules = true`. |
| `rules` | array of tables | `[]` | Custom retention rules (schema below). |

**Per-rule fields (`[[retention.rules]]`):**

| Field | Type | Default | Validation |
| :--- | :--- | :--- | :--- |
| `name` | string | *(required)* | Non-empty lowercase identifier (`[a-z0-9][a-z0-9_-]*`), unique within its scope. |
| `root` | string | *(required)* | Closed enum: `"durable"`, `"unified-home"`, or `"setups"`. |
| `prefix` | string | *(required)* | Clean relative path beneath `root` (e.g. `"scratch"`, `"worktrees/tmp"`, `".claude/debug"`), or a single-segment glob suffix on the final segment (e.g. `"handoff-*"`, `"pi-worktree-*"`). Must not be empty, `"."`, absolute, contain `".."`, or contain `"**"` or wildcards in non-final segments. |
| `max_age_days` | number | *(required)* | Positive number `>= 1` (days). Values `< 1` or non-numbers are hard errors. |
| `mode` | string | `"age"` | Closed enum: `"age"` or `"git-worktrees"`. `"git-worktrees"` is valid only when `root = "durable"`. |
| `synthetic` | `[]string` | `[]` | Valid only with `mode = "git-worktrees"`: synthetic symlink names ignored by cleanliness checks (e.g. `["node_modules"]`). |
| `branch_prefix` | string | `""` | Valid only with `mode = "git-worktrees"`: optional branch prefix eligible for post-removal branch cleanup when another local branch or tag holds its tip. |

Unknown keys at `[retention]` or `[[retention.rules]]` (including any byte-cap key such as `max_gb` or `cap_gb`) are hard errors in `validateRetention` (`internal/config/validate.go`, [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way)).

### 3.2 Pack manifest schema (`[[retention]]`)

Add a new contribution kind `KindRetention = "retention"` in `internal/packdecl/kinds.go`, normalized from top-level `[[retention]]` in `internal/packdecl/toml.go` ([`WR-D3`](#WR-D3)):

```toml
[[retention]]
name = "pi-subagents-worktrees"
root = "durable"
prefix = "worktrees/pi-subagents/pi-worktree-*"
max_age_days = 1
mode = "git-worktrees"
synthetic = ["node_modules"]
branch_prefix = "pi-subagents/"
why = "Clean, idle, saved pi-subagents worktrees left under $YOLO_DURABLE_DIR"

[[retention]]
name = "debug-logs"
root = "unified-home"
prefix = ".claude/debug"
max_age_days = 14
why = "Regenerable Claude Code debug traces"
```

- **Schema:** Same fields as `[[retention.rules]]` (`name`, `root`, `prefix`, `max_age_days`, `mode`, `synthetic`, `branch_prefix`) plus required `why` (non-empty string shown in `yolo check` and config approval diffs).
- **Strict vs tolerant decoding:** `packdecl.Decode` rejects unknown fields, invalid `root`/`mode`/`prefix`, `max_age_days < 1`, duplicate `name` within a pack, and any `unified-home`/`setups` `prefix` that overlaps a `credential = true` entry in the pack's own `[[directory]]` map. `packdecl.DecodeTolerant` skips `KindRetention` cleanly on older builds across version-skew boundaries.
- **No default activation:** Declaring `[[retention]]` in a pack never deletes anything until the jail config opts in via `retention.enabled = true` and `use_pack_rules = true` (or `include_pack_rules`). `packs/pi`'s existing in-jail extension (`yolo-durable-worktrees.js`) keeps its already-ruled 2026-10-24 behavior; new pack retention declarations (e.g. `packs/claude` debug/cache dirs, `packs/pi` `agent/tmp` / `agent/npm`) are strictly opt-in.

### 3.3 Composition, precedence, and trust boundary

- **Composition order ([`WR-D4`](#WR-D4)):**
  1. Start with opted-in pack `[[retention]]` contributions (selected packs only, ordered deterministically by pack name then declaration order), filtered by `use_pack_rules`, `include_pack_rules`, and `exclude_pack_rules`.
  2. Overlay user-scope `[[retention.rules]]`.
  3. Overlay workspace-scope `[[retention.rules]]`.
  4. When two rules share the same `name`, the later layer replaces the earlier rule whole (matching `security.blocked_tools`).
  5. For scalar booleans (`enabled`, `use_pack_rules`), an explicit workspace value overrides the user value (so a sensitive workspace can set `enabled = false` even when the user opted in globally); if unset in workspace, the user value applies (default `false`).
- **Config approval gate ([`WR-D5`](#WR-D5)):**
  - Any workspace-scope `[retention]` addition or modification (enabling retention, adding/widening a rule, shortening `max_age_days`, or enabling `use_pack_rules`) surfaces in the launch config approval diff (`internal/config/approvaldiff.go`) before execution, so a repository or agent editing `yolo-jail.toml` cannot silently schedule deletions without human approval.
- **Hard safety vetoes (never overridable):**
  - Never delete any path matching a `credential = true` entry in any selected pack's `[[directory]]` map, or matching `cacheHeld` (`token`, `auth`, lock/control files, [`CI-D7`](cache-isolation.md#CI-D7)).
  - Never delete `.ssh`, `.gitconfig`, or bare roots (`durable`, `unified-home`, `setups`).
  - Never follow symlinks; if a rule's target prefix itself is a symlink, skip it and record a warning.

---

## 4. Execution model, triggers, and concurrency

Splitting execution by `root` preserves [`DS-D3`](../reference/jail-home.md#DS-D3) without compromise ([`WR-D6`](#WR-D6)):

```mermaid
flowchart TD
    cfg["Approved config + selected packs"] --> resolve["Pure planner: ResolveRetentionPlan()"]
    resolve -->|"root = durable"| stage["Staged :ro /run/yolo/retention-policy.json"]
    resolve -->|"root = unified-home | setups"| host["Host housekeeping slot & yolo prune --apply"]
    stage --> jaild["In-jail boot spawns yolo-jaild reap-retention (detached, 1h stamp)"]
    jaild -->|"mode = age"| age["os.Root age sweep beneath $YOLO_DURABLE_DIR"]
    jaild -->|"mode = git-worktrees"| wt["internal/worktreereap (clean, saved, unlocked, unused, idle)"]
    host --> h_age["os.Root age sweep with prune.Guard + cacheHeld (60s budget)"]
```

### 4.1 Pure planning vs effectful execution

- **Pure decision (`internal/retention`):** `ResolvePlan(cfg, selectedPacks)` takes the merged config and selected pack manifests, validates path confinement and credential vetoes, resolves precedence, and returns a deterministic `Plan` split into `DurableRules` and `HostRules` plus any warnings (e.g. unknown `include_pack_rules` entry). Zero filesystem I/O.
- **In-jail durable execution (`yolo-jaild reap-retention`, [`WR-D6`](#WR-D6)):**
  - At container create (or macos-user launch), if `Plan.DurableRules` is non-empty, the host stages the resolved JSON policy read-only at `/run/yolo/retention-policy.json` (or under the per-launch staged dir).
  - On fresh boot (never on attach, `notSessionPass`), `yolo-entrypoint` spawns `yolo-jaild reap-retention --policy /run/yolo/retention-policy.json --workspace /workspace` detached when `.yolo/durable/.yolo-retention.stamp` is absent or older than 1 hour.
  - `yolo-jaild reap-retention` takes a non-blocking exclusive `flock` on `.yolo/durable/.yolo-retention.lock` (a second concurrent run exits `0` immediately), opens `.yolo/durable` via `os.Root`, and runs each rule:
    - `mode = "age"` with a literal directory prefix (e.g. `scratch`): walks beneath `<root>/<prefix>` without following links, deletes regular files and symlinks older than `max_age_days` (by mtime), then removes emptied subdirectories inside `<prefix>` (never removing `<prefix>` itself if it is a mount anchor or still holds newer files).
    - `mode = "age"` with a glob prefix (e.g. `handoff-*`): matches direct entries under the parent dir; for each matching directory whose newest contained file/dir mtime is older than `max_age_days`, removes that directory whole beneath `os.Root`.
    - `mode = "git-worktrees"`: delegates to `internal/worktreereap` with `max_age_days` as the idle floor and the rule's `synthetic` and `branch_prefix` options.
  - Writes a structured report to `.yolo/durable/.yolo-retention.json` (per-rule removed count, bytes freed, skipped/error reasons) and updates `.yolo-retention.stamp` only when the pass completes without fatal I/O errors. Failure never blocks or refuses a launch.
- **Host-side `unified-home` and `setups` execution:**
  - Runs in the launch housekeeping slot (`internal/cli/run/housekeeping.go`, under `housekeeping-pass.lock`, debounced alongside `reapWorkspaceAgentLogs`) and in `yolo prune --apply` (for running containers' workspaces plus the invoking workspace).
  - Opens `paths.OpenUnifiedHomeRoot(ws)` or each `paths.OpenWorkspaceHomeRoot(ws, dir)` via `os.Root`, enforces `prune.Guard` and `cacheHeld` holds, obeys `CachePurgeBudget` (60 s), and logs removed counts via `housekeepingNote`.
  - When `yolo prune` runs on the host and a workspace has active `durable` retention rules, `yolo prune` reports them as *"in-jail only — runs on next launch via `yolo-jaild reap-retention`"* (dry-run and `--apply` alike), never touching `.yolo/durable/` from the host ([`DS-D3`](../reference/jail-home.md#DS-D3)).

### 4.2 Existing state and degenerate inputs

- **Empty / absent `[retention]`:** Zero rules planned; no policy file staged; `yolo-jaild reap-retention` is never spawned.
- **Missing target subdir:** A rule whose `prefix` does not exist on disk succeeds with `0` removed (not an error).
- **Existing `durable-size.json` and `yolo-jail.toml`:** Fully backward-compatible; existing configs without `[retention]` or `workspace_warn_threshold_gb` behave identically to today.
- **macOS (`seatbelt-self`, `seatbelt-yolo-account`, `apple-container-self`):** `yolo-jaild` already ships to both container and `macos-user` guests, so `yolo-jaild reap-retention` works across all setups. Host-side `unified-home`/`setups` retention uses the same `os.Root` helpers and respects `macos-user` housekeeping gating.

---

## 5. Initial pack declarations

When [§3](#3-opt-in-retention-policy-config--packs) ships, official packs declare opt-in `[[retention]]` entries for their known regenerable bulk ([`WR-D7`](#WR-D7)):

- `packs/pi`: `pi-subagents-worktrees` (`durable`, `worktrees/pi-subagents/pi-worktree-*`, `max_age_days = 1`, `mode = "git-worktrees"`), plus `pi-tmp` (`unified-home`, `.pi/agent/tmp`, `max_age_days = 14`).
- `packs/claude`: `claude-debug` (`unified-home`, `.claude/debug`, `max_age_days = 14`), `claude-shell-snapshots` (`unified-home`, `.claude/shell-snapshots`, `max_age_days = 30`), `claude-paste-cache` (`unified-home`, `.claude/paste-cache`, `max_age_days = 30`).
- No pack declares a retention rule targeting transcripts (`claude/projects`, `pi/agent/sessions`, `codex/sessions`) or credentials.

---

## 6. Observable completion

- **Visibility ([§2](#2-per-subdir-size-visibility-and-warnings)):**
  - Running `yolo check` in a workspace with `.yolo/{durable,setups,unified-home}` prints per-root totals and top subdirs (annotated with `[[directory]]` classes where known), and emits a warning with next commands when the combined total exceeds `prune.workspace_warn_threshold_gb`.
  - A fresh launch emits top subdirs on the durable-dir line and a non-suppressible host warning when the combined workspace `.yolo/` total exceeds `prune.workspace_warn_threshold_gb`.
  - `yolo stores` shows `setups/` and `unified-home/` rows alongside `durable/` with top-subdir notes.
- **Opt-in retention ([§3](#3-opt-in-retention-policy-config--packs)–[§5](#5-initial-pack-declarations)):**
  - With default config (`retention.enabled` unset/`false`), zero files are deleted from `.yolo/durable/`, `.yolo/unified-home/`, or `.yolo/setups/` beyond existing reclaimers.
  - With `retention.enabled = true` and a `durable` rule (or `use_pack_rules = true`), config approval prompts for the workspace change, `yolo-jaild reap-retention` reaps matching aged entries inside the jail, records the result in `.yolo/durable/.yolo-retention.json`, and host `yolo prune --apply` never deletes beneath `.yolo/durable/`.
  - With `retention.enabled = true` and a `unified-home` or `setups` rule, launch housekeeping and `yolo prune --apply` age-purge matching entries beneath `os.Root` while holding credential-marked and lock files.
  - `yolo config-ref` documents `prune.workspace_warn_threshold_gb` and `[retention]`, and `yolo config check` validates both.

---

## 7. Decision ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="WR-R1"></a>WR-R1 | **Owner ruling (verbatim in [§1](#1-governing-rulings-and-boundaries)):** Keep [`OQ-DS2`](../reference/jail-home.md#oq-ds2)/[`DS-D3`](../reference/jail-home.md#DS-D3) intact (no automatic deletion in `.yolo/durable/` or durable user data by default); allow jails/agents to opt into cleanup/retention policies defined in jail config, composed from pack cleanup/disposable-prefix declarations; keep [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way) (no unasked byte-budget eviction by default) while adding per-subdir size visibility and warnings naming top subdirs and next commands; split opt-in config+pack retention and per-subdir visibility cleanly. | 2026-12-10 | [§1](#1-governing-rulings-and-boundaries) | — |
| <a id="WR-D1"></a>WR-D1 | *Designer decision (reversible by the owner).* Add `prune.workspace_warn_threshold_gb` (positive number in GiB, default `20`, `SchemaScopeBoth`) as the per-workspace warning threshold across `.yolo/{durable,setups,unified-home}` — warning-only, no eviction, preserving [`OQ-DF4`](../reference/disk-footprint.md#why-its-this-way). Rejected alternative: hardcoded unconfigurable threshold (too noisy for legitimately large workspaces). | 2026-12-11 | [§2.2](#22-threshold-configuration) | — |
| <a id="WR-D2"></a>WR-D2 | *Designer decision (reversible by the owner).* Define opt-in retention under top-level `[retention]` (`enabled`, `use_pack_rules`, `include_pack_rules`, `exclude_pack_rules`, `[[retention.rules]]`) with `SchemaScopeBoth`, required `max_age_days >= 1`, closed `root` enum (`durable`, `unified-home`, `setups`), closed `mode` enum (`age`, `git-worktrees`), and no byte-cap keys. Rejected alternative: nesting retention under `[prune]` (conflates warning-only `[prune]` with destructive opt-in rules). | 2026-12-11 | [§3.1](#31-config-schema-retention) | — |
| <a id="WR-D3"></a>WR-D3 | *Designer decision (reversible by the owner).* Add pack contribution kind `KindRetention = "retention"` (`[[retention]]` in `pack.toml`) with required `why`, strict unknown-field rejection in `Decode`, tolerant skip in `DecodeTolerant`, and zero default activation unless opted in by config. | 2026-12-11 | [§3.2](#32-pack-manifest-schema-retention) | — |
| <a id="WR-D4"></a>WR-D4 | *Designer decision (reversible by the owner).* Compose retention rules in order `selected packs -> user -> workspace` with whole-rule replacement by `name`, and allow workspace `enabled = false` to override user `enabled = true`. | 2026-12-11 | [§3.3](#33-composition-precedence-and-trust-boundary) | — |
| <a id="WR-D5"></a>WR-D5 | *Designer decision (reversible by the owner).* Route workspace-scope `[retention]` changes through the launch config approval diff and enforce non-overridable vetoes against symlinks, traversal, bare roots, `cacheHeld`, and `credential = true` directory entries. | 2026-12-11 | [§3.3](#33-composition-precedence-and-trust-boundary) | — |
| <a id="WR-D6"></a>WR-D6 | *Designer decision (reversible by the owner).* Split execution by `root`: `durable` rules run exclusively in-jail via detached `yolo-jaild reap-retention` (1 h stamp, `flock`, `os.Root`) to preserve `DS-D3`; `unified-home` and `setups` rules run host-side in launch housekeeping and `yolo prune --apply` beneath `os.Root` with `prune.Guard` and `CachePurgeBudget`. | 2026-12-11 | [§4](#4-execution-model-triggers-and-concurrency) | — |
| <a id="WR-D7"></a>WR-D7 | *Designer decision (reversible by the owner).* Ship initial opt-in `[[retention]]` declarations in `packs/pi` and `packs/claude` for known regenerable caches and tool-managed worktrees, excluding all session transcripts and credentials. | 2026-12-11 | [§5](#5-initial-pack-declarations) | — |
