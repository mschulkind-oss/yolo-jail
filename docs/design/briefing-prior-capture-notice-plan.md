---
title: "Implementation plan: briefing notices for prior cached captures"
date: 2026-12-23
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks bpc1, bpc2, and bpc3 in dependency order"
depends-on:
  - briefing-prior-capture-notice.md
tags: [plan, briefing, capture-build, fork, extension]
summary: "Tree-grounded handoff for narrowing the YOLO Environment capture-build notice to launches that actively reuse a prior cached capture, while preserving complete capture-build records and CLI introspection."
vantage:
  status-chip: true
---

# Implementation plan: briefing notices for prior cached captures

**Written against:** `648a4ff131fa06e30a1c102cc7cedc7335e103ce`, 2026-12-23. Planning only; no runtime code changed by this document. **Design:** [`briefing-prior-capture-notice.md`](briefing-prior-capture-notice.md) (`BPC-D1`–`BPC-D4`).

The design is authoritative for behavior and format. This plan records the current production and test seams; recheck those seams before implementation and do not broaden the scope to make a stale plan fit. Stop and report rather than inventing a replacement if a named seam has moved materially, a required behavior is already present, or a targeted check fails for an unrelated reason. Do not modify the capture status collector, JSON writer/schema, `yolo describe`, `yolo pack ls`, `internal/cli/programs.go`, or the in-jail CLI test. Those surfaces are invariants or sibling-owned work.

## Current tree and ownership

| Path | Task | Current role and intended change |
| :--- | :--- | :--- |
| [`internal/jailcontent/capturebuilds_test.go`](../../internal/jailcontent/capturebuilds_test.go) | `bpc1` | Exercises the notice through `BriefingContent`, not merely a detached helper. Replace the broad any-non-current expectation with the complete qualifying and non-qualifying matrix, mixed-order coverage, and exact detail formatting. |
| [`internal/cli/run/capturebuilds_test.go`](../../internal/cli/run/capturebuilds_test.go) | `bpc1` | Exercises real launch status collection, `.yolo/capture-builds.json`, and staged `AGENTS.md`. First update the skipped, cached-good, and current launch expectations and record the two test-first failures against unchanged production. |
| [`internal/jailcontent/capturebuilds.go`](../../internal/jailcontent/capturebuilds.go) | `bpc2` | Owns `CaptureBuildStatus`, unchanged JSON persistence, `captureBuildsAlertSection`, and SHA shortening. Narrow only the pure alert predicate and its label/detail formatting. |
| [`internal/jailcontent/briefing.go`](../../internal/jailcontent/briefing.go) | — | Calls `captureBuildsAlertSection(in.CaptureBuilds)` at the existing briefing insertion point. It is a pinned production caller, not an implementation target; no call-order or briefing-budget change is required. |
| [`internal/cli/run/capturebuilds.go`](../../internal/cli/run/capturebuilds.go) | — | `launchCaptureBuildStatuses` must keep returning all statuses. Do not filter, rename, or otherwise edit this collector. |
| [`internal/cli/run/prepare.go`](../../internal/cli/run/prepare.go) | — | Already passes the complete slice to both briefing input and `WriteCaptureBuilds`; leave this dual use unchanged. |
| [`internal/cli/run/patchfailures_test.go`](../../internal/cli/run/patchfailures_test.go) | `bpc3` | Existing call-site coverage for fatal-by-default patch and build refusals. Run it unchanged as an invariant check; do not weaken or edit it. |

## Binding behavior

An entry qualifies exactly when either:

1. `Status == "cached-good"` and `ActiveSHA != ""`; or
2. `Status == "held"`, `ActiveSHA != ""`, `RequestedSHA != ""`, and `ActiveSHA != RequestedSHA`.

All other statuses and malformed/degenerate forms are excluded, including `current`, empty, `not-built`, `skipped`, `failed`, `fallback`, `pending`, unknown strings, `cached-good` without an active SHA, and `held` without a distinct non-empty active/requested SHA pair. A qualifying `cached-good` entry remains qualifying when its active and requested SHAs are equal.

The zero-entry result is `nil`. A non-empty result is exactly one Markdown line plus the existing empty-line element. The prefix is `⚠ **Prior cached fork or capture builds:**`. Preserve input order and join entries with `; `. Each detail starts with the status, optionally appends ` via <hatch>`, then appends `running <active8>` and, whenever present, `requested <requested8>` separated by commas. Do not emit a fallback clause: `fallback` records never qualify. SHA shortening remains first eight characters only when the SHA is longer than eight characters.

