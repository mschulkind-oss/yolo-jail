---
title: "A pack's files inside another pack's state folder — why agent-addressed delivery is the fix, and what yolo owes the case it cannot address"
date: 2026-10-30
status: accepted
stage: BUILT
next: "The maintainer runs the §5.2 agy /agents check once on a live agy install; if it lists probe-pack, build Branch B (`as` on addressed [[files]])"
tags: [packs, files, slots, state, macos-user, darwin-home-layout, agy, parity, happy-path]
summary: "The maintainer's matt-agentwork pack delivered an Antigravity subagent definition by path into ~/.gemini/config/agents, a folder the agy pack owns as state. The fix on the pack side is agent-addressed delivery through the built [[exposes]] agents slot in packs/agy (FS-D3, FS-D7) under the built FS-D6 skip-by-default rule; on the yolo side, the built foreign-parent warning across lint/check/launch/apply (FS-D5, FS-D8) and the built stop of the macos-user bootstrap after a failed darwin_home_layout (FS-D10). Slice 12a (MMP-D25) moved both macos-user modes onto per-workspace HOME with per-path occupiedWorkspaceHomeError, retiring the shared-account-home reclaim and dangling-link housekeeping (FS-D9, FS-D11)."
vantage:
  status-chip: true
---

# A pack's files inside another pack's state folder — why agent-addressed delivery is the fix, and what yolo owes the case it cannot address

