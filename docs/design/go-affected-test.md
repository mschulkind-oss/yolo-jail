---
title: "Fast affected-packages Go test gate (go-affected)"
date: 2026-12-11
status: accepted
stage: BUILT
next: "Fold GAT-D1 through GAT-D4 into docs/reference/test-suite-speed.md and delete this doc and its companion plan (GAT-D5)"
tags: [gate, tillr, testing, performance, go]
summary: "Add fast-tier change-scoped gate check tools/gate/checks/go-affected.json and helper scripts/go-affected-test.py running go test -short under tmp-leak-gate on changed Go packages and their module reverse dependencies."
vantage:
  status-chip: true
---

# Fast affected-packages Go test gate (go-affected)

**Status:** 2026-12-16, verified at `5ba8367ba`. Built on trunk: `git log --oneline -- scripts/go-affected-test.py tools/gate/checks/go-affected.json` returned `1655553dd feat(gate): register go-affected check and pin its declaration in tests` and `4690c505b feat(gate): add go-affected-test.py helper, unit tests, and lint-ci wiring` on 2026-12-16; `jq -r '.id + " " + .scope + " " + .tier + " " + (.budget_ms|tostring)' tools/gate/checks/go-affected.json` returned `go-affected change fast 120000`, and [`Justfile`](../../Justfile)'s `lint-ci` recipe runs `python3 scripts/test-go-affected-test.py`. UNMEASURED: live pre-merge latency across candidate diffs under `tillr-gate` has not been benchmarked post-build.

> **In short.** Fast-tier change-scoped pre-merge gate check [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json), backed by [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py), computes changed Go packages against the merge base or `HEAD~1`, resolves in-module reverse dependencies via `go list -json`, and runs `go test -short` under [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py) on only those affected packages, exiting immediately when no Go sources, package-owned files, or global Go build inputs changed.

**Why it matters.** Under [`config/tillr/gate-policy.json`](../../config/tillr/gate-policy.json)'s heavy-cadence landing policy, `test-fast` (`python3 scripts/go_packages.py | wc -l` returned `230` packages on 2026-12-16 at `5ba8367ba`) and `lint-ci` run on a 120-minute / 30-commit post-merge heavy cadence. Before `go-affected` was added, pre-merge gates for each **candidate** (a proposed branch commit submitted to the pre-merge gate before landing on trunk) executed only `go-build`, `gofmt`, and `vantage-docs`, leaving Go unit test coverage out of candidate gating entirely. Running full `test-fast` on every candidate would add minutes per **lane** (an isolated worktree executing one queued item), whereas an affected-packages check catches unit regressions without running the full suite while adding zero Go toolchain time to docs-only or non-Go changes.

**The shape.** One change-scoped gate check definition ([`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json)), one package-selection and test-runner helper ([`scripts/go-affected-test.py`](../../scripts/go-affected-test.py)), and companion unit tests ([`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py)) wired into [`Justfile`](../../Justfile)'s `lint-ci` recipe.

