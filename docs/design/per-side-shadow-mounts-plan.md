---
title: "Empty per-side shadow mounts on repo migration — implementation plan seed"
date: 2026-12-10
status: draft
stage: DESIGN
next: "Wait on OQ-PSM1 in per-side-shadow-mounts.md, then expand this seed against the live tree"
depends-on:
  - per-side-shadow-mounts.md#OQ-PSM1
tags: [plan-seed, storage, per-side-paths, mounts, podman]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting per-side-shadow-mounts.md; not a build hand-off until OQ-PSM1 is ruled."
vantage:
  status-chip: true
---

# Empty per-side shadow mounts on repo migration — implementation plan seed

**Status:** 2026-12-10 — seeded during design; not a hand-off, and incomplete until [`per-side-shadow-mounts.md`](per-side-shadow-mounts.md) is accepted.

> **Precedence rule.** [`per-side-shadow-mounts.md`](per-side-shadow-mounts.md) wins on all behavior decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-PSM1](per-side-shadow-mounts.md#OQ-PSM1) is ruled:

1. **Shared per-side shadow candidate resolver:**
   - `internal/perside/perside.go` (`DefaultRels`, `UserRels`, `ShadowCandidates`, `ValidRel`) — single source of truth for `.venv`, `node_modules`, `mise` venvs, and `per_side_paths`.
   - `internal/macosuser/orchestrator.go` (`perSideManifests`, `perSideSharedPaths`) — existing manifest table (`package.json`, `pyproject.toml`, `requirements.txt`, `Pipfile`) to unify into `internal/perside` if [OQ-PSM1](per-side-shadow-mounts.md#OQ-PSM1) chooses Option B.
   - Blocked on [OQ-PSM1](per-side-shadow-mounts.md#OQ-PSM1) — whether `DefaultRels` stays unconditional (Option A), filters on manifests and non-empty host/shadow directories (Option B), or reads a new config opt-out key (Option C, which would also touch `internal/config/validate.go`, `internal/config/config.go`, `internal/render/configkeys.go`, and `internal/cli/run/posturelock_test.go`).
2. **Container mount assembly and sibling consumers (must stay in sync per [`PSM-D3`](per-side-shadow-mounts.md#PSM-D3)):**
   - `internal/cli/run/mounts.go` (`venvShadowMountArgs`, `perSideShadowCandidates`).
   - `internal/cli/run/workspaceskills.go` (`perSideShadowRels`) — workspace-skill exclusion must read the exact set mounted.
   - `internal/cli/run/persistencemap.go` (`persistenceMapForSources`) — persistence map entries for shadowed paths.
   - Existing unit tests to check/update when behavior changes: `internal/cli/run/persidedefaults_test.go`, `internal/cli/run/assemble_test.go`, `internal/cli/run/wsstatelinks_test.go`, `internal/cli/run/keeperrescue_test.go`, `internal/perside/perside_test.go`.
3. **In-jail briefing and user/reference docs ([`PSM-D2`](per-side-shadow-mounts.md#PSM-D2)):**
   - `internal/jailcontent/persistencesection.go` (`persistenceSection`) and `internal/jailcontent/persistencesection_test.go` — add concise note that active per-side shadow mountpoints cannot be removed with `rm -rf` while the container is running (`Device or resource busy`).
   - [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md#workspace-mounts-and-host-files) (`[^leftover]` footnote).
   - `internal/cli/config_ref.txt` (`per_side_paths` and `Venvs & Python` sections).
   - [`docs/reference/jail-state-separation-design.md`](../reference/jail-state-separation-design.md#why-the-three-changes-are-one-change) (shadow-mountpoint note).
   - Check whether the `jail-mechanics` skill storage topic in the tree should also carry the one-line `EBUSY` note.
