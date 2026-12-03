---
title: "Model allowlist: implementation plan"
date: 2026-11-06
status: built
stage: BUILT
next: "Run the live Bedrock measurements (§9 of model-allowlist.md) against a real AWS account"
depends-on: [model-allowlist.md]
tags: [models, allowlist, bedrock, aws-auth, plan]
summary: "Implementation record for MA-D1..MA-D15 of model-allowlist.md."
---

# Model allowlist: implementation plan

**Status:** Built (MA-D1–MA-D15 implemented in Go and unit-tested). The live AWS account
measurements ([§9](model-allowlist.md#9-how-it-is-tested-and-what-done-looks-like)) remain for the
maintainer against a real Bedrock account.

The design is [`model-allowlist.md`](model-allowlist.md), and it wins on behavior wherever the two
disagree.

## Built implementation

- **Policy composer & model-list metadata** (`internal/awsauth/allowlist.go`,
  `internal/awsauth/modellist.go`, `internal/awsauth/awsconfig.go`): `ComposeModelAllowlistPolicy`
  emits the minified STS session policy (`YoloModelAllowlist`, `YoloDenyBedrockMantle`,
  `project/default`, global region-less foundation-model ARN, empty-set deny-all, user policy
  preservation, and 2,048-byte refusal). `JoinModels` records `Kind` and `BackingModels`.
- **Cache keying & broker mint hook** (`internal/awsauth/broker.go`): shared credential cache keyed
  by `profile#digest` (`CacheKey`); `ResolveConfig`/`CachedConfig` hooks resolve the policy before
  cache lookup or `sts assume-role`.
- **Core provider allowlist computation** (`internal/providerallowlist/allowlist.go`): cloud-agnostic
  union over `served_by` targets, lift detection (`enforce_models_off`), empty-set preservation,
  source attribution, and `UnlistedBackgroundAgents` without lifting (MA-D15).
- **User-scope `providers.<name>.models_only`** (`internal/config/providerschema.go`,
  `internal/config/schema.go`, `internal/config/validateproviders.go`, `internal/packload/providers.go`):
  user-scope boolean setting `packload.ModelsOnlyKey` without clearing a pack's `only` (MA-D13).
- **`aws-auth` daemon wiring** (`internal/awsauthdaemon/allowlist.go`, `internal/awsauthdaemon/main.go`,
  `packs/aws-auth/loopholes/aws-auth/loophole.toml`): `--launch-input {launch_input}`, cache-first
  model-list lookup of any age with one-shot fetch and refusal on failure (MA-D10), daemon-lifetime
  pinning (MA-D12), and `unnarrowed` passthrough (MA-D14).
- **Launch producer, disclosures, briefing, and `yolo check`** (`internal/cli/run/launchinput.go`,
  `internal/cli/run/launchinputallowlist.go`, `internal/cli/run/profilechannel.go`,
  `internal/cli/run/keeperplan.go`, `internal/cli/run/keeperspawn.go`, `internal/cli/run/keeper.go`,
  `internal/cli/run/prepare.go`, `internal/cli/check/modelallowlist.go`, `internal/cli/check/packs.go`).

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
  ([MA-D12](model-allowlist.md#MA-D12)); check whether [`../reference/live-config-apply.md`](../reference/live-config-apply.md)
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
