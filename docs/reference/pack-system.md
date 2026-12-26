---
status: current
verified: 2026-09-24
verified_commit: f491d192
covers:
  - internal/packdecl/
  - internal/packload/
  - internal/packmigrate/
  - internal/packstage/
  - internal/packoverlay/
  - internal/packsrc/
  - internal/packname/
  - internal/configmigrate/identities.go
  - internal/entrypoint/packsurfaces.go
  - internal/entrypoint/packhooks.go
  - internal/entrypoint/launchercollision.go
  - internal/cli/run/packs.go
  - internal/cli/run/packtree.go
  - internal/cli/run/flock.go
  - internal/treesync/
  - internal/cli/run/packhostgrants.go
  - internal/cli/run/packloopholes.go
  - internal/cli/pack.go
  - internal/cli/applyhostbriefings.go
  - internal/entrypoint/hostbriefing.go
  - internal/entrypoint/hostoverlayprune.go
  - internal/cli/applyhostprune.go
  - internal/cli/applyhostoverlaykeys.go
  - internal/cli/applyhostskills.go
  - internal/cli/check/packs.go
  - internal/hostskills/compose.go
  - internal/entrypoint/hostrevert.go
  - internal/agentcfg/
  - internal/render/fieldset.go
  - internal/loopholedecl/settings.go
  - internal/loopholedecl/capabilities.go
  - packs/
tags: [packs, config, kinds, manifest, prism, trust, disclosure]
stage: CURRENT
---

# The pack system — how a jail gets everything in it

**Status:** audited 2026-12-03 against `d6e0b8df6` for the six remaining open questions
([`OQ-ST2`](#OQ-ST2)'s user-config sub-question, [`OQ-AL3`](#oq-al3), [`OQ-AL4`](#oq-al4),
[`OQ-DR1`](#oq-dr1), [`OQ-ACP4`](#oq-acp4), and [`OQ-PK3`](#oq-pk3)), which are settled as
designer decisions [`PK-D1`](#PK-D1)–[`PK-D6`](#PK-D6) (reversible by the owner): `PK-D1`,
`PK-D5`, and `PK-D6` require no code change; `PK-D3` is built; `PK-D2` and `PK-D4` are unbuilt
follow-ups. Previously verified as of 2026-09-24, in full against `7ad8358c` (2026-09-23); every
commit since that touches a path this doc covers was re-checked against `f491d192`. The
[fetch section](#fetch-refresh-lock) was rewritten on 2026-09-25 for the launch-time fetch
([`OQ-PF1`](#oq-pf1)), in the same change that builds it, so no commit has verified it yet. The
[concurrent-launch section](#concurrent-launches-of-one-workspace) was written on 2026-09-26 in
the change that fixes the staging race it describes, and rewritten the same day with
[`OQ-PK2`](#oq-pk2), in the change that builds one pack tree per launch; neither is verified by a
later commit. The [fork pin paragraph](#program-via-source) was rewritten on 2026-10-02 for a
launch that pins a fork itself ([FP-D18](forked-programs-as-packs.md#FP-D18)), in the
change that builds it. The [two provenance derivations](#two-provenance-derivations) warning and its
ruling were added on 2026-10-01 from the retired findings index, checked against `d4e435a3`, and
the reserved-children rules (the withheld shipped name, the recovery report) and the synced
skill trees rulings ([`OQ-ST2`](#oq-st2), [ST-P1](#st-p1), [ST-P3](#st-p3), [ST3](#st3),
[ST-N2](#st-n2), [ST-R](#st-r)) the same day, when the synced skill trees design graduated. Its
measured account of [Claude Code's sync root](#claude-sync-root), its remaining ledger rows and the
unruled half of [`OQ-ST2`](#OQ-ST2) moved in on 2026-10-16, when that design's stub was deleted. The [pi packages](#pi-packages) section and its
`PR-D` rulings moved in the same day from the pi-resources design, checked against `8e65f3444`. The
settled body of `pack-host-management-plan.md` (host `skills`/`briefing`/`files` delivery, `files`
in the jail, `brew-cask` hints, plugin wrapping, and [the Copilot bundle lesson](#n6-copilot-bundle-lesson))
graduated in on 2026-12-03, leaving a stub at
[`../plans/pack-host-management-plan.md`](../plans/pack-host-management-plan.md#open-questions) for
its one open question (`OQ-B`). The settled body of `pack-files-for-agent-state.md`
(`packs/agy`'s `agents` tree slot, `FS-D6` skip-by-default addressing, the foreign-parent
warning across `pack lint`/`check`/launch/`host apply`, `bootDarwin`'s stop-on-layout-failure
ruling, and `FS-D1`–`FS-D11`, verified against `79103c6d4`) graduated in on 2026-12-05. Grouped,
actionable skill name collision refusals (`SCM-D1`–`SCM-D3`, built in `a6d8e0797`, `02aa54e0c`,
and `ec2644713`) graduated in on 2026-12-12 from `docs/design/skill-collision-message.md` and its
companion plan. UNMEASURED:
no apply over a non-empty `synced/` bucket on a real host is recorded; the fence and the notice
are pinned by tests that drive a real apply over fixtures.
MEASURED in CI at `7ad8358c`
(run 35820702335): a pack's `briefing/` prose reaches a real container and its root `AGENTS.md`
does not (`TestPackDeliversSkillAndBriefing`). UNMEASURED: no launched jail has been observed
routing one pack's `briefing/` files to *different* agents. The container audience test routes a
file outside `briefing/`, and `yolo pack lint`'s [delivery listing](#briefing-lint-listing) is
where that routing is visible today. The [`config-list` section](#adding-entries-to-an-array-config-list)
was re-checked against `5a44129d` (2026-09-25) when its design folded in. MEASURED in CI at
`85401c4e` (run 36093253387, on rootless podman — `rootless: True` — in both `integration` jobs,
`ubuntu-latest` and `ubuntu-24.04-arm`): `TestConfigListSurvivesInJailEditsAndPackDrop` passed. It
runs three launches of one workspace: pi with a `file://` pack's list contribution, an in-jail `jq`
append standing in for `pi install`, then the contributing pack dropped. UNMEASURED: no real
`pi install` has been observed against a list path. The
[dropped-pack retirement section](#retiring-a-dropped-packs-host-output) and its four
*pack drop* rulings were folded in on 2026-09-26 and verified against `ba80c719`. UNMEASURED: no
real `yolo host apply` over a dropped pack is recorded; the behavior is pinned by unit tests that
drive the apply into throwaway homes (`applyhostprune_test.go`, `applyhostoverlaykeys_test.go`,
`provenanceretire_test.go`). The *open rulings* and *pack batch* rows of the
[appendix](#why-its-this-way), the [lint questions](#pack-lint-questions), the
[S4 warning](#skills-fanout-s4) and the [host-side dependency rule](#host-side-staging-then-jail-side-render)
were folded in on 2026-09-26 and verified against `ca86d945`. MEASURED for the *pack batch*
rows: each defect they record was found by running the host lifecycle (apply, re-apply, drop)
with a real binary in a temporary home, on 2026-08-04. The [`autonomy` section](#autonomy) and
the posture-list lines of the [`config-list` section](#adding-entries-to-an-array-config-list)
were written on 2026-09-27 in the change that builds posture lists, and no later commit has
verified them. MEASURED by unit tests that run the real verbs in temporary homes (`yolo host
apply --assert`, `yolo config render` and `ls` at both notches, the jail boot loop). MEASURED
in a launched jail on 2026-10-01: `TestAPostureListRendersOnlyItsOwnSideOfTheLine`
(`integration/configlist_test.go`) reads the autonomous posture's entry, and not the guarded
one's, in a booted jail's pi settings, and the reverse in `yolo config render --at host`.
UNMEASURED: no real host has run a posture list.
The compose-engine section's [`workspace` bullet](#config-surfaces-and-the-compose-engine)
was added on 2026-10-01, read against `d4e435a3`; it describes a slot nothing fills, so there is
nothing to observe running.
The [conventional directories](#no-manifest-at-all), [grouped `pack.toml` shape](#grouped-pack-toml),
[manifest migration](#pack-manifest-migration), [manifest principles](#manifest-principles-m1-m5),
and rulings [`OQ-M1`](#OQ-M1)–[`OQ-M4`](#OQ-M4) and [`MN-D1`](#MN-D1) graduated from
`docs/design/pack-manifests.md` on 2026-12-03, checked against `d6e0b8df6` (every shipped pack
under `packs/` is `pack.toml` and every shipped loophole manifest is `loophole.toml`; no
`pack.json` or loophole `manifest.jsonc` remains in `packs/`).

A **pack** is a directory of jail configuration — skills, briefing prose, composed config
files, environment variables, and optionally a tool to install — that yolo delivers into
every jail it launches. This is the whole of how a jail is populated: with no packs
configured a jail has nothing but the built-in shell and skills, and no coding agent.

**Agents are packs.** Core has no notion of "an agent": no agent registry, no `agents`
config key, no `YOLO_AGENTS`. The packs that install an agent CLI are packs like any
other, selected by bare name in the one `packs` list. Most of what yolo ships installs no
CLI at all — a loophole, a provider, a set of blocked-tool refusals, an in-jail service.

This is the reference for **authoring, debugging, or changing a pack**: what a pack
declares, how the declaration is validated, how packs are selected and fetched, and how
they are rendered into a jail.

A user TOML entry can also [select only skill registrations](toml-scoped-pack-imports/README.md)
from a pack. Its effective declaration replaces the original before closure, so programs,
needs, hooks, native plugins, briefing and host capabilities stay omitted. `subdir` alone
still imports a whole relocated pack. These candidate-name selectors are distinct from
legacy file filters, manifest sourced rows and workspace Git skill imports; the scoped
reference owns their carriers, recorded replay and pure inspection boundary.

| Component | Lives in |
| :--- | :--- |
| Manifest schema — the closed kind registry and every field | `internal/packdecl` (`Manifest`, `Contribution`, `Kind`, `footprints`) |
| Manifest loading, footprints, collisions, host grants | `internal/packload` (`Pack`, `FootprintOf`, `Collisions`, `Embedded`) |
| Staging a pack's tree into the mounted root | `internal/packstage` (`Spec`, the three content rules) |
| Fetch, the content-addressed store, the lockfile | `internal/packsrc` (`Store`, `LockEntry`) |
| Selection, pre-flights, disclosure at launch | `internal/cli/run` (`stagePacks`, `notePackHostAccess`, `startLoopholesDisclosed`) |
| Jail-side render — one loop, no switch on a tool name | `internal/entrypoint` (`ConfigurePackSurfaces`, `packhooks.go`) |
| Config surfaces, the layer fold, the four modes | `internal/agentcfg` (`manifest.Surface`, `Compose`, `ManifestWith`) |
| `config-overlay` fold and the `profile` gate | `internal/packoverlay` |
| `config-list` entries: the fold, per-entry capture, the `rmw` insert record | `internal/agentcfg` (`listcontrib.go`, `ListCaptureRefusal`), `internal/entrypoint` (`applyRMWLayers`) |
| `models` contributions: the add-then-only pass, the `models_only` mark, the check notes | `internal/packdecl` (`models.go`), `internal/packload` (`modellists.go`, called by `ComposeProviders`) |
| The managed floor — the compose pipeline's last step | `internal/agentcfg` (`enforceManaged`, `enforceManagedTOML`) |
| The Lua sandbox: `yolo.derive` / `yolo.env` | `internal/agentcfg/luahook` (`GopherLuaVM`, `DeriveCtx`) |
| Which contribution governs each prose and skills source | `internal/packload` (`GovernedSources`) |
| The local pack's legacy `AGENTS.md` move | `internal/entrypoint` (`MoveLegacyLocalPackBriefing`), run by `yolo host apply` |
| The packs yolo ships | `packs/` (each a directory; `packs/embed.go` is the embed) |
| CLI surface | `internal/cli/pack.go` (`packMain`) |

**Reads with:** [`pack-system-plan.md`](pack-system-plan.md) (the tree-grounded implementation
plan for `PK-D2`–`PK-D4`), [`providers.md`](providers.md) (the `provider` and `profile` kinds, the
`profile:` modifier, and everything a selection does — the authority for all of it),
[`../guides/loopholes.md`](../../userguide/guides/loopholes.md) (what a loophole is, and its settings
block), [`wire-bridge.md`](wire-bridge.md) (`needs`, and the `service`
kind), [`protocol-resolution.md`](protocol-resolution.md) (the `adapter` kind and `protocols`),
[`agent-briefings.md`](agent-briefings.md) (what a composed briefing contains around the pack
prose), [`trust-paths.md`](trust-paths.md) (the trust paths, and why
there is no approval gate), [`program-delivery/README.md`](program-delivery/README.md)
(the launcher, its PATH position, and evergreen updates).

For the `packs` config key, its precedence and its entry schema, run `yolo config-ref`. For
the manifest field by field, read `internal/packdecl` — the doc comments are the reference.

---

## Principles

Everything below follows from three rules. Read these first; the rest is their mechanism.
Sibling docs and code comments cite them by number.

1. **Every file on disk has exactly one writer.** A pack either OWNS a file outright, or it
   does not write that file — it contributes typed INPUTS to a neutral core-owned assembler
   that writes it. Two packs claiming one owned path is an error, caught before anything
   runs. Two packs feeding one assembled file is the feature. There is no third case.

2. **Core knows the DOMAIN, not the TOOL.** Core names domain nouns from a closed,
   tool-independent set — `program`, `skills`, `briefing`, `config`, `state`, and so on. It
   never names `claude` or `copilot`. A pack maps its tool onto those nouns. The boot path
   renders every pack in one loop with no switch on any tool name; the *selection of which
   packs stage* is the only filter.

3. **The manifest is static data.** Every claim a pack makes is readable without executing
   anything — that is what keeps linting, disclosure, and content hashing honest. Lua has
   exactly one job in a pack (the [derive slot](#the-derive-slot)): it computes config
   *values*, and never declares *effects*.

Principle 2 has a boundary, and it is worth knowing where: the **assembly** layer achieved
it, and the **imperative** layer did not, because only one tool ever needed a side effect.
Those side effects are the [`hook`](#hook) kind, and its set is closed — a pack requests a
named behavior core implements, and cannot ship the behavior itself. New behavior means a
new named hook in core.

## Invariants

- **Reading a manifest is inert; SELECTING one is not.** Every claim is static data —
  readable, diffable, and printable without running any of it, which is what makes
  `yolo pack footprint`, `pack lint` and the startup disclosure banner possible at all. What
  that does **not** extend to is honoring the claim: `program` installs a tool in the jail,
  and `loophole` starts a process **on your machine**. The cost of *looking* is zero and the
  cost of *choosing* is exactly what the claim says it is — which is why a claim must name
  its target precisely (the raw argv, the exact path) rather than summarize, and why
  **selection, not a prompt, is where the decision lives**.

- **The credential boundary is drawn at SELECTION, and no pack reads the host
  UNDISCLOSED.** Origin does not decide host access: a fetched pack's claims are honored
  exactly like an embedded pack's. What holds the line is that naming a pack in `packs`
  requires writing the user config as the host user — user scope only, inexpressible at
  workspace scope by construction, so **an agent cannot add a pack** — plus the startup
  banner, which says what each loaded pack actually reaches this launch. See
  [the credential boundary](#the-credential-boundary-disclosure-not-consent).

- **The claim enumeration must be TOTAL.** A crossing with no claim is a crossing that
  appears in **no report at all**, because the footprint and the launch banner are the only
  reports there are. Every declaration that crosses the boundary emits its own
  separately-disclosed claim.

- **Packs stay user scope.** A workspace config naming one is a hard error.

- **The source set for `derive` stays closed and core-owned.** A pack *projects* from
  core's tables into its tool's dialect; it never invents a source.

- **`derive` is deterministic** — required of every script, and not fully enforced by the
  sandbox; see [the derive slot](#derive-determinism).

- **The MOUNT is the filter.** The entrypoint renders every pack it finds under the mounted
  pack root, so each launch stages only the selected packs, into a tree of its own, and a pack
  dropped from config is simply absent from the next launch's tree.

- **A pack tree is never written once it is staged** ([`OQ-PK2`](#oq-pk2), built). Each launch
  stages a NEW tree; a running jail keeps the one it booted with until it stops, and an attach
  reads that tree and writes nothing into it. A running jail's bind mount captured its tree's
  inode, and nothing replaces or edits it. The skills staging a podman jail binds is still
  refreshed on attach, by SYNC ([`internal/treesync`](../../internal/treesync/treesync.go)), so an
  unchanged file or directory keeps its inode. The generated-script dirs document the same rule
  independently.

- **Two launches of one workspace never write the shared staging at once.** Pack staging needs
  no lock, since the tree is per launch. The per-workspace launch lock covers what the launches
  still share: the attach-or-create decision, the skills and briefing staging, and on macos-user
  the content trees its sandbox copies
  ([concurrent launches](#concurrent-launches-of-one-workspace)).

> [!WARNING]
> **Name reservation covers only the SELECTED packs** — the maintainer's
> [`OQ-BH14`](jail-home.md#oq-bh14) ruling, which reversed what this
> warning used to say: an unselected pack is treated as if it does not exist. A
> `writable_home_dirs` entry may not claim a selected pack's writable or shared dir, and the
> refusal names the pack; a `host_files` destination under a selected pack's writable or
> shared dir needs no staging, and under any other pack's dir it is an ordinary path. A *configured*
> pack's dirs are reserved too, which the old shipped-set lists never did. The accepted
> cost: one user-scope entry can pass in one workspace and be refused in another. Two lists
> still span every pack yolo SHIPS: the machine store's shared dirs, which
> `EnsureGlobalStorage` creates before the config is loaded, and `host_files`' surface-path
> reservation, which the ruling did not reach
> ([`jail-home.md`](jail-home.md#reserving-a-name-is-not-creating-a-directory); open as
> [`OQ-BH15`](jail-home.md#oq-bh15)).

> [!WARNING]
> **`packload.Embedded()` leases one immutable tree per build, shared by every process of
> that build.** The returned `Pack.Root` values are handles into a tree on disk, and nothing
> can know when the last read happens, so no process may delete a tree another might be
> reading. The tree is named by a content hash of the embedded FS (never a version stamp:
> two unstamped dev builds with different packs must not share one) and lives at
> `~/.local/share/yolo-jail/embedded-packs/<hash>`. The first reader writes it under a
> `.tmp-` name and renames it into place, so a reader sees either no tree or a whole one;
> later readers verify it byte for byte and hold a shared `flock` on its `.lease` for as
> long as they hold the packs. Nothing is materialized until the first real caller: package
> init writes nothing. When that location is unusable, the process falls back to its own
> tree in `$TMPDIR/yolo-embedded-lease-*`, which `ReleaseEmbedded` deletes. Do not make a
> second process-lifetime copy: three call sites did, and each leaked a never-removed
> directory on every invocation of every command. A caller that wants its own lifetime
> calls `MaterializeEmbedded` and deletes the destination itself.
> [`embeddedcache.go`](../../internal/packload/embeddedcache.go) is the authority.

---

## What a pack is, on disk

A pack is a directory. Nothing in it is mandatory.

```
my-pack/
├── home/          # optional — laid into $HOME file by file; merges with other packs' files
├── overlays/      # optional — <surface>[@<profile>].<ext>, in the agent's own format
├── briefing/      # optional — every *.md directly inside is prose for every agent
│   └── house-rules.md
├── skills/        # optional — one dir per skill, each with a SKILL.md
│   └── rust-review/
│       └── SKILL.md
├── patches/       # optional — patch series for a source fork or patched extension
├── derive.lua     # optional — Lua producers for config dynamic layers
├── README.md      # optional — its first line is the description when pack.toml omits one
└── pack.toml      # optional — only what the folders above cannot say (legacy pack.json still read; `yolo pack migrate` converts it)
```

The zero-ceremony pack — a `briefing/` directory plus a `skills/` tree, or `home/` and `overlays/`
alone, with no manifest — is a complete, useful pack: house rules, skills, home files, and agent
settings applied in every jail. `yolo pack init` scaffolds the basic shape.

<a id="no-manifest-at-all"></a>

### No manifest at all: conventional directories

Approved as convention C6 ([`config/user-config.md`](config/user-config.md#lines-you-never-write),
[OQ-RC19](config/rulings.md#OQ-RC19)): a pack's folders say what it is, and `pack.toml` is only
for what a folder cannot say — a program to install, a source to fetch and patch, a build, a
provider or model declaration, or a loophole.

- **`home/`** (`internal/packload/conventions.go`): every regular file under `home/` is laid into
  `$HOME` file by file, lowering to per-file `files` contributions. Unlike a directory-level
  `files` entry (which mounts read-only over its whole destination and collides if two packs claim
  the same folder), `home/` merges file by file with other packs' files. Symlinks escaping the
  pack root and non-regular entries are refused during discovery.
- **`overlays/`** (`internal/packload/conventions.go`): direct regular files named
  `<surface>[@<profile>].<ext>` (for example `pi-settings.jsonc` or
  `claude-settings@bedrock.jsonc`), written in the agent's own format rather than wrapped in a
  manifest object. An optional `@<profile>` suffix profile-gates the overlay. Subdirectories and
  symlinks under `overlays/` are refused.
- **`README.md`**: when the pack has no manifest (or its manifest omits `description`), the first
  line of `README.md` supplies the pack's description (`internal/packload/conventions.go`).
- **`briefing/`**, **`skills/`**, and **`patches/`**: conventional prose, skills, and patch
  trees. For pi specifically, a pack can also deliver an extension/theme/prompt tree in one line
  as a [pi package](#pi-packages) ([`OQ-PR1`](#oq-pr1)).

<a id="briefing-directory"></a>**`briefing/` is the conventional prose source**
(`packdecl.DefaultBriefingDir`), and it is a directory of files rather than one file
([`OQ-PB1`](#oq-pb1)):

- Every regular `*.md` **directly** inside it is read. A subdirectory is not read, nor is a file
  with another extension; `yolo pack lint` names each one it skips. A symlinked prose file is
  followed.
- Names match case-sensitively, so `Briefing/` is not the convention — on a case-insensitive
  filesystem too (default APFS, which `macos-user` and a Mac's `yolo host apply` read packs
  from): the directory is read only when the pack root holds an entry spelled exactly `briefing`,
  never by opening the path.
- A pack's delivered prose is ordered **byte-wise by pack-relative path** and stays contiguous.
  That order covers every file the pack delivers, a declared `from` outside `briefing/` included,
  so `briefing/x.md` precedes `files/pi-rules.md`. Packs keep their config order, so one pack's
  filenames never reorder another pack's prose, and a rename inside one pack reorders only that
  pack's section.
- An empty or whitespace-only file contributes nothing, silently. So does an absent `briefing/`.

**A root `AGENTS.md`, `CLAUDE.md` or `GEMINI.md` is never read as pack prose**, with or without a
manifest, at any notch ([P1 (briefing defaults)](#briefing-p1)). Agent tools read
those names as a *repository's own* instructions, and a pack is often a repository, so shipping
one gave that file two readers: agents working in the pack's repository, and every agent in every
jail selecting the pack. The repository keeps it. A root `AGENTS.md` used to be the conventional
source, and a pack whose `AGENTS.md` was meant to ship delivers nothing from it until the file
moves under `briefing/`. That is a hard cut, with no notice at launch or at `yolo host apply`
([`OQ-PB3`](#oq-pb3)). One text for both readers is
written once under `briefing/` and pointed at from the in-repository file (`CLAUDE.md` can say
`@briefing/house-rules.md`).

**Those three basenames are refused as a SOURCE at any depth**
([`OQ-PB2`](#oq-pb2)), both ways, with a message
spelling the `git mv`:

- a `briefing` `from` naming one (`packdecl.RepositoryInstructionFile`, in the validator, so the
  tolerant in-jail decode refuses it too);
- a file with one of those names inside `briefing/` — a fatal `packload.LoadDir` problem, so it
  refuses every launch, `yolo pack lint` and `yolo check`.

The two refusals share one message (`packdecl.ReservedBriefingSourceProblem`), so the manifest
spelling and the file spelling teach the same move. The explicit-`from` refusal is on `briefing`
alone; a `skills` or `files` `from` is not checked against the basenames.

> [!NOTE]
> **`yolo check` and the launch agree about a pack that does not load.** Every
> `packload.LoadDir` problem is fatal at launch, and `check`'s Packs section fails on each one
> with LoadDir's own message (`internal/cli/check/packs.go`, over the tree `config.ResolvePack`
> staged). It used to keep a pack only when LoadDir returned no problems and drop one that
> had problems without printing them, so a pack carrying `briefing/AGENTS.md` passed
> `yolo check` and was then refused at launch
> (`TestSectionPacksFailsOnALoadProblemTheLaunchRefuses`). The gap was closed in `check`,
> where it was; do not answer a check/launch disagreement with a second refusal site.

> [!WARNING]
> **A pack `check` loaded outlives the tree `check` staged it into, and a later section that
> reads a file from its root reads a deleted path.** The Packs section stages every entry under
> one `os.MkdirTemp("", "yolo-check-pack-")` and removes it with a `defer` when that section
> returns (`internal/cli/check/packs.go`), but the loaded `*packload.Pack` values it keeps on
> `o.selectedPacks` carry a `Root` inside that tree, and later sections read them. **Measured
> 2026-10-19** on a host whose user config selects a patched fork: the Packs section prints
> `[PASS] pi-fork: 143 file(s) stage`, and the host-floor section then prints
> `pi — no floor entry: … whose series cannot be read: patch series patches: the pack's root
> cannot be opened (open /var/folders/…/T/yolo-check-pack-<n>/pi-fork: no such file or
> directory)`. **The warning is false:** `yolo pack status pi-fork/pi` reads that fork's series
> and recipe from the real pack root in the same breath. It is worse than noise, because its
> next step tells the reader `yolo host` will refuse to launch until the floor holds the
> program, which this says nothing about. Anything surviving the Packs section must either hold
> the bytes it needs or re-resolve the pack; a section may not assume the staged root still
> exists.

The rule is about sources only. A destination path ending in `AGENTS.md`, which several shipped
agent packs declare, and `after: "host:AGENTS.md"` are not sources, and neither is checked.

<a id="one-governance-reader"></a><a id="briefing-r5"></a>

> [!WARNING]
> **A pack's conventional sources have ONE reader, `packload.GovernedSources`**
> (R5 (briefing defaults), [ruled](#briefing-r5-row)). The jail briefing composer, the jail skills reader,
> the host notch's borrower, `yolo host apply` and `yolo pack lint` all derive from it
> ([`governance.go`](../../internal/packload/governance.go)). Each notch used to keep its own
> "does this pack declare anything of this kind?" gate. The three agreed, which is how one trap
> reached every notch: declaring one narrow delivery switched off the pack's whole implicit
> broadcast. A fourth reader that re-lists the convention will drift the same way.

> [!WARNING]
> **Governance reads the pack's ORIGINAL declaration, never a `ResolveDestinations` clone.** The
> clone appends a synthesized `{into, from}` copy of each borrowed destination, so reading it
> gives every explicit `from` two governors and turns the implicit borrower into an
> omitted-`from` content line — and the implicit broadcast vanishes at the host notch only.
> `Pack.origDecl` is the pointer the clone keeps for exactly this.

Content rules are enforced at staging by `internal/packstage`, and a violation is **fatal,
not skipped** — a pack that half-stages is worse than one that fails loudly:

| Rule | Enforcement |
| :--- | :--- |
| A symlink whose target escapes the pack root is refused | staging error |
| Staging clears a destination dir's *contents*, never the dir itself | avoids clobbering a mountpoint |

Skills staging deliberately *does* dereference symlinks, because its source is the user's
own home — a different source, so a different rule. The one skills source that is **not** yours
is the workspace, which a `git clone` populates and the agent can edit, so its layer has its own
reader: links are followed only while they stay inside the workspace, and one that leaves it is
skipped and named, never read ([the workspace layer](agent-briefings.md#the-workspace-layer)).

A pack **ships its tools**: a file carrying the exec bit stages executable, so a skill can
deliver the script it tells an agent to run. That holds for every route a pack arrives by,
embedded packs included ([the exec bit](#the-exec-bit)). A compiled program an embedded pack's
loophole runs is still declared as a download, because it needs a build per platform
([a program the loophole downloads](loophole-system.md#a-program-the-loophole-downloads)).

> [!WARNING]
> **Do not re-add an `allow_exec` gate on the exec bit.** It read as a trust boundary and
> was not one — `bash file.sh` never needed the bit — so it stopped nothing an adversary
> would do while failing on the honest case it kept meeting. Two narrower things replaced
> it, one enforcing and one informing: a destination on the **jail's PATH** is refused in
> the manifest (`packdecl.appendJailPathProblems` — the dir itself, a parent of it, or
> anything inside it), so a pack reaches PATH by declaring [`program`](#program) and nothing
> else; and the executables a pack ships are counted as a **claim** in its footprint, since
> a mode bit is a property of the tree with no manifest line a reader could find it on.

`yolo pack lint` runs the real staging executor against a directory and reports what it
would stage and what it would drop, so these rules are checkable before a pack is
configured.

<a id="pack-lint-questions"></a>Its two whole-pack checks ask two questions, and never as one
([§7 (pack batch)](#batch-7)). Each is a failure, not a warning: lint prints it as a ✗ line and
exits 1.

- **Does the pack do anything?** A pack that declares zero contributions *and* ships nothing read
  by convention fails lint. Both halves are required, because a pack with no manifest does
  real work through its `skills/` tree and its `briefing/` prose.
- **Does it stage content nothing reads?** This fires only when not one staged content file is
  claimed, by a contribution or by a conventionally-read location, so one stray file beside
  working content draws no line.

A declared `from` that stages nothing is a more specific complaint, and it replaces both. A pack
that merely leaves out a part it could ship never fails either check.

## The manifest

`pack.toml` (or the legacy `pack.json` / `pack.jsonc`, still read for the transition window)
carries per-pack metadata plus typed contributions grouped by kind (`[[program]]`, `[[overlay]]`,
`[providers.<id>]`, etc.); legacy manifests carry one flat `contributes` list of `{kind, …}`
objects, and `yolo pack migrate <path>` converts them.
Every field is optional; a pack with no manifest behaves as an empty manifest. The authoring decode
is strict (`DisallowUnknownFields`) and reports *every* problem, not the first, so a typo in
one contribution does not mask a second; a launch skips what this build cannot read instead
([below](#unknown-kinds-across-the-version-boundary)).

| Top-level key | What it is |
| :--- | :--- |
| `name` | informational — **not** the pack's effective name (below) |
| `description` | prose for `yolo pack ls` (defaults to the first line of `README.md` when omitted) |
| `[[<kind>]]` / `[providers.<id>]` | grouped TOML contributions (`contributes` in legacy `pack.json`), in declaration order |
| `skills_tier` | `namespaced` delivers a wrapped plugin whole; at the default its skills arrive alone and its hooks and MCP servers are refused by name. It never changes a name ([pack names](#delivered-names), [PN-D9](#PN-D9), [PN-D14](#PN-D14)) |
| `supersedes` | the pack's claim that a [capability](#capabilities-and-supersession)'s job no longer needs doing |
| `needs` | [conditional pack dependency](#needs--conditional-pack-dependency): another pack joins the launch when a condition holds |

The last three are **top-level rather than contribution kinds**, and the argument is the
same each time: a kind is something the pack DELIVERS at a target, with a `Combine` rule
saying how two claims on that target resolve. None of these delivers anything or owns a
target — they are per-pack facts about how the pack relates to its environment. A
contribution that contributes nothing is a category error, and `supersedes` is pinned
rejected as a kind by `TestSupersedesIsNotAContributionKind`.

> [!IMPORTANT]
> **`name` is informational — it is not the pack's effective name.** That comes from the
> `packs` entry that selected the pack (its explicit `name`, else the last segment of its
> source address), or for a pack yolo ships, its directory under `packs/`. The effective
> name is both what the staging directory derives from and the handle `yolo pack ls` prints
> and `yolo pack explain` takes — fixed from the config line alone, before any manifest
> is read and before a git source is fetched, so the manifest cannot supply it. The
> **staging directory** is `PackEntry.Slug`'s escaping of that name, and it — not the name —
> is what a `reads-host` grant with no `into` is mounted under, because it is the only
> string the jail can name a pack by (`Pack.StagedSlug`). A shipped pack's `name` is pinned
> equal to its directory so the two cannot drift
> (`packload.TestEmbeddedPackManifestNamesMatchTheirDirs`).

```toml
description = "Example pack with a program, an overlay, and a provider."

[[program]]
bin = "fd"
install = { apt = "fd-find", dnf = "fd-find" }   # only these managers have a declared package mapping

[[overlay]]
surface = "claude/settings"
set.fileSuggestion = { type = "command", command = "~/.claude/bin/file-suggestion.sh" }
```

Each contribution has a `kind` drawn from a closed set core owns (the `[[<kind>]]` table name in
grouped `pack.toml`, or the `"kind"` field in legacy `pack.json`), plus the fields that kind uses.
The struct is a flat superset — a contribution carries only the fields its kind reads, and a field
belonging to another kind is **refused by name** rather than ignored, because a field that is
silently never read is a declaration that does nothing with nothing to say why.

**Every path is relative and points into `$HOME` or the pack.** Absolute paths, `..`
segments, and `:` are rejected as a security property, not a style rule: a pack —
especially a fetched one — naming `/etc/shadow` or `../../` must never validate. This check
runs on every path-bearing field of every kind.

<a id="grouped-pack-toml"></a>

### Grouped `pack.toml`, defaults, and additive semantics

Ruled on 2026-10-25 ([OQ-RC2](config/rulings.md#OQ-RC2), [OQ-RC19](config/rulings.md#OQ-RC19))
and built by 2026-10-30 (`internal/packdecl/toml.go`, `tomlencode.go`, `internal/packload/modelrows.go`):

- **Grouped by kind, in declaration order.** Each contribution is written under `[[<kind>]]`
  (`[[program]]`, `[[overlay]]`, `[[files]]`, `[[autonomy]]`, etc.), and providers are keyed by
  id under `[providers.<id>]` ([RC-D69](config/rulings.md#RC-D69); legacy `[[provider]] name =`
  and `[[profile]]` are still read for the transition window). Declaration order is preserved from
  document position so later-wins folds stay deterministic.
- **Contributions state only what they change; `replace = true` opts into replacing.** In grouped
  TOML, lists (such as launch flags) append and objects merge by default; writing `replace = true`
  replaces the earlier list or value instead.
- **Unwritten defaults and `false` / `unset`** ([OQ-RC19](config/rulings.md#OQ-RC19),
  [RC-D25](config/rulings.md#RC-D25)):
  - `install` on `[[program]]`: omitted means no host package-manager hint;
    `install = "ripgrep"` sets one package name for every manager; a table names supported managers
    explicitly, with an optional `default` for the rest. Unlisted managers have no hint unless
    `default` is declared. Binary names alone are not evidence of a package mapping. `install = false`, `install = { default = false, … }`,
    or `install.<manager> = false` declares no install hint for that manager. Shipped packs keep
    the per-manager form so every hint cites its source (`installhintsources_test.go`).
  - `codec` defaults from the surface path's extension; `scope` defaults to `"workspace"`; `run`
    defaults to `bin` on pack-tree programs.
  - `options.<name> = false` declares a provider option with no default (legacy JSON's `null`;
    `""` remains a real default).
  - `unset = ["/tui/notice"]` on a config surface row lists keys its `managed` patch deletes, as
    RFC 6901 JSON Pointers.
- **A model declared once, for every agent** ([OQ-RC19](config/rulings.md#OQ-RC19),
  [RC-D29](config/rulings.md#RC-D29)):
  `[providers.<id>.every_model]` carries provider-wide defaults (`api`, `thinking`, `accepts`,
  `max_tokens`, etc.) and `[providers.<id>.models."<id>"]` declares each model row once. A twin
  row (`twin_of = "<base>"`, optionally with `compact_at`) inherits every fact of the named base
  row and sends the base's wire id, with `compact_at` setting the compaction window over
  `context`. `packload.ComposeProviders` (`internal/packload/modelrows.go`, `readablemodels.go`)
  lowers readable rows and `every_model` into the alias map and flat facts every derive reads
  (layered catalog → `every_model` → row).
- **Filtered `[[files]]` list form:** when a folder should not mirror `$HOME` under `home/`,
  `[[files]]` accepts `only = [...]` so one entry selects specific files from a source directory.

<a id="pack-manifest-migration"></a>

### Migrating legacy manifests (`yolo pack migrate`)

Ruled on 2026-10-25 ([OQ-RC5](config/rulings.md#OQ-RC5)): manifests move in the same transition
window as configs, with `yolo pack migrate <path>` running beside `yolo config migrate`
(`internal/packmigrate/`, `internal/cli/packmigrate.go`).

- `yolo pack migrate <path>` rewrites a legacy `pack.json` / `pack.jsonc` to grouped `pack.toml`
  (and rewrites legacy `[[provider]]` / `[[profile]]` spellings in an existing `pack.toml` in
  place per [RC-D69](config/rulings.md#RC-D69)), preserves comments, moves plain-copy `files`
  entries into `home/` or a pi package folder, and uses `git mv` inside a git checkout so history
  follows.
- Every shipped pack under `packs/` is `pack.toml` and every shipped loophole manifest is
  `loophole.toml` ([RC-D28](config/rulings.md#RC-D28)).
- Legacy `pack.json` / `pack.jsonc` and loophole `manifest.jsonc` remain readable during the
  transition window, with `yolo check` advising `yolo pack migrate <path>`
  (`internal/cli/check/packmigrateadvice.go`). Once the old reader retires, a local legacy pack is
  refused naming `yolo pack migrate` and a fetched one naming the author's migration and the fork
  ([OQ-RC8](config/rulings.md#OQ-RC8)).

<a id="manifest-principles-m1-m5"></a>

### Manifest principles (M1–M5 and authoring rules)

Authoring principles for `pack.toml` and pack directories:

1. **A folder is the declaration.** A manifest names only what a folder cannot.
2. **Big content lives in its own file, in its owner's format.** An overlay body is pi's or
   claude's settings, not yolo's.
3. **A contribution states only what it changes.** Lists add and objects merge; `replace = true`
   says otherwise.
4. **A model is declared once, in yolo's shape, for every agent.**
5. **The obvious is not written.** No install hint when the package is the bin name; `codec` from
   the extension; `scope = "workspace"` and `run = bin` as defaults. Shipped packs keep the
   per-manager form, which keeps the test that every shipped hint cites its source.
6. **A pack is named by where it comes from**, never by its manifest
   ([`config/user-config.md`](config/user-config.md#packs-and-naming-a-pack-that-is-not-shipped)).

Manifest-language principles **M1–M5** (from the 2026-09-20 manifest-language analysis, kept intact
under the 2026-10-25 TOML ruling):

- **M1. A declaration is inert data, never an effect.** The origin gate rests on it
  ([`trust-paths.md`](trust-paths.md)): a pack that could run at boot would make
  shipping content and executing code one grant.
- **M2. The claim enumeration is total.** Compression removes repetition, never a distinct fact:
  deriving a value a pack already states removes redundancy; dropping a `mount` because a pack
  "conventionally" mounts something removes a claim and is forbidden in every syntax.
- **M3. No bespoke language.** yolo does not invent a config language or maintain its parser.
- **M4. Readable by someone who did not write it.** The audience for a pack file is a maintainer
  and an agent, not the author alone.
- **M5. Any computation is pure, sandboxed, and its RESULT is what is validated.** If a manifest
  may ever compute, the value it produces is schema-checked and footprinted exactly as if it had
  been written literally, so M2 survives by construction. This is the condition on which
  [`OQ-M3`](#OQ-M3) reopens.

**Agent identity is declared once, never derived.** A pack provides zero or one agents and names
the one it provides, once per pack ([`OQ-D5`](#OQ-D5),
restating [`OQ-BA2`](agent-briefings.md#oq-ba2)). Neither the pack's `name` nor its `program.bin`
can be the source: `packs/omp` is named `omp` with bin `oh-omp`, and `oh-omp` is the agent its
briefings and skills declare.

### Unknown kinds across the version boundary

An unknown `kind` is a loud load error **at authoring** — `yolo pack lint`, `yolo pack
footprint` and the packs yolo ships — and a skipped-and-reported contribution everywhere a pack is
read for use. The in-jail load runs `packload.TolerateSkew()`, so a manifest using a kind a
pre-`just load` entrypoint does not know still boots the jail, warning by name. The host's launches
and verbs read through the one resolver's `packload.LoadDirForUse`, which skips the same
contributions, an unknown `via` or field included, and names each in one line, so a pack written for
a newer yolo no longer fails every launch on an older host
([PF-D68](patched-forks.md#PF-D68)). A contribution whose kind only restricts
(`blocked-tool`, `intercept`, `autonomy`) is kept without the unknown field instead
([PF-D69](patched-forks.md#PF-D69)), and `yolo host apply --assert` writes nothing while a
contribution is skipped ([PF-D70](patched-forks.md#PF-D70)). `yolo features` lists the
kinds, `via`s and named capabilities a build reads ([PF-D71](patched-forks.md#PF-D71)).

> [!WARNING]
> **Tolerance is for a kind, not for a CONSTRAINT.** A settings declaration is refused on
> the tolerant decoder too, and that inversion is deliberate: an unknown key that a newer
> build would read as a *restriction* must not be dropped, or core validates a value against
> half a rule. `TestUnknownSettingDeclarationKeyIsRefusedByBOTHDecoders` pins it.

### Retired kinds

A kind can also **leave** the set, and it is then neither known nor unknown but **retired**:
refused at authoring with its *replacement named*, skipped across the version boundary like
any other kind this build cannot render. `packdecl`'s `retiredKinds` is the registry, and it
is the same pattern the repo uses for a removed top-level config key (`journal`,
`host_processes`) and a removed contribution field (`tier`, `requires_provider`).

The generic *"unknown kind (expected one of …)"* would be the wrong answer: it reads
identically whether the kind never existed or was deliberately taken away, and it tells an
author nothing about what to write instead. The skip note differs too — it must not repeat
the version-skew promise that *"a build that knows the kind will render it"*, because no
build will.

| Retired kind | Replacement |
| :--- | :--- |
| `launch` | the `autonomy` kind's `autonomous`/`guarded` postures, whose nested `launch` block is a **different thing** and is where launch flags are declared. A flag declared as a top-level `launch` contribution was one **no notch could withhold** — exactly what the confinement policy exists to prevent. The kind's other half, a flag-ALIAS map, is gone with no replacement: a table of other spellings of one switch restates the tool's own flag parser in a place that cannot notice it drift. |

## The kinds and how two claims combine

The kind set is closed and core-owned. **`packdecl`'s `footprints` map is the authority for
the whole set** — the map key is what `KnownKinds()` derives from, so there is deliberately
no second list to drift, and each entry carries that kind's combine rule, its one-line
claim description, and whether it can produce a review-worthy claim. `KnownKinds()` returns
the set sorted alphabetically; the map is in declaration order.

What a kind's **combine rule** says is how two claims on the *same target* resolve. This is
the semantic axis, and it is short:

| Combine | Meaning | Kinds that use it |
| :--- | :--- | :--- |
| **Exclusive** | one owner per target; a second claim is an error | `program` with a recipe (by bin) · `files` (by path) · `config` (by surface identity) · `autonomy` · `loophole` (by loophole name) · `service` (by service name) · `provider` (by provider name) · `mcp` (by server name) · `adapter` (by `from → to` pair) · `blocked-tool` (by bin) · `intercept` (by bin) · `profile` (by pack + name) |
| **Shared** | many independent claimants are the ordinary case | `program` with no recipe ([a need](#program-needs)) · `reads-host` · `mount` · `instructions` |
| **Merge** | many inputs into one target is the feature | `skills` · `env` (a key claimed twice collides) |
| **Concat** | ordered concatenation | `briefing` |
| **Overlay** | ordered after the target's owner; refused when two packs write one leaf key, or a key and one of its descendants, outside the exceptions ([below](#when-two-packs-want-one-config-file)) | `config-overlay` (per-key provenance; a shared leaf key is refused, disjoint keys compose) · [`config-list`](#adding-entries-to-an-array-config-list) (entries appended, first occurrence wins) · `models` (a provider's model list: every `add` appended, then every `only` intersected, the user's own `providers.<name>.models` last; [providers.md](providers.md#model-lists-shaped-by-packs)) |
| **Scoped** | the same subtree at two scopes is an error | `state` |
| **PerHook** | per hook name | `hook` |

Exclusivity is **per target, not per pack**: one pack shipping three loopholes, two
programs or two providers is ordinary; two packs claiming one name is the collision. The
reasoning is the same everywhere — the name is the whole identity. A shadowed loophole name
is a daemon nobody audited running under a name the user trusts, and everything downstream
keys on the name: the state dir, the endpoint, the `enabled` toggle, the disclosed claim.

The **footprint** is this table applied to a concrete set of packs: the union of every
claim, plus the collisions where an Exclusive or Scoped target is claimed twice. `yolo pack
footprint` prints it and `yolo check` folds it in. Some claims are flagged `⚠ review`
because they widen the trust surface — machine-scope state (it leaks across workspaces), a
`reads-host` grant, a `mount` of a host directory, an installer URL, a briefing that
prepends a host file. The review flag is an invitation to look, not a refusal. A second,
strictly narrower flag marks a claim whose crossing is **execution on the user's machine**,
so a reader scanning a footprint does not have to notice that one of a dozen
identically-flagged lines happens to say RUNS.

### Collisions the generic loop cannot see

The generic loop keys collisions by `(kind, target)`. Four things need their own pass
because they do not fit that shape, and all four live in `internal/packload/footprint.go`:

- **`AgentNameCollisions`** — the AGENT NAME is exclusive **across kinds**, and it is the
  only namespace that is. A pack claims one by installing its launcher (`program`) or by
  declaring where that agent reads (`briefing`/`skills` `agent`). Two packs claiming one
  name is fatal at launch, at `yolo host apply` and at `yolo check` — and two of the three
  claiming kinds merge by design, so the generic loop cannot express it. A `program` with
  no recipe is deliberately **not** a claim on the name: it is Shared for a reason, and a
  content pack needing `claude` beside the pack that provides it is an ordinary dependency.
- **`ProgramProviderCollisions`** — two selected packs carrying a recipe for one `program`
  bin ([PS-D18](provisioner-sets.md#PS-D18)). Fatal at launch, at `yolo host
  apply` and at `yolo check`, naming every provider and saying to drop all but one from
  `packs`. A clash made only of `program` claims is reported here and not again as an
  agent-name collision.
- **`ConfigSurfaceCollisions`** — see [config surfaces](#config-surfaces-and-the-compose-engine);
  a pack can commit this against *itself*, which the generic loop skips.
- **`LoopholeNameCollisions`** — the claims come from a file outside `pack.json`.
- **`pluginNameCollisions`** — same, for a wrapped plugin.

### The per-kind rules worth knowing

`internal/packdecl` is the field-by-field reference. What follows is the subset where the
rule is not derivable from the field name — and the traps.

#### `program`

One kind with two shapes, told apart by whether the entry carries a **recipe**: a `via` and
the fields that value needs ([OQ-PS11](provisioner-sets.md#OQ-PS11) and
[OQ-PS5](provisioner-sets.md#OQ-PS5), ruled 2026-10-23). With a recipe, yolo
installs the program, as the rest of this section describes. With none, the entry is a
[need](#program-needs).

A `program` with a recipe installs a tool and puts it on PATH via a launcher that installs on first invocation — and
thereafter mediates **every** invocation, which is what keeps an agent dependency current.
The launcher goes in `~/.yolo/bin/launch/<bin>`, which is **second** on PATH: immediately
after the blocked-tool shims (which stay first, because interception must outrank
installation) and **ahead of every install prefix**, and so ahead of `/bin`.
`entrypoint.BootPath` is the authority for that order. The `.bashrc` export is a second,
independently-written copy, compared to `BootPath` entry by entry by
`TestBashrcPathMatchesBootPathOrder`. `macosuser.SandboxPath` takes its head from
`entrypoint.HomePathDirs`, the function `BootPath` is built from.

> [!WARNING]
> **This position is load-bearing and the obvious alternative is a defect.** Ordering the
> launch dir *after* the prefixes it installs *into* makes a launcher unreachable the moment
> it succeeds, so the lazy install runs exactly once per home and the update never runs
> again. An **agent dependency** wants to be current, so the launcher has to mediate every
> invocation, not just the first.
> [`program-delivery/README.md`](program-delivery/README.md)
> [§3.5](program-delivery/evergreen-and-updates.md)
> (P6) is the standing account.

What the old position bought is now bought by a check at generation time:
`internal/entrypoint/launchercollision.go` writes **no launcher at all** for a name `/bin`,
`/usr/bin`, a declared `mise_tools` entry, or the store-delivered package farm already
provides. Same outcome, weaker guarantee — the failure is **handled** rather than
unrepresentable, which is the honest cost. The consequence to know is unchanged: a name the
**image** bakes still wins over the pack's declared version, now because the launcher
declines to exist.

> [!WARNING]
> **The collision check must never be spelled *"is this name already resolvable on
> PATH?"*** — spelled that way it is a silent kill switch that destroys the feature. After
> one successful install the installed binary exists in a prefix, so the next boot writes no
> launcher, so PATH resolves it directly, and evergreen works exactly once: green, silent,
> and identical to the freeze the reorder exists to end. The install prefixes are excluded
> from the probe by the property that *defines* them — every one lives under the jail home,
> and nothing the image ships does. **Declared, not installed, for mise too:**
> `GenerateAgentLaunchers` runs before mise is configured, so the shim directory is empty on
> a cold boot and a check that read it would shadow a project dependency on exactly the
> boots where the project is new.

Version selectors decide whether the launcher polls. **No selector means `@latest`**, which
the launcher re-checks against the registry once per jail start, at the program's first
invocation ([why](launcher-update-per-jail-start.md)) — so an unversioned declaration changes what runs with nobody present. **A selector turns that poll off**: the registry's
`latest` is not an answer to a declaration that named its own version, and for a tag or a
range it would never compare equal, so polling would reinstall at every jail start forever. A pinned
launcher compares the recorded spec against the declared one, offline, so moving a pack from
one version to another still takes effect. The recorded spec is what npm **installed**,
never merely what was asked for — an upgrade leaves the previous binary in place, so
recording a failed attempt would shut both exits at once and freeze the jail on the old
version with nothing left to retry.

`update` is the argv that makes the program update ITSELF, with the bin omitted. The
launcher runs it when the program is due an update; absent, it falls back per `via` —
re-running the declared installer, or a global npm install. It is a vendor's argv and
therefore deliberately NOT a closed enum: the vendors disagree, and core hardcoding one is
how `yolo pack update` came to skip the installer class entirely. `update` is read on
`program` alone and refused by name on every other kind.

`versions_dir` is the home-relative directory where an installer-delivered program's vendor keeps
**one entry per installed version**. After every successful install or update the native launcher
keeps the newest two entries there, plus the one `~/.local/bin/<bin>` resolves into, and removes
the rest ([the V-axis prune](agent-cli-copies.md#the-v-axis-prune)). Absent, it is
`.local/share/<bin>/versions`, claude's layout. Codex declares
`.codex/packages/standalone/releases`. It is read on a `program` with `via: "installer"` alone and
refused by name everywhere else. `packdecl` refuses a path that is absolute, escapes the home, is
unclean, or names the home itself.

`installer_env` is the environment the jail's launcher gives an installer-delivered program's
**vendor installer**, and nothing else it runs, the program included. It is an object of variable
names to string values. A value of `~` or one starting `~/` is a path in the home the installer
runs with, expanded from the same `$HOME` as the launcher's `~/.local/bin/<bin>`; any other value
is a literal. Copilot declares `{"PREFIX": "~/.local"}`: GitHub's script installs into
`$PREFIX/bin`, and run as root, as it is in a container jail, it picks a `/usr/local` the jail's
read-only root filesystem cannot create. A pack's `env` contribution is no substitute, because it
sets the variable for every process in the jail. The host's dependency remedy does not read it,
since on the host the vendor's default is the one your PATH expects. It is read on a `program` with
`via: "installer"` alone and refused by name everywhere else. `packdecl` refuses an empty object, a
name that is not an environment variable name, `HOME`, `PATH`, a `YOLO_` or `_YOLO_` name, and a
value holding a NUL byte.

`refresh` is the program's **pre-launch refresh**, a term coined for this field (2026-09-25).
It is an object: `argv`, the program's own argv with the bin omitted, and `lock`, a
home-relative lock directory whose parent is the store the refresh writes. Pi declares
`{"argv": ["update", "--extensions"], "lock": ".pi/.yolo-update.lock"}`, its workspace's own
state. The launcher runs it right before the exec, once per jail start at the first invocation
([why](launcher-update-per-jail-start.md)), and only when
`agent_updates` lets the pack move. When `agent_updates` gives the pack `"next-launch"`, the
launcher instead starts the same refresh as a detached job and execs at once, so what it installs
is the next launch's; a launch whose `due_on_change` content is new still refreshes first
([OQ-PD31](program-delivery/rulings.md#decision-ledger)). On Podman the same value also controls
an extension tree a pack declares for yolo to build ([XB-D28](pi-extension-store-builds.md#XB-D28)):
with `"next-launch"`, a fresh jail launch serves its last good build or the declared fallback and,
when an advance is due, starts it detached for a later launch. That later launch can use the new
build if the advance finishes; it is not a promise that the next launch has a newer build. The
launch reports the outcome ([XB-D19](pi-extension-store-builds.md#XB-D19),
[XB-D20](pi-extension-store-builds.md#XB-D20)). The owning agent pack's entry decides
first, then the contributing pack's, then `"*"` ([XB-D58](pi-extension-store-builds.md#XB-D58)).
Apple Container and `yolo host` still update at launch; macos-user builds no tree and uses its
fallback. The refresh's marker for a jail start, `<store>/.yolo-refresh/<bin>.stamp.<id>` (`<id>` is the
boot's jail-start record), lives beside the lock, so it covers exactly the launches the lock
excludes, which for pi are one workspace's
([XB-D14](pi-extension-store-builds.md#XB-D14); the stamp was machine-wide, in
`~/.cache`, before 2026-10-05). A relaunch writes a new id and so makes the refresh due again.
`yolo host -- <bin>` runs it too, before its own exec, against whichever copy it starts (the
floor's, one on the launch PATH, or a path given), under the host floor's own hourly rule
(a host has no jail start; [LU-D11](launcher-update-per-jail-start.md#LU-D11)), `due_on_change` and
`agent_updates`. Its stamp and its lock there are the host floor's own, a `flock` under the floor
prefix, never `lock`: that names the jails' store, which a host program does not write
([HP-D19](host-agent-environment.md#HP-D19)). A `yolo host` inside a jail leaves it to
the jail's launcher. It is bounded by the same timeout as an update, reads
nothing from the terminal, writes its stdout to stderr, and runs only while it holds `lock`.
`lock` is a non-blocking `mkdir`: a lock another jail holds skips the refresh, and so does a
store that is missing or read-only, which the launch then says every time, the store being where
the marker would go. The holder touches the lock while it runs, so only a lock
whose launcher died goes stale. Every outcome still launches the program. The lock serializes
the refresh only, not writes the program makes to the store on its own. A refresh is not
`update`: it leaves the binary alone, ignores the binary's pin, and `yolo pack update` does not
run it. `refresh` is read on `program` alone. `packdecl` refuses an empty `argv` or word, and a
`lock` that is absolute, escapes the home, or has no directory above it. It also refuses a lock
whose name does not start with `.yolo-`: the lock sits inside the store, and that prefix is what
tells yolo's bookkeeping apart from the tool's content when the `shared_directory` hook asks
whether the store is empty.
[`pi-extensions.md`](pi-extensions.md#172-the-execution-tier)
is the design.

`due_on_change`, optional, lists home-relative **files** whose content makes the refresh due
regardless of the per-start marker: pi declares `[".pi/agent/settings.json"]`. The launcher keys the
content of every listed file (an absent file counts as its own content) and keeps one marker per
key beside the refresh marker, in `<store>/.yolo-refresh/<bin>.seen/`, so with the lock's scope too.
A key no refresh has succeeded for is due. It is keyed on content, not mtime, because yolo
rewrites a composed file on every boot; and markers are per key, so two workspaces with different
settings that share one store each refresh once and then stop. A refresh
that exits non-zero records no marker, so the change stays due, but it records when it failed,
`<key>.failed` beside the markers, and that content is due again only once the failure is an hour
old ([XB-D26](pi-extension-store-builds.md#XB-D26)). A lock another jail holds is still
skipped, with one exception: a launch whose content has never been refreshed with waits for the
holder, bounded by the update timeout, because running the program instead would let it install
what that content names outside the lock. It exists for the first-install race of a
machine-shared store
(pi's, until [XB-D14](pi-extension-store-builds.md#XB-D14) made its npm prefix per workspace).
`packdecl` refuses an empty list, an empty, absolute, escaping or unclean entry, and a
duplicate.

`only_if`, optional, says when the refresh is **worth running** at all
([XB-D23](pi-extension-store-builds.md#XB-D23)): `files` (home-relative) and
`project_files` (relative to the directory the program starts in) and `contains`, fixed strings.
The launcher skips the refresh, and the second program process it costs, unless a listed file holds
one of the strings. Pi declares its user and project settings and the prefixes it installs itself
from (`"npm:`, `"git:`, `"http://`, `"https://`, `"ssh://`), so a workspace whose every extension is
a tree yolo built refreshes nothing. `packdecl` refuses an `only_if` with no file or no string.

`probe_args` lists the first arguments that make an invocation a **version probe**, a term
[XB-D24](pi-extension-store-builds.md#XB-D24) coined for an invocation the program
answers before it does any work of its own. Pi declares `["--version", "-v"]`, and every other
shipped agent declares `["--version"]`. When the first argument is one of them, the launcher runs
none of its steps before the exec: no update check, no reinstall for a moved pin, no MCP server
refresh, no pre-launch refresh (so no wait for its lock), no authentication step, no model menu and
no tree gate. A cold install still runs, because without it there is nothing to answer, and so does
a fork's materialize. The probe is the pack's declaration and never a flag core guesses: pi answers
`--help` only after it resolves and installs its packages, so pi's help is not a probe. `probe_args`
is read on `program` alone. `packdecl` refuses an empty list, an empty word or one holding whitespace, and a
duplicate.

`herdr_agent` names what herdr (the terminal multiplexer for coding agents) calls the program, when that
is not its `bin`. In a herdr pane the launcher reports the program to herdr under this name, else under
`bin`; omp declares `"omp"` because herdr recognizes `omp` and not `oh-omp`. It is read on `program`
alone, and `packdecl` refuses an empty value or one that is not a lower-case word.

`temp_caches` names directories where the program keeps **compiled code under its temporary
directory**, which is Node's `os.tmpdir()`: `$TMPDIR`, else `$TMP` or `$TEMP`, else `/tmp`. Pi
declares `["jiti"]`, because its extension loader caches every extension it compiles in
`<tmpdir>/jiti` and no setting moves that directory. A jail restart empties a container's `/tmp`,
so pi used to compile every extension again on its first start after each restart. Right before
the exec, when `<tmpdir>/<name>` does not exist, the launcher links it to
`~/.local/state/yolo/compile-cache/tmp/<name>`. That directory is in the workspace's own home
state on every backend, so the cache is per workspace and survives restarts. The launcher never
replaces something already at `<tmpdir>/<name>`. Each entry must be one bare directory name.
`temp_caches` is read on `program` alone
([XB-D52](pi-extension-store-builds.md#XB-D52)).

`platforms` is **where the vendor publishes a build**: a list of `<goos>` or
`<goos>/<goarch>` entries, spelled as Go spells them. Absent means every platform, which is
what almost every pack wants and what every manifest written before the key kept meaning. A
bare GOOS matches every architecture on it (`"linux"`), because a Node CLI is OS-shaped far
more often than machine-shaped; an empty list `[]` is refused, since it declares support for
nothing. The same field, the same grammar, is what a [`service`](#service) declares about
where its daemon can run — one question asked of two kinds.

When this machine is not in the list, `GenerateAgentLaunchers` writes **no launcher** and
says so, naming what *is* published beside what this jail is. That is the same disposition
the collision check above takes, and the same one a platform-excluded loophole gets
(one disclosed line, and the launch continues): a pack is more than its program, so refusing
the launch would turn a degraded pack into an unusable one, and the platform is the one
fault class no user can act on.

> [!NOTE]
> **`omp` is the case that bought the field.** Its vendor publishes `darwin-arm64` and
> `linux-x64` only. Without the declaration an arm64 Linux jail selecting `omp` installed
> nothing, said nothing, and handed the agent the vendor's own `oh-omp: unsupported platform
> linux-arm64` the first time it ran — a fact the manifest knew statically, discovered
> dynamically and misattributed. Found by CI, whose arm64 install job was red while the
> x86-64 one was green.

`protocols` is **which wire protocols the installed binary can be pointed at** — a list of
provider endpoint keys (`anthropic`, `openai`), in preference order. It is read on `program`
alone, because it is a fact about a binary; absent means unconstrained, and an empty list is
refused. [`protocol-resolution.md`](protocol-resolution.md) is what reads it.

`node_floor` is the **minimum Node version the program's own entrypoint needs**, again on
`program` alone. When it is set, the generated launcher execs an interpreter that meets it rather
than the workspace pin's, and a floor nothing satisfies refuses the launch. The launcher also
hands such a program `NODE_COMPILE_CACHE=~/.local/state/yolo/compile-cache/node`, unless the
environment already names one, so Node's compile cache is per workspace and survives a restart
([XB-D53](pi-extension-store-builds.md#XB-D53)). Files in either compile cache that no
program has written for a week are removed, at most once a day
([XB-D54](pi-extension-store-builds.md#XB-D54)).
[`agent-program-runtimes.md`](agent-program-runtimes.md) is what reads it.

`provider_sets` (`true`) declares that the agent this program installs **holds several providers
in one session**: its pack's derives read the whole active set (`ctx.active_set`), so a list in
the `profile` key or a `-p <bin>=a,b` list of more than one profile may select for its bin. On
`program` alone. A program that declares nothing is single-provider, and a list named at its bin
is refused before anything starts, because a derive written before sets would run the first
entry and drop the rest in silence ([`providers.md`](providers.md#an-active-set-several-profiles-for-one-agent),
[AP-D2](providers.md#AP-D2)). `packs/pi` declares it.

<a id="model_catalog"></a>`model_catalog` names the files, inside the package an npm `program`
installs, that hold its agent's own **model catalog**, meaning the model ids the agent knows with
no network. It is a list of slash-separated globs, one pattern per path segment, relative to the
installed package's directory (`<npm prefix>/lib/node_modules/<package name>`). Every file one
matches is read as JSON, and every string an object holds under an `id` key, at any depth, is an
id that catalog knows. `packs/pi` declares pi-ai's per-provider data files. `yolo check` is the one
reader: it warns about a model id a provider list names that no installed agent's catalog knows
([`providers.md`](providers.md#model-lists-shaped-by-packs),
[MM-D19](../design/model-lists-and-pickers.md#MM-D19)). It reads the files where the agent is
installed and runs nothing. On `program` with `via: "npm"` alone; `packdecl` refuses an empty list,
and an entry that is empty, absolute, unclean, escaping, backslashed, a duplicate, or not a valid
pattern.

<a id="model_menu"></a>`model_menu` is the program's **model menu**, a term coined for this field
(2026-09-30): a file the launcher writes from the program's own catalog before exec'ing it, and
hands the program with a flag. It is an object. `catalog` is the program's argv, bin omitted,
that prints its catalog as one JSON object, offline. `list` is the home-relative file the pack's
own derive renders with yolo's list, `{"models": [{"id": …, "name": …}]}`. `into` is the
home-relative menu file, and `flag` is the argv words added ahead of the user's own when a menu
was written, with `{into}` replaced by that file's absolute path. `entries` and `id` say where the
catalog keeps its entries and what an entry calls its id. `order`, `name`, `clear` and `set`,
each optional, name the entry key renumbered in list order, the key that takes the list entry's
name, the keys deleted, and the keys given a string value. `packs/codex` declares
`["debug", "models", "--bundled"]` and `["-c", "model_catalog_json={into}"]`, with `slug`,
`priority`, `display_name`, `upgrade`, `availability_nux` and `visibility`. The launcher runs it
through `yolo internal model-menu`, only when the list names a model, and rebuilds the file only
when the program, the list or this declaration changed. An id the catalog lacks is left out with
a warning; with none left, or no readable catalog, no flag is added and the program keeps its own
menu. `YOLO_NO_LAUNCH_FLAGS=1` skips it with the launch flags
([`model-lists-and-pickers.md` MM-D22](../design/model-lists-and-pickers.md#MM-D22)).
`yolo host -- <bin>` runs the same build against the program it is about to exec, with no file at
`list`: it runs the derive of the surface at that path over its own launch's provider tables, and
writes the menu under `~/.local/share/yolo-jail/model-menus/<pack>/<bin>/`, one file per cache
key, kept while a program reading it runs, instead of at `into`. It follows the provider the
program runs on: a `-p`'s, when the program's `launch_selection` moved it there, and otherwise
only a `-p` over the provider the config's `profile` selects
([MM-D30](../design/model-lists-and-pickers.md#MM-D30)); and it discloses the flag the way it
discloses a pack's launch flags
([MM-D24](../design/model-lists-and-pickers.md#MM-D24) to
[MM-D28](../design/model-lists-and-pickers.md#MM-D28)). On `program` alone, any `via`. `packdecl` refuses a missing `catalog` or an empty word in it, a
`list` or `into` that is empty, absolute, unclean or escaping the home, the two at one path, a
`flag` that never spells `{into}`, a missing `entries` or `id`, and an entry key given two roles.

<a id="launch_selection"></a>`launch_selection` is the program's **launch selection**, a term
coined for this field (2026-10-05): how one `yolo host -p` launch hands the program the selection
its config surface's derive composes, as argv or a variable, instead of a file only `yolo host
apply` writes. It is an object. `surface` is the home-relative path of the program's config
surface whose derive's `selection` is handed. Exactly one form: `each`, argv words repeated per
leaf of the selection and its rows, `{key}` the dotted path and `{value}` the value in the
surface's codec (`packs/codex`: `["-c", "{key}={value}"]`); `flags`, a list of `{"key", "argv"}`
handing one selection key each, `{value}` the plain value, a list's items joined by commas
(`packs/pi`: `--provider`, `--model`, `--models`; `packs/omp`: `--models`); or `env`, one
variable receiving the selection and rows as one document (`packs/opencode`:
`OPENCODE_CONFIG_CONTENT`), merged over a value already set. `rows`, optional (`table` and
`named_by`), hands each row of a table the selection names; `defaults` gives a key the
selection omits a value (codex: `model_provider` `openai`); `surfaces`, optional, maps a computed
surface's path to the variable that carries its content for the launch (pi's two model-list
files); `subcommands`, optional on the argv forms only, lists the words the program reads as a
subcommand only as `argv[1]` (pi: `update`, `install`, …), and a launch whose typed first word
is one hands nothing of the selection, argv or variables, says so, and runs as typed. The launch
hands it only when a `-p` was typed and what it composes differs from the
configured profile's, right after `argv[0]`, disclosed, never in a jail, and skipped with
`YOLO_NO_LAUNCH_FLAGS=1`. On `program` alone, any `via`. `packdecl` refuses a surface that is not
a clean home-relative file path, no form or more than one, words that never carry `{value}`
(or, for `each`, `{key}`), `rows` with `flags`, an empty key or default, a bad variable name, a
surface naming the selection's own, two surfaces in one variable, `subcommands` on the `env`
form, and a subcommand word that is empty, a flag, holds a space or is named twice
([MM-D30](../design/model-lists-and-pickers.md#MM-D30)).

<a id="launch_computed"></a>`launch_computed`, a **top-level** key keyed by program bin, lists that
program's **launch computed flags**, a term coined for this field (2026-10-15): top-level keys of
its launch selection's surface's computed layer, outside the `selection`, that the same `yolo host
-p` launch hands as argv words after the selection's own. Each is `{"key", "argv", "opt_in"}`:
`{value}` in `argv` becomes the key's value as one word of compact JSON, keys sorted and a
tombstoned key as `null`. A key is compared with the configured profile's apart from the
selection, so a `-p` whose selection agrees but whose key differs hands that key alone.
`opt_in`, optional, names a variable that must be `1` in the launch's environment before the flag
is handed; otherwise the launch says so and the program keeps its file's value (for a program whose
current release exits over a flag it does not read, as pi 1.0.1 does over an extension flag nothing
registers). It is top-level, not on the `program`, so an older yolo ignores it rather than
skipping the program. `packdecl` refuses a bin that this pack neither declares as a program nor
forks (`fork_of`), a declared program without an argv-form `launch_selection`, an empty, repeated or `selection` key, a key the selection's
`flags` hand, words that never carry `{value}` or hold an empty word, and a bad variable name
([MM-D42](../design/model-lists-and-pickers.md#MM-D42)). No shipped pack declares one. A pack
declaring a program `tool` whose derive composes a `policy` block for its settings surface hands
it per launch with:

```jsonc
{
  "launch_computed": {
    "tool": [
      {"key": "policy", "argv": ["--policy", "{value}"], "opt_in": "TOOL_POLICY_FLAG"}
    ]
  }
}
```

<a id="LC-D1"></a>**LC-D1, a fork's pack may declare it** (*implementation decision, reversible*,
2026-10-16, made under the maintainer's ruling in
[MM-D42](../design/model-lists-and-pickers.md#MM-D42) that yolo must not know his fork). A pack whose
`program` contribution forks bin `X` (`fork_of`) may declare `launch_computed` for `X`: the fork
owns the patched program, so a flag only its build registers belongs with it. The selection's fork
rewrite merges it into the base's entries for `X`. The fork's entry for a key the base also declares
replaces the base's, and its other keys follow the base's. The rewrite checks the fork's entries
against the base's `launch_selection`, refusing the selection and naming the fork pack where one
could not be handed. The flags apply only while the fork's build is the program. A fork that is not
selected adds none. Under `YOLO_SKIP_PATCHES` covering the fork, `yolo host -p` runs the upstream
build, so it hands the base's own entries alone and says which flags it dropped. A pack that
neither declares nor forks `X` is still refused.

<a id="host_keychain_env"></a>`host_keychain_env`, a **top-level** key keyed by program bin, names
the host keychain items whose secret a **macos-user** launch hands that program through a variable
it already reads, because a native client in that sandbox has no keychain to reach
([OQ-KC5](../design/keychain-from-a-jail.md#OQ-KC5)). Each entry is `{"var", "services", "login"}`:
the launch reads each service in order with `/usr/bin/security find-generic-password -s <service>
-w`, as you, writes the first one found def-form into the program's own agent env file, and prints
one line saying it did, or that it found none or was refused and naming `login`, the command that
logs in on the host. No other backend reads it. `packdecl` refuses a bin this pack does not declare
as a non-fork program, a bad or repeated variable name, an empty `services`, and a service or
`login` that is blank, starts with `-` or holds a control character. The copilot pack declares one:

```toml
host_keychain_env = { copilot = [{ var = "COPILOT_GITHUB_TOKEN", services = ["copilot-cli"], login = "copilot login" }] }
```

<a id="session-homes"></a>`session_homes`, a **top-level** list, declares the directory a pack's
program reads its config from, so each session reads its own copy of it
([per-session profiles](per-session-profiles.md)). A **session home** (a term that reference
coins) is a per-session directory holding that session's render of the pack's surfaces inside the
declared directory, plus a symbolic link to every other entry of the shared directory. Each entry
is `{"dir", "env", "shared", "prefer"}`:

- `dir` is home-relative and lies at or under one of the pack's own `state` directories.
- `env` is the variable that relocates the program to another directory. Each session pass in a
  jail (every attach, and the first session of a fresh launch) exports it, pointing at
  `<parent of dir>/.yolo-sessions/<session id>/<last part of dir>` when `dir` is strictly under a
  `state` directory (sibling layout, [SP-D7](per-session-profiles.md#SP-D7)), or at
  `<dir>/.yolo-sessions/<session id>/<last part of dir>` when `dir` equals a `state` directory and
  is not strictly under another (nested layout, [SP-D40](per-session-profiles.md#SP-D40)).
- `shared` names entries that are linked even when the shared directory lacks them. A trailing `/`
  marks a directory, which is created in the shared directory first; a file is linked dangling, so
  its first write creates the shared file. A `*.lock` name is refused, because a linked lock reads
  as held forever, and `.yolo-sessions` is reserved and excluded from linking, stray detection,
  repatriation, and `shared`/`prefer` declarations to prevent symlink loops in nested layouts.
- `prefer` maps a name to a home path to link instead whenever that path exists.

A session whose environment already sets `env` gets no session home, and the pass says so. A
session home that cannot be made refuses the session. Settings a program saves in its session home
are captured into the shared overlay by the next entry, so sessions entered later have them. The
jail's own boot renders the shared copies, then captures and deletes the homes a previous
container left. It is top-level, not on the `program`, so an older yolo ignores it rather than
skipping the program. `packs/pi` declares `.pi/agent` with `PI_CODING_AGENT_DIR`, `packs/omp`
declares `.oh-omp/agent` with `PI_CODING_AGENT_DIR`, and `packs/codex` declares `.codex` with
`CODEX_HOME` (nested layout).

<a id="exact_menu_refuses"></a>`exact_menu_refuses` says the program's model menu can show
exactly a list only through a filter that also refuses every model off it, so its pack's derive
writes that filter only while the governing profile's `enforce_models` is on. It is an object.
Its presence covers every list a `models` `only` narrowed; `providers`, optional, names the
providers, by yolo's provider name, whose whole list the derive makes the menu with no `only`.
`packs/opencode` declares it with `["openai-codex"]`: opencode's `whitelist` is its one way to
narrow a menu, and any model the whitelist leaves out fails as "Model not found". `yolo check` is
the one reader: for each provider of the agent's configured profile and active set whose list
that covers, where the profile governing that provider turns the switch off, it warns that yolo
does not narrow the agent's menu there, naming the agent, the provider, the profile and the pack
([`providers.md`](providers.md#model-lists-shaped-by-packs),
[MM-D29](../design/model-lists-and-pickers.md#MM-D29)). It does not see `-p`. On `program` alone;
`packdecl` refuses an empty `providers` list, an empty name and a name given twice.

<a id="agent_files"></a>`agent_files` names the program's **agent files** (a term coined in
[MM-D33](../design/model-lists-and-pickers.md#MM-D33)): files the jail writes beside the agent's
per-agent env file, `~/.config/yolo-agent-env/<bin>.sh`, for a program that reads a whole document
from a file it is pointed at and must find a secret in it. It is an object mapping the variable
the program reads the file's path from to the file's name. The pack's `yolo.env` derive composes
the file's content under that variable, a string written as it is or a table written as JSON,
and is told whether this notch writes the file as `ctx.agent_files`. A jail does, on every
backend: the per-agent env writer puts the content at `<bin>.<name>` with the env file's mode and
lifetime, rewritten on every entry and removed with it, and the env file sets the variable to the
file's path, as a default a value the user sets wins over. `yolo host` writes none, so there the
derive composes the delivery that needs no file, and a value it composes anyway is withheld,
never handed to the program as a value. `packs/copilot` declares
`{"COPILOT_PROVIDERS_CONFIG": "providers.json"}`: copilot's `providers.json`, which shows a
provider's whole model list and carries its key as literal text
([MM-D31](../design/model-lists-and-pickers.md#MM-D31)). On `program` alone; `packdecl` refuses an
empty object, a key that is no variable name, a name that is not one plain file name or ends in
`.sh`, and one name for two variables.
<a id="needs_model_list"></a>`needs_model_list` names the provider platforms on which the program
has no model catalog and no default model of its own, so it starts only on a model some list
names. `packs/copilot` declares `["aws-bedrock"]`: copilot has no Bedrock catalog, and its BYOK
refuses to start without a model. On a provider of such a platform that no pack and no config
gives a list, and that a service such as the wire bridge carries the program to, the launch
fetches the list from the platform itself (for `aws-bedrock`, through the `aws-auth` service), and
when the profile names no `model` (or `"default"`) and no list was obtained, the launch stops,
saying why and what to add ([MM-D36](../design/model-lists-and-pickers.md#MM-D36)). With no
service to carry the program, it reaches nothing whatever a list holds, so nothing is fetched or
refused for it, and the launch's profile line says so. On `program` alone; `packdecl` refuses an
empty list, an empty platform and a platform given twice.

<a id="built_in_providers"></a>`built_in_providers` names the providers the program ships its own
client and model list for, a **built-in provider** — see
[`providers.md#a-provider-the-agent-has-built-in`](providers.md#a-provider-the-agent-has-built-in)
for the normative rule ([OQ-PR5](providers.md#oq-pr5)).
It is an object:

- `names` (required): every provider id the program's own code registers.
- `plans` (optional): maps a yolo provider name to a concrete `{"provider": …, "api_key_env_name": …}`
  table naming the program's own provider for that plan when the name alone gets it wrong (`null`
  and TOML `"off"` plans are removed, [OQ-PR3](providers.md#oq-pr3)).
- `unserved` (optional): list of yolo provider names for which the program has a built-in provider
  of that name serving a different plan and none for yolo's; selecting one is a fatal startup
  refusal ([PR-D2](providers.md#PR-D2)). Validated non-empty,
  deduplicated, and disjoint from `plans` keys and `yolo_lists`.
- `yolo_lists` (optional): built-in providers the program runs on its own client but on YOLO's
  model list, which its pack renders from yolo's declaration of the provider.

`packs/pi`, `packs/omp`, `packs/opencode` and `packs/codex` declare it; opencode's `plans` map
`zai` to its own `zai-coding-plan` (reading `ZHIPU_API_KEY`) and `openai-codex` to its own
`openai`; pi's, opencode's and codex's `yolo_lists` name `openai-codex`, whose one list
`packs/codex-auth` declares ([ML-D1](../design/model-lists-and-pickers.md#ML-D1)). Core reads it
through every reader listed in
[`providers.md#a-provider-the-agent-has-built-in`](providers.md#a-provider-the-agent-has-built-in).
On `program` alone, and a fork keeps its base's; `packdecl` refuses no `names`, an empty, padded
or repeated name, a `null`/`"off"` plan, a plan naming no provider or one not in `names`, an
`api_key_env_name` that is no variable name, an empty/padded/repeated `unserved` entry or one
overlapping `plans`, and a `yolo_lists` entry that is empty, repeated, in `unserved`, or no
built-in name.

`install_hints` maps a host package manager to the package that provides `bin` there. Used
below the `jail` notch, where yolo bakes no image, by `yolo check-deps` / `apply` to probe
for the binary and emit a runnable manifest. A value is `<package> [<package>…]`, optionally
followed by one ` && <command>` step. The package part may hold only package names, spelled
from ASCII letters, digits and `. _ + - @ / : =`, none starting with `-`, `.` or `/`, holding
`://` or ending with `-`, and the step may hold only printable ASCII. So a hint that puts shell,
a path, a URL or an apt instruction among its packages, or hides part of its step from the
terminal, is refused when the host loads the pack (the maintainer's ruling of 2026-10-01; the `InstallHints` doc comment in
[`contributes.go`](../../internal/packdecl/contributes.go) states the rule and why). One key
names an installer *flavor* rather than a manager: **`brew-cask`**, because a Brewfile `brew` line naming
a cask token fails and bare `brew install <token>` silently prefers a same-named *formula* —
brew's `copilot` formula is AWS's deprecated ECS CLI, not the CLI this pack means. `brew-cask`
wins over `brew` when a pack declares both; the detected manager stays plain `brew`. A `program` with its
own installer (`via: npm` or `via: installer`) is left out of that manifest even when it declares
`install_hints`, and `check-deps` prints the installer's command beside the manifest's, because
the tool's own updater keeps that copy current and a distro package pins whatever its repository
has (an implementation choice, recorded 2026-10-01 by the maintainer's orchestrator).

> [!WARNING]
> **Do not add `nix` hints to a pack whose tool ships its own installer and updater.** The
> agent packs dropped theirs: routing a user through nixpkgs hands them whatever that
> repo has, with nothing in the output to say so (measured once at 16 releases behind), and
> `detectManager` names `nix` only where nix is on the PATH and no other manager is, so a user
> with brew, apt, dnf or pacman cannot select it deliberately anyway. A PATH with no manager
> names none, so no hint is offered there. `nix` hints belong on genuine third-party dependencies where the
> user's own package manager is the right answer. A `via: installer` program's remedy is a
> download-check-run command, never a pipe into a shell: it fetches the script to a temporary file,
> `yolo internal installer-check` refuses a web page or a binary naming the URL, and only then
> does `bash` run it, as the jail's launcher does ([`PS-D4`](provisioner-sets.md#PS-D4)). `yolo check-deps` only
> prints it; `yolo host apply --assert` runs it behind its one prompt, with no terminal
> ([`PS-D1`](provisioner-sets.md#PS-D1)).

<a id="program-via-source"></a>**`via: "source"` is a fork**: a program built from a pinned source
address instead of a registry or a vendor installer
([`forked-programs-as-packs.md`](forked-programs-as-packs.md)). A fork is declared as a
fork OF a base pack and claims no name of its own:

```json
{ "kind": "program", "bin": "pi", "via": "source", "fork_of": "pi",
  "source": "git+https://github.com/you/pi-fork?ref=main",
  "build": "npm ci && npm run build && npm install -g \"$(npm pack --silent)\"",
  "produces": [".npm-global/bin/pi", ".npm-global/lib/node_modules/pi-fork"] }
```

- **`fork_of`** names the base pack. The base keeps the bin, so its launch flags, autonomy
  posture, profiles, briefing and skills stay its own
  ([FP-D2](forked-programs-as-packs.md#FP-D2)).
- **`source`** is a pack source address, git transports only. A `file://` directory is refused,
  because a directory has no revision to key a build on. `git+file://` names a local repository and
  is accepted.
- **`build`** is one command line, run by bash in the checked-out source.
- **`produces`** lists the home-relative paths the build must leave, each inside a program surface
  (`.npm-global`, `.local`, `go`, or codex's `.codex/packages/standalone`). One of them must be the
  program itself at `.local/bin/<bin>`, `.npm-global/bin/<bin>` or `go/bin/<bin>`. The jail's
  launcher deletes every listed path before it puts a different build in place, and materializing
  merges into a directory that is already there, so listing the directory the build installs into
  is what makes a new pin replace the old build whole.

Beside those four, a fork may declare `platforms` (where it builds) and `node_floor`. `packdecl`
refuses every other program field on a fork by name, because each belongs to the base
([FP-D6](forked-programs-as-packs.md#FP-D6)). An inherited `update` verb or
`install_hints` would replace the pinned build with the vendor's release. The four fork fields are
refused on every other kind and every other `via`.

A fork's own contribution installs nothing: `InstallContributions` skips it, and it claims no agent
name. Its footprint claim is `<bin> (fork of <base>)`, review-worthy, and names the source and the
build.

<a id="program-via-pack"></a>**`via: "pack"` is a program built from its own pack's tree**: the
pack ships the program's source, an optional one-line build runs in it, and the program is the file
`run` names afterwards ([`pack-buildable-programs.md`](../design/pack-buildable-programs.md), BG-D1).
Unlike a fork, it names no other repository and no base pack:

```json
{ "kind": "program", "bin": "board", "via": "pack",
  "from": "tools/board-cli", "build": "npm ci && npm run bundle", "run": "dist/board.js",
  "prebuilt": { "linux/amd64": { "url": "https://example.invalid/board-linux-amd64", "sha256": "<64 hex>" } } }
```

- **`from`** is the pack-relative directory holding the source (`"."` is the pack root). Required,
  relative and cleaned, with no `..`. `yolo pack lint` warns when the directory holds no file and no
  `prebuilt` is declared.
- **`build`** is optional, one command line with no newline, run by bash in the `from` directory.
  Absent means the tree runs as shipped.
- **`run`** is required: the file the program is, relative to `from`, cleaned, with no `..`.
- **`prebuilt`** is optional: a map from a `<goos>/<goarch>` key to `{url, sha256}`, used when
  `from` is absent, or when you opt that program into it with `programs.overrides.<bin>:
  {"prebuilt": true}` in your user config. It is never used in place of a build that cannot run.
  It follows `binaries`' rules: https only, no credentials in the URL, a 64-hex sha256. An official
  pack may not declare it.
- **`platforms`** and **`node_floor`** are allowed, as on any program, and so is every behavior
  field. The delivery fields of other vias (`package`, `url`, `flags`, `update`, `versions_dir`,
  `installer_env`) and the fork fields are refused by name.

A `call_broker` loophole names its classifier and executor as `{program:<bin>}`, the `bin` of a
`via: "pack"` program of the same pack. The launch hashes that program's file
(`callbrokeridentity.Resolve`) and the daemon refuses to run bytes that no longer match, so a
selected pack's broker programs are pinned like any other launch input. The fixture packs
[`integration/testdata/pack-broker-cli`](../../integration/testdata/pack-broker-cli) and
[`pack-broker-http`](../../integration/testdata/pack-broker-http) show the smallest shape: each
program is a two-line wrapper script, and the binary it execs is delivered beside it by the test.

`from` is refused on a program delivered any other way, and `run` and `prebuilt` on every other
program and kind, because no other reader consumes them.

**`YOLO_PACK_COMMIT` in the build.** A `via: "pack"` program's `build` runs with `YOLO_PACK_COMMIT` set to the full resolved git commit SHA of the pack it comes from, when that pack was fetched from git (a remote git source, `git+file://`, or a local clone's origin fallback). It is unset for a `file://` pack, for a `local` clone's working tree, for an embedded pack, and for a dev checkout override (`programs.overrides`), because a directory has no commit and yolo never runs `git` to invent one. The variable is delivered the same way on a container build and a `macos-user` build, for `yolo pack build`, `yolo pack upgrade`, a fresh launch and `yolo host`. A built program's recipe cache key includes the commit when it is non-empty, so a new pin rebuilds it, and a program with no commit keeps its existing key. The variable does not reach a `copy-only` program (no `build`), a `prebuilt` artifact, the `BuildCaches` keys (`GOCACHE`, `GOMODCACHE`, `npm`/`pnpm`/`uv`), or a `via: "source"` fork, and those keys do not depend on it.

**A fresh launch builds it** in the fork route's sealed build jail, keyed on the tree digest of
`from` in the launch's own staged copy of the pack, so an unchanged tree is a store hit that prints
nothing, and an edit is built once. The build's result line names that digest. A program with no
`build` is copied by the host with no jail. Delivering a new build replaces the program's directory
in the home whole, so no file of an older build survives. **A failed build refuses that program**,
naming the build's log under the workspace's `.yolo/` and `yolo pack build <pack>` as the retry. The
readiness act then stops the launch, as for any program a launch cannot install, unless
`YOLO_ALLOW_MISSING_PROGRAMS=1` starts the jail without it
([OQ-BG1](../design/pack-buildable-programs.md#decision-ledger)). A launch waiting on another
launch's build of the same tree takes its result, a failure included; a launch that starts after the
failure builds again. On macos-user, in either `macos_user_mode`, the build runs for macOS in the
sealed build the sandbox uses for a fork, as the account or as you, with macOS's own shell and tools,
so a `build` line must work there.

**With no `from` in the pack, a launch takes the `prebuilt` artifact** for the jail's platform
([§7](../design/pack-buildable-programs.md#7-the-prebuilt-artifact)): the host fetches it over https
into the pack-binary cache, checks its sha256 before anything runs, and admits it with no jail as
`~/.local/lib/yolo-programs/<bin>/<bin>` and its link, keyed on that sha256, so a later launch is a
store hit, offline included. Every fresh launch and attach prints one line naming the program, its
pack, why the artifact stands in, the verified sha256 and the URL. A fetch failure or a digest
mismatch stores nothing and refuses the program like a failed build, naming the URL, both digests
for a mismatch, and the next step. `yolo pack install` prefetches it, and `yolo pack build` fetches
it and reports it up to date.

**A present `from` is always built, never swapped for the prebuilt**
([OQ-BG2](../design/pack-buildable-programs.md#decision-ledger), ruled 2026-10-23). When the build cannot run
because its environment was never set up, such as a Mac with no sandbox account in the account mode,
the build is refused like a failed one, naming the setup step (`yolo macos-setup`), and, when the
pack declares a prebuilt for that platform, the setting that opts into it. Every other refusal
of that build names the setting too: a failed build, a build jail that did not start, no container
runtime ([BG-D21](../design/pack-buildable-programs.md#BG-D21)). **To use the prebuilt
anyway**, set `"programs": {"overrides": {"<bin>": {"prebuilt": true}}}` in
`~/.config/yolo-jail/config.jsonc` ([BG-D18](../design/pack-buildable-programs.md#BG-D18)). That
program then takes the verified artifact on every notch even with `from` present, and its line says
the setting chose it. Where the pack declares no artifact for the platform, the setting refuses the
program, naming the platforms it does declare. It cannot sit beside `path` in the same entry, and a
workspace config cannot set it.

**A dev override builds the program from your own checkout instead** (*dev override* is the
design's coined term, its [§5](../design/pack-buildable-programs.md#5-the-dev-override)):
`programs.overrides.<bin>` = `{path}` in the user config, never a workspace's (`yolo config-ref` has
the key). The checkout takes the place of the pack's `from` and nothing else changes: at each fresh
launch, `yolo host` launch and `yolo pack build`, the program is built from the checkout with the
pack's own `build` and `run`, in the same sealed build, store and lock, keyed by the checkout's tree
digest as it sits on disk (uncommitted edits included, `.git` skipped, git-ignored files included,
[BG-D20](../design/pack-buildable-programs.md#BG-D20)). An unchanged checkout reuses its build; an
edit is built at the next fresh launch, never in a running jail
([OQ-BG3](../design/pack-buildable-programs.md#decision-ledger)). Every fresh launch prints one line naming
the checkout and whether it was rebuilt or reused; an attach names the build its launch made. A
build that fails is the same fatal refusal as the pack's own, naming the log, the retry and
`YOLO_ALLOW_MISSING_PROGRAMS=1`, and never falls back to the pack's copy. The host refuses the
program, naming the path and the key, when the path is not a directory, passes through a symlink
that root did not place (the refusal names the resolved path to write instead; root's own links,
such as macOS's `/var` or Fedora Atomic's `/home`, are followed), or sits at the credential
boundary (`paths.WorkspaceScopeBreach`). The checkout is read without following any other symlink,
so a symlink inside it reaches the build as a symlink, never as what it points at
([BG-D22](../design/pack-buildable-programs.md#BG-D22)). A refusal of a checkout's build never
names the prebuilt setting, which cannot sit beside `path`. **It applies to a
`via: "pack"` program only** ([BG-D19](../design/pack-buildable-programs.md#BG-D19)): an override
naming any other program a selected pack declares refuses the launch, `yolo host` and `yolo check`,
naming a fork pack (`via: "source"`, `fork_of`, a `git+file://` source) as the way to build that
program from a checkout. An override naming no selected program does nothing, and `yolo check` lists
it.

**`yolo host` delivers it from yolo's floor**
([§9](../design/pack-buildable-programs.md#9-notch-and-backend-coverage)). The floor stages the pack
as a launch does and keys on the same tree digest, so it shares the jail's build on that machine: a
store hit is materialized into the floor, a miss runs the same sealed build (or the host's copy for a
program with no `build`, or the verified `prebuilt` fetch where the pack ships no `from`), and an edit
reinstalls the program once at the next `yolo host` launch. A prebuilt prints its line on every
launch. A failed build refuses the program, naming the build's log and `yolo pack build <pack> --at
host`, and the launch's readiness act stops it unless `YOLO_ALLOW_MISSING_PROGRAMS=1` is set. A Mac's
`yolo host` builds it for macOS in the sandbox's sealed build, as a fork's floor build is. With no
sandbox account in the account mode, or any other blocker of that build, the program is refused,
naming the next step and, where a darwin `prebuilt` is declared, the opt-in. A dev override and the
prebuilt opt-in apply there as on Linux.

**`yolo pack build [<pack>...] [--force] [--at jail|host]`** runs the build a launch would run for
each such program, outside a launch, for CI or a first install
([BG-D11](../design/pack-buildable-programs.md#BG-D11)). It goes through the launch's own build act
and key, so the next launch finds the build and builds nothing, and it waits for a launch building
the same key. No argument means every selected pack. It prints one line per program: up to date,
built, fetched for a prebuilt (with the sha256 it verified), or failed with the build's log and the
command to retry. It exits 1 when any program failed.
`--force` rebuilds even when the store holds the build. `--at host` builds for the host notch, which
on Linux is the jail's build and on a Mac the sandbox's sealed macOS build. With no sandbox account in
the account mode it refuses, naming `yolo macos-setup` and, where a darwin `prebuilt` is declared, the
opt-in. A fork is skipped with a
line naming `yolo capture <bin>`, its explicit rebuild, and a program with a dev override is built
from its checkout, as a launch builds it. It runs on the host only and refuses in a jail with exit 2, as it does for a pack name
the config does not select.

**The selection rewrites the base.** Where the selected set is final, a copy of the base pack's
program is rewritten with the fork's delivery (`packload.ApplyForks`), so every reader of the base's
programs, the launcher generator and the host floor included, sees the fork's. It runs in the one
selection function (`config.SelectPacks`), which every host verb and the launch read, and in the
jail's pack loader over the staged tree, whose base `pack.json` is unchanged. The rewrite keeps the
base's `refresh`, `probe_args`, `herdr_agent`, `temp_caches`, `protocols`, `provider_sets`, `platform_switches`, `capabilities`,
`platform_regions`, `unlisted_background_models`, `exact_menu_refuses`, `model_menu`,
`launch_selection`, `agent_files`, `needs_model_list`, `built_in_providers` and `node_floor` (a fork's own `node_floor` replaces it). It drops every other delivery field of the base: `package`, `url`, `flags`, `update`,
`versions_dir`, `installer_env`, `install_hints`, `model_catalog`, and `platforms` unless the fork declares its own.

A fork brings its base into the launch the way an unconditional [`needs`](wire-bridge.md#needs--a-conditional-pack-dependency)
entry does, with a cause line (`+ pi (forked by pi-matt)`), when the base is a pack yolo ships. A
base yolo does not ship must be in `packs`; `fork_of` names it by its own name, the last segment
of its `<source>/<pack>` handle, so `fork_of = "board"` finds `local/board`, and two selected packs
with that own name are refused, naming both. The selection refuses a fork whose base is
absent, a base that declares no program by the fork's bin, a pack forking itself, and two forks of
one program.

**The pin is `forks.lock.json`**, beside `packs.lock.json` in `~/.config/yolo-jail`, keyed
`<fork pack>/<bin>` ([FP-D7](forked-programs-as-packs.md#FP-D7)). **A launch pins a fork
itself, so no `yolo pack install` is needed** ([FP-D18](forked-programs-as-packs.md#FP-D18),
applying [`OQ-PF1`](#oq-pf1)). A host launch that carries a fork the lock does not pin for its
declared `source` resolves the ref to a commit once, by the launch's ref rule
([fetch, refresh, lock](#fetch-refresh-lock)), records it, and builds that commit, printing
``pinned fork <pack>/<bin> at <short sha> (<source>); `--update` or `yolo pack update` moves it``. The pin is
made under the fork lock's own lock and the file is re-read there, so two launches pinning one fork
at once record one commit. **An ordinary standing pin never moves at launch**, however far its branch has
moved, and costs no git run. An explicit `--update` fresh launch is the exception: on the host it
re-resolves selected mutable branch pins; inside a jail it refuses only when a selected mutable source fork needs that
host-only write, naming `yolo --update -- <command>` from the host workspace. Fixed tag/commit inputs remain
eligible inside a jail. A pin that cannot be made (the repository unreachable, the ref naming
nothing) is that fork's reason, with the next step, and the launch goes on without its program. A
fork lock that cannot be read pins nothing, and every reader, a launch included, says so in the same
words. A `--dry-run` and a launch inside a jail pin nothing, and inside a jail an unpinned fork's
line says its pin is made on the host. `yolo host -- <bin>`, `yolo host apply --assert`
and `yolo capture <bin>` of a forked program pin the same way, through the same code. A build whose
pinned commit this machine's pack store does not hold fetches it by that commit, so a fork lock
that arrived with the config builds the same commit here as on the machine that pinned it.
`yolo pack install` still pins every selected fork the lock does not pin, and checks every pin,
new or standing, out into the pack store; it is not required. `yolo pack update` re-resolves every
fork; a host `--update` fresh launch re-resolves selected mutable branch forks too, but an in-jail `--update` never writes
the host fork lock. `yolo pack status` lists each pin and fails on a pin made
for a source the fork no longer declares. Each launch that carries a fork prints the commit it is
pinned to (`fork <pack>: <bin> (in place of pack <base>'s) is built from <source> at commit <sha>`),
or why it has none. A fork's source never goes through the launch's hourly pack refresh, which
would move a branch-following pin.

**The build runs in a sealed capture jail**
([FP-D9](forked-programs-as-packs.md#FP-D9)). The pinned commit is checked out of the
pack store's mirror and copied into a workspace inside the capture store. The ordinary run pipeline
then runs the fork's `build` there under the seal (`run.Options.Sealed`), which withholds every
crossing of the host into the jail: `env_sources`, pack `env`, provider credentials, `host_files`,
`mounts`, pack `mount` and reads-host layers, loopholes and host services, machine-scope pack
directories, the host-cache alias and the nix daemon socket. The workspace's copy of the merged
config is an empty object, and the jail gets no MCP or LSP server and no MCP preset
([FP-D20](forked-programs-as-packs.md#FP-D20)). Its briefing describes only what crosses,
with no `agents_md_extra`, context mount, port, loophole or host nix daemon
([FP-D23](forked-programs-as-packs.md#FP-D23)). It also withholds the host's network:
the build runs on the runtime's own bridge whatever `network.mode` says, with no host-loopback
forwarding, so no service the host binds to 127.0.0.1 is in its reach
([FP-D13](forked-programs-as-packs.md#FP-D13)). `~/.cache` and `/mise` are private
directories of the build's workspace. No capture jail, sealed or not, is handed the user config's
`mise_tools` ([FP-D19](forked-programs-as-packs.md#FP-D19)): a build has the image,
`packages` and its base's `node_floor`, and fetches any other tool in its build line. The build jail still has its
[keeper](jail-keeper.md#terms), which holds the container and
nothing else and ends the jail when the build exits
([FP-D15](forked-programs-as-packs.md#FP-D15)). The selection is narrowed to the fork and
its configured base, and to the base of any other fork the fork's pack declares and, in turn, any
base those bases fork, and the packs those bases `needs` still join. The launch gates
that ask whether another selected pack provides what one pack names (an `agents` selector, a
`supersedes` claim, a via profile's route, `required_capabilities`) do not run in a build jail,
since the narrowing is what dropped that pack, and a build jail that stops before its build line
runs is reported with the last lines it printed
([PPX-D39](pi-extensions.md#PPX-D39)). The build launch's pack disclosure
lists only what the build fetches or runs, and counts every other claim in one line,
`Sealed build: … declared by <packs> are withheld`
([FP-D21](forked-programs-as-packs.md#FP-D21)), which counts the user's withheld
`mise_tools` too (`…, as are 2 of your mise_tools`). A build whose result misses a `produces` path stores nothing, and so does one that leaves a
link into its own workspace, which is deleted when the build ends: `npm install -g .` is the common
cause, npm installing a folder as a link to it, and the refusal names the copy-installing spelling
(`npm install -g "$(npm pack --silent)"`). An admitted build is
recorded under a `kind: "build"` receipt carrying the commit, the recipe hash and the jail's image
identity ([FP-D8](forked-programs-as-packs.md#FP-D8)). Selection keys a fork's entry on
its bin, platform and source address, so an installer capture never answers for a fork or the
reverse. `yolo capture <bin>` of a forked program is the explicit rebuild, and refuses while another
build of the same commit holds its lock.

**A launch delivers the fork in place of its base's program**
([OQ-FP4](forked-programs-as-packs.md#OQ-FP4),
[FP-D3](forked-programs-as-packs.md#FP-D3)). A container launch carrying a pinned fork
looks up the build of that commit in the capture store and, on a miss, builds it before the jail
starts, saying so. An attach to a running jail builds nothing, because that jail read its decisions
when it booted ([FP-D14](forked-programs-as-packs.md#FP-D14)). A launch that finds another process building the same commit waits for it, at
most 20 minutes (`forkBuildWaitBound`), and then uses its entry. A failed build or an expired wait
never fails the launch: it is that fork's reason. The launch hands the jail each forked bin's store
key, or the reason it has none, in `YOLO_FORK_BUILDS`. Neither the lookup nor the build runs in a
capture or build jail, so a build cannot start a build.

In the jail the forked bin's launcher is a **source launcher**
([`forklauncher.go`](../../internal/entrypoint/forklauncher.go)). Its first run deletes the
`produces` paths, materializes the key from the mounted store
(`yolo internal capture-materialize --key`), and records the key under `~/.local/state/yolo` in
that home; every later run execs the program, and a launch handing it a new key replaces the build.
The record is the home's own, never the machine-wide `~/.cache` every jail shares, so one
workspace's materialize cannot vouch for what another workspace's home holds. With no key it prints the reason and
exits 1. It never installs the base's package in its place, never runs an older build still in the
home, and has no update step: `yolo pack update` in the jail says the pin moves it. A fork's
`node_floor`, or its base's, joins the launcher's exec prefix as an npm launcher's does.

Two backends deliver no fork yet. A `macos-user` launch carrying one says that its program is not
delivered there and names the ways out: a container backend, or starting without it
([FP-D3](forked-programs-as-packs.md#FP-D3)). What keeps a fork off this backend is that
the launch's fork-build slot sits below its return, and a patched fork has no darwin build at all
([FP-D24](forked-programs-as-packs.md#FP-D24) builds only a plain fork, for the host
floor). Apple Container below its read-only floor
mounts no capture store, so the launch builds nothing and each fork's launcher says why.

**`yolo host` runs the same build, on Linux**
([FP-D16](forked-programs-as-packs.md#FP-D16)). The
[host agent floor](host-agent-environment.md#the-host-agent-floor) holds a forked program as the capture
store's build of its pinned commit, found by the same hit check a launch makes, built on a miss by
the same build act, and materialized into the floor's own install directory by the confined,
relocating materialize an installer's capture takes. A Node script is started by the floor's own
Node. `yolo host -- <bin>` and `yolo host apply --assert` are where that happens. A fork has no
floor entry, and `yolo host` runs the copy on PATH with one line saying why, when it has no usable
pin, when its build's manifest says it cannot move out of the jail's home (the reason names that
home), when the store has no build at the pin and no container runtime is on PATH to make one
(a moved pin included), and on any macOS host. `yolo host` never runs a build the fork lock does
not name ([FP-D17](forked-programs-as-packs.md#FP-D17)): a moved pin or an edited `build`
or `produces` reinstalls, and a failed reinstall takes the older build's launcher out of the floor
rather than keeping it running, so a host agent's PATH does not find it either. The same holds for
the base's own program installed before the fork was selected, and for a fork's build once the fork
is dropped. A fork whose pin is
gone keeps its floor copy, unrun, until the next `yolo host apply --assert` removes it. A fork is
never polled for an update.

<a id="program-needs"></a>

#### A `program` with no recipe: a need

`{"kind": "program", "bin": "fzf"}`, with no `via`, says the pack needs `fzf` on PATH and
installs nothing for it. It takes `bin` and `install_hints` and nothing else; any other field
is refused by name, with the two fixes (add a `via`, or delete the field). A need beside the
same pack's own recipe for that bin is refused, and so are two recipes in one pack whose
`platforms` overlap; recipes for platforms that do not overlap are one program with a recipe per
machine ([PS-D20](provisioner-sets.md#PS-D20)).

What satisfies a need is decided across the **selected** packs only, by the
[OQ-BH14](jail-home.md#reserving-a-name-is-not-creating-a-directory) selection rule: an
unselected pack is treated as if it does not exist.

| Selected packs carrying a recipe for the bin | What happens |
| :--- | :--- |
| exactly one | **Satisfied by that pack**, whatever its recipe: npm, an installer, a fork, its own tree. In the jail, a provider whose recipe is not published for that machine's platform does not count, so the need is checked as if no pack provided it. The launch prints `program <bin>, needed by pack <A>, is provided by pack <B>`, `yolo check` passes with the same line, and the jail's boot log records it. The provider's launcher installs the program. |
| two or more | **Refused** at launch, at `yolo host apply` and at `yolo check`, naming every provider and saying to drop all but one from `packs` ([PS-D18](provisioner-sets.md#PS-D18)). The user chooses the provider by choosing the pack, so yolo does not pick. |
| none | The binary must **already exist**. In a jail or guest a missing bin is a **warning naming the bin**, never a boot failure: the pack's other contributions are fine, and a fatal here would stop the jail you need in order to fix the pack. At the host it feeds `check-deps` and `host apply` exactly as a recipe's hints do, which is what lets a content-only pack carry a remedy, and it is never offered an install. |

A need generates nothing, so it cannot shadow the binary it names, and many packs may need one
bin. This is what the retired `requires` kind declared. That kind is refused, not migrated:
write `{"kind": "requires", "bin": "rg"}` as `{"kind": "program", "bin": "rg"}`. A jail started
before the upgrade keeps the pack tree it booted with, and its next attach offers a restart.

#### `skills`

A `[[skills]]` content row can instead declare a Git `source`, optional `as` and `license`,
registering only its selected directory while sharing a whole-repository supporting payload.
It is not a pack/plugin discovery source; ordinary `from` and destination rows stay unchanged.
The transaction, reader states, bounds and evidence limits are in
[Git-sourced skill registrations](git-sourced-skills.md).

A skills tree merged into an agent's skills dir. Layer order is the workspace < built-in < pack
< the local pack (`~/.config/yolo-jail/local`, appended last); the workspace layer exists in a
jail only and never shadows ([below](#project_dirs)). Two packs claiming one unnamespaced name at
one destination is fatal at every notch, the local pack included
([the collision warning](#skills-collision)). `from` defaults
to `skills/`, and is honored at both
notches and by wrapped-plugin discovery through one resolver (`packload.SkillsSourceDir`).

A content contribution routes by `into` (a path), by `agents` (an audience), or by **neither**,
which broadcasts to every skills destination the selected packs declare — the same rule as
[`briefing`](#briefing), including who governs what. The `skills/` tree is **one unit**: it
broadcasts implicitly unless a content contribution names it, by omitting `from` or by
`from: "skills"`. A contribution naming a *different* tree adds that tree and leaves `skills/`
broadcasting ([P3 (briefing defaults)](#briefing-p3)). Two content contributions naming one tree
are refused ([`OQ-PB5`](#oq-pb5)).

A **destination** (`agent` + `into`, the line every agent pack uses to name where its agent
reads skills) sources nothing, and `from` on one is refused, naming the addressed spelling
([P5 (briefing defaults)](#briefing-p5)). An agent pack that carries a `skills/`
tree of its own ships it as the implicit broadcast, which reaches its own destination like any
other pack's.

A `from` naming a directory the pack does not contain delivers nothing and is **reported by
name** — a warning at launch, a `refused` line and a non-zero exit at `yolo host apply` —
rather than silently falling back. An absent *conventional* `skills/` is silent, because most
packs carry none.

<a id="project_dirs"></a>A destination may also declare **`project_dirs`**: the
workspace-relative directories its agent reads skills from at project scope, in that agent's own
precedence order (`"project_dirs": [".github/skills", ".agents/skills", ".claude/skills"]` for
copilot). It is data about the agent, and it drives the jail's **workspace layer**
([the workspace skills layer](agent-briefings.md#the-workspace-layer)): every shipped pack's declaration,
selected or not, plus the selected packs' own, is the set of workspace directories mirrored into
every destination as the lowest layer; and a destination whose own list names a directory gets no
copy of it, because its agent reads it natively — nor a copy of any skill whose name that
directory carries, from any other. Each entry must be clean, relative, inside the
workspace and outside `.git` and `.yolo`; the field is refused on any other kind and on a content
entry. `yolo host apply` ignores it — it never writes a workspace's skills into a real home
([`OQ-WS5`](agent-briefings.md#oq-ws5)) — and `yolo host -- <agent>` ignores it too: the host has
no workspace skills layer, by the owner's ruling ([WS-D24](agent-briefings.md#ws-d24)). What each shipped pack declares is
pinned in `internal/packload/projectskilldirs_test.go` and witnessed against the installed agent
by `integration/agents_test.go`'s probe, wherever the agent's bundle names the path at project
scope as text; the probe lists the rows it cannot witness and where each was measured instead.

**What a skill is CALLED is the user's choice, never the pack's**
([delivered names](#delivered-names)). A pack the user did not get
from yolo is in a **namespace**, the word its config entry gives it: a `[pack_sources]` key, a
`local/<pack>`'s own name, a repository's last segment, or a `namespace = "…"` the user writes.
Each of its skills is delivered as `<namespace>-<skill>`, as the directory name and as the `name`
field of the copied `SKILL.md`, and each wrapped plugin as `<namespace>-<manifest name>`, written
into its copied manifest. Shipped packs, and entries or sources marked `bare = true`, deliver the
author's own names, and a bare entry's `files` landing and `/ctx` directory keep the spelling they had. A pack's `skills_tier` changes no name;
`namespaced` only delivers a wrapped plugin whole, and `yolo pack lint` warns of it on a pack that wraps none
([PN-D9](#PN-D9), [PN-D14](#PN-D14)).

**A skills contribution may also RESERVE children of its destination** — `reserved`, a list of bare
child names yolo neither adopts nor composes over. It sits beside the tier rule because it is the
same kind of fact about a destination, and it is **pack-declared for the reason the tier is
per-pack**: the name belongs to whoever owns the tree. Core learning one vendor's directory name is
how core learns what an agent is, one string at a time
([`OQ-ST2`](#oq-st2)). **A tree another tool writes is never yolo's to compose**
([ST-P1](#st-p1)): yolo may read it on the host, and may never own it, move it or compose over it.

`packs/claude` reserves `synced`. `~/.claude/skills/synced/` is a **sync root**: a bucket Claude Code
fills from a registration that lives *outside* it, so nothing written inside survives that tool's
next sync. It defeats every other guard — not dot-prefixed, a real directory, in no ownership record,
and carrying no manifest at its own level, because a sync root's manifests are two levels down, one
per identity bucket. So it was adopted, moved into the local pack and composed back byte-identically,
which looks like success and loses the user's edits later.

- The fence applies at **every posture** — a reserved child is never a pending change.
- A **non-empty** reserved child is reported on one line: the path, what the tree is, and that yolo
  leaves it alone. *What the tree is* comes from the pack's `reserved_notes` (a map from a reserved
  name to one short phrase — `packs/claude` says "skills Claude Code syncs from your claude.ai
  account"), so core still names no vendor; a child without a note is "another tool's sync root".
  The line is in the default view the first time `yolo host apply` sees the tree non-empty and
  whenever its content changes, and under `--verbose` otherwise
  ([`ST-N2`](#st-n2)). Whether a tree is new or changed is a per-path content digest an `--assert`
  records beside the host skills record; it decides only whether the line is news, never what is
  written. An empty one is silent, so a user with the feature on and nothing synced gets no line:
  a bucket is minted from the user's identity and is empty until something syncs, so a line keyed
  on existence would fire for everyone about nothing. The notice is printed at `yolo host apply`
  only, never at launch ([`ST3`](#st3)).
- A pack that **ships** an entry named like a reserved child of its destination has it withheld,
  at both notches, on a line naming the pack, and no lower layer fills the name.
- The fence is an **exclusion, never a refusal of the apply**: a vendor feature must not become a
  yolo outage, so a user with a sync root they do not care about can still run `yolo host apply`.
- <a id="a-home-an-earlier-apply-already-took-from"></a>**A home an earlier apply already took the
  tree from is reported, not repaired** ([ST-R](#st-r)). Before the fence, an `--assert` against a
  home with a sync root moved it into the local pack. A local-pack `skills/` entry whose name is a
  reserved child can only have got there that way, so `yolo host apply` names it, names the
  destination it was taken from, says a previous apply put it there, and claims to have fixed
  nothing (`hostskills.ReservedInLocalPack`). It offers no move back: for most users the source
  has refilled itself and the local copy is a stale fork, but a user whose organization has since
  turned the feature off holds the only copy, and nothing yolo can read tells the two apart.
- An entry must be a **bare child name**; the schema refuses one carrying path structure, because it
  is compared against a single directory entry and could never match — a fence that cannot match is
  worse than none, since it reads as protection.
A pack still carrying a per-contribution `"tier"` is refused BY NAME with the migration in
the message, rather than failing on the strict decoder's bare unknown-field error.

<a id="claude-sync-root"></a>**What Claude Code's sync root is — verified.** The facts the `synced`
reservation rests on, moved here on 2026-10-16 from the deleted synced skill trees design. They are
a record of a vendor's behavior on the dates they give; where the tree has moved, the rules above
win. The user's report was *"appears to come from installing a Claude plugin."* That is the
natural reading and it is wrong in the way that matters: the directory is not per-plugin, so
nothing about it is per-install.

The layout facts were read out of the `claude` binary installed in yolo's development jail on
2026-09-18 and re-checked against two later releases of it on 2026-09-22 — the bucket module is
unchanged — and the ones in [the two sync roots](#sync-root-two-roots) were then measured on disk —
never from vendor docs, following
[the Copilot bundle lesson](#n6-copilot-bundle-lesson). It is a private layout with no compatibility promise; the cheap re-check on a version
bump is `grep -a -c '<org>_<account>' <bundle>` over the `claude` bundle under
`~/.local/share/claude/versions/`: while that redaction template is in the binary, the naming has
not moved.

- <a id="sync-root-identity"></a>**The two UUIDs are an identity, not a plugin and a version.**
  `~/.claude/skills/synced/<uuid>_<uuid>/` is **one bucket per Anthropic identity**:
  `<organizationUuid>_<accountUuid>`, both lowercased, joined by a single underscore. The binary's
  own parser is unambiguous about this: it splits on `_`, requires exactly two parts, validates
  each against `/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i`, and returns a record whose two
  fields the vendor's own code names **`org`** and **`account`**. Three corroborating details from
  the same module:

  | Fact | Evidence in the binary |
  | :--- | :--- |
  | The account half may be absent | It is then the literal string `unbound`, and the parser accepts that spelling in place of a UUID |
  | The ids come from the signed-in identity | Minted from `CLAUDE_CODE_ORGANIZATION_UUID` / `CLAUDE_CODE_ACCOUNT_UUID`, falling back to the stored auth record's `organizationUuid` / `accountUuid` |
  | The shape is the vendor's own redaction template | A telemetry helper returns the literal strings `"<org>_<account>"` and `"<org>_unbound"` for exactly these two cases |

  So a user signed into two organizations has **two buckets**, and the same skill name can appear
  in both. That is the collision the fence had to answer — not a collision between opaque
  directory names, because the skills inside a bucket are named by human display name, not by id.

  **Confirmed independently of the parser, on 2026-09-18.** The development jail's own `~/.claude`
  is a *different home* from the maintainer's — a fresh per-workspace overlay, nothing copied from
  his tree — and it carries a bucket with **the identical name he reported**. Same Anthropic
  identity (the OAuth credential is shared into the jail), different home, same directory name:
  the name is derived from the identity and from nothing on disk. One machine and two homes is
  weaker evidence than two machines would be, and it is still the only thing that could have
  produced that match.

  **The bucket is minted by identity alone, before anything is installed or synced into it.**
  Measured there: the bucket directory is **empty**, and `~/.claude/plugins/installed_plugins.json`
  reads `{"version": 2, "plugins": {}}`. So "it appeared, therefore something was installed" is
  the wrong inference in both directions — and a user who deletes the directory gets it back,
  because the registration that regenerates it lives elsewhere
  ([the two sync roots](#sync-root-two-roots)). **Still unverified:** whether a user switching
  organizations accumulates buckets or replaces one. Both readings produce "one or more buckets,
  each possibly holding a same-named skill", which is all any rule above rests on.
- <a id="sync-root-items"></a>**What lives in a bucket, and how Claude loads it.** A bucket's
  children are synced **items**, each a directory, of two kinds:
  - **A synced skill** — a directory with a `SKILL.md`. It gets a synthetic namespace: when their
    bare names cannot be checked for collisions, the binary reports that synced skills *"answer
    only to `anthropic-skills:<name>` this session"*. So on the host these skills already have a
    two-level name the user may be typing.
  - **A synced plugin** — a directory carrying a plugin manifest. It loads through the same reader
    that turns `~/.claude/skills/<name>/` into `<name>@skills-dir`, under a third source kind the
    binary spells `claude.ai-synced`. Only **one synced copy per plugin name** is considered, the
    rest are reported not-loaded, and a local copy shadows a synced one.

  Item **names** are sanitized display names, not ids: `<>:"|?*\/` become `_`, trailing dots and
  spaces are stripped, and a duplicate name gets a `~g2` / `~g3` … generation suffix. **The bucket
  name is throwaway and the item names are already human** — and `review~g2` is a legal thing to
  find on disk and a nonsense thing to hand to `codex`.
- <a id="sync-root-reserved-siblings"></a>**Reserved siblings.** Inside the sync root, `.trash`
  and `.staging` are reserved. The trash is load-bearing: when an organization turns Skills off,
  the binary's own changelog says synced skills *"now move to the recoverable trash"* rather than
  being deleted. So the sync root holds content the user may still want and is **not** a pure
  cache — which rules out "just delete it". `synced` is itself a reserved name in the skills
  directory: the binary refuses an imported rule named `synced` because *"its name is the skills
  directory name Claude Code reserves for synced skills, so the skill would never load."*
- <a id="sync-root-two-roots"></a>**Two sync roots, one bucket name, and only one is exposed.**
  There are **two** sync roots under `~/.claude`, and they carry the same bucket name:

  | Path | Holds | Is it a yolo-composed destination? |
  | :--- | :--- | :--- |
  | `~/.claude/skills/synced/<bucket>/` | synced **skills** | **Yes** — `packs/claude` composes `.claude/skills`. This is the exposure [ST-P1](#st-p1) records |
  | `~/.claude/plugins/synced/<bucket>/` | installed/synced **plugins** | **No**, and since 2026-09-20 nothing yolo runs writes under `.claude/plugins` at all. No pack composes it; the `claude_plugins` hook that used to reconcile it in-jail against the configured LSP servers never wrote *here* either, and is now retired ([`pi-pack-extensions.md`](../design/pi-pack-extensions.md) [`OQ-2`](../design/pi-pack-extensions.md#10-decision-ledger)) |

  Measured in the development jail on 2026-09-18: the plugins-side root exists and holds an empty
  bucket, beside a **zero-byte marker file** named `.bucket-<same uuids>` — the `.bucket-` prefix
  is a constant in the same binary module as the bucket parser. The marker is excluded from
  adoption twice over: it is dot-prefixed *and* not a directory.

  **The tree regenerates.** The registration that brings it back after a delete is not in the
  tree, and it is not the same one for the two roots. **The skills root is filled by Claude Code's
  claude.ai skills sync**: the skills enabled on the claude.ai account or organization, fetched
  server-side about every ten minutes and removed when disabled there (the `syncClaudeAiSkills`
  setting, whose only honored value is `false`; organization policy `allow_account_skills_sync`).
  Read out of the installed Claude Code 2.1.283 binary on 2026-09-28 — its setting description
  names `~/.claude/skills/synced` — and corrected then: the record used to name
  `~/.claude/plugins/installed_plugins.json` plus `known_marketplaces.json`, which are the
  registration of ordinary plugin installs and belong to the *plugins* root (its
  `syncClaudeAiPlugins` twin writes `~/.claude/plugins/synced`). `claude plugin list` shows a
  "Synced from claude.ai" section; it is not a view of the skills root, and on the maintainer's
  machine it printed "No plugins installed" beside a non-empty one. Either way the bucket
  directory itself is minted from the identity, and its *contents* arrive from the sync — both
  halves are true, and reading either one as the whole story gets the lifecycle wrong. That single
  property is why yolo keeps no copy ([ST1](#oq-st1), [ST4](#oq-st4)) and only notices the tree
  ([ST-N2](#st-n2)): **the source heals itself, and yolo's copy does not.**

  **Not verified, and a jail cannot verify it:** when the *skills*-side root first appears.
  `~/.claude/skills` in a jail is a `:ro` bind mount of yolo's own staging directory, so a vendor
  process could not create `synced` under it whatever it wanted to do — its absence in a jail is
  explained by the mount and proves nothing about the vendor's behavior.

The user-config sub-question of the fence's ruling is settled:

- ✅ <a id="OQ-ST2"></a><a id="PK-D1"></a>**[`PK-D1`](#PK-D1) ([`OQ-ST2`](#oq-st2) sub-question) — may a *user* add reserved children in
  their own config?** *Designer decision (2026-12-03, reversible by the owner; shipped, no code change).*
  **No user-config key for reserved skill children.** `reserved` and `reserved_notes` stay
  pack-declared only on the `skills` destination contribution (`packs/claude/pack.toml` declares
  `synced`), keeping one owner and one declaration channel per destination. A reserved child is a
  property of a tool's vendor-synced skills tree, not a per-user preference; a third-party agent
  pack declares its own `reserved` names, and a user's own skills belong in the conventional local
  pack. Rejected alternative: adding a user-config escape hatch naming raw destination paths or
  pack/destination pairs (duplicates the pack declaration channel for zero observed cases).

<a id="skills-collision"></a>

> [!WARNING]
> **A delivered-name collision between two packs is FATAL at `yolo check`, at `yolo host apply`
> and at a jail launch**, naming every affected destination, every contending entry, its display
> source path, and the concrete `yolo` CLI step for its kind
> ([pack-name clashes](#pack-name-clashes)): identical collisions across destinations collapse
> into one grouped refusal entry (`hostskills.GroupCollisions`, [`SCM-D1`](#SCM-D1)); two bare
> entries delivering one name → give one a namespace with the exact `yolo config set ...` command
> (`NamespaceStep`), remove one pack with `yolo pack remove <pack>`, or rename your own local
> skill ([`SCM-D2`](#SCM-D2)); two names that hyphenate alike → choose a different namespace; two
> packs of one namespace delivering one name → select only one, the source author's defect. Source
> paths show pack-relative slash paths (`skills/<name>`) for non-local packs instead of internal
> SHA cache paths, and `~`-shortened editable paths for local packs (`Pack.DisplaySourcePath`,
> [`SCM-D3`](#SCM-D3)). Two entries given one namespace word, or one `files` landing,
> are refused the same way. **yolo never renames anything to resolve a clash**, because no name
> may depend on what else is selected ([PN-D3](#PN-D3)). An intentional
> override and an accidental clash are the same declaration, so yolo cannot tell them apart and
> the user should. **Adoption preserves, declaration refuses** — migrating a user's pre-existing
> tree keeps both copies (`mine`, `mine-from-codex`), because those are two different situations.
>
> **The jail half is [`OQ-NC11`](../plans/notch-convergence.md#7-decision-ledger)** (ruled 2026-09-28 by
> parity). It is a launch pre-flight beside the agent-name one, so it refuses host-side before
> any container exists, on an attach too, with the host's message; it is not a boot failure
> inside a running jail. The jail composes through the host's layer plan and writer, so the
> remedy holds there: a pack's skills are called `<namespace>-<skill>` in a jail as at the host,
> and a wrapped plugin is delivered as the host delivers it. Both notches send each pack's skills
> to the same destinations, by one rule ([below](#skills-fanout-s4)).

<a id="skills-fanout-s4"></a>

> [!NOTE]
> **One rule decides where a pack's skills land, at both notches.** The jail and the host both
> resolve each skills contribution through `packload.ResolveDestinations`
> (`internal/packload/mergedest.go`), read per contribution as `packload.SkillRoutes`. The jail
> does not recompute a second fan-out. The unit is the contribution, not the pack: a pack that
> names two destinations keeps each source with its own. This is [`OQ-S4`](../plans/BACKLOG.md#OQ-S4),
> settled as a designer decision on 2026-12-21 and overturnable by the owner.
>
> - **A declared `into` is the whole delivery.** A contribution that names `into` on its `skills`
>   reaches that destination only, at the jail and at the host.
> - **An omitted `into` borrows.** A contribution that names no `into` (a zero-ceremony content
>   pack, or an addressed `agents = [...]` pack) reaches every destination the selected set declares
>   that its `agents` audience admits. An audience that names nothing admits every destination.
>   Audience filtering is the same at both notches: a destination whose `agent` the audience does
>   not name never receives the contribution. With no selected destination admitting it, the
>   contribution is inert.
> - **One unique destination needs no agent pack.** A declared `into` creates its destination
>   without an agent pack being selected. Two packs that declare the same `into` share one staging
>   target, and the fatal skill-name collision check still applies. When one of them is the agent
>   pack that owns the `into`, the shared target takes that agent's identity and `reserved` fence
>   whichever pack is listed first; `reserved` and `project_dirs` union across the packs.
> - **Built-in and workspace skills are not narrowed.** They still reach every declared destination,
>   with the `project_dirs` skip and the `reserved` fence applied as before.
> - **`yolo pack footprint` labels each destination.** A skills claim says `declared` when the
>   contribution names the destination itself, and a separate claim marks each `borrowed`
>   destination with the rule that delivers it. An agent slot (`agent` set) declares a destination
>   and delivers nothing, so it is not labelled. The footprint lists what the host and the jail
>   deliver, not only the final path.
>
> `internal/cli/run/packskillsdelivery_test.go` pins both notches on these rules, including explicit
> narrowing, audience-only borrowing, and the shapes where one pack has several contributions.

#### `briefing`

Prose concatenated into a briefing file, attributed to its pack. **The destination is
generated wholesale at every notch**, so a hand edit does not survive.

Six rules govern what a pack's prose and skills deliver. Code comments cite them as
"P1 (briefing defaults)" through "P6", so a bare `P1` never resolves to
[this doc's own principles](#principles) or to
[`agent-briefings.md`](agent-briefings.md#why-its-this-way)'s audience rows:

- <a id="briefing-p1"></a>**P1 (briefing defaults). One file, one reader.** yolo never ships a file
  as pack prose if an agent tool reads it as a repository's own instructions — today `AGENTS.md`,
  `CLAUDE.md` and `GEMINI.md`. Those files stay where they are, as the repository's; shipped prose
  lives [under `briefing/`](#briefing-directory).
- <a id="briefing-p2"></a>**P2 (briefing defaults). Silence means broadcast, in a manifest too.** A
  `briefing` or `skills` content contribution naming neither `into` nor `agents` reaches every
  destination of its kind in the selected pack set. It is the audience rule [P2](agent-briefings.md#ba-p2) made reachable
  from a `pack.json`.
- <a id="briefing-p3"></a>**P3 (briefing defaults). Declarations add; they never subtract.** A
  contribution governs the files it names, and nothing it declares about one file changes whether
  a different file is delivered.
- <a id="briefing-p4"></a>**P4 (briefing defaults). A named source is the only source.** A declared
  `from` that cannot be read delivers nothing. It never quietly delivers a different file.
- <a id="briefing-p5"></a>**P5 (briefing defaults). A destination accepts content; it never
  supplies it.** A contribution that declares a destination (`agent` + `into`) sources nothing,
  for `briefing`, `skills` and `files` alike.
- <a id="briefing-p6"></a>**P6 (briefing defaults). Every delivery is visible before the first
  launch**, the implicit ones included, and so is every conventional-looking file that is *not*
  delivered — the [lint listing](#briefing-lint-listing).

A contribution is one of two things, decided by `agent` alone:

| Written | What it is | Sources |
| :--- | :--- | :--- |
| `{kind:"briefing", agent:"claude", into:".claude/CLAUDE.md"}` | a **destination** — the file an agent reads, declared by the pack that owns that agent | **nothing**; `from` on one is refused, naming the addressed spelling ([P5 (briefing defaults)](#briefing-p5)) |
| `{kind:"briefing"}`, `{kind:"briefing", from:"…", agents:["pi"]}`, `{kind:"briefing", into:"…"}` | **content** — prose this pack ships | the files it governs (below) |

`agent` is the IDENTITY a destination declares for itself (the launcher command whose agent
reads it), declared by the pack that OWNS that name; nothing is derived from the pack's
`program` bins — the string is declared, carried, and compared literally. A
destination needs `into`. An `agent` beside `agents` with no `into` is refused with both readings
spelled — drop `agent` for content, or give it `into` for a destination — because P5 makes
`agent` mean "destination".

Content routes by **one of three answers**:

- **`agents`**, the AUDIENCE: only destinations whose owner declared a matching `agent`. The
  vocabulary is the SELECTED packs' agent names and nothing wider — naming an agent your `packs`
  do not provide is fatal at launch and at `yolo host apply`.
- **`into`**, a path. A content pack that hardcoded `.claude/CLAUDE.md` would be coupled to a fact
  only the claude pack can keep current, which is why `agents` exists. `into` and `agents` together
  are refused.
- **Neither**: a **broadcast** to every briefing destination the selected packs declare, the
  broadcasting pack's own included. That is what a pack with no manifest gets, and a manifest
  can say it too ([P2 (briefing defaults)](#briefing-p2)): `{"kind": "briefing"}` is valid. It
  names no agent, so it can never be an unmatched audience, and an agent pack selected later
  receives it with no edit. With no destination selected it is simply unused, never fatal.

<a id="briefing-governance"></a>**Each file has exactly ONE governing contribution**, and
declarations only ever ADD ([P3 (briefing defaults)](#briefing-p3)):

- <a id="briefing-r4"></a>A declared `from` names **exactly that one file**, anywhere in the pack.
  It is compared after `path.Clean`, so `./briefing/a.md` and `briefing/a.md` are one file
  (R4 (briefing defaults): governance keys on the *cleaned* pack-relative path, or two spellings
  of one file would read as two files with two governors). Every declared `from` also passes a
  lexical in-pack containment check before it is read.
- A content contribution that **omits `from`** governs every `briefing/*.md` that no other
  contribution names. That is how a pack narrows its whole convention in one line.
- A `briefing/` file that **nobody** names broadcasts implicitly.
- A destination governs nothing, so an agent pack's `{agent, into}` line never switches off its
  own pack's broadcast.

So `[[briefing]]` with `from = "files/pi-rules.md"` and `to = "pi/briefing"` beside a `briefing/`
directory delivers **both**: `pi-rules.md` to pi, and every `briefing/` file to every selected
agent's `briefing` slot. Naming `briefing/pi.md` the same way narrows that one file and leaves the
rest broadcasting. The order of the declarations never changes which files are delivered, or where.

**A shipped agent pack declares its agent identity once at pack scope (`agent = "<bin>"`),
declares its destinations as `[[exposes]]` slots, and addresses its own prose to its own agent
via `to`.** The claude and pi packs each ship one pointer — `briefing/claude.md` with
`to = "claude/briefing"` (`briefing/pi.md` with `to = "pi/briefing"` for pi) — and an addressed
`[[skills]]` line (`to = "claude/skills"`, `to = "pi/skills"`) for the `yolo-claude` or `yolo-pi`
skill it points at, because both are about that agent's own tools: named by no line it would
broadcast to every agent, and a content `into` narrows only at the host notch
([below](#briefing-non-goals)). `TestEveryAgentPackDeclaresItsBriefingIdentity` pins that each
shipped agent pack declares its pack-scope `agent`, exposes a `briefing` slot, and addresses only
its own agent's slots; `packs/releasedecode_test.go` guards the last-release decode boundary under
`guardNoRestageOnAttach` ([`SC-D4`](#SC-D4)). Legacy
`{agent, into}` destinations and `agents = [...]` selectors remain readable on user packs during
the compatibility window and are rewritten by `yolo pack migrate`.

**Two content contributions naming one source are refused**, naming both
([`OQ-PB5`](#oq-pb5)): the same cleaned `from`, or
both omitting it. Every legitimate shape already has a one-contribution spelling — one `agents`
list for several audiences, silence for all of them. The check is a sibling check
(`validateDuplicateContentSources`), so it runs on the strict decode, which is the launcher's and
`yolo pack lint`'s. The tolerant in-jail read folds a repeat instead, so each file is still
delivered once: the FIRST contribution governs, and when neither names an `into` their audiences
union, a broadcast absorbing any list.

**A declared source is the only source**
([P4 (briefing defaults)](#briefing-p4)). A `from` that is absent, a directory,
empty or whitespace-only delivers **nothing** from that contribution, and nothing else is read in
its place. The jail launch and `yolo host apply` both warn, naming the path, and the rest of the
pack set still composes. A `from` escaping the pack tree is refused outright. The old fallback chain,
`[from, AGENTS.md]`, is gone: it quietly delivered a different file than the one named.

One pack's files reach a destination as **one section**: its governed files, byte-wise by
pack-relative path, joined with one blank line, which is also the spacing between packs. A file
routed elsewhere is simply absent and does not split the section. `briefing_provenance: true`
heads each pack's section with one label, never one per file. The jail
(`jailcontent.ComposePackBriefings`) and the host (`entrypoint.ComposeHostBriefings`) produce the
same bytes for every pack set that declares no `describes` (below), pinned against each other
by [`briefingparity_test.go`](../../internal/cli/run/briefingparity_test.go).

<a id="briefing-describes"></a>**A content contribution may say what its prose is about**, with
`describes`: the kinds of its own pack's contributions the files it governs explain, delivered
only where every named kind applies ([BB-D69](../design/boundary-broker.md#BB-D69)). The github
pack's `{"kind": "briefing", "from": "briefing/gh.md", "describes": ["intercept"]}` is the
shipped case: the file explains the jail's `gh` forwarder, so `yolo host apply` leaves it out of
every destination in a real home, where `gh` is the user's own, and names it once in its notch
line; a jail delivers it as before. The field names a kind, never a notch ([§6c](#batch-6c)),
and whether the kind applies at the host is decided for the pack's own contributions of it, by
the outcome the apply's notch line prints for each: prose about a loophole with no doorway at
the host is withheld, though a loophole with one is delivered at launch. A pack whose every file
in a destination it only borrowed is withheld is not that destination's owner at the host.
A `skills` content contribution takes `describes` with the same meaning
([BD-D3](agent-briefings.md#BD-D3)): the git and github packs' `yolo-git` and
`yolo-gh` skills declare `describes = ["intercept"]`, so `yolo host apply` composes neither tree
into a real home's skills directory and names it in the same notch line
(`github: skills/ describes intercept`). `describes` is refused off briefing and skills content,
on a destination, naming `briefing`, and, on the strict path only, naming an unknown kind or one
the manifest does not declare. `yolo pack lint` names the gate on the file's or tree's delivery
line.

<a id="warns-above-chars"></a>**A briefing destination may say how long a file its agent warns
about is**, with `warns_above_chars`, a positive integer of characters
([BD-D9](agent-briefings.md#BD-D9)). When the destination's composed file is longer, the launch
prints one warning line naming the file, its largest parts and the next step; it never refuses
and never trims ([the size line](agent-briefings.md#budgets-and-the-size-line)). Only a measured
value is declared: the claude pack's `.claude/CLAUDE.md` carries Claude Code's 40,000 and no other
shipped pack declares one ([BD-D10](agent-briefings.md#BD-D10);
`TestOnlyTheClaudePackDeclaresAMeasuredBriefingLimit`). It is refused on a briefing entry
without `into`, on any other kind, and at zero or below, each naming the fix; the semantics
are `packdecl.Contribution.WarnsAboveChars`'s doc comment. v0.17.1 does not know the field and
skips the whole destination, a break `knownReleaseBreaks` lists with its attach guard.

<a id="the-shipped-pack-prose-budget"></a>**A shipped pack's always-loaded prose is a pointer**
([BD-D2](agent-briefings.md#BD-D2), [BD-D4](agent-briefings.md#BD-D4)): at most 250 bytes per
destination it reaches, saying what the pack changes and which of the pack's own skills holds the
rest, and each of a shipped pack's skills has a `description` of at most 200 bytes. The manual
itself is a skill the pack ships under `skills/yolo-<subject>/`, a prefix that keeps it clear of
a user's own skill of the plain name. `TestEveryShippedPacksProseFitsItsBudgetPerDestination` and
`TestEveryShippedPacksSkillDescriptionFitsItsBudget` hold both, and their failures name moving
text into the skill. **The budget binds shipped packs only**: a local or fetched pack's prose is
the user's, and yolo composes it whole, in the user block, at both notches
(`TestAUserPacksLongProseIsComposedWhole`; [the two blocks](agent-briefings.md#what-a-composed-briefing-contains)).

<a id="briefing-lint-listing"></a>**`yolo pack lint` lists every delivery before any launch**
([P6 (briefing defaults)](#briefing-p6)). Under a `delivers:` header it prints each `briefing`
file and `skills` tree the pack delivers and where it goes, from the same `GovernedSources` answer
the notches use (deliberately not from the footprint, which feeds the launch banners). An implicit
delivery reads `every agent (implicit broadcast)`, a `{"kind": "briefing"}` with no route reads
`every agent (declared broadcast)`, and a declared one names the `contributes[i]` line that routes
it. Lint takes one pack and no config, so it cannot resolve "every agent" into names; the resolved
list is `yolo host apply`'s and the launch banner's to print. It then names, one info line each,
every conventional-looking file it will **not** ship: a root `AGENTS.md`, `CLAUDE.md` or
`GEMINI.md` (the repository's own instructions — info, not a warning, because not shipping it is
correct), and a subdirectory or non-`*.md` file inside `briefing/`. Its advisory on a content
`into` that an agent pack already declares says that dropping the line **widens** delivery back to
the broadcast.

`yolo pack init` scaffolds `briefing/<pack>.md` — or `briefing/prose.md` when the directory's own
name is a reserved basename, so the scaffold never fails its own lint — and keeps its advice on
addressed contributions in the scaffold's `README.md`, which ships nowhere.

<a id="briefing-non-goals"></a>What the briefing rules deliberately do **not** do:

- **`files` does not broadcast.** Its destinations are typed slots, and "every agent" has no
  meaning for one, so a `files` contribution still names `into` or `agents`.
- **A filename never addresses.** `briefing/claude.md` reaches every agent like any other file;
  audience is a manifest field, never an implicit rule read from a name.
- **No per-file consumer toggle and no fetch-origin rule** ([`OQ-PB4`](#oq-pb4)). Selecting a pack
  is the consent for its prose, as for every other kind.
- **The severity of a mistyped `from`** stays a warning here; whether it should refuse belongs to
  [`stringly-typed-references-principle.md`](stringly-typed-references-principle.md).

> [!NOTE]
> **A content `into` narrows at the host notch only**, for `briefing` and `skills` alike.
> `ResolveDestinations` sends a content `{"into": ".claude/CLAUDE.md"}` there and nowhere else, so
> a declaration is never widened into every other agent's directory. A jail carries no `into` for
> pack content and composes it into every destination, as a broadcast. `ResolveDestinations`
> records the asymmetry as deliberate. Name an audience with `agents` to narrow at both notches.

> [!NOTE]
> **`describes` withholds at the host notch only.** The jail composer does not read it
> (`run.packBriefingProses`), because every kind a shipped pack describes applies in a jail. At
> the host the answer is the pack's contribution's, the one `yolo host apply`'s notch line
> prints, so prose about a loophole with no doorway there is withheld while prose about a plain
> env var is delivered. `yolo pack lint`, which has no pack set, settles only a kind no host
> verb delivers in any shape ([BB-D69](../design/boundary-broker.md#BB-D69)).

`after: "host:<path>"` prepends the user's own briefing at that host path ahead of the
composed content, so the user's own file still outranks the pack's. `yolo host apply` honors it
the same way when the path names the user's own file, and skips it when the path names a
destination the apply composes — every shipped agent pack's `after` names its own `into` — or a
file the briefing record lists as yolo's, whether by its path or as the same file through a link
(`entrypoint.hostBriefingOverlay`).

> [!WARNING]
> **"The user's own" is CHECKED, not assumed.** Once a machine has run `yolo apply --at
> host`, that same path holds yolo's own composition — so the jail prepended every pack's
> prose and then composed the same packs again, and each pack arrived twice. The run pipeline
> asks `entrypoint.GeneratedHostBriefings`: ownership is proved from
> `host-briefing-manifest.json`, never inferred from content, and it fails OPEN so an absent
> record still prepends.

The first apply into a destination the user wrote is CONFIRMED, once, and fails closed on a
non-interactive stdin — taking wholesale ownership of a file the user wrote is a one-way
door. Their prose is MOVED into the conventional local pack, as
`~/.config/yolo-jail/local/briefing/local.md`, from which yolo composes it back into every
destination, so their instructions keep reaching their agents. To add personal prose, edit the
local pack, not the destination. Dropping the last contributing pack **archives** the
destination rather than leaving a generated file with no owner; nothing is ever deleted.

<a id="local-pack-briefing-move"></a>**The local pack's legacy `AGENTS.md` is moved by yolo,
because yolo chose that location.** An earlier yolo migrated adopted prose to the local pack's
root `AGENTS.md`, which is no longer read ([P1 (briefing defaults)](#briefing-p1)). The first step
of the `briefing` kind in `yolo host apply` (`entrypoint.MoveLegacyLocalPackBriefing`) moves it to
the same `briefing/local.md` the adoption writes — one name for both writers, so the two never
race into two files whose join order the user did not choose — and says so. Each case is chosen
so that nothing of the user's is lost or chosen between:

- **Nothing to move** — absent, a directory, or a dangling link: silent, since none of them ever
  delivered prose.
- **The target name is taken** — refused, naming both files. The one exception is the same file
  under both names, which is what an interrupted move leaves; that is finished.
- **A symlink** — refused, naming both files, since renaming it one directory deeper would break a
  relative link and rewriting the user's link is not yolo's to do.
- **The local `pack.json` still names `AGENTS.md` in a briefing `from`** — refused: governance
  never reads a reserved `from`, so the moved file would be named by no declaration and broadcast
  to every agent instead of the audience that `from` routed it to. Such a `from` is a manifest
  problem ([OQ-PB2](#oq-pb2)), so `yolo host apply` refuses the local pack before this step,
  with the launch's own words and nothing written
  ([NS-D14](#ns-d14)). The move's
  refusal, which names the edit to `briefing/local.md`, stays as the function's own guard.
- Otherwise it moves **without clobbering**: a hard link then an unlink, so a file created at the
  target between the check and the move is never replaced. Only a filesystem without hard links
  falls back to a rename, behind the earlier existence check. A dry run reports `would move` and
  writes nothing.

A refused move **stops the briefing kind before it composes**: composing without the local pack's
prose would regenerate every destination without the user's own instructions, and could archive a
destination the local pack was the only contributor to. A third-party pack's `AGENTS.md` is its
author's to move; nothing touches one.

#### `files`

An opaque tree the pack owns outright, bind-mounted `:ro` at `into` in the jail. `from` is
required and honored **on a contribution**: there is no conventional location for an opaque tree,
so the declaration is the only thing that can name it. A **built tree** names an upstream `source`
in place of `from`: a patched extension, with a `patches` series or a `patch_branch`
([`pi-extensions.md` §4](pi-extensions.md#4-the-declaration)), or an unmodified
extension, with none, from a git address or `npm:<name>[@<spec>]` and an optional `fallback`
([`pi-extension-store-builds.md`](pi-extension-store-builds.md#the-declaration)).
yolo builds it on the host in a sealed capture jail and mounts a per-launch copy at `into`. The source bound is the pack's **staged**
tree, so `packstage`'s escaping-symlink refusal has already run on it — `files` is not a
channel around it.

<a id="the-exec-bit"></a>**The exec bit.** A `files` source's exec bit is preserved on every
delivery path: the jail's mount (a tree bound from the staged pack, or a per-launch copy when contributions
share or nest a root), the macos-user home overlay, `yolo host apply` and a built tree's copy. It is
the only part of a pack file's mode that is carried: a file from the pack's own tree is `0755` or
`0644` in a jail and `0555` or `0444` at the host, read-only there in place of the jail's `:ro`, and
never group- or world-writable. There is no `mode` or `executable` key, because nothing needs one: `chmod +x` the
file in the pack. Each route keeps the bit as follows:

| Route | Where the bit comes from |
| :--- | :--- |
| A pack selected by path | the file's own mode, which `packstage` carries |
| A git pack fetched by `yolo pack install` | the committed mode (`100755`), which a checkout restores even under `core.fileMode=false`; on a filesystem without modes, commit it with `git update-index --chmod=+x` |
| A shipped (embedded) pack | `packs/executables.txt`, because `embed.FS` cannot carry a mode; a test fails when that list and the repository's modes disagree |
| A built tree | the build's own output modes, kept by its capture and per-launch copy |

`yolo pack lint` and `yolo pack footprint` list a pack's executable files under an
`executables` claim that names this guarantee. This is an implementation decision of 2026-10-17,
made in place of a declarative `mode` key, which every route above made unnecessary.

<a id="slots-and-contributions"></a>

### Slots (`[[exposes]]`) and slot addressing (`to`)

A `kind` names a **contribution** — what a pack supplies. A **slot** (`[[exposes]]`) is what an
agent pack **accepts** — the opposite role, so it is a second top-level axis rather than a
contribution kind ([`OQ-D1`](#OQ-D1)). The split reaches `briefing`, `skills`, and `files`
([`OQ-D3`](#OQ-D3)), retiring the `agent` vs. `agents` singular/plural flag that previously
overloaded destinations onto contributions (graduated here from `slots-and-contributions.md` on
2026-12-03; unit tests pin every slice across `internal/packdecl`, `internal/packload`,
`internal/packoverlay`, `internal/packmigrate`, `internal/agentcfg/manifest`, `internal/render`,
`internal/basehome`, `internal/hostskills`, `internal/entrypoint`, `internal/cli`,
`internal/cli/run`, and `internal/cli/check`; no interactive agent session was run, and
[`pi-pack-extensions.md`](../design/pi-pack-extensions.md) Slice 4 remains separate follow-up
work).

| Written | What it is | Fields |
| :--- | :--- | :--- |
| `agent = "pi"` + `[[exposes]]` `{name = "packages", into = ".pi/agent/yolo-packs", accepts = "tree"}` | a **slot** — what this agent pack accepts and where it lands | pack-scope `agent`, plus `name`, `into`, `accepts` (`"briefing"`, `"skills"`, or `"tree"`; omitted on reserved `briefing`/`skills` slots), and receiver-owned slot metadata (`after`, `warns_above_chars`, `project_dirs`, `reserved`, `reserved_notes`, `expects`, `register`) |
| `[[files]]` `{to = "pi/packages", from = "files/pi"}` | a **contribution** — this pack's tree, addressed to `<agent>/<slot>` | `to` (scalar or non-empty list) + `from`, and no `into` |

**Pack-scope `agent` identity ([`OQ-D5`](#OQ-D5), [`SC-D3`](#SC-D3)).** Core knows an "agent"
only insofar as it identifies a config target. A pack provides **0 or 1** agents and declares
`agent = "<bin>"` once at top level, never derived from `program.bin` or the pack slug. A pack's
`[[exposes]]` entries, `config` surfaces (`Surface.Agent`), `[[instructions]]` entries
(`Instructions.Agent`), and `autonomy` posture config patches inherit that identity; naming a
different `agent` on any of them is refused on the strict authoring path. Core's own surfaces
(`mise/config` in `agentcfg.BuiltinManifest` and `user/<slug>` for host files) belong to no pack
and keep explicit owners, and addresses (`config-overlay`/`config-list` `surface`, and `to`) keep
naming their target explicitly. Declaring `[[exposes]]` on a pack with no `agent` is refused on
the authoring/strict path (and not refused on `DecodeTolerant`).

**Addressing by agent, never pack slug ([`OQ-D2`](#OQ-D2), [`SC-D5`](#SC-D5)).** Contributions
address slots by `<agent>/<slot>` using the agent's `bin` name, so content packs survive swapping
which pack supplies that agent; two selected packs claiming the same `agent` remain a fatal
`AgentNameCollisions` error. `to` accepts either a single slot address string or a non-empty list
of addresses, decoded as N deliveries of one source (matching `agents = [...]` without repeating
`from`, which [`OQ-PB5`](#oq-pb5) forbids for briefings). Empty `to = []`, duplicate addresses in
one `to` list, `to` paired with `into`, and `to` paired with `agents` are refused on the strict
path (duplicate `to` entries are deduplicated on `DecodeTolerant`). Omitting `to` on `briefing`
or `skills` is the broadcast spelling, resolving to every selected agent's kind-named slot
([`SC-D2`](#SC-D2)); on `files`, omitting `to` requires `into` (path-addressed).

**Closed `accepts` vocabulary and reserved slot names ([`SC-D1`](#SC-D1), [`SC-D2`](#SC-D2)).**
`accepts` is a closed compatibility-check vocabulary (`"briefing"`, `"skills"`, `"tree"`,
`internal/packdecl/slots.go`); combining stays on the `kind` (`Combine`). The slot names
`briefing` and `skills` are reserved: they inherit their kind's shape (omitting `accepts` is valid
and writing a mismatched `accepts` is refused), while non-reserved slots require `accepts`. An
unknown `accepts` value is refused on the strict authoring path and skipped with a skew note on
`DecodeTolerant` (mirroring `unknownViaSkip`).

**Four-way `to` resolution severity ([`SC-D6`](#SC-D6)).** Resolving `to = "<agent>/<slot>"`
against the selected packs has four outcomes:

1. **Malformed `to` syntax** (missing `/`, empty segment, extra `/`, whitespace): **fatal** at
   authoring/strict load (`yolo pack lint` included).
2. **Unknown `<agent>`** (no selected pack provides `<agent>`): **skipped and disclosed**
   (`packload.AgentAudienceSkips` — `[SKIP]` in `yolo check`, skip disclosure at launch and
   `yolo host apply`, naming `yolo pack add <provider>` when a shipped pack provides it); never
   fatal and never checked at `yolo pack lint` (bound by the owner's 2026-10-31
   [FS-D6](#FS-D6) ruling).
3. **Known `<agent>`, no such `<slot>`**: **reported (non-fatal)** at launch pre-flight,
   `yolo host apply`, and `yolo check`, naming the slots `<agent>` exposes.
4. **Known `<agent>` and `<slot>`, incompatible `accepts` shape**: **fatal** at launch
   pre-flight, `yolo host apply`, and `yolo check`, naming the slot, what it accepts, and the
   kind sent.

**Notch applicability.** Because a slot is not a `packdecl.Kind`, `internal/render/fieldset.go`
tracks slot-axis applicability (`HonorsSlots` / `RefuseSlot`) alongside `Kind` so host, guest,
and jail censuses classify `exposes` explicitly rather than losing refusal-by-name.

**Migration and compatibility window ([`SC-D4`](#SC-D4)).** All eight shipped agent packs (`agy`,
`claude`, `codex`, `copilot`, `muse-code`, `omp`, `opencode`, `pi`) declare top-level `agent`,
`[[exposes]]`, and `to`, with their last-release decode breaks recorded in
`packs/releasedecode_test.go` under `guardNoRestageOnAttach`. Legacy `{agent, into}` destinations
and `agents = [...]` selectors remain readable on user packs during the compatibility window and
are rewritten to `agent`, `[[exposes]]`, and `to` by `yolo pack migrate`
(`internal/packmigrate/slotspelling.go`). Declaring the same slot in both `[[exposes]]` and a
legacy `{agent, into}` entry in one pack is refused on the strict path; on `DecodeTolerant`,
`[[exposes]]` wins and the shadowed legacy destination is skipped with a skew note so nothing is
delivered twice.

A slot ships nothing, so it makes no mount and writes no file; a `files` contribution addressed to
it lands in a **subdirectory of the slot named for the contributing pack** —
`.pi/agent/yolo-packs/<pack>` — at **both notches**, through one resolver
([`packload.SlotLanding`](../../internal/packload/mergedest.go),
[`alias-root layout`](#slots-alias-root)). Two facts follow, and both are
the reason the layout is what it is: many packs can address one slot without a
sole-ownership collision, and nothing is ever delivered AT the slot root, where the owner's own
tree and every other contributor's live. A tree bound at the root with addressed trees nested
inside it is the nested-mount conflict `files` was reshaped to remove
([`OQ-4`](../design/pi-pack-extensions.md#10-decision-ledger)/[`OQ-6`](../design/pi-pack-extensions.md#10-decision-ledger)).

> [!WARNING]
> **Unique slot `name` per agent pack, and at most one addressed `files` tree per pack per slot**
> ([`SC-D7`](#SC-D7)). An agent pack may expose as many uniquely named `[[exposes]]` slots as it
> needs (duplicate slot names within one pack are a strict load error; not refused on
> `DecodeTolerant`; distinct slot names sharing `into` are allowed at schema time and resolved
> collisions are caught by `PackDestConflicts`). On the sender side, two `[[files]]` trees from
> one pack targeting the same slot resolve to one `<slot>/<pack>` directory — which the jail
> cannot mount twice and the host would merge in silence — so a second tree from one pack to one
> slot is a load error (remedy: one `from` directory holding both trees). `briefing` and `skills`
> keep allowing multiple contributions per pack to one slot.

**A slot may REGISTER the trees that land in it**, with `register = { surface = "<agent>/<name>",
path = "<pointer>" }`. For each tree delivered there, core appends `~/<landing>` to that array as a
`config-list` entry of the CONTRIBUTING pack, so the entry sits beside the user's own, is captured
per entry in a jail, is recorded as inserted at the host, and leaves when its pack is dropped or
`yolo host apply --revert` runs. `surface` must be one the slot's own pack declares (anything else
is a manifest problem), `path` takes config-list's pointer rules, and an optional `entry` template
replaces the default `~/{landing}`, holding `{landing}` and no other token. `expects` names the
top-level entries a well-formed tree holds, and a tree holding none of them is warned about by
`pack lint`, `pack footprint` and `yolo check`, never refused; when `expects` names `skills`,
`pack lint` also notes a tree holding a `skills/` folder, whose skills reach that one agent, while
the `skills` kind reaches every agent. Both fields are a tree slot's alone. A tree whose `from` is
not in the staged pack (a typo, or an only/exclude filter that dropped it) is neither mounted nor
listed. The landing is spelled with the pack's name in `packs` at both notches, even in a jail,
which otherwise names a configured pack by its staged directory.
`packs/pi` is the one user of `register`: its `[[exposes]]` slot `packages` at
`.pi/agent/yolo-packs` registers into `pi/settings` `/packages`, because pi loads a listed folder
as a package, every file in its `extensions/`, `themes/` and `prompts/` with no list, so a pack
gives pi one `[[files]]` with `to = "pi/packages"` and `from = "<folder>"`
([pi packages](#pi-packages), [`registration.go`](../../internal/packload/registration.go)).
`packs/agy` is the second shipped tree slot: `[[exposes]]` `{name = "agents", accepts = "tree",
into = ".gemini/config/agents", expects = ["agent.md"]}` ([`FS-D3`](#FS-D3), [`FS-D7`](#FS-D7)).

The join lives in destination borrowing rather than in either notch's renderer, which is why the
host and the jail cannot drift apart again ([`filesslotparity_test.go`](../../internal/cli/run/filesslotparity_test.go)
pins the two against each other, and `pack lint`/`footprint` name the address and the
subdirectory in the claim's target).

<a id="foreign-parent-delivery"></a>
#### Foreign-parent delivery, the `agy` agents slot, and the `bootDarwin` layout stop

A path-addressed `[[files]]` entry (or `home/` file) whose destination lies inside a dot-directory
that another pack declares as `[[state]]` is addressing an agent by a path it does not own
([`FS-D2`](#FS-D2)). When the owning pack is **selected**, nested delivery works on every backend
and stays legal. When the owning pack is **not selected**, the shape leaks stray directories into
jails that do not select that agent — and on pre-slice-12a macOS-user shared account homes,
bricked later launches that did.

- **Address the agent's slot instead ([`FS-D1`](#FS-D1)–[`FS-D3`](#FS-D3), [`FS-D6`](#FS-D6),
  [`FS-D7`](#FS-D7)).** A content pack ships Antigravity subagent definitions via
  `[[files]] to = "agy/agents"`, landing at `.gemini/config/agents/<pack>` through `SlotLanding`
  when `agy` is selected and skipped with a disclosure (`packload.AgentAudienceSkips`) when it is
  not. `packs/agy/pack.toml` declares the `agents` tree slot (`expects = ["agent.md"]`).
- <a id="agy-agents-slot-probe"></a>**Unmeasured live `agy` `/agents` probe ([`FS-D7`](#FS-D7)).**
  Google's Antigravity CLI docs specify `~/.gemini/config/agents/{agent_name}/agent.md`, matching
  `<slot>/<pack>/agent.md` (Branch A, shipped with no new manifest field). Because no automated
  test may start an agent, one manual check on a live `agy` install remains unmeasured: create
  `~/.gemini/config/agents/probe-pack/agent.md` (`name: probe-by-frontmatter`),
  `probe-pack/probe-nested/agent.md` (`name: probe-nested`), and `probe-pack/probe-flat.md`
  (`name: probe-flat`), start `agy`, open `/agents`, read **Available Agents**, and delete
  `probe-pack`. If it lists `probe-by-frontmatter`, Branch A is confirmed; if it lists
  `probe-pack` (directory-name precedence), the pre-specified Branch B follow-up adds
  `as = "<name>"` on addressed `[[files]]` (single path component, refused on collision via
  `PackDestConflicts`); if it lists `probe-nested` or `probe-flat`, Branch C allows multiple
  agents per tree and drops `expects`.
- **Foreign-parent warning ([`FS-D5`](#FS-D5), [`FS-D8`](#FS-D8)).**
  `packload.ForeignParentDeliveries` ([`foreignparent.go`](../../internal/packload/foreignparent.go))
  flags any path-addressed `files` destination (including `home/` files) inside a dot-directory
  that a shipped, unselected pack declares as `[[state]]`. `when_pack`-gated entries for
  unselected packs, nested deliveries under a selected pack's state, and dot-directories no known
  pack claims (such as `~/.tmux/plugins`) are excluded. Four readers report it as **advice only**
  (exit 0, reserving and refusing nothing — no breach of [`OQ-BH14`](jail-home.md#oq-bh14)):
  `yolo pack lint` prints a `note`, and `yolo check` (Packs section), launch pre-flight
  (`warnForeignParents` in [`unmatchedaudience.go`](../../internal/cli/run/unmatchedaudience.go)),
  and `yolo host apply` print a warning naming the owner's `to = "<agent>/<slot>"` target when a
  tree slot holds the destination. `muse-planner` (delivering into `~/.pi/agent` via `home/`) is
  recorded as the one shipped exception in
  `TestNoShippedPackDeliversFilesIntoAnotherShippedPacksState`.
- **macOS-user layout stop and per-path refusal ([`FS-D4`](#FS-D4), [`FS-D9`](#FS-D9)–[`FS-D11`](#FS-D11)).**
  On `bootDarwin` (both `seatbelt-self` and `seatbelt-yolo-account`), a `darwin_home_layout`
  failure stops the bootstrap immediately (`runSteps` in
  [`bootsteps.go`](../../internal/entrypoint/bootsteps.go), ending with `darwinLayoutStopLine`)
  because every later step writes into the home it lays, narrowing
  [`A12`](jail-home.md#why-its-this-way) for that one step on `bootDarwin` only; container boots
  keep the report-every-problem rule. Per-path layout refusal remedies (`FS-D4`) are satisfied for
  every live launch by `occupiedWorkspaceHomeError` (`MMP-D25`,
  [`darwinhomelayout.go`](../../internal/entrypoint/darwinhomelayout.go)), and shared-account-home
  overlay reclaim ([`FS-D9`](#FS-D9)) and `/Users/_yolojail` dangling-link housekeeping
  ([`FS-D11`](#FS-D11)) are retired.

Sole ownership is enforced before the container starts: two contributions claiming one
`into` are refused at launch, naming both packs, rather than reaching podman as a "duplicate
mount destination" error that names neither.

> [!WARNING]
> **`files` is deliberately NOT deduplicated the way `skills` and `briefing` are.** Those
> two emit one bind per contribution over content the assembler had *already* merged, so
> deduplicating per destination was the fix. A second `files` claimant on one path is a
> genuine sole-ownership violation, so it stays a pre-flight refusal naming both packs —
> deduping there would let one pack's content shadow another's. Same podman symptom,
> opposite correct response.

A `files` claim is a `:ro` mount over its whole destination, so a surface the entrypoint
must write beneath that path would hit a read-only filesystem. That is caught in pre-flight,
before the container exists, with the remedy (narrow the `into`) — it used to refuse the
boot with an error naming the *surface* rather than the claim that shadowed it, and usually
cross-pack, so neither author could see it.

On Apple Container a `files` contribution naming one FILE is copied into the jail home instead
of mounted. That is a choice, not a limitation: a single regular-file bind was measured to
arrive and honor `:ro` on `container` 1.1.0, and the copy is kept because it works on every
version with no version gate to get wrong
([`composed-file-permissions.md`](composed-file-permissions.md#why-0o444-is-not-a-posture),
`run.acMaterialize`). A directory is mounted on both backends. **At the HOST notch the tree is WRITTEN, not bound** — `yolo host apply` copies it
into the real `$HOME` against an ownership record shared with skill delivery: it writes only
paths that record says are yolo's, archives the previous copy into the kind's own archive
bucket before replacing one, and **fails closed** — a render that cannot prove ownership
refuses and touches nothing
([`applyhostfiles.go`](../../internal/cli/applyhostfiles.go),
[`render.HostFields`](../../internal/render/fieldset.go)). It used to be refused there, on the
grounds that a bind mount means nothing off-container — true of the mechanism and false of the
intent, since a pack that owns `~/.claude/file-suggestion.sh` means *this file is mine to
maintain*. That changed on 2026-08-02; **ownership does not carry over**, which is the one
asymmetry the host copy keeps.

<a id="host-files-converge"></a>**The host copy converges.** A path a pack's render wrote on an
earlier apply, and which the pack no longer ships (a removed or renamed file, or every file under
a directory contribution whose `into` moved), leaves the home on the next apply of that pack,
whether an explicit `yolo host apply --assert` or the apply gate of `yolo host -- <agent>`
([`hostfilesretire.go`](../../internal/entrypoint/hostfilesretire.go)). The jail needs no such
pass: it binds only the current set, and the workspace-overlay mountpoints a dropped
contribution leaves are retired and disclosed at launch by their own record (`preparePackFiles`,
`8c85066b2`). The evidence is the
same ownership record, which now also keeps the digest of the bytes each render wrote:

- **Unchanged since yolo wrote it**: removed.
- **Changed by the user, or no longer a regular file**: left in place, and named with the pack
  that used to ship it and the `rm` that removes it. It is named again on every apply and every
  launch until the user decides.
- **Recorded before the record kept digests** (any path an apply from an earlier version
  wrote): yolo wrote it, but cannot prove it unchanged. It is archived into the kind's archive
  bucket while it still has the read-only mode the render gives every file, and the line says
  where to `mv` it back. Once its mode has changed it is left in place and named, as above.

**What each entry point prints.** `yolo host apply` prints one line per retired path under the
pack's `<pack>/files` heading: `removed (the pack no longer ships it)`, `removed (… archived to
<path> — mv it back if it was yours)`, or `left in place: … remove it with rm <path> …`. A dry
run prints `would remove (…)`. A path left in place is not counted as in sync; the verdict names
it instead (`N files a pack no longer ships are still in your home, not removed (above)`). The
launch gate of `yolo host -- <agent>` prints the same results as
`yolo host: <pack>/files ~/<path>: <action>` lines: after `synchronized host configuration` when
its apply ran, and on their own when there was nothing to apply but a path was left in place.

A path the pack still declares is never retired, including everything under a contribution whose
source is missing this run, and nothing under the pack's `skills` destinations is touched. A file
yolo has no record of writing is never touched. An emptied directory is removed only inside a
retired DIRECTORY contribution's old `into` (that root included, nothing above it), stopping at
a directory that is not empty, one the pack still delivers into, a symbolic link, or one directly
under the home. A single-file contribution's parent is never removed, and neither is a directory
whose record predates the field that bounds the sweep. A directory contribution that becomes a
file at the same `into` converges: the old tree and its directory go, and the file renders. A
pack removed from `packs` is the other axis, and keeps its confirmed pass
([retiring a dropped pack's host output](#retiring-a-dropped-packs-host-output)). A host
session home links the agent's directories from the real home, so the session sees the
converged home.

##### <a id="pi-packages"></a>pi packages: the one registering slot

A content pack reaches pi with one entry and no pi path:
`{"kind": "files", "agents": ["pi"], "from": "files/pi"}`. `packs/pi` declares the slot it lands
in, at `.pi/agent/yolo-packs`, with `register` naming `pi/settings` and `/packages`, and core lists
each landed tree in pi's `packages` setting. Terms used here:

- A **slot** is a `files` declaration with `agent` + `into` and no `from`; an **addressed tree** is
  one with `agents` + `from` and no `into`; its **landing** is the home-relative `<slot>/<pack>`
  path it is delivered at ([the table above](#files)).
- A **local pi package** is an entry in pi's `packages` setting that is a path rather than `npm:`
  or `git:`. pi loads it where it is and never installs or updates it.
- A **registration** *(a term coined by the design this section graduated from)* is the
  `packages` entry core appends for one landed tree.

<a id="pi-what-loads"></a>**What pi loads, from where.** Read from pi's own package manager
(`@earendil-works/pi-coding-agent`; the function names are pi's), and the local-package rows
MEASURED once against pi 0.99.2 by running pi's resolver offline over scratch packages with no
agent session:

| Where | What pi does with it |
| :--- | :--- |
| A top-level `.ts`/`.js` file in `~/.pi/agent/extensions/` | Loads it as one extension, automatically (`collectAutoExtensionEntries`) |
| A subdirectory of `~/.pi/agent/extensions/` | Loads only what it declares: the `pi.extensions` list in its `package.json`, resolved as **exact paths with no globs**, or else its `index.ts`/`index.js`. With neither it loads **nothing** (`resolveExtensionEntries`) |
| `~/.pi/agent/themes/*.json`, `~/.pi/agent/prompts/*.md` | Loads each top-level file, automatically |
| Settings arrays `extensions`, `themes`, `skills`, `prompts` | Plain entries add files or directories; pattern entries (`!x`, `+x`, `-x`, globs) only filter what plain entries found (`resolveLocalEntries`) |
| A `packages` entry that is a local path | Loaded in place, never installed or updated. A path that does not exist is **skipped silently**; the same path listed twice resolves once (`resolveLocalExtensionSource`) |
| A package whose `package.json` has a `pi` key | Loads **only** the resource arrays that key lists, globs allowed. A type it does not list loads nothing, even if its conventional folder exists (`collectPackageResources`, `readPiManifest`) |
| A package with no `pi` key | Loads each conventional folder that exists: `extensions/` (every top-level file), `themes/`, `skills/`, `prompts/`, with no list |
| A local package with neither a `pi` key nor a conventional folder | Loads the directory itself as one extension, which fails without an index |

That table is why the slot is where it is. A tree landed under `~/.pi/agent/extensions/<pack>/`
is a subdirectory, which loads nothing without a hand-written manifest naming every file; a
local package with conventional folders loads everything with no list. Extensions load through
jiti with pi's own modules aliased, so one importing only `@earendil-works/*` and `node:*` needs no
`node_modules` and loads from read-only files. `pi update --extensions` touches only `npm:` and
`git:` sources, so a registered tree never fetches. Not run: loading an extension through jiti, and
`~` expansion in a user setting; both are read from source.

> [!WARNING]
> **A tree that ships a `package.json` must give it no `pi` key, or list every type it ships.**
> A `pi` key switches every conventional folder off, so a manifest listing only `extensions`
> silently drops the tree's themes and prompts.

<a id="pi-registration"></a>**What core does.** For every addressed tree that lands in a slot
declaring `register`, `packload.Registrations` computes one entry, `~/<landing>` unless the slot
spells an `entry` template, through the same matcher delivery uses (`matchedDestinations`, which
destination borrowing reads too), so a tree is never listed where it was not delivered.
`packoverlay.Collect` places each as a `config-list` entry **of the contributing pack**, ahead of
that pack's own lists, and it folds as a hand-written one does: pack order, first occurrence wins,
per-entry capture in a jail, the inserted-entries record at the host. Every render reaches it
through `Collect` (the jail boot, `yolo host apply`, `config render`, `config ls`), so no notch has
a call of its own. Core knows a slot, a surface, a pointer and a template, and nothing about pi.
In a jail the tree is mounted `:ro` at the landing; at the host destination borrowing writes it at
the real home's landing and the entry is inserted into the real `~/.pi/agent/settings.json` under
the `rmw` record. `yolo features` lists `registered-files-slots`, since a yolo without the field
skips a slot that declares it.

<a id="pi-registration-cases"></a>**Behavior in every case:**

| Case | Behavior |
| :--- | :--- |
| No pack addresses pi | Nothing is mounted or registered; `settings.json` is unchanged |
| A tree lands and registers | pi loads every extension, theme and prompt in it as a user-scope package; no project trust is involved |
| Two packs address pi | Two landings and two entries, in pack order. A clash in what they register (a command, tool or theme name) is pi's to resolve. UNVERIFIED how pi resolves it |
| A tree holding none of `expects` | `pack lint`, `pack footprint` and `yolo check` warn, naming the tree and the expected names; it still lands and registers ([`PR-D4`](#pr-d4)) |
| The tree's `from` names nothing, or an only/exclude filter in `packs` dropped it | Nothing is mounted or registered ([`PR-D11`](#pr-d11)); the launch warns that it skipped the tree, and `yolo host apply` reports the source missing |
| The pack's name has a character a staged directory escapes (`my_pack`) | The entry names the landing under the name in `packs`, where the tree is mounted ([`PR-D10`](#pr-d10)) |
| One extension fails to load | pi's startup error; yolo adds nothing. UNVERIFIED that pi loads the rest |
| A pack leaves `packs` | Jail: the tree is unstaged and its entry is not re-contributed. Host: the inserted entry is removed, and `yolo host apply --assert` retires the tree with the rest of a dropped pack's `files` output ([retiring a dropped pack's host output](#retiring-a-dropped-packs-host-output)). `--revert` removes the entry and leaves the tree, which is inert because nothing lists it |
| The user runs `pi install`, or deletes a registration, in a jail | Captured per entry and kept, which is `config-list`'s rule, not a new one |
| The addressed agent's pack is not selected | The existing orphan report for an addressed `files` contribution; nothing is registered |
| The tree ships `skills/` | pi loads them for pi only; `pack lint` adds an information line, because the `skills` kind reaches every agent ([`PR-D12`](#pr-d12)) |
| Refresh | A new or removed registration changes `settings.json`, so the [`due_on_change`](#program) refresh runs once |
| macos-user and Apple Container | The tree takes the `files` row of [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md#what-a-pack-can-contribute-per-setup), and the entry is a config-list entry every backend renders. Neither backend has been run for this |

**Forbidden.** Registration never writes through a derive's `computed` layer, which would replace
the array and erase the user's own `packages`; core never names pi; and a tree landed in a slot
without `register` is never registered. pi's own two `.pi/agent/extensions/yolo-*.js` files are
ordinary `files` entries, untouched by this.

**What is not done.** UNMEASURED: no test starts pi, so no one has watched pi load an extension and
a theme from `~/.pi/agent/yolo-packs/<pack>` in a jail; that is a human check (select a pack whose
pi folder holds an extension and a theme, start pi, see both load). The maintainer's own pack
still lists its extensions and themes one `files` entry each; migrating it to one addressed tree
is owed. A patched extension whose written `into` is a direct child of the slot is not auto-registered; it
keeps its written list entry ([`OQ-PC3`](../design/pack-conventions.md#OQ-PC3) /
[`PC-D18`](../design/pack-conventions.md#PC-D18)). Non-goals:
registering trees for other agents (none takes a list of package paths; Claude's `enabledPlugins`
is an object map), and policing clashes between extensions.

#### `state`

A writable home subtree that persists. `scope` is `workspace` (the default, backed
per-workspace) or `machine` (backed by the global home, and **leaking across workspaces by
design**). `because` is **required** for `scope: machine`, so a cross-workspace leak is a
conscious, documented decision.

A machine-scope state claim is review-worthy in the footprint but is deliberately **not** on
the launch banner: it is a subtree of the JAIL's home that yolo owns, not a path on the host
the pack reads. `TestDisclosureCoversEveryReviewWorthyKind` names it as the deliberate
exclusion, so this reasoning has to be restated or refuted by anyone who changes it.

#### `reads-host` and `mount`

Two host-home reads. `reads-host` names one **file**, whose `/ctx` destination defaults to
the pack's staging slug plus the basename. `mount` names a directory (or a file) and picks an
arbitrary `/ctx` destination, for making a reference tree — a dataset, a shared prompt
library — visible in the jail. An absent source is skipped with a warning rather than failing
the jail: the user simply has not created it.

> [!IMPORTANT]
> **`reads-host` is no longer how a config surface gets its `host` layer.** It was, bound by
> a **basename match** between the grant and the surface path, until 2026-09-12; that half is
> a field on the surface now — `"readsHost": true` — and naming one of your own surfaces in a
> `reads-host` contribution is refused with the migration
> ([`OQ-CO10`](config-ownership.md#oq-co10)). What the kind still serves is the user's `host_files` key, whose entries carry
> arbitrary host files that have no mirrored twin in the jail and so genuinely need a
> declared path.

Both are Shared: many readers of one host file is fine. **Neither is origin-gated any
more** — see [the credential boundary](#the-credential-boundary-disclosure-not-consent).

A `mount` is the one host grant with no relocation available. `reads-host` and the
`host_files` config key materialize into a per-workspace directory on Apple Container
because their reader is the ENTRYPOINT, which can be redirected; a `mount`'s reader is the
AGENT, following the `/ctx` path its own briefing names, so there is nowhere else to put it.
Both forms are dropped with a reason on that backend.

#### `env`

Static environment variables set in the jail. Values are **literal strings** — no secrets,
no host references — so `env` never reads the host. The one interpolation is **`{listen}`**,
legal only in a contribution that declares **`served_by`**: it resolves to the address the
named loophole jail daemon serves at in this launch. That is the daemon's declared
`jail_daemon.listen` on a jail with its own network namespace, and a port the launch picked
on one that shares its launcher's (`network.mode: "host"`, or a nested jail). So a pointer
at a daemon writes the port once, in the daemon's manifest
([notch convergence §2.4](../plans/notch-convergence.md#24-the-addresses-those-secrets-protect-are-composed-not-literal)).
Decode refuses `{listen}` without `served_by`, and beside a `served_by` naming a service the
same pack declares, since a pack service has no listen address. A pointer served by another
pack's service is withheld at launch and named. A key two
packs both set collides. For values that must reference a secret or a host path, the user
config's `env_sources` is the channel, kept out of a distributable pack on purpose. `env` is
shown on the launch banner anyway, because it changes what the agent inside the jail sees,
which is the other thing a user checks a launch for.

An unconditional `env` reaches every process of the jail. A **gated** one reaches only the
agents whose selection satisfies its gate — the pack's own agent, or, for a pack that installs no
CLI, every agent whose selection does — through each agent's own env file, and no shell or other
agent sees it ([`providers.md`, the credential gate](providers.md#the-credential-gate)). The gate
is **`platform:`**, satisfied when the agent's selected provider declares that platform (what
`packs/aws-auth`'s pointer uses, for `aws-bedrock`), or **`profile:`**, satisfied by the profile's
name; one per contribution. A fact of the provider belongs on `platform:`, so a second profile
over the same provider gets it ([`providers.md`, the `profile` modifier](providers.md#the-profile-modifier)).

An `env` contribution may set **`jail_only = true`** to deliver its variables only in
confined launches, not through `yolo host`. This also works beside a `profile` or
`platform` gate, but not on a private program env (`bin`), which only a jail launch
delivers anyway. The host skips the contribution before merging values, so an earlier
ordinary assignment to the same variable still applies there. For example, `packs/pi`
sets `PI_CLIPBOARD_OSC52=1` only in jails: Pi copies through the terminal using OSC 52
without granting native clipboard access. The terminal must support and allow OSC 52
clipboard writes; this does not enable clipboard reads or image paste.

An `env` contribution may also declare **`overridden_by`**: what, delivered into the same jail,
makes a consumer ignore its variables — other variables (all of them delivered, unless one of an
`unless` list is too), or a `host_files` grant under a home path — each with a `because` the
refusal quotes. A launch delivering the contribution beside one of those is **refused**, fatally
and with no escape hatch, and `yolo check` predicts it as a FAIL. An entry marked
**`certain: false`** says the thing only MAY override the contribution. Beside one of those the
launch prints a warning and continues, and `yolo check` reports a WARN. No flag or variable
silences that warning. The pack owns the knowledge and core names no variable: `packs/aws-auth`
declares that a Bedrock bearer or a static AWS key pair beats its credentials pointer, and that
a `~/.aws` grant may
([`agent-credentials.md` OQ-SSO8](agent-credentials.md#sso-decision-ledger)). The schema and its
rules are `packdecl.EnvOverride`'s doc comment.

An `env` contribution whose variables point a client at a yolo jail daemon declares that daemon
as **`served_by`**: the loophole's name for a loophole's `jail_daemon`, or the service's name. A
loophole that runs no jail daemon but binds host sockets or devices into the jail (a **bound
loophole**, [`loophole-system.md` LP-D1](loophole-system.md#LP-D1)) is named the
same way, and is served wherever a container launch's argv carries its binds: never at `yolo host`
or on macos-user, which bind nothing, and not in a jail with the loophole off. The
variables are then delivered only where that daemon is served: in a container launch whose
payload includes it, in the macos-user guest or at the doorway that launch opens for it, and at
`yolo host` at the doorway it opens for its one agent, aws-auth's for an agent on a Bedrock
provider ([`host-notch-services.md` §4.8](host-notch-services.md#48-yolo-host)). They
are left out, and the launch names them and why, wherever nothing serves the daemon, such as a
loophole left disabled or `yolo host env`, which runs no process. An address nothing serves is a
dead pointer, and on a shared loopback it
hands the client's request to whoever binds the port first
([notch convergence §2.4](../plans/notch-convergence.md#24-the-addresses-those-secrets-protect-are-composed-not-literal)).
`packs/codex` declares it on `CODEX_REFRESH_TOKEN_URL_OVERRIDE`, `packs/aws-auth` on its
Bedrock pointer, and `packs/audio` on `PULSE_SERVER` and `PIPEWIRE_REMOTE`. `overridden_by` is not
evaluated for a contribution the launch leaves out.

#### `hook`

A named request for a core-provided imperative behavior. The set is **closed**
(`packdecl.KnownHooks`, drift-pinned by `entrypoint.TestHookSetsAgree`): a pack requests a hook
by name and supplies its parameters; it cannot ship the hook's logic, which would put
arbitrary effect code in a fetched pack. New behavior means a new named hook in core, and the
bar is not *"a pack needs it"* but *"the thing it does is not one tool's"* — an agent-named hook
is ruled out ([`OQ-2`](../design/pi-pack-extensions.md#10-decision-ledger), 2026-09-19), which is
what retired `claude_plugins`. The parameters a hook REQUIRES are validated on the host
(`packdecl.hookRequiredFields`), so a declaration missing the path it acts on is a `yolo check`
refusal rather than a boot failure; a surplus field is ignored. ⚠ This paragraph claimed the
opposite of the first half until 2026-09-21 — that an unused parameter was an error — while the
`hook` case validated only the NAME.

The set can also SHRINK, and a removed name is not an unknown one: a retired hook is refused
with the migration that replaces it (`packdecl.RetiredHook`), because a name one of yolo's own
packs shipped is not a typo, and "unknown hook" would tell an author their declaration is wrong
and nothing about what to write instead.

The `shared_credentials` hook's contract is *"symlink this file into this machine-scoped
dir"*, and its rule is that **the shared side always wins**:

```
already the right symlink        → done
real file + EMPTY shared         → copy local into shared, then symlink
real file + POPULATED shared     → discard local, then symlink
real file + the copy FAILED      → local left in place, NOT symlinked
anything else                    → symlink
```

`shared_directory` is the same rule for a whole DIRECTORY — *"symlink this home subdirectory
at this machine-scoped dir"* — and the two share one implementation of that table
(`entrypoint.linkThroughShared`, parameterized by a payload shape) rather than a copy of it,
because the ORDER of those rows is the whole content of the rule and getting it wrong once
destroyed credentials. What differs is the payload: "empty" is *no entries* rather than *zero
bytes* (a directory's `Size()` is filesystem-defined and says nothing about what is in it), the
copy is a strict tree copy that reports every per-entry error, and a copy in progress is marked
inside the shared dir so an interrupted one is retried instead of read as the populated side
that wins. The discard in row three is priced differently too: a lost login needs a human, a
lost package store needs a re-install.

`unshare_directory` (`from`, `at`) is how a pack STOPS sharing a directory. A home that booted
under the old `shared_directory` hook holds `from` as a symlink to `at`; once the pack no longer
declares `at`, that directory is not mounted and the link dangles. The hook replaces exactly
that link, recognised by its target and never followed, with an empty real directory, so the
tool repopulates its own copy per workspace. A real directory, a link to anything else, or an
absent path are left alone, and the store the link pointed at is never touched. First used for
pi's git checkouts ([the held store](pi-extension-store-builds.md#the-held-store)), and
since 2026-10-05 for its npm prefix
([XB-D14](pi-extension-store-builds.md#XB-D14)), so no shipped pack declares
`shared_directory` any more. A fresh launch on podman or Apple Container that finds a selected
pack's old `at` still in the machine store, and neither a selected pack nor any shipped one
sharing it, prints one line with the `rm -rf` that deletes it, once no jail an older yolo started
still mounts it ([XB-D44](pi-extension-store-builds.md#XB-D44)); a macos-user launch
says nothing. Nothing deletes it for you, and the base-home sweep `yolo check` reports leaves a
SHIPPED pack's old `at` alone; a configured pack's reads there as an unknown directory, as any
directory no shipped pack declares does.

<a id="the-boot-check-hook"></a>`boot_check` (`from`, and optionally `flags`) runs a check the
pack ships, once at boot, and prints what it says as a warning: `/bin/sh ~/<from> <flags...>`,
where `from` is the home-relative path the pack's own `files` contribution delivers the script
to, and `flags` are its arguments (no other hook takes `flags`). It runs in a container jail
only, never on a session's attach or in a sealed build jail. It does not run on macos-user, where
the boot log records the skip: that bootstrap runs outside the agent's Seatbelt profile and may
run only yolo's own code ([P4](macos-user-provisioning.md)), and a check is a pack's script in an
agent-writable home. Nor does it run at `yolo host`. Each line it prints reaches the terminal and the boot log as
`⚠ <pack>: <line>`, at most four of them, and a check with nothing to report prints nothing. **It
never stops a launch**, by the maintainer's ruling
([`OQ-MP9`](mcp-configuration.md#OQ-MP9), 2026-10-23: *"it is just a warning"*): a
check that exits non-zero without output, cannot run, or is still running after 5 seconds costs
one line naming the command that shows its answer, and a script the home does not hold is named
too. Core knows nothing about what a check looks for. The one shipped user is `chrome-devtools`,
whose wrapper's `--boot-check` runs the same browser search as each server start. Unlike the
other hooks it runs pack code, which is why it runs only where the whole boot is inside the
jail's confinement; a stopped check's whole process group is killed, so nothing it started
outlives it.

The copy-if-empty branch is not a freshness rule — it is what makes a first login in a fresh
install survive. There is deliberately no freshness comparison in any schema: a
schema-specific merge is what made a generically-named hook claude-shaped, and the second
tool to consume the hook exposed the seam.

> [!WARNING]
> **A revoked or expired shared credential is sticky, by design.** If the shared file holds
> a dead credential and a jail logs in again, that fresh login is discarded at the next boot
> and the jail is back on the dead token. Re-login fixes it until the next boot, so the exit
> is to `rm` the shared file, not to change the rule. What must survive any change here is
> the metadata the credential file carries beside the token trio — a file carrying only the
> trio reads as *not logged in* to a current agent — which under "shared always wins"
> survives for free so long as the broker keeps preserving it on refresh.

#### `loophole`

A loophole MODULE the pack ships: `from` names a pack-relative directory holding a
`loophole.toml` (a legacy `manifest.jsonc` is still read). The contribution **points at** the module rather than inlining the
manifest, so the on-disk shape is the one a user loophole already has — one loader reads
every source, and an author can develop a loophole standalone and drop it into a pack
unchanged. `from` is required (the directory's basename *is* the loophole's name) and there
is no `into`: the host half runs on the host and the jail half is mounted at a path core
owns, so there is no destination for a pack to name, and one is refused by name rather than
accepted and ignored.

**The sharpest kind, and the only one whose claim is host code EXECUTION.** Four things
follow, and none is optional:

1. **Its claims come from outside `pack.json`**, so they are produced at the `packload`
   layer (`Pack.loopholeClaims`), not in `packdecl`, which has no pack root and no internal
   imports — a claim computed there could only be a bare `loophole <name>`, a line blind to
   the daemon it discloses. Same layer and same reason as a wrapped plugin's claims.
2. **The enumeration is TOTAL.** One separately-disclosed claim per crossing: the daemon
   argv (with `doctor_cmd` folded in — it is host execution too), one per intercept (which
   claims even with no daemon: it installs a CA every TLS client in the jail trusts), one per
   bind mount, one per **socket** bind as its own read-write host-IPC class (`:ro` is no
   boundary for an AF_UNIX socket), and one per device. `state_files` needs none — it stays
   inside yolo's own state tree.
3. **The claim string is the raw argv** — placeholders unexpanded, nothing elided, joined
   with `shquote.Join`. **The reason is INJECTIVITY:** two different argvs must never render
   to one claim. An ellipsis collapses two daemons onto one line; a bare space join collapses
   `["sh","-c","a b"]` and `["sh","-c","a","b"]` — the same failure arrived at by accident.
   Nothing ever execs the string (the spawn reads the argv list), and `{loophole_dir}` stays
   unexpanded so the line reads the same on every machine. The footprint's *Detail* and the
   banner's `Claim.DisclosureSentence` are **renderings** of that identity and may
   abbreviate; the record and the prose are deliberately different strings, and
   `TestDisclosureSentenceDistinguishesClaimsThatDiffer` pins the injectivity.
4. **Exclusive by NAME**, and every instance is review-worthy — which no other kind can say
   of all its instances.

The launch refuses a loophole-name collision outright: it is the fourth launch pre-flight,
and it is FATAL (`run.PackLoopholeNameConflicts` over `packload.LoopholeNameCollisions`).

**What a project may reach through it is declared in its manifest, as grant kinds.** A
loophole runs whenever its pack is selected and grants nothing until a grant covers the
project ([`loophole-grants.md`](loophole-grants.md)); the manifest names what can be granted.
Each `[[grants]]` entry takes these keys (`internal/loopholedecl/grants.go`):

| Key | Means |
| :--- | :--- |
| `kind` | The grant kind's name, lowercase snake case, unique in the manifest: `read`, `devices` |
| `text` | Required. The line the gate and refusals print: `"read your user journal"` |
| `valued` | The grant carries values the project supplies (`view = ["postgres"]`). Default false |
| `requestable_by_default` | With no `on_request` list in the user's `[allow.<pack>]`, a project may ask for this kind. Refused on a valued kind |
| `value_noun` | A valued kind's noun for its values, used in refusals: `"device globs"`. Valued kinds only |
| `legacy_enable` | The kind a legacy `enabled: true` becomes in the migration. At most one per manifest |
| `legacy_setting` | A legacy boolean setting whose `true` becomes this kind: journal's `full` becomes `read_all` |
| `legacy_values` | A legacy list setting whose values become this kind's value: `visible`, `allowed_devices`. Valued kinds only |
| `legacy_default_values` | What that legacy list defaulted to when unset, so the migration carries it (serial's five globs). Needs `legacy_values` |

A manifest that declares `[[grants]]` must also declare a top-level `access`, the whole
crossing in a few words (`"read the host's journal"`) that every refusal prints; `access`
without grants is refused. An unknown key in a `[[grants]]` entry is refused, as are `[brokered]`
beside `[[grants]]` (a broker declares its kinds under `brokered.grants`) and a declared setting
named `grants`. A manifest that declares none is **ungated**: whatever it serves is served once
its pack is selected. `default_enabled` is refused at load.

> [!WARNING]
> **Do not re-add a reserved-loophole-name list.** It looks like the obvious hardening and it
> is the exact change that was backed out. Once `claude-oauth-broker` became a contribution
> of `packs/claude`, a reserved name and a pack-shipped name would be the same name — and
> because the collision pre-flight is fatal, the reservation would refuse every launch that
> selected the pack. The collision check is the mechanism that replaced it. One constant
> survives, `paths.BuiltinCgroupLoopholeName`.

`loophole` is refused at the **host** notch, and the reason is the inverse of the generic
one: a loophole is a host daemon whose only client is a container, so with no jail there is
no client, no `--add-host`, no `YOLO_JAIL_DAEMONS`, and nothing for its endpoint file to be
mounted into. Refused because its **counterparty** is missing, not its mechanism — which
also keeps "selecting this pack runs a daemon" a statement about launching a jail rather
than about applying a config.

#### `service`

A daemon with an endpoint file under `/run/yolo-services/`, and **no boundary crossing at
all**: no grant, no host read, no host execution. The machinery is loophole-shaped on
purpose — a supervised daemon, an endpoint file, a reachability witness — and the TRUST is
not. The grant-shaped fields are refused on the kind, so a service that wanted a host read
is unrepresentable, and the footprint marks it never review-worthy for that reason rather
than as an omission. A daemon that DOES cross is a `loophole` declaration with the
per-crossing review that kind carries. What a service runs is in-jail, and its claim Detail
says what, so a reader sees the argv without opening the manifest.

It carries a [`platforms`](#program) list too — the same field and the same grammar,
answering the same question for the daemon that `program` answers for the vendor's build.
The service half is **declared and carried**: nothing reads it yet, so a service is started
on every platform whatever it says.

#### `adapter`

A **protocol conversion served at an address**: `adapts: {from, to}` plus the `address` that
speaks `to`. It says nothing about who runs it, and that separation is the rule — a remote
gateway, a proxy the user already runs, and a daemon a pack ships all declare the same thing. A
pack that does run its adapter declares the daemon separately, as a `service` or a `loophole`,
which is where that crossing is reviewed; `packs/wire-bridge` declares both. Exclusive by the
pair, never by pack, so one pack declaring two pairs is ordinary and two packs both claiming one
conversion collide. Not review-worthy: an address is the same class of fact a provider endpoint
is. How core pairs an agent's `protocols` with a provider's endpoints through an adapter is
[`protocol-resolution.md`](protocol-resolution.md)'s, and nothing here restates it.

#### `blocked-tool`

Refuses a tool inside the jail, printing a message and an alternative instead of running it.
Exclusive, because the blocker is a FILE at `~/.yolo/bin/block/<bin>` — the same reason
`program` is exclusive. Never review-worthy: a blocker writes a refusing shim INSIDE the
jail and crosses nothing. A fetched pack blocking a tool can make a jail less useful; it
cannot make it less contained.

**A pack concern, not a core one.** Core used to block `grep -r` and `find` by default — a
default that silently assumed the image bakes `rg` and `fd`, true of the container backends
and false of `macos-user`, where nothing is baked and the suggestion named a binary that did
not exist. Moving the list into a pack makes the assumption explicit: the pack that blocks a
tool is the pack that can say what replaces it, and selecting it is the opt-in. A blocker is
generated **only when its declared replacement is on the agent's PATH** (`agentPath` is the
one authority for which PATH counts), so a block can never leave a jail with neither the
tool nor its alternative. A generated shim is unconditional at run time unless
`YOLO_BYPASS_SHIMS=1`. A user's own `security.blocked_tools` entry naming the same tool
REPLACES the pack's whole.

A tool that is both blocked and pack-declared gets one of each, and the blocker wins by
position — the two generated script dirs are adjacent at the head of PATH, and their order
relative to each other is what carries the meaning. They share one bind-mount anchor at
`~/.yolo/bin`, so both are cleared contents-only. **Nothing may put that shared parent on
PATH**, or a launcher would be reachable from the blockers' position.

#### `intercept`

Routes a command NAME in the jail to a forwarder the pack declares:
`{"kind": "intercept", "bin": "gh", "forward": ["yolo", "gh", "--"]}` writes
`~/.yolo/bin/block/gh` as `exec yolo gh -- "$@"`. It is how a pack layers permissions over an
existing CLI ([`boundary-broker.md` OQ-BB8](../design/boundary-broker.md#15-decision-ledger)); `packs/github`
is the first user. It lives in the BLOCK dir because that is the directory whose job is to
intercept a name ahead of everything installed, including a program the image bakes at `/bin`,
for which `launchercollision.go` writes no launcher. `forward[0]` is a bare program name on the
jail's PATH and never `bin` itself. `YOLO_BYPASS_SHIMS=1` makes the shim exec the program the
name resolves to behind the block dir. Exclusive by bin, for `blocked-tool`'s reason, and a
blocked-tool entry for the same name wins, with a warning at boot, since a refusal is the more
specific statement. Not review-worthy: the shim is in the jail, and what the forwarder reaches is
reviewed where it is declared. It does not apply at the host notch.

#### `mcp`

One MCP server entry, composed into yolo's own `mcp_servers` table the way `provider` composes
into `providers` ([`OQ-MP3`](mcp-configuration.md#OQ-MP3)):
`{"kind": "mcp", "name": "chrome-devtools", "bin": "chrome-devtools-mcp", "config": {"command":
"/bin/sh", "args": ["~/.local/share/yolo-chrome-devtools/chrome-devtools-mcp-wrapper"]}}`.
`config` is the entry in exactly the shape a user writes under `mcp_servers`; a `command` or
`args` word starting `~/` is joined to the home of the notch it renders for. The user's own
entry of the same name merges over it per field, and `null` removes it. Exclusive by server
name, so two selected packs shipping one name are refused by validation; `bin` names the
`program` the server runs, which `yolo host -- <agent>` installs into the host floor. Not
review-worthy: the entry is data in the agent's config file, and the program behind it is its
own `program` contribution. At the host only a pack yolo ships or one at a path on this machine
has its entry written ([HC-D26](host-agent-environment.md#HC-D26)). How the table reaches
each agent is [`mcp-configuration.md`](mcp-configuration.md#a-packs-servers-the-mcp-kind)'s.

#### `instructions`

Which repository instruction files an agent reads (`reads`: workspace-relative name patterns, for
the launch's disclosure) and the **one** mechanism that stops it (`ignore`), declared by the pack that
installs the agent so core names no agent. One per agent per pack, shared across packs, never
review-worthy. It is inert until a launch's `repo_instructions` mode is `ignore` or `replace`; the launch
hands the mode to every loaded pack (`packload.ApplyInstructions`) and the declaration answers from it:

| `ignore.` | Does | Notches |
| :--- | :--- | :--- |
| `list` | appends `add` (with `${workspace}`) to an array of a surface the pack owns, through the config-list fold, so your own entries survive | jail, macos-user |
| `set` | folds `config` into a surface's managed layer, through the config-overlay fold | jail, macos-user |
| `launch` | adds `flags` to the program's launch flags, in the one fold every spelling reads | every notch |
| `host_launch` | replaces `list` and `set` at `yolo host --`, which has no per-workspace file; takes `${entries_json}` | host |

`redeliver` (`flag`, `file`) gives back a user-level file the mechanism also drops, by handing the
program the file the pack already delivers (`<flag> <home>/<file>`), and needs `ignore.launch`;
`ignore.still_read` names files the mechanism does not reach, for the disclosure. A declaration
with no `ignore` is an **unsupported** agent: nothing changes for it and the launch says so.

> [!WARNING]
> **There is no mask, and no kind will ever carry one.** Binding an empty file over a workspace
> path shows git an emptied file and blocks `git checkout` and `git pull`; the owner ruled it out
> for every agent ([IF-D14](workspace-instruction-files.md#why-its-this-way)).

`TestEveryAgentPackDeclaresItsInstructionFiles` requires a declaration from every pack that delivers
a briefing to an agent. The system is described in [workspace-instruction-files.md](workspace-instruction-files.md).

#### `directory`

Declares an agent's home-relative directory whole (`at` for the owning pack; `adds_to` for another
pack adding entries under that root) and assigns each path one of three declared classes (`state`,
`cache`, `yours`) plus optional marks/attributes (`credential`, `transient`, `executes`, `shadows`,
`relocated_by`, `note`). Grants nothing, reads no file contents, mounts nothing and runs nothing, so
its `yolo pack footprint` line is never review-worthy.

Derived statuses (`composed`, `laid`, `retired`) are computed per notch from the contributions that
cause them and refused as unknown classes if written in a map. Declaring `credential = true` on a
path that the **same pack's** `shared_credentials` hook already names in `from` is refused at load.
Entries merge across selected packs; class conflicts skip the entry with a warning, and two packs
claiming `at` on the same root skip that root with a warning — findings never refuse a launch or
change an exit code. The full reference is [agent-directory-map.md](agent-directory-map.md).

#### `autonomy`

A pack's two permission **postures**: `autonomous` (permission prompts bypassed) and
`guarded` (prompts on). The notch's confinement profile picks one through its
`AgentAutonomy` bit (`render.ProfileFor`): autonomous at `jail`, `guest` and preview, guarded
at `host` and at an unset target. No manifest names a notch ([§6c](#batch-6c)). Either
posture may be absent. A posture has three halves, and each reaches a different distance:

| Half | What it does | Which surfaces |
| :--- | :--- | :--- |
| `config` | On the declaring pack's own surface: keys folded into its `managed` layer (`packload.foldPostureManaged`). On another pack's surface: a **posture overlay**, keys contributed as a [`config-overlay`](#overlay-rules) does | The declaring pack's own, and any selected pack's through the `config-overlay` path |
| `launch` | Flags for one binary. A posture is the only place a launch flag can be declared. A row's optional `subcommands` lists the argv[1] words that get none of its flags, for a program that reads root options only before its interactive mode (Muse Code refuses `muse --yolo exec`); such a bin gets no `.bashrc` alias, and its launcher decides per invocation | — |
| `lists` | **Posture lists**: `config-list` bodies appended only while this posture is selected | Any selected pack's, through the [`config-list`](#adding-entries-to-an-array-config-list) path |

**A posture's `config` key replaces the value it lands on, and an array replaces the whole
array**, as every `managed` and overlay key does (JSON Merge Patch, RFC 7386). At the host the
file is the user's own. On the declaring pack's own surface the key is `managed`, which outranks
the user's captured edits under `host_management: own`, so a `guarded` array there empties or
overwrites the user's list at every `yolo host apply`. A posture overlay's array does the same on a
surface whose pack declares `rmw`, which writes it over the file; on a composed (`stateful`)
surface the user's own list outranks it, because capture sits above `config-overlay`
(`TestAGuardedPostureOverlayArrayAndTheUsersOwnList`). Claude's guarded posture emptied
`permissions.additionalDirectories` the first way, with a `managed` empty list, until the list
was removed. It now keeps
prompts on with `defaultMode` and `skipDangerousModePermissionPrompt` alone and leaves the user's
permission lists to the user, which is what the environment-manager plan asks of every guarded block
([§9.0](../plans/environment-manager-plan.md#90-the-sketch-that-resolved-oq-11-two-encodings-vs-the-real-packs),
step 9.4: *"prompts on, no allow/deny clobber"*). A posture adds entries with `lists` instead, and
no shipped pack's host posture sets an array (`TestNoShippedHostPostureReplacesAList`,
`internal/entrypoint`).

<a id="posture-lists"></a>A **posture list** *(a term coined by the notch-scoped contributions
design this part graduated from; [`ns-oq-5`](#ns-oq-5))* is how a pack declares an entry for one side of the confinement line. The motivating case is
a permission gate for pi that belongs on the host and would only cost tokens and prompts in a
jail:

```json
{
  "kind": "autonomy",
  "guarded": {
    "lists": [
      {"surface": "pi/settings", "path": "/packages",
       "add": ["npm:@czottmann/pi-automode@1.17.0"]}
    ]
  }
}
```

- **Validation.** Each entry takes `surface`, `path` and `add` under `config-list`'s rules
  (`postureListProblems`, which shares `configListBodyProblems` with the kind). A posture
  holding only `lists` is valid. The host's strict decoder refuses an unknown field.
- **Collection.** `packoverlay.Collect` decodes both postures' lists at every notch, so a
  malformed entry is reported wherever it would or would not render. It then skips the posture
  the notch does not select: no problem, no orphan, no applied line. A selected posture list
  whose surface has no owner is inert and reported, led by `autonomy`. Order is the
  [config-list order](#config-list-order), with a posture's lists at the `autonomy`
  contribution's position.
- **Rendering.** Once placed, a posture list is a list contribution from its pack: the same
  fold, the same per-entry capture, the same `rmw` insert record and the same `config-list:<pack>`
  source label.
- **Disclosure.** `yolo pack footprint` names each posture's lists in the pack's `autonomy`
  claim, with the posture and the `agent/name#<pointer>` target. `yolo host apply`'s notch line
  counts a posture list as a fold only when it lands in a surface; an ownerless one is reported
  as having no effect and folds nothing. `yolo config render` and `yolo config ls` show it at
  `--at host` and not at `--at jail`, because each passes its notch's bit.
- **It stays out of jails through the host file too.** Once `yolo host apply --assert` has
  written a `readsHost` surface, every backend's launcher labels the host copy a render, and
  the jail keeps it as a baseline rather than composing it
  ([`OQ-CR6`](config-target-resolution.md#oq-cr6)). So the host-only entry never re-enters a
  jail as "the user's".
- **Skew fails closed.** An entrypoint older than the field drops `lists` (`DecodeTolerant`
  ignores an unknown nested field), so the entry renders nowhere rather than everywhere. Install
  the host yolo before a pack uses the field, since the host refuses the manifest otherwise.

<a id="posture-overlays"></a>A **posture overlay** *(a term coined by the same design for
[`ns-oq-3`](#ns-oq-3)'s build, [NS-D19](#ns-d19))* is a posture `config` entry naming a surface its own pack does not declare. It is how a pack
sets another pack's setting for one side of the confinement line, such as a scalar only the
host gets:

```json
{
  "kind": "autonomy",
  "guarded": {
    "config": [
      {"agent": "pi", "name": "settings", "codec": "json",
       "path": "~/.pi/agent/settings.json", "managed": {"someSetting": "host-only"}}
    ]
  }
}
```

- **Shape.** The same surface entry as every posture patch: `agent` and `name` identify the
  target, `path` and `codec` are required and must be the owner's, and `managed` carries the
  keys. An entry on the pack's own surface keeps folding into its `managed` layer; which of
  the two an entry is depends only on whether the declaring pack declares its identity.
- **Validation.** It contributes keys, so [`config-overlay`'s refusals](#overlay-rules) apply:
  `defaults`, `mode`, `retireOnFirstRender` and `readsHost` are refused, and an empty
  `managed` is refused (`manifest.DecodePostureOverlay`). Both postures are decoded at every
  notch, so a malformed entry is reported wherever it would or would not render, led by
  `autonomy <posture>.config`. A `path` or `codec` different from the owner's is refused at a
  notch that would place it.
- **Collection.** `packoverlay.Collect` places it in the overlay pass, gated on the posture
  after the decode and before the owner check: an unselected posture is a clean skip, and a
  selected one whose surface has no owner is inert and reported, led by `autonomy`. Order is
  config-overlay's, pack order then declaration order, with a posture's entries at the
  `autonomy` contribution's position. A posture overlay is refused against another pack's overlay of
  the same leaf key by the rule for every `config-overlay` ([below](#when-two-packs-want-one-config-file)).
- **Rendering.** Once placed it is a config-overlay layer from its pack: the one slot below
  the owner's `managed` (the owner still wins a conflict), `config-overlay:<pack>` provenance,
  the boot's "config-overlay keys from" line, and `yolo config diff`, `yolo config ls` and
  `yolo config render --at host|jail` as for any overlay.
- **At the host.** `yolo host apply --assert` writes it into the real file and records it in
  the provenance record. Once the posture stops selecting it, it leaves the way every
  overlay key does: `host_management: own` regenerates a composed file without it, and on a
  surface its pack declares `rmw` it is recorded `retired:config-overlay:<pack>` and
  `yolo host apply --revert` (under `none`) removes it. [Dropping the pack](#retiring-a-dropped-packs-host-output) removes it with the
  pack's other overlay keys.
- **Disclosure.** `yolo pack footprint` names it in the pack's `autonomy` claim as
  `<posture> contributes keys to <agent/name> (owner still wins)`. `yolo host apply`'s notch
  line counts it as a fold only when it lands in a surface.
- **Skew fails closed.** A yolo older than the posture overlay folds such an entry nowhere, so
  the key renders at no notch rather than at every one.

Use a posture list for an entry in an array and a posture overlay for a key: a key in
`managed` replaces an array whole.

A pack declares at most one `autonomy` contribution, with both postures inside it.
`yolo pack lint`, `yolo check` and the launch refuse a second one, and a jail's read skips it
with a warning, so no reader there sees postures that do not render. An `autonomy` list never
collides across packs: a list only appends. A posture overlay folds at config-overlay's slot, and
it is refused against another pack's overlay of the same leaf key, or of a key and its descendant,
as every overlay is.

<a id="ns-p1"></a>**Content conditional on confinement lives in `autonomy`** (principle P1 of the
notch-scoped contributions design this part graduated from). The notch decides the posture, and
a pack declares what each posture means; no manifest names a notch, and no `config-list` or
`config-overlay` grows a `notch` or `posture` modifier ([`ns-oq-5`](#ns-oq-5)). A contributor
needs no edit to the owning pack: an agent pack owns its surface, and a personal or team pack
contributes to it through its own `autonomy` declaration.

<a id="posture-targets"></a>**Which posture each target selects:**

| Target | `AgentAutonomy` | `guarded` lists and overlays | `autonomous` lists and overlays |
| :--- | :--- | :--- | :--- |
| host (`yolo host apply`, `yolo host`) | off | contribute | skipped |
| jail (every backend's boot, `yolo check`'s probe) | on | skipped | contribute |
| preview (`KindPreview`; no `Collect` caller passes it) | on | skipped | contribute |
| guest | on | nothing renders there yet (`render.NotchUnbuilt`) | the same |
| unset | off | contribute: a permission gate stays in | skipped |

`lists: []` and an entry with `add: []` are no-ops. The same entry in both postures contributes
at every target, as an ungated list does; the same entry from an ungated list and a posture
list, or from two packs, is written and recorded once. When a contributor is dropped and the
owner kept, the next host apply removes the inserted entry; when the owner and every
contributor are dropped, the entry stays in the host file ([`OQ-AL3`](#oq-al3)) until
`yolo host apply --revert`. An entry the user already had before the first apply is theirs,
unrecorded and never removed, and a yolo-inserted entry the user deletes is recorded as declined
and not re-added.

<a id="posture-list-failure-paths"></a>**Failure paths:**

| Step | Failure | What happens |
| :--- | :--- | :--- |
| Host manifest read | Host yolo older than the posture-list field | That yolo reads the declaring pack as an empty manifest and applies at exit 0, so nothing the pack declares reaches the real home and nothing says why; `yolo check`, `yolo pack lint` and a jail launch refuse the manifest by name. Run `just install` before the pack change |
| Jail manifest read | Entrypoint older than the field | `DecodeTolerant` drops `lists`, so the entry renders nowhere (fail closed) |
| Either notch | A yolo older than the posture overlay | The entry folds nowhere, so the key renders at no notch (fail closed) |
| Host apply | `host_management: none` (the unset answer) | Refused, nothing written; only `own` writes |
| `macos-user` boot | Host yolo older than the render-mark parity | The host file composes as a layer, so an applied entry reaches the jail ([NS-D3](config-target-resolution.md#ns-d3)); `just install` ends it |
| First host pi start | The `npm:` package is not installed, or npm or the registry is unavailable | pi installs a missing package at resolve time, and that install has no catch on pi's startup path, so the start fails outright (read from pi 0.87.1's source, not run; [the host pi findings](host-agent-environment.md#host-pi-read-from-source)) |
| Host pi, direct or IDE launch | pi uses `openai-codex` | The delivered extension's login and refresh fail, since only `yolo host --` sets the host socket; the error says to launch with `yolo host -- pi` ([the measured host pi findings](host-agent-environment.md#host-pi-measured)) |
| Host pi, any tool call | pi-automode has no classifier model configured | It classifies with the session model, and blocks only when there is none or its provider fails (read from pi-automode 1.17.0's source, not run) |

<a id="posture-lists-owed"></a>**What is measured, and what is not done.** MEASURED in a launched jail (podman, nested) by
`TestAPostureListRendersOnlyItsOwnSideOfTheLine` (`integration/configlist_test.go`): a jail's
`~/.pi/agent/settings.json` held the `autonomous` entry and not the `guarded` one, and
`yolo config render pi/settings --at host` from the same home held the reverse; with the gate in
`packoverlay.Collect` disabled the test failed. Every other caller (the boot loop, `yolo check`'s
probe, `RenderHostPack` with its insert record, `yolo host apply --assert`, `yolo config render`
and `ls`, the footprint and the notch line) is pinned by unit tests revert-checked against their
call sites. UNMEASURED: no real host has run a posture list. The motivating case is owed, by
hand, on the maintainer's host: add the guarded posture list above to the maintainer's own pack
(outside this repository), set `host_management: own`, run `yolo host apply --assert`, start pi
on the host once and run `/automode model`, then relaunch a jail and confirm the entry is absent.
Not proposed: a per-entry removal or veto on a host-supplied array ([`OQ-LT2`](#oq-lt2)), a
capability predicate (host Docker, a keychain) until a real case exists, a host-only `packs`
list, and any escape hatch.

#### `provider` and `profile`

A `provider` declares a service's facts — endpoints by protocol, wire protocol, model
aliases, the *name* of the environment variable holding the credential (or a list of names,
for a credential that arrives in several variables; the credential gate delivers each only to
an agent that selected the provider), and the options a profile may tune, and what service it is (`platform`, open vocabulary). A
`profile` is a selection and nothing else: `{name, provider}`. Everything a profile used to carry
as a body is now an ordinary contribution: in an agent's own derive keyed on the provider, on
`env` gated by `platform:`, or gated by the `profile:` modifier, which is accepted on `env` and
`config-overlay` and refused by name on every other kind. A `program` may declare
`platform_switches`, the settings in its own config that put it on a platform by themselves. A
pack's top-level `provider_keys`, keyed by program bin, names the settings each program's provider
selection decides, which no captured in-jail edit or imported host copy may set at a jail, and
its top-level `provider_env` names the object in a program's config whose members are its
process environment, so every launcher makes those keys the selection's
([provider keys](providers.md#provider-keys-the-selection-decides-them)).

[`providers.md`](providers.md) is the authority for all of it: the canonical `wire_api`
vocabulary, the composition of the provider table, the credential pre-flight, selection, and
per-agent delivery. Nothing here restates it.

## `needs` — conditional pack dependency

A pack declares that ANOTHER pack belongs in the launch when a condition on the selected set
holds — `needs: [{pack, when_bins}]`. It delivers nothing and owns no target: its effect is
to EXTEND SELECTION, and its conflict rule is "already present = no-op", a rule about the
selected SET that no per-target combine rule can state. That is why it is a top-level key.

`internal/packdecl/needs.go` refuses only version-invariant structure (an empty pack name, a
name carrying `=`, an empty bin entry). The two facts about the pack UNIVERSE are checked
where the universe is known, at `packload.ResolveNeeds`. Four rules govern it, and
[`wire-bridge.md`](wire-bridge.md)
[`wire-bridge.md`](wire-bridge.md#kind-service--the-vocabulary-it-landed-as) is the authority:

- **The named pack must be embedded** (WB-D9). A fetched pack needs-ing another fetched pack
  would make selection itself a supply-chain channel; refusing keeps `packs:` the only place
  unreviewed code enters a launch.
- **Resolution is a transitive closure run at selection, BEFORE staging** (WB-D10), because
  the mount is the filter. Explicit user selection is joined, never overridden.
- **The auto-inclusion prints** — on the launch banner and in `yolo check`. A silent join is
  the one forbidden behavior (WB-D12).
- **User config carries no `needs` key** (WB-D11). Manifests only.

## The one-writer rule and the neutral assembler

Principle 1 restated concretely. There are two ways a file reaches the jail:

- **Sole ownership.** `files`, `program`, and a pack's own `skills`/`briefing` tree — the
  pack owns the target, and two packs claiming one path is an error before anything runs.

- **Shared production via a neutral owner.** When two packs affect one file, no pack writes
  it. Each emits typed contributions and a **core-owned assembler** consumes all of them and
  writes the file into a staging tree it wholly owns; the staging tree is mounted read-only
  into the jail. The compose engine is that owner for config; the stage-then-`:ro`-mount
  pattern is it for skills and briefings.

```
   packs' typed contributions                 core assembler                 the jail
  ┌────────────────────────────┐          (the ONLY writer)            ┌──────────────────┐
  │ claude:  config inputs ─────┼──┐                                   │                  │
  │ house-rules: config overlay─┼──┼──►  compose ──► staging/ ──:ro──► │ ~/.claude/       │
  │ claude:  skills tree ───────┼──┼──►  merge   ──► staging/ ──:ro──► │   settings.json  │
  │ house-rules: skills tree ───┼──┘                  │                │   skills/        │
  │ claude:  briefing prose ────┼─────►  concat  ─────┘  (collision-   │   CLAUDE.md      │
  │ house-rules: briefing ──────┼─────►             checked, tracked)  │                  │
  └────────────────────────────┘                                      └──────────────────┘
        declare inputs                  one module writes every file      never written in place
```

Three properties fall out: no file is ever written twice (a "collision" is detected among
inputs, never raced on disk); provenance is free (one module writing from declared inputs
can say which contribution produced which key); and the staging layer is a safety boundary
(a bad contribution corrupts a throwaway tree, never the live home).

## Config surfaces and the compose engine

A `config` contribution declares one or more **surfaces**. A **surface** is one generated
file plus its layer data, identified by `(agent, name)` — that identity is what yolo keys
on internally, and `path` is where it lands. Two packs using one identity are talking about
the same file.

`agentcfg.BuiltinManifest()` is **core's own surfaces and nothing else** (`mise/config`
today); every other surface, agent and non-agent alike, lives in a pack's `pack.json`, and
callers wanting the full set merge pack surfaces via `ManifestWith`. The surface schema is
validated by the config engine and its fields are documented in `internal/agentcfg/manifest`
— `codec` is the decode/encode round-trip, `defaults` is yolo's freely-overridable base
layer, `managed` is the keys yolo asserts and always wins, `retireOnFirstRender` names stale
sidecars to clean up, and `readsHost` declares that the user's own copy of this same file,
from their real home, is composed as the `host` layer. Three fields decide whether and beside
what the file is written: `retireIfMatchesRender` names a sibling to delete only while it holds
exactly this surface's render, the one way to retire a file name an agent or a user also
writes; `whenListed` renders the surface only while a list in an earlier surface of the same
pack holds a matching entry, which is how a file for one extension follows the agent's own
record of it; and `notAtHost` gives the reason `yolo host apply` skips the surface. The pi
pack's MCP files use all three ([Pi's MCP files](mcp-configuration.md#pis-mcp-files)).

The engine composes a surface by folding layers with RFC-7386 merge semantics, lowest to
highest precedence, and then applies [the managed floor](#the-managed-floor):

```
defaults < host < workspace < config-overlay < config-list < capture-overlay < list-capture < computed(derive) < managed
```

- **`host`** is declared by the surface (`"readsHost": true`) and its `/ctx` mount path is
  derived from the surface's own `path`, which is how an agent's own host-side settings
  compose into the jail with no second declaration and no second path to keep in step. The
  read **fails closed**: the launcher reports what it delivered, and a host file the launch
  says it delivered that the jail cannot read refuses the boot rather than composing the
  file without the user's settings. The states that are not a delivery fault compose without it
  and refuse nothing: the user has no such file (a host file that is there and cannot be read,
  such as a symlink to nothing, is not delivered either, and the launch names it in one line:
  [agent-directory-map.md](agent-directory-map.md#each-verb)), the launch carried no host layers, the launcher
  is older than the report, or — since 2026-09-18 — the bytes are LABELLED A RENDER, meaning yolo
  composed them itself and they are a baseline rather than a layer
  ([`config-target-resolution.md`](config-target-resolution.md#the-host-layer--a-staged-copy-a-baseline-or-nothing)).
  ⚠ **`macos-user` is no longer the example of the second one.** DP-L1 gave that backend a real
  mechanism, so it reports `unsupported` only when it actually composed none, and
  [`internal/packload/hostlayer.go`](../../internal/packload/hostlayer.go) carries its own warning
  that no backend emits `unsupported` unconditionally any more. What that backend still does not
  emit is the render LABEL, so a managed home's host file composes there as a layer.
- **`workspace`** is a slot in the engine that nothing fills. `agentcfg.Inputs.Workspace` folds
  above `host` and below every `config-overlay`, but neither render entry sets it
  (`Target.Compose` and `Target.ComposeStateful` in [`surface.go`](../../internal/render/surface.go)),
  `render.Layers` has no field for it, and no config key feeds it. It was settled on 2026-07-20 as
  the layer for keys a user declares on an agent's file for one workspace's jail,
  and nothing else gives a workspace that today. A `host_files` entry may not write a selected
  pack's surface path (`selectedSurfacePaths` in [`hostfiles.go`](../../internal/config/hostfiles.go),
  [`OQ-BH15`](jail-home.md#oq-bh15)), and a `config-overlay` comes only from a pack (workspace
  configs may select only shipped jail-local packs under [`workspace-packs.md`](workspace-packs.md)).
  What a workspace can do instead is commit the
  agent's own project-scope file, which the agent also reads outside the jail, or edit a
  `stateful` surface inside the jail, which the capture overlay keeps for that workspace without
  any config declaring it. The slot is kept rather than deleted because
  [`OQ-PK1`](#oq-pk1) originally left workspace-scope pack selection open, and
  [`workspace-packs.md`](workspace-packs.md) keeps this slot empty (workspace-selected packs
  contribute at their pack's own layers). Whoever gives it a producer also owns
  [`OQ-CO8`](config-ownership.md#oq-co8)'s condition: a
  workspace config is writable from inside the jail, so this layer must never reach a real home.
- **`config-overlay`** carries the keys OTHER packs contribute to a surface this one owns, in
  the one pack order: `packs`-list order, then the packs a `needs` pulled in, then the local pack,
  at every notch ([OQ-NC4](../plans/notch-convergence.md#7-decision-ledger)). Below `managed`, so
  the owner still wins a genuine conflict. Two packs may not write one leaf key of the same
  surface, or a key and one of its descendants; that is refused, except for the three pairs
  named [below](#when-two-packs-want-one-config-file). Where two overlays on one key are allowed, an
  order decides the winner: the active-set order between two profiles
  ([AP-D20](providers.md#AP-D20)), pack order for the `local` pack against any other pack, and the
  entry order of two appended arrays.
- **`config-list`** is not a merge-patch layer. It appends entries to one array each, after
  every `config-overlay` ([below](#adding-entries-to-an-array-config-list)).
- **`capture-overlay`** carries a user's in-jail edits across regeneration, for `stateful`
  surfaces.
- **`list-capture`** is the per-entry half of that capture, and exists only at a path a
  `config-list` targets. It removes the entries an in-jail edit removed, then appends the ones
  it added. The capture overlay never records such a path.
- **`computed`** is the per-boot dynamic layer produced by [`derive`](#the-derive-slot); a
  null value there is an RFC-7386 tombstone that deletes the key.
- **`managed`** is the floor yolo always wins. It is not one of the folded layers: it is
  re-asserted over the fold's result as the pipeline's last step.

`${workspace}` in a map key is substituted with the container workspace path.

### The managed floor

<a id="lt-p3"></a>The **managed floor** is the step that re-asserts a surface's `managed` layer over
everything the fold produced, so yolo's non-negotiable keys win the rendered file whatever any
layer below said. It belongs to the compose pipeline, in `internal/agentcfg` (`enforceManaged`, and
`enforceManagedTOML` for a `toml` surface), not to any VM — P3 (transform removal): nothing about
it is Lua, and it used to live as a method on the transform's Lua context, which is how a
disconnected part hides. It reads the surface's own declared `managed` layer directly, so nothing
the fold did can move it.

Its semantics differ from the fold's merge on purpose:

- <a id="lt-r1"></a>**For JSON, a managed `null` is ASSIGNED, not deleted.** The fold is RFC 7386,
  where a null under a key deletes the key. The floor is not: a managed null means "this key
  renders as null", not "drop whatever the host set". For **TOML**, which has no literal null, a
  managed null deletes that key, since assigning it would produce a file the encoder must refuse.
  Pinned by `TestEnforceManagedNilIsAssignedNotDeleted`, `TestComposeManagedNilValueIsAssignedNotDeleted`
  and `TestComposeTOMLManagedNullDeletesOnlyItsKey` (R1 (transform removal): the floor must not
  change meaning when it moves).
- **Deep for objects.** A managed object merges key by key into the composed object, so a host
  `permissions.ask` survives beside a managed `permissions.allow`. A managed scalar or array
  replaces, deep-copied, so the result never shares structure with the managed layer.
- <a id="lt-r3"></a>**Whole-value for a keyless surface.** On a `raw` or `lines` surface a non-nil
  managed layer replaces the entire rendered value — `managed` there means "this file is exactly
  these bytes". Pinned without any script by `TestEnforceManagedKeylessReplacesWholeValue` and
  `TestComposeRawManagedReplacesWholeFile` (R3 (transform removal): the keyless floor's only proof
  once ran through a transform script).
- **In place.** When both sides are objects, the composed map is mutated and the same map
  returned; a copying rewrite would change aliasing for a caller still holding the merged map.
  Pinned by `TestEnforceManagedMutatesConfigInPlace`.

> [!WARNING]
> **Do not reuse the fold's `mergeValue` for the floor, however tidy one merge looks.** The two are
> one `if` apart on a null value and read as interchangeable; unifying them silently turns a
> managed null from "render null" into "delete the host's key".

### The four modes

`mode` says how the file is maintained across boots, and the set is closed: `stateful` (the
default — compose from layers *and* capture in-jail edits back into the overlay), `computed`
(compose and overwrite every boot, discarding in-jail edits), `rmw` (read-modify-write an
agent-owned file: merge yolo's managed keys into whatever the agent wrote, no capture sidecars), and
`unrendered` (declared but never written).

`rmw` is the mode for a file the agent itself owns and mutates at runtime. yolo regenerates
only the keys it manages and leaves the rest alone; where it owns a top-level key it
regenerates that key wholesale each boot, and a server a UI adds at that scope is
overwritten with a boot-time drop notice. **yolo does not reconcile; it regenerates.** The one
exception is a [`config-list`](#adding-entries-to-an-array-config-list) path, where yolo keeps
a record of the entries it inserted so that it can remove them later without touching the user's.

An **`rmw` surface has no layer fold** — it merges keys into a file the agent owns — so it
expresses the same precedence by write order instead: overlays are asserted first, then the
derived tables, then `managed`, then `defaults` fill only where absent, then `config-list`
entries, skipping any path `managed` or a derived table holds. Same outcome, one mechanism
short. The lists go after the defaults fill for a reason. If they went first, a list would create
a key the file lacked, the fill would then find it present and skip it, and the default
array's own entries would be lost. `Compose` keeps them.

**Comments survive an `rmw` render, and the mode is why.** "Preserve everything yolo does not
declare" covers the prose as well as the keys, so on a `toml` surface a comment is put back
beside the key it explains — with one exception, which is a rule rather than a limitation: a
comment above a key the render CHANGES is dropped, because a stale `# pinned to …` sitting
above a new value misleads worse than no comment at all. Every such drop is named in `yolo
host apply`'s output. A `json` surface keeps one kind of comment, a leading header, and refuses
every other kind: see [A `config.json` with Copilot's comment header](#a-configjson-with-copilots-comment-header). The other two
composing modes are unchanged for different reasons: `computed` is a file yolo solely
authors, so there is no user comment in it; `stateful` composes from many layers, which makes
preserving a comment a PROJECTION out of the `host` layer rather than an in-place edit.

#### A `config.json` with Copilot's comment header

Copilot CLI 1.0.105 writes two lines above the object of its own `~/.copilot/config.json`:
`// User settings belong in settings.json.` and `// This file is managed automatically.`
(owner's Mac, lab report section 14;
the same header is in the 1.0.89 binary, [copilot-token-storage.md](../research/copilot-token-storage.md)).
Read as strict JSON, every workspace Copilot had run in printed `copilot/config: refused: … is
not valid JSON` at each launch, and the pack's `yolo = true` config entry was not rendered.
That entry is not an effective autonomy setting: Copilot documents `config.json` as managed state
and ignores user settings there. The pack's autonomous launch uses the separate `copilot --yolo`
flag.

**The `rmw` JSON arm reads a leading comment header and writes it back verbatim**
(`splitJSONCommentHeader`, `internal/entrypoint/surfacecodec.go`). The header is the run of
blank and whole-line `//` lines before the object. A header sits above every key, so keeping it
as written loses nothing. A comment inside the object is still refused untouched, because its
place among keys a render may change cannot be kept honestly.

**Why the surface stays at `config.json`, rather than moving to `settings.json`.** GitHub's
[config directory reference](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-config-dir-reference)
(read 2026-11-04) calls `config.json` "automatically managed application state (authentication,
installed plugins, and other internal data)", and says user settings belong in `settings.json`
(which "supports JSON with comments") and that "any user settings in `config.json` are ignored".
The pack already sends its one documented user setting, the footer's `statusLine`, to the `copilot/settings`
surface ([MM-D15](../design/model-lists-and-pickers.md#MM-D15)). `config.json` keeps the
`copilotTokens` login and trusted folders, which is why `copilot/config` is `rmw`: a render must
keep every key Copilot wrote there. `yolo` is not in that reference's `settings.json` table, so
moving the config entry would put a key Copilot does not document into the user's settings file.
The autonomous posture comes from the pack's separate `copilot --yolo` launch flag. So the fix is
to the codec, and nothing is migrated: a file left by an older launch is the same file.

### When two packs want one config file

A second pack contributing to a surface writes `config-overlay`, naming the target by
identity and carrying only keys. The owning pack stays the sole *owner* of the file; the
contributor is explicitly a *contributor*, with per-key provenance so an override is legible.

> [!WARNING]
> **Do not declare the same surface identity from a second pack, and do not "fix" the
> collision by deep-merging two declarations.** Declaring it twice is refused (below) because
> the merge used to resolve one identity last-writer-wins, WHOLE: the survivor brought its
> own `mode`, `path`, `codec` and `defaults`, so a pack could flip another pack's surface
> from `stateful` to `rmw` and silently disable in-jail edit capture for a file it did not
> own. Deep-merging instead answers "whose `managed` keys win" but not "whose `mode` wins" —
> and `mode` is not mergeable, so one declaration still has to lose. It also erases the
> ownership distinction that makes provenance possible: under a merge, "which pack set this
> key" becomes unanswerable. A pack CAN avoid the flip by matching the owner's `mode`, and
> that is politeness by the author, **not** a fix: the hazard belongs to the mechanism, so
> only the refusal closes it (R1).

`packload.ConfigSurfaceCollisions` is the single detector, consumed at three refusal sites:
`packload.Collisions` (so `yolo pack footprint` and `yolo check` report it), `stagePacks`
(so a launch is refused before the container exists), and `yolo host apply` (so nothing is
written into a real home). It is **its own pass**, not a row in the generic exclusive loop,
for two structural reasons: a pack can commit this against ITSELF (two declarations inside
one manifest are just as silent, and the generic loop correctly skips a single-pack group),
and the REMEDY is a different KIND rather than a different target — "give them different
paths" is right for `files` and useless here, because two packs wanting keys in one config
file is a legitimate intent with a correct expression, so the message has to teach the
conversion.

**The refusal names the DIVERGENCE, not just the rule.** Two packs agreeing on everything
but `managed` are still refused, but where the declarations disagree on `mode`/`path`/`codec`
the message says which field and which two values. That is the concrete damage, and a reader
who sees it does not have to take the rule on faith. In a SELF-collision both sides would
carry the same pack name, so there the labels are `declaration 1` / `declaration 2`.

`yolo pack lint` and `yolo pack footprint <dir>` hold ONE pack by construction, so they
cannot see a cross-pack collision — and the most likely one, a surface a pack yolo ships
already owns, is exactly the case an author hits. Both single-pack views therefore compare
against the (not selection-gated) embedded set and **warn** by name, with the
`config-overlay` shape to copy. A warning rather than a lint failure: whether two packs are
ever selected together is a config question these commands cannot answer, so the refusal
stays where the pack set is known.

**Cross-pack key collisions (OQ-CO).** Two distinct packs whose active `config-overlay` contributions
write the same leaf keypath of one surface, or a keypath and one of its strict descendants (`a.b`
and `a.b.c`), are refused: pack order would otherwise pick a winner silently. The refusal names both
packs, the surface, each colliding keypath, and the next step: `yolo pack remove <name>`, or take the
key out of one pack's overlay. It stops a jail boot or launch, and a writing `yolo host apply`
before any write. `yolo pack footprint` and `yolo check` report the same pair across the packs they
load. A leaf is a scalar, an array, an explicit `null` tombstone, or an empty object below the top
level. An empty top-level `{}` claims nothing.

Disjoint keys collaborate: two packs writing `a.b` and `a.c` under one parent both land. Three
pairs that write one leaf key are never refused:

- **Different active profiles.** Both overlays are gated, on different profile names. The active-set
  order picks the winner ([AP-D20](providers.md#AP-D20)), so the primary profile wins and nothing is
  refused.
- **The local pack.** Either overlay comes from the pack named `local`, matched by name. It folds
  last, and a promotion into it must not break the next launch.
- **Two appended arrays at one keypath**, when both overlays append, so every entry lands. An array
  against another value, or against a replacing overlay, is still a collision.

The static footprint check (`yolo pack footprint` and `yolo check`) also skips three kinds of pair
that can never be active together: opposite autonomy postures, a `host_only` overlay against an
autonomous-posture overlay, and an overlay whose `when_pack` names a pack outside the set being
checked.

The gate boundary: only an active overlay can collide. An inactive profile, a `host_only` overlay at
the other notch, and a `when_pack` naming an unselected pack contribute nothing. Two overlays gated on
the same profile, and a gated overlay against an ungated one, are compared. Conventional `overlays/`
files are compared at the active collection only, not in the static footprint. A `config-list` is
never refused, because its entries append and each one lands.

Two things the exclusivity refusal is deliberately NOT. An `autonomy` posture patching a
surface the same pack owns is not a second declaration — it merges into the base surface's
managed layer, which is what keeps the agent packs launchable. And a `config-overlay`
alongside a `config` on one identity is the supported shape, not a clash.

### Overlay rules

- **An overlay body may set ONLY `managed`.** Every field that would redefine the *surface*
  (`agent`, `name`, `path`, `codec`, `mode`, `defaults`, `retireOnFirstRender`, `readsHost`,
  `retireIfMatchesRender`, `whenListed`, `notAtHost`)
  is refused BY NAME at decode, with the rule in the message rather than a generic
  unknown-field error — each of those keys is real, it is just not a contributor's to set.
  That refusal is what makes "the contributor cannot change the file's mode, path or codec"
  mechanical instead of conventional; without it the `mode` flip comes straight back through
  the correct syntax. `defaults` is refused for a subtler reason worth stating: an overlay
  folds at exactly ONE precedence slot, so a contributor has no second, lower position to
  occupy.
- **A malformed overlay is FATAL; an ownerless one is not.** An unselected owner is not the
  author's mistake — there is nothing to fix — whereas a body that redeclares the surface is
  the author asserting something the mechanism will never honor.
- **If the target surface has no owner** among the selected packs, the overlay is **inert and
  reported by name** (R2). It neither creates the file — that would let an overlay own a
  surface by accident, the exact distinction the kind exists to draw — nor fails the launch:

  ```
  config-overlay  no effect — claude/settings has no owner (the `claude` pack is not selected)
  ```

  It also fails in the useful direction: add the owning pack later and the overlay starts
  working with no further edit.
- **An overlay onto a CORE surface is inert too, with its own message.** The kind contributes
  to a surface *another pack* owns, and core's surfaces belong to no pack — so it is reported
  as core-owned rather than as an unknown identity, and the message does not send a user
  hunting a typo that is not there.
- **`rmw` asserts an overlay's keys rather than defaulting them.** An overlay body says
  `managed` — "keep this key at this value" — so fill-if-absent would make it work on the
  first boot and then never pick up a changed value.

### Adding entries to an array: `config-list`

A `config-overlay` is a merge patch, so an array in it replaces the owner's array whole. A pack
that wants to add one package to pi's `packages` would have to copy every package the owner
lists, and that copy drifts. A **list contribution** *(a term coined for this kind)* is a pack's
request to append JSON values to one array inside a config surface some selected pack owns. It is
a separate operation, not a merge patch, and it cannot create a surface: it names its target by
the surface's identity and a path inside it, never by a file path of its own choosing. Core
knows paths and arrays, not any agent's entry syntax: to it, a pi package spec is an opaque
JSON value. The motivating case, one package added to pi's list without copying it:

```json
{
  "kind": "config-list",
  "surface": "pi/settings",
  "path": "/packages",
  "add": ["git:github.com/mschulkind/kilo-pi-provider"]
}
```

- **`path` is an [RFC 6901](https://www.rfc-editor.org/rfc/rfc6901) JSON Pointer**, not a dotted
  path, because real keys contain dots (model ids, server names). Inside a key, `~1` stands for
  `/` and `~0` for `~`. The root (`""`) and an empty step (`/a//b`) are refused. Every step
  names an object key; nothing indexes into an array.
- **`add`, `remove`, or both, and at least one.** Each must be an array, and `[]` is a no-op. A
  `null` is refused anywhere inside an entry, because a TOML surface cannot encode one.
- <a id="config-list-remove"></a>**`remove` deletes entries.** Every element of the target array
  equal to one of its entries ([equality](#config-list-equality)) is deleted from what the layers
  below produced: the owner's defaults, the host file, the workspace, every `config-overlay`, and
  earlier list contributions. It never restates the array. Removing an entry the array does not
  hold is a silent no-op, and a `remove` alone never creates a missing array. Within one
  contribution `remove` applies before `add` ([order](#config-list-order)).
- **`profile` gates the whole contribution**, `add` and `remove` alike, keyed on the target
  surface's owning agent exactly as a `config-overlay`'s is: while that profile is not active the
  contribution is a clean skip, with no report.
- **Refused fields.** `config` is refused on this kind, and `path`, `add` and `remove` are
  refused on every other kind (`internal/packdecl`, `configListProblems`). A malformed
  declaration fails the manifest's validation, so it never reaches a launch.
- **The same body can sit inside a posture.** An `autonomy` posture's `lists` take `surface`,
  `path` and `add` under these rules (not `remove` or `profile`) and contribute only while the
  notch selects that posture — the one way to make an entry host-only or jail-only
  ([posture lists](#autonomy)). A top-level `config-list` contributes at every notch, gated only
  by its `profile`.

<a id="config-list-fold"></a>**How it folds** (`internal/agentcfg/listcontrib.go`):

1. <a id="config-list-order"></a>**Order.** After every ordinary layer and every
   `config-overlay`, contributions apply in pack order, then declaration order. Each one first
   deletes every element its `remove` names, then appends: existing entries keep their order,
   including any duplicates the lower layers already hold, and the first occurrence of each
   added entry not already present is appended. So a later list contribution can re-add an
   entry an earlier overlay's replacement dropped ([OQ-AL2](#oq-al2)), a later `add` re-adds
   what an earlier `remove` deleted, a later `remove` deletes what an earlier `add` appended,
   and an entry named in both verbs of one contribution ends up present, after the survivors.
2. <a id="config-list-equality"></a>**Equality.** Entries are compared as whole JSON values after
   normalizing number types, so a pack.json `1` (a float) equals a TOML file's `1` (an integer).
   Nothing is parsed, normalized or sorted. The same entry from two packs is written once, and
   is not an error.
3. <a id="config-list-type-conflict"></a>**Type conflicts.** A missing array starts empty and
   missing parents are created. A non-array at the path, or a non-object parent, refuses the
   surface's render and names the surface, the path and the pack; the conflicting value is never
   overwritten and never skipped. For `stateful` and `computed` that is a failed boot. For `rmw`
   it is a refusal that warns and leaves the agent's file untouched.
4. <a id="config-list-precedence"></a>**Precedence.** The capture overlay, `computed` and
   `managed` can still replace or delete the assembled array. A list contribution is not a
   mandatory-entry policy and cannot defeat those layers. A pack that wants the array replaced
   uses `config-overlay`, whose arrays still replace.
5. <a id="config-list-label"></a>**Provenance label.** A top-level key that only list
   contributions created carries the provenance label `config-list`. That label is never treated
   as asserted, since the key may hold the user's entries too, so no retirement or revert removes
   the whole array on its strength.

**No owner, or no file.** A list contribution whose target has no owner is inert and reported the
way an ownerless overlay is, led by `config-list` instead of `config-overlay`. One aimed at an
`unrendered` surface is inert and warned. A keyless surface (`raw`, `lines`) has no keys to point
into, so a contribution there is refused (`agentcfg.ListCaptureRefusal`).

<a id="config-list-capture"></a>**Capture per entry.** A surface that reads the agent's own
edits back must not freeze the contributed entries into a whole-array capture. If it did, the
first `pi install` would capture every pack's entries too, mask later additions and keep a
dropped pack's entries forever. So at every **list path** — a path some live contribution
targets, or one the surface's list record already names — each mechanism records entries instead
([OQ-AL1](#oq-al1)):

| Mechanism | What it records | Where |
| :--- | :--- | :--- |
| `computed` | Nothing. The array is a function of its inputs, so a dropped pack's entries vanish on the next render. | — |
| `stateful` | Per path, the entries an in-jail edit **added** and **removed** relative to the last render. The capture overlay never records a list path. | `<agent>-<name>.list-capture.json`, beside the overlay sidecar |
| `rmw` | Per path, the entries yolo **inserted** and the inserted entries the user later removed from an array the file still holds (**declined**). A declined entry is never re-inserted; deleting the key or the whole file declines nothing, and neither does a render in which `managed` or a `computed` table held the path (the record is marked suspended, so the next render re-inserts instead of declining). An entry already in the file that yolo did not insert is the user's and is never removed — <a id="config-list-remove-at-rmw"></a>not by a pack's `remove` either, which at `rmw` only withdraws entries another contribution added. Revert removes only inserted entries. | `<agent>-<name>.list-record.json`, under the provenance directory, which has the provenance record's lifetime rather than the capture store's (the retired `assert` had no capture store at all) |

`ListCaptureRefusal` is keyed on the **resolved** mechanism, not the declared mode: a census may
render a declaration through another mechanism (an owned host renders a `computed` surface through
`stateful`; the retired `assert` rendered every surface through `rmw`), and that mechanism's record
decides. A new
mechanism starts refused, so whoever adds one has to say how it captures a list path. The
refusal fails a jail boot and is a `refused: config-list …` row in `yolo host apply`.

On a `stateful` surface, deleting the key or replacing the array with a non-array is still a
**whole-value** capture. It masks every contribution at that path, and the boot says so and names
`yolo config reset`. When an array comes back there, the capture ends and the array is measured
against the list the capture was hiding, so the next boot renders what the user wrote. An array
emptied in-jail is a per-entry capture instead: every entry then present stays removed, but an
entry first contributed later still appears. A capture by presence cannot keep a **reorder** or a
de-duplication of the entries: the rendered order is restored, and the boot says so. The state
machine is in
[`config-migration-to-prism.md`](config-migration-to-prism.md#list-paths-capture-per-entry).

> [!WARNING]
> **Every capture must read and write the list capture, including the ones that compose with no
> layers.** `yolo config capture` and the host-side capture-on-terminate (`captureSurfaceAt` in
> `internal/cli`) compose with no pack contributions at all, so the list-capture file is the
> only place they learn a surface's list paths. A capture that skipped it would record the whole
> array into the overlay, and the freeze [OQ-AL1](#oq-al1) rules out would be back.

<a id="list-records-stay-outside-the-overlay"></a>

> [!WARNING]
> **Never store list records inside the overlay JSON.** The list capture is a file of its own
> beside the overlay (`render.Target.ListCapturePath`), not a reserved key inside it, because
> every overlay reader — `config diff`, `config promote`, the overlay entry count, the host drop
> prune — would read the marker as a user key, and `promote` would copy it into a pack.
> `yolo config promote` does not lift list captures into a pack yet; whether it should is
> [`OQ-AL4`](#oq-al4), and it is not a reason to move the records into the overlay.

**At the host, the insert record is kept whatever renders.** `yolo host apply` under `own`
renders through `stateful`, but it also writes the `rmw` insert record (the entries a contribution
put in the file, and the user's recorded removals as declined), as the retired `assert`'s rmw did.
So a home switched from `assert` to `own` keeps a pack's entries yolo's: `own`'s adoption does not
take an inserted entry for the user's, a pack drop knows which entries it may remove, and a
revert (run under `none`) withdraws exactly the inserted entries. A key whose array a captured per-entry
edit changed is labelled `overlay`, as the whole-array capture labelled it, so a revert never
deletes it whole.

> [!NOTE]
> **The `host_management` value `"assert"` is retired** (ruled 2026-09-20, built with
> [`OQ-CO14`](config-ownership.md#oq-co14), ruled 2026-10-05). `none` and
> `own` remain, `none` is the default, and a config still saying `"assert"` is refused by name
> ([`config-ownership.md`](config-ownership.md#the-retired-assert)).
> A home it wrote into keeps its files and its provenance record, so the records above still
> describe it. The `--assert` flag on `yolo host apply` is a different thing, and the ruling keeps
> it.

<a id="config-list-visibility"></a>**Where you see it.** A key's one-word provenance label
cannot say that several packs' entries survive in one array — `packages  config-overlay:personal`
would read as that one pack's list — so the per-entry account is printed separately:

- `yolo config render --explain` prints, per list path, its entries in order with the source of
  each (the lower layers, a pack, or a captured edit), or the layer that replaced the assembled
  array. The preview folds `config-overlay` and `config-list` contributions. It still folds no
  `computed` layer and no capture.
- Each boot, and each `yolo host apply`, names the packs that appended entries to each surface.
- `yolo config ls <agent>` prints, per array, the contributing packs with their entry counts, or
  that `managed` or a captured edit replaces the array, and the in-jail adds and removes recorded
  there. Its OVERLAY column counts captured list entries separately (`N list entries`).
- `yolo pack footprint` and `yolo pack lint` show one claim per contribution, targeting
  `agent/name#<pointer>`. A posture list is named on its pack's `autonomy` claim instead,
  beside its posture, because a claim leads with the kind the author wrote.
- `yolo config diff` prints one `+` or `-` line per captured list entry. Which packs contributed
  is not a captured edit, so diff does not say: `diff` reports captured divergence and nothing
  else ([`OQ-CR7`](config-target-resolution.md#oq-cr7)), and the contributor account belongs to
  `ls` and `render --explain`.
- `yolo config reset` discards the list capture with the overlay.
- `yolo config promote` does not promote list captures yet. It names how many captured list
  entries a surface holds, and at which paths, instead of reporting nothing captured.

<a id="config-list-limits"></a>**What it does not do.**

- **It does not withdraw its entries once the owner is gone too.** When the owning pack and the
  contributing packs have all left `packs`, the entries yolo inserted stay in the host file. The
  drop prune in `yolo host apply` (`entrypoint.PruneHostOverlayKeys`) retires `config-overlay`
  keys only and has no list handling, and no render reaches a surface whose owner is not loaded.
  `yolo host apply --revert`, which withdraws everything yolo wrote to the home, does remove them
  for an owner yolo ships: it walks the shipped packs' surfaces as well as the configured ones,
  and removes exactly the entries the insert record names. A contributor dropped while its owner
  stays is handled by the owner's next render, as above.
- **It does not promote.** `yolo config promote` leaves list captures in the workspace (see
  [the list above](#config-list-visibility)).
- **It rewrites nothing, and removes only by whole value.** A list contribution appends, and its
  [`remove`](#config-list-remove) deletes entries equal to the values it names. Nothing edits an
  entry in place or removes one by a condition on its contents, and [OQ-LT2](#oq-lt2) records
  that gap as accepted.
- **It is not a user-level channel.** A contribution is a pack's, so an entry only one person
  wants still needs a pack of theirs to declare it (the conventional local pack, for example).
  What the kind removes is the need for that pack to copy anyone else's list.

> [!WARNING]
> **Do not make arrays additive in the merge patch to get this.** A `"packages": null` in a patch
> deletes the whole key; it is not a request to remove one package. Deliberate empty arrays and
> every overlay that exists to replace a list depend on RFC 7386 staying as it is.

The first two limits above are settled as designer decisions [`PK-D2`](#PK-D2)
([`OQ-AL3`](#oq-al3)) and [`PK-D3`](#PK-D3) ([`OQ-AL4`](#oq-al4)), both unbuilt as of
`d6e0b8df6`; the third remains accepted under [OQ-LT2](#oq-lt2). Their original question ids
continue the additive config-lists design's numbering ([`OQ-AL1`](#oq-al1),
[`OQ-AL2`](#oq-al2)).

<a id="oq-al3-options"></a>**[`OQ-AL3`](#oq-al3)'s options in full**, as drafted 2026-10-01
against the tree at `d4e435a3`:

- **(a) Leave them, and record that as accepted**, the way [OQ-LT2](#oq-lt2) records its gap.
  `yolo host apply --revert` stays the one withdrawal. *You keep:* an entry a dropped pack put
  in pi's `packages` list, which pi still loads whenever it starts outside yolo, installing it
  first if it is missing.
- **(b) Withdraw them in the drop prune, behind the same prompt as overlay keys**
  ([R3 (pack drop)](#pd-r3)). The insert record already names exactly the entries yolo put in
  the file (`agentcfg.ListInsertRecord`), and the prune already reaches a dropped owner's
  surfaces through the shipped set (`entrypoint.PruneHostOverlayKeys`). *You pay:* the insert
  record names no pack per entry, so the prompt groups these entries by surface rather than by
  pack, unless the record gains a pack per entry. An owner yolo does not ship stays out of
  reach, as it is for `--revert`.
- **(c) Rule it together with the owner's own keys.** A dropped owner leaves its `managed` keys
  in the file too, an axis the drop prune names as a different ruling (`retired:managed`,
  `internal/entrypoint/hostoverlayprune.go`). Withdrawing only the list entries leaves a file
  half retired.

<a id="oq-al4-options"></a>**[`OQ-AL4`](#oq-al4)'s options in full**, as drafted 2026-10-01
against the tree at `d4e435a3` and audited 2026-12-03 against `d6e0b8df6`. A list capture
records per-entry additions and removals relative to the last render (`ListRecord`,
`internal/agentcfg/listcontrib.go`), and promote lifts both kinds as one `config-list`
contribution (`classifyPromoteLists`, `internal/cli/configpromote.go`).

- **(a) No: list captures stay in the workspace**, named by promote's report, as today.
  *You keep:* a `pi install` made in a jail reaches that workspace and no other, however many
  times it is promoted.
- **(b) Lift the additions, as one `config-list` contribution in the promotion target; leave
  the removals.** Written before [`OQ-DA4`](#OQ-DA4) (2026-10-16) gave `config-list` a
  first-class whole-value `remove` field (`internal/packdecl/contributes.go`). Leaving removals
  behind would split one surface's list edits across two places unnecessarily.
- **(c) Lift both `add` and `remove`.** Now that [`OQ-DA4`](#OQ-DA4) gave `config-list` a
  first-class `remove` field beside `add` (with `remove` applying before `add` within one
  contribution), lifting both maps directly onto one `config-list` contribution and does **not**
  reopen [`OQ-LT2`](#oq-lt2) (which only accepts the lack of in-place entry rewriting or
  predicate filtering). *You pay:* a lifted entry may land at another position in the array
  because a contribution applies after overlays, and `configpromotesensitive.go` inspects key
  names rather than list values, so promote's preview must show the exact entries before write.

**Settled decisions:**

- ✅ <a id="oq-al3"></a><a id="PK-D2"></a>**[`PK-D2`](#PK-D2) ([`OQ-AL3`](#oq-al3)) — should dropping the owner and every contributor
  withdraw the entries yolo inserted?** *Designer decision (2026-12-03, reversible by the owner; unbuilt).*
  **Option (b): withdraw them in the host drop prune, behind [R3 (pack drop)](#pd-r3)'s
  confirmation prompt, using `agentcfg.ListInsertRecord`.** Walk the same candidate set
  (`resolved ∪ shipped`) as `entrypoint.PruneHostOverlayKeys`, report the entries grouped by
  surface in the observe preview and prompt, remove them on confirmation (reusing the
  `revertListEntries` mechanics in `internal/entrypoint/hostrevert.go`), and clear/update the
  insert record so a subsequent apply has nothing left to prompt on. Non-shipped dropped owners
  stay out of reach, matching `--revert`. Rejected alternatives: (a) leaving stale entries in
  host files (causes pi to keep loading dropped packages on host runs); (c) coupling list-entry
  withdrawal to retiring the owner's own `managed` keys (`retired:managed` remains a separate
  axis).

- ✅ <a id="oq-al4"></a><a id="PK-D3"></a>**[`PK-D3`](#PK-D3) ([`OQ-AL4`](#oq-al4)) — should `yolo config promote` lift list
  captures?** *Designer decision (2026-12-03, reversible by the owner; built).*
  **Option (c): lift both `add` and `remove` from `ListRecord` as one `config-list` contribution
  in the promotion target, and clear the promoted entries from `.list-capture.json` on write.**
  Because [`OQ-DA4`](#OQ-DA4) (2026-10-16) already added whole-value `remove` beside `add` on
  `config-list`, lifting both requires no schema change, does not reopen [`OQ-LT2`](#oq-lt2),
  keeps a surface's promoted list edits in one place, and closes the gap where a `pi install`
  user was not one promote away from managed config. Promote's preview displays the exact list
  entries before writing because `configpromotesensitive.go` checks key names, not string list
  values. Rejected alternatives: (a) leaving list captures unpromotable; (b) lifting `add` only
  and stranding `remove` in the workspace (made obsolete by [`OQ-DA4`](#OQ-DA4)).

### Provenance, and what `config diff` can say

R3: provenance must be **user-visible**, not merely recorded, because provenance nobody can
read does not make an override legible — which was the entire justification for the kind.
`yolo config diff <agent>` therefore reads pack declarations *and* the render's own record,
and reports one of five outcomes per contributed key: `set by <pack>` when it won,
`contributed by <pack> but <layer> won` (naming the layer, measured, not guessed),
`contributed by <pack> but the key is not in the rendered file` (a tombstone dropped it), `contributed by <pack> (winner not measured at the <notch> notch — <reason>)`,
and `written by a past apply for <pack>, which no longer asserts it`.

> [!WARNING]
> **Never infer the winner from the declarations.** That inference is what made this command
> print `contributed by X but managed won` for a key no `managed` layer even declared — at
> the host notch, where no provenance sidecar is written at all, so it told users their
> overlay had lost when it had won. A confident wrong answer is worse than an unknown, which
> is why the no-record case names *which* absence it is.

An `rmw` or `computed` surface writes no provenance sidecar by design, and that reads as
"winner unknown — this surface's mode keeps no provenance sidecar" rather than as a loss:
sending a user to investigate a by-design absence is its own kind of misreport.

<a id="two-provenance-derivations"></a>

> [!WARNING]
> **Two derivations answer "which layer won", on purpose, and one table holds them to one
> answer.** A fold (`agentcfg.Compose`) records the last named layer to touch each top-level
> key; an `rmw` render never folds, so `entrypoint.rmwProvenance` derives the same answer by
> replaying the write order. One `yolo config diff` reader annotates from both records, so they
> owe each other the same outcome, not merely the same shape. The shared-corpus parity table
> (`TestProvenanceParityAcrossBothDerivations`, `internal/entrypoint`) asserts one set of
> layer and key fixtures against both, and records the two places the renders really differ.
> Change the fold order, a layer name or the tombstone handling in one and that table is what
> says the other notch now disagrees. Do not unify them before a third derivation exists
> ([the ruling](#two-provenance-derivations-row)); the `guest` notch is the likely third.

## Composed-file posture: what "writable" means

Every composed file has a read/write posture, from a three-way taxonomy:

- **Derived** — yolo is the sole author; the file is a pure function of layers. Made
  effectively read-only in the jail (`computed` mode); an in-jail edit is discarded next
  boot.
- **Shared** — yolo and the agent both write, on disjoint keys (`rmw`); yolo asserts its
  managed keys and preserves the agent's.
- **State** — the agent owns it; yolo only seeds and persists it (`stateful` with capture, or
  a `state` dir).

A second axis is whether a surface is **host-linked** (declares `readsHost`, so it has a
`host` layer). The posture and the host-link together decide whether an in-jail edit survives, and
whether the file is safe to regenerate.

**Ownership does not carry over from the jail to the host.** Every jail path is disposable
and `:ro`; the host equivalents are the user's own files. So the host render refuses any path
it cannot prove yolo wrote, and retires its own output by ARCHIVING it under the state dir
rather than deleting (reclaimed by `yolo prune`).

Skills and briefings are **composed wholesale** at every notch, and the user's own content
MOVES into the local pack (`~/.config/yolo-jail/local/`), where yolo composes it back into
every destination. That is the point of the rule rather than a side effect: a personal skill
used to live in each agent's dir independently and drift per agent, with no command
reporting the divergence. One copy cannot diverge.

- **Precedence is the LAYER ORDER**, and the local pack is appended last. The per-entry rule it
  replaced asked "did THIS PACK write it?", which refused any pack overwriting another's
  recorded name whatever the order; composition asks only "is this yolo's?", so the refusal is
  unrepresentable rather than handled ([§6a-5 (pack batch)](#batch-6a-5)). Order is not a
  licence to shadow a name: at every notch two packs claiming one unnamespaced skill at one
  destination is [a fatal collision](#skills-collision), the local pack included.
- **Migration collisions are resolved by CONTENT, not by name.** Byte-identical copies of one
  name union silently. DIFFERING content is a real conflict — both survive as `<name>` and
  `<name>-from-<agent>`, warned about ONCE, at the migration, naming both sources. Losing one
  of two hand-written skills silently is the failure that rule exists to prevent.

## Retiring a dropped pack's host output

`yolo host apply`'s render loop visits the packs that are configured, so a pack removed from
`packs` is never asked what it left in the home. Each kind's own retire pass ("what this pack
wrote last time, minus what it ships now") is keyed on the pack being rendered: it handles a pack
that **changed** and cannot see a pack that **left**. A separate retire pass covers the second
case, for every kind a pack writes into a real home:

| Kind | When its pack is dropped from `packs` |
| :--- | :--- |
| `briefing` | a destination no remaining pack composes into is archived, with **no** prompt ([R4 (pack drop)](#pd-r4)) |
| `skills` | archived, behind the prompt ([R1](#pd-r1), [R2 (pack drop)](#pd-r2)) |
| `files` | archived, behind the same prompt |
| `config-overlay` | the key is removed from the file in place, in the same prompt, and its provenance entry goes with it ([R3 (pack drop)](#pd-r3)) |

Three rules decide what counts as dropped:

- **The set is the one the config NAMES, not the one that resolved.** A fetched pack whose remote
  is unreachable resolves to nothing, and to a retire pass keyed on the resolved set it looks
  dropped. For a briefing that mistake heals on its own, but an archived skills tree does not
  come back until the user goes digging in the state dir. An `--assert` over an unresolvable pack
  is refused outright ([the dispositions](host-apply-staleness.md#the-dispositions)), so the
  retire pass meets an incomplete set only in a dry run, where this rule keeps the preview
  honest. The briefing prune reaches the same outcome another way: it retires nothing while the
  pack set is incomplete.
- **Emptying `packs` still retires.** With nothing to render, the apply still runs the retire
  pass against an empty configured set. That is the most complete drop there is.
- **An unknown set is refused.** A caller that passes no configured set would otherwise read as
  "every pack is gone" and archive everything yolo ever delivered.

**The evidence of ownership is self-contained.** The two host ownership records (the per-entry
record that `files` and per-entry skill delivery share, and the composed-skills record) each map
an absolute path to the pack that wrote it. So they answer "whose was this?" without the dropped
pack's manifest or tree, which may be gone from the machine. A namespaced skills subtree is also
recognized by its own plugin marker (`hostskills.YoloPluginOwner`), consulted only for a
directory no record already owns: for a wrapped plugin the marker names the *plugin*, not the pack
that delivered it. The marker scan looks in the skills destinations the candidate packs declare,
so a dropped pack whose `into` no other pack names leaves no discoverable subtree. That gap is
narrow, and accepted. A record whose path is already gone is dropped without a prompt, since
nothing is lost.

**The prompt.** One confirmation covers every path and every key a drop left behind, grouped by
pack. It appears only when something would actually move. A dry run never prompts and prints
`would archive` and `would remove key` lines instead, and a nil or EOF stdin reads as **no**. A
decline leaves all of it, with no partial application, and says so. It also leaves the exit
status unchanged: nothing the user asked for failed, and a non-zero exit would make every
scripted `--assert` after a drop look broken, with no non-interactive way to answer. A record is
forgotten only after its path has moved, so a path still in the home is never read as the user's.

A silent archive would be recoverable, and it is still the wrong shape. The user's action was
*edit a config list*; the consequence is *files left my real home*. Those are far enough apart
that the action is named at the moment it happens.

**The `config-overlay` half reads the provenance record, because nothing else knows.** An
overlay folds in below the owning surface's managed layer and leaves no mark in the file's
bytes. The per-key host provenance record is the only place "a pack put this here" was written
down (`entrypoint.PruneHostOverlayKeys`). A key is eligible when the record attributes it to the
dropped pack as `config-overlay:<pack>` or as `retired:config-overlay:<pack>`. Which of those is
on disk depends only on whether a render has run since the drop, so accepting only one spelling
would make the prune work in only one posture. Four conservatisms each keep a key rather than
remove one:

- **`host` is never touched**, so a key the user set, even one whose name a pack also uses, is
  out of reach.
- **A key a live layer still claims is not an orphan**, whatever the record says (`liveClaims`,
  which ignores `defaults`, since that layer only fills an absent key). The record holds one
  winner per key, so when two packs contribute one key and the one it names is dropped, the
  record alone would call a live key an orphan. An `--assert` would self-correct through its own
  render. A dry run would not, and would print `would remove` for a key the next assert keeps.
- **An unparseable file yields nothing.** The render refuses that file loudly, once.
- **An unknown active set is refused**, as above.

Two cases are out of reach on purpose. A dynamic managed table (the `mcpServers` block) folds an
overlay's entries into a wholesale table attributed `computed`, and the next apply regenerates
that table without them (`regenerateManagedTables`); a second remover would race it.
`retired:managed` and `retired:computed` are the owning pack's own keys, which is a different
axis. A pack that contributes an overlay and nothing else still raises the prompt by itself. A
removed key is not archived, unlike a path: a delivered path may carry the user's edits, while a
key is the pack's own assertion, and putting the pack back in `packs` restores it exactly.

<a id="the-retired-provenance-label"></a>

### The `retired:` provenance label

An `rmw` render has no layer fold, so its provenance record is derived by replaying the write
order: every key the file already has starts as `host`, and each live layer then claims its
own. Drop the pack that contributed a key and nothing claims it, so yolo's own output reads
`host`, *the user set this*. That mislabel is **provenance laundering** *(the name the
drop-retirement work gave it)*, and it feeds itself: once a key reads `host`, every mechanism
that asks "did yolo write this?" answers no, forever, although the true answer was in the
record one apply earlier.

So the render rewrites a key to `retired:<the layer that last claimed it>`, for example
`retired:config-overlay:dropme`, when all three hold (`retireUnclaimed`):

1. this render derived `host` for it;
2. the previous record attributed it to a layer yolo **force-writes** (`agentcfg.LayerAsserted`:
   `managed`, `computed`, or `config-overlay:<pack>`);
3. the key is still in the file.

- **Sticky.** A retired key stays retired, and keeps naming the original layer rather than
  nesting (`agentcfg.RetiredOf`). Without that the fix would only delay the laundering by one
  apply.
- **A prefix on the previous label, not a bare token or a second column.** The record stays one
  `key<TAB>layer` line, so every reader parses it unchanged. The label is not `host`, so
  nothing mistakes the key for the user's, and it is not `config-overlay:<pack>`, so a reader
  asking "did my pack win this key?" correctly answers no.
- **`host` and `defaults` are never retired.** Retiring a user's key is the same laundering in
  reverse, and the direction that costs something: a prune reading the record would delete it.
  A default is written once, fill-if-absent, and its value is the user's from then on.
- **Fail-safe.** A missing or unreadable previous record proves nothing and changes nothing.
  Corruption inside a readable record is skipped line by line, and only a closed set of exact
  tokens can claim a key, so one bad byte cannot relaunder a surface.
- **`Compose` never emits it.** A fold renders only from the layers it has, so a key no layer
  claims is simply not in the file, and there is nothing to launder. The provenance parity table
  asserts that no first-render host record carries a retired label
  (`provenanceparity_test.go`), so a retirement that ever fired without a previous record would
  fail the table rather than invalidate its premise.

The reader is `yolo config diff`, which reaches a surface whose only finding is a retired key and
reports it as written by a past apply for a pack that no longer asserts it
([provenance](#provenance-and-what-config-diff-can-say)).

## The derive slot

A surface whose content depends on live configuration — which MCP servers are set, which LSP
servers are enabled, which provider a profile selected — cannot be static data. That dynamic
layer is the one place a pack runs Lua, and it is tightly bounded.

A pack ships `derive.lua` at its root and registers producers. There are two registrations,
each with a key space of its own: `yolo.derive(agent, surface, fn)` produces a surface's
computed layer, and `yolo.env(agent, fn)` emits process environment (see
[`providers.md`](providers.md)).

```lua
yolo.derive("opencode", "config", function(ctx)
  -- ctx's source tables are live and read-only.
  -- return the computed layer for opencode's `config` surface.
end)
```

The contract:

- A `derive` function is a **producer**: it returns the computed layer (a config value),
  which the engine folds in at the `computed` slot. It runs *before* the merge — it does not
  mutate the composed file.
- Its inputs are **live source tables**, read-only, and the set is closed and core-owned: a
  pack *projects* from these into its tool's dialect, and never invents a new source.
  `DeriveCtx` in `internal/agentcfg/luahook` is the enumeration.
- `ctx.tombstone` is a sentinel that round-trips to Go `nil` so a key can be deleted — bare
  Lua `nil` in a table just drops the entry, which cannot express "delete this key" — and
  `ctx.empty_array` is the sentinel for an intentional empty JSON array, which Lua cannot
  distinguish from an empty object.
- `yolo.model_for(alias)` is the one helper beside the two registrations: it resolves a model
  alias for the selected provider to `"<provider>/<id>", "<id>"`, or `nil`, and never reads
  another provider's aliases. Asked for a [tier alias](providers.md#tier-aliases) the provider
  lacks, it warns at boot and does not refuse. A pack that renders yolo's tiers into one
  extension's own config file (an [*adapter pack*](providers.md#extensions-that-launch-agents), a term
  the [extension survey](../research/extension-model-defaults.md) coined)
  uses it to map them onto that extension's names
  ([OQ-XM1](providers.md#oq-xm1)).
- `ctx.in_full(t)` declares that `t` — the value of a TOP-LEVEL key — is a table the derive
  regenerates in full: its entries track a live table, so an entry on disk this run did not
  produce is yolo's own stale output. A first migration's adoption takes such a table whole,
  and `hostTableKeys` counts only such tables among the ones the host writes by replacement;
  at those two readers, a table returned without it claims only the leaves it names. Refused
  nested, around an array, and around a non-table.
  ⚠ **The jail's `rmw` arm does not read the declaration yet.** On an `rmw` surface
  `regenerateManagedTables` still clears and rewrites EVERY object-valued key of the computed
  layer, declared or not, so a table there that a derive means only to assert leaves of is
  regenerated whole in a jail while the host merges it. No shipped `rmw` surface returns such a
  table; what `rmw` should do with one awaits a ruling
  ([the residual](config-ownership.md#in-full-tables)).
  Shipped derives reach the sentinel through a local guard so an older entrypoint, whose `ctx`
  lacks it, still runs them. The reverse pairing is not covered: a newer entrypoint handed an
  older derive (the packs are staged from the host binary) sees no declaration at all. That
  pairing arises only when `YOLO_REPO_ROOT` names a source tree newer than the host `yolo`, and
  the only refusal of it is the launch-time check comparing the binary's commit stamp with that
  tree's `HEAD` (`version.SourceSkew`, overruled by `YOLO_ALLOW_SOURCE_SKEW=1`, and silent for
  uncommitted changes)
  ([`CO13`](config-ownership.md#co13)).
- It runs in the sandboxed Lua VM, and it must be deterministic.

The VM (`luahook.GopherLuaVM`, pure-Go gopher-lua, vendored so the hermetic image build works
offline) is **the derive path's alone**: the `luahook` package's whole identity is the pack derive
sandbox. It opens only the base, string, table and math libraries and then strips every forbidden
global by subtraction — no `os`, `io`, `require`, `package`, code loaders, `print`, environment
reassignment or the `math` library's random-number generator — so a script's only channel in or
out is the context the VM marshals. A run is bounded
by a wall-clock budget, and a Lua error surfaces as a loud Go error carrying file and line, never as
a partial computed layer. `internal/agentcfg`, the compose engine, does not link Lua at all; the
config-composition pipeline has no user-supplied script slot.

<a id="lt-p1"></a>

> [!WARNING]
> **The sandbox pieces in `luahook` look like transform leftovers and are shared core.** Until the
> config transform was removed ([`OQ-LT1`](#oq-lt1)) the package served two callers, and the
> removal was a SPLIT, not a deletion (P1 (transform removal): `derive.lua` runs exactly as it did,
> and every proof of the *shared* sandbox was re-expressed on the derive path before the
> transform's tests went). `openSandboxLibs`, `extraStrippedGlobals`, `ForbiddenGlobals`,
> `wrapLuaErr` — whose `lua transform error:` prefix is a wording leftover, not a sign the
> function is dead — the marshallers and `GopherLuaVM` itself are what every shipped `derive.lua`
> runs on. `TestEveryShippedPackDeriveStillRuns` (`luahook/shippedpacks_test.go`) is the tripwire:
> it runs every `packs/*/derive.lua` through the real VM, across all three registration spaces,
> because a fixture script exercises only the API subset its author wrote. The
> `TestDeriveSandbox_*` tests carry the sandbox proofs themselves.

<a id="derive-determinism"></a>

> [!WARNING]
> **"Must be deterministic" is still partly a requirement on the script.** The sandbox enforces
> it for randomness: the `math` library is opened for its deterministic functions, and
> `extraStrippedGlobals` clears `math.random` and `math.randomseed` out of it, so a
> `derive.lua` calling either fails loudly instead of producing a different computed layer
> every boot (`TestDeriveSandbox_RandomnessUnavailable`). It does not enforce reference
> identity: `tostring()` of a table or a function prints the Go pointer behind it
> (`table: 0xc000…`, gopher-lua's `LTable.String`), so a script that keys on or emits that
> string still varies between runs. Nothing yolo ships does. The package doc and
> `sandbox.go` record the remaining gap.

<a id="oq-dr1-options"></a>**[`OQ-DR1`](#oq-dr1) in full.** Opened 2026-09-25,
when `5c1bfa5d` closed the randomness half and recorded this one as open. *DR* stands for "derive";
the prefix is new with this question. The options, each with its cost:

- **(a) Leave it a requirement on the script.** Documented here and in the package doc; nothing
  yolo ships prints a reference. Cost: a third-party `derive.lua` that emits `tostring(t)`
  produces a different computed layer every boot, and nothing names the cause.
- **(b) Close it in the sandbox, as the randomness half was closed.** Replace the base
  `tostring` with one that renders a table, function, userdata or thread as its type name
  alone (`"table"`), so no Go pointer reaches the script. Cost: it must reach every path that
  renders a reference, not only the global `tostring`, or it becomes a partial fix that reads
  as complete.
- **(c) Detect it at the output instead.** Run each derive twice and refuse a layer that
  differs between the runs. This catches every source of variation, not only this one. Cost:
  it doubles derive time on every boot, or covers only the shipped packs if it runs only in
  `TestEveryShippedPackDeriveStillRuns`.

**Settled decision:**

- ✅ <a id="oq-dr1"></a><a id="PK-D4"></a>**[`PK-D4`](#PK-D4) ([`OQ-DR1`](#oq-dr1)) — should the sandbox enforce reference identity too?**
  *Designer decision (2026-12-03, reversible by the owner; unbuilt).*
  **Option (b): close reference-identity leakage in the Lua sandbox**
  (`internal/agentcfg/luahook/vm.go`), replacing `tostring` (and ensuring `string.format`
  routes through it rather than gopher-lua's `LValue.String()`) so a table, function, userdata,
  or thread without a `__tostring` metamethod renders as its type name alone (`"table"`,
  `"function"`, `"userdata"`, `"thread"`), pinned by a test exercising every formatting path
  gopher-lua exposes and asserting no `0x` pointer appears. Matches how `math.random` and
  `math.randomseed` were closed. Rejected alternatives: (a) leaving non-determinism as an
  unenforced script convention; (c) double-executing every derive on every boot.

The **canonical MCP-server type** lives in core: `name → {command, args, env}`, open and
additively versioned, so a new transport is a new optional field that never breaks an
existing projection. Each agent pack's derive projects that canonical table into its tool's
shape — folding `command`+`args` into one array and renaming keys, or tombstoning a table out
of one file because that tool keeps MCP in another.

> [!WARNING]
> **The `yolo.*` set is a version boundary, and it reads tolerantly on the rendering side.** A
> `derive.lua` is staged by the host and executed by the in-jail entrypoint, baked at the last
> `just load` — so a script may legitimately call an API newer than the build running it.
> Reading a member this build never registered yields a no-op and one warning naming it,
> rather than failing the boot; the surface's own producer still runs. This landed after a new
> registration arriving in a shipped pack bricked every jail on an older image with a
> non-function call. The trade is the same one the unknown-kind rule makes: a **typo** in a
> registration is a warning at boot rather than an error. The one strict reader left is the
> host-side env composition, `packload.AgentEnv`, which refuses an unknown member by name.

This is the whole of pack-supplied logic. There is no reshape op DSL and no pack-supplied
effect code; a projection a fixed combine rule cannot express is a `derive` function, and
nothing else in a pack executes.

## Capabilities and supersession

A **capability** *(coined in this repo, 2026-08-13)* is a **named job** — not a name for the
thing that does the job. `claude-oauth-refresh` is *"serializing OAuth token refreshes so
concurrent consumers do not burn a single-use refresh token"*; the broker loophole is one
implementation of it, and a different implementation would serve the same capability. Not a
loophole name, and not a feature flag: the capability is the **invariant**, the loophole is
the **implementation**, and a pack should only ever have to know the invariant.

Two verbs, and the asymmetry between them is a principle in its own right:

```jsonc
// a loophole's loophole.toml (`serves = [...]`) — a statement about ITSELF
"serves": ["claude-oauth-refresh"]

// a pack manifest — a claim about SOMETHING ELSE, so it costs more to make
"supersedes": [
  { "capability": "claude-oauth-refresh",
    "because": "Bedrock overrides the OAuth path entirely; no token is ever refreshed" }
]
```

**`serves` is a bare string list; `supersedes` requires an object with `because`.** A claim
about yourself is cheap; a claim about another component is not. Saying "this is my job"
needs no justification. Saying "your job does not need doing" is an assertion about code you
did not write, and the person who later finds their loophole silently absent deserves a
sentence explaining why. The mandatory `because` is **printed wherever the supersession takes
effect** — `yolo loopholes list`, `yolo doctor`, `yolo pack footprint` — so the justification
travels with the consequence.

`serves` lives on the **loophole** manifest and travels *inside* the pack, and it is refused
on a pack manifest with a message naming the distinction: a statement about an implementation
belongs with the implementation. The gate is one field read in `Loophole.Active()`:

```
Active()     = Enabled && !Superseded() && SupportedHere() && RequirementsMet()
Superseded() = serves is NON-EMPTY  AND  every served capability is superseded by some selected pack
```

Supersession is **second**, beside `Enabled`, because both are decisions a user's
configuration made where the two below are facts about the machine; `InactiveReason()`
branches in the same order, which is what stops the gate and the explanation from disagreeing.

- **`every`, not `any`.** A loophole serving two jobs, one of them superseded, still has a
  job. Superseding *all* of them retires the loophole — an arithmetic consequence of retiring
  each job, not a separate "retire this loophole" power.
- **Non-empty `serves` is required.** Silence means "not participating", never a default
  claim, so adding this mechanism cannot change the behavior of any manifest that does not
  opt in.
- **Granularity is always per job, never per component.** There is deliberately no way to say
  "turn that component off": `enabled: false` exists for that and is honest about being a
  blunt instrument where this is a statement about work.
- **Two declarations naming one capability string is the mechanism working, not a
  collision.** A capability name is an **interface** — a rendezvous point — where a skill name
  is an **identity**. Bare strings, no prefix. The footprint claim for `supersedes` is a
  display label deliberately absent from the closed kind registry, so two packs superseding
  one capability cannot be reported as a collision.

> [!WARNING]
> **Supersede is NOT provide.** The test is: *after this pack is selected, does the job still
> need doing?* `supersedes` claims the DEMAND vanished, never that SUPPLY moved — and
> superseding when you meant providing silently stops the job being done with nothing taking
> over. Nothing in the system can detect it, because "I will do it instead" is exactly the
> claim `supersedes` does not make. There is deliberately no `needs: [<capability>]`: it
> would invent conflict resolution before the conflict exists, and it is purely additive if
> it ever bites.

> [!WARNING]
> **A supersession matching no `serves` REFUSES THE LAUNCH, and the commands you diagnose it
> with only report it.** The structure is refused at load on both decoders (an empty
> `capability`, a missing `because`, a duplicate, a control character: all version-invariant).
> The MATCH needs the loophole set, which `pack lint` and the in-jail entrypoint do not have and
> cannot get (the loopholes → config → packload cycle), so it is decided where the set exists:
> the host side of a jail launch refuses it among the pack pre-flights, over the packs it just
> staged; `yolo host --` and `yolo host env` refuse it through the same gate, over their own
> selection; and `yolo check` fails the same row. `yolo loopholes list` and `status` only warn, so the
> commands a user runs to find out what happened keep working. When the host `yolo` is provably
> older than the source tree it builds from, the refusal says so and names `just install`: a
> capability only a newer shipped pack serves is skew, not a typo. The message is most of the
> value: *"pack 'claude-bedrock' supersedes capability 'claude-oauth-refersh', which NO loophole
> on this machine serves — did you mean 'claude-oauth-refresh'?"* is a fix. See
> [`stringly-typed-references-principle.md`](stringly-typed-references-principle.md#as-built-diagnostics-and-enforcement).

There is deliberately **no yolo-owned registry of capability names**: core does not know what
an agent is, and a central registry would rebuild the registry the pack system exists to
avoid. Capabilities are declared by whoever holds the fact.

## A pack's own config keys

A loophole a pack ships gets settings under its pack's name — `[allow.<pack>]` in the TOML
user config, `loopholes.<name>.settings.<key>` in a legacy JSONC one — whose keys are
**declared and typed in the loophole's manifest**. Core validates them at the existing
validation point, resolves them from the user config, and writes them to a file it owns, the
same file that carries the project's grants
([`loophole-grants.md` §4.6](loophole-grants.md#46-how-a-grant-reaches-the-machinery)). A
setting is user scope unless its manifest declares `scope = "request"`, which lets a project ask
for it under `[requests.<pack>]`, approved at the gate ([LG-D15](loophole-grants.md#LG-D15)).
`yolo config-ref` is the authority for the config keys;
[`writing-loopholes.md`](../../userguide/guides/writing-loopholes.md) is the authority for the
manifest block. The four halves are `internal/loopholedecl/settings.go` (declare),
`internal/config/validate_loopholesettings.go` (validate), `internal/loopholes/settings.go`
plus `internal/cli/run/loopholesettings.go` (resolve and write).

> [!WARNING]
> **An opaque settings map is a trust regression regardless of where it is placed.** If core
> validates only "it is an object", it cannot tell one key from another — and the
> user-scope-only refusal on a loophole's `env` exists precisely to keep `LD_PRELOAD` out of a
> host daemon's spawn environment. Opacity does not dodge that rule; it launders it. So the
> keys are typed and declared, from a closed type set: a free-form JSON Schema would put
> validation outside core's hands and be a second config system.

An unknown key inside a pack's settings is checked against the declaration, so a nested map
keeps the closure intact.

**Delivery is a file yolo owns, named by a manifest token** (`{settings}`, exactly as the
manifest already names the socket and the state dir). **A path is the one thing a spawn may
carry**, and the *contents* are written by core after validation rather than by whoever edited
the config: config supplies **values**, never **environment**. It also closes a hole rather
than relocating one — a daemon reading the raw config per request would let an edit change what
it reveals with no approval gate, so a core-written file makes the settings **launch-frozen**.
The one part that changes live is the project's grants, which only `yolo config apply` rewrites,
after the gate.

> [!WARNING]
> **The settings file must never cross into the jail.** A loophole with a `jail_daemon` gets
> its state dir bind-mounted into the container, and an ABSENT `state_files` means the *whole
> directory* crosses — so writing resolved settings there published them to the agent,
> including a key declared user-scope whose entire purpose is to stay out of the agent's
> reach. The `0600` is no barrier: a jail's agent runs as UID 0. The combination is now
> **unrepresentable**: a manifest declaring `settings` AND a `jail_daemon` must declare
> `state_files`, and may not list the settings file in it — both refused at load
> (`loopholedecl.refuseSettingsFileCrossingIntoTheJail`, pinned by
> `TestSettingsFileMayNotCrossIntoTheJail`), so the manifest fails and the loophole vanishes
> rather than leaking. Excluding one file from a mount the author declared was rejected as a
> carve-out the author cannot see.

> [!WARNING]
> **A user-scope list is a ceiling a workspace cannot narrow — only widen.** The config merge
> union-merges every list at every depth, and the replace-wholesale exception was deleted
> precisely because a workspace value replacing the user's is what let an agent-editable file
> decide what entered the jail. So for an allowlist the weak, agent-writable scope can only
> **add** capability. The answer is that **no setting is set in both files**: a key deciding
> which resources a project reaches is a valued grant kind; a key shaping what a granted resource
> shows (`host-processes`' columns) is a request-scope setting, asked under the project's own key
> and approved as a gate line, replacing the user's default rather than merging with it.
> `scope = "workspace"` on a setting is refused at load ([LG-D5](loophole-grants.md#LG-D5),
> [LG-D15](loophole-grants.md#LG-D15)).

A workspace **may** supply values that reach a host daemon, and the conditional is the whole
ruling: **as long as they go through the config-change gating**. A project's
`[requests.<pack>]` values (the process names a `host-processes` grant shows, the device globs a
`serial` grant opens) and a workspace's `brokered.<source>.repos` list are such values, approved
as lines at the gate ([`loophole-grants.md` §4.2](loophole-grants.md#42-the-approval-in-two-layers),
[`workspace-widening.md`](workspace-widening.md)). What closes the gap is that the
approval record lives in host-side state the jail never mounts, and a non-interactive launch
does not auto-accept a changed config. **If either is ever reverted, this answer goes with
it:** a workspace-supplied value reaching a host daemon is only as strong as the approval that
admits it.

There is no `enabled` for a pack's loophole: it runs whenever its pack is selected, and what
the manifest declares beside its settings is what can be granted, under `[[grants]]`
([`loophole`](#loophole)).

Scope is a **host-notch** property only. Inside a jail the config directory is a read-write
bind of the workspace's own tree, so user-vs-workspace is not a boundary there.

## Selection and the load path

### The `packs` key

Packs are selected by the `packs` config key, **user scope only** — a workspace config naming
a pack is a hard error, because a workspace is agent-editable and travels with the repo.
Nothing is active by default: an empty `packs` yields a jail with no agent, and says so at
launch (`run.warnIfNoPacks`). `internal/config/validate.go` hard-errors on the retired
`agents` key on the host.

**One exception, by name: `selected_by_default`.** A pack's `pack.toml` may set
`selected_by_default = true`, and the key is honored for the packs yolo ships (embedded packs)
only: a local or fetched pack that declares it is refused when it resolves, naming the line to
delete. `config.LoadPacks` appends such a pack after the configured entries and before the
implicit local pack, unless the config already names it, and `warnIfNoPacks` does not count it,
so a config with no agent still says so; `yolo pack ls` lists it as selected by default. The
one pack that sets it is `cgroup-delegate`, whose loophole can only limit the jail itself
([PD-13](loophole-grants.md#PD-13), [LG-D13](loophole-grants.md#LG-D13)). It cannot be turned
off yet: its per-workspace `off` arrives with [LG-D9](loophole-grants.md#LG-D9).

A TOML config names each pack by its handle, through `[pack_sources]`, as
[pack names](#pack-names) describes. A legacy JSONC config, still read, takes three source forms:

```jsonc
"packs": [
  "claude",                                              // a pack yolo ships, by bare name
  "file:///home/me/code/my-pack",                        // a local directory
  "git+ssh://git@github.com/org/repo//subdir?ref=main"   // a fetched pack (ref mandatory)
]
```

The object form adds `name` and `only`/`exclude` globs, for per-project narrowing of a shared
corpus. A config still carrying the retired `allow_exec` is refused as an unknown key, because
a key that does nothing must not be accepted quietly.

<a id="oq-pk1-background"></a>**Background to [`OQ-PK1`](#oq-pk1), below**, which asks for the safe
subset of packs [`OQ-MP7`](mcp-configuration.md#OQ-MP7) ruled a workspace config should
be able to declare. The hard case the ruling names is an
`mcp` entry, which is code that runs unconditionally at jail start in a home holding real
credentials, so the rule has to say why that is acceptable or admit content kinds first and
leave executable kinds to a second ruling. The ruling asks for
[`OQ-WS1`](agent-briefings.md#oq-ws1) (the same question for skills) to be ruled in
the same sitting, and names R5 in [`loophole-system.md`](loophole-system.md#principles) as the
wording it amends. It blocks
[the retirement](mcp-configuration.md#the-retired-mcp_presets-key) of
`mcp_presets`, because that ruling moved the workspace-scope boundary a workspace-writable key
would retire across; the `mcp` kind and `packs/chrome-devtools` were built ahead
of it on 2026-10-05 ([MP-D8](mcp-configuration.md#MP-D8)). Its answer also
decides whether the compose engine's `workspace` layer, which nothing fills today, ever gets a
producer ([the layer](#config-surfaces-and-the-compose-engine)). *PK* stands for the `packs`
key; the prefix is new with this question.

Options and a leaning drafted 2026-10-01, against the tree at `d4e435a3`. Five facts bear on
the subset:

- **A workspace config already runs code in the jail without a pack.** `mcp_servers` may name
  any command, and each MCP-enabled agent spawns it; `packages` builds into the image. Neither
  key is refused at workspace scope: no user-scope-only refusal in `internal/config` names
  either. So for a workspace-selected MCP entry the new grant is the install its pack carries,
  not the execution.
- **Every source but a bare name reaches the host.** A `git+` entry makes the host fetch with
  the user's own git credentials ([fetch](#fetch-refresh-lock)), and a `file://` entry reads
  whatever host directory it names. On [OQ-MP7](mcp-configuration.md#OQ-MP7)'s
  axis, host reach rather than install, only a pack yolo ships, named by its bare name, reaches
  nothing at selection.
- **The skills half is already ruled another way.** [`OQ-WS1`](agent-briefings.md#oq-ws1)
  was ruled on 2026-09-27: the workspace became a skills source of its own, at the lowest
  layer, read by a confined reader rather than through a pack. So the same-sitting request is
  overtaken, and a repository's own skills need no pack.
- **Two kinds steer credentials, and that is ruled user-scope already.** A `provider` names
  where a key goes and a `profile` selects one, and the workspace refusals of both carry
  [`OQ-CS5`](providers.md#oq-cs5)'s reason: *"declaring the profile and activating it are two
  spellings of the same steering"* (`userScopeOnlyMessage`, `internal/config/profiles.go`).
- **Which shipped packs each option admits** is a fact about the manifests, and drifts with
  them. At `d4e435a3`, (a) below admits only `guardrails`, and (b) also admits `copilot`, `omp`
  and `wire-bridge`. Every other shipped pack declares a `loophole`, `intercept`, `provider`,
  `profile`, `machine`-scope `state` or a cross-workspace hook. Re-derive it from the kinds
  each `packs/*/pack.toml` declares.

The options:

- **(a) Content packs only, from the packs yolo ships.** A workspace may name a shipped pack by
  bare name when every contribution is one that runs nothing and reaches nothing outside the
  jail: `skills`, `briefing`, `files`, `config`, `config-overlay`, `config-list`, `env`,
  `models`, a `program` with no recipe, and `blocked-tool`. Any other kind refuses the entry and names the kind,
  and the executable kinds wait for a second ruling. *You see:* a repository that commits
  `"packs": ["guardrails"]` gets it for every collaborator. *You lose:* [OQ-MP7](mcp-configuration.md#OQ-MP7)'s own case. A
  `chrome-devtools` pack carries an MCP entry, so the scope demotion that ruling rejected stands
  for it until the second ruling.
- **(b) Shipped packs whose contributions all stay inside the jail, executable kinds
  included.** (a)'s set plus `program`, `service`, `adapter`, `autonomy`, workspace-scope
  `state`, the `per_jail_history` and `unshare_directory` hooks, and the MCP kind
  [the `mcp` kind](mcp-configuration.md#a-packs-servers-the-mcp-kind)
  adds. Refused: `loophole`, `reads-host`, `mount`, `intercept` (a forwarder into a loophole),
  `provider`, `profile`, `machine`-scope `state`, and the `shared_credentials` and
  `shared_directory` hooks, which reach every other workspace through a machine-wide store.
  *You see:* a repository commits `chrome-devtools` (shipped since 2026-10-05: a `program`,
  `files`, an `mcp` entry and an `autonomy` posture, all in this option's set), `copilot` or `omp`, and
  every collaborator's jail gets it. *You lose:* nothing a workspace has today. The cost is a
  workspace verdict every new kind must carry, as each already carries `MayBeReviewWorthy`.
- **(c) (b), plus a pack the repository carries.** A path inside the workspace names a pack in
  the repository. *You pay:* that tree is clone-populated and agent-editable, so it needs the
  confined reader workspace skills use (`confinedTree`,
  `internal/jailcontent/workspaceskills.go`) rather than the pack stager. And it reopens
  [Ruling 2](#open-rulings-2), whose reason still holds: *"A repository needs no distribution
  mechanism to reach files it already owns"*.

Whichever is ruled, R5's *"install is user-scope"* in
[`loophole-system.md`](loophole-system.md#principles) becomes a rule about host reach, as
[OQ-MP7](mcp-configuration.md#OQ-MP7) says.

**The question, each option in brief:**

- ✅ <a id="oq-pk1"></a>**[`OQ-PK1`](#oq-pk1) — which packs may a workspace config declare?**
  The user-scope rule above stands in the code, but
  [`OQ-MP7`](mcp-configuration.md#OQ-MP7) ruled on 2026-09-20 that it should not
  simply stand: define a **safe subset** of packs a workspace may declare, drawn on host reach
  rather than on install. The subset itself is not ruled.

  Options and a leaning drafted 2026-10-01, against the tree at `d4e435a3`; each option in full,
  and the five facts that bear on the subset, are [in the background above](#oq-pk1-background):

  - **(a) Content packs only, from the packs yolo ships.**
  - **(b) Shipped packs whose contributions all stay inside the jail, executable kinds
    included.**
  - **(c) (b), plus a pack the repository carries.**

  _Leaning:_ **(b).** [OQ-MP7](mcp-configuration.md#OQ-MP7)'s answer draws the line itself: *"it was to stop a workspace
  controlling what runs on the host. An MCP server for an agent inside the jail is not that."*
  The objection it left open, unconditional execution, is one a workspace already has through
  `mcp_servers`, so (a) would hold back MP7's own motivating case to guard a power the workspace
  keeps. Bare names only, because the other two source forms reach the host at selection. Not
  (c) yet: Ruling 2's reason still holds for content a repository owns, and the workspace skills
  layer already carries the case that wanted it most.

  **Answer:**
  > **Ruled in review 2026-10-23, none of the options for now:** no pack may be named at
  > workspace scope yet, `mcp_presets` is deleted outright (`sequential-thinking` with it), and
  > the browser is turned on only in the user's own config. The maintainer's instinct is (b),
  > but it gets its own design doc first: *"my instinct is B, but I think we need to step back
  > and write a design document here so that we're careful, because I think we do want this,
  > although it's got quite a lot of implications … for now to make progress here I guess
  > we're just saying it is a pack there's no way to turn it on in a workspace and MCP presets
  > is getting deleted that way we can take the design doc and implementation in time."* This
  > released the retirement of the key ([MP-D10](mcp-configuration.md#MP-D10)) and narrows
  > [OQ-MP7](mcp-configuration.md#OQ-MP7)'s "do not just lose it" to
  > "lose it until the workspace-packs design lands". That system is now built and documented in
  > [`workspace-packs.md`](workspace-packs.md).

- ✅ <a id="oq-acp4"></a><a id="PK-D5"></a>**[`PK-D5`](#PK-D5) ([`OQ-ACP4`](#oq-acp4)) — does pruning a shared pack need usage data to be anybody's job?**
  *Designer decision (2026-12-03, reversible by the owner; no code change).*
  **Out of scope: no usage telemetry (`yolo pack usage`) and no speculative `owner` manifest
  field.** Reading agent OpenTelemetry streams (`OTEL_LOG_TOOL_DETAILS`) would couple core to
  vendor-specific telemetry formats (violating Principle 2) and open a large observability
  surface for a human curation problem. Pruning a shared pack stays a human/team responsibility;
  a pack's git repository and `description` (already shown by `yolo pack ls`) identify its
  maintainer without adding an unused manifest key. Moved here on 2026-10-16 from the deleted
  `agent-config-packs.md` proposal (*ACP*: agent config packs), which kept the id.

### Pack names: handle, identity, namespace

<a id="pack-names"></a>A pack the user selects has **three names, each with one job**: the
**handle** is what config and yolo's own output call it, the **identity** is what yolo's records
key on, and the **namespace** is the word every name an agent sees for the pack starts with. All
three terms were coined by the pack-naming design, which graduated into this section; it was
verified on 2026-11-06 against `6d9c199f2`.

| Name | Read by | Example | Lives in |
| :--- | :--- | :--- | :--- |
| handle | the user: config, `yolo pack ls`/`explain`/`footprint`/`lint`, the launch's pack line, pack-keyed tables (`[allow."local/my-auth"]`), the briefing's provenance label | `acme/tools` | `packsrc.ParsePackReference` |
| identity | yolo's records: lock pins, fork pins, check records, build receipts, host program records, host-skills owners | `git:github.com/acme/yolo-packs//tools` | `packsrc.PackIdentity` |
| namespace | agents: a skill's name, a wrapped plugin's, a `files` landing, a `/ctx/host-…` directory | `acme`, so skill `review` is `acme-review` | `internal/packsrc` (naming), `internal/packname` |

The staged tree directory is a fourth spelling nobody reads: the handle escaped by `internal/slug`
(`_2f` for `/`), which is injective and never reaches an agent.

The principles, qualified *(pack naming)* because a bare P-number already means something here:

- <a id="pn-p1"></a>**P1 (pack naming) — each name has one job.** yolo's output reads the
  handle, state reads the identity, agents read names built from the namespace.
- <a id="pn-p2"></a>**P2 (pack naming) — an agent-facing name is a function of its own config
  entry.** It reads the entry's namespace, its `bare` setting, its pack directory and its skill
  directory, never another selected pack. Adding, removing or reordering packs changes no
  delivered name ([PN-D3](#PN-D3)).
- <a id="pn-p3"></a>**P3 (pack naming) — a clash is refused, never resolved.** When two entries
  would deliver one name, yolo refuses, naming both entries and the one step that fixes it. The
  step is never "rename a skill": it is choosing a namespace, setting `bare`, or, for a defect
  inside one author's namespace, selecting only one of the two packs ([PN-D4](#PN-D4)).
- <a id="pn-p4"></a>**P4 (pack naming) — nothing an agent sees is escaped.** Every name yolo
  composes for an agent is lowercase letters, digits and single hyphens, no longer than the
  strictest limit any agent states ([Current values](#current-values)): the only spelling every
  agent yolo delivers to carries.

#### The handle

The handle is the TOML spelling of a `packs` entry. A shipped pack is named bare (`claude`;
`yolo/claude` is accepted), a child of the conventional local pack directory `local/<name>`, a
pack inside a `[pack_sources]` entry `<source>/<name>`, and a repository that is one pack is
listed as a table, `{ git = "https://github.com/owner/repo" }`, whose handle is `<owner>/<repo>`.
Only a shipped pack may be named without a source, and an unknown source is refused, naming
`[pack_sources]`. The handle is never a record key and never an agent-facing name. A legacy JSONC
`packs` list is read by the older entry reader and carries no namespace, so its packs land under
the names they always had.

<a id="pack-identity"></a>

#### The identity, and the identity index

A pack's **identity** is the canonical place it is read from, independent of what the user calls
it:

| Pack | Identity |
| :--- | :--- |
| shipped | `yolo:<name>` |
| a local directory (`local/…`, or a path source) | `dir:<physical path>`, symlinks resolved as `packsrc.LocalDirectoryIdentity` does |
| a pack inside a git source | `git:<normalized repository>//<subdirectory>`, never a ref |
| a repository that is one pack | `git:<normalized repository>` |

An identity that cannot be told (a local directory that does not exist, an address that does not
parse) is empty, and such a pack is never matched to another, so nothing moves for it.

**Records keep their handle keys, and the identity index says whose they are**
([PN-D10](#PN-D10), [PN-D15](#PN-D15)). The **identity index**, a file beside the user config,
maps each identity to the handle its records are under. The first read of a selection compares
the two and moves records with the same idempotent moves `yolo config migrate` uses
(`configmigrate.ReconcilePackRecords`). Those reads are the launch's and `yolo host apply`'s pack
refresh, `yolo pack install` and `update`, and `yolo pack source rename`.

- **A renamed handle's records follow it.** Renaming a source moves no state, re-pins nothing and
  rebuilds nothing.
- **A moved pack starts over once, visibly.** Its earlier records are set aside under a parked
  handle no config can write, and come back if that identity is selected again.
- **An identity first seen adopts the records under its handle**, which is how every record
  written before the index joined it, unless their pin was locked for another place: those are
  that place's, and are set aside for it. A pack renamed by hand before the index existed is found
  by the address its pin was locked for.
- **A move whose new key already holds a record leaves both**, says which, and keeps that
  identity's index entry, so every later read tries the move again.
- **The prune in `yolo pack install`/`update` drops only records no identity claims.** A parked
  handle's, and those of an indexed pack that is not selected now, are kept for its return.
- **An omitted-ref git pack whose handle changed reads its pin by that address** until its records
  move, so a rename never re-pins or updates it.

Shipped packs and read-only verbs (`yolo check`, `yolo pack status`) move nothing, and nothing
moves inside a jail: the records are the host's. The common case, nothing renamed or moved, reads
the index and takes no lock.

> [!WARNING]
> **A launch that read the config before a concurrent `yolo pack source rename` wrote it moves
> the renamed packs' records back to their old handles, and the next read moves them forward
> again.** The rename and the reconcile share no lock that spans reading the config. Each move is
> reported, nothing is lost, and no pin changes. Do not "fix" it by re-keying the record files
> on the identity, which would make every record writer and reader identity-aware to save a
> once-per-race bounce ([PN-D15](#PN-D15)).

<a id="pack-namespace"></a>

#### The namespace

A pack's **namespace** is the word every agent-facing name of the pack starts with. The user chose
it or accepted its default, and it never depends on the selected set.

| Entry | Namespace |
| :--- | :--- |
| a shipped pack | none: delivered bare (but see [`shipped_skill_prefix`](#shipped-skill-prefix)) |
| `<source>/<pack>` | the source key, `<source>` ([PN-D11](#PN-D11)) |
| `local/<pack>` | `<pack>`, normalized: `local` is yolo's word, not the user's, so each local pack is its own namespace |
| a repository that is one pack | its last segment, normalized |
| a pack listed on its own with `namespace = "…"` | that word |
| an entry or source with `bare = true` | none: delivered bare |

A source's namespace is its key, chosen when the source is named, with no second spelling: a
`namespace` on a `<source>/<pack>` entry is refused, naming the rename. `namespace` and `bare` on
one entry are refused as contradictory, and so is `namespace` on a shipped pack. A user-written
word (a `namespace` value, a source key that becomes a namespace, `shipped_skill_prefix`) must
already be lowercase letters, digits and single hyphens; anything else is refused with the legal
spelling printed. A source key outside that set still loads, since an older migrator wrote folder
names as keys, and is refused only where it would become a namespace, naming the legal spelling
and the `yolo config set` line that marks the source bare. An author's word (a pack or skill
directory, a plugin manifest's name) is normalized instead: lowercased, every other character a
hyphen, runs collapsed, ends trimmed (`packname.Normalize`).

**`bare` is the user's promise that an entry's names will not meet anyone else's.** It is safe
for packs the user writes, and every way it can break is one of [the clashes](#pack-name-clashes),
never a rename. A bare entry is left exactly as it was named before namespaces existed: no
character or length rule applies to its names, and its `files` landing and `/ctx` directory keep
their old spelling.

<a id="delivered-names"></a>

#### Delivered names

| Thing | Namespaced | Bare |
| :--- | :--- | :--- |
| a skill | `<namespace>-<skill>`, at every agent ([PN-D8](#PN-D8)) | `<skill>` |
| a wrapped plugin | `<namespace>-<plugin manifest name>` | the manifest name |
| a `files` landing, a `/ctx/host-…` directory | `<namespace>-<pack>`, or `<namespace>` for a pack that is its own namespace | the spelling it had before namespaces |

yolo writes a skill's delivered name as its directory name and as the `name` field of its copy of
`SKILL.md` (pi and Copilot key a skill on that field), and a plugin's as the `name` field of its
copied manifest. **The pack's own files are never edited**; only the copy is. A delivered name
longer than the limit is refused, naming the pack and the skill. Built-in skills and the workspace
skill layer are not namespaced. One skill has one name at every agent, in a jail and at the host
alike.

A pack manifest's `skills_tier = "namespaced"` changes no name ([PN-D9](#PN-D9)). It still decides
one thing: a wrapped plugin is delivered whole only when its wrapper sets it; a wrapper that does
not delivers the plugin's skills alone, named like any other skill, and refuses its hooks and MCP
servers by name ([PN-D14](#PN-D14)). `yolo pack lint` warns of the key on a pack that wraps no
plugin, where it changes nothing.

`yolo pack ls` shows each entry's handle and namespace; `yolo pack explain <handle>` lists each
skill under its delivered name.

A worked example:

```toml
[pack_sources]
dotfiles = { path = "~/.dotfiles/yolo-packs", bare = true }   # the user's own packs
work = "~/src/work-packs"                                      # a team's packs, namespaced
acme = { git = "https://github.com/acme/yolo-packs" }         # a third party's, namespaced

packs = [
  "claude",
  "dotfiles/matt",
  "work/deploy",
  "acme/tools",
  "acme/lint",
  { pack = "local/scratch", bare = true },
  { git = "https://github.com/alice/tools" },
  { git = "https://github.com/bob/tools", namespace = "bob" },
]
```

| Entry | Namespace | Ships | Agents see | `files` landing |
| :--- | :--- | :--- | :--- | :--- |
| `claude` | none (shipped) | its skills | their own names | `claude` |
| `dotfiles/matt` | none (`bare`) | `review`, `commit` | `review`, `commit` | `matt` |
| `work/deploy` | `work` | `deploy`, `review` | `work-deploy`, `work-review` | `work-deploy` |
| `acme/tools` | `acme` | `review`, `configure` | `acme-review`, `acme-configure` | `acme-tools` |
| `acme/lint` | `acme` | `check` | `acme-check` | `acme-lint` |
| `local/scratch` | none (`bare`) | `notes` | `notes` | `scratch` |
| alice's `tools` | `tools` (its last segment) | `fmt` | `tools-fmt` | `tools` |
| bob's `tools` | `bob` (chosen) | `fmt` | `bob-fmt` | `bob` |

Three packs ship `review`, and the agent sees three names. Removing `acme/lint` or adding a pack
changes no other entry's names; dropping bob's `namespace` is refused, because both repositories
are then `tools`.

> [!WARNING]
> **The jail rebuilds each pack from its tree record, not from config.** A naming field added to
> `config.PackEntry` that the tree record does not carry silently reverts to the handle in the
> jail, and `config.ResolvePack` returns early for a shipped pack, so a new field must be copied on
> both paths. **The delivered-copy change predicate compares the rewritten bytes**, because the
> copied `SKILL.md` carries a rewritten `name`; comparing against the pack's original makes every
> apply look changed.

<a id="pack-name-clashes"></a>

#### Clashes

Every case below is refused at `yolo check`, at the launch (a host-side pre-flight, before any
container exists) and at `yolo host apply`, naming both entries and the step. **yolo never renames
anything to resolve a clash** ([P3 (pack naming)](#pn-p3)); the skills half is
[the collision warning](#skills-collision).

| Clash | Example | Step named |
| :--- | :--- | :--- |
| two entries with one namespace word, or one `files` landing | two repositories named `tools`; `local/acme` beside source `acme` | `namespace = "…"` on either entry |
| two delivered names that hyphenate alike | namespace `a-b` with skill `c`, namespace `a` with skill `b-c` | a different namespace for either |
| two bare entries ship one skill, or a bare entry ships a shipped skill's name | a bare `review` beside another bare `review`; a yolo release that starts shipping a name a bare entry uses | exact `yolo config set ...` (`NamespaceStep`) to give one entry a namespace, `yolo pack remove <pack>` for a removable pack, or rename your own skill in a local pack, then `yolo check` ([`SCM-D2`](#SCM-D2)) |
| two packs in one namespace ship one skill | `acme/tools` and `acme/lint` both ship `review` | select only one; the defect is the source author's ([PN-D6](#PN-D6)) |
| one pack ships two names its namespace delivers alike | `Review_It` and `review-it`, both `acme-review-it` | rename all but one in the pack, or list it bare with the exact `yolo config set` line |
| a whole wrapped plugin's inner skill meets another pack's skill at an agent that lists plugin skills bare | pi or Copilot sees the plugin's inner `review` beside another `review` | exact `yolo config set ...` (`NamespaceStep`) on the other bare pack, `yolo pack remove <pack>`, or rename your own local skill, then `yolo check` ([`SCM-D2`](#SCM-D2)) |

These refusals are between selected packs. A pack skill named like one of yolo's built-in skills
is not one of them: layer priority holds, the workspace below the built-in skills below shared
packs below the local pack, so the pack's copy wins in a jail
([the workspace layer](agent-briefings.md#the-workspace-layer)). Identical skill content under one
name is not a clash. A third party's names are namespaced by a word the user chose or accepted, so
two third-party packs cannot clash unless the user marked one bare.

<a id="grouped-skill-collision-refusals"></a>

**Grouped, actionable skill collision refusals (`SCM-D1`–`SCM-D3`).** Three pure stages keep
skill collision refusals concise, uniform, and free of internal storage paths across launch,
`yolo host apply`, and `yolo check`:

- **Grouping across destinations ([`SCM-D1`](#SCM-D1)):** `hostskills.Collisions(dests)` remains
  the pure per-destination detector, while `hostskills.GroupCollisions(cols)` collapses collisions
  that share the same colliding `Name`, canonical ordered `Claims` sequence, and computed
  resolution `Step` into one `CollisionGroup` holding sorted unique `Dirs`, ordered by `Name` then
  first `Dir`. Collisions with differing claims or steps across destinations stay separate (for
  example a wrapped plugin's inner skill colliding at `pi` and `copilot` while Claude Code
  namespaces it away). All three refusal surfaces — `hostskills.CollisionError` (launch, attach,
  `RenderHostSkills`, `ComposeInto`), `reportSkillCollisions` (`internal/cli/applyhostskills.go`),
  and `yolo check` (`internal/cli/check/packs.go`) — count `len(groups)` with singular/plural
  grammar and print each `CollisionGroup.Message()` once.
- **Concrete CLI-verb next steps ([`SCM-D2`](#SCM-D2)):** `internal/packsrc/naming.go` computes
  `NamespaceStep` when a non-shipped pack is resolved bare: `scope.source.AcceptNamesStep()`
  (`yolo config set pack_sources.<key>.bare false --user`) when `[pack_sources.<key>]` sets
  `bare = true`, and `entryBareStep(origin, ref.Name, table, false)`
  (`yolo config set packs[<i>].bare false --user`) when the entry sets `bare = true` (empty for
  shipped packs, which take `shipped_skill_prefix`, and for the conventional `local` pack).
  `NamespaceStep` flows beside `BareStep` through `packsrc.PackReference` → `config.PackEntry` →
  `packload.Pack` (and `packload.PackTreeRecord` so an attach reading `pack-trees/.live` preserves
  the exact command) → `jailcontent.PackSkillSource` / `hostskills.Layer` → `hostskills.Claim`,
  together with `Local bool`. `Collision.step()` emits concrete `yolo` commands (`NamespaceStep` /
  `yolo config set ...`, `yolo pack remove <pack>`) plus local-skill rename guidance where
  applicable, ending with `then run \`yolo check\``, and never offers retired remedies (`RENAME`,
  `skills_tier`, `/<pack>:<skill>`).
- **Pack-relative display paths ([`SCM-D3`](#SCM-D3)):** `Pack.DisplaySourcePath(path, home)`
  formats source paths for `PackLayer` (`Layer.SourceOf`): non-local packs (`!p.Local || p.Official`
  — fetched git packs and embedded/shipped packs) return pack-relative slash paths
  (`skills/<name>`, trying `p.Root` then `p.SourceRoot`) so internal storage paths
  (`packs/trees/<sha>`, `embedded-packs/<hash>`, `pack-trees/<id>`) never leak into user-facing
  refusals; local non-official packs (`file://` packs and `~/.config/yolo-jail/local`) return
  `packsrc.TildePath(p.SourcePath(path), home)`. `Pack.SourcePath` stays unchanged for non-display
  callers.

<a id="renaming-a-source"></a>

#### Renaming

- **A source:** `yolo pack source rename OLD NEW` rewrites the `[pack_sources]` key, every handle
  that uses it and every pack-keyed table (`[allow."OLD/pack"]`) in one confirmed edit of the user
  config. It lists every agent-facing name that changes (the key is the namespace), re-reads and
  re-plans the file after the confirmation and refuses if it changed, then moves each pack's
  records to its new handle. It fetches nothing, updates no pin, and accepts a git source without
  a `ref`. `--dry-run` only shows the plan; `--yes` answers the question. In a jail it prints the
  `yolo host-run` line that makes the edit on the host, with `--yes`, since that line has no
  terminal to answer it. A hand edit of the key and its handles works too: the next first read
  finds each pack's records by its identity.
- **A pack listed on its own:** set or change its `namespace`.
- **A pack's own name, or a skill's:** the author's words. A user who wants different ones forks
  the pack.

<a id="shipped-skill-prefix"></a>

#### Shipped skills and `shipped_skill_prefix`

In config, the absence of a source marks a shipped pack completely: only a shipped pack may be
named bare. In agent-facing names a shipped skill and a skill from a bare entry look alike, and
`yolo pack explain` and the skill's description say where it came from. Shipped skills carry no
marker by default ([PN-D13](#PN-D13)). **`shipped_skill_prefix`**, a user-scope-only key (a
workspace value is refused and never read), makes every skill yolo ships, built-in skills
included, `<prefix>-<skill>`. It is the user's word, set once, and depends on nothing selected;
the names it produces are checked against every other like any name. The briefing and the
built-in skills' references to one another name the delivered skills. A pack's skill named a
built-in's bare or prefixed name is that built-in: in a jail it overrides it, except that yolo's
generated `jail-mechanics` still overrides a pack's under either name, delivered at its own name
and never beside the pack's; at the host either name is refused as a clash.

<a id="pack-name-migration"></a>

#### Migration

- **`yolo config migrate` writes `bare = true` on every entry and source it converts**
  ([PN-D7](#PN-D7)), so every skill, plugin, `files` landing and `/ctx` directory keeps the name it
  had before conversion. A source the old config never named takes its folder's name with no
  prompt, and the conversion offer lists every pack whose handle changes, old beside new
  ([PN-D12](#PN-D12)).
- **A config an older migrator converted carries no `bare`**, so its sources and `local/<pack>`
  entries now get their default namespace. While its user config directory still holds the
  migrator's `.pre-migrate` backup, `yolo check`, the launch and `yolo host apply` warn of each
  such pack, naming every renamed skill and moved landing old → new, and two commands: one keeps
  the old names, the other keeps the new ones and silences the warning
  (`packload.DefaultNamespaceRenames`). The migrator says so when it writes the backup.
- **Records:** the first read of a build with the identity index records, for each selected
  pack, the handle its records are already under; nothing moves except a pack whose pin was
  locked for another place.
- A `files` landing or namespaced subtree written under an older escaped or nested name is
  archived as composition residue at the next apply.

### Fetch, refresh, lock

**A host launch fetches and refreshes git packs itself, and the ref decides what moves**
([`OQ-PF1`](#oq-pf1)). `yolo pack install` and `update` still exist, but neither is required.

- **Where it runs.** Once per launch, on the host, before any pack is resolved or staged. The
  jail launch runs it (except `--dry-run`, which materializes nothing), and so do the host
  commands that resolve packs for the real home: `yolo host -- <bin>`, before it composes or
  applies anything and whether or not host management is enabled, and `yolo host apply` and
  `yolo apply --at host`, before they render. It reaches every configured git pack and nothing
  else. An embedded pack ships in the binary, and a `file://` pack is a directory on disk, so
  neither ever touches the network. **In a jail it does nothing**: there is no pack store and no
  git credentials in there, and a nested launch resolves from the tree the outer launch staged.
- **What the ref decides.** The launch looks the ref up in the pack's local mirror, the bare
  repository the store keeps per remote, and acts on what it finds:

  | The ref is | The launch |
  | :--- | :--- |
  | not in the store (no mirror, or the mirror does not hold the ref) | fetches the remote and checks the commit out, the same code path `install` runs. A full commit SHA on no branch or tag of the remote (a deleted branch's, a pull request's) is then fetched by its id |
  | a full 40-hex commit SHA the mirror holds | never fetches. A commit is frozen |
  | a tag the mirror holds (`refs/tags/<ref>`) | never fetches. A tag is treated as immutable, so following a re-pointed tag takes an explicit `yolo pack install` or `yolo pack update` |
  | a branch (`refs/heads/<ref>`) | asks the remote with one `git ls-remote` at every fresh launch, and fetches only when the branch moved. Every pack's check runs concurrently under one 5-second deadline (`PackCheckDeadline`); a check that does not finish uses the mirror as it is, with a warning |
  | unreadable: git gave no answer about it (the lookup timed out, or git failed, as on a damaged mirror) | fetches nothing for it, since whether the ref moves is what could not be read, and reports the failure as a failed fetch is reported (below). Only git's own answer that the mirror lacks the ref counts as "not in the store" |

  There is no hourly throttle ([LPC-D1](local-pack-clones.md#LPC-D1)). A refresh time is
  recorded in the pack store only when a fetch succeeds. **A
  launch's fetch never moves a tag**, even one no pack in this launch is pinned to: the fetch
  updates every ref, so the launch puts back every tag it moved or pruned, and a tag pack of
  another workspace sharing the mirror stays where it was. "Refresh"
  here means re-fetching a pack's mirror; it is unrelated to a `program` contribution's
  `refresh` field, which is a program's own pre-launch step ([`program`](#program)).
- **A failed fetch** (offline, refused credentials, timeout), **or an unreadable ref, is not
  fatal when the ref still resolves locally**: the launch prints one warning naming the pack
  and the error (for an unreadable ref, the lookup and git's own error), and uses the commit it
  has. When there is no usable local copy, resolution fails as it always has, fatally and by
  name, and the message carries the fetch error, or git's error for a mirror git cannot read
  rather than a claim that the ref is missing. A ref that a fetch **succeeded** without finding
  (a typo in `?ref=`, a deleted branch) is fatal too, and says so: no later launch repairs it.
  Each launch-time fetch of a repository runs under one timeout, shorter than `install`'s,
  covering its clone or fetch and the checkouts after them, so a hung remote costs a bounded
  wait and then counts as a failed fetch. A repository's first fetch is its clone alone: the
  clone already holds every branch and tag, so no fetch follows it, except for a patch
  branch, whose remote-tracking refs a clone does not copy.
- **Every move is disclosed.** A pack delivered for the first time prints
  `Fetched pack <name>: <ref> → <short sha>`: one fetched now, or one whose repository and
  subdirectory the lockfile has no entry for (a monorepo's second subpath, which arrives
  without a fetch). A pack that moved off the commit its lockfile entry recorded prints
  `Updated pack <name>: <ref> <old short> → <new short>`. Nothing prints when nothing moved.
  Like every launch disclosure, these have no flag to hide them
  ([`OQ-RO3`](report-tiers.md#why-its-this-way)).
- **Concurrency.** Fetch plus checkout runs under an exclusive lock per mirror, and the
  lockfile's read-modify-write under an exclusive lock of its own; `install` and `update` take
  the same two. A launch that waited on another's fetch re-reads the refresh time, so two
  launches started together fetch a branch once.
- **Git hygiene is the install path's, and then some.** Every git run that receives objects
  (the clone, the fetch, the fetch of a pinned commit by its id, and a checkout of the partial
  mirror, which fetches blobs) runs with fsck-on-transfer, so malformed third-party content is
  rejected at the boundary, and with terminal prompts disabled, so a missing credential errors
  instead of hanging. **No other git run receives any.** In a partial mirror git fetches a
  missing object from the remote inside any command that reads it, so every other run, such as
  the lookup of a ref, has that turned off (`GIT_NO_LAZY_FETCH`): a commit the mirror lacks is
  "not in the store" to the lookup and arrives through the fetch. git added that switch in
  2.45; a git without it ignores it and still fetches such a commit during the lookup, without
  the check. A launch also
  runs git with no controlling terminal: ssh reads its host-key and passphrase prompts from
  the terminal rather than through git, so without that a first contact with an ssh host would
  stop the launch at a prompt. On a timeout it kills git's whole process group, transport
  helper included. `install` and `update` keep the terminal, so you can answer an ssh prompt
  there. A git pack is cloned into a content-addressed
  store: a bare mirror per repository and a checkout per commit. The mirror is a partial
  (`--filter=blob:none`) clone: it holds every commit and directory listing of the
  repository's branches and tags and of any commit a pack pins by its id, and a file's contents
  only once a checkout needs them. A
  checkout fetches the contents it lacks in one request before it starts, since git's own
  checkout would fetch each file separately, one connection to the remote apiece. A remote
  that does not support partial clone ignores the filter and sends everything.
- **A pack in a subdirectory checks out that subdirectory and nothing else**, so a pack living
  in a large repository downloads the contents of its own files, not the repository's. The
  subdirectory is matched literally: a directory named `p*` checks out that directory and no
  sibling the name would match as a pattern. Each commit and subdirectory gets a checkout of
  its own, created empty, so moving a pack to a new commit leaves no file of the old one
  behind, and a moving ref never corrupts an existing checkout. A pack at the repository root
  checks out the whole commit. A subdirectory that is a symlink or a submodule is refused, and
  so is a path through one, and the refusal names it. That holds for a link to another
  directory of the same repository too: with `packs/current` a link to `v2`, the address
  `//packs/current/mypack` is refused, and `//packs/v2/mypack` is the one to write. A pack
  root is never a directory a link in someone else's repository chose, which could be one
  on your machine. A symlink inside the pack that
  points out of it, to a sibling directory or an absolute path, refuses the pack
  ([its content rules](#what-a-pack-is-on-disk)); the sibling is not checked out, so such a
  link points at nothing in the store.

**What never fetches.** Every read-only surface resolves from what the store already holds and
stays offline: `yolo check`, `yolo check-deps`, config validation, and the agent footer's profile
read. `yolo check` also checks nothing out, since a checkout of the partial mirror can fetch.
It reports a git pack the store does not hold yet as a `[SKIP]`, a check that did not look,
saying the next launch fetches it, and a commit the store holds but has not checked out as a
`[SKIP]` saying the next launch checks it out. A `[SKIP]` never fails `check`. A ref a fetch
already came back without stays a `[FAIL]`, because every launch fails on it.

**A pack's own clone (`local`).** A direct git entry with a branch `ref` may name the user's clone of its
repository with `local` ([LPC-D7](local-pack-clones.md#LPC-D7)). The launch's check decides, per pack, which copy
runs, and writes the decision as the pack's launch record, `checks/local-<slug>.json` in the pack store
(`packsrc.LoadLocalCopyRecord`); `config.ResolvePack` reads that record, so every host surface agrees.

| The clone | Runs | Line |
| :--- | :--- | :--- |
| level with origin, or ahead, clean or dirty | the working tree | `working tree, equal to origin` or `N unpushed commits` |
| behind origin and clean | origin's tip | `clone is N behind origin and clean — git -C <clone> pull` |
| behind origin and dirty, diverged, or origin unreachable or without the branch | the working tree, as a warning | what is wrong and the step |
| absent, not a clone, on another branch, no remote naming the repository, no tracking ref, or the ref is a tag upstream | origin's tip, a warning except for an absent clone | the cause and the step |

- **The line** is `<pack>  local ~/src/tillr (working tree, …; N files)` or `<pack>  origin main <short> (…)`. The path
  is written with `~` for the home directory (`packsrc.TildePath`), also inside the commands the line names. **Every
  working-tree line ends its parenthetical with `; N files`**, the pack's file set ([What is staged](local-pack-clones.md#what-is-staged)), and a dirty tree
  adds `N uncommitted file(s)`, with `(M untracked)` when any are new, followed by `ignored (dirty = false; set dirty = true to include)` or `included (dirty = true)`. A launch, `yolo pack update` and `yolo pack
  install` print it, a warning to stderr with the `Warning:` prefix.
- **`yolo pack update` never writes to the clone**, never pulls, and claims no pin for a working-tree copy: the lockfile
  pins origin's copy only, and `yolo pack status` says `no pin` for a pack that has only run a clone. An update that
  cannot reach origin still fails, and the line says the clone runs unverified.
- **`yolo pack status`** reads the launch record and runs no git: the line, how long ago the last launch decided it, and
  that the next launch decides again. It says so for a pack no launch has decided, and for a record made for another
  `local` path.
- **`yolo check` and `yolo config check`** read the clone alone (`packsrc.Store.InspectLocalClone`: the path, the remote that
  names the repository, its tracking ref, HEAD's branch), with no network and no record written. A usable clone passes,
  an absent one passes with a note naming the `git clone`, and an unusable one is a warning with its next step. Neither
  runs in a jail, where the paths are the host's.

**The lockfile.** It records the asked-for `source`, the resolved `commit`, and the `ref`, and
nothing else. **There is no approval record in it, and the absence is a ruling rather than an
omission**: a field asserting an approval nothing enforces is worse than no field, and
`packsrc.LockEntry`'s own doc comment refuses to have one back without a design ruling. The
launch writes an entry for every git pack it resolved, the way `install` does, and saves the
file. It never prunes: dropping the entries of packs that left the config is `install`'s job,
and entries of packs the launch did not process are left alone. A launch never records a
`file://` pack, so only `install` writes a local pack's entry. The launch reads the lockfile
only to tell whether a pack moved. Resolution then stages the commit the refresh decided,
not whatever the shared mirror's ref names by then, so a concurrent fetch by another launch
or an `install` cannot slip in content this launch did not disclose. `yolo pack status` flags
drift between the config address and the lock.

**What `install` and `update` are for now.** Both force a refresh of every configured git
pack, a tag or a branch still inside its hour included, so either one follows a re-pointed
tag; a launch never does. `install` also prunes the lockfile and records local packs.
`update` is `install` plus the refresh of npm-declared programs ([`program`](#program)).

**Choosing a ref IS the trust decision.** A pack can run host code: a loophole's daemon, a
`reads-host` read, a render into the real home by `yolo host apply`. So host-side content must
never move silently, and two things keep it from doing so. The ref rule decides whether it
moves at all: pin a tag or a commit and it does not move until you change the pin or run
`install` or `update`. The disclosure lines
say when it did. Following a branch is consent to its author's next push, picked up within the
hour and announced when it lands. **A tag or commit pin is the shape for a pack carrying host
execution.**

`yolo host apply` resolves through the launch's own resolver (`config.ResolvePack`, called by
`cli.resolveConfiguredPack`) after the refresh has run, and **stages every filtered pack** —
embedded, local or fetched, any entry with an `only` or `exclude` — into a directory of the
process's own leased tree, which it reads for as long as the verb runs
([notch convergence](../plans/notch-convergence.md), item 5). An unfiltered pack is read in
place, after the same symlink check the launch's staging applies, because a copy would hold the
same files. So an entry's `only`/`exclude` decides what reaches the real home exactly as it
decides what reaches a jail, an embedded entry's included. A fetched pack with a symlink pointing
out of the pack is refused, as the launch refuses it. A local pack's symlinks, filtered or not,
are followed wherever they point, as the launch follows them
([OQ-NC9](../plans/notch-convergence.md#7-decision-ledger)). **An incomplete set is refused whole**: if any configured
pack cannot be resolved, `--assert` writes nothing and exits 1, naming each pack and its
reason. The dry run says it would refuse. A pack whose manifest has problems, the ones
`yolo check` and every launch refuse, counts as unresolvable here: it is named with each
problem, and the fix is in the pack, not a fetch
([NS-D14](#ns-d14)). For the
conventional local pack, which has no `packs` entry, the remedy names its directory. The
problems, and the declaration every host verb reads, come from the tree the entry's
`only`/`exclude` leave, as the launch loads it: a file the entry excludes is no problem, and a
`pack.json` it filters out is not read ([NS-D15](#ns-d15)).
The other host
verbs leave such a pack out and say so: `yolo host --` and `yolo host env` compose without it
(a profile only it declares refuses the launch, naming it), `--revert` keeps its keys recorded,
`check-deps` exits 1, the read-only `config` verbs report it, and `config promote` refuses to
write into it.

### Host-side staging, then jail-side render

- The host stages only the **selected** packs, into a **new pack tree per launch** under
  `AGENTS_DIR/<cname>/pack-trees` (delivered as `YOLO_PACK_ROOT`), because **the mount is the
  filter**. Embedded packs land under `_official/<name>`, configured ones at `<slug>`, and the
  [`needs` closure](#needs--conditional-pack-dependency)'s additions under `_official/` too. The
  tree carries its own record of which directory holds which pack, in load order.
- A dropped pack needs no unstaging: the next launch's tree never holds it. No launch writes a
  tree another launch staged, so a running jail keeps its own, and a staging that refuses takes
  its partial tree with it and leaves every other tree alone
  ([`OQ-PK2`](#oq-pk2), [concurrent launches](#concurrent-launches-of-one-workspace)).
- An **attach never re-stages.** It stages the config into a tree of its own, which nothing
  binds, to compare with the running jail's and to run the pack pre-flights, then discards it.
  Everything it composes on the host reads the running jail's tree.
- A declared pack that cannot be staged is a **fatal** error, and resolution failure is
  reported by name with the command that fixes it. A jail must not come up silently missing a
  pack it was told to load, and an empty pack view is **not** a deactivation signal.
- In the jail, the entrypoint renders every staged pack in **one loop with no switch on any
  tool name**: for each contribution it dispatches on `kind`. This loop is the concrete proof
  of principle 2.

**For a jail launch, what runs host-side is decided by dependency, not by preference**
([Rulings 3 and 4 (open rulings)](#open-rulings-3)). Only what needs the host runs there: the
image-build inputs, which feed a nix derivation built before any container exists, and anything
that reads a host file or a host credential, such as pack fetch and the lockfile, `host_files`
staging and the `host` layer. Everything that needs no host influence runs in the jail's
entrypoint: composing each surface, capturing in-jail edits into overlays, and writing the
sidecars under `<workspace>/.yolo/prism/`. **A running jail is re-rendered by each entry, from the
config frozen at launch plus that entry's own profile selection.** A surface inside a pack's
[`session_homes`](#session-homes) directory is rendered into that session's own copy and never into
the shared file; every other surface is rewritten for the latest entry. An agent's
edit to a composed file is folded into its overlay by the next boot's render
([`config-migration-to-prism.md`](config-migration-to-prism.md)), so only observability waits for a
restart, and nothing is lost.

### Concurrent launches of one workspace

Two launches of one workspace share one per-workspace directory, `AGENTS_DIR/<cname>`: the
skills and briefing staging a podman jail binds, and on macos-user the home-overlay and `/ctx`
trees its sandbox copies. On macos-user the two launches are two sandboxes. On podman and Apple
Container the second attaches to the jail the first started. They do NOT share a pack tree: each
launch stages its own ([`OQ-PK2`](#oq-pk2)), which is what this section's first fix became. Nor
do two macos-user sessions share a host-services dir: each publishes its endpoints into one of
its own and removes only that one
([`HSD-4`](jail-home.md#why-its-this-way)), after the second Mac run measured the first
session to exit removing the other's
([`OQ-HD10`](host-daemon-ownership.md#OQ-HD10)).

**What went wrong, MEASURED.** The first macOS run of
`TestMacosUserTwoConcurrentLaunchesOfOneWorkspace` (CI run 36240337031, commit `6eb92400`)
failed before either session was up. Launch B exited 1 with
`unlinkat …/agents/<cname>/packs/_official/claude: directory not empty`, and launch A warned
that its `claude-oauth-broker` module dir "is not a directory, so that loophole is NOT
active". Both launches staged into one shared tree, `AGENTS_DIR/<cname>/packs`, before any
lock, and staging cleared `_official/` wholesale, so each launch's clear raced the other's copy
into it and removed what the other was about to read. `TestTwoProcessesStagingOneWorkspaceAtOnceBothSucceed`
([`concurrentstaging_test.go`](../../internal/cli/run/concurrentstaging_test.go)) reproduced
the same `unlinkat` on Linux against the shared tree, because the staging code is
backend-agnostic, and passes now.

**A second defect, found in the same reading and needing no second launch.** Every attach
re-staged by clearing and copying: `_official/`, each configured pack's directory and each
skills directory. A bind mount captures an inode, and a directory that is removed and recreated
under a live bind leaves the jail looking at the removed one, which is empty. So an attach with
an **unchanged** config emptied the live jail's `files` trees and loophole module dirs, and its
agent saw its skills vanish until the copy caught up.

**Two fixes, the same day (2026-09-26).** The first opened the per-workspace launch lock at
staging and made every re-stage a sync (`internal/treesync`), so a second launch waited and an
unchanged file kept its inode. It kept the attach refresh exactly, and said why it stopped
there: per-launch trees would also close the race, but a running jail would then keep the tree it
booted with, which was a product decision. The maintainer ruled it ([`OQ-PK2`](#oq-pk2), option
(c)), and the second fix builds it: one immutable pack tree per launch. No launch writes a tree
another launch reads, so pack staging needs neither the lock nor the sync.

| Part of the first fix | What it is now |
| :--- | :--- |
| The launch lock opened at pack staging | It opens where each backend first touches what launches still share (below). Staging runs outside it |
| Every re-stage a sync | A pack tree is copied once, into an empty directory, and never re-staged. The skills staging is still synced on attach, so `internal/treesync` stays for that |
| An attach refreshed the pack tree a live podman jail binds | An attach writes into no pack tree; it reads the running jail's |

**What the lock is still for, and why each one is correctness rather than courtesy.** The lock
(`holdLaunchLock`, [`flock.go`](../../internal/cli/run/flock.go)) now covers:

1. **The attach-or-create decision** on podman and Apple Container. A workspace has one
   container name, and two launches deciding at once could both create it. Before the staging
   fix (`84e6d661`) the lock covered only the create side: a launch took it after its first
   attach look and its config-change prompt, and then looked again. Since that fix the whole
   decision is inside the window. It is taken at the top of `runContainer`, before the orphan
   sweep, so a reaped orphan of this workspace leaves its host-services dir to this relaunch.
2. **The skills and briefing staging** under `AGENTS_DIR/<cname>`. Every launch of the workspace
   writes it — a fresh launch, and an attach refreshing it from the running jail's tree — and a
   podman jail binds it. Two concurrent syncs of one destination race: one removes the other's
   temporary sibling as an entry its source lacks, and the other's rename then fails.
3. **On macos-user, the content trees built from that staging** (the home overlay and the
   `/ctx` tree), which the orchestrator's stage copies for the sandbox, and the orchestrator's
   own bootstrap-through-stage window. The lock opens in `Run`'s native arm just before
   `refreshJailBriefings` and is handed to the orchestrator (`AcquireWorkspaceLockFor`), which
   releases it before the agent.
4. **The attach's contract gate** ([`attach-skew.md`](attach-skew.md)).
   A gate that restarts the jail continues into the fresh launch under the same hold, which is
   what makes the stopped jail's teardown leave its host-services dir to the relaunch.

| Arm | Opens | Released |
| :--- | :--- | :--- |
| podman, Apple Container: fresh launch | top of `runContainer` | handed to the jail's keeper at its spawn, which releases it once the container is running (`awaitRunning`, keeper.go) |
| podman, Apple Container: attach | top of `runContainer` | once the contract gate has passed and the skills and briefing staging is refreshed, before the exec |
| macos-user | before `refreshJailBriefings` | by the orchestrator, before the agent |
| any other return | | `Run`'s deferred release |

**What it no longer covers.** Pack staging, on every backend. And on macos-user the host-daemon
start, which runs from the launch's own tree: two launches' spawns can contend again, so
[`OQ-HD10`](host-daemon-ownership.md#OQ-HD10)'s experiment measures the spawn flock on
its own, as it would have before the staging fix.

**What it costs.** A second launch of a podman workspace waits for the first launch's attach
decision and fresh window (config-change prompt, image load, host-service start), and an attach
waits for any other launch's window. That has been so since the staging fix put the attach
decision and the config-change prompt inside the lock; before it, only the create side was. It no
longer waits for the other launch's staging.

**What is left:**

- **Loophole state retirement is still config-driven.** A pack dropped from `packs` has its
  loophole state archived by the next launch of any workspace, an attach included
  ([retirement](loophole-system.md#retirement-what-happens-when-a-pack-goes-away)), while a jail
  that booted with the pack keeps its tree and, until it stops, the daemon its launcher started.
  That was true before per-launch trees (an attach then also removed the pack's tree), and the
  ruling does not reach it.
- **An attach still refreshes the skills and briefing staging**, from the running jail's own
  packs. So pack content in them does not change on attach, but yolo's built-in skills, the LSP
  plugin `lsp_servers` renders, and the config-driven parts of the briefing still do, as before.
  None of that is read by the jail's binaries, so it is not pack-contract skew.
- **macos-user copies each run's host pack tree into a unique guest sibling**,
  `/Users/Shared/yolo-staged/packs/<cname>.<host-tree-leaf>`. `macosuser.StagedPackTreeRoot` derives the suffix
  from that run's staged host-tree leaf; `macosuser.StagePackCommands` reserves the destination
  exclusively and copies into it before guest consumers start. It never merges with or replaces
  an existing destination, and the legacy workspace-keyed tree is untouched. The bootstrap
  environment and the session environment both set `YOLO_PACK_ROOT` to this run's tree, so a
  later run does not redirect an existing session to new module bytes. The launch removes its
  tree once no sandbox-account process may still read it, and `yolo prune --apply` removes one a
  launch had to keep ([JD-12](macos-user-provisioning.md#JD-12)). This is source behavior, not a
  Mac observation: native ownership and modes, Seatbelt execution, and real
  overlapping-session/restart behavior remain **UNMEASURED**.
- **A lock file that cannot be opened** warns and leaves the launch unserialised, because the
  workspace lock is a courtesy (`acquireWorkspaceLock`).
- <a id="oq-pk3-background"></a>**Background to [`OQ-PK3`](#oq-pk3), below: what a host daemon
  loses when its launch's tree goes.** The question was asked about a host-scoped singleton, which
  outlived the jail that started it and so could outlive the tree its `{loophole_dir}` named.
  [`HD-R1`](host-daemon-ownership.md#HD-R1) (built 2026-10-06) retired that scope: the
  strict manifest loader refuses `host_daemon.scope: "host"` and the tolerant one reads it as
  `"jail"` with a note, so every host daemon is spawned by one launch and ends with it. What is
  left is narrower: a daemon declaring `detach` still finishing a request after its jail ended,
  which outlives its launch's tree by at most its upstream deadline. No shipped pack is affected
  either way: the shipped credential daemons self-exec `yolo internal daemon …`, and the one shipped
  `{loophole_dir}`, the audio pack's, is a per-jail bind.
- ✅ <a id="oq-pk3"></a><a id="PK-D6"></a>**[`PK-D6`](#PK-D6) ([`OQ-PK3`](#oq-pk3)) — a host daemon that names `{loophole_dir}` in its
  `host_daemon.cmd` resolves it inside the launch's own tree.** *Designer decision (2026-12-03,
  reversible by the owner; no code change).* **Closed as dissolved by
  [`HD-R1`](host-daemon-ownership.md#HD-R1).** Since `HD-R1` retired host-scoped
  singletons (2026-10-06), no host daemon outlives its launch except a `detach` straggler
  briefly finishing one in-flight request (whose executable is already loaded), and no shipped
  pack names `{loophole_dir}` in a `host_daemon.cmd` ([the background above](#oq-pk3-background)).
  Rejected alternatives (now unnecessary): tree-retention veto in the orphan-staging reaper, a
  separate content-addressed copy of module dirs, or refusing `{loophole_dir}` in
  `host_daemon.cmd`.

- **Not verified on the macOS backends.** The unit and integration tests run on Linux podman.
  Whether `TestMacosUserTwoConcurrentLaunchesOfOneWorkspace` reaches its sessions, and whether an
  Apple Container attach finds its tree through the host record, are for a Mac run to show.

#### <a id="oq-pk2"></a>✅ [`OQ-PK2`](#oq-pk2) — does a running jail keep the pack tree it booted with?

**Answer:**

**Ruled (c), 2026-09-26, and built the same day:** one immutable pack tree per
launch, plus a notice on attach (`newPackTree` and `noteBootedPackSetDiffers`, pinned by
`TestASecondLaunchNeverTouchesTheFirstLaunchsTree` and
`TestAnAttachWritesNothingIntoTheRunningJailsPackTree`). Chosen with the attach-skew stopgap
([`attach-skew.md`](attach-skew.md#pack-contract-skew-and-the-release-decode-check)):
an attach that re-stages hands a running jail pack contracts its binaries may not read, and
per-launch trees close that class. The options as they stood: an attach re-staged the tree a
live podman jail had bound, so after a config change the jail's `/ctx/packs` showed the new pack
set. Nothing in the jail is re-rendered from it
([above](#host-side-staging-then-jail-side-render)).

- **(a) Keep the attach refresh.** What shipped until this was built, with a residual boot-window
  mix: the first launch's lock was released once its container was running, which could be
  before its entrypoint had read `/ctx/packs`.
- **(b) One immutable tree per launch.** The jail binds its own tree at `/ctx/packs` and keeps
  it until it stops. Its trees are collected when its container is known gone, the way the home
  skeleton is ([`OQ-BH10`](jail-home.md#oq-bh10)). This closes the
  boot-window mix, and it drops the lock's reason to span the macos-user host-daemon start.
- **(c) (b), plus a notice on attach** when the config's pack set differs from the one the jail
  booted with.

**Recommendation: (c).** Under (a) a live jail is inconsistent after a changed-config attach:
the launchers, config and shims a dropped pack rendered at boot stay, while its tree goes.
Under (b) the jail stays whole until it restarts, and the notice says a restart is needed.

**What was built** ([`packtree.go`](../../internal/cli/run/packtree.go); tests in
[`packtree_test.go`](../../internal/cli/run/packtree_test.go),
[`concurrentstaging_test.go`](../../internal/cli/run/concurrentstaging_test.go),
[`packprune_test.go`](../../internal/cli/run/packprune_test.go) and
[`attachpacktree_test.go`](../../integration/attachpacktree_test.go)). A running jail sees the
packs it booted with at `/ctx/packs` for as long as it runs, however the config changes. An
attach after a change prints, on stderr, which packs were added, removed or changed and that
`yolo stop` then a launch picks them up. A selection only the configured packs can satisfy (a
profile only a newly added pack declares), and a jail tree this yolo cannot read, take the
attach-skew disposition ([OQ-SK1](attach-skew.md#why-its-this-way)): the
restart prompt at a terminal, a refusal naming the restart elsewhere, and
`YOLO_ALLOW_ATTACH_SKEW=1` to attach delivering nothing. The mechanism choices, each made to build
the ruling and none changing it:

1. *Implementation decision.* **Where a tree lives.** `AGENTS_DIR/<cname>/pack-trees/<UTC
   stamp>-<random>` (`paths.PackTreeRoot`, `os.MkdirTemp`, mode 0755), with the old layout
   inside it: `_official/<name>` and `<slug>`. Beside the home skeleton's root, so the reaper that
   removes a gone jail's whole `AGENTS_DIR/<cname>` reaches it the same way.
2. *Implementation decision.* **A tree records its own packs**, in `_pack-tree.json` at its
   top level (a name no pack slug can spell, as `_official` is not): each pack's name and directory, in the order the launch loaded them. An attach
   rebuilds the jail's pack set from it, and the directories alone cannot say it: a configured
   pack's directory is its slug, not its name, and the order decides precedence (later wins for
   skills and briefing prose). The jail's loader skips every top-level file, so the record renders
   as nothing.
3. *Implementation decision.* **An attach finds the running jail's tree through a host-side
   record**, `pack-trees/.live`, naming the tree. The fresh container path writes it before its
   container starts, holding the launch lock an attach also takes, so no attach finds the
   container without it; it is removed with the tree, and only while it still names that tree, so
   a late teardown cannot remove a restart's record. Not the container's environment or mounts:
   Apple Container copies the tree into a home the jail can write, and host code must never read
   that copy (`run.acPackRootRel` says why), so only a host record identifies the host tree there,
   and one mechanism serves both backends. A missing record, or one naming a gone tree, falls back
   to the shared tree a jail launched before this change binds, except on Apple Container (item
   13). When neither is there, the attach composes from the configured packs, as every attach did
   before, with a warning that it could not find the jail's tree and cannot say whether they
   differ. A tree that is there and will not load is item 11's case, not this one. The jail's tree
   is untouched either way.
4. *Implementation decision.* **An attach still stages the config**, into a tree of its own that
   nothing binds. It needs it to compare with the jail's tree, and it keeps refusing a config
   whose packs fail the pre-flights, as every attach did. It is discarded once the attach commits,
   before the exec, so an all-day session does not keep it; on a refusal it goes when `Run`
   returns. A contract gate that restarts the jail continues with that tree as the fresh launch's.
5. *Implementation decision.* **Every host-side reader of an attach reads the jail's tree**: the
   channel, the injected launch flags, the skills and briefing refresh, and the loophole and
   supersession records the briefing's loophole list reads. When the two trees' content is equal
   the declarations are byte-identical, so what `Run` composed from the configured tree is reused.
   When it differs, the channel is composed again over the jail's packs with the environment
   `Run` already hydrated (a second `env_sources` pass could prompt twice), and the launch flags
   are injected again, disclosed only when the command differs from the one already disclosed. An
   attach starts no host daemon, so no daemon reads a staged loophole dir on that path.
6. *Implementation decision.* **The notice** goes to stderr after the `Attaching` line (the
   attach's stdout opens with that line and then belongs to the command), names each pack added,
   removed or changed, and is silent when nothing differs. "Changed" compares a digest of each
   pack's directory: every entry's path, type and execute bit, and every file's bytes. So an
   embedded pack a newer yolo ships differently counts, which is exactly the skew case.
7. *Implementation decision.* **When a tree goes.** The fresh container path hands its tree to the
   container just before it starts (`Options.packTreeHeld`), and `forgetGoneContainer` removes it
   on the runtime's answer that the container is gone, at each of the three ends where the launch
   sees it end; "could not ask" removes nothing. A tree no container holds goes when `Run` returns:
   a refusal, an attach, a `--dry-run`, and a macos-user launch, whose sandbox copied the tree at
   its bootstrap and whose host daemons, which run from it, have stopped by then. A launch killed
   without a teardown leaves its tree to the reaper, the residual the home skeleton accepted
   ([`OQ-BH16`](jail-home.md#oq-bh16)).
8. *Implementation decision.* **The shared tree a pre-change jail binds** (`AGENTS_DIR/<cname>/packs`,
   `paths.LegacyPackStagingDir`) is never written. An attach to such a jail reads it, naming a
   configured pack by the config entry whose slug its directory carries (on podman; item 13 says
   why not on Apple Container), and takes item 11's disposition when it will not load. The first fresh container
   launch whose runtime answers that no container of the name exists removes it, since only such a
   container could bind it. A macos-user launch never removes it: it has no liveness question it
   can ask about an older native session, so the reaper does.
9. *Implementation decision.* **No contract tag.** An attach writes no pack tree, so it asks
   nothing of an older jail's binaries, and it finds an older jail's tree on the host side
   (`launchContractTags`' comment records this).
10. *Implementation decision.* **The lock's new placement** is the table above: the pack tree left
    the window, and what stayed in it is what the launches still share.
11. *Implementation decision.* **A jail tree that is there and will not load is a known
    difference**, and takes the attach-skew disposition rather than item 3's warning. It is the
    common legacy case, not a corner: this build's loader refuses v0.10.0's claude, which declares
    the `claude_plugins` hook this build removed, so every jail v0.10.0 launched with claude binds a
    tree this build cannot read. Composing from the configured packs there delivered the newer
    shape, claude's list-valued `api_key_env_name`, into a jail whose derive reads it as a string,
    which is the ride-along [OQ-SK1](attach-skew.md#why-its-this-way) rules
    out. Not a tolerant read of the old tree: the host's loader is strict by design, `TolerateSkew`
    is process-wide and in-jail only, and a read that drops what it does not know composes from a
    guess at the jail's packs. Under the acknowledgment such an attach writes nothing: no channel,
    and no skills or briefing refresh, since the only packs to refresh from are the configured
    ones. Pinned on the last release's real packs
    (`TestAnAttachToAJailTheLastReleaseLaunchedNeverRidesAlong`), which the release-decode allowlist
    cites.
12. *Implementation decision.* **A selection the jail's packs cannot serve takes the same
    disposition**, where the first build refused it outright. [`OQ-SK1`](attach-skew.md#why-its-this-way)'s terminal arm applies to
    every attach that cannot be made compatible, so at a terminal the attach asks
    `Restart jail now? [Y/n]` and a yes continues into the fresh launch, still holding the lock, as
    a missing contract tag does. The headline names the packs the jail lacks (`this jail was
    launched without zai`), since the composition's own error tells the user to declare a profile
    their configured pack already declares. Under the acknowledgment the command still carries the
    jail's own launch flags.
13. *Implementation decision.* **On Apple Container the shared tree is not the booted set.** That
    backend copied it into the jail's home at the fresh launch, and every attach before per-launch
    trees re-staged the shared tree afterwards, so it holds whatever the config said at the last
    entry. An Apple Container attach with no live-tree record therefore takes item 3's warning
    rather than reading the shared tree as the jail's packs. Every restart remedy an attach names
    there is `yolo stop`, as on every runtime, since `yolo stop` asks Apple Container with
    `container ls` ([JL-D79](jail-keeper.md#JL-D79)).
## The credential boundary: disclosure, not consent

**Host access is six crossings**: a host file read (a `reads-host` contribution, or a config
surface's own `readsHost` — one kind of crossing, disclosed identically, declared in two
places because only one of them can name a file that is not a surface's twin — or a
provider's `region_file`, which yolo reads on the host for one value and mounts nowhere, and
which is claimed as `reads-host` with a sentence saying so); a `mount`
directory or file read;
`program` via `installer`, a curl-to-shell install URL; `briefing` with `after: "host:…"`,
prepending the user's own briefing file; a wrapped **plugin's** code-running components; and a
shipped **loophole's** daemon, intercepts, host binds and devices. Static `env` is not host
access — its values are literal strings — and neither is `derive.lua`, which is sandboxed and
whose one escape (`yolo.env`) is the same field the static `env` channel already carries
literally.

A pack has an **origin**: embedded (ships with yolo), local (a `file://` directory the user
controls), or fetched (cloned from a git ref). **Origin does not decide host access.** It names
the delivery route — a fetched pack reaches the store by a fetch, at a host launch or at
`yolo pack install`, and gets a lockfile entry with a commit — and nothing more. `packload.HonoredHostFiles`,
`HonoredMounts`, `HonoredInstalls`, `HonoredLoopholes` and `HonoredPlugins` refuse nothing;
their `refused` return is retained and always nil, and a future refusal source must not quietly
refill them.

### Why there is no approval gate

Selecting a pack means writing `packs` in the user config, as the host user. `packs` is **user
scope only and inexpressible at workspace scope by construction** — that is the load-bearing
restriction, and it is the one that survives, because a workspace config travels with a repo
and is agent-editable. **An agent cannot add a pack.** So a prompt at `yolo pack install`
refuses an actor who has already passed a strictly stronger gate, which
[`../reference/gate-placement-principle.md`](gate-placement-principle.md) Test 1 calls
theatre — and `internal/config/userlayer.go` already applied the same test, the same way, to
`--user-layer`, the other route into `packs`.

> [!WARNING]
> **Do not re-add a prompt, at `pack install`, `check`, `footprint` or the entrypoint.** The
> reason is not that prompting is unpleasant. The gate's original containment rationale — *a
> fetched pack must not `curl | sh`* — was refuted in-house: `npm install -g` runs
> `postinstall` from the same fetched tree, ungated, so the set refused one path to arbitrary
> in-jail execution while permitting another. **The absence is pinned, not merely documented.**
> `internal/packload/hostaccessgates_test.go`'s `TestNoFetchedPackHostAccessGateExists` walks
> every non-test `.go` file under `internal/`, `cmd/` and `packs/` over the **AST** and fails if
> any of fourteen named retired gate identifiers reappears (comments are exempt by
> construction, because the prose recording the deletion has to be able to *name* what it
> deleted). Its sibling `TestTheDisclosureThatReplacedTheGateIsStillWired` fails if the
> disclosure that replaced it goes missing, and `internal/cli/run/packnohostgate_test.go` is
> the behavioural half. **A hit in any of them is a claim that the ruling was reversed, and
> that belongs in [`trust-paths.md`](trust-paths.md) before it belongs in a
> `.go` file.** Deleting a row from the list to get green is the specific failure the test was
> rewritten to prevent: its predecessor enumerated the two gates *by name*, so a third gate
> copied into `yolo check` would have satisfied it vacuously. A scan for zero gates has no such
> hole.

> [!WARNING]
> **`npm install -g` and `curl | sh` really are treated alike now, and the asymmetry that
> remains is deliberate with a stated reason.** A reader who re-derives *"npm runs postinstall,
> therefore gating only the installer is inconsistent"* has found a real fact — it is just no
> longer an open finding. The distinction that survives is **when the bytes change**, not whose
> they are: an unversioned npm declaration re-checks the registry hourly, and a selector turns
> that off. Containment is not the discriminator, and cannot be: an npm package, an installer
> script, and a pack-shipped jail-side binary all execute inside the same sandbox.

> [!WARNING]
> **A digest-pinned installer script is not a digest-pinned binary.** An installer pinned by
> digest gives you *"the recipe is pinned"*, not *"what runs is pinned"*: the script fetches
> more at run time and those fetches are unpinned. A binary artifact has no second hop — the
> digest covers exactly what executes. Any rule that treats the two as equivalent because both
> carry a digest is overselling the installer case. This is why a pack-shipped downloaded
> artifact carries a mandatory `sha256`: the lockfile's commit pins the pack's *tree*, and a
> downloaded artifact is not in that tree, so without a digest "pinned pack" silently means
> "pinned manifest, unpinned executable".

### Transparency at every launch

The startup banner lists what each loaded pack reads this launch — its mounts, host-file
reads, installer URLs, host-prepended briefings, and env. **Disclosure is not consent**, and
that is the point: it stays because it tells the user what actually crossed, which no prompt at
install time can do.

Reads and executions print in different places, and the split is not cosmetic.
`run.notePackHostAccess` prints reads on the banner; host **execution** prints at the spawn
boundary, *before* the daemon starts (`startLoopholesDisclosed`), because for an exec a banner
line would be a notification that something already happened.

A third disclosure answers a question the other two cannot: **what did this launch do to the
command line I typed?** A pack's launch flags are injected after the binary the user named, so
`yolo -- copilot chat` runs `copilot --yolo chat` — and `--yolo` is `--allow-all-tools
--allow-all-paths --allow-all-urls` in copilot's own help. `run.injectLaunchFlagsDisclosed`
prints both argvs, one above the other, plus the pack that asked, and it is a WRAPPER around the
injector rather than a line beside it so the two cannot be separated by an edit. It prints
**only when something was actually added** — a flag the user already typed is not injected, and
a launch that rewrote nothing says nothing, because a disclosure that appears on every launch
saying "nothing" is how a disclosure surface becomes wallpaper. It is unsuppressible like the
other two ([`OQ-RO3`](report-tiers.md#why-its-this-way): a launch has no quiet mode).

> [!NOTE]
> **The same declaration has a second mechanism, and it discloses itself from inside the jail.**
> `entrypoint.packAliases` writes a `.bashrc` alias so an interactive `copilot` matches
> `yolo -- copilot`, and it builds that alias by running THIS INJECTOR over the bare argv
> `copilot` — the same function, the same `packload.LaunchInjection` record. It then states
> what it wrote (`entrypoint.discloseShellAliases`), at the boot that wrote it, because the
> host cannot: on the attach path it does not regenerate the file, and on macos-user it writes
> into a shell rc that backend's login zsh never reads. So there is no launch-stream line for
> the alias, and there is a boot line. Until 2026-09-13 there was neither, on the argument
> that `type copilot` prints the definition — a way to check the fact, never a way to be told
> it. Why the two mechanisms cannot become one:
> [`declaration-parity.md` §5.6](declaration-parity.md#unified-launch-flag-injection).

> [!IMPORTANT]
> **Which kinds the disclosure covers is DATA, not a switch at the print site.**
> `disclosureClasses` in `internal/cli/run/packloopholes.go` classifies every kind in
> `packdecl`'s closed set into read / exec / skip, and
> `TestDisclosureClassifiesEveryKnownKind` fails when a kind is added and not classified. The
> hardcoded set it replaced was wrong for a year and nothing noticed, because "which kinds does
> the disclosure cover" was a fact only the printer knew. An *unclassified* kind defaults to
> exec, so a new kind's claims are announced before anything spawns even before someone writes
> the row down — correct at runtime, loud in review.

**A wrapped plugin's code is disclosed as JAIL code**, a fourth class beside read, exec and skip
([`OQ-TP10`](trust-paths.md#OQ-TP10)).
The claim is reported under the `skills` kind, which stays skip, and is reclassified per claim
when the plugin runs code. What counts as code is a plugin's hooks, MCP and LSP servers,
monitors, `bin/` executables, a `subagentStatusLine` setting, workflow scripts and the
syntax-highlighting grammars an `experimental.syntaxHighlighting` names. Each counts whether any
of the plugin's manifests declares it or it sits at a default location a tool loads without
one: for Claude Code, `hooks/hooks.json` (classic hooks, and a hooks module's `modules` entry),
`.mcp.json`, `.lsp.json`, `monitors/monitors.json`, `bin/`, `settings.json` and `workflows/`
(grammars have none), and for GitHub Copilot CLI two more hooks files, a root `hooks.json` and
`com.github.copilot/hooks/hooks.json` (checked against Copilot CLI 1.0.91). A `modules` entry in
either, or in a hooks file only a manifest other than `.claude-plugin/plugin.json` names, is not
reported as a hooks module, because hooks modules are Claude Code's and Claude Code reads none of
those files. Every manifest is read, not
only the first found, because Copilot takes the first that parses while Claude Code reads
`.claude-plugin/plugin.json`. One component found more than one way counts once
([`pluginpack.Components`](../../internal/pluginpack/pluginpack.go); the table is
[trust-paths.md's](trust-paths.md#where-a-pin-would-change-the-outcome)). That one reading feeds every report:

| Where | What it says |
| :--- | :--- |
| every launch, every backend | one counted line per pack, `<pack>: 1 wrapped plugin runs code in the jail — hooks (1), mcpServers (1), monitors (1), bin (1)` (`run.notePackJailCode`, unsuppressible). When a hooks file names a hooks module under `modules`, the JavaScript or TypeScript file of a Claude Code [mod](https://code.claude.com/docs/en/plugins/mods/overview), the line adds that Claude Code runs it inside its own process and the `claude plugin validate <dir>` command that lists what it calls |
| `yolo pack footprint` | `plugin:<name>  wrapped agent plugin declaring hooks, … — RUNS CODE ⚠ review` |
| `yolo pack init --from-plugin` | one line per component, with `⚠ RUNS CODE` and the file or directory that carries it |
| `yolo host apply` | at a namespaced destination, `<plugin>:<component>  … delivered — <what it does> once your tool loads the plugin` under `--verbose`. At a flat one, the component refused by name in the default view, and kept out of the copy |

A plugin of skills, commands, sub-agents, output styles, themes and a main-session `agent`
setting alone runs nothing and stays off the launch. A flat delivery refuses by name every component the same reading reports, prose ones
included, because a flat skills dir can carry none of them.

## Command surface

| Verb | What it does |
| :--- | :--- |
| `yolo pack init [dir]` | scaffold a valid skeleton (`briefing/<pack>.md`, an example skill, `README.md`); never a manifest |
| `yolo pack lint [--online] [dir]` | run the real staging executor **and** validate the manifest — every problem, not the first — then print the pack's footprint and every delivery, implicit broadcasts included, plus an info line for each conventional-looking file it will not ship (a root `AGENTS.md`, a subdirectory or non-`.md` file in `briefing/`). It reads each patch series as a launch does, and `--online` checks each series' upstream in a scratch mirror ([`patched-forks.md` PF-D63, PF-D64](patched-forks.md#PF-D63)) |
| `yolo pack add <handle>` / `yolo pack remove <handle>` | select or drop a pack in your user config's `packs` list, host only; `<handle>` is a shipped name, `local/<name>`, or a configured source's pack |
| `yolo pack migrate <path> [--dry-run] [--yes]` | rewrite a local pack's `pack.json` as `pack.toml` and move its plain content into the conventional layout |
| `yolo pack ls` | list configured packs and what each stages |
| `yolo pack explain <name>` | stage one pack and show what it stages and what it dropped (`file://` local only) |
| `yolo pack footprint [ref]` | claims + cross-pack collisions + review summary; `[ref]` may be an embedded pack name or a local path, so you can inspect a pack you are authoring |
| `yolo pack install` | force a refresh of every configured git pack, a tag or a branch still inside its hour included (so it follows a re-pointed tag, which a launch never does), materialize each commit into the store, write the lockfile, report whether each pin **moved**, prune the entries of packs that left the config. Optional: a host launch fetches a missing pack itself |
| `yolo pack update` | everything `install` does, plus the refresh of npm-declared programs |
| `yolo pack status` | show locked commits and flag config/lock drift |
| `yolo pack status <pack>/<name>` | print one selected fork's or built tree's build line whole, with its recipe digest: the digest a launch's disclosure block shows in the line's place ([`OQ-RO9`](report-tiers.md#OQ-RO9)) |
| `yolo pack series check [<pack-dir>] [--onto <ref>] [--online]` | checks each patch series in a disposable scratch copy; for a patch branch, reads its current recorded check and replays from existing mirrors without fetching. An absent or stale branch verdict names `yolo pack update` on the host or a launch; `--online` opts into a disposable scratch check that cannot write the durable record ([`patched-forks.md` PF-D65, PF-D98](patched-forks.md#PF-D65)) |

**No `yolo pack` verb asks a question, and `packMain` takes no stdin at all.** `install` and
`update` fetch and report; `series check` uses its current record without fetching for a patch branch,
or checks in a scratch copy it deletes for patch series and with `--online`, printing the git
commands that would change the pack rather than running them; `init` scaffolds a pack; every other
verb inspects. That is a property of the whole surface rather than an omission from one row: the
only reader ever threaded through here was the fetched-pack approval prompt. `install` and `update`
share the fetch body, a forced refresh of every git pack. `update` adds the refresh of npm-declared
programs ([`program`](#program)). The distinction a user cares about is *did my pins move*, which the
output reports directly, as a launch's `Fetched pack` and `Updated pack` lines do.

## What this does not license

- **Not a top-level config key per pack.** A contribution kind that declared one dies four
  ways: the inherit census is static and total-by-test in *both* directions, the inherit filter
  silently drops an unclassified key at the jail boundary, and the kind registry demands a
  Combine rule and a footprint claim string.
- **Not a route to `env` for a host daemon.** Settings are values written by core into a file;
  they are not a key/value channel into a process environment.
- **Not a reordering of validation after staging.** Two of the three `ValidateConfig` callers
  never stage at all, so there is nothing to reorder against.
- **Not pack content as an image input.** Content and config values are read at compose time;
  nothing about them needs to be in the derivation, and baking them would make editing a prompt
  cost a rebuild.
- **Not a claim that scope is a boundary in-jail.** User-vs-workspace is a host-notch property.
- **Not a second implementation of anything the framework owns.** A pack points at a loophole
  module rather than inlining its manifest; a pack projects from core's derive sources rather
  than inventing one; a pack requests a named hook rather than shipping its body.

## Why it's this way

Rulings a future change would otherwise undo, kept with their original IDs — those IDs are
cited from code comments and sibling docs, and this appendix is where they resolve. The two
rows marked *(profiles)* are the retired profile-variant design's, and resolve in full in
[`providers.md`](providers.md#the-profile-variant-rulings), which is the index for that arc's
other rulings. Ids from the folded-in designs keep
their original spelling and are QUALIFIED where the bare id already means something here:
*briefing defaults* (the `briefing/` convention — its P1–P6, R4 and R5 are
[in the `briefing` section](#briefing)) and *transform removal* (its P1, P3, R1 and R3 are
[in the derive slot](#lt-p1) and [the managed floor](#the-managed-floor)). [`OQ-AL1`](#oq-al1)
and [`OQ-AL2`](#oq-al2) come from the additive config-lists design, folded into
[the `config-list` section](#adding-entries-to-an-array-config-list); their ids are unambiguous
here, so they carry no qualifier. *Pack drop* qualifies the four rulings of the dropped-pack
retirement work, folded into [its section](#retiring-a-dropped-packs-host-output). Go comments
mostly cite them BARE: in the dropped-pack code (`applyhostprune.go`, `applyhostoverlaykeys.go`,
`hostoverlayprune.go`, the retire call in `cli.applyHostSurveyed`, and the dropped-pack checks in
`cli.applyHostSkills`) a bare R1–R4 is one of these four, and only a few comments add
"(pack drop)". Outside that code a bare R-number is not a pack-drop ruling: in `apply.go`'s
surface-ownership and overlay-provenance checks it is one of the config-overlay rulings below.
<a id="open-rulings"></a>*Open rulings* are the
five rulings of 2026-07-26 on where composition runs and what a dropped pack leaves: Rulings 2–4
are below, Ruling 1 is in [`config-migration-to-prism.md`](config-migration-to-prism.md#ruling-1),
and Ruling 5 is [`A12`](jail-home.md#why-its-this-way). <a id="pack-batch"></a>*Pack batch* ids
([§6a (pack batch)](#batch-6a) through [§6c (pack batch)](#batch-6c), and
[§7 (pack batch)](#batch-7)) are the section numbers of the 2026-08 pack batch, which code comments
cite, often prefixed with `roadmap.md` or `plan` after the documents those sections lived in first.
A Go comment citing `pack-system.md` by section number 7 uses an older numbering of this
system's docs: in the derive and Lua comments it means [the derive slot](#the-derive-slot), and
in the config-overlay comments (R2, R3) it means the R1–R5 table below, never
[§7 (pack batch)](#batch-7). The unqualified **R1–R5** below are the config-overlay rulings.

| Ruling | Why it holds |
| :--- | :--- |
| **R1** — a same-identity `config` declaration is a loud collision, not a merge | The `mode` flip is a general defect in the mechanism, not one pack's impoliteness; matching the owner's mode fixes one pack and leaves the next one able to do the same damage. |
| **R2** — an ownerless `config-overlay` is inert and reported by name | Creating the file would let an overlay own a surface by accident; failing the launch would make an unselected pack an error. It also fails in the useful direction. |
| **R3** — provenance must be USER-VISIBLE, in `yolo config diff` | Provenance nobody can read does not make an override legible, which was the whole justification for the kind. |
| **R4** — the double `rendered` line is fixed by REFUSING, not deduping | Deduping hides the clash; refusing removes the state that produced the second line. |
| **R5** (corrected) — a user-scope list is a ceiling a workspace can only WIDEN | Lists union-merge at every depth and the replace-wholesale exception was deleted deliberately, so "the weak scope is bounded by the strong one" is false for any list-shaped setting. |
| <a id="pd-r1"></a>**R1** (pack drop) — removing a dropped pack's `skills` and `files` output from a real home is CONFIRMED, once, only when something would move, never in a dry run, fail-closed on a nil or EOF stdin; a decline leaves the exit status alone ([the prompt](#retiring-a-dropped-packs-host-output)) | The user edited a config list; the consequence is files leaving their home, and that gap needs naming at the moment it happens. A decline that failed the apply would make every scripted `--assert` after a drop fail forever, with no non-interactive way to answer. |
| <a id="pd-r2"></a>**R2** (pack drop) — retirement ARCHIVES, never deletes, reclaimed by `yolo prune`'s host-render archive sweep | The authority to remove comes from an ownership record that can go stale, so being wrong must cost the user one `mv` back. |
| <a id="pd-r3"></a>**R3** (pack drop) — a dropped pack's `config-overlay` keys ride the SAME prompt; and provenance never launders an unclaimed key yolo force-wrote into `host` ([the `retired:` label](#the-retired-provenance-label)) | The key is a value, not content, but it sits in a file the user owns, so it gets no silent path of its own; two prompts for one edit to `packs` would teach the user to stop reading them. The record exists so yolo can tell its output from the user's, and a record that relabels yolo's key as the user's defeats every mechanism that asks. |
| <a id="pd-r4"></a>**R4** (pack drop) — briefing retirement stays OUTSIDE the prompt | Every byte moved is one yolo composed: a briefing destination is generated wholesale. Pinned by `TestApplyHostRetireDoesNotGateBriefingRemoval`, so the two halves cannot be quietly unified. |
| <a id="open-rulings-2"></a>**Ruling 2** (open rulings) — pack selection is user scope only; state a pack keeps across jails is pack-declared (a `machine`-scope [`state`](#state) contribution, the `shared_credentials` and `shared_directory` hooks); dropping a pack deletes nothing it left in a workspace | A repository needs no distribution mechanism to reach files it already owns, so there is no workspace pack scope. Declaring shared state per pack is what let claude's credential directory become pack data instead of a path core hardcoded. A workspace clean-up on drop would have nothing to walk, since nothing enumerates workspaces, and the render already stops composing a dropped input: a re-selected pack finds its state intact, and `<workspace>/.yolo/` is the user's to delete. Nothing reports what a drop left in a workspace. The real home is handled differently on purpose ([retiring a dropped pack's host output](#retiring-a-dropped-packs-host-output)). |
| <a id="open-rulings-3"></a>**Rulings 3 and 4** (open rulings) — for a jail launch, composition runs in the jail and only what needs the host runs host-side; a running jail is never re-rendered ([staging](#host-side-staging-then-jail-side-render)) | Where composition runs was a free choice, since the engine composes with no container at all ([`what-yolo-is.md`](what-yolo-is.md#the-separability-test-could-you-use-the-config-engine-without-a-jail)). Moving it host-side would have bought earlier error reporting, and Ruling 5 recovered that directly by making a failed generator fatal at boot. Re-rendering a running jail was ruled unsupported, which removed the one reason left to move. Corrected 2026-10-18: each entry does re-render, from the config frozen at launch plus its own profile selection; a pack's [`session_homes`](#session-homes) directory is rendered per session. |
| <a id="batch-6a"></a><a id="batch-6a-2"></a>[**§6a**](#batch-6a) **and** [**§6a-2**](#batch-6a-2) (pack batch) — `briefing` and `skills` destinations are composed wholesale at every notch, and a user's own prose and skills MOVE into the conventional local pack, archived only when they cannot move ([`briefing`](#briefing), [composed-file posture](#composed-file-posture-what-writable-means)) | A destination two parties own needs a negotiation (a marker block for prose, refuse-what-yolo-cannot-prove for skills) and a second mechanism beside the jail's, which already composed wholesale. One owner and one mechanism remove the question at every notch. Archiving alone is safe but is not a migration: moved content still reaches the user's agents, and one copy cannot drift per agent. Maintainer rulings, 2026-08-04. |
| <a id="batch-6a-3"></a>[**§6a-3**](#batch-6a-3) (pack batch) — conventions over configuration: a `skills` or `briefing` source defaults to its conventional location, and a destination's `into` is always declared by the pack that owns the agent, never inferred by core | A destination has one right answer per agent, so core inferring one would mean core knowing the agent set, which is what `packs` states. When one notch inferred a destination and the other did not, a pack rendered at one and silently rendered nothing at the other. |
| <a id="batch-6a-4"></a>[**§6a-4**](#batch-6a-4) (pack batch) — every notch reads a pack's sources through one resolver | A `from` that one notch honored and the other ignored was a silent divergence. The resolver is now `packload.GovernedSources` ([R5 (briefing defaults)](#briefing-r5-row)), and the fallback chain that once stood behind a missing `from` is gone ([P4](#briefing-p4)). |
| <a id="batch-6a-5"></a>[**§6a-5**](#batch-6a-5) (pack batch) — host skills delivery asks whether a path is yolo's, never whether it is this pack's, so precedence is layer order | Asking "is it this pack's?" left a later layer unable to replace another pack's recorded entry, so the local pack lost at flat tier. Winning that collision was later given up on purpose: two packs claiming one unnamespaced name at the host is fatal ([the collision warning](#skills-collision), maintainer ruling 2026-08-05), the local pack included. A test of this rule applies twice, because one apply is decided by that run's own claims and the defect lived in the saved record. |
| <a id="batch-6a-6"></a>[**§6a-6**](#batch-6a-6) (pack batch) — the briefing ownership record is a file of its own (`host-briefing-manifest.json`); the pack set is re-resolved once after a confirmed migration; an incomplete pack set retires no briefing (`PackSetComplete`, false at its zero value) | A composed briefing belongs to the whole pack set, so its record's owner is a pseudo-owner no config can name, and read by the skills record's dropped-pack pass it retired every composed briefing on the next apply. The migration creates the local pack, so a set resolved before it lacked the user's prose for one run. And a wholesale destination does not heal itself the way the old marker block did, so archiving an unreachable pack's briefing cost the user a trip to the state dir. Each defect was found only by running the lifecycle. |
| <a id="batch-6a-7"></a>[**§6a-7**](#batch-6a-7) (pack batch) — a silent retire is only yolo's own upkeep: a pack removed from `packs` is retired behind the confirmation on every path, the render's included (`ComposeRequest.Configured`, [R1 (pack drop)](#pd-r1)); an incomplete pack set retires nothing on either path; an entry already byte-identical is neither copied nor archived; a hand-authored plugin directory is never migrated as a skill; `skills_tier` still decided a skill's invocation shape until [PN-D9](#PN-D9) retired it | "The pack I still have stopped shipping this skill" and "I removed a pack" are different user actions, and the render reaches a dropped pack's entries before the prune does, so gating only the prune let the confirmation stop firing. An offline apply archived an unreachable pack's skills while reporting success. Archiving on every apply grew an unchanged home without bound. A plugin moved into `skills/` would be delivered again under a different namespace, breaking the paths its own manifest declares. The tier survived wholesale composition because dropping it would rename every namespaced invocation, which nobody asked for. |
| <a id="batch-6b"></a>[**§6b**](#batch-6b) (pack batch) — a kind means one thing at every notch. The notch is DECLARED by the constructor that builds a render target, never inferred from its shape (a bare target gets `KindUnset`), and a mechanism chosen for the jail is not the kind's definition. Its items: `skills` unified (D1, [§6a-2](#batch-6a-2)); which modes a notch runs, and which keep provenance, are census data a new notch must state (D2); `env` is unbuilt at the host because `yolo host apply` launches no process, a limit of the command and not of the notch (D3) | Inferred from shape, a `guest` target resolved silently to jail semantics; declared, adding a notch is a compile-time question. `stateful` exists because yolo regenerates a file an agent may edit, not because a jail home is disposable (it is not), so the mode is not jail-shaped. `files` keeps refuse-what-yolo-cannot-prove at the host, since it has no layer model to regenerate from. |
| <a id="batch-6c"></a>[**§6c**](#batch-6c) (pack batch) — confinement is not a pack. A notch's policy, the autonomy bit included, comes from its confinement profile (`render.Profile`), and core knows notch NAMES only at its two edges: `render.KindForNotch` on the way in, `Kind.String()` on the way out | A pack is content yolo renders; confinement is enforcement yolo executes, and it decides whether a pack may read the host at all, so a pack declaring it would let the confined thing choose its own confinement. The two also compose oppositely: pack kinds by merge, where the later pack wins, and confinement primitives by intersection, where the strictest wins. The profile replaced a hardcoded `true` or `false` at each call site, the boot loop's included. Letting a user assemble a primitive vector stays out of scope ([`fill-the-matrix-principle.md`](fill-the-matrix-principle.md)). |
| <a id="batch-7"></a>[**§7**](#batch-7) (pack batch) — `yolo pack lint` asks "does this pack do anything?" and "does it stage content nothing reads?" as separate questions ([its checks](#pack-lint-questions)) | The rule it replaced used "ships `skills/` or `AGENTS.md`" as a proxy for "does anything read this pack". That rejected every shipped pack and a working config-only pack, and gave a pack that did nothing the same message, so it was useless in the one case it existed for. Maintainer framing, 2026-08-04: *"a pack that does absolutely nothing should be warned about, but not one that leaves out a part it could ship."* What shipped is stricter than the word "warned": both checks fail lint. |
| <a id="oq-al1"></a>[**OQ-AL1**](#oq-al1) — a `config-list` path captures PER ENTRY — relative to the last render on `stateful`, to yolo's insert record on `rmw` — and a mechanism that cannot is refused at launch ([capture per entry](#config-list-capture)) | A whole-array capture of one `pi install` would hold every pack's entries, outrank every contribution and freeze the list: later additions masked, a dropped pack's entries never removed. The obvious shortcuts each fail: limiting the kind to `computed` surfaces does not reach pi's `settings`, making the path `computed` wipes every `pi install`, and an owner opt-in per path protects nothing, since any pack's `config-overlay` can already replace the key. |
| <a id="oq-al2"></a>[**OQ-AL2**](#oq-al2) — list contributions apply after every ordinary overlay; only capture, `computed` and `managed` replace the final array ([order](#config-list-order)) | An overlay has no per-entry veto to express, so folding lists below overlays would let any overlay silently erase them. |
| [**PK-D2**](#PK-D2) ([`OQ-AL3`](#oq-al3)) — *designer decision (2026-12-03, reversible by the owner; unbuilt)*: **withdraw inserted `config-list` entries in the host drop prune, behind [R3 (pack drop)](#pd-r3)'s confirmation prompt, from `agentcfg.ListInsertRecord`** | A list entry is the list-shaped twin of a `config-overlay` key, and leaving dropped entries in pi's `packages` makes pi keep loading dropped code on host runs. Walks the same `resolved ∪ shipped` candidate set as `PruneHostOverlayKeys`. |
| [**PK-D3**](#PK-D3) ([`OQ-AL4`](#oq-al4)) — *designer decision (2026-12-03, reversible by the owner; unbuilt)*: **`yolo config promote` lifts both `add` and `remove` from `ListRecord` as one `config-list` contribution** and clears the promoted entries from `.list-capture.json` | With [`OQ-DA4`](#OQ-DA4) providing whole-value `remove` on `config-list`, lifting both requires no schema change, does not reopen [`OQ-LT2`](#oq-lt2), and keeps a surface's promoted list edits in one place; promote previews exact entries since list items have no key names for `configpromotesensitive.go`. |
| [**PK-D4**](#PK-D4) ([`OQ-DR1`](#oq-dr1)) — *designer decision (2026-12-03, reversible by the owner; unbuilt)*: **strip Go pointer addresses from Lua sandbox `tostring` / `string.format`** so references without `__tostring` render as their type name alone | Matches how `math.random` / `math.randomseed` were closed: removes the nondeterministic source from the sandbox rather than relying on script discipline or doubling derive time at boot. |
| [**PK-D5**](#PK-D5) ([`OQ-ACP4`](#oq-acp4)) — *designer decision (2026-12-03, reversible by the owner; no code change)*: **no pack usage telemetry (`yolo pack usage`) and no speculative `owner` manifest field** | Reading agent OTEL streams would couple core to vendor-specific telemetry formats (Principle 2); pruning shared packs stays a human responsibility, with git source and `description` in `yolo pack ls` identifying the maintainer. |
| [**PK-D6**](#PK-D6) ([`OQ-PK3`](#oq-pk3)) — *designer decision (2026-12-03, reversible by the owner; no code change)*: **[`OQ-PK3`](#oq-pk3) closed as dissolved by [`HD-R1`](host-daemon-ownership.md#HD-R1)** | Host-scoped singletons are retired; no host daemon outlives its launch except a `detach` straggler finishing one request, and no shipped pack names `{loophole_dir}` in a `host_daemon.cmd`. |
| <a id="OQ-DA4"></a>[**OQ-DA4**](#OQ-DA4) — a `config-list` takes `remove` beside `add` ([remove](#config-list-remove)) | Without it, an array-targeting overlay is the only way to drop one element, and it replaces the whole array, silently owning every sibling's entries. The owner, ratifying what was built (2026-10-16): *"of course we can say remove an entry. It seems super useful ... why would we not have this?"* |
| <a id="OQ-DA1"></a>[**OQ-DA1**](#OQ-DA1) — a pack declares no minimum yolo version, and `yolo pack lint` has no `--for-version` | The owner (2026-10-15): *"Nobody's running old versions."* A pack ahead of its yolo is covered already: a launch skips, with a warning, a contribution holding a field its yolo does not know, and a host `yolo` older than the source it launches refuses (`version.SourceSkew`). |
| <a id="OQ-DA3"></a>[**OQ-DA3**](#OQ-DA3) — `yolo check` warns about no individual host file an agent reads that reaches no jail (for example pi's `~/.pi/agent/APPEND_SYSTEM.md`) | The owner (2026-10-16): *"how could you warn about every single possible thing that could go wrong?"* A host file reaches a jail only when something composes it: `host_files` (which the shipped `configuring-the-jail` skill names as the route) or a pack's [`briefing`](#briefing). |
| **[OQ-K1](#why-its-this-way)** — settings declarations are AUTHORITATIVE, never advisory | A launch fetches a git pack it does not have before it resolves anything ([`OQ-PF1`](#oq-pf1)), and a pack still unresolvable after that is fatal, so there is no launch where a configured pack's declaration is missing and the jail starts anyway. (Ruled when launches never fetched; the fetch changes how a pack arrives, not what happens when one cannot.) |
| **[OQ-K2](#why-its-this-way)** — a workspace may supply values reaching a host daemon, gated by the config-change flow | The conditional IS the ruling: it would have been unsafe before the approval snapshot moved out of the workspace and non-interactive auto-accept was removed. |
| **[OQ-K3](#why-its-this-way)** — freeze the host-processes visibility list | Live re-read of the workspace file is indistinguishable from the hole: the same property that lets you widen without restarting lets an agent widen its own, mid-session, with no approval gate. |
| **[OQ-K4](#why-its-this-way)** — a loophole with a top-level core config key becomes an ordinary pack | The scope rule arrives for free by making it ordinary; leaving the key in core is separation in appearance only. |
| **[OQ-CAP](#why-its-this-way)** — `supersedes` is a top-level manifest key, not a kind | A contribution that contributes nothing is a category error; the thing that IS a contribution is the loophole. Pinned rejected by `TestSupersedesIsNotAContributionKind`. |
| **[OQ-TP6](trust-paths.md#OQ-TP6)** — a refused pack contribution refuses the launch | Withheld-with-a-notice let a jail come up missing what it was told to load. |
| **[OQ-TP9](trust-paths.md#OQ-TP9)** — no fetched-pack host-access approval gate; disclosure replaces it | The gate refused an actor who had already passed a stronger one, and its containment rationale was refuted by `npm install -g` running `postinstall` ungated. |
| <a id="oq-pf1"></a>[**OQ-PF1**](#oq-pf1) — a launch fetches and refreshes git packs itself, and the ref decides what moves: a pack not in the store is fetched, a commit or tag is never re-fetched, a branch is re-fetched at every fresh launch (LPC-D1 retired the hourly throttle), and every move is disclosed ([fetch, refresh, lock](#fetch-refresh-lock)). Maintainer ruling, 2026-09-25: *"yes, I want this"* | Both reasons for keeping the fetch in `yolo pack install` were gone. The approval prompt that had to run there was deleted by [`OQ-TP9`](trust-paths.md#OQ-TP9). The claim that a launch is offline was false: every launch already reaches the network for the nix build, the bootstrap npm installs and the agent launchers' evergreen updates. What the old rule really protected is that host-side content (loophole daemons, `reads-host` reads, `yolo host apply` renders into the real home) never moves silently. The ref rule keeps that: a tag or commit pin still does not move until an explicit `yolo pack install` or `yolo pack update`. The `Fetched pack` and `Updated pack` lines say when anything did. |
| **[OQ-1](providers.md#pv-oq-1)** (profiles) — `autonomy` and `profile` stay two kinds | The confinement-conditional keys live in `autonomy` "and nowhere else", and the selectors are asymmetric: autonomy keys off the constructor-only fail-closed notch, profile names arrive through a merge an agent can edit. |
| **[OQ-16](providers.md#pv-oq-16)/[OQ-17](providers.md#pv-oq-17)** (profiles) — the `profile` gate on `config-overlay` reads user-scope config at the HOST notch | A gated overlay rewrites real-home keys and a workspace config is agent-editable; inside a jail the blast radius is the disposable home, so the jail notch uses the full effective table. |
| <a id="q1-3"></a>**Q1.3** — presence is its own claim, CombineShared. **Superseded in form by [OQ-PS11](provisioner-sets.md#OQ-PS11)** (2026-10-23): the claim is now a `program` with no recipe, and the `requires` kind is refused | Install and presence are different claims; conflating them made a pack either lie about a baked binary or lose its `install_hints` entirely. A need owns no path, so many packs needing one binary is not a collision. |
| <a id="q2-1"></a>**Q2.1** — several `program` contributions per pack, each with its own launcher | Exclusivity is per `bin`; `shellcheck` + `shfmt` in one pack is ordinary, and there is no case for constricting packs. |
| <a id="q3-1"></a>**Q3.1** — prune only unconfigured slugs, contents-only; keep the unresolvable. **Superseded by [OQ-PK2](#oq-pk2)**: each launch stages a tree of its own, so there is no shared tree to prune | Clear-then-restage would discard a pack the user still wants because it could not be fetched; the staging root's inode is captured by a live jail's bind. Both still hold, and per-launch trees meet them by construction: no launch writes another's tree. |
| <a id="two-provenance-derivations-row"></a>[**Two provenance derivations**](#two-provenance-derivations) (findings index #8, ruled 2026-08-02) — `agentcfg.Compose`'s fold and `entrypoint.rmwProvenance`'s write-order replay both answer "which layer won", and stay two until a third derivation exists | They answer one question about different mechanisms: a fold has every layer in hand, and an `rmw` write has no fold, its precedence being write order. One implementation would need a synthetic layer stack for `rmw` or a simulated write order for the fold. Maintainer ruling: *"yes, wait for 3 to unify."* The shared-corpus parity table is what holds the two to one answer meanwhile. |
| <a id="oq-st2"></a>[**OQ-ST2**](#oq-st2) / [**PK-D1**](#PK-D1) (synced skill trees, ruled 2026-09-20; sub-question settled 2026-12-03) — **the fence is pack-declared** (`reserved` on a `skills` contribution; `packs/claude` declares `synced`), never a name core knows; **no user-config key for reserved skill children** (*PK-D1*, designer decision, reversible by the owner; shipped, no code change) | Hardcoding `synced` into core is how core learns what an agent is, one string at a time, which `internal/hostskills`' tier comment already refuses. Keeping `reserved` pack-declared only avoids a second declaration channel for a tool-owned directory property ([`PK-D1`](#PK-D1)). |
| <a id="st-p1"></a>[**ST-P1**](#st-p1) (synced skill trees: that design's P1, prefixed here because this doc has P ids of its own) — **a tree another tool writes continuously is fenced, not adopted** | Adopting it moved the tree into the local pack and composed a byte-identical copy back, which looked like success and lost the user's edits at the vendor's next sync (measured: a second apply deleted a newly synced skill and reverted an edited one, reporting one composed skill). |
| <a id="st-p3"></a>[**ST-P3**](#st-p3) (synced skill trees: its P3) — **a jail never reads a host skills tree**, because that is a host read | Host material crosses only by the host notch composing it into a pack, or by a declared `host_files` grant the launch discloses; a skills layer reading `~/.<agent>/skills` would be a second, undisclosed channel. The older reason, that the tree is yolo's own output, holds only where yolo composes it, so it is not the reason. |
| <a id="st3"></a><a id="oq-st3"></a>[**ST3**](#st3) (synced skill trees) — **a sync root is announced at `yolo host apply` only**, never at launch | The apply is where yolo is about to take the folder over. The launch stream discloses what yolo did to a jail, and by [`OQ-RO3`](report-tiers.md#why-its-this-way) a line added there is permanent. |
| <a id="st-n2"></a>[**ST-N2**](#st-n2) (synced skill trees, 2026-09-28) — **the notice is one line, in the default view only when the tree is new or changed** | The maintainer called the earlier three-part notice "very confusing", and its "how to look" pointed at `claude plugin list`, which does not show this tree. What the tree is comes from the pack (`reserved_notes`), so core still names no vendor. |
| <a id="st-r"></a>[**ST-R**](#st-r) (synced skill trees) — **a home an earlier apply damaged gets a report, and no offer to put the tree back** | The same move is a tidy-up for one user and data loss for another, and nothing yolo can read distinguishes them, so the move is the user's ([above](#a-home-an-earlier-apply-already-took-from)). |
| <a id="oq-st1"></a>[**ST1**](#oq-st1) (synced skill trees, 2026-09-20) — ~~which pack owns a snapshotted skill?~~ **DISSOLVED.** There is no snapshot, so nothing is copied into a pack and nothing owns a copy | This was the central ruling of the design's deleted snapshot, which would have copied the sync root into a pack. The source heals itself and a copy does not ([the sync root](#sync-root-two-roots)), so the design dropped the snapshot and the question with it. |
| <a id="oq-st4"></a>[**ST4**](#oq-st4) (synced skill trees, 2026-09-20) — ~~does drift ever do more than report?~~ **DISSOLVED.** There is no drift report | yolo holds no copy of the tree, so there is nothing to compare against. |
| <a id="st5"></a><a id="oq-st5"></a>[**ST5**](#st5) (synced skill trees, *implementation decision*, 2026-09-30, answering [OQ-ST5](#oq-st5): what a regenerated table does with keys yolo did not write) — **in a table its derive declares in full (`ctx.in_full`), a key the derive did not write is dropped at a first-migration adoption, and the adoption archive is the way back** — option (c), which is the tree's behavior since [`CO13`](config-ownership.md#co13) was built. Nothing to build: `dropComputedTables` takes a declared table whole and `entrypoint.archiveAdoption` copies the file first | On a first migration nothing records what an earlier yolo wrote, so that key is as likely yolo's own stale output as the user's. Option (a) would keep a removed MCP server and make the declaration inert at adoption; option (b) would refuse over yolo's own leftovers. What a user can feel is which tables are declared, and the contested class, the provider catalogs, is [`OQ-CO16`](config-ownership.md#OQ-CO16)'s. Filed with the synced skill trees design because the question was filed there; it belongs to the config-ownership axis. |
| <a id="st-transition"></a>[**The transition is a notice**](#st-transition) (synced skill trees, ruled 2026-09-20) — yolo fences, says so on a non-empty reserved child, and copies, moves and tracks nothing | A snapshot verb with a drift report was designed and deleted: the population needing it is probably nobody, and a mechanism nobody needs is a standing obligation. A user who wants that content in a jail copies it into a pack of their own. |
| **[OQ-PK2](#oq-pk2)** — one immutable pack tree per launch, plus a notice on attach; built 2026-09-26 | An attach that re-staged handed a running jail pack contracts its binaries may not read (v0.10.0 cannot boot on this tree's claude and pi), and left a live jail inconsistent after a changed-config attach. |
| **WB-D9..D12** — `needs` names an embedded pack, resolves before staging, joins user selection, and always prints | A fetched pack needs-ing another would make selection a supply-chain channel; a silent join is the one forbidden behavior. |
| <a id="oq-pb1"></a>[**OQ-PB1**](#oq-pb1) (briefing defaults) — shipped prose lives in a `briefing/` directory of `*.md` files at the pack root, read one level deep, ordered per pack and never globally | A root `BRIEFING.md` would be shipped content spelled in the repository's grammar (uppercase root Markdown), which is how `AGENTS.md` got its second reader, and one file cannot be the unit per-file governance routes. A global sort across packs would let one pack's filenames reorder another pack's rules. |
| <a id="oq-pb2"></a>[**OQ-PB2**](#oq-pb2) (briefing defaults) — `AGENTS.md`, `CLAUDE.md`, `GEMINI.md` are refused as a SOURCE at any depth, naming the move | Agent tools read those names in subdirectories too, so depth does not make one safe, and an allowed opt-in (`from: "AGENTS.md"`) returns the dual-reader defect one pack at a time. One text for both readers is already spelled `CLAUDE.md` → `@briefing/x.md`. |
| <a id="oq-pb3"></a>[**OQ-PB3**](#oq-pb3) (briefing defaults) — the cut is hard: a root `AGENTS.md` stops being read, with no refusal, no notice at launch or host apply, and no hatch | A notice would fire forever on every correctly-unshipped repository guide; the pack may be someone else's repository, so it cannot be a refusal; and a hatch would keep the second reader alive behind a variable. `yolo pack lint`'s listing is where an author looks. |
| <a id="oq-pb4"></a>[**OQ-PB4**](#oq-pb4) (briefing defaults) — no separate rule for fetched packs | Selecting a pack is the consent, as for every other kind, and the lint listing is the disclosure. A rule keyed on how a pack was fetched makes one pack behave two ways; a per-file consumer toggle waits for a real third-party pack that abuses always-on prose. |
| <a id="oq-pb5"></a>[**OQ-PB5**](#oq-pb5) (briefing defaults) — two content contributions of one kind naming one source are refused, naming both | They contradict "one governing contribution per file", and every legitimate shape has a one-contribution spelling (`agents: [a, b]`, or silence). Strict decode only; the tolerant in-jail read folds a repeat so each file is still delivered once. |
| <a id="briefing-r5-row"></a>**R5** (briefing defaults) — one predicate, `packload.GovernedSources`, for every notch that reads a pack's sources | The gate used to live at three sites that agreed, which is how one trap reached every notch; a fourth site with its own gate drifts. See [the warning](#briefing-r5). |
| <a id="oq-lt1"></a>[**OQ-LT1**](#oq-lt1) (transform removal) — the config transform (`config.lua`, `host_files[].transform`, a surface's `transform`) is deleted outright: no named refusal, no deprecation window | It had no user, and permanent named refusals would be code written for nobody. A stale key is still loud for free: the `host_files` key set (`knownHostFileKeys`) is closed and surface and overlay decoding is `DisallowUnknownFields`, so each is refused as an unknown key — the basis the ruling rests on, pinned by `TestHostFilesRetiredTransformKey` and `TestDecodeOverlayRejectsUnknownField`. A leftover `config.lua` file is simply never read. Do not add a `validateJournalRetired`-style refusal for it, and do not widen `knownHostFileKeys` back. |
| <a id="oq-lt2"></a>[**OQ-LT2**](#oq-lt2) (transform removal) — principle 4 of the agent-settings composition design ("Lua, not a data-filter vocabulary") retires with the transform; the two gaps it leaves are accepted | Nothing declarative rewrites an entry inside a host-supplied array, or edits or removes one conditionally on its value; [`config-list`](#adding-entries-to-an-array-config-list) (2026-09-24) appends entries, and since [OQ-DA4](#OQ-DA4) its [`remove`](#config-list-remove) deletes the entries equal to the whole values it names, nothing finer, while a merge patch still replaces the array whole. Nothing makes a declared, portable, *partial* edit of a raw file the host also owns. The answer is `capture` once (state) or `content:` (a jail-specific copy); a declarative `filter`/`replace` op is designed against a real case or not at all. Do not reintroduce a post-merge script slot to close either gap. |
| <a id="oq-pr1"></a>[**OQ-PR1**](#oq-pr1) (pi packages) — a content pack reaches pi through one addressed tree laid out as a pi package, registered in pi's `packages`; per-file entries keep working | Ruled in review 2026-10-05, in the maintainer's words *"we need to be able to consolidate our pack files, they repeat way too much. we need a bunch of convention over configuration."* It is the only route with no pi path and no file list, and it covers themes and prompts in the same line. Do not move the slot into `.pi/agent/extensions` with a manifest: pi resolves a subdirectory's list as exact paths, so the pack would name every file again. See [pi packages](#pi-packages). |
| <a id="pr-d1"></a>**PR-D1** (pi packages) — the slot is `.pi/agent/yolo-packs` | Outside every folder pi scans on its own, so only a registration loads a tree and a stale tree is inert. |
| <a id="pr-d2"></a>**PR-D2** (pi packages) — a registration is a core-emitted `config-list` entry attributed to the contributing pack, never a derive's output | `config-list` is the only layer that appends beside the user's list and forgets a dropped pack at both notches; a derive's `computed` layer replaces the array and would erase the user's packages. |
| <a id="pr-d3"></a>**PR-D3** (pi packages) — the entry is `~/{landing}` | pi expands `~` in user settings at both notches; an absolute path would differ between the jail and the host. |
| <a id="pr-d4"></a>**PR-D4** (pi packages) — `expects` warns and never refuses | A tree pi cannot load is pi's failure to report; yolo adds the early hint, not a second gate. It is checked against the selected packs at `yolo check`, and against the packs yolo ships at `yolo pack lint` and `yolo pack footprint` of one pack, since a content pack's slot is in another pack. |
| <a id="pr-d5"></a>**PR-D5** (pi packages) — `entry` is optional and defaults to PR-D3's value | The common slot names only where the list is, and a slot needing another spelling still has one. |
| <a id="pr-d6"></a>**PR-D6** (pi packages) — registrations are computed through the matcher delivery uses and placed by `packoverlay.Collect` | One matching rule, so a tree is never listed where it was not delivered; `Collect` is the one join every render already runs. |
| <a id="pr-d7"></a>**PR-D7** (pi packages) — a `register` naming a surface its own pack does not declare is a manifest problem: fatal at a boot and at `yolo host apply`, a `yolo pack lint` failure | The slot owner promises the list, so the list must be the owner's. |
| <a id="pr-d10"></a>**PR-D10** (pi packages) — in a jail a landing is spelled with the name the launch loaded the pack under (`Pack.LaunchName`), not the staged directory | A staged directory escapes the name (`my_pack` is staged as `my_5fpack`), and an entry spelled with it lists a path where nothing is mounted, which pi skips without a word. |
| <a id="pr-d11"></a>**PR-D11** (pi packages) — a tree is registered only when its source is in its pack's tree (`filesSourceDelivered`) | It is what every renderer checks before delivering a tree, so PR-D6's promise holds for a `from` naming nothing or a folder a filter dropped. |
| <a id="pr-d12"></a>**PR-D12** (pi packages) — a tree shipping `skills/` gets an information line from `pack lint` alone, only in a slot whose `expects` names `skills` (`packload.SkillsInTreeNotes`) | Skills for one agent can be a choice, so it is a note, not a warning; gating on the slot's own `expects` keeps core agent-blind. |
| <a id="ns-oq-1"></a>[**OQ-1**](#ns-oq-1) (notch-scoped) — the selector for a one-side-of-the-line entry is the posture, not a notch name, in one spelling | A name would add a notch-name edge [§6c](#batch-6c) rules out and a `packdecl`→`render` import cycle; at an unset target the posture keeps a permission gate in where a `"host"` match drops it; and a custom confinement with prompts on gets the gate. |
| <a id="ns-oq-2"></a>[**OQ-2**](#ns-oq-2) (notch-scoped) — no filtering of host-only entries out of a `readsHost` layer in the jail | Moot: the render mark delivers a managed home's host file as a baseline, never a layer ([`OQ-CR6`](config-target-resolution.md#oq-cr6)). A sanitizer would strip the user's own entry in a home yolo never wrote, and a mounted host record is a second model of "which bytes are yolo's" beside the mark. |
| <a id="ns-oq-3"></a>[**OQ-3**](#ns-oq-3) (notch-scoped) — a posture's `config` may patch a surface another pack owns (the [posture overlay](#posture-overlays)) | Maintainer ruling 2026-09-28, against the leaning to defer: *"do it now. extension point."* It is how a host-only scalar exists, with no modifier on `config-overlay` and no notch name. |
| <a id="ns-oq-4"></a>[**OQ-4**](#ns-oq-4) (notch-scoped) — `yolo config ls` and `render` need nothing new for posture lists | Each already passes its notch's bit, so `--at host` and `--at jail` follow the gate. |
| <a id="ns-oq-5"></a>[**OQ-5**](#ns-oq-5) (notch-scoped) — posture lists inside `autonomy`, not a `posture` or `notches` modifier on `config-list` and `config-overlay` | Maintainer ruling 2026-09-28, as leaned: [`PV-OQ-1`](providers.md#pv-oq-1) puts confinement-conditional keys in `autonomy` and nowhere else. The shape needs no `Collect` signature change and no notch names in manifests, and an older in-jail reader drops a nested posture field where it would render a modifier-gated list unconditionally. A modifier stays the fallback only if a ruling amends both. |
| <a id="ns-d1"></a>**NS-D1** — the posture gate sits after the decode and before the owner check | An unselected contribution is a clean skip (no problem, no orphan, no applied row), as the `profile` gate is, while a malformed one is still reported at every notch. |
| <a id="ns-d2"></a>**NS-D2** — `yolo pack footprint` claims a gated list unconditionally and names the posture; the notch line counts posture lists | Disclosure shows what a pack can do at any notch; NS-D12 narrows the count to placed lists. |
| <a id="ns-d4"></a>**NS-D4** — a posture list is disclosed on the pack's `autonomy` claim (`<posture> appends <entries> to <agent/name>#<pointer>`), not as a `config-list` claim | A claim leads with the kind the author wrote; a `config-list` claim would name a declaration the pack does not make. |
| <a id="ns-d5"></a>**NS-D5** — one projection, `(*Manifest).ListContributions`, walks `config-list` contributions and posture lists in declaration order, autonomous before guarded, first `autonomy` only | A posture's config, flags and lists come from one declaration, the one `PostureFor` reads. |
| <a id="ns-d6"></a>**NS-D6** — posture-list validation shares `configListBodyProblems`, with messages naming the position (`contributes[i].guarded.lists[j]`) | One rule set for one body shape. |
| <a id="ns-d7"></a>**NS-D7** — a malformed or ownerless posture list is reported led by `autonomy` | The author reads the kind they wrote. |
| <a id="ns-d8"></a>**NS-D8** — once placed, a posture list is an ordinary `agentcfg.ListContribution` from its pack | The same fold, capture, insert record and `config-list:<pack>` label; the kind is named only where an author reads the declaration. |
| <a id="ns-d11"></a>**NS-D11** — a second `autonomy` contribution in one pack is refused by the strict decoder (`validateSingleAutonomy`) and dropped with a note by the tolerant one | Every reader then sees one declaration; `packload.Collisions` cannot see this case, and a jail treats a problem as fatal, so it skips. |
| <a id="ns-d12"></a>**NS-D12** — the notch line counts a posture list as a fold only when `Collect` placed it (`OverlaySet.PlacesPostureListFrom`) | Counting declarations printed "folded into the config surfaces below" under an orphan line. |
| <a id="ns-d13"></a>**NS-D13** — `ConfigurePackByName` is the embedded lookup plus `configureOnePack`, so a fixture pack reaches the probe's `Collect` | Without it the probe's bit was invertible with every test green. |
| <a id="ns-d14"></a>**NS-D14** — a pack whose manifest has problems is unresolvable to every host verb (`cli.resolveConfiguredPack`, `manifestProblemsError`) | No host verb reads a manifest every launch refuses. Each verb keeps its disposition: `host apply --assert` refuses the whole set and writes nothing; `yolo host --`, `host env` and the launch gate refuse, naming the pack and its remedy ([NC-D5](../plans/notch-convergence.md#7-decision-ledger)); the read-only `config` verbs name it as not folded; `config promote` refuses to write into it (NS-D16). The remedy names `yolo pack lint`. |
| <a id="ns-d15"></a>**NS-D15** — the problems and declaration host verbs read come from the tree the entry's `only`/`exclude` leave (`cli.loadAsStaged`) | That is the tree the launch, `yolo check` and validation load; reading the unfiltered source refused packs whose only problem is an excluded file, and applied a `pack.json` the filters drop. The host notch's file reads still ignore the filters. |
| <a id="ns-d16"></a>**NS-D16** — `config promote` refuses a destination whose manifest has problems (`promotePlan.destManifestProblems`) | It used to write, clear the capture overlay, and say the next launch renders keys no launch does. |
| <a id="ns-d17"></a>**NS-D17** — the remedy for a refused pack says "fix each problem named above in the pack"; the conventional local pack gets its own remedy keyed on its directory | `LoadDir` also reports files such as `briefing/CLAUDE.md`, and the local pack has no `packs` entry to remove. |
| <a id="ns-d18"></a>**NS-D18** — a pack with problems refuses `yolo host --` and `host env` before the selected profile or provider is checked | The refusal names the pack and its problems; superseded in its first form by [NC-D32](../plans/notch-convergence.md#NC-D32). |
| <a id="ns-d19"></a>**NS-D19** — a posture overlay takes the one `config-overlay` path: one projection (`(*Manifest).OverlayContributions`) and `packoverlay.Collect`'s overlay pass as the one planner | No second planner and no change at any `Collect` caller, so provenance, `config diff`/`ls`/`render`/`promote`, the outranked report and the drop prune read it unchanged. |
| <a id="ns-d20"></a>**NS-D20** — a posture overlay's body follows `config-overlay`'s refusals (`manifest.DecodePostureOverlay`), reported at every notch | A pack declaring no surface of its own used to have its posture `config` read by nothing. |
| <a id="ns-d21"></a>**NS-D21** — a posture overlay's `path` and `codec` must be the owner's, checked after the owner check | A different file or codec would read to its author like keys written somewhere they are not. |
| <a id="ns-d22"></a>**NS-D22** — the "folded nowhere" note is retired; an ownerless posture patch is an `autonomy` orphan | Every patch the posture fold missed is now `Collect`'s. `(*Pack).SurfacesForReport` and `FoldNote` keep their shape because the release probe compiles against them. |
| <a id="ns-d23"></a>**NS-D23** — a posture overlay is disclosed on the `autonomy` claim as `<posture> contributes keys to <agent/name> (owner still wins)` | NS-D4's precedent, with `config-overlay`'s precedence clause. |
| <a id="ns-d24"></a>**NS-D24** — the notch line counts a posture overlay only when placed (`OverlaySet.PlacesPostureConfigFrom`), and a patch on the pack's own surface by declaration | Once a patch could be an orphan, counting declarations printed a fold under "no effect". |
| <a id="ns-d25"></a>**NS-D25** — a host-only scalar leaves the host the way every overlay key does | `own` regenerates without it; on an `rmw` surface it is recorded `retired:config-overlay:<pack>` and `--revert` removes it; dropping the pack prunes it. A posture-only withdrawal would be a second rule for one record. |
| <a id="PN-D3"></a>**PN-D3** (owner ruling) — no name changes because of which packs are selected; a clash is refused, never resolved by renaming ([pack names](#pack-names)) | *"never rename based on pack inclusion. I hate that more than anything."* Qualifying names only while two selected packs clash made one pack's arrival rename another's skills; a name that cannot change when a pack arrives has to be distinct before it arrives, which is why a namespaced skill is always the longer name. |
| <a id="PN-D4"></a>**PN-D4** (owner ruling) — the user may choose a namespace prefix, never the names that collide | *"it would be ok if the user chooses a namespacing prefix if needed, just not skill names."* Bare names with every clash refused would leave the user dividing third parties' names between them. |
| <a id="PN-D6"></a>**PN-D6** — two packs of one namespace shipping one skill are refused as the source author's defect; the step is selecting one | The only stable alternative is a three-part `<namespace>-<pack>-<skill>` name, which the owner's "few separators" requirement rules out. |
| <a id="PN-D7"></a>**PN-D7** (owner ruling) — a pack outside the shipped set is prefixed unless its entry or source says `bare = true`, and the migration writes `bare = true` on everything it converts | *"nothing changes at conversion, and every pack added later is prefixed until Matt says otherwise."* Do not drop the migration's `bare` marking to "simplify" converted configs: it is what keeps every converted user's skill names unchanged. |
| <a id="PN-D8"></a>**PN-D8** (owner ruling) — a prefixed skill is `<namespace>-<skill>` at every agent | *"one separator, and one name for a skill at every agent."* An agent's own plugin namespace (`plugin:skill`) is not used: pi and agy have none, and the escaped handle (`yolo-packs_2fmatt:foo`) it produced was the defect this design removed. |
| <a id="PN-D9"></a>**PN-D9** (owner ruling) — `skills_tier = "namespaced"` changes no name and is a lint warning where it changes nothing; the user's `bare` holds | *"no pack uses it, and the user's choice should be the one that holds."* It survives only as a wrapper's opt-in to whole-plugin delivery ([PN-D14](#PN-D14)). |
| <a id="PN-D10"></a>**PN-D10** (owner ruling) — records key on where the pack lives; a rename moves nothing, a move re-pins once | *"renaming is what users will do, moving a dotfiles tree is rare, and a hand edit then needs no carry."* |
| <a id="PN-D11"></a>**PN-D11** (owner ruling) — a source's key is its namespace, with no second spelling | *"one word per source is the simpler model, and the rename verb already changes it."* A `namespace` on a source's entry is refused for this reason. |
| <a id="PN-D12"></a>**PN-D12** (owner ruling) — the migration names an unnamed source after its folder, with no prompt, and the conversion offer lists every pack's new name | *"Whatever is most default, less configuration … it would be nice in the 'Do you want to convert?' message to also explicitly spell out the new pack names."* |
| <a id="PN-D13"></a>**PN-D13** (owner ruling) — shipped skills carry no marker by default; `shipped_skill_prefix` in user config adds one | *"by default there should be no marker, but we need to have some config language so that the user can prefix them if they so choose in their user config."* |
| <a id="PN-D14"></a>**PN-D14** — a wrapper that does not set `skills_tier = "namespaced"` delivers its plugin's skills alone, with hooks and MCP servers refused; a whole plugin's inner skills are claimed under the name each agent shows them by; a bare pack is named exactly as before namespaces, with no character or length rule; a source key that is no namespace word loads and is refused only where a namespace is composed from it | Each keeps [PN-D7](#PN-D7)'s "nothing changes at conversion": retiring the tier outright would have silently changed what a wrapped plugin delivers, and applying the name rules to bare names would have refused configs that converted cleanly. |
| <a id="PN-D15"></a>**PN-D15** — PN-D10 is met by an identity index beside the user config, not by re-keying the record files ([the identity index](#pack-identity)) | Every record writer and reader, the migration's record carry and `yolo pack status` stay handle-keyed; the cost is one index file and a read on every launch, and a once-per-race bounce when a launch and a rename overlap. |
| <a id="ns-d26"></a>**NS-D26** — every vehicle takes posture overlays with no vehicle-specific code | Every boot runs `ConfigurePackSurfaces` and every host render runs `RenderHostPack`, both over `Collect`, so the render mark keeps a host-applied scalar out of a later jail (`TestAHostOnlyScalarReachesTheHostAndNoJailLaunchedAfterIt`). |
| <a id="OQ-M1"></a>[**OQ-M1**](#OQ-M1) (pack manifests, ruled 2026-10-25) — **grouped by kind, the pack's identity stated once, in the same break as the configs** ([grouped `pack.toml`](#grouped-pack-toml)) | Ruled as lever P3 of [OQ-RC19](config/rulings.md#OQ-RC19), landing under [OQ-RC5](config/rulings.md#OQ-RC5) (not waiting for `exposes`). The syntax-independent model change (group by kind, state identity once, per-kind defaults for `into`/`path`/`codec`) carries the bulk of the gain. Because an older yolo reads a regrouped manifest as empty or refuses omission defaults, the new shape takes a new filename (`pack.toml`) with `yolo pack migrate` handling the move. Note from the 2026-09/10 measurements: gzip compression ratio is orthogonal to human readability (deleting predicted repetition moves the ratio *up*), so never re-derive a byte-ratio gate for manifest design. |
| <a id="OQ-M2"></a>[**OQ-M2**](#OQ-M2) (pack manifests, ruled 2026-10-25) — **TOML, with the model change** | Ruled by [OQ-RC2](config/rulings.md#OQ-RC2) for every file a person writes, manifests included. Weighed alternatives: restructured JSONC (kept its model change, moved to TOML); data-only Lua (rejected: makes manifests code executed to be read, changing the trust model); Starlark (rejected: new dependency, second language, still code); Jsonnet/CUE/Dhall (rejected: heaviest dependencies, overpowered for data); YAML/TOML alone without the model change (no fix on its own — moves the same repetition into another file). |
| <a id="OQ-M3"></a>[**OQ-M3**](#OQ-M3) (pack manifests, 2026-10-25) — **moot: a manifest is a literal TOML file, so nothing is executed to be read** | Mattered only if [OQ-M2](#OQ-M2) picked a code syntax. A code syntax proposed again reopens it, with [M5](#manifest-principles-m1-m5) (pure, sandboxed, result validated and footprinted as literal data) as the condition. |
| <a id="OQ-M4"></a>[**OQ-M4**](#OQ-M4) / <a id="MN-D1"></a>**MN-D1** (pack manifests, 2026-09-30; **reversed 2026-10-25**) — originally decided that user and workspace configs keep JSONC whatever [OQ-M2](#OQ-M2) rules for manifests | Reversed on 2026-10-25 by [OQ-RC2](config/rulings.md#OQ-RC2): user and workspace configs moved to TOML alongside manifests. |
| <a id="OQ-D1"></a>[**OQ-D1**](#OQ-D1) (slots and contributions, owner ruling 2026-09-20) — **a second top-level axis, `exposes`** ([slots](#slots-and-contributions)) | A `kind` names a contribution (what a pack supplies); a slot is what a pack accepts, and making it a kind puts the receiving role inside the supplying vocabulary (`internal/packdecl/slots.go`, `03d840238`). |
| <a id="OQ-D2"></a>[**OQ-D2**](#OQ-D2) (slots and contributions, owner ruling 2026-09-20) — **address slots by the agent `bin` name (`<bin>/<slot>`)**, never the pack slug | Content survives swapping which pack supplies that agent; ratifies what `briefing` and `skills` already did across all eight shipped agent packs. |
| <a id="OQ-D3"></a>[**OQ-D3**](#OQ-D3) (slots and contributions, owner ruling 2026-09-20) — **the split reaches all three kinds (`briefing`, `skills`, `files`)** | The `agent`/`agents` conflation was identical across all three kinds; once [`OQ-D5`](#OQ-D5) lifted identity to pack scope, migrating all three became a deletion of repeated `agent =` lines rather than a rename. |
| <a id="OQ-D4"></a>[**OQ-D4**](#OQ-D4) (slots and contributions, owner ruling 2026-09-20) — **wire names `exposes`, `accepts`, and `to` (provisional at ruling; built in `03d840238`)** | `exposes` and `accepts` read as the receiving end and `to` is the shortest name that is not `into`. Although `to` also appears on `Mount.To`, `HostFile.To`, and `AdapterPair.To`, in `pack.toml` slot `to` lives only on `[[files]]`, `[[briefing]]`, and `[[skills]]` and in `pack.json` `adapts.to` is nested, so there is zero parsing ambiguity. |
| <a id="OQ-D5"></a>[**OQ-D5**](#OQ-D5) (slots and contributions, owner ruling 2026-09-20) — **agent identity is declared once per pack, never derived** | Core knows an "agent" only insofar as it identifies a config target; a pack provides **0 or 1** agents and must name the one it provides (`03d840238`, `3ddf6d669`). |
| <a id="slots-alias-root"></a>[**Alias-root layout**](#slots-alias-root) (slots and contributions, 2026-09-21) — **`<slot>/<pack>` at every notch through one resolver (`packload.SlotLanding`)** | Restated [`OQ-4`](../design/pi-pack-extensions.md#10-decision-ledger) where it could be read after the host notch had landed addressed trees at the slot root; pinned at both notches by `filesslotparity_test.go`. |
| <a id="SC-D1"></a><a id="OQ-D7"></a>[**SC-D1**](#SC-D1) ([`OQ-D7`](#OQ-D7), *implementation decision*, 2026-09-30) — **`accepts` is a closed compatibility-check vocabulary; `Combine` stays on the `kind`** | One value per shape a shipped kind produces (`"briefing"`, `"skills"`, `"tree"`). A mismatch between a contribution's kind and the addressed slot's `accepts` is fatal ([`SC-D6`](#SC-D6)). Reserved `briefing`/`skills` slots inherit their kind's shape ([`SC-D2`](#SC-D2)) and refuse a mismatched `accepts`; non-reserved slots require `accepts`. Unknown `accepts` is refused strictly and skipped with a skew note on `DecodeTolerant` (`internal/packdecl/slots.go`, `internal/packdecl/skew.go`, `03d840238`). |
| <a id="SC-D2"></a><a id="OQ-D8"></a>[**SC-D2**](#SC-D2) ([`OQ-D8`](#OQ-D8), *implementation decision*, 2026-09-30) — **slots receiving `briefing` or `skills` are named for their kind, by rule** | Reserved names `briefing` and `skills` let content packs write `to = "pi/briefing"` without reading pi's manifest, and let omitted-`to` broadcasts match every selected agent's slot of that name (`internal/packdecl/slots.go`, `internal/packload/mergedest.go`, `03d840238`, `aa5a032fb`). |
| <a id="SC-D3"></a><a id="OQ-D11"></a>[**SC-D3**](#SC-D3) ([`OQ-D11`](#OQ-D11), *implementation decision*, 2026-09-30) — **`Surface.Agent` stays the owner segment of every surface address; pack-scope `agent` fills it for pack declarations** | Core's own surfaces (`mise/config`, `user/<slug>`) belong to no pack and keep explicit owners. A pack's `config` surfaces, `exposes` entries, `[[instructions]]`, and `autonomy` posture config patches inherit pack-scope `agent`; naming a different owner is refused strictly (`manifest.DecodeSurfacesWithAgent`, `internal/packdecl/instructions.go`, `3ddf6d669`). Addresses (`config-overlay`/`config-list` `surface`, `to`) stay explicit. `exposes` on a pack without `agent` is refused strictly, not on `DecodeTolerant`. |
| <a id="SC-D4"></a><a id="OQ-D6"></a>[**SC-D4**](#SC-D4) ([`OQ-D6`](#OQ-D6), *designer decision*, 2026-12-02, reversible by the owner) — **shipped packs migrate in one release without duplicate `{agent, into}` + `exposes`; user packs keep a compatibility window with `yolo pack migrate` and a no-double-delivery guard** | Per-launch pack trees ([`OQ-PK2`](#oq-pk2)) mean an attach never hands a newer release's packs to an older running jail (`guardNoRestageOnAttach`, `packs/releasedecode_test.go`), and fresh launches mount paired binaries and bundles; `TestShippedAgentPacksKeepIntoForSkew` is retired. User packs remain readable in legacy `{agent, into}`/`agents` form until a later release retires it and are rewritten by `yolo pack migrate` (`internal/packmigrate/slotspelling.go`). Declaring the same slot in both `exposes` and legacy `{agent, into}` is refused strictly and deduplicated (`exposes` wins with a skew note) on `DecodeTolerant`. |
| <a id="SC-D5"></a><a id="OQ-D9"></a>[**SC-D5**](#SC-D5) ([`OQ-D9`](#OQ-D9), *designer decision*, 2026-12-02, reversible by the owner) — **`to` accepts a scalar string or a non-empty list of slot addresses (decoded as N deliveries of one source); omitting `to` on `briefing`/`skills` is broadcast** | Preserves `agents = ["claude", "pi"]` without repeating `from` (forbidden for briefings by [`OQ-PB5`](#oq-pb5)). Empty `to = []`, duplicate `to` entries, `to` + `into`, and `to` + `agents` are refused strictly (duplicates deduplicated on `DecodeTolerant`); on `files`, omitting `to` requires `into` (`packdecl.SlotTargets`, `03d840238`, `aa5a032fb`). |
| <a id="SC-D6"></a><a id="OQ-D10"></a>[**SC-D6**](#SC-D6) ([`OQ-D10`](#OQ-D10), *designer decision*, 2026-12-02, reversible by the owner; unknown-agent arm bound by the owner's 2026-10-31 [FS-D6](#FS-D6) ruling) — **four-way severity split for `to = "<agent>/<slot>"`** | (1) Malformed syntax: fatal at authoring/strict load (`pack lint` included). (2) Unknown `<agent>`: skipped and disclosed (`packload.AgentAudienceSkips`), never fatal and never at `pack lint` — bound by the owner's 2026-10-31 words: *"There's no way to know what packs could be selected. The premise is false. We just need to skip by default. There's no way to warn about the typo. You can't have both."* (3) Known `<agent>`, missing `<slot>`: reported non-fatally at launch pre-flight, `yolo host apply`, and `yolo check`, naming exposed slots. (4) Known `<agent>` and `<slot>`, incompatible `accepts` shape ([`SC-D1`](#SC-D1)): fatal at launch pre-flight, `yolo host apply`, and `yolo check` (`internal/packload/agentaudience.go`, `aa5a032fb`). |
| <a id="SC-D7"></a><a id="OQ-D12"></a>[**SC-D7**](#SC-D7) ([`OQ-D12`](#OQ-D12), *designer decision*, 2026-12-02, reversible by the owner) — **many uniquely named slots per agent; distinct names may share `into`; at most one `files` tree per contributing pack per slot** | Retires [`pi-pack-extensions.md`](../design/pi-pack-extensions.md)'s one-files-destination-per-agent ruling ([`OQ-1`](../design/pi-pack-extensions.md#10-decision-ledger), `packdecl.validateFilesDestinations`). Duplicate slot `name` per pack is fatal on the strict path (not on `DecodeTolerant`); shared `into` is allowed at schema time with resolved collisions caught by `PackDestConflicts`. `packdecl.validateAddressedFiles` generalizes from `(pack, agent)` to `(pack, to)`, keeping jail bind-mounts and host file-renders identical without host-side tree merging; `briefing` and `skills` keep allowing multiple contributions per pack to one slot (`internal/packdecl/slots.go`, `internal/packdecl/contributes.go`, `03d840238`). |
| <a id="FS-D1"></a>[**FS-D1**](#FS-D1) (**owner ruling**, 2026-10-30) — **machine-wide agent-addressed delivery for `agy` subagents across every notch and backend; per-project `.agents/agents/` stays an override only** | The maintainer runs Argon through `agy` in every setting (host, jail, subprocess, direct) and every project: *"I use argon in agy in all scenarios, host and jail subprocess and not. not sure how this could be per-project."* |
| <a id="FS-D2"></a>[**FS-D2**](#FS-D2) (*designer decision*, 2026-10-30, reversible by the owner) — **a path into another pack's state folder is an address (`to = "<agent>/<slot>"`); nested delivery under a selected pack's state stays legal** | Agent-addressed `[[files]]` keeps core ignorant of agent paths, lands only while the agent's pack is selected, and leaves when it is dropped ([foreign-parent delivery](#foreign-parent-delivery)). |
| <a id="FS-D3"></a>[**FS-D3**](#FS-D3) (*designer decision*, 2026-10-30, reversible by the owner) — **`packs/agy/pack.toml` declares the `agents` `[[exposes]]` tree slot** (`into = ".gemini/config/agents"`, `expects = ["agent.md"]`) | The slot belongs to the shipped `agy` pack (`79103c6d4`). |
| <a id="FS-D4"></a>[**FS-D4**](#FS-D4) (*designer decision*, 2026-10-30, reversible by the owner) — **layout refusals name each occupied path individually with its own removal command** | Never offer a whole-account/whole-home reset for a single occupied path. Satisfied for every live launch by `occupiedWorkspaceHomeError` (`MMP-D25`, `internal/entrypoint/darwinhomelayout.go`). |
| <a id="FS-D5"></a>[**FS-D5**](#FS-D5) (*designer decision*, 2026-10-30, reversible by the owner; refined by [`FS-D8`](#FS-D8) and [`FS-D9`](#FS-D9)) — **no new refusal of foreign-parent delivery on any backend; the same warning on all of them** | Keeps parity across podman, Apple Container, macos-user, and `yolo host apply` (`packload.ForeignParentDeliveries`, `79103c6d4`). |
| <a id="FS-D6"></a><a id="OQ-FS6"></a>[**FS-D6**](#FS-D6) ([`OQ-FS6`](#OQ-FS6), **owner ruling**, 2026-10-31) — **content addressed to an agent no selected pack provides is skipped and disclosed by default, with no `if` key and no typo refusal** | *"There's no way to know what packs could be selected. The premise is false. We just need to skip by default. There's no way to warn about the typo. You can't have both."* Built in `packload.AgentAudienceSkips` (disclosed by launch `discloseAudienceSkips`, `yolo host apply`, and `yolo check` `[SKIP]` rows) and extended to `to` by [`SC-D6`](#SC-D6). |
| <a id="FS-D7"></a><a id="OQ-FS1"></a>[**FS-D7**](#FS-D7) ([`OQ-FS1`](#OQ-FS1), *designer decision*, 2026-12-03, reversible by the owner) — **ship the plain `[[exposes]]` `agents` slot in `packs/agy/pack.toml` (Branch A) with no new manifest field** | The slot declaration is identical across Branches A, B, and C, Google's docs match `<slot>/<pack>/agent.md`, and adding `as` or `layout = "flat"` before [the live `agy` `/agents` probe](#agy-agents-slot-probe) proves directory-name precedence would invent schema on speculation (`79103c6d4`). |
| <a id="FS-D8"></a><a id="OQ-FS2"></a>[**FS-D8**](#FS-D8) ([`OQ-FS2`](#OQ-FS2), *designer decision*, 2026-12-03, reversible by the owner) — **warn only where a known unselected pack declares the dot-directory as `[[state]]`** | `yolo pack lint` prints a `note`, and `yolo check`, launch pre-flight (`warnForeignParents`), and `yolo host apply` print a warning; silent on unclaimed dot-dirs and nested deliveries under selected packs. Advice only, reserving and refusing nothing ([`OQ-BH14`](jail-home.md#oq-bh14), `packload.ForeignParentDeliveries`, `79103c6d4`). |
| <a id="FS-D9"></a><a id="OQ-FS3"></a>[**FS-D9**](#FS-D9) ([`OQ-FS3`](#OQ-FS3), *designer decision*, 2026-12-03, reversible by the owner) — **no overlay top-level-directory attribution or auto-reclaim; keep [`OQ-HT2`](macos-user-home-tiers.md#oq-ht2) intact** | Slice 12a (`MMP-D25`) moved both `seatbelt-self` and `seatbelt-yolo-account` onto per-workspace `HOME` (`DeriveDarwinWorkspaceHome`), eliminating the shared-account-home collision; building auto-reclaim for retired `DeriveDarwinHomeLayout` would be dead code. |
| <a id="FS-D10"></a><a id="OQ-FS4"></a>[**FS-D10**](#FS-D10) ([`OQ-FS4`](#OQ-FS4), *designer decision*, 2026-12-03, reversible by the owner) — **stop `bootDarwin` immediately when `darwin_home_layout` fails** | `darwin_home_layout` is the first step that writes into `HOME`, and every later step writes into tiers it lays; narrows [`A12`](jail-home.md#why-its-this-way) for this one step on `bootDarwin` only while container boots keep report-every-problem (`runSteps`, `darwinLayoutStopLine`, `79103c6d4`). |
| <a id="FS-D11"></a><a id="OQ-FS5"></a>[**FS-D11**](#FS-D11) ([`OQ-FS5`](#OQ-FS5), *designer decision*, 2026-12-03, reversible by the owner) — **retired: no `/Users/_yolojail` dangling-link housekeeping in `yolo check` or `yolo prune`** | Neither macOS-user mode lays workspace links in `/Users/_yolojail` after slice 12a (`MMP-D25`), and owner ruling [`OQ-MM4`](../design/macos-user-model.md#OQ-MM4) forbids migrating, cleaning up, or announcing the old account once launches move. |
| <a id="n6-copilot-bundle-lesson"></a>**N6** (pack-host-management plan, 2026-08-02) — inspect the installed agent bundle and issue tracker rather than trusting vendor docs alone | A docs-only pass got three facts wrong about GitHub Copilot CLI (v1.0.48): whether it reads `.claude/skills`, whether plugin skills are namespaced, and whether `github/copilot-cli#1766` was closed. Grepping the installed bundle (`app.js`) showed `.claude-plugin/plugin.json` discovery, `pluginName:name` invocation namespacing, and bare-name collision deduplication. |
| <a id="OQ-R25"></a>[**OQ-R25**](#OQ-R25) (owner ruling, 2026-12-03) — **convergent `files` render pruning is already implemented across host (`26f4706b8`), container (`8c85066b2`), and macOS-user notches; close Req #25 with no further change** ([the host copy converges](#host-files-converge)) | Host apply and the `yolo host --` apply gate retire unchanged orphans from the ownership record and name changed ones (`hostfilesretire.go`), while jail launches bind only the current set and retire and disclose dropped mountpoints via `preparePackFiles`. |
| <a id="SCM-D1"></a>[**SCM-D1**](#SCM-D1) (*designer decision from operator request*, 2026-12-08, reversible by the owner) — **group identical `hostskills.Collision` entries across destinations via pure `GroupCollisions` and route `CollisionError`, `yolo host apply`, and `yolo check` through it** ([grouped skill collision refusals](#grouped-skill-collision-refusals)) | One colliding skill delivered to N agent directories is one conflict between packs, not N repeated errors; keying by `(Name, Claims, Step)` collapses identical collisions with sorted unique `Dirs` while keeping differing claims or steps separate (`02aa54e0c`, `ec2644713`). |
| <a id="SCM-D2"></a>[**SCM-D2**](#SCM-D2) (*designer decision from operator request*, 2026-12-08, reversible by the owner) — **compute `NamespaceStep` in `internal/packsrc`, thread it through `config`/`packload`/`packtreerecord`/`jailcontent`/`hostskills`, and emit concrete `yolo` CLI verbs in collision steps** ([grouped skill collision refusals](#grouped-skill-collision-refusals)) | Replaces hand-edit `bare = false` advice with exact `yolo config set ...` commands (distinguishing source-level vs entry-level `bare = true`), `yolo pack remove <pack>`, and local-skill rename guidance, preserving `NamespaceStep` across attach via `PackTreeRecord` (`a6d8e0797`, `02aa54e0c`, `ec2644713`). |
| <a id="SCM-D3"></a>[**SCM-D3**](#SCM-D3) (*designer decision from operator request*, 2026-12-08, reversible by the owner) — **add `Pack.DisplaySourcePath` for `PackLayer` so non-local packs show pack-relative slash paths and local packs show `~`-shortened editable paths** ([grouped skill collision refusals](#grouped-skill-collision-refusals)) | Keeps internal cache and staging paths (`packs/trees/<sha>`, `embedded-packs/<hash>`, `pack-trees/<id>`) out of user-facing skill collision refusals while leaving `Pack.SourcePath` unchanged for non-display callers (`a6d8e0797`, `02aa54e0c`, `ec2644713`). |

## Current values

Verified at `7ad8358c`; the `config-list` rows at `5a44129d`; the two fetch rows were read from the working tree of the 2026-09-25 change that adds them, before it was committed. The prose above explains what each of these is for; this table is the
only place the values themselves are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Branch refresh interval | one hour: a branch-pinned git pack is re-fetched at launch when its last successful fetch is older ([`OQ-PF1`](#oq-pf1)) | `packsrc.BranchRefreshInterval` |
| Launch-time fetch timeout | 60 seconds per repository fetch, shared by its clone or fetch and its checkouts, against the store's 2-minute default for `install` and `update` | `packsrc.LaunchFetchTimeout`, `packsrc.Store.Timeout` |
| Kind set | the `footprints` map key, from which `KnownKinds()` derives (sorted alphabetically) | `packdecl.footprints`, count-pinned by `packdecl.TestKnownKindsCoverEveryConstant` |
| Hook set | `shared_credentials`, `shared_directory`, `unshare_directory`, `per_jail_history`, `boot_check` (see [the boot check](#the-boot-check-hook)). `claude_plugins` was a member until it was retired ([`OQ-2`](../design/pi-pack-extensions.md#10-decision-ledger), 2026-09-19 — retire it and add nothing like it, no agent-named hook); the name is not unknown but REFUSED, with a migration message | `packdecl.KnownHooks`, drift-pinned by `entrypoint.TestHookSetsAgree`; the refusal is `packdecl.RetiredHook` |
| Manifest top-level keys | `name`, `description`, `agent`, `exposes`, `contributes`, `skills_tier`, `supersedes`, `needs` | `packdecl.Manifest` |
| Conventional briefing source | every `*.md` directly inside `briefing/` | `packdecl.DefaultBriefingDir`, `packdecl.ConventionalBriefingFile` |
| Never a briefing source | `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, at any depth | `packdecl.RepositoryInstructionFile` |
| Which contribution governs each source | one per file, destinations excluded | `packload.GovernedSources` |
| Briefing source order within a pack | byte-wise by cleaned pack-relative path | `packload.GovernedSources` |
| Local pack's migrated prose | `~/.config/yolo-jail/local/briefing/local.md`; legacy `local/AGENTS.md` | `entrypoint.LocalPackBriefingRel`, `entrypoint.LegacyLocalPackBriefingRel` |
| Scaffolded briefing file | `briefing/<pack>.md`, or `briefing/prose.md` for a reserved name | `cli.scaffoldBriefingRel` |
| Conventional skills source | `skills/` | `packdecl.Contribution.SkillsSource` |
| Blocker dir (first on PATH) | `~/.yolo/bin/block` | `entrypoint.BootPath` |
| Launcher dir (third on PATH, after `~/.yolo/bin/live`) | `~/.yolo/bin/launch` | `entrypoint.BootPath` |
| PATH order | `block : live : launch : $NPM_CONFIG_PREFIX/bin : $GOPATH/bin : $HOME/.local/bin : /run/yolo/packages/bin : /bin : /usr/bin`, with the workspace's [active mise tools](program-delivery/evergreen-and-updates.md#active-mise-tools) added after `launch` | `entrypoint.BootPath` (and one independently-written copy, the `.bashrc` export; `macosuser.SandboxPath` takes its head from `entrypoint.HomePathDirs`) |
| Shim bypass | `YOLO_BYPASS_SHIMS=1` | `internal/entrypoint` |
| Unversioned npm launcher poll | once per jail start (a claim on `~/.local/state/yolo/launch-checks/<bin>.<id>`) | `entrypoint` launcher generation (`_update_due`) |
| `install_hints` managers | `brew`, `brew-cask`, `apt`, `dnf`, `pacman`, `nix` | `packdecl` install-hints validation |
| Mounted pack root | `YOLO_PACK_ROOT` | `internal/cli/run/packs.go`, `packsrc.Store` |
| Host staging root | `<global storage>/agents/<container>/packs/<slug>` | `paths.AgentsDir`, `PackEntry.Slug` |
| Lockfile | `~/.config/yolo-jail/packs.lock.json` (beside the user config) | `packsrc/lock.go` |
| Longest delivered name | 64 characters, the strictest limit any agent states (pi's and Codex's skill-name rule, read from their bundles on 2026-10-31) | `packname.MaxLen` |
| Identity index | `pack-identities.json` beside the user config | `packsrc.IdentityIndexName` |
| Parked handle | `~parked/<first 12 hex digits of the identity's SHA-256>` | `packsrc.ParkedHandle` |
| Converted-config backups that turn on the default-namespace warning | `config.jsonc.pre-migrate`, `config.json.pre-migrate` in the user config directory | `packload.ConvertedConfigBackups` |
| Conventional local pack | `~/.config/yolo-jail/local` (`briefing/`, `skills/`) | `paths.LocalPackDir` |
| Config-surface layer order | `defaults < host < workspace < config-overlay < config-list < capture-overlay < list-capture < computed`, then the managed floor; nothing fills `workspace` ([why](#config-surfaces-and-the-compose-engine)) | `internal/agentcfg` (`Compose`, `listcontrib.go`) |
| `config-list` records | `stateful`: `<agent>-<name>.list-capture.json` beside the overlay; `rmw`: `<agent>-<name>.list-record.json` under the provenance directory. Each is written only for a surface with a list path | `render.Target` (`ListCapturePath`, `ListRecordPath`) |
| Managed null | JSON: assigned (renders `null`); TOML: deletes the key | `agentcfg.enforceManaged`, `agentcfg.enforceManagedTOML` |
| Derive VM run budget | 5s wall clock | `luahook.DefaultTimeout` |
| Derive sandbox libraries | base, string, table, math (minus `math.random` and `math.randomseed`) | `luahook.openSandboxLibs`, `ForbiddenGlobals`, `extraStrippedGlobals` |
| Packs shipping a `derive.lua` | `agy`, `claude`, `codex`, `copilot`, `omp`, `opencode`, `pi` | `packs/*/derive.lua`, all run by `TestEveryShippedPackDeriveStillRuns` |
| Surface modes | `stateful` (default), `computed`, `rmw`, `unrendered` | `internal/agentcfg/manifest` |
| `state` scopes | `workspace` (default), `machine` (requires `because`) | `packdecl` |
| `skills_tier` values | `""` / `flat`, `namespaced`; `namespaced` delivers a wrapped plugin whole ([PN-D14](#PN-D14)) | `packdecl.Manifest.SkillsTier` |
| Derive registrations | `yolo.derive(agent, surface, fn)`, `yolo.env(agent, fn)` | `internal/agentcfg/luahook` |
| Derive helpers | `yolo.model_for(alias)` → `"<provider>/<id>", "<id>"` or `nil`, for the selected provider only; warns for a missing `default`, `fast`, `balanced` or `frontier` | `luahook/modelfor.go` |
| Derive ctx sentinels | `ctx.tombstone`, `ctx.empty_array`, `ctx.in_full(t)` | `luahook/derive.go` |
| Derive ctx sources | live tables `ctx.mcp_servers`, `ctx.lsp_servers`, `ctx.providers`, `ctx.use_profiles`; scalars `ctx.agent`, `ctx.surface`, `ctx.selected_provider`, `ctx.profile_name`; `ctx.profile` | `luahook.DeriveCtx`, `knownDeriveSources` |
| Loophole settings token | `{settings}` in a manifest `cmd` | `internal/loopholes/settings.go` |
| Settings types | `string`, `bool`, `int`, `string_list` | `loopholedecl/settings.go` |
| Settings scope default | `user` | `loopholedecl/settings.go` |
| Cgroup loophole name constant | `paths.BuiltinCgroupLoopholeName` | `internal/paths` |
| Core-owned config surfaces | `mise/config` and nothing else | `agentcfg.BuiltinManifest` |
| Host ownership records | `~/.local/share/yolo-jail/host-skills-manifest.json` (per-entry `skills` and `files`); `host-composed-skills.json` beside it (composed skills) | `cli.hostSkillsManifestPath`, `cli.hostComposedSkillsManifestPath` |
| Host-render archive | `~/.local/share/yolo-jail/archive/<bucket>/<stamp>/`, one bucket per kind plus `retired` for a dropped pack's `skills` and `files` | `cli.hostArchiveRoot`, `cli.archiveBucketRetired`; swept by `prune.PruneHostArchiveBuckets` |
| Retired provenance label | `retired:<the layer that last claimed the key>` | `agentcfg.RetiredLayer`, `agentcfg.RetiredOf` |
