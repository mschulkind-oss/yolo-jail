---
title: "Model allowlist: implementation plan (seed)"
date: 2026-11-06
status: draft
stage: SKETCH
next: "Complete this implementation plan against the current tree (design accepted 2026-12-02; OQ-MA1..OQ-MA3 settled as designer decisions MA-D13..MA-D15)"
depends-on: [model-allowlist.md#OQ-MA1, model-allowlist.md#OQ-MA2, model-allowlist.md#OQ-MA3]
tags: [models, allowlist, bedrock, aws-auth, plan]
summary: "Seed of the implementation plan for the model allowlist: notes the design surfaced, parked here for the planner. Not a hand-off."
---

# Model allowlist: implementation plan (seed)

**Status:** 2026-12-02. Seeded during design; not a hand-off, and still a seed until a planner
completes it against the tree. All three open questions are now settled as designer decisions
([MA-D13](model-allowlist.md#MA-D13)–[MA-D15](model-allowlist.md#MA-D15), reversible by the
owner). Nothing here may be built from while this file is a seed.

The design is [`model-allowlist.md`](model-allowlist.md), and it wins on behavior wherever the two
disagree.

## Checks for the planner

Each is a note from the design work, not a survey of the tree:

- **The size budget.** The design's figures (285 characters for an empty set; about twelve
  geographic or nine global entries) were computed from minified JSON with the statements of
  [§4.3](model-allowlist.md#43-the-statement). Re-derive them in the composer's table tests rather
  than trusting the prose.
- **The wildcard region.** Whether `arn:aws:bedrock:*::foundation-model/<id>` matches the
  region-less global ARN is unmeasured; the composer writes the region-less ARN until the live
  measurement says otherwise ([MA-D5](model-allowlist.md#MA-D5)).
- **`bedrock-mantle` resources.** AWS does not document their ARN form; the design denies the
  whole prefix ([MA-D6](model-allowlist.md#MA-D6)). Check whether that changes before building.
- **The per-launch input producer.** Check how `mcp-auth`'s producer is registered under the
  closed producer set before adding the `served_by`-keyed one
  ([§5.2](model-allowlist.md#52-how-the-set-reaches-the-daemon)).
- **The briefing line's list of ids** waits on the computed-briefing producer of
  [`computed-briefings.md`](computed-briefings.md); check whether it has been built.
- **A changed list mid-session.** The design applies a change at the next launch
  ([MA-D12](model-allowlist.md#MA-D12)); check whether [`live-config-apply.md`](live-config-apply.md)
  has since given launch inputs a reload path.
- **The `ModelList` cache shape.** `BedrockModel` in `internal/awsauth/modellist.go` currently
  stores `ID`, `Vendor`, `Name`, `Legacy`, and `Created`; it does not yet persist whether an
  entry is a foundation model vs. inference profile or its backing foundation model IDs from
  `ListInferenceProfiles` ([MA-D5](model-allowlist.md#MA-D5)). Check cache compatibility when
  adding those fields so stale cached lists either upgrade or re-fetch cleanly.
- **The user `models_only` key and TOML `enforce_models` spelling.** [MA-D13](model-allowlist.md#MA-D13)
  adds user-scope boolean `providers.<name>.models_only` (`internal/config/schema.go` and
  `knownProviderKeys`), lifting into `packload.ModelsOnlyKey` without clearing pack `only` marks.
  Note that TOML spells the per-variant switch `providers.<provider>.variants.<variant>.enforce_models`
  (legacy JSONC `profiles.<name>.enforce_models` migrates).
- **The cache key.** The shared credential cache is keyed by profile alone today; check every
  reader of it when adding the digest ([MA-D9](model-allowlist.md#MA-D9)).

All three open questions ([OQ-MA1](model-allowlist.md#14-decision-ledger)–[OQ-MA3](model-allowlist.md#14-decision-ledger))
are settled as designer decisions ([MA-D13](model-allowlist.md#MA-D13)–[MA-D15](model-allowlist.md#MA-D15),
reversible by the owner): `providers.<name>.models_only = true`, launch-with-warning under
`unnarrowed`, and enforce-anyway when `unlisted_background_models` is declared. Ready for a
planner to complete against the tree.
