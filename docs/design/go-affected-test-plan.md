---
title: "Fast affected-packages Go test gate (go-affected): build hand-off"
date: 2026-12-11
tags: [plan, gate, tillr, testing, performance, go]
summary: "Implementation hand-off to create scripts/go-affected-test.py, add scripts/test-go-affected-test.py wired into Justfile lint-ci, and register tools/gate/checks/go-affected.json."
status: accepted
stage: BUILT
planning-actions: none
next: "Built: scripts/go-affected-test.py, scripts/test-go-affected-test.py (wired into Justfile lint-ci), and tools/gate/checks/go-affected.json are in the tree."
depends-on:
  - go-affected-test.md
vantage:
  status-chip: true
---

# Fast affected-packages Go test gate (go-affected): build hand-off

**Status:** 2026-12-16, verified at `5ba8367ba`. Tasks t1 and t2 are built on trunk (`git log --oneline -- scripts/go-affected-test.py tools/gate/checks/go-affected.json` returned `1655553dd feat(gate): register go-affected check and pin its declaration in tests` and `4690c505b feat(gate): add go-affected-test.py helper, unit tests, and lint-ci wiring` on 2026-12-16). **Design:** [`go-affected-test.md`](go-affected-test.md) ([`GAT-D1`](go-affected-test.md#GAT-D1)–[`GAT-D4`](go-affected-test.md#GAT-D4) settled as designer decisions from an operator request, reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong.

## Map

| Path | Change |
| :--- | :--- |
| [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py) | New executable Python script resolving changed files (preserving deletions/renames), exiting fast on non-Go diffs, mapping changed Go/embedded/testdata paths to owning packages, computing in-module reverse dependencies via `go list -json` over `package_patterns` in [`scripts/go_packages.py`](../../scripts/go_packages.py), and invoking `go test -short -trimpath -timeout=<SHORT_TEST_TIMEOUT>` under [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py) per [GAT-D2](go-affected-test.md#GAT-D2), [GAT-D3](go-affected-test.md#GAT-D3), and [GAT-D4](go-affected-test.md#GAT-D4). |
| [`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py) | New unit tests covering [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) declaration pinning, diff boundary resolution and fallbacks, non-Go fast-path skips (without invoking `go`), embedded/testdata package ownership, reverse-dependency closure (`Deps`, `TestImports`, `XTestImports`), global build input fallback, and end-to-end execution through [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py) on a sample change. |
| [`Justfile`](../../Justfile) | Register `python3 scripts/test-go-affected-test.py` in `lint-ci` beside `python3 scripts/test-gofmt-check.py` per [GAT-D4](go-affected-test.md#GAT-D4). |
| [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) | New fast-tier change-scoped gate check definition invoking `["python3", "scripts/go-affected-test.py"]` per [GAT-D1](go-affected-test.md#GAT-D1). |

## Reuse and traps

- **Reuse [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py):** Always run `go test` through [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py). Repository tests must never leave files or sockets in `TMPDIR`.
- **Reuse [`scripts/go_packages.py`](../../scripts/go_packages.py):** Import `package_patterns` and `SHORT_TEST_TIMEOUT` (`"3h"`) from [`scripts/go_packages.py`](../../scripts/go_packages.py). Do not hardcode `-timeout=10m`; `internal/cli` can exceed 10 minutes on a loaded machine, and [Testing in `AGENTS.md`](../../AGENTS.md#testing) rules that `go test -timeout` is a hang guard, not a short budget.
- **Reuse graph and owner patterns from [`scripts/completion-check.py`](../../scripts/completion-check.py):** `go_graph`, `affected` (covering `Deps`, `TestImports`, `XTestImports`, and transitive deps of test imports), `owner`, and `_under_go_dir` already handle symlink-resolved roots (macOS `/var` → `/private/var`), build-constraint exclusions, and `//go:embed` / `testdata/` ownership.
- **Do not drop deletions (`D`):** Use `git diff --name-only --no-renames -z` (not `--diff-filter=ACMR`) so deleting or renaming a `.go` file still tests the owning package and its importers.
- **Fast path for non-Go changes:** When no changed path is a global Go build input ([`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`, [`scripts/go_packages.py`](../../scripts/go_packages.py), [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py), [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py)), ends in `.go`, or sits under a directory containing a `.go` file, exit `0` immediately without invoking `go list` or `go test`.
- **Mirror [`scripts/test-gofmt-check.py`](../../scripts/test-gofmt-check.py):** Pin [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) and run its declared `command` against fixed synthetic Git repositories so deleting or miswiring the JSON check fails the test.
- **No [`CHANGELOG.md`](../../CHANGELOG.md) edit:** [The changelog is written at release time](../../AGENTS.md#the-changelog-is-written-at-release-time).

## Tasks

### Task t1: Implement `scripts/go-affected-test.py`, unit tests, and `Justfile` wiring

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `scripts/go-affected-test.py`, `scripts/test-go-affected-test.py`, `Justfile`
- **Creates:** `scripts/go-affected-test.py`, `scripts/test-go-affected-test.py`
- **Verify:** `python3 scripts/test-go-affected-test.py`
- **Criteria:**
  - **c1:** `scripts/go-affected-test.py` accepts optional `[base] [head]` arguments (using `git diff --name-only --no-renames`) and falls back gracefully to `merge-base HEAD origin/main` / `main` or `HEAD~1` when called standalone.
  - **c2:** When no `.go` file, package-owned file (`_under_go_dir`), or global Go build input changed, `scripts/go-affected-test.py` prints a skip notice and exits `0` immediately without calling `go list` or `go test`.
  - **c3:** When Go files or package-owned files changed, `scripts/go-affected-test.py` computes directly changed packages and in-module reverse dependencies (`Deps`, `TestImports`, `XTestImports`, and their transitive deps) via `go list -json` over `go_packages.package_patterns()`, falls back to all packages on global Go build input changes, and runs `python3 scripts/tmp-leak-gate.py go test -short -trimpath -timeout=<SHORT_TEST_TIMEOUT> <packages...>` propagating its exit code.
  - **c4:** `scripts/test-go-affected-test.py` tests diff parsing (including deletions/renames), standalone fallbacks, non-Go fast-path skip (asserting `go` is never called), embedded/testdata file ownership, reverse-dependency closure, global input invalidation, and a real `go test -short` pass on a sample Go module change under `tmp-leak-gate.py`, and is registered in `Justfile`'s `lint-ci` recipe.
- **Settled, do not re-open:** `GAT-D2`, `GAT-D3`, `GAT-D4`.
- **Commit:** `feat(gate): add go-affected-test.py helper, unit tests, and lint-ci wiring`

### Task t2: Register `tools/gate/checks/go-affected.json` and pin declaration in tests

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `tools/gate/checks/go-affected.json`, `scripts/test-go-affected-test.py`
- **Creates:** `tools/gate/checks/go-affected.json`
- **Verify:** `jq . tools/gate/checks/go-affected.json && python3 scripts/test-go-affected-test.py`
- **Criteria:**
  - **c1:** `tools/gate/checks/go-affected.json` defines check `go-affected` with `"scope": "change"`, `"tier": "fast"`, `"budget_ms": 120000`, `"command": ["python3", "scripts/go-affected-test.py"]`, and `"reads"` covering `cmd/`, `internal/`, `packs/`, `go.mod`, `go.sum`, `vendor/`, `scripts/go-affected-test.py`, `scripts/go_packages.py`, and `scripts/tmp-leak-gate.py`.
  - **c2:** `scripts/test-go-affected-test.py` pins `tools/gate/checks/go-affected.json` and executes its declared `command` end-to-end against fixed synthetic Git repositories (mirroring `scripts/test-gofmt-check.py`).
- **Settled, do not re-open:** `GAT-D1`, `GAT-D4`.
- **Commit:** `chore(gate): register go-affected fast-tier change-scoped check`
