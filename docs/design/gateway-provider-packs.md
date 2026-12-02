---
title: "Gateway packs expose stable endpoints while users curate selectable models"
date: 2026-09-15
status: in-review
stage: DESIGN
next: "Rule OQ-GP4 — whether the deepseek- id rewrite, pi's 1M window assumption and the literal-id fallback stay"
tags: [providers, packs, openrouter, kilo, models]
summary: "A built design for opt-in OpenRouter and Kilo packs whose model lists are supplied by user configuration. One question is open: OQ-GP4, whether the Kilo special-casing a later change added to the pi and claude derives stays."
vantage:
  status-chip: true
---

# Gateway packs expose stable endpoints while users curate selectable models

**Status:** 2026-12-02 (audited against `9b0d46ea8`) — one question is open, [OQ-GP4](#OQ-GP4): whether the Kilo
special-casing in the pi and claude derives stays (restated 2026-09-30 with lettered options; claude's 1M-window assumption removed 2026-10-16 in `03db787fd`). Everything else was built on 2026-09-15 — MEASURED: the two
manifests (`packs/openrouter/pack.toml`, `packs/kilo/pack.toml`), the codex credential-field fix and the per-agent projections are pinned by
`internal/entrypoint/providerderive_test.go` and `internal/cli/run/agentprofileenv_test.go`. UNMEASURED: no live OpenRouter or Kilo run — no
agent session through either gateway is recorded, the one recorded request being a read of
Kilo's model catalog on 2026-09-20 ([providers.md](../reference/providers.md#per-agent-delivery)).
**NOT A GRADUATION CANDIDATE**: two of this doc's rulings were contradicted by a later change,
and [OQ-GP4](#OQ-GP4) must be ruled before its
durable half can move to the reference tree (the warning below). **Amended 2026-09-25:**
[OQ-GP2](#decision-ledger)'s *"ship no models"* is narrowed by
[OQ-BR3](model-lists-and-pickers.md#16-decision-ledger) (the ledger note below); this doc's gateway packs
still ship no models.

> [!WARNING]
> **`caaaae1b` added hard-coded Kilo policy to two agent derives, against
> [§3](#3-failure-and-safety-rules) and [§4](#4-what-this-does-not-propose).** `packs/pi/derive.lua`
> and `packs/claude/derive.lua` detect Kilo by provider name **or** by `api.kilo.ai` in
> `endpoints.openai.base_url`, and rewrite a bare `deepseek-`-prefixed model id into `deepseek/<id>`
> — across `packs/claude/derive.lua` (`routedSpelling` for picker rows and the env derive for tier
> pins) and `packs/pi/derive.lua` (`models.json` rows and `wireId`, `settings.json` selection and
> `enabledModels`, and `pi/model-lists` extension registration). `packs/pi/derive.lua` still
> supplies a hard-coded `1048576`-token context window for `deepseek/` ids on Kilo when none is
> declared (`packs/claude/derive.lua`'s 1M assumption was removed on 2026-10-16 in `03db787fd`),
> synthesizes a `models.json` row from the profile's `model` when Kilo declares no `models`, and
> treats the selected profile's `model` option as a **literal model id** when Kilo declares no
> `models`. `packs/claude/derive.lua` does the literal-id fallback **for every provider**, not only
> Kilo: a profile `model` option naming no alias (other than `"default"`), in a map with no
> `default`, becomes the model id.
>
> That last one is the direct contradiction: [§3](#3-failure-and-safety-rules) says *"an alias
> missing from the map writes no selection, rather than substituting a sole model or a gateway
> default"*, and for Kilo it now does. [§4](#4-what-this-does-not-propose)'s *"model names … are
> never hard-coded"* survives only on the technicality that the hard-coding is in a pack rather
> than in core. None of it carries the provenance comment
> [`providers.md`](../reference/providers.md#derives-the-delivery-mechanism) requires of a derive's
> gateway-specific vocabulary.
>
> **What is owed:** [OQ-GP4](#OQ-GP4) — whether the Kilo special-casing stays (in which case
> [§3](#3-failure-and-safety-rules) and [OQ-GP2](#decision-ledger) are amended and the behaviour is
> documented with its provenance) or goes. Until then this doc describes a system that is not
> there, and graduating it would publish that description as evergreen.
>
> **One thing has changed under it since.** Per-model facts became declarable on 2026-09-20
> (`b16fa0aa`): a `models.<alias>` value may be an object carrying `context_window`,
> `max_tokens`, `cost` and more, and [`providers.md`](../reference/providers.md#per-agent-delivery)'s
> worked example is a Kilo row. So the hard-coded context window no longer has to live in a
> derive — a user's curated map can state it.

> **In short.** OpenRouter and Kilo are provider packs, not special cases: each
> contributes stable endpoint and credential facts, while a user's finite model
> map becomes the only catalog yolo renders and profiles select its defaults.

**Why it matters.** Gateway catalogs change continually; shipping them would make
yolo's defaults stale and expose a noisy, unchosen set in agent pickers.

**The shape.** Two CLI-less packs compose ordinary provider entries into the
existing provider table, which every agent pack derives into its own dialect.

**Cost.** A user must write model aliases before a profile can select a default.

**Needs your ruling:** [OQ-GP4](#OQ-GP4).

**Reads with:** [§1](#1-the-provider-facts) (the protocol evidence, verified 2026-09-15)
and [`providers.md`](../reference/providers.md) (the existing system). The implementation plan
is retired; its one trap the reference lacked, codex's `env_key` credential field, is now in
[`providers.md`](../reference/providers.md#per-agent-delivery).
Also [`wire-bridge-gateway.md`](wire-bridge-gateway.md), whose direction
[DIR-WG1](wire-bridge-gateway.md#DIR-WG1) (routing every agent's model traffic through the wire
bridge) names OpenRouter model filtering as its motivating case, and whose
[OQ-WG3](wire-bridge-gateway.md#decision-ledger) (ruled 2026-09-25, built 2026-09-30) makes a
narrowed list an enforced allowlist on bridge routes while `enforce_models` is on. Also
[`pi-codex-provider-shadowing.md`](pi-codex-provider-shadowing.md#10-decision-ledger) ([OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger),
built 2026-10-05), under which `pi`, `opencode`, and `oh-omp` use their own built-in clients and
catalogs for built-in gateway providers rather than yolo-written catalog rows.

---

## 1. The provider facts

`openrouter` contributes `OPENROUTER_API_KEY`, an `openai` endpoint at
`https://openrouter.ai/api/v1` using `openai-responses`, and an `anthropic`
endpoint at `https://openrouter.ai/api`. `kilo` contributes `KILO_API_KEY`, an
`openai` endpoint at `https://api.kilo.ai/api/gateway` using
`openai-chat-completions`. It contributed the wire bridge's local `anthropic`
endpoint at `http://127.0.0.1:8216` as well when this was written; that half is
**gone** — protocol resolution moved every bridge address into
[`packs/wire-bridge`](../../packs/wire-bridge/pack.toml)'s own `adapter`
contributions, and `8216` was eliminated rather than relocated, because kilo now
shares the single `openai → anthropic` adaptation
([`../reference/protocol-resolution.md`](../reference/protocol-resolution.md)).

Each pack declares its provider under `[providers.<name>]` in `pack.toml`, which enters the
selection namespace under the same name (no separate profile declaration). Both declare `model`
and `pin_model` with no default (`kilo` also declares `api_timeout_ms`, `context_window`, and
`max_tokens`, and `needs` `wire-bridge` when `claude` or `copilot` is selected), so selecting
either provider does not silently select or invent a model.

The provider table's existing per-agent gates determine reachability (`built-in` means the agent
uses its own client and catalog under [OQ-3](pi-codex-provider-shadowing.md#10-decision-ledger)):

| Pack | Claude | Codex | Pi | OpenCode | oh-omp | Copilot |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| OpenRouter | yes | yes | yes (built-in) | yes (built-in) | yes (built-in) | yes |
| Kilo | yes, via bridge | no | yes | yes (built-in) | yes (built-in) | yes, via bridge |

`agy` and `muse` (`packs/muse-code`) have no provider extension point and remain out of scope.

## 2. A selected set, not a synchronized catalog

A **curated model map** *(coined here)* is the user-provided map from a stable
local alias to a gateway model id. It is not automatic model discovery, a
gateway-wide allowlist, or a guarantee that a model supports every agent's
protocol. The user owns it because its membership is a spending and usability
choice; yolo only projects it.

Users add the map under the selected provider's `models` table and select the
provider or a named variant under `[active_provider]` (or `-p`). For a gateway
provider an agent does not ship built in (Kilo on Pi), the model map is the full
selectable set; for one the agent ships built in (OpenRouter on Pi, OpenCode, and
`oh-omp`; Kilo on OpenCode and `oh-omp`), the agent uses its own catalog unless
the user narrows it with `only` (or adds per-model routing/variants on Pi). The
selected provider or variant supplies the default for every agent that has a
route and recognizes that selection. No activation means no selection keys are
written, preserving each agent's interactive choice under the existing selection
rules.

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

## 3. Failure and safety rules

- Missing either selected pack's key follows the existing credential preflight
  and refuses the launch before an agent starts.
- An absent model map still renders the provider where the agent has a catalog,
  but a selected profile writes no incomplete model selection.
- An alias missing from the map writes no selection, rather than substituting a
  sole model or a gateway default.
- A Kilo profile selected for Codex is inert: no undocumented Responses
  protocol is emitted. Claude and Copilot use the existing wire bridge, which
  translates their Anthropic Messages traffic to Kilo Chat Completions.
- Model names, prices, and gateway policy are never hard-coded in core or
  refreshed behind the user's back.

## 4. What this does not propose

This design does not add model discovery, provider fallback policy, cost
controls, request headers, or Kilo's non-documented Responses route. It reuses
the shipped wire bridge; it does not add a second proxy.

## 5. Done means

With a key and a curated map, selecting `openrouter` produces all five supported
agent configurations, including Codex's credential binding. Selecting `kilo`
produces Claude, Pi, OpenCode, and Copilot configurations; Claude and Copilot
reach its Chat Completions API through the existing bridge. With neither pack in
the config, the existing behavior is unchanged.

## 6. The Kilo special-casing in the pi and claude derives

This is the background to [OQ-GP4](#OQ-GP4). `caaaae1b` (2026-09-16) made both derives
detect Kilo by provider name or base-URL substring, rewrite a bare `deepseek-` id to `deepseek/…`, supply a context window for such ids, and — in
pi for Kilo, in claude for every provider — use an unmapped profile `model` option as a
literal id. That contradicts [§3](#3-failure-and-safety-rules)'s "an alias missing from the
map writes no selection" and [OQ-GP2](#decision-ledger)'s "ship no models", and none of it
carries the provenance comment a derive's gateway vocabulary needs.

**Restated 2026-09-30, against the derives at `927bb54d`.** One fact above is narrower than
the code. pi supplies the 1M-token context window only for a `deepseek/` id on Kilo, but
claude's derive set `CLAUDE_CODE_MAX_CONTEXT_TOKENS` and `CLAUDE_CODE_AUTO_COMPACT_WINDOW` to
`1048576` for **every** Kilo launch whose profile and provider declared no window, whatever the
model, so claude on a smaller Kilo model compacted too late.

**Fixed 2026-10-16: claude's 1M assumption is removed (`03db787fd`).** A bug fix, not a ruling on
[OQ-GP4](#OQ-GP4): with no window declared on the profile or the provider, claude's derive now
emits neither variable and adds no `[1m]` to any id, on Kilo as on every other provider, so
claude keeps its own default. A Kilo user on a 1M model declares `context_window` on the
profile or provider. pi's window for a `deepseek/` id, the `deepseek-` rewrite and the
literal-id fallback are untouched and stay under [OQ-GP4](#OQ-GP4).

**Audited 2026-12-02 against `9b0d46ea8`.** Since the 2026-09-30 restatement, the `deepseek-`
rewrite has also been replicated into two newer consumers so picker rows stay consistent with
selection and tier pins: `routedSpelling` in `packs/claude/derive.lua` (lines 348–358, beside
the env derive at lines 1171–1291) and `pi/model-lists` extension registration in
`packs/pi/derive.lua` (lines 1874–1876, beside `models.json` at lines 864–938 and `settings.json`
at lines 1596–1655). In `packs/pi/derive.lua`, `normalizeKiloModel` also normalizes `wireId` and
`base`, the hard-coded `1048576` window for `deepseek/` ids remains on both declared and
synthesized `models.json` rows, and the synthesized row + literal-id fallback still apply when
Kilo declares no `models`. In `packs/claude/derive.lua`, the literal-id fallback (line 1242–1244)
still applies to every provider when neither `m[alias]` nor `m["default"]` exists and
`alias ~= "default"`. None of the Kilo `deepseek-` rewrite or 1M-window branches carry a
provenance comment naming Kilo's catalog and a verification date. `internal/entrypoint/providerderive_test.go`
and `internal/cli/run/agentprofileenv_test.go` pin these behaviours.

The literal-id fallback sits closer to a later ruling than it did: [OQ-ML2](model-lists-and-pickers.md#16-decision-ledger)
(2026-09-29) says yolo never steers a valid choice the user's config makes, and a profile
naming an exact id is such a choice.

The options, lettered here for the first time, with what each costs:

- **(A)** Split it (the leaning below). Keep the literal-id fallback for every provider and
  amend [§3](#3-failure-and-safety-rules) to say so. Keep the `deepseek-` rewrite only with a
  provenance comment naming Kilo's catalog and a date, or drop it. Move the context window into
  the user's curated map as a per-model `context_window`, so neither derive assumes one. Cost:
  a Kilo user on a 1M model writes the window once, or claude and pi fall back to their own
  defaults.
- **(B)** Keep everything as shipped, and amend [§3](#3-failure-and-safety-rules) and
  [OQ-GP2](#decision-ledger) to describe it, with provenance comments. Cost: gateway
  policy stays hard-coded in two derives (claude's 1M assumption is already gone, above).
- **(C)** Remove all of it and restore [§3](#3-failure-and-safety-rules) as written. Cost: a
  profile naming an exact id selects nothing, a bare `deepseek-` id is sent to Kilo as typed,
  and every window must be declared.

## Open Questions

1. 💬 <a id="OQ-GP4"></a>**[OQ-GP4](#OQ-GP4): does the Kilo special-casing in the pi and claude derives stay?**

   What `caaaae1b` added, what it contradicts, and its 2026-09-30 restatement are in
   [§6](#6-the-kilo-special-casing-in-the-pi-and-claude-derives), with each option's cost. The
   stakes: whether this doc amends its rulings to describe what ships, or the derives lose
   behaviour a Kilo user may now rely on.

   - **(A)** Split it (the leaning below): keep the literal-id fallback, move the context window
     into the curated map, and keep the `deepseek-` rewrite only with a provenance comment, or
     drop it.
   - **(B)** Keep everything as shipped, and amend [§3](#3-failure-and-safety-rules) and
     [OQ-GP2](#decision-ledger) to describe it, with provenance comments.
   - **(C)** Remove all of it and restore [§3](#3-failure-and-safety-rules) as written.

   <!-- vantage: question id=OQ-GP4 leaning="Split it. Keep the literal-id fallback, since a profile naming an exact id is a user's explicit choice, and amend §3 to say so for every provider. Move the context window out of the derives and into the user's curated map, which per-model facts (b16fa0aa) now make possible. Keep the deepseek- rewrite only with a provenance comment naming Kilo's catalog and the date, or drop it." -->

   _Leaning:_ **(A), split it.** Keep the literal-id fallback — a profile naming an exact id is the
   user's explicit choice — and amend [§3](#3-failure-and-safety-rules) to say so for every
   provider. Move the context window out of the derives into the curated map, which per-model
   facts now allow. Keep the `deepseek-` rewrite only with a provenance comment naming Kilo's
   catalog and a date, or drop it.

   **Answer:**
   > _(empty — fill in when decided)_

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-GP1 | Ship two packs rather than one generic gateway pack; endpoint capability differs by provider. | 2026-09-15 | [§1](#1-the-provider-facts) | shipped |
| OQ-GP2 | Ship no models; users curate the finite selectable map and profiles choose defaults. **Amended 2026-09-25 by [OQ-BR3](model-lists-and-pickers.md#16-decision-ledger):** where an agent cannot fall back to its own default by yolo having no opinion, yolo does pick model ids, shipped in a built-in pack that comes with yolo rather than in core (*"I do want to pick these … a built-in pack (it's not in core per se but it comes with [yolo]) with these that tries to pick these different models"*). Where an agent can default, yolo still ships nothing, and the user still curates the selectable map. The OpenRouter and Kilo packs are unchanged. Whether a pack may also carry a list an org reshapes was [OQ-BR12](model-lists-and-pickers.md#16-decision-ledger), ruled 2026-09-29: yes, the `models` kind. | 2026-09-15; amended 2026-09-25 | [§2](#2-a-selected-set-not-a-synchronized-catalog); amendment in [`model-lists-and-pickers.md`](model-lists-and-pickers.md#16-decision-ledger) | shipped; the amendment built as each provider's own list in its own pack, as [OQ-ML1](model-lists-and-pickers.md#16-decision-ledger) ruled ([ML-D1](model-lists-and-pickers.md#ML-D1), [ML-D9](model-lists-and-pickers.md#ML-D9)) |
| OQ-GP3 | Kilo is Chat Completions only until a documented, verified Responses route exists; Claude and Copilot reuse the existing wire bridge. | 2026-09-15 | [§3](#3-failure-and-safety-rules) | shipped |
