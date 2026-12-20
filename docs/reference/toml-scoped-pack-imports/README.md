---
title: "Direct user TOML scoped pack imports"
status: accepted
stage: CURRENT
verified: 2026-12-20
verified_commit: 81367a706
covers: [internal/config/packprojection.go, internal/config/packselection.go, internal/packload/skillprojection.go, internal/cli/run/packs.go]
tags: [packs, skills, toml, delivery]
summary: "How user-level TOML pack entries select only named skills (in typed or raw mode) before dependency closure, deliver them through shared carriers and recorded staged rows, and inspect or edit them without side effects."
---

# Direct user TOML scoped pack imports

Yolo manages a workspace's coding environment, including selected skills and the supporting
files they read. A jail is the default delivery environment; host apply uses the same selection.
A user TOML pack entry can select skills for every workspace without creating a wrapper pack.

**Status:** Verified 2026-12-20 against `81367a706`. Core runtime mechanisms landed in `492dab7fa`
(reviewed refusal repairs in `f7ac0336c`); the three presentation repairs landed in `18a5b356a`
(markerless host reporting), `e5de9ea49` (unpublished manifest-sourced commit attribution), and
`04490cf25` (inspection audience printing). MEASURED: targeted unit tests verified at `81367a706`
across `internal/config`, `internal/packload`, `internal/entrypoint`, `internal/configmigrate`,
`internal/cli`, and `internal/cli/check`, plus earlier synthetic Linux nested Podman delivery across
user fragments, typed markerless folders, and local Git sourced rows. See [Unmeasured](#unmeasured)
for native macOS, real-rootless, real-agent, and full-suite boundaries.

**Graduation record.** This four-page reference constellation is the graduated evergreen authority.
The superseded design and companion build hand-off (`docs/design/toml-scoped-pack-imports.md` and
`docs/design/toml-scoped-pack-imports-plan.md`) were deleted on graduation and live in git history:

```console
$ git log --diff-filter=D -- docs/design/toml-scoped-pack-imports.md docs/design/toml-scoped-pack-imports-plan.md
```

[The baseline research](../../research/toml-scoped-pack-imports.md) preserves the pre-implementation
source survey. Remaining external witnesses and unmeasured checks are tracked through this
repository's roadmap, [`docs/plans/roadmap.md`](../../plans/roadmap.md) (this repository has no
`docs/tillr/roadmap.md`).

## Selection before activation

A **scoped import** is a pack entry whose nonempty `skills` table requests selected registrations.
A **projection** is its effective selection record and resolved rows, not a filtered checkout.
The projection replaces the original declaration before dependency closure or delivery.

A **typed candidate** comes from a governed ordinary skill directory or a manifest sourced row.
A **raw candidate** comes from an explicit marker-bearing directory treated as data.
A **registration** is the selected row's named private directory in an agent's skills destination.
A **carrier** is the supporting payload or selected-directory copy the registration reads.
A carrier is not a selected pack, plugin, program or capability.

```mermaid
flowchart LR
    user["User TOML entry"] --> projection["Pure candidate selection"]
    projection --> effective["Effective skill-only declaration"]
    effective --> closure["Selected pack closure"]
    closure --> carrier["Validated common carrier"]
    carrier --> record["Recorded staged rows"]
    record --> composer["Common registration composer"]
    record --> attach["Source-free attach hydration"]
```

Without `skills`, `subdir` alone relocates a whole pack and preserves all ordinary effects.
With `skills`, only selected registrations participate. Supporting bytes cannot reintroduce
programs, needs, hooks, briefing, native plugins, MCP services or host grants.

## Reader map

| Reader question | Reference |
| :--- | :--- |
| How are modes, roots, selectors and identities interpreted? | [Inputs and selection](selection.md) |
| How do carriers, markers, licenses, refresh and replay work? | [Recorded delivery](delivery.md) |
| What can inspection prove, and which callers test the contract? | [Inspection and verification](inspection.md) |

