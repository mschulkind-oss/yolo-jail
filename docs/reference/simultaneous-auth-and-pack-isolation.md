---
title: "Pi active profile sets — constraining supported model calls without touching saved logins"
status: accepted
stage: CURRENT
verified: 2026-12-02
verified_commit: b872312cd
covers:
  - packs/pi/home/.pi/agent/extensions/yolo-provider-policy.js
  - packs/pi/derive.lua
  - packs/pi/pack.toml
  - packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js
  - packs/codex-auth/loopholes/openai-auth-broker/loophole.toml
  - internal/entrypoint/pi_provider_policy_extension_test.go
  - internal/cli/hostactiveset_test.go
  - internal/packload/piproviderpolicy_test.go
  - userguide/guides/providers-and-models.md
tags: [pi, profiles, credentials, codex-auth, packs]
summary: "How an active Pi profile set enforces provider isolation through the yolo-shipped yolo-provider-policy.js extension without modifying Pi's saved login files, what it cannot close, and why the four auth/selection authorities stay separate."
---

# Pi active profile sets — constraining supported model calls without touching saved logins

**Status:** Verified 2026-12-02 against `b872312cd`. MEASURED offline inside stock npm Pi 1.0.1's
own runtime (`TestPiProviderPolicyUnderPisOwnRuntime`, `TestShippedPiPackDeliversTheProviderPolicyExtension`,
`TestPiHandsItsActiveSetAsAProviderRequestPolicy`, `TestHostHandsPiItsSetsProviderRequestPolicy`)
and yolo's Pi 1.0.4 build, with no live model called. UNMEASURED: no live agent session against a
real provider/account has been run to verify simultaneous native authentication end to end.
User-facing limits are documented in
[`userguide/guides/providers-and-models.md`](../../userguide/guides/providers-and-models.md#what-a-pi-active-profile-set-blocks-and-its-limits)
([PAS-D8](#PAS-D8)). One upstream follow-up remains a maintainer action: filing a `pi-subagents`
issue for a multi-owner required-child-extension registry ([PAS-D9](#PAS-D9)).

An active Pi profile set constrains **normal supported Pi model calls** to its selected providers
even when Pi holds saved native or broker-seeded credentials for other providers. With no active
profile, Pi keeps its native behavior. Yolo never deletes, rewrites, or revokes Pi's saved login
files to enforce a launch policy.

Yolo hands Pi the active set's provider IDs in `YOLO_PI_PROVIDER_POLICY`. The yolo-shipped Pi
extension [`yolo-provider-policy.js`](../../packs/pi/home/.pi/agent/extensions/yolo-provider-policy.js)
registers a **blocking provider** (a native provider object whose every auth method and stream
refuses) in place of each provider outside the set. Pi resolves a provider's auth before every
request, so each out-of-set call ends with yolo's denial — with no Pi fork.

**Reads with:** [`providers.md`](providers.md#an-active-set-several-profiles-for-one-agent) (active-set
semantics), [`providers.md`](providers.md) (credential delivery),
[`pi-host-openai-auth.md`](../design/pi-host-openai-auth.md) (stored-login behavior),
[`model-lists-and-pickers.md`](../design/model-lists-and-pickers.md#1411-pis-provider-flag-travels-only-with-an-explicit-model-built-2026-10-07)
(the separate startup-flag repair, which does not restrict calls).

---

## Four different authorities

Provider isolation in Pi sits beside three other mechanisms that are easy to conflate with it.
None of the other three is a provider access-control list:

### Rendered selection is presentation and model policy, not provider denial

Pi's `enabledModels` scopes its initial model view; it is not an access-control list. Pi can show
models outside that view, and switching to one checks whether it can authenticate rather than
whether yolo selected its provider. The Pi pack's OpenAI extension also registers `openai-codex`
when its rendered model data is absent or empty; an empty model list does not disable Pi's built-in
provider.

Yolo renders profile-specific default models, lists, and model-level enforcement. Those are
additional to provider policy, never a substitute for it.

### Pack closure describes selected contributions, not per-launch authorization

The workspace's configured packs are selected and their declared dependencies are closed. The Pi
pack itself declares no `needs` ([`packs/pi/pack.toml`](../../packs/pi/pack.toml)) — neither
`bedrock`, `codex-auth` (formerly `openai-auth`), nor `wire-bridge`. `codex-auth` enters the pack
closure when selected directly or through [`packs/codex/pack.toml`](../../packs/codex/pack.toml)'s
`needs`.

The presence of `codex-auth` in the selected pack closure means its declared contributions
participate. It does not establish that a given Pi launch received a fresh broker-backed login or
made a broker request, and removing `codex-auth` or another agent pack from selection does not
disable Pi's saved native logins.

### Broker preparation is launch-scoped; a service route is a separate doorway

At the host notch, Pi's derive declares the OpenAI auth prelaunch only when `openai-codex` is the
selected provider or an entry in Pi's active set
([`packs/pi/derive.lua`](../../packs/pi/derive.lua)). Host preparation follows those composed
declarations rather than treating every Pi launch as a broker grant
([`internal/cli/host.go`](../../internal/cli/host.go),
[`internal/openaiauthhost/host.go`](../../internal/openaiauthhost/host.go)). A host launch on
DeepSeek alone therefore does not declare that Pi prelaunch.

The broker service and the jail-facing endpoint are distinct from the host prelaunch: selected and
enabled loophole contributions can make a route available independently of whether a particular Pi
profile declares a new login preparation. The OpenAI broker is a machine-wide refresh owner
([its manifest](../../packs/codex-auth/loopholes/openai-auth-broker/loophole.toml)); route
availability alone does not prove that Pi used it or that a new credential was issued.

### Pi's saved native login can work without a new broker grant

Pi creates persistent credential storage and loads built-in providers. Its credential resolver
checks stored credentials before ambient authentication; a usable stored OAuth token can
authenticate a request without first asking yolo's broker. Yolo's OpenAI extension also returns a
stored access token directly and calls the broker for login or refresh, not for every request
([`packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js)).

Accordingly, a native Pi login or a broker-seeded credential already in Pi's auth store remains
usable when a later launch does not declare a broker prelaunch. Pi also retains built-in providers
independently of yolo's provider override: unregistering an extension provider removes the override
and recomposes the built-in definition, so omitting or removing yolo's registration cannot disable
native authentication.

---

## Accepted provider-use policy

The policy boundary is **normal Pi model calls made through Pi's supported provider runtime**. An
active Pi profile set restricts those calls to its selected providers even when Pi has saved native
or broker-seeded credentials. With no active profile, Pi keeps its native behavior. No saved login
is deleted, rewritten, revoked, or widened to enforce the launch policy.

This is not filesystem or network confinement against a same-UID process that can read the same
auth store. Rendered selection and broker-route masking
(`YOLO_SERVICE_OPENAI_AUTH_BROKER_ENDPOINT`, `YOLO_OPENAI_AUTH_HOST_SOCKET`) do not satisfy this
policy; the extension below does. Deliberate standalone `pi-ai` calls, arbitrary HTTP clients,
trusted code bypassing the managed runtime, or a manually unconfigured process are outside the
supported-call guarantee.

### The request boundary

- **With an active set:** allow only its normalized Pi provider IDs. Duplicate profiles on one
  provider deduplicate; existing per-provider model policy remains additional, not a substitute.
- **Without a profile:** no yolo provider restriction. Do not infer one from selected pack closure,
  saved credentials, rendered catalog rows, or a previous invocation's persistent selection.
- **At dispatch:** check the actual physical provider after virtual routing on every request, retry,
  and continuation. A previously selected or resumed out-of-set model cannot bypass this check.
- **Supported calls:** Pi's normal runtime dispatch, including assistant/compaction/summary/cache-warm
  calls and extension/SDK/codemode chat, image, and classifier calls through its model runtime.
  Deferred fetch/cancel of a model request uses the same provider boundary. A router's classifier is
  itself a model call; allowing the final chat route does not exempt its auxiliary provider.
- **Before request authentication:** deny without running the provider's own credential resolver,
  token refresh, or provider network transport. Pi still *reads* the saved credential to choose
  which auth method receives it, and an expired OAuth login takes Pi's credential lock
  ([What the extension cannot close](#what-the-extension-cannot-close)). Native startup availability
  discovery is not request dispatch; the policy does not suppress all auth activity in the process.
- **Failure:** invalid or empty active-set policy is an error, not no-profile fallback: the
  extension blocks every provider. A Pi too old to take a provider object is warned at session start,
  not refused ([PAS-D5](#PAS-D5)); an extension cannot refuse a launch. Denials are worded to be
  non-retryable, name the provider, the set, and the way out, and never include tokens or headers.

The policy belongs to the process invocation and travels in `YOLO_PI_PROVIDER_POLICY`
([PAS-D2](#PAS-D2)). Host `-p` overrides write no persistent Pi settings. A child `pi` process
inherits the variable and loads the same extension. A `pi-subagents` child loads it even with its
own extensions off, because the extension registers itself as a required child extension
([PAS-D6](#PAS-D6)). Reload re-runs the extension, and a new or resumed session re-checks every
block. A launch does not change another process already running. Explicitly disabling extensions
disables the block ([What the extension cannot close](#what-the-extension-cannot-close)).

### How the extension holds the boundary

Enforcement lives in
[`packs/pi/home/.pi/agent/extensions/yolo-provider-policy.js`](../../packs/pi/home/.pi/agent/extensions/yolo-provider-policy.js),
shipped with the Pi pack and never in a Pi fork ([OQ-PAS2](#OQ-PAS2)).

For each provider ID outside the active set, the extension registers a **native provider** (Pi's
one-argument `registerProvider`). Pi then dispatches that ID to it instead of to its built-in
provider. The candidates are Pi's built-in providers, `models.json` rows, and any provider the live
registry knows at session start.

Every runtime call runs `ModelRuntime.prepareRequest`, which resolves the provider's auth before it
calls any provider method. Pi's preflights (`AgentSession._getRequiredRequestAuth`,
`ModelRegistry.getApiKeyAndHeaders`) resolve the same auth. The blocking provider therefore refuses
from **auth** ([PAS-D1](#PAS-D1)):

- Its key method resolves by throwing yolo's denial. Pi reports
  `API key auth failed for provider <id>: yolo: provider "<id>" is outside …`, since `pi-ai` keeps
  the cause in the message.
- Its OAuth method exists so a saved OAuth login also reaches the denial: `pi-ai` hands a stored
  OAuth credential only to an OAuth method. `toAuth` and `refresh` both refuse.
- Its key `check` reports unconfigured auth (`undefined`). Pi therefore does not default to a
  blocked provider during startup/clear model selection and `Ctrl+S` in `/model` cannot save it as
  `defaultProvider` in `settings.json` ([PAS-D7](#PAS-D7)).
- `filterModels` returns nothing, so `/model` and the available list hide the provider. The catalog
  stays, so a resumed or `--model` selection meets the denial instead of an unknown model
  ([PAS-D3](#PAS-D3)).
- Both login methods refuse, so `/login` stores nothing for a blocked provider.
- It has no `refreshModels`, so no catalog is fetched with the provider's credential.
- Its streams refuse too. When `models.json` overlays a row on it, Pi composes auth through the
  blocking provider's methods, so a composed row is refused the same way.

A provider of virtual models alone is never blocked: a virtual model's request is checked at the
physical model it routes to. The extension re-checks on `session_start`, `model_select`, `input`,
`before_agent_start`, and `turn_start`. Another extension that put its own provider in a block's
place gets it blocked again there. `model_select` also warns when the chosen model's provider is
outside the set ([PAS-D4](#PAS-D4)).

**Rejected approaches.** A `ProviderConfig` override with a refusing `streamSimple` keeps Pi's
built-in auth, so the saved credential is resolved and refreshed before the refusal. The
`before_provider_request` hook carries no deny result, and Pi catches handler errors and continues.
`model_select` and `before_agent_start` cannot reach nested calls, so they only warn. Filtering
credentials or environment at launch cannot reach Pi's saved logins or ambient cloud credentials,
and was not built.

### What the extension cannot close

Measured in stock Pi 1.0.1 or read in upstream `70759f48`. These limits stand as documented
boundaries ([PAS-D8](#PAS-D8)) and are summarized for users in
[`userguide/guides/providers-and-models.md`](../../userguide/guides/providers-and-models.md#what-a-pi-active-profile-set-blocks-and-its-limits):

- **Credential reads.** Pi reads a blocked provider's saved credential before the refusal, to pick
  the auth method. For an expired OAuth login Pi also takes its credential-store lock, and the
  refusal happens inside it. Nothing is written or sent.
- **`models.json` key commands.** A row's `apiKey` written as a `!command` runs before the block's
  resolve. Yolo writes only `${VAR}` references and literals there.
- **Disabled extensions.** `pi --no-extensions` typed by hand loads no block. `pi-subagents`
  children are covered: the extension adds itself to `pi-subagents`' required child extensions for
  the session, which `pi-subagents` loads into every child after agent defaults and
  `extensions: []`, and a `denyExtensions` ceiling then refuses the child instead of running it
  unblocked. A native child placed on a Herdr machine is refused too, because a remote pane cannot
  take a required extension. Left open:
  - `pi-subagents`' external runners, local commands it excludes from that registry, one of which
    may run `pi --no-extensions` with the policy in its environment and no block;
  - a `pi-subagents` without the `v1` registry (older, or one that changed it), which ignores the
    entry silently;
  - another extension that registers required child extensions through `pi-subagents`' own
    `registerRequiredChildExtensions`: it allows one registration per session, so that extension's
    call fails if yolo wrote first, and its entries outlive its `dispose()` if yolo wrote after.
    No such extension ships with yolo; an upstream `pi-subagents` multi-owner API would close it
    ([PAS-D9](#PAS-D9)).
- **Pi's own CLI subcommands** build a model runtime without loading extensions:
  `pi auth print-api-key`, `pi auth print-bearer-token`, and `pi auth check --credentials` read
  (and for an expired OAuth login, refresh) a blocked provider's saved credential, and
  `pi update models` refreshes catalogs with each built-in's credential. These are explicit user
  commands, not model calls.
- **Startup availability.** Pi's first availability pass runs before extensions are applied, so it
  asks each built-in's own read-only auth check once.
- **Another extension's late registration.** It wins until the next re-check event above. Trusted
  extension code is outside the guarantee.
- **In-process SDK runtimes** created without loading extensions, and direct `pi-ai` calls.
- **An old Pi** without `registerNativeProvider` (before 0.81.0) cannot take the block, and is
  warned.

---

## Evidence checked

- **2026-12-02, verified at `b872312cd` (and `f9d9d839e36a`).** Verified
  [`yolo-provider-policy.js`](../../packs/pi/home/.pi/agent/extensions/yolo-provider-policy.js),
  [`packs/pi/pack.toml`](../../packs/pi/pack.toml),
  [`packs/pi/derive.lua`](../../packs/pi/derive.lua),
  [`yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js), and
  [`loophole.toml`](../../packs/codex-auth/loopholes/openai-auth-broker/loophole.toml).
  Ran [`pi_provider_policy_extension_test.go`](../../internal/entrypoint/pi_provider_policy_extension_test.go)
  (`TestShippedPiPackDeliversTheProviderPolicyExtension` and `TestPiProviderPolicy*`, including
  `TestPiProviderPolicyUnderPisOwnRuntime` under stock npm Pi 1.0.1),
  `TestPiHandsItsActiveSetAsAProviderRequestPolicy`
  ([`piproviderpolicy_test.go`](../../internal/packload/piproviderpolicy_test.go)), and
  `TestHostHandsPiItsSetsProviderRequestPolicy`
  ([`hostactiveset_test.go`](../../internal/cli/hostactiveset_test.go)), all green.
- **2026-10-08, the extension.** Upstream Pi `70759f48` was read for `ModelRuntime`
  (`composeProvider`, `prepareRequest`, `registerNativeProvider`), `pi-ai`'s `resolveProviderAuth`,
  the provider composer, and `AgentSession`'s preflights. The harness loads the shipped extension
  into the installed Pi (stock npm 1.0.1 and yolo's 1.0.4 build) offline with saved logins outside
  the set and a `models.json` row, driven by Pi's real env derive. Every out-of-set call ends with
  the denial, the set's own key resolves, the expired login is not refreshed, `auth.json` is
  unchanged, and nothing is fetched. A session prompt ends with the denial once, unretried. Run by
  hand with the policy unset, the same harness reached the network and refreshed the expired login.

---

## Why it's this way

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-PAS1"></a>[OQ-PAS1](#OQ-PAS1) | Owner: yes, an active profile set constrains normal supported Pi calls despite saved credentials; no-profile launches preserve native behavior and saved login files remain untouched. Vantage comment `e5b4ea51`, round 0 | 2026-10-07 | [Accepted provider-use policy](#accepted-provider-use-policy) | ✅ |
| <a id="OQ-PAS2"></a>[OQ-PAS2](#OQ-PAS2) | Owner: no Pi fork. Enforcement is an extension yolo ships (or yolo-only launch shaping); if neither works the policy is dropped rather than half-enforced, and Pi's own credential store stays outside yolo's management. The maintainer's words: *"if we can ship a Pi extension to do this, great. Shipped with YoloJail. I can't rely on a fork of Pi. That's unworkable. But if this is just not doable with Pi, that's fine. We just won't do it."* | 2026-10-08 | [How the extension holds the boundary](#how-the-extension-holds-the-boundary) | ✅ |
| <a id="PAS-D1"></a>PAS-D1 | Agent: enforce with a native blocking provider per out-of-set ID that refuses from auth, so every runtime call and preflight is refused before the provider's own credential resolver or refresh runs | 2026-10-08 | [How the extension holds the boundary](#how-the-extension-holds-the-boundary) | ✅ |
| <a id="PAS-D2"></a>PAS-D2 | Agent: the policy travels as `YOLO_PI_PROVIDER_POLICY` (allowed IDs plus profile names, for the wording); an unreadable one blocks every provider | 2026-10-08 | [The request boundary](#the-request-boundary) | ✅ |
| <a id="PAS-D3"></a>PAS-D3 | Agent: a blocked provider counts configured but lists no available model, so `/model` hides it and a selection meets yolo's denial, not Pi's `/login` advice | 2026-10-08 | [How the extension holds the boundary](#how-the-extension-holds-the-boundary) | ✅ |
| <a id="PAS-D4"></a>PAS-D4 | Agent: `model_select` warns only; launch-time credential filtering (option A) is not built | 2026-10-08 | [How the extension holds the boundary](#how-the-extension-holds-the-boundary) | ✅ |
| <a id="PAS-D5"></a>PAS-D5 | Agent: a Pi too old for provider objects is warned at session start, not refused; an extension cannot refuse a launch | 2026-10-08 | [The request boundary](#the-request-boundary) | ✅ |
| <a id="PAS-D6"></a>PAS-D6 | Agent: the extension writes itself into `pi-subagents`' required child extension registry each session (keeping other hosts' entries, removed at shutdown), so children with extensions off still load the block; it conflicts with a second host using `pi-subagents`' one-per-session API ([What the extension cannot close](#what-the-extension-cannot-close)) | 2026-10-08 | [What the extension cannot close](#what-the-extension-cannot-close) | ✅ |
| <a id="PAS-D7"></a>PAS-D7 | Agent (supersedes the configured-check half of [PAS-D3](#PAS-D3)): a blocked provider's key `check` reports unconfigured (`undefined`) instead of configured, preventing Pi's startup/clear pass from defaulting to a blocked provider and `Ctrl+S` in `/model` from saving it as `defaultProvider` (`5e5c9d2af`) | 2026-10-12 | [How the extension holds the boundary](#how-the-extension-holds-the-boundary) | ✅ |
| <a id="PAS-D8"></a><a id="OQ-PAS3"></a>PAS-D8 ([OQ-PAS3](#OQ-PAS3)) | *Designer decision (2026-12-02, reversible by the owner).* **Option A — the extension's known leaks stand as documented limits; nothing more is built, and [`userguide/guides/providers-and-models.md`](../../userguide/guides/providers-and-models.md#what-a-pi-active-profile-set-blocks-and-its-limits) documents them as limits of a Pi active profile set.** Each item is a credential read, an explicit user CLI subcommand, an explicit opt-out flag, an older Pi, or trusted in-process code rather than a normal supported model call ([OQ-PAS1](#OQ-PAS1)), and closing most of them would require a Pi fork ([OQ-PAS2](#OQ-PAS2)). Rejected alternative: **B** (refuse a visible `--no-extensions` at launch while letting the rest stand — closes only one explicit user flag while leaving `pi auth print-api-key`, credential reads, and in-process SDK calls open, adding launch-side flag parsing outside the [OQ-PAS1](#OQ-PAS1) model-call boundary) | 2026-12-02 | [What the extension cannot close](#what-the-extension-cannot-close) | ✅ |
| <a id="PAS-D9"></a><a id="OQ-PAS4"></a>PAS-D9 ([OQ-PAS4](#OQ-PAS4)) | *Designer decision (2026-12-02, reversible by the owner; maintainer action).* **Option A — file a small upstream issue on `pi-subagents` asking for a per-owner required-child-extension registry, each removed on its own `dispose()`.** The conflict between two extensions registering required child extensions is silent when it happens, and the fix is cheap upstream and impossible in yolo without a fork. Rejected alternative: **B** (wait until a second extension ships — leaves a silent conflict trap for any user or third-party extension that adopts `registerRequiredChildExtensions` first) | 2026-12-02 | [What the extension cannot close](#what-the-extension-cannot-close) | maintainer action |