**Cost.** Runtime binaries, dependencies, and container images are untouched: `goSrc` in [`flake.nix`](../../flake.nix) (`fileset = pkgs.lib.fileset.unions`) includes only `./go.mod`, `./go.sum`, `./vendor`, `./cmd`, `./internal`, and `./packs`. The tree footprint is [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py), [`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py), the `python3 scripts/test-go-affected-test.py` line in [`Justfile`](../../Justfile)'s `lint-ci` recipe, and [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json).

**Start at [§2](#2-normative-contract):** the check definition and package-resolution contract.

**Needs your ruling:** None. Decisions [`GAT-D1`](#GAT-D1)–[`GAT-D4`](#GAT-D4) are designer decisions from an operator request (reversible by the owner).

**Reads with:** [`go-affected-test-plan.md`](go-affected-test-plan.md) (the build hand-off), [`config/tillr/gate-policy.json`](../../config/tillr/gate-policy.json) (heavy cadence policy), [`tools/gate/checks/test-fast.json`](../../tools/gate/checks/test-fast.json) (post-merge heavy test check), [`tools/gate/checks/gofmt.json`](../../tools/gate/checks/gofmt.json) (existing change-scoped fast check), [`scripts/completion-check.py`](../../scripts/completion-check.py) (reverse-dependency and package-owner reference).

---

## 1. Problem and context

In commit `720072da2`, the repository adopted an `after-merge` landing strategy with tip-based lane bases and a heavy cadence in [`config/tillr/gate-policy.json`](../../config/tillr/gate-policy.json) (with `test_budgets` later added in `3a5e789e4`, shown below as verified at `5ba8367ba` on 2026-12-16):

```json
{
  "landing_strategy": "after-merge",
  "auto_revert": true,
  "lane_base": "tip",
  "red_cap": { "enabled": false, "landings": 5, "minutes": 30 },
  "heavy_cadence": { "interval_minutes": 120, "commit_threshold": 30 },
  "test_budgets": {
    "pre_gate_budget_ms": 60000,
    "top_slowest_tests": 10,
    "post_merge_packages": [
      "github.com/mschulkind-oss/yolo-jail/integration"
    ],
    "post_merge_tests": {}
  }
}
```

Under this configuration, gate checks registered in `tools/gate/checks/` are split by tier:

- **`tier: "heavy"` checks** ([`test-fast.json`](../../tools/gate/checks/test-fast.json), [`lint-ci.json`](../../tools/gate/checks/lint-ci.json)): run asynchronously on trunk tip after merge on the heavy cadence (every 120 minutes or 30 commits), protected by automatic bisection and revert (`auto_revert: true`).
- **`tier: "fast"` checks** ([`go-affected.json`](../../tools/gate/checks/go-affected.json), [`go-build.json`](../../tools/gate/checks/go-build.json), [`gofmt.json`](../../tools/gate/checks/gofmt.json), [`vantage-docs.json`](../../tools/gate/checks/vantage-docs.json)): run synchronously on every candidate branch before landing.

Before `go-affected` was added, zero Go unit tests ran in the fast tier. A candidate with a broken unit test in a modified package landed immediately, and the regression was caught only later when the heavy runner fired or another lane hit it.

Running the full short test suite (`just test-fast`, covering 230 Go packages as measured by `python3 scripts/go_packages.py | wc -l` on 2026-12-16 at `5ba8367ba`) on every candidate is too slow for rapid lane merging. A change-scoped gate check that tests only the packages touched by the change plus their in-module reverse dependencies provides pre-merge unit test protection without running the full suite.

## 2. Normative contract

### 2.1 Gate check registration ([`GAT-D1`](#GAT-D1))

[`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) registers the check with change scope and fast tier:

```json
{
  "id": "go-affected",
  "label": "Short Go tests for the packages a change can affect",
  "command": ["python3", "scripts/go-affected-test.py"],
  "scope": "change",
  "tier": "fast",
  "budget_ms": 120000,
  "reads": [
    "cmd/",
    "internal/",
    "packs/",
    "go.mod",
    "go.sum",
    "vendor/",
    "scripts/go-affected-test.py",
    "scripts/go_packages.py",
    "scripts/tmp-leak-gate.py"
  ]
}
```

