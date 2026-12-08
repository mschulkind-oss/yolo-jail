---
title: "Release CI via SHA-scoped workflow_dispatch"
status: accepted
stage: DECIDED
next: "Implement the companion plan across .github/workflows/ci.yml, .github/workflows/release-request.yml, tools/release-wiring/preflight.sh, and tools/release-gate/"
tags: [design, release, ci, gates, github-actions]
summary: "Keep ordinary main pushes cancelling superseded CI runs while giving release-request an isolated, SHA-scoped workflow_dispatch CI proof that pushes to main cannot cancel."
---

# Release CI via SHA-scoped `workflow_dispatch`

**Status:** 2026-12-08. Nothing built. Evidence verified at `d4170e8d1`.

> **In short.** Ordinary `push` and `pull_request` runs of `ci.yml` keep their per-ref cancelling concurrency group (`CI-${{ github.ref }}`), while a new `workflow_dispatch` trigger with an explicit `sha` input runs in an isolated, non-cancelling group (`CI-release-${{ inputs.sha }}`) that `release-request.yml` dispatches on demand and `tools/release-gate` accepts alongside a green `push` proof.

**Why it matters.** Today, any push to `main` cancels an in-progress `ci.yml` run for an older commit — including the commit being released — forcing the operator to run `gh run rerun <id>`, which in turn cancels newer `main` CI runs and can be cancelled again by the next push.

**The shape.** `.github/workflows/ci.yml` adds `workflow_dispatch` (`sha` input), a SHA-scoped concurrency group, and an exact-SHA `run-name`; `release-request.yml`'s trusted-main `eligibility` job opts into at-most-once CI dispatch through `preflight.sh`; `tools/release-gate` accepts either a green exact-SHA `push` run or a green exact-SHA `workflow_dispatch` run with the identical job-family and shard-completeness contract.

**Cost.** `release-request.yml`'s `eligibility` job gains `actions: write` (still `contents: read`, trusted `main` code only, never target code), and `ci.yml` runs dispatched with `GITHUB_TOKEN` do not fire `rerun-unacquired.yml`'s `workflow_run` trigger.