**Status:** 2026-12-03 (**BUILT**; every slice landed on top of `14ea6e09e`).
- **Built:** the addressing amendment of
  [§4.2](#42-addressing-an-agent-that-is-not-here-deliver-nothing-by-default) ([FS-D6](#FS-D6),
  built 2026-11-06: `packload.AgentAudienceSkips`, disclosed by the launch, `yolo host apply` and
  `yolo check` `[SKIP]` rows); and, built 2026-12-03, the three slices of [§15](#15-sequencing):
  1. the `packs/agy` `[[exposes]]` `agents` slot ([FS-D3](#FS-D3), [FS-D7](#FS-D7));
  2. the foreign-parent warning, `packload.ForeignParentDeliveries`, read by `yolo pack lint` (a
     note), `yolo check`'s Packs section, the launch pre-flight (`warnForeignParents`, beside
     `reportUnmatchedAudiences`) and `yolo host apply` ([FS-D5](#FS-D5), [FS-D8](#FS-D8));
  3. the stop of the `bootDarwin` bootstrap after a failed `darwin_home_layout` (`runSteps`,
     [FS-D10](#FS-D10)).
- **Superseded or satisfied by sibling work since 2026-10-30:**
  - [`pack-system.md`](../reference/pack-system.md#slots-and-contributions) ([SC-D1](../reference/pack-system.md#SC-D1)–[SC-D7](../reference/pack-system.md#SC-D7), built 2026-12-02) replaced `[[files]] agent = ...` / `agents = [...]` with `[[exposes]]` slots (`accepts = "tree"`) addressed by `[[files]] to = "<agent>/<slot>"` (legacy `agents` still decodes; `FS-D6` covers both `to` and `agents`).
  - [`macos-user-model-plan.md`](macos-user-model-plan.md) slice 12a ([MMP-D25](macos-user-model-plan.md#MMP-D25), built 2026-11) moved **both** `seatbelt-self` and `seatbelt-yolo-account` onto per-workspace `HOME = <workspace>/.yolo/home` (`DeriveDarwinWorkspaceHome`), where workspace-scope `[[state]]` dirs are real directories rather than symlinks from `/Users/_yolojail`, and `occupiedWorkspaceHomeError` already prints per-path `sudo rm` / `sudo rm -rf` remedies (satisfying [FS-D4](#FS-D4) for every live launch). Legacy `DeriveDarwinHomeLayout` / `occupiedLayoutError` is dead in production and slated for deletion in slice 13.
- **Settled 2026-12-03 as designer decisions (reversible by the owner):** [OQ-FS1](#OQ-FS1) →
  [FS-D7](#FS-D7), [OQ-FS2](#OQ-FS2) → [FS-D8](#FS-D8), [OQ-FS3](#OQ-FS3) → [FS-D9](#FS-D9),
  [OQ-FS4](#OQ-FS4) → [FS-D10](#FS-D10), and [OQ-FS5](#OQ-FS5) → [FS-D11](#FS-D11). The
  maintainer's own words appear only in [FS-D1](#FS-D1) and [FS-D6](#FS-D6).
- **One shipped exception:** `muse-planner` delivers a pi-subagents definition and its wrapper
  through `home/` into `~/.pi/agent`, the shipped pi pack's state folder, with no `when_pack` gate
  (a `home/` file cannot carry one) and no pi slot for subagent definitions. The warning names it
  whenever pi is unselected, and `TestNoShippedPackDeliversFilesIntoAnotherShippedPacksState` lists
  it as the one known exception, failing if another shipped pack adopts the shape.
- **Unmeasured:** the Antigravity discovery layout in [§5.1](#51-what-agy-reads-and-what-nobody-has-measured)
  was read from Google's CLI docs on 2026-10-30; a live `agy` `/agents` check ([§5.2](#52-the-one-check-that-settles-it-and-who-runs-it))
  either confirms Branch A or triggers the Branch B (`as`) follow-up.

> **In short.** A `files` contribution that names a path inside a folder another pack declares as
> `[[state]]` is addressing an agent by a path it does not own, and every defect in the
> 2026-10-30 Mac run followed from that one shape. yolo already has the right spelling —
> `files` addressed to an agent's slot (`to = "agy/agents"`), landing in an `[[exposes]]` slot the
> agent's pack declares — and the agy pack was the one agent pack with no such slot until this
> design gave it one. The rest of
> this design is what yolo owes the shape it cannot forbid: say it before it costs anything, and
> stop writing once a macos-user layout has failed (slice 12a already gave live launches per-path
> layout refusals and per-workspace `HOME`).

**Why it matters.** The maintainer runs Antigravity's Argon as a design seat everywhere they work,
and its research child must be discoverable wherever `agy` runs under yolo
([FS-D1](#FS-D1)). Delivering that file by path into `~/.gemini/config/agents` leaks stray
directories into jails that do not select `agy` and, on pre-slice-12a macos-user account mode,
bricked every later launch that selected `agy`.

**The shape.** One `[[exposes]]` slot in `packs/agy` (`name = "agents"`, `accepts = "tree"`,
`into = ".gemini/config/agents"`, `expects = ["agent.md"]`), one addressed contribution in
`matt-agentwork` (`to = "agy/agents"`), the already-built `FS-D6` skip-by-default rule
([§4.2](#42-addressing-an-agent-that-is-not-here-deliver-nothing-by-default)), a foreign-parent
warning across lint/check/launch/apply ([§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else)),
and stopping the `bootDarwin` bootstrap when `darwin_home_layout` fails ([§7.2](#72-stop-the-boot)).

**Cost.** The pack's file lands only in a launch that selects the agy pack; the addressing rule
skips an unknown agent instead of refusing ([FS-D6](#FS-D6)); one manual `agy` `/agents` check
([§5.2](#52-the-one-check-that-settles-it-and-who-runs-it)) verifies whether the plain slot's
default layout is enough or needs the Branch B (`as`) follow-up.

**Start at [§4](#4-the-pack-side-change-address-the-agent)** and
[§5](#5-the-agy-slot-and-the-one-thing-nobody-has-measured); [§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else) to
[§8](#8-dangling-layout-links-from-dead-workspaces) are what yolo owes every pack that keeps the old shape.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger));
[FS-D7](#FS-D7)–[FS-D11](#FS-D11) are designer decisions (2026-12-03) that the owner may overturn.

**Reads with:** the [2026-10-30 Mac run](#appendix-the-2026-10-30-mac-run) (the evidence, kept below), [`macos-user-home-tiers.md`](../reference/macos-user-home-tiers.md)
(the layout, the overlay, and the no-migration ruling this design narrows),
[`pack-system.md`](../reference/pack-system.md#files) (the `files` kind and its [slot mechanism](../reference/pack-system.md#slots-and-contributions)),
[`backend-parity.md`](../reference/backend-parity.md) (the disposition vocabulary [§9](#9-parity-across-backends-and-notches) uses),
[`happy-path-principle.md`](../reference/happy-path-principle.md) (every message in [§10](#10-the-messages) is written to it).

---

## 1. The verdict

Four principles carry the design; later sections cite them by number.

- **P1. A path inside another pack's state folder is not a destination, it is an address.** The
  content pack means "give this to the agent that reads here", and yolo has a spelling for exactly
  that: `files` with `agents`, landing in a slot the agent's pack declares. Core never learns the
  agent's path, the content lands only while the agent's pack is selected, and it leaves when the
  pack is dropped ([`pack-system.md`](../reference/pack-system.md#files)).
- **P2. The shape cannot be forbidden, so it must be said early.** A pack delivering a helper
  script into `~/.claude` is a legitimate use `yolo host apply` was written for
  ([`hostfilestree.go`](../../internal/entrypoint/hostfilestree.go)'s header names
  `~/.claude/file-suggestion.sh`), and when the owning pack is selected the nested delivery works
  on every backend. The defect is the owner's *absence*, and the place to say so is `yolo check`
  and the launch, over the selected set alone ([§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else)).
- **P3. A refusal names what is in the way, and only that.** The whole-account reset the layout
  step prints today is the right remedy for a home that predates the layout and the wrong one for
  a single folder a pack made ([§7](#7-the-layout-refusal-name-the-path-stop-the-boot)).
- **P4. Once the layout has failed, nothing writes.** Every later macos-user boot step writes into
  the home the layout lays; running them after it failed is how a refused launch filled the real
  `~/.gemini` with generated config ([§7.2](#72-stop-the-boot)).

## 2. What exists today, stated precisely

### 2.1 The two spellings of `files`

| Written | What it is | Where it lands | Lands when |
| :--- | :--- | :--- | :--- |
| `[[files]]` with `from` and `into` | path-addressed content | `~/<path>`, `:ro` in a jail, written at the host | the pack is selected |
| `[[exposes]]` with `name`, `accepts = "tree"`, `into` (legacy: `[[files]]` with `agent`, `into`) | a **slot**: where tree content addressed to that agent's named slot lands; ships nothing | — | — |
| `[[files]]` with `from` and `to = "<agent>/<slot>"` (legacy: `agents = [<bin>]`) | agent-addressed content | `<slot>/<contributing pack>` (`packload.SlotLanding`, [`mergedest.go`](../../internal/packload/mergedest.go)) | the agent's pack is selected **and** exposes that slot |
| a file under the pack's `home/` folder | path-addressed content, one `files` entry per file (`discoverHomeFiles`, [`conventions.go`](../../internal/packload/conventions.go)) | `~/<path under home/>` | the pack is selected |

The slot split of [`pack-system.md`](../reference/pack-system.md#slots-and-contributions)
([SC-D1](../reference/pack-system.md#SC-D1)–[SC-D7](../reference/pack-system.md#SC-D7)) is
**built** (2026-12-02): every shipped agent pack declares its slots with `[[exposes]]` and
pack-scope `agent`, while legacy `[[files]] agents = [...]` and `pack.json` still decode for the
migration window. The `home/` row is convention C6, ruled with
[OQ-RC19](../reference/config/rulings.md#OQ-RC19) and built
([`pack-system.md`](../reference/pack-system.md#no-manifest-at-all)): it lowers to the first row,
so everything below about a path-addressed destination holds for it. A folder spelling for the
*addressed* row is [`pack-conventions.md`](pack-conventions.md)'s C2, still open as
[OQ-PC1](pack-conventions.md#OQ-PC1).

Both notches resolve addressed content through one function, `packload.ResolveDestinations`:
the jail's mount planner (`packFilesTargets`, [`packfiles.go`](../../internal/cli/run/packfiles.go)),
`yolo host apply` ([`apply.go`](../../internal/cli/apply.go)) and a host session home
([`hostsessionhome.go`](../../internal/cli/hostsessionhome.go)). A slot may `register` each landing
in a list inside one of its own pack's config surfaces and may name the top-level entries it
`expects`, warned about and never refused ([`filesregister.go`](../../internal/packdecl/filesregister.go)).
Two shipped tree slots exist: `packs/pi`'s (`[[exposes]] name = "packages", accepts = "tree", into = ".pi/agent/yolo-packs"`,
registering into `/packages`) and `packs/agy`'s `agents` slot ([§5.3](#53-the-slot-in-each-branch)).

Addressing severities are governed by [FS-D6](#FS-D6) (built 2026-11-06) and
[SC-D6](../reference/pack-system.md#SC-D6) (built 2026-12-02): an `<agent>` name (in `to` or
legacy `agents`) that no selected pack provides is **skipped and disclosed**
(`packload.AgentAudienceSkips`) by the launch (`discloseAudienceSkips`), `yolo host apply`
(`skipped` line), and `yolo check` (`sectionPackAudiences`, `[SKIP]` rows); a known `<agent>`
with no matching `<slot>` is **reported** non-fatally (`reportUnmatchedAudiences`,
[`unmatchedaudience.go`](../../internal/cli/run/unmatchedaudience.go)); and an incompatible
`accepts` shape is **fatal** ([SC-D6](../reference/pack-system.md#SC-D6)).

### 2.2 How each backend materializes a path-addressed `files` destination

| Backend or notch | Delivery | What a destination's missing parent becomes |
| :--- | :--- | :--- |
| podman | `:ro` bind over the staged tree; a mountpoint is made in the per-launch home skeleton, or in the workspace state dir when the path is below a selected pack's state dir (`preparePackFiles`, [`packfiles.go`](../../internal/cli/run/packfiles.go)) | a root-owned directory in the skeleton, rebuilt every launch — this jail's `/home/agent/.gemini` is one |
| Apple Container | the same bind; the whole home is the writable workspace state dir | an ordinary directory in the per-workspace home |
| macos-user, `seatbelt-self` and `seatbelt-yolo-account` (current, post-slice 12a) | the host composes a home overlay and the bootstrap's `install_home_overlay` step installs it; in **both** modes `HOME` is `<workspace>/.yolo/home` (`LaunchHomes` in [`mode.go`](../../internal/macosuser/mode.go), [MMP-D5](macos-user-model-plan.md#MMP-D5), [MMP-D25](macos-user-model-plan.md#MMP-D25); `DeriveDarwinWorkspaceHome` in [`darwinhomelayout.go`](../../internal/entrypoint/darwinhomelayout.go)) | an ordinary directory in this workspace's own home, as on Apple Container |
| macos-user, legacy pre-slice-12a shared account home *(retired in live launches; slated for deletion in slice 13)* | `DeriveDarwinHomeLayout` linked workspace-scope state dirs out of `/Users/_yolojail` | **a real top-level directory in the shared account home** — the 2026-10-30 Mac run |
| `yolo host apply` | per-file write into the user's real home, refusing a path the user owns ([`hostfilestree.go`](../../internal/entrypoint/hostfilestree.go)) | a directory in the user's own home, which is what the agent reads there |

Slice 12a ([MMP-D25](macos-user-model-plan.md#MMP-D25)) landed between the initial draft and this
2026-12-03 audit: **both** `seatbelt-self` and `seatbelt-yolo-account` now run with a
per-workspace `HOME` (`DeriveDarwinWorkspaceHome`), so no live launch creates a shared
`/Users/_yolojail/.gemini` or lays workspace-scope links in `/Users/_yolojail`. Legacy
`DeriveDarwinHomeLayout` and `occupiedLayoutError` remain in the tree only until
[slice 13](macos-user-model-plan.md#slice-13--delete-what-nothing-uses-after-12-macos-ci) deletes
them.

### 2.3 The layout, and what it refuses

On macos-user the `darwin_home_layout` step is the first step that writes into the home
([`bootsteps.go`](../../internal/entrypoint/bootsteps.go)); only `hydrate_session_env`, which
reads the session env file, and `start_egress_probe`, which starts a background probe that
`report_egress` collects at the end, run above it. In both live modes (`DeriveDarwinWorkspaceHome`),
workspace-scope `[[state]]` dirs are real directories in the workspace's own `HOME`, and only
machine-scope dirs (`.gemini-shared-credentials`, etc.), `.cache`, `Library/Caches`, and
`host_files` redirects are symlinks out. `ensureLayoutSymlink` ([`darwinhomelayout.go`](../../internal/entrypoint/darwinhomelayout.go))
repoints a link yolo wrote and **never removes a real path** ([`OQ-HT2`](../reference/macos-user-home-tiers.md#oq-ht2)):
for every live workspace-home launch, `occupiedWorkspaceHomeError` (built with `MMP-D25` after the
2026-11-03 Mac run) already names each occupied path individually with its link target and a
per-path `sudo rm` / `sudo rm -rf` remedy — never wiping the home or account.

A boot step's failure is recorded and the boot **continues**, so every problem is reported in one
boot, and the collected set refuses the boot before the agent starts (`genStep` and
`genStepAbout`, then `genFailuresError`, in [`boot.go`](../../internal/entrypoint/boot.go); the
refusal record in [`bootrefusal.go`](../../internal/entrypoint/bootrefusal.go)). That is the
[A12 ruling](../reference/jail-home.md#why-its-this-way), and both boots run it through one
table (`runSteps`). The overlay install honors the same rule per destination.

### 2.4 The packs

- **`packs/agy`** declares pack-scope `agent = "agy"`, a program, `[[exposes]]` slots for
  `briefing` and `skills` (`project_dirs = [".agents/skills"]`), config surfaces under
  `~/.gemini/antigravity-cli/`, autonomy, `[[state]] at = ".gemini"`, a machine-scope
  `.gemini-shared-credentials` and the hook that links the OAuth token into it
  ([`pack.toml`](../../packs/agy/pack.toml)), and — built with this design — the `agents` tree
  slot for agent definitions ([§5.3](#53-the-slot-in-each-branch)).
- **`matt-agentwork`** (the maintainer's, outside this tree) ships five skills and one
  path-addressed `files` contribution, `from: files/gemini/config/agents` into
  `.gemini/config/agents`, holding `design-research.md`: frontmatter `subagent: true`,
  `mainAgent: false`, `model: flash`, `commandExecutionPolicy: sandbox`. Its manifest comment says
  why it is machine-wide: agy discovers agents from the home, and a workspace without the file is a
  seat that silently researches on Argon. The `paired-design` skill's brief tells the seat to stop
  on `subagent ... not found or not allowed to be invoked`.
- The maintainer's `matt` pack ships a pi `designer` agent into `~/.pi/agent/agents` the same
  way: path-addressed into pi's state folder. It has never collided only because `pi` is selected
  in every one of their launches. It is the same shape, and [§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else)'s
  warning stays quiet for it exactly as long as that holds.

## 3. The diagnosis

Each finding of the [Mac run](#appendix-the-2026-10-30-mac-run), and the one cause under it:

| # | Finding | Cause |
| :--- | :--- | :--- |
| 1 | A launch without agy creates a real `/Users/_yolojail/.gemini`; every later launch selecting agy is refused | the file is path-addressed into a folder whose owner is not selected (P1); macos-user materializes the parent in the shared tier ([§2.2](#22-how-each-backend-materializes-a-path-addressed-files-destination)) |
| 2 | The refusal says `sudo rm -rf /Users/_yolojail` when only `.gemini` is in the way | `occupiedLayoutError` has one remedy for every account-home occupant (P3) |
| 3 | The refused launch wrote agy's `settings.json`, `mcp_config.json`, `cache/onboarding.json` and the token link into the real folder | the boot continues after the layout step fails (P4) |
| 4 | Nothing warns ahead of time | no reader compares a `files` destination against the selected packs' state dirs (P2) |
| 5 | A dangling `.gemini` link from a deleted integration workspace refused a later matt-agentwork launch until `sudo rm` | a layout link this launch does not declare is left alone by design; a path-addressed delivery under it is refused as a link yolo did not lay ([§8](#8-dangling-layout-links-from-dead-workspaces)) |
| — | On Linux podman, a root-owned `/home/agent/.gemini` exists in a jail that does not select agy | the same shape, materialized per launch in the skeleton; harmless today, and the reason the warning in [§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else) is not macOS-only |

Finding 1 is the design's center. Findings 2 to 5 are owed to every pack that keeps the shape, and
to the maintainer until theirs moves.

## 4. The pack-side change: address the agent

### 4.1 The contribution

`matt-agentwork` replaces its path-addressed entry with an addressed one (shown in the current
`[[exposes]]`/`to` `pack.toml` form; legacy `agents = ["agy"]` also decodes):

```toml
[[files]]
from = "files/agy"
to = "agy/agents"
```

and the manifest comment above it reads:

> The Flash research child the `agy` design seat delegates to. Addressed to the agent, not to a
> path: agy's own pack says where agent definitions live and lays that folder per workspace, so
> this lands there only in a launch that selects `agy`, and leaves when it is dropped. A workspace
> may still override it with its own `.agents/agents/` definition, which agy reads first.

What the tree under `files/agy` holds depends on [OQ-FS1](#OQ-FS1); the README's "Design with an
expensive seat" section replaces its `~/.gemini/config/agents/design-research.md` sentence with the
landing path that question settles, and says the file lands only in a launch that selects the
`agy` pack.

**Why not the per-workspace `.agents/agents/` path.** The maintainer runs Argon through `agy` in
every setting — on the host, inside jails, as a subprocess of another agent and directly — and in
every project ([FS-D1](#decision-ledger)). A copy in each project tree would have to be carried by
every repository they touch, including ones that are not theirs. It stays only as the override agy
already offers, which the comment above keeps.

### 4.2 Addressing an agent that is not here: deliver nothing, by default

Under the rule as it stands, the change in [§4.1](#41-the-contribution) makes every launch that
selects `matt-agentwork` and not `agy` **refuse**: an `agents` name no selected pack provides is
fatal ([§2.1](#21-the-two-spellings-of-files)), and the maintainer's config does not select `agy`
today. The maintainer's direction, dictated 2026-10-30 and recorded here as a ruling in progress:

> I'm thinking we shouldn't refuse the launch with agy not selected, because we need a way to have
> a pack distribute configs for agents in case they're enabled, so we could add an `if` key, but I
> feel like we should just make that the default.

**My opinion: they are right, and the standing rule was aimed at a different case.** A content
pack's reason to address an agent is "for whoever has this agent", which is what `briefing` and
`skills` already mean when they broadcast: they reach the selected agents and say nothing about
the rest. Addressed content is the one place where the agent's absence is a refusal, and the tree
already shows the strain: the build-jail exemption in [§2.1](#21-the-two-spellings-of-files)
exists because a narrowed selection dropped an agent a house-rules pack addressed.

**Ruled ([FS-D6](#FS-D6)): skip by default, with no typo refusal.** yolo cannot tell a typo from an
unselected agent, because it cannot know every pack a user could select. The maintainer, ruling
[OQ-FS6](#OQ-FS6): *"There's no way to know what packs could be selected. The premise is false. We
just need to skip by default. There's no way to warn about the typo. You can't have both."*

**The amendment** to [P3](../reference/agent-briefings.md#ba-p3) and
[`OQ-BA3`](../reference/agent-briefings.md#oq-ba3):

| An `agents` name is | Severity | What the user sees |
| :--- | :--- | :--- |
| claimed by a **selected** pack | delivered, or reported if the owner declares no slot of the kind (R1, unchanged) | today's behavior |
| claimed by **no selected pack** | **skipped**: the contribution delivers nothing, the launch runs | one `yolo check` `[SKIP]` line naming the pack and the agent, ending in `yolo pack add <pack>` when a shipped pack provides that agent; one launch line in the pack disclosure |

So `agents: ["agy"]` in a launch without agy is exactly what the manifest comment in
[§4.1](#41-the-contribution) says it is, and `agents: ["agyy"]` is skipped the same way: its
`[SKIP]` line, which names the agent as written, is where a misspelling shows.

A pack a workspace turned off is unselected there. The per-workspace `off = true` on a pack entry
is L4's ([`config/user-config.md`](../reference/config/user-config.md#one-switch-packs)), kept as a pack switch by
[`loophole-grants.md`](../reference/loophole-grants.md) and not built: a pack off in one
workspace runs none of its machinery there, and its agent's addressed content is skipped there too.

**Default, not an opt-in key.** An `if`/`optional` key would keep today's refusal for packs that do
not write it. Against it: the key is what every content pack would write, since addressing an
agent *means* "if present"; it is a second behavior to document and test; and the cost the key
would guard against, a silently skipped typo, is not one yolo can catch either way: a name a
selected pack does not claim may belong to a pack yolo has never seen. No inverse `required` key is proposed either;
a pack that cannot work without an agent declares `needs` on its pack.

**What it changes elsewhere.** The build-jail exemption in [`seal.go`](../../internal/cli/run/seal.go)
for this gate becomes unnecessary and may stay; `yolo check` gains the gate it lacks today, with
the skip as `[SKIP]`, which it counts apart from passes; `yolo host apply`'s refusal narrows the
same way. Splitting the agy file into its own pack selected beside agy (a `matt-agy`) was the
earlier way around the refusal; under the amendment it is unnecessary and is not proposed.

## 5. The agy slot, and the one thing nobody has measured

### 5.1 What agy reads, and what nobody has measured

Google's Antigravity CLI documentation describes custom agents as a **directory per agent holding
`agent.md`**: the `/agents` panel's header shows the templates
`{workspace}/.agents/agents/{agent_name}/agent.md` and `~/.gemini/config/agents/{agent_name}/agent.md`,
its instructions say "create a directory matching your agent name and add an `agent.md` file with
YAML frontmatter", its example frontmatter carries `name: code-reviewer`, and its mistakes table
says the scanner "looks specifically inside `agents/` directories"
([Agents command](https://antigravity.google/docs/cli/commands/agents), read 2026-10-30). The
maintainer's flat `agents/design-research.md` works too, by their own report, so agy reads at
least two shapes. The documentation does not say whether the agent's name comes from the
directory or from the frontmatter `name`, and does not say whether the scan recurses.

That gap is exactly the question a slot raises. `SlotLanding` puts a contributing pack's tree at
`<slot>/<pack>`, so with a slot at `.gemini/config/agents`:

| The pack ships | agy sees | Loads if |
| :--- | :--- | :--- |
| `files/agy/design-research.md` (today's file) | `agents/matt-agentwork/design-research.md` | the scan recurses into a directory and reads flat files there — **the least likely reading of the docs** |
| `files/agy/agent.md` with `name: design-research` | `agents/matt-agentwork/agent.md` — the documented layout | the agent's name comes from frontmatter; if it comes from the directory, the agent is called `matt-agentwork` |
| `files/agy/design-research/agent.md` | `agents/matt-agentwork/design-research/agent.md` | the scan recurses one level |

### 5.2 The one check that settles it, and who runs it

No automated test may start an agent (the repository's rule: `--version` probes only), so this is
the maintainer's to run once, on any machine with `agy`:

1. Create `~/.gemini/config/agents/probe-pack/agent.md` with the frontmatter of
   `design-research.md` and `name: probe-by-frontmatter`.
2. Create `~/.gemini/config/agents/probe-pack/probe-nested/agent.md` with `name: probe-nested`,
   and `~/.gemini/config/agents/probe-pack/probe-flat.md` with `name: probe-flat`.
3. Start `agy`, open `/agents`, and read **Available Agents**.
4. Remove `~/.gemini/config/agents/probe-pack`.

What the panel lists decides the row, and the row decides the branch:

| Listed | Meaning | Branch |
| :--- | :--- | :--- |
| `probe-by-frontmatter` | the name comes from frontmatter | **A** — the plain slot is enough |
| `probe-pack` | the name comes from the directory | **B** — the slot needs a way to name the landing |
| `probe-nested` or `probe-flat` as well | the scan recurses | **C** — a pack may ship several agents under one tree |

### 5.3 The slot, in each branch

The slot itself is the same in every branch, and it is a change to a pack yolo ships, so it is a
yolo change ([FS-D3](#FS-D3), [FS-D7](#FS-D7)), spelled with `[[exposes]]` as `packs/pi`'s
`packages` slot is today ([`pack-system.md`](../reference/pack-system.md#slots-and-contributions)):

```toml
[[exposes]]
# Where a pack lands an Antigravity agent definition: agy reads a directory per agent holding
# agent.md under this folder (Antigravity CLI docs, "Agents command"), and SlotLanding's
# <slot>/<pack> is that directory. Outside every folder agy's own config generators write.
accepts = "tree"
expects = ["agent.md"]
into = ".gemini/config/agents"
name = "agents"
```

**Settled ([FS-D7](#FS-D7), designer decision 2026-12-03, reversible by the owner):** ship **Branch A**
(the plain `[[exposes]]` slot above, with no new schema field). The slot declaration is identical
across Branches A, B, and C, Google's documented layout matches `<slot>/<pack>/agent.md`, and
adding `as` before a real `agy` `/agents` run proves directory-name precedence would invent schema
on speculation. The manual [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it) check stays
as an unmeasured verification item; if it reports `probe-pack`, Branch B (`as`) is the
pre-specified follow-up.

- **Branch A (chosen).** Nothing else. A content pack ships one agent per tree with `agent.md` at the root;
  `expects` warns at `pack lint` when it is missing. One agent per contributing pack is the limit,
  and a pack wanting two ships two packs or waits for C.
- **Branch B (pre-specified follow-up if [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it) lists `probe-pack`).** The agent would be named for the contributing pack. Two ways out, and the design
  prefers the first:
  - **`as` on the addressed contribution** — `[[files]] to = "agy/agents", from = ..., as = "design-research"`
    replaces the contributing pack's name in the landing with the name given. It keeps every
    property the per-pack subdirectory exists for (nothing lands at the slot root; the owner's own
    tree is untouched), moves the one collision class from "impossible" to "refused by name" at
    the same pre-flight that refuses two `files` claims on one path today (`PackDestConflicts`),
    and feeds `register` the same landing. `as` is refused on a path-addressed contribution and
    on a slot, must be a single path component, and two addressed trees for one agent with one
    `as` across the selected set are refused naming both packs.
  - **`layout = "flat"` on the slot** — land each contributor's entries directly in the slot. It
    reaches more agents' conventions but gives up the subdirectory, so the pre-flight has to
    refuse any basename two contributors share, and `register` has nothing to list. Kept as the
    fallback for an agent whose convention has no subdirectory at all.
- **Branch C (if [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it) lists `probe-nested` or `probe-flat`).** The plain slot, and a pack may ship `files/agy/<name>/agent.md` several times over.
  `expects` then names nothing, or the slot drops it.

`register` is not an option here: agy's `settings.json` is an alias table for models and names no
list of agent paths that anyone has found. If one exists it becomes branch A's refinement, not a
new branch.

## 6. The foreign-parent shape: warn where a pack is known to keep state, and nowhere else

**Foreign-parent delivery** *(coined here)* is a path-addressed `files` destination inside a
dot-directory that some pack the user could select — shipped, or configured in their `packs` —
declares as `[[state]]`, in a launch that does not select that pack, whether a `[[files]]` entry
or a file under the pack's `home/` folder spells it ([§2.1](#21-the-two-spellings-of-files)). It is not a nested delivery
into a *selected* pack's state, which works on every backend and stays legal, and it is not a
delivery into a dot-directory no pack anywhere claims, which is nobody's business but the pack's.

### 6.1 What is legitimate here, and why it is not an error

The maintainer asked what the valid use is, and why this is not an error. In plain words:

- **A pack configuring a tool yolo has no pack for.** A pack that ships `~/.tmux/plugins`, a
  `~/.ripgreprc`, or an agent definition for a CLI nobody has written a pack for is doing the only
  thing it can: naming the path. No pack claims the folder, so nothing here fires, and nothing
  should; a warning on every launch of a correct config is noise that teaches people to ignore
  warnings.
- **A pack configuring an agent the user runs unmanaged.** This is the maintainer's own case today:
  `agy` hand-installed in a jail, reading a real `~/.gemini`, and `matt-agentwork` putting the file
  where it reads. At `yolo host apply` the same delivery lands in the user's real home, which is
  exactly where that agent reads. The config is *correct for its author*; what is wrong is only
  that on `macos-user` the folder it makes is in the wrong tier, and that the author had a better
  spelling. That is a warning's shape: the launch runs, the file lands, and the line names the
  spelling that costs nothing now that [§4.2](#42-addressing-an-agent-that-is-not-here-deliver-nothing-by-default)
  makes an absent agent a skip rather than a refusal.
- **Why not an error.** On podman the folder is a per-launch skeleton entry and on Apple Container
  and both current macos-user modes ([§2.2](#22-how-each-backend-materializes-a-path-addressed-files-destination))
  it is an ordinary directory in the per-workspace home; none of them outlives the workspace or
  blocks another pack. An error would refuse, on every backend, a config that works on all of them
  and is the intent at the host — against the parity principle. The warning names the cleaner
  agent-addressed spelling instead.

### 6.2 Three readers, one rule

| Reader | Knows | Says |
| :--- | :--- | :--- |
| `yolo pack lint <dir>` (no config) | the one pack, and the shipped set | a **note** when a shipped pack declares the destination's dot-directory as state: address that pack's agent instead ([§10](#10-the-messages)) |
| `yolo check`, Packs section | the selected set and the wider vocabulary | a **warning** when a pack the user could select, and did not, declares the dot-directory as state; silent when a selected pack does (the nested case) or when none does |
| the launch pre-flight (`stagePacks`) and `yolo host apply` | the same | the same warning, once, on stderr beside `reportUnmatchedAudiences`'s line |

The rule reads a wider vocabulary than the selection: the packs yolo ships and the entries in the
user's `packs`. That set is not every pack a user could select ([FS-D6](#FS-D6)), so this warning
covers only the packs yolo can see, and says nothing about the rest. It is no breach of [`OQ-BH14`](../reference/jail-home.md#oq-bh14): it
reserves nothing and refuses nothing. It names an unselected pack in *advice*, as
`config.UseProfileCLINames` and `packload.AgentAudienceSkips` already do, and the remedy it names
is the pack's spelling, not the user's config. As built, the wider vocabulary is the shipped set
(`packload.Embedded()`): every entry in the user's `packs` is selected, since the per-workspace
`off` switch is not built ([§4.2](#42-addressing-an-agent-that-is-not-here-deliver-nothing-by-default)),
so no configured pack is ever the unselected owner. A `files` entry gated with `when_pack` on a
pack the set does not select delivers nothing and is not read (the shipped `herdr` pack's hook
scripts into each agent's folder are this case). **Settled ([FS-D8](#FS-D8), designer decision
2026-12-03, reversible by the owner):** keep the narrow rule (Option A — warn only where a known
unselected pack declares the dot-directory as `[[state]]`), rejecting both the broad rule
(Option B, permanent noise on unclaimed dot-dirs) and a refusal (Option C, breaks valid host
configs and backend parity).

### 6.3 On macos-user: no overlay top-level-dir reclaim ([FS-D9](#FS-D9))

*Superseded by slice 12a ([MMP-D25](macos-user-model-plan.md#MMP-D25)) and settled as not built
([FS-D9](#FS-D9), designer decision 2026-12-03, reversible by the owner).*

The original draft proposed recording every top-level account-home directory `install_home_overlay`
created and letting `darwin_home_layout` reclaim an untouched directory it had made. Slice 12a
moved **both** `seatbelt-self` and `seatbelt-yolo-account` onto per-workspace `HOME`
(`DeriveDarwinWorkspaceHome`), where workspace-scope `[[state]]` dirs are real directories rather
than symlinks from `/Users/_yolojail` ([§2.2](#22-how-each-backend-materializes-a-path-addressed-files-destination)),
and `occupiedWorkspaceHomeError` already names each occupied path individually. Adding
auto-reclaim to the retired `DeriveDarwinHomeLayout` path would be dead code deleted in slice 13
and would carve an unnecessary exception into [`OQ-HT2`](../reference/macos-user-home-tiers.md#oq-ht2).
[`OQ-HT2`](../reference/macos-user-home-tiers.md#oq-ht2) stays intact with no exception;
[`OQ-HT5`](../reference/macos-user-home-tiers.md#oq-ht5) remains its own reference-doc question.

## 7. The layout refusal: name the path, stop the boot

### 7.1 Name the path

**Satisfied for every live launch by `occupiedWorkspaceHomeError` (`MMP-D25`).** Under slice 12a,
both `seatbelt-self` and `seatbelt-yolo-account` run through `DeriveDarwinWorkspaceHome` and hit
`occupiedWorkspaceHomeError` ([`darwinhomelayout.go`](../../internal/entrypoint/darwinhomelayout.go)),
which lists each occupied path with where its link points and prints one `sudo rm` / `sudo rm -rf`
per path — never wiping the home or account ([FS-D4](#FS-D4)). Legacy `occupiedLayoutError` is no
longer reached by live launches and awaits deletion in slice 13, so no further code change is
needed for [§7.1](#71-name-the-path).

### 7.2 Stop the boot

**Settled ([FS-D10](#FS-D10), designer decision 2026-12-03, reversible by the owner):** on
macos-user, a `darwin_home_layout` failure **ends the bootstrap** after the refusal is written
(Option A). It is the first step that writes, so nothing is lost from the one-boot report: the
two steps above it read the session env and start the egress probe, which the stop leaves
uncollected, so that refused boot reports no egress finding. Every later step writes into tiers
the layout did not lay. The refusal record lists the layout failure alone, and the last line says
why nothing else ran ([§10](#10-the-messages)). This narrows [A12](../reference/jail-home.md#why-its-this-way)'s
"after every remaining generator has run" for this one step on `bootDarwin`, in both modes
(the workspace-home layout still refuses a linked sidecar path or an occupied machine/cache/`host_files`
link). The container boot keeps its rule: its tiers are the launcher's mounts, and no step there
has this precondition.

## 8. Dangling layout links from dead workspaces

**Closed / not built ([FS-D11](#FS-D11), designer decision 2026-12-03, reversible by the owner,
constrained by [MMP-D25](macos-user-model-plan.md#MMP-D25) and owner ruling
[OQ-MM4](macos-user-model.md#OQ-MM4)).**

Only the pre-slice-12a shared-account-home layout laid workspace links in `/Users/_yolojail`.
Since slice 12a ([MMP-D25](macos-user-model-plan.md#MMP-D25)), both `seatbelt-self` and
`seatbelt-yolo-account` use per-workspace `HOME` (`DeriveDarwinWorkspaceHome`) and lay no
workspace links in `/Users/_yolojail`. Meanwhile, owner ruling [OQ-MM4](macos-user-model.md#OQ-MM4)
forbids migrating, cleaning up, or announcing the old account once launches move. Adding
`yolo check` warnings and `yolo prune --apply` cleanup specifically for legacy `/Users/_yolojail`
dangling links would contradict [`OQ-MM4`](macos-user-model.md#OQ-MM4) and add code for a retired layout; no dangling-link
housekeeping is built.

## 9. Parity across backends and notches

Dispositions are [`backend-parity.md`](../reference/backend-parity.md#the-six-dispositions)'s.

| Behavior | podman | Apple Container | macos-user (`seatbelt-self` / `seatbelt-yolo-account`) | `yolo host apply` / `yolo host --` |
| :--- | :--- | :--- | :--- | :--- |
| Agent-addressed `files` lands at `<slot>/<pack>` when agy is selected | Honored (bind) | Honored (bind) | Honored (overlay) | Honored (per-file write) |
| An `<agent>` name no selected pack claims is skipped, with one line (`FS-D6`, built) | Honored | Honored | Honored | Honored |
| Foreign-parent warning (`FS-D8`) | Honored | Honored | Honored | Honored |
| Foreign parent materialized | HonoredBy: per-launch skeleton dir, gone at exit | HonoredBy: dir in the per-workspace home | HonoredBy: dir in the per-workspace home (both modes, `MMP-D25`) | NotApplicable: the user's home is the right tier |
| Layout refusal names the path (`FS-D4`, satisfied by `occupiedWorkspaceHomeError`) | NotApplicable | NotApplicable | Honored | NotApplicable |
| Boot stops after layout failure (`FS-D10`) | NotApplicable: no layout step | NotApplicable | Honored, both modes | NotApplicable |
| Dangling-link housekeeping (`FS-D11`, retired) | NotApplicable | NotApplicable | NotApplicable: neither mode lays workspace links in a shared account home (`MMP-D25`, [`OQ-MM4`](macos-user-model.md#OQ-MM4)) | NotApplicable |

Every row a backend honors by a different mechanism names it, as the census requires, and the
annotation test (`backendparity_test.go`) covers any runtime-gated line the build adds.

## 10. The messages

Each is the whole message, with its next step on the following line, per the
[Happy Path Principle](../reference/happy-path-principle.md).

**`yolo check`, Packs section — the foreign-parent warning** (`FS-D8`; the launch prints the same
as `Warning:` on stderr, and `yolo host apply` beside its report):

```text
  [WARN] pack matt-agentwork: files into ~/.gemini/config/agents lands inside ~/.gemini, where the agy pack keeps its state, and agy is not selected
       -> Address the agent's slot instead; the files then land in agy's own folder when agy is selected, and nowhere when it is not. In that [[files]] entry of the pack's manifest, replace the into line with to = "agy/agents", then run yolo check
```

(When no tree slot of the owning pack holds the destination, the `->` line fabricates no
`to = "<agent>/<slot>"` target; it reads `The agy pack keeps its state in ~/.gemini: select it
where this pack runs (yolo pack add agy), or have pack matt-agentwork deliver outside that folder`.)

**`yolo check`, Packs section — a skipped audience** ([§4.2](#42-addressing-an-agent-that-is-not-here-deliver-nothing-by-default),
built as `FS-D6`; the launch prints the first line in its pack disclosure):

```text
  [SKIP] pack matt-agentwork: files for agy not delivered — no selected pack provides agy
       -> If you want it here:  yolo pack add agy
```

The `->` line appears only when a shipped pack provides the agent; for any other name the `[SKIP]`
line stands alone, and a misspelled name reads there as written.

**`yolo check` and the launch — a name no pack declares.** The refusal that used to stop the
launch here (`agentAudienceMessage`, with a did-you-mean) is gone: the name is skipped with the
line above ([FS-D6](#FS-D6), built). The launch prints it in its pack lines as
`packs: skipped — pack matt-agentwork: files for agyy not delivered — no selected pack provides agyy`,
and `yolo host apply` as a `skipped` line in its report.

**`yolo pack lint`** (a note, exit 0, `FS-D8`):

```text
  note  files into .gemini/config/agents lands inside .gemini, where the agy pack keeps its state. Address its agent slot instead, so the files land in agy's folder when agy is selected and nowhere when it is not: in that [[files]] entry, replace the into line with to = "agy/agents"
```

**The bootstrap, after a layout failure** (`FS-D10`, the last line of the refusal):

```text
darwin_home_layout failed, so no later step ran: every one of them writes into the home this layout lays. Fix the path above, then launch again.
```

*(The per-path account-home refusal, overlay-reclaim line, and dangling-link check warning from
the 2026-10-30 draft are retired under `MMP-D25`, [FS-D9](#FS-D9), and [FS-D11](#FS-D11):
`occupiedWorkspaceHomeError` already prints per-path remedies for live launches.)*

## 11. Tests

Each is named so that deleting the production call site fails it, and each says what it asserts.

| Test | Pins | Fails when |
| :--- | :--- | :--- |
| `TestAgyDeclaresAFilesSlotForAgentDefinitions` (`internal/packload`) | `packs/agy` loaded through `packload.Embedded()` declares one `[[exposes]]` tree slot `agents` at `.gemini/config/agents` expecting `agent.md` (`FS-D3`, `FS-D7`) | the slot is removed or moved |
| `TestAnAgyAddressedTreeLandsAtBothNotches` (`internal/cli/run`, beside `filesslotparity_test.go`) | a fixture pack `[[files]] to = "agy/agents"` lands at `.gemini/config/agents/<pack>` in `packFilesTargets` and in `RenderHostFiles` after `ResolveDestinations`; nothing lands without `agy` selected (`FS-D3`, `FS-D7`) | either notch stops resolving through `SlotLanding` |
| `TestCheckWarnsOnFilesIntoAKnownUnselectedPacksStateDir` (`internal/cli/check`) | a configured pack delivering `files` into `.gemini/config/agents` warns with the [§10](#10-the-messages) text while agy is unselected, and selecting agy silences it (`FS-D8`) | the check is deleted or warns on the nested case |
| `TestForeignParentDeliveriesFollowTheNarrowRule` (`internal/packload`) | over a fixture owner declaring `[[state]] at = ".probe"` and a tree slot under it: a `[[files]]` entry and a `home/.probe/x` file each yield a finding (the first naming `probe/agents`, the second no address), while a `when_pack`-gated entry, the nested case and an unclaimed `.tmux` folder yield none (`FS-D8`) | the rule widens, narrows, or fabricates a slot address |
| `TestLaunchWarnsOnAForeignParentDelivery` (`internal/cli/run`), with its `yolo host apply` twin `TestApplyHostWarnsOnAForeignParentDelivery` (`internal/cli`) | `stagePacks` and `yolo host apply` print the same warning once, naming the unselected owning pack; the launch/apply proceeds (`FS-D8`) | the pre-flight line is deleted |
| `TestPackLintNotesAForeignParentDelivery` (`internal/cli`) | `yolo pack lint` on a pack delivering into a shipped pack's state dir prints the note naming that pack's agent slot and exits 0; into an unclaimed dot-directory it prints nothing (`FS-D8`) | the note is deleted, becomes a refusal, or fires on an unclaimed directory |
| `TestADarwinLayoutRefusalStopsTheBoot` (`internal/entrypoint`) | `runSteps` over a synthetic table with a failing `darwin_home_layout`: no later step runs on the darwin target, every later step runs on the container target, a passing layout lets the darwin boot run on, the last line is the [§10](#10-the-messages) text, and the real table still names the step (`FS-D10`) | the stop is deleted, leaks to the container boot, or the step is renamed away from it |
| `TestNoShippedPackDeliversFilesIntoAnotherShippedPacksState` (`internal/packload`) | over the embedded set, no path-addressed `files` destination lies under another shipped pack's `[[state]]`, except the listed `muse-planner` (`FS-D8`) | a shipped pack adopts the shape, or the exception stops having it |
| `TestEveryHintedYoloCommandExists` (existing) | every `yolo …` in the new messages is a real command | a message names a verb that is not there |

The `darwinoverlaylinks_test.go` boots whose layout refuses now assert the stop, and drive
`InstallHomeOverlay` directly to keep the overlay step's own link checks covered.

*(Also built: the `FS-D6` skip tests in `internal/packload/agentaudience_test.go`,
`internal/cli/run/packagentaudience_test.go`, `internal/cli/applyhostaudience_test.go`, and
`internal/cli/check/packaudiences_test.go`; and `occupiedWorkspaceHomeError` per-path refusal tests
in `internal/entrypoint/darwinhomelayout_test.go`. Retired under `FS-D9` and `FS-D11`: overlay
attribution, auto-reclaim, and legacy account-home dangling-link tests.)*

Nothing here starts `agy`. The one measurement that needs it is [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it)'s, and it is the maintainer's.

## 12. What this does not propose

- No change to how a nested `files` destination under a **selected** pack's state works; it works
  on every backend and this design relies on it.
- No typo detection for an `agents` name ([FS-D6](#FS-D6)): yolo cannot know every pack a user
  could select, so a name no selected pack claims is skipped, and its `[SKIP]` line is where a
  misspelling shows.
- No `if`/`optional` key on an addressed contribution, and no `required` inverse: skip is the
  default, and a pack that cannot work without an agent says so with `needs`.
- No warning on a path-addressed `files` destination in a dot-directory no pack the user could
  select claims as state.
- No `[[state]]` for `matt-agentwork` over `.gemini`: two packs claiming one state dir is a
  collision, not a fix.
- No general "deliver into the owning pack's location even when it is not selected": that is
  core learning which pack owns a path it was told not to know, and it resurrects the
  shipped-set reservation [`OQ-BH14`](../reference/jail-home.md#oq-bh14) removed.
- No change to the container boot's report-every-problem rule.
- No per-project `.agents/agents/` delivery by yolo ([FS-D1](#decision-ledger)).

## 13. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| Keep path-addressed delivery and have the layout migrate a real `.gemini` into the sidecar | Rejected: [`OQ-HT2`](../reference/macos-user-home-tiers.md#oq-ht2) rules out migration, and slice 12a ([MMP-D25](macos-user-model-plan.md#MMP-D25)) made workspace state real directories in `<workspace>/.yolo/home` ([FS-D9](#FS-D9)) |
| Refuse any path-addressed `files` whose parent is another known pack's state | Rejected: refuses, on every backend, a config that is correct at the host and harmless on two backends, over a hazard one backend has ([§6.1](#61-what-is-legitimate-here-and-why-it-is-not-an-error)) |
| Warn on any path-addressed `files` destination in a dot-directory no selected pack declares (the broad rule) | Rejected: a pack configuring a tool yolo has no pack for would warn on every launch forever, and a permanent warning on a correct config trains people to ignore warnings; the hazard is only a folder some pack keeps state in ([§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else)) |
| A `register` into an agy settings list of agent paths | Not available: no such list is documented or found; becomes a refinement if one appears |
| Per-project `.agents/agents/` as the primary delivery | Rejected by the maintainer ([FS-D1](#decision-ledger)); kept as agy's own override |
| An opt-in key (`if`, `optional`) making one addressed contribution survivable where its agent is absent | Rejected in favor of the default: every content pack would write it, it is a second behavior to document, and the typo it guards against cannot be caught either way ([FS-D6](#FS-D6)) |
| Keep the refusal and select `agy` in the maintainer's user config everywhere | Rejected by the maintainer's direction: a pack must be able to ship config for an agent in case it is enabled |
| Split the agy file into its own pack (`matt-agy`) selected beside `agy` | Rejected: a workaround for the refusal the amendment removes; two packs to keep in step for one file |
| A `flat` slot layout as the first answer to branch B | Deferred: `as` keeps the subdirectory's guarantees and solves the same case |

## 14. Risks

| Risk | Mitigation |
| :--- | :--- |
| agy's scanner names the agent for the directory (branch B) and `as` is not built yet | the paired-design brief names the agent `matt-agentwork` until it is; the file still loads |
| A well-spelled `agents` name for a pack the user forgot to select is skipped in silence | the skip is never silent: `yolo check` prints a `[SKIP]` line ending in `yolo pack add <pack>`, and the launch prints one line in its pack disclosure |
| A misspelled `agents` name is skipped rather than refused | ruled acceptable ([FS-D6](#FS-D6)): yolo cannot tell it from an agent it has never seen; the `[SKIP]` line names it as written |
| Stopping the boot hides a second, independent problem until the next launch | the layout is the first step that writes, so every later failure would be the first one wearing a different label; the refusal says why nothing else ran ([FS-D10](#FS-D10)) |
| The warning fires on a pack whose foreign parent is deliberate at `yolo host apply` | it is a warning at exit 0, and declaring the dir as the pack's own state silences it |

## 15. Sequencing

`FS-D6` (skip-by-default addressing) and `occupiedWorkspaceHomeError` (per-path layout refusal on
live launches under `MMP-D25`) were built first. The three slices below were built 2026-12-03; what
remains is the maintainer's one [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it) check
and, if it lists `probe-pack`, Branch B:

1. **The `packs/agy` `[[exposes]]` `agents` slot** ([FS-D3](#FS-D3), [FS-D7](#FS-D7)) and its
   slot-landing parity tests; after which `matt-agentwork` can switch to `to = "agy/agents"` and
   the maintainer can run the [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it) `/agents`
   check (Branch B adds `as` only if that check lists `probe-pack`).
2. **The foreign-parent warning** ([FS-D5](#FS-D5), [FS-D8](#FS-D8)) in `yolo pack lint` (note),
   `yolo check`, launch pre-flight (`stagePacks`), and `yolo host apply`, plus
   `TestNoShippedPackDeliversFilesIntoAnotherShippedPacksState`.
3. **Stop the `bootDarwin` bootstrap after `darwin_home_layout` fails** ([FS-D10](#FS-D10)) in
   `internal/entrypoint/bootsteps.go`, with `TestADarwinLayoutRefusalStopsTheBoot`.

## Open Questions

None. Every open question from the 2026-10-30 draft is settled in the
[Decision Ledger](#decision-ledger) below: [OQ-FS6](#OQ-FS6) is an owner ruling
([FS-D6](#FS-D6), built 2026-11-06), and [OQ-FS1](#OQ-FS1)–[OQ-FS5](#OQ-FS5) are settled on
2026-12-03 as designer decisions [FS-D7](#FS-D7)–[FS-D11](#FS-D11) (reversible by the owner).

## Decision Ledger

*`FS-D1` and `FS-D6` are owner rulings (quoting the maintainer verbatim). `FS-D2`–`FS-D5` and
`FS-D7`–`FS-D11` are designer decisions (reversible by the owner).*

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="FS-D1"></a>FS-D1 | **Maintainer ruling:** the maintainer runs Argon through `agy` in every setting (host, jail, subprocess, direct) and every project, so the research child must be delivered wherever `agy` runs under yolo, on every notch and backend; a per-project `.agents/agents/` copy is rejected as the primary delivery and kept only as agy's own override. Their words: *"I use argon in agy in all scenarios, host and jail subprocess and not. not sure how this could be per-project."* | 2026-10-30 | [§4.1](#41-the-contribution) | — |
| <a id="FS-D2"></a>FS-D2 | *Designer decision (reversible by the owner).* A path into another pack's state folder is an address, and the pack-side fix is agent-addressed `files` (`to = "<agent>/<slot>"`, legacy `agents = [...]`); a nested delivery under a *selected* pack's state stays legal on every backend. | 2026-10-30 | [§1](#1-the-verdict), [§4](#4-the-pack-side-change-address-the-agent) | — |
| <a id="FS-D3"></a>FS-D3 | *Designer decision (reversible by the owner).* The agy `[[exposes]]` `agents` slot (`accepts = "tree"`, `into = ".gemini/config/agents"`, `expects = ["agent.md"]`) is a change to a pack yolo ships (`packs/agy/pack.toml`), so it is a yolo change. | 2026-10-30 | [§5.3](#53-the-slot-in-each-branch) | 2026-12-03: `packs/agy/pack.toml` |
| <a id="FS-D4"></a>FS-D4 | *Designer decision (reversible by the owner).* Layout refusals name each occupied path individually with its own removal command rather than offering a whole-account/whole-home reset. | 2026-10-30 | [§7.1](#71-name-the-path) | satisfied for all live launches by `occupiedWorkspaceHomeError` (`MMP-D25`, `internal/entrypoint/darwinhomelayout.go`) |
| <a id="FS-D5"></a>FS-D5 | *Designer decision (reversible by the owner), refined by [FS-D8](#FS-D8) and [FS-D9](#FS-D9).* No new refusal of the foreign-parent shape on any backend; the same warning on all of them, only where a known unselected pack keeps state in the folder. | 2026-10-30 | [§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else), [§9](#9-parity-across-backends-and-notches) | 2026-12-03: `packload.ForeignParentDeliveries` |
| <a id="FS-D6"></a><a id="OQ-FS6"></a>FS-D6 | **Maintainer ruling** on [OQ-FS6](#OQ-FS6): content addressed to an agent no selected pack provides is skipped by default, and the launch runs; there is no `if` key and no typo refusal, because yolo cannot know every pack a user could select. Their words: *"There's no way to know what packs could be selected. The premise is false. We just need to skip by default. There's no way to warn about the typo. You can't have both."* | 2026-10-31 | [§4.2](#42-addressing-an-agent-that-is-not-here-deliver-nothing-by-default) | 2026-11-06: `packload.AgentAudienceSkips`; disclosed by the launch (`discloseAudienceSkips`), `yolo host apply` (a `skipped` line) and `yolo check` (Pack audiences `[SKIP]` rows); extended to `to` by `SC-D6` (`aa5a032fb`) |
| <a id="FS-D7"></a><a id="OQ-FS1"></a>**FS-D7 ([OQ-FS1](#OQ-FS1))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Ship the plain `[[exposes]]` `agents` slot in `packs/agy/pack.toml` first**, with no new manifest field (`accepts = "tree"`, `into = ".gemini/config/agents"`, `expects = ["agent.md"]`). The slot declaration is identical across Branches A, B, and C, Google's documented layout matches `<slot>/<pack>/agent.md`, and adding `as` or `layout = "flat"` before a live `agy` `/agents` probe proves directory-name precedence would invent schema on speculation. The manual [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it) probe stays an unmeasured verification item; if it lists `probe-pack`, Branch B (`as` on addressed `[[files]]`) is the pre-specified follow-up. Rejected alternatives: **B** (`as` upfront before measurement) and **C** (assuming recursion before measurement). | 2026-12-03 | [§5.3](#53-the-slot-in-each-branch) | 2026-12-03: `packs/agy/pack.toml` (Branch A; [§5.2](#52-the-one-check-that-settles-it-and-who-runs-it) unmeasured) |
| <a id="FS-D8"></a><a id="OQ-FS2"></a>**FS-D8 ([OQ-FS2](#OQ-FS2))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Warn only where a known unselected pack (shipped or configured in user `packs`) declares the dot-directory as `[[state]]`** (`yolo pack lint` prints a note against shipped packs; `yolo check`, launch pre-flight `stagePacks`, and `yolo host apply` print a warning). Silent on unclaimed dot-directories (e.g. `~/.tmux/plugins`) and silent when the owning pack is selected (nested delivery). Advice-only, reserving and refusing nothing ([`OQ-BH14`](../reference/jail-home.md#oq-bh14)). Rejected alternatives: **B** (warn on any undeclared dot-folder — permanent noise on valid configs for tools yolo has no pack for) and **C** (refuse — breaks valid host configs and harmless per-launch/per-workspace deliveries, violating backend parity). | 2026-12-03 | [§6](#6-the-foreign-parent-shape-warn-where-a-pack-is-known-to-keep-state-and-nowhere-else), [§10](#10-the-messages) | 2026-12-03: `packload.ForeignParentDeliveries`, in `yolo pack lint`, `yolo check`, `warnForeignParents` and `yolo host apply` |
| <a id="FS-D9"></a><a id="OQ-FS3"></a>**FS-D9 ([OQ-FS3](#OQ-FS3))** | *Designer decision (2026-12-03, reversible by the owner).* **Option B — Do not add overlay top-level-directory attribution or automatic directory reclaim**; keep [`OQ-HT2`](../reference/macos-user-home-tiers.md#oq-ht2) intact with no exception. Slice 12a (`MMP-D25`) moved both `seatbelt-self` and `seatbelt-yolo-account` onto per-workspace `HOME` (`DeriveDarwinWorkspaceHome`), where workspace-scope `[[state]]` dirs are real directories rather than symlinks from `/Users/_yolojail`, eliminating the shared-account-home collision; and `occupiedWorkspaceHomeError` already gives per-path remedies. Building auto-reclaim for the retired `DeriveDarwinHomeLayout` path would be dead code deleted in slice 13. Rejected alternative: **A** (reclaim untouched overlay-created directories in the retired shared-account-home layout). | 2026-12-03 | [§6.3](#63-on-macos-user-no-overlay-top-level-dir-reclaim-fs-d9) | n/a (not built) |
| <a id="FS-D10"></a><a id="OQ-FS4"></a>**FS-D10 ([OQ-FS4](#OQ-FS4))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Stop the `bootDarwin` bootstrap immediately when `darwin_home_layout` fails** (in both `seatbelt-self` and `seatbelt-yolo-account`), writing the layout refusal alone plus the closing line explaining why no later step ran. Narrows [A12](../reference/jail-home.md#why-its-this-way) for this one step on `bootDarwin` only; container boots are unchanged. `darwin_home_layout` is the first step that writes into `HOME`, and every later step writes into tiers it lays. Rejected alternative: **B** (continue and maintain a separate skip list of steps that write under `HOME` — fragile second list with nothing gained). | 2026-12-03 | [§7.2](#72-stop-the-boot), [§10](#10-the-messages) | 2026-12-03: `runSteps` (`darwinHomeLayoutStep`, `darwinLayoutStopLine`) |
| <a id="FS-D11"></a><a id="OQ-FS5"></a>**FS-D11 ([OQ-FS5](#OQ-FS5))** | *Designer decision (2026-12-03, reversible by the owner; constrained by built slice 12a `MMP-D25` and owner ruling [OQ-MM4](macos-user-model.md#OQ-MM4)).* **Retired / do not build `/Users/_yolojail` dangling-link housekeeping in `yolo check` or `yolo prune`.** Since slice 12a (`MMP-D25`), neither `seatbelt-self` nor `seatbelt-yolo-account` lays workspace links in `/Users/_yolojail`, and owner ruling [`OQ-MM4`](macos-user-model.md#OQ-MM4) forbids migrating, cleaning up, or announcing the old account once launches move. Rejected alternatives: **A** (`yolo check` + `yolo prune --apply` cleanup of legacy `/Users/_yolojail` links — contradicts [`OQ-MM4`](macos-user-model.md#OQ-MM4) and adds code for a retired layout) and **B** (auto-remove dangling links in the layout — unsafe for unmounted volumes and also retired). | 2026-12-03 | [§8](#8-dangling-layout-links-from-dead-workspaces) | n/a (retired) |

## Appendix: evidence, by symbol

Read 2026-10-30 at `e4345e69d`, and every symbol below re-read at `a078c5999` the same day.
Symbols rather than lines, so a move does not make this false.

- Added at the re-read: the macos-user mode is `macos_user_mode` (`ParseMode`, `LaunchHomes` in
  [`mode.go`](../../internal/macosuser/mode.go); default `account`), and `self` mode's layout is
  `DeriveDarwinWorkspaceHome`, chosen by `darwinHomeLayoutFor` when `HOME` is the sidecar; the
  boot order is the `bootSteps` table; a `home/` folder lowers to `files` contributions in
  `discoverHomeFiles`; today's audience refusal text is `agentAudienceMessage`.

- `files` slot and audience fields: `Contribution.Agent`, `Contribution.Agents`,
  `Contribution.Register`, `Contribution.Expects` in [`contributes.go`](../../internal/packdecl/contributes.go);
  `files` must name `into` or `agents`, never both (`validateContribution`); one slot per agent per
  pack and one addressed tree per agent per pack (`validateFilesDestinations`,
  `validateAddressedFiles`).
- Landing: `packload.SlotLanding` joins `<slot>/<pack>` for `files` only; `Registrations` and
  `ExpectsNotes` read it ([`registration.go`](../../internal/packload/registration.go)).
- Fatal unknown audience, as read at `a078c5999` (since replaced by FS-D6's skip,
  `packload.AgentAudienceSkips`): `packload.AgentAudienceProblems`
  ([`agentaudience.go`](../../internal/packload/agentaudience.go)), called from `stagePacks` and
  `yolo host apply`, not from `yolo check`; skipped under a narrowed build-jail selection
  ([`seal.go`](../../internal/cli/run/seal.go), which names the `matt` pack's `agents: ["pi"]`
  briefing as the launch that forced the skip); reported unmatched destination:
  `reportUnmatchedAudiences`. The vocabulary it reads is `AgentNames` over what the caller loaded;
  its header names `config.UseProfileCLINames` as the neighbouring reader that unions
  `packload.Embedded()` without selection gating.
- The standing rule this design amends: [P3](../reference/agent-briefings.md#ba-p3), the
  [two-severities table](../reference/agent-briefings.md#two-severities-an-unknown-name-is-fatal-an-unmatched-destination-is-reported)
  and ledger row [`OQ-BA3`](../reference/agent-briefings.md#oq-ba3) in `agent-briefings.md`.
- Jail mounts: `packFilesTargets` resolves through `ResolveDestinations`; `preparePackFiles` makes
  mountpoints in the skeleton or the workspace state dir; `PackDestConflicts` and
  `PackFilesShadowedSurfaces` are the existing `files` pre-flights, run at the launch and in
  `yolo check`'s Packs section ([`check/packs.go`](../../internal/cli/check/packs.go)).
- Host render: `RenderHostFiles` writes `into` contributions per file; a slot (`from` empty) is
  skipped there.
- macos-user: `InstallDarwinHomeLayout` runs as the first bootstrap step; `ensureLayoutSymlink`
  repoints yolo's links and never removes a real path; `occupiedLayoutError` prints the groups;
  `overlayLinks.route` refuses a link the layout did not lay with the text the Mac run quotes;
  `openOverlayParentIn` creates a missing parent beneath the home or the sidecar;
  `writeOverlayInstallRecord` records what was delivered.
- Boot continues after a failed generator: `genStepAbout` warns and records; the refusal record
  is `BootRefusal` in [`bootrefusal.go`](../../internal/entrypoint/bootrefusal.go).
- Selection-only reservation: `resolveSelectedPacks`
  ([`selectedpacks.go`](../../internal/config/selectedpacks.go)) and its header's account of
  [`OQ-BH14`](../reference/jail-home.md#oq-bh14).
- Agy's discovery layout: Google's [Agents command](https://antigravity.google/docs/cli/commands/agents)
  page, as quoted in [§5.1](#51-what-agy-reads-and-what-nobody-has-measured); not measured against a
  running `agy`.
- This jail: `/home/agent/.gemini` is root-owned and holds only `config/agents/design-research.md`;
  `agy` is a root-owned binary in `~/.local/bin`; no agy pack is selected.

## Appendix: the 2026-10-30 Mac run

The evidence this design rests on, from a native run on the maintainer's Mac (macOS 26.5, arm64) at
`a8a96bd66`, deployed as `yolo-jail 0.15.1+889.ga8a96bd665a2`. The report that carried it was retired
on 2026-11-23; `git log --follow` on `docs/lab-reports/2026-10-30-mac-sandbox-home-collisions-and-check-nudges.md`
recovers it.

- **Dangling layout links (finding 5, [§8](#8-dangling-layout-links-from-dead-workspaces)).** A launch
  from a fresh workspace under `/Users/Shared/yolo` stopped at `install_home_overlay` with
  *"nothing was delivered at /Users/_yolojail/.gemini: it is a symbolic link in the account home that
  is not one of this launch's layout links to a directory"*. The account home held three layout links
  whose targets were deleted `yolo-it-*` integration workspaces: `.gemini` (Oct 18), `.mptreeagent`
  (Oct 27) and `.oh-omp` (Oct 29). No test removed the link it laid. The launch blocked because
  `matt-agentwork` delivers `files` into `.gemini/config/agents` and no selected pack owned `.gemini`.
  `sudo rm` of the three links cleared it.
- **The foreign-parent shape (findings 1 to 4).** After that, the passing launch left a real
  `/Users/_yolojail/.gemini/config/agents/design-research.md`. A throwaway test selecting `agy`
  (whose pack declares `[[state]] at = ".gemini"`) was then refused by `darwin_home_layout` with
  *"1 path is real, where the workspace tier's symlink belongs"* and the next step
  `sudo rm -rf /Users/_yolojail`. The refused launch still wrote `antigravity-cli/settings.json`,
  `mcp_config.json`, `cache/onboarding.json` and the `antigravity-oauth-token` link into the real
  folder (none of it a credential). The maintainer's config does not select `agy`, so their launches
  were not refused.
- **Left behind** (removing it needs sudo): `/Users/_yolojail/.gemini`; `sudo rm -rf` of that one
  path clears it.
- **Two `yolo check` warnings that named fixes that did not apply** were fixed 2026-11-23 and are
  not part of this design: the aws-auth login nudge now honors the legacy
  `loopholes.aws-auth.settings.profile`, and an empty conventional local pack no longer blames
  `only`/`exclude` filters.
