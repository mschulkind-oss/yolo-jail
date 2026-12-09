---
title: "Local-pack uncommitted-files log line: build hand-off"
date: 2026-12-09
tags: [plan, packs, local-clones, logging]
summary: "Single-task implementation hand-off for replacing 'ignored unless dirty = true' with explicit dirty = false / dirty = true wording in internal/packsrc/localcopy.go and updating unit tests and reference docs."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 in internal/packsrc and reconcile docs/reference/local-pack-clones.md and docs/reference/pack-system.md"
depends-on:
  - local-pack-uncommitted-log-line.md
---

# Local-pack uncommitted-files log line: build hand-off

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-09. Planning only; no runtime changed by this document. **Design:** [local-pack-uncommitted-log-line.md](local-pack-uncommitted-log-line.md) (`LPC-D20` settled). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong.

## Map

| Path | Change |
| :--- | :--- |
| `internal/packsrc/localcopy.go` | Update `uncommitted`, `modeDesc`, `relRewritten`, and `relBehind` formatting in `decideLocalCopy` to emit explicit `dirty = false` (`ignored (dirty = false; set dirty = true to include)`) and `dirty = true` (`included (dirty = true)`) wording per [LPC-D20](local-pack-uncommitted-log-line.md#LPC-D20). |
| `internal/packsrc/localcopy_test.go` | Update `TestTheCopyDecisionOverRealClones` expectations for `equal and dirty`, `equal and dirty (dirty = true)`, `behind and dirty runs origin by default`, `behind and dirty runs the working tree (dirty = true)`, `origin rewritten, clone dirty runs origin by default`, and `origin rewritten, clone dirty runs the working tree (dirty = true)`; add a diverged-dirty case covering `dirty = false` and `dirty = true`. |
| `internal/packsrc/localcopyshow_test.go` | Update `TestEveryWorkingTreeLineCarriesTheFileCount` expectations for `equal dirty` and `behind dirty`. |
| `docs/reference/local-pack-clones.md` | Reconcile the copy-rule table, example lines, and `LPC-D19` / `LPC-D20` ledger rows with the new phrasing. |
| `docs/reference/pack-system.md` | Update the `N files uncommitted` note at line 4713 to match `N uncommitted files`. |

## Reuse and traps

- **Pure formatter, real-clone caller tests:** `decideLocalCopy` is pure, and `TestTheCopyDecisionOverRealClones` / `TestEveryWorkingTreeLineCarriesTheFileCount` exercise it through `Store.Refresh` against real temp git repositories (`EvalSymlinks(t.TempDir())`). Keep testing through `Store.Refresh` so production call sites remain pinned.
- **No behavioral drift:** Do not alter `LocalCopyDecision` fields, copy selection, warning flags, or staging logic in `workingtree.go`.
- **Clean-clone preservation:** When `f.Changed + f.Untracked == 0`, `uncommitted` must stay `""` so clean-clone lines do not change.
- **Markdown verification:** Run `uvx vantage-check` on every changed Markdown file (`docs/reference/local-pack-clones.md`, `docs/reference/pack-system.md`). Do not touch `CHANGELOG.md`.

## Tasks

### Task t1: Make local-pack uncommitted-files log lines explicit about `dirty = false` and `dirty = true`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/packsrc/localcopy.go`, `internal/packsrc/localcopy_test.go`, `internal/packsrc/localcopyshow_test.go`, `docs/reference/local-pack-clones.md`, `docs/reference/pack-system.md`
- **Verify:** `go test -short -timeout 60s ./internal/packsrc && uvx vantage-check docs/reference/local-pack-clones.md docs/reference/pack-system.md`
- **Criteria:**
  - **c1:** `decideLocalCopy` in `internal/packsrc/localcopy.go` emits `<N> uncommitted file(s)[ (<M> untracked)] ignored (dirty = false; set dirty = true to include)` when `dirty = false` and `<N> uncommitted file(s)[ (<M> untracked)] included (dirty = true)` when `dirty = true`, across `describe(...)`, `modeDesc` (diverged), `relBehind`, and `relRewritten`, with zero occurrences of `ignored unless dirty = true` remaining.
  - **c2:** Clean-clone provenance lines (`Changed + Untracked == 0`) and copy/staging decisions are unchanged.
  - **c3:** `internal/packsrc/localcopy_test.go` and `internal/packsrc/localcopyshow_test.go` assert the new explicit wording (including singular `1 uncommitted file` and plural `2 uncommitted files (1 untracked)`, both `dirty = false` and `dirty = true`, and diverged dirty clones), and `go test -short -timeout 60s ./internal/packsrc` passes.
  - **c4:** `docs/reference/local-pack-clones.md` and `docs/reference/pack-system.md` reflect the new wording and pass `uvx vantage-check`.

- **Settled, do not re-open:** `LPC-D19` (default `dirty = false` stages committed branch tip only), `LPC-D20` (explicit `dirty = false` / `dirty = true` wording).
- **Tests first:** Update existing expectations in `internal/packsrc/localcopy_test.go` and `internal/packsrc/localcopyshow_test.go` and add diverged-dirty cases so they fail red against the old `"ignored unless dirty = true"` wording.
- **Change:** Update `uncommitted`, `modeDesc`, `relRewritten`, and `relBehind` in `internal/packsrc/localcopy.go`; update reference examples in `docs/reference/local-pack-clones.md` and `docs/reference/pack-system.md`.
- **Fence:** Do not change config parsing, `workingtree.go` staging, or unrelated log lines.
- **Commit:** `fix(packsrc): state dirty = false and dirty = true explicitly on local-pack uncommitted-files lines`
