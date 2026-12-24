---
title: "Backlog — implementation plan for the three settled Stage E follow-ups"
date: 2026-12-24
status: accepted
stage: DECIDED
planning-actions: none
next: "Build the three independent tasks below: clarify the advisory DAC posture, refuse cross-pack config-overlay leaf collisions, and unify jail skills destination resolution with the host path"
depends-on: [BACKLOG.md]
tags: [plan, backlog, packs, config-overlay, skills, host-files]
summary: "Implementation handoff for the three bounded changes owed by BACKLOG.md's settled Stage E decisions: OQ-BK2, OQ-BK3/OQ-CO, and OQ-S4."
---

# Backlog — implementation plan for the settled Stage E follow-ups

**Written against:** `dc59cafe3f756cba6531bbe8f491cd198269990b`, 2026-12-24.
[`BACKLOG.md`](BACKLOG.md) is the deciding record and the one implementable list. This
companion plan turns only the three decisions it says carry build work into buildable tasks:
[OQ-BK2](BACKLOG.md#OQ-BK2), [OQ-BK3](BACKLOG.md#OQ-BK3), and
[OQ-S4](BACKLOG.md#OQ-S4). [OQ-BK1](BACKLOG.md#OQ-BK1) and
[OQ-E4](BACKLOG.md#OQ-E4) are closed with no build owed; do not schedule them.
The numerous maintenance and environment entries later in the backlog remain separate work and
are not silently absorbed into these tasks.

The three tasks are independent. Precedence: the design record wins on behavior, the current tree
wins on exact cosmetic facts, and this plan is the first thing to be wrong. Stop and report rather
than inventing a replacement seam if a named caller or invariant is absent.

## Tree facts this plan rests on

- `internal/entrypoint/hostfiles.go`'s `hostFileModes` and
  `internal/entrypoint/hostfilestree.go`'s `hostFileTreeMode` already implement the settled
  `0o444`/`0o555` pairing. This is a wording task, not a permission or render-fingerprint change.
- `internal/packoverlay/packoverlay.go`'s `Collect` is the whole-pack join after active-posture
  gating. It already owns `OverlaySet.Problems` and is the common effectful choke point used by
  launch staging and host application.
- `internal/packload/footprint.go`'s `FootprintOf` and `Collisions` are the static footprint/check
  path. A claim-level representation must stay usable there without introducing a
  `packload` → `packoverlay` dependency (which the existing package boundaries deliberately avoid).
- `internal/packload/mergedest.go`'s `ResolveDestinations` already resolves declared and borrowed
  destinations for the host path and jail files. `internal/jailcontent/skills.go`'s `SkillPlan`
  currently has the old global fan-out behavior; `internal/cli/run/prepare.go` supplies its pack
  sources and targets. That jail path must consume the resolved set rather than implement a
  second approximation of destination borrowing.
- `yolo pack footprint` must report the same delivery facts the host and jail writers consume.
  A display-only inference that disagrees with either writer is not completion.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/cli/config_ref.txt`, `docs/reference/composed-file-permissions.md` | State the advisory DAC limitation where `readonly` is introduced; record the settled [`OQ-BK2`](BACKLOG.md#OQ-BK2)/[`OQ-B`](pack-host-management-plan.md#open-questions) ruling and point kernel-enforcement users to `mounts` | `bk2-advisory-dac` |
| `internal/packoverlay`, `internal/packload`, related tests, `docs/reference/pack-system.md`, `docs/reference/config-ownership.md` | Add pure leaf-keypath collision detection at static footprint and active overlay collection choke points | `bk3-overlay-collisions` |
| `internal/cli/run/prepare.go`, `internal/jailcontent/skills.go`, pack footprint, related tests and docs | Resolve jail skill destinations per pack and report declared versus borrowed destinations honestly | `s4-jail-skills` |

## Reuse and traps

- **Do not replace DAC with mounts in the [`OQ-BK2`](BACKLOG.md#OQ-BK2) task.** The settled behavior keeps all four
  `host_files` modes and the existing `0o444`/`0o555` bits. `mounts` is the documented answer for
  kernel-enforced read-only access, not a hidden mode rewrite.
- **Detect collisions on JSON keypath segments, not raw strings.** Scalars, arrays, empty objects,
  and explicit `null` are leaves; non-empty objects recurse. `a.b` collides with itself and with
  `a.b.c`, but `a.b` and `a.c` are allowed. Empty `{}` contributes no leaf.
- **Keep same-pack and `config-list` behavior.** Later declarations in one pack continue to fold as
  today. `config-list` union/dedup is not an overlay-key collision. The rule is only between
  distinct packs' overlay leaf claims.
- **Gate before effectful collision refusal.** Host-only, `when_pack`, profile, and autonomy gating
  decide which overlays are active. A skipped contribution does not collide at launch or host
  apply. Static footprint checks may refuse an unconditional overlap and otherwise compare only
  combinations that can be active together.
- **Preserve `ResolveDestinations` as the one rule.** The jail must not widen a contribution that
  declares `into`; an omitted `into` may borrow every audience-matching destination. Built-ins and
  workspace skills still use the destination's `ProjectDirs` and `Reserved` rules.
- **Keep borrowed reporting distinguishable.** A destination created by an explicit `into` is not
  the same provenance as a destination inferred for a zero-ceremony or otherwise unresolved
  contribution, even when the final delivery path is identical.

## Tasks

### Task bk2-advisory-dac: Make the settled `readonly` DAC posture explicit

- **After:** none
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `internal/cli/config_ref.txt`, `docs/reference/composed-file-permissions.md`
- **Verify:** targeted CLI/config-reference and documentation tests selected for these files; otherwise `tillr-item sync --check-plan docs/plans/BACKLOG-plan.md --root . --json` for plan integrity
- **Criteria:**
  - **c1:** `config_ref.txt` states on the `host_files` `readonly` mode line itself that `0o444`/`0o555` is an advisory DAC posture, names UID-0 agents and `chmod +w` as bypasses, and directs users who need kernel enforcement to `mounts`; the warning is not deferred to a trailing note.
  - **c2:** `composed-file-permissions.md` records [OQ-BK2](BACKLOG.md#OQ-BK2), including its [E1](BACKLOG.md#E1)/[E2](BACKLOG.md#E2) and [OQ-B](pack-host-management-plan.md#open-questions) scope, as settled: keep all four modes and the existing mode-bit pairing, while describing `0o444`/`0o555` as advisory rather than kernel enforcement.
  - **c3:** No runtime source, mode table, mode-bit constant, render path, or render fingerprint changes as part of this task.

### Task bk3-overlay-collisions: Refuse cross-pack `config-overlay` leaf collisions

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/packoverlay` and its tests, `internal/packload/footprint.go` and its collision tests, shared helper code if needed, `docs/reference/pack-system.md`, `docs/reference/config-ownership.md`
- **Verify:** targeted `go test -short` for the touched `internal/packoverlay` and `internal/packload` packages, plus the repository's documentation checks for the changed reference docs
- **Criteria:**
  - **c1:** A pure helper flattens manifest and conventional overlay payloads to sorted leaf keypaths, treating scalars, arrays, empty objects, and explicit `null` tombstones as leaves, and detects exact or strict ancestor/descendant collisions only when the claims come from distinct packs on the same target surface.
  - **c2:** `packoverlay.Collect` runs that helper over the resolved active overlays after `host_only`, `when_pack`, profile, and autonomy gating and appends every collision to `OverlaySet.Problems`, so launch staging and `yolo host apply` refuse before writing. Each problem names both pack names, the target surface, and the colliding keypath(s), and supplies a concrete next step.
  - **c3:** `packload.FootprintOf` / `Collisions` expose leaf-keypath claims for `yolo pack footprint` and `yolo check`, refusing the same exact and prefix overlaps while respecting statically knowable gate compatibility; disjoint sibling leaves remain allowed.
  - **c4:** Same-pack declarations, disjoint keys, and `config-list` contributions keep their existing behavior. Empty `{}` contributes no collision claim.
  - **c5:** Tests cover exact leaf clash, ancestor/descendant clash, `null` tombstone clash, disjoint siblings under one parent (allowed), same-pack overlays (allowed), empty object (allowed), active and inactive gate combinations, both pack names in the refusal, and the existing multi-pack fold behavior where keys are disjoint.
  - **c6:** `docs/reference/pack-system.md` and `docs/reference/config-ownership.md` document cross-pack same-leaf/prefix refusal, the allowed disjoint-key collaboration, the active-gate boundary, and the `config-list` exclusion.

### Task s4-jail-skills: Apply `ResolveDestinations` to the jail skills path

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/prepare.go`, `internal/jailcontent/skills.go`, `internal/packload/footprint.go`, `internal/cli/run/packskillsdelivery_test.go`, related footprint tests, `docs/reference/pack-system.md`, `docs/reference/agent-briefings.md`
- **Verify:** targeted `go test -short` for `internal/cli/run`, `internal/jailcontent`, and `internal/packload`, plus the repository's documentation checks for the changed reference docs
- **Criteria:**
  - **c1:** `internal/cli/run/prepare.go` resolves the selected pack set through `packload.ResolveDestinations` for jail skills and passes the resolved, per-pack destination facts into `jailcontent`; the jail does not recompute a second global fan-out rule.
  - **c2:** `jailcontent.SkillPlan` restricts an explicit `into` contribution to exactly its resolved destinations, while a contribution with no `into` borrows every matching destination allowed by its `agents` audience, preserving addressed and zero-ceremony content packs.
  - **c3:** A unique declared `into` still creates its destination without requiring an agent pack to be selected. Two packs may declare the same `into`, with one staging target and the existing fatal skill-name collision check. No selected destination leaves omitted-`into` contributors inert.
  - **c4:** Built-in and workspace skills retain their existing delivery to every declared destination, including `ProjectDirs` skips and `Reserved` fences; changing pack fan-out does not remove or broaden those layers.
  - **c5:** `yolo pack footprint` distinguishes explicitly declared destinations from borrowed destinations and matches the host and jail delivery plans instead of merely reporting the final path.
  - **c6:** Parity tests replace the old global-broadcast and host/jail-disagreement assertions with explicit `into` narrowing and omitted-`into` borrowing on both notches; they keep the unique destination/no-agent-pack case and audience filtering.
  - **c7:** `docs/reference/pack-system.md#skills-fanout-s4` and `docs/reference/agent-briefings.md` describe the shared `ResolveDestinations` rule, declared versus borrowed destinations, and audience filtering at both notches.

## Completion boundary

Landing these tasks does not retire the backlog: [`BACKLOG.md`](BACKLOG.md) also carries independent maintenance,
verification, and future-work entries. When each task lands, update only its settled decision's
status/build ledger in the affected reference where that decision requires it; do not mark the
whole backlog complete merely because Stage E's three bounded follow-ups are built.
