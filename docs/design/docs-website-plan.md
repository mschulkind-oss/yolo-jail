---
title: "The user guide becomes a website — runtime messages: build hand-off"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s1 (shared docs URL constant/helper and runtime message updates), then Task s2 (offline AST + config_ref.txt unit test gate and design-doc closeout)"
depends-on:
  - docs-website.md
tags: [plan, docs, website, userguide, runtime-messages]
summary: "Tree-grounded hand-off for DW-D3 in docs-website.md: shared base-URL constant and hash-route helper in internal/paths, updating the remaining userguide/ and page-specific runtime message sites, and adding an offline go/ast + config_ref.txt unit test gate."
---

# The user guide becomes a website — runtime messages: build hand-off

**Design stamped at:** `6ba7e4d827bcb7c2719ad4d1546f0553e97cc101`

**Written against:** `6ba7e4d827bcb7c2719ad4d1546f0553e97cc101`, 2026-12-08. Planning only; no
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
- **Bare site root on whole-guide pointers:**
  [`internal/cli/init.go:34`](../../internal/cli/init.go) and
  [`internal/storegc/scheduler.go:421`](../../internal/storegc/scheduler.go) already print
  `https://docs.yolo-jail.mschulkind.dev` (only wired to the shared constant in Task s1).

What remains unbuilt is [`DW-D3`](docs-website.md#DW-D3) (settling
[`OQ-DW3`](docs-website.md#OQ-DW3)): defining the single Go base-URL constant and hash-route page
helper, updating the remaining runtime message sites, and adding the offline structural test gate.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/paths/docsurl.go` | New file defining `const DocsBaseURL = "https://docs.yolo-jail.mschulkind.dev"` and `func DocsPageURL(relPath string) string` returning `DocsBaseURL + "/#/" + relPath`. | s1 |
| `internal/loopholes/retired.go` | Replace `userguide/guides/loopholes.md` (line 128) with `paths.DocsPageURL("guides/loopholes.md")`. | s1 |
| `internal/loopholes/retired_test.go` | Pin `paths.DocsPageURL("guides/loopholes.md")` in `RetiredUserLoopholeNotice()` (and assert no `userguide/` substring). | s1 |
| `internal/runtime/machineshares.go` | Replace `userguide/guides/macos.md` (line 353) with `paths.DocsPageURL("guides/macos.md")`. | s1 |
| `internal/runtime/machineshares_test.go` | Update line 247 from `"userguide/guides/macos.md"` to `paths.DocsPageURL("guides/macos.md")` (`"https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md"`). | s1 |
| `internal/cli/config_ref.txt` | Replace `userguide/guides/storage.md, "Storage & Persistence"` (line 1188) with `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md ("Storage & Persistence")`. | s1 |
| `internal/cli/check/sections_macos_platform.go` | Tighten lines 223 and 272 from `https://docs.yolo-jail.mschulkind.dev` to `paths.DocsPageURL("guides/macos.md")`. | s1 |
| `internal/reporoot/reporoot.go` | Tighten `const ReinstallSteps` (line 73) from `https://docs.yolo-jail.mschulkind.dev` to `paths.DocsBaseURL + "/#/getting-started.md"` (keeping `ReinstallSteps` a `const`). | s1 |
| `internal/cli/check/golden_test.go` | Update `noRuntimeGolden` (line 45) to match `https://docs.yolo-jail.mschulkind.dev/#/getting-started.md`. | s1 |
| `internal/cli/init.go` | Wire `const workspacePointerHead` (line 34) to `paths.DocsBaseURL` (stays bare site root and stays `const`). | s1 |
| `internal/storegc/scheduler.go` | Wire `RenderSystemdService` (line 421) to `paths.DocsBaseURL` (stays bare site root). | s1 |
| `internal/paths/docsurl_test.go` | New offline unit test gate (`go/parser` + `go/ast` over non-test `.go` under `cmd/` and `internal/`, plus `internal/cli/config_ref.txt`) enforcing page existence under `userguide/`, no path-shaped deep links, no second `#section` fragments, static-constant helper calls, and no bare `userguide/` runtime strings, plus synthetic self-tests for every failure mode. | s2 |
| `docs/design/docs-website.md` | Mark `DW-D3` built in the Decision Ledger and update `next:` frontmatter once Task s2 is green. | s2 |

## Reuse and engineering choices

- **Place `DocsBaseURL` and `DocsPageURL` in `internal/paths/docsurl.go`:** `internal/paths` is
  already imported by `internal/reporoot`, `internal/loopholes`, `internal/runtime`, `internal/cli`,
  and `internal/cli/check`, and `internal/storegc` currently has zero internal imports (so adding
  `internal/paths` introduces no cycle). `internal/paths` also already hosts the companion
  tree-wide doc-citation test (`internal/paths/doccitations_test.go`).
- **Keep `ReinstallSteps` and `workspacePointerHead` as `const`:** `internal/cli/check/nextsteps.go:44`
  declares `const repoRootFix = ... + reporoot.ReinstallSteps + ...`. Using
  `paths.DocsBaseURL + "/#/getting-started.md"` in `internal/reporoot/reporoot.go:73` and
  `paths.DocsBaseURL` in `internal/cli/init.go:34` keeps both constants compile-time `const` with
  zero ripple across `nextsteps.go`.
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

- **TCB commit trailer for Task s1:** `.github/CODEOWNERS` line 55 lists `/internal/loopholes/`
  as a TCB path. Because Task s1 modifies `internal/loopholes/retired.go` (a user-facing notice
  string only, with no boundary or enforcement change), the Task s1 commit must include a
  `TCB-Audit:` trailer stating that only the documentation URL in `RetiredUserLoopholeNotice`
  changed and naming the verification run (`go test -short ./internal/loopholes`).
- **Do not touch comments or `*_test.go` `userguide/` references:** Ten Go comment lines under
  `internal/` legitimately cite `userguide/...` for maintainers (e.g., `internal/config/sources.go:5`,
  `internal/setupcensus/census.go:8`), and test files under `internal/` read `userguide/` directly.
  Only runtime string literals and `internal/cli/config_ref.txt` are in scope.
- **Keep `userguide/` target paths exact:** All four target pages exist on `HEAD`:
  `userguide/guides/loopholes.md`, `userguide/guides/macos.md`, `userguide/guides/storage.md`, and
  `userguide/getting-started.md`. Do not append a second `#section` fragment after `#/<relpath>`.
- **External-file census before landing:** `internal/paths/docsurl_test.go` reads files outside
  `internal/paths` (`cmd/`, `internal/`, `userguide/`). Before landing the combined branch, rerun
  `python3 scripts/completion-census.py` and commit the updated `scripts/completion-readers.json`
  alongside the final gate (`just check-ci`).
- **Standard build gates:** caller-driven red test first; targeted `go test -short -timeout 120s`
  per task; `just format`; leave full-repo `just check-ci` and integration suite to landing.

## Tasks

### Task s1: Define `paths.DocsBaseURL` / `paths.DocsPageURL` and update runtime guide links

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/paths ./internal/loopholes ./internal/runtime ./internal/reporoot ./internal/storegc ./internal/cli ./internal/cli/check`
- **Criteria:**
  - **c1:** `internal/paths/docsurl.go` defines `const DocsBaseURL = "https://docs.yolo-jail.mschulkind.dev"` and `func DocsPageURL(relPath string) string` returning `DocsBaseURL + "/#/" + relPath`.
  - **c2:** All three remaining `userguide/` runtime sites print hash-route URLs: `internal/loopholes/retired.go:128` prints `paths.DocsPageURL("guides/loopholes.md")`, `internal/runtime/machineshares.go:353` prints `paths.DocsPageURL("guides/macos.md")`, and `internal/cli/config_ref.txt:1188` prints `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md ("Storage & Persistence")`.
  - **c3:** The three page-specific sites previously on the bare root are tightened to hash-route URLs: `internal/cli/check/sections_macos_platform.go:223` and `:272` use `paths.DocsPageURL("guides/macos.md")`, and `internal/reporoot/reporoot.go:73` (`const ReinstallSteps`) uses `paths.DocsBaseURL + "/#/getting-started.md"` while remaining a `const`.
  - **c4:** The two whole-guide sites (`internal/cli/init.go:34` and `internal/storegc/scheduler.go:421`) use `paths.DocsBaseURL` and continue printing the bare site root (`https://docs.yolo-jail.mschulkind.dev`).
  - **c5:** `internal/loopholes/retired_test.go`, `internal/runtime/machineshares_test.go`, and `internal/cli/check/golden_test.go` pin the new URLs; `rg -n 'userguide/' internal/ cmd/ --glob '!*_test.go'` matches only Go comments; and the verify command passes.

- **Settled, do not re-open:** [`DW-D3`](docs-website.md#DW-D3),
  [`docs-website.md` §2](docs-website.md#2-url-format-and-routing-contract), and
  [§3](docs-website.md#3-current-state-and-remaining-sites) — hash-route URLs
  (`#/<relpath>`) for specific pages, bare site root for the guide as a whole, section names in
  prose beside the URL (never a second `#section` fragment), and one shared Go base-URL definition.
- **Tests first:** Update `internal/runtime/machineshares_test.go:247` to assert
  `https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md`, add an assertion in
  `internal/loopholes/retired_test.go` that `RetiredUserLoopholeNotice()` contains
  `https://docs.yolo-jail.mschulkind.dev/#/guides/loopholes.md` and does not contain `userguide/`,
  and update `internal/cli/check/golden_test.go:45` to expect
  `https://docs.yolo-jail.mschulkind.dev/#/getting-started.md`. Confirm those tests fail red before
  editing the production files.
- **Change:** Create `internal/paths/docsurl.go` with `DocsBaseURL` and `DocsPageURL`. Update the
  seven production files listed in the Map (`retired.go`, `machineshares.go`, `config_ref.txt`,
  `sections_macos_platform.go`, `reporoot.go`, `init.go`, `scheduler.go`).
- **Gates:** red above, then
  `go test -short -timeout 120s ./internal/paths ./internal/loopholes ./internal/runtime ./internal/reporoot ./internal/storegc ./internal/cli ./internal/cli/check`,
  `rg -n 'userguide/' internal/ cmd/ --glob '!*_test.go'` (comments only), `just format`.
- **Fence:** `internal/paths/docsurl.go`, `internal/loopholes/retired.go`,
  `internal/loopholes/retired_test.go`, `internal/runtime/machineshares.go`,
  `internal/runtime/machineshares_test.go`, `internal/cli/config_ref.txt`,
  `internal/cli/check/sections_macos_platform.go`, `internal/cli/check/golden_test.go`,
  `internal/reporoot/reporoot.go`, `internal/cli/init.go`, and `internal/storegc/scheduler.go`
  only. **Commit:** `fix(docs): use published hash-route guide URLs in runtime messages` (include
  `TCB-Audit:` trailer for `internal/loopholes/retired.go`).

### Task s2: Add offline AST + `config_ref.txt` unit test gate and close out design doc

- **Seat:** build
- **After:** s1
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/paths -run 'TestRuntimeGuideURLs|TestDocsURL'`
- **Criteria:**
  - **c1:** `internal/paths/docsurl_test.go` parses every non-test `.go` file under `cmd/` and `internal/` with `go/parser` + `go/ast` (skipping `*_test.go` and comments) and scans `internal/cli/config_ref.txt`, making zero network calls and failing loudly (`t.Fatal`, never `t.Skip`) if `userguide/` cannot be located.
  - **c2:** Every `https://docs.yolo-jail.mschulkind.dev/#/<relpath>` literal (after stripping trailing prose punctuation `.`, `,`, `)`, `"`, `'`), every `paths.DocsPageURL(...)` call, and every `paths.DocsBaseURL + "<suffix>"` concatenation is verified: `<relpath>` must resolve to an existing regular file under `userguide/<relpath>`, non-constant arguments to `paths.DocsPageURL` fail, path-shaped deep links (`https://docs.yolo-jail.mschulkind.dev/<non-empty-not-starting-with-/#/>`) fail, and second `#section` fragments fail, while bare `https://docs.yolo-jail.mschulkind.dev` passes.
  - **c3:** Any non-test Go string literal or `internal/cli/config_ref.txt` line containing `userguide/` fails the test with `file:line`.
  - **c4:** Synthetic unit tests in `internal/paths/docsurl_test.go` prove the scanner catches each failure mode (missing page, path-shaped deep link, second `#section` fragment, non-constant `DocsPageURL` argument, bare `userguide/` in a Go string literal and in `config_ref.txt`) while accepting comments mentioning `userguide/`, bare site root, and valid hash-route URLs with trailing punctuation.
  - **c5:** `docs/design/docs-website.md` marks `DW-D3` as built in the Decision Ledger and updates `next:` frontmatter; the verify command passes under `go test -short`.

- **Settled, do not re-open:** [`docs-website.md` §4](docs-website.md#4-structural-enforcement-the-test-gate)
  and [`DW-D3`](docs-website.md#DW-D3) (Tier 1 structural gate: offline, `go/ast` +
  `config_ref.txt`, `t.Fatal` on missing repo root, constant-only helper arguments).
- **Tests first:** Write the scanner and synthetic failure-mode tests in
  `internal/paths/docsurl_test.go` first; verify every negative fixture fails for the exact
  expected reason before running against the live repository tree.
- **Change:** Add `internal/paths/docsurl_test.go` implementing the tree-wide gate and its
  synthetic self-tests. Update the `DW-D3` row's `Built` column and `next:` frontmatter in
  `docs/design/docs-website.md`.
- **Gates:** `go test -short -timeout 120s ./internal/paths -run 'TestRuntimeGuideURLs|TestDocsURL'`,
  `scripts/vantage-check.sh docs/design/docs-website.md`, `just format`. (Before landing, rerun
  `python3 scripts/completion-census.py` and commit `scripts/completion-readers.json` since
  `docsurl_test.go` reads outside `internal/paths`.)
- **Fence:** `internal/paths/docsurl_test.go` and `docs/design/docs-website.md` only (plus
  `scripts/completion-readers.json` if regenerated at landing). **Commit:**
  `test(paths): enforce published hash-route guide URLs in runtime strings`.
