---
title: "Packs declare their workspace worktree roots so yolo can surface stale ones and settle safe opt-in cleanup"
date: 2026-12-24
status: draft
stage: DESIGN
next: "Rule OQ-PW1 — opt-in pack-worktree cleanup boundary and DS-D3 / disk-footprint policy wait on it"
tags: [design, storage, packs, worktrees, claude, stores, prune]
summary: "Adds a generic pack-wide worktree_roots manifest declaration (used by packs/claude for .claude/worktrees/agent-*), read-only non-yolo advisory visibility in yolo stores, and an open owner ruling (OQ-PW1) on how opt-in cleanup respects DS-D3, container /workspace paths, internal/worktreereap, and disk-footprint policy."
vantage:
  status-chip: true
design-audit:
  content-sha256: "f41b68a0b49cb680cb030997a5b5c1efb6222b16f86bb35eea61cf5bf86646d4"
  open-oqs:
    - OQ-PW1
---

# Packs declare their workspace worktree roots so yolo can surface stale ones and settle safe opt-in cleanup

**Status:** 2026-12-24. Nothing built yet; manifest declaration is ready to build, `yolo stores`
visibility follows the manifest work, and opt-in cleanup awaits [`OQ-PW1`](#OQ-PW1). Evidence
verified at `037cccf25`.

> **In short.** Agent-created git worktrees under workspace directories such as
> `.claude/worktrees/agent-*` accumulate gigabytes outside the workspace durable dir, invisible to
> `yolo stores`. A generic pack-wide `worktree_roots` declaration lets `yolo stores` surface those
> trees as non-yolo advisory rows without running `git`, while opt-in cleanup needs an owner ruling
> ([`OQ-PW1`](#OQ-PW1)) because host-side `git` violates [`DS-D3`](../reference/jail-home.md#DS-D3)
> and breaks on container `/workspace` worktree paths.

**Why it matters.** Subagent worktrees left behind by crashed or finished sessions grow silently
inside workspace trees, while hardcoding `.claude/worktrees/agent-*` in Go would violate the
core/pack boundary and running `git` on the host would execute jail-writable `.git/config` code.

**The shape.** Pack-wide `worktree_roots` in `internal/packdecl` (declared by `packs/claude`),
a symlink-safe read-only `internal/packworktree` scanner feeding an advisory `VerdictNotOurs`
section in `yolo stores`, and an unsettled opt-in cleanup boundary ([`OQ-PW1`](#OQ-PW1)) leaning
toward reusing the existing in-jail `internal/worktreereap` reaper.

**Cost.** One new pack-wide manifest field (ignored by older `yolo` releases without dropping
`[[program]]`), one new advisory section in `yolo stores`, and—if [`OQ-PW1`](#OQ-PW1) approves
cleanup—an explicit amendment to [`disk-footprint.md`](../reference/disk-footprint.md#two-tiers)
and [`jail-home.md`](../reference/jail-home.md#what-the-durable-dir-does-not-cover).

**Start at [§2](#2-design-decisions)** for the settled visibility half (`PW-D1`–`PW-D3`) and
**[§4](#4-open-questions)** for the owner ruling ([`OQ-PW1`](#OQ-PW1)) gating cleanup.

**Needs your ruling:** [`OQ-PW1`](#OQ-PW1).

**Reads with:** [`good-citizen-storage-management.md`](good-citizen-storage-management.md)
(owns yolo-owned workspace durable-dir retention via [`OQ-GSM3`](good-citizen-storage-management.md#OQ-GSM3)
and workspace-scoped `yolo stores` via [`GSM-D4`](good-citizen-storage-management.md#GSM-D4)),
[`jail-home.md`](../reference/jail-home.md#DS-D3) (`DS-D3` no-host-git rule and container
`/workspace` absolute worktree paths),
[`disk-footprint.md`](../reference/disk-footprint.md#tool-managed-worktrees) (existing in-jail
`internal/worktreereap` reaper and current "never reclaim agent worktrees" boundary), and
[`pack-system.md`](../reference/pack-system.md) (core/pack boundary).

---

## 1. Problem, current state, and settled constraints

A **pack-declared worktree root** *(coined here)* is a workspace-relative directory and
single-segment child-name glob declared by a pack manifest to identify agent-created git
worktrees that live inside the workspace tree rather than under the workspace durable dir.

Five concrete facts in the live tree constrain both visibility and cleanup:

1. **Core has no agent registry.** [`internal/packdecl/packdecl.go`](../../internal/packdecl/packdecl.go)
   declares pack-wide metadata (`provider_keys`, `update_probes`, `advisory_min_versions`) so
   core stays agent-agnostic and older `yolo` decoders ignore new pack-wide keys without dropping
   `[[program]]` entries.
2. **`yolo stores` sees the workspace durable dir, not agent worktrees inside the workspace.**
   `durableStores` in [`internal/cli/stores/inventory.go`](../../internal/cli/stores/inventory.go)
   walks each workspace's durable dir through `durable.Open` (`os.Root` + `O_NOFOLLOW`) and reads
   `.git/worktrees/<id>` admin files in [`internal/durable/report.go`](../../internal/durable/report.go)
   without invoking `git`. Agent-created trees such as `.claude/worktrees/agent-*` sit outside
   the durable dir and are currently an explicit gap in
   [`disk-footprint.md`](../reference/disk-footprint.md#owed-measurements).
3. **Host code never runs `git` in a workspace ([`DS-D3`](../reference/jail-home.md#DS-D3)).**
   The workspace's `.git/config` is jail-writable and `git` executes programs named in repository
   config (`core.fsmonitor`, `filter.*.clean`, etc.); see also
   [`git-broker.md`](../reference/git-broker.md#principles-and-invariants) and the package comment
   of [`internal/worktreereap/reap.go`](../../internal/worktreereap/reap.go). Passing
   `-c core.fsmonitor=false -c core.hooksPath=/dev/null -c protocol.ext.allow=never` with
   `GIT_CONFIG_NOSYSTEM=1` and `GIT_TERMINAL_PROMPT=0` does **not** disable repository config:
   `filter.*.clean` still executes during `git status`.
4. **Container-made worktrees record `/workspace/...` paths the host does not have.**
   As documented in [`jail-home.md`](../reference/jail-home.md#a-worktree-records-absolute-paths),
   `git worktree add` inside a container jail writes `/workspace/...` into both the worktree's
   `.git` file and `.git/worktrees/<id>/gitdir`. Host `git -C <worktree> status` therefore fails
   with `fatal: not a git repository` on container-made trees; only `git` running inside the jail
   (or on `macos-user`/host-notch, where host and jail spell the workspace alike) resolves those
   links natively.
5. **An in-jail worktree reaper already exists, and standing storage docs forbid reclaiming agent worktrees.**
   [`internal/worktreereap/reap.go`](../../internal/worktreereap/reap.go) (invoked via
   `yolo-jaild reap-worktrees`, documented in
   [`disk-footprint.md`](../reference/disk-footprint.md#tool-managed-worktrees)) already performs
   in-jail, age-limited cleanup by name prefix with stronger safety checks than plain `git status`:
   it checks `git ls-files -v` for `assume-unchanged` and `skip-worktree` hidden edits, refuses
   trees with submodules (`.gitmodules` or admin `modules/`), checks live process working
   directories (`/proc` or `lsof`, declining the pass if unreadable), requires `HEAD` to be a
   named branch (`git symbolic-ref -q HEAD`) with no operation in progress, checks locks and an
   idle floor, serializes via `flock`, and removes with plain `git worktree remove` (never
   `--force`). Separately, [`disk-footprint.md`](../reference/disk-footprint.md#two-tiers) lists
   agent worktrees as `"never"` reclaimed,
   [`disk-footprint.md`](../reference/disk-footprint.md#what-this-does-not-license) excludes
   reclaiming agent worktrees outside `.yolo/`, and
   [`jail-home.md`](../reference/jail-home.md#what-the-durable-dir-does-not-cover) excludes
   `.claude/worktrees`.

Three standing constraints bound every decision below:

- **Core/pack boundary:** Go packages outside `packs/` must never hardcode `.claude/worktrees`
  or `agent-*`.
- **Read-only `yolo stores`:** `yolo stores` never runs `git`, never fetches remote packs, never
  launches containers, and never mutates workspace files.
- **No silent relaxation of `DS-D3` or storage boundaries:** Any cleanup mechanism that touches
  agent worktrees or changes where `git` runs requires an explicit owner ruling in
  [`OQ-PW1`](#OQ-PW1).

---

## 2. Design decisions

`PW-D1`–`PW-D3` below are settled designer decisions for the manifest schema and read-only
visibility half (reversible by the owner). [§2.4](#24-opt-in-cleanup-shape-awaiting-oq-pw1)
records the proposed cleanup architecture awaiting [`OQ-PW1`](#OQ-PW1).

### 2.1 Pack-wide `worktree_roots` manifest schema and Claude declaration (`PW-D1`)

Add an optional top-level pack-wide field `worktree_roots` to `packdecl.Manifest` (supported by
both TOML and JSON decoders), holding a slice of `WorktreeRoot` entries:

```toml
worktree_roots = [
  { path = ".claude/worktrees", pattern = "agent-*", label = "Claude agent worktrees" },
]
```

Each entry has three fields:

- `path` (string, required): workspace-relative directory containing child worktree directories.
  Decode validation rejects empty strings, absolute paths, Windows drive prefixes, backslashes,
  `.` or `..` segments, and any path equal to or beneath `.git` or `.yolo` (which belong to git
  internals and `SectionDurable`, respectively). Normalized with POSIX slashes.
- `pattern` (string, required): single-segment `filepath.Match` glob matching immediate child
  directory names beneath `path`. Decode validation rejects empty strings, any `/` or `\`, `.`,
  `..`, bare `*` (requiring a non-wildcard prefix or discriminating literal so a pack cannot
  sweep every directory under a shared root), and invalid `filepath.Match` syntax.
- `label` (string, optional): short human-readable description for `yolo stores` (and any future
  cleanup output). When empty, defaults to `<pack> worktrees`.

Duplicate `(path, pattern)` pairs within a single pack manifest are rejected at decode time.

Declare the concrete Claude Code subagent root in [`packs/claude/pack.toml`](../../packs/claude/pack.toml):

```toml
worktree_roots = [
  { path = ".claude/worktrees", pattern = "agent-*", label = "Claude agent worktrees" },
]
```

Because `worktree_roots` is top-level pack-wide (like `provider_keys` and `update_probes`),
older `yolo` release decoders ignore it without dropping `[[program]]` contributions
(`packs/releasedecode_test.go`).

**Rejected alternatives:**

- *Hardcoding `.claude/worktrees/agent-*` in `internal/cli/stores` and `internal/prune`.*
  Violates the core/pack boundary and forces Go changes for every new agent pack.
- *Nesting `worktree_roots` inside `[[program]]`.* Strict older program decoders would drop the
  entire `[[program]]` entry when encountering an unknown key inside it.

### 2.2 Pure root collection and symlink-safe read-only scanning (`PW-D2`)

Separate pure root merging from read-only filesystem traversal in a dedicated
`internal/packworktree` package:

- **Pure layer (`CollectRoots`):**
  - `CollectRoots(packs []PackRoots) []ResolvedRoot`: merges and deduplicates `(path, pattern)`
    across packs in deterministic sorted order (`path`, then `pattern`), recording declaring pack
    names in sorted order. Zero I/O.
- **Effectful read-only scanner (`ScanWorkspace`):**
  - Collects declared roots with zero network or staging side effects from `packload.Embedded()`
    plus any already-present local directory packs referenced by a readable workspace config
    (falling back to embedded packs if workspace config is absent or unreadable — never failing
    `yolo stores`).
  - Opens `<workspace>/<path>` one component at a time via `os.Root` /
    `paths.OpenStateSubdirRoot` (`O_NOFOLLOW` at every segment, matching `durable.Open`). Any
    symlink at any component along `path` or on a matched child entry is refused and reported
    (never followed).
  - Lists immediate children of `<workspace>/<path>`, filters by `filepath.Match(root.Pattern, name)`,
    and measures apparent regular-file bytes of matched child directories only (non-matching
    siblings are ignored), bounded by the caller's walk budget (default `60s` in `yolo stores`,
    recording `SizingPartial` on timeout).
  - Reads `<workspace>/.git/worktrees/<id>` registrations via `os.Root` using the same
    `adminFileCap` (4 KiB), `maxRegistrations` (1000), `Aliases` (`/workspace` ↔ host workspace),
    and `EvalSymlinks(workspace)` discipline as [`internal/durable/report.go`](../../internal/durable/report.go)
    — never invoking `git`.

**Degenerate inputs:**

- Workspace has no `<path>` directory → absent (no row in `yolo stores`).
- `<path>` exists with zero matching children → empty (no row in `yolo stores` unless a symlink
  refusal occurred).
- Workspace is not a git repository (or `.git` is a symlink/unreadable) → `yolo stores` still
  measures matching child directories and notes `"not a git repository; registrations not verified"`.
- Multiple packs declare the same `(path, pattern)` → deduplicated once by `CollectRoots`, with
  all declaring pack names listed in the note.

### 2.3 Advisory non-yolo visibility in `yolo stores` (`PW-D3`)

Add `SectionPackWorktrees = "pack-declared workspace worktrees (advisory)"` to
`internal/cli/stores`, rendered immediately after `SectionDurable`:

- **Key:** `"pack-worktrees." + shortHash(ws) + "." + shortHash(root.Path + "\x00" + root.Pattern)`
  (stable ledger key).
- **Name:** `durable.Printable(filepath.Base(ws) + "/" + root.Path)` (escaped via
  `richtext.Escape` anywhere rendered as markup).
- **Path:** `<workspace>/<root.Path>` in the active frame.
- **Verdict:** `VerdictNotOurs` (`"not yolo's"`). This labels the bytes explicitly as non-yolo
  and advisory in both text and `yolo.stores/1` JSON output, keeps them out of `"What nothing
  reclaims"` (which filters on `VerdictHuman`), and prevents summing them into yolo's own
  storage footprint.
- **Sizing / Bytes / Count:** `SizingMeasured`, `SizingPartial`, or `SizingUnknown` (never `0` on
  unreadable/symlink refusal), apparent bytes of matched children only, `Count = len(matched)`,
  `CountLabel = "worktrees"`.
- **Reclaimer:** `Reclaimer{Detail: "advisory (non-yolo, declared by pack <packs>); inspect and remove in-jail with git worktree remove"}`
  with empty `Func` (preserving `TestEveryNamedReclaimerExists` because bare `yolo prune` never
  reclaims it; if [`OQ-PW1`](#OQ-PW1) later ships an opt-in prune verb, that build item updates
  the detail string to name the shipped verb).
- **Note:** Names the workspace, declaring pack(s), pattern, oldest idle age (from `.git/worktrees/<id>`
  `HEAD`/`index` mtime when registered, or child directory mtime labeled `(dir mtime)` when
  unregistered), and count of unregistered matching entries if non-zero.
- **Workspace set, trigger, and one-writer rule:** Runs on demand in `yolo stores` over
  `knownWorkspaces(o)` (inheriting `--workspace` and in-jail current-workspace discovery
  automatically when [`GSM-D4`](good-citizen-storage-management.md#GSM-D4) lands). `yolo stores`
  writes only to its own bounded sample ledger (`--no-record` opts out) and updates
  [`disk-footprint.md`](../reference/disk-footprint.md#owed-measurements) to close the
  `"Workspace-local bytes are in no inventory row"` gap.
- **Existing state on day one:** Existing `.claude/worktrees/agent-*` directories become
  immediately visible in `yolo stores` with zero migration and remain completely untouched.

### 2.4 Opt-in cleanup shape (awaiting [`OQ-PW1`](#OQ-PW1))

The saved request ([`item-idea-357e79df5a.txt`](../intake/item-idea-357e79df5a.txt)) also asks for
explicit opt-in age-based cleanup with dirty-tree checks for stale `.claude/worktrees/agent-*`
worktrees. Because safe cleanup collides with [`DS-D3`](../reference/jail-home.md#DS-D3) (no host
`git` in workspaces), container `/workspace` absolute paths, and the `"never"` boundary in
[`disk-footprint.md`](../reference/disk-footprint.md#two-tiers), the cleanup mechanism is **not
settled here** and waits on [`OQ-PW1`](#OQ-PW1).

Under the leaning (Option A — in-jail opt-in cleanup reusing `internal/worktreereap`):

- **Execution boundary:** Cleanup runs **inside the jail** (never on the host) so `DS-D3` stays
  intact and container `/workspace/...` worktree registrations resolve natively. When invoked on
  the host, `yolo prune --pack-worktrees-age <days>` refuses and prints the exact in-jail command
  to run (matching yolo's refusal-names-next-step invariant). On `macos-user` or host-notch where
  there is no container `/workspace` translation, the in-jail invocation runs directly against the
  workspace path.
- **Reaper reuse:** Reuse [`internal/worktreereap`](../../internal/worktreereap/reap.go) rather
  than building a weaker parallel checker. Extend `worktreereap.Options` with:
  1. single-segment glob `Pattern` matching (so pack-declared `agent-*` globs work without losing
     existing `Prefix` callers);
  2. a `DryRun` mode that runs every safety gate and classifies eligible/kept/skipped entries
     without deleting worktrees, removing synthetic links, or mutating `.yolo-reap.json`.
- **Full safety gate set (inherited from `internal/worktreereap`):**
  1. Symlink refusal at `<workspace>/<root.Path>` and every matched child (`O_NOFOLLOW` / `Lstat`).
  2. Process-table liveness (`ProcessCwds` via `/proc` or `lsof`; declines the entire pass if the
     process table cannot be read).
  3. Git worktree registration and unlocked status (unregistered directories and locked worktrees
     are never removed).
  4. Conservative idle age floor (`max(tree dir mtime, admin HEAD mtime, admin index mtime)`
     compared against `--pack-worktrees-age <days>`).
  5. Submodule refusal (`.gitmodules` in the tree or `modules/` in admin dir → kept under
     `kept_unknown`).
  6. Clean working tree (`git status --porcelain`) **and** no hidden index edits
     (`git ls-files -v` checking `assume-unchanged` lowercase tags and on-disk `skip-worktree`
     `S` files).
  7. Saved commits: `HEAD` on a named branch (`git symbolic-ref -q HEAD`, keeping detached HEADs
     under `kept_unsaved`) and no in-progress operation (`MERGE_HEAD`, `REBASE_HEAD`,
     `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `BISECT_LOG`, `rebase-merge`, `rebase-apply`).
  8. Removal via plain `git worktree remove` (never `--force`), serialized per directory via
     `flock`, preserving `<workspace>/<root.Path>` and named branch refs, never running under
     bare `yolo prune`, `yolo prune --apply`, launch housekeeping, or automatic store GC.
- **CLI flag ownership:** `yolo prune` flags are parsed, validated, and documented in
  [`internal/cli/commands.go`](../../internal/cli/commands.go) (`pruneKnownFlags`,
  `validatePruneWorkspaceAgeFlags`, `pruneOptions`, and help text), forwarding options to
  [`internal/prune/prunecmd.go`](../../internal/prune/prunecmd.go) and
  [`internal/prune/jsonreport.go`](../../internal/prune/jsonreport.go).
- **Reference docs to update if Option A ships:**
  [`disk-footprint.md`](../reference/disk-footprint.md#two-tiers),
  [`disk-footprint.md`](../reference/disk-footprint.md#what-this-does-not-license), and
  [`jail-home.md`](../reference/jail-home.md#what-the-durable-dir-does-not-cover).

---

## 3. Non-goals and forbidden behavior

- **Never hardcode agent worktree paths in core Go packages:** `.claude/worktrees` and `agent-*`
  live only in `packs/claude/pack.toml` (and tests).
- **Never run `git` on the host against a workspace repository** unless the owner explicitly
  rules an exception to [`DS-D3`](../reference/jail-home.md#DS-D3) in [`OQ-PW1`](#OQ-PW1).
- **Never run pack-worktree pruning automatically:** not in bare `yolo prune`, not in
  `yolo prune --apply`, not in launch housekeeping, and not in the automatic store GC coordinator.
- **Never invoke `git` inside `yolo stores`:** `yolo stores` stays pure `os.Root` lstat +
  `.git/worktrees` admin file reads.
- **Never follow symlinks** at any path component from `<workspace>` through a matched worktree
  directory.

---

## 4. Open questions

1. 💬 **OQ-PW1: Where should opt-in pack-worktree cleanup run, given `DS-D3`, container `/workspace` paths, and the standing "never reclaim agent worktrees" policy?**

   The filed request ([`item-idea-357e79df5a.txt`](../intake/item-idea-357e79df5a.txt),
   `YOLO-JAIL-82`) asks for explicit opt-in age-based cleanup with dirty-tree checks for stale
   `.claude/worktrees/agent-*` trees. Sam sees 8 GiB of stale `.claude/worktrees/agent-*` trees
   in `yolo stores` and wants an explicit opt-in command to prune clean ones older than 14 days.
   That collides with three standing rulings:
   [`disk-footprint.md`](../reference/disk-footprint.md#two-tiers) and
   [`what-this-does-not-license`](../reference/disk-footprint.md#what-this-does-not-license)
   (with [`jail-home.md`](../reference/jail-home.md#what-the-durable-dir-does-not-cover)) say
   yolo never reclaims agent worktrees outside `.yolo/`;
   [`DS-D3`](../reference/jail-home.md#DS-D3) forbids host `git` in jail-writable workspaces; and
   container worktrees record `/workspace/...` paths the host cannot open with `git`. Meanwhile
   [`internal/worktreereap`](../../internal/worktreereap/reap.go) already reaps worktrees safely
   inside the jail.

   - **A — In-jail opt-in cleanup via `internal/worktreereap`.** Sam runs
     `yolo prune --pack-worktrees-age 14 [--apply]` inside the jail; host invocations refuse and
     name the in-jail command. Keeps `DS-D3`, handles `/workspace` paths natively, reuses every
     `internal/worktreereap` safety gate, and amends `disk-footprint.md` / `jail-home.md` for
     explicit opt-in in-jail pruning.
   - **B — Visibility only in `yolo stores`; no `yolo prune` deletion.** Sam sees the advisory row
     and runs `git worktree remove` manually inside the jail. Keeps `DS-D3`, `disk-footprint.md`,
     and `jail-home.md` untouched, and declines the cleanup half of `YOLO-JAIL-82`.
   - **C — Host-side `yolo prune` with a `DS-D3` exception.** Sam prunes stopped workspaces from
     the host, weakening `DS-D3` (jail-writable `.git/config` code execution) and failing on
     container `/workspace` trees without path rewriting.

   <!-- vantage: question id=OQ-PW1 leaning="A (In-jail opt-in cleanup via internal/worktreereap) — preserves DS-D3, resolves container /workspace paths natively, reuses all existing worktreereap safety checks, and explicitly amends disk-footprint.md/jail-home.md for opt-in pruning." -->

   _Leaning:_ A (In-jail opt-in cleanup via `internal/worktreereap`) — preserves `DS-D3`, resolves
   container `/workspace` paths natively, reuses all existing `worktreereap` safety checks, and
   explicitly amends `disk-footprint.md` / `jail-home.md` for opt-in pruning.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 5. What done looks like

For the settled manifest and visibility slice (`PW-D1`–`PW-D3`):

1. `packs/claude/pack.toml` declares `worktree_roots` for `.claude/worktrees` (`agent-*`), and
   older release-decoder compatibility tests stay green.
2. In a workspace containing `.claude/worktrees/agent-abc`, `yolo stores` (both text and
   `--format json`) displays a `pack-declared workspace worktrees (advisory)` row labeled
   `"not yolo's"` with measured bytes, worktree count, oldest idle age, and declaring pack name;
   workspaces without matching entries emit no row.
3. [`disk-footprint.md`](../reference/disk-footprint.md#owed-measurements) reflects that
   pack-declared workspace worktrees are now surfaced as non-yolo advisory rows in `yolo stores`.

For the cleanup slice (once [`OQ-PW1`](#OQ-PW1) is settled):

4. Acceptance criteria for opt-in cleanup (or the advisory-only closure) are finalized when
   [`OQ-PW1`](#OQ-PW1) is compacted into this document and cut into its build item.

---

## 6. Decision Ledger

`PW-D1`–`PW-D3` below are **designer's decisions** grounded in the saved idea
([`item-idea-357e79df5a.txt`](../intake/item-idea-357e79df5a.txt)), standing core/pack and
safety invariants, and [`good-citizen-storage-management.md`](good-citizen-storage-management.md);
none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="PW-D1"></a>`PW-D1` | **Designer's decision (reversible by owner):** Add pack-wide `worktree_roots = [{ path, pattern, label }]` to `packdecl.Manifest` with strict relative-path and single-segment glob validation (forbidding `.git`/`.yolo` and bare `*`), and declare `.claude/worktrees` / `agent-*` in `packs/claude/pack.toml`. | 2026-12-24 | [§2.1](#21-pack-wide-worktree_roots-manifest-schema-and-claude-declaration-pw-d1) | No |
| <a id="PW-D2"></a>`PW-D2` | **Designer's decision (reversible by owner):** Split pure root collection (`CollectRoots`) from a symlink-safe `os.Root` scanner (`internal/packworktree`) that reads embedded/local pack declarations with zero network/staging side effects and never invokes `git` during read-only scans. | 2026-12-24 | [§2.2](#22-pure-root-collection-and-symlink-safe-read-only-scanning-pw-d2) | No |
| <a id="PW-D3"></a>`PW-D3` | **Designer's decision (reversible by owner):** Surface pack-declared worktree roots in `yolo stores` under `SectionPackWorktrees` with `VerdictNotOurs` (`"not yolo's"`), bounded apparent sizing of matched children only, empty `Reclaimer.Func`, absent-root omission, and a matching `disk-footprint.md` gap update. | 2026-12-24 | [§2.3](#23-advisory-non-yolo-visibility-in-yolo-stores-pw-d3) | No |

---

## 7. Queue hand-off

### Add pack-wide worktree-root declarations for agent packs

Agent-created git worktrees inside workspace directories currently have no declarative home in
the pack manifest, so core storage commands cannot discover them without hardcoding agent-specific
paths. Adding a generic pack-wide worktree-root declaration to the pack manifest schema keeps the
core agent-agnostic, lets older releases ignore the field safely without dropping program entries,
and allows the Claude pack to declare its subagent worktree directory and naming pattern in one
place.

- **Outcomes:**
  - Decode and validate top-level worktree-root entries in pack manifests while rejecting unsafe
    paths, invalid globs, and duplicates.
  - Declare the Claude pack's subagent worktree directory and naming pattern in its pack manifest.
  - Confirm older release decoders ignore the new pack-wide key without dropping program entries.
- **Agent Details:**
  - **Ref:** [`docs/design/pack-worktree-visibility-and-pruning.md`](pack-worktree-visibility-and-pruning.md) ([`PW-D1`](#PW-D1)).
  - **Where:** `internal/packdecl/packdecl.go`, `internal/packdecl/toml.go`,
    `internal/packdecl/worktreeroots.go` (new), `internal/packdecl/worktreeroots_test.go` (new),
    `packs/claude/pack.toml`, `packs/releasedecode_test.go`.
  - **Verify:** `go test -short -timeout 120s ./internal/packdecl ./packs`; assert valid TOML/JSON
    decoding, rejection of absolute/`..`/`.git`/`.yolo` paths, rejection of bare `*`/slash/invalid
    globs, duplicate `(path, pattern)` rejection, `packs/claude/pack.toml` loading cleanly, and
    `packs/releasedecode_test.go` remaining green.

<!-- tillr: item id="item-build-pack-worktree-roots-schema" seat="build" paths="internal/packdecl/packdecl.go,internal/packdecl/toml.go,internal/packdecl/worktreeroots.go,internal/packdecl/worktreeroots_test.go,packs/claude/pack.toml,packs/releasedecode_test.go" from="item-idea-357e79df5a" prose="2" -->

- **c1:** `internal/packdecl` defines `WorktreeRoot` (`Path`, `Pattern`, `Label`) and decodes top-level pack-wide `worktree_roots` in both TOML and JSON manifest readers (`PW-D1`).
- **c2:** Validation rejects empty, absolute, backslash, `.`, `..`, `.git`, and `.yolo` paths; rejects empty, slash-containing, `.`, `..`, bare `*`, and malformed `filepath.Match` patterns; and rejects duplicate `(path, pattern)` pairs within a pack (`PW-D1`).
- **c3:** `packs/claude/pack.toml` declares `worktree_roots = [{ path = ".claude/worktrees", pattern = "agent-*", label = "Claude agent worktrees" }]` (`PW-D1`).
- **c4:** Unit tests in `internal/packdecl/worktreeroots_test.go` cover valid decoding and all validation failures, and `go test -short ./internal/packdecl ./packs` (including `packs/releasedecode_test.go`) passes.

### Add advisory pack-declared worktree visibility to store inventory

When subagents leave stale worktrees inside a workspace, operators running the store inventory
see workspace durable-directory usage but have a complete blind spot for gigabytes sitting under
pack-owned workspace directories such as Claude's agent worktree root. Building a shared symlink-safe
scanner and surfacing pack-declared worktree roots as non-yolo advisory rows in the store
inventory makes that disk footprint visible in both text and JSON output without inflating yolo's
own footprint or running git during read-only inspection.

- **Outcomes:**
  - Scan pack-declared worktree roots through symlink-safe directory roots and read git worktree
    admin metadata without invoking git or mutating state.
  - Render an advisory non-yolo section in the store inventory (text and JSON) showing matched
    worktree counts, bounded apparent bytes, oldest idle age, and declaring packs.
  - Omit rows for workspaces with no matching entries, escape untrusted directory names in notes,
    and update the disk-footprint reference gap for workspace-local inventory visibility.
- **Agent Details:**
  - **Ref:** [`docs/design/pack-worktree-visibility-and-pruning.md`](pack-worktree-visibility-and-pruning.md) ([`PW-D2`](#PW-D2), [`PW-D3`](#PW-D3)).
  - **Where:** `internal/packworktree/scan.go` (new), `internal/packworktree/scan_test.go` (new),
    `internal/cli/stores/inventory.go`, `internal/cli/stores/render.go`,
    `internal/cli/stores/packworktrees_test.go` (new), `docs/reference/disk-footprint.md`.
  - **Verify:** `go test -short -timeout 120s ./internal/packworktree ./internal/cli/stores`; assert
    root deduplication, `O_NOFOLLOW` refusal on symlinked roots and children, non-matching sibling
    exclusion, `VerdictNotOurs` exclusion from `"What nothing reclaims"`, `TestEveryNamedReclaimerExists`,
    rich-text markup escaping, non-git fallback note, absent-root omission, and updated
    `docs/reference/disk-footprint.md` gap note.

<!-- tillr: item id="item-build-stores-pack-worktree-visibility" seat="build" paths="internal/packworktree/scan.go,internal/packworktree/scan_test.go,internal/cli/stores/inventory.go,internal/cli/stores/render.go,internal/cli/stores/packworktrees_test.go,docs/reference/disk-footprint.md" blocked_by="item-build-pack-worktree-roots-schema" from="item-idea-357e79df5a" prose="2" -->

- **c1:** `internal/packworktree` implements pure `CollectRoots` deduplication and read-only `ScanWorkspace` using `os.Root` (`O_NOFOLLOW`) traversal and `.git/worktrees/<id>` admin-file parsing without invoking `git` (`PW-D2`).
- **c2:** `internal/cli/stores` adds `SectionPackWorktrees`, emits one `VerdictNotOurs` row per non-empty workspace root with bounded apparent bytes of matched children only, empty `Reclaimer.Func`, oldest idle age, and advisory non-yolo guidance, and omits absent/empty roots (`PW-D3`).
- **c3:** `internal/cli/stores/render.go` renders `SectionPackWorktrees` immediately after `SectionDurable` and excludes `VerdictNotOurs` rows from `"What nothing reclaims"`, while escaping workspace-controlled names in notes (`PW-D3`).
- **c4:** `docs/reference/disk-footprint.md` updates the `"Workspace-local bytes are in no inventory row"` entry under `Owed measurements and open gaps` to reflect shipped advisory visibility in `yolo stores` (`PW-D3`).
- **c5:** `go test -short ./internal/packworktree ./internal/cli/stores` passes, covering symlink refusal, non-matching siblings, non-git workspaces, JSON output, markup escaping, and `TestEveryNamedReclaimerExists`.

### Route opt-in pack-worktree cleanup ruling into build items

Visibility alone leaves operators removing stale subagent worktrees by hand, yet adding opt-in
pruning directly on the host would break the rule against running git in jail-writable workspaces
and would fail on container worktrees recorded under the jail's workspace path. Because choosing
between in-jail pruning through the existing worktree reaper, advisory-only visibility, or a
host-side security exception changes both a trust-boundary invariant and the standing storage
policy against reclaiming agent worktrees, this design pass waits on the owner's ruling, compacts
the answer into the design document, and cuts the concrete cleanup and reference-doc build items.

- **Outcomes:**
  - Compact the owner's ruling on the opt-in cleanup execution boundary and storage policy into
    the design document and mark it decided.
  - Cut the bounded cleanup build item (or advisory-only closure) with complete file paths across
    the prune command flags, the existing in-jail worktree reaper, and the storage reference docs.
  - Verify the updated design document and roadmap pass document checks with zero open questions.
- **Agent Details:**
  - **Ref:** [`docs/design/pack-worktree-visibility-and-pruning.md`](pack-worktree-visibility-and-pruning.md) ([`OQ-PW1`](#OQ-PW1), [§2.4](#24-opt-in-cleanup-shape-awaiting-oq-pw1)).
  - **Where:** `docs/design/pack-worktree-visibility-and-pruning.md`, `docs/plans/roadmap.md`,
    and (if Option B is ruled and wording needs clarification) `docs/reference/disk-footprint.md`
    and `docs/reference/jail-home.md`; the cut cleanup build item (under Option A) must cover
    `internal/cli/commands.go` (`pruneKnownFlags`, `validatePruneWorkspaceAgeFlags`,
    `pruneOptions`, help text), `internal/worktreereap/` (glob pattern + dry-run mode),
    `internal/prune/prunecmd.go`, `internal/prune/jsonreport.go`,
    `internal/cli/stores/inventory.go` (updating the advisory detail to name the shipped verb),
    `docs/reference/disk-footprint.md` (`two-tiers` and `what-this-does-not-license`), and
    `docs/reference/jail-home.md` (`what-the-durable-dir-does-not-cover`).
  - **Verify:** `vantage-check docs/design/pack-worktree-visibility-and-pruning.md docs/plans/roadmap.md`
    and `vantage-check index` exit 0 with zero unanswered questions remaining.

<!-- tillr: item id="item-design-pack-worktree-cleanup-ruling" seat="design" paths="docs/design/pack-worktree-visibility-and-pruning.md,docs/plans/roadmap.md,docs/reference/disk-footprint.md,docs/reference/jail-home.md" from="item-idea-357e79df5a" prose="2" -->

- **c1:** [`OQ-PW1`](#OQ-PW1) is compacted into the normative body and Decision Ledger of `docs/design/pack-worktree-visibility-and-pruning.md`, and the document frontmatter is updated to `status: accepted` and `stage: DECIDED`.
- **c2:** If Option A (or C) is ruled, a concrete `seat="build"` item is cut with complete `paths` including `internal/cli/commands.go`, `internal/worktreereap/` (for Option A), `internal/prune/`, `internal/cli/stores/inventory.go`, `docs/reference/disk-footprint.md`, and `docs/reference/jail-home.md`, preserving all `internal/worktreereap` safety checks (`assume-unchanged`/`skip-worktree`, submodules, live process cwds, branch HEAD, in-progress ops, lock, age floor).
- **c3:** If Option B is ruled, the design records the advisory-only boundary and updates `docs/reference/disk-footprint.md` and `docs/reference/jail-home.md` if any wording needs clarification, with no cleanup build item cut.
- **c4:** `vantage-check docs/design/pack-worktree-visibility-and-pruning.md docs/plans/roadmap.md` and `vantage-check index` pass with zero errors and zero open questions on this document.
