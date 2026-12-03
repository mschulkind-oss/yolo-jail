-- pi: render ~/.pi/agent/models.json from declared providers, write the selection
-- pair into ~/.pi/agent/settings.json when a profile is active at pi's CLI name, and
-- project canonical mcp_servers into ~/.pi/agent/mcp.json, the file pi's own MCP client reads.

-- The DIALECT MAP (docs/reference/providers.md §3.4 / OQ-PT1): yolo's canonical wire_api
-- → the value pi reads from providers.<id>.api. Every row is a measured fact about pi,
-- carried here because a dialect map with no provenance is the same unverified assertion
-- in a new location. PROVENANCE: pi's api vocabulary is a RUNTIME registry, not the
-- schema — `BUILTIN_APIS` (pi-ai/dist/compat.js:108-119) lists ten ids, of which the ones
-- below are the three yolo's canonical names translate to; verified from pi 0.84.4
-- (npm-extracted, the CLI itself never run), 2026-09-02. The schema's `api` is a free
-- string (pi-coding-agent/dist/core/model-config.js:173), so a value outside this map
-- would LOAD cleanly and die at first request with "No API provider registered for api".
local piDialect = {
  ["anthropic"] = "anthropic-messages",
  ["openai-chat-completions"] = "openai-completions",
  ["openai-responses"] = "openai-responses",
}

-- piAPI maps one canonical protocol to pi's `api` value, or nil when pi has no spelling
-- for it (the caller then emits no entry — a half-configured provider would fail at first
-- request from a jail that booted green). One deliberate default sits in front of the map:
-- NOTHING declared → "openai-completions". That is THIS DERIVE'S choice, not pi's — pi has
-- NO default, and an absent api is a composition error that deletes the provider from the
-- model list (pi-coding-agent/dist/core/provider-composer.js:48-52), so leaving the field
-- out is not an option the way it is for an agent with a default of its own. The openai
-- route is the one the packs ship for openai-speaking agents (providers.md, provider reach), so it
-- is what an undeclared endpoint means here.
local function piAPI(canonical)
  if canonical == nil then
    return "openai-completions"
  end
  return piDialect[canonical]
end

-- The provider's URL for the protocol THIS agent speaks — `openai` first, then native
-- `openai-responses`, which are also packs/pi's declared protocol preference. ONE spelling:
-- the single-protocol `base_url` shorthand is deleted (protocol-resolution.md), because the
-- same bare field meant `openai` here and `anthropic` in claude's derive — one line of user
-- config, two contradictory readings, decided by whichever agent happened to consume it. A
-- user config carrying it is a validation refusal naming `endpoints.openai.base_url`.
-- Total over non-tables so the call site stays a one-line gate. Returns nil when the
-- provider names no URL an openai-speaking agent can use, which is what keeps that gate
-- honest: a provider whose only endpoint speaks a protocol pi cannot would otherwise emit
-- an entry with no URL — a provider it cannot reach.
local function providerEndpoint(prov)
  if type(prov) ~= "table" then return nil end
  local endpoints = prov.endpoints
  if type(endpoints) ~= "table" then return nil end
  for _, protocol in ipairs({"openai", "openai-responses"}) do
    local ep = endpoints[protocol]
    if type(ep) == "table" and ep.base_url then
      return ep.base_url, ep.wire_api
    end
  end
  return nil
end

-- piReachable is THE gate both halves below ask — can pi reach this provider at all — so
-- the catalog and the selection cannot grow two answers to the same question. It returns
-- the URL and the `api` value pi would use, or nil when the provider names no URL pi can
-- speak to.
--
-- "A protocol pi can speak" is the whole piDialect map, not one row of it, and that is the
-- sense in which this gate is wider than a chat-completions one: pi registers
-- openai-completions, openai-responses AND anthropic-messages, so a provider declaring
-- `wire_api = "anthropic"` reaches pi and is a catalog row — the shorthand form arrives
-- here through providerEndpoint with its wire_api intact, and translates to
-- anthropic-messages like any other protocol. What does NOT widen with it is the ENDPOINT
-- KEY: providerEndpoint resolves Pi's declared `openai` and `openai-responses` keys in
-- that preference order. An endpoints-only provider with neither names no URL for the
-- protocol Pi resolves to, so it is no row, and a
-- provider that loses its catalog row loses its selection key with it. Writing
-- defaultProvider for such a provider would name an id pi has no entry for — the
-- half-selection a shared gate exists to make unrepresentable.
--
-- Total over non-tables, like providerEndpoint: a selected name that is absent from the
-- composed table (a profile whose provider the table does not hold — which
-- creates no requirement of its own) reads as nil here, and nil selects nothing.
local function piReachable(prov)
  if type(prov) ~= "table" then return nil end
  local baseUrl, wireApi = providerEndpoint(prov)
  -- An endpoint's own wire_api is the per-protocol fact; the provider-level one only
  -- speaks for the shorthand.
  local api = piAPI(wireApi or prov.wire_api)
  if baseUrl and api then
    return baseUrl, api
  end
  return nil
end

-- THE COMPAT FACTS. What a server does and does not support is a SERVICE fact, so the
-- PROVIDER states it and this derive translates it into pi's own spelling (OQ-CS4: the
-- provider declares the knob, the consumer decides what it means). Nothing below detects
-- anything. There is no llama.cpp branch, no loopback-URL test and no provider-name check,
-- and both of those were live proposals: "every local URL gets these flags" assumes every
-- local server is llama.cpp-shaped and silently DOWNGRADES one that is not (bedrock-mantle
-- is a working local provider that would lose capability — docs/research/
-- local-model-endpoints.md), while a name check hardcodes a vendor into an agent's derive.
-- A provider that declares none of these options gets no `compat` key at all, which is
-- exactly the file it got before this map existed.
--
-- LEFT is the canonical option name a provider declares; RIGHT is the field pi reads, and
-- the spelling is the ENTIRE risk here: pi's compat schemas set no additionalProperties,
-- so a misspelled field is accepted, read by nothing, and changes no request — a feature
-- that silently does nothing, with no error anywhere. Every field name below is
-- transcribed character by character from pi's own schema, the openai-completions member
-- of ProviderCompatSchema (pi-coding-agent/dist/core/model-config.js,
-- OpenAICompletionsCompatSchema), and the VALUES packs/llamacpp declares are the block
-- pi's own built-in llama.cpp provider generates (dist/extensions/llama/provider.js,
-- toPiModel). Verified against the installed pi 0.85.1, 2026-09-18, which agrees flag for
-- flag with the 2026-09-02 re-verification in docs/research/local-model-endpoints.md —
-- including its correction that `supportsUsageInStreaming` is TRUE, the one flag on which
-- that doc's older example JSON is stale. That file is on the doc's own fast-moving list:
-- re-read it at whatever version ships rather than trusting this comment.
--
-- ONE BLOCK PER PROVIDER covers every model this derive emits for it: pi merges a
-- provider-level compat into each model as it composes them
-- (dist/core/provider-composer.js, mergeCompat(providerConfig.compat, definition.compat)).
local piCompatFields = {
  { option = "supports_store", field = "supportsStore", boolean = true },
  { option = "supports_developer_role", field = "supportsDeveloperRole", boolean = true },
  { option = "supports_reasoning_effort", field = "supportsReasoningEffort", boolean = true },
  { option = "supports_usage_in_streaming", field = "supportsUsageInStreaming", boolean = true },
  { option = "supports_strict_mode", field = "supportsStrictMode", boolean = true },
  { option = "max_tokens_field", field = "maxTokensField" },
}

-- piProfileFor is the resolved option map of the profile pi's ACTIVE SET selects provName
-- through, or nil when the set holds no entry on it (docs/design/active-provider-sets.md §4.3:
-- the active set, a term that doc coins, is the ordered list of profiles one agent runs on). The
-- primary is ctx.profile, as it always was; every later entry is its ctx.active_set row, so a
-- profile option reaches its own provider's catalog row whichever position it holds. With a set
-- of one this is exactly the old `ctx.selected_provider == provName` read.
local function piProfileFor(ctx, provName)
  if ctx.selected_provider == provName and type(ctx.profile) == "table" then
    return ctx.profile
  end
  if type(ctx.active_set) == "table" then
    for _, e in ipairs(ctx.active_set) do
      if e.provider == provName and type(e.profile) == "table" then
        return e.profile
      end
    end
  end
  return nil
end

-- providerOption reads one declared option off the provider, falling back to the active
-- profile's value for the provider that profile selects — the same two-step the context
-- window and max-tokens reads below take, and deliberately the same one: a provider's
-- option surface should not resolve by two rules in one file.
local function providerOption(prov, ctx, provName, name)
  if type(prov) == "table" and type(prov.options) == "table" and prov.options[name] ~= nil then
    return prov.options[name]
  end
  local profile = piProfileFor(ctx, provName)
  if profile then
    return profile[name]
  end
  return nil
end

-- An option value is always a STRING — core refuses anything but a string or a null in an
-- options map — so a boolean service fact arrives as "true"/"false", the JSON spellings,
-- and only those. Anything else reads as UNDECLARED rather than as false: pi's default for
-- an absent flag is the permissive one, so turning a typo into `false` would silently
-- switch a capability OFF, which is worse than emitting nothing. It is the disposition
-- tonumber already gives an unparseable context_window.
local function piCompatBoolean(v)
  if v == "true" then return true end
  if v == "false" then return false end
  return nil
end

-- piCompatBlock returns the provider's compat table, or nil when it declares none of the
-- facts. The nil is the additive half of the ruling: a provider that says nothing renders
-- byte-for-byte the models.json it rendered before.
local function piCompatBlock(prov, ctx, provName)
  local compat = nil
  for _, row in ipairs(piCompatFields) do
    local raw = providerOption(prov, ctx, provName, row.option)
    local value = nil
    if row.boolean then
      value = piCompatBoolean(raw)
    elseif type(raw) == "string" and raw ~= "" then
      value = raw
    end
    if value ~= nil then
      compat = compat or {}
      compat[row.field] = value
    end
  end
  return compat
end

-- THE MODEL-CAPABILITY FACTS (vision, reasoning, cost). `piCompatFields` is a
-- PROVIDER-level block pi merges into every model; these three are MODEL-level fields, so a
-- value declared for an alias is attached to that alias's emitted model. The source is the
-- provider's `model_options.<alias>` map — the object-form `models.<alias>` entry, lowered to
-- the flat string option vocabulary by packload.liftModelFacts — with a per-alias value
-- winning over the provider's `options`, which is the FALLBACK: a fact common to every model
-- it serves is declared once, and only the model that differs overrides it. A profile, which
-- names one alias, is the wrong scope for a per-model fact; the provider fallback still
-- reaches it through providerOption for the active provider.
--
-- The names are yolo-flat because a provider's `options` is a flat name→default map whose
-- values core never validates (docs/reference/providers.md §"Profiles and options") and an
-- option VALUE is a STRING. That second half is NOT in that section — it is
-- `packdecl.OptionDefault`, which decodes a string or a null and refuses everything else,
-- and `yolo config-ref`'s `profiles` entry states it for the user side. So pi's nested cost
-- object is spelled as four scalar options and modalities as a comma list:
--
--   reasoning          "true" | "false"
--   input              comma-separated, e.g. "text,image"
--   cost_input         dollars per million input tokens
--   cost_output        dollars per million output tokens
--   cost_cache_read    dollars per million cache-read tokens
--   cost_cache_write   dollars per million cache-write tokens
--
-- ADDITIVE, not defaulting. pi's own defaults for an undeclared fact are reasoning=false,
-- input={"text"} and cost={0,0,0,0} (provider-composer.js, modelFromJson) — so an alias that
-- declares none of these renders byte-for-byte the models.json row it rendered before this
-- map existed, which is the same additive rule the compat block follows. Widening a typo
-- into a capability OFF is the failure mode piCompatBoolean already refuses for the compat
-- flags; it is reused here rather than re-derived.
--
-- A cost is emitted only when at least one rate is declared, and the undeclared ones are
-- filled with 0: pi's ModelCostSchema requires all four keys, and pi discards the WHOLE FILE
-- on a schema failure (`models.json is invalid` — the same all-or-nothing that makes the
-- empty `models` key omitted below), so a partial object is worse than a defaulted one.
--
-- statedCost asks for the rates declared and no others: a menu row, which the extension merges
-- over pi's catalog rate by rate, so an undeclared rate inherits the catalog's rather than being
-- zeroed (OQ-ML4). models.json, whose schema requires all four, never asks for it.
local function piModelFacts(mopts, prov, ctx, provName, statedCost)
  local function fact(name)
    if type(mopts) == "table" and mopts[name] ~= nil then
      return mopts[name]
    end
    return providerOption(prov, ctx, provName, name)
  end
  local facts = nil
  local reasoning = piCompatBoolean(fact("reasoning"))
  if reasoning ~= nil then
    facts = facts or {}
    facts.reasoning = reasoning
  end
  -- THE ROUTE REFUSES STRICT TOOLS (`strict_tools = false`, ML-D16): pi sends `strict` on a tool
  -- whose schema allows it unless the row's compat says `supportsStrictMode: false`. A models.json
  -- row carries pi's own compat spelling. A menu row (statedCost) carries the yolo fact and the
  -- extension lowers it, merged over the catalog's compat as it does the OpenRouter pin.
  local strictTools = piCompatBoolean(fact("strict_tools"))
  if strictTools ~= nil then
    facts = facts or {}
    if statedCost then
      facts.strict_tools = strictTools
    else
      facts.compat = { supportsStrictMode = strictTools }
    end
  end
  -- THE LEVELS A ROW OFFERS (`thinking`, flat `thinking_levels`, ML-D17): pi's own
  -- `thinkingLevelMap`, each listed level naming itself and every other level null, "unsupported"
  -- (pi-ai getSupportedThinkingLevels offers `xhigh` and `max` only when they are mapped). A row
  -- that carries a `base` or `wire_id` is written whole and so loses the catalog's map, and this
  -- derive cannot read the catalog to copy it back, so the row states its own. Read from the row
  -- alone: a provider option `thinking_levels` is no fallback, a model fact is never provider-wide.
  local levels = type(mopts) == "table" and mopts.thinking_levels or nil
  if type(levels) == "string" and levels ~= "" then
    local offered = {}
    for token in string.gmatch(levels, "[^,%s]+") do offered[token] = true end
    local map, any = {}, false
    for _, level in ipairs({ "off", "minimal", "low", "medium", "high", "xhigh", "max" }) do
      if offered[level] then
        map[level] = level
        any = true
      else
        map[level] = ctx.tombstone
      end
    end
    if any then
      facts = facts or {}
      facts.thinkingLevelMap = map
    end
  end
  local input = fact("input")
  if type(input) == "string" and input ~= "" then
    local mods, seen = {}, {}
    for token in string.gmatch(input, "[^,%s]+") do
      if (token == "text" or token == "image") and not seen[token] then
        seen[token] = true
        table.insert(mods, token)
      end
    end
    if #mods > 0 then
      facts = facts or {}
      facts.input = mods
    end
  end
  local cost = nil
  local costFields = {
    { option = "cost_input", field = "input" },
    { option = "cost_output", field = "output" },
    { option = "cost_cache_read", field = "cacheRead" },
    { option = "cost_cache_write", field = "cacheWrite" },
  }
  for _, row in ipairs(costFields) do
    local rate = tonumber(fact(row.option))
    if rate ~= nil then
      if statedCost then
        cost = cost or {}
      else
        cost = cost or { input = 0, output = 0, cacheRead = 0, cacheWrite = 0 }
      end
      cost[row.field] = rate
    end
  end
  if cost then
    facts = facts or {}
    facts.cost = cost
  end
  return facts
