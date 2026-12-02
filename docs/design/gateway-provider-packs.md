---
title: "Gateway packs expose stable endpoints while users curate selectable models"
date: 2026-09-15
status: accepted
stage: DECIDED
next: "Build GP-D4: remove pi's hard-coded 1048576 context window for Kilo deepseek/ ids in packs/pi/derive.lua, and add provenance comments (Kilo catalog, 2026-09-20) to the deepseek- rewrite in packs/pi/derive.lua, packs/claude/derive.lua, and internal/wirebridge/request.go; then graduate to docs/reference/providers.md"
tags: [providers, packs, openrouter, kilo, models]
summary: "A built design for opt-in OpenRouter and Kilo packs whose model lists are supplied by user configuration. OQ-GP4 (the Kilo special-casing in the pi and claude derives and wirebridge) is settled as designer decision GP-D4 (reversible by the owner), leaving two cleanup edits before graduation."
vantage:
  status-chip: true
---

# Gateway packs expose stable endpoints while users curate selectable models

**Status:** 2026-12-02 (audited against `fbc32399f`) — [OQ-GP4](#decision-ledger) is settled as
designer decision [GP-D4](#GP-D4) (2026-12-02, reversible by the owner): keep the literal-id
fallback for every provider, keep the bare `deepseek-` → `deepseek/<id>` rewrite with provenance
comments, and remove pi's hard-coded `1048576`-token context window for `deepseek/` ids (matching
claude's `03db787fd` fix on 2026-10-16). Everything from 2026-09-15 is built — MEASURED: the two
manifests (`packs/openrouter/pack.toml`, `packs/kilo/pack.toml`), the codex credential-field fix
and the per-agent projections are pinned by `internal/entrypoint/providerderive_test.go` and
`internal/cli/run/agentprofileenv_test.go`. UNMEASURED: no live OpenRouter or Kilo run — no agent
session through either gateway is recorded, the one recorded request being a read of Kilo's model
catalog on 2026-09-20 ([providers.md](../reference/providers.md#per-agent-delivery)). **Not yet a
graduation candidate** until [GP-D4](#GP-D4)'s two remaining code edits land (removing pi's 1M
assumption and adding the provenance comments). **Amended 2026-09-25:**
[OQ-GP2](#decision-ledger)'s *"ship no models"* is narrowed by
[OQ-BR3](model-lists-and-pickers.md#16-decision-ledger) (the ledger note below); this doc's gateway
packs still ship no models.

> **In short.** OpenRouter and Kilo are provider packs, not special cases: each
> contributes stable endpoint and credential facts, while a user's finite model
> map becomes the only catalog yolo renders and profiles select its defaults.

**Why it matters.** Gateway catalogs change continually; shipping them would make
yolo's defaults stale and expose a noisy, unchosen set in agent pickers.

**The shape.** Two CLI-less packs compose ordinary provider entries into the
existing provider table, which every agent pack derives into its own dialect.

**Cost.** A user must write model aliases before a profile can select a default.

**Needs your ruling:** None. ([OQ-GP4](#decision-ledger) / [GP-D4](#GP-D4) is settled as a
designer decision that the owner may overturn.)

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
- An absent model map still renders the provider where the agent has a catalog.
  A selected profile with no model writes no selection; a profile `model` option
  naming an explicit model id (a value other than `"default"` that matches no
  alias in `models`) passes through as a literal id ([GP-D4](#GP-D4), aligned
  with [OQ-ML2](model-lists-and-pickers.md#16-decision-ledger)), and on Kilo
  with an empty `models` map pi synthesizes a `models.json` row for it. Yolo
  never substitutes a gateway default.
- A Kilo profile selected for Codex is inert: no undocumented Responses
  protocol is emitted. Claude and Copilot use the existing wire bridge, which
  translates their Anthropic Messages traffic to Kilo Chat Completions.
- Model names, prices, context windows, and gateway policy are never hard-coded
  in core or refreshed behind the user's back — with one narrow,
  provenance-documented exception ([GP-D4](#GP-D4)): prefixing a bare
  `deepseek-` model id to `deepseek/<id>` for Kilo's gateway catalog spelling.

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

`caaaae1b` (2026-09-16) added three Kilo-oriented behaviors across `packs/pi/derive.lua` and
`packs/claude/derive.lua` (detecting Kilo by provider name or `api.kilo.ai` in
`endpoints.openai.base_url`), and `internal/wirebridge/request.go` (`normalizeModel` /
`NormalizeModel`) carries the same `deepseek-` vendor-prefix rewrite in Go core for translated
Anthropic→OpenAI chat-completions routes. On 2026-12-02, [OQ-GP4](#decision-ledger) was settled
as designer decision **[GP-D4](#GP-D4)** (reversible by the owner), splitting the three behaviors:

1. **Literal-id fallback stays (shipped).** A profile `model` option naming a value other than
   `"default"` that matches neither an alias in `models` nor `models.default` passes through as a
   literal model id — in `packs/claude/derive.lua` (lines 1242–1244) for every provider, and in
   `packs/pi/derive.lua` (lines 930–944 and 1635–1637) for Kilo when `models` is empty
   (synthesizing a `models.json` row from the profile's `model`). This aligns with
   [OQ-ML2](model-lists-and-pickers.md#16-decision-ledger) (2026-09-29): yolo never steers a valid
   choice the user's config makes, and a profile naming an exact id is such a choice. [§3](#3-failure-and-safety-rules)
   is amended accordingly.
2. **Hard-coded 1M context window is removed (claude shipped `03db787fd`; pi unbuilt).** Claude's
   1M assumption — which had set `CLAUDE_CODE_MAX_CONTEXT_TOKENS` and
   `CLAUDE_CODE_AUTO_COMPACT_WINDOW` to `1048576` for every Kilo launch with no declared window —
   was removed on 2026-10-16 in `03db787fd`. `packs/pi/derive.lua` still hard-codes `1048576` for
   `deepseek/` ids on Kilo on both declared and synthesized `models.json` rows (lines 898–900 and
   933–935). Because per-model facts (`models.<alias>.context_window`, `b16fa0aa`) and provider /
   profile `context_window` options (`packs/kilo/pack.toml`) let users declare the window directly,
   pi's two `1048576` branches are to be removed: with no window declared on the model row,
   profile, or provider, pi omits `contextWindow` and keeps its own default.
3. **Bare `deepseek-` → `deepseek/<id>` rewrite stays, with provenance comments (rewrite shipped;
   provenance comments unbuilt).** The rewrite is already shared across `packs/pi/derive.lua`
   (`normalizeKiloModel`, lines 510–516, used in `models.json` rows and `wireId`, `settings.json`
   selection and `enabledModels`, and `pi/model-lists` extension registration),
   `packs/claude/derive.lua` (`routedSpelling`, lines 348–358, and `normalizeKiloModel`, lines
   1173–1179), `internal/wirebridge/request.go` (`normalizeModel` / `NormalizeModel`, lines 31–44),
   and `internal/wirebridged/allowlist.go` (line 72, adapter-route allowlist comparison), and is
   documented in [`wire-bridge.md`](../reference/wire-bridge.md) and used by
   [`providers.md`](../reference/providers.md#per-agent-delivery)'s Kilo example. Keeping it
   preserves compatibility for existing Kilo configs and keeps agent derives and wire-bridge
   allowlist matching in sync. Each rewrite site in `packs/pi/derive.lua`,
   `packs/claude/derive.lua`, and `internal/wirebridge/request.go` must carry a provenance comment
   naming Kilo's catalog (`https://api.kilo.ai/api/gateway/models`, verified 2026-09-20), per
   [`providers.md`](../reference/providers.md#derives-the-delivery-mechanism).

**Rejected alternatives** (recorded under [GP-D4](#GP-D4)): keeping pi's hard-coded `1048576`
window (contradicts per-model facts and `03db787fd`), and removing all three behaviors (breaks
literal-id selection aligned with [OQ-ML2](model-lists-and-pickers.md#16-decision-ledger) and
existing Kilo configs/wire-bridge normalization).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-GP1 | Ship two packs rather than one generic gateway pack; endpoint capability differs by provider. | 2026-09-15 | [§1](#1-the-provider-facts) | shipped |
| OQ-GP2 | Ship no models; users curate the finite selectable map and profiles choose defaults. **Amended 2026-09-25 by [OQ-BR3](model-lists-and-pickers.md#16-decision-ledger):** where an agent cannot fall back to its own default by yolo having no opinion, yolo does pick model ids, shipped in a built-in pack that comes with yolo rather than in core (*"I do want to pick these … a built-in pack (it's not in core per se but it comes with [yolo]) with these that tries to pick these different models"*). Where an agent can default, yolo still ships nothing, and the user still curates the selectable map. The OpenRouter and Kilo packs are unchanged. Whether a pack may also carry a list an org reshapes was [OQ-BR12](model-lists-and-pickers.md#16-decision-ledger), ruled 2026-09-29: yes, the `models` kind. | 2026-09-15; amended 2026-09-25 | [§2](#2-a-selected-set-not-a-synchronized-catalog); amendment in [`model-lists-and-pickers.md`](model-lists-and-pickers.md#16-decision-ledger) | shipped; the amendment built as each provider's own list in its own pack, as [OQ-ML1](model-lists-and-pickers.md#16-decision-ledger) ruled ([ML-D1](model-lists-and-pickers.md#ML-D1), [ML-D9](model-lists-and-pickers.md#ML-D9)) |
| OQ-GP3 | Kilo is Chat Completions only until a documented, verified Responses route exists; Claude and Copilot reuse the existing wire bridge. | 2026-09-15 | [§3](#3-failure-and-safety-rules) | shipped |
| <a id="GP-D4"></a><a id="OQ-GP4"></a>GP-D4 ([OQ-GP4](#OQ-GP4)) | *Designer decision (reversible by the owner).* Split the Kilo special-casing: (1) keep the literal-id fallback for every provider (amending [§3](#3-failure-and-safety-rules), aligned with [OQ-ML2](model-lists-and-pickers.md#16-decision-ledger)); (2) remove pi's hard-coded `1048576`-token context window for Kilo `deepseek/` ids (matching claude's `03db787fd` fix; users declare `context_window` per model or on the provider/profile); (3) keep the bare `deepseek-` → `deepseek/<id>` rewrite across `packs/pi/derive.lua`, `packs/claude/derive.lua`, and `internal/wirebridge/request.go` with provenance comments naming Kilo's catalog (`https://api.kilo.ai/api/gateway/models`, verified 2026-09-20). | 2026-12-02 | [§3](#3-failure-and-safety-rules), [§6](#6-the-kilo-special-casing-in-the-pi-and-claude-derives) | partial: literal-id fallback, `deepseek-` rewrite, and claude 1M removal (`03db787fd`) shipped; removing pi's 1M assumption (`packs/pi/derive.lua`, `internal/entrypoint/providerderive_test.go`) and adding provenance comments (`packs/pi/derive.lua`, `packs/claude/derive.lua`, `internal/wirebridge/request.go`) unbuilt |
