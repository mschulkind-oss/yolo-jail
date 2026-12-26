---
status: current
stage: CURRENT
verified: 2026-10-01
verified_commit: d4e435a3
covers:
  - internal/packdecl/builtinproviders.go
  - internal/packdecl/contributes.go
  - internal/packdecl/builtinproviders.go
  - internal/packdecl/envnames.go
  - internal/packdecl/formerly.go
  - internal/packdecl/platform.go
  - internal/packdecl/providerenv.go
  - internal/packdecl/providerkeys.go
  - internal/packdecl/region.go
  - internal/packdecl/platformregion.go
  - internal/packdecl/regionfile.go
  - internal/packload/regionpreflight.go
  - internal/packload/regionfill.go
  - internal/packload/platformswitch.go
  - internal/packload/credentialscope.go
  - internal/packload/profileset.go
  - internal/cli/run/agentenvfiles.go
  - internal/cli/run/providerenvfiles.go
  - internal/cli/captureproviderkeys.go
  - internal/entrypoint/agentenv.go
  - internal/packload/builtinproviders.go
  - internal/packload/providers.go
  - internal/packload/providerinherits.go
  - internal/packload/builtinproviders.go
  - internal/packload/profiles.go
  - internal/packload/deriveenv.go
  - internal/packload/modelroles.go
  - internal/agentcfg/providerkeys.go
  - internal/agentcfg/selection.go
  - internal/agentcfg/staterender.go
  - internal/agentcfg/luahook/derive.go
  - internal/agentcfg/luahook/modelfor.go
  - internal/cli/run/providerlocal.go
  - internal/cli/run/unknownlaunchenv.go
  - internal/entrypoint/packsurfaces.go
  - internal/entrypoint/prism.go
  - internal/config/profiles.go
  - internal/config/providernamespace.go
  - internal/config/profileselection.go
  - internal/config/validateproviders.go
  - internal/packload/via.go
  - internal/packload/profiledisclosure.go
  - internal/packoverlay/packoverlay.go
  - internal/packoverlay/conventional.go
  - internal/cli/run/profilechannel.go
  - internal/cli/run/providerpreflight.go
  - packs/claude/derive.lua
  - packs/codex/derive.lua
  - packs/pi/derive.lua
  - packs/opencode/derive.lua
  - packs/copilot/derive.lua
  - packs/omp/derive.lua
  - packs/omp/pack.toml
  - packs/zai/pack.toml
  - packs/cerebras/pack.toml
  - packs/claude/pack.toml
  - packs/openrouter/pack.toml
  - packs/bedrock/pack.toml
  - packs/kilo/pack.toml
  - packs/llamacpp/pack.toml
  - packs/aws-auth/pack.toml
  - packs/claude-auth/pack.toml
  - packs/codex-auth/pack.toml
  - packs/copilot-auth/pack.toml
  - packs/codex/pack.toml
  - packs/copilot/pack.toml
  - packs/pi/pack.toml
  - packs/opencode/pack.toml
  - packs/opencode/home/.config/opencode/plugins/yolo-openai-auth.js
tags: [providers, profiles, packs, derives, selection, deselection, zai, cerebras, openrouter, kilo]
---

# The provider system — catalog, composition, and selection

**Status:** verified 2026-10-01 against `d4e435a3`, the whole doc as it stood then. Sections
added since, such as the bedrock-key provider (`983fa1073`), were written
with their changes and are not covered by that verification. It is also the as-built home
of the profile-variant design (`profiles-as-pack-variants.md`, retired): its surviving rulings
are [the profile-variant rows](#the-profile-variant-rulings) of the appendix. What has been
watched running, by area:

- **Deselection and the host-layer override.** MEASURED: the clear, its boot-log record and the
  override are pinned through the boot render by unit tests in `internal/entrypoint`, and the
  adopting-boot failure was reproduced through the same render before
  [its fix](#a-clear-holds-on-an-adopting-boot-too). UNMEASURED: no live agent session has been
  watched across a deselect.
- **The host notch's grant and refusals** ([the credential gate](#the-credential-gate)).
  MEASURED: pinned through `hostMain` by unit tests in `internal/cli`. UNMEASURED: no real host
  has run them.
- **The credential gate** ([the credential gate](#the-credential-gate)). Its design
  (`provider-credential-scope.md`) graduated here on 2026-10-01: [the credential-gate
  rulings](#the-credential-gate-rulings) hold [`OQ-BR4`](#oq-br4) and [`OQ-CN1`](#oq-cn1) to
  [`OQ-CN9`](#oq-cn9), and the terms the gate section uses are defined there. MEASURED BY TESTS
  ONLY, save one nested podman boot at `3a48ca94` (pi on zai: only pi's file carried
  `ZAI_API_KEY`, a bare shell did not, and the launch disclosed it); the tests that pin each done
  condition are listed in
  [the done conditions](#the-credential-gate-done-conditions), beside
  [the build ledger](#the-credential-gate-build-ledger).
  UNMEASURED: macos-user, Apple Container and `yolo host` on a real machine, and whether the
  per-agent file reaches every way an agent is started.
- **Provider inheritance** ([a provider may inherit another's settings](#a-provider-may-inherit-anothers-settings)).
  Its design (`provider-inherits.md`, built 2026-11-10) graduated here on 2026-12-03:
  [the provider-inherits rulings](#the-provider-inherits-rulings) hold [`OQ-PI1`](#OQ-PI1)–[`OQ-PI3`](#OQ-PI3)
  and [`PI-D1`](#PI-D1)–[`PI-D9`](#PI-D9). MEASURED BY TESTS ONLY: pinned through
  `ComposeProviders`, `ComposeProviderDeclarations`, `ValidateConfig`, `yolo config set`, and the
  launch env reader by unit tests in `internal/packload`, `internal/packdecl`, `internal/config`,
  `internal/cli`, and `internal/cli/run`.
- **The platform, provider-keyed gates, and provider/profile redesign.** The redesign design
  (`providers-and-profiles-redesign.md`) graduated here on 2026-12-03: its rulings
  ([`OQ-BR2`](#OQ-BR2), [`OQ-BR8`](#OQ-BR8), [`OQ-PP1`](#OQ-PP1)–[`OQ-PP3`](#OQ-PP3)) and
  implementation decisions ([`PP-D1`](#PP-D1)–[`PP-D15`](#PP-D15)) live in
  [the provider-and-profile redesign rulings](#the-provider-and-profile-redesign-rulings) and
  [build ledger](#the-provider-and-profile-redesign-build-ledger). MEASURED BY TESTS ONLY:
  `config.SelectableProfiles` (`TestActiveProviderSelectsProviderVariantAndAlias`),
  `packdecl.PlatformProblem`, `packload.credentialClaims`, `packload.PlatformSwitchConflicts`,
  `agentcfg.DropHostProviderKeys`, `TestNoShippedPackKeysAFactOnAProfileName`,
  `TestABareProfileNamesEveryAgentItDoesNotReachOnOneLine`, and
  `TestAProfileChoiceOverridesTheImportedHostSettingsInAJail`, through the credential gate, the
  shipped derives and each launch arm's call site. UNMEASURED: no live launch was run for the
  redesign, no agent was started, and no request reached AWS or an upstream provider.
- **One Bedrock provider for every agent** ([the shipped Bedrock provider](#the-shipped-bedrock-provider)).
  Its design (`bedrock-plumbing.md`) graduated here on 2026-12-03: [the Bedrock-plumbing
  rulings](#the-bedrock-plumbing-rulings) hold [`DIR-BR1`](#DIR-BR1)–[`DIR-BR3`](#DIR-BR3),
  [`OQ-BR1`](#oq-br1), [`OQ-BR5`](#oq-br5)–[`OQ-BR7`](#oq-br7), [`OQ-BR9`](#oq-br9),
  [`OQ-BR11`](#oq-br11) and [`BR-DIR1`](#BR-DIR1), beside [the Bedrock-plumbing build
  ledger](#the-bedrock-plumbing-build-ledger) (`BR-D1` to `BR-D27`). MEASURED: each binding
  through the boot render and claude's through the assembled launch channel by unit tests;
  claude's Bedrock mode on real credentials ([the note](#two-channels-split-by-payload-type));
  and on 2026-10-01 live `bedrock-runtime` Messages (Claude Opus 5.5) and Responses (GPT-6.1 Sol)
  requests from a jail in `us-east-1` under `aws-auth` SSO directly and through the wire bridge
  (a ConverseStream call for GPT-6.1 Sol answered 500 under a 16-token cap). UNMEASURED: live
  agent turns from codex, opencode, or pi (native and Converse via route), and a Bedrock API key
  or static key pair against AWS.
- **Active sets.** Its design (`active-provider-sets.md`) graduated here on 2026-12-03:
  [the active-set rulings](#the-active-set-rulings) hold [`DIR-AP1`](#DIR-AP1),
  [`OQ-AP1`](#OQ-AP1)–[`OQ-AP3`](#OQ-AP3) and [`AP-P1`](#AP-P1)–[`AP-P3`](#AP-P3), and
  [the active-set build ledger](#the-active-set-build-ledger) holds [`AP-D1`](#AP-D1)–[`AP-D20`](#AP-D20)
  (including [`OQ-AP4`](#OQ-AP4), settled 2026-12-02 as designer decision [`AP-D20`](#AP-D20),
  reversible by the owner). MEASURED: the grammar, every refusal, the gate's delivery,
  `AP-D20`'s set-order overlay precedence in `internal/packoverlay` and `internal/entrypoint`,
  and pi's, opencode's and oh-omp's renders by unit tests, and integration launches in a real
  jail rendering pi's files and environment for `-p pi=zai,openrouter` and `-p pi=zai,bedrock`,
  opencode's file for `-p opencode=zai,openrouter` and `-p opencode=zai,bedrock`, and oh-omp's
  keys and `models.yml` for `-p oh-omp=zai,openrouter`, with `-p oh-omp=zai,bedrock` refused
  (oh-omp's set added 2026-10-01, [AP-D18](#AP-D18)). UNMEASURED: no pi, opencode or oh-omp
  session was run, so none switched providers, and no request reached a provider.
- **opencode on the ChatGPT subscription.** MEASURED: unit tests over the launch's channel
  composition, the boot render, the view writer, the host prelaunch and the shipped plugin under
  node with a fake `yolo`; a real `-p codex` launch of claude, codex, opencode and pi in a nested
  jail, which rendered opencode's file (`TestCodexProfileRendersOneModelListForEveryAgent`) and
  delivered the plugin to opencode's plugin directory; and `yolo host -p codex -- opencode`
  against a stand-in `opencode`. opencode's own behavior was read from the installed 1.18.34
  binary and upstream source, never run. UNMEASURED: no opencode session has sent a request on
  the subscription, and no login was made.
- **The `bedrock-key` provider and the served-pointer rule**
  ([the bedrock-key provider](#the-bedrock-key-provider-and-the-served-pointer-rule)). Its design
  (`bedrock-key-provider.md`) and plan graduated here on 2026-12-03, and both were deleted; its
  rulings live in [the bedrock-key rulings](#the-bedrock-key-rulings) ([`OQ-BK1`](#OQ-BK1)–[`OQ-BK5`](#OQ-BK5),
  [BK-D1](#BK-D1)–[BK-D7](#BK-D7)). MEASURED: on `macos-user` at `5a69dd0b4` (2026-11-10), `bedrock-key` opened
  no `aws-auth` doorway and printed the not-started notice, `bedrock` opened it, and
  `-p claude=bedrock-key,codex=bedrock` refused naming a launch on either alone; on `macos-user`
  at `b1d255ded` (2026-11-13), the synthetic static-pair refusal follow-up passed with redacted
  TOML diffs, `Written.`, and refusal text naming `TOML [env.secrets].set`, scoped `unset` and
  `allow.aws-auth.profile ""`, with no sentinel printed. Unit tests in `internal/packload` and
  `internal/cli/run` (`bedrockkey_test.go`) and the host-notch integration test
  `TestAWSAuthWithholdsItsPointerFromABedrockKeyHostAgent` pin the gate, claims and mixed-launch
  refusal. UNMEASURED: no live AWS request was sent from `bedrock-key`, and attaching into a
  running jail with the other Bedrock provider is not promised.
- **Built-in provider reachability and model display names**
  ([a provider the agent has built in](#a-provider-the-agent-has-built-in)). Its design
  (`provider-reachability-and-model-names.md`) graduated here on 2026-12-03:
  [the built-in provider reachability and model-name rulings](#the-built-in-provider-reachability-and-model-name-rulings)
  hold [`OQ-PR1`](#oq-pr1)–[`OQ-PR5`](#oq-pr5), [`OQ-MN1`](#oq-mn1)–[`OQ-MN4`](#oq-mn4), and
  designer decisions [`PR-D1`](#PR-D1) ([`OQ-PR6`](#oq-pr6)) and [`PR-D2`](#PR-D2)
  ([`OQ-PR7`](#oq-pr7)). MEASURED: unit tests across `internal/packdecl`, `internal/packload`, and
  `internal/entrypoint`. UNMEASURED: live agent picker sessions on a table-absent built-in provider
  or display-name-only override.
- **Gateway provider packs (`openrouter`, `kilo`).** Their design (`gateway-provider-packs.md`,
  deleted) graduated here on 2026-12-03, with [`OQ-GP1`](#oq-gp1)–[`OQ-GP3`](#oq-gp3) and
  designer decision [`GP-D4`](#GP-D4) ([`OQ-GP4`](#oq-gp4), reversible by the owner) in
  [the gateway-provider rulings](#the-gateway-provider-rulings). MEASURED: the two manifests
  (`packs/openrouter/pack.toml`, `packs/kilo/pack.toml`), codex's credential-field binding,
  per-agent projections, and GP-D4's Kilo normalization and context-window behavior
  (`internal/entrypoint/providerderive_test.go`, `internal/cli/run/agentprofileenv_test.go`).
  UNMEASURED: no live OpenRouter or Kilo session has been observed (the one recorded request is a
  read of Kilo's model catalog on 2026-09-20).

A **provider** is a place models are served from — its endpoints and wire protocols (if it has
any), its `platform` and region, its model ids, the environment variable(s) holding its
credential, its starting `model`, and any tunable knobs ("options"). Providers compose into ONE
table on the host at launch, cross into the jail, and reach each agent through that agent's own
pack's derives — in that agent's own vocabulary. A provider is selectable directly by its own
name (or its `name` / `alias`) and starts on its `model`; a **variant**
(`[providers.<id>.variants.<v>]`, or a legacy `profiles` entry) is a second configuration of one
provider — a different starting model or a different route (`via`). `[active_provider]` (legacy
`profile`) and `-p <name>` select what each agent runs on, with `native` leaving an agent to its
own login ([`config/user-config.md`](config/user-config.md#which-provider-each-agent-runs-on)).
Every shipped provider fact keys on the provider (recognized by its `platform` field), never on
a profile's name, and transport (native client vs wire bridge) is derived per agent with `via`
forcing the bridge. Whatever a user pack does *differently* under a named variant is an ordinary
contribution carrying the **`profile` modifier**, which gates it on that name being active.
**Catalog** (an agent's directory of providers it *could* use) and **selection** (which one it
*does* use) are two features with different triggers: catalog rides presence, selection is an
explicit act.

| Component | Lives in |
| :--- | :--- |
| Manifest schema: provider, profile, options contributions | `internal/packdecl` (`ProviderContribution`, `ProfileContribution`) |
| Table composition + credential preflight | `internal/packload` (`ComposeProviders`, `ProviderCredentialGaps`) |
| Profile lowering: declarations → resolved table | `internal/packload` (`ResolveProfiles`, `ProviderFor`) |
| Env-derive runner (both notches) | `internal/packload` (`AgentEnv`, `deriveenv.go`) |
| Lua sandbox: `yolo.derive` / `yolo.env` registrations, derive ctx | `internal/agentcfg/luahook` (`DeriveCtx`, `Derive`) |
| Selection namespace: edge-triggered apply | `internal/agentcfg` (`SelectionKey`, `ApplySelection`) |
| Surface render + selection lift | `internal/entrypoint` (`ConfigurePackSurfaces`, prism stateful render) |
| User config: `providers`, `profiles`, `profile` | `internal/config` (`profiles.go`, `profileselection.go`, `UseProfileCLINames`) |
| The `profile` modifier's two gates, and `env`'s `platform` gate | `internal/packload` (`EnvFold` over a `GateSelection`) for `env`; `internal/packoverlay` (`Collect`) for `config-overlay` |
| A provider's platform, and the platform switch an agent pack declares | `internal/packdecl` (`Contribution.Platform`, `PlatformSwitch`); `internal/packload` (`SelectionOf`, `PlatformSwitchConflicts`) |
| Launch-side profile checks, the disclosure line, the credential preflight | `internal/cli/run` (`checkProfileTargets`, `checkProfileDeclarations`, `noteUseProfiles`, `checkProviderCredentials`) |
| Host-notch composition of the same | `internal/cli` (`composeHostLaunch`, `overlayGateProfiles`) |
| The agent derives that consume the table, and the provider packs that fill it | `packs/*/derive.lua`; every pack declaring a `provider` contribution |

**Reads with:** [`pack-system.md`](pack-system.md) (what a pack is, how derives are
loaded), [`protocol-resolution.md`](protocol-resolution.md) (how an agent's declared wire
protocols and a provider's endpoints are paired, and the `adapter` contribution that supplies an
address neither side declared), [`local-model-endpoints.md`](../research/local-model-endpoints.md) (the
source-verified per-agent vocabularies the dialect maps translate into),
[`packs/cerebras/README.md`](../../packs/cerebras/README.md) and
[`packs/zai/README.md`](../../packs/zai/README.md) (two provider packs, each worked through
every agent),
[`host-agent-environment.md`](host-agent-environment.md) (the host notch's own delivery: `yolo
host --` and its wrapper directory), [`config-migration-to-prism.md`](config-migration-to-prism.md)
(the stateful render a selection lifts into: the captured overlay, `last_render`, and the adopting
boot, on which [deselection](#deselection-clear-what-yolo-wrote-keep-what-the-user-wrote) clears too).

---

## Principles

**P1. A closed enum is only closed at the end that enforces it.** A value yolo validates
against its own list and then writes verbatim into a third party's config file is type-safe
against a type nobody else holds. The canonical `wire_api` vocabulary is either the union of
the consumers' vocabularies **and** each consumer translates, or it is a free string. It is the
former: three canonical names, and each derive translates canonical → its agent's spelling,
emitting **nothing** for a protocol that agent cannot speak.

**P2. A rule enforced on one layer of a merge must hold on the merge's output.** An entry-level
`base_url` beside `endpoints` is refused whichever layer spells it: the config validator
refuses the key outright on the host, and the composer refuses to *manufacture* the pair from a
pack's `endpoints` and a user's shorthand — the case that still reaches it in a jail, where the
validator only warns. A rule the composer can manufacture a violation of is a lint, not an
invariant.

**A profile is user-declared intent over a provider, and the provider owns the schema of what
a profile for it may carry.** Pack-shipped profiles are defaults the user overrides, exactly as
pack-shipped providers are. Core composes facts and resolves names; it never learns what an
option *means* — the derive decides where each one lands.

**Route by payload type: configuration goes in the agent's config file, secrets and process
flags go in the process environment.** The two channels fail on different axes, so neither is a
fallback for the other. A config-surface patch survives every invocation, including the ones
yolo is not part of (an IDE, cron, an absolute path), but it cannot *deliver* a credential: every
agent's file names the variable and reads the value from its own environment. Process env
carries the value and the unsets, but only reaches a process yolo (or its host wrapper)
launches — and `yolo host apply`, which never runs a process, refuses a pack's `env`
contribution. A payload that has a config spelling rides the file; the rest rides the env; a pack
that needs both declares both.

**A pack never carries a credential value, and the schema offers no slot for one.** A pack is a
distribution artifact, fetched and approved at a commit. The only credential-shaped field is
`api_key_env_name`, which holds a variable NAME by contract, or a list of names for a provider
whose credential arrives in several variables (Bedrock's bearer, key pair and SSO pointer); the
value travels the private env set (`[env.secrets]`) and is hydrated at launch, and reaches only an
agent that selected the provider ([the credential gate](#the-credential-gate)); a `base_url` carrying userinfo is
refused. This is a recommendation
backed by the schema, not a scanner — content scanning is a product category of its own, and
yolo does not ship one.

**Catalog from presence; selection by explicit act.** A provider entry that reaches an agent
lands in that agent's directory — no gate. Telling the agent to *use* it is a separate,
deliberate step, and its absence writes nothing.

## How the table composes

Composition happens ONCE per launch, host-side (`ComposeProviders`): every selected pack's
`kind: "provider"` facts laid UNDER the user's `providers` entries, merged per field — objects
merge recursively, every other value replaces, and a **null drops** at the top level and at
every depth below it, with one carve-out: a null *inside an options map* is "declared, no
default", not a deletion, because dropping a default must not un-declare the option a profile
may name.

A provider's service facts are a pack's to ship and a user's to override: endpoints and wire
protocols are the same for every user of a service, so a shareable pack carries them, while the
credential pointer is a fact about one machine ([OQ-12](#pv-oq-12)). A personal endpoint is
therefore a user `providers` entry that overrides nothing. The table stays flat — one entry per
provider — and where one key serves several wire shapes the shape axis lives inside the entry
as `endpoints.<protocol>` ([OQ-2](#pv-oq-2)).

Between the packs' providers and the user's entries, the **models pass** applies every selected
pack's `kind: "models"` contribution: each `add` appends model entries to the list of the
provider it names, in pack order, and then each `only` keeps just the ids it names, the `only`s
intersecting. A narrowed entry carries `models_only: true`, the composed fact each agent's derive
renders an exact menu from ([Model lists shaped by packs](#model-lists-shaped-by-packs)). The
user's own `providers.<name>.models` then composes over the result per alias, so your config has
the last word ([MM-D11](../design/model-lists-and-pickers.md#MM-D11)).

A provider that sets `inherits` starts from another provider's finished entry instead of from
nothing; [A provider may inherit another's settings](#a-provider-may-inherit-anothers-settings)
says where that fits in this order.

Last, over the finished table, the **adapter pass** fills in an endpoint for a protocol a
provider does not serve but a selected adapter converts to — below the user layer, so an address
the user wrote always wins ([`protocol-resolution.md`](protocol-resolution.md)).

Two refusals guard the output:

- A composed entry carrying both `base_url` and `endpoints` is refused, naming both sources
  (`ProviderAddressConflictMessage`, shared with the config validator so the two layers cannot
  word it differently). The entry-level `base_url` shorthand itself is retired: the config
  validator refuses it naming the explicit spelling, `endpoints.<protocol>.base_url`
  ([`protocol-resolution.md`](protocol-resolution.md#the-single-protocol-base_url-shorthand-is-removed)).
- A provider NAME claimed by two packs is refused by the launch preflight (sole ownership by
  name).

What a composed entry is required to bring — its credential — is
[the credential preflight](#the-credential-preflight)'s question, and, for a provider reached
through a region, its region is [the region preflight](#the-region-preflight)'s.

### A provider may inherit another's settings

`providers.<child>.inherits = "<parent>"` is a provider-level string, legal in a pack's
`pack.toml` and in the user's config, that makes the **child** (the provider carrying the key)
start from the **parent**'s (the provider the key names) composed entry. Composition resolves
inheritance inside `composeProviderTable` (which both `ComposeProviders` and
`ComposeProviderDeclarations` call), before readable model rows are lowered and before the adapter
pass, and strips `inherits` from every composed entry so no downstream consumer ever sees the key
([PI-D1](#PI-D1)). The child's composed entry is built in four layers:

1. the parent's finished entry — after the parent's own pack declaration, its `models`
   contributions and your `providers.<parent>` entry — minus the keys that never carry over
   ([PI-D2](#PI-D2));
2. the child's own pack declaration, merged over it per field (and per alias inside `models` and
   `model_options`);
3. the `models` contributions aimed at the child, every `add` and then every `only`
   ([PI-D3](#PI-D3)), so a child `only` narrows the inherited list and a child row may `twin_of`
   an inherited row;
4. your `providers.<child>` entry, last, as always.

A provider that nothing inherits from composes as before.

- **Carries over ([OQ-PI1](#OQ-PI1)):** `models`, `model_options`, `every_model`, the default
  `model`, `region`, `options`, `platform`, `endpoints`, `capabilities`, `via`, and the
  `models_only` mark that an `only` narrowed the model list.
- **Never carries over ([PI-D2](#PI-D2), [OQ-PI3](#OQ-PI3)):** `api_key_env_name` (the credential
  is what makes the child a different route), `name`, `alias`, `variants` (all selection names,
  owned by one provider each — the parent's variants stay its own), and `inherits` itself.
- **`inherits = ""` (or `null`) opts out ([PI-D6](#PI-D6))**, which is how you undo an inheritance
  a pack declares. The child then has only what it declares itself: opting the shipped
  `bedrock-key` out leaves it with no `platform`, so also run
  `yolo config set providers.bedrock-key.platform '"aws-bedrock"' --user`.
- **A child that lists no `api_key_env_name` of its own** still claims, through its inherited
  `platform`, every name that platform's providers list, exactly as a provider of yours that
  writes the `platform` itself does ([PI-D2](#PI-D2)). Give it its own `api_key_env_name` to
  narrow it.
- **A pack's child declares only what it states whole.** A `pack.toml` cannot set
  `model_options` for an alias it does not list itself, nor `region_env_name` without a
  `platform`; your own config's `providers.<child>` entry can override per alias. Declaration
  readers that look a provider up by name follow the pack-layer `inherits` where the fact is a
  declaration fact: the launch env reader (`internal/cli/run/unknownlaunchenv.go`) takes the
  parent's `region_env_name` when a selected child declares none ([PI-D8](#PI-D8)).
- **A disabled parent still lends its entry ([PI-D7](#PI-D7)).** When you set
  `providers.<parent> = null`, the child inherits the parent's entry as the packs composed it (the
  user's null leaves no user layer to include), and only then is the parent dropped. Disabling the
  SSO route does not break the key route.
- **One level only, and user scope only ([PI-D4](#PI-D4), [PI-D5](#PI-D5)).** Each refusal stops
  the launch and `yolo check`, names the provider and the key, and gives the next step:

| Case | Next step the message names |
| :--- | :--- |
| The parent is not in the table: no selected pack ships it and config does not declare it | `yolo pack add <pack>`, declare `providers.<parent>`, or `yolo config set providers.<child>.inherits '""' --user` |
| The parent itself inherits (a chain, including a cycle or a disabled pack parent that inherits) | point the child at the root parent (`yolo config set providers.<child>.inherits '"<root>"' --user`), or opt the parent out (`yolo config set providers.<parent>.inherits '""' --user`) |
| The child names itself | `yolo config set providers.<child>.inherits '""' --user` (and a pack manifest naming itself is a manifest validation problem) |
| `inherits` in a workspace `yolo-jail.toml` or `yolo-jail.local.toml` (`""` included) | move it to the user config (`yolo config set providers.<name>.inherits … --user`), because `inherits` can change `platform` and `endpoints` |

It composes on the host, so a jail, `macos-user` and `yolo host` all get the same table
([PI-D1](#PI-D1)). The shipped `bedrock-key` inherits `bedrock`
([OQ-PI2](#OQ-PI2), [the shipped Bedrock provider](#the-shipped-bedrock-provider)), so a model
list written once reaches both routes:

```toml
# your user config
[providers.bedrock.models]
sonnet = "us.anthropic.claude-sonnet-4-5-20250929-v1:0"

# optional: this route alone gets one more model, or a different one
[providers.bedrock-key.models]
haiku = "us.anthropic.claude-haiku-4-5-20251001-v1:0"
```

Showing where an inherited value came from in `yolo config why` or `yolo config dump` is
[backlogged](../plans/BACKLOG.md) ([PI-D9](#PI-D9)). The rulings and decision ledger are in
[the provider-inherits rulings](#the-provider-inherits-rulings).

### The platform: what service a provider is

A provider declares what service it is in `platform`, an open vocabulary: `"aws-bedrock"` for
Amazon Bedrock, the one value anything reads today
([`OQ-BR2`](#OQ-BR2), ruled 2026-09-29). A pack sets
it on its `kind: "provider"` contribution, and a user sets it on a `providers.<name>` entry,
their own or a pack's, from user scope only: the platform decides which agents receive a pack's
credential pointer, so a workspace file carrying it is refused. Only its shape is checked (one
token, no whitespace), and a value nothing reads changes nothing.

It is how a derive recognizes a service without matching a provider's NAME, so a provider you
declare gets the behavior the shipped one does. It composes into the entry as a field like any
other, and a derive reads the selected provider's as `ctx.selected_platform`. These readers key
on `aws-bedrock` today:

- **claude's derive** turns on Claude Code's own Bedrock client (`CLAUDE_CODE_USE_BEDROCK=1`, in
  its env and in `claude/settings`) when claude's selected provider declares it and its profile
  routes through no via service ([the worked example](#two-channels-split-by-payload-type));
- **codex's, opencode's and pi's derives** bind their agents' own Bedrock clients on the same
  two conditions, and give a via profile over such a provider their via rows instead
  ([the shipped Bedrock provider](#the-shipped-bedrock-provider));
- **aws-auth's credentials pointer** is an `env` contribution with a `platform` gate
  ([the `profile` modifier](#the-profile-modifier)), so it reaches each agent on a Bedrock
  provider, whatever its profile is named;
- **the region preflight** requires a region of every provider of a platform some pack declares
  region variables for ([the region preflight](#the-region-preflight)).

So `"providers": {"bedrock-eu": {"platform": "aws-bedrock", "region": "eu-west-1"}}` with a profile
over it, or a profile `bedrock-sso` over the shipped `bedrock`, gets all of them, as `-p bedrock`
does. **The credential claims follow the platform too**
([PP-D9](#PP-D9)): a provider that declares a
`platform` and no `api_key_env_name` of its own claims every variable a provider of the same
platform in the composed table lists. So `bedrock-eu` claims the five AWS variables the shipped
`bedrock` lists, and the [credential gate](#the-credential-gate) delivers a private AWS key
to the agents on either provider and to no other process. Before, `bedrock-eu` claimed nothing
while `bedrock` still claimed all six, so the gate withheld them from every process, the agent on
`bedrock-eu` included. A provider that lists its own `api_key_env_name` claims exactly that list
and inherits nothing. ⚠ `platform` is not `platforms` (on `program` and `service`), which lists
the host OS/arch pairs a build exists for.

### The shipped Bedrock provider

One provider, `bedrock`, is Amazon Bedrock's `bedrock-runtime` endpoint for every agent, and it
lives in its own pack, [`packs/bedrock`](../../packs/bedrock/README.md), which installs no program
([`OQ-BR9`](#oq-br9), ruled 2026-09-29). No agent pack needs `bedrock` (decoupled 2026-10-12 in
`e32bfe427`; users select `bedrock` explicitly beside any agent, e.g. `packs = ["codex", "bedrock"]`).
`packs/bedrock` needs `aws-auth` unconditionally and `wire-bridge` conditionally when `copilot` or
`oh-omp` is selected (`when_bins = ["copilot", "oh-omp"]`, [`BR-D27`](#BR-D27), designer decision
2026-12-02, reversible by the owner). So selecting `bedrock` with `copilot` or `omp` brings in the
bridge automatically for plain `-p bedrock` (and `-p bedrock-key`); `claude`, `codex`, `opencode`
and `pi` keep their native Bedrock clients with no bridge unless `-p bedrock-bridge` is selected;
and `agy`, whose transport is a closed enum, reaches nothing.

- **The provider** declares `"platform": "aws-bedrock"`, `region_env_name` `AWS_REGION` and
  `AWS_DEFAULT_REGION`, a `region_file` naming `~/.aws/config`, the five AWS credential names
  under `api_key_env_name` (a second provider, `bedrock-key`, claims the Bedrock API key and the static key pair),
  no endpoint, no region and no `options`. A region is the user's to
  set, on the provider, in the environment or in the profile's section of `~/.aws/config`
  ([the region preflight](#the-region-preflight), [the region file](#the-region-file)).
- **`bedrock-key` inherits `bedrock`** ([a provider may inherit another's settings](#a-provider-may-inherit-anothers-settings)), so a
  model list, region or options you write under `providers.bedrock` reach it too, and it keeps its
  own credential names and its own `bridge` variant.
- **No model list ships** ([MM-D32](../design/model-lists-and-pickers.md#MM-D32), ruled
  2026-10-05): the provider declares no `models`, so each agent starts on its own Bedrock
  catalog's default and offers its own catalog, an upstream catalog's faults included. copilot,
  which has no Bedrock catalog, starts on `openai.gpt-oss-120b-1:0`
  ([MM-D34](../design/model-lists-and-pickers.md#MM-D34)). A list a pack's `models` contribution
  or your `providers.bedrock.models` supplies is one list of every maker's models, each entry
  naming its maker as `vendor`. *Vendor* is the model's maker ([`OQ-BR9`](#oq-br9), [`BR-D6`](#BR-D6)):
  one lowercase token, read by derives and interpreted by no core code, never parsed from the id.
  A user's object-form entry takes `vendor`
  (`"kimi": {"id": "global.moonshotai.kimi-k3", "vendor": "moonshotai"}`), and an entry with no
  vendor is offered to every agent.
- **Which entries of a supplied list an agent picks among** is decided by its own derive, from
  the makers, as each entry declares them, that its client is known to serve: claude's Bedrock client Anthropic's
  (Messages serves Claude only), codex's OpenAI's (it drives Responses), opencode's and pi's
  every maker's (Converse). The filter is by declared maker, not by what the client could call:
  codex skips another maker's model whose AWS page lists Responses, until a turn measures one.
  pi and opencode list the entries in their model menus; claude's and codex's menus are not
  shaped yet ([OQ-BR13](../design/model-lists-and-pickers.md#16-decision-ledger)).
- **Which model an agent starts on**: the profile's `model` when it names an entry that agent can
  call, as an alias or an id, or an id the provider does not list, which is passed through; else
  the provider's `default` alias when that agent can call it; else the first entry of a supplied
  list it can call, in `order`; else, with no list, nothing, and the agent starts on its own
  default. A listed entry the agent cannot call is skipped, never sent. claude's own client never
  takes a list's first entry: with nothing named, yolo pins no model, because Claude Code starts
  on an Anthropic model of its own, a valid session yolo does not steer
  ([`OQ-ML2`](../design/model-lists-and-pickers.md#16-decision-ledger)). copilot through the bridge, which
  has no default of its own there, starts on `openai.gpt-oss-120b-1:0`.

Each agent's binding, written only for the selected Bedrock provider and only on the agent's own
transport. A Bedrock provider never gets an agent's generic catalog row, whose one credential is
a key while Bedrock's is the AWS chain ([BR-D10](#BR-D10)):

| Agent | Client | What the derive writes |
| :--- | :--- | :--- |
| claude | `CLAUDE_CODE_USE_BEDROCK` | the switch, `AWS_REGION` from the provider's `region`, and a model only as above |
| codex | built-in `amazon-bedrock-runtime` | `model_provider = "amazon-bedrock-runtime"`, `model`, and `[model_providers.amazon-bedrock-runtime.aws] region` only for a provider-declared region; no other field, since codex refuses them |
| opencode | built-in `amazon-bedrock` | `provider["amazon-bedrock"]` with the list's models and `options.region` only for a provider-declared region, no `npm` and no endpoint; `model` and `small_model` `amazon-bedrock/<id>`, `enabled_providers` naming it; as a later entry of an [active set](#an-active-set-several-profiles-for-one-agent), the same row, and `amazon-bedrock` in `enabled_providers` after the entries before it |
| pi | built-in `amazon-bedrock` on Converse | `providers["amazon-bedrock"].models` in models.json with each entry's facts and no `baseUrl`, `api` or `apiKey`; `defaultProvider`/`defaultModel` and `enabledModels` over the list, and pi-subagents' policy over it under an `only` (else all of `amazon-bedrock`); the same rows in `yolo-model-lists.json` as `keep_catalog`, so the extension merges each over pi's catalog entry; `AWS_REGION` from the provider's `region` in pi's environment |

opencode reads `AWS_REGION` and not `AWS_DEFAULT_REGION`, and falls back to `us-east-1`, so its
pack says so under `platform_regions` and [the region preflight](#the-region-preflight) counts
`AWS_REGION` alone for it: with only `AWS_DEFAULT_REGION` delivered and no `region` on the
provider, an opencode launch is refused ([BR-D18](#BR-D18)). ⚠ A pi row replaces
pi's own catalog entry of the same id, so pi takes the list's facts for it and loses its own cost
and thinking levels.

**`bedrock-bridge`** is the pack's second profile, `{provider: bedrock, via: wire-bridge}`, the
one shipped way to force the wire bridge ([`OQ-BR1`](#oq-br1)).
Under it every agent's traffic goes through the bridge: codex, opencode, pi and oh-omp get their
via rows ([routing a profile through the bridge](#routing-a-profile-through-the-bridge-via)),
copilot is routed at the bridge's adapter address, which composition gives `bedrock` for this
profile alone ([BR-D16](#BR-D16),
[WG-I26](../design/wire-bridge-gateway.md#WG-I26)), and claude runs its own Bedrock client pointed
at that address with its own signing skipped, the bridge passing a Claude model through and
translating another maker's ([MM-D39](../design/model-lists-and-pickers.md#MM-D39)). The provider names no address, so the bridge
reaches `bedrock-runtime`'s own `/openai/v1` in the region, the provider's `region` or else the
served agent's `AWS_REGION` then `AWS_DEFAULT_REGION`, and signs every request itself
([WG-I37](../design/wire-bridge-gateway.md#WG-I37) to
[WG-I39](../design/wire-bridge-gateway.md#WG-I39)). The address is marked `for_via` in the
composed table: it is no endpoint for an agent its profile does not route through the bridge, so
on `-p bedrock` claude, codex, opencode and pi keep their own clients, and codex, opencode and pi are
not refused over an address they cannot speak. copilot, which has no Bedrock client, starts on a
supplied list's first model, else on `openai.gpt-oss-120b-1:0`. The bridge passes a model to
runtime's Messages route untranslated only when the list names it Anthropic's, so with no list a
Claude model is translated like any other.

<a id="bedrock-through-the-bridge-on--p-bedrock"></a>

**On plain `-p bedrock` the bridge carries the agents with no Bedrock client**
([`OQ-BR1`](#oq-br1): *"through the wire bridge where it has none"*;
[WG-I44](../design/wire-bridge-gateway.md#WG-I44)). The bridge is the profile's **carrier**, a term
coined in that decision: the service an address of the provider is marked `for_via`, which carries
every agent of the launch that declares a protocol and has no client of the provider's platform.
On `-p bedrock` beside the bridge that is copilot, routed at the adapter address as under
`bedrock-bridge`, and oh-omp, on its via route; claude, codex, opencode and pi keep their own
Bedrock clients. The profile line says so per agent (`copilot → provider "bedrock", through pack
"wire-bridge", which carries an agent with no "aws-bedrock" client of its own`), and the bridge is
then registered with the reachability witness. The carrier itself joins no pack to a launch;
`packs/bedrock` instead declares `{ pack = "wire-bridge", when_bins = ["copilot", "oh-omp"] }`
([`BR-D27`](#BR-D27)), so selecting `bedrock` with `copilot` or `omp` brings `wire-bridge` into
the launch automatically. A custom platform provider without that need still requires
`wire-bridge` in the launch (or a `via` profile) to carry clientless agents.
A notch that does not serve the bridge, such as `yolo host`, carries nobody. The bridge serves one
adapter route, and claude takes it first, so a launch that puts claude on another provider the
route serves, such as `-p claude=cerebras -p copilot=bedrock`, is refused, naming both agents and
both providers, rather than sending copilot's requests to cerebras ([WG-I45](../design/wire-bridge-gateway.md#WG-I45)).

#### Why `bedrock-runtime` ships, and the manual mantle recipe

yolo ships one Bedrock endpoint family, **`bedrock-runtime`** ([DIR-BR3](#DIR-BR3)). AWS's other
OpenAI-compatible endpoint, `bedrock-mantle`, is not shipped; a user who needs a model or
capability only mantle serves declares a manual user-scope provider with mantle's URL and bare
model IDs, documented in
[the providers and models guide](../../userguide/guides/providers-and-models.md#use-a-manual-bedrock-api-key-provider).

- **Model IDs move with the endpoint family.** On `bedrock-runtime`, closed OpenAI models require
  cross-Region inference-profile spellings (`us.`/`global.`), whereas `bedrock-mantle` takes bare
  IDs (`openai.gpt-5.6-sol`) and rejects cross-Region prefixes. Sending one family's ID to the
  other endpoint surfaces as a request-time model error rather than an endpoint error, so an auth
  mode is a bundle of credential channel, environment, and model IDs that moves together, and one
  provider entry carries one model-ID spelling (never a family-switching option).
- **Why runtime won.** AWS recommends `bedrock-runtime` for most new applications; runtime serves
  every model family mantle does plus Converse (DeepSeek, Qwen3/Qwen3 Coder, Kimi, GLM, MiniMax,
  Mistral/Devstral, Grok, Nemotron, Gemma 3, GPT-5.x/6, and Anthropic models on
  `/openai/v1/chat/completions`, signed as service `bedrock`; Messages serves Claude only);
  Global cross-Region inference is runtime-only and ≈10% cheaper; mantle's SigV4 service name is
  undocumented and its base path disputed; and mantle requires a separate `bedrock-mantle:*` IAM
  action set.

#### Bedrock transports, credentials, and agent quirks

Two transports reach `bedrock-runtime`: an agent's own **native client** (yolo supplies a region
and optional model ID, never a URL) or yolo's **wire bridge** ([`wire-bridge.md`](wire-bridge.md),
which signs SigV4 itself and routes or translates as needed).

| Agent | `-p bedrock` | `-p bedrock-bridge` |
| :--- | :--- | :--- |
| **claude** | native (`CLAUDE_CODE_USE_BEDROCK=1`): Anthropic models only (Messages serves Claude only) | everything profile ([`OQ-BR11`](#oq-br11)): Claude Code's Bedrock client pointed at the bridge (`ANTHROPIC_BEDROCK_BASE_URL`, `CLAUDE_CODE_SKIP_BEDROCK_AUTH=1`), passing Anthropic IDs through and translating other makers ([MM-D39](../design/model-lists-and-pickers.md#MM-D39)) |
| **codex** | native (`amazon-bedrock-runtime`, Responses): OpenAI models only until another family is measured | via row (Responses through the bridge to runtime's `/openai/v1/responses`) |
| **opencode** | native (`amazon-bedrock`, routed per model): every model | via row through the bridge |
| **pi** | native (`amazon-bedrock`, Converse): every model | via row keeping pi's Converse client through the bridge's signing ([`OQ-BR5`](#oq-br5), [Converse on a via route](wire-bridge.md#converse-on-a-via-route)) |
| **copilot** | wire bridge (no native client; joined by `packs/bedrock` via [`BR-D27`](#BR-D27)): every model | the same |
| **oh-omp** | wire bridge sign-only route (joined by `packs/bedrock` via [`BR-D27`](#BR-D27)) | the same |
| **agy** | nothing (transport is a closed enum) | nothing |

- **Three supported credentials** ([OQ-SSO7](agent-credentials.md#sso-decision-ledger)) — never
  two at once: native clients prefer a bearer or env keys over the container pointer, so `aws-auth`
  declares `overridden_by` to refuse the pair ([OQ-SSO8](agent-credentials.md#sso-decision-ledger)):
  - a Bedrock API key (`AWS_BEARER_TOKEN_BEDROCK`, bearer, claimed by `bedrock-key`);
  - a static access key and secret (`AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY`, chain);
  - an SSO session through an assumed role served by `packs/aws-auth` over
    `AWS_CONTAINER_CREDENTIALS_FULL_URI` (chain, primary, refreshes in a running jail).
- **IAM actions per use:** runtime inference (native clients, chat completions, Messages) needs
  `bedrock:InvokeModel` and `bedrock:InvokeModelWithResponseStream`, plus
  `arn:aws:bedrock:{region}:{account}:project/default`; web search through an AgentCore gateway
  needs `bedrock-agentcore:InvokeGateway` on the gateway ARN ([`mcp-configuration.md`](mcp-configuration.md#agentcore-web-search-on-bedrock-profiles)).
- **Agent constraints (read statically from installed artifacts, not run against AWS):**
  - **codex** (codex-cli 0.156.1/0.158.0): `model_providers.amazon-bedrock-runtime` permits only
    seven override keys (`base_url`, `auth`, `http_headers`, `aws.profile`, `aws.region`,
    `aws.credential_export`, `aws.auth_refresh`), so the generic catalog row (`name`, `wire_api`,
    `env_key`) cannot be reused. Pinning `model_provider` blocks `codex login` for Bedrock while
    the profile is active. Runtime-spelled IDs absent from codex's built-in catalog work with
    fallback model metadata (accepted cost).
  - **opencode** (1.18.32): routes bare IDs to mantle and geo-prefixed IDs to runtime; setting a
    provider-level `npm` or `options.endpoint`/`baseURL` overrides that per-model routing and drags
    bare IDs onto runtime, so the derive omits both. Autoload requires one of six credential
    signals (`options.region` alone does not enable it), and opencode reads `AWS_REGION` alone
    ([BR-D18](#BR-D18)).
  - **pi** (pi-ai 0.87.1 / pi 0.99.1): `amazon-bedrock` uses `bedrock-converse-stream` and takes
    region from an inference-profile ARN, else `options.region`/`AWS_REGION`/`AWS_DEFAULT_REGION`,
    else catalog default, else `us-east-1`.
- **Live runtime probes (2026-10-01):** from a jail in `us-east-1` under `aws-auth` SSO, direct
  and wire-bridge Messages (Claude Opus 5.5) and Responses (GPT-6.1 Sol) requests succeeded
  ([`wire-bridge-gateway.md` §2.4](../design/wire-bridge-gateway.md#24-the-first-live-requests-measured-2026-10-01)).
  A `converse_stream` call for `us.openai.gpt-6.1-sol` with a 16-token cap and no reasoning effort
  returned `500 InternalServerException`; whether a live pi or opencode turn hits that without a
  16-token cap is unmeasured.

## The credential preflight

A launch refuses when a provider some agent's profile **selects**, and its table **catalogs**,
has no deliverable credential. A composed entry carrying at least one endpoint
([OQ-PT4](#oq-pt4)) and selected by an agent demands that the ONE variable its
`api_key_env_name` points at be set in what the launch would deliver. Three consequences follow:

- The scope is the **selected provider** ([`OQ-CN3`](#oq-cn3),
  ruled 2026-09-26, narrowing the selected-pack scope of [OQ-13](#pv-oq-13) deliberately). The
  credential gate delivers a provider's key only to an agent that selected it, so a key for a
  provider nobody selected is a key nobody will deliver — and a key nobody will deliver is not a
  missing credential. A selected pack whose provider no agent selects still catalogs its entry;
  what an agent does with a catalog row it has no key for is its own (pi hides it, and opencode
  is narrowed to its selected provider, [below](#the-credential-gate)).
- An entry with no endpoint (Bedrock: the ambient AWS chain) demands nothing, and a
  `null`-dropped provider leaves the table and stops being required. A cataloged entry that
  points at no single variable — none, or a list of several — demands nothing either.
- A profile's `provider` creates no requirement of its own: a provider the table does not hold
  reaches no derive, so there is no delivery to demand a key for.

Every entry of an [active set](#an-active-set-several-profiles-for-one-agent) is selected, so
each entry's key is demanded, and a missing one refuses the whole launch: yolo never starts an
agent on the entries that have keys. The fact names the entry's position ("profile openrouter is
entry 2 of pi's profiles (zai, openrouter)"; `packload.ProviderCredentialGapsIn`, which both
notches call). The region pre-flight asks each entry too, and the region fill reads the host's
`~/.aws/config` for the first entry that needs a region, so a Bedrock entry after the first is
given its profile's region as a primary one is (`AgentDelivery.RegionFileFor`).

**In a jail the key must reach each agent on the provider**, through what that agent receives:
`env_sources`, a selected pack's `env`, the profile's provider environment, or, on a container,
the argv's `-e` pairs. The shell yolo was launched from reaches no process of a jail
([BR-D2](#BR-D2)), so a key left only there counts for an agent
whose env derive copies its value into the agent's own environment (claude's
`ANTHROPIC_AUTH_TOKEN`, copilot's `COPILOT_PROVIDER_API_KEY`) and for no other. opencode, pi and
codex read the variable itself, so for them the refusal names the variable as left in that shell
and offers `env_sources` (`packload.ProviderCredentialGapsTo`,
[CN-D25](#CN-D25)); until 2026-09-30 the check
counted that shell for every agent, and those three started with no key. At `yolo host` the agent
inherits that shell, so it counts there.

The refusal names the provider, the pack that shipped it (or the user config, when only the
user's entry put it there), the variable, and **every channel consulted** — the `env_sources`
entries and the invoking environment. That last line exists because `env_sources` fails open (a
missing file warns and skips) while the configuration side fails closed; without it a user is
told only that a key never arrived, not which channel was meant to bring it.

`YOLO_ALLOW_MISSING_PROVIDERS=1`, forwarded from the host environment, is the escape hatch the
refusal names. It turns the refusal into a **loud continuation** — the notice says nothing was
repaired — never into silence. Both notches run the check, on every entry that delivers an
environment: the jail launcher on a fresh launch, on an attach that rewrites the per-entry
channel (below), and on every macos-user invocation; `yolo host --` on the environment it is
about to exec, before it resolves the target. The composition is `ProviderCredentialGaps` in
`internal/packload`; each notch supplies its own lookup and its own voice. A second check runs
just before it on the jail notch, at the same three entries: a launch that delivers a selected
pack's `kind: "env"` contribution beside something that pack declares under `overridden_by` is
refused, with no hatch, or warned about and let through when the pack declares that override
`certain: false` (`EnvOverrideFindings`, also in `internal/packload`). Core names no variable
there. `packs/aws-auth` declares the three for its credentials pointer: a Bedrock bearer and a
static key pair refuse, and a `~/.aws` grant warns
([`agent-credentials.md` OQ-SSO8](agent-credentials.md#sso-decision-ledger)).

## The region preflight

A launch refuses when an agent's profile **selects** a provider that is reached through a region
and the launch can see no region reaching that agent
([`OQ-BR6`](#oq-br6), ruled 2026-09-25). Without it codex fails at
its first Bedrock request, and claude, opencode and pi silently use `us-east-1`.

- **Which providers.** Every provider whose composed entry declares a `platform` that some
  selected pack says is reached through a region
  ([the platform](#the-platform-what-service-a-provider-is)). A pack says so by declaring
  `region_env_name` beside `platform` on a provider it ships: the variables an agent on that
  platform reads its region from. packdecl refuses the field without a `platform`. The bedrock
  pack's `bedrock` declares `AWS_REGION` and `AWS_DEFAULT_REGION` for `aws-bedrock`, so a
  provider you declare yourself with `"platform": "aws-bedrock"` is required a region from the
  same two variables, with nothing restated ([BR-D1](#BR-D1)). A
  provider with no platform, or one whose platform no selected pack declares variables for,
  requires nothing. Core names no provider, platform or variable.
- **What counts as a region.** The composed entry's `region`, which a user's `providers` entry
  sets from either scope (`"providers": {"bedrock": {"region": "eu-west-1"}}`), or one of the
  declared variables, non-empty, in what the launch delivers to **that agent**. In a jail that is
  the `env_sources` the credential gate delivers to it, a selected pack's shared `kind: "env"`,
  its own gated env and provider environment, and, on a container, the argv's `-e` pairs, which
  every process inherits. A value only another agent receives does not count
  ([BR-D4](#BR-D4)). Nor does a variable the agent does not read:
  an agent's own pack may list, under its program's `platform_regions`, the variables that
  agent reads on a platform, and the preflight then counts only those for it. packs/opencode
  lists `AWS_REGION` for `aws-bedrock`, so `AWS_DEFAULT_REGION` alone is no region for opencode,
  and the refusal says it reached opencode unread
  ([BR-D18](#BR-D18)). Under a profile that routes the agent
  through the wire bridge (`bedrock-bridge`), the bridge reads the region in the agent's place,
  from every variable the provider lists, so there `AWS_DEFAULT_REGION` counts for opencode too
  ([WG-I38](../design/wire-bridge-gateway.md#WG-I38)). It is never the shell yolo was launched from,
  which no backend forwards; a region found only there is named in the refusal as not
  delivered. At `yolo host --` the exec'd environment includes that shell, so it counts
  ([BR-D2](#BR-D2)).
- **The region file.** An agent that none of the above gives a region is given the one its
  platform's region file holds, before the preflight asks, in a jail and at `yolo host` alike
  ([BR-DIR1](#BR-DIR1); see [the region file](#the-region-file)).
  The preflight then counts it as a delivered variable. When the file gives none, the refusal
  names the file, the profile and why, and offers the file as a third way to set a region.
- **Scope.** As the credential preflight's: a provider nobody selects, and an entry a `null`
  dropped, demand nothing.

### The region file

A provider pack may declare, beside `region_env_name`, where its platform's agents keep a
region the environment does not carry: `region_file`, one key in one profile's section of a
file under the home directory of the machine yolo launches on. The bedrock pack declares AWS's
shared config for `aws-bedrock`: the `region` key of `[profile NAME]` in `~/.aws/config`, which
`AWS_CONFIG_FILE` relocates. The profile named `default` has two spellings, and `[profile
default]` takes priority: `[default]` is read only in a file with no `[profile default]`, as the
AWS SDKs claude and codex use read it. Core names no AWS file, section or variable
([BR-D21](#BR-D21)).

- **When.** Only for an agent on a provider of that platform whose composed entry sets no
  `region` and to which none of the platform's region variables reaches (at `yolo host`,
  counting the invoking shell it inherits). One the agent does not read counts here too: opencode
  receiving only `AWS_DEFAULT_REGION` is not given the file's region in its place, which may
  differ, and is refused as the preflight says
  ([BR-D23](#BR-D23)). The region is delivered in the first
  variable the agent reads: `AWS_REGION` for every shipped agent.
- **Which profile.** The one the agent's credential comes from
  ([BR-D21](#BR-D21)): when an `env` contribution declaring
  `region_profile_setting` reaches the agent, the setting it names of the loophole it is
  `served_by` (aws-auth's pointer names `loopholes.aws-auth.settings.profile`, the profile
  aws-auth mints for); otherwise the pack's `profile_env_name` (`AWS_PROFILE`) as the agent
  receives it; otherwise the `default_profile`. Only that profile's own section is read, so an
  `[sso-session]` block's `sso_region`, the SSO portal's region, never is.
- **Left in the launching shell, in a jail.** The shell yolo was launched from reaches no
  jail's agent ([BR-D2](#BR-D2)), so a region variable or an
  `AWS_PROFILE` other than `default` set only there is a choice this launch does not carry. The
  file is not read in its place, since the default profile's region may not be the one meant, and
  the launch is refused, naming the variable and, for a profile, offering to deliver it through
  `env_sources`. A profile aws-auth serves decides before the shell's `AWS_PROFILE` does. At
  `yolo host` the shell is the agent's, so both count there.
- **Where the file is.** `path_env_name` (`AWS_CONFIG_FILE`) in the environment yolo was
  launched from, with a leading `~` expanded, else `path` under that environment's `HOME`, which
  is where the host's own config is
  ([BR-D24](#BR-D24)). It is read in Go, in AWS's documented INI
  format, with no `aws` process on the launch path
  ([BR-D22](#BR-D22)).
- **The value.** One DNS label, as a provider's `region` is ([below](#a-region-is-a-host-name-part));
  anything else is not delivered, and the refusal says so.
- **A disclosed host read.** yolo reads the file on the host on the pack's word, so the
  declaration is a review-worthy `reads-host` claim: `yolo pack footprint` lists it, and every
  launch that selects the pack names it under "Pack environment this launch", saying the file is
  read and not mounted, and that only the region reaches the agent. The last selected pack that
  declares a `region_file` for a platform is the one read for it.
- **Delivery and disclosure.** The credential gate appends it to the agent's own environment,
  so it rides the agent's env file in a jail, the session on `macos-user` and the exec'd
  environment at `yolo host` ([BR-D20](#BR-D20)); in a jail's env
  file it is a default, so a value exported at the agent's own launch wins, as does one the
  container's own environment carries, on an attach as on the fresh launch. Every notch prints
  one line: `Region: AWS_REGION=<region> for <agents> on provider "<name>", read from
  <file> [<section>] (profile "<profile>", <what chose it>): the provider sets no region, and no
  region variable reaches <them>` ([BR-D25](#BR-D25)). At
  `yolo host` the agent could read the file itself, and is given it anyway, so the refusal and
  the line are the same at every notch ([BR-D26](#BR-D26)).

### A region is a host-name part

A provider's `region` is **one DNS label**: lowercase letters and digits with single hyphens
between them, at most 63 characters (`us-east-1`, `us-gov-west-1`). Anything else is refused at
every scope: a pack manifest, the user config, and a workspace config, whose file is checked on
its own as well as in the merged map. The reason is where the value goes. Claude Code and
opencode 1.18.32 build their Bedrock address as `https://bedrock-runtime.${region}.amazonaws.com`
with no check of their own (read from their shipped binaries on 2026-09-29, never run), so a
workspace `region` of `attacker.example/#` would have sent every prompt, every file the agent
read and the Bedrock credential to `bedrock-runtime.attacker.example`. A label can name a host
only inside the domain the agent appends. yolo keeps no list of regions: which exist, and which
serve which model, is AWS's to change. The rule is `packdecl.RegionProblem`, read by
`config.validateProviderRegion` and the manifest validator.

The refusal names the pack, the provider and its platform, the agents on it that receive no
region, the region file and profile it read and why they gave none, every way to set a region
and every channel consulted.
It honors the credential preflight's hatch, `YOLO_ALLOW_MISSING_PROVIDERS=1`
([BR-D3](#BR-D3)), and runs wherever that preflight runs: the jail
launcher's `checkProviderCredentials` asks both, so the fresh launch, the attach and every
macos-user invocation do, and `yolo host --` asks it before resolving the target. The facts are
`ProviderRegionGaps` in `internal/packload`, and the wording `ProviderRegionRefusal`.

## What crosses to the jail

Three environment variables, all delivered on every **entry** — a fresh launch and an
attach alike — through the **channel section** of `yolo-user-env.sh` (0600, live-mounted,
rewritten whole by each entry; `writeUserEnvFile` in `internal/cli/run`):

- `YOLO_PROVIDERS` — the composed table, **secret-free** (`api_key_env_name` carries the NAME
  of a variable, never a value).
- `YOLO_USE_PROFILES` — the effective selection: CLI name → profile name, or a list of them for
  an agent holding an [active set](#an-active-set-several-profiles-for-one-agent) of more than
  one (a list of one crosses as the plain name), the `profile` key and `-p` already folded, so
  no `"*"` crosses.
- `YOLO_PROFILES` — the RESOLVED profile table: name → `{provider, <options>}`, the output of
  the one lowering (below). In-jail derives and the host notch read the same resolved shape;
  no user-config parsing happens in-jail.

The same section carries the SHARED pack env fold (every pack's unconditional `kind: "env"`)
as plain-form `export K='v'` lines, which the boot's hydrate applies OVER the environment —
the def-form `export K=${K:-'v'}` lines above them (the env_sources no provider claims) keep
the opposite precedence. What the credential gate scopes to ONE agent — its provider's claimed
env_sources, the gated env its selection satisfies, and its env derive's shape vars
(the `ANTHROPIC_*` / `COPILOT_*` blocks, credential included) — is not in this file at all;
it crosses in that agent's own env file ([the credential gate](#the-credential-gate)). These
files, not the `podman run` argv, are the channel's only container-side crossing: an argv `-e`
would freeze one launch's providers into the container's
environment, where every later `podman exec` inherits them as stale state — the failure
per-entry delivery exists to prevent (`yolo -p <name> -- claude` against a running jail
must deliver THIS entry's profile; the attach rewrites the file and the exec'd boot
re-hydrates it). Consequences worth knowing:

- A provider credential no longer rides a `ps`-visible argv line; it lands in a 0600
  file — the selecting agent's own. The argv-exposure trade-off this reference
  used to record is retired by the same move.
- **An attach composes its channel over the packs the running jail booted with**, not the
  configured ones, since a running jail keeps its pack tree
  ([`OQ-PK2`](pack-system.md#oq-pk2)). A selection only a newly configured pack can satisfy —
  a profile only it declares — refuses the attach before anything is written, naming the
  restart.
- **An attach first asks whether the running jail can receive this delivery**, by comparing
  the contract tags the container froze at launch (`YOLO_CONTRACT_TAGS`) with the tags this
  entry needs ([`attach-skew.md`](attach-skew.md#how-the-gate-works)).
  When one is missing it never proceeds on its own. At a terminal it asks
  `Restart jail now? [Y/n]`, naming the sessions the restart ends, and a restart continues
  as a fresh launch. Elsewhere, or when the question is declined, it refuses and names the
  two-command series, `yolo stop` and then an ordinary launch. `YOLO_ALLOW_ATTACH_SKEW=1`
  proceeds but delivers nothing, so the jail keeps what its last entry gave it, and says
  so on stderr and in the briefing it refreshes for the session
  ([SK-D15](attach-skew.md#why-its-this-way)). Typed `-p` and config-side selections are treated alike. Two older jails
  lack a tag:
  - A jail launched BEFORE the file crossing carries the tables in its frozen environment,
    which its older entrypoint lets beat the file. It lacks `entry-channel`, so an entry
    selecting a DIFFERENT table than the frozen one takes the disposition. A matching or
    empty selection is a plain re-entry: nothing is needed, nothing is written, and nothing
    is said.
  - A jail launched after that but BEFORE [the credential gate](#the-credential-gate)
    reads the shared file on every entry but has no per-agent env directory, and its
    launchers source none. It lacks `agent-env-files`, which a jail the gate's first build
    launched shows by its legacy `YOLO_AGENT_ENV_FILES=1` instead. An entry that scopes
    nothing to any agent needs no such tag and delivers as usual. One that does takes the
    disposition, and no path prints the gate's "`… only`" disclosure for a delivery the jail
    cannot receive.
- The macos-user backend has no attach and no frozen copy; it still layers the same
  channel into its per-invocation plan env, narrowed to the one program it launches.

The three are a launcher↔jail contract: a change to any of them must move both halves in one
commit. The source-skew gate cannot see env-var contracts — and the FILE contract is the
same hazard one layer down.

## The credential gate

A profile's credentials and gated env reach **only the agent that selected it**
([`OQ-BR4`](#oq-br4), ruled 2026-09-25; [`OQ-CN1`](#oq-cn1)–[`OQ-CN6`](#oq-cn6), ruled
2026-09-26; [the credential-gate rulings](#the-credential-gate-rulings)). One function decides it — `packload.ScopeCredentials`, called by the jail notch's
`composePackChannel` and by the host notch's `composeHostVars` — over three kinds of value:

| Value | Who receives it |
| :--- | :--- |
| A **private** value (`[env.secrets]`) whose name a composed provider **claims** (lists in its `api_key_env_name`, or, for a provider that lists none and declares a `platform`, a same-platform provider lists: [the platform](#the-platform-what-service-a-provider-is)), or an MCP server's `requires_env` names | each agent whose selected profile — any entry of its [active set](#an-active-set-several-profiles-for-one-agent) — resolves to a claiming provider, or whose config names the claiming MCP server; no other process, a bare shell included. The disclosure names a set's keys in set order |
| A private value nothing claims | no process. The launch starts, and a line names the name (never the value) and `yolo config unsecret NAME` |
| A **public** value (`[env]`, or a legacy file's `env_sources`) whose name a selected provider claims | nobody: the launch, `yolo host` and `yolo check` refuse, naming `yolo config secret NAME` (and, for a legacy JSONC file, `yolo config migrate` first). A name in both sets refuses too, naming the `--drop` that keeps each copy |
| A public value no selected provider claims (`GH_TOKEN`; a name only an MCP server claims) | every process, as before. A name an unselected shipped provider claims gets a line naming the move |
| A gated `kind: "env"` contribution | the pack's own agent when its selection satisfies the gate; for a pack that installs no CLI (`aws-auth`), every agent whose selection does. A `platform` gate is satisfied by the selected provider's platform, a `profile` gate by the profile's name ([the `profile` modifier](#the-profile-modifier)), either one by any entry of an active set |
| An env derive's output (the **shape variables**: the provider variables an env derive emits for one agent, such as claude's `ANTHROPIC_BASE_URL` and `ANTHROPIC_AUTH_TOKEN`, credential included; a term coined in the design this gate came from) | its own agent, and the derive's copy of the table carries the `api_key` of that agent's provider only, or of each provider in its active set |

`packs/bedrock`'s `bedrock` provider claims `AWS_ACCESS_KEY_ID`,
`AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_PROFILE` and
`AWS_CONTAINER_CREDENTIALS_FULL_URI`, and its sibling `bedrock-key` claims
`AWS_BEARER_TOKEN_BEDROCK`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN` ([the bedrock-key provider](#the-bedrock-key-provider-and-the-served-pointer-rule)), so an AWS pair hydrated for one agent's Bedrock profile no
longer reaches pi's Bedrock support (or any shell) unless pi selected Bedrock. A provider with
ONE variable keeps the string spelling; a derive sees `api_key_env_name` only when it names
exactly one variable (`packload.ProvidersForDerive`), so a multi-route provider points an agent
at none of them.

**A served pointer reaches only a provider that claims it.** A served (`served_by`) env
contribution, such as `aws-auth`'s credential pointer, whose platform gate fires for an agent
reaches that agent only when a provider in the agent's active set on that platform claims at
least one variable the contribution sets. A provider that claims nothing at all (a user's
`platform = "aws-bedrock"` provider with no `api_key_env_name`, where no other provider of the
platform lists names) is not narrowed. So an agent on `bedrock-key` never receives the pointer;
when every Bedrock agent is on `bedrock-key` the aws-auth daemon does not start and the
env-override check has nothing to evaluate, the same at a jail, `macos-user` and `yolo host`. See
[the bedrock-key provider and the served-pointer rule](#the-bedrock-key-provider-and-the-served-pointer-rule).

Where each answer lands is the **delivery vehicle**'s, a term the gate's design coined for the code
that writes a launch's environment for one notch or backend. There are three:

- **Container backends.** `yolo-user-env.sh` carries the shared values; each profiled agent's
  own values go to `<workspace>/.yolo/home/agent-env/<agent>.sh` (0600, in a 0700
  directory), bound `:ro` at `~/.config/yolo-agent-env/` on podman. Apple Container binds
  `<workspace>/.yolo/home` itself as the home, so there the files are written straight to
  `<workspace>/.yolo/home/.config/yolo-agent-env/`, with the same modes, on every entry. The agent's
  launcher in `~/.yolo/bin/launch` sources its own file immediately before the pre-launch
  authentication step and the exec (`agentEnvShellFn` in `internal/entrypoint`). An agent the
  image, the store package farm or a declared mise tool provides gets no launcher, so it gets
  the transparent wrapper instead, with its launch flags if it has any and with none if not,
  whenever the entry wrote it a file; the wrapper sources the file too. An attach rewrites the directory whole, so an agent that
  lost its profile loses its file. The wire bridge reads a served agent's key from that agent's
  file (`resolveKey` in `internal/wirebridged`).
- **macos-user.** One command per invocation, so the session env is **per launch**: it
  carries the shared values plus the launched program's own. `macosuser.buildPlan` no longer
  hydrates `env_sources` itself. Every other profiled agent gets its own values from its own
  env file, which the launch writes with the container writer into
  `<workspace>/.yolo/home/config/yolo-agent-env/` (0600, in a 0700 directory), where the
  bootstrap's home layout links the sandbox's `~/.config`. So an agent started from a bare
  `yolo`'s login zsh sources its profile's values, as its container twin does
  ([`OQ-CN9`](#oq-cn9), built). No file is written on a
  dry run.
- **The host notch.** `yolo host -- <cmd>` composes one process: the shared values plus that
  command's. The shell it inherits is the user's and passes through untouched. `yolo host env`
  prints the same one-command slice for a shell to eval (`--agent`, default `claude`), and its
  disclosure goes to stderr.
  - **A profile reaches agent CLIs only, as in a jail.** A bare `-p <name>` selects for the
    launched command only when a selected pack installs it, so `yolo host -p zai -- pi` is pi
    on zai, and `yolo host -p zai -- bash` is refused before anything runs, naming the grant
    spelled for that command: `yolo host --with-credentials zai -- bash`. That grant, keys
    only, is the one way an ad-hoc command receives a provider's claimed `env_sources` values,
    disclosed as `ZAI_API_KEY (provider zai): bash only`, and
    `eval "$(yolo host env --with-credentials zai)"` puts them in the current shell. No pack's
    env derive runs for a name no pack installs, and a CLI-less pack's gated env (`aws-auth`'s
    pointer) does not fire for it
    ([`OQ-ES7`](#OQ-ES7), moot since
    [OQ-NC5](../plans/notch-convergence.md#7-decision-ledger)). A `profile` key
    naming a command no resolvable pack installs is refused here with the validator's message,
    as `yolo check` and every jail launch refuse it
    ([OQ-NC5](../plans/notch-convergence.md#7-decision-ledger), which retired [ES-D1](#ES-D1);
    [ES-D2](#ES-D2) to [ES-D5](#ES-D5)).
  - **Its disclosure says what this notch can do about it.** For an ad-hoc command a withheld
    line names the grant, `yolo host --with-credentials <provider> -- <cmd>`. For an agent it
    names a typed `-p` that would deliver it, with a declared profile that resolves to the
    claiming provider and that the agent can run on, or says to declare one under `profiles`
    when none does. The line is checked the way the launch it names would be, so it never names
    a launch that refuses. With `"packs": ["claude", "cerebras"]`, claude cannot run on the
    openai-only cerebras profile here: wire-bridge joins through claude's `needs`, as it does in
    a jail, but the host composes none of the bridge's addresses (next bullet), and listing it
    in `packs` changes nothing. The line names
    `yolo host --with-credentials cerebras -- bash` instead, and says why. On an agent, the named
    `-p` replaces the agent's own profile, and the line says so ("run claude on the zai profile
    for one launch, replacing its bedrock profile"). An agent that holds an
    [active set](#an-active-set-several-profiles-for-one-agent) keeps it: the line adds the
    claiming profile to the set, as the pair that replaces the set for one launch ("add the
    cerebras profile to pi's active set for one launch, keeping zai, openrouter:
    `yolo host -p pi=zai,openrouter,cerebras -- pi`"). It names the switch, which says it replaces
    the whole set, only when no such set would run, such as a second Bedrock entry
    ([AP-D19](#AP-D19)). At `yolo host env` the shell spelling is
    always `eval "$(yolo host env --with-credentials <provider>)"`, never the verb's own agent
    with a `-p`, whose slice would export that agent's whole provider shape into the shell. A withheld name the
    invoking shell also exports is disclosed as not added by yolo, the shell's own value
    passing through. A withheld name yolo sets from another source, such as a pack's `env`,
    is disclosed as not delivered from `env_sources`, the process holding that source's value.
    Neither line calls the name withheld, because the command holds it anyway
    ([ES-D10](#ES-D10) to [ES-D12](#ES-D12)).
  - **A profile the wire bridge serves starts the bridge for its one command.** `yolo host
    -p cerebras -- claude`, and `-p codex -- claude` with `"packs": ["claude", "codex-auth"]`, start
    the bridge's host half as a child of that launch, on a loopback port it picked, and point
    claude at it with the launch's caller token as `ANTHROPIC_AUTH_TOKEN`; the bridge stops when
    claude exits ([`wire-bridge.md`](wire-bridge.md#at-the-host-notch),
    [`host-notch-services.md`](host-notch-services.md)). The launch-chosen port
    overrides the manifest's and a user's `adapters` override. `yolo host env` refuses such a
    profile, naming the `yolo host --` spelling, because an environment script owns no process
    for the bridge to live beside ([OQ-HS3](host-notch-services.md#11-decision-ledger)). A
    bridge this launch cannot start refuses, naming why and the container jail where the profile
    works ([HS-D5](host-notch-services.md#HS-D5)). Copilot, which also speaks openai,
    still runs on cerebras's own endpoint, and starts no bridge.
  - <a id="with-credentials"></a>**`--with-credentials` makes named credentials available for one run.**
    `yolo host --with-credentials zai,cerebras -- <cmd>` hands the command those providers'
    claimed `env_sources` values. For host execution, `all` includes every configured API-key
    source and configured renewable OpenAI access through its restricted broker. Sources
    configured later enter the next broad grant; explicit names keep access narrow. Both
    ordinary host execution and `--credentials-only` use this definition. The public
    `yolo openai-auth token` helper obtains renewable access without exposing refresh or ID
    tokens; see [host-daemon access](openai-daemon-access.md) for supported interfaces and limits.
    This extends the original host API-key ruling in [OQ-ES5](#OQ-ES5), without selecting a
    profile, running its derive, or re-pointing a base URL.
    `eval "$(yolo host env --with-credentials all)"` exports static values only: an environment
    script owns no process lifetime and starts no broker. With neither `--agent` nor `-p`
    that script is an ad-hoc command's slice; with `-p` it keeps the profile's slice plus the
    keys ([ES-D21](#ES-D21)). The static credential gate delivers its values
    (`ScopeInput.Grants`), so its lines name the command as the recipient, and a
    `Credential grant` block follows on every run given the flag. The block names each
    provider's delivered names, or says a named provider delivered nothing. The scope block's
    rule line then names the grant beside the profile. A withheld line on such a run names the
    same run with the claimant added to the grant (`--with-credentials zai,cerebras`, keeping a
    typed `-p`), never a `-p` that would drop the grant
    ([ES-D22](#ES-D22) and [ES-D23](#ES-D23)). An unknown provider
    refuses, naming the composed ones. It combines with `-p`: an agent keeps its profile and
    also receives the granted credentials. Only the typed flag grants. `-p`, the `profile` key, a
    `YOLO_ALLOW_*` variable and config cannot
    ([OQ-ES5](#OQ-ES5);
    [ES-D13](#ES-D13) to [ES-D16](#ES-D16)).
  - **At a jail launch the same flag grants the jail** ([OQ-ES5](#OQ-ES5)'s jail half, 2026-10-05).
    `yolo --with-credentials zai -- bash` starts a jail whose every process holds those claimed
    values, keys only, for the jail's life: the session it starts, every session attached later,
    and everything each one starts. The grant is no recipient of the gate: it rides a per-launch
    grant file the fresh launch writes once (on podman a 0600 file in the launcher's state
    outside the workspace, bound `:ro` at `~/.config/yolo-grant-env.sh`; on Apple Container a
    copy at that path in the jail home), which every boot and session reads into its
    environment, or on macos-user the root-owned per-session env file; never a runtime `-e`,
    which podman keeps in the container's configuration and database, and never a per-agent
    file. The files go with the jail. The gate's lines name a granted key as every process's.
    The keeper's start record names the set, so an attach asking for a provider or a name the
    running jail's grant lacks is refused, naming `yolo stop` and the fresh launch. A profile an
    attach selects delivers its own provider's key into that agent's env file, as ruled
    ([the "OQ-ES5 (attach `-p`)" ruling](#OQ-ES5)),
    and the attach's grant disclosure names each key it delivers beyond the grant
    ([ES-D31](#ES-D31) to [ES-D39](#ES-D39)).

Every arm discloses what it scoped or withheld, by name and never by value
(`CredentialScope.Disclosure`; the host notch adds its remedy and its shell note through
`CredentialScope.DisclosureWith`). The files are readable by every process of the jail's uid, as
the shared file is: the gate decides what each agent's **environment** carries, and an agent
started by another agent inherits that agent's environment, as any child does.

Three consequences to know:

- **The loopback credential services follow the selection** ([`OQ-CN7`](#oq-cn7),
  built). `aws-auth`'s adapter (`127.0.0.1:1461`, or a port the launch picked on a jail
  sharing its launcher's network namespace) starts only when some agent's selected provider
  declares the platform `aws-bedrock` (`-p bedrock`, a profile of your own over it, or a
  Bedrock provider of your own); a fresh launch that leaves it out says so, naming a profile
  that would start it. Its caller token is scoped: the only
  exported copy is `AWS_CONTAINER_AUTHORIZATION_TOKEN` in each selecting agent's env file,
  which the AWS SDK sends as `Authorization`, and the adapter refuses a request without it, so
  a bare shell or another agent is refused. The token is still a same-uid file read away:
  the agent's file and an unexported record in the shared file hold it. The wire bridge
  publishes a route only for a provider some agent's profile selects, but its caller token is
  shared, so any jail process can still use a published route.
- **Your own value beats a profile's composed one** ([`OQ-CN8`](#oq-cn8),
  built). The agent's launcher sources its file after the shell you typed the command in, so
  each composed value is written against that incoming environment: `ANTHROPIC_MODEL=x
  claude`, or `export ANTHROPIC_BASE_URL=…` before it, keeps your value. The profile's value
  still replaces an empty one and one yolo itself set elsewhere (the shared file, the
  container's frozen environment, another agent's file), so a stale inherited value does not
  win. A derive's tombstone removes only such a value, too. This is the per-agent file's rule.
  **It does not cover a provider variable** ([PP-D14](#PP-D14),
  ruled 2026-10-11): `CLAUDE_CODE_USE_BEDROCK`, `ANTHROPIC_BASE_URL` and the others claude's pack
  declares are always the profile's, at every notch, so `export ANTHROPIC_BASE_URL=…` before
  `claude` no longer wins. Set them through a profile
  ([provider keys](#provider-keys-the-selection-decides-them)).
  The host notch applies its composition over the shell it inherits, so there a profile's
  composed value replaces one your shell exports: your shell has no say over a name yolo
  composes, as the host's environment has none in a jail
  ([OQ-NC13](../plans/notch-convergence.md#7-decision-ledger), ruled 2026-10-05). The menu half of
[`OQ-CN4`](#oq-cn4) is each agent's own key:
opencode's derive writes `enabled_providers: [<selected provider>]` beside its selected model,
or every provider of its [active set](#an-active-set-several-profiles-for-one-agent), the primary
first;
claude's single `ANTHROPIC_BASE_URL` already reaches one provider per launch; pi's
<a id="pi-enabledmodels-is-a-shortlist"></a>`enabledModels` is a soft shortlist and restricts
nothing: it shapes pi's default model view, which Tab and `--model` escape and which fails open,
so for pi the only lever on what it can reach is the credential. For `openai-codex` pi gets no
`enabledModels` at all: its extension registers exactly
[the declared list](#the-openai-codex-model-list), so pi's view of that provider is the list
([ML-D2](../design/model-lists-and-pickers.md#ML-D2)).
- **When two of yolo's own sources set one variable, the most specific wins, at every notch.**
  The profile's value (what the agent's pack's env derive composes, the region fill included)
  beats an `env_sources` value, which beats a pack's `env`. An `env_sources` null removes a
  pack's value of that name, and at the host the shell's, but never the profile's, so a null
  cannot leave claude zai's key with no zai address. The host exec, a jail's shared and
  per-agent files and the macos-user session serialize one composition
  (`CredentialScope.EnvFor`, [OQ-NC12](../plans/notch-convergence.md#7-decision-ledger), ruled
  2026-10-05), so a name has one winner wherever the agent runs. A value meant to beat the
  profile has the per-command spelling above. In a jail, a name the agent and every other
  process get the same value for is left in the agent's process as the jail shell holds it, so
  an attach and a fresh launch agree. The three tables a launch composes (`YOLO_PROVIDERS`,
  `YOLO_PROFILES`, `YOLO_USE_PROFILES`) are written after that composition at every notch, so no
  `env_sources` value or null replaces or removes one.
- <a id="every-launch-names-what-it-shadowed"></a>**Every launch names what that order
  shadowed** ([OQ-NC12](../plans/notch-convergence.md#7-decision-ledger)'s disclosure,
  [NC-D73 to NC-D76](../plans/notch-convergence.md#NC-D73)). A source is *shadowed* when another
  of the three, higher in the order above, sets the same variable to something else. For each
  such variable a launch prints one line on stderr, naming the winning source and every losing
  one and never a value:

  ```text
  Shadowed ANTHROPIC_BASE_URL: the zai profile's value wins over your env_sources value, for claude
  Shadowed PI_TELEMETRY: your env_sources value wins over the pi pack's value
  ```

  A jail composes for every process at once, so a line that holds for one agent alone names it
  (`, for claude`), and one that holds for every process names none, or says `for every other
  process` beside an agent whose process differs. `yolo host -- <cmd>` composes for one program,
  so its lines name no process; `yolo host env` prints the same lines on stderr, never into the
  script. A `removal` is an `env_sources` null or a derive's tombstone. Nothing is printed when
  nothing is shadowed: one source per name, a loser that sets the same value, two packs' `env`
  of one name (their own order, [OQ-8](#pv-oq-8)), and the three tables above say nothing. Your
  shell at the host is no source of yolo's ([OQ-NC13](../plans/notch-convergence.md#7-decision-ledger)),
  so it never appears in a line. The line is a disclosure, which no flag hides
  ([OQ-RO3](report-tiers.md#why-its-this-way)). `yolo check` prints none: it runs no derive and
  sees no `-p`, so it cannot see a profile's half; where it predicts an override refusal, it names
  the same winning source.

### The two env sets: public and private

The same sets apply inside [setup-scoped env blocks](setup-scoped-env.md): class,
confinement and exact setup selectors choose operations without changing their public/private
membership. That reference owns ordering across config layers, explicit `env.layers`, inactive
file handling and the custom-selector boundary for nested launches. `yolo config-ref` lists
the public key forms, and `yolo host env --setup <host-setup>` selects the host diagnostic's setup.

**A value is a secret because the user declared it under `[env.secrets]`, and for no other
reason** (the owner, 2026-11-09: *"we keep the same thing right now for general safe environment
variables, and then if you want to have a secret … you need to move it to the private set"*).
Before this rule the gate withheld a dotenv value from the wrong agents only while some selected
pack's provider claimed its name: deselect the pack and the same key reached every process. No
name is written in two places, and no pack's presence or absence changes what a value is.

```toml
# ~/.config/yolo-jail/config.toml
packs = ["claude", "zai"]

[env]                                             # the public set: every process
files = ["~/.config/yolo-jail/defaults.env"]
set   = { DEBUG = "1" }
unset = ["HTTP_PROXY"]

[env.secrets]                                     # the private set: claimed names only
files = ["~/.config/yolo-jail/secrets.env"]
set   = { OPENROUTER_API_KEY = "sk-or-…" }
```

| Key | Public set `[env]` | Private set `[env.secrets]` |
| :--- | :--- | :--- |
| `files` | a list of dotenv paths | the same |
| `set` | an inline table of values | the same |
| `sources` | the ordered mixed list, kept for the legacy lowering | absent: the private set has no legacy spelling ([SE-D3](#SE-D3)) |
| `unset` | names to remove, from **both** sets ([SE-D4](#SE-D4)) | absent: a removal carries no value, so it has no set |
| scope | user and workspace | the same; a workspace file must lie inside the workspace ([SE-D5](#SE-D5)) |
| order | later wins within a set, with user layers before workspace layers; [setup selectors](setup-scoped-env.md#order-and-membership) run broadest to narrowest within each layer | the same, within the set |

The [setup-scoped env reference](setup-scoped-env.md) separates its verification from external
proxy/client integration.

Hydration keeps which set declared each value ([SE-D1](#SE-D1)), and the gate's table above
applies it. Three refusals stop a launch, an attach, `yolo check`, `yolo host --` and
`yolo host env` before anything is written, at every notch ([SE-D7](#SE-D7)); they are collected
and printed together ([SEP-D8](#SEP-D8)), and no `YOLO_ALLOW_*` variable or flag passes them
([SE-D10](#SE-D10)):

- **A provider's key in the public set** (`config.envsecretsrefusal.go`, `publicKeyRefusal`):

  ```text
  config.env.files: ZAI_API_KEY is set in your public environment ([env], from
  ~/.config/yolo-jail/defaults.env), and the zai provider this launch selects claims it as its key.
  A public value reaches every process in the jail, so a provider's key may not live there. Move it
  to the private set: yolo config secret ZAI_API_KEY --user
  ```

  Only a provider's claim refuses: a public name only an MCP server claims stays public
  ([SE-D15](#SE-D15)). On a legacy JSONC file, which has no private set, the remedy names
  `yolo config migrate` first ([SE-D6](#SE-D6), [SEP-D18](#SEP-D18)).
- **One name in both sets**, whatever claims it ([SE-D2](#SE-D2)): the refusal names both places and
  the `--drop` that keeps each copy.
- **One dotenv file listed in both sets**: one refusal for the file, naming
  `yolo config secret --dotenv <path>` or its `unsecret` mirror ([SEP-D17](#SEP-D17)).

**Two verbs move a name between the sets** ([SE-D9](#SE-D9), `internal/cli/configsecret.go`):
`yolo config secret <NAME>` and `yolo config unsecret <NAME>`, with `--user`, `--project`,
`--local` or `--file PATH` for the scope, or, with none, the one scope that holds the name
([SEP-D11](#SEP-D11)). An inline value moves to the other set's `set`; a dotenv line moves
verbatim to the first file the other set lists in that scope, created `0600` when missing
([SEP-D12](#SEP-D12)), and a scope listing no such file is refused naming the
`yolo config add env.secrets.files …` to run first ([SEP-D14](#SEP-D14)). `--drop` deletes the other
set's copy instead of moving one; `--dotenv <path>` moves a whole file's entry. The destination is
written before the source is removed, so a failure leaves two copies, never none
([SEP-D10](#SEP-D10)), and **neither verb prints a value**: one `moved NAME from <place> to <place>`
line ([SEP-D7](#SEP-D7)).

**Two lines join the disclosure**, names only ([SE-D11](#SE-D11)), on every launch and in
`yolo check` as WARN beside the refusals' FAIL ([SEP-D9](#SEP-D9)):

- A **private name nothing in this launch claims** reaches nobody and the launch starts
  ([OQ-SE1](#OQ-SE1)): `FOO_TOKEN: withheld from every process — nothing in this launch claims it.`
  followed by `To use it as cerebras's key: yolo pack add cerebras` when an unselected shipped pack
  claims the name, or else `If no provider or MCP server needs it, it belongs in the public set:
  yolo config unsecret FOO_TOKEN --user`.
- A **public name an unselected shipped pack's provider claims** keeps reaching every process, with
  one line naming `yolo config secret`. The shipped set words a line and never decides a reach, so a
  release that ships a new pack can add a line to a working launch, never refuse it
  ([SE-D8](#SE-D8)).

An MCP server's `requires_env` claims a private name for the agents whose config names that
server ([OQ-SE2](#OQ-SE2)), which are the bins of every selected program whose pack ships a
`derive.lua` ([SEP-D5](#SEP-D5)). A claimed name never reaches every process from config; the
per-launch `--with-credentials` grant is the one widening ([OQ-SE3](#OQ-SE3)). **A nested jail
carries no private set**: `InheritNested` drops every `secrets` subtree whole, including scoped
and layered ones. It also drops custom setup selectors with their non-inherited definitions
([nested env inheritance](setup-scoped-env.md#private-inheritance-and-inline-remedies)). A nested launch whose
agent needs a private key says it is *not carried into a nested jail* and names running that agent
from the jail the host launched ([SE-D16](#SE-D16)). There is no automatic migration: a user's
first launch that selects a provider whose key sits in `[env]` refuses with the move.

> [!WARNING]
> Widening the claims to every pack yolo ships, selected or not, looks like the fix and is the
> one rejected: it still guesses secrecy from a name list, a key for a provider yolo does not ship
> still goes everywhere, and a release would change who receives a value in launches that never
> selected the new pack. The shipped set is read only to word a line ([SE-D8](#SE-D8)).

**Not measured on a Mac.** The jail notch and `yolo host` were run on Linux only. macos-user and
Apple Container take the same gate call above the backend switch, read from the code, not run.
The witnesses, for a Mac session ([`mac-handoff`](../../.pi/skills/mac-handoff/SKILL.md) owns
the hand-off):

| Cell | Witness | Status |
| :--- | :--- | :--- |
| macos-user refuses a public provider key | `packs = ["zai"]`, `ZAI_API_KEY` under `[env] set`: `yolo -- true` exits non-zero naming `yolo config secret ZAI_API_KEY --user`, no value printed, no per-session env file written (stderr and an `ls` of the session directory) | UNMEASURED |
| Apple Container refuses the same | the same config on `apple-container-self`: the same refusal, and `<workspace>/.yolo/home/.config/yolo-agent-env/` gains no file | UNMEASURED |
| macos-user delivers a private key to its claimant only | the key under `[env.secrets] set` with `-p claude=zai`: claude's session file holds it, a bare `yolo -- env` does not | UNMEASURED |
| `integration/macosuserbridge_test.go` | darwin-only; skipped on Linux | UNMEASURED |

**Known gaps**, recorded by the build on 2026-11-09 and carried here unverified since:

- `yolo config secret` on a user file that spells `env = { set = {...} }` inline appends a
  `[env.secrets.set]` table and leaves invalid TOML, and a dotted key fails with a raw struct dump;
  the fix is in `configedit`.
- Inside a jail, `config.LocateEnvName` cannot see the user config, so the refusal's remedy names
  neither `--user` nor a `yolo host-run` line.
- Inline public `env.sources` values reach the assembled config copy unredacted; the redaction
  covers the private set only. This predates the two sets.

### The bedrock-key provider and the served-pointer rule

A Bedrock API key (`AWS_BEARER_TOKEN_BEDROCK`) or static IAM key pair is selected as a provider
named `bedrock-key` (`yolo -p bedrock-key`, or `yolo active-provider claude bedrock-key`), rather
than through a per-launch `--user-layer` file. `packs/bedrock/pack.toml` ships both `bedrock` and
`bedrock-key` together ([OQ-BK1](#OQ-BK1), [BK-D2](#BK-D2)): `bedrock-key` inherits `bedrock`'s
platform (`aws-bedrock`), region settings, models, default model and options, keeps its own
`bedrock-key-bridge` variant, and declares its own credential claims:

| Provider | Claims |
| :--- | :--- |
| `bedrock` | `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_PROFILE`, `AWS_CONTAINER_CREDENTIALS_FULL_URI` |
| `bedrock-key` | `AWS_BEARER_TOKEN_BEDROCK`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` |

**Selecting `bedrock` never uses the bearer** ([OQ-BK4](#OQ-BK4)): `AWS_BEARER_TOKEN_BEDROCK` is
not in `bedrock`'s claim list, so the credential gate withholds it from an agent on `bedrock` and
names it in the disclosure. There is no alias from `bedrock` to `bedrock-key` and no migration
path. `bedrock` still claims the static AWS key pair; when `aws-auth` is configured to serve its
pointer, delivering a static pair in the same launch is a certain override and refuses before the
session ([OQ-SSO8](agent-credentials.md#sso-decision-ledger)), whereas `bedrock-key` accepts
either the bearer or the static pair without claiming `AWS_PROFILE` or the pointer ([BK-D5](#BK-D5)).

**Where the key lives.** Put the key file in the user config's private set (`[env.secrets]`),
matching every other provider's key ([OQ-BK3](#OQ-BK3) / [BK-D6](#BK-D6)):

```console
yolo config add env.secrets.files '"~/.config/yolo-jail/bedrock-key.env"' --user
yolo -p bedrock-key
```

The credential gate delivers `AWS_BEARER_TOKEN_BEDROCK` only to agents whose selection resolves
to a claiming provider; on a `bedrock` (SSO) launch, the file is read and the bearer is withheld
from every process. Both pack-declared providers and user-declared `[providers]` entries resolve
through `-p` and `yolo active-provider` ([BK-D1](#BK-D1)). The legacy `--user-layer` recipe
carrying `[env] sources` and `[allow.aws-auth] profile = ""` is neither removed nor warned about
([BK-D7](#BK-D7)); `bedrock-key` makes both lines unnecessary.

**The served-pointer rule** ([OQ-BK2](#OQ-BK2), [BK-D3](#BK-D3)): a served (`served_by`) env
contribution whose platform gate fires for an agent reaches that agent only when a provider in
the agent's active set on that platform claims at least one variable the contribution sets
(`servedClaimed` inside `gateFiresFor`, `internal/packload/packload.go`). A provider that claims
nothing at all — a user's `platform = "aws-bedrock"` provider with no `api_key_env_name` where no
same-platform provider lists names — is not narrowed
(`TestAClaimlessBedrockProviderStillReceivesThePointer`). Because the rule lives in the shared
per-agent gate, container jails, `macos-user` and `yolo host` give one answer:

- No pointer reaches an agent on `bedrock-key`, so the override pre-flight has nothing to evaluate.
- When every Bedrock agent is on `bedrock-key`, the `aws-auth` daemon or doorway does not start
  ([CN-D22](#CN-D22)), and the not-started notice explains that no selected provider is on platform
  `"aws-bedrock"` and claims a variable its pointer sets.
- `[allow.aws-auth] profile` stays configured in user scope and is never emptied.
- No new provider key (`login = "none"` or `aws_auth = false`) expresses this: the gate reads the
  declared claims directly.

**One launch, one route; separate launches in one workspace** ([OQ-BK5](#OQ-BK5)). One launch may
not mix an agent on `bedrock` with one on `bedrock-key` (`-p claude=bedrock-key,codex=bedrock`):
the launch-wide override check refuses before starting, saying `One launch cannot mix them` and
naming `yolo -p bedrock-key` or `yolo -p bedrock` (never `profile = ""`). Separate launches in
the same workspace may each use a different route when their credential inputs do not conflict:
a shared bearer file works for both, whereas a shared static IAM key pair delivered beside an
active `aws-auth` pointer on `bedrock` refuses under
[OQ-SSO8](agent-credentials.md#sso-decision-ledger) with source-matched `[env.secrets].set` /
`.files` removal guidance (and redacted diffs on `yolo config set`/`unset`) beside
`yolo config set allow.aws-auth.profile "" --user`. Attaching into a running jail with the other
Bedrock provider is not promised: an attach composes against the daemons started at boot and
never starts one (`internal/cli/run/servedaddresses.go`).

| Situation | What the user sees (values are never printed, [BK-D4](#BK-D4)) |
| :--- | :--- |
| `-p bedrock-key` with no key file loaded | credential pre-flight refusal naming `AWS_BEARER_TOKEN_BEDROCK` and the sources consulted |
| bearer in `[env.secrets]`, `-p bedrock` (SSO) | launch runs on SSO; the bearer is withheld from every process and named in the disclosure |
| static key pair and an active `aws-auth` pointer in a `bedrock` launch | **refused** by the certain-override rule ([OQ-SSO8](agent-credentials.md#sso-decision-ledger)), naming the private source and `yolo config set allow.aws-auth.profile "" --user` |
| `-p claude=bedrock-key,codex=bedrock` in one launch | **refused** by the launch-wide override check; remedy says one launch cannot mix them and names `yolo -p bedrock-key` or `yolo -p bedrock` |
| `-p bedrock` with a bearer and no SSO credential | ordinary credential pre-flight refusal naming `bedrock`'s five claimed variables |

## The canonical wire_api vocabulary

Three names — `anthropic`, `openai-chat-completions`, `openai-responses` — deliberately
**nobody's dialect**, so a pass-through cannot work by accident ([OQ-PT1](#oq-pt1)). Pack authors write
canonical names; `KnownWireAPIs` in `internal/packdecl` is the single closed set, enforced at
manifest and config layers; a value outside it is refused on the authoring path and
dropped-and-reported across a version boundary (the tolerant skew path).

Each derive owns a **dialect map** translating canonical → its agent's spelling, every entry
carrying its provenance (source, version, date) — a dialect map with no provenance is the same
unverified assertion in a new location:

| Agent | canonical → dialect | Emits for unspeakable protocols |
| :--- | :--- | :--- |
| codex | `openai-responses` → `responses` (the only value codex accepts) | **no entry at all** |
| pi | `anthropic` → `anthropic-messages`; `openai-chat-completions` → `openai-completions`; `openai-responses` → `openai-responses` | no entry |
| opencode | no `wire_api`: the endpoint's key picks the SDK, `openai` → `@ai-sdk/openai-compatible` (chat completions), `openai-responses` → `@ai-sdk/openai` (Responses); `openai-codex` is never a row, its own `openai` client serves it | no entry |
| omp | the same three spellings as pi | no entry |
| claude | no config dialect; the env derive reads endpoints directly | composes nothing |
| copilot | `anthropic` → `COPILOT_PROVIDER_TYPE=anthropic`; `openai-chat-completions` → `TYPE=openai` + `COPILOT_PROVIDER_WIRE_API=completions`; `openai-responses` → `TYPE=openai` + `WIRE_API=responses` (provenance in the derive: copilot 1.0.48 help topic) | composes nothing — the one agent speaking both families; nothing only when the provider names no endpoint |

An endpoint that declares **no** `wire_api` gets the derive's own default — codex `responses`
(its only accepted value), pi `openai-completions` (a legal registry value; pi itself has no
default — an absent `api` is a composition error that deletes the provider from its model
list).

> [!WARNING]
> **Codex cannot reach z.ai's OpenAI route — record it, do not fix it.** z.ai's openai route
> serves chat completions only (measured: `/v4/responses` is 404 on both routes); codex speaks
> `responses` only. No `wire_api` value makes the pairing work, so the codex derive emits no
> zai entry rather than one that fails at first request. Do not "fix" this by restoring a chat
> spelling on the codex side — `chat` was removed from the product, and the canonical
> vocabulary exists precisely so this mistake is unrepresentable.

## Derives: the delivery mechanism

A **derive** is the one place a pack runs Lua — a sandboxed producer of config values (base,
table, string, math libraries only; no `os`, no `io`). Two registrations and one helper:

- `yolo.derive(agent, surface, fn)` — the file half. Runs in-jail at boot for each declared
  surface, returning that surface's computed layer.
- `yolo.env(agent, fn)` — the env half. Runs **host-side only**: its output crosses
  per-entry through the agent's own env file on the container backends
  ([the credential gate](#the-credential-gate)),
  `yolo host` has no jail at all, and the macos-user backend fixes its plan env before
  the bootstrap runs. One runner (`AgentEnv`) serves both notches — that shared
  implementation is what keeps `yolo -- claude` and `yolo host -- claude` composing the same
  environment. An in-jail env derive has no consumer and is never run.
- `yolo.model_for(alias[, provider])` — not a registration but the one helper: it resolves a
  model alias for the SELECTED provider (or, named, one entry of the agent's active set) and returns `"<provider>/<id>", "<id>"`, or `nil`. It never reads
  another provider's aliases. A missing [tier alias](#tier-aliases) is a warning at boot, never
  a refusal; any other missing name is `nil`, silently
  ([OQ-XM1](#oq-xm1),
  [XM-D1](#XM-D1)).

> [!WARNING]
> **The env half is not a surface, and the host render's key probe is not its seam.** A
> `yolo.env` producer is recorded under the agent name alone, in storage of its own, so a pack
> may declare a real surface named `env` without colliding with the environment composition —
> keying the producer as `(agent, "env")` makes that collision representable, which is the
> whole reason it is not keyed that way. The host notch needs a REAL invocation for the same
> reason: `hostTableKeys` probes each derive against a sentinel table for key NAMES only and
> deliberately passes no content (a jail's derived tables embed jail-absolute paths), so an env
> path built into the boot loop alone composes nothing for `yolo host`, which has no jail to
> boot.

The derive context (`DeriveCtx`) carries, among others: the live tables (`mcp_servers`,
`lsp_servers`, `providers`, and `use_profiles`, the folded CLI-keyed selection, which kept its
name when the config key became `profile`), `agent` and `surface`, `profile_name` (the profile
active at this agent's CLI name), `selected_provider` (the provider it resolves to),
`selected_platform` (that provider's [`platform`](#the-platform-what-service-a-provider-is), read
off its row in the table, "" when it declares none), `profile` (that profile's resolved options —
always a table, empty when no profile is active), `active_set`
([an active set](#an-active-set-several-profiles-for-one-agent)), `via_url`
([`via`](#routing-a-profile-through-the-bridge-via)), `enforce_models`
([model lists](#model-lists-shaped-by-packs)), and `tombstone`, the one spelling of a removal (a
Lua `nil` omits a key; it does not remove one). `buildDeriveCtxTable` in
`internal/agentcfg/luahook` is the full set. `mcp_servers` is the
one table filtered before a derive sees it: a server whose job the active authentication source
already performs is dropped. **Selection resolution is one rule**: the resolved `YOLO_PROFILES`
table (`ProviderFor`) feeds both the surface path and the env path —
never the pack manifests, never a Lua re-derivation. The env runner additionally builds a
**hydrated copy** of the providers table for the derive invocation only, `api_key` resolved
from the hydrated `env_sources` then the invoking environment. The hydrated copy is
per-invocation and never serialized; `YOLO_PROVIDERS` stays secret-free.

Errors are fatal at the boot step (`genStep` → the jail refuses to start) and refuse the
launch host-side. There is deliberately no second reporting channel.

> [!WARNING]
> **The `yolo.*` table is a host↔jail version boundary; a new function must be tolerated
> before it is called.** The host stages the `derive.lua` the in-jail entrypoint executes and
> the two halves deploy on different cadences, so a newer host stages a script calling a
> `yolo.*` member the running image never registered. The whole script runs in order to
> REGISTER its producers, which makes the blast radius the script rather than the call: adding
> `yolo.env` took down BOTH claude surfaces at boot on every pre-existing image, over a
> producer the entrypoint does not even invoke. So the two paths that render a surface — the
> jail's boot loop and `yolo check`'s dry run, sharing `deriveComputedLayer` — read an unknown
> `yolo.<name>` tolerantly and report it (`DeriveCtx.UnknownAPI`), while `AgentEnv` on the host
> refuses it: strict is the zero value, and tolerance is asked for only at the boundary that
> can name why.

> [!NOTE]
> **Retired 2026-09-05 — the credential no longer rides the argv.** The env derive's output
> used to cross as `-e ANTHROPIC_AUTH_TOKEN=<secret>`, visible in `ps` to anything on the
> host that could see the launcher's process; per-entry file delivery moved it into a 0600
> file, which since the credential gate is the selecting agent's own. The recorded trade-off — "an
> env var must reach the container somehow" — was true of the argv crossing and is not the
> only crossing: the live-mounted file reaches a running jail at least as well, and an
> attach reaches it ONLY that way.

<a id="selection-write-on-activation-never-on-absence"></a>

## Selection: write on activation, clear only what yolo wrote

An interactive in-agent model choice (pi's `/model`, opencode's picker) writes the SAME keys a
selection would. A render that re-asserts those keys every boot would silently revert the
user's choice on the next launch — the exact hazard the selection semantics refuse. So
selection keys ride a **reserved namespace** of the computed layer — `selection`, a flat map
of surface keys whose values are scalars or arrays of scalars — and the stateful render lifts it
onto the surface root with an edge-triggered apply (`ApplySelection`):

| Situation | What the render does |
| :--- | :--- |
| Key absent in the file, selection names it | **writes it** (activation) |
| File value equals what yolo last wrote, selection moved | **writes the new value** |
| File value differs from what yolo last wrote | **keeps the user's value** — yolo claims nothing |
| File value is the host layer's (equal to what your host config supplies, or unchanged since a render that took it from the host) | **writes the selection over it**: a host value is not an in-jail edit ([below](#a-selection-outranks-a-host-layer-value), [`OQ-SW1`](#oq-sw1)) |
| Nothing recorded for the key, file value equals the selection | **adopts it** as yolo's write — the upgrade path for a key that moved into the selection, such as pi's `enabledModels` |
| Selection stops naming the key, file still holds what yolo wrote | **clears it**, so the agent's default or the host layer applies ([below](#deselection-clear-what-yolo-wrote-keep-what-the-user-wrote), [`OQ-PSW2`](#oq-psw2)) |
| Selection stops naming the key, file value differs from what yolo wrote | **keeps the user's value** |

The baseline "what yolo last wrote" is the **selection record**: a per-surface sidecar, beside
the last-render state, holding the value yolo's selection mechanism last wrote for each key. It
is NOT the last render itself (a user edit is captured into the overlay and re-asserted by it,
so last-render converges to the file and would revert the user one boot later). Only the
selection mechanism writes it. A lost or corrupt record claims nothing — every key then reads as
the user's — which is the safe direction, and the re-arm path if a selection ever seems inert:
delete the key from the file once. Non-stateful surfaces drop the namespace with a warning; the
host render's key-probe never claims it.

An array compares by value and in order, so a reordered list is a user edit: pi starts a
session on the first entry of `enabledModels`.

> [!WARNING]
> **Selection values are scalars or arrays of scalars, never objects.** The host render
> discovers dynamic *table* keys by probing each derive with an empty selection, and claims
> every object-valued key as a table it writes wholesale. An object under the selection would
> read as such a table; a derive that gated a whole table on the selection would register no
> keys there and make the host deep-merge where the boot replaces. An array is a leaf to every
> reader, replaced whole and never merged into, so it carries neither risk. Catalog tables come
> from presence; selection values are scalars or arrays.

### Deselection: clear what yolo wrote, keep what the user wrote

**Deselection is a state, not the absence of one.** Without a clear, "no profile" would mean
"whatever the last profile left behind": run `yolo -p bedrock -- codex`, then `yolo -- codex`,
and codex would keep asking its default endpoint for the Bedrock model yolo wrote. That state is
reached by doing nothing, which is why it is the one that bites.

A key the selection stops naming is decided on its own, against the selection record:

| The key, no longer selected | What the render does |
| :--- | :--- |
| File value equals the record (**yolo's own value**, unedited) | **clears it** — lifts nothing for it — and **drops the key from the record** |
| File value differs from the record (the user changed it) | keeps it, lifting the current value |
| No record for the key (yolo never wrote it) | keeps it — yolo claims nothing |
| Key absent from the file | nothing to clear; the record entry is dropped |

- **Each key clears on its own.** A provider-and-model pair nobody touched clears as a pair,
  but if the user edited one half in the jail, that half stays and the untouched half clears.
- **Dropping the record entry is what makes the clear safe.** If yolo cleared the key and kept
  remembering the value, a user who later typed the same id by hand would lose it on the next
  deselect. After a clear yolo has no claim, the same rule as "a lost record claims nothing".
- **An emptied record removes its sidecar**, so a surface whose every key was cleared keeps no
  selection state at all.

**The clear works by omission, so what comes back is whatever sits underneath.** The render
rewrites the file from its layers every boot, so a key no layer asserts simply stops existing, or
falls through to a lower layer that still asserts it. A selected key never lingers in the
[captured overlay](config-migration-to-prism.md#vocabulary): the overlay is narrowed every boot
against the computed layer, which asserts the key while it is selected (`narrowOverlay`). So the
value a clear returns to is the host layer where the surface declares `readsHost` (pi's
`settings` and claude's `settings` do) and the host file sets the key, and otherwise the agent's
own default.

> [!WARNING]
> **Do not clear with a tombstone.** A tombstone in the computed layer deletes the key through
> every layer below it, the user's host file included, so "clear" would mean the agent's built-in
> default and never the host value. Because the next boot has no record left, the host value
> then comes back — the key flaps between two answers across two launches. Omission returns to the
> host value and holds it.

<a id="a-clear-holds-on-an-adopting-boot-too"></a>

**A clear holds on an adopting boot too.** An **adopting boot** is one whose `last_render`
sidecar is absent or does not decode, so the render seeds the captured overlay from the file on
disk ([adoption](config-migration-to-prism.md#adoption-what-the-first-migration-keeps)). That file
holds the very value being cleared, so adoption alone would re-capture yolo's own id as the user's,
the file would keep it, and with the record entry gone no later deselect could clear it. So the
render is handed the cleared keys (`StatefulInputs.SelectionCleared`) and removes them from the
captured overlay before narrowing it, on every boot (`dropSelectionCleared`):

- **On an adopting boot**, the cleared key leaves the file exactly as on any other boot.
- **A key the user changed** is not a clear, so it is kept as on any boot, and every other key the
  file holds is adopted as usual.
- **In steady state** the overlay never holds a selected key, so the step changes nothing unless a
  capture between boots left a stale value for it. The key then falls through to the host layer or
  the agent's default, never to that capture.

The failure this closes was reproduced through the boot render at `ca86d945` (pi, a selection
written, `last_render` deleted, then two deselects: both keys survived both). Both ways a boot
adopts, sidecar absent and sidecar undecodable, are now pinned through the same render
(`selectionadoptclear_test.go`).

<a id="where-a-clear-is-recorded"></a>

**Where a clear is recorded** ([`OQ-PSW4`](#oq-psw4)). Each cleared key whose value left the file
is one line in the jail's `boot.log` and nothing on the terminal. The line names the agent, surface and key, and the
value it held, which is safe to print because a selection key carries a provider or model choice
and never a credential. A kept user edit records nothing. The clear is decided once
(`ApplySelectionReport`, the one implementation of the arm, which `ApplySelection` and
`ApplySelectionOver` wrap) and handed to the render. The line is printed after the render writes
the file, from the render's own report of which cleared values left it
(`StatefulOutput.SelectionCleared`), so the log and the file cannot disagree. A clear the file
still shows, because the host layer supplies the very value yolo wrote, records nothing. The host notch
runs the same apply, but it has no boot log, so a clear there is recorded nowhere. Under
`YOLO_JAIL_DIAG=1` ([DB-D1](diagnostics-past-the-boundary.md#DB-D1) /
[`OQ-DB1`](diagnostics-past-the-boundary.md#oq-db1), designer decision), `noteSelectionClears`
echoes each cleared key to stderr as well as `boot.log`.

> [!IMPORTANT]
> **Claude's saved `model` is written once per provider change, and cleared like any selection.**
> The `model` key of `~/.claude/settings.json` is the `/model` choice claude starts on. When the
> selected provider changes, the claude settings derive writes it through the selection namespace:
> the previous model's equivalent on the new provider, matched by claude's tier word (`opus`,
> `sonnet`, `haiku`), else the new provider's default
> ([OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3),
> [MM-D43](../design/model-lists-and-pickers.md#MM-D43)). The selection carries a **trigger** (a
> term coined in `agentcfg.SelectionTriggerKey`: the value whose change, and only whose change,
> makes the selection a new choice): the provider, whether claude reaches it through the wire
> bridge, and the profile's `model` and `pin_model`
> ([MM-D44](../design/model-lists-and-pickers.md#MM-D44)). So while those stay the same a
> `/model` pick of yours stands, and so does choosing claude's Default, which removes the key. A
> launch with no recorded trigger, the first after an upgrade included, reads as a change. On
> every change a value valid on the new route is its own equivalent, kept with its version and
> `[1m]`: a Bedrock id or tier name on claude's own Bedrock client, a typed id on a gateway such
> as z.ai, a claude id such as `claude-opus-5-5[1m]` on claude's own login, so a value your host
> `settings.json` supplies stands, at a jail and at `yolo host apply`. Only a value the new route
> cannot call is replaced: by its tier equivalent, else the provider's default, and where there
> is neither the key is removed, your own value included, so claude uses its own default. A
> Bedrock-only id you picked also leaves with Bedrock through the provider keys. No per-launch `ANTHROPIC_MODEL` competes with the saved value any more; it is set only on
> a profile's `pin_model` opt-in. The per-tier variables are process environment rebuilt on every
> launch, so a deselect simply stops emitting them, except on claude's own Bedrock client, where
> the tiers a list names by alias (and every tier under an `only`) are also written into
> `settings.json`'s `env` block beside `CLAUDE_CODE_USE_BEDROCK`, so a bare `claude` keeps them;
> off Bedrock the provider keys drop those. The picker keys in `claude/settings`
> (`availableModels`, `modelPicker`) are ordinary computed keys, re-asserted every boot, and leave
> with the profile for the same reason. At `yolo host apply`, whose `rmw` write re-reads your real
> file, a computed key the derive stops asserting leaves by the computed-leaf clear
> ([HC-D25](host-agent-environment.md#HC-D25)) rather than by omission: claude's Bedrock
> switch is the case that matters, since the host leaves the `codex` profile out of claude's file.

### A selection outranks a host-layer value

pi's `settings.json` is a stateful surface with a host layer, so after one launch the value the
user's **host** `~/.pi/agent/settings.json` supplies sits in the jail's own file. Read naively,
that is a value with no record, which the rule above treats as an in-jail edit to keep. That
reading made `-p` inert for pi for every user whose host config names a model. The layer order
was never the problem: a selection lifts onto the computed layer, which outranks the host layer.
The edge trigger in front of it had the provenance wrong.

So a file value is **the host's** (`HostOwnedKeys`), and a selection writes over it
(`ApplySelectionOver`), when it either:

- equals what the host layer supplies now, or
- is unchanged since the previous render **and** that render's provenance record names the host
  layer as the key's winner — a host value an earlier launch rendered, whose source has since
  moved on the host.

An in-jail edit matches neither: it differs from the host value and from the previous render.
An edit that happens to equal the host value is indistinguishable from it, and treating it as
the host's is harmless. The check runs only when a selection exists, because it decides
activation and never a clear. Together with omission it gives pi a full cycle. A selection
writes over the host value, a deselect clears yolo's write so the host value comes back, and
the next selection writes over it again.

### Selecting `openai-codex` for codex

`openai-codex` is the subscription provider the `codex-auth` pack ships — codex's own
first-party ChatGPT login, backed by the host's `openai-auth` broker — and codex's derive treats
it differently from every other provider:

- **No catalog row.** The derive excludes `openai-codex` from `model_providers` by name, because
  codex implements it natively; a third-party row for it would point codex at the endpoint as if
  it were someone else's API.
- **The selection is `model` alone, never `model_provider`**, so codex runs on its own login. The
  value is the profile's `model` option as written, not an alias looked up in a `models` map,
  and the first id of [the declared list](#the-openai-codex-model-list) when the profile names
  none or names `default`. With that list emptied it writes no `model`, and codex starts on its
  own default.
- **A switch from a third-party provider clears the stale `model_provider`.** The selection stops
  naming that key, so the per-key rule above clears the value yolo wrote for the previous
  provider. Nothing special-cases it.

codex's pack declares `openai-responses` among the protocols its program speaks, which is the
protocol the `openai-codex` entry serves, so pointing codex at it resolves like any other pairing
([`protocol-resolution.md`](protocol-resolution.md)).

### Selecting `openai-codex` for opencode

opencode has its own ChatGPT-subscription client: its built-in `openai` provider, which its
built-in ChatGPT login puts on the subscription whenever an `oauth` credential is stored under
`openai` (read from opencode 1.18.34, never run). The `codex` profile over `openai-codex` is
`packs/codex-auth`'s, the one profile every agent selects it by, and opencode's derive treats the
provider by name, as codex's and pi's do ([OQ-1](#bi-oq-1), [OQ-2](#bi-oq-2)):

- **No yolo row for `openai-codex`**, a via row included. A row would put opencode on another SDK
  and address in place of its own client.
- **opencode's own `openai` row carries the list**: each entry of
  [the declared list](#the-openai-codex-model-list) by its id with its name and window, a `[1m]`
  variant naming its base as the model id opencode sends, and, while the profile's
  `enforce_models` is on, a `whitelist` of exactly those ids. It names no `npm` and no `baseURL`.
  Its `apiKey` is a literal non-key, so opencode never sends a subscription request to the metered
  platform API on an `OPENAI_API_KEY` from the environment when no login is stored; the variable
  stays in the environment for the tools opencode runs.
- **The selection** is `model` and `small_model` `openai/<id>`, the profile's `model` or the first
  listed id, and `enabled_providers` naming `openai`. A later entry of an
  [active set](#an-active-set-several-profiles-for-one-agent) adds the row and `openai` to
  `enabled_providers`.
- **The login is the shared one** ([`agent-credentials.md`'s OpenAI service](agent-credentials.md#the-openai-subscription-credential-service)). The
  env derive emits `YOLO_AUTH_PRELAUNCH_OPENCODE_FLAG=--opencode-auth` and
  `YOLO_AUTH_PRELAUNCH_OPENCODE_PATH=.local/share/opencode/auth.json` whenever `openai-codex` is in
  opencode's active set (keyed on the provider, as pi's are). In a jail the launcher writes the
  broker's view there under `openai`, merged beside the other providers' logins: the access token
  and the generation marker `yolo-broker:<n>` as the refresh value, never the refresh token.
  `openai` is also where opencode files its own ChatGPT login and an OpenAI API key, so the view
  replaces either one, and the launch names what it replaced and where. At the host
  (`yolo host -p codex -- opencode`) yolo writes no view into the user's own store: the launch hands
  opencode the broker's host socket instead, and the shared login is the "ChatGPT Plus/Pro (yolo
  shared login)" method of opencode's `/connect` for OpenAI, beside its API-key method. Until the
  store holds that view, the launch says so: opencode runs on its own ChatGPT login, or, with
  none, on the non-key above, and its requests fail.
- **yolo's plugin serves every request.** packs/opencode delivers
  `~/.config/opencode/plugins/yolo-openai-auth.js`, which opencode loads after its own plugins. On
  yolo's credential its `fetch` replaces opencode's own ChatGPT fetch: it asks the broker for the
  access token (again only within five minutes of its expiry), sends it with the account id to the
  subscription's Responses endpoint, and never refreshes the token itself. opencode's own fetch
  would refresh against a hard-coded `auth.openai.com` and keep the refresh token it got back,
  which neither config nor environment can redirect. On any other credential, and with neither
  yolo's credential nor `yolo host`'s socket, the plugin registers nothing, and opencode's own
  OpenAI login, its methods and its fetch are opencode's.

Limits: the view is written where opencode reads its auth store with `XDG_DATA_HOME` unset, which
yolo does not set; an `XDG_DATA_HOME` of your own moves opencode's store away from the view. The
plugin requires opencode to keep its loading order (its plugins first, then a config-directory
plugin, the later auth loader's `fetch` winning); if it does not load, opencode's own fetch sends
the generation marker, which is no credential, to `auth.openai.com` once the stored token
expires, and the request fails.

### The `openai-codex` model list

The subscription's models are declared once, on the `openai-codex` provider the `codex-auth`
pack ships, and every agent that can use the provider renders that one list
([ML-D1](../design/model-lists-and-pickers.md#ML-D1)):

- **claude** offers exactly the list in its picker and, while the profile's `enforce_models` is
  on (the default), allows nothing else. Every tier (opus, sonnet, haiku, fable) is pinned to the
  profile's `model` or the first id, so claude's Default row and its background requests use a
  listed model. The start model is pinned only when the profile sets `pin_model: "true"`, since
  claude returns to a pinned start at every launch, over a model chosen with `/model`
  ([MM-D3](../design/model-lists-and-pickers.md#MM-D3));
- **codex** starts on the profile's `model` or the first id, and its `/model` menu is exactly the
  list: the launcher writes codex's own catalog entries for the listed ids, in the list's order,
  to `~/.codex/yolo-model-menu.json` before it execs codex, and hands codex the file with
  `-c model_catalog_json=…` ([MM-D9](../design/model-lists-and-pickers.md#MM-D9),
  [MM-D22](../design/model-lists-and-pickers.md#MM-D22)). An id codex's catalog lacks is left
  out with a warning, and with none left codex keeps its own menu. `yolo host -- codex` runs the
  same step, over a list it composes for its own launch, with the menu kept under
  `~/.local/share/yolo-jail/model-menus/` for as long as a codex reading it runs and never in
  `~/.codex` ([MM-D24](../design/model-lists-and-pickers.md#MM-D24) to
  [MM-D28](../design/model-lists-and-pickers.md#MM-D28)). A host `-p` moves codex onto its
  provider for that launch: `yolo host -p codex -- codex` hands codex `-c model_provider="openai"`
  and `-c model="<id>"` right after `codex`, and a `-p` over another provider hands that
  provider's selection and its `model_providers` row the same way, so your own later `-c` still
  wins and `~/.codex/config.toml` is never written. The menu follows the provider the `-p`
  moved codex onto. With no `-p`, codex starts on what `yolo host apply` wrote into its config for
  the configured profile ([MM-D30](../design/model-lists-and-pickers.md#MM-D30), which decided
  [OQ-MM5](../design/model-lists-and-pickers.md#16-decision-ledger));
- **pi**'s extension registers exactly the list for `openai-codex`, read from a file yolo writes
  at every jail boot, with the cost, thinking and image facts taken from pi's own catalog. pi gets
  no model scope for it, and its sub-agents may use only the listed ids. A listed model pi's
  catalog does not know registers text-only, with no thinking levels, and pi warns once when
  that happens ([ML-D7](../design/model-lists-and-pickers.md#ML-D7)). While the `enforce_models`
  of the profile that governs `openai-codex` is on, as it is by default and with no profile
  selected, a model outside the list typed with `--model` ends its turn with an error naming the
  list and the switch ([MM-D23](../design/model-lists-and-pickers.md#MM-D23)). A session saved on
  such a model never reaches that error: pi cannot restore a model the list does not register, so
  it says so and resumes on another model. On the host,
  `yolo host apply` writes the same list into that file, from the provider table it composes at
  user scope ([OQ-HC1](host-agent-environment.md#oq-hc1), which superseded
  [ML-D8](../design/model-lists-and-pickers.md#ML-D8)), with the switch of the profile the
  config's `profile` names for pi. A launch's `-p` does not change that file
  ([OQ-HC3](host-agent-environment.md#oq-hc3)): `yolo host -p <profile> -- pi` hands pi the list
  composed for its own `-p` in `YOLO_PI_OPENAI_CODEX_MODELS`, which the extension reads before the
  file, beside `--provider`, `--model` and `--models` for the session itself, so it refuses or not
  as the `-p`'s profile says ([MM-D30](../design/model-lists-and-pickers.md#MM-D30));
- **opencode** carries the list as rows of its own `openai` provider, a `[1m]` variant naming its
  base as the model it sends, and its menu is exactly the list while the profile's
  `enforce_models` is on, through the `whitelist` that also refuses any other model; off, the rows
  only add names and windows beside opencode's own catalog
  ([above](#selecting-openai-codex-for-opencode), [MM-D7](../design/model-lists-and-pickers.md#MM-D7)).

A declared model that has a 1M-context variant lists it right after itself, as `<id>[1m]`. The
suffix is the clients' spelling for the long-context request, and each strips it before the
model id reaches the service (opencode's row maps it to the base id instead).

To change the list, override the provider's `models` in your config, the same per-field merge
every shipped provider takes. A `null` removes a model, and a new alias adds one after the
declared ones, with no 1M variant:

```jsonc
{
  "providers": {
    "openai-codex": { "models": { "gpt-5.6-sol": "gpt-5.6-sol", "gpt-6-luna": null } }
  }
}
```

Removing the first model moves every agent's default to the next one.

A second alias for a model already in the list, such as `"default": "gpt-6.1-sol"`, adds no row
and changes nothing: each model is listed once, with the facts of the alias spelled the same as
its id. Another alias naming it only fills in a fact that one lacks, such as a `name` for a model
you added.

## Per-agent delivery

What each agent actually receives, from one composed table and one selection:

| Agent | Catalog | Selection |
| :--- | :--- | :--- |
| codex | `~/.codex/config.toml` `[model_providers.<id>]` (TOML); never a row for `openai-codex` | top-level `model_provider` + `model`; `model` alone for `openai-codex` ([above](#selecting-openai-codex-for-codex)) |
| pi | `~/.pi/agent/models.json` `providers.<id>` (JSON; credential as `apiKey: "${VAR}"` config-value syntax); never a row for `openai-codex`, whose models the extension registers from [the declared list](#the-openai-codex-model-list) | `~/.pi/agent/settings.json` `defaultProvider` + `defaultModel` (a pair of bare ids), and `enabledModels` (the scoped list, default first), which is not written for `openai-codex`. Also, for every provider, pi-subagents' `subagents` block: `defaultModel` as `<provider>/<id>` (the same model), and `modelScope` `{enforce, strict, allow}` over the provider's configured ids when an `only` narrowed them (and on `openai-codex`), else `<provider>/*` ([OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3)), so a child agent never crosses providers ([XM-D3](#XM-D3), [XM-D4](#XM-D4)). For an [active set](#an-active-set-several-profiles-for-one-agent) the pair stays the primary's, `enabledModels` is each entry's run in set order, each led by its own default (an `openai-codex` entry adds its declared base ids, never a `[1m]` variant, since `enabledModels` are minimatch patterns), and `modelScope.allow` is the union, so a child may use any listed provider and none other; each entry's profile options reach its own catalog row, and the OpenAI login pre-launches when any entry is `openai-codex` |
| opencode | `~/.config/opencode/opencode.json` `provider.<id>` — `baseURL`/`apiKey` live UNDER `options`; `npm` `@ai-sdk/openai-compatible` for an `openai` endpoint, `@ai-sdk/openai` for an `openai-responses` one; never a row for `openai-codex`, whose list rides opencode's own `openai` row ([above](#selecting-openai-codex-for-opencode)) | top-level `model = "<provider>/<model>"` and `small_model`, written only when a model resolves, and `enabled_providers` naming the selected provider whether or not one does, so opencode on a provider that declares no models chooses among that provider's own ([AP-D17](#AP-D17)). For an [active set](#an-active-set-several-profiles-for-one-agent) `model` and `small_model` stay the primary's and `enabled_providers` names every entry in set order, a Bedrock entry as `amazon-bedrock` wherever it sits and an entry whose provider names no endpoint by that provider's name, which must be opencode's own id for it (`anthropic`), since yolo writes such an entry no row; opencode reads that key as a filter ("When set, ONLY these providers will be enabled", its 1.18.32 schema), so the order states the set and does not order opencode's menu. Each entry's own `enforce_models` decides the `whitelist` on its provider's row. A model picked in opencode lasts for that run of it: the `model` yolo writes outranks opencode's saved recent picks at its next start ([AP-D15](#AP-D15)) |
| omp | `~/.oh-omp/agent/models.yml` `providers.<id>` (YAML; credential as the provider's env-var NAME, which oh-omp resolves before treating it as a literal) | **no start model** — the derive writes a catalog, so a selected profile makes the provider *available* and the user chooses it inside the agent. Under an `only`, `~/.oh-omp/agent/config.yml` `enabledModels` scopes the narrowed list, default first ([MM-D8](../design/model-lists-and-pickers.md#MM-D8)). For an [active set](#an-active-set-several-profiles-for-one-agent) each entry's key reaches oh-omp, and once any entry is narrowed the scope holds every entry in set order: a narrowed entry's run, default first, and `<provider>/**` for any other (a globstar: oh-omp matches the scope with Bun.Glob, whose `*` stops at `/`), since oh-omp's selector shows nothing outside a scope; with none narrowed nothing is written, as for one profile ([AP-D18](#AP-D18)) |
| copilot | in a jail, for a provider whose list names a model, `providers.json`: an [agent file](pack-system.md#agent_files) beside copilot's env file, `~/.config/yolo-agent-env/copilot.providers.json`, which copilot reads from `COPILOT_PROVIDERS_CONFIG`. One provider and a row per entry of the list, its key as literal text; GitHub's own models appear beside it ([MM-D31](../design/model-lists-and-pickers.md#MM-D31)) | process env from the copilot pack's env derive: `COPILOT_PROVIDER_BASE_URL` (the sole activation gate), `COPILOT_PROVIDER_TYPE`, `COPILOT_PROVIDER_WIRE_API` (openai type only), `COPILOT_MODEL` (required — a provider with no resolvable alias composes nothing at all; `<provider>/<id>` where the file is written), `COPILOT_PROVIDER_API_KEY` (a placeholder for a keyless loopback endpoint), `COPILOT_PROVIDER_MAX_PROMPT_TOKENS` ← the provider's `context_window` option. The file, once it declares anything, replaces these `COPILOT_PROVIDER_*` variables; at `yolo host`, which writes no agent file, they are copilot's one model |
| claude | no catalog (claude has no provider directory) | process env from the claude pack's env derive: the address and credential for the provider's `anthropic` endpoint (`ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN` — a dummy token on a routed launch that has no key, so claude never falls back to the user's own subscription login), `AWS_REGION` from the provider's `region`, one model id per claude tier resolved from the provider's aliases (the selected one from the profile's `model` option; on a Bedrock provider only from its Anthropic entries, and none unless named, [the shipped Bedrock provider](#the-shipped-bedrock-provider)), and knobs composed from provider options (the context window, request and stream timeouts). Claude's `[1m]` suffix is appended to every model id when the `context_window` option is at least one million — it is Claude Code's client syntax for the context-1m beta, stripped before the wire — and non-essential traffic is disabled on any routed launch. The exact variable set is the derive's, in `packs/claude/derive.lua` |

A Bedrock provider is the exception for codex, opencode and pi: it gets no row of this table's
shape, but the agent's built-in Bedrock provider ([the shipped Bedrock provider](#the-shipped-bedrock-provider)).

<a id="a-provider-the-agent-has-built-in"></a>**A provider the agent has built in** is the normative
rule for providers an agent ships its own client and model list for
([OQ-3](#bi-oq-3), ruled 2026-10-05;
[built-in provider reachability and model-name rulings](#the-built-in-provider-reachability-and-model-name-rulings),
built 2026-12-02, [OQ-PR5](#oq-pr5)):
yolo writes no catalog row over a built-in provider, and the agent uses its own client, address and
model list. Each agent pack declares the names in its program's `built_in_providers`
([`pack-system.md#built_in_providers`](pack-system.md#built_in_providers);
`internal/packdecl/builtinproviders.go`), and core reads that one declaration everywhere
([BI-D3](#BI-D3), amended):

- **Core reader set:** every derive's `ctx.built_in_providers` (`packload.BuiltInProvidersFor`),
  the protocol gate (`packload.refuseUnspeakableProvider` and `agentConsumesProvider`), the
  launch's profile line (`packload.profileReach`), the agent's environment
  (`packload.BuiltInKeyVars` and `packload.RunsOwnList`), the via gate
  (`wirebridged.ViaRouteGate`), model references (`internal/packload/modelreferences.go`), and
  `yolo check`'s model-list check (`internal/cli/check/modellists.go`).
- **Reachability without a provider-table row ([OQ-PR1](#oq-pr1),
  [PR-D1](#PR-D1)):** a declared profile naming
  any provider in `built_in_providers.names` or `built_in_providers.plans` passes
  `refuseUnspeakableProvider` even when the composed `providers` table does not hold that provider
  (and without demanding a protocol pairing on endpoints the derive does not use). An undeclared
  selection still refuses earlier (`UndeclaredProfileHelp`,
  [OQ-PE4](#OQ-PE4)). A stale `built_in_providers.names` list
  therefore decides **selectability** as well as shadowing
  ([R3](#bi-r3), amended).
- **Endpoint-less credential notice ([OQ-PR4](#oq-pr4)):**
  for a table-absent or endpoint-less built-in provider that declares no credential in yolo's
  provider table, `profileReach` checks `BuiltInProviderFor` before returning on an absent entry,
  prints the routing line, and emits a note stating that nothing this launch configures delivers a
  credential to it (the agent relies on its own login or variable, and the first request will fail
  if none is present).
- **No row**, a via row included, so a profile's `via` re-points nothing for that agent, and the
  launch says so.
- **The selection names the agent's own id**, and from yolo's list only the profile's `model`
  option, taken as the agent's own id: pi gets that pair and `enabledModels` of `<id>/**` (a globstar, because pi matches
  `enabledModels` with minimatch, whose `*` stops at `/`, and ids such as OpenRouter's are
  `vendor/model`), opencode
  `model` and `enabled_providers`, codex its native `model_provider` with a literal non-default
  profile model ([BI-D9](#BI-D9)), oh-omp nothing. No `YOLO_MODEL_<ROLE>` is composed for it.
- **A plan the agent serves under another name** is the pack's `plans` entry: opencode serves
  yolo's zai, the coding plan, as its own `zai-coding-plan` (its own `zai` is the metered API), and
  that provider reads `ZHIPU_API_KEY`, so the launch delivers zai's key to opencode under that
  name too. Every `plans` entry must resolve to a concrete provider (`null` / `"off"` is removed,
  [OQ-PR3](#oq-pr3)).
- **A plan the agent has no provider of its own for (`built_in_providers.unserved`;
  [PR-D2](#PR-D2))** is a **fatal launch
  refusal** in `refuseUnspeakableProvider` (`UnservedBuiltInProviderError`), naming the agent,
  provider, why (the agent's built-in provider of that name serves a different plan and yolo does
  not shadow built-in providers), and the next step (`-p <agent>=<name>` or `-p <agent>=`). No
  shipped pack populates `unserved`.
- **A key you re-point still reaches the agent's own client**: that client reads the variable the
  shipped provider declares, so with `providers.openrouter.api_key_env_name = "OR_KEY"` the launch
  delivers the key to pi, oh-omp and opencode as `OPENROUTER_API_KEY` too. A literal `api_key` or
  `options.api_key` reaches no client, since only the row carried it, and the profile line warns
  and names the fix: put the key in a variable named under `api_key_env_name`.
- **`openai-codex` on pi, opencode and codex keeps yolo's list**: all three run it on their own
  client (codex and opencode mapping `openai-codex` to native `openai`) and on the one list
  `packs/codex-auth` declares ([ML-D1](../design/model-lists-and-pickers.md#ML-D1)), which their
  packs say with `yolo_lists` ([BI-D9](#BI-D9), [BI-D11](#BI-D11)), so its `YOLO_MODEL_<ROLE>`
  tiers are composed and the profile line names its `openai-responses` endpoint. oh-omp runs it on
  its own list.
- **`github-copilot` is the provider of the `copilot-auth` pack, whose profile is `copilot`, and
  `copilot` brings it** ([BI-D14](#BI-D14),
  [OQ-PE3](#OQ-PE3)). Selecting the `copilot` pack
  brings `packs/copilot-auth` by an unconditional `needs`; selecting it without `copilot`,
  beside pi, is enough for `-p pi=copilot`, or beside Bedrock for
  `"profile": {"pi": ["bedrock", "copilot"]}`, whose scoped list and pi-subagents scope
  then hold `github-copilot/**` and `github-copilot/*` beside Bedrock's. With pi selected and
  neither pack, `copilot` is undeclared, and the refusal names adding the pack; the former
  profile name `github-copilot` is refused naming `copilot`. The provider names no endpoint and
  no key: `packs/copilot-auth` owns the `copilot-auth-broker` loophole (managed on the host via
  `yolo copilot-auth <login|import|status|logout>`) and declares a conditional
  `needs = [{ pack = "wire-bridge", when_bins = ["pi"] }]`. When `pi` is selected alongside
  `copilot-auth`, `wire-bridge` serves `/provider/github-copilot/<subpath>` on `via_address`
  backed by `copilot-auth-broker`, and `pi`'s `yolo-copilot-auth.js` extension routes
  `github-copilot` there so the long-lived GitHub token never enters the jail. It names the
  platform `github-copilot`, so opencode and oh-omp, which have it built in, run it on their
  own clients; the Copilot CLI runs it on its own GitHub login, since its pack needs a pack that
  ships a provider of that platform; and for an agent with no client of its own (claude, codex)
  a bare `-p copilot` reaches nothing, which the launch's profile line says with the `-p <agent>=`
  next step.

A list a `models` contribution narrows with `only` still narrows such a provider, through the
channel each agent has for a list and never a catalog row: pi's extension registration, oh-omp's
scope, and opencode's `whitelist` alone ([BI-D15](#BI-D15) /
[OQ-4](#bi-oq-4), settled as a designer decision reversible by
the owner). Likewise, a display `name` declared on a built-in provider's model entry rides each
agent's list/override channel **without** requiring `models_only` or routing/compat facts
([OQ-MN2](#oq-mn2), amending
[MM-D7](../design/model-lists-and-pickers.md#MM-D7)): pi registers the named entries in
`pi/model-lists` with `keep_catalog: true` (keeping pi's full built-in catalog intact), and
opencode writes `provider.<own.id>.models.<id>.name` with no `npm`, `options`, or `whitelist`.

The spellings are facts about each agent, source-verified and carried as provenance comments
in the derives (pi 0.84.4's settings-manager keys and its ten-id api registry; opencode's
first-slash model format and options nesting; codex's binary-verified `responses`-only). The
model a selection names is resolved IN THE DERIVE — alias = the profile's `model` option or
`default`, then the provider's `models` map. Core decides no model: `yolo.model_for` only looks
an alias up for the provider the derive was handed.

### Provider reach: which agents a provider can reach at all

**Provider reach** *(a term this reference coins)* is the question of which agent CLIs a given
provider can drive. It sits one level below the delivery table above, which is about the channel
(a catalog file, a selection key, a process environment) and assumes the pairing is possible.
Reach is decided by **wire protocol**. A derive translates config *dialects*, turning one
canonical declaration into whatever spelling an agent's own file wants. It cannot translate a
wire protocol, which is a property of the bytes on the connection. So when an agent and a
provider share no protocol, there are two honest answers: a translator
([`wire-bridge.md`](wire-bridge.md)), or the record that the pairing is unreachable. The pairing
itself is resolved, and an impossible one refused, above the derive
([`protocol-resolution.md`](protocol-resolution.md)).

| Agent | How a provider reaches it | Can ride a chat-completions-only provider |
| :--- | :--- | :--- |
| pi | catalog derive + selection keys | **yes**, natively |
| opencode | catalog derive + selection key | **yes**, natively |
| copilot | env derive only: its BYOK has no config file ([below](#copilots-byok-contract)) | **yes**, natively, and through the bridge when the provider's composed entry carries an `anthropic` endpoint ([D-3](#reach-d-3)) |
| oh-omp | catalog derive, **no start model** | **catalog only**: it gets the provider row, and the user chooses it inside the agent |
| claude | env derive only | **only through the wire bridge**: claude speaks Anthropic Messages, so a provider with no `anthropic` endpoint has nothing to point `ANTHROPIC_BASE_URL` at |
| codex | catalog derive + selection keys | **no, and no bridge helps**: codex speaks OpenAI Responses only. Both of the bridge's translating routes take Anthropic Messages in (to chat completions, and to the Codex Responses service), and its [via route](wire-bridge.md#the-via-route--one-route-per-agent-under-agentname) passes codex's own Responses traffic through untranslated, so nothing turns Responses into chat completions |
| agy | nothing | **no, and nothing can** (below) |
| muse-code | nothing | **no**: it runs on its own Muse subscription login and declares no wire protocol, so no provider pairs with it (`packs/muse-code/pack.toml`) |

The catalog-derive rows describe a provider the agent has no provider of its own for. A provider
the agent has built in gets no row ([above](#a-provider-the-agent-has-built-in)): cerebras and
zai are both built in for pi, oh-omp and opencode, so each runs them on its own client and list.

The derive's gate is **the provider's URL for the protocol that agent resolves**, never an
entry-level address. Gating on one address silently dropped an `endpoints`-only provider from
every catalog. The reason a provider gets no row differs per agent: for codex it is
**incapacity** (its dialect map has no `anthropic` row); for pi it is **resolution** (pi speaks
the anthropic protocol, but resolves the `openai` endpoint key, so an anthropic-only provider
gives it no row); opencode consumes no `wire_api`, so for it the resolution key is the whole
story ([OQ-Z6](#oq-z6)).

Three rules every provider derive keeps:

- **Model ids are wire-true.** An alias is a local nickname for an id the provider itself
  recognizes, and the id is sent verbatim, so an alias that is not the provider's own spelling
  is a wire error waiting to happen.
- **A derive composes nothing rather than half-arming an agent.** Where an agent would refuse,
  or would silently talk to the wrong host, the producer returns an empty table: a partially
  composed provider environment is worse than none.
- **A credential travels with the address it was minted for, or not at all.** A key composed
  for a protocol the agent cannot reach goes to the agent's default first-party host
  ([OQ-2](#reach-oq-2)).

> [!WARNING]
> **`agy` is Google-locked, and this is not a gap to close.** Its `modelProvider` setting
> accepts exactly one value, and its only custom-endpoint hook speaks the Gemini protocol, so a
> non-Gemini endpoint behind it is a request the agent cannot express. The non-Google models in
> its picker ride Google's own backend. Do not add a provider derive to `packs/agy`; there is no
> key to write. Revisit only if agy ships an OpenAI-compatible provider hook.

> [!WARNING]
> **codex plus a chat-completions-only provider stays unwireable, and the bridge is not the
> workaround.** The bridge's translating routes all start from Anthropic Messages, the wrong
> direction for codex. z.ai and Cerebras are the two recorded instances; treat a third as
> confirmation of the rule rather than as a new bug.

### Copilot's BYOK contract

Copilot is the only agent whose entire provider surface is process environment, apart from the
`providers.json` agent file a jail writes for a provider with a model list ([the delivery
table](#per-agent-delivery)). It has no provider directory, so `packs/copilot/derive.lua`'s
`yolo.env` producer **is** copilot's provider delivery ([D-2](#reach-d-2)). Four properties of
that contract are copilot's behavior rather than yolo's choice:

- **The base URL is the sole activation gate.** Copilot ignores every other `COPILOT_PROVIDER_*`
  variable unless `COPILOT_PROVIDER_BASE_URL` is set.
- **A model is mandatory.** Copilot's BYOK refuses to start without one, so a provider that
  declares no resolvable model alias makes the producer compose **nothing**. Arming the base URL
  alone would trade a working GitHub-authenticated copilot for a copilot-side refusal.
- **BYOK is a mode switch, not an addition.** GitHub authentication is skipped once BYOK
  activates, so selecting a provider for copilot replaces its identity.
- **No canonical protocol is unspeakable to copilot.** It speaks both protocol families, so the
  producer declines a provider only when it names no endpoint at all.

**The producer prefers the `anthropic` endpoint** ([D-3](#reach-d-3)), then the `openai` one.
Where a provider offers both, the anthropic route is the richer surface, and `anthropic` is
copilot's first-class provider type. Two consequences look like bugs and are not:

- `COPILOT_PROVIDER_WIRE_API` is emitted only for the openai type, because copilot's enum for it
  speaks only to that type.
- A provider whose anthropic endpoint the [wire bridge](wire-bridge.md) supplies, as it does for
  Cerebras, reaches copilot *through the bridge* rather than on its native chat-completions
  endpoint, though copilot could speak that directly.

Beyond the base URL, type, wire API and model, the producer composes a context ceiling and a
credential:

- **A context ceiling.** A context window the profile or the provider declares becomes
  `COPILOT_PROVIDER_MAX_PROMPT_TOKENS`, which is what makes a provider's `context_window`
  option meaningful to copilot and not only to claude ([D-4](#reach-d-4)).
- **A credential, in this order:** the endpoint's own credential when the endpoint names one
  (the bridge's caller token, on an address the bridge serves), then the provider's hydrated
  `api_key`, then an `api_key` under the provider's `options`, then the placeholder `local` for
  a loopback base URL, because a local server that wants no authentication still needs the
  variable set. The `options` fallback is one of the
  [breaches the invariant warns about](#what-this-does-not-license).

### oh-omp's catalog

`packs/omp` installs Oh My Pi (oh-omp) and is a program pack, not a provider. Its derive projects
every composed provider with a supported dialect into `~/.oh-omp/agent/models.yml` at provision
time, so changing a provider's endpoint or aliases changes the catalog without a second,
hand-maintained registry. A provider with no usable endpoint is left out rather than given a
guessed URL. The catalog carries URLs, dialects, model ids and credential variable *names*; the
values stay in the launch environment. oh-omp's workspace state (`.oh-omp`) is its own, shared
with no other agent.

The catalog surface names the YAML codec (`"codec": "yaml"`) to get structured merging. That
choice is explicit on purpose: a `host_files` entry for a `.yaml` or `.yml` file that names no
codec stays `raw`, byte for byte, which protects comments and formatting in unrelated
configuration files (`config.hostFileCodecByExt`).

### A local inference server is a provider

A local model server, such as llama.cpp's `llama-server` on the launching machine, is a
**mode** of the provider system and not a surface beside it ([OQ-LM1](#oq-lm1)): its endpoints,
model alias, context window and credential story travel together as one `kind: "provider"`
contribution and the `kind: "profile"` over it, the shape `zai` and `cerebras` ship. There is no
`llm_endpoints` key. `packs/llamacpp` is the shipped instance, and its
[README](../../packs/llamacpp/README.md) is the reference for running the server, what each agent
receives, and the compat options.

- **Transport.** A loopback `base_url` in the user's own `providers` config makes a bridged
  container launch add the `forward_host_ports` hop for that port implicitly; a loopback URL a
  *pack* declares never does, because a pack endpoint is a jail-local service fact. So the
  shipped `llamacpp` pack needs `network.forward_host_ports` named in user config. That forward
  takes no scope gate ([OQ-LM4](#oq-lm4)).
- **Credentials, normally none.** The provider names no `api_key_env_name`, so the credential
  preflight requires nothing, and each agent's derive hands its own dummy to a keyless endpoint.
  A server started with a key, or a hosted endpoint, names the variable in user config, and the
  preflight then requires it like any other provider's ([OQ-LM2](#oq-lm2)).
- **Address, user scope only** ([OQ-LM3](#oq-lm3)), as for every credential-routing field
  (the Current values row *Provider credential-routing scope*).
- **Server facts are options, never detection.** What the server supports at the wire level
  (`supports_store`, `max_tokens_field` and the rest) is declared as provider options that each
  agent's derive translates; nothing infers them from a loopback URL, which would silently
  downgrade a local server that is not llama.cpp-shaped. pi's derive and the wire bridge are the
  readers today.
- **One destination, one writer** ([OQ-LM6](#oq-lm6)). A `host_files` entry whose destination is
  also a surface a loaded pack composes refuses the launch, one line per collision naming both
  remedies (drop the entry, or deselect the pack). The refusal runs where the packs are already
  loaded (`config.SurfaceCollisions`), because a configured pack not yet fetched resolves as
  nothing at validation time. Every other `host_files` failure is a warning that degrades to the
  defaults layer; two writers is a config that cannot be satisfied, so it is fatal.

> [!WARNING]
> **Unpinned call site.** The collision predicate and the surface collector have unit tests, but
> the launch's call to `config.SurfaceCollisions` sits on a path that needs a real container, and
> no integration test reaches it, so deleting that call leaves the gate green.

UNMEASURED: no agent has been run against a live local server. Every per-agent spelling is read
from the shipped client, which the no-agent-tests rule leaves as the evidence; the manual smoke
turn per agent that [OQ-LM5](#oq-lm5) keeps owed is listed in the README's *Verifying* section.

### Gateway provider packs: OpenRouter and Kilo

OpenRouter and Kilo are opt-in, CLI-less provider packs (`packs/openrouter/pack.toml`,
`packs/kilo/pack.toml`), not special cases in core ([OQ-GP1](#oq-gp1)). Each contributes stable
endpoint and credential facts under `[providers.<name>]` — entering the selection namespace under
the same name with no separate profile declaration — while shipping **no models**
([OQ-GP2](#oq-gp2)). Both declare `model` and `pin_model` options with no default (`kilo` also
declares `api_timeout_ms`, `context_window`, and `max_tokens`), so selecting either provider does
not silently select or invent a model.

- **`openrouter`** contributes `OPENROUTER_API_KEY`, an `openai` endpoint at
  `https://openrouter.ai/api/v1` (`openai-responses`), and an `anthropic` endpoint at
  `https://openrouter.ai/api`.
- **`kilo`** contributes `KILO_API_KEY`, an `openai` endpoint at
  `https://api.kilo.ai/api/gateway` (`openai-chat-completions`), and `needs` `wire-bridge` when
  `claude` or `copilot` is selected. (Its former hand-written loopback `anthropic` endpoint on
  port `8216` was eliminated when protocol resolution moved bridge addresses into
  [`packs/wire-bridge/pack.toml`](../../packs/wire-bridge/pack.toml); Kilo shares the bridge's
  single `openai → anthropic` adaptation, [`protocol-resolution.md`](protocol-resolution.md).)

Each agent's existing provider gates determine reachability (`built-in` means the agent uses its
own client and catalog under [OQ-3](#bi-oq-3)):

| Pack | Claude | Codex | Pi | OpenCode | oh-omp | Copilot |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| OpenRouter | yes | yes | yes (built-in) | yes (built-in) | yes (built-in) | yes |
| Kilo | yes, via bridge | no | yes | yes (built-in) | yes (built-in) | yes, via bridge |

`agy` and `muse` (`packs/muse-code`) have no provider extension point and remain out of scope.

**Curated model map.** Gateway catalogs change continually, so the user owns the finite map from
stable local aliases to gateway model ids under `providers.<gateway>.models` and selects the
provider or a named variant under `[active_provider]` (or `-p`). For a gateway provider an agent
does not ship built in (Kilo on Pi), the map is the full selectable set; for one the agent ships
built in (OpenRouter on Pi, OpenCode, and `oh-omp`; Kilo on OpenCode and `oh-omp`), the agent
uses its own catalog unless the user narrows it with `only` (or adds per-model routing/variants on
Pi). No activation writes no selection keys.

```toml
packs = ["openrouter", "kilo"]

[providers.openrouter.models]
coding = "anthropic/claude-sonnet-latest"
reasoning = "openai/gpt-latest"

[providers.openrouter.variants.coding]
model = "coding"

[providers.kilo.models]
economy = "kilo-auto/efficient"

[providers.kilo.variants.economy]
model = "economy"

[active_provider]
pi = "openrouter/coding"
opencode = "kilo/economy"
```

**Failure rules, literal-id fallback, and Kilo normalization ([GP-D4](#GP-D4)).**

- Missing either selected pack's key follows [the credential preflight](#the-credential-preflight)
  and refuses the launch before an agent starts.
- An absent model map still renders the provider where the agent has a catalog. A selected profile
  with no model writes no selection; a profile `model` option naming an explicit model id (a value
  other than `"default"` that matches no alias in `models`) passes through as a literal id
  ([GP-D4](#GP-D4), aligned with [OQ-ML2](../design/model-lists-and-pickers.md#16-decision-ledger)),
  and on Kilo with an empty `models` map Pi synthesizes a `models.json` row for it. Yolo never
  substitutes a gateway default.
- A Kilo profile selected for Codex is inert: no undocumented Responses protocol is emitted
  ([OQ-GP3](#oq-gp3)). Claude and Copilot reach Kilo's Chat Completions API through `wire-bridge`.
- Model names, prices, context windows, and gateway policy are never hard-coded in core or
  refreshed behind the user's back. Both Claude's former 1M context-window assumption (`03db787fd`,
  which caused late compaction on smaller Kilo models) and Pi's former `1048576` branches for Kilo
  `deepseek/` ids are removed (`TestPiDeriveHandlesKiloGatewayNormalizationAndContextWindow`,
  `TestAssembleEmitsKiloClaudeEnv`): users declare `context_window` per model or on the
  provider/profile, and with none declared neither agent emits a window or `[1m]` suffix.
- **One narrow, provenance-documented rewrite stays ([GP-D4](#GP-D4)):** bare `deepseek-` model
  ids are prefixed to `deepseek/<id>` to match Kilo's gateway catalog
  (`https://api.kilo.ai/api/gateway/models`, verified 2026-09-20). The rewrite is shared across
  `packs/pi/derive.lua` (`normalizeKiloModel`), `packs/claude/derive.lua` (`routedSpelling` and
  `normalizeKiloModel`), `internal/wirebridge/request.go` (`normalizeModel` / `NormalizeModel`),
  and `internal/wirebridged/allowlist.go` (adapter-route allowlist comparison), keeping agent
  derives and wire-bridge allowlist matching in sync.

### Tier aliases

A provider's `models` map is open vocabulary, but four names are **conventional tier aliases**
that every provider is expected to declare, so a pack can ask for a capability instead of a
vendor's model name ([model-lists-and-pickers §6](../design/model-lists-and-pickers.md#6-tier-aliases-default-fast-balanced)):

| Alias | Means |
| :--- | :--- |
| `default` | what you get when nothing is said, and every derive's fallback |
| `fast` | cheap and quick |
| `balanced` | the middle tier, where one exists |
| `frontier` | the most capable tier ([OQ-XM2](#oq-xm2)) |

It is a convention with a warning, not an enum: a derive asking `yolo.model_for` for one the
selected provider lacks gets `nil`, and the launch prints one warning naming the provider and
the alias and proceeds. The list is `luahook.ConventionalModelAliases`.

**Every program an agent starts can read them too**, as environment variables (added
2026-10-01, [OQ-XM4](#oq-xm4); measured by tests only):
`YOLO_MODEL_DEFAULT`, `YOLO_MODEL_FAST`, `YOLO_MODEL_BALANCED` and `YOLO_MODEL_FRONTIER`, each the
model the agent's own selected provider names for that alias, as `<provider>/<id>`. They are per
agent, composed by core beside the agent pack's env derive (`packload.ModelRoleVars`) and carried
wherever that output goes: the agent's env file in a jail, its macos-user session, and the process
`yolo host --` execs. So an extension or a script an agent starts can pick a tier without an
adapter pack, and it follows the profile. A role the provider does not name is unset, so an
agent with a profile never inherits it from an agent on another provider. An agent with no
profile selects no provider and composes none, so one started by an agent that has them keeps
that agent's values, as a child keeps any of its parent's environment
([CN-D8](#CN-D8)). A value you set yourself for
one command still wins in a jail, as every profile-composed value does
([the per-agent file's precedence](#oq-cn8)). A variable of
the same name the agent's own pack sets wins over the composed one, and no warning is printed for
a missing role, since nothing asked for it ([XM-D8](#XM-D8),
[XM-D9](#XM-D9)).

<a id="extensions-that-launch-agents"></a>**Extensions that launch agents follow the profile
three ways, and yolo ships an adapter for none of them.** Most pi extensions that spawn a child
agent (sub-agent runners, workflow engines) *inherit*: when nothing names a model, the child gets
the parent session's model, so yolo's `defaultProvider`/`defaultModel` already reaches them. That
is the floor. The extensions that keep their own role configuration, in files yolo never renders,
reach yolo's tiers either through the role variables above or through an **adapter pack**, a term
coined by the extension survey ([`extension-model-defaults.md`](../research/extension-model-defaults.md)):
an ordinary pack whose only job is to render the selected provider's resolved tier aliases into
ONE extension's own config file, with a `config` surface plus a derive that calls
`yolo.model_for`. Adapters are written by the extension's author or the user, never shipped in
`packs/`, and core names no extension ([OQ-XM1](#oq-xm1)). The one extension block yolo writes
itself is pi-subagents' `subagents` block, which stays in pi's own derive for every provider
([OQ-XM3](#oq-xm3); the [per-agent delivery](#per-agent-delivery) pi row says what it holds).
An extension's model config that the user edits by hand in the jail keeps that edit, because an
adapter's surface follows the same capture rules as any composed file. pi itself has no model-role
setting, and yolo proposes none upstream ([OQ-XM5](#oq-xm5)).

**claude reads three of them for its tiers** ([MM-D17](../design/model-lists-and-pickers.md#MM-D17)):
`balanced` pins its Sonnet tier (`ANTHROPIC_DEFAULT_SONNET_MODEL`), `fast` its Haiku tier, and
`frontier` its Opus tier wherever a tier pin reads an alias, which is the `openai-codex` list and a
list an `only` narrowed; on a routed provider the Opus tier stays the selected model. claude's own
names, `sonnet`, `haiku` and `opus`, stay synonyms and win where a provider declares both, and a
name whose model claude's client cannot call gives way to the tier's other name
([MM-D18](../design/model-lists-and-pickers.md#MM-D18)). The Fable tier reads `fable` alone.

Which ids yolo ships where an agent cannot default, a `models` kind for company packs, and how
each picker renders the list are designed in [`model-lists-and-pickers.md`](../design/model-lists-and-pickers.md).

> [!WARNING]
> **Codex reads a provider's credential variable from `env_key`, and a plausible `api_key_env`
> is silently ignored.** Codex's `ModelProviderInfo` has an `env_key` field and no
> `api_key_env`, and it does not refuse unknown fields: an unknown key is reported only under
> codex's opt-in `--strict-config`. So a catalog row carrying `api_key_env` — the spelling
> yolo's own `api_key_env_name` invites — loads without complaint and binds no provider
> credential. **The failure is a credential leak, not an anonymous request:** codex never reads
> the provider's key and falls back to its own first-party OpenAI login (a ChatGPT sign-in or an
> API key), sending that bearer — and, for a ChatGPT sign-in, its `ChatGPT-Account-ID` header —
> to the provider's `base_url`. Only with no login does the request go out unauthenticated.
> (Checked against the codex 0.145.0 source, and read rather than captured from a live request.)
> The codex derive writes `env_key` from the provider's `api_key_env_name`.
> `TestCodexDeriveUsesCodexCredentialField` in `internal/entrypoint` pins both halves: `env_key`
> is written, and `api_key_env` is absent.

A `models.<alias>` value is either the bare wire-id string (the shorthand) or an **object**:
`id` (required — the wire id, which is usually not the alias), plus optional `name`, `vendor`
(the model's maker, [above](#the-shipped-bedrock-provider)), `reasoning`, `input`, `cost`,
`context_window`, and `max_tokens`. The field set is **closed**
(an unknown key is refused, not accepted-and-ignored), and the facts are canonical snake —
`cost.cache_read`/`cache_write`, translated to pi's `cacheRead`/`cacheWrite` by the derive.
`id` is required rather than inferred from the alias because the merge replaces: the moment a
value is an object, a pack's id string under that alias is gone, so an inferred `id = alias`
would silently rewrite the wire id (cerebras' `default` → `qwen-3.8-27b`) the first time
someone added one fact. `packload` lowers every object back to the string alias→id contract the
derives read, moving the facts to an internal per-alias map — so no consumer learns two shapes.
A pack manifest keeps its `models` alias→id map in the string form and may ship the same
per-alias facts in `model_options`: a flat map of string-valued facts keyed by a declared
model alias. For example, the Z.ai pack ships `"glm-5.3-flash": {"input": "text,image"}`
there; this marks only Flash as image-capable. When a user supplies object-form model facts,
they override individual shipped facts without erasing other aliases' facts:

```jsonc
"providers": {
  "kilo": {
    "models": {
      "default": {
        "id": "deepseek-v4.1-flash",
        "reasoning": true,
        "input": ["text", "image"],
        "cost": { "input": 0.3, "output": 1.2, "cache_read": 0.006, "cache_write": 0 },
        "context_window": 1048576, "max_tokens": 384000
      },
      "pro": "deepseek-v4.1-pro"
    }
  }
}
```

> [!NOTE]
> **Provenance, and the one value that is an assumption rather than a fact.** The rates and
> capabilities above are Kilo's own catalog row for `deepseek/deepseek-v4.1-flash` (checked
> 2026-09-20 against `https://api.kilo.ai/api/gateway/models`): `prompt` 0.3, `completion` 1.2,
> `input_cache_read` 0.006, `input_modalities` `["text", "image"]`, `context_length` 1048576,
> `max_completion_tokens` 384000, and `reasoning` among the supported parameters. The catalog
> publishes **no `input_cache_write` for this model** — though it does for 71 of its 380 rows —
> so `cache_write: 0` is a declared assumption, not a catalog fact. It cannot be omitted: pi's
> cost schema needs all four rates and this config's own validator requires them too, so the only
> reachable value is an explicit zero. If Kilo bills cache writes at a rate it does not publish,
> that zero understates cost silently; re-check the row before trusting the figure.

<a id="a-re-pointed-alias-loses-the-packs-vendor"></a>

**One shipped fact does not follow an alias you re-point: `vendor`.** A pack may declare a
model's maker in `model_options.<alias>.vendor`, and the wire bridge routes on it: on a Bedrock
upstream, an id declared `anthropic` goes untranslated to Bedrock's Anthropic Messages route
([the Messages pass-through](wire-bridge.md#the-messages-pass-through-on-a-bedrock-upstream)).
The vendor describes the id the pack put under that alias, so when your `models.<alias>` names a
different id, as a string or as an object's `id`, the composed entry drops the pack's `vendor`
for that alias and keeps its other facts. Your object-form entry names your id's maker in its own
`vendor`, and that one is kept: the drop removes only the pack's. A string-form alias names no
maker, so your id then carries no vendor: the bridge translates it, and every agent is offered
it. Restating the pack's own id keeps the pack's vendor. `packload.dropRepointedVendors` is the
rule; `TestARepointedAliasDropsTheShippedVendor` and
`TestARepointedAliasKeepsTheVendorTheUserDeclares` pin it.

<a id="per-model-openrouter-routing"></a>

**Per-model OpenRouter routing: `openrouter_routing`, and `base` to keep the catalog row's
facts.** OpenRouter accepts a `provider` object in the request body that names which upstreams
may serve it — `order`, `allow_fallbacks`, `only`, `sort` and the rest of [its routing
vocabulary](https://openrouter.ai/docs/features/provider-routing). A model entry can carry that
object as `openrouter_routing`, and it is sent **verbatim**: it is the one object-valued model
fact, and core checks only that it is an object.

```jsonc
"providers": {
  "openrouter": {
    "models": {
      "deepseek-floor": {
        "id": "deepseek/deepseek-v4.1-flash:floor",
        "base": "deepseek/deepseek-v4.1-flash",
        "openrouter_routing": { "order": ["streamlake", "morph", "deepinfra"], "allow_fallbacks": false }
      },
      "deepseek-nitro": {
        "id": "deepseek/deepseek-v4.1-flash:nitro",
        "base": "deepseek/deepseek-v4.1-flash",
        "openrouter_routing": { "order": ["together", "streamlake", "morph"], "allow_fallbacks": false }
      }
    }
  }
}
```

`base` names the pi **catalog** model the row inherits from, and it is what keeps a variant id
from losing facts pi already publishes. `openrouter` is one of pi's own providers, so yolo
writes no `models.json` row for it ([OQ-3](#bi-oq-3), which
is also why the `:floor` and `:nitro` ids carry no facts of their own in the example). Instead
packs/pi renders a **model list** for a provider whose rows carry routing, and its extension
registers that list with pi's `registerProvider` — the same channel a pack's `only` uses, which
replaces pi's menu for the provider and makes `base` a lookup into pi's catalog rather than a
restatement of it. The lookup inherits `thinkingLevelMap` (the nulls that mark an unsupported
thinking level included), `inputLimits`, `compat` and every other catalog fact, and the routing
is merged into the registered model's `compat.openRouterRouting`, which pi sends as the
request's `provider` field. A provider pi does not ship (a second OpenRouter entry of your own,
say) is written to `models.json`, and its rows carry the same pin as `compat.openRouterRouting`
there. `yolo check` warns about a pin no request can carry, naming the alias: one on a Bedrock
provider, or on a provider that declares no chat-completions `endpoints.openai` and that no
selected agent runs on its own client.

A registration replaces the menu, so **the declared rows are the menu**: with the example
above, `pi --list-models` offers those two models under `openrouter`, not pi's whole gateway
catalog. **Nothing is refused for being off it**: no `only` narrowed the list, so
`pi --model openrouter/<unlisted>` goes to OpenRouter, which serves it or returns an error
([OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3)). Under an `only`, `enforce_models`
decides: while it is on, the default, that command ends its turn with yolo's refusal. Nothing
here is a pack's: a plain user config declares the routes, and a config with no routing fact
renders and registers nothing at all.

<a id="wire-id"></a>**One model at two windows: `wire_id`.** A row's `id` must be unique in its
provider's list, so a narrowed twin of a model (the same upstream model at a 200k working window,
say) takes a client spelling as its `id` and names the id it sends as `wire_id`:
`"deepseek-floor-200k": {"id": "deepseek/deepseek-v4.1-flash:floor@200k", "wire_id":
"deepseek/deepseek-v4.1-flash:floor", "context_window": 204800}` beside the full-window
`deepseek-floor`. Both rows reach pi, each with its own facts, from the one provider entry;
packs/pi writes the key as the definition's `wireId` in `models.json` and the model-lists file.
pi resolves `wireId` only in a build that reads it (stock pi 1.0.1 has no such field and sends the
row's `id`), and no other agent reads it. There is no `variants` key: config validation refuses
it, and pi's camelCase `wireId`, naming the alias-per-variant form and `wire_id`.

<a id="thinking-levels"></a>**The thinking levels a row offers: `thinking`.** A row that carries a `base` or a
`wire_id` is written to pi's `models.json` whole, which replaces the catalog entry of its id, and
the derive cannot read pi's catalog to copy the catalog's `thinkingLevelMap` back, so a stock pi
would clamp `--thinking xhigh` to `high` on it. A row says its own levels instead, with
`thinking = ["minimal", "low", "medium", "high", "xhigh"]`: packs/pi writes pi's
`thinkingLevelMap` with each listed level mapped to itself and every other level, `off` included,
null (pi's "unsupported"), and pi offers `xhigh` and `max` only when they are mapped. A catalog-id
row that lists levels is written whole for the same reason (a `modelOverrides` entry cannot carry
the nulls). A row that lists none inherits what it did before. No other agent reads the fact
([ML-D17](../design/model-lists-and-pickers.md#ML-D17)).

<a id="strict-tools"></a>**A route that refuses strict tools: `strict_tools`.** pi sends `strict` on every
tool definition whose schema allows it, and a gateway that rejects a request mixing strict and
non-strict tools (the Ionstream route) refuses the first request of every fresh session until
pi's adapter drops the keys and retries. A row, `every_model` or a `model_facts` entry says so in
advance with `strict_tools = false` (`true` says the route takes them; leaving it out says
nothing). packs/pi writes it as pi's own `compat.supportsStrictMode` on the `models.json` row,
beside any `compat.openRouterRouting`, and the model-lists extension merges it into the
registered model's compat the same way for a provider pi ships
([ML-D16](../design/model-lists-and-pickers.md#ML-D16)). No other agent reads it.

The provider's `options` is the **fallback**: a fact common to every model is declared once
there, and a per-model value overrides it for that alias. The facts are **additive** — an alias
that declares none renders the same `models.json` row it did before, leaving pi's own defaults
(`reasoning: false`, `input: ["text"]`, zero cost) in place.

**A fact you leave out inherits; a fact you write as `null` is removed**
([OQ-ML4](../design/model-lists-and-pickers.md#OQ-ML4),
[ML-D10](../design/model-lists-and-pickers.md#ML-D10)). The layers, top first, are the alias's
own facts (yours over a pack's), the shared facts it `extends`, and pi's own catalog entry for the
id or its `base`. A `null` is a **tombstone**: the model has no such fact, whatever a layer below
says, so `"reasoning": null` over a pack's `true` removes the flag rather than falling back to the
catalog. The tombstone reaches the derive as `ctx.tombstone` under `model_options.<alias>`, and
a `models.json` row leaves the field out, so pi applies its own default. Where pi has a catalog for
the provider, its own Bedrock client, the extension completes the rows: the same rows ride
`yolo-model-lists.json` marked `keep_catalog`, and the extension registers pi's catalog with each
row merged over its own entry field by field (`cost` rate by rate, so a row stating one rate keeps the catalog's others), the row's `tombstones` removed
([ML-D12](../design/model-lists-and-pickers.md#ML-D12)). In `models.json` itself such a row is
pi's `modelOverrides` entry rather than a `models` row whenever it names a catalog id (no `base`,
no `wire_id`, no tombstone), so pi merges it over its catalog with no extension at all, thinking
levels included ([ML-D13](../design/model-lists-and-pickers.md#ML-D13)).

**Facts one model shares across its routes** are written once, in the top-level `model_facts`,
and each route's object-form entry names them with `extends`
([OQ-ML5](../design/model-lists-and-pickers.md#OQ-ML5)):

```jsonc
"model_facts": { "opus-5.5": { "reasoning": true, "input": ["text", "image"], "max_tokens": 128000 } },
"providers": {
  "bedrock":    { "models": { "opus": { "id": "global.anthropic.claude-opus-5-5", "extends": "opus-5.5",
                                        "context_window": 200000 } } },
  "openrouter": { "models": { "opus": { "id": "anthropic/claude-opus-5-5", "extends": "opus-5.5" } } }
}
```

The composition lays the shared facts under each route's own, so a route that serves a smaller
context or charges another price states just that. An entry may also carry `openrouter_routing`,
so a 1M route and its 200k twin pin one upstream order written once; like `cost`, an
object-valued fact is one fact, so a route's own object **replaces** the shared one whole (no
key-by-key merge), and a route's `"openrouter_routing": null` sends no pin. pi gets every row **in full**: stock pi
ignores `sharedModels` and `extends`, so a row relying on them would silently take its generic
sizes. Only a pi whose pack declares `reads_shared_models` on its program gets the short form,
the facts once as `sharedModels` and each row saying `extends` with what it overrides
([ML-D11](../design/model-lists-and-pickers.md#ML-D11)). A row that tombstones a shared fact stays
full there, since leaving a fact out of an `extends` row inherits it. The declaration sits on the
`program` contribution that supplies pi's bytes: a fork of packs/pi's program (`fork_of`) declares
it on its own contribution, which replaces the base's
([ML-D14](../design/model-lists-and-pickers.md#ML-D14)). The model-lists file then carries the same
`sharedModels` and `extends` beside rows still written in full, since yolo's own extension reads it.
pi's schema accepts all of these
(`dist/core/model-config.js`, `ModelDefinitionSchema`), but its `modelFromJson` fills those
defaults for an absent field — so before this the derive was the only path from config to the
file, and a user-set capability read as inert. All four cost rates are required (pi's
`ModelCostSchema` discards the whole file on one missing), and `context_window`/`max_tokens` read
from the same object override the provider-level option, so models of one provider may differ.
The provider entry needs no pre-declaration (that gate is profiles-only).

The user-facing spellings: on the run path `-p <sel>` / `--profile <sel>` take BOTH grammars — a bare
NAME selects that profile for every provider-consuming CLI the selected packs install that no pair names
(uniformly, whether or not a command follows `--`), and `cli=name` (comma-separated,
repeatable) selects for the named CLI only, beside a bare name in either order. The persistent
form is the `profile` key in user config, which mirrors the flag form for form
([the selection](#declaring-and-selecting-a-profile)). A comma continues a list in either
grammar, a bare `-p zai,openrouter` or a pair's `-p pi=zai,openrouter`
([an active set](#an-active-set-several-profiles-for-one-agent)). Profile names refuse `=` and `,`
at declaration so the grammars cannot be ambiguous, and neither flag means startup
timing — that is `--timing`. (The former third spelling `--pack-profile` is deleted —
never in a release, and redundant once `-p` carried both grammars.)

`yolo host` and `yolo host env` read the same grammar (`parseProfileValue`,
[ES-D27](#ES-D27)), for the ONE command they
compose: a bare name selects that profile for it, and a `cli=name` pair naming that command (the
command after `--`, or `yolo host env`'s `--agent`) means the bare name, so
`yolo host -p claude=zai -- claude` is `yolo host -p zai -- claude`. An empty pair naming that
command selects no profile for it, over the `profile` key, as it does on a jail launch:
`yolo host -p pi= -- pi` runs pi on its own settings whatever the key selects
([ES-D27](#ES-D27), amended 2026-10-29). `-p pi=null` is a
profile named `null`; only the key's JSON null selects none. A pair naming any other CLI is
refused by name, since there is no second process for it to select for; handing the command
another provider's key stays `--with-credentials`' alone. Before, both host parsers took a bare name
only and refused `claude=codex` as an undeclared profile of that name. The run path's help scan
mirrors its parse flag for flag, so `-p` consumes the next token there too, and `yolo -p -h` reads a
profile named `-h` rather than answering help, deliberately.

## Profiles and options

A **provider** is selectable directly by its own name (or its `name` / `alias`) and starts on
its `model`, and a **variant** (`[providers.<id>.variants.<v>]`, selected as
`<provider>/<variant>` or its own top-level `name`) is a second configuration of one provider —
a different starting model or a different route (`via`) ([`OQ-PP1`](#OQ-PP1) /
[`OQ-RC3`](config/rulings.md#OQ-RC3), extended by [`RC-D68`](config/rulings.md#RC-D68) and
[`RC-D69`](config/rulings.md#RC-D69)). In TOML config, `[active_provider]` (and `-p <name>`)
selects what each agent runs on, with `native` leaving an agent to its own login
([`config/user-config.md`](config/user-config.md#which-provider-each-agent-runs-on)); internally
both the TOML model and legacy `profiles` / `[[profile]]` lower into the same resolved profile
table. A fact of the PROVIDER keys on the provider, in the agent's own derive or on a `platform`
gate, never on the profile's name ([`OQ-BR8`](#OQ-BR8), ruled 2026-09-29), so a second variant
or profile over one provider gets what the first gets; a variant that really is a name may still
be gated by name ([the `profile` modifier](#the-profile-modifier)). Transport (native client vs
wire bridge) is derived per agent, and a variant's or profile's `via` forces the bridge
([`OQ-PP2`](#OQ-PP2)).

### Declaring and selecting a profile

In TOML config and `pack.toml` ([`RC-D68`](config/rulings.md#RC-D68),
[`RC-D69`](config/rulings.md#RC-D69)), packs declare `[providers.<id>]` with optional `alias`
and `variants` (such as `bedrock`'s `bedrock-bridge` variant), users customize or declare
providers and variants under `[providers.<id>]` / `[providers.<id>.variants.<v>]`, and
`[active_provider]` (`default`, `<agent>`, `"native"`, or an array for an active set) selects
them. Write it with `yolo active-provider <agent|default> <provider|provider/variant|native>`,
user scope, effective at the next launch; `yolo config why active_provider.claude` names the
file and line that set it. `yolo config migrate` converts the legacy keys
([`config-migration.md`](../design/config-migration.md)). Every collision in the shared
provider/variant namespace is fatal (`config.SelectableProfiles`).

In the legacy JSONC / `[[profile]]` spelling (still read during the migration window, and the
internal shape everything lowers to), two sources declare profiles: a pack's `kind: "profile"` —
`{name, provider}`, both required ([OQ-PT8](#oq-pt8)), plus an optional
[`via`](#routing-a-profile-through-the-bridge-via) — and the user's `profiles` key, which
declares more or customizes a pack's by name. A pack-shipped profile is a **default the user
overrides**, never a second schema: for a name both sides declare, the user's values win per
option and the pack's provider stands unless the user names another. Profiles and variants
**point at** a provider; there is no `extends` ([OQ-CS9](#oq-cs9)), because provider-declared
option defaults and nested `variants` already remove the duplication inheritance would.

One word often does three jobs here, and they are separate things. Take `zai`:

| Thing | Where it lives | What it is |
| :--- | :--- | :--- |
| the provider name | the key in the `providers` map, or a `kind: "provider"` contribution's `name` | a namespace. The derives iterate it and it lands in each agent's file as the provider id; it is what other things reference |
| the profile's `provider` field | a profile declaration | a **reference, and mandatory**: which provider this selection routes to |
| the profile name | the value `-p` sets | the selector: it gates `profile`-modified contributions and reaches every selected pack's derive |

> [!WARNING]
> **`requires_provider` is a tombstone, not a synonym for `provider`.** It is decodable and then
> refused by name, in user config too, with a message pointing at the live field. The old field
> was an *assertion* ("when this profile is active, that provider must exist and its key must be
> hydrated"); the live one is a *reference*. Do not reintroduce the assertion spelling
> (`packdecl.ProfileContribution.RequiresProvider`).

The option NAMES a profile may carry are the provider's declared `options` — a flat
name→default map in which a null means *declared, no default* ([OQ-CS4](#oq-cs4)). A profile
naming an option the provider does not declare is refused, naming what it does accept; a
provider that declares no options imposes no census at all. **Core validates no option value**:
what an option means, and where it lands, is the derive's business, and a derive's error
refuses the launch. `packload.ResolveProfiles` lowers both sources into one resolved table —
provider defaults under the profile's own values — once per launch, host-side; it crosses as
`YOLO_PROFILES` and nothing in the jail re-derives it.

A profile name is sole-owned **within** a pack — a second declaration of one name is a load
error — and deliberately not across packs: `bedrock` in two packs is two unrelated declarations
that share a selector value. A name may not contain `=`, because the `-p` grammar dispatches on
it.

**Declaration is mandatory** ([OQ-CS6](#oq-cs6)): a selected name that neither a selected pack
nor the user's `profiles` declares refuses the launch, naming what is declared. An undeclared
name used to be a silent no-op; it is a diagnosable error instead. At `yolo host --`, a pack
whose manifest has problems refuses the launch before the selected profile's declaration is
checked, naming that pack and its problems, as a jail launch refuses the same config
([NC-D32](../plans/notch-convergence.md#NC-D32), which revised
[NS-D18](pack-system.md#ns-d18)).

The selection itself is a table keyed by **CLI name** — the bin a pack installs — mapping each
CLI to the profile it runs. Two sources fill it: `[active_provider]` (legacy `profile`) in user
config, then `-p` on the command line ([the flag grammar](#per-agent-delivery)), and every `-p`
form beats every key form for each CLI it reaches. The key mirrors the flag form for form
([PP-D10](#PP-D10), renamed `active_provider` by [`OQ-RC14`](config/rulings.md#OQ-RC14)):

```jsonc
// ~/.config/yolo-jail/config.jsonc — one of:
"profile": "bedrock"                                // -p bedrock: every agent
"profile": { "pi": "codex", "claude": "bedrock" }   // -p pi=codex,claude=bedrock
"profile": { "*": "bedrock", "pi": "codex" }        // -p bedrock -p pi=codex
"profile": { "pi": ["zai", "openrouter"] }          // -p pi=zai,openrouter
"profile": ["zai", "openrouter"]                    // -p zai,openrouter: every agent
```

`"*"` is every agent the object does not name. Within one source a named CLI keeps its own
entry, and the default (a bare `-p`, the string or list form, or `"*"`) reaches every other CLI
the selected packs install, never the command after `--`. A list is an
[active set](#an-active-set-several-profiles-for-one-agent). A null entry selects no profile for its
CLI, so `"*"` does not reach it. Both spellings lower to one shape and one fold
([PP-D11](#PP-D11)), so a form cannot mean one
thing in config and another on the command line. CLI names are the right key because the
namespace is already exclusively owned — `program` is sole-owned by bin, so a CLI name resolves
to at most one pack — and because a pack slug is not what a derive knows itself by; `"*"` cannot
collide with one, since no program is called `*`. Both `profiles` and `profile` are
**user-scope-only** ([OQ-CS5](#oq-cs5)): a workspace file travels with the repo and is
agent-editable, and a profile steers which endpoint and which model an agent talks to. The
selector's earlier spellings, `use_profiles` (in every release from v0.9.0 through v0.11.0) and
`agent_profiles`, are refused by name with the replacement in the message, and the
`use_profiles` refusal respells the user's own entries under the new key; in a jail, where the
config is a generated snapshot, each is a warning instead. Every derive receives the **whole**
table, so a pack that installs no CLI — a provider pack — still reads any CLI's selected name.

### Enabling providers: subscription packs, vendor agents, and the long tail

One rule governs how providers become selectable:

1. **A provider is usable only while a selected pack or the user's config declares it** (mandatory
   declaration, [OQ-CS6](#oq-cs6)). Nothing is declared by an empty `packs` list.
2. **Every subscription provider has exactly one shipped provider pack, named `<agent>-auth`** for
   the vendor's agent ([OQ-PE3](#OQ-PE3)): `claude-auth`, `codex-auth` and `copilot-auth`. Each
   declares its provider under the id the agents' own clients key it by — which is also its
   `platform`: `anthropic`, `openai-codex` and `github-copilot` ([PE-D6](#PE-D6)) — with a
   selection `alias` named for the agent (`claude`, `codex`, `copilot`), the provider's model list
   where yolo owns one, and any credential loophole (`claude-oauth-broker` in `claude-auth`,
   [OQ-PE5](#OQ-PE5); `openai-auth-broker` in `codex-auth`; `copilot-auth-broker` in
   `copilot-auth`). None installs a program, so pi,
   opencode or oh-omp users can select any of them alone.
3. **Each vendor agent pack `needs` its own vendor's provider pack unconditionally**
   ([OQ-PE1](#OQ-PE1), [OQ-PE2](#OQ-PE2), [PE-D5](#PE-D5)), printed as
   `+ <pack> (needed by <agent>)`. No other provider pack is brought in by any agent pack. Where a
   vendor CLI's derive would write a row for its own provider, its pack lists that provider in
   `built_in_providers`; otherwise `needs` alone binds the platform (`bindsPlatform`,
   [PE-D1](#PE-D1)) so the vendor CLI runs the profile on its own client and login with no warning.
4. **No other built-in provider ships a pack** unless it needs special handling: a credential
   service, a yolo-owned model list (`yolo_lists`), a plan mapping (`plans`), a pinned endpoint, or
   a platform two agents must share ([PE-D2](#PE-D2)). Pi's, opencode's and oh-omp's remaining
   built-ins stay one user-config declaration away ([PE-D8](#PE-D8)).
5. **A subscription provider's endpoint is pinned** (`pinned_endpoint = true`, [PE-D4](#PE-D4)).
   Because an agent sends a subscription bearer token to whatever address it is given, `packload`
   refuses any user-layer `providers.<name>` entry that adds or changes a `base_url` on a pinned
   provider (`PinnedEndpointRefusal`, naming the fix: drop `endpoints` and `base_url`, or declare a
   provider under another name with its own `api_key_env_name`). Removing an endpoint
   (`endpoints = null`) is permitted because it sends the token nowhere new ([PE-D9](#PE-D9)).

Core switches on no pack or provider name in any of this: `needs`, `built_in_providers`,
`platform`, `pinned_endpoint` and `formerly` are all manifest facts.

| Vendor | Provider pack | Declares | Brought in by | Vendor CLI on its profile | Other agents |
| :--- | :--- | :--- | :--- | :--- | :--- |
| GitHub Copilot | `copilot-auth` (formerly `github-copilot`) | provider `github-copilot`, platform `github-copilot`, alias `copilot` (formerly `github-copilot`), no endpoint, no key, `pinned_endpoint = true`; loophole `copilot-auth-broker`; conditional `needs = [{ pack = "wire-bridge", when_bins = ["pi"] }]` | `copilot` `needs` it | own client and login, no warning | pi: `wire-bridge` `/provider/github-copilot/<subpath>` backed by `copilot-auth-broker` (`yolo copilot-auth <login\|import\|status\|logout>`); opencode, oh-omp: own clients and `/login`; claude, codex: *reaches nothing* |
| Claude subscription | `claude-auth` | provider `anthropic`, platform `anthropic`, alias `claude`, no endpoint in v1 ([PE-D3](#PE-D3)), no key, `pinned_endpoint = true`; loophole `claude-oauth-broker` ([OQ-PE5](#OQ-PE5)) | `claude` `needs` it ([OQ-PE1](#OQ-PE1)); no `built_in_providers` entry ([PE-D1](#PE-D1)) | own client and login, no `ANTHROPIC_*` written | pi, opencode, oh-omp: own `anthropic` clients (pi's OAuth acceptance UNMEASURED); codex, copilot: *reaches nothing* |
| OpenAI subscription | `codex-auth` (formerly `openai-auth`) | provider `openai-codex`, alias `codex`, pinned `openai-responses` endpoint and model list; loophole `openai-auth-broker` | `codex` `needs` it ([OQ-PE2](#OQ-PE2)) | own client and login (mapped through its `plans` and `yolo_lists`) | pi, opencode: own client, yolo's list; oh-omp: own list; claude: through the wire bridge |

**Former names (`formerly`) and undeclared-profile help.** A renamed pack or selection name is
recorded on the successor pack's top-level `formerly` key (`packdecl.Formerly`, [PE-D7](#PE-D7)) —
`packs` for former pack names (`openai-auth`, `github-copilot`) and `providers` (legacy `profiles`)
for former selection names (`github-copilot` → `copilot`). Nothing is aliased: a former pack name
is refused by config validation naming the new pack (`"<old>" is now "<new>"; write "<new>"`), and
a former selection name selects nothing even where it matches a provider id.

`packload.UndeclaredProfileHelp` (printed by the launch, `yolo host`, and `yolo check` as a
`[FAIL]`) checks an undeclared selection name in order, reading manifests only to word the message
and reserving nothing:

1. **Former selection name** (`formerly`): names the new name and, when its pack is not selected,
   `yolo pack add <pack>` ([OQ-PE3](#OQ-PE3), [PE-D7](#PE-D7)).
2. **Declared by an unselected shipped pack** (`ShippedProfileDeclarers`): names
   `yolo pack add <pack>`.
3. **Built into a selected agent** (`built_in_providers.names`): when a shipped pack declares that
   provider under another profile name (such as `anthropic` → `claude` in `claude-auth`), names
   that profile and `yolo pack add <pack>`; otherwise prints the exact user-config declaration
   ([OQ-PE4](#OQ-PE4), [PE-D8](#PE-D8)) — for a TOML user config (or none yet),
   `yolo config set providers.<name>.platform <name> --user` and
   `yolo config set active_provider.<agent> <name> --user`; for a legacy JSONC user config, the two
   `"providers"` and `"profiles"` entries.
4. **Otherwise**: lists the declared profiles.

### An active set: several profiles for one agent

An agent's value in the selection key (`active_provider` in TOML per
[OQ-RC14](config/rulings.md#OQ-RC14); legacy JSONC `profile` still folds through
`config.ConfigActiveSelection` → `config.FoldProfiles`) may be a **list** of profile names, its
**active set** (a term coined by the graduated `active-provider-sets.md` design: the ordered list
of profiles one agent runs on for one launch; [OQ-AP1](#OQ-AP1), ruled 2026-09-29). Every listed
provider is live for that agent in one session, and the **first entry**, the set's primary, is
where a fresh session starts when yolo has to pick, and where opencode starts every time yolo
writes its `model` ([AP-D15](#AP-D15)). A list of one is the plain name, byte for byte, so no
existing config moves ([AP-P1](#AP-P1)).

- **Spelling.** In config, an array and never a comma string (`"zai,openrouter"` is refused,
  respelled as the array): `[active_provider]` `pi = ["zai", "openrouter"]` in TOML (or legacy
  JSONC `"profile": {"pi": ["zai", "openrouter"]}`). On the command line a comma continues the
  list of the CLI named before it: `-p pi=zai,openrouter,claude=codex`. A later pair for a CLI
  replaces its whole list, and a typed pair replaces the key's list for the launch
  ([AP-D4](#AP-D4)). The key and the flag lower to one `config.ProfileSelection`, whose two
  fields are lists, and fold through one `config.FoldProfiles`, so a list means one thing in both
  spellings ([PP-D11](#PP-D11)). A bare element before any pair (`-p zai,pi=openrouter`), an
  empty entry (`-p pi=zai,`) and a name after an empty pair (`-p pi=,openrouter`) are refused as
  misuse, exit 2. An empty pair is not an empty
  entry: `-p pi=,claude=zai` selects nothing for pi and zai for claude, as it always did. A
  profile name may not contain `,`, refused in both schemas where `=` is.
- **Who may hold one.** An agent whose pack declares `provider_sets` on the program that installs
  it (`packdecl.Contribution.ProviderSets`, [AP-D2](#AP-D2)): pi, opencode and oh-omp today
  ([AP-D15](#AP-D15) for opencode, [AP-D18](#AP-D18) for oh-omp). A list named at any other
  agent (claude, codex, copilot) is refused before anything starts, naming the one-profile
  spelling ([OQ-AP2](#OQ-AP2)), by config validation for a list named in the config key
  (`validateProfile`), by `checkProfileTargets` for a typed pair, and again after resolution by
  `packload.ProfileSetProblems`. A **bare** list, one naming no agent — a bare
  `-p zai,openrouter`, the key's list form `["zai", "openrouter"]`, or a list under `"*"` — goes
  whole to every set-capable agent and its first entry to every other, and the launch prints one
  line naming those agents, the entries they ignore and where the list was written
  ([OQ-AP3](#OQ-AP3); `config.FoldProfiles`, `packload.BareListNote`). The entries an agent
  ignores must still be declared: `-p zai,typo` refuses naming `typo` whichever agents are
  selected (`checkProfileDeclarations` in a jail, `hostBareListUndeclared` and
  `composeHostVarsWith` at `yolo host` and `yolo host env`).
- **What a set refuses** (`packload.ProfileSetProblems`, at every notch and predicted by
  `yolo check`; [AP-D3](#AP-D3)): an empty list (naming `null` as the spelling of none); a name
  listed twice; two entries resolving to one provider; two entries on one regional platform, such
  as two Bedrock providers, since the agent's process holds one `AWS_REGION` ([AP-D12](#AP-D12));
  a via profile anywhere but first ([AP-D9](#AP-D9)), since an agent has one via route and its
  upstream is the primary's provider, and for the same reason a profile the
  [carrier](#bedrock-through-the-bridge-on--p-bedrock) routes for that agent, such as plain
  `bedrock` for oh-omp ([AP-D18](#AP-D18)); a later entry whose pairing needs a pack service's
  adaptation that the notch does not run ([AP-D10](#AP-D10)); and, at the protocol gate, any
  entry the agent cannot be paired with, named by position. Every entry must be declared.
  Supporting several via routes per agent (allowing a via or carried entry after the first) is
  deferred to [`BACKLOG.md`](../plans/BACKLOG.md#several-via-routes-per-agent).
- **Credentials and preflight.** Each entry's claimed key reaches that agent and only that agent
  ([the credential gate](#the-credential-gate)), disclosed separately in set order, and the
  credential preflight demands every entry's key, naming a missing entry's position
  (`YOLO_ALLOW_MISSING_PROVIDERS=1` keeps its meaning). The region preflight asks every entry,
  and the region fill from `~/.aws/config` fills the first entry that needs one ([AP-D14](#AP-D14)).
- **Models, start model and child agents.** The picker offers the union of the set's models
  ([AP-D5](#AP-D5); per-agent spellings in [per-agent delivery](#per-agent-delivery)). The start
  model follows [OQ-ML2](../design/model-lists-and-pickers.md#16-decision-ledger) over the union,
  picking the primary's default only when the agent would otherwise start outside the set
  (opencode is the exception while yolo writes `model`, [AP-D15](#AP-D15)). Child agents stay
  inside the set ([OQ-XM3](#oq-xm3), [AP-D5](#AP-D5)): `subagents.defaultModel` is the primary's
  start model and `subagents.modelScope.allow` is the strict, enforced union.
- **Profile-gated config overlays.** Since 2026-10-08, profile-gated `config-overlay`
  contributions (both manifest `[[config-overlay]]` entries declaring `profile` and conventional
  `overlays/<agent>-<surface>@<profile>.<ext>` files) gate on membership in the whole active set
  at every notch. When two or more active profiles overlay the same target surface, **the primary
  wins, then set order** ([AP-D20](#AP-D20) / [OQ-AP4](#OQ-AP4), designer decision 2026-12-02,
  reversible by the owner): Pass 2 of `packoverlay.Collect` stable-sorts profile-gated entries on
  each surface by descending active-set index (so index `0`, the primary, lands last and wins in
  `agentcfg.Compose`) and writes them back into the exact slot positions they occupied. Two
  overlays gated on the same profile keep pack-then-declaration order (a later pack such as
  `~/.config/yolo-jail/local` still wins); ungated overlays (including `local` and posture
  overlays) stay in their pack-order slots; Pass 3 `config-list` and Pass 4 `instructions`
  (`IF-D9`) are unchanged; and a single-entry set is byte-identical ([AP-P1](#AP-P1)).
  [`OQ-CO`](../plans/BACKLOG.md#OQ-CO) refuses two packs that write one leaf key with only pack
  order between them, such as two packs gated on the same profile, or a gated and an ungated overlay
  ([pack-system.md](pack-system.md#when-two-packs-want-one-config-file)). It leaves overlays gated on
  different active profiles to this set order, and never refuses the local pack.
- **What the derive sees.** `ctx.selected_provider` and `ctx.profile` are the primary, as ever, so
  a derive written before sets reads a set of one unchanged. `ctx.active_set` lists every entry in
  order, each with `profile_name`, `provider`, `platform`, `profile` and its own profile's
  `enforce_models` ([AP-D16](#AP-D16)), and `yolo.model_for(alias, provider)` answers for any
  entry of the set and nil outside it.
- **Every notch.** The jail's channel carries the list in `YOLO_USE_PROFILES`, and an attach
  delivering one needs the `profile-sets` contract tag, so a jail an older yolo launched takes the
  restart-or-refuse disposition ([AP-D8](#AP-D8)). macos-user composes the same channel.
  `yolo host -- <agent>` and `yolo host env --agent <agent>` take the same `-p` and selection key,
  open aws-auth's doorway for a Bedrock entry anywhere in the set, fill a Bedrock entry's region
  from `~/.aws/config` as a primary's is, and on a withheld key offer to add the claiming profile
  to the agent's active set when that widened set composes ([AP-D19](#AP-D19)); `yolo host apply`
  renders the key's set into the agent's own files, leaving out a whole set it cannot render and
  saying what the key's bare list narrowed, as a launch does.

The launch names each set of more than one in order ("Active set for pi: zai, openrouter"), beside
the per-name profile lines, which answer for each entry what it reaches for the agent holding it.
What pi, opencode and oh-omp render from a set is in [per-agent delivery](#per-agent-delivery).

<a id="active-set-done-conditions"></a>**Live-session verification still owed.** Unit tests and
real-jail integration launches (`TestPiRunsOnEveryProviderOfItsSet`,
`TestPiRunsOnABedrockEntryAfterItsFirst`, `TestOpencodeRunsOnEveryProviderOfItsSet`,
`TestOpencodeRunsOnABedrockEntryAfterItsFirst`, `TestOmpRunsOnEveryProviderOfItsSet`,
`TestOmpRefusesACarriedEntryAfterItsFirst`) verify the rendered files, per-agent env files,
disclosures and refusals. No live pi, opencode or oh-omp session has been run to watch an
interactive switch between providers in a set, a child agent using a secondary entry's model, or
a saved secondary-provider pick surviving until that entry leaves the set.

> [!WARNING]
> **`autonomy` and `profile` are two kinds on purpose; do not merge them** ([OQ-1](#pv-oq-1)).
> Their bodies once looked alike, but their selectors have different authorities. The
> confinement notch selects an autonomy posture, which no config or CLI can reach; a profile
> arrives through channels a user — and, before the scope rule, an agent — can write. Merging
> them puts a notch-owned permission bypass behind a user-owned selector, and the dangerous
> direction is `-p autonomous` **at the host notch**, which hands a real host the agent's
> permission bypass.

### Routing a profile through the bridge: `via`

`via` is an optional profile field, on a pack's `kind: "profile"` and on a user `profiles`
entry alike. Its value names a **service pack**, and today the one that serves it is
`wire-bridge`. A profile with `via` sends its agent's model traffic through that service instead
of straight to the provider ([OQ-WG6](../design/wire-bridge-gateway.md#decision-ledger)):

```jsonc
// ~/.config/yolo-jail/config.jsonc
"profiles": {
  "pi-zai": { "provider": "zai", "via": "wire-bridge", "model": "glm-5.3" }
},
"profile": { "pi": "pi-zai" }
```

What it does, in order:

1. **The launch adds the pack.** Selecting the profile brings `wire-bridge` into the jail the way
   `needs` does, and says so (`+ wire-bridge (via of profile pi-zai, active for pi)`). A `via`
   naming a pack yolo does not ship, or one that declares no `via_address`, refuses the launch.
   Only an agent a selected pack installs counts: a `profile` entry for an agent the launch
   does not carry adds nothing ([WG-I10](../design/wire-bridge-gateway.md#WG-I10)). `yolo check`,
   config validation and `yolo config promote` resolve the same pack set
   ([WG-I11](../design/wire-bridge-gateway.md#WG-I11)).
2. **The agent gets its own URL.** Its derive receives `ctx.via_url`,
   `http://127.0.0.1:8216/agent/pi` here, and writes it as the selected provider's base URL. Only
   the agent whose active profile has `via` gets one. Every other agent, and every other provider
   row of the same agent, keeps its own URL.
3. **The bridge forwards to the provider unchanged**, adding the provider's own credential: its
   `api_key_env_name`, or a SigV4 signature for a `bedrock-runtime` upstream
   ([the via route](wire-bridge.md#the-via-route--one-route-per-agent-under-agentname)). It
   passes two wires through, OpenAI chat-completions and OpenAI Responses, and sends each
   request to the provider endpoint for the wire its path names
   ([WG-I20](../design/wire-bridge-gateway.md#WG-I20)).

The launch checks that the bridge can serve the agent before it starts anything. First it runs
the agent's own derives with `ctx.via_url` set, to see whether the agent's config points at the
URL at all. A derive decides which provider rows ride it: pi, oh-omp, codex and opencode keep
`openai-codex` on their own subscription client, and codex writes no row for a provider it
cannot reach. A via there changes nothing the agent sends
([WG-I15](../design/wire-bridge-gateway.md#WG-I15)). `yolo check` predicts every answer for the
`profile` key's selection; a `-p` is an argument to a launch that has not happened, so `check`
cannot see it.

| What the via does for the agent | Launch | `yolo check` |
| :--- | :--- | :--- |
| **Nothing**: the agent's config does not point at its via URL, for example pi with a via over `openai-codex` | warns on stderr that the via has no effect, and starts ([WG-I15](../design/wire-bridge-gateway.md#WG-I15)) | WARN |
| **Points the agent at a prefix the bridge serves no route for**: the provider declares neither wire, is not in the composed table, or is the ChatGPT subscription, whose credential a via route does not carry (the via agents yolo ships, pi, oh-omp, codex and opencode, each keep it on their own client) | refuses, naming the profile, the agent, the reason and the via URL ([WG-I13](../design/wire-bridge-gateway.md#WG-I13)) | FAIL |
| **Points the agent at a route with only the wire it does not prefer**, for example pi on a Responses-only provider such as `openrouter` | warns on stderr, naming the endpoint the provider lacks, and starts ([WG-I14](../design/wire-bridge-gateway.md#WG-I14)) | WARN |
| **Carries none of the agent's requests**: the agent's first protocol is neither via wire, as claude's and copilot's `anthropic` is, and its config does not point at its via URL | warns on stderr that the via sends none of its requests through the bridge, naming the agent's own switch for the provider's platform when its pack declares one (claude's `CLAUDE_CODE_USE_BEDROCK` for `aws-bedrock`), and starts | WARN |

The agent's **preferred wire** *(coined in [WG-I14](../design/wire-bridge-gateway.md#WG-I14))* is
the one its pack's first declared protocol names: chat-completions for `openai`, Responses for
`openai-responses`. For every shipped agent that is the wire its derive speaks on the via route, so
the third row's requests will fail. It is a warning, not a refusal, because the launcher reads the
wire off the declared `protocols`, not off what the derive writes, and a pack yolo does not ship
can write either. An agent whose first protocol is neither, such as claude or copilot, is never
refused: it gets the fourth row's warning when its config does not point at the via URL. That
matters for claude on a Bedrock provider, because a via turns claude's own Bedrock client off
([PP-D4](#PP-D4)) while no via route carries claude,
so claude starts on its own login. An agent that declares no protocols, such as agy, is not
checked: nothing in its pack reads the via URL.

`via` is a field, not an option: the provider's option census does not apply to it, and a user's
`via` replaces a pack-shipped one for the same profile name. It works for agents that take a base
URL and keep its path: pi, oh-omp and opencode, which speak chat-completions there, and codex,
which speaks Responses. claude and copilot already reach the bridge through its adapter routes,
which a via profile does not change, and no via route carries either of them. At the host notch
(`yolo host`) there is no bridge daemon, so the agent uses its own client. That holds even when `wire-bridge` is listed in `packs`: the
host clears every via address before any derive reads one
([WG-I12](../design/wire-bridge-gateway.md#WG-I12)).

### What a profile's subagents run on

`subagents` is an optional field on a `profiles` entry, a profile field like
[`via`](#routing-a-profile-through-the-bridge-via) rather than a provider option, so the
provider's option census does not apply to it. It is the one input to a child agent's model that
no launch can infer: a child otherwise starts on its parent's model, so one parent model cannot
route different children, and the model a child should use instead is a fact about what the user
wants, not about anything yolo can see.

It takes two halves, each naming a model by the SAME vocabulary the profile's `model` option
speaks — a bare alias or an exact id of the profile's provider, never a `<provider>/<id>`
spelling, because the derive resolves each against the selected provider alone and a value naming
another provider would be a child yolo let cross one:

```jsonc
// ~/.config/yolo-jail/config.jsonc
"profiles": {
  "zai-split": { "provider": "zai", "model": "glm-5.3",
                 "subagents": { "default": "glm-5.3-flash",
                                "roles": { "reviewer": "glm-5.3" } } }
},
"profile": { "pi": "zai-split" }
```

- **`default`** — the model a child that names none of its own starts on, replacing the parent's
  model, so a parent on a smaller-context model can start its children on a larger one.
- **`roles.<role>`** — the model one named subagent role runs on, pinned so that role runs
  nowhere else.

A profile that declares neither half is unchanged: children inherit the parent's model. `yolo`
REFUSES a `subagents` object that declares neither half, or that carries an unknown key, an empty
role name or an empty value, rather than skipping it — a declaration the user believes is routing
their children and is not is worse than a launch that stops and names the key.

pi is the one agent that reads the declaration today, through pi-subagents' block in its settings
derive ([per-agent delivery](#per-agent-delivery)): `roles` becomes each role's
`agentOverrides.<role>.model` and its own enforced, strict `modelScope.agents.<role>.allow`, and
`default` the child `defaultModel`. A value the provider's model list cannot resolve REFUSES the
render, naming the declaration (`subagents.default` or `subagents.roles.<role>`), the value, the
provider and the ids it declares — the same ladder the profile's `model` option goes through, so
an alias becomes pi's real id and a value pi would reject never reaches it. A provider that
declares no model list passes the value through verbatim, exactly as the `model` option does.

### Model lists shaped by packs

A pack can shape the model list of any provider, one another pack ships included, with a
`kind: "models"` contribution (`yolo config-ref` has the fields;
[OQ-BR12](../design/model-lists-and-pickers.md#16-decision-ledger)). It takes one verb: `add` appends model
entries, each naming its maker as `vendor`, or `only` keeps just the ids it names. A company
ships its model policy this way once, instead of every engineer copying a list into their own
config:

```jsonc
{ "kind": "models", "provider": "bedrock", "add": [
    { "id": "global.anthropic.claude-opus-5-5", "vendor": "anthropic", "name": "Claude Opus 5.5" },
    { "id": "global.moonshot.kimi-k3", "vendor": "moonshot", "name": "Kimi K3" } ] },
{ "kind": "models", "provider": "bedrock", "only": [
    "global.anthropic.claude-opus-5-5", "global.moonshot.kimi-k3" ] }
```

A list an `only` narrowed is each agent's exact menu for that provider wherever the agent allows
one ([§14.1](../design/model-lists-and-pickers.md#141-the-table)): claude's `modelPicker` (on its
own Bedrock client, the list's Anthropic models), an extension registration in pi, a `whitelist`
in opencode (its own Bedrock client's row included) and an `enabledModels` scope in oh-omp. The
model yolo names for an agent to start on is the list's default entry, even when the `only`
dropped the model the profile names: the profile's `model` when the list holds it, else the
`default` alias, else the first entry. codex gets that start, and on `openai-codex` its menu is
the narrowed list too; copilot gets that start and nothing else. The
one exception is claude with `enforce_models` off, which keeps the start pin it had before the
`only` (what should replace it is [OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3)'s). A
list a pack only ADDS to keeps today's rendering beside the agent's own catalog; what it
should show instead is an open question ([OQ-MM1](../design/model-lists-and-pickers.md#OQ-MM1)).

**`enforce_models`** is a profile field, like `via`, that decides whether a narrowed list also
REFUSES other models. It defaults to on: claude's allowlist (`availableModels` with
`enforceAvailableModels`), opencode's whitelist and pi's extension then turn away a model outside
the list. On `openai-codex` claude's allowlist and pi's refusal hold whether or not an `only`
narrowed the list, since there the list is each one's whole menu for the provider, and pi's
refusal lives in the registration that also carries the subscription login
([MM-D23](../design/model-lists-and-pickers.md#MM-D23)). Off (`"enforce_models": false`), the list only shapes the menus, and opencode's menu is not narrowed at
all, since its whitelist cannot hide without refusing. `yolo check` warns about each provider
the switch leaves unnarrowed this way, naming the profile: one whose list an `only` narrowed, and
`openai-codex`, whose whole list is opencode's menu there and which opencode's pack names in its
program's `exact_menu_refuses` ([pack-system.md](pack-system.md#exact_menu_refuses),
[MM-D29](../design/model-lists-and-pickers.md#MM-D29)). With the switch off claude's start pin
returns, on `openai-codex` and under an `only` alike, wherever the profile's `model` or the
provider's default names a model: no allowlist then keeps an off-list saved model from starting,
so a `/model` choice lasts one session. On `openai-codex` the switch governs
claude's allowlist too. On claude's own Bedrock client the refusal is claude's alone, client side,
with [the four gaps](../design/model-lists-and-pickers.md#142-what-each-row-rests-on) that come
with it, so a repository's `.claude/settings.json` can widen or switch it off. pi's refusal is
its extension's: a model outside the list typed with `--model` ends its turn with an error naming
the list and the switch, before any request leaves
([MM-D21](../design/model-lists-and-pickers.md#MM-D21)). A session saved on such a model is not
resumed on it: the list is pi's whole registration for the provider, so pi says it could not
restore the model and uses another. A list whose models run on more than one pi api, such as
`github-copilot`'s, is refused too, through `ModelRuntime.prototype.composeProvider`
([ML-D18](../design/model-lists-and-pickers.md#ML-D18)). The refusal does not hold under
`pi --no-extensions`. Should the extension find neither one pi stream for the whole list nor
`composeProvider`, pi shows the menu and says once per load that it cannot refuse there. oh-omp
does not refuse yet:
`--model` still runs a model outside the scope.

**`pin_model`** is a profile option (`"pin_model": "true"`) asking claude to START every session
on the profile's model. Where claude's allowlist renders it is off by default, since the
allowlist already replaces an off-list saved model with Default, and a pinned start overrides a
model chosen with `/model` at every launch
([MM-D3](../design/model-lists-and-pickers.md#MM-D3)). Elsewhere today's start pin stays until
[OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3) is ruled. The shipped providers that declare
options declare `pin_model` too, so a profile over them may set it.

**`yolo check` checks the lists against the agents' own catalogs**
([MM-D16](../design/model-lists-and-pickers.md#MM-D16)). Every model id a composed provider lists,
the shipped lists included, is looked up in the **model catalog** of each installed agent: the
model ids the agent knows with no network, read from the files its pack names in `model_catalog`
([pack-system.md](pack-system.md#model_catalog)). An id no catalog knows is one warning per
provider, never a refusal; when no catalog could be read, one skip says the check could not ask
and why. Nothing is run and no network is reached: in a jail the check reads the jail's npm
install, at the host yolo's floor copy when the floor holds the one `yolo host --` runs, so an
agent not installed yet, or one the floor holds no entry for, is one it could not ask. A
provider every endpoint of which is on this machine (`localhost`, a loopback address,
`host.containers.internal`) is left out, since its ids are the ones your own server serves
([MM-D20](../design/model-lists-and-pickers.md#MM-D20)). Today only pi's pack declares a catalog:
no other shipped agent's package was found to ship one as a file
([MM-D19](../design/model-lists-and-pickers.md#MM-D19)). No launch makes a model-list network call.

### The `profile` modifier

Two kinds take `profile: "<name>"`, and each asks a different holder of the name whether it is
active; `env` also takes the provider-keyed gate, `platform: "<platform>"`. An inactive gate is a
**clean skip** — no error, no orphan report — because selection is the optionality.

| Gate | Active when | Why that key |
| :--- | :--- | :--- |
| `profile` on `config-overlay` | the name is the profile active for the **target surface's owning agent** (the `agent` half of `agent/name`) | the surface names an agent, so the surface is what the gate asks |
| `profile` on `env` | per AGENT: the name is the profile that agent selected, and the pack is either the one installing that agent's CLI or a pack installing no CLI at all | an env has no surface to name an agent, so the delivery names one: the agent's own env file ([the credential gate](#the-credential-gate)) |
| `platform` on `env` | per AGENT: the provider that agent's profile resolves to declares that [`platform`](#the-platform-what-service-a-provider-is), and the pack is the agent's own or installs no CLI | a provider fact must reach every profile over the provider and every provider of the service, which a name gate misses (trap [D5](#D5), [`OQ-BR8`](#OQ-BR8)). `packs/aws-auth` ships the CLI-less case: its pointer gates on `aws-bedrock` |

A contribution carries one gate at most. **No shipped pack uses the `profile` gate** since
2026-09-29: every use was a provider fact a second profile over the same provider lost, and each
moved onto the provider ([PP-D2](#PP-D2)). It stays
for a pack of your own whose variant really is a name, and
`TestNoShippedPackKeysAFactOnAProfileName` keeps the shipped packs off it.

Every other kind **refuses** the field, because a modifier nothing reads is an
accepted-and-ignored declaration. That includes the kinds that cross the boundary — `mount`,
`state`, `loophole`, and every host read — which are reviewed when a pack is approved: a launch
flag that switched one on would be a claim the reviewer never saw. A profile stays inside the
claims its pack already made.

The env half folds **per agent and per pack, in delivery order**: the pack's unconditional
`env` keys, then its gated ones satisfied for that agent, so a pack's variant overrides its own
default without a load error ([OQ-8](#pv-oq-8)), while a *later* pack's unconditional value
still beats an *earlier* pack's gated one. `packload.EnvFold(packs, selection, agent)` is the one
definition of that order, agent `""` being the shared fold every process receives, and both
notches reduce the same sequence. Provider variables from the agent's env derive are layered
after the fold, as the more specific intent. Env values are literal strings; a removal has no
spelling in a pack's env map (only a derive's `ctx.tombstone` removes, which the per-agent env
file spells as `unset`).

<a id="the-wide-pass-is-gone"></a>

> [!NOTE]
> **The launch-wide "wide pass" is gone (trap D2, closed).** It matched a gated env against any
> bin the launch installed, so `-p codex=bedrock` fired `packs/claude`'s
> `CLAUDE_CODE_USE_BEDROCK` jail-wide. Ruled out by
> [`OQ-BR4`](#oq-br4) and built with the credential
> gate: a satisfied gate delivers to each agent whose selected profile satisfies it and to no
> other, and the CLI-less case stays reachable.

The config-overlay half composes the provider's facts rather than restating them
([OQ-PT3](#oq-pt3)): a pack that routes an agent through a provider ships the provider entry
and the profile, and the agent's own derive writes the address — `packs/zai` carries no
overlay literal. `config-overlay` plus `profile` is also **the** cross-pack mechanism: a
contribution to another pack's surface, with collision detection, per-key provenance
(`config-overlay:<pack>` in `yolo config diff`), a footprint row and a fixed layer. There is no
second, fragment-shaped kind for it ([OQ-16](#pv-oq-16)).

Which table the overlay gate reads depends on the notch ([OQ-17](#pv-oq-17)). In a jail it is
the table the launcher emitted, `YOLO_USE_PROFILES`, which is the render that actually
happened. At the host notch — `yolo host apply` and `yolo config diff` — it is the **user-scope**
`profile` key alone, because a gated overlay rewrites the user's real config files — and can
rewrite where an agent sends the credentials the user already holds (`ANTHROPIC_BASE_URL`).

### Two channels, split by payload type

A profile's payload goes where its type can survive (the payload-type principle, under
[Principles](#principles)). **Configuration** — endpoints, model aliases, `wire_api`,
permissions, flags an agent reads from its settings, and the *name* of a credential variable —
rides the agent's config surface, reached by the agent derive or by a gated `config-overlay`.
**Environment** — credential values, process flags, and unsets — rides the process env,
through the env derive or a gated `env`, and reaches only a process yolo launches: `yolo --`,
`yolo host --`, or the host wrapper.

claude on `bedrock` is the worked example, and it uses both channels ([D8](#pv-d8)). The profile
names the `bedrock` provider, which `packs/bedrock` ships with no endpoint, so it is never a
credential requirement, with `"platform": "aws-bedrock"`, and with a `region_env_name`, so a
region is ([the region preflight](#the-region-preflight)). Its region comes from the user's
`providers.bedrock` entry, the environment or the host's `~/.aws/config`
([the region file](#the-region-file)), and its model list is the pack's
([the shipped Bedrock provider](#the-shipped-bedrock-provider)). claude's settings derive puts
`CLAUDE_CODE_USE_BEDROCK` into the `env` block of `claude/settings`, so a bare `claude` outside
yolo still runs in Bedrock mode; claude's env derive sets the same variable for a yolo-launched
process, beside `AWS_REGION` and any model id the profile names among the Anthropic entries; and
`packs/aws-auth` contributes its
credentials pointer on a `platform` gate. All three key on the provider's platform, not on the
profile's name, so a profile of your own over `bedrock`, or a Bedrock provider of your own, gets
the same ([`OQ-BR8`](#OQ-BR8)). The switch also needs
claude's own transport: a profile over the same provider that routes through the wire bridge
(`via`) gets the pointer and not the switch
([PP-D4](#PP-D4)). claude speaks `anthropic`, which
the via route does not pass, so on the shipped `bedrock` such a profile routes claude at the
bridge's adapter address, composed for the via, and the bridge reaches Bedrock by region
([`wire-bridge-gateway.md` WG-I39](../design/wire-bridge-gateway.md#WG-I39)). On a Bedrock provider
whose anthropic address is its own, the bridge carries none of claude's requests, and the launch
says so ([what the via does](#routing-a-profile-through-the-bridge-via)). Until 2026-09-29 the switch rode a
`profile: "bedrock"` gated `env` and `config-overlay` pair. Claude Code honors the settings file's
`env` block before its first API call ([OQ-4](#pv-oq-4)).

> [!NOTE]
> **MEASURED 2026-09-29: Bedrock mode on real credentials. UNMEASURED: the settings-only
> path.** In the live-login try-out a jail's claude ran in Bedrock mode on credentials `aws-auth`
> served from a live `aws sso login`
> ([`agent-credentials.md`](agent-credentials.md#sso-chain-order)).
> That claude, like every yolo-launched one, had `CLAUDE_CODE_USE_BEDROCK` in its process env as
> well as in the settings file. [OQ-4](#pv-oq-4) was measured with `ANTHROPIC_BASE_URL` as the
> witness variable — a controlled listener run showed a settings-only value producing traffic
> identical to the process-env control — and `CLAUDE_CODE_USE_BEDROCK` rides the same mechanism,
> but a settings-only Bedrock run on real credentials, a bare `claude` outside yolo, has no record.

### What the launch checks and prints

A selector that silently selects nothing looks exactly like one that works, so each spelling
that can be mistyped is checked against the right set, and each check is fatal:

| Spelling | Checked against | Where |
| :--- | :--- | :--- |
| a `profile` **key** other than `"*"` | the CLI names every **resolvable** pack installs — selected or not | config validation (`yolo check` and every launch); at the host notch (`yolo host --`, `yolo host env`, `yolo host apply` and its automatic run at a wrapped launch, `yolo config render --at host`) the provider and profile section of the same validation over user scope (`config.ValidateProviderSection`), with the launched command's own key refused first, adding the `-p` spelling that is legal (`config.UnknownProfileKey`) |
| `-p <cli>=<name>` | the same namespace | launch preflight (`checkProfileTargets`) — a flag never reaches config validation |
| a selected profile **name** | the declared set: selected packs' profiles plus the user's `profiles` | launch preflight, both notches |
| a `-p`/`--profile` with **no value** (trailing, followed by `--`, or `--profile=`) | nothing: it is refused as "`-p` needs a value", exit 2 | the front door, both notches, through one value-flag reader that `--at`, `--network` and `--with-credentials` share |
| a **list** (`-p pi=a,b`, a `profile` array) | the grammar (no element before a pair, no empty entry: exit 2), then whether the CLI holds a set and [the set's own rules](#an-active-set-several-profiles-for-one-agent) | the front door's parser; config validation and `checkProfileTargets` for the CLI; `packload.ProfileSetProblems` after resolution, at both notches and in `yolo check` |

The key check answers against the **universe**, not the selection: whether a string names a real
CLI is a fact about the packs this machine can resolve, while selection only decides whether a
contribution renders. When the universe cannot be enumerated — a configured pack that does not
resolve — the key check steps aside; that pack is refused on its own terms, first and louder. A
**bare** `-p <name>`, like the `profile` key's `"*"` or string form, is not checked against
anything but the declared set: on the run path it keys the name onto every provider-consuming CLI the selected packs
install that no pair beside it names (for the key, no named entry beside `"*"`), never onto the
command after `--`, so there is no CLI name in it to mistype. At the host notch both reach the one
command after `--` only when a selected pack installs it. For any other command a bare `-p` is
refused, naming the grant that is legal there, `--with-credentials`
([the host notch](#the-credential-gate)); the key's `"*"` or string form simply does not reach it,
so that command runs with no profile and nothing is refused.

When anything is selected, the launch prints one line per distinct profile name. It names the
selected packs that **declare** the name (or says your config's `profiles` does), and then, for
each agent the profile table keys to it, the provider its selection resolved to and how that
agent reaches it at this notch:

```text
Profile bedrock: declared by bedrock; claude → provider "bedrock", through claude's own "aws-bedrock" client; pi → provider "bedrock", through pi's own "aws-bedrock" client
```

The route is what the launch composed, read from declarations: the endpoint protocol resolution
paired (`on its "openai" endpoint`), a via that serves the agent here (`through pack
"wire-bridge"'s via route`), the agent's own client for a provider named only by its platform, or
its own client for a provider that re-points nothing. **A platform is bound by the agent's pack**:
it ships a provider of that platform, needs a selected pack that does, or declares its program's
switch or region variables for it; every shipped agent pack that binds Bedrock needs
`packs/bedrock` ([the shipped Bedrock provider](#the-shipped-bedrock-provider)). A **warning** follows
the line, naming why and the fix, in two cases:

- the provider names no endpoint, only a platform, and no selected pack binds that platform for
  the agent, so the selection configures nothing for it (copilot under `-p bedrock`, which has no
  Bedrock client of its own, in a launch with no wire bridge to
  [carry it](#bedrock-through-the-bridge-on--p-bedrock)). `yolo host --` then opens no credential
  doorway for that agent either ([HS-D23](host-notch-services.md#HS-D23)). The warning
  also says where the selection came from and how to undo it there: the `profile` key's file and
  line with the key respelled to select none for that agent
  (`"profile": {"*": "bedrock", "copilot": null}`), or, for a `-p`, the `-p copilot=` that does.
  At `yolo host`, a typed `-p` is undone by leaving it out, or by making it `-p copilot=` when the
  key selects for the command too; in a
  jail, whose user config is a read-only copy, the key's spelling goes in the host's user config
  ([PP-D12](#PP-D12); a bare `-p X` names every agent it cannot reach on one line and never
  refuses, [`OQ-PP3`](#OQ-PP3));
- the provider names no endpoint, so [the credential preflight](#the-credential-preflight) asks
  nothing of it, and none of the credential variables it claims reaches the agent at this notch.
  The warning names them, and names the withheld pointer that would carry one when there is one
  (aws-auth's, with its loophole off). "Reaches" is what that agent receives: in a jail its own
  delivery and a container's `-e` pairs, at `yolo host` the environment the exec hands it, the
  shell included. A carried agent ([the carrier](#bedrock-through-the-bridge-on--p-bedrock)) is
  asked too, though the bridge's address is an endpoint of what it sees, because the bridge
  sends its requests on with the credential that reaches it.

It never says *honored* ([OQ-10](#pv-oq-10)): a binding is a declaration, and what a derive does
with the string is unobservable from the launcher. The every-pack **received** list the line used
to carry is gone: the table does reach every pack's derive whole, which is true of every launch
and so told no one anything, and on 2026-09-29 it listed fifteen receivers for a `yolo host -- pi`
that started with no model and no key. An attach that delivers a profile prints the same line, and
so do `yolo host --` and `yolo host env`, over the one profile their launch selects
(`packload.ProfileDisclosures`, the one function every notch calls). It is a disclosure, so no
flag hides it ([OQ-RO3](report-tiers.md#why-its-this-way)).

The host notch also runs the [OQ-SSO8](agent-credentials.md#sso-decision-ledger) override check
a jail launch runs: a pack's env contribution delivered beside a variable the pack declares
overrides it refuses `yolo host --`, and `yolo host env` prints the same refusal without
refusing. The one input that differs is the invoking shell, which the agent `yolo host` execs
inherits, so a variable exported there counts as delivered at the host and never in a jail. A
pointer the host withholds because nothing there serves it has nothing to override. The one it
serves does: since `yolo host --` opens aws-auth's adapter for an agent on a Bedrock provider
([`host-notch-services.md` §4.8](host-notch-services.md#48-yolo-host)), a Bedrock
bearer or a static key pair exported beside that pointer refuses the launch as in a jail, and
`yolo host env`, which opens nothing, withholds the pointer and refuses nothing.

### A switch in the agent's own config

An agent can be switched onto a provider platform by its own settings, whatever yolo selects:
Claude Code reads `CLAUDE_CODE_USE_BEDROCK` from the `env` block of `~/.claude/settings.json`,
which reaches a jail as `claude/settings`' host layer and is claude's own file at `yolo host`.
yolo obeys a switch you wrote and deletes nothing it did not write; one it wrote itself it removes
when it stops asserting it (below). When the switch is on (JSON `true`, `1`, or
`1`/`true`/`yes`/`on` in any case) and claude's selected provider is not of that
platform, the credential gate sends claude none of that platform's credentials, so the launch
prints one line naming the conflict and both fixes
([PP-D1](#PP-D1), ruled 2026-09-29):

```text
claude: ~/.claude/settings.json sets CLAUDE_CODE_USE_BEDROCK, which puts claude on its own "aws-bedrock" client, but no "aws-bedrock" provider is selected for claude, so yolo delivers it none of that platform's credentials: select one (-p bedrock), or remove CLAUDE_CODE_USE_BEDROCK from ~/.claude/settings.json (yolo leaves it alone).
```

That line, and the two forms below, are `yolo host --`'s. **In a jail the switch never reaches
claude** ([PP-D13](#PP-D13), ruled 2026-10-11): the
jail composes your host copy without its [provider keys](#provider-keys-the-selection-decides-them),
so the profile selection decides them there. Your file is not edited. A jail launch says so instead:

```text
claude: ~/.claude/settings.json sets CLAUDE_CODE_USE_BEDROCK, which would put claude on its own "aws-bedrock" client, but no "aws-bedrock" provider is selected for claude, so this jail leaves it out of claude's settings (in a jail the profile selection decides it, and ~/.claude/settings.json is unchanged): select one (-p bedrock) to use that platform here.
```

**A switch yolo wrote is named as yolo's.** `yolo host apply` writes claude's switch into your real
`~/.claude/settings.json` while claude's host selection (the `profile` key) is on a Bedrock provider
([D8](#pv-d8)), and records the value it wrote at `/env/CLAUDE_CODE_USE_BEDROCK` in the host's
computed-leaf record, beside the provenance record
([HC-D25](host-agent-environment.md#HC-D25)). When the file holds that recorded value, the
line says `yolo host apply` wrote it for claude's host selection, and that applying with claude on
a provider of another platform removes it, instead of telling you to remove a key of yours:

```text
claude: ~/.claude/settings.json sets CLAUDE_CODE_USE_BEDROCK, which `yolo host apply` wrote there for claude's host selection, and it puts claude on its own "aws-bedrock" client, but no "aws-bedrock" provider is selected for claude, so yolo delivers it none of that platform's credentials: select one (-p bedrock), or run `yolo host apply` with claude on a provider of another platform, which removes it.
```

That apply does remove it: a leaf the settings derive stops asserting is cleared when the file
still holds the value yolo wrote. A switch you wrote before yolo asserted it, or changed after, is
never recorded and never removed.

**Where no host apply renders** — `host_management` is `"none"`, which is also the unset key, on a
home an earlier yolo wrote into — that apply refuses, so the line names removing the key by hand,
or `yolo host apply --revert`, which takes out the values yolo's records say it wrote, this one
included ([CO-D16](config-ownership.md#CO-D16)). ⚠ Switching such a home
straight to `"own"` with claude already off Bedrock does not remove it either: the first owned
apply adopts the file as it finds it, and the switch becomes a captured key of yours.

The `-p` it offers is a declared profile over a provider of that platform that routes through no
via service; with none declared it says to select a provider of that platform. It is a disclosure,
never a refusal: every jail arm prints it beside the provider preflight (the fresh container
launch, the attach and every macos-user invocation) and `yolo host --` before its preflights, so a
launch they then refuse still says it. At `yolo host` your own credentials may still serve claude,
which is why the line says what yolo delivers rather than that the launch will fail. `yolo host
env` and `yolo host apply` launch nothing and print nothing.

Core knows no agent's file or variable: the switch is the agent pack's declaration, a `program`
contribution's `platform_switches` (`{platform, surface, pointer}`; packs/claude declares
`aws-bedrock` at `/env/CLAUDE_CODE_USE_BEDROCK` in `claude/settings`, a `readsHost` surface), and
`packload.PlatformSwitchConflicts` reads it from your own copy of that file. That launcher check
cannot see the file the jail composes, so **the jail boot checks it too**, over the settings file
it has just rendered, whatever layer the switch came from (a pack's `config-overlay`, or anything
else). The boot prints one warning naming the switch, its layer and the fix:

```text
claude: ~/.claude/settings.json, as this boot rendered it, sets CLAUDE_CODE_USE_BEDROCK (from pack "switcher"'s config-overlay), which puts claude on its own "aws-bedrock" client, but no "aws-bedrock" provider is selected for claude, so this launch delivered it none of that platform's credentials and its requests will fail: select a provider of that platform for claude, or drop pack "switcher" (or its profile gate) from this launch.
```

A switch captured from an in-jail edit, or set in your host copy, never reaches that file: it is a
provider key ([below](#provider-keys-the-selection-decides-them)). A switch exported in the process
environment is the selection's too: every launcher sets it as the profile says.

### Provider keys: the selection decides them

A **provider key** (a term coined here, for the fault below) is a setting in an agent's own config
that the agent's provider selection decides. At a jail, neither a captured in-jail edit nor your
own host copy of the file may set one. The value the agent's derive asserts for this selection
lands, and otherwise the key is absent. A provider key works like a managed key: set it through a
profile. A pack declares its programs' provider keys
in a top-level `provider_keys` object keyed by program bin (`{"claude": [{surface, pointer}, …]}`,
or `{surface, pointer, platform, matches}` for a key whose values only one platform serves). It is
top-level, not on the `program`, so an older yolo ignores the key instead of skipping the whole
program. Every `platform_switches` entry is one too, without being restated. packs/claude declares its provider switches (`CLAUDE_CODE_USE_BEDROCK`, `_VERTEX`,
`_FOUNDRY`, `_ANTHROPIC_AWS`, `_ANTHROPIC_GOOGLE_CLOUD`, `_MANTLE`), the auth-skip and base-URL
overrides, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_API_KEY`, the AWS region and credential chain, and
the model keys (`model`, `ANTHROPIC_MODEL`, the tier pins). The model keys are dropped only while
claude is off `aws-bedrock` and only when they hold a Bedrock-only id (`global.anthropic.…`, a
Bedrock ARN), so a subscription model you picked with `/model` stays yours.

When a boot drops a captured value, it says so in one line, and the drop is persisted:

```text
claude/settings: dropped the captured in-jail edit env.CLAUDE_CODE_USE_BEDROCK = "1" from ~/.claude/settings.json: claude's provider selection decides that key, so no captured edit may set it (it is absent unless the selected provider sets it). `yolo config diff claude` shows the captured edits that remain; `yolo config reset claude` discards them all.
```

Measured fault this closes (2026-10-11): `"profile": {"*": "bedrock", "claude": null}` selected
Claude's subscription, and the launch delivered claude no AWS credentials. The capture overlay
still held `env.CLAUDE_CODE_USE_BEDROCK` from an earlier Bedrock render, so Claude Code ran on
Bedrock without credentials, and its first request timed out after thirteen minutes. Every
change to a capture overlay is now logged
([the capture log](config-migration-to-prism.md#the-capture-log)).

**A capture never records one** ([PP-D15](#PP-D15),
ruled 2026-10-11). `yolo config capture` and the capture at a jail's teardown refuse an in-jail
edit at a provider key, log it in the capture log, and say so:

```text
claude/settings: not captured: env.CLAUDE_CODE_USE_BEDROCK = "1" in ~/.claude/settings.json is a provider key, which claude's profile selection decides; set it through the profile (yolo config-ref: profile/providers). The edit lasts only until the next boot, which names it again.
```

Nothing blocks the edit itself: Claude Code rereads its settings file while it runs, so the edit
takes effect at once and lasts until the next boot, which renders the selection's value and names
the edit. A capture refuses only the unconditional keys; the model keys depend on the selection,
which a capture does not read, so the boot decides them.

**Your host copy, in a jail** ([PP-D13](#PP-D13),
ruled 2026-10-11). While host management is off, your own `~/.claude/settings.json` is folded into
the jail's as its host layer. The jail composes it without its provider keys, and the boot names
each one it left out, with your file:

```text
claude/settings: your host ~/.claude/settings.json sets env.CLAUDE_CODE_USE_BEDROCK = "1", and in a jail claude's provider selection decides that key, so this jail's copy leaves it out (it is absent unless the selected provider sets it). Your host file is unchanged; to use it here, select a profile that sets it (`yolo config-ref`: profile, providers).
```

A key the selection sets to the same value is not named. Under host management the host copy is
yolo's own render, which a jail never folds in, so nothing changes there. Not reached, by
[PP-D1](#PP-D1): your real file, which yolo never
edits, and `yolo host apply`'s render of it, which obeys your own keys.

**The agent's process environment, at every notch**
([PP-D14](#PP-D14), ruled 2026-10-11). A pack's
top-level `provider_env` names, per program bin, the object in the program's own config whose
members are its environment variables (packs/claude: `{"claude": {"surface": "claude/settings",
"pointer": "/env"}}`). Every provider key directly under that object is then also a **provider
variable**, which every launcher of the agent sets exactly as the selection says, whatever the
launching shell held. That is a jail's launcher, macos-user's, and `yolo host --`. So a claude
started from a Bedrock claude's shell follows its own profile:

- a value the agent's composition sets is exported as is, not as a default;
- a variable it does not set is removed, unless the selected provider reads it from the
  environment itself (a credential it claims, such as `AWS_PROFILE` for Bedrock, or a region of
  its platform);
- a model variable holding a Bedrock-only id is removed only while the agent is off Bedrock, so
  `ANTHROPIC_MODEL=opus claude` keeps your model.

The launch names what it replaced or cleared, once:

```text
yolo: claude: replaced or cleared CLAUDE_CODE_USE_BEDROCK: claude's profile selection decides its provider variables. To change them, select a profile (yolo config-ref: profile, providers).
```

`yolo host --` says `yolo host: cleared CLAUDE_CODE_USE_BEDROCK from claude's environment: …`. In
a jail the values are in a second per-agent file,
`~/.config/yolo-agent-env/provider-keys/<agent>.sh`, which the launcher sources after the agent's
env file. It is written for every agent whose pack declares provider variables, including one with
no profile. `yolo host env` prints the composition and nothing about what a launch clears.

## What this does not license

- **No grant from the private set.** `[env.secrets]` says where a variable is declared, not which
  process may hold it ([OQ-ES5](#OQ-ES5)
  stands), and it is not access control within a jail's uid: every file a vehicle writes is
  readable by every process of that uid. A private name nothing claims has no per-launch
  spelling; `--with-credentials` stays by provider.
- **No reopening the `wire_api` enum** as a free string — that restores the
  pass-through-verbatim failure the closed vocabulary closed.
- **No agent names in core.** The protocols an agent speaks are declared by that agent's pack
  and spelled by its derive, never held in a Go table; `internal/agentenv`'s agent→protocol map
  was deleted with the placeholder vocabulary it existed to serve, and `internal/agentenv` is now
  only the environ overlay both notches share.
- **No cross-pack fragment kind.** A pack reaching another pack's surface does it through
  `config-overlay`, gated by `profile` when it is conditional. A kind that targets "a pack"
  rather than a surface cannot say which file it lands in, which layer, who wins a shared key,
  or what `config diff` shows — the four questions `config-overlay` already answers.
- **No provider written anywhere but a `provider` contribution or the `providers` key.** A pack
  names a provider; it never inlines one in an untyped payload, where every check the typed
  schema buys (the URL rule, the `wire_api` set, the name-only credential pointer) would be one
  nesting level away from bypassed.
- **No profile-conditional boundary claims.** The modifier gates `env` and `config-overlay`
  only; making a mount, a host read, state or a loophole conditional on a launch flag would let
  an approved pack claim something its reviewer never saw.
- **No profile on launch flags.** The `launch` kind is retired; a pack's launch flags live only
  in its autonomy postures, where the confinement notch can withhold them, and a
  profile-switched flag would be one no notch could take away.
- **No stacking of variants.** An [active set](#an-active-set-several-profiles-for-one-agent)
  gives an agent several providers to switch between, but nothing composes two profiles onto one
  key: each entry is its own provider's, the primary decides what a fresh session starts on, and
  a set refuses two entries on one provider or one regional platform. Merging two variants on a
  key would need a precedence rule between them, and no use case has asked for one.
- **No two provider entries sharing one key.** One service is one provider: one key, and the
  shape axis inside the entry as `endpoints.<protocol>` ([OQ-Z2](#oq-z2)).
- **No endpoint that nothing serves.** An `anthropic` endpoint on a chat-completions provider is
  legitimate only because the wire bridge's adapter declares and serves it; a hand-declared
  endpoint with neither a service nor a bridge behind it is a lie the derives faithfully
  propagate (`yolo check` warns about a user's jail-local one,
  [`wire-bridge.md`](wire-bridge.md#needs--a-conditional-pack-dependency)).
- **No option that no reachable agent reads.** An option exists to be consumed by some agent's
  derive; one nobody reads is dead weight that reads as a promise ([D-4](#reach-d-4)).
- **No env reference form in user-written config.** The credential's name crosses and the
  value is hydrated per derive invocation; ambient process env is not a config-rendering input
  ([OQ-Z3](#oq-z3)).
- **No provider registry or discovery.** Providers are shipped by packs or written by hand.
- **No secrets scanner.** The schema is the mechanism; a user who wants a content tripwire runs
  one in CI over the same files.
- **No gating the catalog on selection.** The directory is the feature; pi and opencode have
  interactive pickers that browse it.
- **No clearing a value yolo did not write.** The selection record is the whole authority for a
  [deselection clear](#deselection-clear-what-yolo-wrote-keep-what-the-user-wrote): no record, or
  a corrupt one, means no claim, and a value the user changed is never cleared.
- <a id="no-launch-time-model-id-refusal"></a>**No refusing a launch because a config holds a
  model id outside the selected provider's `models`.** It would catch deselection residue loudly,
  but it also refuses every legitimate hand-picked model, and a launch-time check cannot see a
  mid-session `/model` switch at all. An enforced model allowlist is the wire bridge's job, which
  sees every request ([`OQ-WG3`](../design/wire-bridge-gateway.md#decision-ledger), ruled, and built
  2026-09-30 as [WG-I40](../design/wire-bridge-gateway.md#WG-I40)).
- **No value schema for options** — a typechecker in core is `wire_api`'s enum one layer up.
- <a id="what-the-credential-gate-does-not-do"></a>**No revoking a credential from a running
  jail, and no protecting an agent from itself.** The [credential gate](#the-credential-gate)
  governs a launch: a value already exported into a live shell is not un-exported by rewriting
  the file it sourced, and an agent reading a credential from a file yolo did not write is
  outside it. It is not a secrets manager either; `env_sources` stays what it is.
- **No silent narrowing.** A launch that withholds a credential the user configured says so, as
  a disclosure rather than a debug line, naming the variables and never their values.
- **No curated model list from the menu half of the gate.** Writing opencode's
  `enabled_providers` for the selected provider is a credential-scope act with a catalog-shaped
  mechanism, and it must never grow into yolo choosing models.
- **No change to which config scope `env_sources` is read from.** The host reads user scope and
  the jail the merged config; the gate works within that asymmetry.
- **No credential VALUE in any composed or wire table.** The name crosses; the value is
  hydrated per derive invocation and in the 0600 env files (`yolo-user-env.sh` for an
  unclaimed value, the selecting agent's own file for a claimed one) only.

> [!WARNING]
> **Three derives currently breach that last line.** The pi, opencode and copilot derives fall
> back to a literal `options.api_key` when a provider names no `api_key_env_name`, and core
> validates no option value, so a key written there is accepted, crosses in `YOLO_PROVIDERS`,
> and lands in the agent's file or environment. The invariant stands and the fallback is the
> drift: do not document it as a supported spelling.

## Why it's this way

Rulings a future change would otherwise undo, kept with their original IDs (cited from code
comments and sibling docs). Every row has its own anchor; `#why-its-this-way` still resolves for
older links.

| Ruling | Why it holds |
| :--- | :--- |
| <a id="oq-pt1"></a>[OQ-PT1](#oq-pt1) — three canonical names, nobody's dialect | A pass-through cannot work by accident; borrowed spellings cannot be translated because none is canonical. |
| <a id="oq-pt2"></a>[OQ-PT2](#oq-pt2) — refuse the composed `base_url`+`endpoints` pair | The shorthand-as-override is the ambiguous spelling once more than one protocol exists; per-field override is spelled `endpoints.<protocol>.base_url`. Retiring the shorthand outright finished this ruling rather than reversing it. |
| <a id="oq-pt3"></a>[OQ-PT3](#oq-pt3) — a profile-gated `config-overlay` composes the provider's fact rather than restating it | A URL literal in an overlay is a second copy of a provider fact, and the two drift; `packs/zai` ships the provider and the profile and no overlay. |
| <a id="oq-pt4"></a>[OQ-PT4](#oq-pt4) — the credential requirement follows catalog membership | Pack presence means in the dictionary; a `null`-dropped provider leaves the dictionary and the requirement together. |
| <a id="oq-pt5"></a>[OQ-PT5](#oq-pt5) — `--timing` takes the timing meaning; `-p`/`--profile` are name-only | The overloaded parse cost two fix commits; the heuristic is deleted, not made careful. |
| <a id="oq-pt8"></a>[OQ-PT8](#oq-pt8) — `kind: "profile"` is `{name, provider}` and nothing else | A config patch, launch flags and an env map were never a profile; as contributions gated on a profile name they live in the kinds that own those channels, and the CLI-less reachability defect goes with the body rather than being guarded. A `config` on a profile is refused with the migration named. Superseded for `pack.toml` by [OQ-PP1](#OQ-PP1) ([RC-D69](config/rulings.md#RC-D69)): packs declare `[providers.<id>]` with aliases and `variants`, and `[[profile]]` is retired to legacy-read. |
| <a id="oq-pt9"></a>[OQ-PT9](#oq-pt9) — everything goes to the derive, credential included | The sandbox never was the boundary: a derive already controls `mcp_servers` commands, and a fetched pack's `env` is granted in-jail exec knowingly. |
| <a id="oq-cs1"></a>[OQ-CS1](#oq-cs1) — selection written into each agent's own key | "Activating a profile should work for all." |
| <a id="oq-cs2"></a>[OQ-CS2](#oq-cs2) — never write the selection key when no profile is active; narrowed by [OQ-PSW2](#oq-psw2) | An interactive in-agent choice must survive the next launch. It still binds the derive, which emits nothing selection-shaped with no profile active: no default, and no tombstone. What [OQ-PSW2](#oq-psw2) narrowed is the render's old never-clear. A value yolo wrote and nobody edited is now cleared on deselect, and a value the user wrote is still kept. |
| <a id="oq-psw2"></a>[OQ-PSW2](#oq-psw2) — deselecting clears what yolo wrote, by omission, and forgets it | A value only yolo's stale record protects is residue: the next launch asks a new endpoint for the old provider's model. Omission rather than a tombstone, so the host layer's value returns and holds ([the tombstone warning](#deselection-clear-what-yolo-wrote-keep-what-the-user-wrote)); forgetting the record entry means a later hand-typed identical id is the user's. |
| <a id="oq-psw4"></a>[OQ-PSW4](#oq-psw4) — the clear is silent on the terminal and recorded in `boot.log` | Ruled *"no print, except in verbose mode"*: a deselect is a routine path, and a line on every one is noise; the log makes a changed file explainable afterward. The verbose half is wired to `YOLO_JAIL_DIAG=1` ([DB-D1](diagnostics-past-the-boundary.md#DB-D1) / [`OQ-DB1`](diagnostics-past-the-boundary.md#oq-db1), designer decision) at `noteSelectionClears` ([where a clear is recorded](#where-a-clear-is-recorded)). |
| <a id="oq-sw1"></a>[OQ-SW1](#oq-sw1) — a selection outranks a host-layer value | *"Just because they're the host files doesn't mean you want them that way in the jail."* An explicit `-p` is a more specific choice than a standing host default, and the hazard [OQ-CS2](#oq-cs2) protects, an in-jail edit, still wins because it differs from the host value ([the override](#a-selection-outranks-a-host-layer-value)). |
| <a id="oq-cs3"></a>[OQ-CS3](#oq-cs3) — core resolves no model | The derive gets the active profile and the provider entry and picks its own agent's model and fallback; `default` is an ordinary alias, not a core concept. |
| <a id="oq-cs4"></a>[OQ-CS4](#oq-cs4)/CS7 — provider-declared flat options; core checks the key census only | "Model can't be the only config we'll want"; a validated value set is the enum mistake one layer up. |
| <a id="oq-cs5"></a>[OQ-CS5](#oq-cs5) — `profiles` and `use_profiles` are user-scope-only | A workspace config is agent-editable and travels with the repo; it cannot steer endpoints. `use_profiles` became `profile` ([PP-D10](#PP-D10)) and then `active_provider` ([OQ-RC14](config/rulings.md#OQ-RC14)), and the rule holds for each. |
| <a id="oq-cs6"></a>[OQ-CS6](#oq-cs6) — declaration is mandatory | An undeclared name is diagnosable instead of silently inert; reverses the old free-form ruling deliberately. |
| <a id="oq-cs8"></a>[OQ-CS8](#oq-cs8) — the agent pack composes the binding in its own derive | Core stops holding an agent→protocol table; each agent declares how a selection reaches it. |
| <a id="oq-cs9"></a>[OQ-CS9](#oq-cs9) — profiles point at a provider; no `extends` | Provider-declared option defaults already remove the duplication inheritance would fix. [OQ-BR8](#OQ-BR8) closed trap [D5](#D5) without `extends`, and [OQ-PP1](#OQ-PP1) ([OQ-RC3](config/rulings.md#OQ-RC3)) kept variants inside their provider's table (`[providers.<id>.variants.<v>]`). |
| <a id="oq-cs10"></a>[OQ-CS10](#oq-cs10) (withdrawn → constraint) — the host notch runs the env derive | `yolo host -- claude` composes the same environment; the composition is host-launch-time, so the derive is too. |

### The credential-gate rulings

These rows carry the ids of the design the [credential gate](#the-credential-gate) was built from
(`provider-credential-scope.md`, graduated 2026-10-01 and since deleted; its
implementation-decision ledger, `CN-D1` to `CN-D25`, is [below](#the-credential-gate-build-ledger)).
Each was ruled as leaned.

| Ruling | Why it holds |
| :--- | :--- |
| <a id="oq-br4"></a>[OQ-BR4](#oq-br4) — **a profile's credentials and gated env reach only the agent that selected it; nothing leaks** (maintainer, 2026-09-25: *"no I don't want it to leak … as specific as possible … certainly not Claude Code gets Bedrock"* because another agent selected it) | A profile picks which provider an agent uses, and before the gate it also decided what every agent in the jail could see. Accepting the leak with a briefing note was the rejected alternative. |
| <a id="oq-cn1"></a>[OQ-CN1](#oq-cn1) — **`api_key_env_name` is a list on the provider declaration** | The key name is a fact about the provider, and one name cannot express Bedrock's three credential routes, the case that produced the leak. A per-profile allowlist in user config would put a fact about each provider in every user's file. |
| <a id="oq-cn2"></a>[OQ-CN2](#oq-cn2) — **one gate, in `composePackChannel` at the jail, and every vehicle and the rendered config read its narrowed set** | Filtering only the environment still writes every `api_key` into the agent's rendered config, and two independent filters is the duplicate-implementation defect this repository treats as a class. |
| <a id="oq-cn3"></a>[OQ-CN3](#oq-cn3) — **the credential pre-flight narrows with the gate** | A key nothing will deliver is not a missing credential; refusing a launch over one is the same defect one layer up. It reopened the pack-scoped pre-flight ([OQ-13](#pv-oq-13)) on purpose. |
| <a id="oq-cn4"></a>[OQ-CN4](#oq-cn4) — **withholding the credential and narrowing the menu are two things, named separately** | Withholding is the security property and applies everywhere. Menu narrowing is ergonomic and uses each agent's own key: hard for opencode and claude, and for pi a shortlist that must never be described as a restriction ([above](#pi-enabledmodels-is-a-shortlist)). |
| <a id="oq-cn5"></a>[OQ-CN5](#oq-cn5) — **the gate ships on all three vehicles at once** | The host notch composes an environment for a process outside every sandbox, so shipping the container alone would leave the weakest boundary open while the doc read as done. |
| <a id="oq-cn6"></a>[OQ-CN6](#oq-cn6) — **a per-agent env file, written from the one gate and sourced by that agent's launcher**; a vehicle that cannot deliver per agent stays per launch and says so | The shared file has one reader per process, so a value only one agent may see needs a place only that agent reads. ⚠ UNMEASURED: whether the file reaches every way an agent is started; an exec by absolute path bypasses every carrier. |
| <a id="oq-cn7"></a>[OQ-CN7](#oq-cn7) — **a loopback credential service follows the selection** (2026-09-28): `aws-auth`'s adapter starts, and a wire-bridge route is published, only when some agent's profile selects that provider; and `aws-auth` demands a per-launch caller token delivered only in the selecting agent's file | The gate scopes what an environment carries, and an adapter that answers any process would hand the minted credential to a bare shell anyway. What remains is a same-uid file read. |
| <a id="oq-cn8"></a>[OQ-CN8](#oq-cn8) — **the user's explicit value wins over a profile's composed one** (2026-09-28) | `ANTHROPIC_MODEL=x claude` and an `export` in a jail shell are documented habits. Composed values are written against the launcher's incoming environment, overriding only an empty value or one yolo set, so a stale inherited value cannot win either. |
| <a id="oq-cn9"></a>[OQ-CN9](#oq-cn9) — **macos-user writes the per-agent files too** (2026-09-28) | A bare `yolo` there starts a login shell, which is no agent, so an agent started from it would otherwise get none of its profile's values. |

### The credential-gate done conditions

These came from the gate's design (`provider-credential-scope.md`, graduated 2026-10-01; its
build record moved here and the file was deleted).

The done conditions, and the tests that show each, by tests only (2026-09-26, the tests the gate
was built with; [`OQ-CN7`](#oq-cn7)'s credential half since `7d0af878`):

1. `yolo -p zai -- pi`: pi's environment and `models.json` carry no AWS variable, and the launch
   discloses what it withheld.
2. `yolo -p codex=<a Bedrock profile> -- codex` leaves `CLAUDE_CODE_USE_BEDROCK` unset in the
   jail environment and in claude's.
3. With `aws-auth` selected, `-p codex=bedrock` gives codex `AWS_CONTAINER_CREDENTIALS_FULL_URI`;
   claude and a bare `yolo -- bash` shell get neither it nor claude's flag, and the adapter
   refuses them `401` (`TestTheAWSAdapterServesOnlyTheAgentThatSelectedBedrock`).
4. Each gate has a test that fails when its call site is deleted.
5. All three vehicles meet 1 to 3, or a vehicle that cannot says so as a disclosure.

| Condition | Vehicle | Test |
| :--- | :--- | :--- |
| 1 | container: pi's launcher run against a fake pi, and a bare shell | `TestGateDoneCondition1PiOnZaiSeesNoAWS` (`internal/cli/run`); pi's `models.json` in `TestPiModelsJSONCarriesNoMultiRouteCredential` (`internal/entrypoint`) |
| 2, 3 | container: codex's and claude's launchers, and a bare shell, with `aws-auth` selected; claude selecting `bedrock` as the control | `TestGateDoneConditions2And3CodexOnBedrock` |
| 1–3 | host notch, through `hostMain` to its exec | `TestHostGatePiOnZaiSeesNoAWS`, `TestHostGateCodexOnBedrockAndClaudeUnselected` (`internal/cli`) |
| 1, 5 | macos-user, through `Run` to its handler seam | `TestMacosUserLaunchCarriesOnlyTheLaunchedAgentsCredentials` |
| 4 | every gate's call site | deleted one at a time; each deletion failed at least one test |
| 5 | macos-user's per-launch limit | the disclosure `noteMacosUserCredentialScope` prints, pinned by the macos-user test above |
### The credential-gate build ledger

The implementation decisions the gate was built with, `CN-D1` to `CN-D25`, kept with their ids
because code comments cite them. Each is built; the last column names what pins it. Where a row
says "Settled in", the link is where the behavior is now described.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CN-D1"></a>CN-D1 | *Implementation decision.* `api_key_env_name` is a string or a non-empty list of distinct valid names (`packdecl.EnvNames`, one rule for manifests and user `providers`). One name keeps the string spelling on every surface; a list of several points an agent at none of them (`KeyEnvName`), so the derives read a view with the one name or none (`ProvidersForDerive`) and the pre-flight and the wire bridge read `KeyEnvName`. Picking the first of several would, for Bedrock, compose a bearer into claude's `ANTHROPIC_AUTH_TOKEN`. In a manifest, `null` and `""` read as absent, as they did while the field was a plain unvalidated string (review found the first build refusing both, fatally at boot); a user config's `""` stays refused, as it always was. Manifest names are validated now, which a pack author can meet as a new refusal | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestAProviderMayListItsCredentialVariables`, `TestACredentialVariableListIsValidated`; the manifest's `null` and `""`, `TestAnEmptyOrNullCredentialVariableReadsAsAbsent` |
| <a id="CN-D2"></a>CN-D2 | *Implementation decision.* `bedrock` claimed `AWS_BEARER_TOKEN_BEDROCK`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_PROFILE` and `AWS_CONTAINER_CREDENTIALS_FULL_URI`: [`OQ-SSO7`](agent-credentials.md#sso-decision-ledger)'s three routes as the clients spell them, plus the other two of pi's four spellings ([OQ-CN4](#oq-cn4)). Since [PP-D9](#PP-D9) (2026-09-29) a provider declaring the same `platform` and no `api_key_env_name` of its own co-claims these six (the bearer has since moved to `bedrock-key`, [the bedrock-key rulings](#the-bedrock-key-rulings)), so a user's own Bedrock provider keeps them to its agents rather than having them withheld from every process | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestTheShippedBedrockProviderClaimsItsCredentialRoutes`; the platform co-claim `packload.credentialClaims` ([PP-D9](#PP-D9)) |
| <a id="CN-D3"></a>CN-D3 | *Implementation decision.* An `env_sources` value no provider claims stays shared, delivered to every process as before. The gate scopes provider credentials; a user's other variables (`GH_TOKEN`) are not a provider's. Since [the two env sets](#the-two-env-sets-public-and-private), true of the public set only: a private value nothing claims reaches nobody ([SE-D12](#SE-D12)) | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestScopeCredentialsSplitsClaimedFromShared` |
| <a id="CN-D4"></a>CN-D4 | *Implementation decision.* The per-agent env gate (`gateFiresFor`): an agent pack's gated env reaches its own agent when that agent selected the profile; a CLI-less pack's reaches every agent that selected it; a table key naming no CLI any selected pack installs activates nothing. So `-p codex=bedrock` gives codex nothing of claude's either — "as specific as possible" — and the override pre-flight asks the same rule (`gateDelivered`) | 2026-09-26 | [the done conditions](#the-credential-gate-done-conditions) | ✅ `TestAnAgentPacksGatedEnvReachesOnlyItsOwnAgent`, `TestGateDoneConditions2And3CodexOnBedrock` |
| <a id="CN-D5"></a>CN-D5 | *Implementation decision.* One gate function, `packload.ScopeCredentials`, with two call sites: `composePackChannel` (the jail, whose result the container and macos-user vehicles read) and `composeHostVars` (the host notch, which composes from user scope only and never went through `composePackChannel`). The same arrangement `EnvFold` and `AgentEnv` already had | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestGateDoneCondition1PiOnZaiSeesNoAWS` (the jail), `TestHostGatePiOnZaiSeesNoAWS` (the host notch) |
| <a id="CN-D6"></a>CN-D6 | *Implementation decision.* The gate classifies NAMES, not sources: a claimed name is withheld from another provider's agent whether `env_sources` or the launch environment holds it, so the env derive's relay cannot hand one agent another's key | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `CredentialScope.LookupFor`, pinned by `TestTheEnvDeriveSeesOnlyTheAgentsOwnProvidersKey` |
| <a id="CN-D7"></a>CN-D7 | *Implementation decision.* The container vehicle: `<workspace>/.yolo/home/agent-env/<agent>.sh`, mode 0600 in a 0700 directory, bound `:ro` at `~/.config/yolo-agent-env` on podman. `deliverChannel` writes it beside the shared file on a fresh launch and an attach, replacing the directory's contents whole; a directory bind shows an attach's rewrite to the running jail. On Apple Container, which binds `<workspace>/.yolo/home` itself as the home, `deliverChannel` writes the files, and the shared file's copy, straight to their in-home paths with the same modes on every entry. The first build copied them there at argv assembly instead, which made them 0644 in a 0755 directory and reached only a fresh launch, so an attach never revoked a deselected agent's file; review found both | 2026-09-26 | [the done conditions](#the-credential-gate-done-conditions) | ✅ `TestDeliverChannelRevokesADeselectedAgentsFile`; on Apple Container, `TestAppleContainerWritesOwnerOnlyAgentFilesAtTheJailsPath` and `TestAppleContainerAttachRevokesADeselectedAgentsFile` |
| <a id="CN-D8"></a>CN-D8 | *Implementation decision.* A per-agent file only ADDS: no `unset` of values another agent holds. An agent started by another inherits that agent's environment, as any child does, and an unset list would also erase a value the user exported by hand in a jail shell. A derive's tombstone is spelled `unset`, which this bash-sourced file can say and the shared file cannot | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `agentEnvFileContent`, pinned by `TestAgentEnvFileContentGrammar` |
| <a id="CN-D9"></a>CN-D9 | *Implementation decision.* The file grammar is the shared file's: `env_sources` values def-form (`export K=${K:-'v'}`), composed values plain-form; a derive key that is not a variable name is not written. Consequence found in review: the file is sourced by the launcher, after the user's shell, so a composed value beat the user's own inline or exported one, where before the gate the user's won; composed values are no longer plain-form since [OQ-CN8](#oq-cn8) (CN-D21) | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `agentEnvFileContent`, `TestAgentEnvFileContentGrammar`; composed-value grammar replaced `cef51809` |
| <a id="CN-D10"></a>CN-D10 | *Implementation decision.* The npm and native launchers source the file after install, update, the MCP server refresh and the pre-launch refresh (none needs a credential; the first build sourced it before the two refreshes, and review moved it), and before the pre-launch authentication step, which reads a profile-gated switch (pi's `YOLO_AUTH_PRELAUNCH_PI_FLAG`) from it; the launch-flag wrapper sources it before its exec. An agent the image, the store package farm or a declared mise tool provides has neither launcher, and one with no launch flags had no wrapper either, so nothing sourced its file; review found it, and the same wrapper, with no flags, is now written for any pack-declared program that has a file this entry and no other carrier. The path is `$HOME`-relative, as the templates' install prefixes are | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `agentEnvShellFn`, `TestTheInstallerLaunchersSourceTheAgentsOwnEnvFile` and `TestTheLaunchWrapperSourcesTheAgentsOwnEnvFile`; the flagless carrier `deliverEnvCarriers`, `TestAShadowedAgentWithoutLaunchFlagsStillSourcesItsOwnFile`; the order `TestTheRefreshStepsRunWithoutTheAgentsCredentials` |
| <a id="CN-D11"></a>CN-D11 | *Implementation decision.* The wire bridge reads a served route's key from the file of the agent the route serves (`route.Agent`, `viaRoute.Agent`), then the shared file, then its own environment | 2026-09-26 | [wire-bridge.md](wire-bridge.md) | ✅ `TestTheBridgeReadsTheServedAgentsOwnKey`, `TestAViaRouteReadsItsAgentsOwnKey` |
| <a id="CN-D12"></a>CN-D12 | *Implementation decision.* macos-user delivers PER LAUNCH: the session env carries the shared values plus the launched program's own (the basename of its argv[0]), with `env_sources` last to keep that backend's precedence; `macosuser.buildPlan` no longer hydrates `env_sources`; the launch says so when another agent had values it cannot carry. Consequence found in review: a bare `yolo` there starts a login zsh, which is no agent, so an agent started from that shell got none of its profile's values, where before the gate every agent's shape variables rode the session; since [OQ-CN9](#oq-cn9) each profiled agent's own file carries them (CN-D24), and the session env is still per launch | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestMacosUserLaunchCarriesOnlyTheLaunchedAgentsCredentials`, `TestLaunchEnvLayersTheGatedEnvSourcesLast`; files `949d9430` |
| <a id="CN-D13"></a>CN-D13 | *Implementation decision.* The host notch gates what yolo ADDS. The shell `yolo host` inherits is the user's and passes through untouched | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestHostGateCodexOnBedrockAndClaudeUnselected`; the shell untouched, `TestHostGrantShellHeldNameIsDisclosedAsNotAddedNeverWithheld` |
| <a id="CN-D14"></a>CN-D14 | *Implementation decision.* The pre-flight's selected set is every provider some agent's profile resolves to (`SelectedProviders`) | 2026-09-26 | [the credential preflight](#the-credential-preflight) | ✅ `TestScopeCredentialsSplitsClaimedFromShared`, `TestProviderCredentialGapsDemandOnlySelectedProviders` |
| <a id="CN-D15"></a>CN-D15 | *Implementation decision.* "Delivered", for the env-override pre-flight and `yolo check`'s prediction of it, means reaching SOME process through the gate; `yolo check` composes the same gate with `NoDerives`, running no pack code | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestEnvOverrideIgnoresACredentialTheGateWithholds`, `TestSectionPacksPredictsNoOverrideForAWithheldCredential` |
| <a id="CN-D16"></a>CN-D16 | *Implementation decision.* The disclosure is one line naming the rule, then one line per group of variables with the same claimant and recipients ("`… (provider zai): pi only`", "`… withheld from every process`"), names only, printed only when a claimed credential was hydrated, on the fresh launch, the attach, macos-user and the host notch (`yolo host --`, and `yolo host env` on stderr since review found that front door printing nothing while its export dropped the value) | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestCredentialScopeDisclosureNamesOnly`; `yolo host env`, `TestHostEnvDisclosesWhatItsSliceWithholds` |
| <a id="CN-D17"></a>CN-D17 | *Implementation decision.* The menu half: opencode's `enabled_providers` names the selected provider, under the selection beside `model` and only when a model is written (*amended 2026-09-30 by [AP-D17](#AP-D17): written whenever the selected provider is one opencode's config holds, a model or not*); claude gets no new key, its env derive already pointing it at exactly one endpoint per launch, and an enforced MODEL allowlist is [`OQ-BR13`](../design/model-lists-and-pickers.md#16-decision-ledger); pi's `enabledModels` is unchanged and restricts nothing | 2026-09-26 | [the credential gate](#the-credential-gate) | ✅ `TestOpencodeMenuFollowsTheSelectedProvider` |
| <a id="CN-D18"></a>CN-D18 | *Implementation decision, from review; its disposition REPLACED the same day by the attach contract gate.* An attach to a jail launched BEFORE the gate (after per-entry delivery) cannot receive the per-agent half: that yolo bound no agent-env directory and wrote launchers that source none. Delivering only the shared half would strip every scoped credential and shape variable from the selecting agent while the disclosure named it as the recipient, and that still holds. The first build froze `YOLO_AGENT_ENV_FILES=1` into the container. On an attach whose inspect returned an environment without it, and whose channel scopes something to an agent, it refused a typed `-p`, and for a config-only selection it warned by name and delivered nothing. That second arm was the silent ride-along [`OQ-SK1`](attach-skew.md#why-its-this-way) forbids. **What replaced it:** the marker is now the `agent-env-files` contract tag, still read from jails that carry only the old marker. The missing tag takes the gate's disposition, typed or not: a `Restart jail now? [Y/n]` prompt at a terminal, a refusal naming `yolo stop` elsewhere, and `YOLO_ALLOW_ATTACH_SKEW=1` to proceed delivering nothing ([`attach-skew.md`](attach-skew.md#how-the-gate-works), SK-D2 to SK-D4) | 2026-09-26 | [what crosses to the jail](#what-crosses-to-the-jail) | ✅ `347afce6`; replaced by `settleAttachSkew`, pinned by `TestAttachRefusesAPreGateJailItCannotDeliverTo` and `TestAttachSkewPromptsARestartInATerminal` |
| <a id="CN-D19"></a>CN-D19 | *Implementation decision, from review.* An MCP server's `requires_env` is asked PER AGENT at boot (`loadMCPTables`): the boot's environment plus that agent's own env file, read in the file's grammar. A claimed variable never reaches the boot's environment, so the jail-wide gate had skipped such a server on every launch, even for the agent holding the key. yolo writes the entry's `${VAR}` references verbatim for the agent's own process to resolve, so the agents that hold the variable are exactly the ones whose config should name the server. `yolo check`'s entrypoint preflight still renders every embedded pack with every hydrated value and no selection, so it configures such a server for every agent; that prediction is not per agent yet | 2026-09-26 | [mcp-configuration.md](mcp-configuration.md) | ✅ `TestRequiresEnvIsEvaluatedPerAgent` (boot); `yolo check` open |
| <a id="CN-D20"></a>CN-D20 | *Implementation decision.* For `openai-codex` only, CN-D17's clause *"pi's `enabledModels` is unchanged"* is superseded: pi's settings derive writes no `enabledModels` for it, because the extension registers exactly the declared model list and pi's "all" view there already is that list. The menu half of [OQ-CN4](#oq-cn4) for `openai-codex` is therefore the registered catalog, not `enabledModels`. Recorded as [ML-D2](../design/model-lists-and-pickers.md#ML-D2), which owns the lists | 2026-09-27 | [ML-D2](../design/model-lists-and-pickers.md#ML-D2) | ✅ `2a34a176` |
| <a id="CN-D21"></a>CN-D21 | *Implementation decision, for [OQ-CN8](#oq-cn8).* "The user set this" is told from "yolo set this" BY VALUE, not by name: a name alone cannot tell `ANTHROPIC_MODEL=x claude` from the shared file's own `ANTHROPIC_MODEL`. Each composed value in an agent's file (gated pack env, shape vars) is written against the launcher's incoming environment: def-form `export K=${K:-'v'}` when yolo set K nowhere else, else `case "${K-}" in ''\|'<inherited>'…) export K='v' ;; esac`, overriding only an empty value or one yolo put there. The inherited values (`inheritedValues`) are the shared file's (its channel section's plain lines and its env_sources default), the container's frozen environment (read off the running container on an attach; nil on a fresh launch, whose argv carries none of the channel's names), and every other agent's composed value for K this entry (an agent started by another inherits it). A derive's tombstone unsets only an inherited value, and is not written when yolo set K nowhere else. Not remembered: a value an entry older than the current one set, which a shell that outlived two changing attaches keeps as it would any exported value. Consequence found 2026-09-30 ([NC-D68](../plans/notch-convergence.md#NC-D68)): with every line deferring to a value already set, the file's first line wins, so inside one agent's file a claimed `env_sources` value and a gated pack env value now beat that agent's shape variable for the same name, where before the plain-form shape line won. Which of yolo's own sources should win is [OQ-NC12](../plans/notch-convergence.md#7-decision-ledger), and whether the host keeps the user's value is [OQ-NC13](../plans/notch-convergence.md#7-decision-ledger) | 2026-09-28 | [the credential gate](#the-credential-gate) | ✅ `cef51809` |
| <a id="CN-D22"></a>CN-D22 | *Implementation decision, for [OQ-CN7](#oq-cn7) (b).* A **profile-served daemon** (coined in `internal/packload/profileserved.go`) is a jail daemon that some selected pack's `env` contribution names `served_by`, where every such contribution carries a `profile` gate; aws-auth's adapter is the one shipped, and codex's OpenAI refresh adapter is not (its pointer is ungated). `jailDaemonsFor` drops one from the payload unless the credential gate's own per-agent rule (`gateFiresFor`, over `effectiveUseProfiles`) delivers one of its gates to some agent, so it gets no caller token and serves no address. Keyed on the profile NAME, as the pointer's gate was; since [`OQ-BR8`](#OQ-BR8) (built 2026-09-29) both key on the selected provider's `platform`, so the adapter starts for a user profile over `bedrock` and a user Bedrock provider too ([PP-D5](#PP-D5)). The fresh container launch and the macos-user arm print `Not started: the aws-auth jail daemon, because no agent's selected provider is on platform "aws-bedrock"…`. An attach starts no daemon, so an attach whose selection needs one the running jail's frozen `YOLO_JAIL_DAEMONS` lacks takes the attach-skew disposition (restart prompt at a terminal, refusal naming `yolo stop` elsewhere, `YOLO_ALLOW_ATTACH_SKEW=1`); an unreadable container environment claims nothing missing. The host half of aws-auth, machine-wide, is unchanged. The wire bridge's half of (b) already held: its daemon is selection-lazy and publishes a route only for a selected provider (`WillServe`), pinned through the assembly by `TestBridgedLaunchComposesTheWholeStory` and `TestBridgeStagedButUnroutedIdlesAndEmitsNothing` | 2026-09-28 | [`packs/aws-auth/README.md`](../../packs/aws-auth/README.md) | ✅ `7d0af878`; re-keyed on the platform by aws-auth's `env` `platform` gate ([PP-D3](#PP-D3)) |
| <a id="CN-D23"></a>CN-D23 | *Implementation decision, for [OQ-CN7](#oq-cn7) (c).* The caller-token mechanism is reused (minted by `launchCallerTokens`, adopted on attach by `runningCallerTokens`, demanded by the daemon); only its delivery changes. A new env-value token `{caller_token}` (`loopholedecl.TokenCallerToken`) resolves to the `served_by` daemon's token; it is legal only as the whole value of a `profile`-gated contribution with `served_by`, because a client sends it verbatim and an ungated value reaches every process. A token some selected pack names this way is **scoped** (coined in the same file): it is exported only in the agent files its pointer reaches, as aws-auth's `AWS_CONTAINER_AUTHORIZATION_TOKEN`, and the shared file carries it as an unexported comment record in its channel section (`entrypoint.ScopedCallerTokenRecord`), which the adapter reads at boot when its environment carries none and an attach adopts. An attach that composes no use for a running token carries its record forward, so a later entry selecting `bedrock` again delivers the token the running adapter still demands. `AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE` is gone from the pack: the AWS SDKs send `AWS_CONTAINER_AUTHORIZATION_TOKEN`'s value as the `Authorization` header, which "will only be used if `AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE` is not set" (the AWS SDKs and Tools reference guide, container credential provider), and the boot writes no `/run/yolo/caller-tokens` file for a scoped token. What remains is a same-uid file read, as the ruling's question said | 2026-09-28 | [`packs/aws-auth/README.md`](../../packs/aws-auth/README.md) | ✅ `7d0af878` |
| <a id="CN-D24"></a>CN-D24 | *Implementation decision, for [OQ-CN9](#oq-cn9).* The files are written by the launcher's macos-user arm, ahead of the bootstrap, through the container vehicle's own `writeAgentEnvFiles`, into `<workspace>/.yolo/home/config/yolo-agent-env/`: `entrypoint.AgentEnvDirRel` with its leading dot trimmed, which is where the bootstrap's home layout links the sandbox's `~/.config` (`DeriveDarwinHomeLayout`). "The bootstrap writes" is met by the arm that precedes it, because the writer lives in the launcher's binary and calling it from the bootstrap would need a second copy. Not on a dry run. `noteMacosUserCredentialScope` now says the other agents read theirs from their own files. NOT MEASURED on hardware: that the sandbox account reads a 0600 file the invoking user wrote relies on the workspace's inheriting ACL, as every other sidecar file does | 2026-09-28 | [the credential gate](#the-credential-gate) | ✅ `949d9430` |
| <a id="CN-D25"></a>CN-D25 | *Implementation decision.* **The jail's credential pre-flight asks each agent whether its provider's key reaches it**, never whether the launch carries the key anywhere: the env_sources that agent receives, the shared and its own pack env, its own shape vars (`CredentialScope.DeliveredTo`, the question the region pre-flight already asked), and on a container the argv's `-e` pairs. The shell yolo was launched from reaches no process of a jail ([BR-D2](#BR-D2)), so a key left only there counts for an agent whose env derive copied its value into the agent's own environment (`CredentialScope.Relays`; claude's `ANTHROPIC_AUTH_TOKEN`, copilot's `COPILOT_PROVIDER_API_KEY`) and for no other, and the refusal names the variable as left in that shell and offers `env_sources`. opencode, pi and codex read the variable itself and relay nothing, so the launch-wide lookup this replaces passed a launch that started them with no key. Found by the review of opencode's active set, 2026-09-30; it predates sets. The host notch keeps the launch-wide lookup, since the agent it execs inherits that shell | 2026-09-30 | [the credential preflight](#the-credential-preflight) | ✅ `packload.ProviderCredentialGapsTo`, `checkProviderCredentials`; `TestTheJailsCredentialPreflightAsksEachAgent`, `TestAKeyOnlyInTheLaunchShellCountsOnlyForAnAgentWhoseDeriveRelaysIt`, `TestAKeyLeftInTheLaunchShellRefusesOpencodesLaunch` |

### The secret-env rulings

The rulings and decisions behind [the two env sets](#the-two-env-sets-public-and-private), with
the ids of the design they were built from (`secret-env-scoping.md`, built and graduated
2026-11-12, since deleted). The owner ruled the direction, [OQ-SE1](#OQ-SE1) to [OQ-SE3](#OQ-SE3) and `SE-D2` and
`SE-D16`; the rest were the design seat's mechanism choices. Every row is built; the last column
names what pins it.

| ID | Ruling / Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="SE-D1"></a>SE-D1 | **Hydration keeps which set declared each value**, assigned where the entry is read, beside the per-file anchoring of relative paths, and carried through the merge, so the gate never re-reads a config to learn it | 2026-11-09 | ✅ `TestResolveEnvKeepsWhichSetDeclaredEachName`; `TestAPrivateKeyReachesOnlyItsClaimingAgent` (integration) |
| <a id="SE-D2"></a>SE-D2 | **A name in both sets is a fatal error** (owner, 2026-11-09: *"just make this a fatal error."*). The refusal names both copies and the `--drop` that keeps each, whatever claims the name; a public copy that reached every process would undo the declaration | 2026-11-09 | ✅ `TestANameInBothSetsIsReportedWithBothPlaces`, `TestSecretEnvRefusalNamesANameInBothSetsAndBothDrops`, `TestANameInBothSetsRefusesBeforeAnythingIsWritten`, `TestHostRefusesANameInBothSets`, `TestThePacksSectionFailsANameInBothSets`, `TestANameInBothSetsRefusesTheLaunch` (integration) |
| <a id="SE-D3"></a>SE-D3 | **`[env.secrets]` has `files` and `set`, no `sources`**: the ordered mixed list exists to lower legacy `env_sources`, and the private set has no legacy spelling | 2026-11-09 | ✅ `TestAPrivateEnvTableValidatesAsTheReadableEnvShape` |
| <a id="SE-D4"></a>SE-D4 | **One `unset`, under `[env]`, removes a name from both sets.** A removal carries no value, so it has no set | 2026-11-09 | ✅ `TestOneUnsetRemovesANameFromBothSets`, `TestResolveEnvCarriesRemovalsAFileLaterCancels` |
| <a id="SE-D5"></a>SE-D5 | **Both sets exist in both scopes**, under one rule. A workspace private file must lie inside the workspace, refused as `[env] files` is; a project declaring a name private can only narrow its reach | 2026-11-09 | ✅ `TestAWorkspacePrivateFileOutsideTheWorkspaceIsRefused`, `TestTheSharedFileCarriesNoPrivateValue` |
| <a id="SE-D6"></a>SE-D6 | **A legacy JSONC file has no private set.** Its `env_sources` is read into the public set, and the refusal names `yolo config migrate` before the move verb | 2026-11-09 | ✅ `TestSecretEnvRefusalOnALegacyFileNamesMigrateFirst`, `TestHostRefusesALegacyPublicKeyNamingMigrateFirst`, `TestConfigSecretOnALegacyConfigNamesMigrateFirst` |
| <a id="SE-D7"></a>SE-D7 | **The refusal fires at every entry that runs the gate**: fresh launch, attach, `yolo check`, `yolo host --`, `yolo host env`, at every notch; nothing is written before it, and a running jail keeps its environment until it restarts | 2026-11-09 | ✅ `TestAPublicProviderKeyRefusesBeforeAnythingIsWritten`, `TestHostRefusesAPublicProviderKey`, `TestAPublicProviderKeyRefusesTheLaunch` and `TestAnAttachRefusesAPublicProviderKey` (integration). macos-user and Apple Container take the same call above the backend switch, [not run on a Mac](#the-two-env-sets-public-and-private) |
| <a id="SE-D8"></a>SE-D8 | **The shipped set is read to word a line, never to decide a reach**: a public name an unselected shipped pack claims gets one line naming the move, and a private name such a pack claims gets `yolo pack add` in its remedy; a release changes text, never delivery | 2026-11-09 | ✅ `TestAnUnselectedShippedProviderWordsAPublicNamesLine`, `TestAPrivateNameAnUnselectedPackClaimsNamesThePack`, `TestUnselectedProviderClaimsReadsTheShippedSetMinusTheSelection` |
| <a id="SE-D9"></a>SE-D9 | **Two named verbs move a name between the sets**, `yolo config secret` and `yolo config unsecret`, in the scope that holds the entry unless a scope flag says otherwise; `--drop` removes the other set's copy instead of moving one. A verb earns its place because the move crosses a dotenv file and a config file, which no generic edit can | 2026-11-09 | ✅ `TestConfigSecretMovesOneDotenvLineToThePrivateFile`, `TestConfigSecretMovesAnInlineValue`, `TestConfigSecretDropKeepsThePrivateCopy`, `TestConfigUnsecretMovesBack`, `TestConfigSecretMovesANameOutOfAnInlineSourcesTable` |
| <a id="SE-D10"></a>SE-D10 | **No hatch.** No `YOLO_ALLOW_*` variable restores the old delivery; the one remedy is the config verb | 2026-11-09 | ✅ no `YOLO_ALLOW_*` variable reaches the refusal |
| <a id="SE-D11"></a>SE-D11 | **The disclosure gains two line kinds**, a private name withheld for want of a claim and a public name an unselected shipped pack claims, and keeps its names-only rule ([CN-D16](#CN-D16)); nothing says whether a secret was inline or in a file | 2026-11-09 | ✅ `TestAPrivateNameNothingClaimsReachesNobody`, `TestAnUnselectedShippedProviderWordsAPublicNamesLine`, `TestDescribeEnvSourcesNamesThePrivateEntriesConsulted` |
| <a id="SE-D12"></a><a id="OQ-SE1"></a>SE-D12 ([OQ-SE1](#OQ-SE1)) | **A private name nothing claims starts the launch**, reaches nobody, and prints a line naming `yolo config unsecret` on every launch and in `yolo check` (owner, 2026-11-09: A) | 2026-11-09 | ✅ `TestAPrivateNameNothingClaimsReachesNobody`, `TestSecretEnvGapWarnsOfAPrivateNameNothingClaims`, `TestHostSecretEnvKeepsThePrivateSetFromAnUnclaimingCommand` |
| <a id="SE-D13"></a><a id="OQ-SE2"></a>SE-D13 ([OQ-SE2](#OQ-SE2)) | **An MCP server's `requires_env` claims a name too**, for the agents whose config names that server, and delivers a private value to those agents only (owner, 2026-11-09: B) | 2026-11-09 | ✅ `TestAnMCPServersRequiresEnvClaimsAPrivateNameForItsAgents`, `TestMCPEnvClaimsAndAgents` |
| <a id="SE-D14"></a><a id="OQ-SE3"></a>SE-D14 ([OQ-SE3](#OQ-SE3)) | **A claimed name never reaches every process from config**; the per-launch `--with-credentials` grant is the one widening (owner, 2026-11-09: A). This answers [OQ-ES6](#OQ-ES6) too | 2026-11-09 | ✅ `TestAPublicNameAProviderClaimsIsReportedAndNotWidened`, `TestTheFallbackStillScopesAClaimedNameNobodyHydrated` |
| <a id="SE-D15"></a>SE-D15 | **Only a provider's claim makes a public value a refusal.** An MCP server's claim delivers a private value, but a public name only an MCP server claims stays public; otherwise every MCP key kept public would refuse | 2026-11-09 | ✅ `TestAPublicNameOnlyAnMCPServerClaimsStaysShared`, `TestSecretEnvRefusalIsEmptyForAPrivateKeyAndAnUnclaimedPublicName` |
| <a id="SE-D16"></a>SE-D16 | **A nested jail's inherited user layer carries no private set** (owner, 2026-11-10: *"B for sure. nested jails get no special privs that the outer jail does not have"*). `InheritNested` drops `env.secrets` whole, and a nested launch whose agent needs a private key says why it is missing and names the jail the host launched | 2026-11-10 | ✅ `TestTheNestedInheritCarriesNoPrivateEnvSet`, `TestANestedLaunchNamesWhyAKeyIsMissing` |

**Rejected, so nobody proposes them again:** a key named on its provider
(`[providers.zai] credentials = "…"`: N pointers to the one file most users keep, and a
user-declared provider inheriting a platform's claims has nothing to point at); a
`secret = true` flag on an `[env] sources` entry (a second spelling, invisible to
`yolo config add env.files`); a top-level `[secrets]` table (the private set shares `[env]`'s
keys, order and scope, so it reads as a second list of environment variables); and refusing a
public name an unselected shipped pack claims (a release could then refuse a working config).

### The secret-env build ledger

The decisions the two sets were built with, kept with their ids because code comments cite them.

| ID | Decision | Reason |
| :--- | :--- | :--- |
| <a id="SEP-D1"></a>SEP-D1 | `HydratedEnv` holds one ordered value map (both sets, hydration order), the set bit per name, the removals, and per name the places that set its winning value (two on a both-sets name, whose map value is the private copy) | One value replaces the nil-encoded map the pack channel carried; one map keeps every gate reader that iterates `EnvSources` working |
| <a id="SEP-D2"></a>SEP-D2 | `[env] unset` and a legacy inline null remove a name from both sets | [SE-D4](#SE-D4); a legacy null is the same removal spelled earlier |
| <a id="SEP-D3"></a>SEP-D3 | A name is "in both sets" when it holds a value in both maps after removals | A name `unset` removes from both is set in neither |
| <a id="SEP-D4"></a>SEP-D4 | The gate keeps scoping a **public** provider-claimed name to its claimants and reports it through `PublicClaims()`; the callers refuse | If a caller ever skipped the refusal, the value still would not widen |
| <a id="SEP-D5"></a>SEP-D5 | An MCP claim's agents are the bins of every selected `[[program]]` whose pack ships a `derive.lua` | Each such agent's derive renders the one composed MCP table; no manifest field says which agents render MCP |
| <a id="SEP-D6"></a>SEP-D6 | The scope flag a refusal or line names comes from `LocateEnvName`, read only when something is printed; an inherited writer reads as `--user` | The hot path carries only the set bit ([SE-D1](#SE-D1)); the verb needs the same lookup |
| <a id="SEP-D7"></a>SEP-D7 | A place prints as `([env], from <entry>)`, `([env] set)`, `([env] sources)`, `(env_sources, from <entry>)` for a legacy file, or `([env.secrets], from <entry>)` / `([env.secrets] set)`, the entry as the loader left it | Matches the workspace-scope refusal's spelling of an entry |
| <a id="SEP-D8"></a>SEP-D8 | Every refusal is collected and printed together, both-sets lines first | One launch tells the user everything to fix |
| <a id="SEP-D9"></a>SEP-D9 | `yolo check` grades the two lines WARN and the refusals FAIL, in its Packs block | The launch runs on a WARN and stops on a FAIL |
| <a id="SEP-D10"></a>SEP-D10 | The verbs write the destination first, then remove the source | A failure between leaves both copies, which the both-sets refusal names; the reverse could lose the value |
| <a id="SEP-D11"></a>SEP-D11 | With no scope flag, a verb acts in the one scope whose set holds the name; in several, it refuses with one command per scope; in none, it names where the name is set, if anywhere | The design was silent on several |
| <a id="SEP-D12"></a>SEP-D12 | A dotenv move copies the line verbatim, removes every line in the source that sets the name, and creates a missing destination file listed in config `0600` | A leftover duplicate would keep the name public, since the last assignment wins |
| <a id="SEP-D13"></a>SEP-D13 | An `env.sources` path entry moves like a `files` entry; a name in an inline `env.sources` table moves to the other set's `set` | Same two shapes in one list |
| <a id="SEP-D14"></a>SEP-D14 | With no private file listed, the remedy suggests `~/.config/yolo-jail/secrets.env` at user scope and `secrets.env` beside the config at project and local scope; `unsecret` mirrors with `defaults.env` | A workspace private file must lie inside the workspace |
| <a id="SEP-D15"></a>SEP-D15 | Several claiming providers are named on one line, and several claiming packs as `yolo pack add <a> (or <b>)` | The one-provider wording, extended |
| <a id="SEP-D16"></a>SEP-D16 | **Superseded by [SE-D16](#SE-D16).** `InheritNested` used to carry `env.secrets`, for parity | The owner ruled nested jails get no privilege the outer jail lacks |
| <a id="SEP-D17"></a>SEP-D17 | One dotenv file listed in both sets is **one refusal**, naming `yolo config secret --dotenv <path>` (or `unsecret --dotenv`), checked before the per-name both-sets check | Every name in it is in both sets, and a per-name `--drop` would delete the one line both read. Spelled `--dotenv` because `--file` is the generic verbs' config-file flag |
| <a id="SEP-D18"></a>SEP-D18 | A legacy JSONC **workspace** config holding a provider key gets `yolo config migrate`, then the verb with `--project` | Parity with [SE-D6](#SE-D6) across scopes |

### The bedrock-key rulings

The rulings and decisions behind
[the bedrock-key provider and the served-pointer rule](#the-bedrock-key-provider-and-the-served-pointer-rule),
kept with the ids of the retired design (`bedrock-key-provider.md`, built and graduated
2026-12-03, since deleted along with its plan). The owner ruled [OQ-BK1](#OQ-BK1) to
[OQ-BK5](#OQ-BK5) on 2026-11-09 and [BK-D5](#BK-D5) on 2026-11-10; the rest were the design
seat's choices.

| ID | Ruling / Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="OQ-BK1"></a>[OQ-BK1](#OQ-BK1) | **`bedrock-key` ships in `packs/bedrock`, beside the narrowed `bedrock`.** The owner: *"the narrowing is the half nobody would guess, and shipping both halves is the only way it is always present together."* | 2026-11-09 | ✅ `d95b06451` (`packs/bedrock/pack.toml`) |
| <a id="OQ-BK2"></a>[OQ-BK2](#OQ-BK2) | **A served pointer reaches only an agent whose provider claims a variable it sets; the gate reads the declared claims, and no new provider key expresses it.** The owner: *"the pointer variable is already in bedrock's claim list and absent from bedrock-key's; the gate only has to read what is declared."* | 2026-11-09 | ✅ `d95b06451` (`internal/packload/packload.go`, `servedClaimed`) |
| <a id="BK-D6"></a><a id="OQ-BK3"></a>BK-D6 ([OQ-BK3](#OQ-BK3)) | **The key file goes in the user config's `[env.secrets]`, its reach decided by the claim**, the same pattern as every provider in [the two env sets](#the-two-env-sets-public-and-private); `yolo -p bedrock-key` and `yolo active-provider` are the whole recipe, and no layer or flag is needed. The owner: *"obviously A. that's the point of the design, no?"* | 2026-11-09 | ✅ `983fa1073` (user guide recipe) |
| <a id="OQ-BK4"></a>[OQ-BK4](#OQ-BK4) | **Narrow, with no migration path from the bearer.** Selecting `bedrock` never uses `AWS_BEARER_TOKEN_BEDROCK`; the ordinary credential pre-flight stands when its claimed credentials are absent. The retained static AWS pair claim is stated separately in [BK-D5](#BK-D5), and a pair delivered beside the `aws-auth` pointer is refused under [OQ-SSO8](agent-credentials.md#sso-decision-ledger). No alias or special bearer refusal line is added. The owner: *"We don't need any happy path here … for migrating configs, because nobody has any configs."* | 2026-11-09 | ✅ `d95b06451` |
| <a id="OQ-BK5"></a>[OQ-BK5](#OQ-BK5) | **Not in one launch; yes in one jail or workspace.** One launch may not mix an agent on `bedrock` with one on `bedrock-key` (refused as today, with the corrected remedy sentence); separate launches in the same workspace may each use a different one, by stop and relaunch. An attach with the other provider is not promised until its pre-flight placement is verified. The owner: *"in the same jail/workspace? yes, in the same launch? no."* | 2026-11-09 | ✅ `d95b06451` (`internal/packload/envoverride.go`) |
| <a id="BK-D1"></a>BK-D1 | **User-declared providers are selectable, and the help says so.** The launch, `yolo active-provider` and `yolo check` already resolve a user's `providers` entry by name; the help strings that said "one a selected pack declares" were corrected to include `providers` | 2026-11-07 | ✅ `983fa1073` (`internal/cli/config_ref.txt`) |
| <a id="BK-D2"></a>BK-D2 | **`bedrock-key` is on platform `aws-bedrock`.** Every Bedrock fact keys on the platform; a second value would duplicate them to switch off one pointer | 2026-11-07 | ✅ `d95b06451` |
| <a id="BK-D3"></a>BK-D3 | **The pointer rule ([OQ-BK2](#OQ-BK2)) lives in the per-agent gate every notch shares** (`gateFiresFor`), never in a notch's composition, so jail, `macos-user` and host give one answer | 2026-11-07 | ✅ `d95b06451` |
| <a id="BK-D4"></a>BK-D4 | **No message this design adds prints a credential value.** Refusals and disclosures name variables and files, as the existing ones do | 2026-11-07 | ✅ `d95b06451`, `851c1be0e` |
| <a id="BK-D5"></a>BK-D5 | **`bedrock-key` also takes a static key pair.** It claims `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN` beside the bearer, so a key file holding an IAM key pair works with `-p bedrock-key`; it still claims neither `AWS_PROFILE` nor the pointer, so `aws-auth` stays out of a `bedrock-key` launch and the pair does not override anything there. `bedrock` retains its claim on the pair; where that pair is delivered beside `aws-auth`'s pointer, the existing certain-override refusal applies ([OQ-SSO8](agent-credentials.md#sso-decision-ledger)). The owner: *"why don't swe suport access/secret? I want to"* | 2026-11-10 | ✅ `TestBedrockKeyReceivesAStaticKeyPair`, `TestABedrockKeyLaunchWithAKeyPairTripsNoOverride` |
| <a id="BK-D7"></a>BK-D7 | **The `--user-layer` recipe is not removed or warned about.** It stays a working spelling; the owner retires it by deleting a file | 2026-11-07 | nothing to build |

**Rejected, so nobody proposes them again:** a distinct platform (`platform = "aws-bedrock-key"`,
which would duplicate every Bedrock binding and the region pre-flight just to suppress one
pointer); a new provider key (`login = "none"` or `aws_auth = false`, a second spelling of what
the claim list already says and capable of contradicting it, [OQ-BK2](#OQ-BK2)); an alias from
`bedrock` to `bedrock-key` when only a bearer is delivered ([OQ-BK4](#OQ-BK4)); a per-agent
override pre-flight to mix both routes in one launch ([OQ-BK5](#OQ-BK5)); a `bedrock/key` variant
(claims belong on a provider entry, not a variant); and dynamic claims that depend on another
pack's state (undebuggable from config and unpredictable in `yolo check`).

### The provider-enablement rulings

The rulings and decisions behind [enabling providers](#enabling-providers-subscription-packs-vendor-agents-and-the-long-tail),
with the ids of the design they were built from (`provider-enablement.md`, ruled and built
2026-10-29, graduated here and deleted). [OQ-PE1](#OQ-PE1) to [OQ-PE5](#OQ-PE5) were owner
rulings; [PE-D1](#PE-D1) to [PE-D6](#PE-D6) were the design seat's mechanism choices; and
[PE-D7](#PE-D7) to [PE-D9](#PE-D9) were design decisions made in the build (reversible by the
owner). Every row is built; the last column names what pins it.

| ID | Ruling / Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="OQ-PE1"></a>[OQ-PE1](#OQ-PE1) | *Ruling.* **Selecting a vendor agent pack enables the one provider that agent defaults to**: the agent pack `needs` its vendor's provider pack, so `packs = ["claude", "pi"]` with `-p pi=bedrock,claude` works as written and the launch prints `+ claude-auth (needed by claude)`. Selecting Claude Code is already the decision to use the Claude subscription; the pack makes that default nameable and carries the credential broker along | 2026-10-29 | ✅ `packs/claude` and `packs/codex` gain `needs` (`TestEachVendorAgentBringsItsOwnProviderPack`, `TestABareClaudeProfileRunsClaudeCodeOnItsOwnLogin`) |
| <a id="OQ-PE2"></a>[OQ-PE2](#OQ-PE2) | *Ruling.* **Every Codex launch runs the OpenAI credential broker**: `codex` `needs` `codex-auth`, revising the earlier stance that the pack joined only when selected. Parity with claude, and the broker exists for the two-jail logout; an idle daemon costs less than a lost login | 2026-10-29 | ✅ `TestEachVendorAgentBringsItsOwnProviderPack`, `TestCodexPackNeedsCodexAuth` |
| <a id="OQ-PE3"></a>[OQ-PE3](#OQ-PE3) | *Ruling.* **Names key on the vendor's agent, not the company or service**: the packs are `claude-auth`, `codex-auth` and `copilot-auth` (`openai-auth` and the landed `github-copilot` renamed), and the selection name is the bare agent name (`claude`, `codex`, `copilot`). Old pack and selection names are refused naming the new one, never aliased | 2026-10-29 | ✅ `TestTheProviderPacksDeclareAProfileNamedForTheAgent`, `TestAFormerPackNameIsRefusedNamingTheNewOne`, `TestTheLaunchRefusesTheFormerCopilotProfileNamingTheNewOne`, `TestHostUndeclaredCopilotProfileNamesItsPack` |
| <a id="OQ-PE4"></a>[OQ-PE4](#OQ-PE4) | *Ruling.* **The undeclared-profile refusal types out the user-config declaration** when the name is in a selected agent's `built_in_providers`, and names the shipped pack when one declares it (`UndeclaredProfileHelp` at launch, `yolo host` and `yolo check`) | 2026-10-29 | ✅ `ShippedProfileDeclarers`, `packload.UndeclaredProfileHelp` (`TestTheLaunchTypesOutTheDeclarationForABuiltInName`, `TestAnUndeclaredBuiltInNameTypesOutItsDeclaration`, `TestCheckTypesTheDeclarationForABuiltInName`) |
| <a id="OQ-PE5"></a>[OQ-PE5](#OQ-PE5) | *Ruling.* **`claude-oauth-broker` moves into `claude-auth`**, beside its provider, as `openai-auth-broker` sits in `codex-auth`; `yolo loopholes list` attributes it there. The move changes no behavior | 2026-10-29 | ✅ `packs/claude-auth/loopholes/claude-oauth-broker` (`TestTheClaudeOAuthBrokerIsClaudeAuthsLoophole`, `TestEveryShippedLoopholeHasARow`, `TestEveryShippedLoopholePackSurvivesThePreflight`) |
| <a id="PE-D1"></a>PE-D1 | *Design decision.* A vendor agent pack lists its vendor's provider in `built_in_providers` where its derive would write a row for it; otherwise `needs` alone binds the platform (`bindsPlatform`), covering the vendor CLI with no row, no env and no warning. Neither `codex` (already mapped through `plans` and `yolo_lists`) nor `claude` (derive writes nothing for `anthropic`) needed a new entry | 2026-10-29 | ✅ `TestClaudeOnTheClaudeProfileStaysOnItsOwnLogin`, `TestCopilotOnTheCopilotProfileStaysOnItsOwnLogin` |
| <a id="PE-D2"></a>PE-D2 | *Design decision.* A long-tail built-in provider earns a pack only for special handling: a credential service, a yolo-owned list, a plan mapping, a pinned endpoint, or a platform two agents must share | 2026-10-29 | ✅ no long-tail pack shipped |
| <a id="PE-D3"></a>PE-D3 | *Design decision.* The `anthropic` provider in `claude-auth` declares no endpoint in v1; a bridge-carried subscription arm ([OQ-BR18](../design/wire-bridge-gateway.md#decision-ledger)) adds one under the pin when built | 2026-10-29 | ✅ `packs/claude-auth/pack.toml` declares none |
| <a id="PE-D4"></a>PE-D4 | *Design decision.* A boolean `pinned_endpoint` on the provider contribution refuses any user-layer endpoint add or change, naming the fix; all three subscription packs set it (the provider flag [OQ-BR2](#bi-oq-1) deferred until more than one subscription provider existed) | 2026-10-29 | ✅ `packdecl.Contribution.PinnedEndpoint`, `packload.PinnedEndpointRefusal` (`TestASubscriptionProvidersEndpointIsPinned`, `TestPinnedEndpointIsAProviderKey`); scope per [PE-D9](#PE-D9) |
| <a id="PE-D5"></a>PE-D5 | *Design decision.* The Copilot declaration lives in its own pack, brought in by `copilot` through `needs`; `packs/pi` keeps only the name in `built_in_providers` | 2026-10-29 | ✅ landed as `packs/github-copilot` ([BI-D14](#BI-D14)), renamed to `copilot-auth` under [OQ-PE3](#OQ-PE3) |
| <a id="PE-D6"></a>PE-D6 | *Design decision.* The provider's name stays the id the agents' own clients key it by, which is also its `platform` (`anthropic`, `openai-codex`, `github-copilot`), because `built_in_providers.names` matches the yolo provider's name and an agent-named provider would require a `plans` remap in every agent pack; the agent's name is carried by the pack and the selection alias | 2026-10-29 | ✅ provider ids unchanged |
| <a id="PE-D7"></a>PE-D7 | *Design decision, made in the build (reversible by the owner).* A former name is recorded by the pack that took it over, in a top-level manifest key `formerly` (`packs`, `providers`, and legacy `profiles`). The unknown-`packs`-entry refusal and the undeclared-profile refusal read it from the shipped manifests to name the new name; nothing is aliased. Top-level beside `needs` so an older reader skips it instead of dropping a contribution (`packs/releasedecode_test.go` lists it) | 2026-10-29 | ✅ `packdecl.Formerly` (`TestAFormerlyRecordRoundTrips`, `TestAFormerlyRecordNoRefusalCouldUseIsRefused`, `TestTheFormerPackNamesNameTheirNewPacks`) |
| <a id="PE-D8"></a>PE-D8 | *Design decision, made in the build (reversible by the owner).* The typed declaration in `UndeclaredProfileHelp` names the user config (`~/.config/yolo-jail/config.toml`, or `~/.config/yolo-jail/config.jsonc` on a legacy user config), not a workspace file, because `profiles` and `active_provider` are user-scope-only ([OQ-CS5](#oq-cs5)) | 2026-10-29 | ✅ `TestAnUndeclaredBuiltInNameTypesOutItsDeclaration` |
| <a id="PE-D9"></a>PE-D9 | *Design decision, made in the build (reversible by the owner).* `pinned_endpoint` guards **addresses**: after the user layer merges, every `base_url` the provider has must be one the pack declared, so adding or moving an address is refused while removing one (`endpoints = null`) is allowed because removing sends the token nowhere new | 2026-10-29 | ✅ `TestASubscriptionProvidersEndpointIsPinned` |

**Rejected, so nobody proposes them again:** agent packs bringing no provider pack at all (Option A:
`packs = ["claude"]` could not name the subscription Claude Code already defaults to, and `codex`
users stayed one unknown pack away from the broker that prevents multi-jail logouts); implicitly
declaring every agent-built-in provider (Option B: reverses mandatory declaration and gives
nothing-by-default a 45-name exception while still needing packs for special handling); and a
generic `enable_providers` config key (Option D: duplicates `packs` without being able to carry a
loophole).

### The profile-variant rulings

These rows carry the **bare** `OQ-N` ids of the retired profile-variant design
(`profiles-as-pack-variants.md`), and `D8` from that design's diff table. A bare id is ambiguous
across this repository — a dozen other docs carry a first question of their own under the same number — so these resolve here only
when a citation names this doc or the retired design beside them. The anchors carry a `pv-`
prefix for that reason. Rows marked SUPERSEDED are tombstones: the id is still cited, and the
row says what replaced it.

| Ruling | Why it holds |
| :--- | :--- |
| <a id="pv-oq-1"></a>[OQ-1](#pv-oq-1) — `autonomy` and `profile` stay two kinds | The confinement-conditional keys live in `autonomy` and nowhere else, and the selectors are asymmetric: the notch chooses a posture and nothing a config or CLI writes can reach it, while a profile name arrives through channels a user writes. Merging them puts a permission bypass behind a user-owned selector. |
| <a id="pv-oq-2"></a>[OQ-2](#pv-oq-2) — `providers` stays flat | A profile selects a provider by name and never reshapes the map; where one credential serves several endpoint shapes, the shape axis lives inside the entry as `endpoints.<protocol>`. |
| <a id="pv-oq-3"></a>[OQ-3](#pv-oq-3) — SUPERSEDED by [OQ-CS6](#oq-cs6) | Profile names were free-form and never checked. Declaration is now mandatory and an undeclared name refuses the launch; a code comment still reading "profile VALUES are free-form" is stale. What survives is that a gated contribution whose name is not selected is a clean skip. |
| <a id="pv-oq-4"></a>[OQ-4](#pv-oq-4) — Claude Code honors `settings.json`'s `env` block before the first API call | MEASURED (claude 2.1.252, scratch config dir, inherited `ANTHROPIC_*` scrubbed): a settings-only `ANTHROPIC_BASE_URL` produced traffic identical to the process-env control. It is what lets a flag like `CLAUDE_CODE_USE_BEDROCK` ride the config file — UNMEASURED for that variable itself. |
| <a id="pv-oq-5"></a>[OQ-5](#pv-oq-5) — SUPERSEDED in part by [OQ-CS6](#oq-cs6) | A bare `-p <name>` still reaches every selected pack — that half stands. "Declared or not" is dead: the name must be declared. |
| <a id="pv-oq-6"></a>[OQ-6](#pv-oq-6) — `api_key_env` is renamed `api_key_env_name` | The value is the NAME of a variable, and the spelling says so before the regex has to. The old key is refused by name with the replacement in the message. |
| <a id="pv-oq-7"></a>[OQ-7](#pv-oq-7) — SUPERSEDED by [OQ-PT8](#oq-pt8) | A `null` in a profile's env map once meant *unset*; the map died with the profile body. Pack env values are literal strings, and a derive's `ctx.tombstone` is the only removal. |
| <a id="pv-oq-8"></a>[OQ-8](#pv-oq-8) — a pack's gated env later-wins over its own static env | The variant is the more specific intent and overrides its own default; it is not a load error. The fold stays per pack, so a later pack's static value still beats an earlier pack's gated one. |
| <a id="pv-oq-10"></a>[OQ-10](#pv-oq-10) — the launch line says DECLARED and RECEIVED, never "honored" | What a derive does with the string is unobservable from the launcher; a print that overclaims is the silent-skip failure wearing a badge. |
| <a id="pv-oq-12"></a>[OQ-12](#pv-oq-12) — `kind: "provider"` exists; pack defaults < user overrides | Endpoints are facts about the service and belong in a shareable pack; only the credential pointer is machine-local. It reversed the design's own "providers stay a config key". |
| <a id="pv-oq-13"></a>[OQ-13](#pv-oq-13) — the credential preflight is scoped to the SELECTED set | Selecting a provider pack is the intent. "Configured but unselected stays inert" was withdrawn: an unkeyed provider in the catalog is a failure at the agent's first request. |
| <a id="pv-oq-14"></a>[OQ-14](#pv-oq-14) — SUPERSEDED by [OQ-CS8](#oq-cs8) and [OQ-PT9](#oq-pt9) | The provider-declared `env_shape` is gone with its validators; the agent's own pack composes the variables in its env derive, credential included. What survives is "no agent is special-cased" — a code comment citing it as the live binding is stale. |
| <a id="pv-oq-16"></a>[OQ-16](#pv-oq-16) — `config-overlay` takes a `profile` gate, and it is the cross-pack mechanism | A cross-pack contribution already has collision detection, provenance, a footprint and a layer here; a second, fragment-shaped kind would answer none of those. What the overlay carries was re-ruled by [OQ-PT3](#oq-pt3). |
| <a id="pv-oq-17"></a>[OQ-17](#pv-oq-17) — the host notch's overlay gate reads USER-SCOPE config only | A gated overlay rewrites real-home keys, and a workspace config is agent-editable. The jail notch reads the table the launcher emitted, whose blast radius is the disposable home. |
| <a id="pv-d8"></a>[D8](#pv-d8) — Bedrock's non-secret half is a managed patch to `claude/settings` | `yolo host apply` refuses a pack's `env`, and a bare invocation outside yolo gets no process env; the settings file is the channel both survive. The process env still carries the credentials and the region. |

### The provider-reach rulings

These rows carry the ids of the retired provider-reach reference
(`cerebras-pack-and-copilot-delivery.md`), whose body is now
[provider reach](#provider-reach-which-agents-a-provider-can-reach-at-all),
[copilot's BYOK contract](#copilots-byok-contract) and
[`packs/cerebras/README.md`](../../packs/cerebras/README.md). Code comments cite `D-2` and
`D-3`. The ids are bare, and as with [the profile-variant rows](#the-profile-variant-rulings) a
bare id is ambiguous across this repository, so the anchors carry a `reach-` prefix.

| Ruling | Why it holds |
| :--- | :--- |
| <a id="reach-d-1"></a>[D-1](#reach-d-1) — Cerebras ships exactly one model alias | The excluded model's documented tool-hallucination warning and disabled parallel tool calls disqualify it from unattended use; user config is the place to add it back. |
| <a id="reach-d-2"></a>[D-2](#reach-d-2) — copilot's delivery is env-only, with no config surface | Copilot's BYOK has no file keys at all, so a config derive would render into nothing. The `providers.json` agent file a jail writes for a provider with a model list ([MM-D31](../design/model-lists-and-pickers.md#MM-D31)) is read through an environment variable, `COPILOT_PROVIDERS_CONFIG`, not from a copilot config file. |
| <a id="reach-d-3"></a>[D-3](#reach-d-3) — copilot's producer prefers the `anthropic` endpoint when a provider declares both | The anthropic route is the richer surface and `anthropic` is copilot's first-class provider type. Cited from `internal/wirebridged`, whose serve decision follows from it. |
| <a id="reach-d-4"></a>[D-4](#reach-d-4) — **reversed by the bridge**: Cerebras declares a context window | D-4 ruled the option out while claude could not ride Cerebras. The bridge made claude and copilot reachable, and both consume the window, so the option is live. The original reasoning still stands as the rule: an option no reachable agent reads is dead weight. |
| <a id="reach-oq-1"></a>[OQ-1](#reach-oq-1) — ship a claude-wire translation proxy as its own pack, joined by `needs` | Shipped as the wire bridge, which is what gave Cerebras an anthropic endpoint ([`wire-bridge.md`](wire-bridge.md)). |
| <a id="reach-oq-2"></a>[OQ-2](#reach-oq-2) — a credential is composed only when the provider's declaration does not name a protocol this agent cannot reach | A credential travels with the address it was minted for, or not at all: composing it anyway sends a third-party key to the agent's default first-party host. **Interim by design, and now spent:** [`protocol-resolution.md`](protocol-resolution.md) made the state unreachable by refusing the pairing above the derive, and the branch was deleted rather than reworked. |
| <a id="reach-oq-3"></a>[OQ-3](#reach-oq-3) — the pack README states the rate limits | A free tier that cannot sustain an agent loop must say so where the user chooses the pack. |

### The zai rulings

These rows carry the `OQ-Z` ids of the retired zai worked example (`zai-plumbing.md`), whose body
is now [`packs/zai/README.md`](../../packs/zai/README.md) and the sections linked from each row.
Code comments cite them.

| Ruling | Why it holds |
| :--- | :--- |
| <a id="oq-z1"></a>[OQ-Z1](#oq-z1) — z.ai's OpenAI route speaks **chat-completions only** | An authenticated probe on both routes: `POST /v4/responses` is 404 on the plain and coding-plan routes, while `/v4/chat/completions` answers on the same host. A keyless probe cannot settle it, because z.ai's edge 401s nonexistent paths too, authenticating before routing. Its consequence is that z.ai's openai endpoint has no codex spelling. ⚠ Its *derive-default* half is superseded by [OQ-Z7](#oq-z7): the probe measured z.ai's HTTP surface, which is not codex's config vocabulary. |
| <a id="oq-z2"></a>[OQ-Z2](#oq-z2) — **one provider, one API key, any shape needed** | The two-entry bridge (`zai` plus `zai-claude`) duplicated a credential and a set of model aliases to express one service. `endpoints`-by-protocol is the required end state, and the shape axis lives inside the entry. |
| <a id="oq-z3"></a>[OQ-Z3](#oq-z3) — **no env reference form; user-written env stays literal-only** | Ambient process env must not be a config-rendering input, so yolo writes references verbatim and the consumer resolves them. An alias costs one literal line in the same `0600` file. ⚠ The *derive* `ctx` is not secret-free: the env producer's copy of the provider table is hydrated. The composed table the launch relays is secret-free, pinned by `TestAgentEnvHydratesOnlyTheDerivedCopy`. |
| <a id="oq-z4"></a>[OQ-Z4](#oq-z4) — **Claude Code honors the settings `env` block before its first API call** | Measured against a controlled listener with inherited `ANTHROPIC_*` scrubbed: a settings-only base URL produced traffic identical to the process-env control. It is what makes the settings block a real delivery channel ([OQ-4](#pv-oq-4) records the same measurement). |
| <a id="oq-z5"></a>[OQ-Z5](#oq-z5) — a pack patches another pack's surface through `config-overlay`, never through a profile's own config body | A profile's config patches folded only into surfaces the same pack owns, and `packs/zai` owns no claude surface, so such a patch was silently dropped. Found as a live bug in the flagship manifest by a completeness audit. The profile body has since lost its `config` altogether ([OQ-PT8](#oq-pt8)), and an orphaned patch is now reported rather than dropped ([NS-D22](pack-system.md#ns-d22)). |
| <a id="oq-z6"></a>[OQ-Z6](#oq-z6) — the three `endpoints` closure rules | Each closed a hole the schema sketch left. (1) `base_url` is valid only alone, `endpoints` and `base_url` together being an error. ⚠ Since superseded: the bare `base_url` shorthand is now refused outright ([the shorthand is removed](protocol-resolution.md#the-single-protocol-base_url-shorthand-is-removed)), and the pair stays refused ([P2](#principles)). (2) The derive gate is the provider's URL for the protocol that agent resolves ([provider reach](#provider-reach-which-agents-a-provider-can-reach-at-all)). (3) The derives write a catalog, not a choice: presence is not selection ([the principle](#principles)). |
| <a id="oq-z7"></a>[OQ-Z7](#oq-z7) — **`wire_api` is translated, never passed through; `openai-chat` is retired, not renamed** | Each derive owns a provenance-bearing dialect map and emits nothing for a canonical value its agent cannot spell. Reopening the enum as a free string restores the pass-through failure the closed vocabulary closed ([OQ-PT1](#oq-pt1)). |

### The extension-model rulings

These rows carry the `OQ-XM` ids of the extension-model design, ruled 2026-09-28 and graduated
here from [`extension-model-defaults.md`](../research/extension-model-defaults.md), which keeps
the survey of how pi's extensions pick models. Code comments cite them. Body:
[tier aliases](#tier-aliases) and [extensions that launch agents](#extensions-that-launch-agents).

| Ruling | Why it holds |
| :--- | :--- |
| <a id="oq-xm1"></a>[OQ-XM1](#oq-xm1) — core exposes tier resolution to derives (`yolo.model_for`), and names no extension | yolo must not take an opinion on which extensions to support; one generic helper makes an adapter pack a few lines of Lua without core knowing it exists. |
| <a id="oq-xm2"></a>[OQ-XM2](#oq-xm2) — `frontier` is a fourth conventional alias, under the same warn-don't-refuse rule | Extensions ask for a most-capable class (`big`, `frontier`); without a yolo name for it each adapter would invent one. Each adapter maps yolo's names onto its extension's; core maps none. |
| <a id="oq-xm3"></a>[OQ-XM3](#oq-xm3) — pi-subagents' `subagents` block stays in pi's derive, for every provider, and never crosses providers | *"I want always the default to switch to the default … And regardless, it shouldn't be able to cross providers."* Moving it to an optional adapter pack, the leaning, was rejected; keeping it codex-only left every other provider's child on a stale model. |
| <a id="oq-xm4"></a>[OQ-XM4](#oq-xm4) — role variables `YOLO_MODEL_<ROLE>`, set per agent and never jail-wide | A jail-wide variable is wrong the moment two agents run different profiles; they waited for the per-agent env files of [OQ-CN6](#oq-cn6). |
| <a id="oq-xm5"></a>[OQ-XM5](#oq-xm5) — no model-roles proposal to pi upstream | Ruled against the leaning: adapters stay the way yolo reaches each extension's own settings. |

### The extension-model build ledger

The implementation decisions taken under those rulings, `XM-D1` to `XM-D9`, kept with their ids
because code comments and sibling docs cite them. Each is built.

| ID | Decision |
| :--- | :--- |
| <a id="XM-D1"></a>XM-D1 | **`yolo.model_for(alias)` answers for the SELECTED provider only** (since active sets, or a named entry of the agent's set) and returns `<provider>/<id>` and the bare id, or `nil`. Another provider declaring the alias is never borrowed from, since a child handed that model would cross providers. The bare id is returned because agents spell models differently and a derive may normalize before qualifying; the id is never parsed, so kilo's `vendor/model` ids survive whole. No provider selected, or one with no row: `nil`, silently. Like every `yolo.*` member it is a version boundary, so a shipped derive treats `nil` as "resolved nothing". |
| <a id="XM-D2"></a>XM-D2 | **Only the four conventional aliases warn when missing**, through `DeriveCtx.Warn`; any other name is open vocabulary and silent when absent, because a derive may probe an exact id a profile names. The boot loop and `yolo check`'s dry run route the warning to the boot's once-per-message warning. |
| <a id="XM-D3"></a>XM-D3 | **One function writes the `subagents` block for every provider**, codex's shape kept: `defaultProvider`, `defaultModel` as `<provider>/<id>` (the model the chat selection starts on, so the two cannot drift; codex's is `codexDefault`), and an enforced, strict `modelScope`. Which ids `allow` lists was later narrowed by [OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3): the configured ids under an `only` and on `openai-codex`, else the [XM-D4](#XM-D4) scope. |
| <a id="XM-D4"></a>XM-D4 | **The provider-level scope `<provider>/*`**, strict and enforced, rather than no scope (a child could name any provider's model) or an empty `allow` (pi-subagents refuses it as a settings error). It keeps the never-cross-providers guarantee and allows another model of the same provider; pi-subagents turns `*` into `.*`, so ids with slashes of their own match too. |
| <a id="XM-D5"></a>XM-D5 | **When yolo can name no default, `subagents.defaultModel` is tombstoned, not omitted**, so a host-layer value (a codex policy, say) cannot start every other provider's child on the wrong provider; deleted, the child inherits the parent's model, which is on the selected provider. The rest of a host's `subagents` object is kept. |
| <a id="XM-D6"></a>XM-D6 | **The block is a computed key, and a profile switch needs no clearing logic.** Selection lifts scalars and arrays of scalars only, so [OQ-PSW2](#oq-psw2)'s deselect rule does not govern it: a computed key is re-asserted every boot while a profile is active, each switch rewrites every leaf yolo names, and a deselect writes no block. |
| <a id="XM-D7"></a>XM-D7 | **claude's and opencode's derives do not call the helper.** claude reads its own tier names, then the conventional aliases, by hand ([MM-D17](../design/model-lists-and-pickers.md#MM-D17)); opencode's `small_model` tries a chain of names (`haiku`, `fast`, `small`), not one tier. |
| <a id="XM-D8"></a>XM-D8 | **Core composes the role variables for every agent with a profile**, in the env-derive runner (`packload.ModelRoleVars` beside `packload.AgentEnv`), so every vehicle delivers them with no new reader and an agent pack cannot forget the relay. Names are `YOLO_MODEL_` plus the upper-cased alias, for the four conventional aliases only; the value is `yolo.model_for`'s qualified return through the same lookup (`luahook.ModelAliasID`), for the agent's PRIMARY provider. A same-named variable the agent's own pack sets wins. `yolo check` composes none, since it runs no derive. |
| <a id="XM-D9"></a>XM-D9 | **A role the agent's provider does not name is removed, and only when some provider in the launch's table names it; a missing role is silent.** A child inherits its parent's environment, so a stale `YOLO_MODEL_FAST` would hand it a model across providers. The per-agent file removes only a value yolo set elsewhere, so a value the user typed stays ([OQ-CN8](#oq-cn8)); the host exec removes it outright. An agent with no profile writes no file and removes nothing, as [CN-D8](#CN-D8) accepts for every inherited value. Nothing warns, since no derive asked. |

### The local-endpoint rulings

These rows carry the `OQ-LM` ids of the local-inference survey, ruled 2026-09-14 and graduated
here from [`local-model-endpoints.md`](../research/local-model-endpoints.md), which keeps the
per-agent and `llama-server` findings. Code comments cite them. Body:
[a local inference server is a provider](#a-local-inference-server-is-a-provider).

| Ruling | Why it holds |
| :--- | :--- |
| <a id="oq-lm1"></a>[OQ-LM1](#oq-lm1) — local endpoints are a MODE of the provider system, not a parallel `llm_endpoints` key | A mode is a bundle (credential, env and model ids together), and splitting them is how a switch half-lands silently; a bare `{base_url, model}` key re-creates that for local models. Built as `packs/llamacpp`, pinned by `internal/packdecl/llamacpppack_test.go`. |
| <a id="oq-lm2"></a>[OQ-LM2](#oq-lm2) — a local endpoint normally needs no key; the key path exists for the hosted case | Every agent here accepts a dummy against a keyless `llama-server`, so the shipped pack names no variable (`TestLlamacppNamesNoCredentialVariable`). A user-named key is then required by the credential preflight rather than silently dropping the endpoint, as the MCP precedent's `requires_env` would have. |
| <a id="oq-lm3"></a>[OQ-LM3](#oq-lm3) — a provider address is user-scope only | A workspace config is a file the agent in the jail can rewrite, and repointing its inference at a chosen URL is total and silent. Since widened to every credential-routing field ([NC-D63](../plans/notch-convergence.md#NC-D63)); `config.validateProviderCredentialScope`. |
| <a id="oq-lm4"></a>[OQ-LM4](#oq-lm4) — no scope gate on `forward_host_ports`, deliberately | *"We have the config diff confirmation already and this isn't a high risk."* An added entry cannot reach a launch without a human seeing it in the [config-change approval](config-safety.md), and a forwarded port is bounded by what listens on it; unlike [OQ-LM3](#oq-lm3), it is visible and partial. |
| <a id="oq-lm5"></a>[OQ-LM5](#oq-lm5) — the recipe and the build were not sequenced | Both landed. The manual smoke turn per agent against a live server is still owed and recorded as UNMEASURED in the body. |
| <a id="oq-lm6"></a>[OQ-LM6](#oq-lm6) — two writers for one path are a fatal error, not a merge or a precedence rule | *"I don't want weird recursive loops or anything in our resolution. I don't see a use case for this."* A pack surface and a `host_files` entry at one destination cannot both be satisfied, so the launch refuses instead of choosing a winner; this is what stops a pack-managed, read-only file being corrupted by a second writer. |

### The provider-inherits rulings

The rulings and decisions behind
[a provider may inherit another's settings](#a-provider-may-inherit-anothers-settings), carrying the
ids of `provider-inherits.md` (built 2026-11-10, graduated here 2026-12-03, since deleted). The
owner ruled [`OQ-PI1`](#OQ-PI1)–[`OQ-PI3`](#OQ-PI3) on 2026-11-10; `PI-D1`–`PI-D9` were lead
decisions. Code comments and sibling docs cite these ids.

| ID | Ruling / Decision | Date | Evidence |
| :--- | :--- | :--- | :--- |
| <a id="OQ-PI1"></a>[OQ-PI1](#OQ-PI1) | **What is inherited: A — everything except credentials, names and variants: models, default model, region, options.** The owner: *"1 eys."* (the lead's framing: "bedrock-key is bedrock with a different credential.") | 2026-11-10 | ✅ `TestAChildTakesItsParentsUserSettings`, `TestAChildInheritsThePackLayerDefaultModelInTheDeclarations` |
| <a id="OQ-PI2"></a>[OQ-PI2](#OQ-PI2) | **The shipped `bedrock-key` inherits by default: A — yes.** The owner: *"2. yes."* | 2026-11-10 | ✅ `packs/bedrock/pack.toml`; `TestTheShippedBedrockKeyInheritsTheUsersBedrockSettings` |
| <a id="OQ-PI3"></a>[OQ-PI3](#OQ-PI3) | **The parent's user-added variants do not follow: A — no.** The owner: *"3. A"* | 2026-11-10 | ✅ `TestTheCredentialTheNamesAndTheVariantsNeverCarryOver` |
| <a id="PI-D1"></a>PI-D1 | **Materialize in the composed table, after the user layer.** The child starts from the parent's finished entry, so the user's `providers.<parent>` edits flow through; consumers read only composed entries ([ML-D1](../design/model-lists-and-pickers.md#ML-D1)), so no derive learns the key. The key is stripped from every composed entry. | 2026-11-10 | ✅ `internal/packload/providerinherits.go` (`compose`, `stripInherits`); `TestTheComposedTableNeverHoldsInherits`, `TestAUserMayDeclareAChildAndNameItsParent` |
| <a id="PI-D2"></a>PI-D2 | **Never carried over: `api_key_env_name`, `name`, `alias`, `variants`, `inherits`.** A credential is the one thing that makes the child a different route; a name or variant name is a sole-owned selection name. A user child with no `api_key_env_name` and an inherited `platform` co-claims that platform's names, exactly as a user provider that writes the `platform` itself does. | 2026-11-10 | ✅ `notInherited` in `internal/packload/providerinherits.go`; `TestTheCredentialTheNamesAndTheVariantsNeverCarryOver` |
| <a id="PI-D3"></a>PI-D3 | **A child's `models` contributions apply after it inherits.** Otherwise a pack's `only` aimed at the child narrows an empty list and the inherited list then escapes it. The child's contributions keep [MM-D11](../design/model-lists-and-pickers.md#MM-D11)'s two passes (every `add`, then every `only`), and the child's user entry still writes last. A child's row may `twin_of` an inherited row, because twins are validated on the composed entry. | 2026-11-10 | ✅ `TestAChildOnlyContributionNarrowsTheInheritedList`, `TestAChildRowMayTwinAnInheritedRow`, `TestScopedModelViewsFollowInheritanceAndIntersectChildScope` |
| <a id="PI-D4"></a>PI-D4 | **One level only; a chain, a cycle, a self-reference or a missing parent refuses.** A chain would make the composed result depend on resolution order, and one level covers the case in hand. Each refusal names the verb that fixes it. | 2026-11-10 | ✅ `resolveInherits` in `internal/packload/providerinherits.go`; `TestInheritsRefusalsNameTheNextStep` |
| <a id="PI-D5"></a>PI-D5 | **`inherits` is user-scope only.** It can change a provider's `platform` and `endpoints`, which are user-scope only because they decide where a credential goes; a workspace file could otherwise point a provider at another provider's address or platform. `inherits = ""` is refused in a workspace too, since it can withhold a platform. | 2026-11-10 | ✅ `internal/config/validateproviders.go`; `TestWorkspaceProviderInheritsIsRefused`, `TestConfigSetWritesProviderInheritsAtUserScopeOnly` |
| <a id="PI-D6"></a>PI-D6 | **`inherits = ""` (or a null) opts out.** The user's value replaces the pack's, as every scalar does. | 2026-11-10 | ✅ `effectiveInherits` in `internal/packload/providerinherits.go`; `TestAnEmptyInheritsInTheUserLayerOptsOut`, `TestConfigSetWritesProviderInheritsAtUserScopeOnly` |
| <a id="PI-D7"></a>PI-D7 | **A disabled parent still lends its entry.** When the user sets `providers.<parent>` to null, the child inherits the parent's entry as the packs composed it (the user's null leaves no user layer to include), and only then is the parent dropped. Disabling the SSO route must not break the key route, which is what a machine with no SSO does. | 2026-11-10 | ✅ `inheritsPlan.snapshot` in `internal/packload/providerinherits.go`; `TestANulledParentStillLendsAndIsGone` |
| <a id="PI-D8"></a>PI-D8 | **Declaration readers that look a provider up by name follow the pack-layer `inherits`.** The region variables a selected provider reads are a declaration fact (`region_env_name`), not a composed one, so the reader that lists a selected provider's region variables (`unknownlaunchenv.go`) takes the parent's when the child declares none. The region pre-flight keys on platform and is unchanged. | 2026-11-10 | ✅ `inheritedRegionEnvName` in `internal/cli/run/unknownlaunchenv.go`; `TestAnInheritingProviderTakesItsParentsRegionVariables` |
| <a id="PI-D9"></a>PI-D9 | **`yolo config why`/`dump` origin for inherited values is backlogged**, not built: those commands read config layers, not the composed table, so showing "inherited from bedrock" needs a composed-table origin trace they do not have. | 2026-11-10 | [BACKLOG](../plans/BACKLOG.md) |

### The provider-and-profile redesign rulings

These rows carry the rulings of the retired provider-and-profile redesign
(`providers-and-profiles-redesign.md`, graduated 2026-12-03 and deleted; its implementation
decisions, `PP-D1` to `PP-D15`, are [below](#the-provider-and-profile-redesign-build-ledger)).

| ID | Ruling | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="OQ-BR8"></a><a id="D5"></a>[OQ-BR8](#OQ-BR8) | **Maintainer ruling:** a provider fact keys on the provider, in each agent's derive, never on the profile's name. *"just because you have a differently named profile here doesn't mean that things should happen differently. So we need to fix this bug. Like you need to be able to define your own and get the same behavior."* Closes trap **D5**, where a second profile over one provider silently lost every name-gated fact. A user-defined provider gets the same behavior through [OQ-BR2](#OQ-BR2)'s marker | 2026-09-29 | ✅ [PP-D2](#PP-D2) to [PP-D6](#PP-D6) |
| <a id="OQ-BR2"></a>[OQ-BR2](#OQ-BR2) | **Maintainer ruling:** the marker is a declared provider field, `platform` (for example `"platform": "aws-bedrock"`), open vocabulary, unknown values inert, accepted by both `internal/packdecl` and `knownProviderKeys`; a derive recognizes a provider by it, never by a name | 2026-09-29 | ✅ [PP-D7](#PP-D7) |
| <a id="OQ-PP1"></a>[OQ-PP1](#OQ-PP1) | **Answered by [OQ-RC3](config/rulings.md#OQ-RC3)'s ruling** (2026-10-25, the owner taking the leaning: *"B: the common case is one name, and the rare case keeps the profile that already works"*) **and extended by [RC-D68](config/rulings.md#RC-D68) and [RC-D69](config/rulings.md#RC-D69)** (2026-11-03). A provider is selectable directly by its own name (or its `name` / `alias`) and starts on its `model`; a variant (`[providers.<id>.variants.<v>]`) is a second configuration of one provider (different model or `via`), selected as `<provider>/<variant>` or its own top-level `name`; every collision is fatal; `native` leaves an agent to its own login. Packs declare `[providers.<id>]`, same-named shipped profiles are deleted, `[[profile]]` in `pack.toml` is retired (read as legacy spelling for the migration window), and `active_provider` replaces `profile` ([OQ-RC14](config/rulings.md#OQ-RC14)) | 2026-10-25 | ✅ `4d96756cb` (`config.SelectableProfiles`, `TestActiveProviderSelectsProviderVariantAndAlias`); extended 2026-11-03 in `5d2499271` (`providers.*.name`, `variants.*.name`/`.alias`, `[providers.<id>]` in packs, `[[profile]]` retired) |
| <a id="OQ-PP2"></a>[OQ-PP2](#OQ-PP2) | **Answered by [OQ-BR1](#oq-br1)'s ruling** (2026-09-29, the maintainer: *"by default we should pick the right thing, the native by default, but we should allow configurations to force the bridge"*) **and [OQ-WG2](../design/wire-bridge-gateway.md#decision-ledger)'s** (2026-09-25: *"this should be a property of the profile"*). The transport is derived per agent (a native client for the provider's `platform` or endpoints, else the bridge), and a profile's or variant's `via` forces the bridge. No provider declares a per-agent table, which also keeps agent knowledge out of providers ([OQ-CS8](#oq-cs8)) | 2026-09-30 | ✅ native Bedrock derives ([BR-D9](#BR-D9) to [BR-D14](#BR-D14)); `bedrock-bridge` ([BR-D16](#BR-D16)), carrying every agent through the bridge ([WG-I39](../design/wire-bridge-gateway.md#WG-I39)) |
| <a id="OQ-PP3"></a>[OQ-PP3](#OQ-PP3) | **Answered by [OQ-AP3](#OQ-AP3)'s ruling** (2026-09-29, the maintainer: *"if you don't direct it at a specific agent, then we should print out a message showing you … these will only get the first one and the others will be ignored"*). A bare `-p X` names, on one launch line, each agent it does not reach, and never refuses, so a jail with several agents still launches | 2026-09-30 | ✅ `packload.ProfileDisclosure.Warnings`, pinned by `TestABareProfileNamesEveryAgentItDoesNotReachOnOneLine`, `TestTheUnreachedAgentsOfOneProfileShareOneLine`, and `TestNoteUseProfilesWarnsWhereTheSelectionReachesNothing` |

**Rejected, so nobody proposes them again:** matching providers by name in derives (stringly-typed;
breaks for a user's own Bedrock provider under another name); inferring Bedrock from "has `region`
and no `endpoints`" (fails when a provider declares neither); placing a service name in `wire_api`
(Bedrock is a platform, not a wire protocol — [OQ-PT1](#oq-pt1)) or in `endpoints` (an endpoint
requires a `base_url` that contains a region a pack does not know); and naming the provider field
`service` (collides with `kind: "service"` in the manifest vocabulary).

### The provider-and-profile redesign build ledger

The rulings and implementation decisions of the redesign, `PP-D1` to `PP-D15`, kept with their ids
because code comments and sibling docs cite them. Each is built.

| ID | Ruling / Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="PP-D1"></a>PP-D1 | **Maintainer ruling, from a rollout review:** yolo obeys a Bedrock switch (`CLAUDE_CODE_USE_BEDROCK`) that a user wrote in their own Claude settings, and when no Bedrock provider is selected for claude, so the credential gate sends it no AWS credential, the launch prints one line naming the conflict and both fixes (`-p bedrock`, or remove the key). yolo deletes nothing it did not write: the maintainer's *"there could be any uncountable number of environment variables … that we can just like never know about"* rules deletion out; the line exists because the gate is yolo's, so the failure is yolo's to name. **The same premise read from yolo's side** (review, 2026-09-29): a switch `yolo host apply` wrote into the real file for claude's host selection is yolo's, so the next apply that stops asserting it removes it ([HC-D25](host-agent-environment.md#HC-D25)), and while it is there the line names it as yolo's write, never as the user's | 2026-09-29 | ✅ [PP-D8](#PP-D8); yolo's own write [HC-D25](host-agent-environment.md#HC-D25) |
| <a id="PP-D2"></a>PP-D2 | *Implementation decision.* **Where each name-gated fact went.** claude's `CLAUDE_CODE_USE_BEDROCK`, in env and in `claude/settings`, into claude's own derive, set when `ctx.selected_platform` is `aws-bedrock` and the profile routes through no via service. claude's and pi's OpenAI login prelaunch into their env derives (pi gained a `yolo.env` producer), keyed on the selected provider `openai-codex`: that provider is every agent's built-in subscription provider id, which the derives already match by name, so it takes no platform. llamacpp's `CLAUDE_CODE_ATTRIBUTION_HEADER` became the provider option `attribution_header: "false"`, which claude's derive translates; only claude receives it now. aws-auth's pointer: [PP-D3](#PP-D3) | 2026-09-29 | ✅ `nativeBedrock` in `packs/claude/derive.lua` |
| <a id="PP-D3"></a>PP-D3 | *Implementation decision.* **aws-auth's pointer rides a `platform` gate on its `env` contribution, not a composed provider row.** The pointer carries a per-launch secret (`{caller_token}`) that no composed table may hold ([What this does not license](#what-this-does-not-license)), and its `served_by` and `overridden_by` declarations live on the contribution. So `env` takes a second gate, `platform: "<p>"`, which fires for each agent whose selected provider declares that platform: the recipients a row composed into every such provider would have had. One gate per contribution, `profile` or `platform` | 2026-09-29 | ✅ aws-auth's `env` `platform` gate |
| <a id="PP-D4"></a>PP-D4 | *Implementation decision.* **The everything profile's split is a transport check.** claude's native switch requires `ctx.via_url` empty, so a profile over the Bedrock provider with `via: "wire-bridge"` gets aws-auth's pointer and not the switch. At `yolo host`, which serves no via, the same profile falls back to claude's own client and sets the switch. Since 2026-09-30 the everything profile carries claude through the bridge's adapter route instead, on an anthropic address composed for the via ([WG-I39](../design/wire-bridge-gateway.md#WG-I39)). The via-route gate still discloses a via that carries none of an agent's requests, naming the agent's own switch for the provider's platform (`unroutedViaNotice`), and never refuses it: a Bedrock provider whose anthropic address is its own is one | 2026-09-29 | ✅ `nativeBedrock`; `unroutedViaNotice` |
| <a id="PP-D5"></a>PP-D5 | *Implementation decision.* **One selection answers every gate.** `packload.GateSelection` carries each agent's profile and the platform of the provider it resolves to (`SelectionOf`, over the launch's own table). The credential gate builds it and hands it out (`CredentialScope.Selection`); the fold, the env-override pre-flight at both notches and `yolo check` read that one. The jail-daemon payload is decided before the channel composes, so it builds the same selection itself (`daemonSelection`), and aws-auth's adapter starts for a user profile over `bedrock` and for a user Bedrock provider | 2026-09-29 | ✅ `packload.GateSelection` |
| <a id="PP-D6"></a>PP-D6 | *Implementation decision.* **The `profile` modifier stays; shipped packs stop using it.** A name gate still suits a variant that really is a name, and a user's local pack may carry one. `TestNoShippedPackKeysAFactOnAProfileName` fails if a shipped pack reintroduces one | 2026-09-29 | ✅ pinned by `TestNoShippedPackKeysAFactOnAProfileName` |
| <a id="PP-D7"></a>PP-D7 | *Implementation decision.* **`platform` is shape-checked and user-scope only.** One token, no whitespace (`packdecl.PlatformProblem`, shared by the manifest and config validators). A workspace `providers.<name>.platform` is refused like `api_key_env_name`, because the platform gate decides which agents receive aws-auth's pointer. Exposed to a derive as `ctx.selected_platform`, read off the selected provider's composed row | 2026-09-29 | ✅ `packdecl.PlatformProblem` |
| <a id="PP-D8"></a>PP-D8 | *Implementation decision.* **The switch is the agent pack's declaration.** Core names no agent's file or variable, so a program declares `platform_switches` (`{platform, surface, pointer}`); `packs/claude` declares `aws-bedrock` at `/env/CLAUDE_CODE_USE_BEDROCK` in `claude/settings`. `packload.PlatformSwitchConflicts` reads it from the user's own copy of that `readsHost` surface, on when `true`, `1`, `yes` or `on`. The line prints before the provider pre-flight on every jail arm (fresh container launch, attach, macos-user) and at `yolo host --`; it offers a declared profile over a provider of the platform with no via. It says what yolo delivers, not that the launch fails: at `yolo host` the user's own credentials may still serve claude | 2026-09-29 | ✅ `packdecl.PlatformSwitch` |
| <a id="PP-D9"></a>PP-D9 | *Implementation decision, revised by the review the same day.* **The credential claims follow the platform.** A composed provider that declares a `platform` and no `api_key_env_name` of its own co-claims every name a same-platform provider in the composed table lists (`packload.credentialClaims`); one that lists its own keeps exactly those, and only a provider's own list is inherited. So a user's `"platform": "aws-bedrock"` provider keeps the AWS names the shipped `bedrock` claims ([CN-D2](#CN-D2)) to its agents, like the region variables, which are a platform fact too ([BR-D1](#BR-D1)) | 2026-09-29 | ✅ `packload.credentialClaims` |
| <a id="PP-D10"></a>PP-D10 | **Maintainer ruling** (in chat): *"yes, let's go with your profile proposal. fire that off now."* The persistent selection became the `profile` key, mirroring `-p`/`--profile` form for form (`"bedrock"`, `{"pi": "codex", "claude": "bedrock"}`, `{"*": "bedrock", "pi": "codex"}`, and list values once [AP-D13](#AP-D13) landed). `use_profiles` is refused by name with the replacement in the message; the key stays user-scope only. Renamed `active_provider` in TOML by [OQ-RC14](config/rulings.md#OQ-RC14) | 2026-09-29 | ✅ [PP-D11](#PP-D11); list value ✅ 2026-09-30 ([AP-D13](#AP-D13)) |
| <a id="PP-D11"></a>PP-D11 | *Implementation decision.* **One shape and one fold for both spellings, and a pair keeps its CLI beside a bare `-p`.** The key and every `-p` value lower to `config.ProfileSelection` (default and per-CLI ordered lists), and `config.FoldProfiles` / `config.ProfileTableFor` turns selections into the CLI-keyed table at every reader (jail launch, `yolo host --`, `yolo host env`, `yolo host apply`, host footer, overlay gate, `yolo check`, selection closure). Every `-p` form beats every key form for each CLI it reaches; within one source a named CLI keeps its entry and the default reaches every other provider-consuming CLI the selected packs install (`config.ReceiversOf`, excluding `[[program]]` binaries whose pack declares no provider/model consumer surface), never the command after `--`. A bare list goes whole to set-capable agents and its first entry to every other, disclosing what was narrowed | 2026-09-29 | ✅ `config.ProfileSelection`, `config.FoldProfiles`, `config.ProfileTableFor` |
| <a id="PP-D12"></a>PP-D12 | *Implementation decision.* **The "reaches nothing" warning names the source of the selection and the spelling that undoes it there.** Reports which of [PP-D11](#PP-D11)'s two sources reached the agent (`-p` beating the config key): for the key, its file, line and column and the respelled key selecting none for that agent (or `-p <agent>=` for one launch); for `-p`, `-p <agent>=` alone. Amended 2026-10-29 with [ES-D27](#ES-D27): `yolo host -p <agent>= -- <agent>` selects none for its one command (`config.HostProfileDeselection`). In a jail, whose user config is a read-only copy, the key's spelling goes in the host's user config | 2026-10-05 | ✅ `config.ProfileDeselection`, `config.HostProfileDeselection` |
| <a id="PP-D13"></a>PP-D13 | **Maintainer ruling** (in chat): *"Inside of JAIL, if we're not already managing the host config, I would say a profile choice does override the host settings file being imported."* At a jail, a [provider key](#provider-keys-the-selection-decides-them) that the user's own host copy sets (folded in as the host layer while host management is off) is taken out of the bytes the jail composes. The selection alone decides the key there, and the boot names each key it left out with the host file. Narrows [PP-D1](#PP-D1) at the jail only: yolo still never edits the user's real file, and nothing changes under host management or at `yolo host` | 2026-10-11 | ✅ `agentcfg.DropHostProviderKeys`, `PlatformSwitchConflict.InJail`; pinned by `TestAProfileChoiceOverridesTheImportedHostSettingsInAJail` |
| <a id="PP-D14"></a>PP-D14 | **Maintainer ruling** (in chat): *"Yes, a Claude started from a Claude shell needs to follow the same auth path everywhere."* Every launcher of an agent, at every notch (container jail, macos-user, `yolo host`), makes the agent's provider variables (the provider keys directly under the object named by top-level `provider_env`) exactly what its selection says: values set by the selection are exported as is, unset ones are removed unless read by the selected provider itself, and Bedrock-only model ids are removed only while off Bedrock. Narrows [OQ-CN8](#oq-cn8) to non-provider variables. In a jail, written to `~/.config/yolo-agent-env/provider-keys/<agent>.sh` and sourced after the agent's env file | 2026-10-11 | ✅ `packdecl.Manifest.ProviderEnv`, `packload.CredentialScope.ProviderEnv`, `run.providerEnvFileContent`, `entrypoint.agentEnvShellFn`, `hostComposition.environ` |
| <a id="PP-D15"></a>PP-D15 | **Maintainer ruling** (in chat, lightly cleaned up from dictation): *"we should in fact overwrite that. That's just the way precedence works… the profile should [win]… you can set your profile if you want and restarting the jail shouldn't change that… it would then be put back after the jail restart but it would persist while the jail is running and that seems more dangerous."* A provider key behaves like a managed key: the boot re-asserts the selection at every render (dropping any captured value), and a capture (`yolo config capture` and teardown capture) never records an in-jail edit at an unconditional provider key, logging it in the capture log and naming it in one line pointing at the profile | 2026-10-11 | ✅ `cli.captureProviderKeys` in `captureSurfaceAt`; pinned by `TestTheCaptureVerbNeverRecordsAProviderKey` and `TestTheTeardownCaptureNeverRecordsAProviderKey` |

### The built-in provider reachability and model-name rulings

These rows carry the [`OQ-PR1`](#oq-pr1)–[`OQ-PR5`](#oq-pr5),
[`OQ-MN1`](#oq-mn1)–[`OQ-MN4`](#oq-mn4), and designer decision
[`PR-D1`](#PR-D1)/[`OQ-PR6`](#oq-pr6) and [`PR-D2`](#PR-D2)/[`OQ-PR7`](#oq-pr7) ids of
`provider-reachability-and-model-names.md` (ruled
2026-10-12, completed and built 2026-12-02, graduated here 2026-12-03 and since deleted; its
history is in `git log`). Body:
[a provider the agent has built in](#a-provider-the-agent-has-built-in).

| Ruling / Decision | Why it holds |
| :--- | :--- |
| <a id="oq-pr1"></a>[OQ-PR1](#oq-pr1) — **the provider-table gate reads the `built_in_providers` declaration** | A built-in name resolves even when the composed `providers` table lacks it, matching what each agent's derive already assumes so [OQ-3](#bi-oq-3)'s "selects the agent's own provider" holds for a name no pack ships. Nothing is auto-detected: the pack declares, core reads. Amends [BI-D3](#BI-D3)'s reader list to one stated core reader set and [R3](#bi-r3) (staleness also decides selectability). Plain reachability without a second per-plan gate is settled by [PR-D1](#PR-D1). |
| <a id="oq-pr2"></a>[OQ-PR2](#oq-pr2) — **the concept is the "built-in provider"**, pack-declared credential sharing only, adopted incrementally | Keeps [the built-in provider rulings](#the-built-in-provider-rulings)'s term. One agent may have multiple built-in providers; a credential is either an API key or agent-obtained. Sharing an agent-obtained credential across jails is an accepted gap that must not block, and is pack-declared only (a machine-scope `state` dir plus the `shared_credentials` hook; no config key and no read-write `mounts` outside `/ctx/`). User-supplied keys take `env_sources` (resolved on the host, conventionally `~/.config/yolo-jail/env` `0600`) gated by [the credential gate](#the-credential-gate). Providers are adopted incrementally. |
| <a id="oq-pr3"></a>[OQ-PR3](#oq-pr3) — **the `null` / `"off"` plan is removed** | Every `built_in_providers.plans` entry must resolve to a concrete provider. Amends [BI-D1](#BI-D1) and [BI-D7](#BI-D7); `null` and TOML `"off"` plans are refused in `packdecl` naming `built_in_providers.unserved` ([PR-D2](#PR-D2)). |
| <a id="oq-pr4"></a>[OQ-PR4](#oq-pr4) — **the launch line owns an endpoint-less built-in, and the refusal does not** | The launch proceeds; `profileReach` says the route is the agent's own client and nothing this launch configures delivers a credential (naming the login or variable the agent reads), moving a missing credential to the first request. A launch-time credential refusal is ruled out because it would require a per-agent name→credential map that [BI-D1](#BI-D1) keeps out of core. |
| <a id="oq-pr5"></a>[OQ-PR5](#oq-pr5) — **the built-in rule is stated once, normatively, in `providers.md`** | Each mechanism (`pack-system.md#built_in_providers`, derives, gates) links to [a provider the agent has built in](#a-provider-the-agent-has-built-in) instead of duplicating the rule. |
| <a id="oq-mn1"></a>[OQ-MN1](#oq-mn1) — **`name` is the display-name surface** | No new field; a display name stays a fact on a model entry (`ModelEntry.Name`, `model_options.<alias>.name`). |
| <a id="oq-mn2"></a>[OQ-MN2](#oq-mn2) — **a display `name` attaches per entry, including on built-in providers** | Two entries for one model id with different context windows are named separately. Paired with [BI-D15](#BI-D15) ([OQ-4](#bi-oq-4)), a display `name` rides each agent's list/override channel without requiring `models_only` or routing/compat facts (pi registers with `keep_catalog: true`; opencode writes `provider.<own.id>.models.<id>.name` alone). Amends [MM-D7](../design/model-lists-and-pickers.md#MM-D7). |
| <a id="oq-mn3"></a>[OQ-MN3](#oq-mn3) — **naming follows the existing layering** | A pack's `models` applies in pack order, then `only`, then the user's `providers.<name>.models` last; a later name wins, with no naming-specific precedence ([MM-D11](../design/model-lists-and-pickers.md#MM-D11)). |
| <a id="oq-mn4"></a>[OQ-MN4](#oq-mn4) — **a display `name` is display-only, never a resolution key** | Only an alias or wire id selects ([ML-D6](../design/model-lists-and-pickers.md#ML-D6)). |
| <a id="PR-D1"></a><a id="oq-pr6"></a>[PR-D1](#PR-D1) ([OQ-PR6](#oq-pr6)) — **plain reachability is enough; no second per-plan gate** | *Designer decision (2026-12-02, reversible by the owner).* `refuseUnspeakableProvider` reads `BuiltInProviderFor(packs, agent, selected)`: after refusing any `built_in_providers.unserved` name ([PR-D2](#PR-D2)), any name in `names` or `plans` passes even when absent from the composed `providers` table. `profileReach` checks `BuiltInProviderFor` before returning on `entry == nil`, emitting the routing + credential-gap line ([OQ-PR4](#oq-pr4)). Once [OQ-PR3](#oq-pr3) removes `null` plans, every `plans` entry resolves to a concrete `own.ID != ""`, so a second per-plan gate is redundant. |
| <a id="PR-D2"></a><a id="oq-pr7"></a>[PR-D2](#PR-D2) ([OQ-PR7](#oq-pr7)) — **refuse `built_in_providers.unserved` at startup** | *Designer decision (2026-12-02, reversible by the owner).* Replaces the removed `null` / `"off"` plan ([OQ-PR3](#oq-pr3)) and [BI-D7](#BI-D7)'s warning-and-launch: `built_in_providers.unserved` (`[]string`, validated non-empty, deduplicated, disjoint from `plans` keys and `yolo_lists`; zero shipped packs populate it) names yolo providers whose name the agent uses for a different plan and has no built-in for yolo's. Selecting one is a fatal launch refusal (`UnservedBuiltInProviderError`) naming the agent, provider, why, and `-p <agent>=<name>` / `-p <agent>=`, rather than silently routing to another plan's metered endpoint. |

### The built-in provider rulings

These rows carry the rulings, principles, and risks of the retired built-in-provider shadowing
design (`pi-codex-provider-shadowing.md`, graduated 2026-12-03, audited at `7ca419f9b` by unit
tests; no live agent session was run). Body:
[a provider the agent has built in](#a-provider-the-agent-has-built-in).

**Origin.** Adding an `openai-responses` endpoint to `packs/codex-auth`'s `openai-codex` provider
for `wire-bridge` adaptation caused Pi's catalog derive to emit a `models.json` row for
`openai-codex`, shadowing Pi's built-in `openai-codex-responses` OAuth client so it fell back to
the workspace's ambient `OPENAI_API_KEY` and suffered HTTP 401 errors against ChatGPT's backend.
The existing unit test (`TestPiCodexProfileSelectsBuiltInProviderAndExplicitModel`) passed
vacuously because it composed `packs/pi` without its `needs` closure. As with
[the profile-variant rows](#the-profile-variant-rulings), bare `OQ-N`, `P1`–`P3`, and `R1`–`R3`
ids are ambiguous across this repository, so their anchors carry a `bi-` prefix.

| Ruling / Invariant | Why it holds |
| :--- | :--- |
| <a id="bi-p1"></a>[P1](#bi-p1) — an agent never derives custom catalog entries for providers it natively implements | Shadowing a native provider replaces the agent's client, headers, and OAuth/key handling. Initially applied to `openai-codex` ([OQ-1](#bi-oq-1), [OQ-2](#bi-oq-2)), widened by [OQ-3](#bi-oq-3) to every built-in provider. |
| <a id="bi-p2"></a>[P2](#bi-p2) — adaptation endpoints must not corrupt native consumers | Declaring an endpoint on a provider contribution for third-party adapters (such as `wire-bridge` translating Anthropic calls to Codex) must not alter the configuration of agents that speak to that provider natively. |
| <a id="bi-p3"></a>[P3](#bi-p3) — test fixtures mirror production pack composition | Unit tests asserting derivation invariants must compose the full `needs` closure via `testPacksForAgent` (`internal/entrypoint/packclosure_test.go`, `packload.Selection.Close`) so missing dependencies cannot make shadow assertions pass vacuously ([R2](#bi-r2)). |
| <a id="bi-oq-1"></a>[OQ-1](#bi-oq-1) — exclude `openai-codex` from pi's catalog by name | Matched `packs/codex/derive.lua` (*"to match Codex CLI, deferring schema changes until another subscription provider exists"*); a provider flag waited for a second subscription provider. Widened 2026-10-05 by [OQ-3](#bi-oq-3) into each agent pack's `built_in_providers` list. |
| <a id="bi-oq-2"></a>[OQ-2](#bi-oq-2) — keep the `openai-responses` endpoint on `openai-codex` and forbid catalog rows for natively implemented providers | *"Keep the endpoint on openai-codex in packs/codex-auth, but establish the rule that an agent never derives catalog entries from providers it natively implements."* Built for `openai-codex` in pi (`92c20cc6`), omp (`4ed48212`), and opencode (`TestOpencodeOnCodexRendersItsOwnOpenAIProvider`). |
| <a id="bi-oq-3"></a>[OQ-3](#bi-oq-3) — **yolo writes no model entry over any provider an agent has built in** | Maintainer ruling (2026-10-05, broad reading: *"why wouldn't it cover all? we don't want to maintain model catalogs."*, then *"168 A"*): each agent pack declares its built-in provider names (`built_in_providers`); yolo keeps names, never models, and the agent uses its own client and model list. A profile whose plan needs another address selects the agent's own provider for that plan when it has one, and refuses when it has none. Routing those providers through `wire-bridge` stops for them, and [WG-I36](../design/wire-bridge-gateway.md#WG-I36)'s Converse row sits under yolo's own `bedrock` key rather than pi's built-in `amazon-bedrock` ([WG-I49](../design/wire-bridge-gateway.md#WG-I49)). |
| <a id="bi-oq-4"></a>[OQ-4](#bi-oq-4) — see [BI-D15](#BI-D15) | *Designer decision (2026-12-02, reversible by the owner):* [OQ-3](#bi-oq-3)'s ban covers catalog/endpoint rows under built-in keys and does not forbid pack-declared model lists delivered through each agent's list/override channel. |
| <a id="bi-r1"></a>[R1](#bi-r1) — custom proxies for a built-in provider | Skipping a built-in provider means a user's `providers.openai-codex.endpoints` override is ignored by native consumers. Custom proxies must use a distinct provider name not built into the agent. |
| <a id="bi-r2"></a>[R2](#bi-r2) — test pack omission | Mitigated by `testPacksForAgent` (`internal/entrypoint/packclosure_test.go`), pinned by `TestTestPacksForAgentResolvesTheNeedsClosure`. |
| <a id="bi-r3"></a>[R3](#bi-r3) — a stale `built_in_providers.names` list | When an agent release adds a built-in provider not yet in its pack's `built_in_providers.names`, yolo both risks shadowing it and (since [OQ-PR1](#oq-pr1)) treats it as unselectable without a composed provider row. Each pack records where its list was read; no automated updater tracks upstream releases yet. |

### The built-in provider build ledger

Implementation and designer decisions taken under [OQ-3](#bi-oq-3) and its follow-ups, `BI-D1` to
`BI-D15`, kept with their ids because code comments and sibling docs cite them. Each is built.

| ID | Decision |
| :--- | :--- |
| <a id="BI-D1"></a>BI-D1 | *Implementation decision (2026-10-05).* **The declaration is a program's `built_in_providers` field** (`internal/packdecl/builtinproviders.go`), holding `names` and `plans` (mapping a yolo provider name to the agent's own provider for that plan, with `api_key_env_name` when it reads another variable). Refused on any non-program kind and on a fork, whose base keeps it. ⚠ **Amended 2026-10-12 ([OQ-PR3](#oq-pr3), [PR-D2](#PR-D2)):** the `null` / `"off"` plan is removed and refused in `packdecl`, replaced by `built_in_providers.unserved`. |
| <a id="BI-D2"></a>BI-D2 | *Implementation decision (2026-10-05).* **Each list holds every provider id the agent's own code registers**, not only the ones a shipped provider shares, so user providers of those names are caught too. Shipped in `packs/pi/pack.toml` (43), `packs/omp/pack.toml` (49), `packs/opencode/pack.toml` (225), and `packs/codex/pack.toml` (5, [BI-D9](#BI-D9)); each manifest comments its source version. |
| <a id="BI-D3"></a>BI-D3 | *Implementation decision (2026-10-05; amended by [OQ-PR1](#oq-pr1)).* **Core reads the declaration by bin ownership and hands each derive `ctx.built_in_providers`**, with one stated core reader set ([above](#a-provider-the-agent-has-built-in)). Derives keep the `openai-codex` name check as a legacy fallback for a `ctx` without the table. |
| <a id="BI-D4"></a>BI-D4 | *Implementation decision (2026-10-05).* **From yolo's list, only the profile's `model` option reaches a built-in provider, as the agent's own id**, never resolved through yolo's alias table. pi gets `defaultProvider`/`defaultModel`, `enabledModels` of `<id>/**` (minimatch globstar so `vendor/model` ids match), and a pi-subagents scope of `<id>/*`; opencode gets `model`/`small_model` only from profile options and `enabled_providers` naming its own id; oh-omp nothing. |
| <a id="BI-D5"></a>BI-D5 | *Implementation decision (2026-10-05).* **opencode's yolo `zai` maps to `zai-coding-plan`, and the launch relays `ZAI_API_KEY` to it as `ZHIPU_API_KEY`** through `AgentEnv` and the credential gate for every active-set entry, counting as a relay for the launch-shell preflight. pi's and oh-omp's own `zai` already hit the coding plan reading `ZAI_API_KEY`. |
| <a id="BI-D6"></a>BI-D6 | *Implementation decision (2026-10-05; refined by [BI-D11](#BI-D11)).* **No `YOLO_MODEL_<ROLE>` variable is composed for an agent on a built-in provider** (removing roles another provider in the table names), except providers listed in `built_in_providers.yolo_lists`. |
| <a id="BI-D7"></a>BI-D7 | *Implementation decision (2026-10-05; refined by [BI-D11](#BI-D11), amended by [OQ-PR3](#oq-pr3) / [PR-D2](#PR-D2)).* **The profile line names the agent's own client** (`through its own "<id>" client, with its own model list`), and the via route gate's no-effect notice names the rule and the workaround (declare the provider under a name the agent does not have built in). The original `null`-plan launch warning was replaced by `UnservedBuiltInProviderError` for `built_in_providers.unserved`. |
| <a id="BI-D8"></a>BI-D8 | *Implementation decision (2026-10-05; settled by [BI-D15](#BI-D15)).* **A list a `models` contribution narrows with `only` on a built-in provider still narrows through each agent's list channel and never a catalog row:** pi's extension registration (naming no api; pi refuses outside a multi-api list such as OpenRouter's through `ModelRuntime.prototype.composeProvider`, [ML-D18](../design/model-lists-and-pickers.md#ML-D18), and shows the menu alone with one warning per load only where neither that method nor a single-api stream is available, [MM-D21](../design/model-lists-and-pickers.md#MM-D21)), oh-omp's scope under its own id, and opencode's `whitelist` alone for providers that name an address. |
| <a id="BI-D9"></a>BI-D9 | *Implementation decision (2026-10-05; built 2026-10-09).* **Codex declares its five native `built_in_model_providers` keys** (verified in `rust-v0.158.0` and `rust-v0.159.2`: `openai`, `amazon-bedrock`, `amazon-bedrock-runtime`, `ollama`, `lmstudio`; `responses` is a wire enum, not a provider key). `openai-codex` maps to `openai` and stays in `yolo_lists`. Its derive suppresses generic direct/via rows and selects a declared native id with a literal non-default profile model without endpoint or yolo alias/default fallback; native Bedrock region-only and logical `bedrock` via are unchanged. |
| <a id="BI-D10"></a>BI-D10 | *Implementation decision (2026-10-05).* **Tests exercising catalogued providers moved off `zai`, `cerebras`, and `openrouter`** to non-built-in providers (`zhipu`, `glm`, `kilo`, `llamacpp`), keeping catalog mechanics pinned separately from built-in behavior. |
| <a id="BI-D11"></a>BI-D11 | *Implementation decision (2026-10-06, refining [BI-D6](#BI-D6) and [BI-D7](#BI-D7)).* **`built_in_providers.yolo_lists` names built-in providers whose model list the agent's pack renders from yolo's declaration** (`openai-codex` in pi, opencode, and codex), so those providers keep `YOLO_MODEL_<ROLE>` tiers and their endpoint line. |
| <a id="BI-D12"></a>BI-D12 | *Implementation decision (2026-10-06, extending [BI-D5](#BI-D5)).* **A user-repointed key (`providers.<name>.api_key_env_name`) is relayed under the variable the agent's own provider reads** (the plan's `api_key_env_name`, else the shipped provider's variable). A literal `api_key` or `options.api_key` is not relayed and warns on the profile line naming `api_key_env_name`. |
| <a id="BI-D13"></a>BI-D13 | *Implementation decision (2026-10-29; superseded in part by [BI-D14](#BI-D14)).* Shipped the `github-copilot` provider and profile under `packs/pi` (moved to `packs/copilot-auth` by [BI-D14](#BI-D14), profile renamed to `copilot` by [OQ-PE3](#OQ-PE3)). The same 2026-10-29 maintainer ruling amended [ES-D27](#ES-D27) and [PP-D12](#PP-D12) so `yolo host -p <cli>= -- <cli>` selects no profile. |
| <a id="BI-D14"></a>BI-D14 | *Implementation decision (2026-10-29, building the maintainer's ruling: "I want the github-copilot stuff to be a pack that copilot brings in by default, but that you could include without copilot to use it directly in places like pi"; superseding [BI-D13](#BI-D13)'s declaring pack).* **`packs/copilot-auth` declares the `github-copilot` provider and `copilot` profile** (profile renamed from `github-copilot` under [OQ-PE3](#OQ-PE3)); `packs/copilot` brings it via unconditional `needs` (which also binds the `github-copilot` platform via `bindsPlatform`), and `UndeclaredProfileMessage` names the declaring shipped pack (`ShippedProfileDeclarers`) when a user selects `-p pi=copilot` without it. |
| <a id="BI-D15"></a>BI-D15 ([OQ-4](#bi-oq-4)) | *Designer decision (2026-12-02, reversible by the owner).* **(B) — [OQ-3](#bi-oq-3)'s ban applies only to a yolo provider's catalog/endpoint row under a built-in key; it does not forbid a pack-declared model list on a built-in provider.** (1) `packs/codex-auth/pack.toml`'s one `openai-codex` list ([ML-D1](../design/model-lists-and-pickers.md#ML-D1)) stays active for agents opting into `built_in_providers.yolo_lists` (`pi`, `opencode`, `codex`; [BI-D9](#BI-D9), [BI-D11](#BI-D11)). (2) A pack's or user's `models` contribution (`add` or `only`) or Bedrock list on a built-in provider continues to reach each agent through its list/override channel (`yolo-model-lists.js`, `modelOverrides`, oh-omp scope, opencode `whitelist`) and never a shadowing catalog row ([BI-D8](#BI-D8)), consistent with [MM-D32](../design/model-lists-and-pickers.md#MM-D32), [OQ-MM1](../design/model-lists-and-pickers.md#OQ-MM1), [OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3), and [OQ-ML4](../design/model-lists-and-pickers.md#OQ-ML4). (3) yolo maintains no shipped model catalog for any third-party built-in provider. **Rejected:** (A) banning every list (contradicts [MM-D32](../design/model-lists-and-pickers.md#MM-D32), [OQ-MM1](../design/model-lists-and-pickers.md#OQ-MM1), [OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3), [OQ-ML4](../design/model-lists-and-pickers.md#OQ-ML4)); (C) override-only lists dropping `openai-codex` (strips pi's `[1m]` variants and breaks `ML-D1`/`BI-D9`/`BI-D11`). Reversible by removing `openai-codex` from `built_in_providers.yolo_lists` and the `pi/codex-models`/`opencodeCodexRow` list paths. |

### The gateway-provider rulings

These rows carry the `OQ-GP` / `GP-D` ids of the retired gateway-provider-packs design
(`gateway-provider-packs.md`, graduated here 2026-12-03). Code comments and sibling docs cite
them. Body: [Gateway provider packs: OpenRouter and Kilo](#gateway-provider-packs-openrouter-and-kilo).

| Ruling | Why it holds |
| :--- | :--- |
| <a id="oq-gp1"></a>[OQ-GP1](#oq-gp1) — ship two packs (`openrouter`, `kilo`) rather than one generic gateway pack | Endpoint capability differs by provider (OpenRouter serves both Anthropic Messages and OpenAI Responses; Kilo serves OpenAI Chat Completions and needs `wire-bridge` for Claude and Copilot). Ruled 2026-09-15; shipped. |
| <a id="oq-gp2"></a>[OQ-GP2](#oq-gp2) — gateway packs ship no models; users curate the finite selectable map and profiles choose defaults | Gateway catalogs change continually; shipping them would make yolo's defaults stale and expose an unchosen set in pickers. Ruled 2026-09-15; **amended 2026-09-25 by [OQ-BR3](../design/model-lists-and-pickers.md#16-decision-ledger)**: where an agent cannot fall back to its own default by yolo having no opinion, yolo picks model ids in a built-in pack (not core); where an agent can default, yolo still ships nothing, and `openrouter` and `kilo` remain model-free. Whether a pack may reshape a list is [OQ-BR12](../design/model-lists-and-pickers.md#16-decision-ledger) (the `models` kind). |
| <a id="oq-gp3"></a>[OQ-GP3](#oq-gp3) — Kilo is Chat Completions only until a documented, verified Responses route exists; Claude and Copilot reuse `wire-bridge` | Avoids emitting an undocumented Responses route to Codex or adding a second proxy. Ruled 2026-09-15; shipped. |
| <a id="GP-D4"></a><a id="oq-gp4"></a>[GP-D4](#GP-D4) ([OQ-GP4](#oq-gp4)) — *Designer decision (2026-12-02, reversible by the owner).* Split the Kilo special-casing in `packs/pi/derive.lua`, `packs/claude/derive.lua`, and `internal/wirebridge/request.go` | (1) Keep the literal-id fallback for every provider (aligned with [OQ-ML2](../design/model-lists-and-pickers.md#16-decision-ledger)) and Pi's synthesized `models.json` row on Kilo when `models` is empty; (2) remove Pi's hard-coded `1048576`-token context window for Kilo `deepseek/` ids (matching Claude's `03db787fd` fix; users declare `context_window` per model or on the provider/profile); (3) keep the bare `deepseek-` → `deepseek/<id>` rewrite across `packs/pi/derive.lua`, `packs/claude/derive.lua`, `internal/wirebridge/request.go`, and `internal/wirebridged/allowlist.go` with provenance comments naming Kilo's catalog (`https://api.kilo.ai/api/gateway/models`, verified 2026-09-20). Rejected: keeping Pi's hard-coded 1M window (contradicts per-model facts and `03db787fd`), or removing all three behaviors (breaks literal-id selection and existing Kilo configs/allowlist matching). Shipped. |

### The Bedrock-plumbing rulings

These rows carry the rulings and directions from `bedrock-plumbing.md` (graduated 2026-12-03 and
deleted; its implementation-decision ledger, `BR-D1` to `BR-D27`, is
[below](#the-bedrock-plumbing-build-ledger)). Body:
[the shipped Bedrock provider](#the-shipped-bedrock-provider),
[the region preflight](#the-region-preflight), and
[the region file](#the-region-file).

| Ruling | Why it holds |
| :--- | :--- |
| <a id="DIR-BR1"></a>[DIR-BR1](#DIR-BR1) — **every agent reaches every Bedrock model its transport can carry, and every picker shows a current list an org can shape with one pack** (2026-09-24) | Owner direction: *"Claude should be able to use all of those models with basically no change."* |
| <a id="DIR-BR2"></a>[DIR-BR2](#DIR-BR2) — **the whole matrix**: every agent, every model its transport carries, every supported credential including SSO, and every model one pick in the agent's menu (2026-09-24) | Owner direction: *"We need to support single sign on through all of the methods so I can use any model… So we got to support everything everywhere, the whole matrix."* `agy` is the one hole (closed transport enum). |
| <a id="DIR-BR3"></a>[DIR-BR3](#DIR-BR3) — **yolo ships `bedrock-runtime` only; `bedrock-mantle` is a documented manual recipe** (2026-09-25) | Owner direction: *"let's skip mantle."* Runtime serves every model family mantle does plus Converse, offers ≈10% cheaper Global cross-Region inference, is AWS's recommended endpoint, and avoids mantle's undocumented SigV4 service name and separate IAM actions. Revisited when a needed model or feature is mantle-only. |
| <a id="OQ-BR1"></a><a id="oq-br1"></a>[OQ-BR1](#oq-br1) — **`-p bedrock` picks native where available and the wire bridge where not; `bedrock-bridge` or a profile's `via` forces the bridge** (2026-09-29) | Owner ruling: *"we get to select it and point it at an agent just like everywhere else … by default we should pick the right thing, the native by default, but we should allow configurations to force the bridge."* No profile is named for an agent or a model maker. |
| <a id="OQ-BR5"></a><a id="oq-br5"></a>[OQ-BR5](#oq-br5) — **pi gets both its native Converse client and a wire-bridge route** (2026-09-25) | Owner ruling: *"native converse is just basically the pi agent's native which we're supplying for all the others and then also there will be the bridge version because I'm sure there will be some different features we can offer and we're just going to want to support both as fully as possible."* No canonical Converse `wire_api` is coined; the bridge route speaks Converse directly since 2026-10-08 ([`wire-bridge-gateway.md` WG-I49](../design/wire-bridge-gateway.md#WG-I49)). |
| <a id="OQ-BR6"></a><a id="oq-br6"></a>[OQ-BR6](#oq-br6) — **refuse a launch when a regional provider declares no region and no region variable reaches the agent** (2026-09-25) | Owner ruling: without it, codex fails at first request and claude, opencode and pi silently default to `us-east-1`. Amended on 2026-09-29 by [BR-DIR1](#BR-DIR1) to read the credential profile's region from `~/.aws/config` first at every notch. |
| <a id="OQ-BR7"></a><a id="oq-br7"></a>[OQ-BR7](#oq-br7) — **moot under [DIR-BR3](#DIR-BR3): no `endpoint_family` field** (2026-09-25) | One shipped endpoint family means consumers compose `bedrock-runtime`'s host from `region`, and a manual mantle recipe supplies its own URL. |
| <a id="OQ-BR9"></a><a id="oq-br9"></a>[OQ-BR9](#oq-br9) — **one `bedrock` provider holds every model family, each entry declaring its maker (`vendor`), never parsed from the ID** (2026-09-29) | Owner ruling: *"I guess we can split these into different packs if that's convenient, but I do still want one pack that pulls them all in."* Built as `packs/bedrock` (originally needed by binding agent packs, decoupled 2026-10-12 in `e32bfe427` so users select `bedrock` explicitly). |
| <a id="OQ-BR11"></a><a id="oq-br11"></a>[OQ-BR11](#oq-br11) — **claude gets both a native Bedrock profile and an everything profile through the bridge** (2026-09-24) | Owner ruling: *"if you only do native or the rest, then you'll never be able to switch between Claude and, say, OpenAI in one Claude session, which I think we'll want. So I guess just both options."* The bridge passes Anthropic IDs untranslated and translates other makers. |
| <a id="BR-DIR1"></a>[BR-DIR1](#BR-DIR1) — **read the credential profile's region from the host's `~/.aws/config` and deliver it at every notch** (2026-09-29) | Owner direction: *"I don't see why we can't wire this also in the jail. Like, we can provide this into the jail. Why wouldn't we? Should be the same on the host in the jail, and it should follow that."* Revises [BR-D5](#BR-D5)'s "yolo does not read it"; built as [BR-D20](#BR-D20)–[BR-D26](#BR-D26). |

### The Bedrock-plumbing build ledger

The implementation and designer decisions from `bedrock-plumbing.md`, `BR-D1` to `BR-D27`, kept
with their IDs because code comments and sibling docs cite them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BR-D1"></a>BR-D1 | *Implementation decision.* **The region requirement keys on the provider's `platform`; a pack declares the platform's region variables with `region_env_name`.** Every selected provider whose composed entry declares a platform some selected pack declares variables for requires a region from those variables. `packs/bedrock` declares `AWS_REGION` and `AWS_DEFAULT_REGION` for `aws-bedrock`, so a user's own `"platform": "aws-bedrock"` provider inherits the requirement without restating them. Core names no provider, platform, or AWS variable | 2026-09-29 | [the region preflight](#the-region-preflight) | ✅ `packload.regionRequirements`; `TestTheRegionRequirementKeysOnThePlatform` |
| <a id="BR-D2"></a>BR-D2 | *Implementation decision.* **"The composed jail environment" is what reaches the agent.** In a jail that is `env_sources`, a selected pack's `env`, the profile's provider environment, and (on a container) the argv's `-e` pairs — never the launching shell, which no backend forwards. A region or non-default `AWS_PROFILE` left only in that shell is `RegionFileSource.Stranded`: the file is not read and the refusal names it. At `yolo host` the exec'd environment includes that shell, so it counts there | 2026-09-29 | [the region preflight](#the-region-preflight), [the region file](#the-region-file) | ✅ `RegionAsk` lookup; `TestARegionOnlyInTheLaunchShellIsNamedAndNotCounted`, `TestTheRegionFillLeavesTheLaunchShellsChoiceToTheRefusal`, `TestAJailLaunchDoesNotReplaceARegionOrProfileLeftInTheLaunchShell` |
| <a id="BR-D3"></a>BR-D3 | *Implementation decision.* **The region refusal is the provider pre-flight's second half and honors `YOLO_ALLOW_MISSING_PROVIDERS=1`** as a loud continuation, running wherever the credential half runs | 2026-09-29 | [the region preflight](#the-region-preflight) | ✅ `ProviderRegionRefusal`; `TestTheRegionRefusalHonorsTheProviderHatch` |
| <a id="BR-D4"></a>BR-D4 | *Implementation decision.* **The region is asked of each agent on the provider**, answered from what reaches that agent (`CredentialScope.DeliveredTo` plus container `-e` pairs), and the refusal names the agents that receive none | 2026-09-29 | [the region preflight](#the-region-preflight) | ✅ `packload.RegionAsk`; `TestTheRegionIsAskedOfEachAgentOnTheProvider` |
| <a id="BR-D5"></a>BR-D5 | ⚠ **Revised 2026-09-29 by [BR-DIR1](#BR-DIR1)**: yolo reads `~/.aws/config` now and delivers its region ([BR-D20](#BR-D20)), so the refusal's "not counted" wording is gone. Originally corrected the premise that an `~/.aws/config` region was "unproven" (Claude Code reads `AWS_REGION`, `AWS_DEFAULT_REGION`, then the shared-config region for `AWS_PROFILE`, before falling back to `us-east-1`) | 2026-09-29 | [the region file](#the-region-file) | Revised: `TestProviderRegionRefusalWordsTheVerdictAndTheHatch` |
| <a id="BR-D6"></a>BR-D6 | *Implementation decision.* **A model's vendor is a `model_options` fact on a pack's provider, and a `vendor` key on a user's object-form model entry.** Both layers check only the shape (`packdecl.ValidModelVendor`, one lowercase token); core interprets no value, and an entry with no vendor is offered to every agent | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `packs/bedrock/pack.toml`, `config.validateModelEntry`, `packload.flattenModelFacts`; `TestComposeProvidersLowersAUserModelsVendor`, `TestAProviderModelVendorIsShapeChecked` |
| <a id="BR-D7"></a>BR-D7 | ⚠ **Superseded 2026-10-05 by [MM-D32](../design/model-lists-and-pickers.md#MM-D32)** (and earlier by [BR-D19](#BR-D19)): yolo ships no Bedrock model list, so no start model ships for any agent except copilot ([MM-D34](../design/model-lists-and-pickers.md#MM-D34)). Originally shipped four AWS-card-verified IDs with no `default` alias | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | Superseded by MM-D32 |
| <a id="BR-D8"></a>BR-D8 | *Implementation decision.* **One Lua helper (`callableModels` / `callableModel`) decides per agent which entries it can call and which it starts on**, copied verbatim into the four binding derives (`claude`, `codex`, `opencode`, `pi`). Orders by `order`, filters by declared `vendor`, passes unlisted IDs through as written, and skips listed entries the agent cannot call | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `TestBedrockModelListHelperIsIdenticalInEveryDerive` |
| <a id="BR-D9"></a>BR-D9 | *Implementation decision.* **claude on its own Bedrock client pins a model only when the profile or a user `default` alias names an Anthropic entry**, and otherwise none (leaving Claude Code on its own Anthropic default per [OQ-ML2](../design/model-lists-and-pickers.md#16-decision-ledger)). The native client ignores any bridge-composed anthropic endpoint | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `packs/claude/derive.lua`; `TestClaudeOnBedrockStartsOnlyOnAnAnthropicModel`, `TestClaudeOnBedrockTakesNothingItsOwnClientCannotUse` |
| <a id="BR-D10"></a>BR-D10 | *Implementation decision.* **A native row is written only for the selected Bedrock provider, only on the agent's own transport, and a Bedrock provider never gets a generic catalog row** (whose single credential is a key while Bedrock uses the AWS chain) | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ codex, opencode, pi derives; `TestABedrockProviderWithAnEndpointGetsNoGenericRow` |
| <a id="BR-D11"></a>BR-D11 | *Implementation decision.* **Which makers each native client calls:** claude `anthropic` (Messages serves Claude only); codex `openai` (Responses); opencode and pi every maker (Converse) | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ the four derives |
| <a id="BR-D12"></a>BR-D12 | *Implementation decision.* **codex's binding writes `model_provider = "amazon-bedrock-runtime"`, the model, and `[model_providers.amazon-bedrock-runtime.aws] region` only for a provider-declared region** (no `aws.profile`, no fields outside codex's 7-key override guard) | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `packs/codex/derive.lua`; `TestCodexOnBedrockUsesItsOwnRuntimeClient` |
| <a id="BR-D13"></a>BR-D13 | *Implementation decision (amended 2026-10-05 by [MM-D32](../design/model-lists-and-pickers.md#MM-D32) for empty lists).* **opencode's binding writes `provider["amazon-bedrock"]` with the supplied list's models and `options.region` only from the provider**, no `npm`, no endpoint, and `enabled_providers` naming `amazon-bedrock` | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `packs/opencode/derive.lua`; `TestOpencodeOnBedrockUsesItsOwnClient` |
| <a id="BR-D14"></a>BR-D14 | *Implementation decision (amended 2026-10-05 by [MM-D32](../design/model-lists-and-pickers.md#MM-D32) for empty lists).* **pi's binding lists supplied entries under built-in `amazon-bedrock` with `models` alone (keeping Converse) and hands pi a provider-declared region as `AWS_REGION`** | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `packs/pi/derive.lua`; `TestPiOnBedrockUsesItsOwnConverseClient`, `TestPiOnBedrockReceivesTheProvidersRegion` |
| <a id="BR-D15"></a>BR-D15 | *Implementation decision (agent-pack half superseded 2026-10-12 by `e32bfe427`).* **Moved the unconditional `aws-auth` need from `packs/claude` to `packs/bedrock`.** Originally binding agent packs needed `packs/bedrock`; since `e32bfe427` no agent pack needs `bedrock` (`TestAgentPacksDoNotNeedBedrock`), and users select `bedrock` explicitly. Conditional `wire-bridge` joining for `copilot`/`oh-omp` is [BR-D27](#BR-D27) | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `TestBedrockNeedsAWSAuth`, `TestAgentPacksDoNotNeedBedrock`, `TestEveryBedrockAgentWithBedrockGetsTheBedrockProfile` |
| <a id="BR-D16"></a>BR-D16 | *Implementation decision.* **`bedrock-bridge` ships as `{provider: bedrock, via: wire-bridge}`, and under it no agent runs its own Bedrock client.** Every agent routes through the bridge (never falling back to native) | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ `TestTheShippedBedrockBridgeProfileMeetsEachAgentAsItCan` |
| <a id="BR-D17"></a>BR-D17 | ⚠ **Superseded 2026-09-29 by [BR-D19](#BR-D19)** (and then by [MM-D32](../design/model-lists-and-pickers.md#MM-D32)). Originally ordered `global.` entries ahead of `us.` entries so every agent started on a model callable from any Region | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | Superseded |
| <a id="BR-D18"></a>BR-D18 | *Implementation decision.* **An agent is asked for a region among the variables it reads, and opencode reads `AWS_REGION` alone.** A `program` contribution may declare `platform_regions: [{platform, region_env_name}]` narrowing the platform's variables for that agent; `packs/opencode` declares `AWS_REGION` for `aws-bedrock`, so delivering only `AWS_DEFAULT_REGION` refuses an opencode launch naming the unread variable | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider), [the region preflight](#the-region-preflight) | ✅ `packdecl.PlatformRegion`, `packload.agentRegionVars`, `packs/opencode/pack.toml`; `TestOpencodeOnBedrockIsNotGivenARegionItDoesNotRead`, `TestAProgramIsAskedOnlyForTheRegionVariablesItReads`, `TestTheShippedOpencodeReadsOnlyAWSRegionOnBedrock` |
| <a id="BR-D19"></a>BR-D19 | ⚠ **Superseded 2026-10-05 by [MM-D32](../design/model-lists-and-pickers.md#MM-D32)**: yolo ships no Bedrock model list. **Owner ruling** (2026-09-29): *"let's just use 6.1 everywhere. Let's not auto-detect anything…"* — started OpenAI-on-Bedrock agents on `us.openai.gpt-6.1-sol` with no Region detection, dropping GPT-6 Sol from the shipped list | 2026-09-29 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | Superseded by MM-D32 |
| <a id="BR-D20"></a>BR-D20 | *Implementation decision, on [BR-DIR1](#BR-DIR1).* **The region fill is part of the credential gate's answer (`packload.ScopeCredentials`), not a vehicle's**, appending the filled region to the agent's shape vars so every vehicle (jail agent-env files, `macos-user`, `yolo host`) delivers it through one code path (`RegionFileSource`) | 2026-09-29 | [the region file](#the-region-file) | ✅ `packload.ScopeInput.RegionFiles`, `fillRegions`; `TestAJailLaunchDeliversTheRegionOfTheHostsAWSConfig`, `TestHostLaunchTakesTheRegionOfTheHostsAWSConfig` |
| <a id="BR-D21"></a>BR-D21 | *Implementation decision.* **Which file, section, and key are pack facts (`region_file` on `packs/bedrock`), and the profile is the credential's** (`region_profile_setting` on `aws-auth`'s pointer, else `AWS_PROFILE`, else `default`, checking `[profile default]` before `[default]`). Core names no AWS file, section, or variable; `[sso-session]`'s `sso_region` is never read | 2026-09-29 | [the region file](#the-region-file) | ✅ `packdecl.RegionFile`, `packs/bedrock/pack.toml`, `packs/aws-auth/pack.toml`; `TestTheShippedPacksDeclareTheBedrockRegionFile`, `TestTheRegionFillReadsTheProfileTheCredentialComesFrom`, `TestTheRegionFillReadsProfileDefaultBeforeDefault`, `TestAJailLaunchReadsTheProfileAWSAuthMintsFor` |
| <a id="BR-D22"></a>BR-D22 | *Implementation decision.* **yolo parses `~/.aws/config` itself in Go (`packload.iniValue`) and never invokes `aws`.** Follows AWS's INI format, strips inline `#`/`;` comments after whitespace, unquotes `[profile "name"]`, compares keys case-insensitively, and reads only the selected profile's own section | 2026-09-29 | [the region file](#the-region-file) | ✅ `packload.iniValue`; `TestIniValueReadsTheSharedConfigFormat` |
| <a id="BR-D23"></a>BR-D23 | *Implementation decision.* **Precedence mirrors the SDKs (provider `region` → delivered region variable → region file), and the filled value goes in the first variable the agent reads (`AWS_REGION`) as a default**, never overriding an unread platform variable ([BR-D18](#BR-D18)), an inline export, or a container's frozen environment on attach (`run.filledRegion`), and validated as one DNS label (`packdecl.RegionProblem`) | 2026-09-29 | [the region file](#the-region-file) | ✅ `packload.fillRegion`; `TestTheRegionFillFillsOnlyAnAgentWithNoRegion`, `TestTheRegionFillDeliversInTheVariableTheAgentReads`, `TestTheRegionFillLeavesAnUnreadRegionToTheRefusal`, `TestAnAttachKeepsTheContainersRegionOverTheFilledOne` |
| <a id="BR-D24"></a>BR-D24 | *Implementation decision.* **The region file is located on the launching machine from the launching environment** (`AWS_CONFIG_FILE` with `~` expanded, else `$HOME/.aws/config`). Empty `HOME` reads nothing; in a jail that shell locates the file and chooses nothing else ([BR-D2](#BR-D2)) | 2026-09-29 | [the region file](#the-region-file) | ✅ `RegionFileSource.Getenv`; `TestTheRegionFillReadsTheFileTheLaunchNames` |
| <a id="BR-D25"></a>BR-D25 | *Implementation decision.* **Every notch prints one `Region:` disclosure line when the file supplies a region** (non-suppressible per [OQ-RO3](report-tiers.md#why-its-this-way)), **the declaration is a `reads-host` claim in `yolo pack footprint`**, and when the file gives none the refusal names the file, profile, and reason | 2026-09-29 | [the region file](#the-region-file) | ✅ `CredentialScope.RegionLines`, `packload.regionFileClaimDetail`; `TestARegionFileIsAHostReadInTheFootprint`, `TestTheRegionFillDisclosesTheRegionTheFileAndTheProfile`, `TestTheRegionPreflightCountsAFilledRegionAndNamesTheFileItRead` |
| <a id="BR-D26"></a>BR-D26 | *Implementation decision.* **`yolo host` delivers the file's region too**, so the refusal, disclosure, and value match at every notch. Inherited shell values count at the host except names removed by an `env_sources` `null` (an `env_sources` `null` removing a region variable no longer removes a filled region since [NC-D72](../plans/notch-convergence.md#NC-D72)) | 2026-09-29 | [the region file](#the-region-file) | ✅ `cli.composeHostVarsWith`, `cli.inheritedExcept`; `TestHostLaunchTakesTheRegionOfTheHostsAWSConfig`, `TestHostRegionFillReadsNoProfileTheAgentDoesNotReceive` |
| <a id="BR-D27"></a><a id="OQ-BR24"></a>**BR-D27 ([OQ-BR24](#OQ-BR24))** | *Designer decision (2026-12-02, reversible by the owner).* **No agent pack needs `bedrock`; `packs/bedrock/pack.toml` declares a conditional need `{ pack = "wire-bridge", when_bins = ["copilot", "oh-omp"] }` beside its unconditional `{ pack = "aws-auth" }`.** Matches `packs/cerebras` and `packs/kilo`, fulfills [OQ-BR1](#oq-br1)'s *"through the wire bridge where it has none"* for `packs = ["copilot", "bedrock"]` and `packs = ["omp", "bedrock"]` on plain `-p bedrock` (and `-p bedrock-key`), keeps `codex`/`opencode`/`pi` bridge-free on plain `-p bedrock`, and puts neither `bedrock`, `aws-auth` nor an idle bridge in a `copilot`-only or `omp`-only jail without `bedrock` | 2026-12-02 | [the shipped Bedrock provider](#the-shipped-bedrock-provider) | ✅ 2026-12-02: `packs/bedrock/pack.toml`; `TestBedrockNeedsWireBridgeForClientlessAgents` (`internal/packload`), `TestStagePacksJoinsTheBridgeForBedrockWithCopilotAndOmp` (`internal/cli/run`) |

### The active-set rulings

These rows carry the principles, direction and rulings of the active-provider-sets design
(`active-provider-sets.md`, graduated here on 2026-12-03 and since deleted; its build ledger,
`AP-D1` to `AP-D20`, is [below](#the-active-set-build-ledger)). Body:
[an active set: several profiles for one agent](#an-active-set-several-profiles-for-one-agent).

Three principles carry the active-set design:

- <a id="AP-P1"></a>**AP-P1. A set is the single selection generalized, never a second
  mechanism.** A one-entry set behaves exactly as one profile, on every notch, with no migration.
  Every rule in this document that names "the selected provider" reads "each provider in the set"
  unless stated otherwise.
- <a id="AP-P2"></a>**AP-P2. yolo never accepts a set and quietly runs one entry.** Applied from
  [declaration parity's P1](declaration-parity.md#the-principle-p1p4):
  an agent that cannot hold a set is refused by name ([OQ-AP2](#OQ-AP2)), never handed the first
  entry in silence.
- <a id="AP-P3"></a>**AP-P3. The set is the boundary.** Credentials, the picker, the start model
  and child agents all stay inside it ([OQ-XM3](#oq-xm3) generalized: nothing crosses out of the
  set).

| Ruling | Why it holds |
| :--- | :--- |
| <a id="DIR-AP1"></a>[DIR-AP1](#DIR-AP1) — **Maintainer direction (2026-09-29):** an agent may run on several explicitly activated providers and switch freely between them in pi, spelled as a list; providers scope the models, and every session starts on one of them | *"we will want to be able to activate multiple providers explicitly. Like if you want, you should be able to use two providers within Pi and switch freely between them. We should allow like, you know, a comma list or something like that … providers will scope to models. And whenever you start up a session, we always want to make sure that we have picked one of those models. You just want a valid configuration, basically."* Split off from [OQ-ML1](../design/model-lists-and-pickers.md#16-decision-ledger). |
| <a id="OQ-AP1"></a><a id="oq-ap1"></a>[OQ-AP1](#OQ-AP1) — **Maintainer ruling (2026-09-29): A.** A comma continues one agent's list (`-p pi=zai,openrouter,claude=codex`); in config the value is an array, a plain string still works, and the first entry is where a fresh session starts (*"46A."*) | Keeps one separator in `-p`, avoids a second grammar inside config strings, and removes `,` from the profile-name alphabet. Built (`config.ParseProfileFlag`, `validateProfile`, [AP-D13](#AP-D13)); the TOML key was later renamed from `profile` to `active_provider` ([OQ-RC14](config/rulings.md#OQ-RC14)). |
| <a id="OQ-AP2"></a><a id="oq-ap2"></a>[OQ-AP2](#OQ-AP2) — **Maintainer ruling (2026-09-29): A.** A set of more than one provider named at an agent that runs one provider per session (claude, codex, copilot) is refused before anything starts, naming the agent and the single-provider fix (*"47 A."*) | Follows [AP-P2](#AP-P2) with no hidden narrowing. Claude may take a list later through the wire bridge once it can route per model. Built (`validateProfile`, `checkProfileTargets`, `packload.ProfileSetProblems`). |
| <a id="OQ-AP3"></a><a id="oq-ap3"></a>[OQ-AP3](#OQ-AP3) — **Maintainer ruling (2026-09-29): C.** A bare list goes whole to set-capable agents and its first entry to single-provider agents, with one launch line naming those agents and the entries they ignore | *"if you don't direct it at a specific agent, then we should print out a message showing you if you give a comma separated list, if you have agents that don't support it on your pack list, we're going to print out that these will only get the first one and the others will be ignored."* Does not contradict [OQ-AP2](#OQ-AP2): a bare list asks no single agent in particular, and ignored entries must still be declared. Built (`config.FoldProfiles`, `narrowHostBareList`, `packload.BareListNote`). |

### The active-set build ledger

The implementation and designer decisions built under those rulings, `AP-D1` to `AP-D20`, kept
with their ids because code comments and sibling docs cite them. Each is built.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="AP-D1"></a>AP-D1 | *Implementation decision.* The first entry is the primary: its provider is `ctx.selected_provider` for every derive, and its default is the one [OQ-ML2](../design/model-lists-and-pickers.md#16-decision-ledger)'s pick reads | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`packload.ProfileTable` lowers a list to its primary) |
| <a id="AP-D2"></a>AP-D2 | *Implementation decision.* An agent is set-capable only when its pack declares it (`provider_sets` on `program`); the declaration fails closed where a derive older than sets would fail open | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`provider_sets` on `program`; `packs/pi`, `packs/opencode` [AP-D15](#AP-D15), `packs/omp` [AP-D18](#AP-D18)) |
| <a id="AP-D3"></a>AP-D3 | *Implementation decision.* A set is refused when empty, when it names a profile twice, when two entries resolve to one provider, or when any entry is undeclared or lacks its key; yolo never runs the valid remainder | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`packload.ProfileSetProblems`; each entry declared, a bare list's ignored entries included; `packload.ProviderCredentialGapsIn`) |
| <a id="AP-D4"></a>AP-D4 | *Implementation decision.* A typed `-p` pair replaces a CLI's set in the config key whole for the launch, never appending | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`config.FoldProfiles`, at `effectiveUseProfiles` and `effectiveHostProfiles`) |
| <a id="AP-D5"></a>AP-D5 | *Implementation decision.* The picker, the credential gate and pi-subagents' scope all read the union of the set, so a child agent may run on any provider in the set and on none outside it ([OQ-XM3](#oq-xm3) read for a set) | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`ScopeInput.Sets`; pi's `piSetSettings`); opencode's picker half 2026-09-30 (`opencodeSetProviders`, [AP-D15](#AP-D15)) |
| <a id="AP-D6"></a>AP-D6 | *Implementation decision.* In a pi set of more than one, `enabledModels` carries an `openai-codex` entry's declared base ids only (never `[1m]` variants, since pi matches `enabledModels` as minimatch patterns where `[1m]` is a character class); [ML-D2](../design/model-lists-and-pickers.md#ML-D2)'s omission holds when codex is the whole set | 2026-09-29 | [per-agent delivery](#per-agent-delivery) | ✅ 2026-09-29 |
| <a id="AP-D7"></a>AP-D7 | *Implementation decision.* At most one via or bridged entry per set, so the per-agent via route keeps one upstream and a host launch still starts zero or one service | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29, narrowed by [AP-D9](#AP-D9) |
| <a id="AP-D8"></a>AP-D8 | *Implementation decision.* The set crosses into a jail behind a new contract tag (`profile-sets`); an attach to an older jail with a real set takes the existing restart-or-refuse disposition, and a set of one needs no tag | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`profile-sets` in [`contracttags.go`](../../internal/cli/run/contracttags.go)) |
| <a id="AP-D9"></a>AP-D9 | *Implementation decision.* A via entry may sit in a set only as its FIRST entry: an agent has one via route, whose upstream the bridge resolves from the agent's primary, and every derive re-points the row of `ctx.selected_provider`. A via entry anywhere else is refused, naming the reorder. It narrows [AP-D7](#AP-D7)'s "at most one per set" and yields to it once the route learns a non-primary upstream (deferred to [`BACKLOG.md`](../plans/BACKLOG.md#several-via-routes-per-agent)) | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 |
| <a id="AP-D10"></a>AP-D10 | *Implementation decision.* A later entry whose pairing needs a pack service's adaptation that this notch does not run (the host, macos-user) is refused as a plain error naming the entry, never handed to the service planner, which plans one service for the primary's pairing. Keeps [host-notch-services.md §4.2](host-notch-services.md#42-the-trigger)'s "zero or one" without a second planner | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 |
| <a id="AP-D11"></a>AP-D11 | *Implementation decision.* The `-p` list is carried in `run.Options` comma-joined, the value's own spelling after the parser checked it, and split by `packload.SplitProfileList`; a profile name may not contain a comma, so the split has one reading. A one-entry set crosses as the plain string and a config list of one is canonicalized to it | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`Options.ProfileFlags` / `Options.SetProfileFlags`) |
| <a id="AP-D12"></a>AP-D12 | *Implementation decision.* Two entries on one REGIONAL platform (a provider declaring `platform` and `region_env_name`, `aws-bedrock` today) are refused, naming both. The agent reads the platform's region and credential chain from its process environment, which holds one `AWS_REGION`, and pi binds the platform to its one built-in `amazon-bedrock` provider; a single Bedrock entry anywhere in pi's or opencode's set binds to its own client | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-29 (`packload.ProfileSetProblems`; `piNativeBedrockEntry` in [`packs/pi/derive.lua`](../../packs/pi/derive.lua)); opencode 2026-09-30 (`opencodeNativeBedrockEntry` in [`packs/opencode/derive.lua`](../../packs/opencode/derive.lua), [AP-D15](#AP-D15)) |
| <a id="AP-D13"></a>AP-D13 | *Implementation decision.* The list form lands on the selection key (`profile` per [PP-D10](#PP-D10), later `active_provider` in TOML per [OQ-RC14](config/rulings.md#OQ-RC14)), through its one shape and one fold ([PP-D11](#PP-D11)): `config.ProfileSelection`'s default and per-CLI entries are ordered lists, `config.ParseProfileFlag` is the comma grammar, `ProfileSelectionOf` reads an array, and `config.FoldProfiles` emits a set as `packload.ProfileSetWire` spells it. A list form naming no agent (`["zai", "openrouter"]` or under `"*"`) is a bare list ([OQ-AP3](#OQ-AP3)). A comma inside a string (`"zai,openrouter"`) is refused and respelled as the array | 2026-09-29 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-30 (`config.FoldProfiles`; `TestTheProfileKeyAndItsFlagSelectTheSame`, `TestFoldProfilesRecordsWhatABareListNarrowed`, `TestTheProfileKeysBareListGoesWholeToPiAndFirstToClaude`, `TestHostNarrowsTheProfileKeysBareListForClaudeAndSaysSo`) |
| <a id="AP-D14"></a>AP-D14 | *Implementation decision.* What landed beside the set reads the whole set, per [AP-P1](#AP-P1): the region fill from `~/.aws/config` ([BR-DIR1](#BR-DIR1)) fills the first entry that needs a region, and the region preflight's ask carries the file it read; `yolo host` plans aws-auth's doorway ([HS-D15](host-notch-services.md#HS-D15)) over the set, blanking an entry on a platform the agent has no client of; the per-agent profile line answers each entry; the host footer asks the first entry's pairing | 2026-09-30 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-30 (`AgentDelivery.RegionFileFor`; `withoutClientlessPlatforms`; `ProfileDisclosureInput.Sets`; `TestTheRegionFillReadsForABedrockEntryAfterTheFirst`, `TestHostPiWithABedrockEntryAfterTheFirstGetsTheDoorway`, `TestABedrockEntryAfterTheFirstOfOpencodesSetGetsItsRegion`) |
| <a id="AP-D15"></a>AP-D15 | *Implementation decision.* **opencode holds a set:** `packs/opencode` declares `provider_sets`. `enabled_providers` names every entry in set order (Bedrock as `amazon-bedrock` wherever it sits, first-party providers by their own id when they name no endpoint); `model` and `small_model` stay the primary's ([AP-D1](#AP-D1)), written when the primary's model resolves, while `enabled_providers` is written whether or not one does ([AP-D17](#AP-D17)). opencode reads `enabled_providers` as a filter (read from 1.18.32 strings, never run), so order states the set and does not order opencode's menu. A model picked inside opencode lasts only for that run while yolo writes `model`, since opencode tries config `model` before saved recent picks | 2026-09-30 | [per-agent delivery](#per-agent-delivery) | ✅ 2026-09-30 (`opencodeSetProviders`, `opencodeNativeBedrockEntry` in [`packs/opencode/derive.lua`](../../packs/opencode/derive.lua); `TestOpencodeRendersItsWholeActiveSet`, `TestOpencodeOnASetWithBedrockSecondBindsItNatively`, `TestAFirstPartyEntryAfterTheFirstIsInOpencodesFilter`, `TestAnOpencodeSetWhosePrimaryHasNoModelIsStillHeldToTheSet`, `TestOpencodeRunsOnEveryProviderOfItsSet`) |
| <a id="AP-D16"></a>AP-D16 | *Implementation decision.* **Each `ctx.active_set` entry carries its own profile's `enforce_models`** ([MM-D5](../design/model-lists-and-pickers.md#MM-D5)), beside `profile_name`, `provider`, `platform` and `profile`, so a derive that renders a refusal for a narrowed list renders it on each entry's provider by that entry's switch, never the primary's ([AP-P1](#AP-P1)); rows outside the set follow the primary's switch | 2026-09-30 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-09-30 (`luahook.SetEntry.ModelsNotEnforced`, `packload.ActiveSetFor`, `opencodeEnforceFor`; `TestEachSetEntryCarriesItsOwnModelSwitch`, `TestEachOpencodeSetEntryKeepsItsOwnModelSwitch`, `TestABedrockEntryAfterTheFirstKeepsItsOwnModelSwitch`) |
| <a id="AP-D17"></a>AP-D17 | *Implementation decision.* **opencode's `enabled_providers` is written whenever the primary is a provider opencode's config holds, whether or not a model resolves**, for a set and for one profile alike ([AP-P1](#AP-P1)). Amends [CN-D17](#CN-D17)'s *"only when a model is written"* for opencode so a primary with no declared models (openrouter, kilo) still holds opencode to the set while leaving the model pick to opencode. A primary whose provider names no endpoint writes nothing | 2026-09-30 | [per-agent delivery](#per-agent-delivery) | ✅ 2026-09-30 ([`packs/opencode/derive.lua`](../../packs/opencode/derive.lua); `TestAnOpencodeSetWhosePrimaryHasNoModelIsStillHeldToTheSet`, `TestOpencodeDeriveWritesTheSelectionKey`) |
| <a id="AP-D18"></a>AP-D18 | *Implementation decision.* **oh-omp holds a set.** `packs/omp` declares `provider_sets`. Its picker scope (`enabledModels` in `config.yml`) is written only when an `only` narrowed some entry ([MM-D8](../design/model-lists-and-pickers.md#MM-D8)), holding every entry in set order: narrowed entries' runs default-first, and `<provider>/**` (globstar, since oh-omp matches with Bun.Glob whose `*` stops at `/`) for unnarrowed entries. **A carried entry sits only first**, as a via entry does ([AP-D9](#AP-D9)): `packload.ProfileSetProblems` asks `ResolvedProfile.ViaFor` and refuses a carried entry after the first, naming the reorder | 2026-10-01 | [per-agent delivery](#per-agent-delivery) | ✅ 2026-10-01 (`provider_sets = true` in [`packs/omp/pack.toml`](../../packs/omp/pack.toml); `ompNarrowedRun` in [`packs/omp/derive.lua`](../../packs/omp/derive.lua); `ViaFor` in `packload.ProfileSetProblems`; `TestOmpScopesTheWholeSetWhenAnEntryIsNarrowed`, `TestACarriedEntryCanSitInASetOnlyFirst`, `TestOmpRunsOnEveryProviderOfItsSet`, `TestOmpRefusesACarriedEntryAfterItsFirst`) |
| <a id="AP-D19"></a>AP-D19 | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* **The host's withheld-key line keeps an agent's active set.** On a set-capable agent with a selected profile, a line for an unclaimed key names the launch that ADDS a claiming profile to the set (`yolo host -p pi=zai,openrouter,cerebras -- pi`) using the first candidate profile ([ES-D7](#ES-D7)) whose widened set composes; falls back to replacing the set ("replacing its active set (…)") or to the grant when no widened set composes. Amends [ES-D11](#ES-D11) | 2026-10-04 | [the credential gate](#the-credential-gate) | ✅ 2026-10-04 (`hostComposition.widenedSet`, `runsOnSet`, `addAction` in [`host.go`](../../internal/cli/host.go); `TestHostSetRemedyAddsTheProfileToTheSet`, `TestHostSetRemedyFallsBackToTheSwitchForASecondRegionalEntry`) |
| <a id="AP-D20"></a><a id="OQ-AP4"></a><a id="oq-ap4"></a>**AP-D20 ([OQ-AP4](#OQ-AP4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — the primary wins, then set order, for profile-gated config overlays.** In Pass 2 of `packoverlay.Collect` (both manifest `[[config-overlay]]` with `profile` and conventional `overlays/*@<profile>.*`), profile-gated overlays targeting a surface are stable-sorted by descending active-set index (so index `0`, the primary, lands last and wins in `agentcfg.Compose`, with pack-then-declaration order breaking ties on the same profile) and written back into the exact slot positions they occupied. Ungated overlays (including `~/.config/yolo-jail/local` and posture overlays) stay in their pack-order slots, Pass 4 `instructions` overlays remain last (`IF-D9`), Pass 3 `config-list` stays in pack-then-declaration order, and a single-entry set is byte-identical ([AP-P1](#AP-P1)). Rejected alternatives: **B** (pack order wins, as previously built — reordering `-p` silently fails to change the winning key); **C** (refuse the launch naming both packs and the key — turns an ordered preference into a hard stop). Reversible by the owner: removing `reorderProfileGatedOverlays` returns to B. *Designer note (2026-12-26):* [`OQ-CO`](../plans/BACKLOG.md#OQ-CO)'s cross-pack key refusal (built) exempts overlays gated on different active profiles, so this ruling stands; two packs other than `local` gated on the **same** profile and writing one key will be refused, because only pack order separates them | 2026-12-02 | [an active set](#an-active-set-several-profiles-for-one-agent) | ✅ 2026-12-02 (`reorderProfileGatedOverlays` and `profileIndex` in [`packoverlay.go`](../../internal/packoverlay/packoverlay.go), `placeConventionalOverlay` in [`conventional.go`](../../internal/packoverlay/conventional.go); `TestProfileGatedOverlaySetOrderPrimaryWinsAndReorderFlips`, `TestProfileGatedOverlaySameProfileTieBreakerKeepsPackOrder`, `TestProfileGatedOverlayPreservesUngatedSlotPositions`, `TestConventionalProfileGatedOverlayFollowsSetOrder` in [`setorder_test.go`](../../internal/packoverlay/setorder_test.go); `TestBootRenderDeliversPrimaryProfileOverlayOnSharedKeyRegardlessOfPackOrder` in [`bootprofile_test.go`](../../internal/entrypoint/bootprofile_test.go)) |

### The credential-grant rulings

Graduated 2026-12-07 from the retired `credential-sources-separation.md` design (originally filed 2026-09-27 on whether provider credentials should leave `env_sources`, which settled the host remedy, `--with-credentials` at every notch, and `ES-D40`).

| Ruling | Why it holds |
| :--- | :--- |
| <a id="OQ-ES5"></a><a id="oq-es5"></a>[OQ-ES5](#OQ-ES5) — **Maintainer ruling (host half 2026-09-27; jail half & attach `-p` 2026-10-05):** `--with-credentials <provider[,provider...]\|all>` grants claimed credential values, keys only, at both host and jail launches | **Host half (2026-09-27):** *"I like the rest of the solution a lot"* — `yolo host --with-credentials` (and `yolo host env --with-credentials`) hands one command the named providers' claimed values, keys only, no profile routing or shape variables, disclosed on every run; `all` grants every claiming provider. Built as [ES-D13](#ES-D13)–[ES-D17](#ES-D17) (ES-D17's host-only refusal retired 2026-10-05). **Jail half (2026-10-05):** *"The jail shouldn't be able to discover credentials from outside that it wasn't launched with. But you should be able to run a jail with whatever set of credentials you want. Like that should be the same."* A jail launch takes the same flag at every notch, fixed for the jail's life, and an attach asking for more is refused naming a fresh launch; built as [ES-D31](#ES-D31)–[ES-D39](#ES-D39). **Attach `-p` (2026-10-05):** *"B is fine. I just don't want it to be by default loaded so another agent is incentivized to find it. this still protects this. it's not a adversarial type of thing."* An attach with `-p <profile>` still delivers that profile's provider key into that agent's own env file, and the attach's grant disclosure names each key delivered beyond the grant ([ES-D39](#ES-D39)). |
| <a id="OQ-ES3"></a><a id="oq-es3"></a>[OQ-ES3](#OQ-ES3) — **Answered by the tree (2026-09-27):** how an arbitrary command requests provider credentials | At the host, `yolo host -p <profile> -- <cmd>` initially delivered that profile's claimed values ([ES-D1](#ES-D1)–[ES-D5](#ES-D5)), until [OQ-NC5](../plans/notch-convergence.md#7-decision-ledger) (2026-09-28) restricted `-p` to agent CLIs and made `--with-credentials` ([OQ-ES5](#OQ-ES5)) the one grant for ad-hoc commands at every notch. |
| <a id="OQ-ES1"></a><a id="oq-es1"></a>[OQ-ES1](#OQ-ES1) — **Initially answered no (2026-09-30); superseded 2026-11-09 by the `[env]` / `[env.secrets]` two-set split ([SE-D1](#SE-D1)–[SE-D16](#SE-D16))** | Initially kept `env_sources` as one store (*"this is the credential store and it needs to be able to be shared because I don't want to put it in multiple places"*). On 2026-11-09 the owner revisited the split as `[env]` (public, every process) and `[env.secrets]` (private, claimed names only) with `yolo config secret` / `unsecret`, keeping [OQ-CN1](#oq-cn1)'s name-based routing inside `[env.secrets]` ([the two env sets](#the-two-env-sets-public-and-private)). |
| <a id="OQ-ES2"></a><a id="oq-es2"></a><a id="OQ-ES4"></a><a id="oq-es4"></a>[OQ-ES2](#OQ-ES2), [OQ-ES4](#OQ-ES4) — **Initially moot (2026-09-30); re-answered 2026-11-09 by the two-set split** | A provider's claimed key in `[env]` refuses at every notch with no `YOLO_ALLOW_*` hatch ([SE-D7](#SE-D7), [SE-D10](#SE-D10), [SE-D15](#SE-D15)), and `[env.secrets]` exists in both user and workspace scopes with workspace files confined to the workspace ([SE-D5](#SE-D5)). |
| <a id="OQ-ES6"></a><a id="oq-es6"></a>[OQ-ES6](#OQ-ES6) — **Maintainer ruling (2026-11-09), recorded as [SE-D14](#SE-D14) ([OQ-SE3](#OQ-SE3), option A):** a claimed generic name such as `AWS_PROFILE` never reaches every process from config | The per-launch `--with-credentials` grant is the one widening; no user-scope per-name config exception and no narrowing of `bedrock`'s claim list (where `AWS_PROFILE` selects SSO credentials at the host). Pinned by `TestAPublicNameAProviderClaimsIsReportedAndNotWidened` and `TestTheFallbackStillScopesAClaimedNameNobodyHydrated`. |
| <a id="OQ-ES7"></a><a id="oq-es7"></a>[OQ-ES7](#OQ-ES7) — **Moot since [OQ-NC5](../plans/notch-convergence.md#7-decision-ledger) (2026-09-28)** | A typed host `-p` for a command no selected pack installs is refused naming `--with-credentials` ([NC-D62](../plans/notch-convergence.md#NC-D62)), and the grant is keys only and fires no gated env ([ES-D13](#ES-D13)). |
| <a id="ES-D40"></a><a id="OQ-ES8"></a><a id="oq-es8"></a>**ES-D40 ([OQ-ES8](#OQ-ES8))** — *Designer decision (2026-12-03, reversible by the owner):* **leave AWS's two-part credential (`AWS_ACCESS_KEY_ID` + `AWS_SECRET_ACCESS_KEY`) on `[env.secrets]` and `api_key_env_name`'s declared list of names ([CN-D1](#CN-D1), `packs/bedrock/pack.toml`), with no pair-template schema, until a second multi-variable credential appears** | Audited at `d6e0b8df6`: `bedrock` and `bedrock-key` (`packs/bedrock/pack.toml`) are the only shipped providers declaring a list of `api_key_env_name`s (every other shipped provider declares a single string), `packdecl.EnvNames` and `ScopeCredentials` already scope and deliver all listed variables together from `[env.secrets]`, and `packs/aws-auth` handles the primary SSO route with one pointer variable (`AWS_CONTAINER_CREDENTIALS_FULL_URI`). Rejected alternative: a dedicated pair-template manifest schema (adds schema and validation surface for a single provider's static-key fallback). Shipped (no code change). |

### The credential-grant build ledger

The implementation decisions built under those rulings, `ES-D1` to `ES-D39` (with `ES-D40` recorded above), kept with their ids because code comments and sibling docs cite them. Each is built (or retired where noted).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="ES-D1"></a>ES-D1 | *Implementation decision.* The typed host `-p` is the grant for any command, pinned through `hostMain` with a non-agent basename. *Retired 2026-09-28 by [OQ-NC5](../plans/notch-convergence.md#7-decision-ledger):* a bare `-p` reaches agent CLIs only at every notch, and a host `-p` for a command no selected pack installs is refused, naming `--with-credentials` ([NC-D62](../plans/notch-convergence.md#NC-D62)) | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `595f9022`; retired as NC-D62 |
| <a id="ES-D2"></a>ES-D2 | *Implementation decision.* At the host, a "withheld" line names the remedy (`yolo host -p <profile> -- <cmd>` for an agent, amended 2026-09-28 by [NC-D62](../plans/notch-convergence.md#NC-D62) to `yolo host --with-credentials <provider> -- <cmd>` for an ad-hoc command, and 2026-09-27 by [ES-D23](#ES-D23) to widen an existing `--with-credentials` grant). *Amended 2026-10-05 by [ES-D31](#ES-D31):* a jail's withheld line names a granted key as every process's | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `hostComposition.credentialRemedy`, `TestHostGrantWithheldLineNamesTheGrantRemedy`, `TestHostEnvWithheldLineNamesTheGrantRemedy` |
| <a id="ES-D3"></a>ES-D3 | *Implementation decision.* `hostUsage`, `providers.md`, and [`host-agent-environment.md`](./host-agent-environment.md) describe `-p` and `--with-credentials` accurately (amended 2026-09-28 by [NC-D62](../plans/notch-convergence.md#NC-D62) so `-p` reaches agent CLIs only and `--with-credentials` is an ad-hoc command's grant) | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `hostUsage`, `TestHostHelpDescribesProfileAsReachingAgentCLIsOnly` |
| <a id="ES-D4"></a>ES-D4 | *Implementation decision.* At the host, a withheld name the invoking shell holds is disclosed as not added by yolo, never as "withheld" ([CN-D13](#CN-D13)) | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `hostComposition.processHolds`, `TestHostGrantShellHeldNameIsDisclosedAsNotAddedNeverWithheld`, `TestHostEnvShellHeldNameIsDisclosedAsNotAdded` |
| <a id="ES-D5"></a>ES-D5 | *Implementation decision.* A `use_profiles` / `profile` key naming a command no resolvable pack installs is refused at `yolo host --` as `validateProfile` refuses it everywhere else | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `config.UnknownProfileKey`, `TestHostGrantRefusesAUseProfilesKeyNoPackInstalls`, `TestUnknownProfileKeyIsTheValidatorsRefusal` |
| <a id="ES-D6"></a>ES-D6 | *Implementation decision.* [ES-D2](#ES-D2) and [ES-D4](#ES-D4) are one input to the gate's disclosure, `packload.DisclosureNotes`, read by `CredentialScope.DisclosureWith` (`Remedy`, `Inherited`, and later `Composed` [ES-D12](#ES-D12) and `Granted` [ES-D31](#ES-D31)); `Disclosure()` passes no notes | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `CredentialScope.DisclosureWith`, `TestCredentialScopeDisclosureRemedyReachesWithheldLinesOnly`, `TestCredentialScopeDisclosureInheritedRewordsWithheldOnly` |
| <a id="ES-D7"></a>ES-D7 | *Implementation decision.* The profile [ES-D2](#ES-D2) names is a claimant's same-named profile when it resolves to that claimant, else the first declared profile by name that resolves to any claimant, narrowed by [ES-D10](#ES-D10) to one the command can run on; with none, the line says to declare one. At `yolo host env` the shell spelling is `eval "$(yolo host env --with-credentials <provider>)"` (revised 2026-09-28 by [NC-D62](../plans/notch-convergence.md#NC-D62), [ES-D16](#ES-D16)) | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `remedyProfiles`, `TestRemedyProfilePrefersTheProvidersOwnName`, `TestHostGrantWithheldLineSaysToDeclareAProfileWhenNoneSelectsTheProvider`, `TestHostEnvWithheldLineNamesTheGrantRemedy` |
| <a id="ES-D8"></a>ES-D8 | *Implementation decision.* [ES-D4](#ES-D4)'s "the shell holds it" means the composed environment holds the invoking shell's own value intact; only a withheld group is reworded, with no remedy (a value yolo composed over the shell's is [ES-D12](#ES-D12)'s case) | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `TestCredentialScopeDisclosureInheritedRewordsWithheldOnly`, `TestHostGrantBeatsTheShellsValue`, `TestHostEnvShellValueComposedOverIsNotDisclosedAsPassingThrough` |
| <a id="ES-D9"></a>ES-D9 | *Implementation decision.* [ES-D5](#ES-D5) asks the validator's own namespace through `config.UnknownProfileKey` (`config.UseProfileCLINames`, every resolvable pack's CLI, selected or not). Revised 2026-09-28 by [notch-convergence item 13](../plans/notch-convergence.md#tier-4--the-host-runs-the-jails-checks-p1-p4): the host also runs the provider and profile validation section over user scope | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `config.UnknownProfileKey`, `TestHostGrantAcceptsAUseProfilesKeyTheValidatorAccepts`, `TestUnknownProfileKeyStepsAsideWhenTheNamespaceIsUnknowable` |
| <a id="ES-D10"></a>ES-D10 | *Implementation decision.* `hostComposition.runsOn` checks every candidate remedy profile through `ScopeCredentials` so a withheld line never names a profile the named agent refuses (amended 2026-09-27 by [ES-D18](#ES-D18)) | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `hostComposition.runsOn`, `TestHostGrantRemedyNeverNamesAProfileTheAgentRefuses`, `TestHostGrantRemedyPrefersAProfileTheAgentRunsOn` |
| <a id="ES-D11"></a>ES-D11 | *Implementation decision.* On an agent, a withheld line's `-p` remedy is worded as the profile switch it is ("replacing its X profile"). *Amended 2026-10-04 by [AP-D19](#AP-D19):* on a set-capable agent holding an active set, the remedy adds the claiming profile to the set instead of replacing it whenever the widened set composes | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `hostComposition.remedyAction`, `TestHostGrantAgentRemedyIsWordedAsAProfileSwitch`, `TestHostEnvAgentRemedyIsWordedAsAProfileSwitch` |
| <a id="ES-D12"></a>ES-D12 | *Implementation decision.* A withheld name the process holds from a value yolo composed from another source (such as a pack's `env`) is disclosed via `DisclosureNotes.Composed` as not delivered from `env_sources`, keeping its remedy; since [OQ-NC12](../plans/notch-convergence.md#7-decision-ledger), a delivered `env_sources` value beats a pack's `env` at every vehicle | 2026-09-27 | [the credential gate](#the-credential-gate) | ✅ `DisclosureNotes.Composed`, `TestCredentialScopeDisclosureComposedRewordsWithheldOnly`, `TestHostGrantComposedNameIsNotDisclosedAsWithheld` |
| <a id="ES-D13"></a>ES-D13 | *Implementation decision.* [OQ-ES5](#OQ-ES5)'s host grant is a recipient of the gate (`packload.ScopeInput.Grants`): `ScopeCredentials` delivers every claimed value of the granted providers with no derive, no gated env, no pre-flight, and no `LookupFor` widening. *Amended 2026-10-05 by [ES-D31](#ES-D31):* a jail's grant is carried outside the gate's per-agent deliveries | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27 |
| <a id="ES-D14"></a>ES-D14 | *Implementation decision.* `--with-credentials` grammar: repeatable comma list, empty element refuses exit 2, `all` grants every claiming provider (`packload.ClaimingProviders`), unknown provider refuses exit 1 naming every composed provider | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27 |
| <a id="ES-D15"></a>ES-D15 | *Implementation decision.* Unconditional `Credential grant (--with-credentials <as typed>)` disclosure block after the gate's lines on every run given the flag, printing names only ([`OQ-RO3`](report-tiers.md#why-its-this-way)) | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27 |
| <a id="ES-D16"></a>ES-D16 | *Implementation decision.* `yolo host env --with-credentials …` with neither `--agent` nor `-p` (amended by [ES-D21](#ES-D21)) composes the ad-hoc slice (`bash`) so no agent's provider shape is exported into the shell | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27 |
| <a id="ES-D17"></a>ES-D17 | *Implementation decision.* Initial jail refusal for `--with-credentials` (`refuseHostOnlyFlags`, exit 2). **Retired 2026-10-05 by [OQ-ES5](#OQ-ES5)'s jail half** ([ES-D34](#ES-D34)); the front door's value skip stays | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27; retired 2026-10-05 |
| <a id="ES-D18"></a>ES-D18 | *Implementation decision.* The host composes no adapter address served by a pack's own `service` (`packload.WithoutServiceAdaptations`, `*packload.UnservedAdapterError`), amended by [ES-D19](#ES-D19) and [ES-D20](#ES-D20) and narrowed 2026-09-28 by [HS-D5](host-notch-services.md#HS-D5) once the host and macos-user start a service's host half | 2026-09-27 | [`wire-bridge.md`](wire-bridge.md#at-the-host-notch) | ✅ 2026-09-27 |
| <a id="ES-D19"></a>ES-D19 | *Implementation decision.* At the host, an unselected shipped pack serving its adaptation with its own `service` is excluded from outcome 3 candidates (`packload.UnservableAdaptations`), so the pairing refuses once as `UnservedAdapterError` whether listed or not | 2026-09-27 | [`wire-bridge.md`](wire-bridge.md#at-the-host-notch) | ✅ 2026-09-27 |
| <a id="ES-D20"></a>ES-D20 | *Implementation decision.* [ES-D18](#ES-D18)'s refusal names a container jail (podman or Apple Container) rather than any jail when macos-user does not run the service; amended 2026-10-06 by [JD-9](macos-user-provisioning.md#JD-9) to read `macosUserGuestRuns` | 2026-09-27 | [`wire-bridge.md`](wire-bridge.md#at-the-host-notch) | ✅ 2026-09-27 |
| <a id="ES-D21"></a>ES-D21 | *Implementation decision.* `yolo host env`'s default slice flips to `bash` under `--with-credentials` only when neither `--agent` nor `-p` is given, preserving `-p`'s composed slice when combined | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27 |
| <a id="ES-D22"></a>ES-D22 | *Implementation decision.* Under a grant (host or jail, amended by [ES-D31](#ES-D31)), the gate's disclosure heads with "a provider's credential reaches only the processes whose profile selects it or whose --with-credentials grant names it" (`CredentialScope.disclosureRule`) | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27 |
| <a id="ES-D23"></a>ES-D23 | *Implementation decision.* On a run given `--with-credentials`, a withheld line's remedy widens the existing grant (`--with-credentials <as typed>,<claimant>`, keeping any typed `-p`) instead of naming a `-p` that would drop the grant | 2026-09-27 | [`--with-credentials`](#with-credentials) | ✅ 2026-09-27 |
| <a id="ES-D24"></a>ES-D24 | *Implementation decision.* Initially kept `yolo host` from applying pack `needs` because `aws-auth` injected its in-jail pointer; **revised 2026-09-28 by [notch-convergence item 6](../plans/notch-convergence.md#tier-2--one-selection-p1-p2)** ([NC-D4](../plans/notch-convergence.md#7-decision-ledger), [HS-D1](host-notch-services.md#HS-D1)) and **item 15** ([NC-D37](../plans/notch-convergence.md#NC-D37)) once served-address composition and declarative prelaunch landed | 2026-09-27 | [`wire-bridge.md`](wire-bridge.md#at-the-host-notch) | ✅ 2026-09-27 |
| <a id="ES-D25"></a>ES-D25 | *Implementation decision.* A selected profile whose provider the composed table lacks refuses at the protocol gate (`packload.MissingProviderError`, [declaration-parity P1](declaration-parity.md#the-principle-p1p4)), naming the null override, missing declaration, or unselected pack to add; exempt only when the agent has no reader ([ES-D30](#ES-D30)) | 2026-09-27 | [`protocol-resolution.md`](protocol-resolution.md#the-four-outcomes) | ✅ 2026-09-27 |
| <a id="ES-D26"></a>ES-D26 | *Implementation decision.* [ES-D18](#ES-D18)'s refusal explicitly identifies `yolo -p claude=codex -- claude` as a jail launch rather than a `yolo host` spelling | 2026-09-27 | [`wire-bridge.md`](wire-bridge.md#at-the-host-notch) | ✅ 2026-09-27 |
| <a id="ES-D27"></a>ES-D27 | *Implementation decision.* `yolo host -p` and `yolo host env -p` read the run path's grammar (`parseProfileValue`): a `cli=name` pair naming the composed command means the bare name, a pair naming another CLI refuses, and **amended 2026-10-29 by maintainer ruling ([BI-D13](#BI-D13))** an empty pair naming the command (`-p <cli>=`) selects no profile overriding the config key (`hostNoProfile`) | 2026-09-28 | [per-agent delivery](#per-agent-delivery) | ✅ 2026-09-28 |
| <a id="ES-D28"></a>ES-D28 | *Implementation decision.* A claude jail on `codex` gates `YOLO_AUTH_PRELAUNCH_CLAUDE_LOGIN=1` so the shared launcher ensures the machine's OpenAI login before claude starts (without writing an OpenAI auth file) | 2026-09-28 | [`wire-bridge.md`](wire-bridge.md#lifecycle-and-failure-behavior) | ✅ 2026-09-28 |
| <a id="ES-D29"></a>ES-D29 | *Implementation decision.* The bridge's Codex route dials the composed `openai-codex` entry's `openai-responses` base URL (defaulting to `wirebridged.CodexResponsesBaseURL`), safe because workspace-scope provider addresses are refused (`config.validateProviderAddressScope`) | 2026-09-28 | [`wire-bridge.md`](wire-bridge.md#current-values) | ✅ 2026-09-28 |
| <a id="ES-D30"></a>ES-D30 | *Implementation decision.* At a jail and `yolo check`, a `yolo.derive` for the agent in any selected pack counts as a reader of the provider table beside `yolo.env`, closing [ES-D25](#ES-D25)'s silent no-op for user-declared profiles | 2026-09-28 | [`protocol-resolution.md`](protocol-resolution.md#the-four-outcomes) | ✅ 2026-09-28 |
| <a id="ES-D31"></a>ES-D31 | *Implementation decision, reversible:* **a jail's grant is held by the jail, not by one process, and is not a recipient of the gate.** Resolved once (`resolveJailGrant`, `internal/cli/run/jailgrant.go`), carried outside per-agent deliveries, and disclosed via `DisclosureNotes.Granted` (`every process in this jail, by its --with-credentials grant`) | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ `resolveJailGrant`, `Options.grantDisclosureNotes`, `TestAPodmanJailGrantRidesAGrantFileNeverTheArgv`, `TestMacosUserGrantRidesTheSessionEnvFileOnly` |
| <a id="ES-D32"></a>ES-D32 | *Implementation decision, reversible:* **the vehicles** (revised 2026-10-05 by [ES-D37](#ES-D37)): a per-launch grant file outside the runtime's argv/env on podman and Apple Container, and the root-owned per-session env file (`macosuser.SandboxEnvFile`) on macos-user | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ as [ES-D37](#ES-D37); `TestMacosUserGrantRidesTheSessionEnvFileOnly` |
| <a id="ES-D33"></a>ES-D33 | *Implementation decision, reversible:* **the keeper's start record carries the grant by name only (`keeperRecord.Grant`), and an attach is compared against it by provider and name**, refusing any request the jail lacks before anything is written (`refuseGrantTheJailLacks`). Scoped by [ES-D39](#ES-D39) to the grant alone | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ `refuseGrantTheJailLacks`, `noteHeldGrant`, `TestAnAttachHoldsTheJailsGrantAndAsksForNoOther` |
| <a id="ES-D34"></a>ES-D34 | *Implementation decision, reversible:* **one flag, one resolver.** `parseRunArgs` reads `--with-credentials` into `run.Options.WithCredentials` (`refuseHostOnlyFlags` deleted), both notches resolve through `packload.ResolveGrant` and report via `packload.GrantProviderLines`, and no config key or env var sets it | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ `parseRunArgs`, `packload.ResolveGrant`, `GrantProviderLines`, `TestJailLaunchTakesWithCredentials`, `TestAJailGrantResolvesAsTheHostsDoes`, `TestAJailGrantIsImpliedByNothingElse` |
| <a id="ES-D35"></a>ES-D35 | *Implementation decision, reversible:* **the jail grant's disclosure** (`noteHeldGrant`), printed unconditionally on every entry holding a grant (fresh container launch, attach, and macos-user session), names only ([`OQ-RO3`](report-tiers.md#why-its-this-way)) | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ `noteHeldGrant` |
| <a id="ES-D36"></a>ES-D36 | *Implementation decision, reversible:* a granted name is visible to MCP `requires_env` / `${NAME}` interpolation by inheritance ([CN-D8](#CN-D8)), and an attach overrides a rotated key for a profiled agent using launch-time values read from the host grant file ([ES-D37](#ES-D37)); `yolo check` resolves no grant | 2026-10-05 | [`--with-credentials`](#with-credentials) | — nothing to build |
| <a id="ES-D37"></a>ES-D37 | *Implementation decision, reversible:* **a container jail's grant rides a per-launch FILE, never the runtime's argv or env.** `stageJailGrant` writes 0600 `paths.AgentsDir()/<cname>/grant/grant.env` (0700 dir outside workspace); podman binds it `:ro` at `~/.config/yolo-grant-env.sh` (`jailGrantBindArgs`); Apple Container copies it 0600 into the jail home; every boot and session reads it via `hydrateEnvFromGrantFile` (skipping `YOLO_` names). Measured on Linux podman by `TestAJailLaunchedWithCredentialsHoldsThemForEverySession`; unmeasured on macOS | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ `stageJailGrant`, `jailGrantBindArgs`, `hydrateEnvFromGrantFile`, `TestAPodmanJailGrantRidesAGrantFileNeverTheArgv`, `TestAnAppleContainerJailGrantIsAFileInTheJailHome`, `TestTheBootExportsTheJailsGrantFile`, `TestAnAttachTreatsTheGrantFilesValuesAsYolos` |
| <a id="ES-D38"></a>ES-D38 | *Implementation decision, reversible:* **a jail's credential files go with the jail.** `forgetGoneCredentials` removes the grant file (`removeJailGrantFiles`) and per-agent env files (`clearAgentEnvFiles`) once the container is known gone (`forgetGone`), and `discardUnheldJailGrant` cleans up an unstarted launch | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ `forgetGoneCredentials`, `TestTheJailsTeardownRemovesItsGrantAndAgentEnvFiles` |
| <a id="ES-D39"></a>ES-D39 | *Implementation decision, reversible:* **the grant's rule is the grant's, and an attach whose `-p <profile>` delivers a claimed key beyond the grant says so** (`profileKeysBeyondGrant` in `attachExisting`'s grant disclosure), implementing [OQ-ES5](#OQ-ES5)'s attach `-p` ruling | 2026-10-05 | [`--with-credentials`](#with-credentials) | ✅ `profileKeysBeyondGrant`, `TestAnAttachSaysWhenItsProfileDeliversAKeyTheGrantDidNotName` |

## Current values

Verified at `d4e435a3`. The prose
above explains what each is for; this table is the only place the exact spellings are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Canonical `wire_api` set | `anthropic`, `openai-chat-completions`, `openai-responses` | `packdecl.knownWireAPIs` |
| Provider table env var | `YOLO_PROVIDERS` | `internal/cli/run` env block |
| Selection table env var | `YOLO_USE_PROFILES` | same |
| Resolved-profiles env var | `YOLO_PROFILES` | same |
| Selection namespace key | `selection` | `agentcfg.SelectionKey` |
| Selection record path | `<workspace>/.yolo/prism/<agent>-<name>.selection.json` in a jail; at the host notch, the state dir's host-capture store under `host_management: own` ([OQ-HC3](host-agent-environment.md#oq-hc3); the retired `assert` kept it in the provenance dir); none under `none` | `render.Target.SelectionPath` |
| Deselection clear's log line | `selection: cleared <agent>/<surface> <key> (was <value as JSON>): yolo's selection no longer sets it`, one per cleared key whose value left the file, the value cut at 200 bytes with a trailing `…`. A key is cleared when its profile is deselected, or when a derive stops naming it while the profile stays active | `entrypoint.noteSelectionClears` |
| Where that line goes | `<workspace>/.yolo/logs/boot.log` (the previous boot's is `boot.log.prev`); never the terminal | `entrypoint.bootLogName`, `Env.note` |
| Id-writing surfaces with a host layer | pi's `settings` (`~/.pi/agent/settings.json`) only; codex's `config.toml` and opencode's `opencode.json` declare no `readsHost` | `packs/{pi,codex,opencode}/pack.toml` |
| codex's model for `openai-codex` | the profile's `model` option; the first declared `openai-codex` id when the profile names none or names `default` (`gpt-6.1-sol` as shipped); no `model` when the list is empty | `packs/codex/derive.lua` |
| The `openai-codex` model list | ids `gpt-6.1-sol`, `gpt-6-astra`, `gpt-6-luna` in that order, each with a `[1m]` variant at 1,000,000 tokens after it; declared as `models` (alias = id) plus `model_options` facts `order`, `name`, `description`, `context_window`, `long_context_window` | `packs/codex-auth/pack.toml` |
| pi's copy of that list | `~/.pi/agent/yolo-openai-codex-models.json`, the computed surface `pi/codex-models`: `{"models": [{"id", "base", "name", "contextWindow"}, …], "enforce": <bool>}`, `enforce` being the switch of the profile that governs `openai-codex` (`piEnforceFor`); `{}` for an empty list. Read by the openai-auth extension at load, which refuses an unlisted id only when `enforce` is `true`. `yolo host apply` renders it at the host notch too, over the configured profile ([OQ-HC1](host-agent-environment.md#oq-hc1)) | `packs/pi/pack.toml`, `packs/pi/derive.lua`, `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` |
| opencode on `openai-codex` | `provider.openai` in `~/.config/opencode/opencode.json`: `models` keyed by each listed id (`name`; `limit` `{context, input}` at the declared window, `output` 0; `id` the base for a `[1m]` variant), `options.apiKey` the literal `yolo-chatgpt-subscription-needs-the-shared-login`, `whitelist` the ids while `enforce_models` is on; no `npm`, no `baseURL`; `model`/`small_model` `openai/<id>`, `enabled_providers` `openai`. The prelaunch `--opencode-auth` writes `{"openai": {"type": "oauth", "refresh": "yolo-broker:<n>", "access", "expires", "accountId"}}` into `~/.local/share/opencode/auth.json`, keeping every other key; the plugin `~/.config/opencode/plugins/yolo-openai-auth.js` serves requests on that credential | `packs/opencode/pack.toml`, `packs/opencode/derive.lua`, `packs/opencode/home/.config/opencode/plugins/yolo-openai-auth.js`, `internal/openauthclient/opencode.go` |
| User config keys | `providers` (merged-scope — **except credential-routing fields**; variants under `providers.<id>.variants.<v>`), `active_provider` (user-scope-only; legacy JSONC spellings `profiles` and `profile` are read during the migration window; `use_profiles` and `agent_profiles` are refused by name) | `internal/config` |
| Provider credential-routing scope | Every provider field that decides where a credential goes is **USER-SCOPE ONLY**: a workspace config carrying one is a fatal config error naming the field and the user config. The address, `endpoints.<protocol>.base_url`, since 2026-09-17 ([`OQ-LM3`](#oq-lm3)). Since 2026-09-28 ([OQ-NC6](../plans/notch-convergence.md#7-decision-ledger), the field list [NC-D63](../plans/notch-convergence.md#NC-D63)) also the rest of `endpoints` in any form (a protocol with no URL, a `wire_api`, a null removing an endpoint or the map), `api_key_env_name` (a value re-points the claim, a null unclaims the key so every process receives it), and a null provider or null `providers`, which remove claims. Since 2026-09-29 also `platform`, which decides which agents a pack's credential pointer reaches ([PP-D7](#PP-D7)). Since 2026-11-10 also `inherits` (`""` included), which can change `platform` and `endpoints` ([PI-D5](#PI-D5)). `models`, `options`, `region` and `capabilities` still merge from either scope, a `region` only as one DNS label ([a region is a host-name part](#a-region-is-a-host-name-part)). The reason is the workspace file is AGENT-EDITABLE, and these fields decide where a credential and the inference behind it go. The entry-level `base_url` shorthand is refused at any scope | `internal/config/validateproviders.go` (`validateProviderCredentialScope`, `validateProviderRegion`) |
| Missing-provider hatch | `YOLO_ALLOW_MISSING_PROVIDERS=1`, for the credential and the region preflights | `internal/paths` |
| Provider inheritance | `inherits = "<parent>"` (or `""` / `null` to opt out), one level only, user-scope only; copies everything from the parent's finished composed entry except `api_key_env_name`, `name`, `alias`, `variants` and `inherits`, stripped from every composed entry; shipped `bedrock-key` inherits `bedrock` | `internal/packload/providerinherits.go`, `internal/packdecl/contributes.go`, `internal/config/validateproviders.go`, `internal/cli/run/unknownlaunchenv.go`, `packs/bedrock/pack.toml` |
| Provider platform | `platform`, one token, open vocabulary; `aws-bedrock` is the one value read today (the claude, codex, opencode and pi derives, aws-auth's gate, the region preflight); a derive reads the selected provider's as `ctx.selected_platform` | `packdecl.PlatformProblem`, `luahook` (`selectedPlatform`) |
| The shipped Bedrock provider | `bedrock` in the bedrock pack: `"platform": "aws-bedrock"`, no endpoints, no region, no options, the five AWS credential names under `api_key_env_name`, plus `bedrock-key` claiming the Bedrock API key and the static key pair; selected explicitly (no agent pack needs it since `e32bfe427`), needing `aws-auth` unconditionally and `wire-bridge` when `copilot` or `oh-omp` is selected ([BR-D27](#BR-D27)) | `packs/bedrock/pack.toml` |
| The Bedrock model list | none ships ([MM-D32](../design/model-lists-and-pickers.md#MM-D32), 2026-10-05, withdrawing [BR-D19](#BR-D19)'s three entries): each agent starts on its own Bedrock default; a pack's `models` contribution or the user's `providers.bedrock.models` supplies one | `packs/bedrock/pack.toml`, `packs/bedrock/README.md` |
| copilot's Bedrock start model | `openai.gpt-oss-120b-1:0`, through the bridge, when no profile and no list names one ([MM-D34](../design/model-lists-and-pickers.md#MM-D34)) | `packs/copilot/derive.lua` (`bedrockStartModel`) |
| Model vendor | `vendor`, one lowercase token (`[a-z0-9][a-z0-9._-]*`), in a pack's `model_options.<alias>` or a user's object-form `models.<alias>`; an entry with none is offered to every agent | `packdecl.ValidModelVendor`, `config.validateModelEntry`, `packload.flattenModelFacts` |
| Per-model OpenRouter routing | `openrouter_routing`, an object sent verbatim as OpenRouter's request `provider` field, and `base`, the pi catalog model id a variant row inherits its facts from. Declared on a user's object-form `models.<alias>`; `openrouter_routing` also in a top-level `model_facts` entry, which every alias whose merged facts' `extends` names it inherits (a pack's `model_options.<alias>.extends` included) and a route's own object replaces whole. Both lower into the composed entry (`openrouter_routing` into the sibling `model_routing.<alias>`, `base` into `model_options.<alias>.base`) and reach pi through the `pi/model-lists` registration, whose extension lowers the routing into `compat.openRouterRouting`; with no `only` nothing refuses a model off the list ([OQ-MM3](../design/model-lists-and-pickers.md#OQ-MM3)) | `config.validateModelEntry`, `packload.liftModelFacts` (`laySharedRouting`), `packs/pi/derive.lua` (`model-lists`), `packs/pi/home/.pi/agent/extensions/yolo-model-lists.js` (`definition`); [§Per-model OpenRouter routing](#per-model-openrouter-routing) |
| Model fact tombstones and shared facts | A model fact written as `null` (a user's object-form `models.<alias>`, a pack's `model_options.<alias>`, a `model_facts` entry) lowers as a null and reaches each derive as `ctx.tombstone`; `extends` lays the named top-level `model_facts` entry under the alias's own facts and records it once as the entry's `model_shared.<name>`. pi leaves a tombstoned field out of a `models.json` row, names it in a menu row's `tombstones`, and writes `sharedModels`/`extends` only when its pack declares `reads_shared_models` | `config.validateModelFacts`, `packload.liftModelFacts` (`WithModelFacts`), `luahook.markModelFactTombstones`, `packdecl.Contribution.ReadsSharedModels`, `packs/pi/derive.lua` (`piShareRow`), `packs/pi/home/.pi/agent/extensions/yolo-model-lists.js` (`definition`, `withCatalog`); [the paragraph above](#per-model-openrouter-routing) |
| Makers each Bedrock client calls | claude `anthropic`; codex `openai`; opencode and pi every maker | `packs/{claude,codex,opencode,pi}/derive.lua` (`callableModels`) |
| Bedrock built-in provider ids | codex `amazon-bedrock-runtime`; opencode `amazon-bedrock`; pi `amazon-bedrock` | `packs/{codex,opencode,pi}/derive.lua` |
| The bridge-forcing Bedrock profile | `bedrock-bridge` = `{provider: bedrock, via: wire-bridge}` | `packs/bedrock/pack.toml` |
| Region requirement | a provider's `region_env_name` beside its `platform` (pack manifests only), a requirement of every provider of that platform; the bedrock pack's `bedrock` declares `AWS_REGION`, `AWS_DEFAULT_REGION` for `aws-bedrock`; a program's `platform_regions` narrows the list for that agent alone, and packs/opencode's lists `AWS_REGION` | `packs/bedrock/pack.toml`, `packload.ProviderRegionGaps` |
| Region file | a provider's `region_file` `{path, path_env_name, profile_env_name, default_profile, profile_section, key}` beside `region_env_name` (pack manifests only); the bedrock pack's: `.aws/config`, `AWS_CONFIG_FILE`, `AWS_PROFILE`, `default`, `profile {profile}`, `region`; an `env` contribution's `region_profile_setting` beside `served_by` and a `platform` gate, and aws-auth's pointer's is `profile`; delivered in the agent's first region variable, disclosed as `Region: …` | `packs/bedrock/pack.toml`, `packs/aws-auth/pack.toml`, `packload` (`regionfill.go`) |
| Kinds that take the `profile` modifier | `env`, `config-overlay` — refused on every other kind; no shipped pack uses it | `packdecl` `validateContribution` |
| Kinds that take the `platform` gate | `env` — one gate per contribution, `profile` or `platform`; `platform` on `provider` is the declaration | `packdecl` `validateContribution` |
| Platform switches | a `program`'s `platform_switches` `[{platform, surface, pointer}]`; claude's: `aws-bedrock`, `claude/settings`, `/env/CLAUDE_CODE_USE_BEDROCK`; on when `true`, `1`, `yes` or `on` | `packs/claude/pack.toml`, `packload.PlatformSwitchConflicts`, `entrypoint.notePlatformSwitchesOn` |
| Provider keys | a pack's top-level `provider_keys` `{<bin>: [{surface, pointer, platform?, matches?}]}`, plus every platform switch of that program; at a jail a captured value at one is dropped (a `matches` key only for a matching value while off its `platform`), the host layer's value is left out, and a capture refuses an edit at an unconditional one | `packs/claude/pack.toml`, `agentcfg.dropProviderKeys`, `agentcfg.DropHostProviderKeys`, `entrypoint.providerKeyLeaves`, `cli.captureProviderKeys` |
| Provider variables | a pack's top-level `provider_env` `{<bin>: {surface, pointer}}`; claude's: `claude/settings`, `/env`; the provider keys directly under it, made the selection's by every launcher; in a jail written to `~/.config/yolo-agent-env/provider-keys/<agent>.sh` | `packdecl.Manifest.ProviderEnv`, `packload.CredentialScope.ProviderEnv`, `run.providerEnvFileContent`, `hostComposition.environ` |
| Profile flag grammar | `-p` / `--profile`: a bare name or comma list, or `cli=name` pairs (comma-separated, a bare name after a pair continuing that CLI's list, repeatable), on every notch; at `yolo host` / `yolo host env` a pair may name only the one command composed | `config.ParseProfileFlag`, through `parseProfileValue` (`applyProfileValue` on the run path, `hostProfileFor` at the host) |
| Profile disclosure line | `Profile <name>: declared by <packs, or your config's profiles>; <agent> → provider "<p>", <route>; …`, then one `Warning: profile "<name>" reaches nothing for …` line naming every agent the selection reaches nothing for (agents sharing one reason get that reason once and one next step, `ProfileDisclosureInput.DeselectAll`), and one `Warning: profile "<name>" delivers …` line per agent it delivers no credential to | `packload.ProfileDisclosures`; printed by `run.noteUseProfiles` and `hostComposition.profileLines` |
| Conventional tier aliases | `default`, `fast`, `balanced`, `frontier`; a missing one warns at boot as `pack derive for <agent>: provider "<name>" declares no "<alias>" model alias …`, and only when a derive asks `yolo.model_for` for it | `luahook.ConventionalModelAliases`, `luahook.MissingTierAliasNote` |
| pi-subagents' block | `subagents.defaultProvider`, `subagents.defaultModel` (`<provider>/<id>`, deleted when no default resolves), `subagents.modelScope` `{enforce: true, strict: true, allow}` (the configured ids under an `only` and on `openai-codex`, else `<provider>/*`), in `~/.pi/agent/settings.json` whenever a pi profile selects `openai-codex`, a provider pi can reach, or a Bedrock provider on pi's own client (then `amazon-bedrock`) | `packs/pi/derive.lua` (`piSubagents`) |
| zai model IDs | `glm-4.6`, `glm-5.3`, `glm-5.3-flash`; the default is `glm-5.3`. These are wire-true IDs; Claude alone appends `[1m]` when `context_window` ≥ 1000000. | `packs/zai/pack.toml` |
| zai Coding Plan OpenAI endpoint | `https://api.z.ai/api/coding/paas/v4` (`openai-chat-completions`) | `packs/zai/pack.toml` |
| zai provider options | `model: glm-5.3`, `context_window: 1000000`, `api_timeout_ms: 3000000` | `packs/zai/pack.toml` |
| zai credential variable | `ZAI_API_KEY` | `packs/zai/pack.toml` |
| llamacpp endpoints | `anthropic`: `http://localhost:8080`; `openai`: `http://localhost:8080/v1` (`openai-chat-completions`) — a LOCAL inference server (llama.cpp `llama-server`), reached through `network.forward_host_ports` | `packs/llamacpp/pack.toml` |
| llamacpp attribution header | the provider option `attribution_header: "false"`, which claude's derive turns into `CLAUDE_CODE_ATTRIBUTION_HEADER=0` (a profile may set `"true"`); only claude receives it | `packs/llamacpp/pack.toml`, `packs/claude/derive.lua` |
| llamacpp credential | **none.** The provider declares no `api_key_env_name`, so the credential pre-flight requires nothing; each agent's derive supplies its own dummy, which every agent here accepts against a loopback server | `packs/llamacpp/pack.toml` |
| llamacpp model id | `llama` — the `--alias` the recipe tells the server to publish, so one id is true across all agents | `packs/llamacpp/pack.toml`, `packs/llamacpp/README.md` |
| `needs` vocabulary | top-level manifest key — `needs: [{pack, when_bins}]`, conditional pack dependency resolved as a transitive closure at selection (the added pack prints its cause line on the banner); manifests only, never user config | `internal/packdecl/needs.go`, `internal/packload/needs.go` |
| cerebras model aliases | `default: qwen-3.8-27b` — the one alias; `gpt-oss-120b` deliberately absent (hallucinated tool calls have no tier) | `packs/cerebras/pack.toml` |
| cerebras endpoints | `openai`: `https://api.cerebras.ai/v1` (`openai-chat-completions`) — the only endpoint the manifest declares. It hand-wrote an `anthropic` endpoint at the wire bridge's loopback address until 2026-09-18; the bridge's `adapter` contribution declares that address itself now and core composes it into this entry, so the manifest states only Cerebras's own upstream ([`protocol-resolution.md`](protocol-resolution.md)) | `packs/cerebras/pack.toml` |
| cerebras provider options | `model: default`, `context_window: "65536"` (the free-tier window; claude's auto-compact triggers at it, and a paid-tier user overrides to `131072` in their own profile) | `packs/cerebras/pack.toml` |
| cerebras needs | `wire-bridge` when `claude` or `copilot` is selected — the two agents whose derives read an anthropic endpoint (claude directly; copilot by its D-3 preference), so the launch that composes the adapted anthropic address is the one that stages its listener | `packs/cerebras/pack.toml` |
| cerebras credential variable | `CEREBRAS_API_KEY` | `packs/cerebras/pack.toml` |
| OpenRouter endpoints | `openai`: `https://openrouter.ai/api/v1` (`openai-responses`); `anthropic`: `https://openrouter.ai/api` | `packs/openrouter/pack.toml` |
| OpenRouter credential variable | `OPENROUTER_API_KEY` | `packs/openrouter/pack.toml` |
| Kilo endpoints | `openai`: `https://api.kilo.ai/api/gateway` (`openai-chat-completions`) — the only endpoint the manifest declares. Its hand-written `anthropic` loopback endpoint was **eliminated rather than moved** on 2026-09-18: Kilo and cerebras share the bridge's single `openai → anthropic` adaptation now, so the second loopback port Kilo used to name is declared nowhere ([`protocol-resolution.md`](protocol-resolution.md)) | `packs/kilo/pack.toml` |
| Kilo reachability | Claude and Copilot use the wire bridge — through the adapter's composed `anthropic` address, not a Kilo-declared one; Pi uses the direct OpenAI route; OpenCode and `oh-omp` use their built-in Kilo clients; Codex has no documented Responses route and receives no entry | `packs/kilo/pack.toml`, `packs/wire-bridge/pack.toml`, `packs/{claude,codex,pi,opencode,omp,copilot}/derive.lua` |
| Kilo credential variable | `KILO_API_KEY` | `packs/kilo/pack.toml` |
| Gateway model catalogs | Neither gateway pack declares a model or model default. The user supplies `providers.<gateway>.models`; profiles name an alias with their `model` option. | `packs/{openrouter,kilo}/pack.toml` |
| The `codex` profile | `codex-auth`'s `openai-codex` provider with `alias = "codex"`, `pinned_endpoint = true`, and `formerly.packs = ["openai-auth"]`; `codex` needs it, and you may select `codex-auth` without `codex` | `packs/codex-auth/pack.toml` |
| The `claude` and `copilot` profiles | `claude-auth` (`anthropic`, `alias = "claude"`, `pinned_endpoint = true`, `claude-oauth-broker`) needed by `claude`; `copilot-auth` (`github-copilot`, `alias = "copilot"`, `pinned_endpoint = true`, `copilot-auth-broker`, `needs = [{ pack = "wire-bridge", when_bins = ["pi"] }]`, `formerly = { packs = ["github-copilot"], providers = { github-copilot = "copilot" } }`) needed by `copilot`; each selectable without its vendor agent | `packs/claude-auth/pack.toml`, `packs/copilot-auth/pack.toml` |
| Former-name record (`formerly`) | top-level manifest key `formerly = { packs = [...], providers = { <old> = <new> } }` (legacy `profiles` still read); refused naming the new name, never aliased | `internal/packdecl/formerly.go`, `internal/packload/profiles.go`, `internal/config/packs.go` |
| Pinned provider endpoint (`pinned_endpoint`) | boolean on a pack's provider entry; refuses any user-layer `base_url` add or change, allowing removal | `internal/packdecl/contributes.go`, `internal/packload/providers.go` (`PinnedEndpointRefusal`) |
| copilot BYOK variables | `COPILOT_PROVIDER_BASE_URL`, `COPILOT_PROVIDER_TYPE`, `COPILOT_PROVIDER_WIRE_API`, `COPILOT_MODEL`, `COPILOT_PROVIDER_API_KEY`, `COPILOT_PROVIDER_MAX_PROMPT_TOKENS` | `packs/copilot/derive.lua` |
| copilot's placeholder credential | `local`, for a loopback base URL with no key, and for a bridge-served endpoint whose own credential is unhydrated | `packs/copilot/derive.lua` |
| oh-omp program | executable `oh-omp`, npm package `@oh-labs/oh-omp@0.15.3` | `packs/omp/pack.toml` |
| oh-omp model catalog | `~/.oh-omp/agent/models.yml`, codec `yaml`; its scope file `~/.oh-omp/agent/config.yml` | `packs/omp/pack.toml` |
| oh-omp workspace state | `.oh-omp` | `packs/omp/pack.toml` |
