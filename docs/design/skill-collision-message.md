---
title: "Concise, grouped, and actionable skill name collision refusals"
date: 2026-12-08
status: accepted
stage: DECIDED
next: "Implement SCM-D1–SCM-D3 per skill-collision-message-plan.md across internal/packsrc, internal/config, internal/packload, internal/hostskills, internal/jailcontent, and internal/cli"
tags: [skills, packs, cli, ux, errors]
summary: "Group identical skill name collisions across agent skill directories into one refusal entry, replace hand-edit config advice with concrete yolo CLI verbs derived from pack resolution, and show pack-relative paths for non-local packs instead of internal SHA cache paths."
vantage:
  status-chip: true
---

# Concise, grouped, and actionable skill name collision refusals

**Status:** 2026-12-08. Nothing built. Evidence verified at `d4170e8d1853`.

> **In short.** A skill name collision is a single conflict between packs, not four separate errors
> because four agents share a home. Grouping identical collisions across destinations, naming the
> exact `yolo` CLI commands that fix them, and hiding internal SHA cache paths turns a noisy
> 20-line wall into one scannable, actionable refusal across launch, `yolo host apply`, and
> `yolo check`.

**Why it matters.** Today, one colliding skill delivered to four agent directories repeats the
identical error and advice block four times, reports `4 name collision(s)` for one skill, tells
the user to hand-edit `bare = false` instead of naming a `yolo` command, and leaks internal
40-character SHA cache paths from `~/.local/share/yolo-jail/packs/trees/`.

**The shape.** Three pure changes in the existing skills-composition pipeline: destination
grouping in `internal/hostskills`, `NamespaceStep` propagation beside `BareStep` from
`internal/packsrc`, and a display-path helper on `packload.Pack` that keeps internal cache paths
out of user-facing messages.

**Cost.** Refusal wording changes on launch, `yolo host apply`, and `yolo check`, so unit tests
asserting exact collision prose update in the same change. No config schema, pack manifest
format, or collision semantics change.

