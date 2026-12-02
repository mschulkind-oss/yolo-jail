---
title: "Slots are not kinds: a pack accepts content through a named exposure, addressed by agent"
date: 2026-09-20
status: accepted
tags: [packs, manifest, declarations, slots, audience, design]
summary: "A `kind` names what a pack CONTRIBUTES. A destination names what an agent pack ACCEPTS, which is the opposite role — so it is not a contribution and should not be a kind or a field shape within one. Today `briefing`, `skills` and `files` each carry both roles and tell them apart with `agent` vs `agents`, a singular/plural flag that already produced a real layout bug (`files` required `from`, so a destination had to carry content). This splits the manifest into two axes — `contributes` (kinds) and `exposes` (named slots) — and addresses a slot by the AGENT (the `bin` name audiences already key on), never the pack slug, so content survives swapping which pack supplies that agent."
vantage:
  status-chip: true
stage: BUILT
next: "Graduate into docs/reference/pack-system.md and rework pi-pack-extensions.md onto exposes"
---

# Slots are not kinds: a pack accepts content through a named exposure, addressed by agent

**Status:** 2026-12-02 (**BUILT**). Every filed question is settled and built across Slices 1–4:
[OQ-D1](#7-decision-ledger)–[OQ-D5](#7-decision-ledger) are owner rulings (2026-09-20);
[OQ-D7](#7-decision-ledger), [OQ-D8](#7-decision-ledger) and [OQ-D11](#7-decision-ledger) are
implementation choices [SC-D1](#SC-D1)–[SC-D3](#SC-D3) (2026-09-30); and
[OQ-D6](#OQ-D6), [OQ-D9](#OQ-D9), [OQ-D10](#OQ-D10) and [OQ-D12](#OQ-D12) are designer decisions
[SC-D4](#SC-D4)–[SC-D7](#SC-D7) (2026-12-02, reversible by the owner;
[SC-D6](#SC-D6)'s unknown-agent arm follows the owner's 2026-10-31
[FS-D6](pack-files-for-agent-state.md#FS-D6) ruling).
Slice 1 (`03d840238`: `internal/packdecl/slots.go`, pack-scope `agent`, `[[exposes]]`, `accepts`,
`to`, tolerant skew skips), Slice 2 (`aa5a032fb`: `internal/packload`, `internal/render/fieldset.go`,
four-way `to` severity, downstream readers), Slice 3 (`3ddf6d669`: pack-scope `agent` inheritance on
surfaces, autonomy postures, and instructions), and Slice 4 (this landing: all eight shipped agent
packs migrated to `agent`, `[[exposes]]`, and `to`, deleting 51 redundant `agent =` lines;
`packoverlay.registrationsOf` updated to read `Manifest.Slots()`; `yolo pack migrate` slot/audience
rewriter in `internal/packmigrate/slotspelling.go`; `packs/releasedecode_test.go` `v0.20.1` entries
under `guardNoRestageOnAttach`; `TestShippedAgentPacksKeepIntoForSkew` retired; docs and built-in
skill updated) are all in the tree.
MEASURED: unit tests pin every slice across `internal/packdecl`, `internal/packload`,
`internal/packoverlay`, `internal/packmigrate`, `internal/agentcfg/manifest`, `internal/render`,
`internal/basehome`, `internal/hostskills`, `internal/entrypoint`, `internal/cli`, `internal/cli/run`,
and `internal/cli/check`, including `TestEveryAgentPackDeliversBothSurfaces`,
`TestEveryAgentPackDeclaresItsBriefingIdentity`, `TestAgentSurfaceDestinationsAreDistinct`,
`TestAgentSurfacesMatchTheVerifiedPaths`, `TestAPiFolderOfANonSlugCleanPackIsListedWhereTheLaunchMountsIt`,
`TestASlotNobodyAddressesLeavesPiSettingsByteIdentical`, and `TestRewriteSlotSpellings*`;
`go test -exec true ./...`, `go vet`, and `staticcheck` are clean.
UNMEASURED: no interactive agent session was run, and `pi-pack-extensions.md` Slice 4 (derive
addressed-content source) remains separate follow-up work. Companion to
[`pi-pack-extensions.md`](pi-pack-extensions.md), whose slot shape this supersedes.

> **In short.** One word — `kind` — is doing two opposite jobs. A `kind` names a **contribution**,
> something a pack *supplies* (`program`, `config`, `state`, `loophole`). But `briefing`, `skills`
> and `files` also use it for a **destination** — something an agent pack *accepts* — and the two
> are told apart by `agent` (singular, a destination) versus `agents` (plural, an audience). A
> singular/plural flag is a bad way to say "which direction is this", and it already bit: because
> `files` required `from` on every contribution, a *destination* had to carry content, which put
> the owning pack's tree at the slot root and produced a nested-mount conflict
> (the alias-root account in [`pi-pack-extensions.md`](pi-pack-extensions.md#10-decision-ledger)).
>
> **The shape.** Two axes instead of one field-shape inside one kind. `contributes` stays what a
> pack **supplies**; a new `exposes` list is what a pack **accepts** — a named slot with a landing
> path and an accepted shape. A contribution targets a slot by name, and the name is the
> **agent**, not the pack, so a content pack that addresses `pi` keeps working whichever pack
> supplies `pi`.

**Why it matters.** Three things. It removes the flag that produced the bug — a slot is a
declaration, not a contribution with the fields reversed. It makes the address portable: content
names an **agent**, so the pack that supplies that agent is replaceable without touching the
content. And it is the vocabulary lever for the manifest's readability problem — most of what
makes a pack file hard to read is guessing which of several shapes a `kind` is in.

**Needs your ruling:** None. Every filed question is settled and built in [§7](#7-decision-ledger)
([SC-D4](#SC-D4)–[SC-D7](#SC-D7) are designer decisions that the owner may overturn).

**Reads with:** [`slots-and-contributions-plan.md`](slots-and-contributions-plan.md) (the tree-grounded implementation plan for Slices 1–4),
[`pack-system.md`](../reference/pack-system.md) (the `contributes` vocabulary),
[`agent-briefings.md`](../reference/agent-briefings.md#audiences-what-varies-per-destination) (the `agent`/`agents` mechanism this splits
apart), [`stringly-typed-references-principle.md`](../reference/stringly-typed-references-principle.md)
(what a name may reference), [`pi-pack-extensions.md`](pi-pack-extensions.md) (the concrete
case, and the bug that forced this), [`pi-extensions.md`](../reference/pi-extensions.md#17-the-pre-launch-refresh) (the sibling fetch axis),
[`pack-manifests.md` §7](pack-manifests.md#7-the-manifest-language-principles-alternatives-and-rulings) (the
sibling concern — the manifest's *surface*, or how many bytes say one fact).

---

## 1. The problem, stated once

A manifest's `kind` field currently answers **two different questions**, and the answer is
recovered from a field *shape*:

| Written today | What it is | How you can tell |
| :--- | :--- | :--- |
| `{kind:"skills", agent:"claude", into:".claude/skills"}` | a **destination** — where Claude reads skills | `agent` (singular) + `into` |
| `{kind:"skills", agents:["claude"], from:"skills"}` | a **contribution** — content for Claude | `agents` (plural) + `from` |

Two problems, and the second is the one that cost us:

1. **`agent` vs `agents` is a singular/plural distinguishing two features.** Nothing about the
   words says "identity vs audience"; a reader has to be told, and a one-letter difference is the
   classic way a subtle distinction gets typed wrong in silence.
2. **The shape leaks a requirement onto the wrong role.** `files` required `from` on *every*
   contribution, because a files tree has no conventional source. A destination is a `files`
   contribution, so a destination was *required to carry content* — and the agent pack's own tree
   landed at the slot root, with addressed packs nested inside a read-only mount of it. A rule
   ("`from` is forbidden when `agent` is present") was the patch; **a rule you need to say which
   of two things a declaration is means it is two declarations.**

## 2. What a kind is, and what a slot is

**A `kind` names a contribution — what a pack supplies.** The kinds are `packdecl`'s closed
registry (`internal/packdecl/kinds.go`): `program`, `config`, `config-overlay`, `state`, `mount`,
`loophole`, and the rest. `briefing`, `skills` and `files` are the kinds that *also* carry a
destination today, which is the conflation this doc splits apart. That is the sense
[`pack-system.md`](../reference/pack-system.md) already uses.

**A slot is what a pack accepts**, and accepting is not supplying. It is the other end of the
same wire, so it is a different axis, not a different value of the same one (shown in `pack.toml`;
legacy `pack.json` carries the equivalent `agent`, `exposes` and `to` keys):

```toml
# the pack that supplies the agent — it ACCEPTS content
agent = "pi"

[[exposes]]
name = "extensions"
into = ".pi/agent/extensions"
accepts = "tree"

# any content pack — it SUPPLIES content, and names the recipient(s)
[[files]]
to = "pi/extensions"
from = "pi-extensions"

[[briefing]]
to = ["claude/briefing", "pi/briefing"]
from = "briefing/shared.md"
```

The owner declares `into` — where **it** reads is its business, and nobody else can keep that
current. The contributor declares only the recipient. **`agent` and `agents` both leave the
entries**: a slot is never addressed by an audience (it *is* the receiving end), and a
contribution is never a slot. The agent identity a slot's address needs is declared once, by the
pack ([§3.1](#31-where-the-agent-identity-lives)). A slot is a second axis rather than a kind of
its own, because making it a kind would put the receiving role back inside the supplying
vocabulary ([OQ-D1](#7-decision-ledger)).

Under [SC-D5](#SC-D5) (designer decision, reversible by the owner), **`to` accepts either a single
slot address or a non-empty list of slot addresses**, decoded as N deliveries of one source so
each destination keeps its own provenance line (matching `agents = ["claude", "pi"]` today without
repeating `from`, which [`OQ-PB5`](../reference/pack-system.md#oq-pb5) forbids for briefings). An
empty `to = []` or duplicate addresses in one `to` list are refused on the authoring/strict path
(deduplicated on the tolerant path). **Omitting `to` on `briefing` or `skills` is the broadcast
spelling**, resolving to every selected agent's kind-named slot ([SC-D2](#SC-D2)), which keeps
`[[briefing]]` ([briefing P2](../reference/pack-system.md#briefing-p2)) and bare `[[skills]]` as
broadcasts. On `files`, omitting `to` requires `into` (path-addressed), and naming both `to` and
`into` on one contribution is refused.

**The field names are provisional** ([OQ-D4](#7-decision-ledger)): `exposes` and `accepts` read
as the receiving end, and `to` is the shortest word that is not `into`, the owner's landing path.
They are cheap to change until packs adopt them, and settled only until someone proposes better.
⚠ The answer's own constraint, that a name must not collide with an existing key, is already
unmet by `to`. It is a key three times in this manifest language: `Mount.To` (a jail path),
`HostFile.To` (a `/ctx` path) and `AdapterPair.To` (a protocol name). The sharpest collision is
inside one contribution entry, since `adapts` is a contribution field:
`{"kind":"adapter","adapts":{"from":…,"to":"anthropic"}}` would sit beside
`{"kind":"files","to":"pi/extensions","from":"pi-extensions"}`. That is the measurement that says
someone should propose better before Slice 1 freezes the wire name.

### 2.1 What a slot declares

- **`name`** — what this pack accepts. Local to the agent it belongs to.
- **`into`** — the landing path, the owner's own fact.
- **`accepts`** — the **shape** it takes: an opaque tree, a single file, a JSON document, a set of
  *things*. This is the piece `files` got wrong by implication: **a slot is not named after its
  transport.** `accepts` is a closed vocabulary whose one job is a compatibility check, and how
  content combines stays the kind's `Combine` ([SC-D1](#SC-D1)).
- **Slot metadata** — optional receiver-owned properties already shipped on `packs/pi`'s
  `[[files]]` slot (`expects`, `register`) move onto `[[exposes]]` with `into`.

A slot that receives `briefing` or `skills` is named for that kind, by rule, so a content pack
writes `to = "pi/briefing"` without reading pi's manifest, and a contribution that carries a kind
and no address finds its slots by that name ([SC-D2](#SC-D2)).

**Cardinality and conflicts ([SC-D7](#SC-D7), designer decision, reversible by the owner):**

- **Many slots per agent.** An agent pack may declare as many `exposes` entries as it needs. This
  explicitly retires [`pi-pack-extensions.md`](pi-pack-extensions.md)'s built one-files-destination-per-agent
  ruling ([`OQ-1`](pi-pack-extensions.md#10-decision-ledger), `packdecl.validateFilesDestinations`).
- **Unique slot `name` per pack.** Two `exposes` entries with the same `name` in one pack are a
  fatal load error on the authoring/strict path (naming both entries' indices, matching duplicate
  service, profile, provider and adapter names). Not refused on the tolerant path, where entries
  are decoded one at a time and a new refusal would brick a boot.
- **Shared `into` across distinct slot names.** Two `exposes` entries with different `name`s
  pointing at one `into` are allowed at schema time (a landing path is not an identity); any
  resulting landing-path collision at resolution time is caught by the existing path-conflict
  pre-flight (`PackDestConflicts`).
- **At most one `files` tree per contributing pack per slot.** Generalizes
  `packdecl.validateAddressedFiles` from `(pack, agent)` to `(pack, to)`: a container bind mount
  cannot union two source directories into `<slot>/<pack>`, so refusing a second `files` tree from
  one pack to one slot keeps the jail and host notches identical (remedy: one `from` directory).
  `briefing` (`CombineConcat`) and `skills` (`CombineMerge`) keep allowing multiple contributions
  from one pack to one slot.

### 2.2 Why the receiver, not the sender, names the shape

The recipient's derive decides what the content *becomes*, so content **arrives** as bytes and does
not necessarily **leave** as files — which is why a slot is not named after its transport. The
slot says what it accepts; what it does with it is the pack's.

## 3. The address: the agent, never the pack

**A contribution addresses a slot by `(agent, name)`, and `agent` is the `bin` name** — the
launcher command, the same namespace `-p <name> -- <bin>`, `use_profiles.<cli>` and a config
surface's `agent` already key on. Spelled `pi/extensions`.

**Why not the pack slug.** The pack that supplies an agent should be replaceable — a `pi-fork`
pack tomorrow, a different vendor's pack the day after — and a content pack that ships Pi
extensions must keep working across that swap. If the address named the *pack*, every content pack
would have to change when the agent's pack did, for a fact it has no way to keep current. Naming
the **agent** is the same rule as naming an audience, for the same reason.

**Two packs supplying one agent is then a resolution question, not an addressing one.** Whichever
pack is selected declares `exposes: [{name:"extensions", …}]` for `pi`; `to: "pi/extensions"`
resolves against whatever owns `pi` this launch. If two selected packs both declare `pi`, that is
the existing one-owner collision (`AgentNameCollisions`), fatal and named — not something the
contributor has to disambiguate.

**Resolution and severity ([SC-D6](#SC-D6), designer decision, reversible by the owner;
unknown-agent arm bound by the owner's 2026-10-31 [FS-D6](pack-files-for-agent-state.md#FS-D6)
ruling).** The name is a stringly-typed reference against the *selected* packs' vocabulary, with
four distinct outcomes:

1. **Malformed `to` syntax** (missing `/`, empty agent or slot segment, extra `/`, whitespace):
   **fatal** at authoring/strict load (`yolo pack lint`, `yolo check`, `yolo host apply`, launch
   pre-flight) — decidable from one manifest with no selected set.
2. **Unknown `<agent>` segment** (no selected pack provides `<agent>`): **skipped and disclosed**
   (`packload.AgentAudienceSkips` — `[SKIP]` in `yolo check`, skip disclosure at launch and
   `yolo host apply`, naming `yolo pack add <provider>` when a shipped pack provides it). Never
   fatal and never checked at `yolo pack lint`: the owner ruled on 2026-10-31
   ([FS-D6](pack-files-for-agent-state.md#FS-D6)) that yolo cannot tell a typo from an unselected
   agent.
3. **Known `<agent>` segment, no such `<slot>`** (a selected pack provides `<agent>` but exposes
   no slot of that name): **reported (non-fatal)** at launch pre-flight, `yolo host apply` and
   `yolo check`, naming the slots `<agent>` does expose. Preserves
   [R1](../reference/agent-briefings.md#ba-r1)/[R4](../reference/agent-briefings.md#ba-r4) and
   never runs at `yolo pack lint` (which inspects a single pack root with no selected set).
4. **Known `<agent>` and `<slot>`, incompatible `accepts` shape ([SC-D1](#SC-D1))**: **fatal** at
   launch pre-flight, `yolo host apply` and `yolo check`, naming the slot, what it accepts and the
   kind sent. Both packs are selected and matched on a live wire whose shapes disagree, so
   delivering is impossible and silent drop would hide a broken contract. (Not checked at
   `yolo pack lint` unless the same pack owns the slot.)

The `bin` name ratifies what the shipped agent packs already do: every `briefing` and `skills`
destination in the eight shipped agent packs declares `agent = "<bin>"` beside its `into`
(`oh-omp` for `omp` and `muse` for `muse-code`, whose bins are not their slugs), verified
2026-12-02 against `3b9bbb1f1`. Only `files` lacked an address when this design began
([OQ-D2](#7-decision-ledger)); `packs/pi/pack.toml` now declares a `[[files]]` slot with
`agent = "pi"`.

### 3.1 Where the agent identity lives

**Core knows an "agent" only insofar as it identifies a config target.** A pack provides **0 or
1** agents, and if it provides one it **must name it**: declared once per pack, never derived
([OQ-D5](#7-decision-ledger)). This narrows [`AGENTS.md`](../../AGENTS.md)'s *"core does not know
what an agent is"*; it does not contradict it. Core still has no agent registry, no `agents`
config key, and no idea what an agent does. What it has, since config surfaces were keyed, is a
name that resolves an address, and the rule bounds it. The cost: a pack supplying two agents
becomes two packs. Nothing ships that shape.

- **The `<agent>/<slot>` address already ships**, for config surfaces: a surface is
  `{agent, name, path}`, addressed `claude/settings`, and `config-overlay` and `config-list`
  target one that way. `exposes`/`to` generalizes that address to every slot.
- **Providing is not addressing.** A user content pack (such as `local/matt`) contributes to
  `claude`, `agy`, `codex` and `pi` while naming no agent. It addresses agents without providing
  one, which is the distinction the rule draws.
- **The identity is not derived from the `program` bin**, although the declared `agent` equals
  it in every shipped agent pack, `oh-omp` and `muse` included.
  [`OQ-BA2`](../reference/agent-briefings.md#oq-ba2) forbade deriving it: the audience match is
  against a declared string, compared literally. (`packload.binOwner` maps a CLI name to its pack
  for the profile chain; the audience match deliberately does not use it.)
- **The split reaches all three kinds**, `briefing`, `skills` and `files`
  ([OQ-D3](#7-decision-ledger)): the conflation is identical, and fixing `files` alone leaves two
  kinds carrying the flag. Declaring the identity once makes the migration a deletion of `agent`
  from every destination rather than a respelling.
- ⚠ **The identity has four struct carriers across five manifest forms, not three.** The
  restatements are `briefing`/`skills`/`files` destination `agent` (`Contribution.Agent`), config
  surface `agent` (`Surface.Agent`), autonomy-posture config patches'
  `AutonomyPosture.Config[].agent` (matched to surfaces by `(agent, name)` in `packload`), and
  `[[instructions]]`'s `agent` (`Instructions.Agent`, present in all eight shipped agent packs).
  Slice 3 must cover all of them so the fold's match key stays consistent everywhere.
  (`config-overlay`'s `surface` is an ADDRESS, not an identity, and is not one of them.)
- **Core's own surfaces keep an explicit owner** (`mise/config`, `user/<slug>`), and what a pack
  declares takes the pack's identity ([SC-D3](#SC-D3)).

## 4. The split, applied

- **`files`** — a contribution ships a tree (`from`, and `to` when addressed). A slot is an
  `exposes` entry. `from` is never required on a slot, because a slot ships nothing.
- **`skills` and `briefing`** — these have the *same* conflation today, so the rule applies to
  them too: `{agent, into}` becomes an `exposes` entry, `{agents, from}` a contribution. The
  conventional source (`briefing/`, `skills/`) is a property of the *contribution*, not the slot.
  (The prose source was a root `AGENTS.md` when this was written. Since the briefing defaults
  were built, it is the pack's `briefing/` directory, and `AGENTS.md` is refused as a source:
  [`OQ-PB1`](../reference/pack-system.md#oq-pb1), [`OQ-PB2`](../reference/pack-system.md#oq-pb2).)
- **Everything else** (`program`, `config`, `state`, `mount`, `loophole`, …) is already
  contribution-only; nothing moves.

## 5. What this costs

- A manifest gains a second top-level list, and the three content kinds lose a field shape.
- Every pack that declares a destination (all eight shipped agent packs: `agy`, `claude`,
  `codex`, `copilot`, `muse-code`, `omp`, `opencode`, `pi`) migrates, and the two mechanisms that
  read destinations — `packload`'s borrowing (`inferrableKinds`, `carriesFor`) and `cli/run`'s
  mount resolution (`packFilesTargets`, `internal/cli/run/packfiles.go`) — change their input.
- It **supersedes the `files` work already landed** (`pi-pack-extensions` slices 1–3:
  `agent`/`agents` on `files`, `from` forbidden on a destination). That code is correct for the
  shape it encodes and wrong for this one; it is a rework, not a revert-and-forget.

⚠ **THE TWO BULLETS ABOVE PREDATE [OQ-D5](#7-decision-ledger) AND UNDERSTATE THE COST.** They scope the
change to destinations, and D5 moved the *identity* to pack scope — which reaches the **config
surfaces**: `agent` there is the same field NAME, and
[`packdecl`](../../internal/packdecl/contributes.go) says so at the field. It is read across
`internal/agentcfg` and `internal/entrypoint` — compose, the state render, the host render and its
revert, the overlay prune, the adoption archive, the surface manifest — not the two mechanisms this
section names. (A file count stood here and reproduced at neither of two readings; the number was
the drift, so it is gone. `rg -n 'Agent' internal/agentcfg internal/entrypoint` is the measurement,
and [OQ-D11](#7-decision-ledger), decided as [SC-D3](#SC-D3), is the part of it that is a decision rather
than a count: the same field name does **not** hold the same string.)

⚠ **AND THE DESTINATION-READER HALF IS UNDERSTATED TOO, which the ⚠ above does not cover.** Slice 2
names two mechanisms; a briefing/skills/files DESTINATION is read in the run pipeline, the host
briefing and skills composers, the host files tree, the overlay prune, `internal/basehome`,
`packload`'s footprint, `yolo pack`'s lint and footprint — and in
[`internal/render/fieldset.go`](../../internal/render/fieldset.go), which is the one that does not
merely need editing: it is a per-notch applicability census keyed on `packdecl.Kind`, and a slot is
by construction NOT a kind. Destinations ARE honored at the host notch today, so the second axis
has to acquire a way to say so, or the census loses the ability to refuse an inapplicable one by
name — the thing it exists for.

**So this is a pipeline, not a fan-out**, and the order is forced by what depends on what:

| Slice | Changes | Depends on |
| :--- | :--- | :--- |
| **1 — schema** | `internal/packdecl`: the `exposes` axis (including `expects`/`register`), `to` on a contribution (scalar or list), pack-scope `agent`, compatibility-window support for legacy `{agent, into}`/`agents` on user packs, and no-double-delivery checks | — |
| **2 — resolution** | `internal/packload` borrowing, `internal/cli/run/packfiles.go` mount resolution, `internal/render/fieldset.go` slot-axis applicability, and the four-way `to` severity checks ([SC-D6](#SC-D6)) | 1 |
| **3 — surfaces** | `internal/agentcfg/manifest`, `AutonomyPosture.Config`, `[[instructions]]`, and their readers take the pack-scope identity ([SC-D3](#SC-D3)) | 1 |
| **4 — manifests** | the eight shipped agent packs (`packs/*/pack.toml`, including `packs/pi`'s `[[files]]` slot and `packs/claude`/`packs/pi`'s addressed content lines), `yolo pack migrate` support, `packs/releasedecode_test.go` entries under `guardNoRestageOnAttach`, and retirement of `TestShippedAgentPacksKeepIntoForSkew` | 1–3 |

Slice 4 is the one that pays: it replaces 59 per-contribution `agent =` lines across the eight
shipped agent packs with 8 pack-scope `agent =` declarations (deleting 51 restatements, measured
2026-12-02 against `3b9bbb1f1`).

**Migration window ([SC-D4](#SC-D4), designer decision, reversible by the owner):**

- **Shipped packs migrate in one release (Slice 4) with no dual `{agent, into}` + `exposes`
  declarations.** Per-launch pack trees ([`OQ-PK2`](../reference/pack-system.md#oq-pk2)) mean an
  attach never hands a newer release's packs to an older running jail
  (`guardNoRestageOnAttach`, pinned by
  `TestAnAttachToAJailTheLastReleaseLaunchedNeverRidesAlong`), and fresh launches mount paired
  binaries and bundles (`just install`, release archives, `YOLO_REPO_ROOT` retired and refused,
  `version.SourceSkew` on from-source launches). The last-release decode breaks in
  `packs/releasedecode_test.go` (`SK-D11`) are recorded under `guardNoRestageOnAttach`, and
  `TestShippedAgentPacksKeepIntoForSkew` (which predates both [`OQ-PK2`](../reference/pack-system.md#oq-pk2) and
  `packs/releasedecode_test.go`) is retired once Slice 4 lands.
  [DS-D33](../reference/jail-home.md#DS-D33)'s addressed content lines in `packs/claude` and
  `packs/pi` (both `[[briefing]]` and `[[skills]]`) are already safe under the same boundary and
  migrate to `to`.
- **User packs keep a compatibility window.** Local and fetched user packs are not updated in
  lockstep with yolo, so the reader continues accepting legacy `{agent, into}` / `agents` entries
  until a later release retires them (following
  [`config-migration.md` §3](config-migration.md#3-the-order-of-releases)), and
  `yolo pack migrate` rewrites user packs to `exposes` / `to` / pack-scope `agent`
  ([`OQ-RC5`](../reference/config/rulings.md#OQ-RC5)).
- **No double delivery.** One pack declaring the same slot in both `exposes` and a legacy
  `{agent, into}` destination is refused on the authoring/strict path; on the tolerant path,
  `exposes` wins and the duplicate legacy destination is skipped with a skew note so one pack's
  prose or skills are never composed twice.

### 5.1 What landed instead (2026-09-21)

The build attempt that filed [OQ-D6](#OQ-D6)–[OQ-D12](#OQ-D12) did not leave empty-handed: reading
every site that reads `agent` and `agents` turned up **four defects in the shipped mechanism**.
Three needed no ruling from this doc — each was already ruled in
[`pi-pack-extensions.md`](pi-pack-extensions.md) and simply never built — and the fourth was found
by measuring the arrangement rather than reading about it. All four were invisible on 2026-09-21 for one reason: **no manifest in the corpus then declared a
files slot**, so the mechanism shipped with zero users and a green gate. (`packs/pi/pack.toml` has
since adopted a `[[files]]` slot with `expects` and `register`.)

1. **The alias-root layout was live at the host notch.** The jail landed an addressed tree at
   `<slot>/<pack>`; destination borrowing landed it at the slot ROOT, so one `pack.json` delivered
   to two different paths and the host variant put a contributor's whole tree where the owner's own
   content and every other contributor's go — [OQ-4](pi-pack-extensions.md#10-decision-ledger)
   and [§8](pi-pack-extensions.md#8-invariants-and-failure-modes) invariant 2 ("collisions are impossible"), violated at one of two notches. The join now
   lives in ONE function both notches call
   ([`packload.SlotLanding`](../../internal/packload/mergedest.go)), and
   [`filesslotparity_test.go`](../../internal/cli/run/filesslotparity_test.go) pins the two against
   each other plus the catastrophic form itself: no delivery may reach the slot root or the home.
2. **`files` slots were not one-per-agent.** [OQ-1](pi-pack-extensions.md#10-decision-ledger)
   ruled a second one a load error; it was never implemented, and the two notches then picked
   DIFFERENTLY and silently (the jail's alias table is a map, so the last declaration won; borrowing
   dedups by path, so the host honored both). Now refused at authoring time by
   `packdecl.validateFilesDestinations`, naming the first entry's index — and deliberately NOT on
   the tolerant path, where a new refusal is a bricked boot.
3. **An addressed `files` claim had a blank footprint target, and two of them collided on it.**
   `files` is `CombineExclusive`, so the empty string grouped two contributors into a
   sole-ownership collision: `rc=1` from `pack lint`/`footprint` and fatal at `yolo check`, for the
   one arrangement per-pack namespacing exists to make legal.
4. **Two addressed trees from ONE pack to one agent named one path, and the notches disagreed
   maximally.** Found by measuring rather than reading: the landing path carries the CONTRIBUTING
   pack, so two of that pack's trees aimed at one agent resolve to the same directory — the jail
   emitted two binds at one destination (podman: *"duplicate mount destination"*, naming neither)
   and the host, which writes per FILE, merged both trees there in silence. The declaration
   pre-flight that exists for exactly this could not see it, because it reads the declared `into`
   and an addressed contribution has none: **a check pinned to the declaration while the emitter
   used the resolution.** Now a load error with the remedy (one `from` directory), at the manifest,
   where both notches see it. [SC-D7](#SC-D7) keeps this refusal for `files` under `exposes`,
   generalized from `(pack, agent)` to `(pack, to)`.

Three smaller things, same pass: the refusal text and two comments still said the audience pair is
read "for `briefing` and `skills` only" (`files` joined them with the slot work); the built-in
`configuring-the-jail` skill told users to write `"agent": "pi"` in their OWN pack, which is the
destination spelling — a content pack writing it claims pi's identity, and the example as printed
does not even validate; and [`pack-system.md`](../reference/pack-system.md)'s `files` section
documented none of the slot shape at all.

**None of that is this doc's design, and it does not shrink it.** It is the pre-existing mechanism
made to match its own rulings, which is the honest baseline to rework FROM: every defect above was
a fact declared twice and drifting, which is the same disease `exposes` is prescribed for.

## 6. Open questions

None. Every filed question is settled in the [Decision ledger](#7-decision-ledger)
([SC-D4](#SC-D4)–[SC-D7](#SC-D7) are designer decisions that the owner may overturn;
[SC-D6](#SC-D6)'s unknown-agent arm follows the owner's 2026-10-31
[FS-D6](pack-files-for-agent-state.md#FS-D6) ruling).

<a id="decision-ledger"></a>

## 7. Decision ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| **OQ-D1** | **A second axis, `exposes`.** A `kind` names a contribution; a slot is not one, and making it a kind puts the receiving role inside the supplying vocabulary | 2026-09-20 | [§2](#2-what-a-kind-is-and-what-a-slot-is) | **yes** (`internal/packdecl/slots.go`, `03d840238`) |
| **OQ-D2** | **The agent (`bin`) name**, `<bin>/<slot>` — content survives swapping which pack supplies the agent. ⚠ Ratifies what `briefing` and `skills` already do in all eight agent packs (`packs/pi` exposes `pi/packages`) | 2026-09-20 | [§3](#3-the-address-the-agent-never-the-pack) | **yes** (`03d840238`, `aa5a032fb`, Slice 4) |
| **OQ-D3** | **All three kinds.** The conflation is identical and fixing `files` alone leaves two kinds carrying the flag. ⚠ The original leaning was WITHDRAWN first (`agents` appeared in no shipped manifest at the time, and every `briefing`/`skills` contribution was already unambiguously a destination), then ruled the same way in the opposite direction once [OQ-D5](#7-decision-ledger) made the migration a DELETION rather than a rename | 2026-09-20 | [§3.1](#31-where-the-agent-identity-lives) | **yes** (`03d840238`, `aa5a032fb`, Slice 4) |
| **OQ-D5** | **Declared once per pack (B), stated as a rule about core's vocabulary:** core knows an "agent" only insofar as it identifies a config target; a pack provides **0 or 1** and must NAME the one it provides — declared, never derived | 2026-09-20 | [§3.1](#31-where-the-agent-identity-lives) | **yes** (`03d840238`, `3ddf6d669`, Slice 4) |
| **OQ-D4** | **Provisional.** `exposes`/`accepts` read as the receiving end; `to` is the shortest thing that is not `into`. Settled only until someone proposes better. ⚠ Its own "must not collide with an existing key" is already unmet — `to` is a key three times in this schema (a jail path, a `/ctx` path, a protocol), and `adapts.to` would sit inside the same contribution entry as a slot `to` | 2026-09-20 | [§2](#2-what-a-kind-is-and-what-a-slot-is) | **yes** (`exposes`, `accepts`, `to` in `03d840238`; zero TOML/JSON parsing ambiguity) |
| **OQ-D6** | ✅ **Decided as a designer decision, [SC-D4](#SC-D4)** (reversible by the owner). Asked what the migration window is and whether shipped packs may drop legacy `into` destinations | 2026-12-02 | [§5](#5-what-this-costs) | **yes** (`SC-D4`, Slice 4) |
| **OQ-D7** | ✅ **Decided as an implementation choice, [SC-D1](#SC-D1).** It was filed because `accepts` had no vocabulary, no stated consumer and no stated relation to `kind`'s `Combine` | 2026-09-30 | [§2.1](#21-what-a-slot-declares) | **yes** (`SC-D1`, `03d840238`, `aa5a032fb`) |
| **OQ-D8** | ✅ **Decided as an implementation choice, [SC-D2](#SC-D2).** It asked what the `briefing` and `skills` slots are CALLED | 2026-09-30 | [§2.1](#21-what-a-slot-declares) | **yes** (`SC-D2`, `03d840238`, `aa5a032fb`) |
| **OQ-D9** | ✅ **Decided as a designer decision, [SC-D5](#SC-D5)** (reversible by the owner). Asked whether `to` is a scalar or list and how broadcast is spelled | 2026-12-02 | [§2](#2-what-a-kind-is-and-what-a-slot-is) | **yes** (`SC-D5`, `03d840238`, `aa5a032fb`) |
| **OQ-D10** | ✅ **Decided as a designer decision, [SC-D6](#SC-D6)** (reversible by the owner; unknown-agent arm bound by the owner's 2026-10-31 [FS-D6](pack-files-for-agent-state.md#FS-D6) ruling). Asked whether an unmatched `to` has one severity or two | 2026-12-02 | [§3](#3-the-address-the-agent-never-the-pack) | **yes** (`SC-D6`, `aa5a032fb`) |
| **OQ-D11** | ✅ **Decided as an implementation choice, [SC-D3](#SC-D3).** It asked what pack-scope identity does to core's own surfaces (`mise/config` has no pack) and to a pack naming a surface for an agent it does not provide | 2026-09-30 | [§3.1](#31-where-the-agent-identity-lives) | **yes** (`SC-D3`, `3ddf6d669`) |
| **OQ-D12** | ✅ **Decided as a designer decision, [SC-D7](#SC-D7)** (reversible by the owner). Asked how many slots one agent may expose, what makes two an error, and how many trees one pack may send to one slot | 2026-12-02 | [§2.1](#21-what-a-slot-declares) | **yes** (`SC-D7`, `03d840238`) |
| **Alias-root layout** | **`<slot>/<pack>`, at every notch**, through one resolver — [`pi-pack-extensions.md`](pi-pack-extensions.md) [`OQ-4`](pi-pack-extensions.md#10-decision-ledger) restated where it could be read, since the host notch had violated it since the slot shipped | 2026-09-21 | [§5.1](#51-what-landed-instead-2026-09-21) | **yes** — `packload.SlotLanding`, pinned at both notches |
| <a id="SC-D1"></a>**SC-D1** | *Implementation decision*, [OQ-D7](#7-decision-ledger). **`accepts` is a closed vocabulary used only as a compatibility check, and combining stays the kind's.** It has one value per shape a shipped kind produces. The spellings are the builder's and stay provisional under [OQ-D4](#7-decision-ledger). A contribution whose kind cannot produce the shape its addressed slot accepts is refused by name, naming the slot, what it accepts and the kind sent, at the point where the `to` resolves (fatal under [SC-D6](#SC-D6)). `Combine` stays on the kind (`files` exclusive, `briefing` concat, `skills` merge), because it is what `Collisions` reads, and a slot restating it would declare one fact twice. A slot named for its kind ([SC-D2](#SC-D2)) takes that kind's shape and needs no `accepts`, and writing a different one there is refused. Every other slot declares one, since a slot that accepted anything would check nothing. Tolerance follows `via`'s closed enum (`packdecl.unknownViaSkip`): the authoring path refuses an unknown value, and the tolerant path skips that slot and reports it. That tolerance lands first, in its own change, as `packdecl` asks of every skew-sensitive closed enum. Why it has one answer: reading (b) alone is an accepted-and-ignored declaration, which this schema refuses everywhere else, and (c) moves the combine fact instead of removing its duplicate | 2026-09-30 | [§2.1](#21-what-a-slot-declares) | **yes** (`internal/packdecl/slots.go`, `internal/packdecl/skew.go`, `03d840238`) |
| <a id="SC-D2"></a>**SC-D2** | *Implementation decision*, [OQ-D8](#7-decision-ledger). **A slot that receives `briefing` or `skills` is named for its kind, by rule.** Every other slot's name stays local to its agent (`extensions`, `themes`). These two names are reserved: an agent pack declares that kind's destination under that name, and the slot accepts that kind's shape and nothing else ([SC-D1](#SC-D1)). A contribution that carries a kind and no address resolves to the selected agents' slots of that name. That covers core's implicit borrower, the implicit broadcast of every `briefing/` file no line names, and a declared `{"kind":"briefing"}` / `[[briefing]]` broadcast ([briefing P2](../reference/pack-system.md#briefing-p2)). Why it has one answer: per-agent names (`CLAUDE.md`, `AGENTS.md`) would make every content pack depend on how its supplier spells a slot, the coupling [OQ-D2](#7-decision-ledger) ruled out so that content survives swapping the pack that supplies an agent, and would leave a kind-only contribution nothing to match | 2026-09-30 | [§2.1](#21-what-a-slot-declares) | **yes** (`internal/packdecl/slots.go`, `internal/packload/mergedest.go`, `03d840238`, `aa5a032fb`) |
| <a id="SC-D3"></a>**SC-D3** | *Implementation decision*, [OQ-D11](#7-decision-ledger). **`Surface.Agent` stays the owner segment of every surface address, and the pack-scope identity fills it for what a pack declares.** Core's own surfaces keep an explicit owner: `mise/config` in `agentcfg.BuiltinManifest`, and `user/<slug>` for host files. They belong to no pack and have no identity to inherit, and deleting the segment would break both, along with every `config-overlay` that targets `mise/config`. So slice 3 means packs stop REPEATING the segment, not that it moves. A pack's own `config` surfaces, its `exposes` entries, its `[[instructions]]` entries and its autonomy postures' config patches take its declared identity. Naming a different owner on a surface or slot the pack declares is refused, because under [OQ-D5](#7-decision-ledger) identifying a config target is what makes a name an agent, and a pack provides at most one. This goes past the leaning, which left the explicit segment open to packs; [OQ-D5](#7-decision-ledger)'s words close it. An ADDRESS keeps naming its target explicitly: `config-overlay` and `config-list` `surface`, and a contribution's `to`. That is the provide/address distinction [OQ-D5](#7-decision-ledger) draws with user content packs. An `exposes` on a pack that names no agent is refused on the authoring path (strict validation, `yolo pack lint`), because its slots could never be addressed and this schema refuses accepted-and-ignored declarations. It is not refused on the tolerant path, where a new refusal is a bricked boot ([§5.1](#51-what-landed-instead-2026-09-21) item 2's precedent). Verified 2026-12-02 against `3b9bbb1f1`: every `agent =` field in `packs/*/pack.toml` (59 lines across the 8 agent packs) names its own pack's identity, so no shipped pack loses a capability | 2026-09-30 (audited 2026-12-02) | [§3.1](#31-where-the-agent-identity-lives) | **yes** (`manifest.DecodeSurfacesWithAgent`, `internal/packdecl/instructions.go`, `3ddf6d669`) |
| <a id="SC-D4"></a><a id="OQ-D6"></a>**SC-D4** ([OQ-D6](#OQ-D6)) | *Designer decision (reversible by the owner).* **Shipped packs migrate cleanly in one release (Slice 4) with no duplicate `{agent, into}` + `exposes` declarations; user packs keep a compatibility window with `yolo pack migrate` and a no-double-delivery guard.** Per-launch pack trees ([`OQ-PK2`](../reference/pack-system.md#oq-pk2)) mean an attach never hands a new release's packs to an older running jail (`guardNoRestageOnAttach`, pinned by `TestAnAttachToAJailTheLastReleaseLaunchedNeverRidesAlong`), and fresh launches mount paired binaries and bundles (`just install`, release archives, `YOLO_REPO_ROOT` retired and refused, `version.SourceSkew` on from-source launches). Slice 4 records its last-release decode breaks in `packs/releasedecode_test.go` (`SK-D11`) under `guardNoRestageOnAttach` and retires `TestShippedAgentPacksKeepIntoForSkew`; [DS-D33](../reference/jail-home.md#DS-D33)'s addressed content lines in `packs/claude` and `packs/pi` are already safe under the same boundary and migrate to `to`. Local and fetched user packs remain readable in legacy `{agent, into}` / `agents` form until a later release retires it ([`config-migration.md` §3](config-migration.md#3-the-order-of-releases) cadence), with `yolo pack migrate` rewriting them ([`OQ-RC5`](../reference/config/rulings.md#OQ-RC5)). Declaring the same slot in both `exposes` and legacy `{agent, into}` on one pack is refused on the authoring/strict path; on the tolerant path, `exposes` wins and the duplicate legacy destination is skipped with a note. Rejected alternative: keeping duplicate `{agent, into}` beside `exposes` on shipped packs for a release (unnecessary once [`OQ-PK2`](../reference/pack-system.md#oq-pk2) and `packs/releasedecode_test.go` closed the attach-skew window) | 2026-12-02 | [§5](#5-what-this-costs) | **yes** (8 shipped packs migrated, `internal/packmigrate/slotspelling.go`, `packs/releasedecode_test.go`, Slice 4) |
| <a id="SC-D5"></a><a id="OQ-D9"></a>**SC-D5** ([OQ-D9](#OQ-D9)) | *Designer decision (reversible by the owner).* **`to` accepts either a single slot address string or a non-empty list of slot address strings, decoded as N deliveries of one source; omitting `to` on `briefing` or `skills` is broadcast.** Preserves `agents = ["claude", "pi"]` semantics (one source, per-destination provenance) without duplicating `from` (which [`OQ-PB5`](../reference/pack-system.md#oq-pb5) forbids for briefings). Empty `to = []` or duplicate addresses in one `to` list are refused on the authoring/strict path (deduplicated on the tolerant path). Omitting `to` on `briefing`/`skills` resolves to every selected agent's kind-named slot ([SC-D2](#SC-D2)), keeping `[[briefing]]` ([briefing P2](../reference/pack-system.md#briefing-p2)) and `[[skills]]` as broadcasts; on `files`, omitting `to` requires `into` (path-addressed), and naming both `to` and `into` is refused. Rejected alternative: keeping `to` strictly scalar and forcing N entries per source (conflicts with [`OQ-PB5`](../reference/pack-system.md#oq-pb5) and repeats `from`) | 2026-12-02 | [§2](#2-what-a-kind-is-and-what-a-slot-is) | **yes** (`packdecl.SlotTargets`, `03d840238`, `aa5a032fb`) |
| <a id="SC-D6"></a><a id="OQ-D10"></a>**SC-D6** ([OQ-D10](#OQ-D10)) | *Designer decision (reversible by the owner); unknown-agent arm bound by the owner's 2026-10-31 [FS-D6](pack-files-for-agent-state.md#FS-D6) ruling.* **Four-way severity split for `to = "<agent>/<slot>"`:** (1) malformed `to` syntax is fatal at authoring/strict load (`pack lint` included); (2) an unknown `<agent>` segment is **skipped and disclosed** (`packload.AgentAudienceSkips`), never fatal and never at `pack lint` — bound by the owner's words on 2026-10-31: *"There's no way to know what packs could be selected. The premise is false. We just need to skip by default. There's no way to warn about the typo. You can't have both."*; (3) a known `<agent>` with no such `<slot>` is **reported (non-fatal)** at launch pre-flight, `yolo host apply` and `yolo check`, naming the slots `<agent>` exposes (preserving R1/R4/R5); (4) a known `<agent>` and `<slot>` whose `accepts` shape rejects the contribution's kind ([SC-D1](#SC-D1)) is **fatal** at launch pre-flight, `yolo host apply` and `yolo check`, naming the slot, what it accepts and the kind sent. Rejected alternative: making unknown `<agent>` or missing `<slot>` fatal at load (contradicts `FS-D6` and R1/R4/R5) | 2026-12-02 | [§3](#3-the-address-the-agent-never-the-pack) | **yes** (`internal/packload/agentaudience.go`, `aa5a032fb`) |
| <a id="SC-D7"></a><a id="OQ-D12"></a>**SC-D7** ([OQ-D12](#OQ-D12)) | *Designer decision (reversible by the owner).* **Many slots per agent, unique slot `name` per pack, distinct names may share `into`, and at most one `files` tree per contributing pack per slot.** Explicitly retires [`pi-pack-extensions.md`](pi-pack-extensions.md)'s built one-files-destination-per-agent ruling ([`OQ-1`](pi-pack-extensions.md#10-decision-ledger), `packdecl.validateFilesDestinations`). A duplicate slot `name` within one pack is a fatal load error on the authoring/strict path (not refused on the tolerant path). Distinct slot names pointing at one `into` are allowed at schema time, with any resolved landing-path collision caught by `PackDestConflicts`. On the sender side, `packdecl.validateAddressedFiles` generalizes from `(pack, agent)` to `(pack, to)`: at most one `files` contribution per contributing pack per slot, keeping jail bind-mounts and host file-renders identical without host-side tree merging (remedy: one `from` directory); `briefing` and `skills` keep allowing multiple contributions per pack to one slot. Rejected alternative: staging host-side merged trees to allow multiple `files` contributions from one pack to one slot (adds host staging and breaks live-edit bind semantics) | 2026-12-02 | [§2.1](#21-what-a-slot-declares) | **yes** (`internal/packdecl/slots.go`, `internal/packdecl/contributes.go`, `03d840238`) |
