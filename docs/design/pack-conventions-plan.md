---
title: "Plan: pack-file conventions (PC-D4)"
date: 2026-10-05
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 (remainder of PC-D4): drop .pi/agent/yolo-ext/<name> from unmodifiedExtensionProblems (internal/packdecl/patchedext.go:291) and add unit tests for unmodifiedExtensionProblems and an [[exposes]] registering slot in internal/packload/patchedtrees_test.go"
depends-on:
  - pack-conventions.md
tags: [packs, manifest, conventions, plan]
summary: "Build plan for the remaining unbuilt piece of pack-conventions.md (PC-D4): 87b32e4f3 already shipped LintPatchedTrees, both callers, and patchedExtensionProblems; only unmodifiedExtensionProblems (internal/packdecl/patchedext.go:291) and an [[exposes]] registering-slot unit test remain. C1–C3 are closed/not built (PC-D16..PC-D18), and PC-D15 shipped on 2026-10-06."
---

# Plan: pack-file conventions ([PC-D4](pack-conventions.md#PC-D4))

**Status:** 2026-12-07, audited at `0de234fef69a` (`DECIDED`, partially built).
[OQ-PC1](pack-conventions.md#OQ-PC1), [OQ-PC2](pack-conventions.md#OQ-PC2), and
[OQ-PC3](pack-conventions.md#OQ-PC3) are settled to keeping the written form as designer decisions
[PC-D16](pack-conventions.md#PC-D16), [PC-D17](pack-conventions.md#PC-D17), and
[PC-D18](pack-conventions.md#PC-D18) (reversible by the owner) under
[OQ-RC19](../reference/config/rulings.md#OQ-RC19). [PC-D15](pack-conventions.md#PC-D15) shipped on
2026-10-06 (`b843cf1e5`, `0da66904a`). Commit `87b32e4f3` already landed the `LintPatchedTrees(p, set)`
implementation (`internal/packload/patchedtrees.go`, reading both `Manifest.Slots()` and legacy
`files` registering slots), both callers (`internal/cli/pack.go:924`,
`internal/cli/run/patchedtrees.go:190`), and the agent-neutral `patchedExtensionProblems` refusal
(`internal/packdecl/patchedext.go:195`). Only the remainder of **[PC-D4](pack-conventions.md#PC-D4)**
remains to build.

**Precedence:** [`pack-conventions.md`](pack-conventions.md) wins on behavior; the current tree
wins on facts.

---

## Tasks

### Task t1: Finish PC-D4 — drop hardcoded pi path from unmodifiedExtensionProblems and cover [[exposes]] registering slots in tests ([PC-D4](pack-conventions.md#PC-D4))

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/packdecl/patchedext.go`, `internal/packdecl/patchedext_test.go`, `internal/packload/patchedtrees_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/packdecl ./internal/packload`
- **Criteria:**
  - **c1:** `unmodifiedExtensionProblems` (`internal/packdecl/patchedext.go:290-294`) gives an agent-neutral missing-`into` refusal with no `.pi/agent/yolo-ext/<name>` or other agent-specific path (matching `patchedExtensionProblems` at line 195).
  - **c2:** `internal/packdecl/patchedext_test.go` asserts that `unmodifiedExtensionProblems` refuses a missing `into` without naming `.pi/` or `yolo-ext`.
  - **c3:** `internal/packload/patchedtrees_test.go` asserts that `LintPatchedTrees` derives its list hint from a synthetic `[[exposes]]` registering slot (`Manifest.Slots()`) without `"pi/settings"` or `"/packages"` (alongside the existing legacy `[[files]]` slot and no-slot checks); targeted tests pass.

- **Settled, do not re-open:** [PC-D4](pack-conventions.md#PC-D4), [PC-D10](pack-conventions.md#PC-D10), and [AGENTS.md](../../AGENTS.md) (*"Core does not know what an agent is"*). Do not re-edit `LintPatchedTrees` or its callers (already landed in `87b32e4f3`).
- **Tests first:** Add a red-first test in `internal/packdecl/patchedext_test.go` asserting that `unmodifiedExtensionProblems` with empty `Into` contains neither `.pi/` nor `yolo-ext`, and add an `[[exposes]]` registering-slot subcase in `internal/packload/patchedtrees_test.go` (`TestThePatchedTreeLintNamesTheListEntryToAdd`).
- **Change:** Remove `, e.g. ".pi/agent/yolo-ext/<name>"` from `unmodifiedExtensionProblems` (`internal/packdecl/patchedext.go:291`).
- **Fence:** Do not build C1, C2, or C3 (closed by [PC-D16](pack-conventions.md#PC-D16)–[PC-D18](pack-conventions.md#PC-D18)).
- **Commit:** `fix(packdecl): drop hardcoded pi path from unmodifiedExtensionProblems`

## Closed (not built)

- **C1 ([PC-D18](pack-conventions.md#PC-D18))**, **C2 ([PC-D16](pack-conventions.md#PC-D16))**,
  and **C3 ([PC-D17](pack-conventions.md#PC-D17))**: settled to keeping the written form;
  `home/`, `overlays/`, `pack.toml`, and `loophole.toml`
  ([`pack-system.md`](../reference/pack-system.md#grouped-pack-toml),
  [OQ-RC19](../reference/config/rulings.md#OQ-RC19)) are the shipped conventions.

## Answered in review (2026-10-05)

- **Does the patched-tree pipeline read the resolved copy?** No. Every call site takes the
  selection as loaded.
- **What does an empty posture left by a skipped field do?** It validates
  (`validateAutonomyPosture` accepts one), so an older read keeps the launch flags and drops every
  key. Recorded in the design's [§7](pack-conventions.md#7-considered-and-not-proposed) row for
  the posture spelling, which was handed to [OQ-M1](../reference/pack-system.md#OQ-M1).
- **Does anything host-side match a shared-dir hook's `at` against the pack's machine `state`?**
  Fixed by [PC-D15](pack-conventions.md#PC-D15) (`b843cf1e5`, `0da66904a`): every host read now
  refuses it.