end

-- THE WIRE ID (a user's `wire_id`, a pack's `model_options.<alias>.wire_id`): the model id a row
-- SENDS when its `id` is a client spelling, so one provider carries one model at two windows, the
-- full-window alias and a narrowed twin naming the same wire id, each its own row with its own
-- facts. Written as the definition's `wireId` on both surfaces; a pi that does not read it sends
-- the row's `id`. nil when the alias states none, or tombstones it.
local function piWireId(mopts)
  local w = type(mopts) == "table" and mopts.wire_id or nil
  if type(w) == "string" and w ~= "" then return w end
  return nil
end

-- THE TOMBSTONES (docs/design/model-lists-and-pickers.md ML-D10): a model fact written as null,
-- which core carries through the composed table and hands this derive as ctx.tombstone under
-- model_options.<alias>. It means "this model has no such fact", where a fact left out inherits
-- one (from the provider-wide option, the shared facts, pi's catalog). piTombstones names the pi
-- fields a row's facts tombstone, each once, in this order; nil when none. A row in models.json
-- leaves each one out, so pi applies its own default for the field, and a row in the menu file
-- names them as `tombstones`, so the extension removes the fact its catalog would supply.
local piTombFields = {
  { option = "reasoning", field = "reasoning" },
  { option = "input", field = "input" },
  { option = "cost_input", field = "cost" },
  { option = "cost_output", field = "cost" },
  { option = "cost_cache_read", field = "cost" },
  { option = "cost_cache_write", field = "cost" },
  { option = "context_window", field = "contextWindow" },
  { option = "max_tokens", field = "maxTokens" },
  { option = "name", field = "name" },
}

local function piTombstones(ctx, mopts)
  if type(mopts) ~= "table" or ctx.tombstone == nil then return nil end
  local out, seen = {}, {}
  for _, row in ipairs(piTombFields) do
    if mopts[row.option] == ctx.tombstone and not seen[row.field] then
      seen[row.field] = true
      table.insert(out, row.field)
    end
  end
  if #out == 0 then return nil end
  return out
end

-- piDropTombstoned removes from a rendered row m every field mopts tombstones, and returns the
-- list piTombstones named (nil for none).
local function piDropTombstoned(ctx, m, mopts)
  local tombs = piTombstones(ctx, mopts)
  if tombs then
    for _, f in ipairs(tombs) do m[f] = nil end
  end
  return tombs
end

-- piModelAliasFor is the alias whose declared id a rendered row is: the alias spelled as the id
-- first (the convention every other reader gives the id's own facts), then the first other alias
-- naming it in sorted alias order (codexModelList's rule). A rendered row carries an id, not an
-- alias, and its facts, tombstones included, are keyed by the alias, so they are found through
-- this.
local function piModelAliasFor(p, id)
  if type(p) ~= "table" or type(p.models) ~= "table" or id == nil then return nil end
  if p.models[id] == id then return id end
  local aliases = {}
  for alias, target in pairs(p.models) do
    if type(alias) == "string" and target == id then table.insert(aliases, alias) end
  end
  table.sort(aliases)
  return aliases[1]
end

-- THE SHARED FORM (docs/design/model-lists-and-pickers.md OQ-ML5, ML-D11). A model's routes may
-- share facts written once (the user's `model_facts`, named by a row's `extends`): core lays them
-- under the row's own facts, so model_options.<alias> already holds the merged facts and every
-- row below is FULL. That is all a stock pi gets: pi 1.0.1 accepts `sharedModels` and `extends`
-- and ignores both (measured), so a row relying on them would silently take pi's generic sizes.
-- Only when the agent's pack declares its pi reads the form (ctx.reads_shared_models, from
-- `reads_shared_models` on the program) are the shared facts written once, as `sharedModels`,
-- and each row says `extends` and states only what differs. A row that tombstones a fact the
-- shared facts state stays full: in the shared form, leaving a fact out inherits it.
local function piSame(a, b)
  if type(a) ~= "table" or type(b) ~= "table" then return a == b end
  for k, v in pairs(a) do
    if not piSame(v, b[k]) then return false end
  end
  for k in pairs(b) do
    if a[k] == nil then return false end
  end
  return true
end

-- piSharedFacts renders one `model_shared.<name>` entry as pi model facts, with no provider-wide
-- fallback (the facts belong to the model, not to any route). piModelFacts is passed no provider,
-- so providerOption has none to read.
local function piSharedFacts(ctx, flat)
  local s = {}
  local cw, maxTokens = tonumber(flat.context_window), tonumber(flat.max_tokens)
  if cw then s.contextWindow = cw end
  if maxTokens then s.maxTokens = maxTokens end
  if type(flat.name) == "string" and flat.name ~= "" then s.name = flat.name end
  local facts = piModelFacts(flat, nil, ctx, nil)
  if facts then
    for k, v in pairs(facts) do s[k] = v end
  end
  return s
end

-- piShareRow is the row the models derive writes for the full row m of alias on prov: m itself,
-- unless the pi reading the file takes the shared form and the alias `extends` shared facts, in
-- which case the shared facts are recorded once in sharedOut and the row is `{ id, extends }`
-- plus every field of m that differs from them. A row whose own tombstone (tombs) removes a fact
-- the shared facts state stays full.
local function piShareRow(ctx, prov, alias, m, tombs, sharedOut)
  if not ctx.reads_shared_models or type(prov) ~= "table" or alias == nil then return m end
  local mopts = type(prov.model_options) == "table" and prov.model_options[alias] or nil
  local name = type(mopts) == "table" and mopts.extends or nil
  local flat = type(name) == "string" and type(prov.model_shared) == "table" and prov.model_shared[name] or nil
  if type(flat) ~= "table" then return m end
  local s = piSharedFacts(ctx, flat)
  for _, f in ipairs(tombs or {}) do
    if s[f] ~= nil then return m end
  end
  sharedOut[name] = s
  local row = { id = m.id, extends = name }
  for k, v in pairs(m) do
    if k ~= "id" and not piSame(v, s[k]) then row[k] = v end
  end
  return row
end

-- piMarkShared is the menu file's half of the shared form (ML-D14): for a pi that reads it, a row
-- whose alias `extends` shared facts names them as `extends`, and the facts are recorded once in
-- sharedOut, while the row stays FULL, because yolo's own extension, the menu file's reader,
-- resolves no `extends`. A no-op for a stock pi.
local function piMarkShared(ctx, prov, mopts, m, sharedOut)
  if not ctx.reads_shared_models or type(prov) ~= "table" or type(mopts) ~= "table" then return end
  local name = mopts.extends
  local flat = type(name) == "string" and type(prov.model_shared) == "table" and prov.model_shared[name] or nil
  if type(flat) ~= "table" then return end
  sharedOut[name] = piSharedFacts(ctx, flat)
  m.extends = name
end

local function isLocalEndpoint(url)
  if type(url) ~= "string" then return false end
  return string.find(url, "://localhost") or
         string.find(url, "://127%.0%.0%.1") or
         string.find(url, "://host%.containers%.internal") or
         string.find(url, "://169%.254%.1%.2") or
         string.find(url, "://0%.0%.0%.0")
end

-- THE DISPLAY NAME OF A CATALOG ROW (docs/design/model-lists-and-pickers.md MM-D7): the
-- entry's own `name` fact, or nil so the agent shows its own catalog's name for the id, or the
-- id. NEVER the yolo alias the id sits under: `default` and `fast` are yolo's pointers, and a
-- row named after one showed a model as "default". The fact is read from the alias spelled as
-- the id first, then from any other alias naming the id, in sorted alias order, the precedence
-- codexModelList's rows follow (ML-D6).
--
-- ⚠ DUPLICATED VERBATIM in packs/opencode/derive.lua, packs/pi/derive.lua and
-- packs/omp/derive.lua, because a derive cannot load another file.
-- internal/entrypoint/modeldisplayname_test.go fails when the copies differ.
local function modelDisplayName(prov, id)
  if type(prov) ~= "table" or type(prov.models) ~= "table" then return nil end
  local opts = type(prov.model_options) == "table" and prov.model_options or {}
  local function named(alias)
    local f = opts[alias]
    if type(f) == "table" and type(f.name) == "string" and f.name ~= "" then return f.name end
    return nil
  end
  if prov.models[id] == id and named(id) then return named(id) end
  local aliases = {}
  for alias, target in pairs(prov.models) do
    if type(alias) == "string" and target == id then table.insert(aliases, alias) end
  end
  table.sort(aliases)
  for _, alias in ipairs(aliases) do
    if named(alias) then return named(alias) end
  end
  return nil
end

local function isKiloEndpoint(url)
  if type(url) ~= "string" then return false end
  return string.find(url, "api%.kilo%.ai") ~= nil
end

-- Kilo's gateway catalog (https://api.kilo.ai/api/gateway/models, verified 2026-09-20) spells
-- DeepSeek ids with the `deepseek/` vendor prefix; bare `deepseek-` ids from user configs are
-- rewritten to match (docs/design/gateway-provider-packs.md GP-D4).
local function normalizeKiloModel(modelId)
  if type(modelId) ~= "string" or modelId == "" then return modelId end
  if string.find(modelId, "^deepseek%-") and not string.find(modelId, "/") then
    return "deepseek/" .. modelId
  end
  return modelId
end

-- in_full declares a table this derive regenerates in full — ctx.in_full, the CO13 sentinel
-- (docs/reference/config-ownership.md): its entries track a live table, so one on
-- disk this run did not produce is yolo's own stale output. A table returned without it is
-- one the derive only asserts leaves of. The fallback is for an entrypoint older than the
-- sentinel, which treated every non-empty table as regenerated in full anyway.
-- It covers that direction ONLY: a NEWER entrypoint handed an OLDER copy of this file (packs
-- are staged from the host yolo's embed) sees no declaration and adopts every table leaf by
-- leaf, and only the launch's source-skew check (version.SourceSkew) refuses that pairing.
local function in_full(ctx, t)
  if ctx.in_full then return ctx.in_full(t) end
  return t
end

-- PI'S OWN PROVIDERS (docs/design/pi-codex-provider-shadowing.md OQ-3, ruled 2026-10-05: yolo
-- writes no model entry over any provider an agent has built in, and the agent uses its own
-- list). packs/pi/pack.json's `built_in_providers` names them, and core hands the answer here as
-- ctx.built_in_providers, keyed by yolo provider name: `{ id = <pi's own id> }` where pi reaches
-- the provider through its own client, `false` where pi has the name built in for another plan
-- and none for this one. piOwn returns that value, or nil for a provider pi does not implement,
-- whose catalog row this derive writes as before.
--
-- openai-codex answers as pi's own whatever the table says: it is the original rule (OQ-1,
-- OQ-2), and an entrypoint older than the table must still keep pi's subscription client
-- unshadowed.
local function piOwn(ctx, name)
  if type(name) ~= "string" or name == "" then return nil end
  local own = nil
  if type(ctx.built_in_providers) == "table" then
    own = ctx.built_in_providers[name]
  end
  if own == nil and name == "openai-codex" then
    return { id = "openai-codex" }
  end
  if own == false or type(own) == "table" then
    return own
  end
  return nil
end

-- THE openai-codex MODEL LIST. codexModelList expands the one declaration of it — the
-- `models` and `model_options` packs/codex-auth/pack.json ships on the openai-codex provider,
-- with the user's `providers.openai-codex` merged over it — into the ordered list every
-- consumer presents (docs/design/model-lists-and-pickers.md ML-D1). `p` is
-- ctx.providers["openai-codex"]; anything without a `models` table expands to {}.
--
-- Each declared id is WIRE-TRUE. Its facts come from model_options under the alias spelled
-- as the id: `order` (the map is unordered all the way here, so this is the only order there
-- is; unordered ids go last, by id), `name`, `description`, `context_window`, and
-- `long_context_window`, which means "this model also has a 1M variant". That variant is
-- emitted right after its base as `<id>[1m]`, a CLIENT spelling Claude Code, packs/pi's
-- extension and the wire bridge each strip before the request leaves, and opencode's row
-- names by its base id.
--
-- ⚠ DUPLICATED VERBATIM in packs/claude/derive.lua, packs/codex/derive.lua,
-- packs/opencode/derive.lua and packs/pi/derive.lua, because a derive cannot load another file
-- (the sandbox has no require and no io). internal/entrypoint/codex_model_list_test.go fails
-- when the copies differ, and when any consumer stops reading the declaration.
local function codexModelList(p)
  if type(p) ~= "table" or type(p.models) ~= "table" then return {} end
  local opts = type(p.model_options) == "table" and p.model_options or {}
  local aliases = {}
  for alias in pairs(p.models) do
    if type(alias) == "string" then table.insert(aliases, alias) end
  end
  table.sort(aliases)
  local function text(v)
    if type(v) == "string" and v ~= "" then return v end
    return nil
  end
  -- ONE ROW PER ID, and the alias spelled as the id carries its facts. Another alias naming
  -- the same id (a `default` or `fast` the user added) fills only a fact that row still
  -- lacks, in sorted alias order, so adding one moves nothing. Both of those names sort
  -- before every declared id, and a first-alias-wins walk handed the id the new alias's
  -- facts, which are none (docs/design/model-lists-and-pickers.md ML-D6).
  local rows, byId = {}, {}
  local function absorb(id, alias)
    local r = byId[id]
    if not r then
      r = { id = id }
      byId[id] = r
      table.insert(rows, r)
    end
    local f = type(opts[alias]) == "table" and opts[alias] or {}
    if r.order == nil then r.order = tonumber(f.order) end
    if r.name == nil then r.name = text(f.name) end
    if r.description == nil then r.description = text(f.description) end
    if r.context_window == nil then r.context_window = tonumber(f.context_window) end
    if r.long_context_window == nil then r.long_context_window = tonumber(f.long_context_window) end
  end
  for _, alias in ipairs(aliases) do
    if alias ~= "" and p.models[alias] == alias then absorb(alias, alias) end
  end
  for _, alias in ipairs(aliases) do
    local id = p.models[alias]
    if type(id) == "string" and id ~= "" and id ~= alias then absorb(id, alias) end
  end
  table.sort(rows, function(a, b)
    if a.order and b.order and a.order ~= b.order then return a.order < b.order end
    if a.order and not b.order then return true end
    if b.order and not a.order then return false end
    return a.id < b.id
  end)
  local list = {}
  for _, r in ipairs(rows) do
    table.insert(list, {
      id = r.id,
      name = r.name,
      description = r.description,
      context_window = r.context_window,
    })
    if r.long_context_window then
      table.insert(list, {
        id = r.id .. "[1m]",
        base = r.id,
        name = r.name and (r.name .. " (1M context)"),
        description = r.description and (r.description .. " · 1M context"),
        context_window = r.long_context_window,
      })
    end
  end
  return list
end

-- codexDefault is the model a codex-profile launch starts on, by ONE rule in every consumer:
-- the profile's `model` option unless it is absent or "default", else the first declared id,
-- which is always a base id. nil when the list is empty and the profile names nothing.
local function codexDefault(list, profile)
  local m = type(profile) == "table" and profile.model or nil
  if type(m) == "string" and m ~= "" and m ~= "default" then return m end
  return list[1] and list[1].id
end

-- THE MODELS OF A MULTI-MAKER PROVIDER THIS AGENT CAN CALL. callableModels expands a provider's
-- `models` and `model_options` (for Bedrock, the list a pack's `models` contribution or the
-- user's `providers.<name>` supplies: packs/bedrock ships none, docs/design/model-lists-and-pickers.md
-- MM-D32) into the ordered list of the entries this agent's own client can call
-- (docs/design/bedrock-plumbing.md OQ-BR9). Each entry declares its
-- maker as the `vendor` fact, and the maker is never parsed out of the id. `makers` is the set
-- of vendors this agent's client serves, nil meaning every one, and an entry that declares no
-- vendor (a user's string-form alias) is offered to every agent.
--
-- ONE ROW PER ID, as codexModelList builds it (docs/design/model-lists-and-pickers.md ML-D6):
-- the alias spelled as the id supplies its facts first, and every other alias naming the same
-- id fills only a fact still missing, in sorted alias order. A row's `facts` are those merged
-- model_options strings. The rows are ordered by the `order` fact (declared before undeclared),
-- then by id, so the first row is the provider's declared default among what this agent can
-- call, which is the fallback OQ-BR9's ruling names: "the first model that agent can call".
--
-- ⚠ DUPLICATED VERBATIM in packs/claude/derive.lua, packs/codex/derive.lua,
-- packs/opencode/derive.lua and packs/pi/derive.lua, and callableModels alone in
-- packs/copilot/derive.lua, because a derive cannot load another file (the sandbox has no
-- require and no io). internal/entrypoint/bedrock_model_list_test.go fails when the copies differ.
local function callableModels(p, makers)
  if type(p) ~= "table" or type(p.models) ~= "table" then return {} end
  local opts = type(p.model_options) == "table" and p.model_options or {}
  local aliases = {}
  for alias in pairs(p.models) do
    if type(alias) == "string" then table.insert(aliases, alias) end
  end
  table.sort(aliases)
  local rows, byId = {}, {}
  local function absorb(id, alias)
    local r = byId[id]
    if not r then
      r = { id = id, facts = {} }
      byId[id] = r
      table.insert(rows, r)
    end
    local f = type(opts[alias]) == "table" and opts[alias] or {}
    for k, v in pairs(f) do
      if r.facts[k] == nil and type(v) == "string" and v ~= "" then r.facts[k] = v end
    end
  end
  for _, alias in ipairs(aliases) do
    if alias ~= "" and p.models[alias] == alias then absorb(alias, alias) end
  end
  for _, alias in ipairs(aliases) do
    local id = p.models[alias]
    if type(id) == "string" and id ~= "" and id ~= alias then absorb(id, alias) end
  end
  for _, r in ipairs(rows) do
    r.order = tonumber(r.facts.order)
    r.vendor = r.facts.vendor
  end
  table.sort(rows, function(a, b)
    if a.order and b.order and a.order ~= b.order then return a.order < b.order end
    if a.order and not b.order then return true end
    if b.order and not a.order then return false end
    return a.id < b.id
  end)
  local list = {}
  for _, r in ipairs(rows) do
    if r.vendor == nil or makers == nil or makers[r.vendor] then table.insert(list, r) end
  end
  return list
end

-- callableModel is the model this agent starts on among `list` (callableModels' answer for it):
-- the profile's `model` when it names, as an alias or as an id, an entry this agent can call,
-- or names an id the provider does not list at all (the user's own literal, passed through);
-- else the provider's `default` alias when this agent can call it; else, only when `pick` is
-- set, the first entry this agent can call. nil when none of those applies. A profile `model`
-- naming a listed entry this agent CANNOT call is skipped, never sent: that id is one this
-- agent's client would refuse.
--
-- `pick` is off for an agent whose own default on the service is already one of its models
-- (claude's Bedrock client picks an Anthropic model itself), because yolo picks a model only to
-- make a session valid (docs/design/model-lists-and-pickers.md OQ-ML2, ruled 2026-09-29).
local function callableModel(p, list, profile, pick)
  local models = (type(p) == "table" and type(p.models) == "table") and p.models or {}
  local callable, listed = {}, {}
  for _, e in ipairs(list) do callable[e.id] = true end
  for alias, id in pairs(models) do
    if type(id) == "string" then listed[id] = true end
    if type(alias) == "string" then listed[alias] = true end
  end
  local m = type(profile) == "table" and profile.model or nil
  if type(m) == "string" and m ~= "" and m ~= "default" then
    local id = models[m]
    if type(id) ~= "string" then id = m end
    if callable[id] then return id end
    if not listed[id] then return id end
  end
  local d = models["default"]
  if type(d) == "string" and callable[d] then return d end
  if pick and list[1] then return list[1].id end
  return nil
end

-- THE NATIVE BEDROCK BINDING (docs/design/bedrock-plumbing.md §6.2, the native half of OQ-BR5;
-- OQ-BR1: `-p bedrock` puts an agent on Bedrock through its OWN Bedrock client where it has one).
-- pi has one: pi-ai's built-in provider `amazon-bedrock` on its `bedrock-converse-stream` API.
-- Every fact below was read from pi 0.99.1, the copy the launcher installs, on 2026-09-29, and
-- never run (@earendil-works/pi-ai/dist, beside pi-coding-agent's own dist):
--
--   - providers/amazon-bedrock.js registers `amazon-bedrock` on bedrockConverseStreamApi() and
--     resolves its credential from a stored key, AWS_BEARER_TOKEN_BEDROCK, AWS_PROFILE, an access
--     key pair, the container-credentials variables (aws-auth's pointer) or a web identity file;
--   - api/bedrock-converse-stream.js takes the region from an inference-profile ARN, else the
--     options, AWS_REGION or AWS_DEFAULT_REGION, else the model's catalog endpoint region, else
--     us-east-1; so a region the PROVIDER declares must reach pi's environment (yolo.env below);
--   - core/provider-composer.js applyModelsJson accepts a models.json row for a built-in
--     provider that carries only `models`, and modelFromJson takes each such model's `api` and
--     `baseUrl` from pi's own catalog, so the row names neither and the models stay on Converse.
--     A row whose id pi's catalog also holds REPLACES that entry, and facts the row does not
--     declare fall to pi's defaults (a 128,000-token window, a 16,384-token output cap, text
--     only, no reasoning, zero cost). So the same rows also ride the model-lists surface,
--     marked `keep_catalog`, and yolo's extension registers pi's catalog with each row merged
--     over its own entry field by field (docs/design/model-lists-and-pickers.md OQ-ML4,
--     ML-D12). A row naming a catalog id is written as a `modelOverrides` entry instead, which
--     pi itself merges over that entry (ML-D13, at the native row below).
--
-- The models are every entry of the list (Converse serves each shipped maker's), the session
-- starts on the list's first or the one a profile names, and only the selected provider, on pi's
-- own transport, is bound: a via profile (`bedrock-bridge`) gets the via row instead, which speaks
-- the same Converse to the bridge (piViaApi below), and the bridge signs it for the region it
-- composes runtime's URL from (docs/design/wire-bridge-gateway.md WG-I36, WG-I39, WG-I48).
local piBedrockProvider = "amazon-bedrock"

-- piViaApi is the api pi's via row speaks to its via route (docs/design/wire-bridge-gateway.md
-- WG-I49). On a Bedrock provider it is pi's own Converse client, `bedrock-converse-stream`, which
-- the bridge signs and passes through to runtime's Converse route (WG-I48): every maker Bedrock
-- serves, Claude models included, reaches pi on the API pi's own amazon-bedrock provider uses, and
-- the row's apiKey (the caller token) goes as a bearer, so pi signs nothing (WG-I36). It replaces
-- chat-completions on that row rather than sitting beside it: a row has one api. Every other
-- provider's via row stays on chat-completions, the wire the route passes through to its
-- `openai` endpoint. Read from pi 1.0.4's source (core/provider-composer.js, which dispatches a row
-- with this api and no built-in base provider; api/bedrock-converse-stream.js, which sends the key
-- as `Authorization: Bearer` and takes a non-runtime baseUrl as its endpoint), not measured.
local function piViaApi(prov)
  if type(prov) == "table" and prov.platform == "aws-bedrock" then
    return "bedrock-converse-stream"
  end
  return "openai-completions"
end

local function piNativeBedrock(ctx)
  return ctx.selected_platform == "aws-bedrock" and (ctx.via_url or "") == ""
end

-- piNativeBedrockEntry is the provider name of the ACTIVE SET entry pi reaches through its own
-- Bedrock client, or nil (docs/design/active-provider-sets.md AP-P1: every entry is live, not
-- only the primary). The primary when piNativeBedrock holds; else the first later entry on the
-- aws-bedrock platform, which carries no via (a via entry may sit only first, AP-D9). A set names
-- each platform once (AP-D12), so there is at most one: pi has ONE amazon-bedrock provider, one
-- AWS_REGION and one AWS credential chain.
local function piNativeBedrockEntry(ctx)
  if piNativeBedrock(ctx) then
    return ctx.selected_provider
  end
  if type(ctx.active_set) == "table" then
    for i, e in ipairs(ctx.active_set) do
      if i > 1 and e.platform == "aws-bedrock" then
        return e.provider
      end
    end
  end
  return nil
end

-- models: the catalog. Returning {} writes no row and leaves the surface's declared default,
-- `{"providers": {}}` (packs/pi/pack.json; docs/reference/host-agent-environment.md HC-D1), because
-- pi 0.87.1's ModelsConfigSchema requires `providers` and reports a file without it as a
-- "models.json error" at every start. A pi-only jail reaches this with a non-empty table:
-- openai-codex is its only provider and is never catalogued, below.
yolo.derive("pi", "models", function(ctx)
  if not ctx.providers or next(ctx.providers) == nil then
    return {}
  end
  local providers = {}
  -- The shared facts rows `extends`, written once (piShareRow), only for a pi that reads them.
  local sharedModels = {}
  for name, prov in pairs(ctx.providers) do
    -- A PROVIDER PI HAS BUILT IN IS NEVER CATALOGUED HERE (piOwn;
    -- docs/design/pi-codex-provider-shadowing.md OQ-3): pi uses its own client, address and model
    -- list for it, and a row written from yolo's declaration replaces them. That is how
    -- openai-codex was shadowed first (OQ-1, OQ-2): packs/codex-auth declares a Responses
    -- address on it, and the row sent the ambient OPENAI_API_KEY to the subscription's backend.
    -- The settings derive selects pi's own provider instead.
    local native = (piOwn(ctx, name) ~= nil)
    local baseUrl, api = nil, nil
    if not native then
      baseUrl, api = piReachable(prov)
    end
    -- VIA (docs/design/wire-bridge-gateway.md OQ-WG6/WG7): when this agent's active profile
    -- routes through a service, the SELECTED provider's row points at the per-agent route the
    -- service serves, and speaks there what the route passes through (piViaApi): chat-completions
    -- to the provider's own `openai` endpoint, or, on a Bedrock provider, Bedrock's own Converse
    -- (WG-I49). Every other row is untouched: via is
    -- one profile's choice, and only the selected provider rides it. A provider pi has built in
    -- gets no via row either, since the row would be a model entry over pi's own (OQ-3), and
    -- the launch says the via has no effect on pi (wirebridged.ViaRouteGate).
    local viaRow = (not native and ctx.via_url ~= nil and ctx.via_url ~= "" and
      name == ctx.selected_provider)
    if viaRow then
      baseUrl, api = ctx.via_url, piViaApi(prov)
    end
    -- A BEDROCK PROVIDER GETS NO GENERIC ROW, even one a user gave an `openai` endpoint: the row
    -- carries one key, and Bedrock's credential is the AWS chain, which only pi's own
    -- amazon-bedrock client signs with (the native row below). A via row still rides the
    -- bridge, which signs for it: pi's Converse client sends the row's key, the bridge's caller
    -- token, as a bearer, and the bridge signs with its own chain (WG-I36).
    if baseUrl and not viaRow and type(prov) == "table" and prov.platform == "aws-bedrock" then
      baseUrl = nil
    end
    if baseUrl then
      local isKilo = (name == "kilo" or isKiloEndpoint(baseUrl))
      local modelList = {}
      local cw = nil
      local maxTokens = nil
      if type(prov.options) == "table" then
        cw = tonumber(prov.options.context_window or prov.options.max_context_tokens)
        maxTokens = tonumber(prov.options.max_tokens or prov.options.max_output_tokens)
      end
      local entryProfile = piProfileFor(ctx, name)
      if not cw and entryProfile then
        cw = tonumber(entryProfile.context_window or entryProfile.max_context_tokens)
      end
      if not maxTokens and entryProfile then
        maxTokens = tonumber(entryProfile.max_tokens or entryProfile.max_output_tokens)
      end
      if type(prov.models) == "table" then
        local aliases = {}
        for alias in pairs(prov.models) do
          table.insert(aliases, alias)
        end
        table.sort(aliases)
        for _, alias in ipairs(aliases) do
          local rawModelId = prov.models[alias]
          local modelId = isKilo and normalizeKiloModel(rawModelId) or rawModelId
          -- `name` is the entry's own display name, or none, so pi shows the id (MM-D7). Never
          -- the alias: a row under `default` showed as "default".
          local m = { id = modelId, name = modelDisplayName(prov, rawModelId) }
          local mopts = type(prov.model_options) == "table" and prov.model_options[alias] or nil
          local modelCw = cw
          local modelMaxTokens = maxTokens
          if type(mopts) == "table" then
            modelCw = tonumber(mopts.context_window or mopts.max_context_tokens) or modelCw
            modelMaxTokens = tonumber(mopts.max_tokens or mopts.max_output_tokens) or modelMaxTokens
          end
          if modelCw then
            m.contextWindow = modelCw
          end
          if modelMaxTokens then
            m.maxTokens = modelMaxTokens
          end
          local facts = piModelFacts(mopts, prov, ctx, name)
          if facts then
            for k, v in pairs(facts) do m[k] = v end
          end
          local wireId = piWireId(mopts)
          if wireId then
            m.wireId = isKilo and normalizeKiloModel(wireId) or wireId
          end
          -- THE ROW'S OPENROUTER PIN, as pi's own `compat.openRouterRouting`, which pi merges over
          -- the provider's compat block (mergeCompat) and sends as the request's `provider` field.
          -- The model-lists registration lowers the same pin in the extension; a row written only
          -- here would otherwise be silently unpinned (`yolo check` names a pin no request carries).
          local routing = type(prov.model_routing) == "table" and prov.model_routing[alias] or nil
          if type(routing) == "table" and next(routing) ~= nil then
            m.compat = m.compat or {}
            m.compat.openRouterRouting = routing
          end
          -- A tombstoned fact (ML-D10) is left out, the provider-wide fallback included, so pi
          -- applies its own default for the field.
          local tombs = piDropTombstoned(ctx, m, mopts)
          table.insert(modelList, piShareRow(ctx, prov, alias, m, tombs, sharedModels))
        end
      end
      if #modelList == 0 and isKilo and entryProfile and entryProfile.model then
        local modelId = normalizeKiloModel(entryProfile.model)
        local m = { id = modelId, name = entryProfile.model }
        if cw then
          m.contextWindow = cw
        end
        if maxTokens then
          m.maxTokens = maxTokens
        end
        table.insert(modelList, m)
      end
      local entry = {
        baseUrl = baseUrl,
        api = api,
      }
      -- THE KEY IS OMITTED WHEN THERE ARE NO MODELS, and that is a hard requirement rather
      -- than tidiness: pi's `models` is an optional ARRAY (ProviderConfigSchema), an empty
      -- Lua table marshals back as a JSON OBJECT (luahook/marshal.go — `{}` is ambiguous in
      -- Lua and the config model resolves it to the object), and a schema failure does not
      -- drop the offending ROW, it discards the WHOLE FILE and returns an empty provider
      -- map. So one address-only provider deleted every other provider's catalog row, which
      -- surfaced as `models: must be array` plus "No models match pattern" for a model the
      -- same file named. Every provider that declares an address and no model list is in
      -- this class: kilo whenever no profile names one, and a user's own `endpoints.openai`
      -- (openai-codex was too, and is now never catalogued at all — see the loop's head).
      -- Omitting it is also the right STATEMENT — pi merges a models.json row into its
      -- built-in catalog for that provider (core/provider-composer.js, applyModelsJson),
      -- so "no models of my own" leaves pi's own list intact and still applies the address.
      -- packs/omp/derive.lua guards the same way for the same reason.
      if #modelList > 0 then
        entry.models = modelList
      end
      -- The provider's own compat facts, translated (piCompatFields). Emitted for ANY
      -- provider that declares them and for no provider that does not — this is the one
      -- place the block is attached, and it is attached by declaration alone.
      local compat = piCompatBlock(prov, ctx, name)
      if compat then
        entry.compat = compat
      end
      -- D11: pi has no `apiKeyEnv` field — ProviderConfigSchema is name, baseUrl, apiKey,
      -- api, oauth, headers, compat, authHeader, models, modelOverrides, and nothing in the
      -- package reads one, so the name we used to write here was dead configuration that
      -- read as the thing delivering the credential. pi's env indirection is the config-value
      -- syntax ON apiKey (`${VAR}`; docs/custom-provider.md — the maintainer's own hand-written
      -- models.json uses it), and pi expands it at read time, so yolo writes the reference
      -- verbatim and the consumer resolves it. For an unkeyed local provider, pi filters out
      -- models without a credential unless a dummy apiKey is provided (docs/research/local-model-endpoints.md).
      --
      -- A VIA ROW SENDS THE VIA SERVICE'S CALLER TOKEN, never the provider's key: the service
      -- adds that upstream itself, and demands this launch's token of every caller
      -- (docs/reference/wire-bridge.md WB-D18). ctx.via_api_key_env_name names the variable;
      -- an entrypoint older than the field hands nil, and the row then keeps the provider's
      -- reference as it did before.
      local viaKey = viaRow and ctx.via_api_key_env_name or nil
      if viaKey ~= nil and viaKey ~= "" then
        entry.apiKey = "${" .. viaKey .. "}"
      elseif prov.api_key_env_name then
        entry.apiKey = "${" .. prov.api_key_env_name .. "}"
      elseif prov.api_key then
        entry.apiKey = prov.api_key
      elseif type(prov.options) == "table" and prov.options.api_key then
        entry.apiKey = prov.options.api_key
      elseif isLocalEndpoint(baseUrl) then
        entry.apiKey = "local"
      end
      providers[name] = entry
    end
  end
  -- The native Bedrock row (piNativeBedrock above): `models` alone, no baseUrl, no api and no
  -- apiKey, so each model stays on pi's own Converse client and pi resolves the AWS credential.
  -- Each model carries the facts the list declares for it, read by the same piModelFacts every
  -- other row uses. A list with nothing in it writes no row: pi's `models` must be a non-empty
  -- array or the whole file is discarded (see the `models` note above). The row is the set's
  -- Bedrock entry's wherever it sits (piNativeBedrockEntry), so pi on [zai, bedrock] can switch
  -- to a Bedrock model its own catalog lacks.
  --
  -- A ROW NAMING A CATALOG ID IS AN OVERRIDE (docs/design/model-lists-and-pickers.md OQ-ML4, the
  -- models.json half): pi's models.json `models` entry REPLACES the catalog entry of its id, so a
  -- row stating no thinking levels lost pi's (`--thinking xhigh` clamped to high), while its
  -- `modelOverrides` entry merges over that entry field by field (pi 1.0.1 core/provider-composer.js,
  -- applyModelOverride, which keeps the catalog's thinkingLevelMap and takes each cost rate
  -- separately). So a row is written as an override of the facts it states, and keeps every other
  -- catalog fact in pi itself, with no patch and whether or not yolo's extension loads. Four rows
  -- stay `models` rows, written in full: one stating `thinking` levels (the override layer cannot carry their nulls, ML-D17), one naming a `base` (a variant id, which the catalog lacks
  -- by its own declaration), one naming a `wire_id` (a client spelling, likewise), and one with a
  -- tombstone, which an override, merged over the catalog, cannot express. An id the catalog lacks
  -- and that says none of these is offered through the keep_catalog registration the model-lists
  -- derive writes for the same rows; without yolo's extension, pi does not list it.
  local bedrockName = piNativeBedrockEntry(ctx)
  if bedrockName and providers[piBedrockProvider] == nil then
    local p = ctx.providers[bedrockName]
    local modelList, overrides = {}, {}
    for _, e in ipairs(callableModels(p, nil)) do
      local alias = piModelAliasFor(p, e.id)
      local mopts = alias and type(p.model_options) == "table" and p.model_options[alias] or nil
      local cw, maxTokens = tonumber(e.facts.context_window), tonumber(e.facts.max_tokens)
      local wireId = piWireId(e.facts)
      local hasBase = type(e.facts.base) == "string" and e.facts.base ~= ""
      local hasLevels = type(e.facts.thinking_levels) == "string" and e.facts.thinking_levels ~= ""
      if not hasBase and not wireId and not hasLevels and piTombstones(ctx, mopts) == nil then
        local o = { name = e.facts.name, contextWindow = cw, maxTokens = maxTokens }
        local facts = piModelFacts(e.facts, p, ctx, bedrockName, true)
        if facts then
          for k, v in pairs(facts) do o[k] = v end
        end
        -- Written even with nothing stated (`{}`, a no-op over the catalog), so the row still
        -- names every model the list declares and the selection's provider has its row.
        overrides[e.id] = o
      else
        local m = { id = e.id, name = e.facts.name or e.id }
        if cw then m.contextWindow = cw end
        if maxTokens then m.maxTokens = maxTokens end
        local facts = piModelFacts(e.facts, p, ctx, bedrockName)
        if facts then
          for k, v in pairs(facts) do m[k] = v end
        end
        m.wireId = wireId
        local tombs = piDropTombstoned(ctx, m, mopts)
        table.insert(modelList, piShareRow(ctx, p, alias, m, tombs, sharedModels))
      end
    end
    local entry = {}
    if #modelList > 0 then entry.models = modelList end
    if next(overrides) ~= nil then entry.modelOverrides = overrides end
    if next(entry) ~= nil then
      providers[piBedrockProvider] = entry
    end
  end
  if next(providers) == nil then
    return {}
  end
  if next(sharedModels) ~= nil then
    return { providers = in_full(ctx, providers), sharedModels = in_full(ctx, sharedModels) }
  end
  return { providers = in_full(ctx, providers) }
end)

-- declaredModelIds lists the selected provider's declared model ids, sorted and distinct, as
-- the text a refusal quotes when it names what the provider does offer ("it declares: …"). One
-- function, so profileModel's refusal and subagentModel's below cannot describe one provider's
-- list two ways.
local function declaredModelIds(ctx)
  local p = ctx.providers and ctx.providers[ctx.selected_provider] or nil
  local models = type(p) == "table" and type(p.models) == "table" and p.models or nil
  local ids, seen = {}, {}
  if models then
    for _, modelId in pairs(models) do
      if type(modelId) == "string" and modelId ~= "" and not seen[modelId] then
        seen[modelId] = true
        table.insert(ids, modelId)
      end
    end
  end
  if #ids == 0 then return "(none)" end
  table.sort(ids)
  return table.concat(ids, ", ")
end

-- profileModel is THE resolution of a model a profile NAMES explicitly — its `model` option,
-- which carries the provider's declared default when the profile states none — and the ONE
-- home of the fail-closed rule: the value is resolved through the SAME ladder the generic
-- branch below has always used, and a value that ladder cannot resolve REFUSES the render
-- rather than being written. subagentModel, below, resolves a `subagents` value through this
-- same ladder.
--
-- The ladder, in order (docs/reference/providers.md OQ-CS4, OQ-XM1):
--
--   1. `yolo.model_for(value, ctx.selected_provider)` — the value as an ALIAS, the id under it;
--   2. the value as one of the provider's declared IDS (the profile naming an exact id);
--   3. `yolo.model_for("default", ...)` — the provider's declared `default` alias, the fallback
--      when neither the alias nor exact id resolves.
--
-- pi matches a model id EXACTLY against the provider's list, so an unresolved alias — the
-- defect this closes, `openrouter/deepseek-floor` for the alias `deepseek-floor` whose id is
-- `deepseek/deepseek-v4.1-flash:floor` — starts every child on the wrong model or refuses them
-- with `Unknown subagent model`. Writing it is never right, so when even the ladder resolves
-- nothing yolo refuses the whole render, naming the provider, the option and the ids the
-- provider does declare.
--
-- A provider that declares NO models has no list to resolve against: yolo cannot judge an id
-- for a provider pi runs on its own catalog, so the value passes through as pi's own id. That is
-- the case the raw-id pin (`profiles.<p>.model` set to an id pi knows) relies on, and it is why
-- only a provider WITH a declared list can (and must) refuse.
--
-- permitMiss is true under an `only` (packload's models_only): the composed `models` map is then
-- the OVERRIDE a pack or the user declared, so a profile model it dropped is not a
-- misconfiguration — the caller falls back to that list's own default entry (docs/design/
-- model-lists-and-pickers.md §7.2), which is why the miss returns nil instead of refusing there.
local function profileModel(ctx, value, permitMiss)
  local provName = ctx.selected_provider
  local p = ctx.providers and ctx.providers[provName] or nil
  local models = type(p) == "table" and type(p.models) == "table" and p.models or nil
  if not models or next(models) == nil then
    return value
  end
  local _, id = yolo.model_for(value, provName)
  if id then return id end
  for _, modelId in pairs(models) do
    if modelId == value then return value end
  end
  if value ~= "default" then
    _, id = yolo.model_for("default", provName)
    if id then return id end
  end
  if permitMiss then return nil end
  error(string.format(
    "the active profile \"%s\" sets the `model` option to \"%s\", which is neither a model "..
    "alias nor a model id of provider \"%s\" (it declares: %s), so yolo refuses to write a "..
    "model pi cannot resolve — pi matches a model id EXACTLY against the provider's list, and "..
    "an unresolved value starts children on the wrong model or fails them with `Unknown "..
    "subagent model`. Point the profile's `model` at one of those ids, or declare the alias "..
    "under providers.%s.models.",
    ctx.profile_name or "", value, provName, declaredModelIds(ctx), provName))
end

-- subagentDecl reads the active profile's `subagents` DECLARATION off ctx
-- (profiles.<name>.subagents -> DeriveCtx.Subagents): what the user says this profile's
-- child agents run on. It is the ONE input to the block below that yolo cannot infer, and
-- it exists because it cannot be inferred — a role pin per parent MODEL is not a function of
-- the parent's provider (the old static map keyed there), and a reduced-window child's
-- full-window sibling is not a function of anything yolo can see, so the user writes it
-- down.
--
-- nil when the profile declares nothing — including on an entrypoint older than the field,
-- where ctx.subagents is simply absent — which leaves piSubagents exactly the block it wrote
-- before this existed. An empty declaration (no `default`, no `roles`) is nil too; the config
-- layer refuses one, so this only guards a table this build did not compose.
local function subagentDecl(ctx)
  local d = ctx.subagents
  if type(d) ~= "table" then return nil end
  local default = d.default
  if type(default) ~= "string" or default == "" then default = nil end
  local roles = {}
  if type(d.roles) == "table" then
    for role, v in pairs(d.roles) do
      if type(role) == "string" and role ~= "" and type(v) == "string" and v ~= "" then
        roles[role] = v
      end
    end
  end
  if not default and next(roles) == nil then return nil end
  return { default = default, roles = roles }
end

-- subagentModel resolves ONE declared subagent model the way fix 6 resolves a profile's
-- `model` option: the SAME ladder (profileModel), so an alias becomes pi's real id and a value
-- the ladder cannot resolve REFUSES the render rather than reaching pi. `where` names the
-- declaration the value came from (`subagents.default`, `subagents.roles.worker`), so the
-- refusal points at the config line to fix; the ids the provider DOES declare are quoted too.
--
-- A provider that declares no model list passes the value through verbatim, exactly as
-- profileModel does for the `model` option: yolo has no list to judge an id against for a
-- provider pi runs on its own catalog. Only a provider WITH a declared list can refuse.
local function subagentModel(ctx, value, where)
  local id = profileModel(ctx, value, true)
  if id then return id end
  error(string.format(
    "the active profile \"%s\" declares %s = \"%s\", which is neither a model alias nor a "..
    "model id of provider \"%s\" (it declares: %s) — pi matches a model id EXACTLY against "..
    "the provider's list, so an unresolved value fails every child with `Unknown subagent "..
    "model`. Point %s at one of those ids, or remove it.",
    ctx.profile_name or "", where, value, ctx.selected_provider or "", declaredModelIds(ctx),
    where))
end

-- piSubagents is pi-subagents' `subagents` block for the launch's provider, the same shape
-- for EVERY provider (docs/reference/providers.md#oq-xm3, ruled 2026-09-28,
-- which also answered the since-deleted pi-model-selection-ux.md's OQ-PM1). The maintainer: "always
-- the default … unless there's some very clear exception stated. And regardless, it
-- shouldn't be able to cross providers."
--
--   - defaultModel is `<provider>/<model>`, the model the chat selection below starts on, so
--     a child agent that names no model starts where its parent does. When the profile
--     DECLARES a `subagents.default`, that model is used instead
--     (profiles.<name>.subagents, resolved through profileModel like the `model` option), so
--     one parent model can hand its children a different model of the same provider — the
--     reduced-window case, where the user writes the full-window sibling's model down rather
--     than yolo guessing it (fix 9: no window arithmetic, no sibling selection). When yolo
--     can name no default at all (a provider with no model list whose profile names none,
--     or a list with no alias the profile resolves to), the key is TOMBSTONED rather than
--     omitted: a lower layer's value, such as a host settings.json holding a codex policy,
--     would otherwise hand the child another provider's model, and pi-subagents only WARNS
--     about an inherited model outside the scope (0.35.1 src/runs/shared/model-scope.ts,
--     checkModelScope). With it deleted the child inherits the parent session's model,
--     which is on this provider.
--   - agentOverrides and modelScope.agents carry the declared ROLE pins
--     (subagents.roles.<role>), each resolved to `<provider>/<id>`: the role's model, and an
--     agent scope allowing exactly that one model, so a role cannot run anywhere else. Both
--     are OMITTED when the profile pins no role, which leaves pi-subagents' own per-role
--     configuration — and the provider-wide scope below — exactly as it was. This is the
--     half a static map keyed on the parent's PROVIDER could not express: two profiles on
--     one provider pin different roles.
--   - modelScope is enforced and strict over `ids`, the provider's configured models, EXACTLY
--     (ML-D5: never a family glob written down a second time), so a child may name another
--     model of this provider, the stated exception, and never one of another. pi-subagents'
--     globToRegExp escapes `[` and `]` before it turns `*` into `.*`, so
--     `openai-codex/<id>[1m]` matches literally. The callers hand ids ONLY where the list
--     refuses: under an `only`, and on openai-codex, whose list is everything the subscription
--     serves (docs/design/model-lists-and-pickers.md OQ-MM3, ruled 2026-10-15: "if there's no
--     only here, I think that manual ID should go through and it will work or not"). A list no
--     `only` narrowed hands none, and the scope is the whole provider, below.
--   - NO CONFIGURED MODELS scopes the whole provider, `<provider>/*`, and never writes an
--     empty allow: pi-subagents REFUSES the settings file over an empty `allow`
--     (parseModelScopeConfig, "expected a non-empty array of patterns"), and an enforced
--     scope with none would refuse every child anyway. `*` becomes `.*`, which crosses the
--     slashes of an id such as kilo's `deepseek/deepseek-v4.1-flash`, and still never
--     another provider's prefix. That is the recorded implementation decision
--     (XM-D4, docs/reference/providers.md#XM-D4).
--
-- A computed key, not a selection one: the selection lifts scalars and arrays of scalars
-- only (docs/reference/providers.md, Selection), and this is an object. So it is
-- re-asserted every boot while a profile is active, and a switch to another provider
-- replaces each leaf yolo names, the allow array whole. A deselect writes nothing, and the
-- block goes with the rest of the computed layer.
local function piSubagents(ctx, provider, model, ids)
  local decl = subagentDecl(ctx)
  if decl and decl.default then
    model = subagentModel(ctx, decl.default, "`subagents.default`")
  end
  local sub = { defaultProvider = provider }
  if model then
    sub.defaultModel = provider .. "/" .. model
  else
    sub.defaultModel = ctx.tombstone
  end
  local allow = {}
  for _, id in ipairs(ids) do
    table.insert(allow, provider .. "/" .. id)
  end
  if #allow == 0 then
    allow = { provider .. "/*" }
  end
  local scope = { enforce = true, strict = true, allow = allow }
  if decl and next(decl.roles) ~= nil then
    local overrides, agents = {}, {}
    for role, value in pairs(decl.roles) do
      local qualified = provider .. "/" .. subagentModel(ctx, value, "`subagents.roles." .. role .. "`")
      overrides[role] = { model = qualified }
      agents[role] = { enforce = true, strict = true, allow = { qualified } }
    end
    sub.agentOverrides = overrides
    scope.agents = agents
  end
  sub.modelScope = scope
  return sub
end

-- THE ACTIVE SET (docs/design/active-provider-sets.md, OQ-AP1 to OQ-AP3 ruled 2026-09-29). pi
-- is SET-CAPABLE (packs/pi/pack.json's `provider_sets`): `-p pi=zai,openrouter` or
-- `"profile": {"pi": ["zai", "openrouter"]}` makes every listed provider live in one
-- session, and ctx.active_set carries the entries in order. The first entry, the PRIMARY, is
-- ctx.selected_provider and ctx.profile as it always was, so the settings derive below answers
-- for it unchanged; piSetSettings then widens that answer to the set, and a set of one returns
-- it untouched (AP-P1: byte-identical to a single profile).
--
-- piSetRun is one entry's run of pi's scoped picker (enabledModels): the entry's own list, its
-- default leading (§4.4). openai-codex writes no enabledModels of its own (ML-D2), so in a set of
-- more than one its declared BASE ids are added (AP-D6): the `[1m]` variants are left out,
-- because enabledModels are minimatch patterns, in which `[1m]` is a character class that
-- would match an id ending in "1" or "m" rather than the variant, and the variants stay one Tab
-- away in pi's "all" view.
local function piSetRun(ctx, out)
  local sel = out.selection
  if type(sel.enabledModels) == "table" then
    return sel.enabledModels
  end
  if sel.defaultProvider ~= "openai-codex" then
    return nil
  end
  local base = {}
  for _, e in ipairs(codexModelList(ctx.providers and ctx.providers["openai-codex"])) do
    if not e.base then
      table.insert(base, e.id)
    end
  end
  local run = {}
  for _, id in ipairs(base) do
    if id == sel.defaultModel then
      table.insert(run, "openai-codex/" .. id)
    end
  end
  for _, id in ipairs(base) do
    if id ~= sel.defaultModel then
      table.insert(run, "openai-codex/" .. id)
    end
  end
  return run
end

-- piEntryCtx is a copy of ctx whose selection is the later active-set entry e. It carries no via:
-- a via entry may sit only first (AP-D9), and its route is the primary's.
local function piEntryCtx(ctx, e)
  local ectx = {}
  for k, v in pairs(ctx) do
    ectx[k] = v
  end
  ectx.selected_provider = e.provider
  ectx.selected_platform = e.platform
  ectx.profile_name = e.profile_name
  ectx.profile = e.profile
  ectx.via_url = ""
  ectx.via_api_key_env_name = ""
  return ectx
end

-- piSetSettings widens the primary's settings (out) to pi's whole active set: enabledModels is
-- the primary's run, then each later entry's run in set order (§4.4), and pi-subagents'
-- modelScope allows the union of every entry's scope, so a child may run on any provider in the
-- set and on none outside it (§4.6, AP-D5). defaultProvider, defaultModel and subagents'
-- defaultModel stay the primary's: a fresh session starts where the first entry says, and a
-- model the user saved on any entry is never steered (OQ-ML2). The primary profile's role pins
-- (subagents.agentOverrides and modelScope.agents) stay the primary's too, for the same reason:
-- a child's role is one profile's declaration, and the set widens which providers a child MAY
-- use, never which model a role gets.
--
-- Each later entry is answered by settingsFor ITSELF, over a copy of ctx whose selection is
-- that entry's, so every rule the primary follows (a provider pi lists itself, a kilo id, a
-- provider with no model list) answers for it too, with no second copy of any of them. The copy
-- carries no via: a via entry may sit only first (AP-D9), and its route is the primary's.
local function piSetSettings(ctx, out, settingsFor)
  local set = ctx.active_set
  if type(set) ~= "table" or #set < 2 or type(out) ~= "table" or type(out.selection) ~= "table" then
    return out
  end
  local enabled, allow, seenRun, seenAllow = {}, {}, {}, {}
  local function add(list, into, seen)
    if type(list) ~= "table" then return end
    for _, v in ipairs(list) do
      if not seen[v] then
        seen[v] = true
        table.insert(into, v)
      end
    end
  end
  local function scopeOf(o)
    local sub = o.subagents
    if type(sub) == "table" and type(sub.modelScope) == "table" then
      return sub.modelScope.allow
    end
    return nil
  end
  add(piSetRun(ctx, out), enabled, seenRun)
  add(scopeOf(out), allow, seenAllow)
  for i = 2, #set do
    local ectx = piEntryCtx(ctx, set[i])
    local eo = settingsFor(ectx)
    if type(eo) == "table" and type(eo.selection) == "table" then
      add(piSetRun(ectx, eo), enabled, seenRun)
      add(scopeOf(eo), allow, seenAllow)
    end
  end
  if #enabled > 0 then
    out.selection.enabledModels = enabled
  end
  if type(out.subagents) == "table" and #allow > 0 then
    -- The scope is rebuilt over the UNION allow, and the primary's per-role agent scopes
    -- (piSubagents' modelScope.agents, from the profile's `subagents.roles`) are carried
    -- across unchanged: they stay the primary's, as defaultProvider, defaultModel and
    -- subagents' defaultModel do (OQ-ML2). The union's own entries are the global allows the
    -- `allow` above already widened, so a role model still passes the global check.
    local prev = out.subagents.modelScope
    out.subagents.modelScope = { enforce = true, strict = true, allow = allow }
    if type(prev) == "table" and type(prev.agents) == "table" then
      out.subagents.modelScope.agents = prev.agents
    end
  end
  return out
end

-- The selection — defaultProvider and defaultModel, pi's OWN selection keys, verified from
-- the published package the launcher installs (pi 0.84.4, npm-extracted, the CLI never
-- run): dist/core/settings-manager.d.ts:71-72 declares the pair, the ids match EXACTLY
-- (`===`) against the provider's model list, and pi's own interactive writer persists
-- exactly this pair (core/settings-manager.js:460-475) — so the pair this writes is
-- byte-for-byte the shape pi itself would write, never a yolo spelling of it
-- (docs/reference/providers.md §3 pi row). Two verification notes that shaped the
-- surface rather than this function: a project-scope twin (.pi/settings.json in the
-- working directory) deep-merges over the global file, so the GLOBAL file is the right
-- surface for a jail-wide default; and pi resolves a saved default only when the
-- provider's credential is configured, which is D11's `apiKey: "${VAR}"` fix, already
-- landed in the catalog half above.
--
-- The pair travels under the RESERVED `selection` key of the computed layer, exactly as
-- codex's does (packs/codex/derive.lua), and for the same reason. A plain computed key is
-- re-asserted by every boot — right for models.json, which is yolo's own output, and
-- exactly wrong for a model the user can change interactively mid-session — so a key yolo
-- re-asserted would silently revert their choice on the next launch
-- (docs/reference/providers.md §5.1, the hazard OQ-CS2 names). The stateful render
-- takes the namespace, decides per key — write on activation, never on absence, and a
-- user's interactive edit stands until a NEW selection value differs from the last one
-- yolo wrote — and lifts the winners onto the surface root, so settings.json shows
-- defaultProvider/defaultModel at top level where pi reads them. The namespace is an
-- implementation detail of the layer, never of the file.
--
-- OQ-CS2 is the GUARD, not a default: when no profile is active at pi's CLI name, nothing
-- selection-shaped is written — not a default, not a clear; the no-profile case is the
-- agent's own (pi's own persisted interactive choice stands). And when the selected
-- provider is not pi-reachable, the SAME gate that keeps it out of the catalog above keeps
-- it out of the selection: no keys at all, never a defaultProvider naming a provider whose
-- catalog row the same gate dropped.
--
-- defaultModel is the id under the alias the active profile's `model` option names
-- (OQ-CS4: what an option means is the derive's business, and for pi that meaning is a
-- key of the provider's own models table), falling back to the provider's declared
-- `default` alias when the profile carries no option (OQ-CS3: the fallback is the
-- derive's business, and `default` stays an ordinary open-vocabulary alias). It is
-- omitted when the provider declares no models or names no such alias, leaving pi to
-- resolve its own model within the named provider — model ids must match the provider's
-- list exactly, so guessing one would be a selection pi refuses at resolution time.
--
-- piSettingsFor answers for ONE entry, ctx's selected provider; the registration below it widens
-- the answer to pi's whole active set (piSetSettings).
local function piSettingsFor(ctx)
  if ctx.selected_provider == nil or ctx.selected_provider == "" then
    return {}
  end
  local p = ctx.providers and ctx.providers[ctx.selected_provider] or nil
  -- openai-codex is Pi's built-in subscription provider, so the catalog above writes NO
  -- row for it (docs/design/pi-codex-provider-shadowing.md OQ-1). Its address, wire and
  -- model definitions are the ones packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js registers: the
  -- broker-backed OAuth login, the openai-codex-responses client at chatgpt.com/backend-api,
  -- and the model list — the ONE declared list (codexModelList above), which that extension
  -- reads from the pi/codex-models surface below. This branch speaks only for the SELECTION
  -- within that list — the default pair and the pi-subagents policy. The shipped codex
  -- profile selects the declared default; a user profile may state another exact model id
  -- from that list as `model`.
  --
  -- NO enabledModels, and that is the ruling, not an omission
  -- (docs/design/model-lists-and-pickers.md ML-D2; the maintainer, 2026-09-27: "stop
  -- filling in scoped so there's only all"). pi's "all" view for openai-codex IS the
  -- declared list, because the extension registers exactly it, so a scope yolo wrote could
  -- only restate that list a second time — which is how the two lists drifted. pi shows its
  -- Scope toggle only when a scope exists, and with none a fresh session starts on the
  -- defaultProvider/defaultModel pair below (findInitialModel's saved-default step). A scope
  -- an earlier launch wrote is cleared by the selection's own deselect rule (OQ-PSW2); one
  -- the user or pi's save-as-default edited is kept.
  if ctx.selected_provider == "openai-codex" then
    local list = codexModelList(p)
    -- The default is codexDefault's, the ONE rule every codex consumer shares, and not
    -- yolo.model_for's: the declared list names its models by id and carries no `default`
    -- alias, so the rule is "the profile's model, else the first declared id".
    local model = codexDefault(list, ctx.profile)
    local ids = {}
    for _, e in ipairs(list) do
      table.insert(ids, e.id)
    end
    -- The pi-subagents policy (piSubagents above), rejecting the explicit models legacy
    -- workflows name, which the subscription cannot serve. The allow list is every declared
    -- id, the [1m] variants included.
    return {
      subagents = piSubagents(ctx, "openai-codex", model, ids),
      selection = { defaultProvider = "openai-codex", defaultModel = model },
    }
  end
  -- Bedrock through pi's own client (piNativeBedrock above): pi's built-in provider, started on
  -- the model a profile names among the entries pi can call, else the first of a list a pack or
  -- the user supplies. The scope is the list, the start model first, since pi starts on the first
  -- scoped model whenever the saved pair falls outside it; and the pi-subagents policy keeps
  -- children on this provider. packs/bedrock ships no list (docs/design/model-lists-and-pickers.md
  -- MM-D32), so with none supplied, or nothing on it pi can call, this names the provider alone
  -- and scopes all of it, and pi starts on its own catalog's default, even where that catalog
  -- spells an id runtime refuses (bedrock-plumbing.md §4): an upstream fault the ruling leaves to
  -- pi ("if their upstream is broken, that's fine").
  if piNativeBedrock(ctx) then
    local list = callableModels(p, nil)
    local model = callableModel(p, list, ctx.profile, true)
    local ids = {}
    if model then table.insert(ids, model) end
    for _, e in ipairs(list) do
      if e.id ~= model then table.insert(ids, e.id) end
    end
    local sel = { defaultProvider = piBedrockProvider, defaultModel = model }
    local enabled = {}
    for _, id in ipairs(ids) do
      table.insert(enabled, piBedrockProvider .. "/" .. id)
    end
    if #enabled == 0 then
      -- `/**`, the whole provider under pi's minimatch, as for piOwn below.
      enabled = { piBedrockProvider .. "/**" }
    end
    sel.enabledModels = enabled
    -- The children's scope is the list only under an `only` (OQ-MM3); else all of the provider.
    local scoped = {}
    if type(p) == "table" and p.models_only == true then scoped = ids end
    return {
      subagents = piSubagents(ctx, piBedrockProvider, model, scoped),
      selection = sel,
    }
  end
  -- A PROVIDER PI HAS BUILT IN (piOwn; docs/design/pi-codex-provider-shadowing.md OQ-3): the
  -- catalog above writes it no row, so pi runs it on its own client, address and model list, and
  -- the selection names nothing from yolo's list.
  --
  --   - defaultProvider is pi's own id for the provider;
  --   - defaultModel is the profile's `model` option RESOLVED to pi's real id (profileModel,
  --     the same alias table the generic branch resolves through), so `default` names nothing
  --     (the tombstone below), a declared alias names the id under it, and a value neither an
  --     alias nor an id of the provider's declared list REFUSES the render rather than being
  --     written. It is the one model id yolo still writes here, and pi needs it:
  --     findInitialModel's saved-default step takes the pair or nothing, and with nothing pi
  --     starts on the first provider it finds a login for, which may not be this one. A provider
  --     that declares no models (pi's own catalog) has nothing to resolve against, so the value
  --     passes through as pi's own id;
  --   - enabledModels is `<id>/**`, the provider and every model pi has for it, so pi's scoped
  --     picker is pi's own list and a fresh session that names no model starts on it. The
  --     GLOBSTAR is load-bearing: pi matches enabledModels with minimatch (pi 1.0.1
  --     dist/core/model-resolver.js), whose `*` stops at `/`, and OpenRouter's ids (like
  --     nvidia's, groq's, huggingface's) are `vendor/model`, so `openrouter/*` matched none of
  --     them and pi warned `No models match pattern` on every invocation. `**` crosses the
  --     slash and still never another provider's prefix. pi-subagents' allow (piSubagents)
  --     keeps the single star, which its globToRegExp already turns into `.*`;
  --   - pi-subagents' scope is the same provider, whole (piSubagents with no ids).
  --
  -- UNDER AN `only` (a `models` contribution narrowing the list, packload's `models_only`) the
  -- list is an override a pack or the user declared, which docs/design/pi-codex-provider-
  -- shadowing.md OQ-4 holds open: the pi/model-lists registration below still makes it pi's menu,
  -- so no scope is written (as for any narrowed provider), and the session starts on the profile's
  -- model when the list holds it, else the list's `default` alias, else its first entry.
  --
  -- `false` is a provider pi has built in for another plan, with no provider of its own for this
  -- one: no row and no selection, and the launch's profile line says the profile cannot reach
  -- pi's own client (packload's profileReach).
  local own = piOwn(ctx, ctx.selected_provider)
  if own == false then
    return {}
  end
  if own then
    local id = own.id
    local narrowed = type(p) == "table" and p.models_only == true and type(p.models) == "table"
    local start = nil
    local m = type(ctx.profile) == "table" and ctx.profile.model or nil
    if type(m) == "string" and m ~= "" and m ~= "default" then
      start = profileModel(ctx, m, narrowed)
    end
    local listed = {}
    if narrowed then
      local held = false
      for _, e in ipairs(callableModels(p, nil)) do
        table.insert(listed, e.id)
        held = held or e.id == start
      end
      if not held then
        start = (type(p.models.default) == "string" and p.models.default) or listed[1]
      end
    end
    local sel = { defaultProvider = id, defaultModel = start }
    if not narrowed then
      sel.enabledModels = { id .. "/**" }
    end
    return {
      subagents = piSubagents(ctx, id, start, listed),
      selection = sel,
    }
  end
  -- A VIA PRIMARY IS REACHABLE whatever it declares: the models derive writes its row at the via
  -- route (its viaRow rule), so the selection names that row. A Bedrock provider named by region
  -- alone declares no address pi could reach, and before its via row spoke Converse
  -- (docs/design/wire-bridge-gateway.md WG-I49) pi on `-p bedrock-bridge` was selected nothing.
  local viaPrimary = ctx.via_url ~= nil and ctx.via_url ~= ""
  if not viaPrimary and not piReachable(p) then
    return {}
  end
  local isKilo = (ctx.selected_provider == "kilo" or (type(p) == "table" and type(p.endpoints) == "table" and type(p.endpoints.openai) == "table" and isKiloEndpoint(p.endpoints.openai.base_url or "")))
  -- named is the model the profile NAMES, if it names one. The resolved profile's `model` option
  -- already carries a provider's declared default (ResolveProfiles folds it in), so the value
  -- here is whatever the profile states, user or pack: "default" and "" name NOTHING, and only a
  -- real value asks to be resolved. `p.options.model` is read as a second source for a ctx built
  -- without the folded table (a caller that composed the profile itself), which is what the alias
  -- read has always done.
  local named = (ctx.profile and ctx.profile.model) or (type(p) == "table" and type(p.options) == "table" and p.options.model) or nil
  if type(named) ~= "string" or named == "" or named == "default" then
    named = nil
  end
  local sel = { defaultProvider = ctx.selected_provider }
  -- The model resolves through yolo.model_for (OQ-XM1), the core helper every derive shares,
  -- which answers for the selected provider only. Asked only of a provider that declares a
  -- model list: one with none has no alias to resolve, so its value passes through (the `isKilo`
  -- branch below and profileModel's no-list rule).
  if type(p) == "table" and type(p.models) == "table" and next(p.models) ~= nil then
    if named then
      -- NAMED EXPLICITLY: the full ladder (alias, the `default` alias, then the value as an
      -- exact id), or a refusal when it resolves nothing (profileModel). The answer is this
      -- entry's provider when piSetSettings asks for a later entry of the active set
      -- (yolo.model_for answers only inside the set). The one exception is an `only`, where a
      -- miss means the override dropped the profile's model and the DEFAULT ENTRY answers.
      sel.defaultModel = profileModel(ctx, named, p.models_only == true)
    else
      -- NOTHING NAMED: the provider's declared `default` alias (OQ-CS3). A missing one is a
      -- warning (yolo.model_for's tier note), never a refusal: the profile asked for nothing.
      local _, id = yolo.model_for("default", ctx.selected_provider)
      sel.defaultModel = id
    end
    -- UNDER AN `only` the list's DEFAULT ENTRY answers (docs/design/model-lists-and-pickers.md
    -- §7.2): the profile's model, else the `default` alias (both above), else the list's first
    -- entry in its order (callableModels'). With no enabledModels under an only, defaultModel
    -- is what starts pi on the list when the only dropped the profile's model.
    if not sel.defaultModel and p.models_only == true then
      local first = callableModels(p, nil)[1]
      sel.defaultModel = first and first.id
    end
  end
  if not sel.defaultModel and isKilo and (type(p.models) ~= "table" or next(p.models) == nil) and named then
    sel.defaultModel = named
  end
  if isKilo and sel.defaultModel then
    sel.defaultModel = normalizeKiloModel(sel.defaultModel)
  end
  local enabled = {}
  -- The provider's configured models, the set pi-subagents' scope allows (piSubagents);
  -- empty when the provider declares no model list.
  local configured = {}
  if type(p) == "table" and type(p.models) == "table" and next(p.models) ~= nil then
    local seen = {}
    local modelIds = {}
    for _, modelId in pairs(p.models) do
      if isKilo then
        modelId = normalizeKiloModel(modelId)
      end
      if not seen[modelId] then
        table.insert(modelIds, modelId)
        seen[modelId] = true
      end
    end
    table.sort(modelIds)
    -- THE DEFAULT LEADS, and the first slot is not presentation: pi starts a fresh
    -- session on the FIRST enabledModel whenever the saved defaultProvider/defaultModel
    -- pair fails to resolve or sits outside the scope (buildSessionOptions in pi 0.87.1's
    -- dist/main.js, "otherwise first scoped model"), so a purely sorted list put the
    -- alphabetically first id there — glm-4.6, the OLDEST model zai serves, not its declared
    -- default. Rotate the selection's model to the front; the rest keep their sorted
    -- order, so the list stays deterministic. A nil defaultModel (no alias resolved)
    -- leaves the sorted order untouched, and an id that is somehow absent from the
    -- list rotates nothing rather than inventing an entry.
    if sel.defaultModel then
      for i, modelId in ipairs(modelIds) do
        if modelId == sel.defaultModel then
          table.remove(modelIds, i)
          table.insert(modelIds, 1, modelId)
          break
        end
      end
    end
    for _, modelId in ipairs(modelIds) do
      table.insert(enabled, ctx.selected_provider .. "/" .. modelId)
    end
    configured = modelIds
  elseif sel.defaultModel then
    table.insert(enabled, ctx.selected_provider .. "/" .. sel.defaultModel)
  else
    -- The whole provider, `/**` because pi's minimatch `*` stops at `/` (piOwn above), and a
    -- provider with no list may serve slashed ids, as kilo does (`deepseek/deepseek-v4.1-flash`).
    table.insert(enabled, ctx.selected_provider .. "/**")
  end
  -- enabledModels travels under the selection, not the computed layer. pi's own /model
  -- scoping writes the same key, and a computed key is re-asserted every boot, which would
  -- revert the user's scoped list on the next launch. Under the selection it takes the
  -- pair's rules: written on activation, a user edit kept, yolo's own list cleared on
  -- deselect (OQ-PSW2). An array is a leaf there, replaced whole.
  --
  -- NOT under an `only`: pi's extension then registers exactly the narrowed list for this
  -- provider (the pi/model-lists surface below), so pi's "all" view IS the list and a scope
  -- could only restate it, as ML-D2 ruled for openai-codex (MM-D6).
  if not (type(p) == "table" and p.models_only == true) then
    sel.enabledModels = enabled
  end
  -- The scope is the CONFIGURED list, not `enabled`: a provider with no list whose profile
  -- names a model enables that one model as pi's shortlist, but yolo does not know the
  -- provider's models, so its children get the whole provider (piSubagents). And the list
  -- scopes them only under an `only` (OQ-MM3): a list no `only` narrowed refuses nothing, so a
  -- child naming another model of this provider is not turned away for being off it.
  if not (type(p) == "table" and p.models_only == true) then
    configured = {}
  end
  return {
    subagents = piSubagents(ctx, ctx.selected_provider, sel.defaultModel, configured),
    selection = sel,
  }
end

yolo.derive("pi", "settings", function(ctx)
  return piSetSettings(ctx, piSettingsFor(ctx), piSettingsFor)
end)

-- piEnforceFor is the model-list switch (enforce_models, MM-D5) that governs provName's list: the
-- switch of the active-set entry on that provider, its own profile's, since every entry is live
-- (docs/design/active-provider-sets.md AP-P1); else the primary's, ctx.enforce_models, on unless
-- the profile says false. The rule packs/opencode/derive.lua's opencodeEnforceFor reads its
-- whitelist by, so one profile's switch means the same in both agents. An entrypoint older than
-- the per-entry field hands nil there, and the list reads the primary's.
local function piEnforceFor(ctx, provName)
  if provName ~= ctx.selected_provider and type(ctx.active_set) == "table" then
    for _, e in ipairs(ctx.active_set) do
      if e.provider == provName and type(e.enforce_models) == "boolean" then
        return e.enforce_models
      end
    end
  end
  return ctx.enforce_models ~= false
end

-- codex-models (~/.pi/agent/yolo-openai-codex-models.json): the openai-codex model list
-- packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js registers, as data. The extension cannot read the
-- declaration itself — it is JavaScript pi loads, not a derive — and this surface is the
-- one channel that reaches it (docs/design/model-lists-and-pickers.md ML-D3): an env var
-- composes nothing without a profile while the extension registers the provider always, a
-- models.json row for openai-codex is the shadow OQ-1/OQ-2 of
-- docs/design/pi-codex-provider-shadowing.md forbid, and parsing YOLO_PROVIDERS in the
-- extension would be a second copy of codexModelList.
--
-- In a jail it renders WHETHER OR NOT a profile is active, because the extension registers
-- the provider on every launch. `yolo host apply` renders it too, from the provider table it
-- composes at user scope (docs/reference/host-agent-environment.md OQ-HC1, which superseded ML-D8),
-- so host pi registers the same list. Each entry carries only what yolo declares — id, the [1m]
-- variant's base, the display name and the context window; the extension takes every
-- pi-dialect fact (cost tiers, thinking levels, compat) from pi's own catalog, looked up
-- by `base` or `id`. An empty list renders `{}`, and the extension then registers no
-- models of its own, which leaves pi's built-in openai-codex catalog in place.
--
-- AND THE SWITCH (docs/design/model-lists-and-pickers.md MM-D5, MM-D23): `enforce` is the
-- enforce_models of the profile that governs openai-codex (piEnforceFor, the rule model-lists
-- below reads), and while it is on the extension's registration also refuses a model outside the
-- list, as claude's allowlist does on openai-codex. The list is exact whether or not an `only`
-- narrowed it, since the registration replaces pi's whole openai-codex catalog (ML-D3), so the
-- refusal does not wait on one. That the subscription login still reaches a listed model through
-- the refusing wrapper was MEASURED 2026-09-30 on pi 0.99.1 against a mock endpoint (MM-D23).
yolo.derive("pi", "codex-models", function(ctx)
  local list = codexModelList(ctx.providers and ctx.providers["openai-codex"])
  if #list == 0 then return {} end
  local models = {}
  for _, e in ipairs(list) do
    table.insert(models, { id = e.id, base = e.base, name = e.name, contextWindow = e.context_window })
  end
  return { models = models, enforce = piEnforceFor(ctx, "openai-codex") }
end)

-- model-lists (~/.pi/agent/yolo-model-lists.json): every provider list a `models` contribution
-- narrowed with an `only` (packload's `models_only`), keyed by pi's provider id, for
-- packs/pi/home/.pi/agent/extensions/yolo-model-lists.js to register (docs/design/model-lists-and-pickers.md
-- MM-D6). pi layers a provider's list as its own catalog, then models.json rows, which add or
-- replace by id and NEVER remove, then an extension's `registerProvider(<id>, { models })`,
-- which replaces the whole list (MEASURED on pi 0.87.1 and 0.99.1). So a models.json row cannot
-- narrow a provider pi ships, and a registration can: it makes the narrowed list pi's exact
-- menu while pi keeps its own address, wire and credential for the provider.
--
-- The same channel pi/codex-models is (ML-D3): a JavaScript extension cannot read the
-- declaration, and this surface is the one channel that reaches it. openai-codex stays in
-- codex-models, whose registration also carries the subscription login. yolo's Bedrock provider
-- is pi's `amazon-bedrock` on pi's own client (a profile routing it through a via service
-- rides the models.json via row instead). Each entry carries what yolo declares; the extension
-- takes every other fact from pi's own catalog (getBuiltinModel), field by field (OQ-ML4), and
-- removes each fact a row names in `tombstones` (ML-D10).
--
-- UNDER AN `only`, OR A ROUTING DECLARATION. A list that merely adds stays a models.json row
-- beside pi's catalog. One exception: the rows of pi's own Bedrock client, which this derive
-- also writes into models.json, ride here too, marked `keep_catalog`, so the extension can merge
-- each over pi's catalog entry for its id, which the derive cannot see (OQ-ML4, ML-D12): a
-- models.json row replaces that entry whole. The extension registers pi's catalog for the
-- provider with each row merged in, which is the list pi would have shown, so the menu is not
-- narrowed.
--
-- AND THE SWITCH DECIDES THE FORM (MM-D5, MM-D6), UNDER AN `only` ALONE (OQ-MM3, ruled
-- 2026-10-15: a list no `only` narrowed refuses nothing, and a model id the user types goes to the
-- provider). Each provider's entry carries `enforce`: the switch of the profile that governs it
-- (piEnforceFor) when an `only` narrowed the list, and false otherwise. The extension registers
-- the list with a refusing `streamSimple` wrapper while it is on, so `pi --model
-- <provider>/<unlisted id>` ends its turn with yolo's refusal instead of running; off, `models`
-- alone, and the list only shapes pi's menu. That the wrapper's delegate still carries pi's own
-- credential was MEASURED 2026-09-30 on pi 0.99.1's shipped bundle against a mock endpoint
-- (MM-D21). The entry also carries `api`, the one pi api the refusing registration names, where
-- this derive knows it: the api of the models.json row it writes for the provider (piReachable,
-- or the via row's chat-completions). pi's own Bedrock client has no row, and the extension
-- reads that api from pi's catalog, which this derive cannot see.
yolo.derive("pi", "model-lists", function(ctx)
  local lists = {}
  -- WHICH BEDROCK PROVIDER IS pi's `amazon-bedrock`. pi has one, and the composed table may hold
  -- several aws-bedrock providers (bedrock-key inherits bedrock's list and its `only`,
  -- docs/reference/providers.md#a-provider-may-inherit-anothers-settings), each of which would otherwise write the one id in table
  -- order. The active set's native Bedrock entry owns it (piNativeBedrockEntry); a set whose
  -- Bedrock entry rides a via row leaves it to none; a set with no Bedrock entry leaves it to the
  -- first aws-bedrock provider by name, so the list is the same at every render.
  local bedrockOwner = piNativeBedrockEntry(ctx)
  if bedrockOwner == nil and ctx.selected_platform ~= "aws-bedrock" then
    for name, prov in pairs(ctx.providers or {}) do
      if type(prov) == "table" and prov.platform == "aws-bedrock" and
        (bedrockOwner == nil or name < bedrockOwner) then
        bedrockOwner = name
      end
    end
  end
  -- The shared facts rows name, for a pi that reads the shared form (piMarkShared, ML-D14).
  local sharedModels = {}
  for name, prov in pairs(ctx.providers or {}) do
    -- A provider pi has built in (piOwn, OQ-3) has no models.json row and no via row: its list is
    -- registered under pi's own id, with no `api`, so the extension reads the api from pi's own
    -- catalog, as it does for pi's own Bedrock client. `false` (pi has none for the plan) is skipped.
    local own = piOwn(ctx, name)
    local viaRow = own == nil and ctx.via_url ~= nil and ctx.via_url ~= "" and name == ctx.selected_provider
    local nativeBedrock = type(prov) == "table" and prov.platform == "aws-bedrock" and not viaRow
    local notBedrockOwner = nativeBedrock and name ~= bedrockOwner
    -- Only a provider pi can use: one it has a models.json row for (piReachable, or the via row),
    -- yolo's Bedrock provider on pi's own client, or one pi has built in. A registration for a
    -- provider pi has no address or credential for is refused by pi at load ("no authentication
    -- method configured").
    local usable = type(prov) == "table" and own ~= false and
      (type(own) == "table" or viaRow or nativeBedrock or piReachable(prov) ~= nil)
    -- A routing declaration makes a provider render a registered list even with no `only`:
    -- the registration is the only channel that reaches a provider pi ships its own catalog for
    -- (OQ-3), and `base`/`openrouter_routing` are facts only it can carry. The provider's whole
    -- declared list is registered, so the menu becomes the declared rows; with no `only` nothing
    -- refuses a model outside it (OQ-MM3).
    local hasRouting = type(prov) == "table" and type(prov.model_routing) == "table" and
      next(prov.model_routing) ~= nil
    -- So does a `strict_tools`, a `wire_id` or a `base` on a provider pi has built in: pi writes no models.json row
    -- for it (OQ-3), so a twin's client id or a variant's catalog base reaches pi only here.
    if not hasRouting and type(own) == "table" and type(prov.model_options) == "table" then
      for _, mo in pairs(prov.model_options) do
        if type(mo) == "table" and (piWireId(mo) or piCompatBoolean(mo.strict_tools) ~= nil or
            (type(mo.base) == "string" and mo.base ~= "")) then
          hasRouting = true
        end
      end
    end
    -- A display `name` on a provider pi has built in rides the same model-lists channel
    -- without requiring `only` or routing/compat facts (docs/design/provider-reachability-and-
    -- model-names.md OQ-MN2), with `keep_catalog = true` so pi's own catalog for the provider
    -- stays intact and only the named entries are overridden.
    local hasName = false
    if not hasRouting and prov.models_only ~= true and type(own) == "table" and
      type(prov.model_options) == "table" then
      for _, mo in pairs(prov.model_options) do
        if type(mo) == "table" and type(mo.name) == "string" and mo.name ~= "" then
          hasName = true
          break
        end
      end
    end
    if name ~= "openai-codex" and usable and not notBedrockOwner and
      (prov.models_only == true or hasRouting or hasName) then
      local piID = nativeBedrock and "amazon-bedrock" or name
      local rowApi, rowUrl = nil, nil
      if type(own) == "table" then
        piID = own.id
      elseif viaRow then
        rowApi, rowUrl = piViaApi(prov), ctx.via_url
      elseif not nativeBedrock then
        local reachableUrl, reachableApi = piReachable(prov)
        rowApi, rowUrl = reachableApi, reachableUrl
      end
      -- THE IDS THE ROW SENDS. The registration replaces the models.json row's list, so it must
      -- spell each id as that row and the selection do: on Kilo a bare `deepseek-…` id is
      -- `deepseek/deepseek-…` there (normalizeKiloModel, the models derive's own test of the
      -- provider), and a registration keeping the bare id put an id Kilo does not serve on pi's
      -- menu, left yolo's own default off it, and had the refusal turn away the spelling the row
      -- uses. The model_options lookup stays on the declared id.
      local isKilo = not nativeBedrock and (name == "kilo" or isKiloEndpoint(rowUrl))
      local function sent(id)
        if isKilo and id ~= nil then return normalizeKiloModel(id) end
        return id
      end
      local provOpts = type(prov.options) == "table" and prov.options or {}
      local models = {}
      for _, e in ipairs(codexModelList(prov)) do
        local alias = piModelAliasFor(prov, e.base or e.id)
        local mopts = alias and type(prov.model_options) == "table" and prov.model_options[alias] or nil
        local m = {
          id = sent(e.id),
          base = sent(e.base),
          name = e.name,
          contextWindow = e.context_window or tonumber(provOpts.context_window or provOpts.max_context_tokens),
        }
        if type(mopts) == "table" then
          m.maxTokens = tonumber(mopts.max_tokens)
          -- `base` is the catalog row this variant inherits from, read from the same alias-keyed
          -- facts; the [1m] variant above carries its base from codexModelList and keeps it. A
          -- tombstoned `base` names none, so the row is looked up by its own id.
          if m.base == nil and type(mopts.base) == "string" and mopts.base ~= "" then
            m.base = sent(mopts.base)
          end
        end
        -- The wire id rides the row, and the extension forwards it into the registered
        -- definition with the rest of what yolo declares. A [1m] variant (e.base) gets none.
        if not e.base then
          m.wireId = sent(piWireId(mopts))
        end
        -- The routing object rides the row verbatim; the extension lowers it into pi's
        -- `compat.openRouterRouting`, which pi sends as the request's `provider` field.
        local routing = alias and type(prov.model_routing) == "table" and prov.model_routing[alias] or nil
        if type(routing) == "table" then
          m.openrouter_routing = routing
        end
        local facts = piModelFacts(mopts, prov, ctx, name, true)
        if facts then
          for k, v in pairs(facts) do m[k] = v end
        end
        m.tombstones = piDropTombstoned(ctx, m, mopts)
        piMarkShared(ctx, prov, mopts, m, sharedModels)
        table.insert(models, m)
      end
      if #models > 0 then
        local enforce = prov.models_only == true and piEnforceFor(ctx, name)
        local entry = { models = models, enforce = enforce, api = rowApi }
        if hasName and prov.models_only ~= true and not hasRouting then
          entry.keep_catalog = true
        end
        lists[piID] = entry
      end
    end
  end
  -- pi's own Bedrock client's rows (the models derive's native row, piNativeBedrockEntry), when no
  -- `only` already put that provider here: each row with the facts the list states for it, its
  -- tombstones named, `keep_catalog` so the extension keeps pi's catalog for the provider and
  -- merges each row over its own entry (OQ-ML4), and never enforced, no `only` narrowing it.
  local bedrockName = piNativeBedrockEntry(ctx)
  if bedrockName and lists[piBedrockProvider] == nil then
    local p = ctx.providers[bedrockName]
    local models = {}
    for _, e in ipairs(callableModels(p, nil)) do
      local m = { id = e.id, name = e.facts.name }
      local cw, maxTokens = tonumber(e.facts.context_window), tonumber(e.facts.max_tokens)
      if cw then m.contextWindow = cw end
      if maxTokens then m.maxTokens = maxTokens end
      if type(e.facts.base) == "string" and e.facts.base ~= "" then m.base = e.facts.base end
      m.wireId = piWireId(e.facts)
      local facts = piModelFacts(e.facts, p, ctx, bedrockName, true)
      if facts then
        for k, v in pairs(facts) do m[k] = v end
      end
      local alias = piModelAliasFor(p, e.id)
      local mopts = alias and type(p.model_options) == "table" and p.model_options[alias] or nil
      m.tombstones = piDropTombstoned(ctx, m, mopts)
      piMarkShared(ctx, p, mopts, m, sharedModels)
      table.insert(models, m)
    end
    if #models > 0 then
      lists[piBedrockProvider] = { models = models, enforce = false, keep_catalog = true }
    end
  end
  if next(lists) == nil then return {} end
  if next(sharedModels) ~= nil then
    return { providers = in_full(ctx, lists), sharedModels = in_full(ctx, sharedModels) }
  end
  return { providers = in_full(ctx, lists) }
end)

-- pi_mcp_servers is ctx.mcp_servers in pi's spelling, for both MCP surfaces below. A local
-- (stdio) server passes verbatim, as it always has. A remote one (the pack's
-- mcp_remote_transports admits only "http", so an "sse" server never reaches here) becomes pi
-- 1.0.1's streamable-HTTP entry (docs/mcp.md, "Configure servers" and "Authenticate with
-- OAuth"; dist/core/mcp-servers.js, validateMcpServerConfig): `url`, `headers` verbatim (a
-- `${VAR}` stays for pi to resolve), and `oauth` with yolo's snake_case renamed to pi's
-- camelCase: client_id -> clientId, callback_port -> callbackPort, and the scopes list joined
-- into pi's one space-separated `scope`. No `type` is written: a `url` selects streamable HTTP.
-- yolo's remote form carries no client secret, so none is ever rendered.
--
-- A server the user made a one-sign-in server (`sign_in = "once"`), where the header route can
-- answer (ctx.mcp_one_sign_in, docs/design/mcp-auth-sharing.md §9.6), takes the header route
-- instead: its Authorization header is pi's `!command` form running `yolo mcp-auth header <name>`,
-- whose stdout is the whole `Bearer <token>` value, and no `oauth` table is written. pi starts no
-- sign-in of its own for a server with an Authorization header (usesOAuth is false), so it keeps
-- nothing in ~/.pi/agent/mcp-auth.json for it; pi runs the command at each connection.
local function pi_mcp_servers(ctx)
  local out = {}
  local one = ctx.mcp_one_sign_in or {}
  for name, s in pairs(ctx.mcp_servers or {}) do
    if s.url == nil then
      if s.env_vars ~= nil then
        local copy = {}
        for k, v in pairs(s) do
          if k ~= "env_vars" then copy[k] = v end
        end
        out[name] = copy
      else
        out[name] = s
      end
    elseif one[name] ~= nil then
      local headers = {}
      for k, v in pairs(s.headers or {}) do
        if string.lower(k) ~= "authorization" then headers[k] = v end
      end
      headers.Authorization = "!" .. one[name].header_command
      out[name] = { url = s.url, headers = headers }
    else
      local e = { url = s.url }
      if s.headers ~= nil then e.headers = s.headers end
      if s.oauth ~= nil then
        local oauth = {}
        if s.oauth.client_id ~= nil then oauth.clientId = s.oauth.client_id end
        if s.oauth.callback_port ~= nil then oauth.callbackPort = s.oauth.callback_port end
        if s.oauth.scopes ~= nil and #s.oauth.scopes > 0 then oauth.scope = table.concat(s.oauth.scopes, " ") end
        if next(oauth) ~= nil then e.oauth = oauth end
      end
      out[name] = e
    end
  end
  return out
end

-- mcp: canonical mcp_servers lands under mcpServers (pi_mcp_servers above: local servers verbatim) in
-- ~/.pi/agent/mcp.json, the global file pi's own MCP client reads (pi 0.99.0 and later,
-- dist/extensions/mcp/config.js), whatever the project's trust. It was mcp-adapter.json,
-- pi-mcp-adapter's file, until pi had a client of its own; the surface retires yolo's copy
-- there while it still holds exactly this render (retireIfMatchesRender).
--
-- NOT declared in full (CO13), because pi writes this file itself (`pi mcp add`, and /mcp's
-- enable and exposure changes), so a user keeps servers of their own here. In a jail the
-- stateful render's first boot adopts the servers already in the file as the user's, and a
-- later edit is captured; at the host the table is asserted per key rather than owned whole
-- (docs/reference/host-agent-environment.md, the host write is per key). A server yolo stops
-- configuring still leaves the jail's file, because the capture baseline knows it was yolo's.
yolo.derive("pi", "mcp", function(ctx)
  return { mcpServers = pi_mcp_servers(ctx) }
end)

-- subagents-mcp (~/.config/mcp/mcp.json): the same servers again, for pi-subagents, which
-- resolves an agent's `mcp:` direct tools from ~/.config/mcp/mcp.json, agentDir/mcp.json and
-- the project's .mcp.json and .pi/mcp.json, and never from mcp-adapter.json (pi-subagents
-- 0.35.1, src/runs/shared/mcp-direct-tool-allowlist.ts, getConfigPaths). 0.73.0 reads
-- mcp-adapter.json where it read agentDir/mcp.json, and 0.74.0 with no pi-mcp-adapter loaded
-- takes the tools from pi's own client instead, so ~/.config/mcp/mcp.json is the one file every
-- version reads while the adapter runs them. The surface renders only while pi-subagents is in
-- pi's packages (its `whenListed`), and never at the host (its `notAtHost`);
-- docs/design/agent-directory-map.md AM-R2 records why this path. Whether it is still needed
-- once pi's own client serves the tools is open (docs/reference/mcp-configuration.md, Unbuilt).
--
-- NOT declared in full, like the mcp surface above: the file is a
-- cross-tool location a user may already keep (pi-mcp-adapter's own setup writes it), so the
-- stateful render's first boot must adopt the servers already there as the user's rather than
-- claim the whole table as yolo's previous output (CO13). A server yolo stops configuring
-- still leaves, because the capture baseline knows it was yolo's.
yolo.derive("pi", "subagents-mcp", function(ctx)
  return { mcpServers = pi_mcp_servers(ctx) }
end)

-- env: the environment pi's own process launches with, run host-side by the env runner
-- (packload.AgentEnv) and delivered in pi's own env file. One fact today: THE OPENAI LOGIN
-- PRELAUNCH. pi's launcher reads YOLO_AUTH_PRELAUNCH_PI_FLAG/_PATH before it execs pi and
-- writes the shared OpenAI login's view into pi's auth file (the jail), or serves it from the
-- host credential socket (`yolo host`), so pi's built-in openai-codex provider starts logged in.
--
-- Keyed on the PROVIDER, not the profile's name (docs/design/providers-and-profiles-redesign.md
-- OQ-BR8, ruled 2026-09-29). It was a `profile: "codex"` env gate in pack.json, so a user's own
-- profile over openai-codex launched pi with no login. openai-codex is recognized by name
-- because it is pi's own built-in provider id, the same test the settings derive above makes
-- (PP-D2).
--
-- The login is wanted when openai-codex is ANY ENTRY OF THE ACTIVE SET
-- (docs/design/active-provider-sets.md AP-P1): pi on [zai, codex] can switch to its built-in
-- openai-codex provider mid-session, so it needs the login too.
--
-- And THE BEDROCK REGION, when pi's own Bedrock client is the transport (piNativeBedrock): a
-- region the provider declares reaches pi as AWS_REGION, because pi reads its region from its
-- environment and has no config field for it (api/bedrock-converse-stream.js, pi 0.99.1). A
-- region the environment already carries needs nothing: the launch delivers it to pi itself.
-- The same holds on a Bedrock via primary (piViaBedrockEntry): the row speaks Converse to the
-- bridge, and pi's AWS SDK refuses to build a client with no region ("Region is missing",
-- api/bedrock-converse-stream.js, pi 1.0.4) even though the bridge, not pi, picks the host
-- (docs/design/wire-bridge-gateway.md WG-I49).
local function piSetHas(ctx, provider)
  if ctx.selected_provider == provider then return true end
  if type(ctx.active_set) == "table" then
    for _, e in ipairs(ctx.active_set) do
      if e.provider == provider then return true end
    end
  end
  return false
end

-- THE PROVIDER POLICY (docs/reference/simultaneous-auth-and-pack-isolation.md): with an active
-- profile set, pi may call only the set's providers, saved logins or not. yolo's own pi extension
-- enforces it (extensions/yolo-provider-policy.js), reading this document from
-- YOLO_PI_PROVIDER_POLICY. Each entry's pi provider ID is the one pi dispatches its requests to:
--   - a via primary's is its own catalog row, which the models derive writes under the provider's
--     name whenever pi has no built-in for it (the viaRow rule there);
--   - every other entry's is the defaultProvider the settings derive answers for it
--     (piSettingsFor), so a built-in mapping (a native Bedrock entry is pi's `amazon-bedrock`) is
--     decided in one place.
-- An entry with no ID is one pi cannot call at all (no address, or a built-in for another plan),
-- so it adds nothing and blocks nothing else. Duplicates deduplicate. An ID that is not a plain
-- token makes the policy INVALID (`mode: "invalid"`), never absent, which the extension reads as
-- "block every provider" rather than run unrestricted. `profiles` names the set's profiles in set
-- order, for the denial's wording only. With no profile the env derive does not run
-- (packload.AgentEnv), and pi keeps its native behavior.
local policyToken = "^[%w][%w._:-]*$"

local function piPolicyProviderID(ectx, primary)
  if primary and ectx.via_url ~= nil and ectx.via_url ~= "" and piOwn(ectx, ectx.selected_provider) == nil then
    return ectx.selected_provider
  end
  local out = piSettingsFor(ectx)
  return type(out) == "table" and type(out.selection) == "table" and out.selection.defaultProvider or nil
end

local function piProviderPolicy(ctx)
  if ctx.selected_provider == nil or ctx.selected_provider == "" then return nil end
  local entries = { ctx }
  if type(ctx.active_set) == "table" then
    for i = 2, #ctx.active_set do
      table.insert(entries, piEntryCtx(ctx, ctx.active_set[i]))
    end
  end
  local ids, seen, valid = {}, {}, true
  local profiles, seenProfile = {}, {}
  for i, ectx in ipairs(entries) do
    local id = piPolicyProviderID(ectx, i == 1)
    if id == nil or id == "" then
      -- pi cannot call this entry: nothing to allow.
    elseif type(id) ~= "string" or not id:match(policyToken) or #id > 128 then
      valid = false
    elseif not seen[id] then
      seen[id] = true
      table.insert(ids, id)
    end
    local name = ectx.profile_name
    if type(name) == "string" and name:match(policyToken) and #name <= 128 and not seenProfile[name] then
      seenProfile[name] = true
      table.insert(profiles, name)
    end
  end
  if not valid then ids = {} end
  table.sort(ids)
  local function quote(list)
    local quoted = {}
    for _, v in ipairs(list) do table.insert(quoted, '"' .. v .. '"') end
    return table.concat(quoted, ",")
  end
  return '{"schemaVersion":1,"mode":"' .. (valid and "allowlist" or "invalid") ..
    '","allowedProviderIds":[' .. quote(ids) .. '],"profiles":[' .. quote(profiles) .. ']}'
end

-- piViaBedrockEntry is the provider name of a Bedrock primary pi reaches through its via row, or
-- nil: the via row's provider is the selected one (AP-D9: a via entry may sit only first), and pi
-- has no built-in of its own for it (piOwn), exactly the models derive's viaRow rule.
local function piViaBedrockEntry(ctx)
  local name = ctx.selected_provider
  if ctx.via_url == nil or ctx.via_url == "" or name == nil or piOwn(ctx, name) ~= nil then
    return nil
  end
  local p = ctx.providers and ctx.providers[name] or nil
  if type(p) == "table" and p.platform == "aws-bedrock" then
    return name
  end
  return nil
end

yolo.env("pi", function(ctx)
  local env = {}
  -- The set's Bedrock entry wherever it sits (piNativeBedrockEntry): the region pre-flight counts
  -- a provider's `region` as delivered because this derive relays it, for a later entry too. A
  -- Bedrock via primary's region rides the same relay (piViaBedrockEntry).
  local bedrockName = piNativeBedrockEntry(ctx) or piViaBedrockEntry(ctx)
  if bedrockName then
    local p = ctx.providers and ctx.providers[bedrockName] or nil
    if type(p) == "table" and type(p.region) == "string" and p.region ~= "" then
      env.AWS_REGION = p.region
    end
  end
  if piSetHas(ctx, "openai-codex") then
    env.YOLO_AUTH_PRELAUNCH_PI_FLAG = "--pi-auth"
    env.YOLO_AUTH_PRELAUNCH_PI_PATH = ".pi/agent/auth.json"
  end
  local policy = piProviderPolicy(ctx)
  if policy then
    env.YOLO_PI_PROVIDER_POLICY = policy
  end
  return env
end)
