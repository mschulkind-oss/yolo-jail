---
title: "Implementation plan: briefing notices for prior cached captures"
date: 2026-12-23
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks bpc1 and bpc3 in dependency order"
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
| [`internal/cli/run/capturebuilds_test.go`](../../internal/cli/run/capturebuilds_test.go) | `bpc1` | Exercises real launch status collection, `.yolo/capture-builds.json`, and staged `AGENTS.md`. Update the skipped, cached-good, and current launch expectations and observe the two test-first failures against unchanged production before narrowing the formatter. |
| [`internal/jailcontent/capturebuilds.go`](../../internal/jailcontent/capturebuilds.go) | `bpc1` | Owns `CaptureBuildStatus`, unchanged JSON persistence, `captureBuildsAlertSection`, and `shortCaptureSHA`. Narrow only the pure alert predicate and its label/detail formatting in the same landing commit after observing the red reproductions. |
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
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** In `internal/jailcontent/capturebuilds_test.go`, update `TestBriefingCaptureBuildsAlert` first so it fails against the base's any-non-`current` predicate. Exercise `BriefingContent` (pinning the real `internal/jailcontent/briefing.go` caller at `captureBuildsAlertSection(in.CaptureBuilds)`) and cover: nil/empty and all-current absence; `cached-good` with active SHA present (including equal active/requested SHAs with both SHAs rendered) and empty active SHA absent; `held` with distinct non-empty active/requested SHAs present and missing-active, missing-requested, or equal-SHA `held` absent; `""`, `not-built`, `skipped`, `failed`, `fallback`, `pending`, and an unknown status absent even when SHA fields are populated; and an interleaved ordered mixed slice asserting that only qualifying entries appear in input order on the single emitted alert line while non-qualifying keys are absent.
  - **c2:** In `internal/jailcontent/capturebuilds_test.go`, pin the exact prefix `⚠ **Prior cached fork or capture builds:**` and reject the old `Fallback/skipped` prefix. Pin one semicolon-separated line followed by the existing terminal empty line as consumed by `BriefingContent`, hatch formatting (`` via `<hatch>` ``), running/requested SHA formatting (including equal-SHA `requested` on `cached-good`), 8-character truncation, preservation of already-short SHAs, and omission of the `requested` clause when `RequestedSHA` is empty.
  - **c3:** Update `TestLaunchWritesCaptureBuildsRecordAndBriefingAlert` in `internal/cli/run/capturebuilds_test.go`: in `skipped_extension_surfaces_in_record_and_briefing`, assert `.yolo/capture-builds.json` contains exactly one `skipped` entry with the expected key, hatch, and requested SHA while staged `AGENTS.md` contains neither capture-build heading, the skipped key/status, nor a prior-capture notice (keeping existing secret-leak checks for JSON and briefing); in `cached_good_surfaces_active_and_requested_shas`, require the new heading and expected key, status, active SHA, and requested SHA while rejecting the old heading (keeping complete-record, build-log-summary, and hatch checks); in `current_build_does_not_bloat_briefing`, reject both headings while keeping the persisted current-record check.
  - **c4:** Against unchanged `internal/jailcontent/capturebuilds.go`, run `go test -short -timeout 120s ./internal/jailcontent -run '^TestBriefingCaptureBuildsAlert$'` and `go test -short -timeout 180s ./internal/cli/run -run '^TestLaunchWritesCaptureBuildsRecordAndBriefingAlert$/^skipped_extension_surfaces_in_record_and_briefing$'`, observe both fail for the old any-non-`current` predicate / `Fallback/skipped` heading, and record both red failures before editing production.
  - **c5:** In `internal/jailcontent/capturebuilds.go`, implement the exact qualifying predicate from the binding behavior without I/O or global state, return `nil` when none qualify, emit `⚠ **Prior cached fork or capture builds:**` with qualifying entries in input order joined by `; ` on one Markdown line plus the existing trailing empty-line element, and format each entry with its status, optional `` via `<hatch>` ``, ``running `<active8>` ``, and ``requested `<requested8>` `` whenever `RequestedSHA != ""` (including equal SHAs on `cached-good`), removing the dead `Fallback` branch. Keep `CaptureBuildStatus` (including its doc comment), `WriteCaptureBuilds`, `ReadCaptureBuilds`, and `shortCaptureSHA` unchanged except for comments describing the narrowed alert behavior.
  - **c6:** Make no production change outside `internal/jailcontent/capturebuilds.go`. Keep `internal/jailcontent/briefing.go` (including its `captureBuildsAlertSection(in.CaptureBuilds)` call site), `launchCaptureBuildStatuses` in `internal/cli/run/capturebuilds.go`, `internal/cli/run/prepare.go`, the complete JSON record schema/persistence, CLI introspection, `internal/cli/programs.go`, in-jail CLI tests, and fatal refusal code unchanged.
  - **c7:** After narrowing `internal/jailcontent/capturebuilds.go`, run `go test -short -timeout 120s ./internal/jailcontent -run '^TestBriefingCaptureBuildsAlert$'` and `go test -short -timeout 180s ./internal/cli/run -run '^TestLaunchWritesCaptureBuildsRecordAndBriefingAlert$'`; both must pass green so the commit lands cleanly through the gate.