**Start at [§2](#2-ci-workflow-contract)** — the `ci.yml` trigger, concurrency, and identity contract. The gate and request wiring follow from it.

**Needs your ruling:** None.

**Reads with:** [`release-ci-dispatch-plan.md`](release-ci-dispatch-plan.md) (the companion implementation plan), [`../reference/release-process.md`](../reference/release-process.md) (the existing pre-tag release gate and `PTG-D5` dispatch precedent).

---

## 1. Problem and standing constraints

On 2026-11-03, a burst of pushes to `main` queued 31 `ci.yml` runs contending for the same hosted runners. The standing owner ruling keeps one active run per ref with `cancel-in-progress: true` (`CI-${{ github.ref }}`) for `push` and `pull_request` runs so superseded commits do not pile up behind each other.

That ruling creates a release hazard:

1. A commit `S` is pushed to `main` and a release is requested for `S` while `S`'s `push` CI run is still queued or running — or after a newer commit lands on `main` and cancels `S`'s `push` run (or `S` landed in a multi-commit push and never got its own `push` run).
2. `tools/release-gate` currently accepts only `event == "push"` with `head_sha == S` and refuses a cancelled run, telling the operator to run `gh run rerun <id>`.
3. `gh run rerun <id>` re-enters the same `CI-refs/heads/main` concurrency group, cancelling any newer `main` CI run and remaining vulnerable to cancellation by the next push to `main`.

The design must preserve all four standing invariants:

- **Burst cancellation on `main` and PRs stays intact** (`CI-${{ github.ref }}`, `cancel-in-progress: true`).
- **Exact-SHA proof strength does not weaken:** every required job family (`secrets-scan`, `check-go`, `check-macos`, `build-image` on both Linux arches, `integration` across all 4 arch/shard cells, and `integration-complete`) must conclude `success`, and every job in the run must conclude `success` (no skipped jobs).
- **Target code never runs with write permissions or publication credentials:** `prepare-target` in `release-request.yml`, `release.yml`, and `publish.yml` stay strictly read-only.
- **No silent retry of real CI failures:** a `push` or `workflow_dispatch` run that concluded `failure` (not `cancelled`) is never automatically replaced by a fresh dispatch.

## 2. CI workflow contract

### 2.1 Trigger and input

`.github/workflows/ci.yml` adds a `workflow_dispatch` trigger beside `push` and `pull_request`:

- Required string input `sha`: exact full 40-character lowercase hex commit SHA on `main` to verify.
- No default value: a dispatch must name the commit explicitly (`RCI-D1`).

### 2.2 Concurrency isolation

`ci.yml`'s top-level `concurrency` splits cleanly by `github.event_name` (`RCI-D2`):

| Event | `concurrency.group` | `cancel-in-progress` | Effect |
| :--- | :--- | :--- | :--- |
| `workflow_dispatch` | `CI-release-${{ inputs.sha }}` | `false` | Isolated per target SHA; immune to `main` pushes and never cancels an in-flight proof for the same SHA |
| `push`, `pull_request` | `${{ github.workflow }}-${{ github.ref }}` | `true` | Identical to today (`CI-refs/heads/main`, `CI-refs/pull/<n>/merge`), preserving the 2026-11-03 runner-pileup ruling |

### 2.3 Run title and exact-SHA identity

GitHub Actions sets a `workflow_dispatch` run's `head_sha` to the dispatched branch's tip (`main` at dispatch time), **not** to `inputs.sha`, and the Actions REST API does not expose workflow dispatch inputs on run objects. Following the established `darwin-floor-cache.yml` / [`PTG-D5`](../reference/release-process.md#PTG-D5) precedent, `ci.yml` binds the target SHA into its `run-name` (`RCI-D3`):

- On `workflow_dispatch`: `CI release <inputs.sha>` (prefix `"CI release "` followed by the exact 40-hex SHA).
- On `push` and `pull_request`: a non-empty single-line title such as `CI (${{ github.ref_name }})` (avoiding multi-line commit messages, which GitHub rejects in `run-name`).

Because `workflow_dispatch` is evaluated from `main` (`head_branch == "main"`), `release-gate` trusts `display_title == "CI release " + sha` only when combined with `workflow_id == wf.ID`, `runWorkflowPath(path)`, `head_branch == "main"`, `repository.full_name == repo`, and `head_repository.full_name == repo`.

### 2.4 Checkout, ancestry guard, and per-job behavior on `workflow_dispatch`

Every job in `ci.yml` that checks out the repository must behave identically on `push` and `workflow_dispatch` so that no job is skipped (`release-gate` requires every job in the run to conclude `success`):

1. **Pre-checkout input validation:** when `github.event_name == 'workflow_dispatch'`, pass `inputs.sha` through an `env:` variable (never direct shell interpolation) and reject anything not matching `^[0-9a-f]{40}$`.
2. **Checkout ref:** pass `ref: ${{ github.event_name == 'workflow_dispatch' && inputs.sha || '' }}` with `fetch-depth: 0` (empty string preserves `actions/checkout`'s default behavior for `push` and `pull_request` merge refs).
3. **Main-ancestry guard before target code runs:** when `github.event_name == 'workflow_dispatch'`, verify `git merge-base --is-ancestor "$SHA" refs/remotes/origin/main` before running any repository script, Go code, Nix expression, or scanner. GitHub serves fork commits through the parent repository, so this prevents dispatching `ci.yml` against an unmerged fork commit (`RCI-D3`).
4. **`check-macos` `if:` condition:** widen from `github.event_name == 'push' || ...` to `github.event_name == 'push' || github.event_name == 'workflow_dispatch' || ...` so all three macOS shards run on `workflow_dispatch`.
5. **`tcb-audit` commit range:** on `workflow_dispatch`, `github.event.before` is empty. Check the single dispatched commit (`TARGET_SHA^..TARGET_SHA`, exiting 0 cleanly if `TARGET_SHA` is a root commit with no parent) rather than passing an empty `--base`.
6. **`vulncheck`, `secrets-scan`, `check-go`, `build-image`, `integration`, `integration-complete`:** all run unchanged against the checked-out `inputs.sha`, with `vulncheck` adding `fetch-depth: 0` to support the `origin/main` ancestry check and `secrets-scan` verifying `trufflesecurity/trufflehog` succeeds on `workflow_dispatch` against `inputs.sha`. No `workflow_dispatch`-only job is added, because a job skipped on `push` would fail `release-gate`'s all-jobs-succeeded check.

## 3. Release gate state machine and dispatch policy

### 3.1 Eligible run matching

`tools/release-gate/gate.go` queries two run lists for `ci.yml`'s resolved `workflow_id`, both validated with existing `nextPage` and `TotalCount` pagination checks:

1. `push` runs: `event=push&branch=main&head_sha=<sha>` — eligible iff `event == "push"`, `head_branch == "main"`, `head_sha == sha`, `workflow_id == wf.ID`, `runWorkflowPath(path)`, and both `repository.full_name` and `head_repository.full_name` equal `repo`.
2. `workflow_dispatch` runs: `event=workflow_dispatch&branch=main` — eligible iff `event == "workflow_dispatch"`, `head_branch == "main"`, `display_title == "CI release " + sha`, `workflow_id == wf.ID`, `runWorkflowPath(path)`, and both `repository.full_name` and `head_repository.full_name` equal `repo`.

All eligible runs from both lists are ranked by `(RunNumber desc, ID desc)` (`newestEligible`), with one explicit precedence rule: **an active or completed `workflow_dispatch` run for `sha` supersedes an older `cancelled` `push` run for `sha`** (which already follows from `RunNumber desc`).

### 3.2 Pure decision rules per poll cycle

The gate's decision function (`RCI-D4`) separates pure state evaluation from HTTP effects:

| Observed state (newest eligible run across `push` and `workflow_dispatch`) | `--dispatch-on-missing=false` (default) | `--dispatch-on-missing=true` (not yet dispatched) | `--dispatch-on-missing=true` (already dispatched by this invocation) |
| :--- | :--- | :--- | :--- |
| Active (`queued`, `in_progress`, `waiting`, `pending`, `requested`) | Poll | Poll (never dispatch while an eligible run is active) | Poll the dispatched run (must have ID not in `before`) |
| `completed` + `success` | Verify `requireJobs` + fresh identity re-check; return `proof` (recording actual `Event`: `"push"` or `"workflow_dispatch"`) | Same | Same (for the dispatched run) |
| No eligible run exists | Poll until deadline | Dispatch `ci.yml` once (`ref: main`, `inputs.sha: <sha>`), record `before` IDs and `dispatchedAt` | Wait up to `dispatchAppearMax` (5m) for a new `workflow_dispatch` run ID not in `before`; refuse if it never appears |
| Newest run is `push` + `completed` + `cancelled` | Refuse immediately, naming `gh workflow run ci.yml --repo <repo> --ref main -f sha=<sha>` | Dispatch `ci.yml` once (`ref: main`, `inputs.sha: <sha>`), record `before` IDs and `dispatchedAt` | Wait up to `dispatchAppearMax` (5m) for the new `workflow_dispatch` run; refuse if it never appears |
| Newest run is `workflow_dispatch` + `completed` + `cancelled` | Refuse immediately, naming the run ID and `gh workflow run ci.yml ...` | Refuse immediately (a `CI-release-<sha>` run has `cancel-in-progress: false`, so cancellation was manual or external — never fight it) | Refuse immediately, naming the dispatched run ID |
| Newest run is `completed` + any non-`success`, non-`cancelled` conclusion (`failure`, `timed_out`, etc.) | Refuse immediately, naming the run ID and `gh run view <id> --repo <repo> --log-failed` | Refuse immediately (never auto-retry a real CI failure) | Refuse immediately, naming the dispatched run ID and log command |

### 3.3 Dispatch mechanics, bounds, and failure paths

- **At-most-once dispatch:** a single `release-gate` invocation dispatches `ci.yml` at most once and never retries the POST (`POST /repos/<repo>/actions/workflows/ci.yml/dispatches` with `{"ref":"main","inputs":{"sha":"<sha>"}}`). A non-2xx answer (including 403/404/422) or transport error refuses immediately with the status code and the manual `gh workflow run ci.yml --repo <repo> --ref main -f sha=<sha>` command.
- **Run-appearance bound:** `dispatchAppearMax = 5m` (matching `floorRunAppearMax` in `darwinfloor.go`). If no new `workflow_dispatch` run matching `CI release <sha>` (with an ID absent from `before`) appears within 5 minutes of dispatch, refuse naming `gh run list --repo <repo> --workflow ci.yml`.
- **Job proof:** `requireJobs` is unchanged — every job in the selected attempt must conclude `success`, and all six required families must be present with full matrix width (`secrets-scan`, `check-go`, `check-macos`, `build-image` >= 2, `integration` >= 4, `integration-complete`).
- **Identity re-check:** after `requireJobs` passes, the gate re-lists both `push` and `workflow_dispatch` runs and re-reads the selected run ID to close the rerun/replacement window before returning `proof`.
- **Proof output:** `proof.Event` reports the actual accepted event (`"push"` or `"workflow_dispatch"`) rather than a hardcoded `"push"`.

## 4. Capability boundary across release workflows

| Caller | `actions` permission | `RELEASE_DISPATCH_CI` | Behavior |
| :--- | :--- | :--- | :--- |
| `release-request.yml` / `eligibility` | `actions: write` (`contents: read`) | `"1"` | Trusted `main` checkout only (no target code). Passes `--dispatch-on-missing` to `release-gate`; dispatches `ci.yml` once if `push` CI is missing or cancelled, waits for green proof before `prepare-target` starts (`RCI-D5`) |
| `release-request.yml` / `prepare-target` | `actions: read` (`contents: read`) | unset | Unchanged — strictly read-only target preparation |
| `release-request.yml` / `create-tag-and-dispatch` (`request.sh`) | `actions: write` (`contents: write`) | unset | Final pre-tag `preflight.sh` verifies the already-green `push` or `workflow_dispatch` proof without dispatching again |
| `release.yml` (`eligibility`, `homebrew-only`) | `actions: read` | unset | Read-only verification accepting either green `push` or green `workflow_dispatch` proof |
| `publish.yml` (`publisher-preflight`, `claim-publication`) | `actions: read` | unset | Read-only verification accepting either green `push` or green `workflow_dispatch` proof |

Why `eligibility` receives `actions: write` rather than adding a new job or moving dispatch into `create-tag-and-dispatch`:

- `prepare-target` must not execute target source until exact-SHA CI has proved green, so CI dispatch must happen before `prepare-target`.
- `eligibility` already checks out only trusted `main` (`ref: ${{ github.sha }}`, `persist-credentials: false`), holds no `contents: write` and no `id-token: write`, and never touches target code. Narrowly updating the workflow-permissions test in `tools/release-wiring/releasewiring_test.go` to permit `actions: write` (and still forbid `contents: write`, `id-token: write`, or any write on `prepare-target`) keeps the trust boundary explicit and pinned.

### Timeout budget

`preflight.sh` keeps `--timeout 60m` (pinned by `TestRequestJobTimeoutExceedsItsWaits` against `create-tag-and-dispatch`'s 360m GitHub ceiling: `60m CI + 180m darwin floor + 90m Release + 15m slack = 345m <= 360m`). `eligibility`'s `timeout-minutes: 90` already covers a 60m wait plus checkout/setup overhead. When `eligibility` dispatches `ci.yml` and waits for it to pass, `create-tag-and-dispatch`'s final `preflight.sh` finds the completed green `workflow_dispatch` run immediately.

## 5. Limits and non-claims

- **`rerun-unacquired.yml` does not fire on `GITHUB_TOKEN`-dispatched CI runs.** GitHub suppresses `workflow_run` events for runs triggered by `GITHUB_TOKEN`. If a hosted macOS runner drops a `check-macos` job on an auto-dispatched `ci.yml` run, the release request fails cleanly with no tag created and names the failed run and `gh workflow run ci.yml --repo <repo> --ref main -f sha=<sha>` (a human-started dispatch does fire `rerun-unacquired.yml`).
- **Offline tests do not prove live GitHub Actions dispatch.** Unit and workflow-wiring tests verify YAML structure, `run-name`/concurrency contracts, `release-gate` HTTP state machine, and `preflight.sh` flag forwarding against stub HTTP servers and stub `go` binaries; live GitHub Actions execution is observed on the first real release or manual dispatch after merge.

## 6. What done looks like

1. Pushing two commits to `main` in quick succession still cancels the older `push` `ci.yml` run (`CI-refs/heads/main`, `cancel-in-progress: true`).
2. Requesting a release for a commit whose `push` CI run was cancelled (or never ran) dispatches `ci.yml` on `main` with `sha=<RELEASE_SHA>` in concurrency group `CI-release-<RELEASE_SHA>`, and a subsequent push to `main` does not cancel that dispatched run.
3. Once that dispatched run completes with every required job green (`secrets-scan`, `check-go`, `check-macos`, `build-image` x2, `integration` x4, `integration-complete`), `release-request.yml`, `release.yml`, and `publish.yml` all accept the proof and complete the release.
4. A commit whose `push` CI concluded `failure` is refused without dispatching a replacement run.

## 7. Decision ledger

All decisions below are designer decisions implementing the operator request and standing release-process rulings (`PTG-D5`, 2026-11-03 runner-pileup ruling); the owner may overturn any of them.

| ID | Decision | Provenance | Section |
| :--- | :--- | :--- | :--- |
| <a id="RCI-D1"></a>RCI-D1 | Add `workflow_dispatch` with required string input `sha` to `.github/workflows/ci.yml`, checking out `inputs.sha` when dispatched and preserving default checkout ref for `push`/`pull_request`. | Operator request / designer (reversible by owner) | [§2.1](#21-trigger-and-input), [§2.4](#24-checkout-ancestry-guard-and-per-job-behavior-on-workflow_dispatch) |
| <a id="RCI-D2"></a>RCI-D2 | Use `CI-release-${{ inputs.sha }}` with `cancel-in-progress: false` for `workflow_dispatch`, and keep `${{ github.workflow }}-${{ github.ref }}` with `cancel-in-progress: true` for `push` and `pull_request` (preserving the 2026-11-03 owner ruling). | Operator request / designer (reversible by owner) | [§2.2](#22-concurrency-isolation) |
| <a id="RCI-D3"></a>RCI-D3 | Identify exact-SHA `workflow_dispatch` CI runs via `run-name` (`CI release <inputs.sha>`) plus `head_branch == "main"`, repo match, workflow ID/path, and in-workflow `^[0-9a-f]{40}$` + `origin/main` ancestry validation (following `PTG-D5`). | Designer (reversible by owner) | [§2.3](#23-run-title-and-exact-sha-identity), [§2.4](#24-checkout-ancestry-guard-and-per-job-behavior-on-workflow_dispatch) |
| <a id="RCI-D4"></a>RCI-D4 | `release-gate` accepts either an exact-SHA `push` or `workflow_dispatch` CI run with identical required-job and shard-completeness checks; with `--dispatch-on-missing`, it dispatches `ci.yml` at most once when no eligible run exists or the newest `push` run was `cancelled`, and never auto-retries a real `failure` or a cancelled `workflow_dispatch` run. | Operator request / designer (reversible by owner) | [§3](#3-release-gate-state-machine-and-dispatch-policy) |
| <a id="RCI-D5"></a>RCI-D5 | Grant `actions: write` (keeping `contents: read` and trusted-`main`-only execution) to `release-request.yml`'s `eligibility` job with `RELEASE_DISPATCH_CI=1`; keep `prepare-target`, `release.yml`, and `publish.yml` strictly read-only against CI. | Designer (reversible by owner) | [§4](#4-capability-boundary-across-release-workflows) |
