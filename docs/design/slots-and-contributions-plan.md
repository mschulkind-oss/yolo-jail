---
title: "Slots are not kinds: implementation plan"
date: 2026-12-02
status: accepted
stage: BUILT
planning-actions: none
next: "Graduate slots-and-contributions.md into docs/reference/pack-system.md and rework pi-pack-extensions.md onto exposes"
depends-on: [slots-and-contributions.md]
tags: [plan, packs, manifest, declarations, slots, audience]
summary: "Tree-grounded implementation handoff for slots-and-contributions.md: Tasks 1-4 build Slices 1-4 (schema, resolution and slot-axis applicability, pack-scope surface identity, and shipped manifest migration with pack migrate and skew-test updates)."
---

# Slots are not kinds: implementation plan

**Design stamped at:** b6d1dd7de62961724ca22a86d317383241f9f7b4

**Status:** 2026-12-02 (**BUILT**). Tasks 1–4 are all built: Task 1 (`03d840238`), Task 2
(`aa5a032fb`), Task 3 (`3ddf6d669`), and Task 4 (shipped agent pack migration,
`internal/packmigrate/slotspelling.go`, `packoverlay.registrationsOf` slot view,
`packs/releasedecode_test.go`, `internal/packload/agentsurfaces_test.go`, and docs).
**Design:** [`slots-and-contributions.md`](slots-and-contributions.md) (all filed rulings settled:
[`OQ-D1`–`OQ-D5`](slots-and-contributions.md#7-decision-ledger) owner rulings,
[`SC-D1`](slots-and-contributions.md#SC-D1)–[`SC-D3`](slots-and-contributions.md#SC-D3)
implementation choices, and
[`SC-D4`](slots-and-contributions.md#SC-D4)–[`SC-D7`](slots-and-contributions.md#SC-D7) designer
decisions, reversible by the owner).

Precedence: the design wins on behavior, the tree wins on fact (cosmetic drift only: follow the
tree and say so in the report), this file is advice and the first thing to be wrong. **Stop and
report** if a named seam does not exist, a settled ruling contradicts the tree, a change must cross
a task's fence, or a gate fails outside the task's scope.

## Wire-name note ([`OQ-D4`](slots-and-contributions.md#7-decision-ledger))

[`OQ-D4`](slots-and-contributions.md#7-decision-ledger) left `exposes`, `accepts`, and `to`
provisional while noting that `to` already appears on `Mount.To`, `HostFile.To`, and
`AdapterPair.To`. Verified against `internal/packdecl/contributes.go` and `internal/packdecl/toml.go`:
in `pack.toml`, `to` lives on `[[files]]`, `[[briefing]]`, and `[[skills]]` (never on `[[mount]]`,
`[[host_file]]`, or `[[adapter]]`), and in legacy `pack.json`, `adapts` is a nested object
(`adapts.to`). There is zero JSON or TOML parsing ambiguity, so Slice 1 uses `exposes`, `accepts`,
and `to` unless the owner proposes a replacement before Slice 1 lands.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/packdecl/exposes.go` (new) | `Slot` struct (`name`, `into`, `accepts`, `after`, `warns_above_chars`, `project_dirs`, `reserved`, `reserved_notes`, `expects`, `register`), closed `accepts` vocabulary, reserved `briefing`/`skills` slot rules (`SC-D1`, `SC-D2`), `Manifest.Slots()` unified accessor, strict `validateExposes` (`SC-D3`, `SC-D7`), no-double-delivery check (`SC-D4`), and tolerant `unknownAcceptsSkip` (`SC-D1`) | 1 |
| `internal/packdecl/packdecl.go` | top-level `Agent string` and `Exposes []Slot` on `Manifest`; wire strict slot validation into `Manifest.Validate` | 1 |
| `internal/packdecl/contributes.go` | `To` field (scalar string or non-empty string list, `SC-D5`) on `Contribution`; `to`-xor-`into` and `to`-xor-`agents` validation; generalize `validateAddressedFiles` from `(pack, agent)` to `(pack, to)` (`SC-D7`); retire one-files-destination-per-agent limit for `exposes` (`SC-D7`) while preserving legacy `{agent, into}` / `agents` decoding for user packs (`SC-D4`) | 1 |
| `internal/packdecl/skew.go` | `DecodeTolerant` skips unknown `accepts` values with a skew note (`SC-D1`, mirroring `unknownViaSkip`), skips duplicate legacy `{agent, into}` shadowed by `exposes` with a note (`SC-D4`), and deduplicates `to` lists (`SC-D5`) | 1 |
| `internal/packdecl/toml.go`, `internal/packdecl/tomlencode.go` | decode and encode top-level `agent`, `[[exposes]]`, and scalar-or-list `to` | 1 |
| `internal/packdecl/filesregister.go`, `internal/packdecl/projectdirs.go`, `internal/packdecl/warnsabovechars.go` | validate and read `register`, `expects`, `project_dirs`, and `warns_above_chars` on `Slot` entries as well as legacy destination contributions | 1 |
| `internal/packdecl/exposes_test.go` (new), `internal/packdecl/audience_test.go` | strict/tolerant schema, `accepts` skew skip, `to` scalar/list, cardinality, and no-double-delivery tests | 1 |
| `internal/packload/mergedest.go` | resolve destinations through `Manifest.Slots()` (merging `exposes` + unshadowed legacy `{agent, into}`), route `to` addresses (`<agent>/<slot>`) and kind-named broadcasts (`SC-D2`, `SC-D5`), and keep `SlotLanding` (`<slot>/<pack>`) as the one join | 2 |
| `internal/packload/footprint.go` | include `Decl.Agent` and `Exposes` in `agentNameClaims` (`AgentNames`, `AgentNameCollisions`); report `exposes` slots and `to`-addressed contributions in `Claims` without blank-target exclusive collisions | 2 |
| `internal/packload/agentaudience.go` | implement the four-way `to` severity model (`SC-D6`): unknown `<agent>` skipped and disclosed (`AgentAudienceSkips`), known `<agent>` missing `<slot>` reported non-fatally naming exposed slots, incompatible `accepts` shape fatal naming slot/accepts/kind | 2 |
| `internal/packload/registration.go`, `internal/packload/governance.go`, `internal/packload/projectskilldirs.go` | read `register`/`expects` and `project_dirs` from `Manifest.Slots()`; keep legacy destination skipping in `governance.go` | 2 |
| `internal/render/fieldset.go`, `internal/render/fieldset_test.go` | add slot-axis applicability (`HonorsSlots` / `RefuseSlot`) alongside `packdecl.Kind` so host/guest/jail censuses explicitly classify `exposes` instead of losing refusal-by-name | 2 |
| `internal/cli/run/packfiles.go`, `internal/cli/run/briefingdest.go`, `internal/cli/run/unmatchedaudience.go`, `internal/cli/run/mcpsigninadvice.go`, `internal/cli/run/managedmcpsignin.go`, `internal/cli/run/prepare.go`, `internal/cli/run/packs.go` | read destinations through the unified slot accessor; surface `SC-D6` missing-slot reports and fatal shape-mismatch refusals at launch pre-flight | 2 |
| `internal/basehome/decls.go`, `internal/hostskills/compose.go`, `internal/entrypoint/hostbriefing.go`, `internal/entrypoint/hostfilestree.go`, `internal/cli/applyhostprune.go`, `internal/cli/hostapplyfailures.go`, `internal/cli/apply.go`, `internal/cli/pack.go`, `internal/cli/check/packs.go` | read destinations through the unified slot accessor; wire `SC-D6` missing-slot and fatal shape-mismatch diagnostics into `yolo check` and `yolo host apply` | 2 |
| `internal/agentcfg/manifest/load.go` | add `DecodeSurfacesWithAgent(data []byte, packAgent string)` to inherit `Surface.Agent` from pack-scope `agent` when omitted and refuse a mismatching explicit `agent` (`SC-D3`), while keeping `BuiltinManifest()` (`mise/config`) and `user/<slug>` untouched | 3 |
| `internal/packload/packload.go` | pass `p.Decl.Agent` into `DecodeSurfacesWithAgent` for both `SurfaceContributions()` and `AutonomyContributions()` posture config patches | 3 |
| `internal/packdecl/instructions.go`, `internal/packdecl/contributes.go` | fill `Instructions.Agent` from `m.Agent` when omitted; strictly refuse `instructions`, `config`, or `autonomy` surface entries whose `agent` disagrees with `m.Agent` (`SC-D3`) | 3 |
| `packs/{agy,claude,codex,copilot,muse-code,omp,opencode,pi}/pack.toml` | declare top-level `agent = "<bin>"`; migrate `briefing`/`skills`/`files` destinations to `[[exposes]]`; migrate addressed `agents` lines in `packs/claude` and `packs/pi` to `to`; remove the 59 redundant per-entry `agent =` lines | 4 |
| `internal/packmigrate/plan.go`, `internal/packmigrate/apply.go`, `internal/packdecl/tomlencode.go` | extend `yolo pack migrate` to rewrite legacy user packs (`{agent, into}` / `agents`) to pack-scope `agent`, `[[exposes]]`, and `to` (`SC-D4`) | 4 |
| `packs/releasedecode_test.go`, `internal/packload/agentsurfaces_test.go` | record last-release decode breaks for the 8 migrated shipped packs under `guardNoRestageOnAttach` (`SC-D4`); retire `TestShippedAgentPacksKeepIntoForSkew` and update `TestAgentSurfaceDestinationsAreDistinct` | 4 |
| `docs/reference/pack-system.md`, `internal/jailcontent/builtinskills/configuring-the-jail/SKILL.md`, [`slots-and-contributions.md`](slots-and-contributions.md) | document `agent`, `[[exposes]]`, `accepts`, and `to`; update [`slots-and-contributions.md`](slots-and-contributions.md) ledger and advance to `stage: BUILT` once verified | 4 |

## Reuse and traps

- **One destination accessor on `packdecl.Manifest`:** provide a single `Manifest.Slots()` helper
  that returns `Exposes` plus any unshadowed legacy `{agent, into}` destinations (synthesized as
  `Slot` values with kind-named `Name` and `Accepts`). Every downstream reader (`mergedest`,
  `packfiles`, `briefingdest`, `basehome`, `hostskills`, `hostbriefing`, `hostfilestree`,
  `applyhostprune`, `mcpsigninadvice`, `managedmcpsignin`, `prepare`, `registration`, `footprint`,
  `projectskilldirs`) consumes that one view instead of maintaining parallel loops over
  `Contributions()`.
- **Tolerant-path discipline (`DecodeTolerant`):** never turn a new authoring rule into a boot-time
  refusal. Unknown `accepts` values skip the slot with a skew note (mirroring `unknownViaSkip` in
  `internal/packdecl/packdecl.go` and `internal/packdecl/skew.go`); duplicate slot names, `exposes`
  without pack-scope `agent`, and duplicate `to` addresses are refused on the authoring/strict path
  only. When a pack declares both `exposes` and a legacy `{agent, into}` for the same slot,
  authoring refuses it and `DecodeTolerant` keeps `exposes` and skips the legacy destination with a
  skew note (`SC-D4`).
- **Keep `SlotLanding` as the one join:** `packload.SlotLanding(packdecl.KindFiles, slot.Into, p.landingName())`
  (`internal/packload/mergedest.go`) must stay the single landing-path calculation for both the
  jail mount emitter (`packFilesTargets`) and the host files renderer, pinned by
  `internal/cli/run/filesslotparity_test.go`.
- **Provide vs. address (`SC-D3`):** `config-overlay` and `config-list` `surface` fields are
  *addresses* (like `to`), not pack identities — do not strip their `<agent>/` prefix in Slice 3.
  Core's `agentcfg.BuiltinManifest()` (`mise/config`) and host-file surfaces (`user/<slug>`) belong
  to no pack and keep their explicit `Surface.Agent`.
- **Last-release skew guard (`packs/releasedecode_test.go`):** Slice 4 will change how the 8
  shipped agent packs decode against the last release. Record those exact breaks under
  `guardNoRestageOnAttach` (pinned by `TestAnAttachToAJailTheLastReleaseLaunchedNeverRidesAlong`)
  per [`SC-D4`](slots-and-contributions.md#SC-D4) rather than weakening the probe.
- **No `pi-pack-extensions` Slice 4 here:** the derive addressed-content source in
  `internal/agentcfg/luahook/derive.go` belongs to
  [`pi-pack-extensions.md`](pi-pack-extensions.md) after Tasks 1–4 land; do not pull it into
  these tasks.

## Tasks

### Task 1: Schema, `exposes` axis, `to` addressing, and tolerant skew skip (Slice 1)

- **After:** none
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `packdecl.Manifest` supports top-level `agent`, `exposes` (`Slot` with `name`, `into`, `accepts`, `after`, `warns_above_chars`, `project_dirs`, `reserved`, `reserved_notes`, `expects`, `register`), and `Contribution.To` (scalar string or non-empty string list) in both `pack.toml` and legacy `pack.json`, with round-trip TOML encoding in `tomlencode.go`.
  - **c2:** Strict validation enforces [`SC-D1`](slots-and-contributions.md#SC-D1) (closed `accepts` vocabulary; `briefing`/`skills` slots inherit their kind's shape and refuse mismatched `accepts`; non-reserved slots require `accepts`), [`SC-D2`](slots-and-contributions.md#SC-D2) (reserved `briefing`/`skills` slot names), [`SC-D3`](slots-and-contributions.md#SC-D3) (`exposes` on a pack without `agent` is refused), [`SC-D4`](slots-and-contributions.md#SC-D4) (legacy `{agent, into}`/`agents` still accepted for user packs; declaring the same slot in both `exposes` and legacy `{agent, into}` is refused), [`SC-D5`](slots-and-contributions.md#SC-D5) (malformed `to` syntax, empty `to = []`, duplicate `to` entries, `to` + `into`, and `to` + `agents` refused), and [`SC-D7`](slots-and-contributions.md#SC-D7) (many uniquely named slots per agent; duplicate slot `name` per pack refused; at most one `files` contribution per pack per `to` slot).
  - **c3:** `DecodeTolerant` skips unknown `accepts` values with a skew note (mirroring `unknownViaSkip`), skips duplicate legacy `{agent, into}` destinations shadowed by `exposes` with a skew note, deduplicates `to` lists, and never adds a boot-time refusal for authoring-only checks.
  - **c4:** `Manifest.Slots()` returns the unified slot view (`Exposes` plus unshadowed legacy `{agent, into}` destinations), and `ProjectSkillDirs()` / `FilesRegister` / `warns_above_chars` read from it.
  - **c5:** `go test -timeout 120s -short ./internal/packdecl` passes.

Implement across `internal/packdecl/exposes.go` (new), `internal/packdecl/packdecl.go`,
`internal/packdecl/contributes.go`, `internal/packdecl/skew.go`, `internal/packdecl/toml.go`,
`internal/packdecl/tomlencode.go`, `internal/packdecl/filesregister.go`,
`internal/packdecl/projectdirs.go`, `internal/packdecl/warnsabovechars.go`,
`internal/packdecl/exposes_test.go` (new), and `internal/packdecl/audience_test.go`.

### Task 2: Slot resolution, four-way `to` severity, and slot-axis applicability (Slice 2)

- **After:** 1
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `packload.ResolveDestinations` (`mergedest.go`), `packload.Registration` (`registration.go`), `packload.Footprint` / `agentNameClaims` / `AgentNames` / `AgentNameCollisions` (`footprint.go`), and `packload.ProjectSkillDirs` (`projectskilldirs.go`) read destinations from `Manifest.Slots()`, resolve `to = "<agent>/<slot>"` (scalar or list, decoded as N deliveries of one source) and omitted-`to` broadcasts on `briefing`/`skills` (`SC-D2`, `SC-D5`), and preserve `SlotLanding` `<slot>/<pack>` parity across jail and host notches.
  - **c2:** All four [`SC-D6`](slots-and-contributions.md#SC-D6) severities are enforced and pinned at launch pre-flight, `yolo host apply`, and `yolo check`:
    - malformed `to` syntax is fatal at strict load;
    - unknown `<agent>` is skipped and disclosed via `packload.AgentAudienceSkips` (never fatal, never at `yolo pack lint`, naming `yolo pack add <provider>` when shipped);
    - known `<agent>` missing `<slot>` is reported non-fatally naming `<agent>`'s exposed slots;
    - known `<agent>` and `<slot>` with incompatible `accepts` shape is fatal naming the slot, what it accepts, and the kind sent.
  - **c3:** `internal/render/fieldset.go` adds explicit slot-axis applicability (`HonorsSlots` / `RefuseSlot`) alongside `packdecl.Kind` so host/guest/jail censuses explicitly account for `exposes`.
  - **c4:** Every downstream destination reader (`internal/cli/run/packfiles.go`, `briefingdest.go`, `unmatchedaudience.go`, `mcpsigninadvice.go`, `managedmcpsignin.go`, `prepare.go`, `packs.go`, `internal/basehome/decls.go`, `internal/hostskills/compose.go`, `internal/entrypoint/hostbriefing.go`, `hostfilestree.go`, `internal/cli/applyhostprune.go`, `hostapplyfailures.go`, `apply.go`, `pack.go`, `internal/cli/check/packs.go`) reads through the unified slot view with parity tests passing.
  - **c5:** `go test -timeout 180s -short ./internal/render ./internal/packload ./internal/basehome ./internal/hostskills ./internal/entrypoint ./internal/cli/run ./internal/cli/check ./internal/cli` passes.

Implement across the files named in the Task 2 rows of [Map](#map).

### Task 3: Pack-scope agent identity for config surfaces, autonomy postures, and instructions (Slice 3)

- **After:** 1
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `manifest.DecodeSurfacesWithAgent` (`internal/agentcfg/manifest/load.go`) fills `Surface.Agent` from the pack's top-level `agent` when a pack's `config` or `autonomy` surface omits `agent`, and refuses an explicit `agent` that disagrees with the pack's `agent` (`SC-D3`), while `agentcfg.BuiltinManifest()` (`mise/config`) and host-file surfaces (`user/<slug>`) retain their explicit owner.
  - **c2:** `packload.Pack.SurfacesForReport` and its callers in `internal/packload/packload.go` decode both `SurfaceContributions()` and `AutonomyContributions()` posture patches through `DecodeSurfacesWithAgent(..., p.Decl.Agent)`.
  - **c3:** `packdecl.Manifest.InstructionsContributions()` (`internal/packdecl/instructions.go`) fills `Instructions.Agent` from `m.Agent` when omitted, and strict validation refuses an explicit `instructions.agent` that disagrees with `m.Agent` (`SC-D3`), while leaving `config-overlay` and `config-list` `surface` addresses untouched.
  - **c4:** `go test -timeout 120s -short ./internal/packdecl ./internal/agentcfg/... ./internal/packload ./internal/entrypoint` passes.

Implement across `internal/agentcfg/manifest/load.go`, `internal/packload/packload.go`,
`internal/packdecl/instructions.go`, `internal/packdecl/contributes.go`, and their unit tests.

### Task 4: Migrate shipped agent packs, `yolo pack migrate`, skew tests, and docs (Slice 4)

- **After:** 2, 3
- **Waits on questions:** none
- **Criteria:**
  - **c1:** All eight shipped agent packs (`packs/{agy,claude,codex,copilot,muse-code,omp,opencode,pi}/pack.toml`) declare top-level `agent = "<bin>"`, move `briefing`/`skills`/`files` destinations to `[[exposes]]`, migrate addressed `agents` lines in `packs/claude` and `packs/pi` to `to`, and delete all 59 redundant per-entry `agent =` lines.
  - **c2:** `yolo pack migrate` (`internal/packmigrate/`) rewrites legacy user packs (`{agent, into}` / `agents`) to pack-scope `agent`, `[[exposes]]`, and `to` (`SC-D4`), with round-trip parity tests.
  - **c3:** `packs/releasedecode_test.go` records the eight shipped packs' last-release decode breaks under `guardNoRestageOnAttach` (`SC-D4`); `TestShippedAgentPacksKeepIntoForSkew` in `internal/packload/agentsurfaces_test.go` is retired and `TestAgentSurfaceDestinationsAreDistinct` reads `Exposes`.
  - **c4:** `docs/reference/pack-system.md`, `internal/jailcontent/builtinskills/configuring-the-jail/SKILL.md`, and `docs/design/slots-and-contributions.md` (ledger `Built` column and `stage: BUILT` with `MEASURED:`/`UNMEASURED:`) are updated; `scripts/completion-readers.json` is regenerated if any test reads new external paths.
  - **c5:** `go test -timeout 180s -short ./packs/... ./internal/packmigrate ./internal/packload ./internal/cli/...` passes, and `just check-ci` is green on the final tree.

Implement across the Task 4 rows of [Map](#map).
