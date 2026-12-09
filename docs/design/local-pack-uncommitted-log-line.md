---
title: "State dirty = false and dirty = true explicitly on local-pack uncommitted-files lines"
date: 2026-12-09
status: accepted
stage: DECIDED
next: "Execute Task t1 in local-pack-uncommitted-log-line-plan.md, then fold LPC-D20 into docs/reference/local-pack-clones.md"
tags: [packs, local-clones, logging, plain-language]
summary: "Replace the hypothetical 'ignored unless dirty = true' phrasing in local-pack provenance lines with explicit state statements for both dirty = false and dirty = true."
---

# State `dirty = false` and `dirty = true` explicitly on local-pack uncommitted-files lines

**Status:** 2026-12-09. Nothing built yet. Evidence verified at `d4170e8d1`.

> **In short.** Because yolo already knows whether `dirty` is `false` or `true` for each local pack entry, the provenance line should state what is happening right now (`ignored (dirty = false; set dirty = true to include)` or `included (dirty = true)`) instead of the hypothetical `ignored unless dirty = true`.

**Why it matters.** Under [LPC-D19](../reference/local-pack-clones.md#LPC-D19), a local pack with uncommitted edits prints `1 file uncommitted, ignored unless dirty = true`. That reads as a conditional rule rather than a report of the active config, leaving the operator to wonder whether `dirty` is currently `false` or unset and what yolo actually staged.

**The shape.** A wording-only update to the pure line formatter (`decideLocalCopy`) in `internal/packsrc`, keeping copy selection, staging, and clean-clone output unchanged.

**Cost.** Existing string-matching unit tests in `internal/packsrc` and example lines in `docs/reference/local-pack-clones.md` and `docs/reference/pack-system.md` must be updated to match the new phrasing. No config schema, lockfile, or staging behavior changes.

**Start at [§2](#2-normative-wording-contract)** — the exact wording for every dirty-clone branch.

**Needs your ruling:** None.

**Reads with:** [`local-pack-uncommitted-log-line-plan.md`](local-pack-uncommitted-log-line-plan.md) (the build hand-off), [`local-pack-clones.md`](../reference/local-pack-clones.md) (the owning reference for `LPC-D1`–`LPC-D19`), [`plain-language-principle.md`](../reference/plain-language-principle.md) (message clarity rules).

---

## 1. Problem

When a git pack declares a `local` clone and the clone has uncommitted changes under the pack's directory, `decideLocalCopy` (`internal/packsrc/localcopy.go:205-292`) currently emits `"ignored unless dirty = true"` in three places:

1. The `uncommitted` clause appended to `describe(...)` and `modeDesc` (`internal/packsrc/localcopy.go:212`):
   `1 file uncommitted, ignored unless dirty = true`
2. A rewritten-diverged clone running origin's tip (`internal/packsrc/localcopy.go:261`):
   `; uncommitted changes ignored unless dirty = true`
3. A behind clone running origin's tip (`internal/packsrc/localcopy.go:291`):
   `(uncommitted changes ignored unless dirty = true)`

Meanwhile, when `dirty = true`, the `uncommitted` clause prints `2 files uncommitted (1 untracked)` without stating `included (dirty = true)` alongside the uncommitted count, and a diverged clone with `dirty = true` omits the uncommitted clause from `modeDesc`.

Phrasing the default case as `"ignored unless dirty = true"` is hypothetical: yolo already knows `LocalDirty` is `false` for this pack, so the log line should report the concrete state and the exact config change that flips it.

## 2. Normative wording contract

`decideLocalCopy` remains pure, total (never errors), and unchanged in copy selection (`CopyOrigin` vs `CopyWorkingTree`), warning severity, and file-count placement (`; N files` at the end of every working-tree parenthetical).

### 2.1 The `uncommitted` clause

Let `n = f.Changed + f.Untracked`.

- **Zero uncommitted files (`n == 0`):** emit nothing. Clean-clone lines are completely unchanged.
- **One or more uncommitted files (`n > 0`):**
  - Count prefix: `fmt.Sprintf("%d uncommitted %s", n, plural(n, "file", "files"))` — e.g. `1 uncommitted file`, `2 uncommitted files`.
  - Untracked breakdown (when `f.Untracked > 0`): append ` (%d untracked)` — e.g. `2 uncommitted files (1 untracked)`.
  - State suffix:
    - When `dirty = false` (`!f.LocalDirty`): append ` ignored (dirty = false; set dirty = true to include)`.
    - When `dirty = true` (`f.LocalDirty`): append ` included (dirty = true)`.

Examples:

- `1 uncommitted file ignored (dirty = false; set dirty = true to include)`
- `2 uncommitted files (1 untracked) ignored (dirty = false; set dirty = true to include)`
- `1 uncommitted file included (dirty = true)`
- `2 uncommitted files (1 untracked) included (dirty = true)`

### 2.2 Per-branch provenance lines when `d.Dirty` is true

| Branch in `decideLocalCopy` | `dirty = false` | `dirty = true` |
| :--- | :--- | :--- |
| Equal, Ahead, Unverified, Origin gone, Unrelated (`describe(...)`) | `local <path> (committed branch tip <ref>, <relation>, <uncommitted>; <N> files)` | `local <path> (working tree, dirty = true, <relation>, <uncommitted>; <N> files)` |
| Diverged (`PushSafe` and genuine divergence, `modeDesc`) | `local <path> (committed branch tip <ref>, <uncommitted>; <N> files) has diverged from origin: …` | `local <path> (working tree, dirty = true, <uncommitted>; <N> files) has diverged from origin: …` |
| Behind | `origin <ref> <sha> (clone is <B> behind origin (<uncommitted>) — git -C <path> pull)` | `local <path> (working tree, dirty = true, <uncommitted>; <N> files) is behind origin by <B> and has uncommitted changes — git -C <path> pull` |
| Rewritten-diverged | `origin <ref> <sha> (clone <path> is stale: <witness>; <uncommitted> — git -C <path> reset --hard <remote>/<ref>)` | `local <path> (working tree, dirty = true, origin was rewritten, so the clone is stale: <witness>, <uncommitted>; <N> files) — to move your changes onto origin: …` |

### 2.3 Invariants and non-changes

- **No hypothetical phrasing remains:** the substring `ignored unless dirty = true` must not appear anywhere in `internal/packsrc/localcopy.go` or `docs/reference/local-pack-clones.md`.
- **Clean clones are untouched:** when `f.Changed + f.Untracked == 0`, every branch emits the exact same string it emits today.
- **Staging and decision semantics are untouched:** `LocalCopyDecision.Copy`, `Relation`, `Warn`, `Dirty`, `LocalDirty`, `Changed`, `Untracked`, `Files`, and the launch record JSON schema do not change.
- **Existing state:** previously written `checks/local-<slug>.json` launch records remain readable with no migration; the next fresh launch or `yolo pack update` overwrites the cached `Line` with the new wording.

## 3. What done looks like

On a fresh launch or `yolo pack update` for a local pack with uncommitted edits:

- With default `dirty = false`, the launch line reads:
  `mschulkind-oss/goldfish  local ~/code/goldfish (committed branch tip main, equal to origin, 1 uncommitted file ignored (dirty = false; set dirty = true to include); 40 files)`
- With `dirty = true`, the launch line reads:
  `mschulkind-oss/goldfish  local ~/code/goldfish (working tree, dirty = true, equal to origin, 1 uncommitted file included (dirty = true); 40 files)`
- Behind and rewritten-diverged dirty clones with `dirty = false` emit the same `<uncommitted>` clause (`<N> uncommitted file(s)[ (<M> untracked)] ignored (dirty = false; set dirty = true to include)`), and behind, diverged, and rewritten-diverged dirty clones with `dirty = true` emit `<N> uncommitted file(s)[ (<M> untracked)] included (dirty = true)` inside the working-tree parenthetical.

## Decision Ledger

| ID | Decision | Origin | Date |
| :--- | :--- | :--- | :--- |
| <a id="LPC-D20"></a>LPC-D20 | Replace `ignored unless dirty = true` on local-pack uncommitted-files provenance lines with explicit current-state phrasing: `<N> uncommitted file(s)[ (<M> untracked)] ignored (dirty = false; set dirty = true to include)` when `dirty = false`, and `<N> uncommitted file(s)[ (<M> untracked)] included (dirty = true)` when `dirty = true`. Apply the same explicit phrasing to the behind (`dirty = false` and `dirty = true`), rewritten-diverged (`dirty = false`), and diverged (`dirty = true`, via `modeDesc`) branches so no branch keeps hypothetical wording or drops the uncommitted count. | Operator/owner request for the core `dirty = false` and `dirty = true` phrasing; designer alignment across the behind, rewritten-diverged, and diverged branches (reversible by the owner). | 2026-12-09 |