The JSON record remains the source for complete operator diagnostics. Filtering belongs only to the pure briefing formatter.

## Tasks

### Task bpc1: Pin the narrowed behavior in both caller-level test suites before production changes

- **After:** none
- **Seat:** test-write
- **Waits on questions:** none
- **Criteria:**
  - **c1:** In `internal/jailcontent/capturebuilds_test.go`, replace or extend the current test first so that it fails on the base's any-non-`current` predicate. Exercise `BriefingContent` and cover at least: nil/empty and all-current absence; `cached-good` with an active SHA present; `cached-good` with equal active/requested SHAs still present and both SHAs rendered; `cached-good` with empty active SHA absent; qualifying `held` SHA mismatch present; `held` with missing active, missing requested, or equal SHAs absent; and `""`, `not-built`, `skipped`, `failed`, `fallback`, `pending`, and an unknown status absent even when SHA fields are populated.
  - **c2:** Add a mixed-slice case with qualifying and non-qualifying entries interleaved. Assert that only qualifying entries occur in the notice, in input order, and that omitted siblings' keys do not occur on the alert line. Do not infer order from JSON map behavior; use an ordered slice and assertions against the one emitted line.
  - **c3:** Pin the exact prefix `Prior cached fork or capture builds:` and reject the old `Fallback/skipped` prefix. Pin one semicolon-separated line, hatch formatting, running/requested SHA formatting, equal-SHA requested formatting for `cached-good`, 8-character truncation, preservation of already-short SHAs, and omission of the requested clause when that SHA is empty. The existing terminal empty line remains part of the section result as consumed by `BriefingContent`.
  - **c4:** Update `skipped_extension_surfaces_in_record_and_briefing` in `internal/cli/run/capturebuilds_test.go`: retain and strengthen assertions that the workspace record contains exactly one `skipped` entry with the expected key, hatch, and requested SHA; assert that staged `AGENTS.md` contains neither capture-build heading, the skipped key/status, nor a prior-capture notice. Keep the existing secret-leak assertions for JSON and briefing.
  - **c5:** Update the cached-good launch subtest to require the new heading and expected key, status, active SHA, and requested SHA while rejecting the old heading; keep its complete-record, build-log-summary, and hatch assertions. Update the current-build subtest to reject both headings while remaining green on the persisted current record.
  - **c6:** Against unchanged production, run `go test -short -timeout 120s ./internal/jailcontent -run '^TestBriefingCaptureBuildsAlert$'` and observe the narrowed formatter expectation fail, then run `go test -short -timeout 180s ./internal/cli/run -run '^TestLaunchWritesCaptureBuildsRecordAndBriefingAlert$/^skipped_extension_surfaces_in_record_and_briefing$'` and observe the skipped launch expectation fail. Do not modify `capturebuilds.go` between these reproductions. Record both failures before moving to `bpc2`.
  - **c7:** Keep the production caller in `internal/jailcontent/briefing.go` wired to `captureBuildsAlertSection(in.CaptureBuilds)`; the `BriefingContent` coverage must fail if that caller is deleted or bypassed, not merely if the helper is correct. The staged-`AGENTS.md` launch coverage must independently pin the real host-to-briefing path.
- **Tests first:** this entire task is the test-first slice. Complete both red reproductions in `c6` on the unchanged formatter before `bpc2` edits production.
- **Verify:** the two commands in `c6` are red for the expected old-predicate reasons and all edited test code compiles far enough to reach those assertions.
- **Fence:** `internal/jailcontent/capturebuilds_test.go` and `internal/cli/run/capturebuilds_test.go` only. Do not alter production or refusal tests in this task.

### Task bpc2: Narrow the pure briefing formatter only