- **Scope:** `"change"` tells `tillr-gate` to append `$1` (`base`) and `$2` (`head`) to `command`, matching [`tools/gate/checks/gofmt.json`](../../tools/gate/checks/gofmt.json) and [`scripts/gofmt-check.sh`](../../scripts/gofmt-check.sh). We rejected `"scope": "tree"` because a tree-scoped check omits the diff boundary and would re-run Go tests even on non-Go changes.
- **Tier:** `"fast"` ensures the check runs on pre-merge candidate verification. We rejected promoting full `test-fast` into `"fast"` (minutes per candidate) and rejected leaving all Go unit tests in `"heavy"` (regressions land before detection).
- **Budget:** `budget_ms: 120000` (2 minutes), matching the fast-tier budget convention in [`tools/gate/checks/go-build.json`](../../tools/gate/checks/go-build.json) (`80000`), [`tools/gate/checks/gofmt.json`](../../tools/gate/checks/gofmt.json) (`2000`), and [`tools/gate/checks/vantage-docs.json`](../../tools/gate/checks/vantage-docs.json) (`3000`). We rejected a tighter `2000`–`3000` ms budget (too small when a widely imported package fans out to many reverse dependencies) and rejected heavy-tier timeouts (`1800000` ms in [`tools/gate/checks/test-fast.json`](../../tools/gate/checks/test-fast.json)).
- **Reads:** Covers Go source trees (`cmd/`, `internal/`, `packs/`), module/dependency files ([`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`), and the helper and shared test-runner scripts ([`scripts/go-affected-test.py`](../../scripts/go-affected-test.py), [`scripts/go_packages.py`](../../scripts/go_packages.py), [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py)).

### 2.2 Diff resolution and non-Go fast path ([`GAT-D2`](#GAT-D2))

[`scripts/go-affected-test.py`](../../scripts/go-affected-test.py) accepts optional positional arguments `[base] [head]` (more than two positional arguments prints `usage: go-affected-test.py [base] [head]` to `stderr` and exits `2`):

1. **Base and head determination:**
   - `head` defaults to `HEAD` when fewer than two arguments are passed.
   - When `base` is provided, `changed_paths` lists changed paths via `git diff --name-only --no-renames -z <base> <head>`. Keeping deletions (`D`) and splitting renames via `--no-renames` ensures deleting or moving a `.go` file still tests the affected package and its reverse dependencies (rejecting `--diff-filter=ACMR`, which would drop deletions).
   - When `base` is omitted (standalone invocation), `default_base` determines the diff base:
     - Try `git merge-base <head> origin/main`, then `git merge-base <head> main`; if either succeeds and differs from `<head>`, use that merge base.
     - Otherwise, use `<head>~1`.
     - If `git diff` fails (for example, in a single-commit repository where `<head>~1` does not exist), `main` fails closed by printing the error to `stderr` and exiting `1` rather than silently skipping tests.
2. **Fast-path exit:**
   - Global Go build inputs (`GLOBAL_FILES` and `GLOBAL_PREFIXES`) are [`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`, [`scripts/go_packages.py`](../../scripts/go_packages.py), [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py), and [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py).
   - Before invoking `go list`, `select` checks whether any changed path is a global Go build input, ends in `.go`, or sits under a directory containing a `.go` file (`_under_go_dir` in [`scripts/completion-check.py`](../../scripts/completion-check.py), which catches `//go:embed` assets such as `packs/*/pack.toml`, `internal/cli/config_ref.txt`, `internal/approvalqueue/web/*`, and `testdata/` fixtures without shelling out to `go`).
   - If none match, `select` returns `("skip", None)`, and `main` prints `go-affected: no Go source or Go build input changed between <base> and <head>; skipping` and exits `0` immediately without invoking `go list` or `go test`. This keeps Markdown-only, JSON-only, or workflow-only changes fast with zero Go toolchain invocation (rejecting unconditional `go list` on non-Go diffs and rejecting a shell script that could not directly import [`scripts/go_packages.py`](../../scripts/go_packages.py)).

### 2.3 Package selection and reverse-dependency resolution ([`GAT-D3`](#GAT-D3))

When Go files, package-owned assets, or global Go build inputs changed:

1. **Global input invalidation:**
   - If `is_global` matches any changed path ([`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`, [`scripts/go_packages.py`](../../scripts/go_packages.py), [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py), [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py)), `select` returns `("all", None)` and `main` selects all active local packages returned by `package_patterns` in [`scripts/go_packages.py`](../../scripts/go_packages.py).
2. **Module package graph:**
   - Reuse `go_graph` from [`scripts/completion-check.py`](../../scripts/completion-check.py), which calls `package_patterns` so ignored files and nested modules are excluded consistently with `just test-fast` and `just done` (rejecting raw `./...`, which walks ignored files and nested modules).
   - `go_graph` queries package metadata via `go list -e -json=ImportPath,Dir,Deps,TestImports,XTestImports,Error,DepsErrors,GoFiles,TestGoFiles,XTestGoFiles <patterns...>` (resolving `root` with `Path(root).resolve()` so macOS `/var` → `/private/var` symlinks match `go list`'s resolved `Dir`).
   - If `go_graph` returns `None` (non-zero `go list` exit, `package_patterns` failure, or non-constraint package/dependency errors), `select` returns `("all", None)` so `main` falls back to running `go test` on all `package_patterns(root)` (failing loudly with exit `1` if `go list` itself cannot run) rather than silently skipping tests.
3. **Directly changed packages:**
   - Map each relevant changed path to its owning package directory via `owner` in [`scripts/completion-check.py`](../../scripts/completion-check.py), walking up ancestor directories until matching a package `rel` dir in `graph` (or `"."` for a root package). This covers `.go` files (including deleted files whose sibling `.go` files remain), `//go:embed` inputs under `packs/` and `internal/`, and `testdata/` fixtures (rejecting `.go`-only path filtering, which would miss embedded and fixture edits).
4. **Reverse dependency closure:**
   - Reuse `affected` from [`scripts/completion-check.py`](../../scripts/completion-check.py) (rejecting direct-package-only testing, which misses broken callers in importers): a package `P` in the module graph is affected if:
     - `P` is in `changed_pkgs`;
     - Any package in `P.Deps` is in `changed_pkgs` (runtime dependency);
     - Any package in `P.TestImports` or `P.XTestImports`, or any of their transitive `Deps` in the graph, is in `changed_pkgs` (test dependency).
5. **Deterministic output and empty-set skips:**
   - Convert affected import paths to sorted relative package patterns (`"."` for the module root, `"./" + rel` otherwise, e.g. `./internal/paths`) for deterministic execution.
   - When no changed path maps to an existing package directory in `graph` (for example, a deleted package with no remaining files or importers), `select` returns `("skip", None)`, and `main` prints the [§2.2](#22-diff-resolution-and-non-go-fast-path-gat-d2) skip line (`go-affected: no Go source or Go build input changed between <base> and <head>; skipping`) and exits `0`.
   - When `mode == "all"` (a global-input change or graph fallback) and `package_patterns(root)` returns an empty list, `main` prints `go-affected: no Go packages selected; skipping` and exits `0`.
   - Otherwise `main` prints `go-affected: testing <N> package(s) (<mode>)` and invokes [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py).

### 2.4 TMPDIR leak gating and test execution ([`GAT-D4`](#GAT-D4))

`main` runs the selected packages through [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py):

```bash
python3 scripts/tmp-leak-gate.py go test -short -trimpath -timeout=<SHORT_TEST_TIMEOUT> <affected_packages...>
```

- **Leak prevention:** Repository invariant ([Testing in `AGENTS.md`](../../AGENTS.md#testing)) states that a test run leaves nothing in `TMPDIR`. Running `go test` through [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py) enforces this invariant on every pre-merge candidate (rejecting bare `go test`, which would bypass the leak gate).
- **Timeout parity:** Import `SHORT_TEST_TIMEOUT` (`"3h"`) from [`scripts/go_packages.py`](../../scripts/go_packages.py) rather than hardcoding `-timeout=10m`. As [`scripts/go_packages.py`](../../scripts/go_packages.py) documents, `internal/cli` can exceed 10 minutes on a loaded host; `go test -timeout` is a hang guard, not a short budget ([Testing in `AGENTS.md`](../../AGENTS.md#testing)).
- **Exit code propagation:** Propagate [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py)'s exit code directly to `tillr-gate`.
- **Call-site and declaration testing:** [`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py) pins [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json)'s schema and executes the declared `command` against synthetic Git repositories (mirroring [`scripts/test-gofmt-check.py`](../../scripts/test-gofmt-check.py)), and is registered in [`Justfile`](../../Justfile)'s `lint-ci` recipe so it runs in `just check-ci` and CI (rejecting helper-only tests that leave the JSON declaration unpinned).

### 2.5 Graduation and retirement contract ([`GAT-D5`](#GAT-D5))

Per the repository's fold-into-existing-authority rule ([`docs/plans/README.md#oq-dt1`](../plans/README.md#oq-dt1)), do not mint a standalone `docs/reference/go-affected-test.md`:

1. **Target reference:** Fold `GAT-D1`–`GAT-D4` into [`docs/reference/test-suite-speed.md`](../reference/test-suite-speed.md) (beside [the fast-tier `go-build` gate check](../reference/test-suite-speed.md#fast-tier-go-build-gate-check--trimpath), which folded there from `go-build-trimpath`):
   - Add [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py), [`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py), and [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) to `covers:`.
   - Document the change-scoped fast-tier check contract, non-Go fast-path skip, reverse-dependency closure via `scripts/completion-check.py` / `scripts/go_packages.py`, and `scripts/tmp-leak-gate.py` + `SHORT_TEST_TIMEOUT` execution.
   - Preserve explicit HTML anchors `<a id="GAT-D1"></a>` through `<a id="GAT-D4"></a>` in [`docs/reference/test-suite-speed.md#decision-ledger`](../reference/test-suite-speed.md#decision-ledger).
   - Carry forward the `UNMEASURED` caveat (live pre-merge latency across candidate diffs under `tillr-gate` has not been benchmarked post-build).
2. **Retirement and inbound link rewrite:** Once section-by-section absorption passes, delete both `docs/design/go-affected-test.md` and `docs/design/go-affected-test-plan.md` in the graduation commit and link the `GAT-D1`–`GAT-D4` bullet in [`docs/plans/roadmap.md`](../plans/roadmap.md) to `../reference/test-suite-speed.md#GAT-D1`.

## 3. What done looks like

1. [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) is registered, valid JSON, and pinned by [`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py).
2. [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py) is executable and runnable both via `tillr-gate` (`[base] [head]`) and standalone.
3. On a change touching only Markdown or non-Go files outside package directories, `python3 scripts/go-affected-test.py <base> <head>` exits `0` immediately without invoking `go list` or `go test`.
4. On a change touching a Go package (or an embedded/testdata asset under a package directory), `python3 scripts/go-affected-test.py <base> <head>` computes the changed package plus its in-module reverse dependencies and runs `go test -short -trimpath -timeout=<SHORT_TEST_TIMEOUT>` under [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py) on just those packages.
5. `python3 scripts/test-go-affected-test.py` passes and is wired into [`Justfile`](../../Justfile)'s `lint-ci` recipe.

## 4. Decision Ledger

| ID | Decision | Origin | Date |
| :--- | :--- | :--- | :--- |
| <a id="GAT-D1"></a>GAT-D1 | Register [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) with `"scope": "change"`, `"tier": "fast"`, `"budget_ms": 120000`, `"command": ["python3", "scripts/go-affected-test.py"]`, and `reads` covering `cmd/`, `internal/`, `packs/`, [`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`, [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py), [`scripts/go_packages.py`](../../scripts/go_packages.py), and [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py); rejected running full `test-fast` in `"fast"` (too slow per candidate), leaving all Go unit tests in `"heavy"` (regressions land before detection), `"scope": "tree"` (lacks diff bounds and re-runs on non-Go diffs), and tighter `2000`–`3000` ms or heavy `1800000` ms budgets. | Designer decision from operator request (reversible by the owner). | 2026-12-11 |
| <a id="GAT-D2"></a>GAT-D2 | Implement [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py) in Python accepting optional `[base] [head]` arguments from `tillr-gate` (using `--no-renames -z` so deletions and renames are preserved) with `merge-base` / `<head>~1` fallback (failing closed if `git diff` fails), and exit `0` immediately without invoking `go list` when no `.go` file, package-owned asset, or global Go build input changed; rejected a shell script (cannot directly reuse [`scripts/go_packages.py`](../../scripts/go_packages.py)), `--diff-filter=ACMR` (drops deleted `.go` files), and unconditional `go list` on non-Go diffs. | Designer decision from operator request (reversible by the owner); reconciled with shipped fail-closed `default_base` on 2026-12-16. | 2026-12-11 |
| <a id="GAT-D3"></a>GAT-D3 | Compute affected packages as directly changed packages (including embedded assets and `testdata/` mapped via ancestor package-directory lookup) plus all in-module packages whose `Deps`, `TestImports`, or `XTestImports` reach a changed package via `go list -json` over `package_patterns` in [`scripts/go_packages.py`](../../scripts/go_packages.py), falling back to all local packages when global Go build inputs ([`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`, or the runner scripts) change; rejected direct-package-only testing (misses broken importers), `.go`-only path filtering (misses embedded/testdata edits), and raw `./...` (walks ignored files and nested modules). | Designer decision aligning with [`scripts/completion-check.py`](../../scripts/completion-check.py) and [`scripts/go_packages.py`](../../scripts/go_packages.py) (reversible by the owner). | 2026-12-11 |
| <a id="GAT-D4"></a>GAT-D4 | Execute affected package tests through [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py) with `go test -short -trimpath -timeout=<go_packages.SHORT_TEST_TIMEOUT>`, pin both the helper and [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) in [`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py), and wire [`scripts/test-go-affected-test.py`](../../scripts/test-go-affected-test.py) into [`Justfile`](../../Justfile)'s `lint-ci` recipe; rejected bare `go test` without `tmp-leak-gate.py` (violates `TMPDIR` hygiene), hardcoded `-timeout=10m` (breaks `internal/cli` on loaded hosts), and unpinned JSON check declarations. | Designer decision enforcing repository TMPDIR hygiene, hang-guard timeout, and call-site testing invariants (reversible by the owner). | 2026-12-11 |
| <a id="GAT-D5"></a>GAT-D5 | Graduate `GAT-D1`–`GAT-D4` by folding them into [`docs/reference/test-suite-speed.md`](../reference/test-suite-speed.md) (updating `covers:`, preserving explicit `#GAT-D1`–`#GAT-D4` anchors in `## Decision Ledger`, carrying forward the `UNMEASURED` pre-merge latency caveat, and linking [`docs/plans/roadmap.md`](../plans/roadmap.md)), and authorize the graduation run to delete both `docs/design/go-affected-test.md` and `docs/design/go-affected-test-plan.md` in the graduation commit; rejected minting a standalone `docs/reference/go-affected-test.md` (violates [`OQ-DT1`](../plans/README.md#oq-dt1) when [`test-suite-speed.md`](../reference/test-suite-speed.md) already owns fast-tier gate checks). | Designer decision (reversible by the owner). | 2026-12-17 |
