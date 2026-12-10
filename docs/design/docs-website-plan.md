---
title: "The user guide becomes a website — runtime messages: build hand-off"
date: 2026-12-10
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s1 (offline AST + config_ref.txt unit test gate, completion-readers census update, and docs-website.md verification/BUILT closeout)"
depends-on:
  - docs-website.md
tags: [plan, docs, website, userguide, runtime-messages]
summary: "Tree-grounded hand-off for the remaining half of DW-D3 in docs-website.md: adding the offline go/ast + config_ref.txt unit test gate in internal/paths/docsurl_test.go, updating scripts/completion-readers.json, and advancing docs/design/docs-website.md to BUILT."
---

# The user guide becomes a website — runtime messages: build hand-off

**Design stamped at:** `6ba7e4d827bcb7c2719ad4d1546f0553e97cc101`

**Written against:** `8cf41bb4a4faf06b27b873872c8e036bcd20901b`, 2026-12-10. Planning only; no
runtime changed by this document. **Design:**
[`docs-website.md`](docs-website.md). Precedence: the design wins on behavior; the tree wins on
cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an
overtaken plan. Stop and report without committing if a named seam disappears, a proposed red test
is not red for the stated reason, someone else's file is dirty, a fix crosses a task's fence, or an
out-of-scope gate fails.

## Already built (do not redo)