- **After:** bpc1
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** In `internal/jailcontent/capturebuilds.go`, implement the exact qualifying predicate from the binding behavior without I/O or global state. Keep `CaptureBuildStatus`, `WriteCaptureBuilds`, `ReadCaptureBuilds`, and `shortCaptureSHA` unchanged except for comments required to describe the narrowed behavior.
  - **c2:** Emit the new `Prior cached fork or capture builds` label, preserve input order, and join qualifying details with `; ` on one non-empty Markdown line followed by the existing empty-line element. Return `nil` when none qualify.
  - **c3:** For every qualifying entry, render the status, optional ` via <hatch>`, always `running <active8>`, and `requested <requested8>` whenever the requested SHA is non-empty, including an equal requested SHA on `cached-good`. Preserve short SHAs and first-eight truncation. Remove the fallback-detail branch because `fallback` cannot qualify.
  - **c4:** Make no production change outside `internal/jailcontent/capturebuilds.go`. In particular, keep `launchCaptureBuildStatuses`, `prepare.go`, the complete JSON record, `briefing.go` call placement, CLI introspection, and fatal refusal code unchanged.
- **Tests first:** use the two failing reproductions already observed in Task `bpc1`; do not reintroduce a dependency that asks for a post-formatter red test.
- **Verify:** run `go test -short -timeout 120s ./internal/jailcontent -run '^TestBriefingCaptureBuildsAlert$'`, then `go test -short -timeout 180s ./internal/cli/run -run '^TestLaunchWritesCaptureBuildsRecordAndBriefingAlert$'`; both must pass, covering skipped, cached-good, and current launch behavior.
- **Fence:** `internal/jailcontent/capturebuilds.go` only. Do not edit the JSON schema, persistence path, briefing composition order, or the sibling-owned `CaptureBuildStatus` doc-comment mention of `yolo programs ls`.

### Task bpc3: Verify the combined behavior and unchanged refusal invariants

- **After:** bpc2
- **Seat:** verify
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Run the `internal/jailcontent` targeted test together with the complete `internal/cli/run` capture-build launch test as the combined briefing and persistence proof.
  - **c2:** Run the existing fatal-by-default patch and failed-newer-build refusal tests unchanged: `go test -short -timeout 180s ./internal/cli/run -run '^(TestAPatchFailureWithABuildToRunRefusesTheLaunch|TestAFailedNewerBuildRefusesTheLaunch)$'`. Both must pass, proving formatter work did not alter PF-D81/[`OQ-PPX3`](../reference/pi-extensions.md#OQ-PPX3) launch refusal behavior or its recovery hatches.
  - **c3:** If local budget permits and the first checks are green, run short tests for `./internal/jailcontent` and the targeted `./internal/cli/run` cases. A package-wide or gate failure outside this scope must be reported with the exact command and `BASE: 648a4ff131fa06e30a1c102cc7cedc7335e103ce`; do not repair unrelated code or weaken any required assertion.
  - **c4:** Review the final diff to confirm there are no changes to capture collection, persistence, CLI introspection, in-jail CLI tests, `internal/cli/programs.go`, or refusal production code. The implementation diff consists only of the formatter plus the two designated test files.
- **Tests first:** none; this task verifies the implementation after `bpc2`.
- **Verify:** the combined targeted command and the exact refusal-test command in `c2` pass before commit.
- **Fence:** read-only. Do not modify code to satisfy this task; if a required test exposes a candidate defect, return to the owning implementation task rather than weakening the check.

## Reuse and traps

- **One immutable slice, two consumers:** `prepare.go` gives the collected `CaptureBuilds` to both briefing composition and the JSON writer. Any plan that filters that slice in `internal/cli/run` breaks the design's operator-introspection invariant.
- **Status alone is insufficient:** `held` records can represent an unmoved hold, so the SHA mismatch is mandatory. Conversely, `cached-good` records can reuse an older series/recipe even with equal active and requested upstream SHAs; never require a SHA mismatch for that status.
- **Formatter, not transport:** existing applied attach snapshots and previously written records do not migrate. The next briefing composition applies the narrowed pure predicate to the same data.
- **Do not broaden sibling scope:** `internal/cli/capturebuilds_injail_test.go`, `internal/cli/programs.go`, and the `CaptureBuildStatus` doc-comment's `yolo programs ls` mention belong to `programs-ls-revert`.
- **Tests must pin the caller:** helper-only table tests would remain green if briefing composition stopped calling the formatter. The `BriefingContent` test and staged `AGENTS.md` launch test must exercise real call paths.
- **Refusal invariants are executable, not merely fences:** the patch-failure and failed-newer-build refusal tests must pass unchanged; protecting refusal files from edits alone is not verification.
