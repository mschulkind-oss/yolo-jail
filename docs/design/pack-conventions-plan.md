---
title: "Plan: pack-file conventions (PC-D4)"
date: 2026-10-05
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 (PC-D4): update LintPatchedTrees (internal/packload/patchedtrees.go:229-256) and its callers (internal/cli/pack.go:923, internal/cli/run/patchedtrees.go:190) to derive list hints from registering slots, and drop the hardcoded pi path from patchedExtensionProblems (internal/packdecl/patchedext.go:196)"
depends-on:
  - pack-conventions.md
tags: [packs, manifest, conventions, plan]
summary: "Build plan for the one remaining unbuilt decision of pack-conventions.md (PC-D4): removing hardcoded pi/settings and .pi/agent/yolo-patched/<name> from core's patched-tree lint and missing-into refusal. C1–C3 are closed/not built (PC-D16..PC-D18), and PC-D15 shipped on 2026-10-06."
---

# Plan: pack-file conventions ([PC-D4](pack-conventions.md#PC-D4))

**Status:** 2026-12-07, audited at `95767957c45b` and advanced to `DECIDED`.
[OQ-PC1](pack-conventions.md#OQ-PC1), [OQ-PC2](pack-conventions.md#OQ-PC2), and
[OQ-PC3](pack-conventions.md#OQ-PC3) are settled to keeping the written form as designer decisions
[PC-D16](pack-conventions.md#PC-D16), [PC-D17](pack-conventions.md#PC-D17), and
[PC-D18](pack-conventions.md#PC-D18) (reversible by the owner) under
[OQ-RC19](../reference/config/rulings.md#OQ-RC19). [PC-D15](pack-conventions.md#PC-D15) shipped on
2026-10-06 (`b843cf1e5`, `0da66904a`). Only **[PC-D4](pack-conventions.md#PC-D4)** remains to
build.

**Precedence:** [`pack-conventions.md`](pack-conventions.md) wins on behavior; the current tree
wins on facts.

---

## Tasks

### Task t1: Derive patched-tree lint hints from registering slots and drop hardcoded pi paths ([PC-D4](pack-conventions.md#PC-D4))

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/packload/patchedtrees.go`, `internal/packload/patchedtrees_test.go`, `internal/packdecl/patchedext.go`, `internal/packdecl/patchedext_test.go`, `internal/cli/pack.go`, `internal/cli/run/patchedtrees.go`
- **Verify:** `go test -short -timeout 120s ./internal/packdecl ./internal/packload ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** `packload.LintPatchedTrees` (`internal/packload/patchedtrees.go`) derives its list hint (`surface` and `path`) from registering slots (`s.Register != nil` across `other.Decl.Slots()`, covering both `[[exposes]]` and legacy `[[files]]` slots) declared in the provided pack set, with no hardcoded `"pi/settings"` or `"/packages"` string in core.
  - **c2:** When no registering slot is declared in the provided pack set, `LintPatchedTrees` names the entry `~/<into>` (`c.TreeListEntry()`) with no agent name and no surface path.
  - **c3:** Both production callers pass the relevant pack set: `notePatchedTrees` (`internal/cli/run/patchedtrees.go`) passes the selected `packs`, and `yolo pack lint` (`internal/cli/pack.go`) passes `packload.Embedded()` plus the linted pack ([PC-D10](pack-conventions.md#PC-D10)).
  - **c4:** `patchedExtensionProblems` and `unmodifiedExtensionProblems` (`internal/packdecl/patchedext.go:196,293`) give agent-neutral missing-`into` refusals with no `.pi/agent/yolo-patched/<name>`, `.pi/agent/yolo-ext/<name>`, or other agent-specific path.
  - **c5:** Unit tests cover synthetic registering slots (both `[[exposes]]` and `[[files]]`, e.g. `foo/settings` at `/extensions`), no registering slots, both missing-`into` refusal messages, and both production callers; targeted tests pass.

- **Settled, do not re-open:** [PC-D4](pack-conventions.md#PC-D4), [PC-D10](pack-conventions.md#PC-D10), and [AGENTS.md](../../AGENTS.md) (*"Core does not know what an agent is"*).
- **Tests first:** Add red-first tests in `internal/packload/patchedtrees_test.go` and `internal/packdecl/patchedext_test.go` asserting that `LintPatchedTrees` names a synthetic registering slot's `Register.Surface`/`Register.Path` without `"pi/settings"`, names `~/<into>` with no agent name when no registering slot is selected, and neither `patchedExtensionProblems` nor `unmodifiedExtensionProblems` contains a `.pi/` path.
- **Change:** Update `LintPatchedTrees` (or add a set-aware variant called by both production callers) to inspect registering slots via `Manifest.Slots()` across the pack set; update `internal/cli/run/patchedtrees.go` and `internal/cli/pack.go`; replace the hardcoded `.pi/agent/yolo-patched/<name>` and `.pi/agent/yolo-ext/<name>` examples in `internal/packdecl/patchedext.go`.
- **Fence:** Do not build C1, C2, or C3 (closed by [PC-D16](pack-conventions.md#PC-D16)–[PC-D18](pack-conventions.md#PC-D18)).
- **Commit:** `fix(packload): derive patched-tree lint hints from registering slots`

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
