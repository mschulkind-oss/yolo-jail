---
title: "A provider an agent already has: who may select it, and what a model is called"
date: 2026-12-02
status: accepted
stage: BUILT
next: "Graduate into docs/reference/providers.md after live verification"
tags: [providers, profiles, models, built-in-providers, display-names, packs]
summary: "Two questions the 2026-10-05 built-in-provider ruling opened, now built. BuiltInProviderFor is wired into refuseUnspeakableProvider and profileReach (PR-D1, OQ-PR4); null/\"off\" plans are removed in favor of built_in_providers.unserved startup refusal (OQ-PR3, PR-D2); display names ride built-in provider list/override channels on pi (keep_catalog) and opencode without models_only or routing (OQ-MN2); and docs/reference/providers.md states the normative built-in rule once (OQ-PR5)."
vantage:
  status-chip: true
---

# A provider an agent already has: who may select it, and what a model is called

**Status:** 2026-12-02 (originally 2026-10-12). Every ruling and designer decision
([OQ-PR1](#9-decision-ledger)–[OQ-PR5](#9-decision-ledger),
[OQ-MN1](#9-decision-ledger)–[OQ-MN4](#9-decision-ledger), [PR-D1](#PR-D1), [PR-D2](#PR-D2)) is
**built**. **MEASURED:** unit tests across `internal/packdecl` (`TestBuiltInProvidersIsAProgramsFact`,
`TestBuiltInProvidersIsRefusedWhereNothingCouldReadIt`,
`TestGroupedBuiltInProviderUnservedPreservesLegacyAccessorAndRefusesOffPlan`,
`TestEncodeTOMLWritesGroupedDefaultsUnwritten`), `internal/packload`
(`TestAProfileOnAnUnservedBuiltInProviderRefusesAtStartup`,
`TestATableAbsentBuiltInProviderPassesGateAndDisclosesCredentialGap`,
`TestBuiltInProviderPublicReadersDistinguishDefaultNamedUnservedAndAbsent`,
`TestGroupedBuiltInProviderUnservedUsesProductionReachabilityGate`,
`TestCodexAndPiWithoutTheirProviderStillCompose`,
`TestAJailRefusesAUserProfileWhoseProviderItLacks`), and `internal/entrypoint`
(`TestDisplayNameRidesBuiltInProviderListWithoutModelsOnlyOrRouting`). **UNMEASURED:** live agent
picker sessions on a table-absent built-in provider or display-name-only override.

> **In short.** The 2026-10-05 [OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger) ruling made yolo write no
> model entry over any provider an agent has built in. The derives, the launch profile line and the
> via gate were all built to honor it; the provider-table gate that every launch reduces through was
> not. So a profile naming one of pi's 43 built-in providers — or omp's 49, or opencode's 225 — is
> refused before any of them runs. The same seam leaves a friendly model name with nowhere to live
> when the model comes from the agent's own catalog.

**Why it matters.** [OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger)'s ruling says a profile whose plan
needs another address selects *the agent's own provider for that plan*. Today that promise holds
only for built-in names a pack or user config also declares in the provider table. A name the agent
has and no selected pack ships — pi's `groq` is an example, and `packs/meta-provider` exists only as
a name-only workaround for pi's `meta` — cannot be reached by a profile alone, and the refusal is
the wrong sentence: it says the provider is unavailable, when the provider is right there in the
agent.

**The shape.** [§1](#1-one-seam-two-mechanisms) states the ruling and the seam. [§2](#2-topic-a-the-provider-table-gate-does-not-know) and
[§3](#3-topic-a-the-consequence-of-closing-it) are the reachability topic; [§4](#4-topic-b-what-already-exists-for-a-model-name)
and [§5](#5-topic-b-where-a-name-has-nowhere-to-live) the naming topic. Questions are in
[§8](#8-open-questions); [§7](#7-amendments-and-what-is-merely-relied-on) says which existing
rulings each topic would amend.

**Cost.** Nothing here is free. Letting the gate admit every built-in name makes 322 names
selectable across four agents at once ([§3](#3-topic-a-the-consequence-of-closing-it)), and moves
some failures from launch time to the first request. A name that can attach to a model no row
describes needs a home the current composed-table shape does not have ([§5](#5-topic-b-where-a-name-has-nowhere-to-live)).

**Start at [§1](#1-one-seam-two-mechanisms)** — the seam. Both topics fall out of it.

**Needs your ruling:** **None.** Every question is settled in [§9](#9-decision-ledger);
[PR-D1](#PR-D1) ([OQ-PR6](#OQ-PR6)) and [PR-D2](#PR-D2) ([OQ-PR7](#OQ-PR7)) are designer decisions
that the owner may overturn.

**Reads with:** [`pi-codex-provider-shadowing.md`](pi-codex-provider-shadowing.md) (the ruling this
doc develops — its [OQ-4](pi-codex-provider-shadowing.md#OQ-4) is now settled as designer decision
[BI-D15](pi-codex-provider-shadowing.md#BI-D15), adjacent to [§5](#5-topic-b-where-a-name-has-nowhere-to-live)),
[`../reference/providers.md#enabling-providers-subscription-packs-vendor-agents-and-the-long-tail`](../reference/providers.md#enabling-providers-subscription-packs-vendor-agents-and-the-long-tail) (provider enablement, ruled and built 2026-10-29: establishes that selecting a provider still requires a pack or user declaration, and an undeclared built-in name refuses with the declaration typed out, [OQ-PE4](../reference/providers.md#OQ-PE4)),
[`model-lists-and-pickers.md`](model-lists-and-pickers.md) (the aliases and display names this doc
builds on), and [`../reference/providers.md`](../reference/providers.md) (the
provider and profile reference).

---

## 1. One seam, two mechanisms

[OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger) was ruled 2026-10-05, the broad reading, and built as
[BI-D1](pi-codex-provider-shadowing.md#BI-D1) to [BI-D12](pi-codex-provider-shadowing.md#BI-D12). In
the maintainer's words it settled three things:

- each agent pack declares the **names** of its built-in providers, "since core knows no agent:
  yolo keeps names, never models";
- yolo writes **no model entry** over one, so the agent runs it on its own client and model list;
- where a profile's plan needs a different address, yolo selects **the agent's own provider for that
  plan** when it has one, "and the launch says when it has none".

The declaration is `built_in_providers` on a program pack: `names`, `plans` (a yolo provider mapped
to the agent's own provider for that plan), and `yolo_lists` for a provider the agent runs on its
own client but on yolo's list
([`internal/packdecl/builtinproviders.go`](../../internal/packdecl/builtinproviders.go) lines
[18–43](../../internal/packdecl/builtinproviders.go#L18-L43); pi's list and its `yolo_lists` are
[`packs/pi/pack.toml`](../../packs/pi/pack.toml) lines
[67–114](../../packs/pi/pack.toml#L67-L114)). The built declaration still permits a `null` (`"off"` in TOML) plan; the
review **removed it** on 2026-10-12 ([OQ-PR3](#9-decision-ledger)), so every `plans` entry must
resolve to a concrete provider. Under designer decision [PR-D2](#PR-D2) ([OQ-PR7](#OQ-PR7),
2026-12-02, reversible by the owner), the mismatch `null` used to express — an agent has a built-in
provider of that name for one plan and none for yolo's plan — is declared in a separate
`built_in_providers.unserved` string list (disjoint from `plans` keys and `yolo_lists`; zero shipped
packs populate it today) and **refuses the profile at startup** in `refuseUnspeakableProvider`,
rather than launching with a warning as [BI-D7](pi-codex-provider-shadowing.md#BI-D7) did.

Three readers were built downstream of composition:

| Reader | What it does | Where |
| :--- | :--- | :--- |
| the agent's own derive | writes no catalog row for a built-in name; selects the agent's own id for a plan | `piOwn` [`packs/pi/derive.lua`](../../packs/pi/derive.lua#L545), `opencodeOwn` [`packs/opencode/derive.lua`](../../packs/opencode/derive.lua#L58), `ompOwn` [`packs/omp/derive.lua`](../../packs/omp/derive.lua#L82), `codexOwn` [`packs/codex/derive.lua`](../../packs/codex/derive.lua#L299) |
| the launch's profile line | prints "through its own `<id>` client, with its own model list" | `profileReach` [`internal/packload/profiledisclosure.go`](../../internal/packload/profiledisclosure.go) lines [332](../../internal/packload/profiledisclosure.go#L332), [341](../../internal/packload/profiledisclosure.go#L341) |
| the via gate | says a via row repoints nothing, and why, with the way to route it anyway | [`internal/wirebridged/launchrefusal.go`](../../internal/wirebridged/launchrefusal.go#L117) |

And a fourth reader was not: **the provider-table gate**. `refuseUnspeakableProvider` asks whether
the composed table holds the selected provider, and on "no" calls `missingProvider`, which refuses
([`internal/packload/protocolresolution.go`](../../internal/packload/protocolresolution.go) lines
[614](../../internal/packload/protocolresolution.go#L614), [624–625](../../internal/packload/protocolresolution.go#L624-L625),
[241](../../internal/packload/protocolresolution.go#L241)). It never calls `BuiltInProviderFor`
([`internal/packload/builtinproviders.go`](../../internal/packload/builtinproviders.go#L69)). The
gate runs above the derive, in the one runner both notches reduce through — for both the primary
profile ([`internal/packload/deriveenv.go:143`](../../internal/packload/deriveenv.go#L143)) and
active-set entries ([`:342`](../../internal/packload/deriveenv.go#L342)) — so the derive's own
handling never gets to run.

**The seam, in one sentence.** Four mechanisms answer "what is a provider an agent has built in?";
three read the declaration, and the fourth answers from the composed table alone.

---

## 2. Topic A: the provider-table gate does not know

**Walk it with pi's `groq` (or `meta` without `meta-provider`).** `groq` and `meta` are both in
pi's `built_in_providers.names` ([`packs/pi/pack.toml`](../../packs/pi/pack.toml#L67-L113)). No pack
yolo ships declares `groq` — the shipped provider set is `anthropic` ([`packs/claude-auth`](../../packs/claude-auth/pack.toml)),
`bedrock` and `bedrock-key` ([`packs/bedrock`](../../packs/bedrock/pack.toml)), `cerebras`,
`github-copilot` ([`packs/copilot-auth`](../../packs/copilot-auth/pack.toml)), `kilo`, `llamacpp`,
`meta` ([`packs/meta-provider`](../../packs/meta-provider/pack.toml), shipped explicitly as a
name-only `[providers.meta]` workaround until this gate is closed), `openai-codex`
([`packs/codex-auth`](../../packs/codex-auth/pack.toml)), `openrouter` and `zai`
(`rg '^\[providers\.' packs/*/pack.toml`). So a launch with a declared profile selecting `groq` for
pi (without also declaring a redundant `providers.groq` entry) composes a table that does not hold
it, and:

1. config validation passes — a profile's `provider` is checked for shape, not existence
   ([`internal/config/profiles.go`](../../internal/config/profiles.go) lines
   [119](../../internal/config/profiles.go#L119), [144](../../internal/config/profiles.go#L144));
2. the gate refuses, before any derive runs ([`deriveenv.go:143`](../../internal/packload/deriveenv.go#L143));
3. the refusal is `MissingProviderError`'s default wording: "Choose a profile that uses a provider
   supplied by your selected packs, or declare this provider in `providers` in your user config"
   ([`protocolresolution.go:208`](../../internal/packload/protocolresolution.go#L208),
   constructed at [:241](../../internal/packload/protocolresolution.go#L241)).

That sentence is false for pi, and the fix it names — "declare this provider in `providers`" — is
the exact boilerplate `packs/meta-provider/pack.toml` exists to work around.

**Interaction with [provider enablement](../reference/providers.md#enabling-providers-subscription-packs-vendor-agents-and-the-long-tail) (ruled and built 2026-10-29).**
An *undeclared* selection (such as `-p pi=groq` with neither a pack nor a user declaration) is
refused earlier by `UndeclaredProfileHelp`
([`internal/packload/profiles.go:518`](../../internal/packload/profiles.go#L518)), which types out
the user declaration ([OQ-PE4](../reference/providers.md#OQ-PE4)). That ruling keeps mandatory
declaration intact: `built_in_providers` does not implicitly declare profiles. The gate here
(`refuseUnspeakableProvider`) is downstream of declaration — it runs when a profile IS declared
(for instance a pack profile or legacy `profiles` entry naming a built-in provider) and the
composed `providers` table has no entry for that name.

> [!WARNING]
> **Only one reader handles a table-absent built-in name, not two.** `profileReach` warns "this
> launch's provider table does not hold it" and **returns** at
> [`profiledisclosure.go:318`](../../internal/packload/profiledisclosure.go#L318), so its built-in
> branch at [:332](../../internal/packload/profiledisclosure.go#L332) is only ever reached for a
> built-in name the table *does* hold. Only the derive would handle a table-absent name — and the
> gate refuses before the derive runs. So closing this is not making the gate agree with two working
> readers; it is making the gate and the launch line agree with the derive, and giving the launch
> line a branch it does not have.

**Ruled 2026-10-12 — the gate reads the declaration ([OQ-PR1](#9-decision-ledger)); settled
2026-12-02 — plain reachability is enough ([PR-D1](#PR-D1), designer decision reversible by the
owner).** A built-in name resolves even when the composed table lacks it, exactly as the derive
already assumes. This is not "should yolo auto-detect providers" — nothing is discovered. The
agent's pack declares the names; core reads a declaration, which is the whole design of
[BI-D1](pi-codex-provider-shadowing.md#BI-D1). In `refuseUnspeakableProvider`, any name in
`built_in_providers.unserved` refuses at startup ([PR-D2](#PR-D2)); any other name in
`built_in_providers.names` or `built_in_providers.plans` passes the gate without requiring a
composed `providers` table entry or a second per-plan check ([PR-D1](#PR-D1)). Matching that,
`profileReach` ([`profiledisclosure.go:318`](../../internal/packload/profiledisclosure.go#L318))
checks `BuiltInProviderFor` before returning on `entry == nil`, so a table-absent built-in name
reaches the built-in disclosure branch and prints the routing + credential-gap line
([OQ-PR4](#9-decision-ledger)).

---

## 3. Topic A: the consequence of closing it

**Every built-in name becomes selectable at once.** Under [BI-D2](pi-codex-provider-shadowing.md#BI-D2)
each pack lists every provider id its agent's code registers: pi 43, omp 49, opencode 225, codex 5
([`packs/pi/pack.toml`](../../packs/pi/pack.toml),
[`packs/omp/pack.toml`](../../packs/omp/pack.toml),
[`packs/opencode/pack.toml`](../../packs/opencode/pack.toml),
[`packs/codex/pack.toml`](../../packs/codex/pack.toml)). A gate that admits a built-in name
makes all 322 selectable, across four agents, in one change.

**It is agent-relative, and stays so.** The set an agent can reach is exactly what its SELECTED
packs declare — its `built_in_providers` names, plus the providers the composed table holds. There
is no second detection list to maintain, and nothing is auto-detected. pi reaches `meta` through
its own client; claude cannot reach `meta` at all without an endpoint and a credential — and claude
declares no `built_in_providers` ([`packs/claude/pack.toml`](../../packs/claude/pack.toml) has none)
— so a profile naming `meta` for claude is **a fatal error at startup**, a launch refusal, not a
warning. The rule is per (agent, provider, plan), which is exactly what the declaration holds.

**The reader count is already wrong before this doc.** Two lists disagree about how many readers the
declaration has:
[BI-D3](pi-codex-provider-shadowing.md#BI-D3) names "the boot and `yolo check`, the via-pointer scan,
and the env derive"; [§6.5](pi-codex-provider-shadowing.md#65-what-the-build-decided) names "every
derive's `ctx.built_in_providers`, the launch's profile line, and the agent's environment". Neither names the via gate's own read at
[`launchrefusal.go:117`](../../internal/wirebridged/launchrefusal.go#L117), nor the later readers
added in [`modelreferences.go:70`](../../internal/packload/modelreferences.go#L70),
[`protocolresolution.go:381`](../../internal/packload/protocolresolution.go#L381)
(`agentConsumesProvider`) and [`modellists.go:147`](../../internal/cli/check/modellists.go#L147).
Adding the protocol gate makes the stale "three ways" count further out of date. **This doc amends
[BI-D3](pi-codex-provider-shadowing.md#BI-D3)** to state one reader set, containing every core read,
rather than two lists that each claim three.

**Residual risk, stated plainly.** An endpoint-less built-in selected for an agent that cannot
actually reach it moves from a launch-time refusal to a **runtime auth failure**. Today, a profile
naming a provider the agent has but cannot use stops the launch. Afterward it starts the agent, and
the first request fails — for pi's `meta`, an authentication error the agent prints inside the
session, not a refusal yolo owns. The review settled which layer owns it ([OQ-PR4](#9-decision-ledger)):
the launch line. Three things follow:

- **the launch line owns it.** It must say an endpoint-less built-in is a **routing** statement, not
  an availability one: that nothing this launch configures delivers a credential to it, naming the
  login or variable the agent's own client reads. `profileReach`'s built-in branch
  ([`profiledisclosure.go:332`](../../internal/packload/profiledisclosure.go#L332), route at
  [:341](../../internal/packload/profiledisclosure.go#L341)) returns before the credential half, so
  it says the route and not whether a credential reaches it — unlike the catalogued-provider path,
  whose credential warning runs at
  [`profiledisclosure.go:394`](../../internal/packload/profiledisclosure.go#L394);
- [R3](pi-codex-provider-shadowing.md#8-risks-and-invariants) changes shape: under
  [OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger) a stale list costs only a collision with a provider of
  that name, but a gate that reads the list makes staleness decide **selectability** — a provider an
  agent added, not yet in its pack's list, would be refused. **This doc amends
  [R3](pi-codex-provider-shadowing.md#8-risks-and-invariants)** to say so;
- **ruled out ([OQ-PR4](#9-decision-ledger)):** an arm this doc does not propose — refusing at
  launch an endpoint-less built-in the launch cannot find a credential for. It would need a
  per-agent map from a built-in name to the credential it reads, which yolo does not have and
  [BI-D1](pi-codex-provider-shadowing.md#BI-D1) deliberately keeps out of core ("yolo keeps names").

---

## 4. Topic B: what already exists for a model name

Naming a model is not a new mechanism. Five facts are already in the tree, and the naming gap is
where the sixth would go.

| Fact | What it is | Where |
| :--- | :--- | :--- |
| Alias | a resolution key: `models` maps an alias to a wire id. The alias is what a profile's `model` may name | [`internal/packdecl/models.go`](../../internal/packdecl/models.go#L4), [ML-D1](model-lists-and-pickers.md#ML-D1), [§7.1](model-lists-and-pickers.md#71-the-kind) |
| Display name (pack) | `ModelEntry.Name` — "the display name a picker shows; absent, the agent shows its own catalog's name for the id" | [`internal/packdecl/models.go`](../../internal/packdecl/models.go) lines [35](../../internal/packdecl/models.go#L35), [47–49](../../internal/packdecl/models.go#L47-L49) |
| Display name (user) | the object form `providers.<name>.models.<alias>.name`, closed field set | [`internal/config/providerschema.go:8`](../../internal/config/providerschema.go#L8) (`knownModelKeys`), [`internal/config/validateproviders.go:215`](../../internal/config/validateproviders.go#L215) (`validateModelEntry`) |
| The composed shape | object-form facts lower into `model_options.<alias>`, the flat map every derive reads | `liftModelFacts` [`internal/packload/providers.go`](../../internal/packload/providers.go#L601) |
| The rule | a row's display name is the entry's own `name` fact, else absent so the agent's catalog name shows — **never the yolo alias** | [MM-D7](model-lists-and-pickers.md#MM-D7) |

**The `models` kind is not a catalog and does not need one.** It "SHAPES a provider's model list
without owning the provider", and it may name **any** provider
([`internal/packdecl/models.go`](../../internal/packdecl/models.go#L4)). That is the pack-side
surface, and it is why the maintainer's "no model catalog in core" constraint is already satisfied:
a name is declared on a provider entry, by a user or a pack, and core only shape-checks it
([`internal/config/validateproviders.go:215`](../../internal/config/validateproviders.go#L215)).

**The visible field is each agent's own.** Where a row is written, the name lands as:

| Agent | Field | Where |
| :--- | :--- | :--- |
| pi | `models[].name` in the `models.json` row / registration | [`packs/pi/derive.lua:893`](../../packs/pi/derive.lua#L893) |
| opencode | `provider.<id>.models.<id>.name` | [`packs/opencode/derive.lua:691`](../../packs/opencode/derive.lua#L691) |
| oh-omp | the `models.yml` row's `name` | [`packs/omp/derive.lua:149`](../../packs/omp/derive.lua#L149) |
| codex | `display_name` in `model_catalog_json` | `model_menu.name` [`packs/codex/pack.toml`](../../packs/codex/pack.toml), applied [`internal/modelmenu/modelmenu.go:114-116`](../../internal/modelmenu/modelmenu.go#L114-L116) |
| claude | `modelPicker.options[].label` | [`packs/claude/derive.lua:916`](../../packs/claude/derive.lua#L916) |

**Can a user name a model today? Yes — for a provider whose row is written.** The surface is the
user's own `providers.<name>.models.<alias>` object form with `name`
([`providerschema.go:8`](../../internal/config/providerschema.go#L8), accepted by
[`internal/config/validateproviders.go:215`](../../internal/config/validateproviders.go#L215) and lowered by
[`liftModelFacts`](../../internal/packload/providers.go#L601)). The `kind: "models"` contribution is
pack-only — it is a pack manifest field, not a user config key. So the *ability* exists; what does
not is a name for a model whose provider yolo writes no row for. That is [§5](#5-topic-b-where-a-name-has-nowhere-to-live).

---

## 5. Topic B: where a name has nowhere to live

The root cause is [§1](#1-one-seam-two-mechanisms)'s: **a built-in provider gets no catalog row**, so
there is nothing for a `name` to attach to. pi's `models` derive skips the whole row for a built-in
name ([`packs/pi/derive.lua:840`](../../packs/pi/derive.lua#L840)), and `modelDisplayName`
([`packs/pi/derive.lua:485`](../../packs/pi/derive.lua#L485)) is only called from inside the row
builder. A user's `providers.openrouter.models.<id>.name` on pi therefore composes into the table and
is then **dropped**, because pi's own `openrouter` catalog is what shows.

> [!NOTE]
> **The one channel that does reach a built-in provider's list — and why it is not enough.** pi's
> `model-lists` registration *does* run for a built-in provider when the list was narrowed
> (`models_only`) or carries routing/compat facts (`model_routing`, `wire_id`, `strict_tools`, or
> `base`): [`packs/pi/derive.lua:1825`](../../packs/pi/derive.lua#L1825) takes `own ~= false` and
> `type(own) == "table"` as usable, and the registration is gated on
> `prov.models_only == true or hasRouting` at
> [`packs/pi/derive.lua:1853`](../../packs/pi/derive.lua#L1853), writing `name` from the entry. That
> is the documented path for a user adding facts to pi's built-in `openrouter`, whose
> `openrouter_routing` fact a plain user config may declare. It requires declaring routing or compat
> facts, or narrowing the menu, to carry a name — the wrong price for "call this model something
> nicer in the picker".

**The gap, precisely.** There is no surface on which a name attaches to a model that a built-in
provider's own catalog defines, without also changing the menu by narrowing it or declaring routing.
The maintainer wants the ability for users and for packs ("It could come from an upstream pack"), and
eschews shipping renames of the agent's own catalog. Both are satisfiable only if a name can live
somewhere other than a catalog row.

**Aligned with [BI-D15](pi-codex-provider-shadowing.md#BI-D15) ([OQ-4](pi-codex-provider-shadowing.md#OQ-4)).**
On 2026-12-02, [OQ-4](pi-codex-provider-shadowing.md#OQ-4) was settled as designer decision
[BI-D15](pi-codex-provider-shadowing.md#BI-D15) (option B, reversible by the owner):
[OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger)'s ban applies only to a yolo provider's
catalog/endpoint row under a built-in key and does not forbid pack- or user-declared model lists
delivered through an agent's list/override channel. Paired with the 2026-10-12 naming ruling
([OQ-MN2](#9-decision-ledger)) — **a name may attach to a model the agent's own catalog owns, a
built-in provider's included, and it attaches per ENTRY, not per model id** (so two entries for one
model id with different context windows are named separately) — a display `name` rides each agent's
list/override channel without requiring `models_only` or routing/compat facts (for pi, extending
[`packs/pi/derive.lua:1853`](../../packs/pi/derive.lua#L1853)'s `model-lists` registration gate so
any entry carrying a display `name` triggers registration on its own).

---

## 6. What this does not cover

- **No model catalog in core.** Nothing here asks core to know a model name or an offering. Both
  topics store names a pack or the user declares; core reads a declaration. This is the maintainer's
  constraint and this doc's own.
- **Not a redesign of `providers`/`profiles`.** The provider/profile redesign (now graduated to
  [`providers.md`](../reference/providers.md#the-provider-and-profile-redesign-rulings)) is a sibling;
  this doc uses the surfaces as they exist.
- **Not [OQ-4](pi-codex-provider-shadowing.md#OQ-4).** Whether a list may land on a built-in
  provider is settled there ([BI-D15](pi-codex-provider-shadowing.md#BI-D15)), not reopened here.
- **Not an implementation plan.** No file map, no build order, no mechanism chosen. That material
  belongs to a companion implementation plan now that every question in [§8](#8-open-questions) is
  settled.
- **Not about auto-detection.** The word is refused on purpose: the concept is the **built-in
  provider** ([OQ-PR2](#9-decision-ledger)), the term
  [`pi-codex-provider-shadowing.md`](pi-codex-provider-shadowing.md#terms-in-plain-words) already
  coined. Nothing is discovered. The agent's pack declares; core reads.

---

## 7. Amendments and what is merely relied on

**This doc AMENDS (ruled 2026-10-12, completed by designer decisions 2026-12-02; built 2026-12-02):**

| Ruling | The amendment |
| :--- | :--- |
| [BI-D1](pi-codex-provider-shadowing.md#BI-D1) | the `null` (`"off"` in TOML) plan it defines is removed: every `plans` entry must resolve to a concrete provider ([§1](#1-one-seam-two-mechanisms), [OQ-PR3](#9-decision-ledger)); a pack whose agent has a built-in name for a different plan and none for yolo's declares it in `built_in_providers.unserved`, which refuses at startup ([PR-D2](#PR-D2)); the built declaration and its reference still carry `null` |
| [BI-D3](pi-codex-provider-shadowing.md#BI-D3) | its "three ways" is two disagreeing lists; add the via gate's own read, the protocol gate's ([PR-D1](#PR-D1)), and the remaining core reads (`modelreferences.go`, `agentConsumesProvider`, `check/modellists.go`) as one stated reader set ([§3](#3-topic-a-the-consequence-of-closing-it)) |
| [BI-D7](pi-codex-provider-shadowing.md#BI-D7) | its `null`-plan warning-and-launch goes with the `null` plan ([OQ-PR3](#9-decision-ledger)), replaced by a startup refusal for `built_in_providers.unserved` ([PR-D2](#PR-D2)) |
| [R3](pi-codex-provider-shadowing.md#8-risks-and-invariants) | a stale built-in provider list would also decide **selectability**, not only a collision ([§3](#3-topic-a-the-consequence-of-closing-it)) |
| [MM-D7](model-lists-and-pickers.md#MM-D7) | its reach: a display name currently has a home only where a row is written; naming a built-in provider's own model needs a home that is not a row, per model entry ([§5](#5-topic-b-where-a-name-has-nowhere-to-live), [OQ-MN2](#9-decision-ledger)) |
| [`../reference/providers.md`](../reference/providers.md) | gains one normative statement of the built-in rule, with each mechanism linking to it ([OQ-PR5](#9-decision-ledger)) |

**Merely relied on, unchanged:** [OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger) (the ruling itself),
[BI-D2](pi-codex-provider-shadowing.md#BI-D2),
[BI-D4](pi-codex-provider-shadowing.md#BI-D4) to [BI-D6](pi-codex-provider-shadowing.md#BI-D6),
[BI-D9](pi-codex-provider-shadowing.md#BI-D9) to [BI-D12](pi-codex-provider-shadowing.md#BI-D12),
[BI-D8](pi-codex-provider-shadowing.md#BI-D8) and [BI-D15](pi-codex-provider-shadowing.md#BI-D15) (which hold the naming-adjacent lists),
[ML-D1](model-lists-and-pickers.md#ML-D1), [ML-D6](model-lists-and-pickers.md#ML-D6),
[§7.1](model-lists-and-pickers.md#71-the-kind), [§7.3](model-lists-and-pickers.md#73-two-fields-the-entry-shape-is-missing),
[§14.1](model-lists-and-pickers.md#141-the-table), and [R1](pi-codex-provider-shadowing.md#8-risks-and-invariants)/[R2](pi-codex-provider-shadowing.md#8-risks-and-invariants).

---

## 8. Open Questions

None. Every filed question is settled in the [Decision Ledger](#9-decision-ledger)
([PR-D1](#PR-D1) / [OQ-PR6](#OQ-PR6) and [PR-D2](#PR-D2) / [OQ-PR7](#OQ-PR7) are designer decisions
from 2026-12-02 that the owner may overturn).

---

## 9. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-PR1 | **The provider-table gate reads the declaration.** A built-in name resolves even when the composed table lacks it, exactly as the derive already assumes, so [OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger)'s "selects the agent's own provider" holds for a name no pack ships. Not "auto-detection": the pack declares, core reads. The one reader set this makes is [BI-D3](pi-codex-provider-shadowing.md#BI-D3)'s amendment. Plain reachability without a second per-plan gate is settled by [PR-D1](#PR-D1) ([OQ-PR6](#OQ-PR6)) | 2026-10-12 | [§2](#2-topic-a-the-provider-table-gate-does-not-know) | ✅ `internal/packload/protocolresolution.go` (`refuseUnspeakableProvider`), `TestATableAbsentBuiltInProviderPassesGateAndDisclosesCredentialGap` |
| OQ-PR2 | **The concept is the "built-in provider"**, the term [`pi-codex-provider-shadowing.md`](pi-codex-provider-shadowing.md#terms-in-plain-words) already coined. One agent may have MULTIPLE built-in providers; a built-in provider's credential is either an API key or obtained by the agent itself; sharing an agent-obtained credential across jails is an **accepted gap**, and its absence must not block. That sharing mechanism is BUILT and generic and needs no core code — a pack declares a machine-scope `state` dir plus the `shared_credentials` hook, as [`packs/claude`](../../packs/claude/pack.toml) and [`packs/agy`](../../packs/agy/pack.toml) do ([`internal/entrypoint/packhooks.go`](../../internal/entrypoint/packhooks.go) `HookSharedCredentials`) — so what does not exist is a per-agent **opt-in**: each pack must declare the pair itself, and most, [`packs/muse-code`](../../packs/muse-code/pack.toml) included, do not. It is pack-declared ONLY: no config key expresses it, and a read-write `mounts` element cannot substitute, being refused outside `/ctx/` ([`internal/config/mounts.go`](../../internal/config/mounts.go)). Providers are adopted INCREMENTALLY, one at a time, not all of what an agent supports at once. ⚠ **Amended 2026-10-12 — that hook is not the only route to a shared credential.** A user-SUPPLIED one takes a different, already-built path a pack carries as a NAME, never a value: [`packs/zai`](../../packs/zai/pack.toml) declares a provider whose `api_key_env_name` is `ZAI_API_KEY` (a pack's `kind: "env"` holds static literals only, [`packdecl`](../../internal/packdecl/contributes.go)), and the user supplies the value through `env_sources`, resolved on the HOST ([`internal/config/envsources.go`](../../internal/config/envsources.go)), conventionally at `~/.config/yolo-jail/env` (0600) — at either scope, a workspace unsetting an inherited name as `{"NAME": null}`. WHETHER such a name reaches an agent is decided by a CLAIM, not the hook: [`ScopeCredentials`](../../internal/packload/credentialscope.go) delivers a claimed name only to the agents whose profile selects a claimant, through that agent's own `~/.config/yolo-agent-env/<agent>.sh`, and an unclaimed one to every process ([the credential gate](../reference/providers.md#the-credential-gate) is where that rule and its delivery are stated). The claim is launch-wide and effectively exclusive: a selected pack's provider claims its variable for the whole launch even when no agent selects it, withholding it from every other process — which is why an unclaimed `META_API_KEY` serves the pi agent and the Muse Code CLI at once today, and why a Meta provider declaring one later would lock the Muse CLI out until Muse declares a claimant too. The value lands on the jail's disk (the shared `<workspace>/.yolo/home/yolo-user-env.sh`, 0600, bind-mounted; a claimed one in the agent's own 0600 env file beneath it) and never in `launch.log`, `boot.log`, the terminal or the `podman run` argv, while an INLINE `{"KEY":"value"}` entry additionally lands in `<workspace>/.yolo/config-assembled.json` at 0644, so a dotenv path is the preferred form | 2026-10-12 | [§6](#6-what-this-does-not-cover) | ✅ terminology & existing credential paths |
| OQ-PR3 | **The `null` plan is removed** — a profile must resolve to a concrete plan. This amends [BI-D1](pi-codex-provider-shadowing.md#BI-D1)'s `plans` shape and [BI-D7](pi-codex-provider-shadowing.md#BI-D7)'s launch line; `null` and TOML `"off"` plans are refused in `packdecl` naming `built_in_providers.unserved` ([PR-D2](#PR-D2)) | 2026-10-12 | [§1](#1-one-seam-two-mechanisms) | ✅ `internal/packdecl/builtinproviders.go`, `toml.go`, `tomlencode.go`, `TestGroupedBuiltInProviderUnservedPreservesLegacyAccessorAndRefusesOffPlan` |
| OQ-PR4 | **The launch line owns an endpoint-less built-in, and the refusal does not.** The launch proceeds; the line says the route is the agent's own client and nothing this launch configures delivers a credential, naming the login the agent reads, so failure moves to the first request. A launch-time credential refusal is ruled out: it needs a per-agent name→credential map [BI-D1](pi-codex-provider-shadowing.md#BI-D1) keeps out of core | 2026-10-12 | [§3](#3-topic-a-the-consequence-of-closing-it) | ✅ `internal/packload/profiledisclosure.go` (`profileReach`, `builtInNoCredentialNotice`), `TestATableAbsentBuiltInProviderPassesGateAndDisclosesCredentialGap` |
| OQ-PR5 | **The built-in rule is stated once, normatively, in [`../reference/providers.md`](../reference/providers.md)**, with each mechanism linking to it | 2026-10-12 | [§7](#7-amendments-and-what-is-merely-relied-on) | ✅ `docs/reference/providers.md#a-provider-the-agent-has-built-in`, `docs/reference/pack-system.md#built_in_providers` |
| OQ-MN1 | **`name` is the surface.** No new field; a display name stays a fact on a model entry (`ModelEntry.Name`, `model_options.<alias>.name`) | 2026-10-12 | [§4](#4-topic-b-what-already-exists-for-a-model-name) | ✅ existing `ModelEntry.Name` / `model_options.<alias>.name` |
| OQ-MN2 | **A name may attach to a model the agent's own catalog owns**, a built-in provider's included, and **per ENTRY, not per model id** — two entries for one model id with different context windows are named separately. Paired with [BI-D15](pi-codex-provider-shadowing.md#BI-D15) ([OQ-4](pi-codex-provider-shadowing.md#OQ-4), settled 2026-12-02), a display `name` rides each agent's list/override channel without requiring `models_only` or routing/compat facts | 2026-10-12 | [§5](#5-topic-b-where-a-name-has-nowhere-to-live) | ✅ `packs/pi/derive.lua` (`keep_catalog`), `packs/opencode/derive.lua`, `TestDisplayNameRidesBuiltInProviderListWithoutModelsOnlyOrRouting` |
| OQ-MN3 | **Naming follows the existing layering** ([§7.2](model-lists-and-pickers.md#72-composition-rules), [MM-D11](model-lists-and-pickers.md#MM-D11)): a pack's `models` applies in pack order, then `only`, then the user's `providers.<name>.models` last, and a later name wins. There is no naming-specific precedence | 2026-10-12 | [§4](#4-topic-b-what-already-exists-for-a-model-name) | ✅ existing layering |
| OQ-MN4 | **A name is display-only, never a resolution key.** Only an alias or an id selects ([ML-D6](model-lists-and-pickers.md#ML-D6)) | 2026-10-12 | [§4](#4-topic-b-what-already-exists-for-a-model-name) | ✅ existing resolution |
| <a id="PR-D1"></a><a id="OQ-PR6"></a>**PR-D1 ([OQ-PR6](#OQ-PR6))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — plain reachability is enough; no second per-plan gate.** `refuseUnspeakableProvider` reads `BuiltInProviderFor(packs, agent, selected)`: after refusing any name in `built_in_providers.unserved` ([PR-D2](#PR-D2)), any name in `built_in_providers.names` or `built_in_providers.plans` passes the gate even when the composed `providers` table does not hold it (and without demanding a protocol pairing on endpoints the derive does not use). `profileReach` (`profiledisclosure.go:318`) checks `BuiltInProviderFor` before returning on `entry == nil`, so a table-absent built-in name prints the routing + credential-gap line ([OQ-PR4](#9-decision-ledger)). Once `OQ-PR3` removes `null` plans, every `plans` entry resolves to a concrete `own.ID != ""`, so no separate plan-level gate is needed. **Rejected:** **B** (also add a per-plan gate) — redundant with `OQ-PR3` and a second place for the declaration to be read inconsistently | 2026-12-02 | [§2](#2-topic-a-the-provider-table-gate-does-not-know), [§7](#7-amendments-and-what-is-merely-relied-on) | ✅ `internal/packload/protocolresolution.go`, `internal/packload/profiledisclosure.go`, `TestATableAbsentBuiltInProviderPassesGateAndDisclosesCredentialGap` |
| <a id="PR-D2"></a><a id="OQ-PR7"></a>**PR-D2 ([OQ-PR7](#OQ-PR7))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — refuse the profile at startup when an agent has a built-in provider of that name for a different plan and none for yolo's.** `built_in_providers.plans` holds strictly concrete `ProviderPlan` entries (`null` and TOML `"off"` are removed from schema and validation per `OQ-PR3`), and `BI-D7`'s `null`-plan warning-and-launch is removed. To express a plan mismatch without `null`, `built_in_providers` gains an optional `unserved` (`[]string`) list of yolo provider names (validated non-empty, deduplicated, disjoint from `plans` keys and `yolo_lists`; zero shipped packs populate it today). Selecting an `unserved` name for that agent is a **fatal launch refusal** in `refuseUnspeakableProvider` naming the agent, provider, why (the agent's built-in provider of that name serves a different plan and yolo does not shadow built-in providers), and the next step (`-p <agent>=<name>`, or `-p <agent>=` for none). **Rejected:** **B** (route to the agent's own provider of that name anyway) — silently sends one plan's key/profile to another plan's metered endpoint | 2026-12-02 | [§1](#1-one-seam-two-mechanisms), [§2](#2-topic-a-the-provider-table-gate-does-not-know), [§7](#7-amendments-and-what-is-merely-relied-on) | ✅ `internal/packdecl/builtinproviders.go`, `internal/packload/protocolresolution.go` (`UnservedBuiltInProviderError`), `TestAProfileOnAnUnservedBuiltInProviderRefusesAtStartup` |
