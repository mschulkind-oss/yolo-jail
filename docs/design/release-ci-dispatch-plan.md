---
title: "Plan: release CI via SHA-scoped workflow_dispatch"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1-t4 in order: ci.yml SHA-scoped workflow_dispatch, release-gate dual-event matching and at-most-once dispatch, release-request/preflight wiring and contract tests, and reference docs"
depends-on:
  - release-ci-dispatch.md
tags: [plan, release, ci, gates, github-actions]
summary: "Build plan for SHA-scoped workflow_dispatch CI proof across .github/workflows/ci.yml, .github/workflows/release-request.yml, tools/release-wiring/preflight.sh, and tools/release-gate/."
---

# Plan: release CI via SHA-scoped `workflow_dispatch`

**Status:** 2026-12-08. Ready for build; written against `d4170e8d1`.
**Design:** [`release-ci-dispatch.md`](release-ci-dispatch.md).

**Precedence:** The design wins on behavior. The tree wins on fact; cosmetic drift only. Stop and report if a call site or test contract disagrees with the tree.

## Map

| Path | Change |
| :--- | :--- |
| `.github/workflows/ci.yml` | Add `workflow_dispatch` with required `sha` input; set SHA-scoped `run-name` (`CI release <inputs.sha>`) and `concurrency` (`CI-release-${{ inputs.sha }}`, `cancel-in-progress: false` for `workflow_dispatch`; `${{ github.workflow }}-${{ github.ref }}`, `cancel-in-progress: true` for `push`/`pull_request`); validate `inputs.sha` form + `origin/main` ancestry and check out `inputs.sha` in every checkout job; widen `check-macos`'s `if:` to include `workflow_dispatch`; handle single-commit `tcb-audit` range on `workflow_dispatch`. |
| `.github/workflows/release-request.yml` | Grant `actions: write` (keeping `contents: read`) and set `RELEASE_DISPATCH_CI: "1"` on the trusted-main `eligibility` job; keep `prepare-target` strictly read-only. |
| `tools/release-wiring/preflight.sh` | Forward `--dispatch-on-missing` to `go run ./tools/release-gate` when `RELEASE_DISPATCH_CI=1` (default off). |
| `tools/release-gate/main.go` | Add `--dispatch-on-missing` bool flag (default `false`) and pass it to `gate`. |
| `tools/release-gate/gate.go` | List both `push` (`head_sha=<sha>`) and `workflow_dispatch` (`display_title == "CI release " + sha`, `head_branch == "main"`) runs for `ci.yml`; accept either green run with unchanged `requireJobs` and identity re-check; report actual `proof.Event`; implement at-most-once `ci.yml` dispatch (`POST /repos/<repo>/actions/workflows/ci.yml/dispatches`), 5m appearance wait (`dispatchAppearMax`), and updated refusal messages naming `gh workflow run ci.yml --repo <repo> --ref main -f sha=<sha>`. |
| `tools/release-gate/gate_test.go` | Add unit tests covering green `workflow_dispatch` acceptance, `workflow_dispatch` superseding a cancelled `push`, at-most-once dispatch on missing/cancelled `push`, no dispatch when `--dispatch-on-missing=false`, no auto-retry on `push` `failure` or `workflow_dispatch` `failure`/`cancelled`, wrong title/branch/repo rejection, dispatch HTTP error, and appearance timeout. |
| `tools/release-wiring/releasewiring_test.go` | Update `release-request.yml` `eligibility` permission assertion to require `contents: read` + `actions: write` (and still forbid `contents: write` / `id-token: write`, and forbid any write on `prepare-target`); add workflow contract tests pinning `ci.yml`'s `workflow_dispatch` `sha` input, `run-name` prefix matching `tools/release-gate/gate.go`, concurrency split, `check-macos` `workflow_dispatch` eligibility, and `preflight.sh` forwarding `--dispatch-on-missing` iff `RELEASE_DISPATCH_CI=1`. |
| `tools/release-gate/README.md` | Document `workflow_dispatch` acceptance and `--dispatch-on-missing`. |
| `docs/reference/release-process.md` | Update the CI gate paragraph to describe SHA-scoped `workflow_dispatch` CI proof and `gh workflow run ci.yml` refusal guidance (replacing the superseded `gh run rerun <id>` note). |

## Reuse

