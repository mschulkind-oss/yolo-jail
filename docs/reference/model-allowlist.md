---
title: "Model allowlist — enforcing the narrowed model list on the provider credential"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/awsauth/allowlist.go
  - internal/awsauth/modellist.go
  - internal/awsauth/broker.go
  - internal/awsauthdaemon/allowlist.go
  - internal/awsauthdaemon/main.go
  - internal/providerallowlist/
  - internal/config/providerschema.go
  - internal/config/schema.go
  - internal/config/validateproviders.go
  - internal/packload/providers.go
  - internal/cli/run/launchinput.go
  - internal/cli/run/launchinputallowlist.go
  - internal/cli/run/prepare.go
  - internal/cli/check/modelallowlist.go
  - packs/aws-auth/loopholes/aws-auth/loophole.toml
tags: [models, allowlist, bedrock, aws-auth, sts, session-policy, providers, wire-bridge, enforcement]
summary: "How a provider's narrowed model list becomes a credential-level allowlist for Bedrock through the aws-auth service's STS session policy, how the core provider-model-allowlist producer computes the per-launch set across selected packs without naming any cloud brand, and what other providers can and cannot enforce."
---

# Model allowlist — enforcing the narrowed model list on the provider credential

**Status:** Verified 2026-12-03 against `d6e0b8df6` (Go implementation and unit tests for
`MA-D1`–`MA-D15`). AWS evaluation behavior is **SOURCED** from AWS's Bedrock and STS
documentation (2026-11-06) and **unmeasured** against a live AWS account: see
[Unmeasured against live AWS](#unmeasured-against-live-aws). Designer decisions
[MA-D13](#MA-D13) to [MA-D15](#MA-D15) (settling [OQ-MA1](#OQ-MA1) to [OQ-MA3](#OQ-MA3)) are
reversible by the owner.

The list a picker shows under a narrowed model list is also the set of models the jail's Bedrock
credential may call. One composed list drives three readers: agent menus render it, the wire
bridge refuses against it, and the `aws-auth` host service appends a deny statement to the STS
session policy it already passes to `AssumeRole` at every mint. AWS evaluates that policy on every
request signed with the credential, however the agent learned the model ID and whichever client
sent it.

**Credential enforcement** *(coined here)* — the provider refuses the request because the
credential that signed it does not permit that model; it holds for every request signed with the
credential, from any process, by any client. **Path enforcement** *(coined here)* — something yolo
runs in the request's path refuses it; it holds only for requests that take that path (the wire
bridge's allowlist). **Menu** — what an agent offers; it steers and refuses nothing. **Enforced
set** *(coined here)* — the set of wire IDs a provider's composed model list holds when an `only`
or `models_only = true` narrowed it and the active profile's `enforce_models` is on.

**Reads with:** [`agent-credentials.md`](agent-credentials.md#sso-backed-bedrock-credentials-aws-auth)
(the `aws-auth` service this extends), [`wire-bridge.md`](wire-bridge.md#the-model-allowlist) (the
bridge's allowlist), [`providers.md`](providers.md) (provider composition and `wire_id`),
[`model-lists-and-pickers.md`](../design/model-lists-and-pickers.md) (where model lists come from
and how each picker renders them), [`config-safety.md`](config-safety.md) (config-change
confirmation across launches).

| Part | Lives in |
| :--- | :--- |
| STS session-policy composer (`ComposeModelAllowlistPolicy`), size cap, SIDs | `internal/awsauth/allowlist.go` |
| Region model-list metadata (`Kind`, `BackingModels`, `JoinModels`) | `internal/awsauth/modellist.go` |
| Shared credential cache keyed by profile and narrowing digest (`CacheKey`) | `internal/awsauth/broker.go` |
| Mint-time policy resolver, cache-first list lookup, launch-lifetime pinning | `internal/awsauthdaemon/allowlist.go`, `internal/awsauthdaemon/main.go` |
| Cloud-agnostic per-launch set computation (`provider-model-allowlist`) | `internal/providerallowlist/allowlist.go` |
| User-scope `providers.<name>.models_only` schema, validation, and composition | `internal/config/providerschema.go`, `internal/config/schema.go`, `internal/config/validateproviders.go`, `internal/packload/providers.go` |
| Per-launch `{launch_input}` producer, launch disclosures, and briefing line | `internal/cli/run/launchinput.go`, `internal/cli/run/launchinputallowlist.go`, `internal/cli/run/prepare.go` |
| `yolo check` credential allowlist report and policy-size check | `internal/cli/check/modelallowlist.go` |
| `aws-auth` loophole declaration (`launch_input = "provider-model-allowlist"`) | `packs/aws-auth/loopholes/aws-auth/loophole.toml` |

---

## Principles

- **P1. Narrow only.** Nothing here widens what a credential may do. The statement added is a
  deny; the user's own session policy, role, and profile are copied untouched.
- **P2. One list.** The set a credential admits is the exact set the menus show under an `only`
  or `models_only = true`. A model is never allowed without being offered, or offered without
  being allowed.
- **P3. Fail closed, and say so.** When the set cannot be turned into a policy (too large, or no
  region model list available), the mint refuses with the reason and the fix; it never falls back
  to an unrestricted credential.

## Enforcement layers

| Point | Kind | What it guarantees | Status |
| :--- | :--- | :--- | :--- |
| claude's `availableModels`, opencode's `whitelist`, pi's refusing wrapper | agent-side refusal | that agent, used as configured, refuses an off-list ID; four measured gaps on claude's side ([`model-lists-and-pickers.md` §14.2](../design/model-lists-and-pickers.md#142-what-each-row-rests-on)) | Built under an `only` ([MM-D5](../design/model-lists-and-pickers.md#MM-D5)) |
| pi's `enabledModels` | menu | nothing: Tab and `--model` reach every credentialed model ([pi's shortlist](providers.md#pi-enabledmodels-is-a-shortlist)) | Built |
| The wire bridge's allowlist | path enforcement | every request on the bridged path, refused with a `400` naming the list ([WG-I43](../design/wire-bridge-gateway.md#WG-I43)) | Built ([`wire-bridge.md`](wire-bridge.md#the-model-allowlist)) |
| The `aws-auth` session policy | credential enforcement | every request signed with the jail's Bedrock credential, from any process or client | Built (`MA-D1`–`MA-D15`; live AWS account check unmeasured) |

Because the wire bridge runs inside the jail and the adapter's caller token is a same-user file
read away ([`agent-credentials.md`](agent-credentials.md#what-crosses-into-the-jail)), an agent
with its own client can always bypass the bridge and call Bedrock directly. Only the session
policy closes that path.

---

## The enforced set

### Which list is enforced

A provider's **enforced set** is the set of wire IDs its composed model list holds when both of
these hold ([MA-D2](#MA-D2)):

1. the composed list carries the `models_only` mark (`packload.ModelsOnlyKey`,
   [`modellists.go`](../../internal/packload/modellists.go)) — set either by a selected pack's
   `only` contribution or by user-scope `providers.<name>.models_only = true` ([MA-D13](#MA-D13)),
   and
2. the active profile's `enforce_models` is on (its default; [MM-D5](../design/model-lists-and-pickers.md#MM-D5)).

A list with no `only` and without `models_only = true` refuses nothing
([OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3)).

`providers.<name>.models_only` is a user-scope boolean (default `false`; refused at workspace
scope, matching `providers.<name>.models`). Setting it to `false` or leaving it absent never
clears a pack's `only` mark (P1; turning enforcement off for a variant uses
`providers.<provider>.variants.<variant>.enforce_models = false`). Because selected packs' `add`
contributions compose into the same `models` table, any pack that adds models to `<name>` widens
the allowed set too, and the launch disclosure names every contributing pack alongside
`providers.<name>.models`. If `models_only = true` is set on a provider whose composed model list
is empty, the enforced set is empty ([MA-D7](#MA-D7)).

### One credential per launch

`aws-auth` serves one credential per launch: one daemon per jail, one pointer, one caller token
for every agent reaching a Bedrock provider. Per-agent credentials inside the same jail would not
isolate anything, because any jail process can read any agent's env file. The credential's set is
therefore computed over the whole launch ([MA-D3](#MA-D3)):

- **Union.** The credential's set is the deduplicated, sorted union of the enforced sets of every
  served provider reached by a selected agent's active profile set.
- **Lift.** If any such reach is not enforced (no `only`/`models_only`, or `enforce_models` off),
  the credential carries no model statement, because restricting it would refuse an agent the user
  left unrestricted. When `enforce_models` lifted it, the launch and `yolo check` name the agent
  and profile that lifted it.
- **Unlisted background models.** An agent whose pack declares `unlisted_background_models = true`
  (`codex` and `copilot`; [WG-I41](../design/wire-bridge-gateway.md#WG-I41)) does **not** lift the
  credential's enforced set ([MA-D15](#MA-D15)). The wire bridge's background exemption remains as
  built, AWS refuses off-list background requests with `AccessDeniedException`, and the launch
  disclosure plus `yolo check` warn naming the agent and both remedies (add the background model(s)
  to the list, or turn `enforce_models` off on that agent's variant / run it in its own jail).

### Degenerate sets

| Case | Credential | Launch and `yolo check` |
| :--- | :--- | :--- |
| No Bedrock provider reached | no pointer, as usual | nothing printed |
| Reached, nothing enforced | no model statement; normal credential | silent if unnarrowed; names the lifting agent/profile if `enforce_models` is off |
| Enforced, one or more IDs | session-policy deny statement ([From wire IDs to IAM ARNs](#from-wire-ids-to-iam-arns)) | disclosure line naming count, preview/IDs, and source(s) |
| Enforced, empty set (`only` intersection or `models_only = true` left nothing) | `Deny` on `bedrock:*` with `Resource: "*"` (denies every model, P3, [MA-D7](#MA-D7)) | warning that every model call will be refused, naming the verb that widens the list |
| Enforced, `allow.aws-auth.unnarrowed = true` | no model statement (`NarrowNone`, no `AssumeRole`, [MA-D14](#MA-D14)) | unsuppressible warning on every launch and in `yolo check` that AWS does not enforce the list, naming `allow.aws-auth.role_arn`; menus and bridge still refuse |

### Mid-session list changes

The set is computed when the launch composes its provider table and frozen into the daemon's
per-launch input. Once the daemon resolves the session policy for a launch, it pins that resolved
`awsauth.Config` in memory for the daemon's lifetime, so every re-mint keeps the set the jail
launched with ([MA-D12](#MA-D12)). A failed model-list fetch is not cached, so a host-side
`aws sso login` unblocks the next mint without restarting the jail. A config edit takes effect on
the next launch (after the host's config-change confirmation, [`config-safety.md`](config-safety.md)).

---

## From wire IDs to IAM ARNs

### Exact wire-ID matching

The enforced set holds **wire IDs** (with Claude's `[1m]` client suffix stripped, matching the
wire bridge). Aliases (`default`, `fast`, `sol`) resolve to their wire ID (`wire_id` when
present, [`providers.md`](providers.md#wire-id)) and never appear in a policy.

IDs match **exactly, never by prefix or version**. Listing `us.openai.gpt-6.1-sol` admits nothing
of `us.openai.gpt-6-sol` or `global.openai.gpt-6.1-sol`.

### What AWS authorizes per call type

SOURCED from AWS's Bedrock User Guide (2026-11-06):

- **On-demand foundation model**: `arn:aws:bedrock:*::foundation-model/<id>`.
- **Geographic inference profile** (`us.…`, `eu.…`, `apac.…`): the profile ARN, the foundation
  model in the source region, and the foundation model in every destination region the profile
  lists.
- **Global inference profile** (`global.…`): the profile ARN, the foundation model in the source
  region, and the region-less `arn:aws:bedrock:::foundation-model/<id>`.
- **`bedrock-runtime` OpenAI-compatible and Messages routes**: `bedrock:InvokeModel` and
  `…WithResponseStream`, plus `arn:aws:bedrock:*:*:project/default`
  ([`bedrock-plumbing.md` §6.6](../design/bedrock-plumbing.md#66-iam-per-use)).
- **`bedrock-mantle`**: authorizes under `bedrock-mantle:*` actions whose resource ARNs AWS does
  not document.

### The composed session policy

For each ID in a non-empty enforced set, `ComposeModelAllowlistPolicy` resolves ARNs against the
region's `ModelList` (built from `ListInferenceProfiles` and `ListFoundationModels` by
`JoinModels`, which records `Kind` and `BackingModels`; [MA-D5](#MA-D5)):

| What the ID is | ARNs admitted in `NotResource` |
| :--- | :--- |
| System-defined inference profile in the region list | `arn:aws:bedrock:*:*:inference-profile/<id>`, `arn:aws:bedrock:*::foundation-model/<backing>` for each backing model AWS reports, and for `global.` profiles also `arn:aws:bedrock:::foundation-model/<backing>` |
| Foundation model in the region list | `arn:aws:bedrock:*::foundation-model/<id>` |
| Application inference profile ARN (`arn:…:application-inference-profile/…`) | admitted literally without backing-model resolution; `yolo check` and the daemon log note this |
| Not in the region list | both `arn:aws:bedrock:*:*:inference-profile/<id>` and `arn:aws:bedrock:*::foundation-model/<id>` (plus `arn:aws:bedrock:::foundation-model/<id>` if prefixed `global.`), and the daemon logs a warning |

Backing models come strictly from AWS's `ListInferenceProfiles` response, never by stripping a
`us.` prefix ([OQ-BR9](../design/bedrock-plumbing.md#decision-ledger)). The region wildcard keeps
working if AWS adds a destination region to a profile, while geography stays enforced because a
call through `global.<model>` is still authorized against `inference-profile/global.<model>`,
which is not in `NotResource`. Two profiles sharing a backing foundation model emit that
foundation-model ARN once.

The composer always appends `arn:aws:bedrock:*:*:project/default` to `NotResource` and emits two
deny statements ([MA-D6](#MA-D6)):

```json
{
  "Sid": "YoloModelAllowlist",
  "Effect": "Deny",
  "Action": "bedrock:*",
  "NotResource": [
    "arn:aws:bedrock:*:*:inference-profile/us.openai.gpt-6.1-sol",
    "arn:aws:bedrock:*::foundation-model/openai.gpt-6.1-sol",
    "arn:aws:bedrock:*:*:project/default"
  ]
}
```

plus `{"Sid":"YoloDenyBedrockMantle","Effect":"Deny","Action":"bedrock-mantle:*","Resource":"*"}`.
With no user session policy, the composer prepends `{"Effect":"Allow","Action":"*","Resource":"*"}`
so the assumed role's own policy stays the ceiling and the two deny statements are the only
narrowing ([MA-D1](#MA-D1)). With a user session policy, the user's `Statement` (whether JSON
object or array) is preserved verbatim and the two deny statements are appended.

### The 2,048-character STS limit

STS refuses an inline `--policy` exceeding `MaxSessionPolicyBytes` = **2,048 characters**
([`AssumeRole`](https://docs.aws.amazon.com/STS/latest/APIReference/API_AssumeRole.html)). With no
user session policy, the minified policy costs roughly 285 characters for an empty set and fits
about a dozen geographic-profile entries or nine global entries (fewer beside a user session
policy).

Over 2,048 characters, `ComposeModelAllowlistPolicy` refuses with a `MintError` naming the model
count, the byte length, the 2,048-character limit, and both fixes: shorten the model list, or put
the restriction in the IAM role's own policy and turn `enforce_models` off on the variant
([MA-D8](#MA-D8)). Entries are never dropped or collapsed into wildcards (P1, P3).

---

## The mint and launch wiring

```mermaid
flowchart LR
  cfg["packs' only + user config"] --> compose["launch composes providers"]
  compose --> pickers["agent menus"]
  compose --> bridge["wire bridge allowlist"]
  compose --> input["per-launch input file"]
  input --> daemon["aws-auth daemon"]
  daemon -->|"AssumeRole --policy"| sts["AWS STS"]
  sts --> cred["jail credential"]
  cred -->|"every signed call"| bedrock["Bedrock refuses off-list"]
```

### Permission modes

The policy rides the `AssumeRole` `aws-auth` already makes
([`agent-credentials.md`](agent-credentials.md#permission-modes)):

| Mode | Without enforced set | With enforced set |
| :--- | :--- | :--- |
| `role_arn` + `session_policy` | `AssumeRole` with user's policy | user's statements preserved, model deny statements appended |
| `role_arn` alone | `AssumeRole`, no policy | `AssumeRole` with allow-all + model deny statements |
| `unnarrowed = true` | profile's own credentials, no `AssumeRole` | no policy attached (`NarrowNone`); launch proceeds with an unsuppressible warning naming `allow.aws-auth.role_arn` ([MA-D14](#MA-D14)) |

User-scope narrowing rules ([OQ-SSO4](agent-credentials.md#sso-decision-ledger)) remain intact:
the enforced set can come from any config layer or pack, but it only ever appends a `Deny`
statement, so workspace config can only narrow the credential and never widen it (P1).

### Per-launch input (`{launch_input}`)

Core computes the per-launch allowlist snapshot through the closed `launch_input` producer
`provider-model-allowlist` (`internal/cli/run/launchinputallowlist.go`,
`internal/providerallowlist/allowlist.go`) without naming AWS or any cloud brand ([MA-D4](#MA-D4)).
A loophole opts in by declaring `launch_input = "provider-model-allowlist"` on its `[host_daemon]`
and passing `--launch-input {launch_input}` in its `cmd` (as
`packs/aws-auth/loopholes/aws-auth/loophole.toml` does). Core discovers which providers a service
serves strictly from selected packs' `env` contributions carrying `served_by = "<service>"`.

The private JSON payload (`version = "yolo.provider-model-allowlist/1"`) carries `service`,
`reached`, `enforced`, `models`, `region`, `providers`, `sources`, `lifted_by`, and
`unlisted_background_agents`. The jail's HTTP request to the adapter still carries nothing that
can alter what is minted.

### Mint resolution and cache keying

When `allowlist.Enforced` is true and `unnarrowed` is false, `aws-auth` wires `allowlistResolver`
into `broker.ResolveConfig` and `broker.CachedConfig`:

1. For a non-empty set, resolve the region from `allowlist.Region` or the profile's `~/.aws/config`
   entry. If no region is configured, refuse with `MissingRegion` naming both fixes.
2. Read the cached region model list (`ModelCachePath(statePath)`). Any age is accepted if it
   carries `Kind` metadata (`HasKindMetadata()`). If absent or lacking metadata, fetch once via
   `ModelLister.Fetch` and store it.
3. If no list can be obtained, refuse the mint with the fetch's own failure and fix (such as
   `aws sso login --profile <p>` or the missing list permission; [MA-D10](#MA-D10)).
4. Compose and size-check the policy (`ComposeModelAllowlistPolicy`), then attach it to
   `AssumeRole --policy` under the unchanged session name `yolo-jail` ([MA-D11](#MA-D11)).
5. Key the shared credential cache (`credentials.json`) by profile **and** narrowing digest
   (`awsauth.CacheKey`, [MA-D9](#MA-D9)), so concurrent jails sharing a profile with different
   allowlists keep separate cached credentials instead of thrashing.

A nested jail borrows its parent's credential pointer and therefore inherits the parent's enforced
set ([SSO-D3](agent-credentials.md#sso-decision-ledger)). At `yolo host`, the same daemon serves,
though a `[default]` profile with static credentials in the user's `~/.aws` outranks the pointer
as usual.

---

## Configuration, disclosures, and `yolo check`

User-scope configuration verbs:

```console
$ yolo config set providers.bedrock.models_only true
$ yolo config set allow.aws-auth.role_arn arn:aws:iam::123456789012:role/BedrockInvoke
```

A pack whose `models` contribution declares `only` sets the same `models_only` mark. To disable
enforcement for a single variant:

```console
$ yolo config set providers.bedrock.variants.<variant>.enforce_models false
```

### What the agent sees

- **Direct client call** (`pi` on Bedrock, `claude` in Bedrock mode, `codex`): AWS's own
  `AccessDeniedException` naming the action and model ARN (exact Bedrock wording unmeasured; see
  [Unmeasured against live AWS](#unmeasured-against-live-aws)).
- **Wire-bridge call**: the bridge's `400` `ValidationException` naming the model, list, and
  switch before dialing upstream ([WG-I43](../design/wire-bridge-gateway.md#WG-I43)).
- **In-jail briefing**: when an enforced allowlist is active and `unnarrowed` is false,
  `internal/cli/run/prepare.go` appends a sentence to the loophole's briefing description stating
  that an access-denied answer naming a session policy means the model is outside the jail's
  allowed set and pointing to `yolo check` on the host. (Listing the exact IDs inline awaits
  [`computed-briefings.md`](../design/computed-briefings.md).) Under `unnarrowed`, that sentence
  is omitted.

### What the user sees

| Condition | Launch disclosure (`stderr`) and `yolo check` | Next step named |
| :--- | :--- | :--- |
| Enforced, non-empty set | `aws-auth: the credential admits N model(s) (…), from <sources>`; `yolo check` also reports `[policy X/2048 bytes]` | `yolo config set` or `yolo pack` |
| Lifted by `enforce_models = false` | `aws-auth: the credential admits every model — <agent>'s profile <profile> has enforce_models off` | turn `enforce_models` on or pick a narrowed profile |
| Enforced under `unnarrowed = true` ([MA-D14](#MA-D14)) | unsuppressible warning that menus and the bridge enforce the list, but the provider does not because `unnarrowed` skips `AssumeRole` | `yolo config set allow.aws-auth.role_arn <arn> --user` and unset `allow.aws-auth.unnarrowed` |
| Selected agent declares `unlisted_background_models` ([MA-D15](#MA-D15)) | note/warning that off-list background requests will be refused by the credential | add the background model(s) to the list, or turn `enforce_models` off on that variant / run it in its own jail |
| Empty enforced set ([MA-D7](#MA-D7)) | warning that every model call will be refused | `yolo config set providers.<p>.models.<alias> <id>` or remove the narrowing `only` |
| Policy over 2,048 characters or list fetch failure | mint refusal in `yolo check` and in the agent's AWS error | shorten the list / move to role policy, or `aws sso login` |

Direct client refusals happen between the jail and AWS; the host never sees them. They are
recorded in AWS CloudTrail under the `yolo-jail` role session name.

---

## Other providers and boundaries

| Provider | Credential reaches the jail as | Strongest enforcement point | Guarantee |
| :--- | :--- | :--- | :--- |
| Bedrock (`aws-auth`) | short-lived STS credential minted on the host | credential enforcement (this system) | every signed call, from any process |
| `openai-codex` (`codex-auth`) | subscription access token | agent-side refusal; path enforcement when bridged | no credential enforcement (no model scope on token) |
| Claude subscription (`claude-auth`) | OAuth access token refreshed via broker | `availableModels`; path enforcement when bridged | no credential enforcement |
| API-key gateways (OpenRouter, z.ai, Kilo) | API key in agent env | path enforcement on a bridged profile | bridged path only (key is readable in jail); provider-side key scoping is unsurveyed |

**General rule:** credential enforcement requires a host-minted credential with a provider-checked
scope.

**Explicit boundaries (non-goals):**

- **Application inference profiles** are admitted literally by ARN without resolving backing
  foundation models; `yolo check` and the daemon log note this.
- **`bedrock-mantle:*`** is denied whole whenever an enforced set is active.
- **No prefix, family, or version matching** — IDs are exact.
- **No second allowlist** — `providers.<name>.models_only` and pack `only` are the sole triggers.
- **No budgets, rate limits, or spend caps.**

---

## Unmeasured against live AWS

No automated test calls AWS. The following live measurements remain for a maintainer with a real
Bedrock account (via the AWS CLI with a jail's minted credential, no agent required):

1. **Allow and refuse end to end:** a credential minted under a narrowed list converses with an
   admitted geographic profile (such as `us.openai.gpt-6.1-sol`) and is refused an off-list model,
   a `global.` profile of an admitted model, and an off-list ID on `bedrock-runtime`'s Responses
   route. Record the exact `AccessDeniedException` text here (specifically whether it names
   `"explicit deny in a session policy"`).
2. **Wildcard region against the region-less global ARN:** confirm whether
   `arn:aws:bedrock:*::foundation-model/<id>` matches AWS's region-less global foundation-model
   ARN (`arn:aws:bedrock:::foundation-model/<id>`). If it does, `ComposeModelAllowlistPolicy` can
   drop the explicit region-less ARN to save policy bytes ([MA-D5](#MA-D5)).

Tracked in [the roadmap's cloud-account verification queue](../plans/roadmap.md#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account).

---

## Evidence checked

- **2026-12-03, verified at `d6e0b8df6`.** Inspected `internal/awsauth/allowlist.go`,
  `internal/awsauth/broker.go`, `internal/awsauthdaemon/allowlist.go`,
  `internal/awsauthdaemon/main.go`, `internal/providerallowlist/allowlist.go`,
  `internal/cli/run/launchinputallowlist.go`, `internal/cli/run/prepare.go`,
  `internal/cli/check/modelallowlist.go`, and `packs/aws-auth/loopholes/aws-auth/loophole.toml`.
- Unit test coverage in the tree:
  - `TestComposeModelAllowlistPolicyEvaluator` and `TestJoinModelsPopulatesKindAndBackingModels`
    (`internal/awsauth/allowlist_test.go`) — policy composition, IAM `NotResource` evaluator over
    on-demand, geographic, global, shared-backing, unlisted, application-profile, empty-set, user
    statement object/array, and 2,048-byte boundary cases.
  - `internal/awsauth/broker_test.go` — `CacheKey` isolation for one profile with distinct session
    policies.
  - `TestPrepareAndMintWithModelAllowlist` (`internal/awsauthdaemon/allowlist_test.go`) — daemon
    `--launch-input` wiring, cache-first model list, fetch failure refusal, launch-lifetime
    pinning, and `unnarrowed` passthrough.
  - `TestComputeUnionLiftEmptyAndBackgroundAgents` (`internal/providerallowlist/allowlist_test.go`)
    — union, lift, empty set, source attribution, and `unlisted_background_models`.
  - `TestProviderModelAllowlistProducerThroughComposePackChannel`
    (`internal/cli/run/launchinputallowlist_test.go`) — production call-site launch producer and
    disclosures.
  - `TestProviderModelAllowlistReport` (`internal/cli/check/modelallowlist_test.go`) — `yolo check`
    reporting and policy-size output.

---

## Why it's this way

Decisions `MA-D1`–`MA-D12` are implementation decisions taken inside the owner's 2026-11-06 ask
(*"mechanically just prevent it even possibly using that model no matter how it discovers it"*).
`MA-D13`–`MA-D15` are designer decisions settling [`OQ-MA1`](#OQ-MA1)–[`OQ-MA3`](#OQ-MA3) (reversible by the owner).

**Rejected alternatives:** bridge-only enforcement (bypassed by direct client calls); a host-side
HTTP proxy holding AWS credentials (rejected by [`agent-credentials.md`](agent-credentials.md#sso-options));
`bedrock:InferenceProfileArn` condition keys (larger per-ID cost and cannot distinguish on-demand
IDs without parsing; kept as fallback if list resolution ever proves brittle); wildcard model
families (violates geography/data-residency narrowing); a separate user-managed IAM policy ARN
(violates P2); changing the STS role session name per allowlist (churns CloudTrail principals).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MA-D1"></a>MA-D1 | Credential enforcement for Bedrock is a deny statement appended to the session policy `aws-auth` passes to `AssumeRole`; user statements are copied unchanged, and a role with no user policy gets an allow-all statement beside the deny | 2026-11-06 | [Permission modes](#permission-modes) | `internal/awsauth/allowlist.go`, `internal/awsauthdaemon/allowlist.go` |
| <a id="MA-D2"></a>MA-D2 | The enforced set is the composed list under an `only` (or `models_only = true`) with `enforce_models` on — the same list as menus and the wire bridge ([MM-D5](../design/model-lists-and-pickers.md#MM-D5)) | 2026-11-06 | [Which list is enforced](#which-list-is-enforced) | `internal/providerallowlist/allowlist.go` |
| <a id="MA-D3"></a>MA-D3 | One credential per launch carries the union of the enforced sets its agents reach; any unenforced reach lifts the statement, and the launch names it | 2026-11-06 | [One credential per launch](#one-credential-per-launch) | `internal/providerallowlist/allowlist.go`, `internal/cli/run/launchinputallowlist.go` |
| <a id="MA-D4"></a>MA-D4 | The set reaches the daemon through `{launch_input}` from a core-owned producer keyed on `served_by`, naming no AWS concept | 2026-11-06 | [Per-launch input (`{launch_input}`)](#per-launch-input-launch_input) | `internal/cli/run/launchinput.go`, `internal/cli/run/launchinputallowlist.go`, `packs/aws-auth/loopholes/aws-auth/loophole.toml` |
| <a id="MA-D5"></a>MA-D5 | IDs become ARNs through AWS's `ListInferenceProfiles` response with a wildcard region, never by parsing a geographic prefix; the region-less global ARN is written explicitly until measured | 2026-11-06 | [The composed session policy](#the-composed-session-policy) | `internal/awsauth/modellist.go`, `internal/awsauth/allowlist.go` |
| <a id="MA-D6"></a>MA-D6 | The statement denies `bedrock:*` outside the admitted ARNs and `project/default`, and denies `bedrock-mantle:*` whole | 2026-11-06 | [The composed session policy](#the-composed-session-policy) | `internal/awsauth/allowlist.go` |
| <a id="MA-D7"></a>MA-D7 | An empty enforced set denies every model, with a warning naming the verb that widens it | 2026-11-06 | [Degenerate sets](#degenerate-sets) | `internal/awsauth/allowlist.go`, `internal/cli/run/launchinputallowlist.go`, `internal/cli/check/modelallowlist.go` |
| <a id="MA-D8"></a>MA-D8 | A policy over 2,048 characters refuses the mint, naming the count and both fixes; entries are never dropped or merged | 2026-11-06 | [The 2,048-character STS limit](#the-2048-character-sts-limit) | `internal/awsauth/allowlist.go` |
| <a id="MA-D9"></a>MA-D9 | The shared credential cache is keyed by profile and narrowing digest (`CacheKey`) | 2026-11-06 | [Mint resolution and cache keying](#mint-resolution-and-cache-keying) | `internal/awsauth/broker.go` |
| <a id="MA-D10"></a>MA-D10 | With no region list at any age, the mint refuses with the fetch's own failure and fix | 2026-11-06 | [Mint resolution and cache keying](#mint-resolution-and-cache-keying) | `internal/awsauthdaemon/allowlist.go` |
| <a id="MA-D11"></a>MA-D11 | The STS role session name stays `yolo-jail` | 2026-11-06 | [Mint resolution and cache keying](#mint-resolution-and-cache-keying) | `internal/awsauth/mint.go` |
| <a id="MA-D12"></a>MA-D12 | A running jail keeps the set it launched with; a changed list applies at the next launch | 2026-11-06 | [Mid-session list changes](#mid-session-list-changes) | `internal/awsauthdaemon/allowlist.go`, `internal/cli/run/keeperplan.go` |
| <a id="MA-D13"></a><a id="OQ-MA1"></a>**MA-D13 ([OQ-MA1](#OQ-MA1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — `providers.<name>.models_only = true` makes the composed menu the allowed set.** User-scope boolean (default `false`, refused at workspace scope, matching `providers.<name>.models`). Sets the same composed `models_only` mark (`packload.ModelsOnlyKey`) as a pack's `only` contribution, so menus, the wire bridge, and the Bedrock credential enforce one list (P2). `models_only = false` (or absent) never clears a pack's `only` (P1); an empty composed list triggers [MA-D7](#MA-D7); any pack whose `add` widens the list is named in the launch disclosure. Rejected alternative: **A** (`providers.<name>.only` list) — maintains two separate lists that drift | 2026-12-02 | [Which list is enforced](#which-list-is-enforced), [Configuration, disclosures, and `yolo check`](#configuration-disclosures-and-yolo-check) | `internal/config/providerschema.go`, `internal/config/schema.go`, `internal/config/validateproviders.go`, `internal/packload/providers.go` |
| <a id="MA-D14"></a><a id="OQ-MA2"></a>**MA-D14 ([OQ-MA2](#OQ-MA2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — launch proceeds under `unnarrowed`, with an unsuppressible warning every time.** When an enforced set is active and `allow.aws-auth.unnarrowed = true`, the daemon serves the profile's own credentials (`NarrowNone`, no `AssumeRole`), menus and the wire bridge still enforce the set, the session-policy briefing line is omitted, and every launch plus `yolo check` warns that AWS does not enforce the list and names `allow.aws-auth.role_arn` as the fix. Rejected alternative: **A** (refuse the launch) — breaks existing `unnarrowed` setups whenever a pack ships an `only` for menus | 2026-12-02 | [Degenerate sets](#degenerate-sets), [Permission modes](#permission-modes), [What the user sees](#what-the-user-sees) | `internal/awsauthdaemon/allowlist.go`, `internal/cli/run/launchinputallowlist.go`, `internal/cli/run/prepare.go`, `internal/cli/check/modelallowlist.go` |
| <a id="MA-D15"></a><a id="OQ-MA3"></a>**MA-D15 ([OQ-MA3](#OQ-MA3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — enforce anyway when an agent declares `unlisted_background_models`.** `codex` and `copilot`'s `unlisted_background_models = true` does not lift the Bedrock credential's session-policy allowlist; the wire bridge's exemption ([WG-I41](../design/wire-bridge-gateway.md#WG-I41)) stays as built, AWS refuses off-list background calls with `AccessDeniedException`, and the launch disclosure plus `yolo check` warn naming the agent and both remedies (add the background model(s) to the list, or turn `enforce_models` off on that agent's variant / run it in its own jail). Rejected alternative: **A** (lift the credential restriction for the whole launch) — silently disables credential enforcement for every co-launched agent (including `pi` subagents) whenever `codex` or `copilot` is present | 2026-12-02 | [One credential per launch](#one-credential-per-launch), [What the user sees](#what-the-user-sees) | `internal/providerallowlist/allowlist.go`, `internal/cli/run/launchinputallowlist.go`, `internal/cli/check/modelallowlist.go` |