- **Tests first:** write and run both red reproductions in `c4` against unchanged `internal/jailcontent/capturebuilds.go` before narrowing the formatter in `c5`. Because the landing gate runs affected Go tests on every landed commit, a standalone red-only `test-write` commit cannot land ahead of the formatter change; red-first verification and the green production narrowing therefore land together in this single `build` task.
- **Verify:** both `c4` reproductions are observed red before editing production, and both `c7` commands pass green before commit.
- **Fence:** `internal/jailcontent/capturebuilds_test.go`, `internal/cli/run/capturebuilds_test.go`, and `internal/jailcontent/capturebuilds.go` only. Do not alter the JSON schema, persistence path, briefing composition order, sibling-owned `CaptureBuildStatus` doc-comment mention of `yolo programs ls`, or refusal tests.

### Task bpc3: Verify the combined behavior and unchanged refusal invariants

- **After:** bpc1
- **Seat:** verify
- **Waits on questions:** none
- **Criteria:**
  - **c1:** Run the `internal/jailcontent` targeted test together with the complete `internal/cli/run` capture-build launch test as the combined briefing and persistence proof.
  - **c2:** Run the existing fatal-by-default patch and failed-newer-build refusal tests unchanged: `go test -short -timeout 180s ./internal/cli/run -run '^(TestAPatchFailureWithABuildToRunRefusesTheLaunch|TestAFailedNewerBuildRefusesTheLaunch)$'`. Both must pass, proving formatter work did not alter PF-D81/[`OQ-PPX3`](../reference/pi-extensions.md#OQ-PPX3) launch refusal behavior or its recovery hatches.
  - **c3:** If local budget permits and the first checks are green, run short tests for `./internal/jailcontent` and the targeted `./internal/cli/run` cases. A package-wide or gate failure outside this scope must be reported with the exact command and `BASE: 648a4ff131fa06e30a1c102cc7cedc7335e103ce`; do not repair unrelated code or weaken any required assertion.
  - **c4:** Review the final diff to confirm there are no changes to capture collection, persistence, CLI introspection, in-jail CLI tests, `internal/cli/programs.go`, or refusal production code. The implementation diff consists only of the formatter plus the two designated test files.
- **Tests first:** none; this task verifies the implementation after `bpc1`.
- **Verify:** the combined targeted command and the exact refusal-test command in `c2` pass before commit.
- **Fence:** read-only. Do not modify code to satisfy this task; if a required test exposes a candidate defect, return to the owning implementation task rather than weakening the check.

## Reuse and traps

- **One immutable slice, two consumers:** `prepare.go` gives the collected `CaptureBuilds` to both briefing composition and the JSON writer. Any plan that filters that slice in `internal/cli/run` breaks the design's operator-introspection invariant.
- **Status alone is insufficient:** `held` records can represent an unmoved hold, so the SHA mismatch is mandatory. Conversely, `cached-good` records can reuse an older series/recipe even with equal active and requested upstream SHAs; never require a SHA mismatch for that status.
- **Formatter, not transport:** existing applied attach snapshots and previously written records do not migrate. The next briefing composition applies the narrowed pure predicate to the same data.
- **Do not broaden sibling scope:** `internal/cli/capturebuilds_injail_test.go`, `internal/cli/programs.go`, and the `CaptureBuildStatus` doc-comment's `yolo programs ls` mention belong to `programs-ls-revert`.
- **Tests must pin the caller:** helper-only table tests would remain green if briefing composition stopped calling the formatter. The `BriefingContent` test and staged `AGENTS.md` launch test must exercise real call paths.
- **Refusal invariants are executable, not merely fences:** the patch-failure and failed-newer-build refusal tests must pass unchanged; protecting refusal files from edits alone is not verification.