- **The built site, static-assets Worker, Cloudflare Workers Builds deploy, and closed-tree gate**
  ([`OQ-DW1`](../reference/docs-website.md#oq-dw1),
  [`OQ-DW2`](../reference/docs-website.md#oq-dw2),
  [`DW-D1`](../reference/docs-website.md#dw-d1),
  [`DW-D2`](../reference/docs-website.md#dw-d2)): graduated 2026-10-01 to
  [`../reference/docs-website.md`](../reference/docs-website.md).
- **Shared Go URL helper and all runtime message updates** (landed in `4e4f1564e`, verified at
  `8cf41bb4a`):
  - [`internal/paths/docsurl.go`](../../internal/paths/docsurl.go) defines
    `const DocsBaseURL = "https://docs.yolo-jail.mschulkind.dev"` and
    `func DocsPageURL(relPath string) string`.
  - All three former `userguide/` runtime sites print hash-route URLs:
    [`internal/loopholes/retired.go:128`](../../internal/loopholes/retired.go),
    [`internal/runtime/machineshares.go:355`](../../internal/runtime/machineshares.go), and
    [`internal/cli/config_ref.txt:1188`](../../internal/cli/config_ref.txt).
  - All three page-specific sites previously on the bare root are tightened to hash-route URLs:
    [`internal/cli/check/sections_macos_platform.go:224`](../../internal/cli/check/sections_macos_platform.go)
    and `:273`, and [`internal/reporoot/reporoot.go:73`](../../internal/reporoot/reporoot.go)
    (`const ReinstallSteps` using `paths.DocsBaseURL + "/#/getting-started.md"`).
  - Both whole-guide sites use `paths.DocsBaseURL` on the bare site root:
    [`internal/cli/init.go:34`](../../internal/cli/init.go) and
    [`internal/storegc/scheduler.go:430`](../../internal/storegc/scheduler.go).
  - Existing pinning tests are updated:
    [`internal/loopholes/retired_test.go:106`](../../internal/loopholes/retired_test.go),
    [`internal/runtime/machineshares_test.go:247`](../../internal/runtime/machineshares_test.go),
    and [`internal/cli/check/golden_test.go:45`](../../internal/cli/check/golden_test.go).
  - `rg -n 'userguide/' internal/ cmd/ --glob '!*_test.go'` matches only 9 Go comment lines (zero
    runtime string literals and zero matches in `config_ref.txt`).

What remains unbuilt is the Tier 1 structural test gate of [`DW-D3`](docs-website.md#DW-D3)
([`docs-website.md` §4](docs-website.md#4-structural-enforcement-the-test-gate)) and closing out
[`docs/design/docs-website.md`](docs-website.md) to `stage: BUILT`.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/paths/docsurl_test.go` | New offline unit test gate (`go/parser` + `go/ast` over non-test `.go` under `cmd/` and `internal/`, plus `internal/cli/config_ref.txt`) enforcing page existence under `userguide/`, no path-shaped deep links, no second `#section` fragments, static-constant helper calls, `paths.DocsBaseURL + "<suffix>"` concatenations, and no bare `userguide/` runtime strings, plus synthetic self-tests for every failure mode. | s1 |
| `scripts/completion-readers.json` | Updated via `python3 scripts/completion-census.py` because `internal/paths/docsurl_test.go` reads files outside `internal/paths` (`cmd/`, `internal/`, `userguide/`). | s1 |
| `docs/design/docs-website.md` | Verify against `HEAD`, update `Status:` and [§3](docs-website.md#3-current-state-and-remaining-sites), mark `DW-D3` built in the Decision Ledger, update `next:`, and advance frontmatter `stage:` to `BUILT`. | s1 |

## Reuse and engineering choices

- **Host the test gate in `internal/paths/docsurl_test.go`:** `internal/paths` defines
  `DocsBaseURL` and `DocsPageURL` and already hosts the companion tree-wide doc-citation test
  (`internal/paths/doccitations_test.go`).
- **AST gate coverage of all three spelling forms:** In `internal/paths/docsurl_test.go`, inspect:
  1. raw string literals containing `https://docs.yolo-jail.mschulkind.dev` (in Go AST and in
     `internal/cli/config_ref.txt`);
  2. `paths.DocsPageURL(...)` call expressions (requiring a constant string argument so dynamic
     paths fail loudly);
  3. constant binary concatenations of `paths.DocsBaseURL + "<suffix>"` (such as
     `reporoot.ReinstallSteps`), so `const` page links are verified identically to `DocsPageURL`
     calls.
  Skip `internal/paths/docsurl.go` itself when checking `DocsBaseURL + "/#/"` so the helper's own
  definition does not trigger a false positive.
- **Do not reuse `repoRootForTest` from `doccitations_test.go`:** `repoRootForTest`
  (`internal/paths/doccitations_test.go:270`) calls `t.Skip` when `go.mod` is not found. Per
  [`docs-website.md` §4](docs-website.md#4-structural-enforcement-the-test-gate), the new test must
  locate `userguide/` and fail loudly with `t.Fatal` if it cannot.

## Traps and gates common to every implementation task

- **Do not touch comments or `*_test.go` `userguide/` references:** Nine Go comment lines under
  `internal/` legitimately cite `userguide/...` for maintainers (e.g., `internal/config/sources.go:5`,
  `internal/setupcensus/census.go:8`), and test files under `internal/` read `userguide/` directly.
  Only non-test runtime string literals and `internal/cli/config_ref.txt` are in scope.
- **Keep `userguide/` target paths exact:** All four target pages exist on `HEAD`:
  `userguide/guides/loopholes.md`, `userguide/guides/macos.md`, `userguide/guides/storage.md`, and
  `userguide/getting-started.md`. Do not append a second `#section` fragment after `#/<relpath>`.
- **External-file census:** `internal/paths/docsurl_test.go` reads files outside `internal/paths`
  (`cmd/`, `internal/`, `userguide/`). Rerun `python3 scripts/completion-census.py` and commit the
  updated `scripts/completion-readers.json` in the same change.
- **Standard build gates:** synthetic failure-mode tests first; targeted
  `go test -short -timeout 120s ./internal/paths`; `scripts/vantage-check.sh docs/design/docs-website.md`;
  `just format`; leave full-repo `just check-ci` and integration suite to landing.

## Tasks

### Task s1: Add offline AST + `config_ref.txt` unit test gate and advance design doc to `BUILT`

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/paths -run 'TestRuntimeGuideURLs|TestDocsURL' && scripts/vantage-check.sh docs/design/docs-website.md`
- **Criteria:**
  - **c1:** `internal/paths/docsurl_test.go` parses every non-test `.go` file under `cmd/` and `internal/` with `go/parser` + `go/ast` (skipping `*_test.go` and comments) and scans `internal/cli/config_ref.txt`, making zero network calls and failing loudly (`t.Fatal`, never `t.Skip`) if `userguide/` cannot be located.
  - **c2:** Every `https://docs.yolo-jail.mschulkind.dev/#/<relpath>` literal (after stripping trailing prose punctuation `.`, `,`, `)`, `"`, `'`), every `paths.DocsPageURL(...)` call, and every `paths.DocsBaseURL + "<suffix>"` concatenation is verified: `<relpath>` must resolve to an existing regular file under `userguide/<relpath>`, non-constant arguments to `paths.DocsPageURL` fail, path-shaped deep links (`https://docs.yolo-jail.mschulkind.dev/<non-empty-not-starting-with-/#/>`) fail, and second `#section` fragments fail, while bare `https://docs.yolo-jail.mschulkind.dev` passes.
  - **c3:** Any non-test Go string literal or `internal/cli/config_ref.txt` line containing `userguide/` fails the test with `file:line`.
  - **c4:** Synthetic unit tests in `internal/paths/docsurl_test.go` prove the scanner catches each failure mode (missing page, path-shaped deep link, second `#section` fragment, non-constant `DocsPageURL` argument, bare `userguide/` in a Go string literal and in `config_ref.txt`) while accepting comments mentioning `userguide/`, bare site root, and valid hash-route URLs with trailing punctuation.
  - **c5:** `python3 scripts/completion-census.py` is rerun and `scripts/completion-readers.json` is updated for the new cross-package reader test in `internal/paths`.
  - **c6:** `docs/design/docs-website.md` is verified against `HEAD` (updating `Status:`, [§3](docs-website.md#3-current-state-and-remaining-sites), marking `DW-D3` built in the Decision Ledger, and updating `next:`) and its frontmatter `stage:` is advanced to `BUILT`; the verify command passes.

- **Settled, do not re-open:** [`docs-website.md` §4](docs-website.md#4-structural-enforcement-the-test-gate)
  and [`DW-D3`](docs-website.md#DW-D3) (Tier 1 structural gate: offline, `go/ast` +
  `config_ref.txt`, `t.Fatal` on missing repo root, constant-only helper arguments).
- **Tests first:** Write the scanner and synthetic failure-mode tests in
  `internal/paths/docsurl_test.go` first; verify every negative fixture fails for the exact
  expected reason before running against the live repository tree.
- **Change:** Add `internal/paths/docsurl_test.go` implementing the tree-wide gate and its
  synthetic self-tests. Run `python3 scripts/completion-census.py` to update
  `scripts/completion-readers.json`. Update `docs/design/docs-website.md` (`Status:`, [§3](docs-website.md#3-current-state-and-remaining-sites),
  `DW-D3` `Built` column, `next:`, and `stage: BUILT`).
- **Gates:** `go test -short -timeout 120s ./internal/paths -run 'TestRuntimeGuideURLs|TestDocsURL'`,
  `scripts/vantage-check.sh docs/design/docs-website.md`, `just format`.
- **Fence:** `internal/paths/docsurl_test.go`, `scripts/completion-readers.json`, and
  `docs/design/docs-website.md` only. **Commit:**
  `test(paths): enforce published hash-route guide URLs and mark docs-website BUILT`.