- `tools/release-gate/darwinfloor.go` already implements the exact `workflow_dispatch` POST pattern (`dispatchRun`), `before` run-ID snapshot (`ownDispatch`), `floorRunAppearMax = 5 * time.Minute`, and `run-name` prefix matching (`floorRunTitlePrefix`). Reuse the same structure (or share the POST helper) in `tools/release-gate/gate.go`.
- `.github/workflows/darwin-floor-cache.yml` already has the exact pre-checkout `^[0-9a-f]{40}$` check (passing `SHA` through `env:`) and post-checkout `git merge-base --is-ancestor "$SHA" refs/remotes/origin/main` guard.
- `tools/release-wiring/darwinfloor_test.go` (lines 244–275) shows how to pin a workflow's `run-name` prefix against a Go constant in `tools/release-gate/` and verify `workflow_dispatch` input shape.

## Traps

- **GitHub Actions `head_sha` on `workflow_dispatch` is `main`'s tip, NOT `inputs.sha`.** Filtering `workflow_dispatch` runs by `head_sha == sha` breaks the exact case this feature solves (when `main` has advanced past `RELEASE_SHA`). Match `workflow_dispatch` runs by `event == "workflow_dispatch"`, `head_branch == "main"`, `display_title == "CI release " + sha`, `workflow_id == wf.ID`, `runWorkflowPath(path)`, and repo/head_repo equality.
- **Every job in `ci.yml` must conclude `success` on both `push` and `workflow_dispatch`.** `gate.go`'s `requireJobs` rejects any job whose `Conclusion != "success"` (including `"skipped"`). Do NOT add a `workflow_dispatch`-only validation job, and DO add `github.event_name == 'workflow_dispatch' ||` to `check-macos`'s `if:`.
- **`tcb-audit` on `workflow_dispatch`:** `github.event.before` is empty. Pass `TARGET_SHA^` (when a parent exists) and `TARGET_SHA` to `scripts/check-tcb-audit.py` so `tcb-audit` checks the dispatched commit and does not fail on an empty `--base`.
- **`secrets-scan` (`trufflesecurity/trufflehog`) on `workflow_dispatch`:** Verify before editing whether the pinned `trufflesecurity/trufflehog` action handles `workflow_dispatch` without explicit `base`/`head` or requires `base: ${{ inputs.sha }}~1` / `head: ${{ inputs.sha }}` when `github.event_name == 'workflow_dispatch'`.
- **`actions/checkout` on `pull_request`:** Use `ref: ${{ github.event_name == 'workflow_dispatch' && inputs.sha || '' }}` (empty string, NOT `github.sha`) so `pull_request` runs continue checking out the PR merge ref.
- **`TestRequestJobTimeoutExceedsItsWaits`:** Keep `preflight.sh`'s `--timeout 60m` so the `create-tag-and-dispatch` 360m budget check stays green.
- **No `ci.yml` dispatch from `release.yml`, `publish.yml`, or `request.sh`:** Only `release-request.yml`'s `eligibility` sets `RELEASE_DISPATCH_CI=1`.

## Tasks

### Task t1: Add SHA-scoped `workflow_dispatch` to `.github/workflows/ci.yml`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `.github/workflows/ci.yml`
- **Verify:** `go test -short -timeout 120s ./tools/release-gate ./tools/release-wiring`
- **Criteria:**
  - **c1:** `.github/workflows/ci.yml` defines `workflow_dispatch` with required string input `sha`, sets `run-name` to `CI release <inputs.sha>` on `workflow_dispatch` (and a non-empty single-line title on `push`/`pull_request`), and sets `concurrency.group` to `CI-release-${{ inputs.sha }}` with `cancel-in-progress: false` on `workflow_dispatch` while keeping `${{ github.workflow }}-${{ github.ref }}` with `cancel-in-progress: true` on `push` and `pull_request` (`RCI-D1`, `RCI-D2`, `RCI-D3`).
  - **c2:** Every checkout job (`tcb-audit`, `vulncheck`, `secrets-scan`, `check-go`, `check-macos`, `build-image`, `integration`) validates `inputs.sha` against `^[0-9a-f]{40}$` via `env:`, checks out `ref: ${{ github.event_name == 'workflow_dispatch' && inputs.sha || '' }}` with `fetch-depth: 0`, and verifies `git merge-base --is-ancestor "$SHA" refs/remotes/origin/main` before running repository code.
  - **c3:** `check-macos`'s `if:` includes `github.event_name == 'workflow_dispatch'`, `tcb-audit` checks the single dispatched commit (`TARGET_SHA^..TARGET_SHA`, exiting 0 on a root commit) on `workflow_dispatch`, and `secrets-scan` (`trufflesecurity/trufflehog`) is verified for `workflow_dispatch` against `inputs.sha`.
