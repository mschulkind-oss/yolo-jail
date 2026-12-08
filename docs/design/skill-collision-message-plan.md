---
title: "Skill name collision refusals: build hand-off"
date: 2026-12-08
tags: [plan, skills, packs, cli, ux, errors]
summary: "Tree-grounded implementation hand-off for concise, grouped, and actionable skill name collision refusals (SCM-D1–SCM-D3)."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t3 in order: packsrc/packload NamespaceStep and display source paths, hostskills grouping and concrete CLI-verb step formatting, and caller/test updates"
depends-on:
  - skill-collision-message.md
---

# Skill name collision refusals: build hand-off

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-08. Planning only; no
runtime changed by this document. **Design:**
[`skill-collision-message.md`](skill-collision-message.md) (`SCM-D1`–`SCM-D3` settled as designer
decisions from the operator request, reversible by the owner). Precedence: the design wins on
behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong.

## Map

| Path | Change |
| :--- | :--- |
| `internal/packsrc/references.go`, `internal/packsrc/naming.go`, `internal/packsrc/naming_test.go` | Add `NamespaceStep string` on `PackReference`, populated in `naming.go` when a non-shipped pack is resolved bare (source `AcceptNamesStep()` for `scope.source.Bare`, `entryBareStep(..., false)` for entry-level `bare = true`). |
| `internal/config/packs.go`, `internal/config/readablepacks.go`, `internal/config/packresolve.go`, `internal/config/packprojection.go` | Carry `NamespaceStep` beside `BareStep` on `PackEntry` and copy it onto `packload.Pack`. |
| `internal/packload/packload.go`, `internal/packload/packtreerecord.go`, `internal/packload/packtreerecord_bare_test.go` | Add `NamespaceStep` on `Pack` and `PackTreeRecord` (so attach preserves it); add `Pack.DisplaySourcePath(path, home string) string` returning pack-relative slash paths for non-local packs and `~`-shortened `SourcePath` for local packs. |
| `internal/jailcontent/skills.go`, `internal/jailcontent/skillinventory.go`, `internal/cli/run/jailskills.go` | Carry `NamespaceStep` and `Local` on `PackSkillSource` alongside `BareStep`. |
| `internal/hostskills/compose.go`, `internal/hostskills/composeinto_test.go`, `internal/hostskills/compose_test.go` | Add `NamespaceStep` and `Local` on `Layer`/`Claim`; wire `PackLayer` to `p.DisplaySourcePath`; add `CollisionGroup`, `GroupCollisions`, and `CollisionGroup.Message()`; update `CollisionError` and `Collision.step()` to group identical collisions across destinations and emit concrete `yolo` CLI verbs (`SCM-D1`–`SCM-D3`). |
| `internal/cli/applyhostskills.go`, `internal/cli/check/packs.go` | Route `reportSkillCollisions` and `yolo check`'s pack skill collision loop through `hostskills.GroupCollisions` so all three refusal surfaces deduplicate identically. |
| `internal/cli/run/skillcollision_test.go`, `internal/cli/run/pluginagent_test.go`, `internal/cli/check/pluginagent_test.go`, `internal/cli/applyhostskillscompose_test.go` | Update assertions for grouped output, concrete CLI-verb advice, and pack-relative non-local paths; add multi-destination grouping and fetched-pack SHA-path-free regression tests. |

## Reuse and engineering choices

- **Reuse existing `packsrc` command builders:** `SourceDefinition.AcceptNamesStep()` and
  `entryBareStep(origin, handle, table, false)` in `internal/packsrc/references.go` already emit
  properly shell-quoted `yolo config set ... --user` commands. Reuse them directly for
  `PackReference.NamespaceStep` rather than inventing a second formatter.
- **Keep `Pack.SourcePath` intact:** Other callers (such as `internal/cli/run/packloopholes.go`
  and `internal/cli/hostpackresolve_test.go`) expect `Pack.SourcePath` to return the resolved host
  path. Introduce `Pack.DisplaySourcePath(path, home string) string` (or a small helper in
  `packload`) for `PackLayer` so non-display callers do not drift.
- **Keep `hostskills.Collisions(dests)` unchanged:** Returning per-destination `Collision` slices
  preserves every existing unit test of `Collisions`, while `GroupCollisions(cols)` provides the
  pure grouping layer consumed by `CollisionError`, `applyhostskills.reportSkillCollisions`, and
  `check/packs.go`.
- **Attach parity:** `PackTreeRecord` (`internal/packload/packtreerecord.go`) persists `BareStep`
  in `pack-trees/.live` so an attach prints the same command as a fresh launch. Persist
  `NamespaceStep` beside it for the same reason.

## Traps and gates

- **Do not break `~` shortening on macOS or in temp dirs:** Only replace a `home` prefix when
  `home != ""` and the path is genuinely under `home` (`filepath.Rel(home, p)` without `..`), so
  paths in `t.TempDir()` outside `$HOME` stay intact.
- **Do not merge differing collisions for the same skill name:** A wrapped plugin's inner skill
  collides at `pi` and `copilot` but not at Claude Code; keep the grouping key strict over the
  claim sequence and step so differing claims never merge.
