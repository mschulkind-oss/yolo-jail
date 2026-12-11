---
title: "Support --local on every config-writing yolo request form: build hand-off"
date: 2026-12-11
tags: [plan, cli, config, request, local, toml]
summary: "Tree-grounded build hand-off to honor --local via config.EditTargetLocal on every config-writing yolo request form, refuse --local and --ask on github working-set, update requestUsage and docs/reference/config/editing.md, and pin the behavior with unit tests in internal/cli (RL-D1–RL-D3)."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 in internal/cli and docs/reference/config/editing.md"
depends-on:
  - request-local-target.md
---

# Support `--local` on every config-writing `yolo request` form: build hand-off

**Written against:** `881dc24e99205395c552957c0d8e7f8284579e83`, 2026-12-11. Planning only; no
runtime changed by this document. **Design:**
[`request-local-target.md`](request-local-target.md) (`RL-D1`–`RL-D3` settled as designer
decisions, reversible by the owner). Precedence: the design wins on behavior; the tree wins on
cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an
overtaken plan.

## Map

| Path | Change |
| :--- | :--- |
| `internal/cli/request.go` | Refuse `--local` and `--ask` with exit `2` before dispatching `github working-set` (`~request.go:95-97`, `RL-D2`); remove the `if local` refusal (`~request.go:125-128`, `RL-D1`) while keeping `if ask` (`~request.go:129-132`, `RL-D2`); pass `local` to `requestLoopholeKind` (`~request.go:134, 321`) and `requestAppendValues` (`~request.go:352, 381`); select `EditTargetLocal` when `local` is set in `requestRunIn` (`~request.go:181-182`), `requestLoopholeKind` (`~request.go:354-355`), and `requestAppendValues` (`~request.go:387`); add `[--local]` to all config-writing forms in `requestUsage` (`~request.go:27-53`, `RL-D3`). |
| `internal/cli/requestrepos.go` | In `requestReposNamed`, narrow `if local \|\| ask` (`~requestrepos.go:189-192`) to `if ask` (`RL-D2`) and select `EditTargetLocal` when `local` is set before calling `requestWriteEdit` (`~requestrepos.go:202-203`, `RL-D1`). |
| `internal/cli/request_test.go` | Remove the obsolete `github create_pr --local` refusal row from `TestRequestGitHubCellRefusals` (`~request_test.go:306`); add unit tests covering `git push <branch> --local`, `git new_branches --local`, `git push <branch> --local --dry-run` (previews hunk without creating `yolo-jail.local.toml`), `github create_pr --local`, and loophole-pack plain/valued `--local` writes (`journal read --local`, `host-processes view postgres --local`). |
| `internal/cli/requestrepos_test.go` | Add unit test coverage for `yolo request repos.<alias>.github <capability> [resource] --local` writing to `yolo-jail.local.toml` (leaving `yolo-jail.toml` untouched) and keeping `--ask` refused with exit `2` on non-cell named-repo capabilities. |
| `internal/cli/githubworkingset_test.go` | Add unit test cases verifying `yolo request github working-set 70 --local` and `yolo request github working-set 70 --ask` exit `2`, send no broker call, write no config file, and print a next-step refusal naming the command without `--local` or `--ask`. |
| `docs/reference/config/editing.md` | Update the `yolo request` rows in `## The commands` (`~editing.md:52-53`) so `[--local]` is documented uniformly on config-writing forms (`RL-D3`). |

## Reuse and engineering choices

- **Target-selection helper:** Mirror the existing 4-line pattern already used in
  `requestReposDeclare` (`internal/cli/requestrepos.go:110-113`), `requestGitLine`
  (`internal/cli/requestrepos.go:259-262`), and `requestCell` (`internal/cli/githubcells.go:129-132`),
  or extract a tiny package-private helper `requestEditTarget(local bool) config.EditTargetChoice`
  (cheap and yours).
- **Existing test fixtures:** Reuse `newNamedVerbFixture` (`internal/cli/allow_test.go:25`),
  `newLoopholeGrantVerbFixture`, `assertPublicPostWriteCheck`, `captureStd`, `readFile`, and
  `filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName)` — matching
  `TestRequestReposDeclaresANamedRepository` (`internal/cli/requestrepos_test.go:32-45`).
- **Keep `requestWorkingSet` clean:** Check `if local || ask` in `requestRunIn` right inside the
  `positionals[0] == "github" && positionals[1] == "working-set"` branch (`~request.go:95-97`)
  before calling `requestWorkingSet`, so `requestWorkingSet` stays focused on item parsing and
  broker forwarding.

## Traps and gates

- **Rewrite the obsolete refusal test:** `TestRequestGitHubCellRefusals`
  (`internal/cli/request_test.go:306`) explicitly asserts that `yolo request github create_pr --local`
  exits `2` with `"--local applies to"`. Remove that obsolete row and assert the new `--local` write
  behavior instead; do not preserve the old refusal.
- **Keep `--ask` refused on non-cells:** Both `requestRunIn` (`~request.go:129-132`) and
  `requestReposNamed` (`~requestrepos.go:189-192`) must still refuse `--ask` with exit `2` and name
  a cell example (`RL-D2`).
- **Do not create `yolo-jail.local.toml` on `--dry-run`:** `configedit.ResolveTarget` already
  handles non-creation on dry run; pin `os.Stat(local)` returning `os.ErrNotExist` after
  `yolo request git push main --local --dry-run`.
