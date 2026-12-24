---
title: "Plan: finish notch convergence (one RMW rule)"
date: 2026-12-24
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task rmw1, prove item 28 in Task rmw2, then record the landed build in Task rmw3"
depends-on:
  - notch-convergence.md
tags: [plan, notches, render, rmw, config-ownership]
summary: "Implementation handoff for the sole unbuilt part of notch-convergence.md: make the jail and host RMW writer obey a derive's in_full declaration while asserting every other computed key leaf by leaf."
---

# Plan: finish notch convergence's RMW rule

**Design:** [`notch-convergence.md`](notch-convergence.md), especially item 28 in
[§4](notch-convergence.md#4-the-ordered-build-list), and the decided
[`OQ-CO15`](../reference/config-ownership.md#OQ-CO15) rule. The design wins on behavior; the
current tree wins on facts. This plan covers only the remaining `D11`/`NC-D77` work. Every other
notch-convergence item is already built, superseded, or handed off by the design record.

## Current seam

`renderPlannedSurface` in `internal/entrypoint/packsurfaces.go` already places a derive's `in_full`
keys in `surfaceLayers.inFull`. The stateful writer receives that ownership list, but the RMW arm
of `writeSurfaceThrough` drops it. Consequently `renderSurfaceRMWSurface`, `composeRMWSurface`,
`applyRMWLayers`, and `regenerateManagedTables` still infer wholesale ownership from every
object-valued computed key.

At the host, `buildHostLayer` already separates the derive into whole tables, asserted leaves, and
the selection record, but the `ModeRMW` branch currently hands the writer only `hl.tables` as
`computed`. Host leaves instead reach RMW through `surfaceContribs.hostLeaves`. That is the second
part of the same seam: the host RMW write and observe-preview paths must forward the **full
computed assertion**, not just the whole-table subset, while forwarding the whole-table ownership
list separately. Keep the host selection and stale-leaf clearing records; convergence means one
fold consumes all of the facts, not that those records disappear.

## Invariants for the work

- A computed table is regenerated wholesale only when its top-level key is named in `inFull` and
  its value is an object. An empty or nil `inFull` list means **no** wholesale computed tables.
- Every other computed assertion is applied leaf by leaf after wholesale tables and before the
  surface's `managed` layer. Undeclared object siblings survive; nil leaves delete only their path;
  host-computed nil stripping and jail tombstones retain their existing input semantics.
- Computed assertions, whether wholesale or leaf-wise, are attributed to
  `agentcfg.LayerComputed` in `rmwProvenance`.
- `rmwListOutcome.apply` treats only `inFull` tables and directly asserted list paths as replacing
  a `config-list` path. A list below a merely asserted computed sibling remains reconcilable.
- The pure observe composition and the write use the same fold and therefore produce identical
  bytes and refusal behavior.
- The host `ModeRMW` write and preview receive both products from the same `buildHostLayer`: the
  complete computed assertion and a separate `inFull` ownership list. Forwarding only the
  whole-table subset is not sufficient; neither is folding whole ownership into a second map
  inferred from value shape.

## Tasks

### Task rmw1: Make RMW honor computed `in_full` and assert all other computed leaves

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/entrypoint/packsurfaces.go`, `internal/entrypoint/surfaceloop.go`,
  `internal/entrypoint/hostrender.go`, `internal/entrypoint/prism.go`, and
  `internal/entrypoint/*_test.go`
- **Verify:**
  `go test -short -timeout 600s ./internal/entrypoint -run 'RMW|Rmw|rmw|ComputedInFull|Provenance|List'`
- **Criteria:**
  - **c1:** Add a production-path regression test that drives `renderPlannedSurface` through
    `writeSurfaceThrough` to `renderSurfaceRMWSurface`. Its synthetic derive declares one
    object-valued key in full and returns another undeclared object with an existing sibling and a
    nil tombstone. The first table is replaced wholesale; the undeclared object's asserted leaves
    are written without deleting the sibling; the tombstoned leaf is deleted; and an empty
    `inFull` list does not replace any computed object.
  - **c2:** Thread `surfaceLayers.inFull` through the RMW arm of `writeSurfaceThrough` into
    `renderSurfaceRMWSurface`, `composeRMWSurface`, and `applyRMWLayers`.
  - **c3:** On every host `ModeRMW` write and observe-preview path, pass the complete computed
    assertion (the result of composing `hl`'s wholesale tables, asserted leaves, and applicable
    selection), not only `hl.tables`, and pass the separate whole-table ownership list from
    `tables` as `inFull`. Preserve the host leaf/selection clear records and their stale-value
    retirement. Add a host-path production regression test that would fail if either the complete
    assertion or the independent whole-table list were dropped.
  - **c4:** Change `regenerateManagedTables` to replace only object-valued computed keys named by
    `inFull`. Then apply the remainder of `computed` with
    `applyRMWLayer(..., force=true, deleteNulls=true, appendArrays=false)` after wholesale-table
    regeneration and before `managed`. Keep the existing host pruning of empty objects and never
    treat `len(inFull) == 0` as a legacy fallback.
  - **c5:** Extend `rmwProvenance` and `rmwRender.provenance` to receive the complete `inFull` data.
    Attribute whole `inFull` tables and every non-wholesale computed assertion to
    `agentcfg.LayerComputed`, so previous computed-only writes retire correctly without claiming
    an unasserted sibling. Preserve the host records that retire stale computed leaves and
    selections.
  - **c6:** Give `rmwListOutcome.apply` the same replacement set as the writer: only object-valued
    computed keys named in `inFull`, plus paths directly replaced by other asserted layers. Update
    list-path tests so a list beside a leaf assertion is reconciled, while a list under an
    `inFull` table remains suspended.
  - **c7:** Keep `ModeRMW` observe composition byte-identical to the write and preserve TOML
    null/tombstone deletion, overlay precedence, managed precedence, defaults, repair notices,
    and dropped-entry notices for wholesale tables. No second host-only RMW fold is introduced.
- **Change:** Follow the computed layer's ownership data instead of re-inferring ownership from Go
  value shape. Keep the stateful path unchanged except where a shared helper signature needs the
  same `inFull` fact, and update call sites and production-path tests together.
- **Fence:** Do not rework config ownership schema, `stateful` semantics, derives, or pack
  manifests; do not complete the separate default-cutover handoff in
  `claude-login-without-interception.md`. Do not alter behavior already marked built in the design.
- **Commit:** `fix(render): honor in_full in the rmw writer`

### Task rmw2: Verify the shared RMW path, including a live nested-jail check

- **After:** rmw1
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** Targeted entrypoint tests, the development bundle, and a throwaway nested-jail
  workspace; no source edits are expected.
- **Verify:** Run the Task rmw1 targeted command; then run `just build-dev-bundle` and invoke the
  emitted launcher **by absolute path from a throwaway workspace**. Exercise the production RMW
  fixture with that launcher, entering a nested jail for the check rather than a bare `yolo` or a
  separately installed binary. Record
  `podman info --format '{{.Host.Security.Rootless}}'` alongside the result as required by
  `AGENTS.md`.
- **Criteria:**
  - **c1:** The targeted Go command passes from the changed tree, and `git diff --check` is clean.
  - **c2:** The live nested-jail evidence shows the same ownership cases as Task rmw1: a declared
    whole table is replaced, an undeclared computed object preserves an unasserted sibling, and a
    tombstoned leaf disappears. It also shows the host-side computed assertion and whole-table
    ownership list both arrived on the rendered path, rather than proving only the jail's case.
  - **c3:** Item 28 is not marked built on the strength of the targeted Go test alone. Its build
    evidence must include the launcher path, nested-jail command and output, and the reported
    podman rootless setting. If the runtime cannot perform the nested check, record that concrete
    access or tooling limitation rather than claiming the item verified.

### Task rmw3: Record item 28 built only after verification evidence exists

- **After:** rmw2
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/plans/notch-convergence.md` and this companion plan
- **Verify:** Run the plan's targeted store-free plan check after the docs edit.
- **Criteria:**
  - **c1:** Update the source plan's status, item 28 row, `next`, and `NC-D77` build cell to name the
    landed commit and its regression tests only after Task rmw2 has supplied the required evidence.
  - **c2:** State the remaining verification limits explicitly; a nested-jail pass is not a claim
    about reachability on a real rootless host where the design's carve-out applies.
  - **c3:** Advance this companion plan only as its evidence and the repository's documentation
    lifecycle permit; do not use completion prose to erase an outstanding nested-jail obligation.
