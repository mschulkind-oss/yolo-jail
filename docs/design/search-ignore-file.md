---
title: "Repository .ignore for .tillr/ and .yolo/"
date: 2026-12-09
status: accepted
stage: DECIDED
next: "Execute Task t1 in search-ignore-file-plan.md to add root .ignore and its regression test"
tags: [tooling, search, hygiene, performance]
summary: "Add a root .ignore file excluding .tillr/ and .yolo/ so rg and fd skip worker logs, nested worktrees, and jail state even under --no-ignore-vcs, --hidden, or non-git trees."
---

# Repository `.ignore` for `.tillr/` and `.yolo/`

**Status:** 2026-12-09. Nothing built yet. Evidence verified at `8cf41bb4a`.

> **In short.** Add a tracked root `.ignore` file containing `.tillr/` and `.yolo/` so both `rg` and `fd` skip worker logs, nested lane worktrees, and workspace jail state unconditionally (unless `--no-ignore` / `-u` is explicitly requested), even when `--no-ignore-vcs` or `--hidden` is passed or `.git` is absent.

**Why it matters.** A 2026-12-09 worker-log timing audit across 50 runs measured 65.4 minutes (37.0% of all bash wall time) spent on `rg`/`fd` commands descending into `/workspace/.tillr/`, with multiple runs hitting the 600s bash timeout while traversing 1,200+ item logs and nested worktrees. Although root `.gitignore` already lists `.yolo/` and `.tillr/`, both `rg` and `fd` ignore `.gitignore` whenever `--no-ignore-vcs` is used or no `.git` marker is visible, whereas `.ignore` is respected regardless of VCS state.

**The shape.** One tracked root `.ignore` file plus a regression test in `internal/entrypoint/rootsearchignore_test.go` (beside `rootbinaryignore_test.go`) that pins both the file's entries and real `rg`/`fd` exclusion behavior against an isolated temp tree.

**Cost.** One 5-line dotfile at the repository root, one unit test file in `internal/entrypoint/`, and a `scripts/completion-readers.json` census update. Neither `flake.nix`'s `goSrc` fileset nor `git status` is affected.