- **Keep `requestAppendValues` using the same target across all calls:** `requestAppendValues`
  (`internal/cli/request.go:381-432`) calls `configedit.ResolveTarget` in three places (`:389`,
  `:406`, `:415`); all three must pass the `local`-aware `config.EditTargetChoice`.
- **Gates:** Run `go test -short -timeout 120s ./internal/cli`,
  `uvx vantage-check docs/reference/config/editing.md`, and `just format`; leave whole-tree
  `just check-ci` to the landing gate.

## Tasks

### Task t1: Support `--local` on every config-writing `yolo request` form and refuse `--local`/`--ask` on `working-set`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/cli/request.go`, `internal/cli/requestrepos.go`, `internal/cli/request_test.go`, `internal/cli/requestrepos_test.go`, `internal/cli/githubworkingset_test.go`, `docs/reference/config/editing.md`
- **Verify:** `go test -short -timeout 120s ./internal/cli && uvx vantage-check docs/reference/config/editing.md`
- **Criteria:**
  - **c1:** `yolo request git push <branch> --local` and `yolo request git new_branches --local`
    write `[requests.git]` into `yolo-jail.local.toml` (leaving `yolo-jail.toml` untouched), and
    `yolo request git push main --local --dry-run` exits `0`, previews the `yolo-jail.local.toml`
    hunk, and does not create `yolo-jail.local.toml`.
  - **c2:** Grant-declaring loophole packs (both plain kinds such as `yolo request journal read --local`
    and valued kinds such as `yolo request host-processes view postgres --local`) and named-repository
    non-cell broker capabilities (`yolo request repos.<alias>.github runs deploy.yml --local`,
    `yolo request repos.<alias>.github create_pr --local`) write to `yolo-jail.local.toml` without
    modifying `yolo-jail.toml`.
  - **c3:** `--ask` remains refused with exit `2` on every non-cell form (unqualified capabilities,
    loophole packs, `repos`, `repos.<alias>` git lines, and `repos.<alias>.github` non-cell
    capabilities).
  - **c4:** `yolo request github working-set <item>` with `--local` or `--ask` exits `2` before
    calling `requestWorkingSet`, writes no config file, states that `working-set` writes no config
    file, and names the command without `--local` or `--ask`.
  - **c5:** `requestUsage` in `internal/cli/request.go` and the `yolo request` rows in
    `docs/reference/config/editing.md` document `[--local]` on all config-writing forms, and
    `uvx vantage-check docs/reference/config/editing.md` passes.
  - **c6:** Unit tests in `internal/cli/request_test.go`, `internal/cli/requestrepos_test.go`, and
    `internal/cli/githubworkingset_test.go` cover all of **c1**–**c4**, the obsolete `--local`
    refusal case at `internal/cli/request_test.go:306` is replaced, and
    `go test -short -timeout 120s ./internal/cli` passes.
- **Settled, do not re-open:** `RL-D1`, `RL-D2`, `RL-D3`.
- **Preconditions:** Stop and report if a named symbol is missing, a target file is dirty with
  unrelated work, the red-first test does not fail as predicted, or a check fails outside this scope.
- **Tests first:** Add unit tests in `internal/cli/request_test.go` for
  `yolo request git push main --local`, `yolo request git new_branches --local`,
  `yolo request git push main --local --dry-run`, `yolo request journal read --local`, and
  `yolo request host-processes view postgres --local`; in `internal/cli/requestrepos_test.go` for
  `yolo request repos.infra.github runs deploy.yml --local`; and in
  `internal/cli/githubworkingset_test.go` for `yolo request github working-set 70 --local` and
  `--ask`. Confirm they fail red with `go test -short -timeout 120s -run 'TestRequest' ./internal/cli`.
- **Change:** Update `internal/cli/request.go` (`requestUsage`, `requestRunIn`,
  `requestLoopholeKind`, `requestAppendValues`), `internal/cli/requestrepos.go` (`requestReposNamed`),
  `internal/cli/request_test.go` (remove obsolete line 306 refusal case), and
  `docs/reference/config/editing.md` (`## The commands`).
- **Fence:** Do not modify `internal/config/`, `internal/configedit/`, `internal/cli/allow.go`,
  `internal/cli/githubcells.go`, or `.gitignore`.
- **Commit:** `feat(cli): support --local on all config-writing yolo request forms`

## Ships with

- **Unit tests:** `internal/cli/request_test.go` (unqualified git/github `--local`, `--dry-run`
  non-creation, plain and valued loophole-pack `--local`), `internal/cli/requestrepos_test.go`
  (named-repo non-cell `--local` and `--ask` refusal), `internal/cli/githubworkingset_test.go`
  (`working-set` `--local` and `--ask` refusals).
- **Test rewrite:** `TestRequestGitHubCellRefusals` (`internal/cli/request_test.go:306`) — remove
  the obsolete `github create_pr --local` refusal row rather than keeping the old behavior.
- **CLI help and reference doc:** `requestUsage` (`internal/cli/request.go:27-53`) and
  `docs/reference/config/editing.md` (`## The commands`, `~editing.md:52-53`).

## Don't

- Don't change config layering, `yolo-jail.local.toml` merge semantics, or approval-gate behavior.
- Don't alter `yolo allow` or `yolo config set|add|unset`.
- Don't skip post-write `yolo check`, ceiling/skip reporting, `jailhistory`, or `requestApprovalLine`
  when `--local` is passed (`RL-D3`).
