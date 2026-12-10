---
title: "Repository .ignore for .tillr/ and .yolo/: build hand-off"
date: 2026-12-09
tags: [plan, tooling, search, hygiene, performance]
summary: "Single-task implementation hand-off to add root .ignore excluding .tillr/ and .yolo/, pin it with a structural and rg/fd behavioral unit test in internal/entrypoint, and update scripts/completion-readers.json."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 to add .ignore, internal/entrypoint/rootsearchignore_test.go, and the completion-census update"
depends-on:
  - search-ignore-file.md
---

# Repository `.ignore` for `.tillr/` and `.yolo/`: build hand-off

**Written against:** `8cf41bb4a4faf06b27b873872c8e036bcd20901b`, 2026-12-09. Planning only; no runtime changed by this document. **Design:** [search-ignore-file.md](search-ignore-file.md) (`SIF-D1`–`SIF-D2` settled). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong.

## Map

| Path | Change |
| :--- | :--- |
| `.ignore` | New tracked root file excluding `.tillr/` and `.yolo/` for `rg` and `fd` per [SIF-D1](search-ignore-file.md#SIF-D1). |
| `internal/entrypoint/rootsearchignore_test.go` | New unit test beside `rootbinaryignore_test.go` pinning `.ignore` contents and isolated `t.TempDir()` `rg`/`fd` exclusion behavior under `--hidden --no-ignore-vcs` / `-H --no-ignore-vcs` per [SIF-D2](search-ignore-file.md#SIF-D2). |
| `scripts/completion-readers.json` | Regenerated via `python3 scripts/completion-census.py` because the new test in `internal/entrypoint` reads `<repoRoot>/.ignore` outside its package. |

## Reuse and traps

- **Reuse `repoRoot(t)` in `internal/entrypoint`:** `internal/entrypoint/rootbinaryignore_test.go` already uses `repoRoot(t)` to locate root dotfiles. Follow the same pattern in `rootsearchignore_test.go`.
- **Keep behavioral tests isolated in `t.TempDir()`:** Never run `rg` or `fd` against `/workspace/.tillr/` inside a test; copy `<repoRoot>/.ignore` into `t.TempDir()` (with no `.git` directory) and create tiny fixture files under `.tillr/`, `.yolo/`, `sub/.tillr/`, and `src/`.
- **Avoid TMPDIR leaks:** `just test-fast` runs under `scripts/tmp-leak-gate.py`; using `t.TempDir()` ensures zero leftover files.
- **Update completion census:** `AGENTS.md` Workflow step 5 requires rerunning `python3 scripts/completion-census.py` and committing `scripts/completion-readers.json` whenever a test reads a file outside its package.
- **No extra files or edits:** Do not add `.rgignore` or `.fdignore`, do not modify `.gitignore`, `flake.nix`, or `CHANGELOG.md`.

## Tasks

### Task t1: Add root `.ignore` for `.tillr/` and `.yolo/` and pin it with a regression test

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `.ignore`, `internal/entrypoint/rootsearchignore_test.go`, `scripts/completion-readers.json`
- **Creates:** `.ignore`, `internal/entrypoint/rootsearchignore_test.go`
- **Verify:** `go test -short -timeout 60s -run 'TestRootSearchIgnore' ./internal/entrypoint && git status --short`
- **Criteria:**
  - **c1:** Root `.ignore` exists, is tracked in git, and excludes `.tillr/` and `.yolo/` (no `.rgignore` or `.fdignore` added, and `.gitignore` is unchanged).
  - **c2:** `internal/entrypoint/rootsearchignore_test.go` verifies that the root `.ignore` contains `.tillr/` and `.yolo/` and, in an isolated `t.TempDir()` with no `.git`, verifies that both `rg -l --hidden --no-ignore-vcs` and `fd -H --no-ignore-vcs` skip top-level and nested `.tillr/` and `.yolo/` fixture directories while finding an ordinary fixture file (skipping a tool subtest only if that binary is absent from `PATH`).
  - **c3:** `go test -short -timeout 60s ./internal/entrypoint` passes cleanly and `git status` shows no unintended untracked or modified files.
  - **c4:** `python3 scripts/completion-census.py` has been run and `scripts/completion-readers.json` is up to date for the new cross-package read of `.ignore`.

- **Settled, do not re-open:** `SIF-D1` (single root `.ignore` with `.tillr/` and `.yolo/`), `SIF-D2` (structural + isolated `t.TempDir()` `rg`/`fd` behavioral test in `internal/entrypoint/rootsearchignore_test.go` plus completion census update).
- **Tests first:** Write `internal/entrypoint/rootsearchignore_test.go` first and run `go test -short -timeout 60s -run 'TestRootSearchIgnore' ./internal/entrypoint` to confirm it fails red before `.ignore` exists.
- **Change:** Create root `.ignore` with `.tillr/` and `.yolo/`, rerun the test to verify green, then run `python3 scripts/completion-census.py` to update `scripts/completion-readers.json`.
- **Fence:** Do not edit `.gitignore`, `flake.nix`, `scripts/completion-check.py`, `CHANGELOG.md`, or any runtime Go code.
- **Commit:** `chore(repo): add .ignore excluding .tillr/ and .yolo/ for rg and fd`