**Start at [§2](#2-normative-contract)** — the exact `.ignore` contents and verification contract.

**Needs your ruling:** None. Decisions [`SIF-D1`](#SIF-D1) and [`SIF-D2`](#SIF-D2) are designer decisions from an operator request (reversible by the owner).

**Reads with:** [`search-ignore-file-plan.md`](search-ignore-file-plan.md) (the build hand-off), [`rootbinaryignore_test.go`](../../internal/entrypoint/rootbinaryignore_test.go) (the existing root `.gitignore` invariant test).

---

## 1. Problem

The repository root already excludes `.yolo/` and `.tillr/` in `.gitignore`, and `git ls-files` contains zero tracked files under either directory. However, `.gitignore` is a VCS ignore file:

1. Passing `--no-ignore-vcs` to `rg` or `fd` disables `.gitignore` while continuing to honor `.ignore`.
2. Running `rg` or `fd` on a copied tree, unpacked source bundle, or directory where `.git` is absent or unreadable skips `.gitignore` entirely while still reading `.ignore`.
3. Combining `--hidden` / `-H` with either condition causes `rg` and `fd` to descend into `.tillr/` (thousands of worker logs, artifacts, and nested worktrees) and `.yolo/` (jail home, logs, and caches), stalling searches up to the 600s command timeout.

Because both `rg` (ripgrep) and `fd` are built on the same `ignore` crate and natively read `.ignore` at the repository root, a single `.ignore` file covers both tools without duplicating rules across `.rgignore` and `.fdignore`.

## 2. Normative contract

### 2.1 Root `.ignore` file ([`SIF-D1`](#SIF-D1))

Create `.ignore` at the repository root containing a brief header comment and the two unanchored directory patterns:

```gitignore
# Exclude tillr worker state/worktrees and yolo jail state from rg/fd searches
# even when --no-ignore-vcs, --hidden, or non-git trees are searched.
.tillr/
.yolo/
```

- **Single shared file:** `.ignore` only — do not add `.rgignore` or `.fdignore`.
- **Unanchored directory patterns:** `.tillr/` and `.yolo/` match both root-level directories and any nested `.tillr/` or `.yolo/` directory, matching `.gitignore`'s existing lines.
- **Git tracking unaffected:** Git does not read `.ignore`; `.gitignore` continues to own VCS exclusion for `.tillr/` and `.yolo/`.
- **Image/build unaffected:** `flake.nix`'s `goSrc` fileset only selects `go.mod`, `go.sum`, `vendor/`, `cmd/`, `internal/`, and `packs/`, so adding `.ignore` does not change `imageIdentity` or nix builds.

### 2.2 Regression test ([`SIF-D2`](#SIF-D2))

Add `internal/entrypoint/rootsearchignore_test.go` (beside `internal/entrypoint/rootbinaryignore_test.go`):

1. **Structural pin (always runs):** Read `<repoRoot>/.ignore` and assert that its non-comment, non-blank lines contain both `.tillr/` and `.yolo/`.
2. **Behavioral pin (`rg` and `fd` subtests):** In an isolated `t.TempDir()` with no `.git` directory, copy `<repoRoot>/.ignore` to the temp root and populate `.tillr/items/x/log.txt`, `.yolo/logs/launch.log`, `sub/.tillr/nested.txt`, and `src/keep.txt` (each containing a sentinel token).
   - If `rg` is on `PATH`, run `rg -l --hidden --no-ignore-vcs <sentinel> <dir>` and assert that only `src/keep.txt` is returned (neither `.tillr/` nor `.yolo/` is matched). Skip only this subtest if `rg` is absent from `PATH`.
   - If `fd` is on `PATH`, run `fd -H --no-ignore-vcs . <dir>` and assert that `src/keep.txt` is listed and no path containing `.tillr` or `.yolo` appears. Skip only this subtest if `fd` is absent from `PATH`.
3. **Completion census:** Because the test reads `<repoRoot>/.ignore` outside `internal/entrypoint`, rerun `python3 scripts/completion-census.py` and commit the resulting `scripts/completion-readers.json` update per `AGENTS.md` Workflow step 5.

### 2.3 Non-changes

- Do not edit `.gitignore`, `scripts/completion-check.py`, `flake.nix`, or any runtime Go code.
- Do not add patterns beyond `.tillr/` and `.yolo/`.

## 3. What done looks like

- Root `.ignore` is tracked in git and contains `.tillr/` and `.yolo/`.
- `git status` is clean and git tracking is unaffected.
- `rg --hidden --no-ignore-vcs` and `fd -H --no-ignore-vcs` skip `.tillr/` and `.yolo/` while still finding repository files.
- `go test -short -timeout 60s ./internal/entrypoint` passes with the new structural and `rg`/`fd` behavioral tests, and `scripts/completion-readers.json` reflects the new cross-package read.

## 4. Decision Ledger

| ID | Decision | Origin | Date |
| :--- | :--- | :--- | :--- |
| <a id="SIF-D1"></a>SIF-D1 | Add a single tracked root `.ignore` file containing `.tillr/` and `.yolo/` (unanchored directory patterns) rather than separate `.rgignore` and `.fdignore` files, so both `rg` and `fd` exclude tillr worker state/worktrees and yolo jail state even under `--no-ignore-vcs`, `--hidden`/`-H`, or non-git trees, without altering `.gitignore` or git tracking. | Designer decision from operator request (reversible by the owner). | 2026-12-09 |
| <a id="SIF-D2"></a>SIF-D2 | Pin root `.ignore` in `internal/entrypoint/rootsearchignore_test.go` with both a structural check (always run) and isolated `t.TempDir()` behavioral subtests invoking `rg --hidden --no-ignore-vcs` and `fd -H --no-ignore-vcs` when on `PATH`, and update `scripts/completion-readers.json` via `python3 scripts/completion-census.py`. | Designer decision following repository test and completion-census conventions (reversible by the owner). | 2026-12-09 |