For the complete key schema use `yolo config-ref`; for editing flags use `yolo pack --help`.
The [user guide](../../../userguide/guides/packs-and-skills.md#select-only-skills-from-a-pack)
starts with the host commands. The [pack system](../pack-system.md) owns whole-pack behavior.

## Four distinct input channels

| Channel | Authority and selection |
| :--- | :--- |
| Direct scoped user TOML `packs` entry | User-only roots and candidate-name selectors; no wrapper required |
| Manifest sourced `[[skills]]` row | A selected pack registers an explicit non-root Git marker with optional alias/license/audience |
| Workspace `skill_imports` | Workspace-approved Git access and the confined workspace-skill reader; not pack selection |
| Legacy JSONC `only`/`exclude` | Existing file-glob filtering and sourced-row withholding, unchanged |

A workspace cannot select a pack. A fragment of the user config can. No import channel gains
another channel's permissions by sharing payload bytes. See [workspace Git skills](../workspace-git-skills/README.md)
and [manifest sourced registrations](../git-sourced-skills.md).

## Invariants

1. Normal TOML entries retain baseline behavior.
2. Scoped delivery never loads original sources as packs/plugins.
3. No refusal falls back to whole pack or a partial subset.
4. No pure reader transports; no shared object depends on selection.
5. Legacy reader, wire filters and withholding are unchanged.
6. Generic core has no source/framework/agent switch.
7. Directory kind is resolver-produced only, with no authored or entry-wire knob.
8. No synthesized marker. Inspection and host apply label markerless rows as folders and
   exclude them from skill counts and invocation advice.
9. Failed advanced-pin projection never publishes, widens or reuses prior selection.
10. Author-directory lint and footprint are unchanged and never resolve configured scope.
11. Explain never reports fewer import tuples than the handle has, and no surface prints counts it did not read.
12. Scoped inspection and explain write nothing; check's whole-entry readiness pass is unchanged and is the only pack-entry staging check performs.

## Boundaries that supporting files do not cross

A selected script may read repository siblings through its payload-backed path. This is a
content reachability observation, not a workspace installation or dependency guarantee.
A private rewritten marker's relative parent reference need not resolve the same way.

Native plugin wrappers are not skill candidates. An inert support file named like plugin,
hook or server metadata does not activate its contents. A whole-pack import still has its
ordinary plugin and program behavior; narrowing is an affirmative selection, not a whole
pack whose effects happen to be hidden by filename filters.

Host apply and jail composition share the resolver and registration machinery. Backend path
mapping differs; the selection, naming, licenses and recorded row constraints do not.
Linux fixtures cannot prove native Mac path delivery or rootless host network/ID mapping.

## Unmeasured

- **Native macOS and real-rootless Podman:** Linux nested-Podman fixtures cannot prove native
  macOS path delivery or real rootless host network and ID-mapping behavior.
- **Real agent discovery and provider integration:** acceptance fixtures use inert destination
  readers, synthetic local Git repositories, and no live agent execution or provider API calls.
- **Multiple materialized sourced repositories in one inspection pass:** unpublished
  manifest-sourced commit attribution is pinned with one cached enclosing pack and one distinct
  unfetched repository (`TestSectionPacksUnpublishedSourcedRowNeverShowsTheEnclosingCommit`);
  two distinct materialized sourced repositories in one pass are not yet separately covered.
- **Full launch-suite inert producer fixtures:** running the full `integration/` launch suite
  without resolving shipped NPM programs still depends on private inert producer/registry
  fixtures. The pre-existing preparation startup/probe `worker.lock` race remains outside this
  feature.

## Ownership

| Responsibility | Lives in |
| :--- | :--- |
| Modern authored selection, schema, readable lowering, and tuple identity | `internal/config` (`PackEntry`, `readablepacks.go`, `packs.go`, `schema.go`, `packselection.go`, `packprojection.go`) |
| Offline selector and literal root path validation | `internal/packsrc` (`SkillSelection`, `ScopedPath`, `scoping.go`) |
| Candidate enumeration, effective declaration, and recorded staged replay | `internal/packload` (`SkillProjection`, `ProjectSkills`, `LoadRecordedScopedPack`, `skillprojection.go`, `skilldirectories.go`, `scopedrecord.go`) |
| Validated carrier payloads, private registration composition, and shared inspection printer | `internal/packsrc` (`skillpayload.go`), `internal/hostskills` (`sourcedregistration.go`, `scopedinspection.go`, `sourcedprojection.go`) |
| Host refresh, staging, replay adoption, and restart diff | `internal/cli/run` (`packs.go`, `packtree.go`, `gitskillcopy.go`) |
| In-jail recorded pack hydration | `internal/entrypoint` (`LoadJailPacks`, `packsurfaces.go`) |
| Table-aware editing, explain, check, and host apply reporting | `internal/cli` (`scopedpackexplain.go`, `scopedpackediting.go`, `applyhostskills.go`), `internal/cli/check` (`packs.go`) |

## Why it's this way

### Alternatives rejected

| Alternative | Why rejected |
| :--- | :--- |
| Reuse legacy file globs | Pre-load path filters do not reliably remove typed executable declarations, and legacy inclusion withholds manifest sourced rows. |
| Wrapper manifest only | Fails direct user-level narrowing and raw collection/root cases without authoring a separate pack. |
| Raw collection only | Omits real-pack typed skills, audience metadata, and manifest sourced rows. |
| New filtered payload store | Selection must never key or mutate shared mirror, checkout, or payload identities. |

### Settled decisions

Decisions [`D-01`](#D-01)–[`D-25`](#D-25) were settled in the graduated behavioral design
(2026-11-17) and built across `492dab7fa`, `18a5b356a`, `e5de9ea49`, and `04490cf25`:

| ID | Decision | Date | Settled in |
| :--- | :--- | :--- | :--- |
| <a id="D-01"></a>D-01 | User TOML entry keys `subdir` and `skills` only | 2026-11-17 | [Inputs and selection](selection.md#whole-typed-and-raw-modes) |
| <a id="D-02"></a>D-02 | `subdir` alone preserves whole-pack semantics | 2026-11-17 | [Inputs and selection](selection.md#whole-typed-and-raw-modes) |
| <a id="D-03"></a>D-03 | Presence of `skills` is skills-only | 2026-11-17 | [Effective declaration](selection.md#effective-declaration) |
| <a id="D-04"></a>D-04 | Name selectors, not legacy file globs | 2026-11-17 | [Selectors and refusal](selection.md#selectors-and-refusal) |
| <a id="D-05"></a>D-05 | Typed and raw candidate modes | 2026-11-17 | [Typed candidates](selection.md#typed-candidates) / [Raw candidates](selection.md#raw-candidates) |
| <a id="D-06"></a>D-06 | Include then exclude; strict empty/stale/conflict refusal | 2026-11-17 | [Selectors and refusal](selection.md#selectors-and-refusal) |
| <a id="D-07"></a>D-07 | No non-skill contribution or dependency widening | 2026-11-17 | [Effective declaration](selection.md#effective-declaration) |
| <a id="D-08"></a>D-08 | Modern selected sourced rows never withheld | 2026-11-17 | [Effective declaration](selection.md#effective-declaration) |
| <a id="D-09"></a>D-09 | Raw root marker allowed; manifest root remains refused | 2026-11-17 | [Raw candidates](selection.md#raw-candidates) |
| <a id="D-10"></a>D-10 | Existing entry naming, no config per-skill alias | 2026-11-17 | [Names and tuple identity](selection.md#names-and-tuple-identity) |
| <a id="D-11"></a>D-11 | Shared Git payload/local staged carrier, explicit marker/directory kinds | 2026-11-17 | [Recorded delivery](delivery.md#shared-carriers-private-registrations) |
| <a id="D-12"></a>D-12 | Persist projection/rows, no reload enumeration | 2026-11-17 | [Recorded replay](delivery.md#recorded-replay) |
| <a id="D-13"></a>D-13 | Unselected content never staged in discovery roots | 2026-11-17 | [Recorded replay](delivery.md#recorded-replay) |
| <a id="D-14"></a>D-14 | No new store/stamp; selection in staged/diff identity | 2026-11-17 | [Names and tuple identity](selection.md#names-and-tuple-identity) |
| <a id="D-15"></a>D-15 | Tuple import identity; same handle shares ref | 2026-11-17 | [Names and tuple identity](selection.md#names-and-tuple-identity) |
| <a id="D-16"></a>D-16 | Table-aware add/remove/edit/why; shared printer for configured explain/check/dry-run | 2026-11-17 | [Inspection and verification](inspection.md#editing-and-removal) |
| <a id="D-17"></a>D-17 | Legacy reader/wire/withholding unchanged | 2026-11-17 | [Four distinct input channels](#four-distinct-input-channels) |
| <a id="D-18"></a>D-18 | No legacy filter migration; manual modern rewrite | 2026-11-17 | [Editing and removal](inspection.md#editing-and-removal) |
| <a id="D-19"></a>D-19 | Source validation never fetches on pure readers | 2026-11-17 | [Explain and check](inspection.md#explain-and-check) |
| <a id="D-20"></a>D-20 | No broker authority or workspace-rule change | 2026-11-17 | [Four distinct input channels](#four-distinct-input-channels) |
| <a id="D-21"></a>D-21 | Typed ordinary directory variant: absent marker accepted, present marker fully validated, none synthesized | 2026-11-17 | [Explicit kind and marker state](delivery.md#explicit-kind-and-marker-state) |
| <a id="D-22"></a>D-22 | Resolver-only kind authority; request/record/hydration eligibility and downgrade rejection | 2026-11-17 | [Explicit kind and marker state](delivery.md#explicit-kind-and-marker-state) |
| <a id="D-23"></a>D-23 | Preserve lock-first refresh; invalid new projection refuses/no publication, unchanged running tree, tested recovery | 2026-11-17 | [Lock-first refresh and recovery](delivery.md#lock-first-refresh-and-recovery) |
| <a id="D-24"></a>D-24 | Author lint/footprint unchanged; scoped inspection lives in explain/check; all same-handle tuples shown; side-effect-free cached inspection or honest unverified | 2026-11-17 | [Explain and check](inspection.md#explain-and-check) |
| <a id="D-25"></a>D-25 | Purity is per scoped entry and for explain; check keeps its existing whole-entry readiness pass; no readiness-reader migration | 2026-11-17 | [Explain and check](inspection.md#explain-and-check) |