**Start at [§2](#2-grouping-identical-collisions-across-destinations-scm-d1)** — the grouping
contract. [§3](#3-concrete-cli-verb-next-steps-scm-d2) and
[§4](#4-pack-relative-paths-for-non-local-packs-scm-d3) fix the advice and source paths inside
each grouped entry.

**Needs your ruling:** None. Every decision below is settled as a designer decision from the
operator request (reversible by the owner); see [Decision Ledger](#decision-ledger).

**Reads with:** [`skill-collision-message-plan.md`](skill-collision-message-plan.md) (the
companion build hand-off), [`pack-system.md`](../reference/pack-system.md#pack-name-clashes)
(pack naming and clash rulings `PN-D3`–`PN-D14`),
[`plain-language-principle.md`](../reference/plain-language-principle.md#message-shape) (message
rules `S1`–`S13`), and
[`happy-path-principle.md`](../reference/happy-path-principle.md) (every refusal names the next
step).

---

## 1. Current failure mode

When two selected packs deliver the same skill name (for example `prose-style`), every agent
skills directory that receives both packs (`~/.claude/skills`, `~/.codex/skills`,
`~/.copilot/skills`, `~/.pi/agent/skills`) produces its own `hostskills.Collision` in
`internal/hostskills/compose.go`. Three defects compound in the refusal a user reads:

1. **Per-destination repetition.** `CollisionError` (used by jail launch, attach, and
   `RenderHostSkills`), `reportSkillCollisions` (`yolo host apply`), and `yolo check` each iterate
   over raw per-destination `Collision` records. One colliding skill across four agent directories
   prints `4 skill names are used by more than one pack` or `4 name collision(s)` and repeats the
   same four-line claim and advice block four times.
2. **Hand-edit config advice.** For bare-pack clashes, `Collision.step()` prints
   `Give one entry a namespace (\`bare = false\` on the entry or its source, and its skills become \`<namespace>-<skill>\`), or rename your own skill.`
   That violates the standing rule that advice names a `yolo` CLI verb rather than a file to
   hand-edit, even though `internal/packsrc` already computes exact `yolo config set` commands for
   `BareStep` and `AcceptNamesStep`.
3. **Internal SHA cache paths.** `PackLayer` wires `Layer.SourceOf` to `Pack.SourcePath`, which
   maps staged pack paths back to `Pack.SourceRoot`. For a fetched git pack, `SourceRoot` is the
   internal materialized tree under `~/.local/share/yolo-jail/packs/trees/<40-char-sha>`, so the
   refusal dumps raw cache paths the user never edits (violating
   [plain-language rule 1](../reference/plain-language-principle.md#the-rules)).

## 2. Grouping identical collisions across destinations (`SCM-D1`)

*Designer decision (2026-12-08, from the operator request; reversible by the owner).*

Keep `hostskills.Collisions(dests)` unchanged as the pure per-destination detector (callers and
tests that reason per destination still have the exact `(Dir, Name, Claims)` facts), and add a
pure grouping step `hostskills.GroupCollisions(cols []Collision) []CollisionGroup` used by every
user-facing refusal formatter.

### 2.1 Equivalence key and ordering

Two `Collision` values collapse into one `CollisionGroup` if and only if they agree on:

- the colliding entry `Name`;
- the exact ordered sequence of `Claim` values (pack name, displayed source path, namespaced flag,
  namespace, shipped/generated/local flags, author name, inner-plugin flag, sourced flag, and
  actionable command steps); and
- the computed resolution step (`c.step()`).

Within each group:

- `Dirs` holds the unique destination directories (`c.Dir`) in sorted lexicographic order.
- Groups themselves are ordered deterministically by colliding `Name`, then by the group's first
  sorted `Dir`, so repeated runs produce byte-identical refusals.

### 2.2 Degenerate and edge cases

- **Zero collisions:** `GroupCollisions(nil)` and `GroupCollisions([]Collision{})` return `nil`.
- **Single destination (`len(Dirs) == 1`):** Renders that single destination cleanly without
  plural destination phrasing.
- **Multiple destinations with identical claims (`len(Dirs) > 1`):** Renders one entry listing all
  affected destinations cleanly (for example
  `~/.claude/skills, ~/.codex/skills, ~/.copilot/skills, ~/.pi/agent/skills`) and counts as **1**
  distinct collision in the summary header.
- **Same skill name with differing claims across destinations:** Because the equivalence key
  includes the claim sequence and step, a skill that collides differently at two destinations (for
  instance, a wrapped plugin's inner skill colliding at `pi` and `copilot` while Claude Code
  namespaces it away, or two destinations with different contributing pack sets) stays in separate
  groups and never drops a claimant or merges incompatible advice.

### 2.3 Single formatter across all three surfaces

All three refusal surfaces read `GroupCollisions(cols)`:

- **`hostskills.CollisionError(cols)`** (launch, attach, `RenderHostSkills`, `ComposeInto`):
  counts `len(groups)` with proper singular/plural grammar (`1 skill name is used by more than
  one pack` vs `%d skill names are used by more than one pack`) and formats each group once via
  `CollisionGroup.Message()`.
- **`yolo host apply`** (`reportSkillCollisions` in `internal/cli/applyhostskills.go`): counts
  `len(groups)` (`1 name collision` vs `%d name collisions`) and prints each
  `CollisionGroup.Message()` once.
- **`yolo check`** (`internal/cli/check/packs.go`): records one failure per `CollisionGroup`
  instead of one per destination.

## 3. Concrete CLI-verb next steps (`SCM-D2`)

*Designer decision (2026-12-08, from the operator request; reversible by the owner).*

Every collision refusal must give concrete next steps naming `yolo` CLI verbs rather than
hand-edit instructions, while preserving every settled pack-naming ruling (`PN-D3`–`PN-D14` in
[`pack-system.md`](../reference/pack-system.md#pack-name-clashes)).

### 3.1 Computing and threading `NamespaceStep`

`internal/packsrc/naming.go` already computes `BareStep` when a pack has a namespace. Add the
symmetric field `NamespaceStep` when a non-shipped pack is delivered **bare**:

- **Source-level `bare = true`** (`[pack_sources.<key>]` has `bare = true`): set
  `NamespaceStep` to `scope.source.AcceptNamesStep()`
  (`yolo config set pack_sources.<key>.bare false --user`). Because `naming.go` treats
  `entry.bare || source.bare` as bare, changing the source's `bare` is the command that actually
  gives the pack a namespace.
- **Entry-level `bare = true`** (source is not bare, or standalone pack entry has `bare = true`):
  set `NamespaceStep` to `entryBareStep(origin, ref.Name, table, false)`
  (`yolo config set packs[<i>].bare false --user`).
- **Shipped packs and the conventional `local` pack:** leave `NamespaceStep` empty. Shipped packs
  take `shipped_skill_prefix` (`PN-D13`), and the conventional `local` pack has no `packs` config
  entry — its skills are renamed directly in `~/.config/yolo-jail/local/skills/`.

Thread `NamespaceStep` alongside `BareStep` through `packsrc.PackReference` → `config.PackEntry` →
`packload.Pack` (and `packload.PackTreeRecord` so an attach reading `pack-trees/.live` keeps the
exact command) → `hostskills.Layer` / `jailcontent.PackSkillSource` → `hostskills.Claim`. Also
carry `Local bool` on `Layer` / `Claim` so the step knows when a claimant is a local pack whose
skill the user can rename directly.

### 3.2 Step wording by clash kind

`Collision.step()` (and `CollisionGroup.Message()`) emits concrete next steps for each clash kind:

- **Bare-pack clash (`anyBare && !anyNamespaced`):**
  - For each bare claimant carrying a `NamespaceStep`, offer that exact `yolo config set ...`
    command (explaining that its skills become `<namespace>-<skill>`).
  - For each removable configured claimant (neither generated nor the conventional `local` pack),
    offer `yolo pack remove <pack>`.
  - When a claimant is a local pack (`cl.Local` or `cl.Pack == "local"`), offer renaming the skill
    in that local pack.
  - When no claimant carries a `NamespaceStep` (for example a legacy JSONC entry or a
    hand-constructed test `Layer`), still name concrete CLI verbs (`yolo config set` for `bare =
    false` on the entry or source, or `yolo pack remove <pack>`) plus renaming your own skill,
    never reverting to hand-edit-only prose.
  - End with `then run yolo check` (matching the other clash kinds and `S13`).
- **Wrapped-plugin inner-skill clash (`inner`):** Use `cl.NamespaceStep` when available instead
  of raw `bare = false` hand-edit prose, alongside `yolo pack remove <pack>`, ending with
  `then run yolo check`.
- **Single-pack clash (`onePack`), same-namespace clash (`sameNamespace`), sourced-skill clash
  (`Sourced`), and mixed/other namespace clash (`default`):** Keep their settled semantics
  (`PN-D6`, `PN-D11`), using concrete `yolo` verbs (`BareStep`, `yolo pack remove <pack>`,
  `yolo config set`, `yolo check`) wherever a CLI verb applies.

Retired remedies (`RENAME`, `skills_tier`, `/<pack>:<skill>`) remain forbidden.

## 4. Pack-relative paths for non-local packs (`SCM-D3`)

*Designer decision (2026-12-08, from the operator request; reversible by the owner).*

A collision message must never dump internal yolo storage paths such as
`/home/.../.local/share/yolo-jail/packs/trees/<40-char-sha>/skills/prose-style`,
`~/.local/share/yolo-jail/embedded-packs/<hash>/...`, or staged `pack-trees/<id>/...` paths.

Add a pure display helper `Pack.DisplaySourcePath(path, home string) string` (and wire
`PackLayer` to it for `Layer.SourceOf`):

- **Non-local packs (`!p.Local` — fetched git packs and embedded/shipped packs):** Compute
  `rel, err := filepath.Rel(p.Root, path)` and return `filepath.ToSlash(rel)` (for example
  `skills/prose-style`). If `path` is outside `p.Root` (for example already mapped to
  `p.SourceRoot`), try `filepath.Rel(p.SourceRoot, path)` before falling back to
  `filepath.Base(path)`. Never emit an internal cache or staged tree path.
- **Local packs (`p.Local` — `file://` packs and `~/.config/yolo-jail/local`):** Map `path`
  through `p.SourcePath(path)` to the real file the user edits, and shorten paths under `home`
  with `~` (per [`plain-language-principle.md`](../reference/plain-language-principle.md#s5),
  `S5`), leaving paths outside `home` intact.
- **Non-display callers:** Keep `Pack.SourcePath` unchanged for any caller that needs the
  absolute host path.

## 5. Forbidden behavior and observable acceptance

### Forbidden behavior

- **Never auto-rename or silently pick a winner** (`PN-D3`). The refusal remains fatal before any
  destination is written or any container work begins.
- **Never suppress or hide a collision.** Every distinct collision and every affected destination
  remains visible in the refusal.
- **Never leak internal SHA cache paths** (`packs/trees/<sha>`, `embedded-packs/<hash>`,
  `pack-trees/<id>`) into user-facing skill collision refusals.
- **Never offer retired remedies** (`RENAME`, `skills_tier`, `/<pack>:<skill>`) or hand-edit-only
  config advice when a `yolo` CLI verb exists.

### Observable acceptance

An operator running a jail launch, `yolo host apply`, or `yolo check` with one colliding skill
across four agent directories sees:

1. One grouped refusal entry counting `1` distinct collision and listing all four affected
   destinations cleanly, instead of four repeated blocks counting `4`.
2. Concrete `yolo` commands (`yolo config set ...` naming the exact pack entry or `[pack_sources]`
   key that set `bare = true`, and `yolo pack remove <pack>` for removable packs) plus local-skill
   rename guidance where applicable.
3. Pack-relative paths (such as `skills/prose-style`) for fetched/shipped packs and `~`-shortened
   editable paths for local packs, with zero internal SHA cache paths.

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SCM-D1"></a>**SCM-D1** | *(Designer decision from operator request; reversible by owner)* Group identical `hostskills.Collision` entries across destinations via pure `GroupCollisions` (keyed by colliding name, canonical claim sequence, and resolution step), and route `CollisionError`, `yolo host apply`, and `yolo check` through it so one colliding skill across N agent directories prints once and counts as 1 collision. | 2026-12-08 | [§2](#2-grouping-identical-collisions-across-destinations-scm-d1) | No |
| <a id="SCM-D2"></a>**SCM-D2** | *(Designer decision from operator request; reversible by owner)* Compute `NamespaceStep` in `internal/packsrc` (`yolo config set pack_sources.<key>.bare false --user` for source-level bare, `yolo config set packs[<i>].bare false --user` for entry-level bare), thread it through `config`/`packload`/`packtreerecord`/`hostskills`/`jailcontent`, and emit concrete `yolo` CLI verbs (`yolo config set ...`, `yolo pack remove <pack>`) plus local-skill rename guidance instead of hand-edit prose. | 2026-12-08 | [§3](#3-concrete-cli-verb-next-steps-scm-d2) | No |
| <a id="SCM-D3"></a>**SCM-D3** | *(Designer decision from operator request; reversible by owner)* Add `Pack.DisplaySourcePath` for `PackLayer`: show pack-relative slash paths (`skills/<name>`) for non-local packs (fetched git and embedded/shipped packs) instead of internal SHA cache paths, and show `~`-shortened editable source paths for local packs. | 2026-12-08 | [§4](#4-pack-relative-paths-for-non-local-packs-scm-d3) | No |