- **Check all three callers:** Updating only `CollisionError` leaves `yolo host apply`
  (`applyhostskills.go`) and `yolo check` (`check/packs.go`) repeating per destination.
- **Gates:** Run `just format`, targeted `go test -short -timeout 120s` across touched packages,
  `just build-dev-bundle` + nested smoke check from a throwaway workspace (per `AGENTS.md`), and
  verify `just check-ci` before landing.

## Tasks

### Task t1: Thread `NamespaceStep` and add `Pack.DisplaySourcePath`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/packsrc/references.go`, `internal/packsrc/naming.go`,
  `internal/packsrc/naming_test.go`, `internal/config/packs.go`,
  `internal/config/readablepacks.go`, `internal/config/packresolve.go`,
  `internal/config/packprojection.go`, `internal/packload/packload.go`,
  `internal/packload/packtreerecord.go`, `internal/packload/packtreerecord_bare_test.go`,
  `internal/jailcontent/skills.go`, `internal/jailcontent/skillinventory.go`,
  `internal/cli/run/jailskills.go`
- **Verify:** `go test -short -timeout 120s ./internal/packsrc ./internal/config ./internal/packload ./internal/jailcontent`
- **Criteria:**
  - **c1:** `packsrc` populates `PackReference.NamespaceStep` with
    `yolo config set pack_sources.<key>.bare false --user` when bare comes from a source and
    `yolo config set packs[<i>].bare false --user` when bare comes from a pack entry, leaving
    shipped and `local` packs empty.
  - **c2:** `NamespaceStep` flows through `config.PackEntry`, `packload.Pack`,
    `packload.PackTreeRecord` (round-tripped on attach), and `jailcontent.PackSkillSource`.
  - **c3:** `Pack.DisplaySourcePath(path, home)` returns pack-relative slash paths
    (`skills/<name>`) for non-local packs (fetched git and embedded/shipped packs, never leaking
    `packs/trees/<sha>` or `embedded-packs/<hash>`) and `~`-shortened editable `SourcePath` for
    local packs.
  - **c4:** Unit tests cover source-bare vs entry-bare `NamespaceStep`, `PackTreeRecord`
    round-trip, and `DisplaySourcePath` for fetched, embedded, and local packs.
- **Commit:** `feat(packload): thread NamespaceStep and add pack-relative DisplaySourcePath`

### Task t2: Group collisions in `hostskills` and emit concrete CLI-verb advice

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/hostskills/compose.go`, `internal/hostskills/compose_test.go`,
  `internal/cli/applyhostskills.go`, `internal/cli/check/packs.go`
- **Verify:** `go test -short -timeout 120s ./internal/hostskills ./internal/cli ./internal/cli/check`
- **Criteria:**
  - **c1:** `hostskills.GroupCollisions(cols)` collapses identical collisions across destinations
    into one `CollisionGroup` with sorted unique `Dirs`, keeping collisions with differing claims
    or steps separate, and handles 0, 1, and N destinations cleanly (`SCM-D1`).
  - **c2:** `PackLayer` uses `Pack.DisplaySourcePath` and forwards `NamespaceStep` and `Local`
    into `Layer` and `Claim` (`SCM-D2`, `SCM-D3`).
  - **c3:** `Collision.step()` and `CollisionGroup.Message()` emit concrete `yolo` CLI verbs
    (`NamespaceStep` / `yolo config set ...`, `yolo pack remove <pack>`) plus local-skill rename
    guidance where applicable, with no retired remedies (`RENAME`, `skills_tier`,
    `/<pack>:<skill>`).
  - **c4:** `CollisionError`, `applyhostskills.reportSkillCollisions`, and `check/packs.go` all
    format via `GroupCollisions`, counting distinct collisions rather than per-destination copies.
- **Commit:** `feat(hostskills): group skill collisions and print actionable CLI steps`

### Task t3: Update affected tests and verify caller-driven coverage

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/hostskills/composeinto_test.go`, `internal/cli/run/skillcollision_test.go`,
  `internal/cli/run/pluginagent_test.go`, `internal/cli/check/pluginagent_test.go`,
  `internal/cli/applyhostskillscompose_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/hostskills ./internal/cli ./internal/cli/run ./internal/cli/check`
- **Criteria:**
  - **c1:** All five affected test files are updated to assert grouped output, concrete CLI-verb
    next steps, and clean source paths without internal SHA cache paths.
  - **c2:** Caller-driven tests verify that one colliding skill delivered to multiple agent skill
    directories (for example `~/.claude/skills`, `~/.codex/skills`, `~/.copilot/skills`,
    `~/.pi/agent/skills`) prints once and counts as `1` across launch, `yolo host apply`, and
    `yolo check`.
  - **c3:** Caller-driven tests verify that a colliding fetched git pack prints a pack-relative
    path (`skills/<name>`) rather than `~/.local/share/yolo-jail/packs/trees/<sha>/...`, and that
    a bare pack from `[pack_sources]` or `packs` prints the concrete `yolo config set ...` and
    `yolo pack remove <pack>` commands.
  - **c4:** `just format` and `just check-ci` pass cleanly.
- **Commit:** `test(hostskills): pin grouped skill collision refusals across launch, apply, and check`