- **Commit:** `ci: add SHA-scoped workflow_dispatch trigger to ci.yml`

### Task t2: Add dual-event CI matching and at-most-once dispatch in `tools/release-gate`

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `tools/release-gate/main.go`, `tools/release-gate/gate.go`, `tools/release-gate/gate_test.go`
- **Verify:** `go test -count=1 -timeout 120s ./tools/release-gate`
- **Criteria:**
  - **c1:** `main.go` adds `--dispatch-on-missing` (default `false`) and forwards it to `gate`.
  - **c2:** `gate.go` lists both `push` (`head_sha=<sha>`) and `workflow_dispatch` (`display_title == "CI release " + sha`, `head_branch == "main"`) runs for `ci.yml`, accepts either green run after unchanged `requireJobs` and identity re-check, and reports the actual `Event` (`"push"` or `"workflow_dispatch"`) in `proof` (`RCI-D3`, `RCI-D4`).
  - **c3:** With `--dispatch-on-missing=true`, `gate.go` dispatches `ci.yml` at most once (`POST /repos/<repo>/actions/workflows/ci.yml/dispatches`, `{"ref":"main","inputs":{"sha":"<sha>"}}`) when no eligible run exists or the newest `push` run concluded `cancelled`, waits up to `dispatchAppearMax` (5m) for a new run ID not in `before`, and never auto-retries a `push` `failure` or a `workflow_dispatch` `failure`/`cancelled`.
  - **c4:** `gate_test.go` covers every row of the design's [§3.2](release-ci-dispatch.md#32-pure-decision-rules-per-poll-cycle) state table, wrong title/branch/repo rejection, dispatch HTTP errors, and appearance timeout.
- **Commit:** `feat(release-gate): accept and dispatch SHA-scoped workflow_dispatch CI runs`

### Task t3: Wire `release-request.yml`, `preflight.sh`, and workflow contract tests

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `.github/workflows/release-request.yml`, `tools/release-wiring/preflight.sh`, `tools/release-wiring/releasewiring_test.go`
- **Verify:** `go test -count=1 -timeout 120s ./tools/release-wiring ./tools/release-gate`
- **Criteria:**
  - **c1:** `release-request.yml`'s `eligibility` job has `contents: read` and `actions: write` with `RELEASE_DISPATCH_CI: "1"`, while `prepare-target` remains strictly read-only (`RCI-D5`).
  - **c2:** `tools/release-wiring/preflight.sh` forwards `--dispatch-on-missing` to `go run ./tools/release-gate` iff `RELEASE_DISPATCH_CI=1`, leaving `release.yml`, `publish.yml`, and `request.sh` read-only against CI.
  - **c3:** `tools/release-wiring/releasewiring_test.go` pins `eligibility`'s permissions (`contents: read`, `actions: write`, no `contents: write` or `id-token: write`), `prepare-target`'s zero write permissions, `ci.yml`'s `workflow_dispatch` `sha` input, `run-name` prefix matching `tools/release-gate/gate.go`, concurrency split, `check-macos` `workflow_dispatch` eligibility, and `preflight.sh` flag forwarding.
- **Commit:** `feat(release-wiring): dispatch exact-SHA CI from release-request eligibility`

### Task t4: Update release reference docs and run full CI gate

- **Seat:** docs
- **After:** t3
- **Waits on questions:** none
- **Scope:** `tools/release-gate/README.md`, `docs/reference/release-process.md`
- **Verify:** `uvx vantage-check docs/reference/release-process.md && just check-ci`
- **Criteria:**
  - **c1:** `tools/release-gate/README.md` documents `workflow_dispatch` acceptance and `--dispatch-on-missing`.
  - **c2:** `docs/reference/release-process.md` reflects SHA-scoped `workflow_dispatch` CI proof and `gh workflow run ci.yml` refusal guidance (replacing the superseded `gh run rerun <id>` note).
  - **c3:** `uvx vantage-check docs/reference/release-process.md` and `just check-ci` pass cleanly.
- **Commit:** `docs(release): document SHA-scoped workflow_dispatch CI proof`
